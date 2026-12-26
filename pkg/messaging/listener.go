package messaging

// MessageListener is a marker interface for declarative topic subscription methods
// on singleton [Stereotype] Beams.
//
// It must be embedded inside an anonymous struct as the first argument of a public method
// on a singleton [Stereotype] Beam, accompanied by a message or typed payload parameter:
//
//	type OrderConsumer struct {
//		Service
//	}
//
//	func (c *OrderConsumer) OnOrderCreated(
//		_ struct {
//			MessageListener `Topic:"orders.created" Broker:"default" Group:"billing"`
//		},
//		ctx context.Context,
//		evt *OrderCreated,
//	) Error {
//		return nil
//	}
//
// Supported struct tags:
//   - `Topic` (required): topic name to subscribe to.
//   - `Broker` (optional): broker name resolved via [MessagingProvider] (defaults to `"default"`).
//   - `Group` (optional): competing consumer group name (mutually exclusive with `Broadcast:"true"`).
//   - `Broadcast` (optional): `"true"` or `"false"` to enable fan-out delivery (defaults to `"false"`).
//
// Supported handler signatures:
//   - `(ctx context.Context, msg *Message) [Error | error]`
//   - `(msg *Message) [Error | error]`
//   - `(ctx context.Context, payload T) [Error | error]`
//   - `(payload T) [Error | error]`
type MessageListener interface {
	_MessageListener()
	_Topic() string
	_Broker() string
	_Group() string
	_Broadcast() string
}
