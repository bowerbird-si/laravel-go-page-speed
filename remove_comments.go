// Provenance: ported from src/Middleware/RemoveComments.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RemoveComments removes HTML, CSS (<style>), and JavaScript (<script>)
// comments while preserving IE conditional comments, string/template/regex
// literals, URLs, CSS token boundaries, JavaScript ASI line terminators, and
// safe HTML markup boundaries.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\RemoveComments::apply($buffer).
//
// Safety guards:
//   - runs in strictly linear O(n) time with no per-comment lookahead;
//   - preserves IE conditional comments;
//   - keeps a comment when removing it would join adjacent text into HTML
//     markup, comments, or character references;
//   - leaves non-JavaScript <script> blocks (such as application/ld+json)
//     untouched;
//   - never strips // inside <style> and preserves CSS token boundaries;
//   - preserves ECMAScript line terminators (\n, \r, U+2028, U+2029) required
//     for automatic semicolon insertion (ASI) and prevents closing-tag fusion.
func RemoveComments(input string) (string, error) {
	return RemoveCommentsWithLimits(input, DefaultLimits())
}

// RemoveCommentsWithLimits runs [RemoveComments] with explicit resource [Limits].
func RemoveCommentsWithLimits(input string, limits Limits) (string, error) {
	return removeComments(input, limits, 0)
}

func removeComments(input string, limits Limits, maxHTMLTokens int) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if len(input) == 0 {
		return "", nil
	}

	tokens, err := scanHTML(input, maxHTMLTokens)
	if err != nil {
		return "", err
	}

	// Precompute the next non-removable token span in one O(n) backward pass so
	// adjacent HTML comments never trigger quadratic lookahead.
	type spanRange struct {
		start int
		end   int
		valid bool
	}
	nextSpan := make([]spanRange, len(tokens))
	var upcoming spanRange
	for i := len(tokens) - 1; i >= 0; i-- {
		nextSpan[i] = upcoming
		tok := tokens[i]
		if tok.kind == tokenComment && !tok.isConditional {
			continue
		}
		if tok.start < tok.end {
			upcoming = spanRange{start: tok.start, end: tok.end, valid: true}
		}
	}

	var out bytes.Buffer
	out.Grow(len(input))
	lastScriptIsJS := true
	foreignDepth := 0

	for idx, tok := range tokens {
		switch tok.kind {
		case tokenStartTag:
			tagName := input[tok.nameStart:tok.nameEnd]
			if isForeignRoot(tagName) && !tok.selfClosing {
				foreignDepth++
			}
			if equalASCIIFold(tagName, "script") {
				lastScriptIsJS = isJavaScriptScriptTag(input, tok.attrs)
			}
			out.WriteString(input[tok.start:tok.end])

		case tokenEndTag:
			if isForeignRoot(input[tok.nameStart:tok.nameEnd]) && foreignDepth > 0 {
				foreignDepth--
			}
			out.WriteString(input[tok.start:tok.end])

		case tokenComment:
			// Never strip comments inside foreign <svg>/<math> subtrees where HTML5
			// allows CDATA sections and comment-like text can be literal CDATA bytes.
			if tok.isConditional || foreignDepth > 0 {
				out.WriteString(input[tok.start:tok.end])
				continue
			}
			var nextBytes []byte
			if ns := nextSpan[idx]; ns.valid {
				nextBytes = []byte(input[ns.start:ns.end])
			}
			if commentRemovalWouldCreateMarkup(out.Bytes(), nextBytes) {
				out.WriteString(input[tok.start:tok.end])
			}

		case tokenRawText:
			raw := input[tok.start:tok.end]
			// Inside foreign <svg>/<math> subtrees, rawtext elements may contain
			// literal CDATA sections; preserve them verbatim.
			if foreignDepth > 0 {
				out.WriteString(raw)
				continue
			}
			switch tok.rawKind {
			case rawStyle:
				out.WriteString(stripCSSComments(raw))
			case rawScript:
				if lastScriptIsJS {
					out.WriteString(stripJSComments(raw))
				} else {
					out.WriteString(raw)
				}
			default:
				out.WriteString(raw)
			}

		default:
			out.WriteString(input[tok.start:tok.end])
		}
	}

	return out.String(), nil
}

func commentRemovalWouldCreateMarkup(left, right []byte) bool {
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	l0 := left[len(left)-1]
	r0 := right[0]

	if l0 == '<' && (isASCIIAlpha(r0) || r0 == '/' || r0 == '!' || r0 == '?') {
		return true
	}
	if bytes.HasSuffix(left, []byte("<!")) && (r0 == '-' || isASCIIAlpha(r0) || r0 == '[') {
		return true
	}
	if bytes.HasSuffix(left, []byte("</")) && isASCIIAlpha(r0) {
		return true
	}
	if bytes.HasSuffix(left, []byte("<!-")) && r0 == '-' {
		return true
	}
	if l0 == '&' && (isASCIIAlnum(r0) || r0 == '#') {
		return true
	}
	if spliceCreatesCloseTag(left, right, "]]>") {
		return true
	}
	return false
}

func isJavaScriptScriptTag(input string, attrs []htmlAttr) bool {
	for _, attr := range attrs {
		if !equalASCIIFold(input[attr.nameStart:attr.nameEnd], "type") {
			continue
		}
		if !attr.hasValue {
			return true
		}
		ty := strings.TrimSpace(input[attr.valStart:attr.valEnd])
		if semi := strings.IndexByte(ty, ';'); semi >= 0 {
			ty = strings.TrimSpace(ty[:semi])
		}
		if ty == "" {
			return true
		}
		return equalASCIIFold(ty, "module") ||
			equalASCIIFold(ty, "text/javascript") ||
			equalASCIIFold(ty, "application/javascript") ||
			equalASCIIFold(ty, "text/ecmascript") ||
			equalASCIIFold(ty, "application/ecmascript") ||
			equalASCIIFold(ty, "application/x-javascript") ||
			equalASCIIFold(ty, "text/x-javascript") ||
			equalASCIIFold(ty, "text/jscript") ||
			equalASCIIFold(ty, "text/livescript") ||
			equalASCIIFold(ty, "text/x-ecmascript") ||
			equalASCIIFold(ty, "application/x-ecmascript")
	}
	return true
}

func stripCSSComments(css string) string {
	n := len(css)
	var out bytes.Buffer
	out.Grow(n)

	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < n; {
		c := css[i]
		if escaped {
			_, size := utf8.DecodeRuneInString(css[i:])
			if size <= 0 {
				size = 1
			}
			out.WriteString(css[i : i+size])
			i += size
			escaped = false
			continue
		}

		if inSingle || inDouble {
			if c == '\\' {
				out.WriteByte('\\')
				escaped = true
				i++
				continue
			}
			if (inSingle && c == '\'') || (inDouble && c == '"') {
				inSingle = false
				inDouble = false
			}
			_, size := utf8.DecodeRuneInString(css[i:])
			if size <= 0 {
				size = 1
			}
			out.WriteString(css[i : i+size])
			i += size
			continue
		}

		if c == '\'' {
			inSingle = true
			out.WriteByte('\'')
			i++
			continue
		}
		if c == '"' {
			inDouble = true
			out.WriteByte('"')
			i++
			continue
		}

		if c == '/' && i+1 < n && css[i+1] == '*' {
			commentStart := i
			i += 2
			closed := false
			for i+1 < n {
				if css[i] == '*' && css[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				out.WriteString(css[commentStart:])
				break
			}
			rest := []byte(css[i:])
			if cssCommentMustStay(out.Bytes(), rest) || spliceCreatesCloseTag(out.Bytes(), rest, "</style") {
				out.WriteString(css[commentStart:i])
			}
			continue
		}

		_, size := utf8.DecodeRuneInString(css[i:])
		if size <= 0 {
			size = 1
		}
		out.WriteString(css[i : i+size])
		i += size
	}

	return out.String()
}

func cssCommentMustStay(left, right []byte) bool {
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	l := left[len(left)-1]
	r := right[0]
	if isASCIIWhitespace(l) || isASCIIWhitespace(r) {
		return false
	}
	if (l == '/' && r == '*') || (l == '*' && r == '/') {
		return true
	}
	leftDelim := l == '{' || l == '}' || l == ';' || l == ',' || l == '(' || l == '['
	rightDelim := r == '{' || r == '}' || r == ';' || r == ',' || r == ')' || r == ']'
	return !(leftDelim || rightDelim)
}

func stripJSComments(js string) string {
	const (
		jsCode = iota
		jsSingleQuote
		jsDoubleQuote
		jsTemplate
		jsRegex
	)

	n := len(js)
	var out bytes.Buffer
	out.Grow(n)

	state := jsCode
	inCharClass := false
	escaped := false
	var templateBraceStack []int

	for i := 0; i < n; {
		c := js[i]
		if escaped {
			_, size := utf8.DecodeRuneInString(js[i:])
			if size <= 0 {
				size = 1
			}
			out.WriteString(js[i : i+size])
			i += size
			escaped = false
			continue
		}

		switch state {
		case jsSingleQuote:
			if c == '\\' {
				out.WriteByte('\\')
				escaped = true
				i++
				continue
			}
			if c == '\'' {
				state = jsCode
			}
			_, size := utf8.DecodeRuneInString(js[i:])
			if size <= 0 {
				size = 1
			}
			out.WriteString(js[i : i+size])
			i += size

		case jsDoubleQuote:
			if c == '\\' {
				out.WriteByte('\\')
				escaped = true
				i++
				continue
			}
			if c == '"' {
				state = jsCode
			}
			_, size := utf8.DecodeRuneInString(js[i:])
			if size <= 0 {
				size = 1
			}
			out.WriteString(js[i : i+size])
			i += size

		case jsTemplate:
			if c == '\\' {
				out.WriteByte('\\')
				escaped = true
				i++
				continue
			}
			if c == '`' {
				state = jsCode
				out.WriteByte('`')
				i++
				continue
			}
			if c == '$' && i+1 < n && js[i+1] == '{' {
				templateBraceStack = append(templateBraceStack, 1)
				state = jsCode
				out.WriteString("${")
				i += 2
				continue
			}
			_, size := utf8.DecodeRuneInString(js[i:])
			if size <= 0 {
				size = 1
			}
			out.WriteString(js[i : i+size])
			i += size

		case jsRegex:
			if c == '\\' {
				out.WriteByte('\\')
				escaped = true
				i++
				continue
			}
			if inCharClass {
				if c == ']' {
					inCharClass = false
				}
				_, size := utf8.DecodeRuneInString(js[i:])
				if size <= 0 {
					size = 1
				}
				out.WriteString(js[i : i+size])
				i += size
				continue
			}
			if c == '[' {
				inCharClass = true
				out.WriteByte('[')
				i++
				continue
			}
			if c == '/' {
				state = jsCode
				out.WriteByte('/')
				i++
				for i < n && isASCIIAlpha(js[i]) {
					out.WriteByte(js[i])
					i++
				}
				continue
			}
			if jsLineTerminatorLen(js[i:]) > 0 {
				state = jsCode
			}
			_, size := utf8.DecodeRuneInString(js[i:])
			if size <= 0 {
				size = 1
			}
			out.WriteString(js[i : i+size])
			i += size

		case jsCode:
			if c == '\'' {
				state = jsSingleQuote
				out.WriteByte('\'')
				i++
				continue
			}
			if c == '"' {
				state = jsDoubleQuote
				out.WriteByte('"')
				i++
				continue
			}
			if c == '`' {
				state = jsTemplate
				out.WriteByte('`')
				i++
				continue
			}
			if c == '{' && len(templateBraceStack) > 0 {
				templateBraceStack[len(templateBraceStack)-1]++
				out.WriteByte('{')
				i++
				continue
			}
			if c == '}' && len(templateBraceStack) > 0 {
				top := len(templateBraceStack) - 1
				templateBraceStack[top]--
				out.WriteByte('}')
				i++
				if templateBraceStack[top] == 0 {
					templateBraceStack = templateBraceStack[:top]
					state = jsTemplate
				}
				continue
			}

			// Multi-line comment /* ... */
			if c == '/' && i+1 < n && js[i+1] == '*' {
				commentStart := i
				i += 2
				closed := false
				hadLineTerm := false
				for i+1 < n {
					if lt := jsLineTerminatorLen(js[i:]); lt > 0 {
						hadLineTerm = true
						i += lt
						continue
					}
					if js[i] == '*' && js[i+1] == '/' {
						i += 2
						closed = true
						break
					}
					i++
				}
				if !closed {
					out.WriteString(js[commentStart:])
					break
				}
				commentText := js[commentStart:i]
				// Preserve comments containing HTML5 script-data escape-state tokens
				// so browser HTML tokenization boundaries never shift.
				if containsScriptEscapeToken(commentText) {
					out.WriteString(commentText)
					continue
				}
				rest := []byte(js[i:])
				if hadLineTerm {
					if !endsWithJSLineTerminator(out.Bytes()) && jsLineTerminatorLen(js[i:]) == 0 {
						out.WriteByte('\n')
					}
				} else if needsJSSeparator(out.Bytes(), rest) ||
					spliceCreatesScriptStateToken(out.Bytes(), rest) {
					out.WriteByte(' ')
				}
				continue
			}

			// Single-line comment // ...
			if c == '/' && i+1 < n && js[i+1] == '/' {
				commentStart := i
				i += 2
				for i < n && jsLineTerminatorLen(js[i:]) == 0 {
					i++
				}
				commentText := js[commentStart:i]
				if containsScriptEscapeToken(commentText) {
					out.WriteString(commentText)
					if lt := jsLineTerminatorLen(js[i:]); lt > 0 {
						out.WriteString(js[i : i+lt])
						i += lt
					}
					continue
				}
				if lt := jsLineTerminatorLen(js[i:]); lt > 0 {
					out.WriteString(js[i : i+lt])
					i += lt
				} else if spliceCreatesScriptStateToken(out.Bytes(), []byte(js[i:])) {
					out.WriteByte(' ')
				}
				continue
			}

			// Potential regex literal
			if c == '/' && isRegexStartContext(out.Bytes()) {
				state = jsRegex
				inCharClass = false
				out.WriteByte('/')
				i++
				continue
			}

			_, size := utf8.DecodeRuneInString(js[i:])
			if size <= 0 {
				size = 1
			}
			out.WriteString(js[i : i+size])
			i += size
		}
	}

	return out.String()
}

func jsLineTerminatorLen(s string) int {
	if len(s) == 0 {
		return 0
	}
	if s[0] == '\r' {
		if len(s) > 1 && s[1] == '\n' {
			return 2
		}
		return 1
	}
	if s[0] == '\n' {
		return 1
	}
	if len(s) >= 3 && s[0] == 0xE2 && s[1] == 0x80 && (s[2] == 0xA8 || s[2] == 0xA9) {
		return 3
	}
	return 0
}

func endsWithJSLineTerminator(b []byte) bool {
	n := len(b)
	if n == 0 {
		return false
	}
	if b[n-1] == '\n' || b[n-1] == '\r' {
		return true
	}
	return n >= 3 && b[n-3] == 0xE2 && b[n-2] == 0x80 && (b[n-1] == 0xA8 || b[n-1] == 0xA9)
}

func isRegexStartContext(out []byte) bool {
	k := len(out)
	for k > 0 && isASCIIWhitespace(out[k-1]) {
		k--
	}
	if k == 0 {
		return true
	}
	prev := out[k-1]
	switch prev {
	case '=', '(', '[', ',', ':', '?', '!', '{', '}', ';', '+', '-', '*', '/', '%', '&', '|', '^', '~', '<', '>':
		return true
	}
	if isJSIdentPart(prev) {
		end := k
		for k > 0 && isJSIdentPart(out[k-1]) {
			k--
		}
		switch string(out[k:end]) {
		case "return", "case", "throw", "typeof", "void", "delete", "in", "instanceof", "of", "new", "else", "do", "yield", "await":
			return true
		}
	}
	return false
}

func isJSIdentPart(b byte) bool {
	return isASCIIAlnum(b) || b == '_' || b == '$'
}

func isJSIdentRune(r rune) bool {
	if r < utf8.RuneSelf {
		return isJSIdentPart(byte(r)) || r == '\\'
	}
	// ECMAScript IdentifierStart / IdentifierPart: Unicode ID_Start, ID_Continue,
	// Letter_Number (Nl), Other_ID_Start (e.g. U+2118 ℘), Other_ID_Continue, ZWNJ, ZWJ.
	return unicode.IsLetter(r) ||
		unicode.IsDigit(r) ||
		unicode.Is(unicode.Nl, r) ||
		unicode.Is(unicode.Mn, r) ||
		unicode.Is(unicode.Mc, r) ||
		unicode.Is(unicode.Pc, r) ||
		unicode.Is(unicode.Other_ID_Start, r) ||
		unicode.Is(unicode.Other_ID_Continue, r) ||
		r == '\u200C' ||
		r == '\u200D'
}

func needsJSSeparator(left, right []byte) bool {
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	lr, _ := utf8.DecodeLastRune(left)
	rr, _ := utf8.DecodeRune(right)
	if isJSIdentRune(lr) && isJSIdentRune(rr) {
		return true
	}
	l := left[len(left)-1]
	r := right[0]
	if (l == '+' && r == '+') ||
		(l == '-' && r == '-') ||
		(l == '/' && (r == '/' || r == '*')) ||
		(l == '<' && r == '!') ||
		(l == '-' && r == '>') ||
		(l == '.' && (r == '.' || (r >= '0' && r <= '9'))) {
		return true
	}
	return false
}

func containsScriptEscapeToken(s string) bool {
	return containsASCIIFold(s, "<!--") ||
		containsASCIIFold(s, "-->") ||
		containsASCIIFold(s, "<script") ||
		containsASCIIFold(s, "</script")
}

func spliceCreatesScriptStateToken(left, right []byte) bool {
	return spliceCreatesCloseTag(left, right, "</script") ||
		spliceCreatesCloseTag(left, right, "<script") ||
		spliceCreatesHTMLCommentInScript(left, right)
}

func spliceCreatesCloseTag(left, right []byte, closeTag string) bool {
	clen := len(closeTag)
	if clen <= 1 {
		return false
	}
	maxLeft := min(clen-1, len(left))
	maxRight := min(clen-1, len(right))
	if maxLeft == 0 || maxRight == 0 {
		return false
	}
	var buf [32]byte
	combined := buf[:0]
	combined = append(combined, left[len(left)-maxLeft:]...)
	combined = append(combined, right[:maxRight]...)
	return containsASCIIFold(string(combined), closeTag)
}

func spliceCreatesHTMLCommentInScript(left, right []byte) bool {
	return spliceCreatesCloseTag(left, right, "<!--") || spliceCreatesCloseTag(left, right, "-->")
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIAlnum(b byte) bool {
	return isASCIIAlpha(b) || (b >= '0' && b <= '9')
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}
