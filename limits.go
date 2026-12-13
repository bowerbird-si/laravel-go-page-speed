package pagespeed

// DefaultMaxInputBytes is the default maximum input size (2 MiB) accepted by
// HTML and JSON transforms.
const DefaultMaxInputBytes = 2 * 1024 * 1024

// DefaultMaxHTMLTokens is the recommended opt-in HTML token budget (131,072
// tokens per pass) for [Pipeline.WithMaxHTMLTokens].
const DefaultMaxHTMLTokens = 128 * 1024

// Limits configures resource bounds enforced by core transforms.
type Limits struct {
	// MaxInputBytes caps the input length in bytes. A non-positive value falls
	// back to [DefaultMaxInputBytes] when checked via [Limits.effectiveMax].
	MaxInputBytes int
}

// DefaultLimits returns [Limits] with [DefaultMaxInputBytes] (2 MiB).
func DefaultLimits() Limits {
	return Limits{MaxInputBytes: DefaultMaxInputBytes}
}

// NewLimits returns [Limits] configured with maxInputBytes. Passing a value
// less than or equal to zero returns a zero-byte cap if zero or falls back to
// [DefaultMaxInputBytes] if negative.
func NewLimits(maxInputBytes int) Limits {
	if maxInputBytes < 0 {
		return DefaultLimits()
	}
	return Limits{MaxInputBytes: maxInputBytes}
}

// EffectiveMax returns the effective byte limit, applying [DefaultMaxInputBytes]
// when [Limits.MaxInputBytes] is negative.
func (l Limits) EffectiveMax() int {
	if l.MaxInputBytes < 0 {
		return DefaultMaxInputBytes
	}
	return l.MaxInputBytes
}

// CheckLen verifies that length does not exceed the configured maximum.
func (l Limits) CheckLen(length int) error {
	limit := l.EffectiveMax()
	if length > limit {
		return &InputTooLargeError{Actual: length, Max: limit}
	}
	return nil
}
