package container_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/BeamFoundry/rays/pkg/messaging"
	. "github.com/BeamFoundry/rays/pkg/testing"
)

type listenerPayload struct {
	Name string `json:"name"`
}

type customListenerMarshaler struct {
	called bool
}

func (m *customListenerMarshaler) ContentType() string { return "application/json" }
func (m *customListenerMarshaler) Marshal(v any) ([]byte, Error) {
	return messaging.DefaultMarshaler().Marshal(v)
}

func (m *customListenerMarshaler) Unmarshal(data []byte, dest any) Error {
	m.called = true
	return messaging.DefaultMarshaler().Unmarshal(data, dest)
}

var (
	testListenerFake      *messaging.FakePubSub
	testListenerMarshaler messaging.Marshaler
	testListenerSub1      messaging.Subscriber
	testListenerSub2      messaging.Subscriber
	testListenerCustomSub messaging.Subscriber
)

type messagingProviderBeam struct {
	Configuration
}

func (c *messagingProviderBeam) Provider() messaging.MessagingProvider { return testListenerFake }
func (c *messagingProviderBeam) Marshaler() messaging.Marshaler        { return testListenerMarshaler }

type subscriberOnlyConfig struct {
	Configuration
}

func (c *subscriberOnlyConfig) Sub1(_ struct {
	Qualifier `Name:"sub1"`
},
) messaging.Subscriber {
	return testListenerSub1
}

func (c *subscriberOnlyConfig) Sub2(_ struct {
	Primary
	Qualifier `Name:"sub2"`
},
) messaging.Subscriber {
	return testListenerSub2
}

type validListenerService struct {
	Service
	returnErr     error
	returnRaysErr Error
	rawWithCtx    []string
	rawNoCtx      []string
	typedPtr      []string
	typedVal      []string
	typedNilErr   bool
	plainNilErr   bool
}

func (s *validListenerService) IgnoredZeroArgs()                   {}
func (s *validListenerService) IgnoredNonAnon(_ string)            {}
func (s *validListenerService) IgnoredOtherAnon(_ struct{ x int }) {}

//nolint:revive // context.Context follows Rays method-annotation struct parameter
func (s *validListenerService) OnRawWithCtx(
	_ struct {
		messaging.MessageListener `Topic:"raw.ctx" Broker:"" Broadcast:"true"`
	},
	ctx context.Context,
	msg *messaging.Message,
) Error {
	Expect(ctx).NotTo(BeNil())
	s.rawWithCtx = append(s.rawWithCtx, msg.ID)
	return s.returnRaysErr
}

func (s *validListenerService) OnRawNoCtx(
	_ struct {
		messaging.MessageListener `Topic:"raw.noctx" Group:"g1"`
	},
	msg *messaging.Message,
) error {
	s.rawNoCtx = append(s.rawNoCtx, msg.ID)
	if s.typedNilErr {
		var nilDefault *DefaultError
		return nilDefault
	}
	if s.plainNilErr {
		return nil
	}
	return s.returnErr
}

//nolint:revive // context.Context follows Rays method-annotation struct parameter
func (s *validListenerService) OnTypedPtr(
	_ struct {
		messaging.MessageListener `Topic:"typed.ptr" Broker:"secondary"`
	},
	_ context.Context,
	evt *listenerPayload,
) {
	s.typedPtr = append(s.typedPtr, evt.Name)
}

func (s *validListenerService) OnTypedVal(
	_ struct {
		messaging.MessageListener `Topic:"typed.val"`
	},
	evt listenerPayload,
) *DefaultError {
	s.typedVal = append(s.typedVal, evt.Name)
	return nil
}

type listenerEmptyTopic struct{ Service }

func (s *listenerEmptyTopic) Bad(_ struct{ messaging.MessageListener }, _ *messaging.Message) {}

type listenerBadTag struct{ Service }

func (s *listenerBadTag) Bad(_ struct {
	messaging.MessageListener `Unknown:"x"`
}, _ *messaging.Message) {
}

type listenerBadBroadcast struct{ Service }

func (s *listenerBadBroadcast) Bad(_ struct {
	messaging.MessageListener `Topic:"t" Broadcast:"notabool"`
}, _ *messaging.Message) {
}

type listenerBroadcastWithGroup struct{ Service }

func (s *listenerBroadcastWithGroup) Bad(_ struct {
	messaging.MessageListener `Topic:"t" Broadcast:"true" Group:"g1"`
}, _ *messaging.Message) {
}

type listenerBadReturn struct{ Service }

func (s *listenerBadReturn) Bad(_ struct {
	messaging.MessageListener `Topic:"t"`
}, _ *messaging.Message,
) string {
	return ""
}

type listenerCtxOnly struct{ Service }

//nolint:revive // context.Context follows Rays method-annotation struct parameter
func (s *listenerCtxOnly) Bad(_ struct {
	messaging.MessageListener `Topic:"t"`
}, _ context.Context,
) {
}

type listenerBadFirstArg struct{ Service }

func (s *listenerBadFirstArg) Bad(_ struct {
	messaging.MessageListener `Topic:"t"`
}, _ string, _ *messaging.Message) {
}

type listenerTooFewArgs struct{ Service }

func (s *listenerTooFewArgs) Bad(_ struct {
	messaging.MessageListener `Topic:"t"`
}) {
}

type listenerVariadic struct{ Service }

func (s *listenerVariadic) Bad(_ struct {
	messaging.MessageListener `Topic:"t"`
}, _ ...listenerPayload,
) {
}

type missingListenerDep struct {
	Component
}

type listenerBadMethodInject struct{ Service }

func (s *listenerBadMethodInject) Bad(_ struct {
	messaging.MessageListener `Topic:"t"`
	dep                       *missingListenerDep `@:"Inject"`
}, _ *messaging.Message) {
}

type ambiguousProviderConfig struct {
	Configuration
}

func (c *ambiguousProviderConfig) P1(_ struct {
	Qualifier `Name:"p1"`
},
) messaging.MessagingProvider {
	return testListenerFake
}

func (c *ambiguousProviderConfig) P2(_ struct {
	Qualifier `Name:"p2"`
},
) messaging.MessagingProvider {
	return testListenerFake
}

type duplicatePrimaryProviderConfig struct {
	Configuration
}

func (c *duplicatePrimaryProviderConfig) P1(_ struct {
	Primary
	Qualifier `Name:"p1"`
},
) messaging.MessagingProvider {
	return testListenerFake
}

func (c *duplicatePrimaryProviderConfig) P2(_ struct {
	Primary
	Qualifier `Name:"p2"`
},
) messaging.MessagingProvider {
	return testListenerFake
}

type ambiguousSubscriberConfig struct {
	Configuration
}

func (c *ambiguousSubscriberConfig) S1(_ struct {
	Qualifier `Name:"s1"`
},
) messaging.Subscriber {
	return testListenerSub1
}

func (c *ambiguousSubscriberConfig) S2(_ struct {
	Qualifier `Name:"s2"`
},
) messaging.Subscriber {
	return testListenerSub2
}

type ambiguousMarshalerConfig struct {
	Configuration
}

func (c *ambiguousMarshalerConfig) M1(_ struct {
	Qualifier `Name:"m1"`
},
) messaging.Marshaler {
	return messaging.DefaultMarshaler()
}

func (c *ambiguousMarshalerConfig) M2(_ struct {
	Qualifier `Name:"m2"`
},
) messaging.Marshaler {
	return messaging.DefaultMarshaler()
}

type shutdownMarshaler struct {
	called atomic.Bool
}

func (m *shutdownMarshaler) ContentType() string { return "application/json" }
func (m *shutdownMarshaler) Marshal(v any) ([]byte, Error) {
	return messaging.DefaultMarshaler().Marshal(v)
}

func (m *shutdownMarshaler) Unmarshal(data []byte, dest any) Error {
	m.called.Store(true)
	if err := GetContainer().Shutdown(); err != nil {
		return err
	}
	return messaging.DefaultMarshaler().Unmarshal(data, dest)
}

type typedListenerForDecodeShutdown struct {
	Service
	received atomic.Bool
}

func (s *typedListenerForDecodeShutdown) OnEvent(_ struct {
	messaging.MessageListener `Topic:"decode.shutdown"`
}, _ *listenerPayload,
) {
	s.received.Store(true)
}

type shutdownMarshalerConfig struct {
	Configuration
}

func (c *shutdownMarshalerConfig) Subscriber() messaging.Subscriber { return testListenerCustomSub }
func (c *shutdownMarshalerConfig) Marshaler() messaging.Marshaler   { return testListenerMarshaler }

type countingTwoListeners struct {
	Service
	calls atomic.Int32
}

func (s *countingTwoListeners) A(_ struct {
	messaging.MessageListener `Topic:"t1"`
}, _ *messaging.Message,
) {
	s.calls.Add(1)
}

func (s *countingTwoListeners) B(_ struct {
	messaging.MessageListener `Topic:"t2"`
}, _ *messaging.Message,
) {
	s.calls.Add(1)
}

type listenerCallingReset struct {
	Service
	called atomic.Bool
}

func (s *listenerCallingReset) OnResetMsg(_ struct {
	messaging.MessageListener `Topic:"reset.now"`
}, _ *messaging.Message,
) {
	s.called.Store(true)
	GetContainer().Reset()
}

type nestedListenerShutdownService struct {
	Service
	pub         messaging.Publisher
	innerCalled atomic.Bool
	outerCalled atomic.Bool
}

func (s *nestedListenerShutdownService) OnOuter(_ struct {
	messaging.MessageListener `Topic:"nested.outer"`
}, msg *messaging.Message,
) Error {
	s.outerCalled.Store(true)
	if err := s.pub.Publish(context.Background(), "nested.inner", messaging.NewMessage(msg.ID+"-inner", nil)); err != nil {
		return err
	}
	return GetContainer().Shutdown()
}

func (s *nestedListenerShutdownService) OnInner(_ struct {
	messaging.MessageListener `Topic:"nested.inner"`
}, _ *messaging.Message,
) {
	s.innerCalled.Store(true)
}

type providerWithAmbiguousSubsConfig struct {
	Configuration
}

func (c *providerWithAmbiguousSubsConfig) Provider() messaging.MessagingProvider {
	return testListenerFake
}

func (c *providerWithAmbiguousSubsConfig) S1(_ struct {
	Qualifier `Name:"s1"`
},
) messaging.Subscriber {
	return testListenerSub1
}

func (c *providerWithAmbiguousSubsConfig) S2(_ struct {
	Qualifier `Name:"s2"`
},
) messaging.Subscriber {
	return testListenerSub2
}

type bootOrderTaskService struct {
	Service
	sub       *customSubscriber
	subAtBoot atomic.Int64
}

func (s *bootOrderTaskService) Init(_ struct{ InitializingTask }) Error {
	s.subAtBoot.Store(int64(s.sub.subCalls))
	return nil
}

type listenerMultiTopics struct{ Service }

func (s *listenerMultiTopics) A(_ struct {
	messaging.MessageListener `Topic:"t1"`
}, _ *messaging.Message) {
}

func (s *listenerMultiTopics) B(_ struct {
	messaging.MessageListener `Topic:"t2" Broker:"missing"`
}, _ *messaging.Message) {
}

type listenerTwoDefaultTopics struct{ Service }

func (s *listenerTwoDefaultTopics) A(_ struct {
	messaging.MessageListener `Topic:"t1"`
}, _ *messaging.Message) {
}

func (s *listenerTwoDefaultTopics) B(_ struct {
	messaging.MessageListener `Topic:"t2"`
}, _ *messaging.Message) {
}

type closeFailSubscription struct {
	err     Error
	closed  chan struct{}
	onClose func()
	topic   string
}

func (s *closeFailSubscription) Topic() string { return s.topic }
func (s *closeFailSubscription) Close() Error {
	if s.onClose != nil {
		s.onClose()
	}
	if s.closed != nil {
		select {
		case <-s.closed:
		default:
			close(s.closed)
		}
	}
	return s.err
}

type customSubscriber struct {
	subErr      Error
	closeErr    Error
	lastFn      messaging.HandlerFunc
	lastCtxErr  func() error
	onSubscribe func()
	onClose     func()
	closedCh    chan struct{}
	subCalls    int
	failAt      int
}

func (c *customSubscriber) Subscribe(ctx context.Context, topic string, fn messaging.HandlerFunc, _ ...messaging.SubscribeOption) (messaging.Subscription, Error) {
	c.subCalls++
	c.lastCtxErr = ctx.Err
	c.lastFn = fn
	if c.onSubscribe != nil {
		c.onSubscribe()
	}
	if c.failAt > 0 && c.subCalls == c.failAt {
		return nil, c.subErr
	}
	if topic == "nilsub" {
		//nolint:nilnil // Intentionally returning nil subscription with nil error to test defensive close guard
		return nil, nil
	}
	return &closeFailSubscription{topic: topic, err: c.closeErr, closed: c.closedCh, onClose: c.onClose}, nil
}

func (c *customSubscriber) Close() Error { return nil }

type customSubscriberConfig struct {
	Configuration
}

func (c *customSubscriberConfig) Sub() messaging.Subscriber { return testListenerCustomSub }

type listenerNilSub struct{ Service }

func (s *listenerNilSub) A(_ struct {
	messaging.MessageListener `Topic:"nilsub"`
}, _ *messaging.Message) {
}

type listenerCallingShutdown struct {
	Service
}

func (s *listenerCallingShutdown) OnShutdownMsg(_ struct {
	messaging.MessageListener `Topic:"shutdown.now"`
}, _ *messaging.Message,
) {
	Expect(GetContainer().Shutdown()).To(Succeed())
}

type listenerRunApp struct {
	Application
	ready chan struct{}
	stop  chan struct{}
}

func (a *listenerRunApp) Run(wg *sync.WaitGroup) {
	wg.Go(func() {
		close(a.ready)
		<-a.stop
	})
}

func (a *listenerRunApp) PreDestroy() Error {
	select {
	case <-a.stop:
	default:
		close(a.stop)
	}
	return nil
}

var _ = Describe("Container MessageListener", func() {
	It("discovers, subscribes, dispatches raw and typed listeners, and closes on Shutdown", func() {
		primary := messaging.NewFakePubSub()
		secondary := messaging.NewFakePubSub()
		primary.RegisterBroker("secondary", secondary)
		marshaler := &customListenerMarshaler{}

		testListenerFake = primary
		testListenerMarshaler = marshaler
		AddBeamFor(&messagingProviderBeam{})
		svc := &validListenerService{}
		AddBeamFor(svc)
		Expect(GetContainer().Initialize()).To(Succeed())

		Expect(primary.Publish(context.Background(), "raw.ctx", messaging.NewMessage("m1", []byte("a")))).To(Succeed())
		Expect(svc.rawWithCtx).To(Equal([]string{"m1"}))

		svc.plainNilErr = true
		Expect(primary.Publish(context.Background(), "raw.noctx", messaging.NewMessage("m2", []byte("b")))).To(Succeed())
		Expect(svc.rawNoCtx).To(Equal([]string{"m2"}))
		Expect(primary.AckCount()).To(Equal(2))

		// Standard Go error, Rays Error, and typed-nil Error handling
		svc.plainNilErr = false
		svc.returnErr = errors.New("plain failure")
		Expect(primary.Publish(context.Background(), "raw.noctx", messaging.NewMessage("m3", []byte("c")))).To(Succeed())
		Expect(primary.NackCount()).To(Equal(1))

		svc.returnErr = nil
		svc.typedNilErr = true
		Expect(primary.Publish(context.Background(), "raw.noctx", messaging.NewMessage("m4", []byte("d")))).To(Succeed())
		Expect(primary.NackCount()).To(Equal(2))
		svc.typedNilErr = false

		svc.returnRaysErr = NewError("CustomErr", "rays failure")
		Expect(primary.Publish(context.Background(), "raw.ctx", messaging.NewMessage("m5", []byte("e")))).To(Succeed())
		Expect(primary.NackCount()).To(Equal(3))
		svc.returnRaysErr = nil

		// Typed pointer on secondary broker & typed value on primary broker
		Expect(messaging.PublishTyped(context.Background(), secondary, nil, "typed.ptr", &listenerPayload{Name: "alice"})).To(Succeed())
		Expect(svc.typedPtr).To(Equal([]string{"alice"}))
		Expect(marshaler.called).To(BeTrue())

		Expect(messaging.PublishTyped(context.Background(), primary, nil, "typed.val", listenerPayload{Name: "bob"})).To(Succeed())
		Expect(svc.typedVal).To(Equal([]string{"bob"}))

		// Invalid JSON payload causes Nack without crashing
		Expect(primary.Publish(context.Background(), "typed.val", messaging.NewMessage("bad", []byte("{invalid")))).To(Succeed())
		Expect(primary.NackCount()).To(Equal(4))

		// Shutdown closes subscriptions so subsequent publishes are not delivered
		Expect(GetContainer().Shutdown()).To(Succeed())
		Expect(primary.Publish(context.Background(), "raw.ctx", messaging.NewMessage("m6", []byte("after")))).To(Succeed())
		Expect(svc.rawWithCtx).To(Equal([]string{"m1", "m5"}))
	})

	It("falls back to Primary Subscriber Beam when no MessagingProvider is registered", func() {
		sub1 := messaging.NewFakePubSub()
		sub2 := messaging.NewFakePubSub()
		testListenerSub1 = sub1
		testListenerSub2 = sub2
		AddBeamFor(&subscriberOnlyConfig{})
		svc := &listenerTwoDefaultTopics{}
		AddBeamFor(svc)

		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(sub2.Publish(context.Background(), "t1", messaging.NewMessage("1", nil))).To(Succeed())
		Expect(sub2.AckCount()).To(Equal(1))
		Expect(sub1.AckCount()).To(Equal(0))
	})

	It("skips subscribing when rays.scheduler.init.exitAfter is true", func() {
		Expect(GetContainer().LoadConfigAt(map[string]any{"exitAfter": true}, "rays.scheduler.init")).To(Succeed())
		AddBeamFor(&listenerTwoDefaultTopics{})
		// Succeeds even without a MessagingProvider because exitAfter skips subscribing
		Expect(GetContainer().Initialize()).To(Succeed())
	})

	It("validates MessageListener tags, signatures, injection, provider resolution, and subscription failures", func() {
		cases := []struct {
			beam   any
			substr string
		}{
			{&listenerEmptyTopic{}, "MessageListener requires a non-empty Topic tag"},
			{&listenerBadTag{}, "Unsupported struct tag on annotation"},
			{&listenerBadBroadcast{}, "invalid syntax"},
			{&listenerBroadcastWithGroup{}, "cannot combine BROADCAST delivery mode"},
			{&listenerBadReturn{}, "MessageListener method must return nothing, error, or Error"},
			{&listenerCtxOnly{}, "MessageListener method must accept a message or payload parameter"},
			{&listenerBadFirstArg{}, "MessageListener method with 3 parameters must have context.Context"},
			{&listenerTooFewArgs{}, "MessageListener method must accept (annotation, [ctx], message/payload)"},
			{&listenerVariadic{}, "MessageListener method cannot be variadic"},
			{&listenerBadMethodInject{}, "Not enough candidates"},
		}
		for _, tc := range cases {
			GetContainer().Reset()
			testListenerCustomSub = &customSubscriber{}
			AddBeamFor(&customSubscriberConfig{})
			AddBeamFor(tc.beam)
			err := GetContainer().Initialize()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(tc.substr))
		}

		// Missing broker fails during preparation before any subscription is opened
		GetContainer().Reset()
		var missingCloseCount atomic.Int32
		missingSub := &customSubscriber{
			onClose: func() { missingCloseCount.Add(1) },
		}
		testListenerCustomSub = missingSub
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerMultiTopics{})
		Expect(GetContainer().Initialize()).To(HaveOccurred())
		Expect(missingSub.subCalls).To(Equal(0))
		Expect(missingCloseCount.Load()).To(Equal(int32(0)))

		// Subscribe failure on second listener closes the first opened subscription before Reset
		GetContainer().Reset()
		var rollbackCloseCount atomic.Int32
		failSub := &customSubscriber{
			failAt:  2,
			subErr:  messaging.NewMessagingError(messaging.MessagingSubscribeErrorName, "subscribe boom"),
			onClose: func() { rollbackCloseCount.Add(1) },
		}
		testListenerCustomSub = failSub
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		Expect(GetContainer().Initialize()).To(HaveOccurred())
		Expect(failSub.subCalls).To(Equal(2))
		Expect(rollbackCloseCount.Load()).To(Equal(int32(1)))

		// Close error on Shutdown is propagated; post-shutdown callbacks are rejected with MessagingClosedError
		GetContainer().Reset()
		closeErr := messaging.NewMessagingError(messaging.MessagingClosedErrorName, "close boom")
		subCloseErr := &customSubscriber{closeErr: closeErr}
		testListenerCustomSub = subCloseErr
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(subCloseErr.lastFn(nil, nil)).To(HaveOccurred())
		Expect(GetContainer().Shutdown()).To(Equal(closeErr))
		lateErr := subCloseErr.lastFn(context.Background(), messaging.NewMessage("late", nil))
		Expect(lateErr).To(HaveOccurred())
		Expect(lateErr.Name()).To(Equal(messaging.MessagingClosedErrorName))

		// Nil subscription returned by custom subscriber is skipped safely on close
		GetContainer().Reset()
		testListenerCustomSub = &customSubscriber{}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerNilSub{})
		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(GetContainer().Shutdown()).To(Succeed())
	})

	It("rejects ambiguous MessagingProvider, Subscriber, and Marshaler beans", func() {
		testListenerFake = messaging.NewFakePubSub()
		testListenerSub1 = messaging.NewFakePubSub()
		testListenerSub2 = messaging.NewFakePubSub()

		// Multiple MessagingProviders without Primary
		AddBeamFor(&ambiguousProviderConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal(messaging.MessagingConfigErrorName))

		// Multiple Primary MessagingProviders
		GetContainer().Reset()
		AddBeamFor(&duplicatePrimaryProviderConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		err = GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal(messaging.MessagingConfigErrorName))

		// Multiple Subscribers without Primary
		GetContainer().Reset()
		AddBeamFor(&ambiguousSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		err = GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal(messaging.MessagingConfigErrorName))

		// Multiple Marshalers without Primary
		GetContainer().Reset()
		testListenerCustomSub = &customSubscriber{}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&ambiguousMarshalerConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		err = GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal(messaging.MessagingConfigErrorName))

		// Single MessagingProvider succeeds even when multiple non-primary Subscriber beams exist
		GetContainer().Reset()
		AddBeamFor(&providerWithAmbiguousSubsConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(GetContainer().Shutdown()).To(Succeed())
	})

	It("keeps handlers from a prior container lifecycle permanently invalid after Reset and re-Initialize", func() {
		closeErr := messaging.NewMessagingError(messaging.MessagingClosedErrorName, "close failed")
		sub1 := &customSubscriber{closeErr: closeErr}
		testListenerCustomSub = sub1
		oldSvc := &listenerCallingReset{}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(oldSvc)
		Expect(GetContainer().Initialize()).To(Succeed())
		retainedHandler := sub1.lastFn
		Expect(GetContainer().Shutdown()).To(Equal(closeErr))

		// Reset clears listenersClosed and starts a new lifecycle generation
		GetContainer().Reset()
		sub2 := &customSubscriber{}
		testListenerCustomSub = sub2
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		Expect(GetContainer().Initialize()).To(Succeed())

		// Retained handler from the previous lifecycle must stay rejected and never touch oldSvc
		staleErr := retainedHandler(context.Background(), messaging.NewMessage("stale", nil))
		Expect(staleErr).To(HaveOccurred())
		Expect(staleErr.Name()).To(Equal(messaging.MessagingClosedErrorName))
		Expect(oldSvc.called.Load()).To(BeFalse())
		Expect(GetContainer().Shutdown()).To(Succeed())
	})

	It("preserves listenerLocal across nested synchronous listener callbacks without deadlocking Shutdown", func() {
		fake := messaging.NewFakePubSub()
		testListenerFake = fake
		testListenerMarshaler = messaging.DefaultMarshaler()
		nestedSvc := &nestedListenerShutdownService{pub: fake}
		AddBeamFor(&messagingProviderBeam{})
		AddBeamFor(nestedSvc)
		Expect(GetContainer().Initialize()).To(Succeed())

		done := make(chan Error, 1)
		go func() {
			done <- fake.Publish(context.Background(), "nested.outer", messaging.NewMessage("n1", nil))
		}()
		Eventually(done, 2*time.Second).Should(Receive(BeNil()))
		Expect(nestedSvc.outerCalled.Load()).To(BeTrue())
		Expect(nestedSvc.innerCalled.Load()).To(BeTrue())
		Expect(GetContainer().Shutdown()).To(Succeed())
	})

	It("marks listenerLocal before payload decoding so Shutdown inside a Marshaler cannot deadlock", func() {
		var handlerExited atomic.Bool
		handlerDone := make(chan struct{})
		subClosed := make(chan struct{})
		sub := &customSubscriber{
			closedCh: subClosed,
			onClose: func() {
				<-handlerDone
				Expect(handlerExited.Load()).To(BeTrue())
			},
		}
		marshaler := &shutdownMarshaler{}
		svc := &typedListenerForDecodeShutdown{}
		testListenerCustomSub = sub
		testListenerMarshaler = marshaler
		AddBeamFor(&shutdownMarshalerConfig{})
		AddBeamFor(svc)
		Expect(GetContainer().Initialize()).To(Succeed())

		go func() {
			defer GinkgoRecover()
			defer func() {
				handlerExited.Store(true)
				close(handlerDone)
			}()
			Expect(sub.lastFn(context.Background(), messaging.NewMessage("d1", []byte(`{"name":"ok"}`)))).To(Succeed())
		}()
		Eventually(subClosed, 2*time.Second).Should(BeClosed())
		Expect(marshaler.called.Load()).To(BeTrue())
		Expect(svc.received.Load()).To(BeTrue())
		Expect(GetContainer().Shutdown()).To(Succeed())
	})

	It("rejects premature deliveries on earlier listeners until all MessageListener subscriptions succeed", func() {
		var earlyErr Error
		var firstHandler messaging.HandlerFunc
		var subCount int
		sub := &customSubscriber{
			failAt: 2,
			subErr: messaging.NewMessagingError(messaging.MessagingSubscribeErrorName, "second subscribe failed"),
		}
		sub.onSubscribe = func() {
			subCount++
			if subCount == 1 {
				firstHandler = sub.lastFn
				return
			}
			// Simulate broker delivering to the first listener while the second Subscribe is still failing
			earlyErr = firstHandler(context.Background(), messaging.NewMessage("early", nil))
		}
		svc := &countingTwoListeners{}
		testListenerCustomSub = sub
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(svc)

		Expect(GetContainer().Initialize()).To(HaveOccurred())
		Expect(earlyErr).To(HaveOccurred())
		Expect(earlyErr.Name()).To(Equal(messaging.MessagingClosedErrorName))
		Expect(svc.calls.Load()).To(Equal(int32(0)))
	})

	It("starts MessageListener subscriptions strictly after InitializingTask boot tasks complete", func() {
		sub := &customSubscriber{}
		testListenerCustomSub = sub
		bootSvc := &bootOrderTaskService{sub: sub}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		AddBeamFor(bootSvc)

		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(sub.lastCtxErr()).To(Succeed())
		Expect(bootSvc.subAtBoot.Load()).To(Equal(int64(0)))
		Expect(sub.subCalls).To(Equal(2))
		Expect(GetContainer().Shutdown()).To(Succeed())
		Expect(sub.lastCtxErr()).To(Equal(context.Canceled))

		// Reset also cancels the active subscription context when Shutdown was not called directly
		GetContainer().Reset()
		subReset := &customSubscriber{}
		testListenerCustomSub = subReset
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(subReset.lastCtxErr()).To(Succeed())
		GetContainer().Reset()
		Expect(subReset.lastCtxErr()).To(Equal(context.Canceled))
	})

	It("rejects late subscription commits after Shutdown starts during Subscribe and closes every opened subscription", func() {
		// Case 1: Shutdown starts during 1st Subscribe -> subCtx is canceled, 1st closed, 2nd never subscribed
		var closeCount1 atomic.Int32
		var sub1 *customSubscriber
		sub1 = &customSubscriber{
			onSubscribe: func() {
				Expect(GetContainer().Shutdown()).To(Succeed())
				Expect(sub1.lastCtxErr()).To(Equal(context.Canceled))
			},
			onClose: func() { closeCount1.Add(1) },
		}
		testListenerCustomSub = sub1
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})

		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("InitializationError"))
		Expect(sub1.subCalls).To(Equal(1))
		Expect(closeCount1.Load()).To(Equal(int32(1)))

		// Case 2: Shutdown starts during 2nd Subscribe -> 1st (already owned by container) AND 2nd both close
		GetContainer().Reset()
		var closeCount2 atomic.Int32
		var calls int
		sub2 := &customSubscriber{
			onSubscribe: func() {
				calls++
				if calls == 2 {
					Expect(GetContainer().Shutdown()).To(Succeed())
				}
			},
			onClose: func() { closeCount2.Add(1) },
		}
		testListenerCustomSub = sub2
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})

		err = GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("InitializationError"))
		Expect(sub2.subCalls).To(Equal(2))
		Expect(closeCount2.Load()).To(Equal(int32(2)))

		// Case 3: Shutdown starts before 1st Subscribe (via cleanupDone already set) -> 0 subscriptions opened
		GetContainer().Reset()
		sub3 := &customSubscriber{}
		testListenerCustomSub = sub3
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		Expect(GetContainer().Shutdown()).To(Succeed())
		// Shutdown before Initialize sets cleanupDone; startMessageListeners sees cleanupDone != nil before Subscribe
		Expect(GetContainer().LoadConfigAt(map[string]any{"enabled": false}, "rays.scheduler.init")).To(Succeed())
		err = GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("InitializationError"))
		Expect(sub3.subCalls).To(Equal(0))
	})

	It("ignores Container.Reset() called from inside a MessageListener callback without deadlocking", func() {
		sub := &customSubscriber{}
		testListenerCustomSub = sub
		resetSvc := &listenerCallingReset{}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(resetSvc)
		Expect(GetContainer().Initialize()).To(Succeed())

		Expect(sub.lastFn(context.Background(), messaging.NewMessage("r1", nil))).To(Succeed())
		Expect(resetSvc.called.Load()).To(BeTrue())
		Expect(GetContainer().Shutdown()).To(Succeed())
	})

	It("does not deadlock when a MessageListener calls Container.Shutdown and Close waits for active handlers", func() {
		// 1. Direct teardown (Initialize without Run)
		var handlerExited atomic.Bool
		handlerDone := make(chan struct{})
		subClosed := make(chan struct{})
		sub := &customSubscriber{
			closedCh: subClosed,
			onClose: func() {
				// Mirror RouterSubscription.Close(): wait for the active handler goroutine to return
				<-handlerDone
				Expect(handlerExited.Load()).To(BeTrue())
			},
		}
		testListenerCustomSub = sub
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerCallingShutdown{})
		Expect(GetContainer().Initialize()).To(Succeed())

		go func() {
			defer GinkgoRecover()
			defer func() {
				handlerExited.Store(true)
				close(handlerDone)
			}()
			Expect(sub.lastFn(context.Background(), messaging.NewMessage("s1", nil))).To(Succeed())
		}()
		Eventually(subClosed, 2*time.Second).Should(BeClosed())
		Expect(GetContainer().Shutdown()).To(Succeed())

		// 2. Active Container.Run() teardown
		GetContainer().Reset()
		handlerExited.Store(false)
		handlerDone2 := make(chan struct{})
		subClosed2 := make(chan struct{})
		sub2 := &customSubscriber{
			closedCh: subClosed2,
			onClose: func() {
				<-handlerDone2
				Expect(handlerExited.Load()).To(BeTrue())
			},
		}
		testListenerCustomSub = sub2
		app := &listenerRunApp{ready: make(chan struct{}), stop: make(chan struct{})}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerCallingShutdown{})
		AddBeamFor(app)
		Expect(GetContainer().Initialize()).To(Succeed())

		runDone := make(chan struct{})
		go func() {
			GetContainer().Run()
			close(runDone)
		}()
		Eventually(app.ready, 2*time.Second).Should(BeClosed())

		go func() {
			defer GinkgoRecover()
			defer func() {
				handlerExited.Store(true)
				close(handlerDone2)
			}()
			Expect(sub2.lastFn(context.Background(), messaging.NewMessage("s2", nil))).To(Succeed())
		}()
		Eventually(subClosed2, 2*time.Second).Should(BeClosed())
		Eventually(runDone, 2*time.Second).Should(BeClosed())
	})
})
