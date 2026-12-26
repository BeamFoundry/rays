package messaging

import (
	"context"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// HandlerFunc processes a single message delivered by a [Subscriber].
// Returning nil acknowledges (Ack) the message; returning a non-nil [Error]
// negatively acknowledges (Nack) the message so the broker/router may retry or dead-letter it.
type HandlerFunc func(ctx context.Context, msg *Message) Error

// Subscription represents an active topic subscription that can be closed to stop delivery.
type Subscription interface {
	// Topic returns the subscribed topic name.
	Topic() string
	// Close unsubscribes and releases resources associated with this subscription.
	Close() Error
}

// Publisher publishes messages to topics on an underlying messaging backend.
type Publisher interface {
	// Publish sends a single message to topic.
	Publish(ctx context.Context, topic string, msg *Message, opts ...PublishOption) Error
	// PublishBatch sends multiple messages to topic in order.
	PublishBatch(ctx context.Context, topic string, msgs []*Message, opts ...PublishOption) Error
	// Close releases underlying publisher resources.
	Close() Error
}

// Subscriber subscribes handlers to topics on an underlying messaging backend.
type Subscriber interface {
	// Subscribe registers handler on topic using optional delivery semantics (e.g., [WithBroadcast], [WithConsumerGroup]).
	Subscribe(ctx context.Context, topic string, handler HandlerFunc, opts ...SubscribeOption) (Subscription, Error)
	// Close releases underlying subscriber resources and stops active subscriptions.
	Close() Error
}

// PubSub combines [Publisher] and [Subscriber] for bidirectional messaging brokers.
type PubSub interface {
	Publisher
	Subscriber
}

// MessagingProvider resolves named messaging broker instances (e.g., "default", "gochannel",
// "redisstream:primary", "kafka:orders") managed by a Rays messaging backend.
type MessagingProvider interface {
	Manager
	// Provide resolves a [PubSub] for name ("default" or "" resolves the configured primary broker).
	Provide(name string) (PubSub, Error)
	// Publisher resolves a [Publisher] for name.
	Publisher(name string) (Publisher, Error)
	// Subscriber resolves a [Subscriber] for name.
	Subscriber(name string) (Subscriber, Error)
	// Close shuts down all managed brokers, routers, and driver connections.
	Close() Error
}

// PublishWithTx executes publishFn immediately unless opts.AfterCommit is true and
// txManager has an active transaction on the current goroutine, in which case
// publishFn is deferred via [TransactionManager.AfterCommit] with ctx preserved.
//
//nolint:contextcheck // Preserves non-nil context or defaults to context.Background when nil
func PublishWithTx(
	ctx context.Context,
	txManager TransactionManager,
	opts PublishOptions,
	publishFn func(context.Context) Error,
) Error {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.AfterCommit && txManager != nil && txManager.IsActive() {
		capturedCtx := ctx
		return txManager.AfterCommit(func() Error {
			return publishFn(capturedCtx)
		})
	}
	return publishFn(ctx)
}
