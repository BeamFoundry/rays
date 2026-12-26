package container

import (
	"context"
	"fmt"
	"reflect"
	"strconv"

	"github.com/BeamFoundry/rays/internal/services"
	"github.com/BeamFoundry/rays/internal/utils"
	"github.com/timandy/routine"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/BeamFoundry/rays/pkg/messaging"
)

const defaultMessageBroker = "default"

type messageListenerSpec struct {
	topic     string
	broker    string
	group     string
	broadcast bool
}

type pendingMessageListener struct {
	beamType   reflect.Type
	handler    messaging.HandlerFunc
	methodName string
	subOpts    []messaging.SubscribeOption
	spec       messageListenerSpec
}

type listenerBinding struct {
	payloadType   reflect.Type
	msgPtrType    reflect.Type
	marshaler     messaging.Marshaler
	listenerLocal routine.ThreadLocal[bool]
	methodVal     reflect.Value
	aValue        reflect.Value
	hasCtx        bool
}

func (this *Container) registerMessageListeners() Error {
	pending, err := this.discoverMessageListeners()
	if err != nil {
		return err
	}
	if len(pending) == 0 || this.exitAfterLaunchTasks() {
		return nil
	}

	provider := this.findSingletonBeamInstance(reflect.TypeFor[messaging.MessagingProvider]())
	fallbackSub := this.findSingletonBeamInstance(reflect.TypeFor[messaging.Subscriber]())

	var subs []messaging.Subscription
	for _, entry := range pending {
		sub, resolveErr := resolveListenerSubscriber(provider, fallbackSub, entry.spec.broker)
		if resolveErr != nil {
			//nolint:errcheck // Best-effort rollback of opened subscriptions on init failure
			_ = closeSubscriptions(subs)
			return resolveErr
		}
		services.Get().Logger.Debug(
			"Registering MessageListener",
			"beam", entry.beamType,
			"method", entry.methodName,
			"topic", entry.spec.topic,
			"broker", entry.spec.broker,
		)
		subscription, subErr := sub.Subscribe(context.Background(), entry.spec.topic, entry.handler, entry.subOpts...)
		if subErr != nil {
			//nolint:errcheck // Best-effort rollback of opened subscriptions on init failure
			_ = closeSubscriptions(subs)
			return subErr
		}
		subs = append(subs, subscription)
	}

	this.runLock.Lock()
	if this.cleanupDone != nil {
		this.runLock.Unlock()
		//nolint:errcheck // Best-effort cleanup of subscriptions opened after teardown began
		_ = closeSubscriptions(subs)
		return NewError("InitializationError", "Container is shut down")
	}
	this.subscriptions = append(this.subscriptions, subs...)
	this.runLock.Unlock()
	return nil
}

func (this *Container) discoverMessageListeners() ([]pendingMessageListener, Error) {
	singleton := BeamScope{}.New().SINGLETON
	ctxType := reflect.TypeFor[context.Context]()
	msgPtrType := reflect.TypeFor[*messaging.Message]()
	errType := reflect.TypeFor[error]()

	marshaler := messaging.DefaultMarshaler()
	if m, ok := this.findSingletonBeamInstance(reflect.TypeFor[messaging.Marshaler]()).(messaging.Marshaler); ok {
		marshaler = m
	}

	var pending []pendingMessageListener

	for _, beam := range this.GetAllBeams() {
		t := beam.Type()
		if this.IsChildBeam(beam) || beam.Scope() != singleton ||
			(t.Kind() != reflect.Struct && (t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct)) ||
			DefaultTypeCache.FindFieldForInterface[Stereotype](t) == nil {
			continue
		}

		for mt := range t.Methods() {
			if mt.Type.NumIn() < 2 {
				continue
			}
			aType, aValue := this.GetMethodAnnotedType(&mt)
			if !aValue.IsValid() {
				continue
			}
			listenerField := DefaultTypeCache.FindFieldWithAnnotation[messaging.MessageListener](aType)
			if listenerField == nil {
				continue
			}

			spec, subOpts, err := parseMessageListenerField(listenerField)
			if err != nil {
				return nil, err
			}

			hasCtx, payloadType, err := validateMessageListenerSignature(&mt, ctxType, errType)
			if err != nil {
				return nil, err
			}

			instance := this.GetBeamDefaultInstance(beam).Get()
			if err := this.InjectMethodAnnotedValue(aValue, instance); err != nil {
				return nil, err
			}

			methodVal := reflect.ValueOf(instance).Method(mt.Index)
			handler := buildMessageListenerHandler(&listenerBinding{
				methodVal:     methodVal,
				aValue:        aValue,
				hasCtx:        hasCtx,
				payloadType:   payloadType,
				msgPtrType:    msgPtrType,
				marshaler:     marshaler,
				listenerLocal: this.listenerLocal,
			})
			pending = append(pending, pendingMessageListener{
				beamType:   beam.Type(),
				methodName: mt.Name,
				spec:       spec,
				subOpts:    subOpts,
				handler:    handler,
			})
		}
	}

	return pending, nil
}

func parseMessageListenerField(field *reflect.StructField) (messageListenerSpec, []messaging.SubscribeOption, Error) {
	vals, err := DefaultTypeCache.ParseField(field)
	if err != nil {
		return messageListenerSpec{}, nil, messaging.NewMessagingError(
			messaging.MessagingConfigErrorName,
			err.Message(),
			"tag", string(field.Tag),
		)
	}

	spec := messageListenerSpec{
		topic:  vals.GetOrDefault("Topic", ""),
		broker: vals.GetOrDefault("Broker", defaultMessageBroker),
		group:  vals.GetOrDefault("Group", ""),
	}
	if spec.broker == "" {
		spec.broker = defaultMessageBroker
	}
	if spec.topic == "" {
		return messageListenerSpec{}, nil, messaging.NewMessagingError(
			messaging.MessagingConfigErrorName,
			"MessageListener requires a non-empty Topic tag",
		)
	}

	if rawBroadcast, ok := vals.Get[string]("Broadcast"); ok && rawBroadcast != "" {
		b, parseErr := strconv.ParseBool(rawBroadcast)
		if parseErr != nil {
			return messageListenerSpec{}, nil, messaging.NewMessagingWrappedError(
				messaging.MessagingConfigErrorName,
				parseErr,
				"tag", "Broadcast",
				"value", rawBroadcast,
			)
		}
		spec.broadcast = b
	}

	var opts []messaging.SubscribeOption
	if spec.broadcast {
		opts = append(opts, messaging.WithBroadcast())
	}
	if spec.group != "" {
		opts = append(opts, messaging.WithConsumerGroup(spec.group))
	}
	if _, optErr := messaging.ApplySubscribeOptions(opts...); optErr != nil {
		return messageListenerSpec{}, nil, optErr
	}
	return spec, opts, nil
}

func validateMessageListenerSignature(
	mt *reflect.Method,
	ctxType reflect.Type,
	errType reflect.Type,
) (bool, reflect.Type, Error) {
	if mt.Type.IsVariadic() {
		return false, nil, messaging.NewMessagingError(
			messaging.MessagingConfigErrorName,
			"MessageListener method cannot be variadic",
			"method", mt.Name,
		)
	}
	if mt.Type.NumOut() > 1 || (mt.Type.NumOut() == 1 && !mt.Type.Out(0).Implements(errType)) {
		return false, nil, messaging.NewMessagingError(
			messaging.MessagingConfigErrorName,
			"MessageListener method must return nothing, error, or Error",
			"method", mt.Name,
		)
	}

	switch mt.Type.NumIn() {
	case 3:
		payloadType := mt.Type.In(2)
		if payloadType == ctxType {
			return false, nil, messaging.NewMessagingError(
				messaging.MessagingConfigErrorName,
				"MessageListener method must accept a message or payload parameter",
				"method", mt.Name,
			)
		}
		return false, payloadType, nil
	case 4:
		if mt.Type.In(2) != ctxType {
			return false, nil, messaging.NewMessagingError(
				messaging.MessagingConfigErrorName,
				"MessageListener method with 3 parameters must have context.Context as the second parameter",
				"method", mt.Name,
			)
		}
		return true, mt.Type.In(3), nil
	default:
		return false, nil, messaging.NewMessagingError(
			messaging.MessagingConfigErrorName,
			"MessageListener method must accept (annotation, [ctx], message/payload)",
			"method", mt.Name,
		)
	}
}

func buildMessageListenerHandler(binding *listenerBinding) messaging.HandlerFunc {
	//nolint:contextcheck // Fallback to background context when caller passes nil
	return func(ctx context.Context, msg *messaging.Message) Error {
		if ctx == nil {
			ctx = context.Background()
		}
		if msg == nil {
			return messaging.NewMessagingError(messaging.MessagingMarshalErrorName, "cannot dispatch nil message to listener")
		}

		var payloadVal reflect.Value
		if binding.payloadType == binding.msgPtrType {
			payloadVal = reflect.ValueOf(msg)
		} else {
			unmarshaled, err := messaging.UnmarshalToReflectType(binding.marshaler, msg.Payload, binding.payloadType)
			if err != nil {
				return err
			}
			payloadVal = unmarshaled
		}

		var args []reflect.Value
		if binding.hasCtx {
			args = []reflect.Value{binding.aValue, reflect.ValueOf(ctx), payloadVal}
		} else {
			args = []reflect.Value{binding.aValue, payloadVal}
		}

		binding.listenerLocal.Set(true)
		defer binding.listenerLocal.Remove()

		return extractListenerError(binding.methodVal.Call(args))
	}
}

func extractListenerError(ret []reflect.Value) Error {
	if len(ret) == 0 {
		return nil
	}
	val := ret[0]
	if val.Kind() == reflect.Interface {
		if val.IsNil() {
			return nil
		}
		raw := val.Interface()
		if utils.IsNil(raw) {
			return messaging.NewMessagingError(
				messaging.MessagingErrorName,
				fmt.Sprintf("MessageListener returned non-nil %s with nil value (%T)", val.Type(), raw),
			)
		}
	} else if utils.IsNil(val.Interface()) {
		return nil
	}
	raw := val.Interface()
	if err, ok := raw.(Error); ok {
		return err
	}
	return NewErrorFrom(raw.(error))
}

func (this *Container) findSingletonBeamInstance(targetType reflect.Type) any {
	beams := this.FindBeams(targetType)
	if len(beams) == 0 {
		return nil
	}
	selected := beams[0]
	if len(beams) > 1 {
		for _, b := range beams {
			if _, ok := b.Attributes()["Primary"]; ok {
				selected = b
				break
			}
		}
	}
	return this.GetBeamDefaultInstance(selected).Get()
}

func resolveListenerSubscriber(provider, fallbackSub any, broker string) (messaging.Subscriber, Error) {
	if p, ok := provider.(messaging.MessagingProvider); ok && p != nil {
		return p.Subscriber(broker)
	}
	if broker == defaultMessageBroker {
		if s, ok := fallbackSub.(messaging.Subscriber); ok && s != nil {
			return s, nil
		}
	}
	return nil, messaging.NewMessagingError(
		messaging.MessagingConfigErrorName,
		"no MessagingProvider or Subscriber Beam available for MessageListener",
		"broker", broker,
	)
}

func (this *Container) closeMessageListeners() Error {
	this.runLock.Lock()
	subs := this.subscriptions
	this.subscriptions = nil
	this.runLock.Unlock()
	return closeSubscriptions(subs)
}

func closeSubscriptions(subs []messaging.Subscription) Error {
	var firstErr Error
	for _, sub := range subs {
		if sub == nil {
			continue
		}
		if err := sub.Close(); err != nil {
			err.LogError()
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}
