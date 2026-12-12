// Provenance: ported from config/laravel-page-speed.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package laravelpagespeed

import (
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"time"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
	"go.laravel.com/config"
)

// DefaultMaxResponseBytes is the default maximum buffered response size in
// bytes processed by middleware (2 MiB).
const DefaultMaxResponseBytes = pagespeed.DefaultMaxInputBytes

// Config holds the resolved Laravel Page Speed configuration mirroring PHP's
// config/laravel-page-speed.php plus [Config.MaxResponseBytes].
type Config struct {
	// Enable is the master switch (LARAVEL_PAGE_SPEED_ENABLE, default true).
	Enable bool
	// Skip lists wildcard path patterns excluded from optimization
	// (LARAVEL_PAGE_SPEED_SKIP, default 35 PHP patterns).
	Skip []string
	// MaxResponseBytes caps the buffered response body size processed by
	// middleware (LARAVEL_PAGE_SPEED_MAX_RESPONSE_BYTES, default 2 MiB).
	MaxResponseBytes int
	// Logger optionally overrides [slog.Default] for debug performance metric
	// logs emitted when app.debug is enabled.
	Logger *slog.Logger

	// APIMinCompressionSize sets the minimum payload size in bytes to gzip
	// (API_MIN_COMPRESSION_SIZE, default 1024).
	APIMinCompressionSize int
	// APIShowCompressionMetrics adds X-Original-Size, X-Compressed-Size, and
	// X-Compression-Savings headers when true (API_SHOW_COMPRESSION_METRICS).
	APIShowCompressionMetrics bool
	// APISkipErrorCompression skips compressing 4xx/5xx API responses
	// (API_SKIP_ERROR_COMPRESSION).
	APISkipErrorCompression bool

	// APITrackQueries emits X-Query-Count when query counts are recorded on the
	// request via [RecordQueries] or [IncrementQueries] (API_TRACK_QUERIES).
	APITrackQueries bool
	// APIQueryThreshold sets the query warning threshold (API_QUERY_THRESHOLD, default 20).
	APIQueryThreshold int
	// APISlowRequestThresholdMs sets the slow-request warning threshold in
	// milliseconds (API_SLOW_REQUEST_THRESHOLD, default 1000).
	APISlowRequestThresholdMs int

	// APIETagAlgorithm selects "md5", "sha1", or "sha256" (API_ETAG_ALGORITHM, default "md5").
	APIETagAlgorithm string
	// APIETagMaxAge sets Cache-Control max-age in seconds when the response has
	// no explicit Cache-Control header (API_ETAG_MAX_AGE, default 300).
	APIETagMaxAge int

	// APIReferrerPolicy sets Referrer-Policy (API_REFERRER_POLICY).
	APIReferrerPolicy string
	// APIHSTSMaxAge sets HSTS max-age in seconds on HTTPS (API_HSTS_MAX_AGE, default 31536000).
	APIHSTSMaxAge uint64
	// APIHSTSIncludeSubDomains appends "; includeSubDomains" to HSTS (API_HSTS_INCLUDE_SUBDOMAINS).
	APIHSTSIncludeSubDomains bool
	// APIContentSecurityPolicy sets Content-Security-Policy on API responses (API_CSP).
	APIContentSecurityPolicy string
	// APIPermissionsPolicy sets Permissions-Policy on API responses (API_PERMISSIONS_POLICY).
	APIPermissionsPolicy string

	// APICacheEnabled enables APIResponseCache (API_CACHE_ENABLED, default false).
	APICacheEnabled bool
	// APICacheTTL sets cache entry TTL in seconds (API_CACHE_TTL, default 300).
	APICacheTTL int
	// APICachePerUser partitions cache keys per authenticated user (API_CACHE_PER_USER).
	APICachePerUser bool
	// APICacheAuthenticated permits caching credentialed requests when paired
	// with APICachePerUser and an explicit user ID (API_CACHE_AUTHENTICATED).
	APICacheAuthenticated bool
	// APICacheTrackMetrics records hit/miss metrics (API_CACHE_TRACK_METRICS, default true).
	APICacheTrackMetrics bool
	// APICacheVaryHeaders lists request headers incorporated into cache keys (API_CACHE_VARY_HEADERS).
	APICacheVaryHeaders []string
	// APICacheableContentTypes lists allowed response media types for caching.
	APICacheableContentTypes []string
	// APICachePurgeMethods lists HTTP verbs that invalidate dynamic path tags.
	APICachePurgeMethods []string
	// APICacheDynamicTags enables dynamic path tagging (API_CACHE_DYNAMIC_TAGS, default true).
	APICacheDynamicTags bool
	// APICacheIgnoreSegments lists segments ignored by dynamic path tagging (default ["api"]).
	APICacheIgnoreSegments []string
	// APICacheNormalizeIDs replaces dynamic IDs with "{id}" in tags (default true).
	APICacheNormalizeIDs bool
	// APICacheMaxDepth caps retained path segments for tag generation (default 5).
	APICacheMaxDepth int
	// APICacheMaxEntries caps in-memory cached response entries (default 1000).
	APICacheMaxEntries int

	// APIHealthEndpoint sets the path intercepted by APIHealthCheck (API_HEALTH_ENDPOINT, default "/health").
	APIHealthEndpoint string
	// APIHealthCacheResults caches health reports for 10s (API_HEALTH_CACHE_RESULTS, default true).
	APIHealthCacheResults bool
	// APIHealthIncludeAppInfo includes application metadata in health reports (API_HEALTH_INCLUDE_APP_INFO, default true).
	APIHealthIncludeAppInfo bool
	// HealthProbes maps probe names to [pagespeed.HealthProbe] callbacks registered on the service health checker.
	HealthProbes map[string]pagespeed.HealthProbe

	// APICircuitBreakerEnabled enables APICircuitBreaker (API_CIRCUIT_BREAKER_ENABLED, default false).
	APICircuitBreakerEnabled bool
	// APICircuitBreakerThreshold sets consecutive failures to open a circuit (API_CIRCUIT_BREAKER_THRESHOLD, default 5).
	APICircuitBreakerThreshold uint32
	// APICircuitBreakerTimeout sets open-state duration in seconds (API_CIRCUIT_BREAKER_TIMEOUT, default 60).
	APICircuitBreakerTimeout int
	// APICircuitBreakerScope selects "endpoint", "route", or "path" (API_CIRCUIT_BREAKER_SCOPE, default "endpoint").
	APICircuitBreakerScope string
	// APICircuitBreakerSlowMs marks requests slower than this millisecond threshold as failures (API_CIRCUIT_BREAKER_SLOW_MS, default 5000).
	APICircuitBreakerSlowMs int
	// APICircuitBreakerErrorCodes lists status codes counted as failures (default 500, 502, 503, 504).
	APICircuitBreakerErrorCodes []int
	// APICircuitBreakerFallbackCode sets the open-circuit HTTP status (API_CIRCUIT_BREAKER_FALLBACK_CODE, default 503).
	APICircuitBreakerFallbackCode int
	// APICircuitBreakerMaxCircuits bounds tracked circuit entries (default 1024).
	APICircuitBreakerMaxCircuits int
}

// DefaultConfig returns a [Config] populated with PHP v4.4.4 defaults and a
// 2 MiB [Config.MaxResponseBytes] limit.
func DefaultConfig() Config {
	sec := pagespeed.DefaultAPISecurityHeadersConfig()
	cache := pagespeed.DefaultAPICacheConfig()
	cb := pagespeed.DefaultCircuitBreakerConfig()
	health := pagespeed.DefaultHealthCheckConfig()

	return Config{
		Enable:                        true,
		Skip:                          pagespeed.DefaultSkipPatterns(),
		MaxResponseBytes:              DefaultMaxResponseBytes,
		APIMinCompressionSize:         1024,
		APIShowCompressionMetrics:     false,
		APISkipErrorCompression:       false,
		APITrackQueries:               false,
		APIQueryThreshold:             20,
		APISlowRequestThresholdMs:     1000,
		APIETagAlgorithm:              "md5",
		APIETagMaxAge:                 300,
		APIReferrerPolicy:             sec.ReferrerPolicy,
		APIHSTSMaxAge:                 sec.HSTSMaxAge,
		APIHSTSIncludeSubDomains:      sec.HSTSIncludeSubDomains,
		APIContentSecurityPolicy:      sec.ContentSecurityPolicy,
		APIPermissionsPolicy:          sec.PermissionsPolicy,
		APICacheEnabled:               cache.Enabled,
		APICacheTTL:                   int(cache.TTL / time.Second),
		APICachePerUser:               cache.PerUser,
		APICacheAuthenticated:         cache.CacheAuthenticated,
		APICacheTrackMetrics:          cache.TrackMetrics,
		APICacheVaryHeaders:           slices.Clone(cache.VaryHeaders),
		APICacheableContentTypes:      slices.Clone(cache.CacheableContentTypes),
		APICachePurgeMethods:          slices.Clone(cache.PurgeMethods),
		APICacheDynamicTags:           cache.DynamicTagging.Enabled,
		APICacheIgnoreSegments:        slices.Clone(cache.DynamicTagging.IgnoreSegments),
		APICacheNormalizeIDs:          cache.DynamicTagging.NormalizeIDs,
		APICacheMaxDepth:              cache.DynamicTagging.MaxDepth,
		APICacheMaxEntries:            cache.MaxEntries,
		APIHealthEndpoint:             health.Endpoint,
		APIHealthCacheResults:         health.CacheResults,
		APIHealthIncludeAppInfo:       health.IncludeAppInfo,
		HealthProbes:                  map[string]pagespeed.HealthProbe{},
		APICircuitBreakerEnabled:      cb.Enabled,
		APICircuitBreakerThreshold:    cb.FailureThreshold,
		APICircuitBreakerTimeout:      int(cb.Timeout / time.Second),
		APICircuitBreakerScope:        "endpoint",
		APICircuitBreakerSlowMs:       int(cb.SlowThreshold / time.Millisecond),
		APICircuitBreakerErrorCodes:   slices.Clone(cb.ErrorCodes),
		APICircuitBreakerFallbackCode: cb.FallbackStatusCode,
		APICircuitBreakerMaxCircuits:  cb.MaxCircuits,
	}
}

// ConfigFromEnv populates [Config] from env, falling back to [DefaultConfig]
// for unset variables.
func ConfigFromEnv(env *config.Env) Config {
	cfg := DefaultConfig()
	if env == nil {
		return cfg
	}

	cfg.Enable = env.Bool("LARAVEL_PAGE_SPEED_ENABLE", cfg.Enable)
	if _, set := env.Lookup("LARAVEL_PAGE_SPEED_SKIP"); set {
		cfg.Skip = env.List("LARAVEL_PAGE_SPEED_SKIP")
	}
	cfg.MaxResponseBytes = env.Int("LARAVEL_PAGE_SPEED_MAX_RESPONSE_BYTES", cfg.MaxResponseBytes)

	cfg.APIMinCompressionSize = env.Int("API_MIN_COMPRESSION_SIZE", cfg.APIMinCompressionSize)
	cfg.APIShowCompressionMetrics = env.Bool("API_SHOW_COMPRESSION_METRICS", cfg.APIShowCompressionMetrics)
	cfg.APISkipErrorCompression = env.Bool("API_SKIP_ERROR_COMPRESSION", cfg.APISkipErrorCompression)

	cfg.APITrackQueries = env.Bool("API_TRACK_QUERIES", cfg.APITrackQueries)
	cfg.APIQueryThreshold = env.Int("API_QUERY_THRESHOLD", cfg.APIQueryThreshold)
	cfg.APISlowRequestThresholdMs = env.Int("API_SLOW_REQUEST_THRESHOLD", cfg.APISlowRequestThresholdMs)

	cfg.APIETagAlgorithm = env.String("API_ETAG_ALGORITHM", cfg.APIETagAlgorithm)
	cfg.APIETagMaxAge = env.Int("API_ETAG_MAX_AGE", cfg.APIETagMaxAge)

	cfg.APIReferrerPolicy = env.String("API_REFERRER_POLICY", cfg.APIReferrerPolicy)
	if hsts := env.Int("API_HSTS_MAX_AGE", int(cfg.APIHSTSMaxAge)); hsts >= 0 {
		cfg.APIHSTSMaxAge = uint64(hsts)
	}
	cfg.APIHSTSIncludeSubDomains = env.Bool("API_HSTS_INCLUDE_SUBDOMAINS", cfg.APIHSTSIncludeSubDomains)
	cfg.APIContentSecurityPolicy = env.String("API_CSP", cfg.APIContentSecurityPolicy)
	cfg.APIPermissionsPolicy = env.String("API_PERMISSIONS_POLICY", cfg.APIPermissionsPolicy)

	cfg.APICacheEnabled = env.Bool("API_CACHE_ENABLED", cfg.APICacheEnabled)
	cfg.APICacheTTL = env.Int("API_CACHE_TTL", cfg.APICacheTTL)
	cfg.APICachePerUser = env.Bool("API_CACHE_PER_USER", cfg.APICachePerUser)
	cfg.APICacheAuthenticated = env.Bool("API_CACHE_AUTHENTICATED", cfg.APICacheAuthenticated)
	cfg.APICacheTrackMetrics = env.Bool("API_CACHE_TRACK_METRICS", cfg.APICacheTrackMetrics)
	if _, set := env.Lookup("API_CACHE_VARY_HEADERS"); set {
		cfg.APICacheVaryHeaders = env.List("API_CACHE_VARY_HEADERS")
	}
	cfg.APICacheDynamicTags = env.Bool("API_CACHE_DYNAMIC_TAGS", cfg.APICacheDynamicTags)

	cfg.APIHealthEndpoint = env.String("API_HEALTH_ENDPOINT", cfg.APIHealthEndpoint)
	cfg.APIHealthCacheResults = env.Bool("API_HEALTH_CACHE_RESULTS", cfg.APIHealthCacheResults)
	cfg.APIHealthIncludeAppInfo = env.Bool("API_HEALTH_INCLUDE_APP_INFO", cfg.APIHealthIncludeAppInfo)

	cfg.APICircuitBreakerEnabled = env.Bool("API_CIRCUIT_BREAKER_ENABLED", cfg.APICircuitBreakerEnabled)
	if thresh := env.Int("API_CIRCUIT_BREAKER_THRESHOLD", int(cfg.APICircuitBreakerThreshold)); thresh > 0 {
		cfg.APICircuitBreakerThreshold = uint32(thresh)
	}
	cfg.APICircuitBreakerTimeout = env.Int("API_CIRCUIT_BREAKER_TIMEOUT", cfg.APICircuitBreakerTimeout)
	cfg.APICircuitBreakerScope = env.String("API_CIRCUIT_BREAKER_SCOPE", cfg.APICircuitBreakerScope)
	cfg.APICircuitBreakerSlowMs = env.Int("API_CIRCUIT_BREAKER_SLOW_MS", cfg.APICircuitBreakerSlowMs)
	cfg.APICircuitBreakerFallbackCode = env.Int("API_CIRCUIT_BREAKER_FALLBACK_CODE", cfg.APICircuitBreakerFallbackCode)

	return cfg
}

// Validate checks configuration bounds and returns an error wrapping
// [pagespeed.ErrInvalidConfig] if any setting is out of range.
func (c Config) Validate() error {
	if c.MaxResponseBytes < 0 {
		return fmt.Errorf("%w: MaxResponseBytes must be >= 0", pagespeed.ErrInvalidConfig)
	}
	if c.APIMinCompressionSize < 0 {
		return fmt.Errorf("%w: APIMinCompressionSize must be >= 0", pagespeed.ErrInvalidConfig)
	}
	if c.APICacheTTL < 0 {
		return fmt.Errorf("%w: APICacheTTL must be >= 0", pagespeed.ErrInvalidConfig)
	}
	if c.APICircuitBreakerTimeout < 0 {
		return fmt.Errorf("%w: APICircuitBreakerTimeout must be >= 0", pagespeed.ErrInvalidConfig)
	}
	if c.APICircuitBreakerFallbackCode != 0 && (c.APICircuitBreakerFallbackCode < 100 || c.APICircuitBreakerFallbackCode > 599) {
		return fmt.Errorf("%w: APICircuitBreakerFallbackCode must be a valid HTTP status", pagespeed.ErrInvalidConfig)
	}
	return nil
}

// Clone returns a deep copy of c.
func (c Config) Clone() Config {
	out := c
	out.Skip = slices.Clone(c.Skip)
	out.APICacheVaryHeaders = slices.Clone(c.APICacheVaryHeaders)
	out.APICacheableContentTypes = slices.Clone(c.APICacheableContentTypes)
	out.APICachePurgeMethods = slices.Clone(c.APICachePurgeMethods)
	out.APICacheIgnoreSegments = slices.Clone(c.APICacheIgnoreSegments)
	out.APICircuitBreakerErrorCodes = slices.Clone(c.APICircuitBreakerErrorCodes)
	if c.HealthProbes != nil {
		out.HealthProbes = maps.Clone(c.HealthProbes)
	}
	return out
}

// Limits returns [pagespeed.Limits] derived from [Config.MaxResponseBytes].
func (c Config) Limits() pagespeed.Limits {
	return pagespeed.NewLimits(c.MaxResponseBytes)
}

// ETagAlgorithm returns the parsed [pagespeed.ETagAlgorithm].
func (c Config) ETagAlgorithm() pagespeed.ETagAlgorithm {
	return pagespeed.ParseETagAlgorithm(c.APIETagAlgorithm)
}

// SecurityHeadersConfig returns [pagespeed.APISecurityHeadersConfig] derived from c.
func (c Config) SecurityHeadersConfig() pagespeed.APISecurityHeadersConfig {
	return pagespeed.APISecurityHeadersConfig{
		ReferrerPolicy:        c.APIReferrerPolicy,
		HSTSMaxAge:            c.APIHSTSMaxAge,
		HSTSIncludeSubDomains: c.APIHSTSIncludeSubDomains,
		ContentSecurityPolicy: c.APIContentSecurityPolicy,
		PermissionsPolicy:     c.APIPermissionsPolicy,
	}
}

// CompressionConfig returns [pagespeed.CompressionConfig] derived from c.
func (c Config) CompressionConfig() pagespeed.CompressionConfig {
	cfg := pagespeed.DefaultCompressionConfig()
	cfg.MinSize = c.APIMinCompressionSize
	cfg.ShowMetrics = c.APIShowCompressionMetrics
	cfg.SkipErrorCompression = c.APISkipErrorCompression
	return cfg
}

// DynamicTaggingConfig returns [pagespeed.DynamicTaggingConfig] derived from c.
func (c Config) DynamicTaggingConfig() pagespeed.DynamicTaggingConfig {
	return pagespeed.DynamicTaggingConfig{
		Enabled:        c.APICacheDynamicTags,
		IgnoreSegments: slices.Clone(c.APICacheIgnoreSegments),
		NormalizeIDs:   c.APICacheNormalizeIDs,
		MaxDepth:       c.APICacheMaxDepth,
	}
}

// CacheConfig returns [pagespeed.APICacheConfig] derived from c.
func (c Config) CacheConfig() pagespeed.APICacheConfig {
	maxEntries := c.APICacheMaxEntries
	if maxEntries <= 0 {
		maxEntries = 1000
	}
	contentTypes := c.APICacheableContentTypes
	if len(contentTypes) == 0 {
		contentTypes = pagespeed.DefaultAPICacheConfig().CacheableContentTypes
	}
	purgeMethods := c.APICachePurgeMethods
	if len(purgeMethods) == 0 {
		purgeMethods = []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	}
	return pagespeed.APICacheConfig{
		Enabled:               c.APICacheEnabled,
		TTL:                   time.Duration(c.APICacheTTL) * time.Second,
		PerUser:               c.APICachePerUser,
		CacheAuthenticated:    c.APICacheAuthenticated,
		TrackMetrics:          c.APICacheTrackMetrics,
		VaryHeaders:           slices.Clone(c.APICacheVaryHeaders),
		CacheableContentTypes: slices.Clone(contentTypes),
		PurgeMethods:          slices.Clone(purgeMethods),
		DynamicTagging:        c.DynamicTaggingConfig(),
		MaxEntries:            maxEntries,
	}
}

// CircuitBreakerConfig returns [pagespeed.CircuitBreakerConfig] derived from c.
func (c Config) CircuitBreakerConfig() pagespeed.CircuitBreakerConfig {
	fallback := c.APICircuitBreakerFallbackCode
	if fallback == 0 {
		fallback = http.StatusServiceUnavailable
	}
	threshold := c.APICircuitBreakerThreshold
	if threshold == 0 {
		threshold = 5
	}
	maxCircuits := c.APICircuitBreakerMaxCircuits
	if maxCircuits <= 0 {
		maxCircuits = 1024
	}
	errorCodes := c.APICircuitBreakerErrorCodes
	if len(errorCodes) == 0 {
		errorCodes = []int{500, 502, 503, 504}
	}
	return pagespeed.CircuitBreakerConfig{
		Enabled:            c.APICircuitBreakerEnabled,
		FailureThreshold:   threshold,
		Timeout:            time.Duration(c.APICircuitBreakerTimeout) * time.Second,
		Scope:              pagespeed.ParseCircuitScope(c.APICircuitBreakerScope),
		SlowThreshold:      time.Duration(c.APICircuitBreakerSlowMs) * time.Millisecond,
		ErrorCodes:         slices.Clone(errorCodes),
		FallbackStatusCode: fallback,
		MaxCircuits:        maxCircuits,
	}
}

// HealthCheckConfig returns [pagespeed.HealthCheckConfig] derived from c and appInfo.
func (c Config) HealthCheckConfig(appInfo pagespeed.ApplicationInfo) pagespeed.HealthCheckConfig {
	endpoint := c.APIHealthEndpoint
	if endpoint == "" {
		endpoint = "/health"
	}
	return pagespeed.HealthCheckConfig{
		Endpoint:       endpoint,
		CacheResults:   c.APIHealthCacheResults,
		CacheTTL:       10 * time.Second,
		IncludeAppInfo: c.APIHealthIncludeAppInfo,
		Application:    appInfo,
	}
}
