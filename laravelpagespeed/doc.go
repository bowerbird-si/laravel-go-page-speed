// Package laravelpagespeed integrates renatomarinho/laravel-page-speed with
// Laravel for Go (go.laravel.com v0.3.0): configuration loading, application
// package registration, eight HTML optimization middlewares, a composite HTML
// pipeline middleware, and eight API performance middlewares.
//
// Install the package with [laravel.Options.Packages] using [New]. The
// framework-free transforms and API primitives live in the root package
// [github.com/bowerbird-si/laravel-go-page-speed].
//
// Streamed responses (web.Stream, web.StreamJSON, web.Events, web.StreamEvents),
// files (web.File), downloads (web.Download, web.Attachment, web.StreamDownload),
// proxies (web.Proxy), and wrapped standard handlers (web.WrapHandler) carry
// nil res.Body in go.laravel.com/web. Every body-processing middleware (all HTML
// middlewares, MinifyJSON, APIETag, APIResponseCompression, and APIResponseCache)
// skips nil bodies without buffering; header-only middlewares (APISecurityHeaders
// and APIPerformanceHeaders) inspect and add headers without reading bodies.
//
// Community package, not affiliated with Laravel.
//
// PHP equivalents:
//   - VinkiusLabs\LaravelPageSpeed\ServiceProvider
//   - VinkiusLabs\LaravelPageSpeed\Middleware\PageSpeed
//   - VinkiusLabs\LaravelPageSpeed\Middleware\InlineCss
//   - VinkiusLabs\LaravelPageSpeed\Middleware\ElideAttributes
//   - VinkiusLabs\LaravelPageSpeed\Middleware\InsertDNSPrefetch
//   - VinkiusLabs\LaravelPageSpeed\Middleware\RemoveComments
//   - VinkiusLabs\LaravelPageSpeed\Middleware\TrimUrls
//   - VinkiusLabs\LaravelPageSpeed\Middleware\RemoveQuotes
//   - VinkiusLabs\LaravelPageSpeed\Middleware\CollapseWhitespace
//   - VinkiusLabs\LaravelPageSpeed\Middleware\DeferJavascript
//   - VinkiusLabs\LaravelPageSpeed\Middleware\MinifyJson
//   - VinkiusLabs\LaravelPageSpeed\Middleware\ApiETag
//   - VinkiusLabs\LaravelPageSpeed\Middleware\ApiSecurityHeaders
//   - VinkiusLabs\LaravelPageSpeed\Middleware\ApiResponseCompression
//   - VinkiusLabs\LaravelPageSpeed\Middleware\ApiPerformanceHeaders
//   - VinkiusLabs\LaravelPageSpeed\Middleware\ApiResponseCache
//   - VinkiusLabs\LaravelPageSpeed\Middleware\ApiCircuitBreaker
//   - VinkiusLabs\LaravelPageSpeed\Middleware\ApiHealthCheck
package laravelpagespeed
