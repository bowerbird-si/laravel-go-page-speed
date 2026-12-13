// Provenance: ported from src/Middleware/DeferJavascript.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import "strings"

// DeferJavascript adds the defer attribute to external <script src="..."> start
// tags unless defer or data-pagespeed-no-defer is already present.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\DeferJavascript::apply($buffer).
//
// Safety guards:
//   - operates only on real <script> start tags with an exact src attribute
//     (never matching data-src or <script> substrings inside inline JS strings);
//   - formats the appended attribute with a single leading space.
func DeferJavascript(input string) (string, error) {
	return DeferJavascriptWithLimits(input, DefaultLimits())
}

// DeferJavascriptWithLimits runs [DeferJavascript] with explicit resource [Limits].
func DeferJavascriptWithLimits(input string, limits Limits) (string, error) {
	return deferJavascript(input, limits, 0)
}

func deferJavascript(input string, limits Limits, maxHTMLTokens int) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if !containsASCIIFold(input, "<script") {
		return input, nil
	}

	tokens, err := scanHTML(input, maxHTMLTokens)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.Grow(len(input) + 32)

	for _, tok := range tokens {
		if tok.kind != tokenStartTag ||
			len(tok.attrs) == 0 ||
			!equalASCIIFold(input[tok.nameStart:tok.nameEnd], "script") {
			out.WriteString(input[tok.start:tok.end])
			continue
		}

		hasSrc := false
		skipDefer := false
		for _, attr := range tok.attrs {
			name := input[attr.nameStart:attr.nameEnd]
			if equalASCIIFold(name, "src") && attr.hasValue && attr.valStart < attr.valEnd {
				hasSrc = true
			} else if equalASCIIFold(name, "defer") || equalASCIIFold(name, "data-pagespeed-no-defer") {
				skipDefer = true
			}
		}

		if !hasSrc || skipDefer || tok.end-tok.start < 2 || input[tok.end-1] != '>' {
			out.WriteString(input[tok.start:tok.end])
			continue
		}

		insertAt := tok.end - 1
		if tok.selfClosing && insertAt > tok.start && input[insertAt-1] == '/' {
			insertAt--
		}
		out.WriteString(input[tok.start:insertAt])
		if insertAt > tok.start && !isHTMLSpace(input[insertAt-1]) {
			out.WriteByte(' ')
		}
		out.WriteString("defer")
		out.WriteString(input[insertAt:tok.end])
	}

	return out.String(), nil
}
