package messaging

import (
	"context"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

const (
	defaultBrokerName = "default"
	topicDirective    = "Topic"
)

//nolint:gocritic // regexpSimplify false positive on optional brace capture group matching Rays tag grammar
var reMessagingRefTag = regexp.MustCompile(`([A-Z][A-Za-z]*)(?:{([^}]*)}|)`)

// RefBindings carries the messaging dependencies used by [BindMessagingRefs].
type RefBindings struct {
	Provider   MessagingProvider
	PubSub     PubSub
	Publisher  Publisher
	Subscriber Subscriber
	Marshaler  Marshaler
	TxManager  TransactionManager
}

type messagingRefBinder interface {
	bindMessagingRef(bindings *RefBindings, spec *messagingRefSpec) Error
}

// PubSubRef holds a bound [PubSub] resolved via `@:"Broker{...}"` and [MessagingRefs].
type PubSubRef struct {
	pubsub    PubSub
	txManager TransactionManager
}

// PubSub returns the bound [PubSub] (or nil if unbound).
func (r *PubSubRef) PubSub() PubSub { return r.pubsub }

// Publisher returns the bound [Publisher] view (or nil if unbound).
func (r *PubSubRef) Publisher() Publisher { return r.pubsub }

// Subscriber returns the bound [Subscriber] view (or nil if unbound).
func (r *PubSubRef) Subscriber() Subscriber { return r.pubsub }

// Publish publishes msg to topic using the bound [PubSub], honoring [WithAfterCommit].
func (r *PubSubRef) Publish(ctx context.Context, topic string, msg *Message, opts ...PublishOption) Error {
	if r.pubsub == nil {
		return NewMessagingError(MessagingConfigErrorName, "PubSubRef is not bound")
	}
	return publishWithRefTx(ctx, r.txManager, r.pubsub, topic, msg, opts...)
}

// Subscribe registers handler on topic using the bound [PubSub].
func (r *PubSubRef) Subscribe(
	ctx context.Context,
	topic string,
	handler HandlerFunc,
	opts ...SubscribeOption,
) (Subscription, Error) {
	if r.pubsub == nil {
		return nil, NewMessagingError(MessagingConfigErrorName, "PubSubRef is not bound")
	}
	return r.pubsub.Subscribe(ctx, topic, handler, opts...)
}

func (r *PubSubRef) bindMessagingRef(bindings *RefBindings, spec *messagingRefSpec) Error {
	if spec.directive != BrokerAttributeName {
		return NewMessagingError(MessagingConfigErrorName, "PubSubRef requires @:\"Broker{...}\" tag", "directive", spec.directive)
	}
	ps, err := resolvePubSub(bindings, spec.broker)
	if err != nil {
		return err
	}
	r.pubsub = ps
	r.txManager = bindings.TxManager
	return nil
}

// PublisherRef holds a bound [Publisher] resolved via `@:"Broker{...}"` and [MessagingRefs].
type PublisherRef struct {
	publisher Publisher
	txManager TransactionManager
}

// Publisher returns the bound [Publisher] (or nil if unbound).
func (r *PublisherRef) Publisher() Publisher { return r.publisher }

// Publish publishes msg to topic using the bound [Publisher], honoring [WithAfterCommit].
func (r *PublisherRef) Publish(ctx context.Context, topic string, msg *Message, opts ...PublishOption) Error {
	if r.publisher == nil {
		return NewMessagingError(MessagingConfigErrorName, "PublisherRef is not bound")
	}
	return publishWithRefTx(ctx, r.txManager, r.publisher, topic, msg, opts...)
}

// PublishBatch publishes msgs to topic using the bound [Publisher], honoring [WithAfterCommit].
func (r *PublisherRef) PublishBatch(ctx context.Context, topic string, msgs []*Message, opts ...PublishOption) Error {
	if r.publisher == nil {
		return NewMessagingError(MessagingConfigErrorName, "PublisherRef is not bound")
	}
	if topic == "" {
		return NewMessagingError(MessagingPublishErrorName, "topic cannot be empty")
	}
	for _, m := range msgs {
		if m == nil {
			return NewMessagingError(MessagingPublishErrorName, "cannot publish nil message in batch", "topic", topic)
		}
	}
	pub := r.publisher
	resolved := ApplyPublishOptions(opts...)
	if resolved.AfterCommit && r.txManager != nil && r.txManager.IsActive() {
		snapshots := make([]*Message, len(msgs))
		for i, m := range msgs {
			cp := m.Copy()
			ApplyMessageMetadata(cp, resolved.Metadata)
			snapshots[i] = cp
		}
		deferredOpts := resolvedDeferredOptions(resolved)
		guard := capturePublisherGuard(pub)
		return PublishWithTx(ctx, r.txManager, resolved, func(txCtx context.Context) Error {
			if guard != nil && !guard() {
				return NewMessagingError(MessagingClosedErrorName, "publisher was reset before commit")
			}
			return pub.PublishBatch(txCtx, topic, snapshots, deferredOpts...)
		})
	}
	return pub.PublishBatch(ctx, topic, msgs, opts...)
}

func (r *PublisherRef) bindMessagingRef(bindings *RefBindings, spec *messagingRefSpec) Error {
	if spec.directive != BrokerAttributeName {
		return NewMessagingError(MessagingConfigErrorName, "PublisherRef requires @:\"Broker{...}\" tag", "directive", spec.directive)
	}
	pub, err := resolvePublisher(bindings, spec.broker)
	if err != nil {
		return err
	}
	r.publisher = pub
	r.txManager = bindings.TxManager
	return nil
}

// SubscriberRef holds a bound [Subscriber] resolved via `@:"Broker{...}"` and [MessagingRefs].
type SubscriberRef struct {
	subscriber Subscriber
}

// Subscriber returns the bound [Subscriber] (or nil if unbound).
func (r *SubscriberRef) Subscriber() Subscriber { return r.subscriber }

// Subscribe registers handler on topic using the bound [Subscriber].
func (r *SubscriberRef) Subscribe(
	ctx context.Context,
	topic string,
	handler HandlerFunc,
	opts ...SubscribeOption,
) (Subscription, Error) {
	if r.subscriber == nil {
		return nil, NewMessagingError(MessagingConfigErrorName, "SubscriberRef is not bound")
	}
	return r.subscriber.Subscribe(ctx, topic, handler, opts...)
}

func (r *SubscriberRef) bindMessagingRef(bindings *RefBindings, spec *messagingRefSpec) Error {
	if spec.directive != BrokerAttributeName {
		return NewMessagingError(MessagingConfigErrorName, "SubscriberRef requires @:\"Broker{...}\" tag", "directive", spec.directive)
	}
	sub, err := resolveSubscriber(bindings, spec.broker)
	if err != nil {
		return err
	}
	r.subscriber = sub
	return nil
}

// TopicRef is a typed topic handle bound via `@:"Topic{name=...,broker=...,afterCommit=true}"`
// (or shorthand `@:"Topic{orders.created}"`) and [MessagingRefs].
type TopicRef[T any] struct {
	publisher   Publisher
	subscriber  Subscriber
	marshaler   Marshaler
	txManager   TransactionManager
	topic       string
	afterCommit bool
}

// Topic returns the bound topic name.
func (r *TopicRef[T]) Topic() string { return r.topic }

// Publish marshals payload and publishes it to the bound topic.
// When `afterCommit=true` was configured on the tag or [WithAfterCommit] is passed,
// publishing is deferred to [TransactionManager.AfterCommit] during an active transaction.
func (r *TopicRef[T]) Publish(ctx context.Context, payload T, opts ...PublishOption) Error {
	if r.publisher == nil {
		return NewMessagingError(MessagingConfigErrorName, "TopicRef is not bound to a publisher", "topic", r.topic)
	}
	allOpts := opts
	if r.afterCommit {
		allOpts = make([]PublishOption, 0, len(opts)+1)
		allOpts = append(allOpts, WithAfterCommit())
		allOpts = append(allOpts, opts...)
	}
	resolved := ApplyPublishOptions(allOpts...)
	marshaler := r.marshaler
	if resolved.Marshaler != nil {
		marshaler = resolved.Marshaler
	}
	data, err := marshaler.Marshal(payload)
	if err != nil {
		return err
	}
	msg := NewMessage("", data)
	msg.SetContext(ctx)
	if ct := marshaler.ContentType(); ct != "" {
		msg.Metadata.Set(MetadataContentTypeKey, ct)
	}
	return publishWithRefTx(ctx, r.txManager, r.publisher, r.topic, msg, allOpts...)
}

// Subscribe registers a typed handler on the bound topic.
func (r *TopicRef[T]) Subscribe(
	ctx context.Context,
	handler func(context.Context, T) Error,
	opts ...SubscribeOption,
) (Subscription, Error) {
	if r.subscriber == nil {
		return nil, NewMessagingError(MessagingConfigErrorName, "TopicRef is not bound to a subscriber", "topic", r.topic)
	}
	if handler == nil {
		return nil, NewMessagingError(MessagingConfigErrorName, "handler cannot be nil", "topic", r.topic)
	}
	return r.subscriber.Subscribe(ctx, r.topic, TypedHandler(r.marshaler, handler), opts...)
}

func (r *TopicRef[T]) bindMessagingRef(bindings *RefBindings, spec *messagingRefSpec) Error {
	if spec.directive != topicDirective {
		return NewMessagingError(MessagingConfigErrorName, "TopicRef requires @:\"Topic{...}\" tag", "directive", spec.directive)
	}
	pub, pubErr := resolvePublisher(bindings, spec.broker)
	sub, subErr := resolveSubscriber(bindings, spec.broker)
	if pubErr != nil && subErr != nil {
		return pubErr
	}
	marshaler := bindings.Marshaler
	if marshaler == nil {
		marshaler = DefaultMarshaler()
	}
	r.topic = spec.topic
	r.publisher = pub
	r.subscriber = sub
	r.marshaler = marshaler
	r.txManager = bindings.TxManager
	r.afterCommit = spec.afterCommit
	return nil
}

// MessagingRefs is an embeddable inner beam (implementing [InnerBeamPostConstruct]) that
// automatically binds every [PubSubRef], [PublisherRef], [SubscriberRef], and [TopicRef]
// field tagged with `@:"Broker{...}"` or `@:"Topic{...}"` on its enclosing Beam.
type MessagingRefs struct {
	provider   Optional[MessagingProvider]  `@:"Inject"`
	pubsub     Optional[PubSub]             `@:"Inject"`
	publisher  Optional[Publisher]          `@:"Inject"`
	subscriber Optional[Subscriber]         `@:"Inject"`
	marshaler  Optional[Marshaler]          `@:"Inject"`
	txManager  Optional[TransactionManager] `@:"Inject"`
}

// PostConstruct binds all messaging ref fields on parent.
func (r *MessagingRefs) PostConstruct(parent any) Error {
	var bindings RefBindings
	if v, ok := r.provider.Get(); ok {
		bindings.Provider = v
	}
	if v, ok := r.pubsub.Get(); ok {
		bindings.PubSub = v
	}
	if v, ok := r.publisher.Get(); ok {
		bindings.Publisher = v
	}
	if v, ok := r.subscriber.Get(); ok {
		bindings.Subscriber = v
	}
	if v, ok := r.marshaler.Get(); ok {
		bindings.Marshaler = v
	}
	if v, ok := r.txManager.Get(); ok {
		bindings.TxManager = v
	}
	return BindMessagingRefs(parent, &bindings)
}

// BindMessagingRefs inspects parent (a non-nil pointer to a struct) and binds every
// [PubSubRef], [PublisherRef], [SubscriberRef], and [TopicRef] field annotated with
// `@:"Broker{...}"` or `@:"Topic{...}"`.
func BindMessagingRefs(parent any, bindings *RefBindings) Error {
	if parent == nil {
		return NewMessagingError(MessagingConfigErrorName, "parent cannot be nil")
	}
	if bindings == nil {
		bindings = &RefBindings{}
	}
	rv := reflect.ValueOf(parent)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return NewMessagingError(MessagingConfigErrorName, "parent must be a non-nil pointer to struct")
	}
	elem := rv.Elem()
	rt := elem.Type()

	for i := range rt.NumField() {
		field := rt.Field(i)
		rawTag, ok := field.Tag.Lookup("@")
		if !ok {
			continue
		}
		spec, err := parseMessagingRefTag(rawTag)
		if err != nil {
			return err
		}
		if !spec.matched {
			continue
		}
		fv := elem.Field(i)
		if !field.IsExported() {
			fv = UnprotectValue(fv)
		}
		binder, isBinder := fv.Addr().Interface().(messagingRefBinder)
		if !isBinder {
			continue
		}
		if spec.directive == topicDirective && spec.topic == "" {
			spec.topic = field.Name
		}
		if bindErr := binder.bindMessagingRef(bindings, &spec); bindErr != nil {
			return bindErr
		}
	}
	return nil
}

type messagingRefSpec struct {
	directive   string
	broker      string
	topic       string
	afterCommit bool
	matched     bool
}

func parseMessagingRefTag(raw string) (messagingRefSpec, Error) {
	var spec messagingRefSpec
	for _, idx := range reMessagingRefTag.FindAllStringSubmatchIndex(raw, -1) {
		name := raw[idx[2]:idx[3]]
		var directive string
		switch {
		case strings.EqualFold(name, BrokerAttributeName):
			directive = BrokerAttributeName
		case strings.EqualFold(name, topicDirective):
			directive = topicDirective
		default:
			continue
		}
		if idx[4] == -1 && idx[1] < len(raw) && raw[idx[1]] == '{' {
			return messagingRefSpec{}, NewMessagingError(MessagingConfigErrorName, "unclosed brace in messaging ref tag", "tag", raw)
		}
		spec.matched = true
		spec.directive = directive
		spec.broker = defaultBrokerName

		body := ""
		if idx[4] != -1 {
			body = strings.TrimSpace(raw[idx[4]:idx[5]])
		}
		if body == "" {
			continue
		}
		for token := range strings.SplitSeq(body, ",") {
			token = strings.TrimSpace(token)
			if token == "" {
				continue
			}
			k, v, hasEq := strings.Cut(token, "=")
			if !hasEq {
				if directive == BrokerAttributeName {
					spec.broker = token
				} else if spec.topic == "" {
					spec.topic = token
				}
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			switch k {
			case "name":
				if directive == BrokerAttributeName {
					spec.broker = v
				} else {
					spec.topic = v
				}
			case "broker":
				if directive != topicDirective {
					return messagingRefSpec{}, NewMessagingError(MessagingConfigErrorName, "unknown Broker ref option", "option", k)
				}
				spec.broker = v
			case "afterCommit":
				if directive != topicDirective {
					return messagingRefSpec{}, NewMessagingError(MessagingConfigErrorName, "unknown Broker ref option", "option", k)
				}
				b, parseErr := strconv.ParseBool(v)
				if parseErr != nil {
					return messagingRefSpec{}, NewMessagingWrappedError(MessagingConfigErrorName, parseErr, "option", k, "value", v)
				}
				spec.afterCommit = b
			default:
				return messagingRefSpec{}, NewMessagingError(MessagingConfigErrorName, "unknown messaging ref option", "option", k)
			}
		}
	}
	if spec.matched && spec.broker == "" {
		spec.broker = defaultBrokerName
	}
	return spec, nil
}

func resolvePubSub(bindings *RefBindings, broker string) (PubSub, Error) {
	if bindings.Provider != nil {
		return bindings.Provider.Provide(broker)
	}
	if broker == defaultBrokerName && bindings.PubSub != nil {
		return bindings.PubSub, nil
	}
	return nil, NewMessagingError(MessagingConfigErrorName, "no messaging provider or PubSub available", "broker", broker)
}

func resolvePublisher(bindings *RefBindings, broker string) (Publisher, Error) {
	if bindings.Provider != nil {
		return bindings.Provider.Publisher(broker)
	}
	if broker == defaultBrokerName {
		if bindings.Publisher != nil {
			return bindings.Publisher, nil
		}
		if bindings.PubSub != nil {
			return bindings.PubSub, nil
		}
	}
	return nil, NewMessagingError(MessagingConfigErrorName, "no messaging provider or Publisher available", "broker", broker)
}

func resolveSubscriber(bindings *RefBindings, broker string) (Subscriber, Error) {
	if bindings.Provider != nil {
		return bindings.Provider.Subscriber(broker)
	}
	if broker == defaultBrokerName {
		if bindings.Subscriber != nil {
			return bindings.Subscriber, nil
		}
		if bindings.PubSub != nil {
			return bindings.PubSub, nil
		}
	}
	return nil, NewMessagingError(MessagingConfigErrorName, "no messaging provider or Subscriber available", "broker", broker)
}

func publishWithRefTx(
	ctx context.Context,
	txManager TransactionManager,
	pub Publisher,
	topic string,
	msg *Message,
	opts ...PublishOption,
) Error {
	if topic == "" {
		return NewMessagingError(MessagingPublishErrorName, "topic cannot be empty")
	}
	if msg == nil {
		return NewMessagingError(MessagingPublishErrorName, "cannot publish nil message", "topic", topic)
	}
	resolved := ApplyPublishOptions(opts...)
	if resolved.AfterCommit && txManager != nil && txManager.IsActive() {
		snapshot := msg.Copy()
		ApplyMessageMetadata(snapshot, resolved.Metadata)
		deferredOpts := resolvedDeferredOptions(resolved)
		guard := capturePublisherGuard(pub)
		return PublishWithTx(ctx, txManager, resolved, func(txCtx context.Context) Error {
			if guard != nil && !guard() {
				return NewMessagingError(MessagingClosedErrorName, "publisher was reset before commit")
			}
			return pub.Publish(txCtx, topic, snapshot, deferredOpts...)
		})
	}
	return pub.Publish(ctx, topic, msg, opts...)
}

type generationPublisher interface {
	currentGeneration() uint64
	isGeneration(gen uint64) bool
}

func capturePublisherGuard(pub Publisher) func() bool {
	genPub, ok := pub.(generationPublisher)
	if !ok {
		return nil
	}
	gen := genPub.currentGeneration()
	return func() bool {
		return genPub.isGeneration(gen)
	}
}

func resolvedDeferredOptions(resolved PublishOptions) []PublishOption {
	if resolved.Marshaler != nil {
		return []PublishOption{WithMarshaler(resolved.Marshaler)}
	}
	return nil
}
