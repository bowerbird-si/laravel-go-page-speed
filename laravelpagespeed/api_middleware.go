// Provenance: ported from src/Middleware/MinifyJson.php, ApiETag.php,
// ApiSecurityHeaders.php, ApiResponseCompression.php, ApiPerformanceHeaders.php,
// ApiResponseCache.php, ApiCircuitBreaker.php, and ApiHealthCheck.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package laravelpagespeed

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
	"go.laravel.com/auth"
	"go.laravel.com/web"
)

// MinifyJSON compacts valid JSON API responses (application/json and
// application/vnd.api+json) while leaving invalid JSON, streamed responses, and
// responses carrying validators, digests, downloads, or no-transform untouched.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\MinifyJson.
type MinifyJSON struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and minifies eligible JSON response bodies.
func (m MinifyJSON) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res == nil || res.Body == nil {
		return res
	}
	cfg := resolveConfig(r, m.Config)
	if !cfg.Enable || pagespeed.ShouldSkipPath(r.URL.Path, cfg.Skip) {
		return res
	}
	if len(res.Body) > cfg.MaxResponseBytes {
		return res
	}
	status := cmp.Or(res.Status, http.StatusOK)
	if !pagespeed.IsAPITransformEligible(status, res.Header) {
		return res
	}
	if !pagespeed.IsJSONContentType(res.Header.Get("Content-Type")) {
		return res
	}
	if !utf8.Valid(res.Body) {
		return res
	}
	minified, err := pagespeed.MinifyJSONWithLimits(string(res.Body), cfg.Limits())
	if err != nil {
		return res
	}
	res.Body = []byte(minified)
	if res.Header != nil && res.Header.Get("Content-Length") != "" {
		res.Header.Set("Content-Length", strconv.Itoa(len(res.Body)))
	}
	return res
}

// APIETag generates MD5/SHA1/SHA256 ETags for 2xx GET API responses, returns
// 304 Not Modified on matching If-None-Match headers, and sets a default
// Cache-Control header without overriding an explicit Cache-Control policy.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiETag.
type APIETag struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies ETag generation and conditional 304 checks.
func (m APIETag) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res == nil || res.Body == nil {
		return res
	}
	cfg := resolveConfig(r, m.Config)
	if !cfg.Enable || pagespeed.ShouldSkipPath(r.URL.Path, cfg.Skip) {
		return res
	}
	if r.Method != http.MethodGet {
		return res
	}
	status := cmp.Or(res.Status, http.StatusOK)
	if status < 200 || status >= 300 {
		return res
	}
	if len(res.Body) > cfg.MaxResponseBytes {
		return res
	}
	if !pagespeed.IsAPIContentType(res.Header.Get("Content-Type"), false) {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	if res.Header.Get("ETag") != "" {
		return res
	}

	etag := pagespeed.ComputeETag(res.Body, cfg.ETagAlgorithm())
	res.Header.Set("ETag", etag)
	if res.Header.Get("Cache-Control") == "" {
		res.Header.Set("Cache-Control", fmt.Sprintf("max-age=%d, must-revalidate, private", cfg.APIETagMaxAge))
	}

	if pagespeed.ETagMatchesHeaders(r.Header.Values("If-None-Match"), etag) {
		res.Status = http.StatusNotModified
		res.Body = nil
		res.Header.Del("Content-Length")
		res.Header.Del("Content-Type")
		res.Header.Del("Content-Encoding")
	}

	return res
}

// APISecurityHeaders adds protective API headers (including HTTPS-only HSTS)
// without overriding headers already set on the response.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiSecurityHeaders.
type APISecurityHeaders struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and attaches missing API security headers.
func (m APISecurityHeaders) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res == nil {
		return res
	}
	cfg := resolveConfig(r, m.Config)
	if !cfg.Enable || pagespeed.ShouldSkipPath(r.URL.Path, cfg.Skip) {
		return res
	}
	if !pagespeed.IsAPIContentType(res.Header.Get("Content-Type"), true) {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	for _, pair := range pagespeed.BuildAPISecurityHeaders(cfg.SecurityHeadersConfig(), r.IsSecure()) {
		if res.Header.Get(pair.Name) == "" {
			res.Header.Set(pair.Name, pair.Value)
		}
	}
	return res
}

// APIResponseCompression compresses eligible API responses with gzip when the
// client accepts gzip, the payload meets [Config.APIMinCompressionSize], and
// compression reduces byte size.
//
// To protect against BREACH-style compression side channels, responses carrying
// Set-Cookie headers or attached cookies, as well as responses to requests with
// Cookie, Authorization, or Proxy-Authorization headers, are skipped unless
// Cache-Control explicitly includes top-level public.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiResponseCompression.
type APIResponseCompression struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and compresses eligible API responses with gzip.
func (m APIResponseCompression) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res == nil || res.Body == nil {
		return res
	}
	cfg := resolveConfig(r, m.Config)
	if !cfg.Enable || pagespeed.ShouldSkipPath(r.URL.Path, cfg.Skip) {
		return res
	}
	if len(res.Body) > cfg.MaxResponseBytes {
		return res
	}
	status := cmp.Or(res.Status, http.StatusOK)
	if cfg.APISkipErrorCompression && status >= 400 {
		return res
	}
	if !pagespeed.IsAPITransformEligible(status, res.Header) {
		return res
	}
	if !pagespeed.IsAPIContentType(res.Header.Get("Content-Type"), true) {
		return res
	}
	if !pagespeed.AcceptsGzip(r.Header.Get("Accept-Encoding")) {
		return res
	}

	// BREACH guard: skip responses with cookies or credentialed requests without public caching.
	if hasResponseCookies(res) {
		return res
	}
	if hasRequestCredentials(r) && !pagespeed.CacheControlHasDirective(res.Header.Get("Cache-Control"), "public") {
		return res
	}

	result, ok := pagespeed.CompressGzip(res.Body, cfg.CompressionConfig())
	if !ok {
		return res
	}

	if res.Header == nil {
		res.Header = http.Header{}
	}
	res.Body = result.Body
	res.Header.Set("Content-Encoding", "gzip")
	res.Header.Set("Content-Length", strconv.Itoa(result.CompressedSize))
	appendVaryHeader(res.Header, "Accept-Encoding")

	if cfg.APIShowCompressionMetrics {
		res.Header.Set("X-Original-Size", strconv.Itoa(result.OriginalSize))
		res.Header.Set("X-Compressed-Size", strconv.Itoa(result.CompressedSize))
		res.Header.Set("X-Compression-Savings", fmt.Sprintf("%.2f%%", result.SavingsPercent))
	}

	return res
}

// APIPerformanceHeaders attaches X-Response-Time, X-Request-ID, optional
// X-Query-Count (when recorded via [RecordQueries] or [IncrementQueries]), and
// X-Performance-Warning headers to API responses.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiPerformanceHeaders.
type APIPerformanceHeaders struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle times next and adds performance diagnostic headers to API responses.
func (m APIPerformanceHeaders) Handle(r *web.Request, next web.Next) *web.Response {
	ctx, qc := ensureQueryCounter(r.Context())
	req := r.WithContext(ctx)

	start := time.Now()
	res := next(req)
	if res == nil {
		return nil
	}

	cfg := resolveConfig(req, m.Config)
	if !cfg.Enable || pagespeed.ShouldSkipPath(req.URL.Path, cfg.Skip) {
		return res
	}
	if !pagespeed.IsAPIContentType(res.Header.Get("Content-Type"), true) {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}

	elapsedMs := float64(time.Since(start).Microseconds()) / 1000.0
	res.Header.Set("X-Response-Time", fmt.Sprintf("%.2fms", elapsedMs))

	reqID := req.ID()
	if reqID == "" {
		reqID = generateFallbackRequestID()
	}
	if res.Header.Get("X-Request-ID") == "" {
		res.Header.Set("X-Request-ID", reqID)
	}

	warning := ""
	if cfg.APITrackQueries && qc.set.Load() {
		count := int(qc.count.Load())
		res.Header.Set("X-Query-Count", strconv.Itoa(count))
		if count > cfg.APIQueryThreshold {
			warning = "High query count detected"
		}
	}
	if warning == "" && elapsedMs > float64(cfg.APISlowRequestThresholdMs) {
		warning = "Slow request detected"
	}
	if warning != "" {
		res.Header.Set("X-Performance-Warning", warning)
	}

	return res
}

// APIResponseCache caches eligible 200 OK GET API responses in memory with
// RFC 9111 storage checks, origin/user/vary key isolation, and dynamic path tag
// invalidation on mutating methods.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiResponseCache.
type APIResponseCache struct {
	// Cache optionally supplies an explicit [*pagespeed.ResponseCache] instead of
	// the application's registered service cache.
	Cache *pagespeed.ResponseCache
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle serves cached GET responses, stores cacheable GET responses, and
// invalidates matching dynamic path tags on mutating requests.
func (m APIResponseCache) Handle(r *web.Request, next web.Next) *web.Response {
	cfg := resolveConfig(r, m.Config)
	if !cfg.Enable || !cfg.APICacheEnabled || pagespeed.ShouldSkipPath(r.URL.Path, cfg.Skip) {
		return next(r)
	}

	cache := m.resolveCache(r)
	if cache == nil {
		return next(r)
	}

	cacheCfg := cfg.CacheConfig()

	if r.Method != http.MethodGet {
		res := next(r)
		if res != nil && slices.Contains(cacheCfg.PurgeMethods, strings.ToUpper(r.Method)) {
			status := cmp.Or(res.Status, http.StatusOK)
			if status >= 200 && status < 400 {
				tags := pagespeed.GenerateDynamicTags(r.URL.Path, cacheCfg.DynamicTagging)
				cache.InvalidateTags(tags)
			}
		}
		return res
	}

	if requestBypassesCache(r) {
		return next(r)
	}

	hasCreds := hasRequestCredentials(r)
	var userID string
	var hasUser bool
	if cacheCfg.PerUser {
		userID, hasUser = resolveCacheUserID(r)
		// Never fall back to a shared guest bucket in per-user mode.
		if !hasUser {
			return next(r)
		}
		if hasCreds && !cacheCfg.CacheAuthenticated {
			return next(r)
		}
	} else if hasCreds {
		return next(r)
	}

	scheme := "http"
	if r.IsSecure() {
		scheme = "https"
	}
	cacheKey := pagespeed.BuildCacheKey(
		scheme,
		r.Host,
		r.Header.Get("Origin"),
		r.URL.RequestURI(),
		userID,
		hasUser,
		cacheCfg.VaryHeaders,
		r.Header,
	)

	if cached, ok := cache.Get(cacheKey); ok {
		if cacheCfg.TrackMetrics {
			cache.RecordHit()
		}
		res := &web.Response{
			Status: cached.Status,
			Header: cached.Header,
			Body:   cached.Body,
		}
		if res.Header == nil {
			res.Header = http.Header{}
		}
		res.Header.Set("X-Cache-Status", "HIT")
		res.Header.Set("Age", strconv.FormatInt(cache.AgeSeconds(cached), 10))
		return res
	}

	if cacheCfg.TrackMetrics {
		cache.RecordMiss()
	}

	res := next(r)
	if res == nil || res.Body == nil || len(res.Body) > cfg.MaxResponseBytes {
		return res
	}

	ttl, ok := cacheableResponseTTL(res, cacheCfg, hasUser)
	if !ok {
		return res
	}

	tags := pagespeed.GenerateDynamicTags(r.URL.Path, cacheCfg.DynamicTagging)
	cache.Put(cacheKey, pagespeed.CachedResponse{
		Body:   res.Body,
		Status: cmp.Or(res.Status, http.StatusOK),
		Header: res.Header,
	}, tags, ttl)

	if res.Header == nil {
		res.Header = http.Header{}
	}
	res.Header.Set("X-Cache-Status", "MISS")
	return res
}

func (m APIResponseCache) resolveCache(r *web.Request) *pagespeed.ResponseCache {
	if m.Cache != nil {
		return m.Cache
	}
	if svc := lookupService(r); svc != nil {
		return svc.Cache()
	}
	return nil
}

// APICircuitBreaker protects API endpoints with a bounded, generation-fenced
// closed/open/half-open circuit breaker state machine.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiCircuitBreaker.
type APICircuitBreaker struct {
	// Breaker optionally supplies an explicit [*pagespeed.CircuitBreaker] instead
	// of the application's registered service breaker.
	Breaker *pagespeed.CircuitBreaker
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle enforces circuit state, records outcome/latency failures, and ensures
// half-open probes are released on panic.
func (m APICircuitBreaker) Handle(r *web.Request, next web.Next) *web.Response {
	cfg := resolveConfig(r, m.Config)
	if !cfg.Enable || pagespeed.ShouldSkipPath(r.URL.Path, cfg.Skip) {
		return next(r)
	}
	breaker := m.resolveBreaker(r)
	if breaker == nil {
		return next(r)
	}
	cbCfg := breaker.Config()
	if !cbCfg.Enabled {
		return next(r)
	}

	cid := breaker.CircuitID(r.Method, r.URL.Path, r.Route().Name)
	now := time.Now()
	decision := breaker.Evaluate(cid, now)

	if decision.State == pagespeed.CircuitOpen {
		res := web.JSON(map[string]any{
			"error":       "Service Unavailable",
			"message":     "Circuit breaker is open for this endpoint.",
			"circuit":     cid,
			"retry_after": decision.RetryAfterSeconds,
		}).WithStatus(cbCfg.FallbackStatusCode)
		res.Header.Set("X-Circuit-Breaker-State", pagespeed.CircuitOpen.String())
		res.Header.Set("X-Circuit-Breaker-ID", cid)
		res.Header.Set("Retry-After", strconv.FormatInt(decision.RetryAfterSeconds, 10))
		return res
	}

	completed := false
	defer func() {
		if !completed {
			breaker.ReleaseUnfinishedProbe(cid, decision, time.Now())
		}
	}()

	start := time.Now()
	res := next(r)
	elapsed := time.Since(start)

	status := http.StatusInternalServerError
	if res != nil {
		status = cmp.Or(res.Status, http.StatusOK)
	}

	if breaker.IsFailure(status, elapsed) {
		breaker.RecordFailure(cid, decision, time.Now())
	} else {
		breaker.RecordSuccess(cid, decision, time.Now())
	}
	completed = true

	if res != nil {
		if res.Header == nil {
			res.Header = http.Header{}
		}
		res.Header.Set("X-Circuit-Breaker-State", decision.State.String())
		res.Header.Set("X-Circuit-Breaker-ID", cid)
	}
	return res
}

func (m APICircuitBreaker) resolveBreaker(r *web.Request) *pagespeed.CircuitBreaker {
	if m.Breaker != nil {
		return m.Breaker
	}
	if svc := lookupService(r); svc != nil {
		return svc.Breaker()
	}
	return nil
}

// APIHealthCheck intercepts requests to [Config.APIHealthEndpoint] and returns
// a cached JSON health report with HTTP status 200 (healthy) or 503 (unhealthy).
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiHealthCheck.
type APIHealthCheck struct {
	// Checker optionally supplies an explicit [*pagespeed.HealthChecker] instead
	// of the application's registered service health checker.
	Checker *pagespeed.HealthChecker
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle serves the JSON health check report when r.URL.Path matches the
// configured endpoint, and delegates all other requests to next.
func (m APIHealthCheck) Handle(r *web.Request, next web.Next) *web.Response {
	cfg := resolveConfig(r, m.Config)
	if !cfg.Enable {
		return next(r)
	}
	checker := m.resolveChecker(r)
	if checker == nil || !checker.MatchesEndpoint(r.URL.Path) {
		return next(r)
	}
	report := checker.Run(r)
	return web.JSON(report).WithStatus(report.StatusCode)
}

func (m APIHealthCheck) resolveChecker(r *web.Request) *pagespeed.HealthChecker {
	if m.Checker != nil {
		return m.Checker
	}
	if svc := lookupService(r); svc != nil {
		return svc.HealthChecker()
	}
	return nil
}

func hasResponseCookies(res *web.Response) bool {
	if len(res.Cookies()) > 0 {
		return true
	}
	return res.Header != nil && len(res.Header.Values("Set-Cookie")) > 0
}

func hasRequestCredentials(r *web.Request) bool {
	return len(r.Header.Values("Cookie")) > 0 ||
		len(r.Header.Values("Authorization")) > 0 ||
		len(r.Header.Values("Proxy-Authorization")) > 0
}

func requestBypassesCache(r *web.Request) bool {
	for _, cc := range r.Header.Values("Cache-Control") {
		if pagespeed.CacheControlHasDirective(cc, "no-cache") ||
			pagespeed.CacheControlHasDirective(cc, "no-store") ||
			pagespeed.CacheControlDirectiveIsZero(cc, "max-age") {
			return true
		}
	}
	for _, pragma := range r.Header.Values("Pragma") {
		if strings.Contains(strings.ToLower(pragma), "no-cache") {
			return true
		}
	}
	return false
}

func resolveCacheUserID(r *web.Request) (string, bool) {
	if uid, ok := cacheUserIDFromContext(r); ok {
		return uid, true
	}
	if uid := auth.ID(r); uid != "" {
		return uid, true
	}
	return "", false
}

func cacheableResponseTTL(res *web.Response, cfg pagespeed.APICacheConfig, hasUser bool) (time.Duration, bool) {
	status := cmp.Or(res.Status, http.StatusOK)
	if status != http.StatusOK {
		return 0, false
	}
	if hasResponseCookies(res) {
		return 0, false
	}

	ct := res.Header.Get("Content-Type")
	if !matchesCacheableContentType(ct, cfg.CacheableContentTypes) {
		return 0, false
	}

	// RFC 9111 Vary validation: reject "*" and any Vary field not covered by
	// Origin (always in key) or cfg.VaryHeaders.
	for _, varyVal := range res.Header.Values("Vary") {
		for field := range strings.SplitSeq(varyVal, ",") {
			field = strings.TrimSpace(field)
			if field == "" {
				continue
			}
			if field == "*" {
				return 0, false
			}
			if strings.EqualFold(field, "Origin") {
				continue
			}
			covered := false
			for _, configured := range cfg.VaryHeaders {
				if strings.EqualFold(strings.TrimSpace(configured), field) {
					covered = true
					break
				}
			}
			if !covered {
				return 0, false
			}
		}
	}

	ttl := cfg.TTL
	for _, cc := range res.Header.Values("Cache-Control") {
		if pagespeed.CacheControlHasDirective(cc, "no-store") ||
			pagespeed.CacheControlHasDirective(cc, "no-cache") ||
			pagespeed.CacheControlDirectiveIsZero(cc, "max-age") ||
			pagespeed.CacheControlDirectiveIsZero(cc, "s-maxage") {
			return 0, false
		}
		if pagespeed.CacheControlHasDirective(cc, "private") && !(cfg.PerUser && hasUser) {
			return 0, false
		}
		if !cfg.PerUser {
			if sMax, ok := pagespeed.CacheControlDirectiveUint64(cc, "s-maxage"); ok {
				d := time.Duration(sMax) * time.Second
				if ttl == 0 || d < ttl {
					ttl = d
				}
			}
		}
		if maxAge, ok := pagespeed.CacheControlDirectiveUint64(cc, "max-age"); ok {
			d := time.Duration(maxAge) * time.Second
			if ttl == 0 || d < ttl {
				ttl = d
			}
		}
	}

	if ttl <= 0 {
		return 0, false
	}
	return ttl, true
}

func matchesCacheableContentType(ct string, allowed []string) bool {
	if ct == "" {
		return false
	}
	essence := ct
	if idx := strings.IndexByte(essence, ';'); idx >= 0 {
		essence = essence[:idx]
	}
	essence = strings.TrimSpace(essence)
	for _, a := range allowed {
		if strings.EqualFold(strings.TrimSpace(a), essence) {
			return true
		}
	}
	return false
}

func appendVaryHeader(h http.Header, token string) {
	for _, existing := range h.Values("Vary") {
		for part := range strings.SplitSeq(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	if cur := h.Get("Vary"); cur != "" {
		h.Set("Vary", cur+", "+token)
	} else {
		h.Set("Vary", token)
	}
}

func generateFallbackRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
