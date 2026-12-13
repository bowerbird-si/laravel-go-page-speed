package pagespeed

import (
	"errors"
	"fmt"
)

// ErrInputTooLarge is returned (wrapped in [*InputTooLargeError]) when an input
// exceeds the configured [Limits.MaxInputBytes].
var ErrInputTooLarge = errors.New("pagespeed: input exceeds maximum allowed byte size")

// ErrTooManyHTMLTokens is returned when an HTML transform's scanner exceeds
// a positive token budget configured with [Pipeline.WithMaxHTMLTokens].
var ErrTooManyHTMLTokens = errors.New("pagespeed: input exceeds maximum allowed HTML token count")

// ErrInvalidConfig is returned when a configuration value is invalid.
var ErrInvalidConfig = errors.New("pagespeed: invalid configuration")

// InputTooLargeError reports that an input exceeded [Limits.MaxInputBytes].
// It wraps [ErrInputTooLarge] for matching with [errors.Is].
type InputTooLargeError struct {
	// Actual is the byte length of the rejected input.
	Actual int
	// Max is the configured maximum byte length.
	Max int
}

// Error formats the size limit violation.
func (e *InputTooLargeError) Error() string {
	return fmt.Sprintf("pagespeed: input size %d bytes exceeds limit of %d bytes", e.Actual, e.Max)
}

// Unwrap returns [ErrInputTooLarge].
func (e *InputTooLargeError) Unwrap() error {
	return ErrInputTooLarge
}
