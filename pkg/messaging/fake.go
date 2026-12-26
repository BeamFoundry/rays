package messaging

import (
	"context"
	"maps"
	"sync"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type fakeSubEntry struct {
	handler HandlerFunc
	topic   string
	opts    SubscribeOptions
	id      uint64
	closed  bool
}

type fakeDeliveryTarget struct {
	entry    *fakeSubEntry
	group    []*fakeSubEntry
	startIdx int
}

type fakeSubscription struct {
	ps    *FakePubSub
	topic string
	id    uint64
}

func (s *fakeSubscription) Topic() string { return s.topic }

func (s *fakeSubscription) Close() Error {
	s.ps.unsubscribe(s.topic, s.id)
	return nil
}

// FakePubSub is a deterministic, thread-safe in-memory [PubSub] and [MessagingProvider]
// intended for unit and integration testing without external brokers.
//
// It supports both BROADCAST (all broadcast subscribers receive every message) and
// COMPETING consumer groups (round-robin delivery within each named consumer group),
// optional [TransactionManager] `AfterCommit` deferral, Ack/Nack counting, and fault injection.
type FakePubSub struct {
	Manager
	txManager    TransactionManager
	publishErr   Error
	subscribeErr Error
	published    map[string][]*Message
	subs         map[string][]*fakeSubEntry
	groupCursors map[string]int
	brokers      map[string]PubSub
	nextSubID    uint64
	generation   uint64
	ackCount     int
	nackCount    int
	mu           sync.RWMutex
	closed       bool
}

var (
	_ PubSub            = &FakePubSub{}
	_ MessagingProvider = &FakePubSub{}
)

// NewFakePubSub creates an initialized [FakePubSub].
func NewFakePubSub() *FakePubSub {
	return &FakePubSub{
		published:    make(map[string][]*Message),
		subs:         make(map[string][]*fakeSubEntry),
		groupCursors: make(map[string]int),
		brokers:      make(map[string]PubSub),
	}
}

// SetTransactionManager wires a [TransactionManager] used when [WithAfterCommit] is passed.
func (f *FakePubSub) SetTransactionManager(txManager TransactionManager) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.txManager = txManager
}

// RegisterBroker associates name with a specific [PubSub] when [FakePubSub] is used as a [MessagingProvider].
func (f *FakePubSub) RegisterBroker(name string, ps PubSub) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.brokers[name] = ps
}

// SetPublishError configures an error returned by subsequent Publish/PublishBatch calls.
func (f *FakePubSub) SetPublishError(err Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.publishErr = err
}

// SetSubscribeError configures an error returned by subsequent Subscribe calls.
func (f *FakePubSub) SetSubscribeError(err Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subscribeErr = err
}

// Publish publishes a single message to topic.
func (f *FakePubSub) Publish(ctx context.Context, topic string, msg *Message, opts ...PublishOption) Error {
	if msg == nil {
		return NewMessagingError(MessagingPublishErrorName, "cannot publish nil message", "topic", topic)
	}
	return f.PublishBatch(ctx, topic, []*Message{msg}, opts...)
}

// PublishBatch publishes msgs to topic in order.
func (f *FakePubSub) PublishBatch(ctx context.Context, topic string, msgs []*Message, opts ...PublishOption) Error {
	if topic == "" {
		return NewMessagingError(MessagingPublishErrorName, "topic cannot be empty")
	}
	resolved := ApplyPublishOptions(opts...)
	f.mu.RLock()
	txManager := f.txManager
	gen := f.generation
	f.mu.RUnlock()

	copies := make([]*Message, len(msgs))
	for i, m := range msgs {
		if m == nil {
			return NewMessagingError(MessagingPublishErrorName, "cannot publish nil message in batch", "topic", topic)
		}
		cp := m.Copy()
		ApplyMessageMetadata(cp, resolved.Metadata)
		copies[i] = cp
	}

	return PublishWithTx(ctx, txManager, resolved, func(publishCtx context.Context) Error {
		return f.deliverBatch(publishCtx, topic, copies, gen)
	})
}

func (f *FakePubSub) deliverBatch(ctx context.Context, topic string, msgs []*Message, gen uint64) Error {
	for _, msg := range msgs {
		f.mu.Lock()
		if f.closed || f.generation != gen {
			f.mu.Unlock()
			return NewMessagingError(MessagingClosedErrorName, "FakePubSub is closed")
		}
		if f.publishErr != nil {
			err := f.publishErr
			f.mu.Unlock()
			return err
		}
		recorded := msg.Copy()
		recorded.SetContext(ctx)
		f.published[topic] = append(f.published[topic], recorded)
		targets := f.selectSubscribersLocked(topic)
		f.mu.Unlock()

		for i := range targets {
			f.mu.RLock()
			sub := f.resolveTargetLocked(&targets[i], gen)
			f.mu.RUnlock()
			if sub == nil {
				continue
			}
			delivered := recorded.Copy()
			delivered.SetContext(ctx)
			handlerErr := sub.handler(ctx, delivered)
			f.mu.Lock()
			if f.generation == gen {
				if handlerErr != nil {
					f.nackCount++
				} else {
					f.ackCount++
				}
			}
			f.mu.Unlock()
		}
	}
	return nil
}

func (f *FakePubSub) resolveTargetLocked(target *fakeDeliveryTarget, gen uint64) *fakeSubEntry {
	if f.closed || f.generation != gen {
		return nil
	}
	if !target.entry.closed {
		return target.entry
	}
	for offset := 1; offset < len(target.group); offset++ {
		cand := target.group[(target.startIdx+offset)%len(target.group)]
		if !cand.closed {
			return cand
		}
	}
	return nil
}

func (f *FakePubSub) selectSubscribersLocked(topic string) []fakeDeliveryTarget {
	entries := f.subs[topic]
	if len(entries) == 0 {
		return nil
	}
	var targets []fakeDeliveryTarget
	groups := make(map[string][]*fakeSubEntry)
	var groupOrder []string

	for _, entry := range entries {
		if entry.opts.DeliveryMode == DeliveryModeValues.BROADCAST {
			targets = append(targets, fakeDeliveryTarget{entry: entry})
			continue
		}
		g := entry.opts.ConsumerGroup
		if _, exists := groups[g]; !exists {
			groupOrder = append(groupOrder, g)
		}
		groups[g] = append(groups[g], entry)
	}

	for _, g := range groupOrder {
		members := groups[g]
		cursorKey := topic + "\x00" + g
		idx := f.groupCursors[cursorKey] % len(members)
		f.groupCursors[cursorKey] = idx + 1
		targets = append(targets, fakeDeliveryTarget{
			entry:    members[idx],
			group:    members,
			startIdx: idx,
		})
	}
	return targets
}

// Subscribe registers handler on topic with opts.
func (f *FakePubSub) Subscribe(
	_ context.Context,
	topic string,
	handler HandlerFunc,
	opts ...SubscribeOption,
) (Subscription, Error) {
	if topic == "" {
		return nil, NewMessagingError(MessagingSubscribeErrorName, "topic cannot be empty")
	}
	if handler == nil {
		return nil, NewMessagingError(MessagingSubscribeErrorName, "handler cannot be nil", "topic", topic)
	}
	resolved, err := ApplySubscribeOptions(opts...)
	if err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, NewMessagingError(MessagingClosedErrorName, "FakePubSub is closed")
	}
	if f.subscribeErr != nil {
		return nil, f.subscribeErr
	}
	f.nextSubID++
	entry := &fakeSubEntry{
		id:      f.nextSubID,
		topic:   topic,
		handler: handler,
		opts:    resolved,
	}
	f.subs[topic] = append(f.subs[topic], entry)
	return &fakeSubscription{ps: f, topic: topic, id: entry.id}, nil
}

func (f *FakePubSub) unsubscribe(topic string, id uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries := f.subs[topic]
	for i, e := range entries {
		if e.id == id {
			e.closed = true
			f.subs[topic] = append(entries[:i], entries[i+1:]...)
			return
		}
	}
}

// Provide implements [MessagingProvider].
func (f *FakePubSub) Provide(name string) (PubSub, Error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.closed {
		return nil, NewMessagingError(MessagingClosedErrorName, "FakePubSub is closed")
	}
	if name == "" || name == defaultBrokerName {
		return f, nil
	}
	if ps, ok := f.brokers[name]; ok {
		return ps, nil
	}
	return f, nil
}

// Publisher implements [MessagingProvider].
func (f *FakePubSub) Publisher(name string) (Publisher, Error) {
	return f.Provide(name)
}

// Subscriber implements [MessagingProvider].
func (f *FakePubSub) Subscriber(name string) (Subscriber, Error) {
	return f.Provide(name)
}

// Published returns copies of all messages published to topic.
func (f *FakePubSub) Published(topic string) []*Message {
	f.mu.RLock()
	defer f.mu.RUnlock()
	src := f.published[topic]
	out := make([]*Message, len(src))
	for i, m := range src {
		out[i] = m.Copy()
	}
	return out
}

// AllPublished returns a map of topic to copied messages across all topics.
func (f *FakePubSub) AllPublished() map[string][]*Message {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make(map[string][]*Message, len(f.published))
	for topic, list := range f.published {
		cp := make([]*Message, len(list))
		for i, m := range list {
			cp[i] = m.Copy()
		}
		out[topic] = cp
	}
	return out
}

// AckCount returns the number of message deliveries acknowledged (handler returned nil).
func (f *FakePubSub) AckCount() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.ackCount
}

// NackCount returns the number of message deliveries negatively acknowledged (handler returned error).
func (f *FakePubSub) NackCount() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.nackCount
}

func (f *FakePubSub) currentGeneration() uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.generation
}

func (f *FakePubSub) isGeneration(gen uint64) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.generation == gen
}

// Reset clears recorded messages, counts, errors, subscriptions, and re-opens the fake.
func (f *FakePubSub) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, entries := range f.subs {
		for _, e := range entries {
			e.closed = true
		}
	}
	f.generation++
	f.closed = false
	f.publishErr = nil
	f.subscribeErr = nil
	f.ackCount = 0
	f.nackCount = 0
	f.published = make(map[string][]*Message)
	f.subs = make(map[string][]*fakeSubEntry)
	f.groupCursors = make(map[string]int)
	clear(f.brokers)
}

// Close closes the fake pubsub and any registered sub-brokers.
func (f *FakePubSub) Close() Error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	brokers := maps.Clone(f.brokers)
	f.mu.Unlock()

	var firstErr Error
	for _, ps := range brokers {
		if ps != nil && ps != f {
			if err := ps.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}
