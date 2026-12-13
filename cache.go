// Provenance: ported from src/Middleware/ApiResponseCache.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DynamicTaggingConfig controls path-based cache tag generation and resource ID
// normalization for [GenerateDynamicTags].
//
// PHP equivalent: config('laravel-page-speed.api.cache.dynamic_tagging').
type DynamicTaggingConfig struct {
	// Enabled toggles dynamic path tag generation.
	Enabled bool
	// IgnoreSegments lists leading or path segments omitted from tags (default ["api"]).
	IgnoreSegments []string
	// NormalizeIDs replaces numeric, UUID, ULID, and 24-hex IDs with "{id}" in
	// additional wildcard resource tags.
	NormalizeIDs bool
	// MaxDepth caps how many retained path segments participate in tag building.
	MaxDepth int
}

// DefaultDynamicTaggingConfig returns the PHP v4.4.4 dynamic tagging defaults.
func DefaultDynamicTaggingConfig() DynamicTaggingConfig {
	return DynamicTaggingConfig{
		Enabled:        true,
		IgnoreSegments: []string{"api"},
		NormalizeIDs:   true,
		MaxDepth:       5,
	}
}

// APICacheConfig configures [ResponseCache] and the Laravel APIResponseCache
// middleware.
//
// PHP equivalent: config('laravel-page-speed.api.cache').
type APICacheConfig struct {
	// Enabled toggles API response caching (default false).
	Enabled bool
	// TTL is the default cache lifetime (default 300s).
	TTL time.Duration
	// PerUser partitions cache entries by authenticated user ID.
	PerUser bool
	// CacheAuthenticated permits caching requests carrying Cookie, Authorization,
	// or Proxy-Authorization only when paired with PerUser and an explicit user ID.
	CacheAuthenticated bool
	// TrackMetrics records hit/miss counters on [ResponseCache].
	TrackMetrics bool
	// VaryHeaders lists request headers included in the cache key.
	VaryHeaders []string
	// CacheableContentTypes lists allowed response media type essences.
	CacheableContentTypes []string
	// PurgeMethods lists HTTP methods that trigger tag invalidation.
	PurgeMethods []string
	// DynamicTagging configures path-based tag generation.
	DynamicTagging DynamicTaggingConfig
	// MaxEntries bounds the number of cached entries held in memory (default 1000).
	MaxEntries int
}

// DefaultAPICacheConfig returns the PHP v4.4.4 API cache defaults.
func DefaultAPICacheConfig() APICacheConfig {
	return APICacheConfig{
		Enabled:            false,
		TTL:                300 * time.Second,
		PerUser:            false,
		CacheAuthenticated: false,
		TrackMetrics:       true,
		VaryHeaders:        nil,
		CacheableContentTypes: []string{
			"application/json",
			"application/xml",
			"application/vnd.api+json",
		},
		PurgeMethods:   []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete},
		DynamicTagging: DefaultDynamicTaggingConfig(),
		MaxEntries:     1000,
	}
}

// GenerateDynamicTags derives path, collection, progressive resource,
// normalized {id}, and FQN cache tags from path.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiResponseCache::generateDynamicTags().
func GenerateDynamicTags(path string, cfg DynamicTaggingConfig) []string {
	if !cfg.Enabled {
		return nil
	}

	ignored := make(map[string]struct{}, len(cfg.IgnoreSegments))
	for _, seg := range cfg.IgnoreSegments {
		ignored[strings.ToLower(strings.TrimSpace(seg))] = struct{}{}
	}

	maxDepth := cfg.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 5
	}
	rawParts := strings.Split(strings.Trim(path, "/"), "/")
	segments := make([]string, 0, min(len(rawParts), maxDepth))
	for _, part := range rawParts {
		if part == "" {
			continue
		}
		lower := strings.ToLower(part)
		if _, skip := ignored[lower]; skip {
			continue
		}
		segments = append(segments, lower)
		if len(segments) >= maxDepth {
			break
		}
	}
	if len(segments) == 0 {
		return nil
	}

	var tags []string
	seen := make(map[string]struct{}, len(segments)*3+4)
	add := func(tag string) {
		if _, ok := seen[tag]; !ok {
			seen[tag] = struct{}{}
			tags = append(tags, tag)
		}
	}

	first := segments[0]
	add("path:" + first)
	add("collection:" + first)

	// Progressive concrete resource tags.
	for i := range len(segments) {
		add("resource:" + strings.Join(segments[:i+1], ":"))
	}

	// Normalized {id} resource tags when enabled and at least one segment is an ID.
	var normalized []string
	hasID := false
	if cfg.NormalizeIDs {
		normalized = make([]string, len(segments))
		for i, seg := range segments {
			if isDynamicResourceID(seg) {
				normalized[i] = "{id}"
				hasID = true
			} else {
				normalized[i] = seg
			}
		}
		if hasID {
			for i := range len(normalized) {
				add("resource:" + strings.Join(normalized[:i+1], ":"))
			}
		}
	}

	add("fqn:" + strings.Join(segments, "/"))
	if hasID {
		add("fqn:" + strings.Join(normalized, "/"))
	}

	return tags
}

func isDynamicResourceID(seg string) bool {
	if len(seg) == 0 {
		return false
	}
	// Numeric ID.
	allDigits := true
	for i := range len(seg) {
		if seg[i] < '0' || seg[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return true
	}
	// UUID: 8-4-4-4-12 hex.
	if len(seg) == 36 && seg[8] == '-' && seg[13] == '-' && seg[18] == '-' && seg[23] == '-' {
		uuidOK := true
		for i := range len(seg) {
			if i == 8 || i == 13 || i == 18 || i == 23 {
				continue
			}
			if !isLowerHex(seg[i]) {
				uuidOK = false
				break
			}
		}
		if uuidOK {
			return true
		}
	}
	// 24-character hex ObjectID.
	if len(seg) == 24 {
		hexOK := true
		for i := range len(seg) {
			if !isLowerHex(seg[i]) {
				hexOK = false
				break
			}
		}
		if hexOK {
			return true
		}
	}
	// 26-character Crockford base32 ULID (lowercased: 0-9, a-z excluding i, l, o, u).
	if len(seg) == 26 {
		ulidOK := true
		for i := range len(seg) {
			c := seg[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z' && c != 'i' && c != 'l' && c != 'o' && c != 'u')) {
				ulidOK = false
				break
			}
		}
		if ulidOK {
			return true
		}
	}
	return false
}

func isLowerHex(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')
}

// BuildCacheKey builds a length-prefixed, collision-resistant cache key
// incorporating scheme, host, Origin, request URI, optional user ID, and every
// configured Vary header (distinguishing absent headers from empty values).
func BuildCacheKey(scheme, host, origin, requestURI, userID string, hasUser bool, varyHeaders []string, reqHeaders http.Header) string {
	var b strings.Builder
	writeField := func(label, val string) {
		b.WriteString(label)
		b.WriteByte('=')
		b.WriteString(strconv.Itoa(len(val)))
		b.WriteByte(':')
		b.WriteString(val)
		b.WriteByte(';')
	}

	writeField("scheme", strings.ToLower(scheme))
	writeField("host", strings.ToLower(host))
	if origin != "" {
		writeField("origin", origin)
	} else {
		b.WriteString("origin=absent;")
	}
	writeField("uri", requestURI)
	if hasUser {
		writeField("user", userID)
	} else {
		b.WriteString("user=none;")
	}

	for _, name := range varyHeaders {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		vals, present := collectHeaderValuesFold(reqHeaders, trimmed)
		if !present {
			writeField("vary-absent", strings.ToLower(trimmed))
			continue
		}
		writeField("vary-name", strings.ToLower(trimmed))
		b.WriteString("count=")
		b.WriteString(strconv.Itoa(len(vals)))
		b.WriteByte(';')
		for _, v := range vals {
			writeField("v", v)
		}
	}

	sum := sha256.Sum256([]byte(b.String()))
	return "laravel_page_speed:api:" + hex.EncodeToString(sum[:])
}

var staticHopByHopHeaders = [...]string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Proxy-Connection",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
	"Set-Cookie",
	"Age",
	"X-Cache-Status",
}

func collectHeaderValuesFold(h http.Header, target string) ([]string, bool) {
	if len(h) == 0 {
		return nil, false
	}
	var keys []string
	for k := range h {
		if equalASCIIFold(k, target) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil, false
	}
	slices.Sort(keys)
	var vals []string
	for _, k := range keys {
		vals = append(vals, h[k]...)
	}
	return vals, true
}

// StripHopByHopHeaders returns a deep copy of src with standard RFC 9110
// hop-by-hop headers, any header names nominated by Connection (matched
// case-insensitively even on noncanonical map keys), Set-Cookie, Age, and
// X-Cache-Status removed so cached responses replay cleanly.
func StripHopByHopHeaders(src http.Header) http.Header {
	dst := make(http.Header, len(src))
	nominated := make(map[string]struct{})
	if connVals, ok := collectHeaderValuesFold(src, "Connection"); ok {
		for _, connVal := range connVals {
			for token := range strings.SplitSeq(connVal, ",") {
				if t := strings.TrimSpace(token); t != "" {
					nominated[strings.ToLower(t)] = struct{}{}
				}
			}
		}
	}
	// Iterate in sorted key order so merging mixed-case duplicate map keys is deterministic.
	keys := make([]string, 0, len(src))
	for k := range src {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, name := range keys {
		if _, skip := nominated[strings.ToLower(name)]; skip {
			continue
		}
		if isStaticHopByHop(name) {
			continue
		}
		canon := http.CanonicalHeaderKey(name)
		dst[canon] = append(dst[canon], src[name]...)
	}
	return dst
}

func isStaticHopByHop(canon string) bool {
	for _, h := range staticHopByHopHeaders {
		if equalASCIIFold(canon, h) {
			return true
		}
	}
	return false
}

// CachedResponse holds a cached HTTP API response snapshot.
type CachedResponse struct {
	// Body holds a copy of the response payload bytes.
	Body []byte
	// Status is the HTTP status code.
	Status int
	// Header holds the replayable response headers (hop-by-hop stripped).
	Header http.Header
	// InitialAge is the response's upstream age at insertion time per RFC 9111 §4.2.3.
	InitialAge time.Duration
	// CachedAt is the timestamp when the entry was stored.
	CachedAt time.Time
	// ExpiresAt is the timestamp when the entry expires.
	ExpiresAt time.Time
}

// Clone returns a deep copy of c safe to mutate per request.
func (c CachedResponse) Clone() CachedResponse {
	hdr := make(http.Header, len(c.Header))
	for k, v := range c.Header {
		hdr[k] = slices.Clone(v)
	}
	return CachedResponse{
		Body:       slices.Clone(c.Body),
		Status:     c.Status,
		Header:     hdr,
		InitialAge: c.InitialAge,
		CachedAt:   c.CachedAt,
		ExpiresAt:  c.ExpiresAt,
	}
}

// CacheMetrics summarizes hit and miss counts recorded by a [ResponseCache].
type CacheMetrics struct {
	// Hits is the number of cache hits.
	Hits uint64
	// Misses is the number of cache misses.
	Misses uint64
}

type cacheEntry struct {
	key  string
	val  CachedResponse
	tags []string
	elem *list.Element
}

// ResponseCache is a thread-safe, bounded in-memory HTTP response cache with
// dynamic tag indexing and complete tag-index cleanup on expiry, eviction,
// overwrite, and invalidation.
type ResponseCache struct {
	mu         sync.Mutex
	maxEntries int
	entries    map[string]*cacheEntry
	order      *list.List
	tagIndex   map[string]map[string]struct{}
	generation uint64
	hits       uint64
	misses     uint64
	now        func() time.Time
}

// NewResponseCache returns a bounded [ResponseCache] holding at most maxEntries
// items (clamped to at least 1).
func NewResponseCache(maxEntries int) *ResponseCache {
	if maxEntries < 1 {
		maxEntries = 1
	}
	return &ResponseCache{
		maxEntries: maxEntries,
		entries:    make(map[string]*cacheEntry),
		order:      list.New(),
		tagIndex:   make(map[string]map[string]struct{}),
		now:        time.Now,
	}
}

// WithClock overrides the clock used for TTL expiry and Age calculation
// (primarily for deterministic testing).
func (c *ResponseCache) WithClock(now func() time.Time) *ResponseCache {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now == nil {
		c.now = time.Now
	} else {
		c.now = now
	}
	return c
}

// Get retrieves the cached response for key if present and unexpired. Expired
// entries and all of their tag-index references are removed immediately.
func (c *ResponseCache) Get(key string) (CachedResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ent, ok := c.entries[key]
	if !ok {
		return CachedResponse{}, false
	}
	if !ent.val.ExpiresAt.After(c.now()) {
		c.removeEntryLocked(ent)
		return CachedResponse{}, false
	}
	c.order.MoveToBack(ent.elem)
	return ent.val.Clone(), true
}

// Put stores a deep copy of response under key, associated with tags, for ttl.
// Existing entries at key are overwritten cleanly, and the least-recently-used
// entry is evicted when maxEntries is exceeded.
func (c *ResponseCache) Put(key string, response CachedResponse, tags []string, ttl time.Duration) {
	if ttl <= 0 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.putLocked(key, response, tags, ttl)
}

// Generation returns the cache's current invalidation generation. Capture it
// before fetching a response to store with [ResponseCache.PutIfGeneration].
func (c *ResponseCache) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// PutIfGeneration stores a response like [ResponseCache.Put] only if ttl is
// positive and no tag invalidation has occurred since generation was read.
// It reports whether the response was stored.
func (c *ResponseCache) PutIfGeneration(generation uint64, key string, response CachedResponse, tags []string, ttl time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	if ttl <= 0 || generation != c.generation {
		return false
	}
	c.putLocked(key, response, tags, ttl)
	return true
}

func (c *ResponseCache) putLocked(key string, response CachedResponse, tags []string, ttl time.Duration) {
	if existing, ok := c.entries[key]; ok {
		c.removeEntryLocked(existing)
	}

	now := c.now()
	stored := response.Clone()
	stored.Header = StripHopByHopHeaders(stored.Header)
	stored.CachedAt = now
	stored.ExpiresAt = now.Add(ttl)

	for len(c.entries) >= c.maxEntries {
		front := c.order.Front()
		if front == nil {
			break
		}
		oldest := front.Value.(*cacheEntry)
		c.removeEntryLocked(oldest)
	}

	dedupTags := make([]string, 0, len(tags))
	tagSeen := make(map[string]struct{}, len(tags))
	for _, t := range tags {
		if t == "" {
			continue
		}
		if _, dup := tagSeen[t]; !dup {
			tagSeen[t] = struct{}{}
			dedupTags = append(dedupTags, t)
		}
	}

	ent := &cacheEntry{
		key:  key,
		val:  stored,
		tags: dedupTags,
	}
	ent.elem = c.order.PushBack(ent)
	c.entries[key] = ent

	for _, tag := range dedupTags {
		bucket, ok := c.tagIndex[tag]
		if !ok {
			bucket = make(map[string]struct{})
			c.tagIndex[tag] = bucket
		}
		bucket[key] = struct{}{}
	}
}

// InvalidateTags removes every cached entry associated with any tag in tags and
// cleans up all cross-tag index references. A nonempty tag list also prevents
// older conditional fills from storing responses, even if no entry was removed.
// Returns the number of entries removed.
func (c *ResponseCache) InvalidateTags(tags []string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(tags) == 0 {
		return 0
	}
	c.generation++
	keysToRemove := make(map[string]struct{})
	for _, tag := range tags {
		for k := range c.tagIndex[tag] {
			keysToRemove[k] = struct{}{}
		}
	}
	removed := 0
	for k := range keysToRemove {
		if ent, ok := c.entries[k]; ok {
			c.removeEntryLocked(ent)
			removed++
		}
	}
	return removed
}

func (c *ResponseCache) removeEntryLocked(ent *cacheEntry) {
	delete(c.entries, ent.key)
	if ent.elem != nil {
		c.order.Remove(ent.elem)
		ent.elem = nil
	}
	for _, tag := range ent.tags {
		if bucket, ok := c.tagIndex[tag]; ok {
			delete(bucket, ent.key)
			if len(bucket) == 0 {
				delete(c.tagIndex, tag)
			}
		}
	}
}

// RecordHit increments the hit counter.
func (c *ResponseCache) RecordHit() {
	c.mu.Lock()
	c.hits++
	c.mu.Unlock()
}

// RecordMiss increments the miss counter.
func (c *ResponseCache) RecordMiss() {
	c.mu.Lock()
	c.misses++
	c.mu.Unlock()
}

// Metrics returns the recorded cache hit and miss counters.
func (c *ResponseCache) Metrics() CacheMetrics {
	c.mu.Lock()
	defer c.mu.Unlock()
	return CacheMetrics{Hits: c.hits, Misses: c.misses}
}

// Len returns the number of entries currently stored in the cache.
func (c *ResponseCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// TagIndexLen returns the number of active tag buckets in the tag index.
func (c *ResponseCache) TagIndexLen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.tagIndex)
}

// Now returns the current time according to the cache's configured clock.
func (c *ResponseCache) Now() time.Time {
	c.mu.Lock()
	fn := c.now
	c.mu.Unlock()
	return fn()
}

// AgeSeconds returns the non-negative cumulative RFC 9111 Age value in seconds
// for cached (upstream InitialAge plus resident time).
func (c *ResponseCache) AgeSeconds(cached CachedResponse) int64 {
	c.mu.Lock()
	now := c.now()
	c.mu.Unlock()
	resident := now.Sub(cached.CachedAt)
	if resident < 0 {
		resident = 0
	}
	initial := cached.InitialAge
	if initial < 0 {
		initial = 0
	}
	return int64((initial + resident) / time.Second)
}
