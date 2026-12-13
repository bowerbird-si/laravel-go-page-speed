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
	"math"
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
	if !hasMatchingContentType(res.Header, pagespeed.IsJSONContentType) {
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
	if res.Header != nil && hasHeaderFold(res.Header, "Content-Length") {
		deleteHeaderFold(res.Header, "Content-Length")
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
	if !hasMatchingContentType(res.Header, func(ct string) bool {
		return pagespeed.IsAPIContentType(ct, false)
	}) {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	if hasNonEmptyHeaderFold(res.Header, "ETag") {
		return res
	}

	etag := pagespeed.ComputeETag(res.Body, cfg.ETagAlgorithm())
	res.Header.Set("ETag", etag)
	if !hasNonEmptyHeaderFold(res.Header, "Cache-Control") {
		res.Header.Set("Cache-Control", fmt.Sprintf("max-age=%d, must-revalidate, private", cfg.APIETagMaxAge))
	}

	if pagespeed.ETagMatchesHeaders(headerValuesFold(r.Header, "If-None-Match"), etag) {
		res.Status = http.StatusNotModified
		res.Body = nil
		deleteHeaderFold(res.Header, "Content-Length")
		deleteHeaderFold(res.Header, "Content-Type")
		deleteHeaderFold(res.Header, "Content-Encoding")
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
	if !hasMatchingContentType(res.Header, func(ct string) bool {
		return pagespeed.IsAPIContentType(ct, true)
	}) {
		return res
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	for _, pair := range pagespeed.BuildAPISecurityHeaders(cfg.SecurityHeadersConfig(), r.IsSecure()) {
		if !hasNonEmptyHeaderFold(res.Header, pair.Name) {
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
// Set-Cookie headers or attached cookies, as well as responses to credentialed
// or authenticated requests (Cookie, Authorization, Proxy-Authorization,
// WithCacheUserID, or auth.ID), are skipped unless Cache-Control explicitly
// includes top-level public.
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
	if !hasMatchingContentType(res.Header, func(ct string) bool {
		return pagespeed.IsAPIContentType(ct, true)
	}) {
		return res
	}

	// BREACH guard: skip responses with cookies or credentialed/authenticated requests without public caching.
	if hasResponseCookies(res) {
		return res
	}
	_, hasUser := resolveCacheUserID(r)
	if (hasRequestCredentials(r) || hasUser) && !headerCacheControlHasDirective(res.Header, "public") {
		return res
	}

	compCfg := cfg.CompressionConfig()
	if len(res.Body) < compCfg.MinSize {
		return res
	}

	if res.Header == nil {
		res.Header = http.Header{}
	}

	// Negotiate over all Accept-Encoding header fields combined (RFC 9110 §12.5.3).
	acceptEncoding := strings.Join(headerValuesFold(r.Header, "Accept-Encoding"), ", ")
	if !pagespeed.AcceptsGzip(acceptEncoding) {
		// Emit Vary: Accept-Encoding on negotiated identity variants too (RFC 9111 §4.1).
		appendVaryHeader(res.Header, "Accept-Encoding")
		return res
	}

	result, ok := pagespeed.CompressGzip(res.Body, compCfg)
	if !ok {
		appendVaryHeader(res.Header, "Accept-Encoding")
		return res
	}

	res.Body = result.Body
	deleteHeaderFold(res.Header, "Content-Encoding")
	res.Header.Set("Content-Encoding", "gzip")
	deleteHeaderFold(res.Header, "Content-Length")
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
	if !hasMatchingContentType(res.Header, func(ct string) bool {
		return pagespeed.IsAPIContentType(ct, true)
	}) {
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
	if !hasNonEmptyHeaderFold(res.Header, "X-Request-ID") {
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
// RFC 9111 storage and freshness checks, origin/user/vary key isolation, and
// dynamic path tag invalidation on mutating methods.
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
	// Bypass caching if any Vary-relevant request header is stored under a
	// noncanonical map key (since downstream handlers using Header.Get only see
	// canonical keys, which could otherwise split handler vs cache key views).
	if hasNonCanonicalVaryKey(r.Header, cacheCfg.VaryHeaders) {
		return next(r)
	}

	hasCreds := hasRequestCredentials(r)
	userID, hasUser := resolveCacheUserID(r)

	if cacheCfg.PerUser {
		// Never fall back to a shared guest bucket in per-user mode.
		if !hasUser {
			return next(r)
		}
		if (hasCreds || hasUser) && !cacheCfg.CacheAuthenticated {
			return next(r)
		}
	} else if hasCreds || hasUser {
		// Never serve or store known authenticated identities in the shared guest bucket.
		return next(r)
	}

	scheme := "http"
	if r.IsSecure() {
		scheme = "https"
	}
	origin := strings.Join(headerValuesFold(r.Header, "Origin"), ", ")
	cacheKey := pagespeed.BuildCacheKey(
		scheme,
		r.Host,
		origin,
		r.URL.RequestURI(),
		userID,
		cacheCfg.PerUser && hasUser,
		cacheCfg.VaryHeaders,
		r.Header,
	)

	generation := cache.Generation()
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

	requestTime := cache.Now()
	res := next(r)
	responseTime := cache.Now()
	if res == nil || res.Body == nil || len(res.Body) > cfg.MaxResponseBytes {
		return res
	}

	remainingTTL, initialAge, ok := cacheableResponseFreshness(res, cacheCfg, cacheCfg.PerUser && hasUser, requestTime, responseTime)
	if !ok {
		return res
	}

	tags := pagespeed.GenerateDynamicTags(r.URL.Path, cacheCfg.DynamicTagging)
	cache.PutIfGeneration(generation, cacheKey, pagespeed.CachedResponse{
		Body:       res.Body,
		Status:     cmp.Or(res.Status, http.StatusOK),
		Header:     res.Header,
		InitialAge: initialAge,
	}, tags, remainingTTL)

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

// headerValuesFold returns all values for header keys matching name ASCII
// case-insensitively, so noncanonical map keys (such as lowercase "cache-control")
// are never missed.
func headerValuesFold(h http.Header, name string) []string {
	if len(h) == 0 {
		return nil
	}
	var keys []string
	for k := range h {
		if strings.EqualFold(k, name) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	slices.Sort(keys)
	var vals []string
	for _, k := range keys {
		vals = append(vals, h[k]...)
	}
	return vals
}

func hasHeaderFold(h http.Header, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func hasNonEmptyHeaderFold(h http.Header, name string) bool {
	for _, v := range headerValuesFold(h, name) {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func deleteHeaderFold(h http.Header, name string) {
	for k := range h {
		if strings.EqualFold(k, name) {
			delete(h, k)
		}
	}
}

func hasMatchingContentType(h http.Header, match func(string) bool) bool {
	vals := headerValuesFold(h, "Content-Type")
	if len(vals) == 0 {
		return false
	}
	for _, v := range vals {
		if !match(v) {
			return false
		}
	}
	return true
}

func headerCacheControlHasDirective(h http.Header, directive string) bool {
	for _, cc := range headerValuesFold(h, "Cache-Control") {
		if pagespeed.CacheControlHasDirective(cc, directive) {
			return true
		}
	}
	return false
}

func hasResponseCookies(res *web.Response) bool {
	if len(res.Cookies()) > 0 {
		return true
	}
	return len(headerValuesFold(res.Header, "Set-Cookie")) > 0
}

func hasRequestCredentials(r *web.Request) bool {
	return len(headerValuesFold(r.Header, "Cookie")) > 0 ||
		len(headerValuesFold(r.Header, "Authorization")) > 0 ||
		len(headerValuesFold(r.Header, "Proxy-Authorization")) > 0
}

func requestBypassesCache(r *web.Request) bool {
	for _, cc := range headerValuesFold(r.Header, "Cache-Control") {
		if pagespeed.CacheControlHasDirective(cc, "no-cache") ||
			pagespeed.CacheControlHasDirective(cc, "no-store") ||
			pagespeed.CacheControlDirectiveIsZero(cc, "max-age") {
			return true
		}
	}
	for _, pragma := range headerValuesFold(r.Header, "Pragma") {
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

func hasNonCanonicalVaryKey(h http.Header, varyHeaders []string) bool {
	if len(h) == 0 {
		return false
	}
	for k := range h {
		if k == http.CanonicalHeaderKey(k) {
			continue
		}
		if strings.EqualFold(k, "Origin") {
			return true
		}
		for _, v := range varyHeaders {
			if strings.EqualFold(k, strings.TrimSpace(v)) {
				return true
			}
		}
	}
	return false
}

// cacheableResponseFreshness enforces RFC 9111 storage rules and computes
// (remainingFreshness, initialAge, cacheable) accounting for upstream Age,
// response delay, Date, Expires, s-maxage, max-age, and cfg.TTL.
func cacheableResponseFreshness(res *web.Response, cfg pagespeed.APICacheConfig, perUserWithID bool, requestTime, responseTime time.Time) (time.Duration, time.Duration, bool) {
	status := cmp.Or(res.Status, http.StatusOK)
	if status != http.StatusOK {
		return 0, 0, false
	}
	if hasResponseCookies(res) {
		return 0, 0, false
	}

	if !hasMatchingContentType(res.Header, func(ct string) bool {
		return matchesCacheableContentType(ct, cfg.CacheableContentTypes)
	}) {
		return 0, 0, false
	}

	// RFC 9111 Vary validation across all case-insensitive Vary map keys.
	for _, varyVal := range headerValuesFold(res.Header, "Vary") {
		for field := range strings.SplitSeq(varyVal, ",") {
			field = strings.TrimSpace(field)
			if field == "" {
				continue
			}
			if field == "*" {
				return 0, 0, false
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
				return 0, 0, false
			}
		}
	}

	const maxDurationSecs = uint64(math.MaxInt64 / int64(time.Second))

	// Parse upstream Age (RFC 9111 §5.1). Multiple, malformed, or overflowing Age fields fail closed.
	var ageHeader time.Duration
	if ageVals := headerValuesFold(res.Header, "Age"); len(ageVals) > 0 {
		if len(ageVals) > 1 {
			return 0, 0, false
		}
		secs, err := strconv.ParseUint(strings.TrimSpace(ageVals[0]), 10, 64)
		if err != nil || secs > maxDurationSecs {
			return 0, 0, false
		}
		ageHeader = time.Duration(secs) * time.Second
	}

	// Parse Date header (RFC 9111 §4.2.3) for apparent age and Expires subtraction.
	var dateVal time.Time
	hasDate := false
	if dateVals := headerValuesFold(res.Header, "Date"); len(dateVals) > 0 {
		if len(dateVals) > 1 {
			return 0, 0, false
		}
		parsed, err := http.ParseTime(strings.TrimSpace(dateVals[0]))
		if err != nil {
			return 0, 0, false
		}
		dateVal = parsed
		hasDate = true
	}

	var apparentAge time.Duration
	if hasDate && responseTime.After(dateVal) {
		apparentAge = responseTime.Sub(dateVal)
	}
	var responseDelay time.Duration
	if responseTime.After(requestTime) {
		responseDelay = responseTime.Sub(requestTime)
	}
	if ageHeader > time.Duration(math.MaxInt64)-responseDelay {
		return 0, 0, false
	}
	correctedAgeValue := ageHeader + responseDelay
	initialAge := max(apparentAge, correctedAgeValue)

	var (
		hasSMaxAge bool
		sMaxAge    time.Duration
		hasMaxAge  bool
		maxAge     time.Duration
	)
	for _, cc := range headerValuesFold(res.Header, "Cache-Control") {
		if pagespeed.CacheControlHasDirective(cc, "no-store") ||
			pagespeed.CacheControlHasDirective(cc, "no-cache") ||
			pagespeed.CacheControlDirectiveIsZero(cc, "max-age") ||
			pagespeed.CacheControlDirectiveIsZero(cc, "s-maxage") {
			return 0, 0, false
		}
		if pagespeed.CacheControlHasDirective(cc, "private") && !perUserWithID {
			return 0, 0, false
		}
		if !cfg.PerUser {
			if n, ok := pagespeed.CacheControlDirectiveUint64(cc, "s-maxage"); ok {
				d := time.Duration(min(n, maxDurationSecs)) * time.Second
				if !hasSMaxAge || d < sMaxAge {
					hasSMaxAge = true
					sMaxAge = d
				}
			}
		}
		if n, ok := pagespeed.CacheControlDirectiveUint64(cc, "max-age"); ok {
			d := time.Duration(min(n, maxDurationSecs)) * time.Second
			if !hasMaxAge || d < maxAge {
				hasMaxAge = true
				maxAge = d
			}
		}
	}

	// RFC 9111 §4.2.1 freshness lifetime precedence: s-maxage > max-age > Expires > heuristic/config TTL.
	var freshness time.Duration
	switch {
	case hasSMaxAge:
		freshness = sMaxAge
	case hasMaxAge:
		freshness = maxAge
	case hasHeaderFold(res.Header, "Expires"):
		expVals := headerValuesFold(res.Header, "Expires")
		if len(expVals) != 1 {
			return 0, 0, false
		}
		expTime, err := http.ParseTime(strings.TrimSpace(expVals[0]))
		if err != nil {
			// RFC 9111 §5.3: invalid Expires (e.g. "0" or "-1") means already expired.
			return 0, 0, false
		}
		ref := responseTime
		if hasDate {
			ref = dateVal
		}
		// Guard before subtraction so very old Expires timestamps cannot underflow.
		if !expTime.After(ref) {
			return 0, 0, false
		}
		freshness = expTime.Sub(ref)
	default:
		freshness = cfg.TTL
	}

	if cfg.TTL > 0 && freshness > cfg.TTL {
		freshness = cfg.TTL
	}

	if freshness <= 0 || freshness <= initialAge {
		return 0, 0, false
	}
	remaining := freshness - initialAge
	return remaining, initialAge, true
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

// appendVaryHeader ensures token appears in the response's Vary header without
// clobbering existing Vary header fields (preserving separate Vary lines and
// noncanonical keys).
func appendVaryHeader(h http.Header, token string) {
	for _, existing := range headerValuesFold(h, "Vary") {
		for part := range strings.SplitSeq(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}

func generateFallbackRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
