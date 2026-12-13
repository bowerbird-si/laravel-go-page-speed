package pagespeed

import (
	"bytes"
	"io"
	"strings"

	"golang.org/x/net/html"
)

type rawTextKind uint8

const (
	rawNone rawTextKind = iota
	rawScript
	rawStyle
	rawTextarea
	rawTitle
	rawXmp
	rawPlaintext
	rawIframe
	rawNoembed
	rawNoframes
	rawNoscript
)

type attrQuote uint8

const (
	quoteNone attrQuote = iota
	quoteDouble
	quoteSingle
)

type htmlAttr struct {
	start     int
	end       int
	nameStart int
	nameEnd   int
	hasValue  bool
	valStart  int
	valEnd    int
	quote     attrQuote
}

type tokenKind uint8

const (
	tokenText tokenKind = iota
	tokenDoctype
	tokenComment
	tokenStartTag
	tokenEndTag
	tokenRawText
)

type htmlToken struct {
	kind          tokenKind
	start         int
	end           int
	nameStart     int
	nameEnd       int
	attrs         []htmlAttr
	selfClosing   bool
	isConditional bool
	rawKind       rawTextKind
}

// MaxHTMLTokens caps the number of tokenizer tokens an HTML transform can
// scan in one pass. This bounds token metadata on tag-dense input separately
// from the byte limit in [Limits].
const MaxHTMLTokens = 128 * 1024

// scanHTML tokenizes input in a single O(n) pass using golang.org/x/net/html's
// HTML5 tokenizer, producing non-overlapping tokens whose [start:end] byte spans
// partition input with zero gaps or overlaps.
func scanHTML(input string) ([]htmlToken, error) {
	if len(input) == 0 {
		return nil, nil
	}

	z := html.NewTokenizer(strings.NewReader(input))
	var tokens []htmlToken
	offset := 0
	tokenCount := 0
	pendingRaw := rawNone

	for {
		tt := z.Next()
		raw := z.Raw()
		n := len(raw)
		start := offset
		end := offset + n
		offset = end
		if n > 0 {
			if tokenCount == MaxHTMLTokens {
				return nil, ErrTooManyHTMLTokens
			}
			tokenCount++
		}

		if tt == html.ErrorToken {
			if n > 0 {
				if pendingRaw != rawNone {
					tokens = append(tokens, htmlToken{
						kind:    tokenRawText,
						start:   start,
						end:     end,
						rawKind: pendingRaw,
					})
					pendingRaw = rawNone
				} else {
					tokens = appendTextToken(tokens, start, end)
				}
			}
			if z.Err() == io.EOF || n == 0 {
				break
			}
			continue
		}

		if n == 0 {
			continue
		}

		switch tt {
		case html.TextToken:
			if pendingRaw != rawNone {
				tokens = append(tokens, htmlToken{
					kind:    tokenRawText,
					start:   start,
					end:     end,
					rawKind: pendingRaw,
				})
				pendingRaw = rawNone
			} else {
				tokens = appendTextToken(tokens, start, end)
			}

		case html.DoctypeToken:
			pendingRaw = rawNone
			tokens = append(tokens, htmlToken{
				kind:  tokenDoctype,
				start: start,
				end:   end,
			})

		case html.CommentToken:
			pendingRaw = rawNone
			if isClosedHTMLComment(raw) {
				tokens = append(tokens, htmlToken{
					kind:          tokenComment,
					start:         start,
					end:           end,
					isConditional: isIEConditionalComment(raw),
				})
			} else {
				// Bogus comments (<?xml ...?>, <!foo>, </>) or unclosed <!-- at EOF:
				// keep verbatim as text so comment removal never deletes them.
				tokens = appendTextToken(tokens, start, end)
			}

		case html.StartTagToken, html.SelfClosingTagToken:
			pendingRaw = rawNone
			nameStart, nameEnd, attrs, selfClosing := parseStartTagSpans(input, start, end)
			if tt == html.SelfClosingTagToken {
				selfClosing = true
			}
			tok := htmlToken{
				kind:        tokenStartTag,
				start:       start,
				end:         end,
				nameStart:   nameStart,
				nameEnd:     nameEnd,
				attrs:       attrs,
				selfClosing: selfClosing,
			}
			tokens = append(tokens, tok)
			pendingRaw = rawKindForTag(input[nameStart:nameEnd])

		case html.EndTagToken:
			pendingRaw = rawNone
			nameStart, nameEnd := parseEndTagNameSpan(input, start, end)
			tokens = append(tokens, htmlToken{
				kind:      tokenEndTag,
				start:     start,
				end:       end,
				nameStart: nameStart,
				nameEnd:   nameEnd,
			})
		}
	}

	// Defensive guarantee: if tokenizer stopped early on any edge condition,
	// emit remaining bytes verbatim.
	if offset < len(input) {
		tokens = appendTextToken(tokens, offset, len(input))
	}

	return tokens, nil
}

func appendTextToken(tokens []htmlToken, start, end int) []htmlToken {
	if start >= end {
		return tokens
	}
	if len(tokens) > 0 && tokens[len(tokens)-1].kind == tokenText && tokens[len(tokens)-1].end == start {
		tokens[len(tokens)-1].end = end
		return tokens
	}
	return append(tokens, htmlToken{
		kind:  tokenText,
		start: start,
		end:   end,
	})
}

func isClosedHTMLComment(raw []byte) bool {
	if !bytes.HasPrefix(raw, []byte("<!--")) {
		return false
	}
	if len(raw) == 5 && string(raw) == "<!-->" {
		return true
	}
	if len(raw) == 6 && string(raw) == "<!--->" {
		return true
	}
	if len(raw) >= 7 && bytes.HasSuffix(raw, []byte("-->")) {
		return true
	}
	if len(raw) >= 8 && bytes.HasSuffix(raw, []byte("--!>")) {
		return true
	}
	return false
}

func isIEConditionalComment(raw []byte) bool {
	if hasPrefixASCIIFold(raw, "<!--[if") {
		return true
	}
	if hasPrefixASCIIFold(raw, "<!--<![endif]") {
		return true
	}
	if hasSuffixASCIIFold(raw, "<![endif]-->") {
		return true
	}
	return false
}

func rawKindForTag(name string) rawTextKind {
	switch len(name) {
	case 3:
		if equalASCIIFold(name, "xmp") {
			return rawXmp
		}
	case 5:
		if equalASCIIFold(name, "style") {
			return rawStyle
		}
		if equalASCIIFold(name, "title") {
			return rawTitle
		}
	case 6:
		if equalASCIIFold(name, "script") {
			return rawScript
		}
		if equalASCIIFold(name, "iframe") {
			return rawIframe
		}
	case 7:
		if equalASCIIFold(name, "noembed") {
			return rawNoembed
		}
	case 8:
		if equalASCIIFold(name, "textarea") {
			return rawTextarea
		}
		if equalASCIIFold(name, "noframes") {
			return rawNoframes
		}
		if equalASCIIFold(name, "noscript") {
			return rawNoscript
		}
	case 9:
		if equalASCIIFold(name, "plaintext") {
			return rawPlaintext
		}
	}
	return rawNone
}

// parseEndTagNameSpan extracts the tag name byte range inside "</name...>".
func parseEndTagNameSpan(input string, start, end int) (int, int) {
	i := start + 2 // skip "</"
	if i > end {
		return start, start
	}
	nameStart := i
	for i < end {
		c := input[i]
		if isHTMLSpace(c) || c == '/' || c == '>' {
			break
		}
		i++
	}
	return nameStart, i
}

// parseStartTagSpans extracts tag name and WHATWG HTML5 attribute byte spans
// inside a single "<tag ...>" token in linear time.
func parseStartTagSpans(input string, start, end int) (int, int, []htmlAttr, bool) {
	i := start + 1 // skip '<'
	if i >= end {
		return start, start, nil, false
	}
	nameStart := i
	for i < end {
		c := input[i]
		if isHTMLSpace(c) || c == '/' || c == '>' {
			break
		}
		i++
	}
	nameEnd := i

	var attrs []htmlAttr
	selfClosing := false

	for i < end {
		for i < end && isHTMLSpace(input[i]) {
			i++
		}
		if i >= end || input[i] == '>' {
			break
		}
		if input[i] == '/' {
			if i+1 < end && input[i+1] == '>' {
				selfClosing = true
				break
			}
			// Stray '/' outside attribute value: WHATWG switches back to before-attribute-name.
			i++
			continue
		}

		attrStart := i
		attrNameStart := i
		// WHATWG 13.2.5.32: a leading '=' before an attribute name is part of the name.
		if input[i] == '=' {
			i++
		}
		for i < end {
			c := input[i]
			if isHTMLSpace(c) || c == '/' || c == '>' || c == '=' {
				break
			}
			i++
		}
		attrNameEnd := i
		attrEnd := i

		for i < end && isHTMLSpace(input[i]) {
			i++
		}

		attr := htmlAttr{
			start:     attrStart,
			end:       attrEnd,
			nameStart: attrNameStart,
			nameEnd:   attrNameEnd,
		}

		if i < end && input[i] == '=' {
			i++ // consume '='
			for i < end && isHTMLSpace(input[i]) {
				i++
			}
			if i < end && input[i] != '>' {
				if input[i] == '"' || input[i] == '\'' {
					quoteChar := input[i]
					if quoteChar == '"' {
						attr.quote = quoteDouble
					} else {
						attr.quote = quoteSingle
					}
					i++ // opening quote
					attr.hasValue = true
					attr.valStart = i
					for i < end && input[i] != quoteChar {
						i++
					}
					attr.valEnd = i
					if i < end && input[i] == quoteChar {
						i++ // closing quote
					}
					attr.end = i
				} else {
					// Unquoted attribute value: ends at HTML whitespace or '>'.
					// '/' is part of the unquoted value (e.g. src=https://example.com/).
					attr.hasValue = true
					attr.quote = quoteNone
					attr.valStart = i
					for i < end && !isHTMLSpace(input[i]) && input[i] != '>' {
						i++
					}
					attr.valEnd = i
					attr.end = i
				}
			} else {
				// Attribute with trailing '=' right before '>' (missing value).
				attr.hasValue = true
				attr.quote = quoteNone
				attr.valStart = i
				attr.valEnd = i
				attr.end = i
			}
		}

		attrs = append(attrs, attr)
	}

	return nameStart, nameEnd, attrs, selfClosing
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func equalASCIIFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		ca, cb := a[i], b[i]
		if ca == cb {
			continue
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func hasPrefixASCIIFold(b []byte, prefix string) bool {
	if len(b) < len(prefix) {
		return false
	}
	for i := range len(prefix) {
		ca, cb := b[i], prefix[i]
		if ca == cb {
			continue
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func hasSuffixASCIIFold(b []byte, suffix string) bool {
	if len(b) < len(suffix) {
		return false
	}
	return hasPrefixASCIIFold(b[len(b)-len(suffix):], suffix)
}

func containsASCIIFold(haystack, needle string) bool {
	nlen := len(needle)
	if nlen == 0 {
		return true
	}
	if len(haystack) < nlen {
		return false
	}
	n0 := needle[0]
	if n0 >= 'A' && n0 <= 'Z' {
		n0 += 'a' - 'A'
	}
	n0Upper := n0
	if n0 >= 'a' && n0 <= 'z' {
		n0Upper = n0 - ('a' - 'A')
	}
	limit := len(haystack) - nlen
	for i := 0; i <= limit; i++ {
		c := haystack[i]
		if c == n0 || c == n0Upper {
			if equalASCIIFold(haystack[i:i+nlen], needle) {
				return true
			}
		}
	}
	return false
}
