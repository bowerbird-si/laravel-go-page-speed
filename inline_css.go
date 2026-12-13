// Provenance: ported from src/Middleware/InlineCss.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"strconv"
	"strings"
)

// InlineCSS extracts safe inline style="..." attributes into a <style> block
// inserted before </head> using deterministic per-call class names
// (page_speed_1, page_speed_2, ...).
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\InlineCss::apply($buffer).
//
// Safety guards:
//   - inspects only real HTML start tags outside foreign <svg> and <math>
//     subtrees (never rawtext elements, text nodes, or comments);
//   - leaves input unchanged when no real </head> end tag exists;
//   - starts generated class IDs past any existing page_speed_N token in the
//     document;
//   - skips elements with duplicate style attributes and leaves any style
//     attribute inline if its value contains CSS comments, entities, escapes,
//     braces, angle brackets, @import, closing tags, NUL bytes, or unbalanced
//     quotes/parentheses;
//   - splices attributes in place without rebuilding unrelated attributes,
//     preserving framework bindings (ng-class, :class, v-bind:class,
//     data-*-class).
func InlineCSS(input string) (string, error) {
	return InlineCSSWithLimits(input, DefaultLimits())
}

// InlineCSSWithLimits runs [InlineCSS] with explicit resource [Limits].
func InlineCSSWithLimits(input string, limits Limits) (string, error) {
	return inlineCSS(input, limits, 0)
}

func inlineCSS(input string, limits Limits, maxHTMLTokens int) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if !containsASCIIFold(input, "style=") {
		return input, nil
	}
	if HasMetaCSPHashes(input) || !MetaCSPAllowsInlineCSSHoist(input) {
		return input, nil
	}

	tokens, err := scanHTML(input, maxHTMLTokens)
	if err != nil {
		return "", err
	}

	headCloseIdx := -1
	for i, tok := range tokens {
		if tok.kind == tokenEndTag && equalASCIIFold(input[tok.nameStart:tok.nameEnd], "head") {
			headCloseIdx = i
			break
		}
	}
	if headCloseIdx < 0 {
		return input, nil
	}

	nextID := maxExistingPageSpeedID(input) + 1
	styleToClass := make(map[string]string)
	type cssRule struct {
		className string
		css       string
	}
	var orderedRules []cssRule
	tagRewrites := make(map[int]string)
	foreignDepth := 0

	for idx, tok := range tokens {
		switch tok.kind {
		case tokenEndTag:
			if isForeignRoot(input[tok.nameStart:tok.nameEnd]) && foreignDepth > 0 {
				foreignDepth--
			}
		case tokenStartTag:
			tagName := input[tok.nameStart:tok.nameEnd]
			entersForeign := isForeignRoot(tagName)
			if entersForeign && !tok.selfClosing {
				foreignDepth++
			}
			if foreignDepth > 0 || entersForeign {
				continue
			}

			firstStyleIdx := -1
			hasDuplicateStyle := false
			firstClassIdx := -1

			for aIdx, attr := range tok.attrs {
				attrName := input[attr.nameStart:attr.nameEnd]
				if equalASCIIFold(attrName, "style") {
					if firstStyleIdx < 0 {
						firstStyleIdx = aIdx
					} else {
						hasDuplicateStyle = true
					}
				} else if firstClassIdx < 0 && equalASCIIFold(attrName, "class") {
					firstClassIdx = aIdx
				}
			}

			if hasDuplicateStyle || firstStyleIdx < 0 {
				continue
			}

			styleAttr := tok.attrs[firstStyleIdx]
			if !styleAttr.hasValue || styleAttr.quote != quoteDouble {
				continue
			}
			css := input[styleAttr.valStart:styleAttr.valEnd]
			if !isSafeInlineCSSValue(css) {
				continue
			}

			var firstClass *htmlAttr
			if firstClassIdx >= 0 {
				firstClass = &tok.attrs[firstClassIdx]
			}
			if firstClass != nil && !canSpliceClassAttr(input, *firstClass) {
				continue
			}

			className, ok := styleToClass[css]
			if !ok {
				className = "page_speed_" + strconv.FormatUint(nextID, 10)
				nextID++
				styleToClass[css] = className
				orderedRules = append(orderedRules, cssRule{className: className, css: css})
			}

			rewritten := spliceTagStyleAndClass(input, tok.start, tok.end, styleAttr, firstClass, className)
			tagRewrites[idx] = rewritten
		}
	}

	if len(orderedRules) == 0 {
		return input, nil
	}

	var styleBlock strings.Builder
	styleBlock.WriteString("\n<style>")
	for i, rule := range orderedRules {
		if i > 0 {
			styleBlock.WriteByte(' ')
		}
		styleBlock.WriteByte('.')
		styleBlock.WriteString(rule.className)
		styleBlock.WriteString("{ ")
		styleBlock.WriteString(rule.css)
		styleBlock.WriteString(" }")
	}
	styleBlock.WriteString("</style>\n")

	var out strings.Builder
	out.Grow(len(input) + styleBlock.Len())
	for idx, tok := range tokens {
		if idx == headCloseIdx {
			out.WriteString(styleBlock.String())
		}
		if rewritten, ok := tagRewrites[idx]; ok {
			out.WriteString(rewritten)
		} else {
			out.WriteString(input[tok.start:tok.end])
		}
	}
	return out.String(), nil
}

func canSpliceClassAttr(input string, classAttr htmlAttr) bool {
	if !classAttr.hasValue || classAttr.quote != quoteNone {
		return true
	}
	existing := input[classAttr.valStart:classAttr.valEnd]
	// Unquoted class value containing both '"' and '\'' cannot be safely re-quoted.
	return !(strings.ContainsRune(existing, '"') && strings.ContainsRune(existing, '\''))
}

func spliceTagStyleAndClass(input string, tagStart, tagEnd int, styleAttr htmlAttr, firstClass *htmlAttr, newClass string) string {
	if firstClass == nil {
		var b strings.Builder
		b.Grow((tagEnd - tagStart) + len(newClass) + 8)
		b.WriteString(input[tagStart:styleAttr.start])
		b.WriteString(`class="`)
		b.WriteString(newClass)
		b.WriteByte('"')
		b.WriteString(input[styleAttr.end:tagEnd])
		return b.String()
	}

	removeStart := styleAttr.start
	for removeStart > tagStart && isHTMLSpace(input[removeStart-1]) {
		removeStart--
	}
	removeEnd := styleAttr.end
	styleReplacement := ""
	if removeStart < styleAttr.start &&
		removeEnd < tagEnd &&
		!isHTMLSpace(input[removeEnd]) &&
		input[removeEnd] != '>' {
		styleReplacement = " "
	}

	className := input[firstClass.nameStart:firstClass.nameEnd]
	var classReplacement string
	if !firstClass.hasValue {
		classReplacement = className + `="` + newClass + `"`
	} else {
		existing := input[firstClass.valStart:firstClass.valEnd]
		switch firstClass.quote {
		case quoteDouble:
			if strings.TrimSpace(existing) == "" {
				classReplacement = className + `="` + newClass + `"`
			} else {
				classReplacement = className + `="` + existing + " " + newClass + `"`
			}
		case quoteSingle:
			if strings.TrimSpace(existing) == "" {
				classReplacement = className + `='` + newClass + `'`
			} else {
				classReplacement = className + `='` + existing + " " + newClass + `'`
			}
		case quoteNone:
			if existing == "" {
				classReplacement = className + `="` + newClass + `"`
			} else if !strings.ContainsRune(existing, '"') {
				classReplacement = className + `="` + existing + " " + newClass + `"`
			} else {
				classReplacement = className + `='` + existing + " " + newClass + `'`
			}
		}
	}

	type spanEdit struct {
		start int
		end   int
		rep   string
	}
	styleEdit := spanEdit{start: removeStart, end: removeEnd, rep: styleReplacement}
	classEdit := spanEdit{start: firstClass.start, end: firstClass.end, rep: classReplacement}

	var first, second spanEdit
	if classEdit.start < styleEdit.start {
		if styleEdit.start < classEdit.end {
			styleEdit.start = classEdit.end
		}
		first, second = classEdit, styleEdit
	} else {
		first, second = styleEdit, classEdit
	}

	var b strings.Builder
	b.Grow((tagEnd - tagStart) + len(newClass) + 8)
	b.WriteString(input[tagStart:first.start])
	b.WriteString(first.rep)
	b.WriteString(input[first.end:second.start])
	b.WriteString(second.rep)
	b.WriteString(input[second.end:tagEnd])
	return b.String()
}

func isForeignRoot(tag string) bool {
	return equalASCIIFold(tag, "svg") || equalASCIIFold(tag, "math")
}

func isSafeInlineCSSValue(css string) bool {
	if strings.TrimSpace(css) == "" {
		return false
	}
	// Reject structural CSS/HTML delimiters, escapes, entities, comments, and NUL
	// everywhere before quote tracking so bad-URL or string tokenizer divergences
	// can never allow rule breakout or tag closure.
	for i := range len(css) {
		c := css[i]
		if c == 0 || c == '&' || c == '\\' || c == '{' || c == '}' || c == '<' || c == '>' {
			return false
		}
		if i+1 < len(css) {
			if (c == '/' && css[i+1] == '*') || (c == '*' && css[i+1] == '/') {
				return false
			}
		}
	}
	if containsASCIIFold(css, "</style") ||
		containsASCIIFold(css, "<!--") ||
		containsASCIIFold(css, "-->") ||
		containsASCIIFold(css, "@import") {
		return false
	}

	inSingle := false
	inDouble := false
	parenDepth := 0

	for i := range len(css) {
		c := css[i]
		if inSingle {
			if c == '\n' || c == '\r' || c == '\f' {
				return false
			}
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\n' || c == '\r' || c == '\f' {
				return false
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			// Reject quotes appearing mid-token inside parentheses (such as unquoted url(...)).
			if parenDepth > 0 && i > 0 && !isHTMLSpace(css[i-1]) && css[i-1] != '(' {
				return false
			}
			inSingle = true
		case '"':
			if parenDepth > 0 && i > 0 && !isHTMLSpace(css[i-1]) && css[i-1] != '(' {
				return false
			}
			inDouble = true
		case '(':
			parenDepth++
		case ')':
			if parenDepth == 0 {
				return false
			}
			parenDepth--
		}
	}

	return !inSingle && !inDouble && parenDepth == 0
}

func maxExistingPageSpeedID(input string) uint64 {
	const prefix = "page_speed_"
	var maxID uint64
	for i := 0; i+len(prefix) < len(input); {
		idx := strings.Index(input[i:], prefix)
		if idx < 0 {
			break
		}
		start := i + idx + len(prefix)
		j := start
		for j < len(input) && input[j] >= '0' && input[j] <= '9' {
			j++
		}
		if j > start {
			if num, err := strconv.ParseUint(input[start:j], 10, 64); err == nil && num > maxID {
				maxID = num
			}
		}
		i = j
	}
	return maxID
}
