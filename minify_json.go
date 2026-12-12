// Provenance: ported from src/Middleware/MinifyJson.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"bytes"
	"encoding/json"
	"strings"
)

// MinifyJSON strictly validates input as RFC 8259 JSON and returns a compacted
// representation with insignificant whitespace removed, preserving numeric
// tokens, Unicode characters, and unescaped forward slashes. Invalid JSON is
// returned unchanged.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\MinifyJson::apply($buffer).
func MinifyJSON(input string) (string, error) {
	return MinifyJSONWithLimits(input, DefaultLimits())
}

// MinifyJSONWithLimits runs [MinifyJSON] with explicit resource [Limits].
func MinifyJSONWithLimits(input string, limits Limits) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if strings.TrimSpace(input) == "" {
		return input, nil
	}

	var buf bytes.Buffer
	buf.Grow(len(input))
	if err := json.Compact(&buf, []byte(input)); err != nil {
		return input, nil
	}
	return buf.String(), nil
}
