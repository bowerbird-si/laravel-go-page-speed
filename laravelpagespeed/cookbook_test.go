package laravelpagespeed_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
	"github.com/bowerbird-si/laravel-go-page-speed/laravelpagespeed"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

func TestCookbookCustomPipelineAndDynamicSkip(t *testing.T) {
	custom := pagespeed.NewPipeline(
		pagespeed.TransformInlineCSS,
		pagespeed.TransformElideAttributes,
		pagespeed.TransformInsertDNSPrefetch,
		pagespeed.TransformRemoveComments,
		pagespeed.TransformTrimURLs,
		pagespeed.TransformCollapseWhitespace,
		pagespeed.TransformDeferJavascript,
	)

	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{laravelpagespeed.New()},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.PageSpeedPipeline{Pipeline: &custom}).
					Get("/article", func(_ *web.Request) *web.Response {
						return web.HTML(`<!DOCTYPE html><html><head><title>Post</title></head><body><img src="/hero.png" width="800"/></body></html>`)
					})

				route.Middleware(laravelpagespeed.PageSpeedPipeline{}).Get("/preview", func(r *web.Request) *web.Response {
					if r.URL.Query().Get("raw") == "1" {
						laravelpagespeed.MarkSkipPageSpeed(r)
					}
					return web.HTML(`<!DOCTYPE html><html><head><!-- keep when raw --></head><body><p>Preview</p></body></html>`)
				})
			},
		},
	})

	client := webtest.New(t, app)
	article := client.Get("/article").AssertOK().Body
	if !strings.Contains(article, `width="800"`) {
		t.Fatalf("custom pipeline without RemoveQuotes should keep quotes: %s", article)
	}

	rawPreview := client.Get("/preview?raw=1").AssertOK().Body
	if !strings.Contains(rawPreview, `<!-- keep when raw -->`) {
		t.Fatalf("MarkSkipPageSpeed should preserve comment: %s", rawPreview)
	}
	optPreview := client.Get("/preview").AssertOK().Body
	if strings.Contains(optPreview, `<!-- keep when raw -->`) {
		t.Fatalf("normal preview should strip comment: %s", optPreview)
	}
}

func TestCookbookPerUserCacheAndRouteCircuitBreakerHealth(t *testing.T) {
	var listCalls atomic.Int64
	var invoiceCalls atomic.Int64

	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{
			laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
				cfg.APICacheEnabled = true
				cfg.APICachePerUser = true
				cfg.APICacheAuthenticated = true
				cfg.APICacheTTL = 120
				cfg.APICircuitBreakerEnabled = true
				cfg.APICircuitBreakerThreshold = 2
				cfg.APICircuitBreakerTimeout = 30
				cfg.APICircuitBreakerScope = "route"
				cfg.APIHealthIncludeAppInfo = false
				cfg.HealthProbes["billing"] = func(context.Context) pagespeed.CheckResult {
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
				authMiddleware := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
					if uid := r.Header.Get("X-User-ID"); uid != "" {
						r = r.WithContext(laravelpagespeed.WithCacheUserID(r, uid))
					}
					return next(r)
				})
				route.Middleware(authMiddleware, laravelpagespeed.APIResponseCache{}).
					Get("/api/users/42/projects", func(_ *web.Request) *web.Response {
						n := listCalls.Add(1)
						return web.JSON(map[string]int64{"version": n})
					})
				route.Middleware(authMiddleware, laravelpagespeed.APIResponseCache{}).
					Post("/api/users/42/projects", func(_ *web.Request) *web.Response {
						return web.JSON(map[string]bool{"created": true})
					})

				route.Middleware(laravelpagespeed.APICircuitBreaker{}).
					Get("/api/billing/invoices", func(_ *web.Request) *web.Response {
						invoiceCalls.Add(1)
						return web.JSON(map[string]string{"error": "timeout"}).WithStatus(503)
					}).
					Name("billing.invoices")
				route.Middleware(laravelpagespeed.APIHealthCheck{}).
					Get("/health", func(_ *web.Request) *web.Response {
						return web.NoContent()
					})
			},
		},
	})

	client := webtest.New(t, app)

	// Per-user cache + POST invalidation
	u1First := client.WithHeader("X-User-ID", "42").Get("/api/users/42/projects").AssertOK()
	u1Second := client.WithHeader("X-User-ID", "42").Get("/api/users/42/projects").AssertOK()
	if u1First.Header.Get("X-Cache-Status") != "MISS" || u1Second.Header.Get("X-Cache-Status") != "HIT" || u1First.Body != u1Second.Body {
		t.Fatal("expected user 42 HIT")
	}
	client.WithHeader("X-User-ID", "42").Post("/api/users/42/projects", nil).AssertOK()
	u1After := client.WithHeader("X-User-ID", "42").Get("/api/users/42/projects").AssertOK()
	if u1After.Header.Get("X-Cache-Status") != "MISS" || u1After.Body == u1First.Body {
		t.Fatal("expected cache purged after POST")
	}

	// Route-scoped circuit breaker
	for range 2 {
		if status := client.Get("/api/billing/invoices").Status; status != 503 {
			t.Fatalf("expected 503, got %d", status)
		}
	}
	open := client.Get("/api/billing/invoices")
	if open.Status != 503 || open.Header.Get("X-Circuit-Breaker-ID") != "billing.invoices" || open.Header.Get("X-Circuit-Breaker-State") != "open" {
		t.Fatalf("expected open route circuit: status=%d id=%q state=%q",
			open.Status, open.Header.Get("X-Circuit-Breaker-ID"), open.Header.Get("X-Circuit-Breaker-State"))
	}
	if invoiceCalls.Load() != 2 {
		t.Fatalf("expected open breaker to skip handler, calls=%d", invoiceCalls.Load())
	}

	// Health check with app info omitted
	healthRes := client.Get("/health").AssertOK()
	var report pagespeed.HealthReport
	if err := json.Unmarshal([]byte(healthRes.Body), &report); err != nil {
		t.Fatalf("unmarshal health: %v", err)
	}
	if report.Status != "healthy" || report.Application != nil || report.Checks["billing"].Status != pagespeed.CheckOK {
		t.Fatalf("unexpected health report: %+v", report)
	}
}
