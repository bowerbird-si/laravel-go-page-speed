# Cookbook

End-to-end recipes for common HTML optimization, custom pipeline, per-user API caching, circuit breaking, and health check setups in Laravel for Go.

Every recipe below is compiled and verified in [`laravelpagespeed/cookbook_test.go`](../laravelpagespeed/cookbook_test.go).

## 1. Custom HTML pipeline without quote removal

### Goal

Optimize HTML responses with inline CSS, DNS prefetch, comment removal, URL trimming, whitespace collapse, and script deferring while keeping quoted attributes intact for strict HTML templates.

### Complete code

```go
custom := pagespeed.NewPipeline(
	pagespeed.TransformInlineCSS,
	pagespeed.TransformElideAttributes,
	pagespeed.TransformInsertDNSPrefetch,
	pagespeed.TransformRemoveComments,
	pagespeed.TransformTrimURLs,
	pagespeed.TransformCollapseWhitespace,
	pagespeed.TransformDeferJavascript,
)

app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{laravelpagespeed.New()},
	Routes: laravel.Routes{
		Bare: func(route *routing.Router, _ *config.Config) {
			route.Middleware(laravelpagespeed.PageSpeedPipeline{Pipeline: &custom}).
				Get("/article", func(_ *web.Request) *web.Response {
					return web.HTML(`<!DOCTYPE html><html><head><title>Post</title></head><body><img src="/hero.png" width="800"/></body></html>`)
				})
		},
	},
})
```

### How it works and pitfalls

Passing a custom `*pagespeed.Pipeline` runs only the selected transforms in a single pass. If a route's response includes a Content-Security-Policy that separates `style-src-attr` from `style-src-elem`, `PageSpeedPipeline` skips `TransformInlineCSS` automatically while running the other stages.

## 2. Skip optimization dynamically inside a handler

### Goal

Keep PageSpeed enabled on a route group while letting specific handler branches (for example, an HTML email preview or raw code view) bypass optimization.

### Complete code

```go
route.Middleware(laravelpagespeed.PageSpeedPipeline{}).Get("/preview", func(r *web.Request) *web.Response {
	if r.URL.Query().Get("raw") == "1" {
		laravelpagespeed.MarkSkipPageSpeed(r)
	}
	return web.HTML(`<!DOCTYPE html><html><head><!-- keep when raw --></head><body><p>Preview</p></body></html>`)
})
```

### How it works and pitfalls

`MarkSkipPageSpeed(r)` toggles an atomic flag attached to the request context by the HTML middleware, so no custom HTTP header leaks to clients. Responses with `Cache-Control: no-transform` also skip automatically.

## 3. Authenticated per-user API response caching with mutation purge

### Goal

Cache `GET /api/users/42/projects` responses separately for each authenticated user verified by `go.laravel.com/auth` and invalidate cached entries automatically when a `POST` mutates the same resource path.

### Complete code

```go
app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{
		laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
			cfg.APICacheEnabled = true
			cfg.APICachePerUser = true
			cfg.APICacheAuthenticated = true
			cfg.APICacheTTL = 120
		}),
	},
	Routes: laravel.Routes{
		Bare: func(route *routing.Router, _ *config.Config) {
			tokenAuth := auth.Via(func(r *web.Request) (*User, error) {
				return verifyBearerToken(r.Context(), r.BearerToken())
			})
			route.Middleware(tokenAuth, laravelpagespeed.APIResponseCache{}).
				Get("/api/users/42/projects", listProjects)
			route.Middleware(tokenAuth, laravelpagespeed.APIResponseCache{}).
				Post("/api/users/42/projects", createProject)
		},
	},
})
```

### How it works and pitfalls

`APIResponseCache` reads the verified user identity from `auth.ID(r)` automatically after `auth.Via` or `auth.Session`. Never populate `WithCacheUserID` from an unverified client header; use it only when wiring a custom verified authentication layer. Requests without a verified user ID always bypass per-user caching, and responses carrying `Set-Cookie` or `res.WithCookie(...)` are never cached.

## 4. Circuit breaker scoped by route name with JSON health probes

### Goal

Protect a flaky upstream dependency with a route-scoped circuit breaker and expose a cached `/health` endpoint backed by explicit Go probes.

### Complete code

```go
app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{
		laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
			cfg.APICircuitBreakerEnabled = true
			cfg.APICircuitBreakerThreshold = 2
			cfg.APICircuitBreakerTimeout = 30
			cfg.APICircuitBreakerScope = "route"
			cfg.APIHealthIncludeAppInfo = false
			cfg.HealthProbes["billing"] = func(ctx context.Context) pagespeed.CheckResult {
				return pagespeed.CheckResult{
					Status:       pagespeed.CheckOK,
					Message:      "reachable",
					ResponseTime: "2ms",
				}
			}
		}),
	},
	Routes: laravel.Routes{
		Bare: func(route *routing.Router, _ *config.Config) {
			route.Middleware(laravelpagespeed.APICircuitBreaker{}).
				Get("/api/billing/invoices", invoicesHandler).
				Name("billing.invoices")
			route.Middleware(laravelpagespeed.APIHealthCheck{}).
				Get("/health", func(_ *web.Request) *web.Response {
					return web.NoContent()
				})
		},
	},
})
```

### How it works and pitfalls

Setting `APICircuitBreakerScope = "route"` keys the breaker by `r.Route().Name` (`"billing.invoices"`). When two consecutive 5xx or slow responses occur, subsequent callers immediately receive `503 Service Unavailable` with `Retry-After` until the timeout expires and a single half-open probe tests recovery. Set `APIHealthIncludeAppInfo = false` on public endpoints if you prefer not to publish application metadata.
