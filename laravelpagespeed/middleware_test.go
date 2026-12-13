package laravelpagespeed_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
	"github.com/bowerbird-si/laravel-go-page-speed/laravelpagespeed"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/cookie"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

const sampleHTML = `<!DOCTYPE html>
<html>
<head>
<!-- head comment -->
<title>Demo</title>
</head>
<body>
<div style="color: red;"><a href="http://example.com/a">Link</a><a href="https://secure.example.com/b">Secure</a></div>
<form method="get"><input type="text" disabled="true"/></form>
<script src="https://cdn.example.com/app.js"></script>
</body>
</html>`

func newTestApp(t *testing.T, opts laravel.Options) *laravel.App {
	t.Helper()
	if opts.Env == nil {
		opts.Env = config.NewEnv(map[string]string{
			"APP_ENV":   "testing",
			"APP_DEBUG": "false",
			"APP_KEY":   "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		})
	}
	app, err := laravel.New(opts)
	if err != nil {
		t.Fatalf("laravel.New: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

func TestPackageRegistersConfigDefaultsAndEnableFlagControlsProcessing(t *testing.T) {
	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{laravelpagespeed.New()},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.TrimURLs{}).Get("/page", func(r *web.Request) *web.Response {
					svc := laravelpagespeed.From(r)
					if !svc.Config().Enable {
						t.Error("expected default Enable=true")
					}
					return web.HTML(sampleHTML)
				})
			},
		},
	})

	client := webtest.New(t, app)
	res := client.Get("/page").AssertOK()
	if !strings.Contains(res.Body, `href="//example.com/a"`) {
		t.Fatalf("expected http:// URL trimmed, got:\n%s", res.Body)
	}
	// On plain HTTP requests, explicit https:// URLs must NOT be downgraded.
	if !strings.Contains(res.Body, `href="https://secure.example.com/b"`) {
		t.Fatalf("HTTP request must preserve explicit https:// URL, got:\n%s", res.Body)
	}
	// On HTTPS requests, explicit https:// URLs may be trimmed cleanly.
	resHTTPS := client.Get("https://app.example.test/page").AssertOK()
	if !strings.Contains(resHTTPS.Body, `href="//secure.example.com/b"`) {
		t.Fatalf("HTTPS request should trim https:// URL, got:\n%s", resHTTPS.Body)
	}

	// Disabled via LARAVEL_PAGE_SPEED_ENABLE=false.
	appDisabled := newTestApp(t, laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV":                   "testing",
			"APP_KEY":                   "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
			"LARAVEL_PAGE_SPEED_ENABLE": "false",
		}),
		Packages: []laravel.Package{laravelpagespeed.New()},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.TrimURLs{}).Get("/page", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})
			},
		},
	})
	res2 := webtest.New(t, appDisabled).Get("/page").AssertOK()
	if res2.Body != sampleHTML {
		t.Fatalf("expected unchanged HTML when disabled, got:\n%s", res2.Body)
	}

	// Invalid config rejected at startup.
	_, err := laravelpagespeed.NewService(func(cfg *laravelpagespeed.Config) {
		cfg.MaxResponseBytes = -1
	})
	if !errors.Is(err, pagespeed.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig, got %v", err)
	}
}

func TestAllEightHTMLMiddlewaresAndPipelineWorkEndToEnd(t *testing.T) {
	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{laravelpagespeed.New()},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(
					laravelpagespeed.DeferJavascript{},
					laravelpagespeed.CollapseWhitespace{},
					laravelpagespeed.RemoveQuotes{},
					laravelpagespeed.TrimURLs{},
					laravelpagespeed.RemoveComments{},
					laravelpagespeed.InsertDNSPrefetch{},
					laravelpagespeed.ElideAttributes{},
					laravelpagespeed.InlineCSS{},
				).Get("/chained", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})

				full := pagespeed.FullPipeline()
				route.Middleware(laravelpagespeed.PageSpeedPipeline{Pipeline: &full}).Get("/full-pipeline", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})

				route.Middleware(laravelpagespeed.PageSpeedPipeline{}).Get("/pipeline", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})
			},
		},
	})

	client := webtest.New(t, app)
	// Chained (all 8) and FullPipeline over HTTPS hoist inline CSS and trim https:// URLs.
	for _, path := range []string{"https://app.example.test/chained", "https://app.example.test/full-pipeline"} {
		body := client.Get(path).AssertOK().Body
		for _, want := range []string{
			`<style>.page_speed_1{ color: red; }</style>`,
			`<link rel="dns-prefetch" href="//example.com">`,
			`<form><input type=text disabled></form>`,
			`src=//cdn.example.com/app.js defer></script>`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing %q in:\n%s", path, want, body)
			}
		}
		if strings.Contains(body, "<!-- head comment -->") {
			t.Fatalf("%s did not strip comment:\n%s", path, body)
		}
	}

	// Default PageSpeedPipeline keeps inline style attributes (cascade-safe) and preserves https:// on HTTP.
	defBody := client.Get("/pipeline").AssertOK().Body
	for _, want := range []string{
		`style="color: red;"`,
		`<link rel="dns-prefetch" href="//example.com">`,
		`<form><input type=text disabled></form>`,
		`href="//example.com/a"`,
		`href="https://secure.example.com/b"`,
		`src=https://cdn.example.com/app.js defer></script>`,
	} {
		if !strings.Contains(defBody, want) {
			t.Fatalf("/pipeline missing %q in:\n%s", want, defBody)
		}
	}
}

func TestSkipsRoutesNonHTMLStreamsFilesDownloadsOptOutAndOversized(t *testing.T) {
	tmpFile := filepath.Join(t.TempDir(), "static.html")
	if err := os.WriteFile(tmpFile, []byte(sampleHTML), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	var streamProduced atomic.Bool
	var streamSawMiddlewareReturned atomic.Bool

	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{laravelpagespeed.New()},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				mw := laravelpagespeed.TrimURLs{}
				route.Middleware(mw).Get("/_debugbar/open", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})
				route.Middleware(mw).Get("/files/report.pdf", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})
				// Raw valid JSON containing literal unescaped <a href="http://..."> markup
				// so removing the HTML Content-Type eligibility guard mutates it and fails.
				route.Middleware(mw).Get("/json", func(_ *web.Request) *web.Response {
					return &web.Response{
						Status: http.StatusOK,
						Header: http.Header{"Content-Type": {"application/json"}},
						Body:   []byte(`{"html":"<a href=\"http://example.com/x\">x</a>"}`),
					}
				})
				route.Middleware(mw).Get("/nil-html", func(_ *web.Request) *web.Response {
					return &web.Response{
						Status: http.StatusOK,
						Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}},
						Body:   nil,
					}
				})
				customSmallPipe := pagespeed.DefaultPipeline().WithLimits(pagespeed.NewLimits(32))
				route.Middleware(laravelpagespeed.PageSpeedPipeline{Pipeline: &customSmallPipe}).Get("/pipeline-small-limit", func(_ *web.Request) *web.Response {
					return web.HTML(`<!DOCTYPE html><html><head><!-- comment --></head><body><p>Hello world</p></body></html>`)
				})
				route.Middleware(mw).Get("/download", func(_ *web.Request) *web.Response {
					return web.Download(tmpFile, "page.html")
				})
				route.Middleware(mw).Get("/file", func(_ *web.Request) *web.Response {
					return web.File(tmpFile)
				})
				route.Middleware(mw).Get("/stream", func(_ *web.Request) *web.Response {
					res := web.Stream(func(w io.Writer) error {
						streamProduced.Store(true)
						_, err := io.WriteString(w, sampleHTML)
						return err
					})
					res.Header.Set("Content-Type", "text/html; charset=utf-8")
					return res
				})
				route.Middleware(web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
					res := mw.Handle(r, next)
					// Verify stream producer has NOT run while middleware returned.
					if !streamProduced.Load() {
						streamSawMiddlewareReturned.Store(true)
					}
					return res
				})).Get("/stream-order", func(_ *web.Request) *web.Response {
					res := web.Stream(func(w io.Writer) error {
						streamProduced.Store(true)
						_, err := io.WriteString(w, sampleHTML)
						return err
					})
					res.Header.Set("Content-Type", "text/html; charset=utf-8")
					return res
				})
				route.Middleware(mw).Get("/stream-download", func(_ *web.Request) *web.Response {
					return web.StreamDownload("export.html", func(w io.Writer) error {
						_, err := io.WriteString(w, sampleHTML)
						return err
					})
				})
				route.Middleware(mw).Get("/opt-out", func(r *web.Request) *web.Response {
					laravelpagespeed.MarkSkipPageSpeed(r)
					return web.HTML(sampleHTML)
				})
				route.Middleware(laravelpagespeed.RemoveComments{}).Get("/with-length", func(_ *web.Request) *web.Response {
					res := web.HTML(sampleHTML)
					res.Header.Set("Content-Length", strconv.Itoa(len(sampleHTML)))
					return res
				})
				smallLimitCfg := laravelpagespeed.DefaultConfig()
				smallLimitCfg.MaxResponseBytes = 32
				route.Middleware(laravelpagespeed.TrimURLs{Config: &smallLimitCfg}).Get("/oversized", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})
			},
		},
	})

	client := webtest.New(t, app)
	for _, path := range []string{"/_debugbar/open", "/files/report.pdf", "/download", "/file", "/stream", "/stream-download", "/opt-out", "/oversized"} {
		body := client.Get(path).AssertOK().Body
		if body != sampleHTML {
			t.Fatalf("%s: expected untouched HTML, got:\n%s", path, body)
		}
	}

	streamProduced.Store(false)
	streamSawMiddlewareReturned.Store(false)
	streamBody := client.Get("/stream-order").AssertOK().Body
	if streamBody != sampleHTML {
		t.Fatalf("stream-order altered body")
	}
	if !streamSawMiddlewareReturned.Load() || !streamProduced.Load() {
		t.Fatalf("stream must not be consumed inside middleware: sawBefore=%v produced=%v",
			streamSawMiddlewareReturned.Load(), streamProduced.Load())
	}

	jsonBody := client.Get("/json").AssertOK().Body
	if !strings.Contains(jsonBody, `http://example.com/x`) {
		t.Fatalf("JSON markup was unexpectedly modified: %s", jsonBody)
	}

	// Verify nil-body HTML response stays nil directly through middleware.
	reqNil := web.NewRequest(newHTTPRequest(http.MethodGet, "/nil-html"))
	resNil := (laravelpagespeed.TrimURLs{}).Handle(reqNil, func(_ *web.Request) *web.Response {
		return &web.Response{
			Status: http.StatusOK,
			Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}},
			Body:   nil,
		}
	})
	if resNil.Body != nil {
		t.Fatalf("nil-body HTML response must stay nil, got %q", string(resNil.Body))
	}

	// Custom Pipeline.WithLimits(32) must be respected by PageSpeedPipeline even when Config.MaxResponseBytes is 2 MiB.
	smallPipeBody := client.Get("/pipeline-small-limit").AssertOK().Body
	if !strings.Contains(smallPipeBody, "<!-- comment -->") {
		t.Fatalf("custom Pipeline.WithLimits was ignored: %s", smallPipeBody)
	}

	// Negative Pipeline.Limits falls back to DefaultMaxInputBytes (2 MiB) even when Config.MaxResponseBytes is higher.
	negPipe := pagespeed.DefaultPipeline().WithLimits(pagespeed.Limits{MaxInputBytes: -1})
	bigCfg := laravelpagespeed.DefaultConfig()
	bigCfg.MaxResponseBytes = pagespeed.DefaultMaxInputBytes + 1024
	over2MiB := "<!DOCTYPE html><html><head><!-- big --></head><body>" + strings.Repeat("a", pagespeed.DefaultMaxInputBytes) + "</body></html>"
	reqBig := web.NewRequest(newHTTPRequest(http.MethodGet, "/big-neg-limit"))
	resBig := (laravelpagespeed.PageSpeedPipeline{Pipeline: &negPipe, Config: &bigCfg}).Handle(reqBig, func(_ *web.Request) *web.Response {
		return web.HTML(over2MiB)
	})
	if string(resBig.Body) != over2MiB {
		t.Fatal("negative Pipeline.Limits must fall back to DefaultMaxInputBytes (2 MiB)")
	}

	// Adapter MaxResponseBytes must short-circuit before running transforms (verified via zero debug metrics logs).
	captureOversize := &captureLogHandler{}
	appOversize := newTestApp(t, laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV":   "local",
			"APP_DEBUG": "true",
			"APP_KEY":   "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		}),
		Logger: slog.New(captureOversize),
		Packages: []laravel.Package{laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
			cfg.MaxResponseBytes = 32
			cfg.Logger = slog.New(captureOversize)
		})},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.TrimURLs{}).Get("/big", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})
			},
		},
	})
	if body := webtest.New(t, appOversize).Get("/big").AssertOK().Body; body != sampleHTML {
		t.Fatalf("oversized response was modified")
	}
	captureOversize.mu.Lock()
	for _, msg := range captureOversize.records {
		if strings.Contains(msg, "LaravelPageSpeed") {
			captureOversize.mu.Unlock()
			t.Fatalf("adapter MaxResponseBytes should skip before transform logging, got: %v", captureOversize.records)
		}
	}
	captureOversize.mu.Unlock()

	lenRes := client.Get("/with-length").AssertOK()
	if got := lenRes.Header.Get("Content-Length"); got != strconv.Itoa(len(lenRes.Body)) {
		t.Fatalf("Content-Length=%q, want %d", got, len(lenRes.Body))
	}
}

func TestHTMLEarlyResponseSizeGuard(t *testing.T) {
	// Meta CSP inspection runs before the first core transform's byte check.
	// An oversized eligible response must skip that work as well.
	input := web.HTML("<html><head>" + strings.Repeat("<meta name=x content=y>", 1024) +
		"</head><body><!-- remove --></body></html>")
	cfg := laravelpagespeed.DefaultConfig()
	cfg.MaxResponseBytes = len(input.Body) - 1
	mw := laravelpagespeed.RemoveComments{Config: &cfg}
	req := web.NewRequest(newHTTPRequest(http.MethodGet, "/size-guard"))
	empty := &web.Response{Header: input.Header, Status: input.Status}
	measure := func(res *web.Response) float64 {
		return testing.AllocsPerRun(5, func() {
			if got := mw.Handle(req, func(*web.Request) *web.Response { return res }); got != res {
				t.Fatal("expected the original response")
			}
		})
	}
	skipped := measure(empty)
	if oversized := measure(input); oversized > skipped {
		t.Fatalf("oversized HTML allocated %.0f times vs %.0f for the bodyless path", oversized, skipped)
	}

	// At the configured boundary the same response is eligible and transformed.
	cfg.MaxResponseBytes++
	res := mw.Handle(req, func(*web.Request) *web.Response { return input })
	if strings.Contains(string(res.Body), "<!-- remove -->") {
		t.Fatal("HTML at the response limit was skipped")
	}
}

func newHTTPRequest(method, target string) *http.Request {
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		panic(err)
	}
	return req
}

type captureLogHandler struct {
	mu      sync.Mutex
	records []string
}

func (h *captureLogHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }
func (h *captureLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.records = append(h.records, r.Message)
	h.mu.Unlock()
	return nil
}
func (h *captureLogHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *captureLogHandler) WithGroup(_ string) slog.Handler      { return h }

func TestDebugMetricsLogsEventWhenAppDebugIsEnabled(t *testing.T) {
	capture := &captureLogHandler{}
	app := newTestApp(t, laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV":   "local",
			"APP_DEBUG": "true",
			"APP_KEY":   "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		}),
		Logger: slog.New(capture),
		Packages: []laravel.Package{laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
			cfg.Logger = slog.New(capture)
		})},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.CollapseWhitespace{}).Get("/debug-html", func(_ *web.Request) *web.Response {
					return web.HTML(sampleHTML)
				})
			},
		},
	})

	res := webtest.New(t, app).Get("/debug-html").AssertOK()
	if len(res.Body) >= len(sampleHTML) {
		t.Fatalf("expected collapsed HTML smaller than input")
	}

	capture.mu.Lock()
	defer capture.mu.Unlock()
	found := false
	for _, msg := range capture.records {
		if strings.Contains(msg, "LaravelPageSpeed") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected LaravelPageSpeed debug log entry, got: %v", capture.records)
	}
}

func TestAPIMiddlewaresWorkEndToEnd(t *testing.T) {
	var cacheCalls atomic.Int64
	var failCalls atomic.Int64

	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{
			laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
				cfg.APITrackQueries = true
				cfg.APIQueryThreshold = 2
				cfg.APIShowCompressionMetrics = true
				cfg.APICacheEnabled = true
				cfg.APICircuitBreakerEnabled = true
				cfg.APICircuitBreakerThreshold = 2
				cfg.APICircuitBreakerTimeout = 60
				cfg.HealthProbes["db"] = func(context.Context) pagespeed.CheckResult {
					return pagespeed.CheckResult{Status: pagespeed.CheckOK, Message: "ok", ResponseTime: "1ms"}
				}
			}),
		},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.MinifyJSON{}).Get("/api/minify", func(_ *web.Request) *web.Response {
					res := &web.Response{
						Status: http.StatusOK,
						Header: http.Header{"Content-Type": {"application/json"}},
						Body:   []byte("{\n  \"a\": 1,\n  \"url\": \"https://example.com/x\"\n}"),
					}
					return res
				})

				route.Middleware(laravelpagespeed.APIETag{}).Get("/api/etag", func(_ *web.Request) *web.Response {
					type payload struct {
						ID   int    `json:"id"`
						Name string `json:"name"`
					}
					return web.JSON(payload{ID: 1, Name: "Test"})
				})

				route.Middleware(laravelpagespeed.APISecurityHeaders{}).Get("/api/secure", func(_ *web.Request) *web.Response {
					return web.JSON(map[string]bool{"ok": true})
				})

				route.Middleware(laravelpagespeed.APIResponseCompression{}).Get("/api/compress", func(_ *web.Request) *web.Response {
					items := make([]map[string]any, 50)
					for i := range 50 {
						items[i] = map[string]any{"id": i, "text": "lorem ipsum dolor sit amet"}
					}
					return web.JSON(items)
				})

				route.Middleware(laravelpagespeed.APIPerformanceHeaders{}).Get("/api/perf", func(r *web.Request) *web.Response {
					laravelpagespeed.RecordQueries(r, 3)
					laravelpagespeed.IncrementQueries(r, 2)
					return web.JSON(map[string]bool{"ok": true})
				})

				route.Middleware(laravelpagespeed.APIResponseCache{}).Get("/api/items/42", func(_ *web.Request) *web.Response {
					n := cacheCalls.Add(1)
					return web.JSON(map[string]int64{"call": n})
				})
				route.Middleware(laravelpagespeed.APIResponseCache{}).Post("/api/items/42", func(_ *web.Request) *web.Response {
					return web.JSON(map[string]bool{"updated": true})
				})

				route.Middleware(laravelpagespeed.APICircuitBreaker{}).Get("/api/flaky", func(_ *web.Request) *web.Response {
					failCalls.Add(1)
					return web.JSON(map[string]bool{"err": true}).WithStatus(http.StatusInternalServerError)
				})

				route.Middleware(laravelpagespeed.APIHealthCheck{}).Get("/health", func(_ *web.Request) *web.Response {
					return web.Text("fallback")
				})
			},
		},
	})

	client := webtest.New(t, app)

	// MinifyJSON
	minRes := client.Get("/api/minify").AssertOK()
	if minRes.Body != `{"a":1,"url":"https://example.com/x"}` {
		t.Fatalf("MinifyJSON got: %s", minRes.Body)
	}

	// APIETag + 304
	etagRes := client.Get("/api/etag").AssertOK()
	etag := etagRes.Header.Get("ETag")
	if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("invalid ETag: %q", etag)
	}
	if etagRes.Header.Get("Cache-Control") == "" {
		t.Fatal("expected default Cache-Control set by APIETag")
	}
	notMod := client.WithHeader("If-None-Match", etag).Get("/api/etag")
	if notMod.Status != http.StatusNotModified || notMod.Body != "" {
		t.Fatalf("expected 304 empty body, got status=%d body=%q", notMod.Status, notMod.Body)
	}

	// APISecurityHeaders HTTP vs HTTPS
	secHTTP := client.Get("/api/secure").AssertOK()
	if secHTTP.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff")
	}
	if secHTTP.Header.Get("Strict-Transport-Security") != "" {
		t.Fatalf("HSTS must not be set over plain HTTP")
	}
	secHTTPS := client.Get("https://api.example.test/api/secure").AssertOK()
	if secHTTPS.Header.Get("Strict-Transport-Security") == "" {
		t.Fatalf("expected HSTS over HTTPS")
	}

	// APIResponseCompression
	compRes := client.WithHeader("Accept-Encoding", "gzip").Get("/api/compress").AssertOK()
	if compRes.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip Content-Encoding, got %q", compRes.Header.Get("Content-Encoding"))
	}
	varyJoined := strings.Join(compRes.Header.Values("Vary"), ", ")
	if !strings.Contains(varyJoined, "Accept-Encoding") {
		t.Fatalf("expected Vary: Accept-Encoding, got %q", varyJoined)
	}
	if compRes.Header.Get("X-Compression-Savings") == "" {
		t.Fatal("expected compression metrics headers")
	}
	zr, err := gzip.NewReader(bytes.NewReader([]byte(compRes.Body)))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	plain, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || !strings.Contains(string(plain), "lorem ipsum") {
		t.Fatalf("gzip decompression failed: %v", err)
	}

	// APIPerformanceHeaders
	perf := client.Get("/api/perf").AssertOK()
	if perf.Header.Get("X-Response-Time") == "" || perf.Header.Get("X-Request-ID") == "" {
		t.Fatal("missing X-Response-Time or X-Request-ID")
	}
	if perf.Header.Get("X-Query-Count") != "5" || perf.Header.Get("X-Performance-Warning") != "High query count detected" {
		t.Fatalf("unexpected query headers: count=%q warn=%q", perf.Header.Get("X-Query-Count"), perf.Header.Get("X-Performance-Warning"))
	}

	// APIResponseCache + mutation purge
	c1 := client.Get("/api/items/42").AssertOK()
	if c1.Header.Get("X-Cache-Status") != "MISS" || c1.Body != `{"call":1}` {
		t.Fatalf("c1 unexpected: status=%q body=%q", c1.Header.Get("X-Cache-Status"), c1.Body)
	}
	c2 := client.Get("/api/items/42").AssertOK()
	if c2.Header.Get("X-Cache-Status") != "HIT" || c2.Body != `{"call":1}` {
		t.Fatalf("c2 unexpected: status=%q body=%q", c2.Header.Get("X-Cache-Status"), c2.Body)
	}
	client.Post("/api/items/42", nil).AssertOK()
	c3 := client.Get("/api/items/42").AssertOK()
	if c3.Header.Get("X-Cache-Status") != "MISS" || c3.Body != `{"call":2}` {
		t.Fatalf("c3 unexpected after purge: status=%q body=%q", c3.Header.Get("X-Cache-Status"), c3.Body)
	}

	// APICircuitBreaker
	for range 2 {
		if status := client.Get("/api/flaky").Status; status != 500 {
			t.Fatalf("expected 500 failure, got %d", status)
		}
	}
	if failCalls.Load() != 2 {
		t.Fatalf("failCalls=%d, want 2", failCalls.Load())
	}
	openRes := client.Get("/api/flaky")
	if openRes.Status != 503 || openRes.Header.Get("X-Circuit-Breaker-State") != "open" || openRes.Header.Get("Retry-After") == "" {
		t.Fatalf("expected open 503 fallback, got status=%d state=%q retry=%q",
			openRes.Status, openRes.Header.Get("X-Circuit-Breaker-State"), openRes.Header.Get("Retry-After"))
	}
	if failCalls.Load() != 2 {
		t.Fatalf("open circuit called upstream handler: failCalls=%d", failCalls.Load())
	}

	// APIHealthCheck
	healthRes := client.Get("/health").AssertOK()
	var report pagespeed.HealthReport
	if err := json.Unmarshal([]byte(healthRes.Body), &report); err != nil {
		t.Fatalf("unmarshal health: %v", err)
	}
	if report.Status != "healthy" || report.Checks["db"].Status != pagespeed.CheckOK {
		t.Fatalf("unexpected health report: %+v", report)
	}
}

func TestAPICacheInvalidationFencesInFlightFill(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			cfg := laravelpagespeed.DefaultConfig()
			cfg.APICacheEnabled = true
			cache := pagespeed.NewResponseCache(16)
			reader := laravelpagespeed.APIResponseCache{Config: &cfg, Cache: cache}
			writer := laravelpagespeed.APIResponseCache{Config: &cfg, Cache: cache}

			const target = "/api/articles/42"
			started := make(chan struct{})
			release := make(chan struct{})
			done := make(chan *web.Response, 1)
			go func() {
				done <- reader.Handle(web.NewRequest(newHTTPRequest(http.MethodGet, target)), func(*web.Request) *web.Response {
					snapshot := web.JSON("before")
					close(started)
					<-release
					return snapshot
				})
			}()
			<-started
			// The mutation must fence the GET even though there is no entry to remove.
			writer.Handle(web.NewRequest(newHTTPRequest(method, target)), func(*web.Request) *web.Response {
				return web.JSON("updated")
			})
			close(release)
			if res := <-done; string(res.Body) != `"before"` {
				t.Fatalf("in-flight GET body = %q", res.Body)
			}
			if got := cache.Len(); got != 0 {
				t.Fatalf("stale fill left %d cache entries", got)
			}

			get := func(want string) {
				t.Helper()
				res := reader.Handle(web.NewRequest(newHTTPRequest(http.MethodGet, target)), func(*web.Request) *web.Response {
					return web.JSON("after")
				})
				if string(res.Body) != `"after"` || res.Header.Get("X-Cache-Status") != want {
					t.Fatalf("got %q (%s), want fresh response (%s)", res.Body, res.Header.Get("X-Cache-Status"), want)
				}
			}
			get("MISS")
			get("HIT")
		})
	}
}

func TestAPICacheEnforcesIsolationRFC9111AndCookies(t *testing.T) {
	var hits atomic.Int64

	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{
			laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
				cfg.APICacheEnabled = true
				cfg.APICacheVaryHeaders = []string{"Accept-Language"}
			}),
		},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				mw := laravelpagespeed.APIResponseCache{}
				route.Middleware(mw).Get("/api/public", func(_ *web.Request) *web.Response {
					n := hits.Add(1)
					return web.JSON(map[string]int64{"n": n}).WithHeader("X-Content-Type-Options", "nosniff")
				})
				route.Middleware(mw).Get("/api/vary-uncovered", func(_ *web.Request) *web.Response {
					n := hits.Add(1)
					return web.JSON(map[string]int64{"n": n}).WithHeader("Vary", "X-Custom-Tenant")
				})
				route.Middleware(mw).Get("/api/private", func(_ *web.Request) *web.Response {
					n := hits.Add(1)
					return web.JSON(map[string]int64{"n": n}).WithHeader("Cache-Control", "private, max-age=60")
				})
				route.Middleware(mw).Get("/api/set-cookie", func(_ *web.Request) *web.Response {
					n := hits.Add(1)
					return web.JSON(map[string]int64{"n": n}).WithCookie(cookie.New("sid", "abc", time.Hour))
				})
				route.Middleware(mw).Get("/api/partial", func(_ *web.Request) *web.Response {
					n := hits.Add(1)
					return web.JSON(map[string]int64{"n": n}).WithStatus(http.StatusPartialContent)
				})
				route.Middleware(mw).Get("/api/vary-star", func(_ *web.Request) *web.Response {
					return web.JSON(map[string]bool{"star": true}).WithHeader("Vary", "*")
				})
			},
		},
	})

	client := webtest.New(t, app)

	// 1. Public response cached; security headers preserved.
	p1 := client.WithHeader("Origin", "https://a.example").Get("/api/public").AssertOK()
	if p1.Header.Get("X-Cache-Status") != "MISS" {
		t.Fatalf("expected MISS, got %q", p1.Header.Get("X-Cache-Status"))
	}
	p2 := client.WithHeader("Origin", "https://a.example").Get("/api/public").AssertOK()
	if p2.Header.Get("X-Cache-Status") != "HIT" || p2.Body != p1.Body || p2.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected HIT: status=%q body=%q nosniff=%q", p2.Header.Get("X-Cache-Status"), p2.Body, p2.Header.Get("X-Content-Type-Options"))
	}

	// 2. Different Origin gets isolated cache key.
	pOther := client.WithHeader("Origin", "https://b.example").Get("/api/public").AssertOK()
	if pOther.Header.Get("X-Cache-Status") != "MISS" || pOther.Body == p1.Body {
		t.Fatal("different Origin must not share cache entry")
	}

	// 3. Credentialed requests bypass cache completely.
	for _, hdr := range [][2]string{
		{"Cookie", "session=secret"},
		{"Authorization", "Bearer tok"},
		{"Proxy-Authorization", "Basic abc"},
		{"Cache-Control", "no-cache"},
		{"Cache-Control", "no-store"},
		{"Pragma", "no-cache"},
	} {
		bypass := client.WithHeader("Origin", "https://a.example").WithHeader(hdr[0], hdr[1]).Get("/api/public").AssertOK()
		if bypass.Header.Get("X-Cache-Status") != "" {
			t.Fatalf("%s: %s must bypass cache", hdr[0], hdr[1])
		}
	}

	// 4. Absent vs empty configured Vary header uses distinct keys.
	langAbsent := client.WithHeader("Origin", "https://v.example").Get("/api/public").AssertOK()
	langEmpty := client.WithHeader("Origin", "https://v.example").WithHeader("Accept-Language", "").Get("/api/public").AssertOK()
	if langAbsent.Header.Get("X-Cache-Status") != "MISS" || langEmpty.Header.Get("X-Cache-Status") != "MISS" || langAbsent.Body == langEmpty.Body {
		t.Fatal("absent vs empty Vary header must use distinct cache keys")
	}

	// 5. Uncovered Vary, private, WithCookie, 206, Vary: * are never stored.
	for _, path := range []string{"/api/vary-uncovered", "/api/private", "/api/set-cookie", "/api/partial", "/api/vary-star"} {
		r1 := client.Get(path)
		r2 := client.Get(path)
		if r1.Header.Get("X-Cache-Status") != "" || r2.Header.Get("X-Cache-Status") != "" {
			t.Fatalf("%s must not be cached", path)
		}
	}

	// 6. Per-user mode isolates users and bypasses when user ID is missing.
	var userHits atomic.Int64
	appUser := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{
			laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
				cfg.APICacheEnabled = true
				cfg.APICachePerUser = true
				cfg.APICacheAuthenticated = true
			}),
		},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				injectUser := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
					if uid := r.Header.Get("X-Test-User"); uid != "" {
						r = r.WithContext(laravelpagespeed.WithCacheUserID(r, uid))
					}
					return next(r)
				})
				route.Middleware(injectUser, laravelpagespeed.APIResponseCache{}).Get("/api/me", func(_ *web.Request) *web.Response {
					n := userHits.Add(1)
					return web.JSON(map[string]int64{"n": n}).WithHeader("Cache-Control", "private, max-age=60")
				})
			},
		},
	})
	uClient := webtest.New(t, appUser)
	g1 := uClient.Get("/api/me").AssertOK()
	g2 := uClient.Get("/api/me").AssertOK()
	if g1.Header.Get("X-Cache-Status") != "" || g1.Body == g2.Body {
		t.Fatal("missing user ID in per-user mode must bypass")
	}
	a1 := uClient.WithHeader("Cookie", "sid=a").WithHeader("X-Test-User", "alice").Get("/api/me").AssertOK()
	a2 := uClient.WithHeader("Cookie", "sid=a").WithHeader("X-Test-User", "alice").Get("/api/me").AssertOK()
	b1 := uClient.WithHeader("Cookie", "sid=b").WithHeader("X-Test-User", "bob").Get("/api/me").AssertOK()
	if a1.Header.Get("X-Cache-Status") != "MISS" || a2.Header.Get("X-Cache-Status") != "HIT" || a1.Body != a2.Body {
		t.Fatal("same user should hit cache")
	}
	if b1.Header.Get("X-Cache-Status") != "MISS" || b1.Body == a1.Body {
		t.Fatal("different user must not share cache entry")
	}
}

func TestAPIGuardsETagPolicyCircuitRouteScopeSlowPerfAndCSP(t *testing.T) {
	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{
			laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
				cfg.APISlowRequestThresholdMs = 0
				cfg.APICircuitBreakerEnabled = true
				cfg.APICircuitBreakerThreshold = 1
				cfg.APICircuitBreakerScope = "route"
			}),
		},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Middleware(laravelpagespeed.APIETag{}).Get("/api/etag-nocache", func(_ *web.Request) *web.Response {
					return web.JSON(map[string]bool{"ok": true}).WithHeader("Cache-Control", "no-cache, private")
				})
				route.Middleware(laravelpagespeed.MinifyJSON{}).Get("/api/minify-guarded", func(_ *web.Request) *web.Response {
					return &web.Response{
						Status: http.StatusOK,
						Header: http.Header{
							"Content-Type":  {"application/json"},
							"Cache-Control": {"no-transform"},
						},
						Body: []byte("{\n  \"keep\": 1\n}"),
					}
				})
				route.Middleware(laravelpagespeed.APIResponseCompression{}).Get("/api/compress-secret", func(_ *web.Request) *web.Response {
					items := make([]map[string]any, 50)
					for i := range 50 {
						items[i] = map[string]any{"id": i, "secret": "sensitive-token-value"}
					}
					return web.JSON(items)
				})
				route.Middleware(laravelpagespeed.APIResponseCompression{}).Get("/api/compress-cookie", func(_ *web.Request) *web.Response {
					items := make([]map[string]any, 50)
					for i := range 50 {
						items[i] = map[string]any{"id": i, "text": "repeated compressible data"}
					}
					return web.JSON(items).WithCookie(cookie.New("sid", "xyz", time.Hour))
				})
				route.Middleware(laravelpagespeed.APIPerformanceHeaders{}).Get("/api/slow", func(_ *web.Request) *web.Response {
					time.Sleep(5 * time.Millisecond)
					return web.JSON(map[string]bool{"ok": true})
				})
				route.Middleware(laravelpagespeed.APICircuitBreaker{}).Get("/api/named-fail", func(_ *web.Request) *web.Response {
					return web.JSON(map[string]bool{"err": true}).WithStatus(http.StatusInternalServerError)
				}).Name("orders.show")
				fullPipe := pagespeed.FullPipeline()
				route.Middleware(laravelpagespeed.PageSpeedPipeline{Pipeline: &fullPipe}).Get("/csp-style-split", func(_ *web.Request) *web.Response {
					return web.HTML(`<!DOCTYPE html><html><head></head><body><div style="color: red;">A</div></body></html>`).
						WithHeader("Content-Security-Policy", "style-src-attr 'none'; style-src-elem 'unsafe-inline'")
				})
				route.Middleware(laravelpagespeed.PageSpeedPipeline{}).Get("/csp-meta-hash", func(_ *web.Request) *web.Response {
					return web.HTML(`<!DOCTYPE html><html><head><meta http-equiv="Content-Security-Policy" content="script-src 'sha256-abc'"></head><body><!-- keep --><script>// keep` + "\n" + `var x=1;</script></body></html>`)
				})
			},
		},
	})

	client := webtest.New(t, app)

	etagRes := client.Get("/api/etag-nocache").AssertOK()
	if etagRes.Header.Get("Cache-Control") != "no-cache, private" {
		t.Fatalf("explicit Cache-Control was overwritten: %q", etagRes.Header.Get("Cache-Control"))
	}
	if status := client.WithHeader("If-None-Match", `"a,*,b"`).Get("/api/etag-nocache").Status; status != http.StatusOK {
		t.Fatalf("quoted comma/star If-None-Match returned %d, want 200", status)
	}

	if body := client.Get("/api/minify-guarded").AssertOK().Body; body != "{\n  \"keep\": 1\n}" {
		t.Fatalf("no-transform JSON was modified: %q", body)
	}

	compCred := client.WithHeader("Accept-Encoding", "gzip").WithHeader("Cookie", "sid=123").Get("/api/compress-secret").AssertOK()
	if compCred.Header.Get("Content-Encoding") != "" {
		t.Fatalf("credentialed response without public must not be compressed")
	}
	compCookie := client.WithHeader("Accept-Encoding", "gzip").Get("/api/compress-cookie").AssertOK()
	if compCookie.Header.Get("Content-Encoding") != "" {
		t.Fatalf("response carrying WithCookie must not be compressed")
	}

	slow := client.Get("/api/slow").AssertOK()
	if slow.Header.Get("X-Performance-Warning") != "Slow request detected" {
		t.Fatalf("expected slow warning, got %q", slow.Header.Get("X-Performance-Warning"))
	}

	cb1 := client.Get("/api/named-fail")
	if cb1.Status != 500 || cb1.Header.Get("X-Circuit-Breaker-ID") != "orders.show" {
		t.Fatalf("unexpected cb1: status=%d id=%q", cb1.Status, cb1.Header.Get("X-Circuit-Breaker-ID"))
	}
	cb2 := client.Get("/api/named-fail")
	if cb2.Status != 503 || cb2.Header.Get("X-Circuit-Breaker-State") != "open" {
		t.Fatalf("unexpected cb2: status=%d state=%q", cb2.Status, cb2.Header.Get("X-Circuit-Breaker-State"))
	}

	cspSplit := client.Get("/csp-style-split").AssertOK().Body
	if !strings.Contains(cspSplit, `style="color: red;"`) || strings.Contains(cspSplit, `<style>`) {
		t.Fatalf("split style-src-attr/elem must block inline CSS hoisting: %s", cspSplit)
	}

	cspMeta := client.Get("/csp-meta-hash").AssertOK().Body
	if !strings.Contains(cspMeta, `<!-- keep -->`) || !strings.Contains(cspMeta, `// keep`) {
		t.Fatalf("meta CSP hash must skip HTML optimization: %s", cspMeta)
	}
}

func TestCompressionVaryPreservationMultiAcceptEncodingAndIdentityAuth(t *testing.T) {
	var hits atomic.Int64
	app := newTestApp(t, laravel.Options{
		Packages: []laravel.Package{
			laravelpagespeed.New(func(cfg *laravelpagespeed.Config) {
				cfg.APICacheEnabled = true
				cfg.APICacheVaryHeaders = []string{"Accept-Language", "X-Tenant", "Accept-Encoding"}
			}),
		},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				// Separate Vary header lines must all survive compression followed by caching.
				route.Middleware(laravelpagespeed.APIResponseCache{}, laravelpagespeed.APIResponseCompression{}).
					Get("/api/multi-vary", func(r *web.Request) *web.Response {
						n := hits.Add(1)
						items := make([]map[string]any, 40)
						for i := range 40 {
							items[i] = map[string]any{"n": n, "tenant": r.Header.Get("X-Tenant"), "pad": "compressible-text-value"}
						}
						res := web.JSON(items)
						res.Header.Add("Vary", "Accept-Language")
						res.Header.Add("Vary", "X-Tenant")
						return res
					})

				// Identified user without Cookie/Authorization header must bypass shared cache and compression.
				injectUser := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
					r = r.WithContext(laravelpagespeed.WithCacheUserID(r, "mtls-alice"))
					return next(r)
				})
				route.Middleware(injectUser, laravelpagespeed.APIResponseCache{}, laravelpagespeed.APIResponseCompression{}).
					Get("/api/mtls-user", func(_ *web.Request) *web.Response {
						n := hits.Add(1)
						items := make([]map[string]any, 40)
						for i := range 40 {
							items[i] = map[string]any{"n": n, "secret": "compressible-user-secret"}
						}
						return web.JSON(items)
					})
			},
		},
	})

	// 1. Separate Vary lines preserved across compression and cache; tenant A and tenant B stay isolated.
	client := webtest.New(t, app)
	resA := client.WithHeader("Accept-Encoding", "gzip").WithHeader("Accept-Language", "en").WithHeader("X-Tenant", "alpha").Get("/api/multi-vary").AssertOK()
	if resA.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip, got %q", resA.Header.Get("Content-Encoding"))
	}
	varyAll := strings.Join(resA.Header.Values("Vary"), ", ")
	for _, field := range []string{"Accept-Language", "X-Tenant", "Accept-Encoding"} {
		if !strings.Contains(varyAll, field) {
			t.Fatalf("missing Vary field %q in %q", field, varyAll)
		}
	}
	resB := client.WithHeader("Accept-Encoding", "gzip").WithHeader("Accept-Language", "en").WithHeader("X-Tenant", "beta").Get("/api/multi-vary").AssertOK()
	if resB.Header.Get("X-Cache-Status") != "MISS" || resB.Body == resA.Body {
		t.Fatalf("tenant B must not receive tenant A cached response")
	}

	// 2. Separate Accept-Encoding fields (`*` and `gzip;q=0`) must negotiate identity AND emit Vary: Accept-Encoding.
	reqMultiAE := web.NewRequest(newHTTPRequest(http.MethodGet, "/api/multi-vary"))
	reqMultiAE.Header.Add("Accept-Encoding", "*")
	reqMultiAE.Header.Add("Accept-Encoding", "gzip;q=0")
	compRes := (laravelpagespeed.APIResponseCompression{}).Handle(reqMultiAE, func(_ *web.Request) *web.Response {
		return web.JSON(strings.Repeat("compressible ", 200))
	})
	if compRes.Header.Get("Content-Encoding") != "" {
		t.Fatalf("separate gzip;q=0 must reject gzip, got %q", compRes.Header.Get("Content-Encoding"))
	}
	if !strings.Contains(strings.Join(compRes.Header.Values("Vary"), ", "), "Accept-Encoding") {
		t.Fatalf("identity variant must include Vary: Accept-Encoding, got %v", compRes.Header.Values("Vary"))
	}

	// 3. Verified user identity without Cookie/Authorization bypasses both shared cache and compression.
	m1 := client.WithHeader("Accept-Encoding", "gzip").Get("/api/mtls-user").AssertOK()
	m2 := client.WithHeader("Accept-Encoding", "gzip").Get("/api/mtls-user").AssertOK()
	if m1.Header.Get("X-Cache-Status") != "" || m1.Body == m2.Body {
		t.Fatalf("authenticated identity must bypass shared guest cache")
	}
	if m1.Header.Get("Content-Encoding") != "" {
		t.Fatalf("authenticated identity without Cache-Control: public must skip compression")
	}
}

func TestCacheFreshnessRFC9111AndNonCanonicalHeadersAndSlowCircuit(t *testing.T) {
	now := time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)
	cache := pagespeed.NewResponseCache(32).WithClock(func() time.Time { return now })

	cfg := laravelpagespeed.DefaultConfig()
	cfg.APICacheEnabled = true
	cfg.APICacheTTL = 300
	mw := laravelpagespeed.APIResponseCache{Cache: cache, Config: &cfg}

	// 1. max-age=60 with Age: 59 -> only 1s remaining; immediate hit reports Age: 59; after 2s -> MISS.
	calls := 0
	runGet := func(path string, fn func() *web.Response) *web.Response {
		req := web.NewRequest(newHTTPRequest(http.MethodGet, path))
		return mw.Handle(req, func(_ *web.Request) *web.Response {
			calls++
			return fn()
		})
	}
	r1 := runGet("/api/age-test", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Cache-Control", "public, max-age=60")
		res.Header.Set("Age", "59")
		return res
	})
	if r1.Header.Get("X-Cache-Status") != "MISS" {
		t.Fatalf("expected MISS, got %q", r1.Header.Get("X-Cache-Status"))
	}
	r2 := runGet("/api/age-test", func() *web.Response { return web.JSON(map[string]int{"v": 999}) })
	if r2.Header.Get("X-Cache-Status") != "HIT" || r2.Header.Get("Age") != "59" {
		t.Fatalf("expected HIT with cumulative Age 59, got status=%q age=%q", r2.Header.Get("X-Cache-Status"), r2.Header.Get("Age"))
	}
	now = now.Add(2 * time.Second)
	r3 := runGet("/api/age-test", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Cache-Control", "public, max-age=60")
		return res
	})
	if r3.Header.Get("X-Cache-Status") != "MISS" || string(r3.Body) == string(r1.Body) {
		t.Fatalf("expected MISS after remaining freshness expired, got status=%q body=%q", r3.Header.Get("X-Cache-Status"), string(r3.Body))
	}

	// 1b. Upstream response delay (2s) added to Age: 59 against max-age=60 exceeds freshness -> NOT cached.
	rDelay := runGet("/api/age-delay", func() *web.Response {
		now = now.Add(2 * time.Second)
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Cache-Control", "public, max-age=60")
		res.Header.Set("Age", "59")
		return res
	})
	if rDelay.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("response with Age 59 + 2s delay against max-age=60 must not be cached")
	}

	// 1c. Date + Expires freshness, s-maxage precedence, and configured TTL cap.
	rDateExp := runGet("/api/date-expires", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Date", now.Add(-10*time.Second).Format(http.TimeFormat))
		res.Header.Set("Expires", now.Add(20*time.Second).Format(http.TimeFormat))
		return res
	})
	if rDateExp.Header.Get("X-Cache-Status") != "MISS" {
		t.Fatalf("expected Date+Expires response cached")
	}
	rDateExpHit := runGet("/api/date-expires", func() *web.Response { return web.JSON(map[string]int{"v": 999}) })
	if rDateExpHit.Header.Get("X-Cache-Status") != "HIT" || rDateExpHit.Header.Get("Age") != "10" {
		t.Fatalf("expected HIT with apparent Age 10, got status=%q age=%q", rDateExpHit.Header.Get("X-Cache-Status"), rDateExpHit.Header.Get("Age"))
	}

	rSMax := runGet("/api/s-maxage", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Cache-Control", "public, max-age=600, s-maxage=5")
		return res
	})
	if rSMax.Header.Get("X-Cache-Status") != "MISS" {
		t.Fatalf("expected s-maxage cached")
	}
	now = now.Add(6 * time.Second)
	rSMaxAfter := runGet("/api/s-maxage", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Cache-Control", "public, max-age=600, s-maxage=5")
		return res
	})
	if rSMaxAfter.Header.Get("X-Cache-Status") != "MISS" || string(rSMaxAfter.Body) == string(rSMax.Body) {
		t.Fatalf("s-maxage=5 must take precedence over max-age=600")
	}

	// Configured TTL cap (300s) caps larger max-age (3600s).
	rCap := runGet("/api/ttl-cap", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Cache-Control", "public, max-age=3600")
		return res
	})
	if rCap.Header.Get("X-Cache-Status") != "MISS" {
		t.Fatalf("expected ttl-cap cached")
	}
	now = now.Add(301 * time.Second)
	rCapAfter := runGet("/api/ttl-cap", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Cache-Control", "public, max-age=3600")
		return res
	})
	if rCapAfter.Header.Get("X-Cache-Status") != "MISS" || string(rCapAfter.Body) == string(rCap.Body) {
		t.Fatalf("cfg.TTL=300s must cap max-age=3600s")
	}

	// Very old Expires with large Age must NOT underflow into a positive TTL.
	rUnderflow := runGet("/api/expires-underflow", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Date", now.Format(http.TimeFormat))
		res.Header.Set("Expires", time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat))
		res.Header.Set("Age", "999999999")
		return res
	})
	if rUnderflow.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("ancient Expires + large Age must not underflow into cacheable TTL")
	}

	// Noncanonical request Vary header key must bypass cache rather than collide with canonical handler lookup.
	varyCfg := cfg.Clone()
	varyCfg.APICacheVaryHeaders = []string{"X-Tenant"}
	varyMW := laravelpagespeed.APIResponseCache{Cache: cache, Config: &varyCfg}
	reqLowerVary := web.NewRequest(newHTTPRequest(http.MethodGet, "/api/noncanon-vary"))
	reqLowerVary.Header["x-tenant"] = []string{"alpha"}
	rNonCanonReq := varyMW.Handle(reqLowerVary, func(_ *web.Request) *web.Response {
		return web.JSON(map[string]string{"tenant": "default"})
	})
	if rNonCanonReq.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("noncanonical request Vary key must bypass cache")
	}

	// 2. Already expired Age (Age: 60, max-age=60) and invalid/past Expires must not be cached.
	rExpAge := runGet("/api/expired-age", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Cache-Control", "public, max-age=60")
		res.Header.Set("Age", "60")
		return res
	})
	if rExpAge.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("already-expired Age response must not be cached")
	}
	rExpPast := runGet("/api/expired-date", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Expires", now.Add(-time.Minute).Format(http.TimeFormat))
		return res
	})
	if rExpPast.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("past Expires response must not be cached")
	}
	rExpZero := runGet("/api/expired-zero", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header.Set("Expires", "0")
		return res
	})
	if rExpZero.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("Expires: 0 must be treated as already expired")
	}

	// 3. Noncanonical lowercase and mixed-case duplicate response headers must never bypass guards.
	rLowerNoStore := runGet("/api/lower-nostore", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header["cache-control"] = []string{"no-store"}
		return res
	})
	if rLowerNoStore.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("lowercase cache-control: no-store must not be cached")
	}
	rMixedCC := runGet("/api/mixed-cc", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header["Cache-Control"] = []string{"public, max-age=60"}
		res.Header["cache-control"] = []string{"private"}
		return res
	})
	if rMixedCC.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("mixed-case duplicate cache-control: private must not be cached in shared cache")
	}
	rLowerCookie := runGet("/api/lower-cookie", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header["set-cookie"] = []string{"sid=secret"}
		return res
	})
	if rLowerCookie.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("lowercase set-cookie must not be cached")
	}
	rLowerVary := runGet("/api/lower-vary", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header["vary"] = []string{"X-Uncovered"}
		return res
	})
	if rLowerVary.Header.Get("X-Cache-Status") != "" {
		t.Fatalf("lowercase uncovered vary must not be cached")
	}
	rLowerConn := runGet("/api/lower-conn", func() *web.Response {
		res := web.JSON(map[string]int{"v": calls})
		res.Header["connection"] = []string{"x-hop-secret"}
		res.Header["X-Hop-Secret"] = []string{"internal"}
		return res
	})
	if rLowerConn.Header.Get("X-Cache-Status") != "MISS" {
		t.Fatalf("expected MISS for /api/lower-conn")
	}
	rLowerConnHit := runGet("/api/lower-conn", func() *web.Response { return web.JSON(map[string]int{"v": 999}) })
	if rLowerConnHit.Header.Get("X-Cache-Status") != "HIT" || rLowerConnHit.Header.Get("X-Hop-Secret") != "" {
		t.Fatalf("lowercase connection-nominated header leaked on HIT: %v", rLowerConnHit.Header)
	}

	// 4. Circuit breaker latency-only failure detection (200 OK slower than SlowThreshold opens circuit).
	cbCfg := pagespeed.DefaultCircuitBreakerConfig()
	cbCfg.Enabled = true
	cbCfg.FailureThreshold = 1
	cbCfg.SlowThreshold = 5 * time.Millisecond
	cbCfg.Timeout = 30 * time.Second
	cbMW := laravelpagespeed.APICircuitBreaker{Breaker: pagespeed.NewCircuitBreaker(cbCfg)}

	reqSlow := web.NewRequest(newHTTPRequest(http.MethodGet, "/api/slow-ok"))
	slowRes1 := cbMW.Handle(reqSlow, func(_ *web.Request) *web.Response {
		time.Sleep(15 * time.Millisecond)
		return web.JSON(map[string]bool{"ok": true})
	})
	if slowRes1.Status != http.StatusOK {
		t.Fatalf("expected 200 on first slow call, got %d", slowRes1.Status)
	}
	slowRes2 := cbMW.Handle(reqSlow, func(_ *web.Request) *web.Response {
		t.Fatal("open slow circuit must not invoke handler")
		return web.JSON(map[string]bool{"ok": true})
	})
	if slowRes2.Status != http.StatusServiceUnavailable || slowRes2.Header.Get("X-Circuit-Breaker-State") != "open" {
		t.Fatalf("expected slow latency failure to open circuit, got status=%d state=%q",
			slowRes2.Status, slowRes2.Header.Get("X-Circuit-Breaker-State"))
	}
}
