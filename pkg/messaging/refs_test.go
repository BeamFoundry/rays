package messaging_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	_ "github.com/BeamFoundry/rays"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/BeamFoundry/rays/pkg/messaging"
	. "github.com/BeamFoundry/rays/pkg/testing"
)

type refTestService struct {
	Service
	messaging.MessagingRefs
	rawBus      messaging.PubSubRef    `@:"Broker{secondary}"`
	defaultBus  messaging.PubSubRef    `@:"Broker"`
	pub         messaging.PublisherRef `@:"Broker{name=default}"`
	ignoredTag  messaging.PubSubRef    `@:"Other{foo}"`
	untagged    messaging.PubSubRef
	sub         messaging.SubscriberRef          `@:"Broker{default}"`
	NonRefField string                           `@:"Broker{default}"`
	orders      messaging.TopicRef[*sampleEvent] `@:"Topic{name=orders.created,broker=default,afterCommit=true}"`
	shorthand   messaging.TopicRef[sampleEvent]  `@:"Topic{notifications}"`
	fieldNamed  messaging.TopicRef[string]       `@:"Topic"`
}

var (
	testRefFake      *messaging.FakePubSub
	testRefMarshaler messaging.Marshaler
)

type testProviderConfig struct {
	Configuration
}

func (c *testProviderConfig) Provider() messaging.MessagingProvider { return testRefFake }
func (c *testProviderConfig) PubSub(_ struct{ Primary }) messaging.PubSub {
	return testRefFake
}
func (c *testProviderConfig) Marshaler() messaging.Marshaler { return testRefMarshaler }

var _ = Describe("MessagingRefs", func() {
	It("binds PubSubRef, PublisherRef, SubscriberRef, and TopicRef via InnerBeamPostConstruct", func() {
		primary := messaging.NewFakePubSub()
		secondary := messaging.NewFakePubSub()
		primary.RegisterBroker("secondary", secondary)

		testRefFake = primary
		testRefMarshaler = messaging.DefaultMarshaler()
		GetContainer().EnableScanning()

		AddBeamFor(&testProviderConfig{})
		AddBeamFor(&refTestService{})
		Expect(GetContainer().Initialize()).To(Succeed())

		txMgr := GetBeamDefaultInstance[TransactionManager]()
		svc := GetBeamDefaultInstance[*refTestService]()
		Expect(svc.rawBus.PubSub()).To(BeIdenticalTo(secondary))
		Expect(svc.rawBus.Publisher()).To(BeIdenticalTo(secondary))
		Expect(svc.rawBus.Subscriber()).To(BeIdenticalTo(secondary))
		Expect(svc.defaultBus.PubSub()).To(BeIdenticalTo(primary))
		Expect(svc.pub.Publisher()).To(BeIdenticalTo(primary))
		Expect(svc.sub.Subscriber()).To(BeIdenticalTo(primary))
		Expect(svc.orders.Topic()).To(Equal("orders.created"))
		Expect(svc.shorthand.Topic()).To(Equal("notifications"))
		Expect(svc.fieldNamed.Topic()).To(Equal("fieldNamed"))
		Expect(svc.ignoredTag.PubSub()).To(BeNil())
		Expect(svc.untagged.PubSub()).To(BeNil())

		// Subscribe and publish via refs
		var rawReceived []*messaging.Message
		_, err := svc.rawBus.Subscribe(context.Background(), "raw.topic", func(_ context.Context, m *messaging.Message) Error {
			rawReceived = append(rawReceived, m)
			return nil
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(svc.rawBus.Publish(context.Background(), "raw.topic", messaging.NewMessage("1", []byte("hi")))).To(Succeed())
		Expect(rawReceived).To(HaveLen(1))

		// PublisherRef + SubscriberRef + AfterCommit batch
		var subReceived []string
		_, err = svc.sub.Subscribe(context.Background(), "batch.topic", func(_ context.Context, m *messaging.Message) Error {
			subReceived = append(subReceived, m.ID)
			return nil
		})
		Expect(err).NotTo(HaveOccurred())

		Expect(svc.pub.Publish(context.Background(), "batch.topic", messaging.NewMessage("p1", []byte("a")))).To(Succeed())
		Expect(svc.pub.PublishBatch(context.Background(), "batch.topic", []*messaging.Message{
			messaging.NewMessage("p2", []byte("b")),
		})).To(Succeed())
		Expect(subReceived).To(Equal([]string{"p1", "p2"}))

		Expect(txMgr.Transactional(func() Error {
			callerMeta := messaging.Metadata{"snap": "before", "existing": "from-opt"}
			msg3 := messaging.NewMessage("p3", []byte("c"))
			msg3.Metadata.Set("existing", "from-msg")
			Expect(svc.pub.PublishBatch(context.Background(), "batch.topic", []*messaging.Message{msg3},
				messaging.WithAfterCommit(),
				messaging.WithMetadataMap(callerMeta),
				messaging.WithMarshaler(messaging.DefaultMarshaler()),
			)).To(Succeed())
			// Mutate caller-owned metadata map after PublishBatch returns and before commit
			callerMeta["snap"] = "mutated-after"
			Expect(subReceived).To(Equal([]string{"p1", "p2"}))
			return nil
		})).To(Succeed())
		Expect(subReceived).To(Equal([]string{"p1", "p2", "p3"}))
		batchMsgs := primary.Published("batch.topic")
		Expect(batchMsgs[len(batchMsgs)-1].Metadata.Get("snap")).To(Equal("before"))
		Expect(batchMsgs[len(batchMsgs)-1].Metadata.Get("existing")).To(Equal("from-msg"))

		// Upfront validation before AfterCommit queueing and publisher capture across rebind
		Expect(txMgr.Transactional(func() Error {
			Expect(svc.pub.Publish(context.Background(), "", messaging.NewMessage("e1", nil), messaging.WithAfterCommit())).To(HaveOccurred())
			Expect(svc.pub.Publish(context.Background(), "batch.topic", nil, messaging.WithAfterCommit())).To(HaveOccurred())
			Expect(svc.pub.PublishBatch(context.Background(), "", []*messaging.Message{messaging.NewMessage("e2", nil)}, messaging.WithAfterCommit())).To(HaveOccurred())
			Expect(svc.pub.PublishBatch(context.Background(), "batch.topic", []*messaging.Message{nil}, messaging.WithAfterCommit())).To(HaveOccurred())
			return nil
		})).To(Succeed())

		type rebindHost struct {
			pub messaging.PublisherRef `@:"Broker{default}"`
		}
		origPub := messaging.NewFakePubSub()
		replacementPub := messaging.NewFakePubSub()
		rh := &rebindHost{}
		Expect(messaging.BindMessagingRefs(rh, &messaging.RefBindings{Publisher: origPub, TxManager: txMgr})).To(Succeed())
		Expect(txMgr.Transactional(func() Error {
			Expect(rh.pub.PublishBatch(context.Background(), "rebind.topic", []*messaging.Message{
				messaging.NewMessage("rb1", []byte("orig")),
			}, messaging.WithAfterCommit())).To(Succeed())
			Expect(messaging.BindMessagingRefs(rh, &messaging.RefBindings{Publisher: replacementPub, TxManager: txMgr})).To(Succeed())
			return nil
		})).To(Succeed())
		Expect(origPub.Published("rebind.topic")).To(HaveLen(1))
		Expect(replacementPub.Published("rebind.topic")).To(BeEmpty())

		// PublisherRef and TopicRef AfterCommit publishes queued before FakePubSub.Reset stay undelivered
		resetFake := messaging.NewFakePubSub()
		type resetRefHost struct {
			pub   messaging.PublisherRef          `@:"Broker{default}"`
			topic messaging.TopicRef[sampleEvent] `@:"Topic{name=reset.topic,afterCommit=true}"`
		}
		resetHost := &resetRefHost{}
		Expect(messaging.BindMessagingRefs(resetHost, &messaging.RefBindings{
			PubSub:    resetFake,
			TxManager: txMgr,
		})).To(Succeed())
		var postResetBatchCalled, postResetTopicCalled bool
		Expect(txMgr.Transactional(func() Error {
			Expect(resetHost.pub.PublishBatch(context.Background(), "reset.batch", []*messaging.Message{
				messaging.NewMessage("rb-stale", nil),
			}, messaging.WithAfterCommit())).To(Succeed())
			Expect(resetHost.topic.Publish(context.Background(), sampleEvent{OrderID: "stale"})).To(Succeed())
			resetFake.Reset()
			_, subErr := resetFake.Subscribe(context.Background(), "reset.batch", func(_ context.Context, _ *messaging.Message) Error {
				postResetBatchCalled = true
				return nil
			})
			Expect(subErr).NotTo(HaveOccurred())
			_, subErr = resetFake.Subscribe(context.Background(), "reset.topic", func(_ context.Context, _ *messaging.Message) Error {
				postResetTopicCalled = true
				return nil
			})
			Expect(subErr).NotTo(HaveOccurred())
			return nil
		})).To(Succeed())
		Expect(postResetBatchCalled).To(BeFalse())
		Expect(postResetTopicCalled).To(BeFalse())
		Expect(resetFake.Published("reset.batch")).To(BeEmpty())
		Expect(resetFake.Published("reset.topic")).To(BeEmpty())

		// Types embedding *FakePubSub inherit generation guards and discard stale publishes after Reset
		wrappedPub := &wrappedRefPublisher{FakePubSub: messaging.NewFakePubSub()}
		wrappedHost := &rebindHost{}
		Expect(messaging.BindMessagingRefs(wrappedHost, &messaging.RefBindings{
			Publisher: wrappedPub,
			TxManager: txMgr,
		})).To(Succeed())
		var postWrappedTopicCalled, postWrappedBatchCalled bool
		Expect(txMgr.Transactional(func() Error {
			Expect(wrappedHost.pub.Publish(context.Background(), "wrapped.topic", messaging.NewMessage("w1", nil), messaging.WithAfterCommit())).To(Succeed())
			Expect(wrappedHost.pub.PublishBatch(context.Background(), "wrapped.batch", []*messaging.Message{
				messaging.NewMessage("w2", nil),
			}, messaging.WithAfterCommit())).To(Succeed())
			wrappedPub.Reset()
			_, subErr := wrappedPub.Subscribe(context.Background(), "wrapped.topic", func(_ context.Context, _ *messaging.Message) Error {
				postWrappedTopicCalled = true
				return nil
			})
			Expect(subErr).NotTo(HaveOccurred())
			_, subErr = wrappedPub.Subscribe(context.Background(), "wrapped.batch", func(_ context.Context, _ *messaging.Message) Error {
				postWrappedBatchCalled = true
				return nil
			})
			Expect(subErr).NotTo(HaveOccurred())
			return nil
		})).To(Succeed())
		Expect(postWrappedTopicCalled).To(BeFalse())
		Expect(postWrappedBatchCalled).To(BeFalse())
		Expect(wrappedPub.Published("wrapped.topic")).To(BeEmpty())
		Expect(wrappedPub.Published("wrapped.batch")).To(BeEmpty())

		// Non-FakePubSub Publisher still commits deferred AfterCommit publishes normally
		stubPub := &stubRefPublisher{inner: messaging.NewFakePubSub()}
		stubHost := &rebindHost{}
		Expect(messaging.BindMessagingRefs(stubHost, &messaging.RefBindings{
			Publisher: stubPub,
			TxManager: txMgr,
		})).To(Succeed())
		Expect(txMgr.Transactional(func() Error {
			Expect(stubHost.pub.Publish(context.Background(), "stub.topic", messaging.NewMessage("s1", nil), messaging.WithAfterCommit())).To(Succeed())
			Expect(stubHost.pub.PublishBatch(context.Background(), "stub.batch", []*messaging.Message{
				messaging.NewMessage("s2", nil),
			}, messaging.WithAfterCommit())).To(Succeed())
			return nil
		})).To(Succeed())
		Expect(stubPub.inner.Published("stub.topic")).To(HaveLen(1))
		Expect(stubPub.inner.Published("stub.batch")).To(HaveLen(1))

		// TopicRef with afterCommit=true snapshots option metadata before deferral
		var gotOrder *sampleEvent
		_, err = svc.orders.Subscribe(context.Background(), func(_ context.Context, e *sampleEvent) Error {
			gotOrder = e
			return nil
		})
		Expect(err).NotTo(HaveOccurred())

		Expect(txMgr.Transactional(func() Error {
			topicMeta := messaging.Metadata{"trace": "v1"}
			Expect(svc.orders.Publish(context.Background(), &sampleEvent{OrderID: "o-99", Amount: 7},
				messaging.WithMetadataMap(topicMeta),
			)).To(Succeed())
			topicMeta["trace"] = "mutated"
			Expect(gotOrder).To(BeNil())
			return nil
		})).To(Succeed())
		Expect(gotOrder).To(Equal(&sampleEvent{OrderID: "o-99", Amount: 7}))
		orderMsgs := primary.Published("orders.created")
		Expect(orderMsgs[len(orderMsgs)-1].Metadata.Get("trace")).To(Equal("v1"))

		// TopicRef custom marshaler override, nil handler rejection, and marshal error
		nacksBefore := primary.NackCount()
		_, err = svc.orders.Subscribe(context.Background(), nil)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal(messaging.MessagingConfigErrorName))
		Expect(svc.shorthand.Publish(context.Background(), sampleEvent{OrderID: "no-nack"})).To(Succeed())
		Expect(primary.NackCount()).To(Equal(nacksBefore))

		custom := &failingMarshaler{contentType: ""}
		Expect(svc.shorthand.Publish(context.Background(), sampleEvent{OrderID: "n1"}, messaging.WithMarshaler(custom))).To(Succeed())
		badM := &failingMarshaler{marshalErr: messaging.NewMessagingError(messaging.MessagingMarshalErrorName, "fail")}
		Expect(svc.shorthand.Publish(context.Background(), sampleEvent{}, messaging.WithMarshaler(badM))).To(HaveOccurred())
	})

	It("handles unbound ref errors, fallback bindings, and tag parsing validation", func() {
		// Unbound refs fail cleanly
		var unboundPS messaging.PubSubRef
		Expect(unboundPS.Publish(context.Background(), "t", messaging.NewMessage("1", nil))).To(HaveOccurred())
		_, err := unboundPS.Subscribe(context.Background(), "t", func(context.Context, *messaging.Message) Error { return nil })
		Expect(err).To(HaveOccurred())

		var unboundPub messaging.PublisherRef
		Expect(unboundPub.Publish(context.Background(), "t", messaging.NewMessage("1", nil))).To(HaveOccurred())
		Expect(unboundPub.PublishBatch(context.Background(), "t", nil)).To(HaveOccurred())

		var unboundSub messaging.SubscriberRef
		_, err = unboundSub.Subscribe(context.Background(), "t", func(context.Context, *messaging.Message) Error { return nil })
		Expect(err).To(HaveOccurred())

		var unboundTopic messaging.TopicRef[string]
		Expect(unboundTopic.Publish(context.Background(), "hi")).To(HaveOccurred())
		_, err = unboundTopic.Subscribe(context.Background(), func(context.Context, string) Error { return nil })
		Expect(err).To(HaveOccurred())

		// Nil / non-struct-pointer parents
		Expect(messaging.BindMessagingRefs(nil, nil)).To(HaveOccurred())
		var nilPtr *refTestService
		Expect(messaging.BindMessagingRefs(nilPtr, nil)).To(HaveOccurred())
		Expect(messaging.BindMessagingRefs("not-a-struct", &messaging.RefBindings{})).To(HaveOccurred())

		// Direct PubSub/Publisher/Subscriber fallbacks without MessagingProvider
		fake := messaging.NewFakePubSub()
		type fallbackHost struct {
			ps    messaging.PubSubRef        `@:"Broker"`
			pub   messaging.PublisherRef     `@:"Broker{name=}"`
			sub   messaging.SubscriberRef    `@:"Broker{,}"`
			Topic messaging.TopicRef[string] `@:"Topic{name=t1,broker=}"`
		}
		h1 := &fallbackHost{}
		Expect(messaging.BindMessagingRefs(h1, &messaging.RefBindings{PubSub: fake})).To(Succeed())
		Expect(h1.ps.PubSub()).To(BeIdenticalTo(fake))
		Expect(h1.pub.Publisher()).To(BeIdenticalTo(fake))
		Expect(h1.sub.Subscriber()).To(BeIdenticalTo(fake))

		h2 := &fallbackHost{}
		Expect(messaging.BindMessagingRefs(h2, &messaging.RefBindings{PubSub: fake, Publisher: fake, Subscriber: fake})).To(Succeed())

		// Publisher-only TopicRef succeeds for Publish, fails for Subscribe
		type pubOnlyHost struct {
			topic messaging.TopicRef[string] `@:"Topic{only.pub}"`
		}
		po := &pubOnlyHost{}
		Expect(messaging.BindMessagingRefs(po, &messaging.RefBindings{Publisher: fake})).To(Succeed())
		Expect(po.topic.Publish(context.Background(), "ok")).To(Succeed())
		_, err = po.topic.Subscribe(context.Background(), func(context.Context, string) Error { return nil })
		Expect(err).To(HaveOccurred())

		// No bindings at all -> fails for PubSubRef, PublisherRef, SubscriberRef, TopicRef
		type needPS struct {
			R messaging.PubSubRef `@:"Broker{default}"`
		}
		Expect(messaging.BindMessagingRefs(&needPS{}, nil)).To(HaveOccurred())

		type needPub struct {
			R messaging.PublisherRef `@:"Broker{default}"`
		}
		Expect(messaging.BindMessagingRefs(&needPub{}, &messaging.RefBindings{})).To(HaveOccurred())

		type needSub struct {
			R messaging.SubscriberRef `@:"Broker{default}"`
		}
		Expect(messaging.BindMessagingRefs(&needSub{}, &messaging.RefBindings{})).To(HaveOccurred())

		type needTopic struct {
			R messaging.TopicRef[string] `@:"Topic{t}"`
		}
		Expect(messaging.BindMessagingRefs(&needTopic{}, &messaging.RefBindings{})).To(HaveOccurred())

		// Wrong directives
		type wrongPS struct {
			R messaging.PubSubRef `@:"Topic{t}"`
		}
		Expect(messaging.BindMessagingRefs(&wrongPS{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		type wrongPub struct {
			R messaging.PublisherRef `@:"Topic{t}"`
		}
		Expect(messaging.BindMessagingRefs(&wrongPub{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		type wrongSub struct {
			R messaging.SubscriberRef `@:"Topic{t}"`
		}
		Expect(messaging.BindMessagingRefs(&wrongSub{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		type wrongTopic struct {
			R messaging.TopicRef[string] `@:"Broker{default}"`
		}
		Expect(messaging.BindMessagingRefs(&wrongTopic{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		// Empty Topic name via explicit `name=` falls back to field name
		type emptyTopic struct {
			R messaging.TopicRef[string] `@:"Topic{name=}"`
		}
		Expect(messaging.BindMessagingRefs(&emptyTopic{}, &messaging.RefBindings{PubSub: fake})).To(Succeed())

		// Tag syntax errors: unclosed brace, unknown option, broker/afterCommit on Broker, invalid bool
		type unclosed struct {
			R messaging.PubSubRef `@:"Broker{default"`
		}
		Expect(messaging.BindMessagingRefs(&unclosed{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		type badOpt struct {
			R messaging.TopicRef[string] `@:"Topic{unknown=1}"`
		}
		Expect(messaging.BindMessagingRefs(&badOpt{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		type brokerOnBroker struct {
			R messaging.PubSubRef `@:"Broker{broker=x}"`
		}
		Expect(messaging.BindMessagingRefs(&brokerOnBroker{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		type afterCommitOnBroker struct {
			R messaging.PubSubRef `@:"Broker{afterCommit=true}"`
		}
		Expect(messaging.BindMessagingRefs(&afterCommitOnBroker{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		type badBool struct {
			R messaging.TopicRef[string] `@:"Topic{name=t,afterCommit=notabool}"`
		}
		Expect(messaging.BindMessagingRefs(&badBool{}, &messaging.RefBindings{PubSub: fake})).To(HaveOccurred())

		// Exported field binding
		type exportedHost struct {
			Exported messaging.TopicRef[string] `@:"Topic{exp.topic}"`
		}
		eh := &exportedHost{}
		Expect(messaging.BindMessagingRefs(eh, &messaging.RefBindings{PubSub: fake})).To(Succeed())
		Expect(eh.Exported.Topic()).To(Equal("exp.topic"))
	})
})

type wrappedRefPublisher struct {
	*messaging.FakePubSub
}

type stubRefPublisher struct {
	inner *messaging.FakePubSub
}

func (s *stubRefPublisher) Publish(ctx context.Context, topic string, msg *messaging.Message, opts ...messaging.PublishOption) Error {
	return s.inner.Publish(ctx, topic, msg, opts...)
}

func (s *stubRefPublisher) PublishBatch(ctx context.Context, topic string, msgs []*messaging.Message, opts ...messaging.PublishOption) Error {
	return s.inner.PublishBatch(ctx, topic, msgs, opts...)
}

func (s *stubRefPublisher) Close() Error {
	return s.inner.Close()
}
