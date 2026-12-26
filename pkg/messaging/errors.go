package messaging

import (
	. "github.com/BeamFoundry/rays/pkg/lang"
)

const (
	// MessagingErrorName is the default error name for general messaging failures.
	MessagingErrorName = "MessagingError"
	// MessagingConfigErrorName indicates invalid messaging configuration, tags, or annotations.
	MessagingConfigErrorName = "MessagingConfigError"
	// MessagingMarshalErrorName indicates payload serialization or deserialization failure.
	MessagingMarshalErrorName = "MessagingMarshalError"
	// MessagingClosedErrorName indicates an operation was attempted on a closed messaging component.
	MessagingClosedErrorName = "MessagingClosedError"
	// MessagingPublishErrorName indicates a failure while publishing one or more messages.
	MessagingPublishErrorName = "MessagingPublishError"
	// MessagingSubscribeErrorName indicates a failure while subscribing to or managing a subscription.
	MessagingSubscribeErrorName = "MessagingSubscribeError"
)

// NewMessagingError creates a structured Rays [Error] with the given messaging error name.
func NewMessagingError(name, message string, args ...any) Error {
	if name == "" {
		name = MessagingErrorName
	}
	return NewError(name, message, args...)
}

// NewMessagingWrappedError wraps err in a structured Rays [Error] with the given messaging error name.
func NewMessagingWrappedError(name string, err error, args ...any) Error {
	if name == "" {
		name = MessagingErrorName
	}
	return NewWrappedError(name, err, args...)
}
