package pagespeed

import (
	"iter"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

var disallowedTransformHeaders = [...]string{
	"Content-Disposition",
	"Content-Range",
	"Trailer",
	"Transfer-Encoding",
	"ETag",
	"Last-Modified",
	"Content-MD5",
	"Content-Digest",
	"Repr-Digest",
	"Digest",
}

var cspHashPrefixes = [...]string{
	"'sha256-",
	"'sha384-",
	"'sha512-",
}

// IsHTMLEligible reports whether an HTTP response with status and headers is
// eligible for HTML optimization transforms.
//
// It rejects:
//   - informational, bodyless, and partial statuses (1xx, 204, 205, 206, 304);
//   - downloads, ranges, trailers, chunked transfer encoding, and pre-computed
//     validators or digests (Content-Disposition, Content-Range, Trailer,
//     Transfer-Encoding, ETag, Last-Modified, Content-MD5, Content-Digest,
//     Repr-Digest, Digest);
//   - non-identity Content-Encoding;
//   - Cache-Control: no-transform;
//   - Content-Security-Policy or Content-Security-Policy-Report-Only headers
//     containing inline hashes ('sha256-', 'sha384-', 'sha512-');
//   - missing Content-Type or any Content-Type whose media type essence is not
//     text/html.
//
// PHP equivalent: PageSpeed::shouldProcessPageSpeed() with stricter HTTP
// integrity guards.
func IsHTMLEligible(status int, headers http.Header) bool {
	if !isTransformableStatus(status) {
		return false
	}

	hasHTMLContentType := false
	for name, values := range headers {
		for _, v := range values {
			if isDisallowedTransformHeader(name) {
				return false
			}
			if equalASCIIFold(name, "Content-Encoding") && !equalASCIIFold(trimOWS(v), "identity") {
				return false
			}
			if equalASCIIFold(name, "Cache-Control") && CacheControlHasDirective(v, "no-transform") {
				return false
			}
			if equalASCIIFold(name, "Content-Security-Policy") ||
				equalASCIIFold(name, "Content-Security-Policy-Report-Only") {
				if containsCSPHash(v) {
					return false
				}
			}
			if equalASCIIFold(name, "Content-Type") {
				if !IsHTMLContentType(v) {
					return false
				}
				hasHTMLContentType = true
			}
		}
	}

	return hasHTMLContentType
}

// IsAPITransformEligible reports whether an HTTP response with status and
// headers is eligible for an API body-rewriting middleware (MinifyJSON or
// APIResponseCompression).
//
// It rejects 1xx, 204, 205, 206, and 304 statuses, downloads, ranges, trailers,
// transfer encodings, pre-computed validators or digests, non-identity
// Content-Encoding, and Cache-Control: no-transform.
func IsAPITransformEligible(status int, headers http.Header) bool {
	if !isTransformableStatus(status) {
		return false
	}
	for name, values := range headers {
		for _, v := range values {
			if isDisallowedTransformHeader(name) {
				return false
			}
			if equalASCIIFold(name, "Content-Encoding") && !equalASCIIFold(trimOWS(v), "identity") {
				return false
			}
			if equalASCIIFold(name, "Cache-Control") && CacheControlHasDirective(v, "no-transform") {
				return false
			}
		}
	}
	return true
}

func isTransformableStatus(status int) bool {
	if status < 200 {
		return false
	}
	switch status {
	case http.StatusNoContent, http.StatusResetContent, http.StatusPartialContent, http.StatusNotModified:
		return false
	default:
		return true
	}
}

func isDisallowedTransformHeader(name string) bool {
	for _, disallowed := range disallowedTransformHeaders {
		if equalASCIIFold(name, disallowed) {
			return true
		}
	}
	return false
}

func containsCSPHash(policy string) bool {
	for _, prefix := range cspHashPrefixes {
		if containsASCIIFold(policy, prefix) {
			return true
		}
	}
	return false
}

// CSPAllowsInlineCSSHoist reports whether the response's CSP headers allow
// hoisting inline style="..." attributes into a <style> block without changing
// whether styles are allowed or blocked.
//
// It returns false when any Content-Security-Policy or
// Content-Security-Policy-Report-Only header differentiates between
// style-src-attr and style-src-elem, or uses nonces/hashes ('nonce-',
// 'sha256-', 'sha384-', 'sha512-', 'unsafe-hashes') on effective style
// directives.
func CSPAllowsInlineCSSHoist(headers http.Header) bool {
	for name, values := range headers {
		if !equalASCIIFold(name, "Content-Security-Policy") &&
			!equalASCIIFold(name, "Content-Security-Policy-Report-Only") {
			continue
		}
		for _, v := range values {
			if !cspPolicyAllowsInlineCSSHoist(v) {
				return false
			}
		}
	}
	return true
}

// HasMetaCSPHashes reports whether input contains a
// <meta http-equiv="Content-Security-Policy"> (or Report-Only) element whose
// decoded content attribute includes an inline hash ('sha256-', 'sha384-', or
// 'sha512-').
func HasMetaCSPHashes(input string) bool {
	for policy := range metaCSPPolicies(input) {
		if containsCSPHash(policy) {
			return true
		}
	}
	return false
}

// MetaCSPAllowsInlineCSSHoist reports whether every
// <meta http-equiv="Content-Security-Policy"> (or Report-Only) element in input
// allows hoisting inline style="..." attributes into a <style> element.
func MetaCSPAllowsInlineCSSHoist(input string) bool {
	for policy := range metaCSPPolicies(input) {
		if !cspPolicyAllowsInlineCSSHoist(policy) {
			return false
		}
	}
	return true
}

// Stream the meta check so a CSP policy beyond the transform token budget
// is still visible without retaining the document's token metadata.
func metaCSPPolicies(input string) iter.Seq[string] {
	return func(yield func(string) bool) {
		if !containsASCIIFold(input, "<meta") {
			return
		}
		z := html.NewTokenizer(strings.NewReader(input))
		offset := 0
		for {
			kind := z.Next()
			if kind == html.ErrorToken {
				return
			}
			start := offset
			offset += len(z.Raw())
			if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
				continue
			}
			name, _ := z.TagName()
			if string(name) != "meta" {
				continue
			}
			_, _, attrs, _ := parseStartTagSpans(input, start, offset)
			var httpEquiv, content string
			var hasEquiv, hasContent bool
			for _, attr := range attrs {
				if !attr.hasValue {
					continue
				}
				name := input[attr.nameStart:attr.nameEnd]
				if !hasEquiv && equalASCIIFold(name, "http-equiv") {
					httpEquiv = strings.TrimSpace(html.UnescapeString(input[attr.valStart:attr.valEnd]))
					hasEquiv = true
				} else if !hasContent && equalASCIIFold(name, "content") {
					content = strings.TrimSpace(html.UnescapeString(input[attr.valStart:attr.valEnd]))
					hasContent = true
				}
			}
			if hasEquiv && hasContent && (equalASCIIFold(httpEquiv, "content-security-policy") ||
				equalASCIIFold(httpEquiv, "content-security-policy-report-only")) && !yield(content) {
				return
			}
		}
	}
}

func cspPolicyAllowsInlineCSSHoist(policy string) bool {
	for single := range strings.SplitSeq(policy, ",") {
		var styleAttr, styleElem, styleSrc, defaultSrc []string
		var hasStyleAttr, hasStyleElem, hasStyleSrc, hasDefaultSrc bool

		for directive := range strings.SplitSeq(single, ";") {
			fields := strings.Fields(directive)
			if len(fields) == 0 {
				continue
			}
			name := fields[0]
			sources := fields[1:]
			switch {
			case equalASCIIFold(name, "style-src-attr") && !hasStyleAttr:
				styleAttr, hasStyleAttr = sources, true
			case equalASCIIFold(name, "style-src-elem") && !hasStyleElem:
				styleElem, hasStyleElem = sources, true
			case equalASCIIFold(name, "style-src") && !hasStyleSrc:
				styleSrc, hasStyleSrc = sources, true
			case equalASCIIFold(name, "default-src") && !hasDefaultSrc:
				defaultSrc, hasDefaultSrc = sources, true
			}
		}

		// Effective directives per CSP3 fallback chain:
		// style-src-attr -> style-src -> default-src
		// style-src-elem -> style-src -> default-src
		var effAttr []string
		var effAttrSet bool
		switch {
		case hasStyleAttr:
			effAttr, effAttrSet = styleAttr, true
		case hasStyleSrc:
			effAttr, effAttrSet = styleSrc, true
		case hasDefaultSrc:
			effAttr, effAttrSet = defaultSrc, true
		}

		var effElem []string
		var effElemSet bool
		switch {
		case hasStyleElem:
			effElem, effElemSet = styleElem, true
		case hasStyleSrc:
			effElem, effElemSet = styleSrc, true
		case hasDefaultSrc:
			effElem, effElemSet = defaultSrc, true
		}

		// If either effective list uses nonces, hashes, or 'unsafe-hashes', hoisting
		// changes whether inline style attributes vs <style> elements execute.
		if (effAttrSet && cspListHasNonceOrHash(effAttr)) || (effElemSet && cspListHasNonceOrHash(effElem)) {
			return false
		}

		// If style-src-attr or style-src-elem explicitly differentiates inline permissions:
		if hasStyleAttr || hasStyleElem {
			attrAllows := !effAttrSet || cspListAllowsUnsafeInline(effAttr)
			elemAllows := !effElemSet || cspListAllowsUnsafeInline(effElem)
			if attrAllows != elemAllows {
				return false
			}
		}
	}
	return true
}

func cspListHasNonceOrHash(list []string) bool {
	for _, tok := range list {
		if hasPrefixASCIIFold([]byte(tok), "'nonce-") ||
			hasPrefixASCIIFold([]byte(tok), "'sha256-") ||
			hasPrefixASCIIFold([]byte(tok), "'sha384-") ||
			hasPrefixASCIIFold([]byte(tok), "'sha512-") ||
			equalASCIIFold(tok, "'unsafe-hashes'") {
			return true
		}
	}
	return false
}

func cspListAllowsUnsafeInline(list []string) bool {
	for _, tok := range list {
		if equalASCIIFold(tok, "'unsafe-inline'") {
			return true
		}
	}
	return false
}

// CacheControlHasDirective reports whether a Cache-Control header value
// contains top-level directive (ASCII case-insensitive), ignoring commas inside
// RFC 9111 quoted-string arguments.
func CacheControlHasDirective(value, directive string) bool {
	found := false
	forEachCacheControlDirective(value, func(name, _ string, _ bool) {
		if equalASCIIFold(name, directive) {
			found = true
		}
	})
	return found
}

// CacheControlDirectiveUint64 parses a top-level numeric Cache-Control
// directive value (such as max-age=60 or s-maxage=30), ignoring commas inside
// RFC 9111 quoted-string arguments.
func CacheControlDirectiveUint64(value, directive string) (uint64, bool) {
	var parsed uint64
	var ok bool
	forEachCacheControlDirective(value, func(name, arg string, hasArg bool) {
		if ok || !hasArg || !equalASCIIFold(name, directive) {
			return
		}
		arg = strings.TrimSpace(arg)
		if len(arg) >= 2 && arg[0] == '"' && arg[len(arg)-1] == '"' {
			arg = arg[1 : len(arg)-1]
		}
		if n, err := strconv.ParseUint(arg, 10, 64); err == nil {
			parsed = n
			ok = true
		}
	})
	return parsed, ok
}

// CacheControlDirectiveIsZero reports whether a Cache-Control header value
// specifies a top-level directive=0 (such as max-age=0).
func CacheControlDirectiveIsZero(value, directive string) bool {
	n, ok := CacheControlDirectiveUint64(value, directive)
	return ok && n == 0
}

func forEachCacheControlDirective(value string, visit func(name, arg string, hasArg bool)) {
	n := len(value)
	i := 0
	for i < n {
		for i < n && (value[i] == ',' || isOWS(value[i])) {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && value[i] != ',' && value[i] != '=' && !isOWS(value[i]) {
			i++
		}
		name := value[nameStart:i]
		for i < n && isOWS(value[i]) {
			i++
		}
		var arg string
		hasArg := false
		if i < n && value[i] == '=' {
			hasArg = true
			i++
			for i < n && isOWS(value[i]) {
				i++
			}
			argStart := i
			if i < n && value[i] == '"' {
				i++
				for i < n {
					if value[i] == '\\' && i+1 < n {
						i += 2
						continue
					}
					if value[i] == '"' {
						i++
						break
					}
					i++
				}
				arg = value[argStart:i]
				for i < n && value[i] != ',' {
					i++
				}
			} else {
				for i < n && value[i] != ',' {
					i++
				}
				arg = trimOWS(value[argStart:i])
			}
		} else {
			for i < n && value[i] != ',' {
				i++
			}
		}
		if name != "" {
			visit(name, arg, hasArg)
		}
		if i < n && value[i] == ',' {
			i++
		}
	}
}

// IsHTMLContentType reports whether value has media type essence text/html.
func IsHTMLContentType(value string) bool {
	return equalASCIIFold(mediaTypeEssence(value), "text/html")
}

// IsJSONContentType reports whether value has media type essence
// application/json or application/vnd.api+json.
func IsJSONContentType(value string) bool {
	essence := mediaTypeEssence(value)
	return equalASCIIFold(essence, "application/json") ||
		equalASCIIFold(essence, "application/vnd.api+json")
}

// IsAPIContentType reports whether value has an API media type essence
// (application/json, application/xml, application/vnd.api+json, and optionally
// text/json when includeTextJSON is true).
func IsAPIContentType(value string, includeTextJSON bool) bool {
	essence := mediaTypeEssence(value)
	if equalASCIIFold(essence, "application/json") ||
		equalASCIIFold(essence, "application/xml") ||
		equalASCIIFold(essence, "application/vnd.api+json") {
		return true
	}
	return includeTextJSON && equalASCIIFold(essence, "text/json")
}

func mediaTypeEssence(value string) string {
	if idx := strings.IndexByte(value, ';'); idx >= 0 {
		value = value[:idx]
	}
	return trimOWS(value)
}

func isOWS(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func trimOWS(s string) string {
	start := 0
	for start < len(s) && isOWS(s[start]) {
		start++
	}
	end := len(s)
	for end > start && isOWS(s[end-1]) {
		end--
	}
	return s[start:end]
}
