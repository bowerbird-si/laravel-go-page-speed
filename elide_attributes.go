// Provenance: ported from src/Middleware/ElideAttributes.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import "strings"

// ElideAttributes removes redundant method="get" on <form> elements and
// simplifies disabled=... and selected=... to boolean attributes inside HTML
// start tags while preserving ng-disabled and non-tag content.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ElideAttributes::apply($buffer).
func ElideAttributes(input string) (string, error) {
	return ElideAttributesWithLimits(input, DefaultLimits())
}

// ElideAttributesWithLimits runs [ElideAttributes] with explicit resource [Limits].
func ElideAttributesWithLimits(input string, limits Limits) (string, error) {
	return elideAttributes(input, limits, 0)
}

func elideAttributes(input string, limits Limits, maxHTMLTokens int) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if !containsASCIIFold(input, "method") &&
		!containsASCIIFold(input, "disabled") &&
		!containsASCIIFold(input, "selected") {
		return input, nil
	}

	tokens, err := scanHTML(input, maxHTMLTokens)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.Grow(len(input))

	for _, tok := range tokens {
		if tok.kind != tokenStartTag || len(tok.attrs) == 0 {
			out.WriteString(input[tok.start:tok.end])
			continue
		}

		isForm := equalASCIIFold(input[tok.nameStart:tok.nameEnd], "form")
		methodCount, disabledCount, selectedCount := 0, 0, 0
		for _, attr := range tok.attrs {
			attrName := input[attr.nameStart:attr.nameEnd]
			switch {
			case isForm && equalASCIIFold(attrName, "method"):
				methodCount++
			case equalASCIIFold(attrName, "disabled"):
				disabledCount++
			case equalASCIIFold(attrName, "selected"):
				selectedCount++
			}
		}

		cursor := tok.start

		for _, attr := range tok.attrs {
			attrName := input[attr.nameStart:attr.nameEnd]
			// Never delete the first method="get" if a duplicate method attribute
			// exists on the same <form>, because removing the first would promote
			// the previously ignored duplicate.
			if isForm && methodCount == 1 && attr.hasValue && equalASCIIFold(attrName, "method") &&
				equalASCIIFold(input[attr.valStart:attr.valEnd], "get") {
				removeStart := attr.start
				for removeStart > cursor && isHTMLSpace(input[removeStart-1]) {
					removeStart--
				}
				out.WriteString(input[cursor:removeStart])
				if removeStart < attr.start &&
					attr.end < tok.end &&
					!isHTMLSpace(input[attr.end]) &&
					input[attr.end] != '>' {
					out.WriteByte(' ')
				}
				cursor = attr.end
				continue
			}

			if attr.hasValue &&
				((equalASCIIFold(attrName, "disabled") && disabledCount == 1) ||
					(equalASCIIFold(attrName, "selected") && selectedCount == 1)) {
				out.WriteString(input[cursor:attr.start])
				out.WriteString(attrName)
				if attr.end < tok.end && !isHTMLSpace(input[attr.end]) && input[attr.end] != '>' && input[attr.end] != '/' {
					out.WriteByte(' ')
				}
				cursor = attr.end
				continue
			}
		}

		out.WriteString(input[cursor:tok.end])
	}

	return out.String(), nil
}
