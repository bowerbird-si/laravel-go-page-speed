// Provenance: ported from src/Middleware/TrimUrls.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import "strings"

// TrimURLsOptions configures scheme trimming behavior for [TrimURLsWithOptions].
type TrimURLsOptions struct {
	// AllowHTTPS permits stripping "https:" into protocol-relative "//" URLs.
	//
	// Leave false (the default) unless you know the HTML document itself is
	// served over HTTPS with no overriding non-HTTPS <base href>, so an explicit
	// HTTPS form action, script src, or link is never downgraded to HTTP.
	AllowHTTPS bool
}

// TrimURLs strips http: prefixes from exact src, href, and action attributes
// inside HTML start tags whose values begin with http://, while preserving
// explicit https:// URLs by default so HTTP documents are never downgraded.
//
// Call [TrimURLsForHTTPS] or [TrimURLsWithOptions] with AllowHTTPS=true when
// the document is known to be served over HTTPS.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\TrimUrls::apply($buffer).
func TrimURLs(input string) (string, error) {
	return TrimURLsWithOptions(input, DefaultLimits(), TrimURLsOptions{AllowHTTPS: false})
}

// TrimURLsWithLimits runs [TrimURLs] with explicit resource [Limits], preserving
// explicit https:// URLs by default.
func TrimURLsWithLimits(input string, limits Limits) (string, error) {
	return TrimURLsWithOptions(input, limits, TrimURLsOptions{AllowHTTPS: false})
}

// TrimURLsForHTTPS strips both http: and https: prefixes from exact src, href,
// and action attributes inside HTML start tags when the document is served over
// HTTPS (unless the document contains a <base href> with a non-HTTPS scheme).
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\TrimUrls::apply($buffer)
// on an HTTPS response.
func TrimURLsForHTTPS(input string) (string, error) {
	return TrimURLsWithOptions(input, DefaultLimits(), TrimURLsOptions{AllowHTTPS: true})
}

// TrimURLsWithOptions runs URL scheme trimming with explicit [Limits] and
// [TrimURLsOptions].
func TrimURLsWithOptions(input string, limits Limits, opts TrimURLsOptions) (string, error) {
	if err := limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	if !containsASCIIFold(input, "http://") && (!opts.AllowHTTPS || !containsASCIIFold(input, "https://")) {
		return input, nil
	}

	tokens := scanHTML(input)

	allowHTTPS := opts.AllowHTTPS && !hasNonHTTPSBaseHref(input, tokens)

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
			case allowHTTPS && hasPrefixASCIIFold([]byte(val), "https://"):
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

// hasNonHTTPSBaseHref reports whether the document declares a <base href="...">
// with an explicit scheme other than https (for example http://...), which would
// cause protocol-relative "//" URLs to resolve over that scheme instead of HTTPS.
func hasNonHTTPSBaseHref(input string, tokens []htmlToken) bool {
	for _, tok := range tokens {
		if tok.kind != tokenStartTag || !equalASCIIFold(input[tok.nameStart:tok.nameEnd], "base") {
			continue
		}
		for _, attr := range tok.attrs {
			if !attr.hasValue || !equalASCIIFold(input[attr.nameStart:attr.nameEnd], "href") {
				continue
			}
			href := strings.TrimSpace(input[attr.valStart:attr.valEnd])
			if hasPrefixASCIIFold([]byte(href), "https://") {
				return false
			}
			if strings.HasPrefix(href, "//") || strings.HasPrefix(href, "/") || !hasExplicitScheme(href) {
				return false
			}
			return true
		}
	}
	return false
}

func hasExplicitScheme(raw string) bool {
	for i := range len(raw) {
		c := raw[i]
		if c == ':' {
			return i > 0
		}
		if i == 0 && !isASCIIAlpha(c) {
			return false
		}
		if !(isASCIIAlnum(c) || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	return false
}
