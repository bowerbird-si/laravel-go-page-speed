# Configuration

Configure `laravel-go-page-speed` through environment variables read from `config.Env` or programmatic callbacks passed to `laravelpagespeed.New`.

## Registering configuration

Register the package in `laravel.Options.Packages`. `laravelpagespeed.New` reads environment variables first, then applies each configure callback in order and calls `Config.Validate()` at application startup (returning an error wrapping `pagespeed.ErrInvalidConfig` on invalid bounds):

```go
app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{
		laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
			cfg.MaxResponseBytes = 4 * 1024 * 1024
			cfg.Skip = append(cfg.Skip, "admin/*")
			cfg.APICacheEnabled = true
			cfg.APICacheVaryHeaders = []string{"Accept-Language"}
		}),
	},
})
```

Retrieve the resolved configuration anywhere with an application or request context via `laravelpagespeed.From(ctx).Config()`.

## Environment variables and defaults

| Environment variable | `Config` field | Default | Notes |
| --- | --- | --- | --- |
| `LARAVEL_PAGE_SPEED_ENABLE` | `Enable` | `true` | Master switch for all middlewares |
| `LARAVEL_PAGE_SPEED_SKIP` | `Skip` | 35 patterns | Comma-separated `*` wildcard patterns |
| `LARAVEL_PAGE_SPEED_MAX_RESPONSE_BYTES` | `MaxResponseBytes` | `2097152` (2 MiB) | Max buffered response body size |
| `API_MIN_COMPRESSION_SIZE` | `APIMinCompressionSize` | `1024` | Minimum bytes to attempt gzip |
| `API_SHOW_COMPRESSION_METRICS` | `APIShowCompressionMetrics` | `false` | Add `X-Original-Size`, `X-Compressed-Size`, `X-Compression-Savings` |
| `API_SKIP_ERROR_COMPRESSION` | `APISkipErrorCompression` | `false` | Skip compressing 4xx/5xx responses |
| `API_TRACK_QUERIES` | `APITrackQueries` | `false` | Emit `X-Query-Count` from `RecordQueries` |
| `API_QUERY_THRESHOLD` | `APIQueryThreshold` | `20` | Query warning threshold |
| `API_SLOW_REQUEST_THRESHOLD` | `APISlowRequestThresholdMs` | `1000` | Slow request warning threshold (ms) |
| `API_ETAG_ALGORITHM` | `APIETagAlgorithm` | `"md5"` | `"md5"`, `"sha1"`, or `"sha256"` |
| `API_ETAG_MAX_AGE` | `APIETagMaxAge` | `300` | Default `Cache-Control` max-age (s) |
| `API_REFERRER_POLICY` | `APIReferrerPolicy` | `"strict-origin-when-cross-origin"` | `Referrer-Policy` header |
| `API_HSTS_MAX_AGE` | `APIHSTSMaxAge` | `31536000` | HSTS max-age in seconds (HTTPS only) |
| `API_HSTS_INCLUDE_SUBDOMAINS` | `APIHSTSIncludeSubDomains` | `false` | Append `; includeSubDomains` to HSTS |
| `API_CSP` | `APIContentSecurityPolicy` | `"default-src 'none'; frame-ancestors 'none'"` | API `Content-Security-Policy` |
| `API_PERMISSIONS_POLICY` | `APIPermissionsPolicy` | `"geolocation=(), microphone=(), camera=()"` | API `Permissions-Policy` |
| `API_CACHE_ENABLED` | `APICacheEnabled` | `false` | Enable `APIResponseCache` |
| `API_CACHE_TTL` | `APICacheTTL` | `300` | Default cache TTL (seconds) |
| `API_CACHE_PER_USER` | `APICachePerUser` | `false` | Partition cache entries per user |
| `API_CACHE_AUTHENTICATED` | `APICacheAuthenticated` | `false` | Allow credentialed caching in per-user mode |
| `API_CACHE_TRACK_METRICS` | `APICacheTrackMetrics` | `true` | Record hit/miss counters on `ResponseCache` |
| `API_CACHE_VARY_HEADERS` | `APICacheVaryHeaders` | empty | Comma-separated `Vary` request headers |
| `API_CACHE_DYNAMIC_TAGS` | `APICacheDynamicTags` | `true` | Enable dynamic path tagging |
| `API_HEALTH_ENDPOINT` | `APIHealthEndpoint` | `"/health"` | Path handled by `APIHealthCheck` |
| `API_HEALTH_CACHE_RESULTS` | `APIHealthCacheResults` | `true` | Cache health reports for 10 seconds |
| `API_HEALTH_INCLUDE_APP_INFO` | `APIHealthIncludeAppInfo` | `true` | Include `application` block in health JSON |
| `API_CIRCUIT_BREAKER_ENABLED` | `APICircuitBreakerEnabled` | `false` | Enable `APICircuitBreaker` |
| `API_CIRCUIT_BREAKER_THRESHOLD` | `APICircuitBreakerThreshold` | `5` | Consecutive failures to open circuit |
| `API_CIRCUIT_BREAKER_TIMEOUT` | `APICircuitBreakerTimeout` | `60` | Open-circuit duration (seconds) |
| `API_CIRCUIT_BREAKER_SCOPE` | `APICircuitBreakerScope` | `"endpoint"` | `"endpoint"`, `"route"`, or `"path"` |
| `API_CIRCUIT_BREAKER_SLOW_MS` | `APICircuitBreakerSlowMs` | `5000` | Slow failure threshold (ms) |
| `API_CIRCUIT_BREAKER_FALLBACK_CODE` | `APICircuitBreakerFallbackCode` | `503` | Open-circuit HTTP status code |

## Default skip patterns

`pagespeed.DefaultSkipPatterns()` returns 35 patterns matching PHP v4.4.4:

- Debug tools: `_debugbar/*`, `horizon/*`, `_ignition/*`, `clockwork/*`, `telescope/*`.
- Document and binary extensions: `*.xml`, `*.less`, `*.pdf`, `*.doc`, `*.txt`, `*.ico`, `*.rss`, `*.zip`, `*.mp3`, `*.rar`, `*.exe`, `*.wmv`, `*.avi`, `*.ppt`, `*.mpg`, `*.mpeg`, `*.tif`, `*.wav`, `*.mov`, `*.psd`, `*.ai`, `*.xls`, `*.mp4`, `*.m4a`, `*.swf`, `*.dat`, `*.dmg`, `*.iso`, `*.flv`, `*.m4v`, `*.torrent`.

## Per-middleware overrides and debug logging

Every middleware struct accepts an optional `Config *laravelpagespeed.Config` field to override application settings on a single route. When `APP_DEBUG=true`, HTML middlewares log size savings and duration at debug level via `Config.Logger` (defaulting to `slog.Default()`).
