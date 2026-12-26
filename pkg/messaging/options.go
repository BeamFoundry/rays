package messaging

import (
	"maps"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

// DeliveryModes defines the enum variants for [DeliveryMode].
type DeliveryModes struct {
	COMPETING, BROADCAST Enum[DeliveryModes]
}

// DeliveryMode specifies how messages on a topic are distributed across subscribing instances:
//   - COMPETING: competing-consumer semantics (one instance per consumer group receives each message).
//   - BROADCAST: fan-out semantics (every subscribing application instance receives every message).
type DeliveryMode = Enum[DeliveryModes]

// DeliveryModeValues holds the initialized [DeliveryMode] enum values.
var DeliveryModeValues = DeliveryMode{}.New()

// SubscribeOptions holds resolved subscription configuration.
type SubscribeOptions struct {
	ConsumerGroup string
	SubscriberID  string
	DeliveryMode  DeliveryMode
}

// SubscribeOption configures a [Subscriber.Subscribe] call.
type SubscribeOption func(*SubscribeOptions)

// DefaultSubscribeOptions returns default subscription options (COMPETING delivery mode).
func DefaultSubscribeOptions() SubscribeOptions {
	return SubscribeOptions{
		DeliveryMode: DeliveryModeValues.COMPETING,
	}
}

// WithDeliveryMode sets the [DeliveryMode] for a subscription.
func WithDeliveryMode(mode DeliveryMode) SubscribeOption {
	return func(o *SubscribeOptions) {
		o.DeliveryMode = mode
	}
}

// WithBroadcast configures the subscription for fan-out delivery so every
// application instance receives every message published to the topic.
func WithBroadcast() SubscribeOption {
	return func(o *SubscribeOptions) {
		o.DeliveryMode = DeliveryModeValues.BROADCAST
	}
}

// WithConsumerGroup configures the subscription to join a named competing-consumer group.
func WithConsumerGroup(group string) SubscribeOption {
	return func(o *SubscribeOptions) {
		o.ConsumerGroup = group
	}
}

// WithSubscriberID attaches a caller-chosen instance identifier (useful for
// deterministic ephemeral subscription names in BROADCAST mode).
func WithSubscriberID(id string) SubscribeOption {
	return func(o *SubscribeOptions) {
		o.SubscriberID = id
	}
}

// ApplySubscribeOptions applies opts onto [DefaultSubscribeOptions] and validates invariants.
func ApplySubscribeOptions(opts ...SubscribeOption) (SubscribeOptions, Error) {
	resolved := DefaultSubscribeOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&resolved)
		}
	}
	if resolved.DeliveryMode == DeliveryModeValues.BROADCAST && resolved.ConsumerGroup != "" {
		return SubscribeOptions{}, NewMessagingError(
			MessagingConfigErrorName,
			"cannot combine BROADCAST delivery mode with an explicit consumer group",
			"consumer_group", resolved.ConsumerGroup,
		)
	}
	return resolved, nil
}

// PublishOptions holds resolved publish configuration.
type PublishOptions struct {
	Metadata    Metadata
	Marshaler   Marshaler
	AfterCommit bool
}

// PublishOption configures a [Publisher.Publish] or [Publisher.PublishBatch] call.
type PublishOption func(*PublishOptions)

// WithMetadata attaches a single key-value header to published messages.
func WithMetadata(key, value string) PublishOption {
	return func(o *PublishOptions) {
		if o.Metadata == nil {
			o.Metadata = Metadata{}
		}
		o.Metadata[key] = value
	}
}

// WithMetadataMap merges all entries from m into published messages' metadata.
func WithMetadataMap(m Metadata) PublishOption {
	return func(o *PublishOptions) {
		if len(m) == 0 {
			return
		}
		if o.Metadata == nil {
			o.Metadata = Metadata{}
		}
		maps.Copy(o.Metadata, m)
	}
}

// WithAfterCommit defers publishing via [TransactionManager.AfterCommit] when a
// Rays transaction is currently active on the calling goroutine. When no transaction
// is active (or no TransactionManager is wired), publishing proceeds immediately.
//
// Post-commit delivery is best-effort: broker errors occurring after the transaction
// commits are logged by the [TransactionManager] and cannot roll back the committed
// transaction. Use a transactional outbox when guaranteed delivery is required.
func WithAfterCommit() PublishOption {
	return func(o *PublishOptions) {
		o.AfterCommit = true
	}
}

// WithMarshaler overrides the [Marshaler] used by typed publish helpers.
func WithMarshaler(m Marshaler) PublishOption {
	return func(o *PublishOptions) {
		o.Marshaler = m
	}
}

// ApplyPublishOptions resolves opts into a [PublishOptions] value.
func ApplyPublishOptions(opts ...PublishOption) PublishOptions {
	var resolved PublishOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&resolved)
		}
	}
	return resolved
}

// ApplyMessageMetadata copies option metadata onto msg without overwriting keys
// already set directly on msg.Metadata.
func ApplyMessageMetadata(msg *Message, meta Metadata) {
	if msg == nil || len(meta) == 0 {
		return
	}
	if msg.Metadata == nil {
		msg.Metadata = Metadata{}
	}
	for k, v := range meta {
		if _, exists := msg.Metadata[k]; !exists {
			msg.Metadata[k] = v
		}
	}
}
