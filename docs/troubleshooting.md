# Troubleshooting

Common symptoms, root causes, and fixes when running `laravel-go-page-speed` middlewares and core transforms.

## HTML response is returned unchanged

- **Symptom:** A route wrapped in `PageSpeedPipeline` or an HTML middleware returns unmodified HTML.
- **Cause:** One of the safety or skip guards matched:
  - `LARAVEL_PAGE_SPEED_ENABLE=false` or `Config.Enable == false`.
  - The request path matched `Config.Skip` (for example `/_debugbar/*` or `*.xml`).
  - The response is streamed (`web.Stream`, `web.File`, `web.Download`, `web.Proxy`, `web.WrapHandler`) so `res.Body == nil`.
  - `len(res.Body)` exceeds `Config.MaxResponseBytes` (2 MiB default).
  - `Content-Type` is missing or its media type essence is not `text/html`.
  - The response carries `Cache-Control: no-transform`, `Content-Disposition`, `ETag`, `Last-Modified`, `Content-Digest`, non-`identity` `Content-Encoding`, or a header/`<meta>` CSP containing inline hashes (`'sha256-'`, `'sha384-'`, `'sha512-'`).
  - The handler called `laravelpagespeed.MarkSkipPageSpeed(r)` or the body is not valid UTF-8.
- **Fix:** Check response status and headers, raise `MaxResponseBytes` if intentionally serving large HTML pages, or move `APIETag` / `APIResponseCompression` outside HTML optimization middleware so validators and gzip run after HTML rewriting.

## InlineCSS leaves a style attribute inline

- **Symptom:** `InlineCSS` leaves specific `style="..."` attributes untouched or skips the whole page.
- **Cause:** `InlineCSS` requires a closing `</head>` tag and compatible CSP (`style-src-attr` and `style-src-elem` must agree, with no style nonces or hashes). It also skips elements inside `<svg>`/`<math>`, elements with duplicate `style` attributes, single-quoted or unquoted `style`, and values containing CSS comments, HTML entities (`&`), escapes (`\`), braces, angle brackets, `@import`, closing tags, or unbalanced quotes/parentheses.
- **Fix:** Ensure the template renders a valid `</head>` tag, use double-quoted `style="..."` without entities or structural characters, and avoid splitting `style-src-attr` from `style-src-elem` if you want inline CSS hoisting.

## Core transform returns ErrInputTooLarge

- **Symptom:** `pagespeed.DefaultPipeline().Run(html)` or a single transform returns an error matching `errors.Is(err, pagespeed.ErrInputTooLarge)`.
- **Cause:** `len(html)` exceeds `Limits.MaxInputBytes` (2 MiB by default).
- **Fix:** Pass a higher explicit limit with `pagespeed.DefaultPipeline().WithLimits(pagespeed.NewLimits(maxBytes))` or `*WithLimits(html, limits)` when processing trusted large documents.

## APIResponseCompression does not compress a response

- **Symptom:** A JSON response over 1 KiB has no `Content-Encoding: gzip` header even though the client sent `Accept-Encoding: gzip`.
- **Cause:** One of these guards applied:
  - The request carried `Cookie`, `Authorization`, or `Proxy-Authorization` and the response did not include top-level `Cache-Control: public`.
  - The response set a cookie via `Set-Cookie` or `res.WithCookie(...)`.
  - The response carried `ETag`, `Last-Modified`, `Content-Digest`, `Content-Disposition`, `Cache-Control: no-transform`, or a non-`identity` `Content-Encoding`.
  - The compressed output was not strictly smaller than the original body, or `APISkipErrorCompression` was `true` on a 4xx/5xx status.
- **Fix:** Run `APIResponseCompression` outside `MinifyJSON` and before `APIETag` if you want compressed bodies without pre-existing validators, and set `Cache-Control: public` only on genuinely public non-sensitive responses.

## APIResponseCache always returns MISS or omits X-Cache-Status

- **Symptom:** Repeated `GET` requests do not hit the cache or have no `X-Cache-Status` header.
- **Cause:**
  - `APICacheEnabled` defaults to `false`; enable it via `API_CACHE_ENABLED=true` or `laravelpagespeed.New(...)`.
  - The request carried `Cookie`, `Authorization`, `Proxy-Authorization`, `Cache-Control: no-cache`/`no-store`/`max-age=0`, or `Pragma: no-cache`.
  - The response status was not `200 OK`, set a cookie, returned `Vary: *` or a `Vary` field not listed in `APICacheVaryHeaders`, or returned `Cache-Control: private` outside per-user mode.
  - In `APICachePerUser` mode, no user ID was attached via `WithCacheUserID` or `auth.ID(r)`.
- **Fix:** Add response `Vary` header names to `Config.APICacheVaryHeaders`, strip cookies on public endpoints, and pass `WithCacheUserID` or wire `auth.Session` when using per-user caching.

## HSTS is missing on HTTPS requests behind a reverse proxy

- **Symptom:** `APISecurityHeaders` sets `X-Content-Type-Options` and `X-Frame-Options` but omits `Strict-Transport-Security`.
- **Cause:** `APISecurityHeaders` checks `r.IsSecure()`. Behind a reverse proxy terminating TLS, `r.IsSecure()` returns `false` unless trusted proxies are configured in Laravel for Go.
- **Fix:** Configure trusted proxies in `laravel.Options.Middleware` (`m.TrustedProxies`) so Laravel for Go honours `X-Forwarded-Proto: https`.
