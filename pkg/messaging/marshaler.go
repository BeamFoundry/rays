package messaging

import (
	"context"
	"encoding/json"
	"reflect"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

// MetadataContentTypeKey is the standard metadata header key identifying the payload media type.
const MetadataContentTypeKey = "content-type"

// Marshaler encodes and decodes typed message payloads for [TopicRef], [PublishTyped],
// [TypedHandler], and typed [MessageListener] methods.
type Marshaler interface {
	// ContentType returns the MIME media type written to [MetadataContentTypeKey] (e.g., "application/json").
	ContentType() string
	// Marshal encodes v into wire bytes.
	Marshal(v any) ([]byte, Error)
	// Unmarshal decodes data into dest (which must be a non-nil pointer).
	Unmarshal(data []byte, dest any) Error
}

// JSONMarshaler is the default [Marshaler] implementation backed by encoding/json.
type JSONMarshaler struct{}

var _ Marshaler = JSONMarshaler{}

// ContentType returns "application/json".
func (JSONMarshaler) ContentType() string {
	return "application/json"
}

// Marshal encodes v as JSON bytes.
func (JSONMarshaler) Marshal(v any) ([]byte, Error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, NewMessagingWrappedError(MessagingMarshalErrorName, err)
	}
	return data, nil
}

// Unmarshal decodes JSON data into dest.
func (JSONMarshaler) Unmarshal(data []byte, dest any) Error {
	if err := json.Unmarshal(data, dest); err != nil {
		return NewMessagingWrappedError(MessagingMarshalErrorName, err)
	}
	return nil
}

// DefaultMarshaler returns the default [*JSONMarshaler].
func DefaultMarshaler() Marshaler {
	return &JSONMarshaler{}
}

// PublishTyped marshals payload with marshaler (or [DefaultMarshaler] when nil),
// wraps it in a [Message] with the marshaler's content-type header, and publishes it via pub.
func PublishTyped[T any](
	ctx context.Context,
	pub Publisher,
	marshaler Marshaler,
	topic string,
	payload T,
	opts ...PublishOption,
) Error {
	if pub == nil {
		return NewMessagingError(MessagingConfigErrorName, "publisher cannot be nil")
	}
	resolved := ApplyPublishOptions(opts...)
	if resolved.Marshaler != nil {
		marshaler = resolved.Marshaler
	}
	if marshaler == nil {
		marshaler = DefaultMarshaler()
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
	return pub.Publish(ctx, topic, msg, opts...)
}

// TypedHandler wraps fn so incoming messages are unmarshaled into type T using
// marshaler (defaulting to [DefaultMarshaler]) before invoking fn.
func TypedHandler[T any](
	marshaler Marshaler,
	fn func(context.Context, T) Error,
) HandlerFunc {
	if marshaler == nil {
		marshaler = DefaultMarshaler()
	}
	return func(ctx context.Context, msg *Message) Error {
		if fn == nil {
			return NewMessagingError(MessagingConfigErrorName, "typed handler function cannot be nil")
		}
		if msg == nil {
			return NewMessagingError(MessagingMarshalErrorName, "cannot unmarshal nil message")
		}
		var payload T
		if err := marshaler.Unmarshal(msg.Payload, &payload); err != nil {
			return err
		}
		return fn(ctx, payload)
	}
}

// UnmarshalToReflectType decodes data into a newly allocated value of targetType,
// preserving named pointer types, nil pointers on JSON null, and value types.
func UnmarshalToReflectType(marshaler Marshaler, data []byte, targetType reflect.Type) (reflect.Value, Error) {
	if marshaler == nil {
		marshaler = DefaultMarshaler()
	}
	if targetType == nil {
		return reflect.Value{}, NewMessagingError(MessagingMarshalErrorName, "target type cannot be nil")
	}
	dest := reflect.New(targetType)
	if err := marshaler.Unmarshal(data, dest.Interface()); err != nil {
		return reflect.Value{}, err
	}
	return dest.Elem(), nil
}
