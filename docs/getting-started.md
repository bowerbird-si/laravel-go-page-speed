# Getting started

Install `laravel-go-page-speed`, run the framework-free HTML optimization pipeline, and wire the package and middlewares into a Laravel for Go application.

## Prerequisites

- Go 1.27 or newer.
- Laravel for Go (`go.laravel.com` v0.3.0) when using the `laravelpagespeed` adapter. The root `pagespeed` package works without the framework.

## Installation

Add the module with `go get`:

```shellscript
go get github.com/bowerbird-si/laravel-go-page-speed
```

- Import `github.com/bowerbird-si/laravel-go-page-speed` (`pagespeed`) for framework-free HTML transforms and API helpers.
- Import `github.com/bowerbird-si/laravel-go-page-speed/laravelpagespeed` for Laravel for Go middlewares and package registration.

## Quick start

Run the default cascade-preserving HTML pipeline on a document string (verified in [`example_test.go`](../example_test.go)). To also hoist inline `style` attributes with `InlineCSS`, call `pagespeed.FullPipeline()` instead:

```go
package main

import (
	"fmt"
	"strings"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
)

func main() {
	html := `<!DOCTYPE html>
<html>
<head>
    <!-- meta comment -->
    <title>Welcome</title>
</head>
<body>
    <div style="color: red; padding: 10px;">
        <a href="https://example.com/docs">Docs</a>
    </div>
    <form method="get">
        <input type="text" disabled="true"/>
    </form>
    <script src="https://cdn.example.com/app.js"></script>
</body>
</html>`

	optimized, err := pagespeed.DefaultPipeline().Run(html)
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(optimized, `<link rel="dns-prefetch" href="//example.com">`))
	fmt.Println(strings.Contains(optimized, `<form> <input type=text disabled> </form>`))
}
```

If an input exceeds `Limits.MaxInputBytes` (2 MiB by default), `Run` returns an error matching `errors.Is(err, pagespeed.ErrInputTooLarge)`.

## Laravel for Go setup

Register `laravelpagespeed.New()` in `laravel.Options.Packages` and attach `PageSpeedPipeline` or individual middlewares to routes (verified in [`laravelpagespeed/example_test.go`](../laravelpagespeed/example_test.go)):

```go
app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{laravelpagespeed.New()},
	Routes: laravel.Routes{
		Bare: func(route *routing.Router, _ *config.Config) {
			route.Middleware(laravelpagespeed.PageSpeedPipeline{}).Get("/", func(_ *web.Request) *web.Response {
				return web.HTML(`<!DOCTYPE html><html><head><!-- note --><title>Hi</title></head><body><div style="color: red;"><a href="https://example.com">Docs</a></div></body></html>`)
			})
			route.Middleware(
				laravelpagespeed.APISecurityHeaders{},
				laravelpagespeed.APIETag{},
			).Get("/api/status", func(_ *web.Request) *web.Response {
				return web.JSON(map[string]string{"status": "ok"})
			})
		},
	},
})
```

Each middleware struct works with its zero value by reading the application's registered `laravelpagespeed.Service`, or falls back to `DefaultConfig()` when called outside a booted application.

## Next

- Read [HTML middlewares](html-middlewares.md) for what each of the eight transforms changes and preserves.
- Read [API middlewares](api-middlewares.md) for JSON minification, ETags, headers, compression, caching, circuit breaking, and health checks.
- Read [Configuration](configuration.md) for environment variables, skip patterns, and byte limits.
