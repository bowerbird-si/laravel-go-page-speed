// Provenance: ported from src/Middleware/ApiSecurityHeaders.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import "strconv"

// HeaderPair holds a single HTTP response header name and value.
type HeaderPair struct {
	// Name is the canonical HTTP header field name.
	Name string
	// Value is the header field value.
	Value string
}

// APISecurityHeadersConfig configures the protective headers added by
// [BuildAPISecurityHeaders] and the Laravel APISecurityHeaders middleware.
//
// PHP equivalent: config('laravel-page-speed.api') security header keys.
type APISecurityHeadersConfig struct {
	// ReferrerPolicy is the Referrer-Policy header value.
	ReferrerPolicy string
	// HSTSMaxAge is the Strict-Transport-Security max-age in seconds (HTTPS only).
	HSTSMaxAge uint64
	// HSTSIncludeSubDomains appends "; includeSubDomains" to HSTS when true.
	HSTSIncludeSubDomains bool
	// ContentSecurityPolicy is the Content-Security-Policy header value.
	ContentSecurityPolicy string
	// PermissionsPolicy is the Permissions-Policy header value.
	PermissionsPolicy string
}

// DefaultAPISecurityHeadersConfig returns the PHP v4.4.4 default API security
// header configuration.
func DefaultAPISecurityHeadersConfig() APISecurityHeadersConfig {
	return APISecurityHeadersConfig{
		ReferrerPolicy:        "strict-origin-when-cross-origin",
		HSTSMaxAge:            31536000,
		HSTSIncludeSubDomains: false,
		ContentSecurityPolicy: "default-src 'none'; frame-ancestors 'none'",
		PermissionsPolicy:     "geolocation=(), microphone=(), camera=()",
	}
}

// BuildAPISecurityHeaders builds the protective API response headers for cfg.
// Strict-Transport-Security is included only when isHTTPS is true and
// cfg.HSTSMaxAge > 0.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiSecurityHeaders::addSecurityHeaders().
func BuildAPISecurityHeaders(cfg APISecurityHeadersConfig, isHTTPS bool) []HeaderPair {
	headers := make([]HeaderPair, 0, 7)
	headers = append(headers,
		HeaderPair{Name: "X-Content-Type-Options", Value: "nosniff"},
		HeaderPair{Name: "X-Frame-Options", Value: "DENY"},
		HeaderPair{Name: "X-XSS-Protection", Value: "0"},
	)
	if cfg.ReferrerPolicy != "" {
		headers = append(headers, HeaderPair{Name: "Referrer-Policy", Value: cfg.ReferrerPolicy})
	}
	if isHTTPS && cfg.HSTSMaxAge > 0 {
		hsts := "max-age=" + strconv.FormatUint(cfg.HSTSMaxAge, 10)
		if cfg.HSTSIncludeSubDomains {
			hsts += "; includeSubDomains"
		}
		headers = append(headers, HeaderPair{Name: "Strict-Transport-Security", Value: hsts})
	}
	if cfg.ContentSecurityPolicy != "" {
		headers = append(headers, HeaderPair{Name: "Content-Security-Policy", Value: cfg.ContentSecurityPolicy})
	}
	if cfg.PermissionsPolicy != "" {
		headers = append(headers, HeaderPair{Name: "Permissions-Policy", Value: cfg.PermissionsPolicy})
	}
	return headers
}
