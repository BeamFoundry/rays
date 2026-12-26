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
	onSubscribe func()
	onClose     func()
	closedCh    chan struct{}
	subCalls    int
	failAt      int
}

func (c *customSubscriber) Subscribe(_ context.Context, topic string, fn messaging.HandlerFunc, _ ...messaging.SubscribeOption) (messaging.Subscription, Error) {
	c.subCalls++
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
		cases := []any{
			&listenerEmptyTopic{},
			&listenerBadTag{},
			&listenerBadBroadcast{},
			&listenerBroadcastWithGroup{},
			&listenerBadReturn{},
			&listenerCtxOnly{},
			&listenerBadFirstArg{},
			&listenerTooFewArgs{},
			&listenerVariadic{},
			&listenerBadMethodInject{},
		}
		for _, tc := range cases {
			GetContainer().Reset()
			AddBeamFor(tc)
			Expect(GetContainer().Initialize()).To(HaveOccurred())
		}

		// Missing provider/subscriber fails and rolls back already-opened subscriptions
		GetContainer().Reset()
		testListenerCustomSub = &customSubscriber{}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerMultiTopics{})
		Expect(GetContainer().Initialize()).To(HaveOccurred())

		// Subscribe failure on second listener closes first subscription
		GetContainer().Reset()
		testListenerCustomSub = &customSubscriber{
			failAt: 2,
			subErr: messaging.NewMessagingError(messaging.MessagingSubscribeErrorName, "subscribe boom"),
		}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		Expect(GetContainer().Initialize()).To(HaveOccurred())

		// Close error on Shutdown is propagated; also exercise nil ctx & nil msg in handler
		GetContainer().Reset()
		closeErr := messaging.NewMessagingError(messaging.MessagingClosedErrorName, "close boom")
		subCloseErr := &customSubscriber{closeErr: closeErr}
		testListenerCustomSub = subCloseErr
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})
		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(subCloseErr.lastFn(nil, nil)).To(HaveOccurred())
		Expect(GetContainer().Shutdown()).To(Equal(closeErr))

		// Nil subscription returned by custom subscriber is skipped safely on close
		GetContainer().Reset()
		testListenerCustomSub = &customSubscriber{}
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerNilSub{})
		Expect(GetContainer().Initialize()).To(Succeed())
		Expect(GetContainer().Shutdown()).To(Succeed())
	})

	It("rejects late subscription commits after Shutdown starts during Subscribe", func() {
		closedCh := make(chan struct{})
		sub := &customSubscriber{
			closedCh: closedCh,
			onSubscribe: func() {
				// Simulate concurrent Shutdown starting while Subscribe is executing
				Expect(GetContainer().Shutdown()).To(Succeed())
			},
		}
		testListenerCustomSub = sub
		AddBeamFor(&customSubscriberConfig{})
		AddBeamFor(&listenerTwoDefaultTopics{})

		err := GetContainer().Initialize()
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("InitializationError"))
		Eventually(closedCh, time.Second).Should(BeClosed())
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
