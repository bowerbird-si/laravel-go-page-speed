# API middlewares

Reference for the eight API optimization and resilience middlewares in `laravelpagespeed` and their core helpers in `pagespeed`.

## Overview

Every API middleware checks `Config.Enable`, route skip patterns (`Config.Skip`), and response eligibility before touching a response. Streamed responses (`web.Stream`, `web.StreamJSON`, `web.Events`), files, downloads, proxies, and bodies larger than `Config.MaxResponseBytes` pass through untouched.

## MinifyJSON

- **Core:** `pagespeed.MinifyJSON(input)` / `pagespeed.MinifyJSONWithLimits(input, limits)`
- **Middleware:** `laravelpagespeed.MinifyJSON{}`
- **Applies to:** Buffered `application/json` and `application/vnd.api+json` responses without `Cache-Control: no-transform`, downloads, byte ranges, trailers, non-`identity` encodings, or pre-computed validators/digests.
- **Behaviour:** Validates JSON strictly with `encoding/json.Compact`, removes insignificant whitespace outside strings, preserves numeric precision, Unicode, and `/` verbatim, and leaves invalid JSON untouched.

## APIETag

- **Core:** `pagespeed.ComputeETag(body, alg)`, `pagespeed.ETagMatches(header, etag)`, `pagespeed.ETagMatchesHeaders(headers, etag)`
- **Middleware:** `laravelpagespeed.APIETag{}`
- **Applies to:** Buffered 2xx `GET` responses with API content types (`application/json`, `application/xml`, `application/vnd.api+json`) that do not already carry an `ETag` header.
- **Behaviour:** Computes a quoted `md5` (default), `sha1`, or `sha256` ETag. Sets `Cache-Control: max-age=<N>, must-revalidate, private` only when the response has no `Cache-Control` header. Parses all `If-None-Match` header fields per RFC 9110 §13.1.2 (supporting weak `W/` comparison, quoted commas, non-ASCII opaque entity-tags, and sole-member `*` wildcards) and returns `304 Not Modified` with an empty body on match.

## APISecurityHeaders

- **Core:** `pagespeed.BuildAPISecurityHeaders(cfg, isHTTPS)`
- **Middleware:** `laravelpagespeed.APISecurityHeaders{}`
- **Applies to:** API responses (`application/json`, `application/xml`, `application/vnd.api+json`, `text/json`).
- **Headers added when absent:**
  - `X-Content-Type-Options: nosniff`
  - `X-Frame-Options: DENY`
  - `X-XSS-Protection: 0`
  - `Referrer-Policy` (default `strict-origin-when-cross-origin`)
  - `Strict-Transport-Security` (HTTPS only via `r.IsSecure()`, default `max-age=31536000`)
  - `Content-Security-Policy` (default `default-src 'none'; frame-ancestors 'none'`)
  - `Permissions-Policy` (default `geolocation=(), microphone=(), camera=()`)
- Existing response headers are never overwritten.

## APIResponseCompression

- **Core:** `pagespeed.AcceptsGzip(header)`, `pagespeed.CompressGzip(body, cfg)`
- **Middleware:** `laravelpagespeed.APIResponseCompression{}`
- **Applies to:** Buffered API responses at least `APIMinCompressionSize` bytes (default 1024) when `Accept-Encoding` permits gzip (respecting `q=0`), compression reduces the payload size, and integrity guards pass.
- **Guards:** Checks all header keys case-insensitively, combines all `Accept-Encoding` request fields before negotiation, skips responses carrying `Set-Cookie` headers or cookies attached via `res.WithCookie(...)`, skips responses to credentialed or identified-user requests (`Cookie`, `Authorization`, `Proxy-Authorization`, `WithCacheUserID`, or `auth.ID`) unless `Cache-Control` contains top-level `public`, and skips 4xx/5xx responses when `APISkipErrorCompression` is `true`.
- **Headers:** Preserves existing `Vary` header lines and appends `Vary: Accept-Encoding` on negotiated variants (both gzip and identity), sets `Content-Encoding: gzip` and updated `Content-Length` when compressed, and adds `X-Original-Size`, `X-Compressed-Size`, and `X-Compression-Savings` when `APIShowCompressionMetrics` is `true`.

## APIPerformanceHeaders

- **Middleware:** `laravelpagespeed.APIPerformanceHeaders{}`
- **Headers:** Adds `X-Response-Time` (milliseconds) and `X-Request-ID` (from `r.ID()`, or a random hex fallback outside a kernel).
- **Query and slow-request warnings:** When `APITrackQueries` is `true` and handlers report query counts with `laravelpagespeed.RecordQueries(r, n)` or `laravelpagespeed.IncrementQueries(r, delta)`, sets `X-Query-Count` and emits `X-Performance-Warning: High query count detected` above `APIQueryThreshold`. When elapsed time exceeds `APISlowRequestThresholdMs`, emits `X-Performance-Warning: Slow request detected`.

## APIResponseCache

- **Core:** `pagespeed.ResponseCache`, `pagespeed.GenerateDynamicTags(path, cfg)`, `pagespeed.BuildCacheKey(...)`, `pagespeed.StripHopByHopHeaders(hdr)`
- **Middleware:** `laravelpagespeed.APIResponseCache{}`
- **Behaviour:** Disabled by default (`APICacheEnabled = false`). When enabled, caches 200 OK `GET` API responses in a bounded in-memory `ResponseCache` (default 1000 entries) keyed by length-prefixed scheme, host, `Origin`, request URI, optional user ID, and configured `Vary` headers (distinguishing absent from empty values).
- **Invalidation:** Mutating requests (`POST`, `PUT`, `PATCH`, `DELETE` by default) that return 2xx/3xx invalidate every cached entry sharing any dynamic path tag (`path:*`, `collection:*`, `resource:*`, normalized `{id}`, and `fqn:*`). A tag invalidation also prevents any earlier in-flight GET fill in the same cache from storing its response.
- **Isolation and RFC 9111 checks:** Checks all header keys case-insensitively. Bypasses requests with `Cache-Control: no-cache`, `no-store`, `max-age=0`, or `Pragma: no-cache`. Bypasses credentialed requests (`Cookie`, `Authorization`, `Proxy-Authorization`) and identified users (`auth.ID(r)` or `WithCacheUserID`) in shared mode unless `APICachePerUser` and `APICacheAuthenticated` are both `true` with a verified user ID. Computes remaining freshness from `s-maxage`, `max-age`, `Expires`, `Date`, and upstream `Age` (failing closed on expired or invalid `Age`/`Expires`), reports cumulative `Age` on hits, never stores non-200 responses, cookies (`Set-Cookie` or `res.Cookies()`), `Vary: *`, uncovered `Vary` headers, `no-store`/`no-cache`/`max-age=0`/`s-maxage=0`, or `private` responses outside per-user mode, and strips hop-by-hop headers (including `Connection`-nominated headers) before storing.

## APICircuitBreaker

- **Core:** `pagespeed.CircuitBreaker`, `pagespeed.CircuitBreakerConfig`
- **Middleware:** `laravelpagespeed.APICircuitBreaker{}`
- **Behaviour:** Disabled by default (`APICircuitBreakerEnabled = false`). Tracks consecutive error-code (`500`, `502`, `503`, `504`) and slow-request failures per circuit (`endpoint`, `route` via `r.Route().Name`, or `path`). Opens the circuit after `APICircuitBreakerThreshold` failures, returning `APICircuitBreakerFallbackCode` (503) with `X-Circuit-Breaker-State: open`, `X-Circuit-Breaker-ID`, and `Retry-After`.
- **Half-open probing:** After `APICircuitBreakerTimeout` elapses, admits a single generation-fenced half-open probe while concurrent callers continue to receive the open fallback. If a probe panics, `defer` calls `ReleaseUnfinishedProbe` so the circuit cannot wedge.

## APIHealthCheck

- **Core:** `pagespeed.HealthChecker`, `pagespeed.HealthProbe`, `pagespeed.CheckResult`
- **Middleware:** `laravelpagespeed.APIHealthCheck{}`
- **Behaviour:** Intercepts requests matching `APIHealthEndpoint` (default `/health`), runs registered `HealthProbe` functions, caches the `HealthReport` for 10 seconds when `APIHealthCacheResults` is `true`, and returns `200 OK` (`"healthy"`) or `503 Service Unavailable` (`"unhealthy"`).

With caching enabled, simultaneous cache misses share a probe pass. Probes receive context values from the first caller. Each caller can stop waiting through its own context, and the probes receive cancellation when no callers are waiting. A canceled wait returns an uncached 503 report.
