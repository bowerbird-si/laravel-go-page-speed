// Provenance: ported from src/Middleware/InsertDNSPrefetch.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"html"
	"net/netip"
	"net/url"
	"strings"
)

// InsertDNSPrefetch extracts external http:// and https:// hostnames from HTML
// resource tag attributes and injects <link rel="dns-prefetch" href="//host">
// tags directly after the opening <head...> start tag.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\InsertDNSPrefetch::apply($buffer).
//
// Safety guards:
//   - inspects only src and href on <link>, <img>, <a>, <iframe>, <video>,
//     <audio>, and <source>, plus src on <script> start tags;
//   - ignores URLs inside <script>, <style>, JSON-LD blocks, comments, and
//     text nodes;
//   - validates extracted URLs with strict RFC parsing, rejecting userinfo,
//     whitespace, quotes, angle brackets, and non-hostname characters;
//   - deduplicates hosts in document order and supports <head> tags with
//     attributes.
func InsertDNSPrefetch(input string) (string, error) {
	return InsertDNSPrefetchWithLimits(input, DefaultLimits())
}

// InsertDNSPrefetchWithLimits runs [InsertDNSPrefetch] with explicit resource [Limits].
func InsertDNSPrefetchWithLimits(input string, limits Limits) (string, error) {
	return insertDNSPrefetch(input, limits, 0)
}

func insertDNSPrefetch(input string, limits Limits, maxHTMLTokens int) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if !containsASCIIFold(input, "<head") {
		return input, nil
	}

	tokens, err := scanHTML(input, maxHTMLTokens)
	if err != nil {
		return "", err
	}
	headOpenEnd := -1
	for _, tok := range tokens {
		if tok.kind == tokenStartTag && equalASCIIFold(input[tok.nameStart:tok.nameEnd], "head") {
			headOpenEnd = tok.end
			break
		}
	}
	if headOpenEnd < 0 {
		return input, nil
	}

	seen := make(map[string]struct{})
	var hosts []string

	for _, tok := range tokens {
		if tok.kind != tokenStartTag || len(tok.attrs) == 0 {
			continue
		}
		tagName := input[tok.nameStart:tok.nameEnd]
		isScript := equalASCIIFold(tagName, "script")
		if !isScript && !isDNSPrefetchResourceTag(tagName) {
			continue
		}
		for _, attr := range tok.attrs {
			if !attr.hasValue {
				continue
			}
			attrName := input[attr.nameStart:attr.nameEnd]
			if isScript {
				if !equalASCIIFold(attrName, "src") {
					continue
				}
			} else {
				if !equalASCIIFold(attrName, "src") && !equalASCIIFold(attrName, "href") {
					continue
				}
			}
			host, ok := extractSafeExternalHost(input[attr.valStart:attr.valEnd])
			if !ok {
				continue
			}
			if _, exists := seen[host]; !exists {
				seen[host] = struct{}{}
				hosts = append(hosts, host)
			}
		}
	}

	if len(hosts) == 0 {
		return input, nil
	}

	var injection strings.Builder
	for _, host := range hosts {
		injection.WriteString("\n<link rel=\"dns-prefetch\" href=\"//")
		injection.WriteString(html.EscapeString(host))
		injection.WriteString("\">")
	}

	var out strings.Builder
	out.Grow(len(input) + injection.Len())
	out.WriteString(input[:headOpenEnd])
	out.WriteString(injection.String())
	out.WriteString(input[headOpenEnd:])
	return out.String(), nil
}

func isDNSPrefetchResourceTag(tag string) bool {
	switch len(tag) {
	case 1:
		return equalASCIIFold(tag, "a")
	case 3:
		return equalASCIIFold(tag, "img")
	case 4:
		return equalASCIIFold(tag, "link")
	case 5:
		return equalASCIIFold(tag, "video") || equalASCIIFold(tag, "audio")
	case 6:
		return equalASCIIFold(tag, "iframe") || equalASCIIFold(tag, "source")
	default:
		return false
	}
}

func extractSafeExternalHost(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if !hasPrefixASCIIFold([]byte(raw), "http://") && !hasPrefixASCIIFold([]byte(raw), "https://") {
		return "", false
	}
	for i := range len(raw) {
		c := raw[i]
		if c <= 0x20 || c == 0x7f || c == '"' || c == '\'' || c == '<' || c == '>' || c == '\\' {
			return "", false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return "", false
	}
	if !equalASCIIFold(u.Scheme, "http") && !equalASCIIFold(u.Scheme, "https") {
		return "", false
	}
	// Reject percent-encoded bytes or IPv6 zone identifiers in the authority host.
	if strings.ContainsRune(u.Host, '%') {
		return "", false
	}
	host := u.Hostname()
	if host == "" || strings.ContainsRune(host, '%') {
		return "", false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return "", false
		}
		out := addr.String()
		if !isSafeEmittedIPHost(out) {
			return "", false
		}
		if addr.Is6() {
			return "[" + out + "]", true
		}
		return out, true
	}
	lower := strings.ToLower(host)
	if !isValidDNSName(lower) {
		return "", false
	}
	return lower, true
}

func isSafeEmittedIPHost(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

func isValidDNSName(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	if host[0] == '.' || host[len(host)-1] == '.' {
		return false
	}
	labelLen := 0
	for i := range len(host) {
		c := host[i]
		if c == '.' {
			if labelLen == 0 || labelLen > 63 || host[i-1] == '-' {
				return false
			}
			labelLen = 0
			continue
		}
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
		if labelLen == 0 && c == '-' {
			return false
		}
		labelLen++
	}
	return labelLen > 0 && labelLen <= 63 && host[len(host)-1] != '-'
}
