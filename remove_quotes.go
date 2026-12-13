// Provenance: ported from src/Middleware/RemoveQuotes.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import "strings"

// RemoveQuotes strips self-closing /> slashes on HTML5 void elements and
// removes optional double quotes from safe targeted attributes (src, width,
// height, name, charset, align, border, crossorigin, type).
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\RemoveQuotes::apply($buffer).
//
// Safety guards:
//   - removes trailing /> only on HTML5 void elements ([VoidElements]), never
//     altering non-void elements (such as SVG <path .../>) or /> inside quoted
//     attribute values;
//   - unquotes only exact targeted attribute names (preserving :src, :type,
//     :width) when the value is valid unquoted HTML5 (non-empty, free of
//     whitespace, quotes, equals, angle brackets, backticks, and NUL, and not
//     ending with / on the final attribute), and only when separated from any
//     following attribute.
func RemoveQuotes(input string) (string, error) {
	return RemoveQuotesWithLimits(input, DefaultLimits())
}

// RemoveQuotesWithLimits runs [RemoveQuotes] with explicit resource [Limits].
func RemoveQuotesWithLimits(input string, limits Limits) (string, error) {
	return removeQuotes(input, limits, 0)
}

func removeQuotes(input string, limits Limits, maxHTMLTokens int) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}

	tokens, err := scanHTML(input, maxHTMLTokens)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.Grow(len(input))

	for _, tok := range tokens {
		if tok.kind != tokenStartTag {
			out.WriteString(input[tok.start:tok.end])
			continue
		}

		stripSelfClose := tok.selfClosing &&
			tok.end-tok.start >= 2 &&
			input[tok.end-2] == '/' &&
			input[tok.end-1] == '>' &&
			IsVoidElement(input[tok.nameStart:tok.nameEnd])

		cursor := tok.start
		for aIdx, attr := range tok.attrs {
			if !attr.hasValue || attr.quote != quoteDouble {
				continue
			}
			if !isUnquotableAttrName(input[attr.nameStart:attr.nameEnd]) {
				continue
			}
			val := input[attr.valStart:attr.valEnd]
			isLast := aIdx == len(tok.attrs)-1
			if !isSafeUnquotedHTML5Value(val, isLast) {
				continue
			}
			// Verify the closing quote is separated from any adjacent attribute so
			// removing quotes never absorbs the next attribute (e.g. src="a"alt="b")
			// or a retained trailing '/' on non-void elements (e.g. <svg><path src="a"/></svg>).
			if attr.end < tok.end {
				next := input[attr.end]
				atStrippedSelfClose := stripSelfClose && attr.end == tok.end-2 && next == '/'
				if !isHTMLSpace(next) && next != '>' && !atStrippedSelfClose {
					continue
				}
			}
			// Opening quote is at attr.valStart - 1; closing quote is at attr.end - 1.
			openQuote := attr.valStart - 1
			closeQuote := attr.end - 1
			if openQuote < cursor || closeQuote < attr.valEnd || input[openQuote] != '"' || input[closeQuote] != '"' {
				continue
			}
			out.WriteString(input[cursor:openQuote])
			out.WriteString(val)
			cursor = attr.end
		}

		if stripSelfClose && cursor <= tok.end-2 {
			out.WriteString(input[cursor : tok.end-2])
			out.WriteByte('>')
		} else {
			out.WriteString(input[cursor:tok.end])
		}
	}

	return out.String(), nil
}

func isUnquotableAttrName(name string) bool {
	switch len(name) {
	case 3:
		return equalASCIIFold(name, "src")
	case 4:
		return equalASCIIFold(name, "name") || equalASCIIFold(name, "type")
	case 5:
		return equalASCIIFold(name, "width") || equalASCIIFold(name, "align")
	case 6:
		return equalASCIIFold(name, "height") || equalASCIIFold(name, "border")
	case 7:
		return equalASCIIFold(name, "charset")
	case 11:
		return equalASCIIFold(name, "crossorigin")
	default:
		return false
	}
}

func isSafeUnquotedHTML5Value(val string, isLastAttr bool) bool {
	if len(val) == 0 {
		return false
	}
	if isLastAttr && val[len(val)-1] == '/' {
		return false
	}
	for i := range len(val) {
		c := val[i]
		if isHTMLSpace(c) || c == '"' || c == '\'' || c == '=' || c == '<' || c == '>' || c == '`' || c == 0 {
			return false
		}
	}
	return true
}
