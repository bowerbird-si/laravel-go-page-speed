# Security

Trust boundaries, input size bounds, HTML and script safety invariants, and cache isolation enforced by `laravel-go-page-speed`.

## What this package enforces

- **Zero unsafe code:** Neither `pagespeed` nor `laravelpagespeed` imports `unsafe`.
- **Stream-safe bounded middleware:** In `go.laravel.com/web`, streamed responses (`web.Stream`, `web.StreamJSON`, `web.Events`, `web.StreamEvents`), files (`web.File`), downloads (`web.Download`, `web.Attachment`, `web.StreamDownload`), proxies (`web.Proxy`), and wrapped standard handlers (`web.WrapHandler`) carry `res.Body == nil` and pass through every middleware untouched without buffering. Buffered responses exceeding `Config.MaxResponseBytes` (default 2 MiB) pass through unchanged, and core transforms enforce `Limits.MaxInputBytes` and return `ErrInputTooLarge`.
- **Linear-time scanners without regex backtracking:** HTML tokenization uses `golang.org/x/net/html.Tokenizer` in a single linear pass with byte-exact `Raw()` spans. CSS, JavaScript, JSON, and wildcard skip scanners run in linear time with no regular expressions.
- **Markup and rawtext preservation:**
  - `InlineCSS` splices attributes in place without reordering unrelated attributes, skips foreign `<svg>`/`<math>` subtrees, requires a real `</head>` tag, and leaves any `style` attribute inline if its value contains CSS comments, entities, escapes, closing tags, braces, angle brackets, `@import`, NUL bytes, or unbalanced quotes/parentheses.
  - `InsertDNSPrefetch` parses URLs strictly and rejects userinfo and non-hostname characters before emitting `<link rel="dns-prefetch">`.
  - `RemoveComments` preserves IE conditional comments, bogus comments and XML declarations, non-JavaScript `<script>` blocks, CSS token boundaries and `//` sequences, JS string/template/regex literals and ASI line terminators (including U+2028/U+2029), and markup splice boundaries.
  - `CollapseWhitespace` preserves `<pre>`, `<code>`, `<textarea>`, `<xmp>`, `<plaintext>`, `<script>`, `<style>`, `<iframe>`, `<noembed>`, `<noframes>`, `<noscript>`, and all HTML attributes verbatim.
- **HTTP integrity, CSP, and BREACH guards:** HTML middleware requires an explicit `text/html` `Content-Type` and skips `Cache-Control: no-transform`, validators/digests, downloads, non-`identity` encodings, and header or `<meta>` CSP inline hashes; `InlineCSS` also skips when CSP distinguishes `style-src-attr` from `style-src-elem`. `MinifyJSON` and `APIResponseCompression` apply the same integrity guards, and `APIResponseCompression` skips both `Set-Cookie` headers and `res.Cookies()` as well as credentialed requests unless `Cache-Control: public` is set.
- **Cache isolation and bounded stores:** `APIResponseCache` frames scheme, host, origin, URI, user ID, and vary headers with length prefixes, strips RFC 9110 hop-by-hop headers (including headers nominated by `Connection`), bypasses credentialed requests unless `APICacheAuthenticated` and `APICachePerUser` are both enabled with a verified user ID, enforces RFC 9111 storage rules (`200 OK`, `Cache-Control`, `Vary`, `Set-Cookie`, `res.Cookies()`), preserves security headers on hits, and cleans up all tag-index entries on expiry, eviction, overwrite, and invalidation. `CircuitBreaker` caps tracked circuits (`MaxCircuits`, default 1024), admits a single generation-fenced half-open probe, and releases unfinished probes via `defer` on panic.

## What your application must still do

- Escape all untrusted user input in templates before rendering HTML. PageSpeed transforms preserve HTML meaning; they are not an HTML sanitizer.
- Configure trusted proxies in Laravel for Go so `r.IsSecure()` accurately reports HTTPS connections before enabling HSTS in `APISecurityHeaders`.
- Protect or restrict `APIHealthCheck` routes and set `Config.APIHealthIncludeAppInfo = false` if you do not want application metadata exposed publicly, and redact sensitive internal details from custom `HealthProbe` messages.

## Threat model and vulnerability reporting

See the [threat model](../design/threat-model.md) for the full threat table and fuzz targets. To report a security issue, follow [SECURITY.md](../SECURITY.md).
