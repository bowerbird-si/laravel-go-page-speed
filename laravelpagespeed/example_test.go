package laravelpagespeed_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/bowerbird-si/laravel-go-page-speed/laravelpagespeed"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func ExamplePageSpeedPipeline() {
	app, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV": "testing",
			"APP_KEY": "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		}),
		Packages: []laravel.Package{laravelpagespeed.New()},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.PageSpeedPipeline{}).Get("/", func(_ *web.Request) *web.Response {
					return web.HTML(`<!DOCTYPE html><html><head><!-- note --><title>Hi</title></head><body><div style="color: red;"><a href="https://example.com">Docs</a></div></body></html>`)
				})
			},
		},
	})
	if err != nil {
		panic(err)
	}
	defer app.Close()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	app.ServeHTTP(rec, req)

	body := rec.Body.String()
	fmt.Println(strings.Contains(body, `<style>.page_speed_1{ color: red; }</style>`))
	fmt.Println(strings.Contains(body, `<link rel="dns-prefetch" href="//example.com">`))
	// Output:
	// true
	// true
}

func ExampleAPISecurityHeaders() {
	app, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV": "testing",
			"APP_KEY": "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		}),
		Packages: []laravel.Package{laravelpagespeed.New()},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.APISecurityHeaders{}, laravelpagespeed.APIETag{}).Get("/api/status", func(_ *web.Request) *web.Response {
					return web.JSON(map[string]string{"status": "ok"})
				})
			},
		},
	})
	if err != nil {
		panic(err)
	}
	defer app.Close()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	app.ServeHTTP(rec, req)

	fmt.Println(rec.Header().Get("X-Content-Type-Options"))
	fmt.Println(rec.Header().Get("ETag") != "")
	// Output:
	// nosniff
	// true
}
