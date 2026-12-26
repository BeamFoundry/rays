package messaging

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"sync/atomic"
)

// Metadata holds string key-value headers attached to a [Message].
type Metadata map[string]string

// Get returns the metadata value for key, or empty string when absent.
func (m Metadata) Get(key string) string {
	if m == nil {
		return ""
	}
	return m[key]
}

// Set stores key=value in m. Calling Set on a nil Metadata map is a no-op.
func (m Metadata) Set(key, value string) {
	if m == nil {
		return
	}
	m[key] = value
}

// Clone returns a shallow copy of m, or an empty initialized map if m is nil.
func (m Metadata) Clone() Metadata {
	if m == nil {
		return Metadata{}
	}
	return maps.Clone(m)
}

// Message represents a transport-agnostic message envelope carrying a payload,
// metadata headers, a unique identifier, and an associated [context.Context].
type Message struct {
	//nolint:containedctx // Message carries per-message context across publisher/subscriber boundaries
	ctx      context.Context
	Metadata Metadata
	ID       string
	Payload  []byte
}

var (
	randRead   = rand.Read
	fallbackID atomic.Uint64
)

func generateMessageID() string {
	var b [16]byte
	if _, err := randRead(b[:]); err != nil {
		seq := fallbackID.Add(1)
		return fmt.Sprintf("msg-%016x", seq)
	}
	// RFC 4122 version 4 UUID bits.
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16],
	)
}

// NewMessage constructs a new [Message] with the given id and payload.
// When id is empty, a random RFC 4122 v4 UUID is generated automatically.
func NewMessage(id string, payload []byte) *Message {
	if id == "" {
		id = generateMessageID()
	}
	return &Message{
		ID:       id,
		Payload:  payload,
		Metadata: Metadata{},
		ctx:      context.Background(),
	}
}

// Context returns the message's context, defaulting to [context.Background] if unset.
func (m *Message) Context() context.Context {
	if m == nil || m.ctx == nil {
		return context.Background()
	}
	return m.ctx
}

// SetContext attaches ctx to the message (defaulting to [context.Background] when nil).
//
//nolint:contextcheck // Fallback to background context when caller passes nil
func (m *Message) SetContext(ctx context.Context) {
	if m == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.ctx = ctx
}

// Copy produces a deep copy of the message (cloning both Payload and Metadata)
// while preserving ID and Context. Returns nil when called on a nil receiver.
func (m *Message) Copy() *Message {
	if m == nil {
		return nil
	}
	var payload []byte
	if m.Payload != nil {
		payload = append([]byte(nil), m.Payload...)
	}
	return &Message{
		ctx:      m.Context(),
		Metadata: m.Metadata.Clone(),
		ID:       m.ID,
		Payload:  payload,
	}
}
