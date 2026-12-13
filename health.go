// Provenance: ported from src/Middleware/ApiHealthCheck.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// CheckStatus represents the outcome of an individual health probe.
type CheckStatus string

const (
	// CheckOK indicates a healthy subsystem.
	CheckOK CheckStatus = "ok"
	// CheckWarning indicates a degraded but still operational subsystem.
	CheckWarning CheckStatus = "warning"
	// CheckError indicates an unhealthy subsystem that causes a 503 response.
	CheckError CheckStatus = "error"
)

// CheckResult is returned by a [HealthProbe].
type CheckResult struct {
	// Status is CheckOK, CheckWarning, or CheckError.
	Status CheckStatus `json:"status"`
	// Message describes the probe result.
	Message string `json:"message"`
	// ResponseTime optionally records formatted latency (for example "1.25ms").
	ResponseTime string `json:"response_time,omitempty"`
}

// HealthProbe runs a single health check and returns its [CheckResult].
type HealthProbe func(ctx context.Context) CheckResult

// ApplicationInfo holds optional application metadata included in health reports.
type ApplicationInfo struct {
	// Name is the application display name.
	Name string `json:"name"`
	// Environment is the deployment environment (for example "production").
	Environment string `json:"environment"`
	// Version is the application version string.
	Version string `json:"version"`
}

// HealthCheckConfig configures [HealthChecker].
//
// PHP equivalent: config('laravel-page-speed.api.health').
type HealthCheckConfig struct {
	// Endpoint is the path handled by the health check middleware (default "/health").
	Endpoint string
	// CacheResults caches probe output for CacheTTL (default true).
	CacheResults bool
	// CacheTTL is how long health reports are cached (default 10s).
	CacheTTL time.Duration
	// IncludeAppInfo controls whether Application metadata appears in JSON reports
	// (default true to match PHP config('laravel-page-speed.api.health.include_app_info')).
	IncludeAppInfo bool
	// Application holds optional application metadata when IncludeAppInfo is true.
	Application ApplicationInfo
}

// DefaultHealthCheckConfig returns the PHP v4.4.4 health check defaults.
func DefaultHealthCheckConfig() HealthCheckConfig {
	return HealthCheckConfig{
		Endpoint:       "/health",
		CacheResults:   true,
		CacheTTL:       10 * time.Second,
		IncludeAppInfo: true,
		Application: ApplicationInfo{
			Name:        "Laravel",
			Environment: "production",
			Version:     "1.0.0",
		},
	}
}

// HealthReport is the JSON payload returned by [HealthChecker.Run].
type HealthReport struct {
	// Status is "healthy" when every probe passes or "unhealthy" if any returns CheckError.
	Status string `json:"status"`
	// Timestamp is the RFC 3339 UTC timestamp when the report was generated.
	Timestamp string `json:"timestamp"`
	// Checks maps each registered probe name to its [CheckResult].
	Checks map[string]CheckResult `json:"checks"`
	// ResponseTime is the formatted total check duration (for example "1.20ms").
	ResponseTime string `json:"response_time"`
	// FromCache reports whether this response was served from the 10-second cache.
	FromCache bool `json:"from_cache"`
	// Application holds application metadata when IncludeAppInfo is enabled.
	Application *ApplicationInfo `json:"application,omitempty"`
	// StatusCode is 200 when healthy or 503 when unhealthy.
	StatusCode int `json:"status_code"`
}

// Clone returns a copy of r safe to mutate.
func (r HealthReport) Clone() HealthReport {
	out := r
	out.Checks = maps.Clone(r.Checks)
	if r.Application != nil {
		appCopy := *r.Application
		out.Application = &appCopy
	}
	return out
}

type namedProbe struct {
	name  string
	probe HealthProbe
}

type healthFlight struct {
	done       chan struct{}
	cancel     context.CancelFunc
	waiters    int  // guarded by HealthChecker.mu
	abandoned  bool // guarded by HealthChecker.mu; true once all waiters cancel before completion
	report     HealthReport
	panicValue any
}

// HealthChecker executes registered [HealthProbe] functions, aggregates an
// overall 200/503 [HealthReport], and optionally caches results for 10 seconds.
type HealthChecker struct {
	mu          sync.Mutex
	cfg         HealthCheckConfig
	probes      []namedProbe
	cached      *HealthReport
	cachedUntil time.Time
	flight      *healthFlight
	now         func() time.Time
}

// NewHealthChecker constructs a [HealthChecker] with cfg.
func NewHealthChecker(cfg HealthCheckConfig) *HealthChecker {
	if cfg.Endpoint == "" {
		cfg.Endpoint = "/health"
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = 10 * time.Second
	}
	return &HealthChecker{
		cfg: cfg,
		now: time.Now,
	}
}

// WithProbe registers or replaces a named [HealthProbe] and returns hc.
func (hc *HealthChecker) WithProbe(name string, probe HealthProbe) *HealthChecker {
	if name == "" || probe == nil {
		return hc
	}
	hc.mu.Lock()
	defer hc.mu.Unlock()
	hc.cached = nil
	if hc.flight != nil && !hc.flight.abandoned {
		hc.flight = nil // Existing callers may finish, but their report cannot refill the cache.
	}
	for i := range hc.probes {
		if hc.probes[i].name == name {
			hc.probes[i].probe = probe
			return hc
		}
	}
	hc.probes = append(hc.probes, namedProbe{name: name, probe: probe})
	return hc
}

// WithClock overrides the clock used for cache expiry and timestamps.
func (hc *HealthChecker) WithClock(now func() time.Time) *HealthChecker {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if now == nil {
		hc.now = time.Now
	} else {
		hc.now = now
	}
	return hc
}

// MatchesEndpoint reports whether requestPath matches the configured health
// check endpoint (ignoring leading and trailing slashes).
func (hc *HealthChecker) MatchesEndpoint(requestPath string) bool {
	hc.mu.Lock()
	ep := hc.cfg.Endpoint
	hc.mu.Unlock()
	return strings.Trim(requestPath, "/") == strings.Trim(ep, "/")
}

// Run executes all registered probes or returns a fresh cached report. When
// caching is enabled, concurrent misses share one probe pass. Its context uses
// the first caller's values and is canceled when all waiting callers cancel; an
// abandoned pass stays accounted for until its goroutine exits so unresponsive
// probes cannot accumulate. A caller that stops waiting receives an unhealthy
// report that is never cached.
func (hc *HealthChecker) Run(ctx context.Context) HealthReport {
	for {
		hc.mu.Lock()
		nowFn := hc.now
		now := nowFn()
		cfg := hc.cfg
		if !cfg.CacheResults {
			probes := slices.Clone(hc.probes)
			hc.mu.Unlock()
			return runHealthProbes(ctx, probes, cfg, now, nowFn)
		}
		if hc.cached != nil && now.Before(hc.cachedUntil) {
			hit := hc.cached.Clone()
			hit.FromCache = true
			hc.mu.Unlock()
			return hit
		}
		if ctx.Err() != nil {
			hc.mu.Unlock()
			return makeHealthReport(cfg, now, make(map[string]CheckResult), 0, false)
		}

		flight := hc.flight
		if flight != nil && flight.abandoned {
			hc.mu.Unlock()
			select {
			case <-flight.done:
				continue
			case <-ctx.Done():
				return makeHealthReport(cfg, now, make(map[string]CheckResult), 0, false)
			}
		}
		if flight == nil {
			probeCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
			flight = &healthFlight{done: make(chan struct{}), cancel: cancel}
			hc.flight = flight
			go hc.runFlight(flight, probeCtx, slices.Clone(hc.probes), cfg, now, nowFn)
		}
		flight.waiters++
		hc.mu.Unlock()

		select {
		case <-flight.done:
			if flight.panicValue != nil {
				panic(flight.panicValue)
			}
			return flight.report.Clone()
		case <-ctx.Done():
			hc.mu.Lock()
			flight.waiters--
			if flight.waiters == 0 {
				flight.abandoned = true
				flight.cancel()
			}
			hc.mu.Unlock()
			return makeHealthReport(cfg, now, make(map[string]CheckResult), 0, false)
		}
	}
}

func (hc *HealthChecker) runFlight(flight *healthFlight, ctx context.Context, probes []namedProbe, cfg HealthCheckConfig, now time.Time, nowFn func() time.Time) {
	defer flight.cancel()
	var expires time.Time
	defer func() {
		// Deliver probe panics to the waiting callers so their usual recovery
		// still applies when probes run in a separate goroutine.
		flight.panicValue = recover()
		hc.mu.Lock()
		defer hc.mu.Unlock()
		if hc.flight == flight {
			hc.flight = nil
			if !flight.abandoned && flight.report.StatusCode != 0 {
				hc.cached = &flight.report
				hc.cachedUntil = expires
			}
		}
		if flight.report.StatusCode == 0 {
			flight.report = makeHealthReport(cfg, now, make(map[string]CheckResult), 0, false)
		}
		close(flight.done)
	}()
	report := runHealthProbes(ctx, probes, cfg, now, nowFn)
	expires = nowFn().Add(cfg.CacheTTL)
	flight.report = report
}

func runHealthProbes(ctx context.Context, probes []namedProbe, cfg HealthCheckConfig, now time.Time, nowFn func() time.Time) HealthReport {
	start := nowFn()
	checks := make(map[string]CheckResult, len(probes))
	healthy := true
	for _, p := range probes {
		res := p.probe(ctx)
		if res.Status == CheckError {
			healthy = false
		}
		checks[p.name] = res
	}
	return makeHealthReport(cfg, now, checks, nowFn().Sub(start), healthy)
}

func makeHealthReport(cfg HealthCheckConfig, now time.Time, checks map[string]CheckResult, elapsed time.Duration, healthy bool) HealthReport {
	elapsedMs := float64(elapsed.Microseconds()) / 1000.0
	status := "healthy"
	statusCode := 200
	if !healthy {
		status = "unhealthy"
		statusCode = 503
	}

	report := HealthReport{
		Status:       status,
		Timestamp:    now.UTC().Format(time.RFC3339),
		Checks:       checks,
		ResponseTime: fmt.Sprintf("%.2fms", elapsedMs),
		FromCache:    false,
		StatusCode:   statusCode,
	}
	if cfg.IncludeAppInfo {
		appInfo := cfg.Application
		report.Application = &appInfo
	}

	return report
}
