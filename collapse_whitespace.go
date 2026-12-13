// Provenance: ported from src/Middleware/CollapseWhitespace.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"bytes"
	"unicode/utf8"
)

// CollapseWhitespace removes comments and collapses redundant HTML whitespace
// while preserving formatted elements (<pre>, <code>, <textarea>, <xmp>,
// <plaintext>), rawtext elements (<script>, <style>, <iframe>, <noembed>,
// <noframes>, <noscript>), and all HTML attribute values verbatim.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\CollapseWhitespace::apply($buffer).
//
// Inputs that do not contain <html or <!doctype (ASCII case-insensitive) are
// returned unchanged. Indented whitespace between sibling tags collapses to a
// single space (> <) for Livewire and Alpine compatibility.
func CollapseWhitespace(input string) (string, error) {
	return CollapseWhitespaceWithLimits(input, DefaultLimits())
}

// CollapseWhitespaceWithLimits runs [CollapseWhitespace] with explicit resource [Limits].
func CollapseWhitespaceWithLimits(input string, limits Limits) (string, error) {
	return collapseWhitespace(input, limits, 0)
}

func collapseWhitespace(input string, limits Limits, maxHTMLTokens int) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if !containsASCIIFold(input, "<html") && !containsASCIIFold(input, "<!doctype") {
		return input, nil
	}

	withoutComments, err := removeComments(input, limits, maxHTMLTokens)
	if err != nil {
		return "", err
	}

	tokens, err := scanHTML(withoutComments, maxHTMLTokens)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	out.Grow(len(withoutComments))

	preserveDepth := 0

	for _, tok := range tokens {
		switch tok.kind {
		case tokenStartTag:
			// HTML5 ignores trailing '/' on non-void elements like <pre/>, so
			// enter preservation regardless of selfClosing.
			if isWhitespacePreservedTag(withoutComments[tok.nameStart:tok.nameEnd]) {
				preserveDepth++
			}
			out.WriteString(withoutComments[tok.start:tok.end])

		case tokenEndTag:
			if isWhitespacePreservedTag(withoutComments[tok.nameStart:tok.nameEnd]) && preserveDepth > 0 {
				preserveDepth--
			}
			out.WriteString(withoutComments[tok.start:tok.end])

		case tokenRawText, tokenDoctype, tokenComment:
			out.WriteString(withoutComments[tok.start:tok.end])

		case tokenText:
			text := withoutComments[tok.start:tok.end]
			if preserveDepth > 0 {
				out.WriteString(text)
			} else {
				collapseTextNode(text, &out)
			}
		}
	}

	return out.String(), nil
}

func isWhitespacePreservedTag(tag string) bool {
	return equalASCIIFold(tag, "pre") ||
		equalASCIIFold(tag, "code") ||
		equalASCIIFold(tag, "textarea") ||
		equalASCIIFold(tag, "xmp") ||
		equalASCIIFold(tag, "plaintext")
}

func collapseTextNode(text string, out *bytes.Buffer) {
	if len(text) == 0 {
		return
	}

	allSpace := true
	hasSpaceByte := false
	for i := range len(text) {
		c := text[i]
		if !isCollapsibleSpace(c) {
			allSpace = false
			break
		}
		if c == ' ' {
			hasSpaceByte = true
		}
	}

	if allSpace {
		if hasSpaceByte && !endsWithByte(out.Bytes(), ' ') {
			out.WriteByte(' ')
		}
		return
	}

	prevWasSpace := endsWithByte(out.Bytes(), ' ')
	for i := 0; i < len(text); {
		c := text[i]
		if c < utf8.RuneSelf {
			if isCollapsibleSpace(c) {
				if !prevWasSpace {
					out.WriteByte(' ')
					prevWasSpace = true
				}
			} else {
				out.WriteByte(c)
				prevWasSpace = false
			}
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		if size <= 0 {
			size = 1
		}
		out.WriteString(text[i : i+size])
		prevWasSpace = false
		i += size
	}
}

func isCollapsibleSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func endsWithByte(b []byte, target byte) bool {
	return len(b) > 0 && b[len(b)-1] == target
}
