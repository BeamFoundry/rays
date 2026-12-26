package messaging

// SetRandRead overrides the random byte reader for testing fallback ID generation.
func SetRandRead(fn func([]byte) (int, error)) func() {
	prev := randRead
	randRead = fn
	return func() {
		randRead = prev
	}
}
