package messaging_test

import (
	"context"
	"errors"
	"reflect"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
	"github.com/BeamFoundry/rays/pkg/messaging"
	. "github.com/BeamFoundry/rays/pkg/testing"
	"github.com/BeamFoundry/rays/pkg/tx"
)

type testCtxKey string

type sampleEvent struct {
	OrderID string `json:"order_id"`
	Amount  int    `json:"amount"`
}

type sampleEventPtr *sampleEvent

type failingMarshaler struct {
	marshalErr   Error
	unmarshalErr Error
	contentType  string
}

func (m *failingMarshaler) ContentType() string { return m.contentType }

func (m *failingMarshaler) Marshal(v any) ([]byte, Error) {
	if m.marshalErr != nil {
		return nil, m.marshalErr
	}
	return messaging.DefaultMarshaler().Marshal(v)
}

func (m *failingMarshaler) Unmarshal(data []byte, dest any) Error {
	if m.unmarshalErr != nil {
		return m.unmarshalErr
	}
	return messaging.DefaultMarshaler().Unmarshal(data, dest)
}

type brokerAnnotatedBeam struct {
	Component
	messaging.Broker `Name:"kafka:orders"`
}

type badBrokerTagBeam struct {
	Component
	messaging.Broker `Unknown:"bad"`
}

type DerivedBroker interface {
	messaging.Broker
	_DerivedBroker()
}

type DerivedBrokerEvaluator struct {
	DerivedBroker
}

var (
	_    DerivedBeamAttributeEvaluator = &DerivedBrokerEvaluator{}
	_, _                               = any(&DerivedBrokerEvaluator{}).(DerivedBeamAttributeEvaluator)
)

func (e *DerivedBrokerEvaluator) EvaluateBeamAttribute(beam Beam) (string, Error) {
	vals, err := DefaultTypeCache.ParseForInterface[DerivedBroker](beam.AnnotatedType())
	if err != nil {
		return "", err
	}
	name := vals.GetOrDefault("Name", "primary")
	if name == "" {
		name = "primary"
	}
	return name, nil
}

func (e *DerivedBrokerEvaluator) EvaluateParentBeamAttribute(beam Beam) (string, Error) {
	return "custom." + beam.Attributes()["DerivedBroker"], nil
}

type derivedBrokerBeam struct {
	Component
	DerivedBroker `Name:"events"`
}

var _ = Describe("Messaging Core", func() {
	Describe("Errors", func() {
		It("constructs structured and wrapped messaging errors with defaults", func() {
			err1 := messaging.NewMessagingError("", "boom", "k", "v")
			Expect(err1.Name()).To(Equal(messaging.MessagingErrorName))
			Expect(err1.Message()).To(Equal("boom"))

			err2 := messaging.NewMessagingError(messaging.MessagingConfigErrorName, "bad cfg")
			Expect(err2.Name()).To(Equal(messaging.MessagingConfigErrorName))

			cause := errors.New("root cause")
			err3 := messaging.NewMessagingWrappedError("", cause)
			Expect(err3.Name()).To(Equal(messaging.MessagingErrorName))
			Expect(errors.Is(err3, cause)).To(BeTrue())

			err4 := messaging.NewMessagingWrappedError(messaging.MessagingPublishErrorName, cause)
			Expect(err4.Name()).To(Equal(messaging.MessagingPublishErrorName))
		})
	})

	Describe("Metadata and Message", func() {
		It("handles nil and populated Metadata safely", func() {
			var nilMeta messaging.Metadata
			Expect(nilMeta.Get("a")).To(BeEmpty())
			nilMeta.Set("a", "b")
			Expect(nilMeta.Clone()).To(BeEmpty())

			meta := messaging.Metadata{"a": "1"}
			meta.Set("b", "2")
			Expect(meta.Get("a")).To(Equal("1"))
			Expect(meta.Get("b")).To(Equal("2"))
			cloned := meta.Clone()
			cloned.Set("a", "changed")
			Expect(meta.Get("a")).To(Equal("1"))
		})

		It("generates UUIDs, handles randRead fallback, context, and deep copies", func() {
			m1 := messaging.NewMessage("", []byte("hello"))
			Expect(m1.ID).To(HaveLen(36))
			Expect(m1.Context()).To(Equal(context.Background()))

			m2 := messaging.NewMessage("custom-id", []byte("world"))
			Expect(m2.ID).To(Equal("custom-id"))

			ctx := context.WithValue(context.Background(), testCtxKey("k"), "v")
			m2.SetContext(ctx)
			Expect(m2.Context()).To(Equal(ctx))

			//nolint:staticcheck // Intentionally verifying nil context fallback
			m2.SetContext(nil)
			Expect(m2.Context()).To(Equal(context.Background()))

			var nilMsg *messaging.Message
			Expect(nilMsg.Context()).To(Equal(context.Background()))
			nilMsg.SetContext(ctx)
			Expect(nilMsg.Copy()).To(BeNil())

			m2.Metadata.Set("h", "1")
			cp := m2.Copy()
			Expect(cp.ID).To(Equal("custom-id"))
			Expect(cp.Payload).To(Equal([]byte("world")))
			cp.Payload[0] = 'X'
			cp.Metadata.Set("h", "2")
			Expect(m2.Payload).To(Equal([]byte("world")))
			Expect(m2.Metadata.Get("h")).To(Equal("1"))

			nilPayloadMsg := messaging.NewMessage("empty", nil)
			Expect(nilPayloadMsg.Copy().Payload).To(BeNil())

			restore := messaging.SetRandRead(func([]byte) (int, error) {
				return 0, errors.New("entropy failure")
			})
			defer restore()
			fallbackMsg := messaging.NewMessage("", nil)
			Expect(fallbackMsg.ID).To(HavePrefix("msg-"))
		})
	})

	Describe("Options", func() {
		It("applies and validates SubscribeOptions", func() {
			opts, err := messaging.ApplySubscribeOptions(
				nil,
				messaging.WithDeliveryMode(messaging.DeliveryModeValues.COMPETING),
				messaging.WithConsumerGroup("workers"),
				messaging.WithSubscriberID("pod-1"),
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(opts.DeliveryMode).To(Equal(messaging.DeliveryModeValues.COMPETING))
			Expect(opts.ConsumerGroup).To(Equal("workers"))
			Expect(opts.SubscriberID).To(Equal("pod-1"))

			bcOpts, err := messaging.ApplySubscribeOptions(messaging.WithBroadcast(), messaging.WithSubscriberID("pod-2"))
			Expect(err).NotTo(HaveOccurred())
			Expect(bcOpts.DeliveryMode).To(Equal(messaging.DeliveryModeValues.BROADCAST))
			Expect(bcOpts.SubscriberID).To(Equal("pod-2"))

			_, err = messaging.ApplySubscribeOptions(messaging.WithBroadcast(), messaging.WithConsumerGroup("invalid"))
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal(messaging.MessagingConfigErrorName))
		})

		It("applies PublishOptions and merges metadata without clobbering existing keys", func() {
			customMarshaler := &failingMarshaler{contentType: "application/custom"}
			opts := messaging.ApplyPublishOptions(
				nil,
				messaging.WithMetadata("a", "1"),
				messaging.WithMetadataMap(nil),
				messaging.WithMetadataMap(messaging.Metadata{"b": "2", "a": "override"}),
				messaging.WithAfterCommit(),
				messaging.WithMarshaler(customMarshaler),
			)
			Expect(opts.AfterCommit).To(BeTrue())
			Expect(opts.Marshaler).To(Equal(customMarshaler))
			Expect(opts.Metadata).To(Equal(messaging.Metadata{"a": "override", "b": "2"}))

			// WithMetadataMap initializing Metadata when nil
			mapOnly := messaging.ApplyPublishOptions(messaging.WithMetadataMap(messaging.Metadata{"x": "y"}))
			Expect(mapOnly.Metadata).To(Equal(messaging.Metadata{"x": "y"}))

			msg := &messaging.Message{ID: "1"}
			messaging.ApplyMessageMetadata(msg, opts.Metadata)
			Expect(msg.Metadata).To(Equal(messaging.Metadata{"a": "override", "b": "2"}))

			msg.Metadata.Set("a", "kept")
			messaging.ApplyMessageMetadata(msg, messaging.Metadata{"a": "ignored", "c": "3"})
			Expect(msg.Metadata.Get("a")).To(Equal("kept"))
			Expect(msg.Metadata.Get("c")).To(Equal("3"))

			messaging.ApplyMessageMetadata(nil, opts.Metadata)
			messaging.ApplyMessageMetadata(msg, nil)
		})
	})

	Describe("Marshaler & Typed Helpers", func() {
		It("marshals and unmarshals JSON payloads and handles errors", func() {
			m := messaging.DefaultMarshaler()
			Expect(m.ContentType()).To(Equal("application/json"))

			data, err := m.Marshal(&sampleEvent{OrderID: "o1", Amount: 42})
			Expect(err).NotTo(HaveOccurred())

			var decoded sampleEvent
			Expect(m.Unmarshal(data, &decoded)).To(Succeed())
			Expect(decoded).To(Equal(sampleEvent{OrderID: "o1", Amount: 42}))

			_, err = m.Marshal(make(chan int))
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal(messaging.MessagingMarshalErrorName))

			err = m.Unmarshal([]byte("{invalid"), &decoded)
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal(messaging.MessagingMarshalErrorName))
		})

		It("publishes and handles typed pointer and value payloads", func() {
			fake := messaging.NewFakePubSub()
			var receivedPtr *sampleEvent
			var receivedVal sampleEvent

			_, err := fake.Subscribe(context.Background(), "orders", messaging.TypedHandler(nil, func(_ context.Context, evt *sampleEvent) Error {
				receivedPtr = evt
				return nil
			}), messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())

			_, err = fake.Subscribe(context.Background(), "orders", messaging.TypedHandler(messaging.DefaultMarshaler(), func(_ context.Context, evt sampleEvent) Error {
				receivedVal = evt
				return nil
			}), messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())

			Expect(messaging.PublishTyped(context.Background(), fake, nil, "orders", &sampleEvent{OrderID: "ord-1", Amount: 99})).To(Succeed())
			Expect(receivedPtr).To(Equal(&sampleEvent{OrderID: "ord-1", Amount: 99}))
			Expect(receivedVal).To(Equal(sampleEvent{OrderID: "ord-1", Amount: 99}))

			published := fake.Published("orders")
			Expect(published).To(HaveLen(1))
			Expect(published[0].Metadata.Get(messaging.MetadataContentTypeKey)).To(Equal("application/json"))

			// Custom marshaler via PublishOption + empty ContentType branch + error paths
			custom := &failingMarshaler{contentType: ""}
			Expect(messaging.PublishTyped(context.Background(), fake, nil, "orders", sampleEvent{OrderID: "ord-2"}, messaging.WithMarshaler(custom))).To(Succeed())

			err = messaging.PublishTyped(context.Background(), nil, nil, "orders", sampleEvent{})
			Expect(err).To(HaveOccurred())

			failM := &failingMarshaler{marshalErr: messaging.NewMessagingError(messaging.MessagingMarshalErrorName, "marshal failed")}
			err = messaging.PublishTyped(context.Background(), fake, failM, "orders", sampleEvent{})
			Expect(err).To(HaveOccurred())

			// TypedHandler error paths: nil fn, nil msg, bad payload, nil targetType
			nilFnHandler := messaging.TypedHandler[sampleEvent](nil, nil)
			Expect(nilFnHandler(context.Background(), messaging.NewMessage("1", []byte("{}")))).To(HaveOccurred())

			badHandler := messaging.TypedHandler(nil, func(_ context.Context, _ *sampleEvent) Error { return nil })
			Expect(badHandler(context.Background(), nil)).To(HaveOccurred())
			Expect(badHandler(context.Background(), messaging.NewMessage("1", []byte("not-json")))).To(HaveOccurred())

			valHandler := messaging.TypedHandler(nil, func(_ context.Context, _ sampleEvent) Error { return nil })
			Expect(valHandler(context.Background(), messaging.NewMessage("1", []byte("not-json")))).To(HaveOccurred())

			_, err = messaging.UnmarshalToReflectType(nil, []byte("{}"), nil)
			Expect(err).To(HaveOccurred())

			// TypedHandler[any] handles JSON null without panicking
			var gotAny any = "sentinel"
			anyHandler := messaging.TypedHandler(nil, func(_ context.Context, v any) Error {
				gotAny = v
				return nil
			})
			Expect(anyHandler(context.Background(), messaging.NewMessage("null-any", []byte("null")))).To(Succeed())
			Expect(gotAny).To(BeNil())

			// Named pointer types and JSON null pointer preservation in TypedHandler and UnmarshalToReflectType
			var gotNamedPtr sampleEventPtr
			namedHandler := messaging.TypedHandler(nil, func(_ context.Context, v sampleEventPtr) Error {
				gotNamedPtr = v
				return nil
			})
			Expect(namedHandler(context.Background(), messaging.NewMessage("named-ptr", []byte(`{"order_id":"np-1","amount":5}`)))).To(Succeed())
			Expect(gotNamedPtr).NotTo(BeNil())
			Expect((*sampleEvent)(gotNamedPtr)).To(Equal(&sampleEvent{OrderID: "np-1", Amount: 5}))

			Expect(namedHandler(context.Background(), messaging.NewMessage("null-ptr", []byte("null")))).To(Succeed())
			Expect(gotNamedPtr).To(BeNil())

			rvNamed, err := messaging.UnmarshalToReflectType(nil, []byte(`{"order_id":"np-2","amount":8}`), reflect.TypeFor[sampleEventPtr]())
			Expect(err).NotTo(HaveOccurred())
			Expect(rvNamed.Type()).To(Equal(reflect.TypeFor[sampleEventPtr]()))
			Expect((*sampleEvent)(rvNamed.Interface().(sampleEventPtr))).To(Equal(&sampleEvent{OrderID: "np-2", Amount: 8}))

			rvNullPtr, err := messaging.UnmarshalToReflectType(nil, []byte("null"), reflect.TypeFor[*sampleEvent]())
			Expect(err).NotTo(HaveOccurred())
			Expect(rvNullPtr.IsNil()).To(BeTrue())

			_, err = messaging.UnmarshalToReflectType(nil, []byte("{bad"), reflect.TypeFor[*sampleEvent]())
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("Broker BeamAttribute", func() {
		It("evaluates Broker and derived Broker attributes via BeamBuilder", func() {
			beam := NewBeamFor(&brokerAnnotatedBeam{})
			Expect(beam.Attributes()[messaging.BrokerAttributeName]).To(Equal("kafka:orders"))

			builder, err := NewBeamBuilder(&badBrokerTagBeam{})
			Expect(err).NotTo(HaveOccurred())
			_, err = builder.Build()
			Expect(err).To(HaveOccurred())

			derivedBeam := NewBeamFor(&derivedBrokerBeam{})
			Expect(derivedBeam.Attributes()["DerivedBroker"]).To(Equal("events"))
			Expect(derivedBeam.Attributes()[messaging.BrokerAttributeName]).To(Equal("custom.events"))
		})
	})

	Describe("PublishWithTx and FakePubSub", func() {
		It("defers publishing until AfterCommit when transaction is active and discards on rollback", func() {
			txMgr := tx.DefaultTransactionManager{}.New()
			fake := messaging.NewFakePubSub()
			fake.SetTransactionManager(txMgr)

			// Nil context fallback
			called := false
			//nolint:staticcheck // Intentionally testing nil context fallback
			Expect(messaging.PublishWithTx(nil, nil, messaging.PublishOptions{}, func(ctx context.Context) Error {
				called = true
				Expect(ctx).To(Equal(context.Background()))
				return nil
			})).To(Succeed())
			Expect(called).To(BeTrue())

			// Commit path: message not delivered until transaction ends
			err := txMgr.Transactional(func() Error {
				Expect(fake.Publish(context.Background(), "tx.topic", messaging.NewMessage("1", []byte("after-commit")), messaging.WithAfterCommit())).To(Succeed())
				Expect(fake.Published("tx.topic")).To(BeEmpty())
				return nil
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(fake.Published("tx.topic")).To(HaveLen(1))

			// Rollback path: message is discarded
			err = txMgr.Transactional(func() Error {
				Expect(fake.Publish(context.Background(), "tx.topic", messaging.NewMessage("2", []byte("rolled-back")), messaging.WithAfterCommit())).To(Succeed())
				return NewError("Rollback", "abort")
			})
			Expect(err).To(HaveOccurred())
			Expect(fake.Published("tx.topic")).To(HaveLen(1))
		})

		It("supports BROADCAST, COMPETING round-robin, unsubscribe, ack/nack, multi-broker, reset, and close", func() {
			fake := messaging.NewFakePubSub()
			secondary := messaging.NewFakePubSub()
			fake.RegisterBroker("secondary", secondary)

			// Provider lookups
			pDef, err := fake.Provide("")
			Expect(err).NotTo(HaveOccurred())
			Expect(pDef).To(BeIdenticalTo(fake))

			pSec, err := fake.Provide("secondary")
			Expect(err).NotTo(HaveOccurred())
			Expect(pSec).To(BeIdenticalTo(secondary))

			pUnknown, err := fake.Provide("other")
			Expect(err).NotTo(HaveOccurred())
			Expect(pUnknown).To(BeIdenticalTo(fake))

			pub, err := fake.Publisher("secondary")
			Expect(err).NotTo(HaveOccurred())
			Expect(pub).To(BeIdenticalTo(secondary))

			sub, err := fake.Subscriber("secondary")
			Expect(err).NotTo(HaveOccurred())
			Expect(sub).To(BeIdenticalTo(secondary))

			// Broadcast + competing subscribers
			var bc1, bc2, g1a, g1b, g2 []string
			sBc1, err := fake.Subscribe(context.Background(), "events", func(_ context.Context, m *messaging.Message) Error {
				bc1 = append(bc1, m.ID)
				return nil
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			Expect(sBc1.Topic()).To(Equal("events"))

			_, err = fake.Subscribe(context.Background(), "events", func(_ context.Context, m *messaging.Message) Error {
				bc2 = append(bc2, m.ID)
				return messaging.NewMessagingError(messaging.MessagingErrorName, "nack")
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())

			_, err = fake.Subscribe(context.Background(), "events", func(_ context.Context, m *messaging.Message) Error {
				g1a = append(g1a, m.ID)
				return nil
			}, messaging.WithConsumerGroup("g1"))
			Expect(err).NotTo(HaveOccurred())

			_, err = fake.Subscribe(context.Background(), "events", func(_ context.Context, m *messaging.Message) Error {
				g1b = append(g1b, m.ID)
				return nil
			}, messaging.WithConsumerGroup("g1"))
			Expect(err).NotTo(HaveOccurred())

			_, err = fake.Subscribe(context.Background(), "events", func(_ context.Context, m *messaging.Message) Error {
				g2 = append(g2, m.ID)
				return nil
			}, messaging.WithConsumerGroup("g2"))
			Expect(err).NotTo(HaveOccurred())

			Expect(fake.PublishBatch(context.Background(), "events", []*messaging.Message{
				messaging.NewMessage("m1", []byte("1")),
				messaging.NewMessage("m2", []byte("2")),
			})).To(Succeed())

			Expect(bc1).To(Equal([]string{"m1", "m2"}))
			Expect(bc2).To(Equal([]string{"m1", "m2"}))
			Expect(g1a).To(Equal([]string{"m1"}))
			Expect(g1b).To(Equal([]string{"m2"}))
			Expect(g2).To(Equal([]string{"m1", "m2"}))
			Expect(fake.AckCount()).To(Equal(6))
			Expect(fake.NackCount()).To(Equal(2))

			all := fake.AllPublished()
			Expect(all["events"]).To(HaveLen(2))

			// Unsubscribe sBc1 and publish again (also test idempotent double-close)
			Expect(sBc1.Close()).To(Succeed())
			Expect(sBc1.Close()).To(Succeed())
			Expect(fake.Publish(context.Background(), "events", messaging.NewMessage("m3", []byte("3")))).To(Succeed())
			Expect(bc1).To(Equal([]string{"m1", "m2"}))
			Expect(bc2).To(Equal([]string{"m1", "m2", "m3"}))

			// Publish to topic with no subscribers
			Expect(fake.Publish(context.Background(), "empty.topic", messaging.NewMessage("m4", []byte("4")))).To(Succeed())

			// Validation & fault injection errors
			Expect(fake.Publish(context.Background(), "events", nil)).To(HaveOccurred())
			Expect(fake.PublishBatch(context.Background(), "", []*messaging.Message{})).To(HaveOccurred())
			Expect(fake.PublishBatch(context.Background(), "events", []*messaging.Message{nil})).To(HaveOccurred())

			_, err = fake.Subscribe(context.Background(), "", func(context.Context, *messaging.Message) Error { return nil })
			Expect(err).To(HaveOccurred())
			_, err = fake.Subscribe(context.Background(), "events", nil)
			Expect(err).To(HaveOccurred())
			_, err = fake.Subscribe(context.Background(), "events", func(context.Context, *messaging.Message) Error { return nil }, messaging.WithBroadcast(), messaging.WithConsumerGroup("bad"))
			Expect(err).To(HaveOccurred())

			pubErr := messaging.NewMessagingError(messaging.MessagingPublishErrorName, "pub fail")
			fake.SetPublishError(pubErr)
			Expect(fake.Publish(context.Background(), "events", messaging.NewMessage("x", nil))).To(Equal(pubErr))

			subErr := messaging.NewMessagingError(messaging.MessagingSubscribeErrorName, "sub fail")
			fake.SetSubscribeError(subErr)
			_, err = fake.Subscribe(context.Background(), "events", func(context.Context, *messaging.Message) Error { return nil })
			Expect(err).To(Equal(subErr))

			// Close & closed-state rejections & idempotent Close
			closeErrBroker := &closingErrorPubSub{FakePubSub: messaging.NewFakePubSub(), closeErr: messaging.NewMessagingError(messaging.MessagingClosedErrorName, "close fail")}
			fake.RegisterBroker("err-broker", closeErrBroker)
			Expect(fake.Close()).To(Equal(closeErrBroker.closeErr))
			Expect(fake.Close()).To(Succeed())

			Expect(fake.Publish(context.Background(), "events", messaging.NewMessage("x", nil))).To(HaveOccurred())
			_, err = fake.Subscribe(context.Background(), "events", func(context.Context, *messaging.Message) Error { return nil })
			Expect(err).To(HaveOccurred())
			_, err = fake.Provide("default")
			Expect(err).To(HaveOccurred())

			// Reset re-opens fake cleanly
			fake.Reset()
			Expect(fake.Publish(context.Background(), "after.reset", messaging.NewMessage("r1", []byte("ok")))).To(Succeed())
			Expect(fake.Published("after.reset")).To(HaveLen(1))

			// Closing a sibling subscription from an earlier broadcast handler skips the closed target
			var sub2 messaging.Subscription
			var sub2Called bool
			_, err = fake.Subscribe(context.Background(), "reentrant.sub", func(_ context.Context, _ *messaging.Message) Error {
				return sub2.Close()
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			sub2, err = fake.Subscribe(context.Background(), "reentrant.sub", func(_ context.Context, _ *messaging.Message) Error {
				sub2Called = true
				return nil
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			Expect(fake.Publish(context.Background(), "reentrant.sub", messaging.NewMessage("re1", nil))).To(Succeed())
			Expect(sub2Called).To(BeFalse())

			// Resetting the broker from an earlier broadcast handler skips remaining targets,
			// while subscriptions registered after Reset still receive new publishes.
			var resetSub2Called bool
			_, err = fake.Subscribe(context.Background(), "reentrant.reset", func(_ context.Context, _ *messaging.Message) Error {
				fake.Reset()
				return nil
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			_, err = fake.Subscribe(context.Background(), "reentrant.reset", func(_ context.Context, _ *messaging.Message) Error {
				resetSub2Called = true
				return nil
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			Expect(fake.Publish(context.Background(), "reentrant.reset", messaging.NewMessage("re3", nil))).To(Succeed())
			Expect(resetSub2Called).To(BeFalse())
			Expect(fake.AckCount()).To(Equal(0))
			Expect(fake.NackCount()).To(Equal(0))

			var postResetCalled bool
			_, err = fake.Subscribe(context.Background(), "reentrant.reset", func(_ context.Context, _ *messaging.Message) Error {
				postResetCalled = true
				return nil
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			Expect(fake.Publish(context.Background(), "reentrant.reset", messaging.NewMessage("re4", nil))).To(Succeed())
			Expect(postResetCalled).To(BeTrue())

			// Closing the selected competing worker from an earlier broadcast handler falls back to another open member
			var worker1Sub messaging.Subscription
			var worker1Called, worker2Called bool
			_, err = fake.Subscribe(context.Background(), "reentrant.competing", func(_ context.Context, _ *messaging.Message) Error {
				return worker1Sub.Close()
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			worker1Sub, err = fake.Subscribe(context.Background(), "reentrant.competing", func(_ context.Context, _ *messaging.Message) Error {
				worker1Called = true
				return nil
			}, messaging.WithConsumerGroup("workers"))
			Expect(err).NotTo(HaveOccurred())
			_, err = fake.Subscribe(context.Background(), "reentrant.competing", func(_ context.Context, _ *messaging.Message) Error {
				worker2Called = true
				return nil
			}, messaging.WithConsumerGroup("workers"))
			Expect(err).NotTo(HaveOccurred())
			Expect(fake.Publish(context.Background(), "reentrant.competing", messaging.NewMessage("rc1", nil))).To(Succeed())
			Expect(worker1Called).To(BeFalse())
			Expect(worker2Called).To(BeTrue())

			// Closing all competing workers in a group skips the group cleanly
			var allW1, allW2 messaging.Subscription
			var allW1Called, allW2Called bool
			_, err = fake.Subscribe(context.Background(), "reentrant.competing.all", func(_ context.Context, _ *messaging.Message) Error {
				Expect(allW1.Close()).To(Succeed())
				return allW2.Close()
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			allW1, err = fake.Subscribe(context.Background(), "reentrant.competing.all", func(_ context.Context, _ *messaging.Message) Error {
				allW1Called = true
				return nil
			}, messaging.WithConsumerGroup("workers-all"))
			Expect(err).NotTo(HaveOccurred())
			allW2, err = fake.Subscribe(context.Background(), "reentrant.competing.all", func(_ context.Context, _ *messaging.Message) Error {
				allW2Called = true
				return nil
			}, messaging.WithConsumerGroup("workers-all"))
			Expect(err).NotTo(HaveOccurred())
			Expect(fake.Publish(context.Background(), "reentrant.competing.all", messaging.NewMessage("rc2", nil))).To(Succeed())
			Expect(allW1Called).To(BeFalse())
			Expect(allW2Called).To(BeFalse())

			// Queued AfterCommit publish from before Reset does not deliver to post-Reset subscribers
			txMgr := tx.DefaultTransactionManager{}.New()
			fake.SetTransactionManager(txMgr)
			var postResetTxCalled bool
			Expect(txMgr.Transactional(func() Error {
				Expect(fake.Publish(context.Background(), "tx.reset", messaging.NewMessage("stale", nil), messaging.WithAfterCommit())).To(Succeed())
				fake.Reset()
				_, subErr := fake.Subscribe(context.Background(), "tx.reset", func(_ context.Context, _ *messaging.Message) Error {
					postResetTxCalled = true
					return nil
				})
				Expect(subErr).NotTo(HaveOccurred())
				return nil
			})).To(Succeed())
			Expect(postResetTxCalled).To(BeFalse())
			Expect(fake.Published("tx.reset")).To(BeEmpty())

			// Closing the broker from an earlier broadcast handler skips remaining targets
			var brokerSub2Called bool
			_, err = fake.Subscribe(context.Background(), "reentrant.close", func(_ context.Context, _ *messaging.Message) Error {
				return fake.Close()
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			_, err = fake.Subscribe(context.Background(), "reentrant.close", func(_ context.Context, _ *messaging.Message) Error {
				brokerSub2Called = true
				return nil
			}, messaging.WithBroadcast())
			Expect(err).NotTo(HaveOccurred())
			Expect(fake.Publish(context.Background(), "reentrant.close", messaging.NewMessage("re2", nil))).To(Succeed())
			Expect(brokerSub2Called).To(BeFalse())
			_ = reflect.TypeFor[*sampleEvent]()
		})
	})
})

type closingErrorPubSub struct {
	*messaging.FakePubSub
	closeErr Error
}

func (c *closingErrorPubSub) Close() Error {
	return c.closeErr
}
