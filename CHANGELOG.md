# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

## [0.3.0] - 2026-12-28

Requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Migration from 0.2

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-page-speed v0.2.0
    go.laravel.com v0.4.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.7.0 github.com/bowerbird-si/laravel-go-page-speed@v0.3.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-page-speed v0.3.0
    go.laravel.com v0.7.0
)
```

No package API changes are needed.

## [0.2.0] - 2026-12-17

Requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Migration from 0.1

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-page-speed v0.1.1
    go.laravel.com v0.3.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.4.0 github.com/bowerbird-si/laravel-go-page-speed@v0.2.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-page-speed v0.2.0
    go.laravel.com v0.4.0
)
```

No package API changes are needed.

## [0.1.1] - 2026-12-13

### Fixed

- A successful API cache tag invalidation now fences in-flight GET fills so they cannot restore a stale response.
- Added opt-in HTML token budgeting via `Pipeline.WithMaxHTMLTokens` / `Pipeline.MaxHTMLTokens` (recommended ceiling `DefaultMaxHTMLTokens` = 131,072) and `ErrTooManyHTMLTokens`, keeping `Limits` unchanged and token budgeting disabled by default in `0.1.x` to preserve `0.1.0` compatibility.
- Concurrent health cache misses share one probe pass. Canceling a caller releases its wait, shared probes keep running while other callers remain, and an abandoned probe pass stays accounted for until its goroutine exits.
- Added regression coverage for the Laravel adapter's early response size check before HTML inspection.

### Documentation

- Explained why `InlineCSS` keeps its conservative delimiter guard when moving declarations into a stylesheet.

## [0.1.0] - 2026-12-12

Requires Go 1.27+ and `go.laravel.com` v0.3.0 (for `laravelpagespeed`).

### Added

- Framework-free root package `pagespeed` (`github.com/bowerbird-si/laravel-go-page-speed`) built on `golang.org/x/net/html` with zero `go.laravel.com` dependencies (32-bit `GOARCH=386` clean):
  - All eight HTML optimization transforms (`InlineCSS`, `ElideAttributes`, `InsertDNSPrefetch`, `RemoveComments`, `TrimURLs` / `TrimURLsForHTTPS`, `RemoveQuotes`, `CollapseWhitespace`, `DeferJavascript`) with `WithLimits` variants, cascade-safe `DefaultPipeline()` (7 stages), opt-in `FullPipeline()` (all 8 stages), and configurable `Limits` (2 MiB default).
  - HTML5 void element list (`VoidElements`), byte formatter (`FormatBytes`), 35 default skip patterns (`DefaultSkipPatterns`, `ShouldSkipPath`), HTTP/CSP eligibility helpers (`IsHTMLEligible`, `IsAPITransformEligible`, `CSPAllowsInlineCSSHoist`, `HasMetaCSPHashes`, `MetaCSPAllowsInlineCSSHoist`), and RFC 9111 `Cache-Control` directive parsing.
  - API primitives: `MinifyJSON`, RFC 9110 `ComputeETag`/`ETagMatches`/`ETagMatchesHeaders`, `BuildAPISecurityHeaders`, pure-Go gzip compression (`AcceptsGzip`, `CompressGzip`), bounded in-memory `ResponseCache` with dynamic path tagging and `Connection`-nominated hop-by-hop stripping, bounded generation-fenced `CircuitBreaker`, and cached `HealthChecker` with pluggable `HealthProbe` functions.
- Laravel for Go v0.3.0 adapter (`github.com/bowerbird-si/laravel-go-page-speed/laravelpagespeed`):
  - `Config`, `DefaultConfig`, `ConfigFromEnv(*config.Env)`, `Package` (`laravelpagespeed.New`), and application-scoped `Service` (`From`, `WithService`).
  - All eight HTML middlewares plus `PageSpeedPipeline`, per-request opt-out (`MarkSkipPageSpeed`, `WithSkipPageSpeed`), and `APP_DEBUG` performance metric logging via `slog`.
  - All eight API middlewares (`MinifyJSON`, `APIETag`, `APISecurityHeaders`, `APIResponseCompression`, `APIPerformanceHeaders` with `RecordQueries`/`IncrementQueries`, `APIResponseCache` with RFC 9111 freshness and `auth.ID` / `WithCacheUserID` isolation, `APICircuitBreaker`, and `APIHealthCheck`).
  - Streamed, file, download, proxy, and wrapped `http.Handler` responses (`res.Body == nil`) are skipped without buffering by all body-processing middlewares.
- Full parity matrix (`parity.toml`: `full` across 42 shared abilities — 25 covered, 17 deliberate divergences — and 88 shared PHP fixtures from `renatomarinho/laravel-page-speed` v4.4.4), Go native fuzz targets with committed corpora, threat model (`design/threat-model.md`), and user documentation in `docs/` (`docs/migrating-from-php.md` details every difference from PHP).
