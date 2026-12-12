// Provenance: ported from src/Middleware/ApiHealthCheck.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"context"
	"fmt"
	"maps"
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

// HealthChecker executes registered [HealthProbe] functions, aggregates an
// overall 200/503 [HealthReport], and optionally caches results for 10 seconds.
type HealthChecker struct {
	mu          sync.Mutex
	cfg         HealthCheckConfig
	probes      []namedProbe
	cached      *HealthReport
	cachedUntil time.Time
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
	for i := range hc.probes {
		if hc.probes[i].name == name {
			hc.probes[i].probe = probe
			hc.cached = nil
			return hc
		}
	}
	hc.probes = append(hc.probes, namedProbe{name: name, probe: probe})
	hc.cached = nil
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

// Run executes all registered probes (or returns the cached report when caching
// is enabled and fresh).
func (hc *HealthChecker) Run(ctx context.Context) HealthReport {
	hc.mu.Lock()
	now := hc.now()
	if hc.cfg.CacheResults && hc.cached != nil && now.Before(hc.cachedUntil) {
		hit := hc.cached.Clone()
		hit.FromCache = true
		hc.mu.Unlock()
		return hit
	}
	probes := make([]namedProbe, len(hc.probes))
	copy(probes, hc.probes)
	cfg := hc.cfg
	nowFn := hc.now
	hc.mu.Unlock()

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
	elapsedMs := float64(nowFn().Sub(start).Microseconds()) / 1000.0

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

	if cfg.CacheResults {
		hc.mu.Lock()
		stored := report.Clone()
		hc.cached = &stored
		hc.cachedUntil = nowFn().Add(cfg.CacheTTL)
		hc.mu.Unlock()
	}

	return report
}
