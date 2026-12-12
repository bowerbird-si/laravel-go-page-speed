// Provenance: ported from src/Middleware/TrimUrls.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import "strings"

// TrimURLs strips http: and https: prefixes from exact src, href, and action
// attributes inside HTML start tags whose values begin with http:// or
// https://, while preserving xmlns, data-src, data-href, non-hierarchical
// http: values, text nodes, and inline script/style content.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\TrimUrls::apply($buffer).
func TrimURLs(input string) (string, error) {
	return TrimURLsWithLimits(input, DefaultLimits())
}

// TrimURLsWithLimits runs [TrimURLs] with explicit resource [Limits].
func TrimURLsWithLimits(input string, limits Limits) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if !containsASCIIFold(input, "http://") && !containsASCIIFold(input, "https://") {
		return input, nil
	}

	tokens := scanHTML(input)
	var out strings.Builder
	out.Grow(len(input))

	for _, tok := range tokens {
		if tok.kind != tokenStartTag || len(tok.attrs) == 0 {
			out.WriteString(input[tok.start:tok.end])
			continue
		}

		cursor := tok.start
		for _, attr := range tok.attrs {
			if !attr.hasValue {
				continue
			}
			attrName := input[attr.nameStart:attr.nameEnd]
			if !equalASCIIFold(attrName, "src") &&
				!equalASCIIFold(attrName, "href") &&
				!equalASCIIFold(attrName, "action") {
				continue
			}
			val := input[attr.valStart:attr.valEnd]
			stripLen := 0
			switch {
			case hasPrefixASCIIFold([]byte(val), "https://"):
				stripLen = len("https:")
			case hasPrefixASCIIFold([]byte(val), "http://"):
				stripLen = len("http:")
			}
			if stripLen == 0 {
				continue
			}
			out.WriteString(input[cursor:attr.valStart])
			cursor = attr.valStart + stripLen
		}
		out.WriteString(input[cursor:tok.end])
	}

	return out.String(), nil
}
