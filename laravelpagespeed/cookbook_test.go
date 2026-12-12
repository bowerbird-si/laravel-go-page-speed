package laravelpagespeed_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
	"github.com/bowerbird-si/laravel-go-page-speed/laravelpagespeed"
	"go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

type cookbookUser struct {
	ID int64
}

func (u cookbookUser) AuthIdentifier() string  { return strconv.FormatInt(u.ID, 10) }
func (cookbookUser) AuthPassword() string      { return "" }
func (cookbookUser) AuthRememberToken() string { return "" }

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

	// Verified token map managed server-side (never trusting caller-supplied user IDs).
	verifiedTokens := map[string]cookbookUser{
		"tok-alice": {ID: 42},
		"tok-bob":   {ID: 99},
	}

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
				tokenAuth := auth.Via(func(r *web.Request) (*cookbookUser, error) {
					user, ok := verifiedTokens[r.BearerToken()]
					if !ok {
						return nil, nil
					}
					return &user, nil
				})
				route.Middleware(tokenAuth, laravelpagespeed.APIResponseCache{}).
					Get("/api/users/42/projects", func(_ *web.Request) *web.Response {
						n := listCalls.Add(1)
						return web.JSON(map[string]int64{"version": n})
					})
				route.Middleware(tokenAuth, laravelpagespeed.APIResponseCache{}).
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

	// Unauthenticated or forged token is rejected by auth.Via and never reads or writes per-user cache.
	unauth := client.WithHeader("Authorization", "Bearer forged").Get("/api/users/42/projects")
	if unauth.Status != 401 || unauth.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("forged bearer token should be rejected with 401 and no cache header, got status=%d cache=%q",
			unauth.Status, unauth.Header.Get("X-Cache-Status"))
	}

	// Verified bearer tokens populate auth.ID(r) and isolate per-user entries.
	alice1 := client.WithHeader("Authorization", "Bearer tok-alice").Get("/api/users/42/projects").AssertOK()
	alice2 := client.WithHeader("Authorization", "Bearer tok-alice").Get("/api/users/42/projects").AssertOK()
	bob1 := client.WithHeader("Authorization", "Bearer tok-bob").Get("/api/users/42/projects").AssertOK()
	if alice1.Header.Get("X-Cache-Status") != "MISS" || alice2.Header.Get("X-Cache-Status") != "HIT" || alice1.Body != alice2.Body {
		t.Fatal("expected verified user alice HIT")
	}
	if bob1.Header.Get("X-Cache-Status") != "MISS" || bob1.Body == alice1.Body {
		t.Fatal("verified user bob must not receive alice's cached response")
	}
	client.WithHeader("Authorization", "Bearer tok-alice").Post("/api/users/42/projects", nil).AssertOK()
	aliceAfter := client.WithHeader("Authorization", "Bearer tok-alice").Get("/api/users/42/projects").AssertOK()
	if aliceAfter.Header.Get("X-Cache-Status") != "MISS" || aliceAfter.Body == alice1.Body {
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
