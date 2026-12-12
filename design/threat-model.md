# Threat model

`laravel-go-page-speed` inspects and rewrites untrusted HTTP response bodies (HTML and API JSON/XML) and evaluates untrusted HTTP request paths and headers in middleware.

## Trust boundaries

| Trusted | Untrusted |
| --- | --- |
| Application configuration (`laravelpagespeed.Config`, `pagespeed.Limits`, skip patterns, security header policies) | HTTP response bodies (HTML, CSS, JS, JSON, XML), which may embed user-submitted content |
| Application-registered health probes and middleware ordering | HTTP request paths, query strings, `If-None-Match`, `Accept-Encoding`, `Origin`, and `Vary` headers |

Adversaries:
- A remote user whose input is rendered into an HTML page or JSON payload processed by a transform.
- A remote client sending crafted request paths, headers, or triggering very large or streamed responses to exhaust CPU or memory.

## Assets

- Integrity of rendered HTML, embedded CSS, and inline JavaScript (no mutation of inert text into executable markup, no breaking of `<script>` or `<style>` syntax or CSP hashes).
- Server memory and CPU availability (no buffering of streamed or oversized responses, no catastrophic regex backtracking).
- Cache and circuit-breaker memory bounds and cross-user/cross-origin isolation under arbitrary request paths.

## Threats and mitigations

| Threat | Mitigation | Where |
| --- | --- | --- |
| Exhaust memory by buffering streamed or oversized responses | In `go.laravel.com/web`, streamed responses (`web.Stream`, `web.StreamJSON`, `web.Events`, `web.StreamEvents`), files (`web.File`), downloads (`web.Download`, `web.Attachment`, `web.StreamDownload`), proxies (`web.Proxy`), and wrapped standard handlers (`web.WrapHandler`) carry `res.Body == nil` with an unexported stream callback. Every body-processing middleware (all HTML middlewares, `MinifyJSON`, `APIETag`, `APIResponseCompression`, `APIResponseCache`) skips responses where `res.Body == nil` or `len(res.Body) > MaxResponseBytes` (default 2 MiB, or stricter custom `Pipeline.Limits`) without buffering; header-only middlewares (`APISecurityHeaders`, `APIPerformanceHeaders`) only inspect or attach headers without reading bodies. Core transforms enforce `Limits.MaxInputBytes` and return `ErrInputTooLarge`. | `limits.go`, `laravelpagespeed/` |
| Trigger quadratic or exponential CPU on malformed HTML, adjacent comments, duplicate attributes, or wildcard skip patterns | No regular expressions are used in any HTML transform, JSON compactor, or skip matcher. HTML tokenization uses `golang.org/x/net/html.Tokenizer` in a single linear $O(n)$ pass with precomputed next-token spans for comment splice checks and single-pass attribute lookup in `InlineCSS`. Verified by adversarial scaling tests. | `scanner.go`, `inline_css.go`, `remove_comments.go`, `skip.go` |
| Turn inert text into markup or break `<style>`/`<script>`/`<iframe>` semantics | HTML5 tokenization handles rawtext elements (`<script>`, `<style>`, `<textarea>`, `<title>`, `<xmp>`, `<plaintext>`, `<iframe>`, `<noembed>`, `<noframes>`, `<noscript>`), self-closing rawtext, quoted end-tag attributes, leading-`=` attribute names, unquoted trailing `/`, and `--!>` comments. `InlineCSS` splices attributes in place, skips foreign `<svg>`/`<math>` subtrees, checks `<meta>` CSP in core, rejects braces, angle brackets, comments, entities, escapes, `@import`, closing tags, and bad-URL quotes everywhere before quote tracking, and is opt-in outside `DefaultPipeline`. `InsertDNSPrefetch` rejects userinfo, IPv6 zones, and percent-encoded host characters and HTML-escapes emitted attributes. `TrimURLs` preserves explicit `https://` URLs by default unless HTTPS document context without a non-HTTPS `<base href>` is confirmed. `RemoveQuotes` enforces HTML5 unquoted attribute rules and retained-`/>` boundaries. `RemoveComments` skips foreign `<svg>`/`<math>` subtrees, preserves JS comments with HTML5 script-escape tokens, CSS token separators, Unicode JS identifier boundaries, JS ASI line terminators (including U+2028/U+2029), and markup/CDATA splice boundaries. | `scanner.go`, HTML transform files |
| Break response integrity, downloads, validators, CSP, or BREACH privacy | All security header checks read `http.Header` case-insensitively (covering noncanonical lowercase map keys). `IsHTMLEligible` requires explicit `text/html` and rejects `1xx`/`204`/`205`/`206`/`304`, downloads, ranges, trailers, transfer-encoding, non-identity encodings, validators/digests, `Cache-Control: no-transform`, and header/`<meta>` CSP inline hashes. `InlineCSS` checks CSP `style-src-attr` vs `style-src-elem`. `MinifyJSON` and `APIResponseCompression` apply the same integrity guards; compression negotiates across all `Accept-Encoding` fields, preserves all existing `Vary` fields while emitting `Vary: Accept-Encoding` on negotiated variants, and skips cookies (`Set-Cookie` and `res.Cookies()`) and credentialed or identified-user requests unless `Cache-Control: public` is set. | `response.go`, `laravelpagespeed/` |
| Cross-user/origin cache disclosure, stale replay, poisoning, hop-by-hop replay, or unbounded tag-index growth | `ResponseCache` frames scheme, host, origin, URI, user ID, and case-insensitive vary headers with length prefixes, strips RFC 9110 hop-by-hop headers including headers nominated by `Connection` (case-insensitive), bypasses credentialed and identified-user requests in shared mode unless `CacheAuthenticated && PerUser` with verified identity, enforces RFC 9111 storage and cumulative freshness (`Age`, `Date`, `Expires`, `s-maxage`, `max-age`, `200 OK`, `Cache-Control`, `Vary`, `Set-Cookie`, `res.Cookies()`), preserves security headers on hits, and cleans up all tag-index entries on expiry, eviction, overwrite, and invalidation. | `cache.go`, `laravelpagespeed/` |
| Half-open circuit breaker stampede, stuck probes, or stale-completion closure | `CircuitBreaker` grants an exclusive generation-fenced half-open probe, releases unfinished probes via `defer` on panic, ignores stale completions from superseded or evicted generations, and caps tracked circuits (`MaxCircuits`, default 1024). | `circuit_breaker.go`, `laravelpagespeed/` |
| Crash or panic on malformed input | Zero `unsafe` code; Go native `FuzzHTMLTransforms`, `FuzzSkipAndResponseGuards`, and `FuzzAPIHelpers` targets with committed seed corpora under `testdata/fuzz/`. | `fuzz_test.go`, `testdata/fuzz/` |

## Assumptions

- Untrusted user input is escaped by the application's template engine before reaching HTTP responses. These transforms preserve HTML meaning; they are not an HTML sanitizer.
- Applications behind a reverse proxy configure trusted proxies in Laravel for Go so `r.IsSecure()` accurately reports HTTPS connections before enabling HSTS.

## Pre-release verification

Before releasing, run the independent `review-port` audit, the independent security review, `scripts/kit ci`, all conformance and security tests, and the Go fuzz targets over their seed corpora.
