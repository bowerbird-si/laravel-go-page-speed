# Migrating from PHP

Mapping from `renatomarinho/laravel-page-speed` v4.4.4 PHP classes and config keys to `laravel-go-page-speed`, along with every deliberate difference recorded in `parity.toml`.

## Class and function mapping

| PHP (`VinkiusLabs\LaravelPageSpeed\...`) | Go (`pagespeed` / `laravelpagespeed`) |
| --- | --- |
| `ServiceProvider` | `laravelpagespeed.New(...)` (`*laravelpagespeed.Package`) |
| `Middleware\InlineCss` | `laravelpagespeed.InlineCSS{}` / `pagespeed.InlineCSS()` |
| `Middleware\ElideAttributes` | `laravelpagespeed.ElideAttributes{}` / `pagespeed.ElideAttributes()` |
| `Middleware\InsertDNSPrefetch` | `laravelpagespeed.InsertDNSPrefetch{}` / `pagespeed.InsertDNSPrefetch()` |
| `Middleware\RemoveComments` | `laravelpagespeed.RemoveComments{}` / `pagespeed.RemoveComments()` |
| `Middleware\TrimUrls` | `laravelpagespeed.TrimURLs{}` / `pagespeed.TrimURLs()` |
| `Middleware\RemoveQuotes` | `laravelpagespeed.RemoveQuotes{}` / `pagespeed.RemoveQuotes()` |
| `Middleware\CollapseWhitespace` | `laravelpagespeed.CollapseWhitespace{}` / `pagespeed.CollapseWhitespace()` |
| `Middleware\DeferJavascript` | `laravelpagespeed.DeferJavascript{}` / `pagespeed.DeferJavascript()` |
| `Middleware\MinifyJson` | `laravelpagespeed.MinifyJSON{}` / `pagespeed.MinifyJSON()` |
| `Middleware\ApiETag` | `laravelpagespeed.APIETag{}` / `pagespeed.ComputeETag()` |
| `Middleware\ApiSecurityHeaders` | `laravelpagespeed.APISecurityHeaders{}` / `pagespeed.BuildAPISecurityHeaders()` |
| `Middleware\ApiResponseCompression` | `laravelpagespeed.APIResponseCompression{}` / `pagespeed.CompressGzip()` |
| `Middleware\ApiPerformanceHeaders` | `laravelpagespeed.APIPerformanceHeaders{}` + `RecordQueries()` |
| `Middleware\ApiResponseCache` | `laravelpagespeed.APIResponseCache{}` + `pagespeed.ResponseCache` |
| `Middleware\ApiCircuitBreaker` | `laravelpagespeed.APICircuitBreaker{}` + `pagespeed.CircuitBreaker` |
| `Middleware\ApiHealthCheck` | `laravelpagespeed.APIHealthCheck{}` + `pagespeed.HealthChecker` |
| `Entities\HtmlSpecs::voidElements()` | `pagespeed.VoidElements()` |
| `Traits\FormatsBytes::formatBytes()` | `pagespeed.FormatBytes()` |

## Before and after

PHP (`bootstrap/app.php` or route group):

```php
Route::middleware([
    \VinkiusLabs\LaravelPageSpeed\Middleware\CollapseWhitespace::class,
    \VinkiusLabs\LaravelPageSpeed\Middleware\InlineCss::class,
])->get('/', HomeController::class);
```

Go (`laravel.Options`):

```go
app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{laravelpagespeed.New()},
	Routes: laravel.Routes{
		Web: func(route *routing.Router, _ *config.Config) {
			route.Middleware(
				laravelpagespeed.CollapseWhitespace{},
				laravelpagespeed.InlineCSS{},
			).Get("/", homeHandler)
		},
	},
})
```

In both frameworks, middleware listed first wraps outermost, so response post-processing runs inside-out from last to first. Use `laravelpagespeed.PageSpeedPipeline{}` to run the seven cascade-preserving stages in one pass, or pass `pagespeed.FullPipeline()` to also opt in to `InlineCSS`.

## Configuration differences

Shared environment variable names match PHP (`LARAVEL_PAGE_SPEED_ENABLE`, `API_ETAG_ALGORITHM`, `API_HSTS_MAX_AGE`, and so on) on `laravelpagespeed.Config`. `LARAVEL_PAGE_SPEED_MAX_RESPONSE_BYTES` is added to cap buffered middleware responses at 2 MiB by default.

PHP-only configuration mechanisms replaced by Go equivalents:

- `vendor:publish` config file publishing is replaced by `laravelpagespeed.New(func(cfg *Config) { ... })` and `config.Env`.
- `api.cache.driver` / external Redis store selection and per-route `api.cache.routes` maps are replaced in v0.1 by the bounded in-memory `pagespeed.ResponseCache` with dynamic path tagging.
- `api.health.checks.*` PHP runtime probe toggles and thresholds are replaced by explicit `pagespeed.HealthProbe` functions registered via `Config.HealthProbes` or `HealthChecker.WithProbe`.

## Deliberate differences

Every `diverged` row in [`parity.toml`](../parity.toml) is summarized below:

- **Response guards (`middleware.response_guards`):** HTML middleware requires an explicit `text/html` `Content-Type` and skips responses with `Cache-Control: no-transform`, pre-computed validators or digests, non-`identity` `Content-Encoding`, or CSP header/meta inline hashes.
- **Bounded body reads and streaming (`middleware.size_limit_and_streaming`):** Streamed responses, files, downloads, proxies, and wrapped standard handlers carry `nil` `res.Body` in `go.laravel.com/web` and are skipped without buffering by all body-processing middlewares (header-only middlewares still inspect or add headers without reading bodies). Buffered bodies exceeding `MaxResponseBytes` (or a stricter custom `Pipeline.Limits`) pass through unchanged, and core functions return `ErrInputTooLarge` above `Limits.MaxInputBytes`.
- **Config publishing (`provider.publish_config`):** Uses typed `Config` loaded from `config.Env` and `laravelpagespeed.New(...)` instead of publishing a PHP array file.
- **Start-tag scoping and HTTPS preservation (`html.elide_attributes.tag_scope`, `html.trim_urls.tag_scope`, `html.defer_javascript.tag_scope`):** `ElideAttributes`, `TrimURLs`, and `DeferJavascript` modify only real HTML start tags tokenized by `golang.org/x/net/html`. `ElideAttributes` skips duplicate `method`/`disabled`/`selected` attributes, and `TrimURLs` preserves explicit `https://` URLs by default unless HTTPS document context without a non-HTTPS `<base href>` is confirmed (`TrimURLsForHTTPS`, `Pipeline.WithHTTPSDocument(true)`, or `r.IsSecure()` in middleware).
- **Inline CSS guards and cascade precedence (`html.inline_css.safety`):** Because moving inline `style` attributes into class rules lowers CSS cascade specificity relative to stylesheet selectors, `InlineCSS` is opt-in (excluded from `DefaultPipeline()`, included in `FullPipeline()` or when attached directly). It generates deterministic per-call class IDs past any existing `page_speed_N` token, splices attributes in place without reordering unrelated attributes, skips foreign `<svg>`/`<math>` subtrees, skips when `</head>` is absent or header/`<meta>` CSP separates `style-src-attr` from `style-src-elem`, and rejects braces, angle brackets, CSS comments, entities, escapes, closing tags, and bad-URL quotes everywhere before quote tracking.
- **DNS prefetch URL validation (`html.insert_dns_prefetch.host_validation`):** `InsertDNSPrefetch` parses URLs strictly (rejecting userinfo, IPv6 zone identifiers, percent-encoded host characters, and non-hostname characters), HTML-escapes emitted attributes, deduplicates in document order, and supports `<head>` tags with attributes.
- **Comment removal boundaries (`html.remove_comments.safety`):** `RemoveComments` preserves foreign `<svg>`/`<math>` subtrees (protecting CDATA), non-JavaScript `<script>` elements, JS comments containing HTML5 script-escape tokens (`<!--`, `-->`, `<script`, `</script`), CSS token boundaries and `//` in `<style>`, Unicode ECMAScript identifier separators, and JS ASI line terminators (including U+2028/U+2029), runs in linear time, and keeps a boundary when removing a comment would join adjacent text into HTML, CDATA, or closing-tag markup.
- **HTML5 unquoted attribute rules (`html.remove_quotes.html5_safety`):** `RemoveQuotes` keeps quotes whenever HTML5 requires them, when a trailing `/>` is retained on a non-void element, or when the following byte is not a clean attribute separator, and never alters `/>` inside quoted attribute values.
- **Rawtext preservation (`html.collapse_whitespace.rawtext_safety`):** `CollapseWhitespace` runs `RemoveComments` first (stripping comments while keeping foreign `<svg>`/`<math>` subtrees, script-escape tokens, and ASI newlines) and preserves remaining whitespace verbatim inside `<pre>`, `<code>`, `<textarea>`, `<xmp>`, `<plaintext>`, `<script>`, `<style>`, `<iframe>`, `<noembed>`, `<noframes>`, `<noscript>`, and HTML attributes. Note that newline-only gaps between tags collapse to empty while indented gaps containing spaces collapse to a single space (`> <`).
- **JSON minification (`api.minify_json`):** Uses `encoding/json.Compact` to strip only insignificant whitespace outside strings without altering numeric precision or slashes, leaves invalid JSON untouched, and skips responses with validators, digests, downloads, or `Cache-Control: no-transform`.
- **ETag policy (`api.etag`):** Parses RFC 9110 `If-None-Match` lists across all header fields (including non-ASCII opaque tags and strict sole-member `*`) and preserves any explicit `Cache-Control` header instead of replacing it.
- **Compression (`api.compression.brotli`):** Ships pure-Go stdlib gzip compression without an external Brotli dependency, negotiates across all `Accept-Encoding` fields, preserves all existing `Vary` lines while adding `Vary: Accept-Encoding` on negotiated variants, and skips responses carrying cookies (`Set-Cookie` or `res.Cookies()`) or credentialed/authenticated requests without `Cache-Control: public`.
- **Cache store and route rules (`api.response_cache.backend_and_route_rules`):** Ships a bounded in-memory `ResponseCache` with case-insensitive header checks, RFC 9111 storage and cumulative `Age`/`Date`/`Expires` freshness, authenticated identity isolation, `Connection`-nominated hop-by-hop stripping, and full tag-index cleanup.
- **Runtime metrics and health probes (`api.performance_headers.runtime_metrics`, `api.health_check.php_probes`):** Go shares one process heap across goroutines and Laravel for Go v0.7.0 has no global DB/Queue facades; use `RecordQueries`/`IncrementQueries` and explicit `HealthProbe` functions.
