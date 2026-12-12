// Provenance: ported from src/Middleware/ApiCircuitBreaker.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"container/list"
	"slices"
	"strings"
	"sync"
	"time"
)

// CircuitState represents the state of a circuit breaker entry.
type CircuitState uint8

const (
	// CircuitClosed allows requests through normally.
	CircuitClosed CircuitState = iota
	// CircuitOpen rejects requests immediately with a fallback response.
	CircuitOpen
	// CircuitHalfOpen admits one exclusive probe request to test recovery.
	CircuitHalfOpen
)

// String returns the header/log representation ("closed", "open", "half_open").
func (s CircuitState) String() string {
	switch s {
	case CircuitOpen:
		return "open"
	case CircuitHalfOpen:
		return "half_open"
	default:
		return "closed"
	}
}

// CircuitScope selects how [CircuitBreaker.CircuitID] groups endpoints.
type CircuitScope uint8

const (
	// CircuitScopeEndpoint scopes circuits by "METHOD:trimmedPath".
	CircuitScopeEndpoint CircuitScope = iota
	// CircuitScopeRoute scopes circuits by route name (falling back to endpoint).
	CircuitScopeRoute
	// CircuitScopePath scopes circuits by trimmed request path across methods.
	CircuitScopePath
)

// ParseCircuitScope parses "endpoint", "route", or "path" into a [CircuitScope],
// defaulting to [CircuitScopeEndpoint].
func ParseCircuitScope(s string) CircuitScope {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "route":
		return CircuitScopeRoute
	case "path":
		return CircuitScopePath
	default:
		return CircuitScopeEndpoint
	}
}

// CircuitBreakerConfig configures [CircuitBreaker].
//
// PHP equivalent: config('laravel-page-speed.api.circuit_breaker').
type CircuitBreakerConfig struct {
	// Enabled toggles circuit breaking (default false).
	Enabled bool
	// FailureThreshold is the number of consecutive failures required to open a circuit.
	FailureThreshold uint32
	// Timeout is how long an open circuit waits before allowing a half-open probe.
	Timeout time.Duration
	// Scope controls how circuit IDs are formed (endpoint, route, or path).
	Scope CircuitScope
	// SlowThreshold marks responses slower than this duration as failures (0 disables).
	SlowThreshold time.Duration
	// ErrorCodes lists HTTP status codes counted as failures.
	ErrorCodes []int
	// FallbackStatusCode is the HTTP status returned when a circuit is open (default 503).
	FallbackStatusCode int
	// MaxCircuits bounds the number of tracked circuit entries in memory (default 1024).
	MaxCircuits int
}

// DefaultCircuitBreakerConfig returns the PHP v4.4.4 circuit breaker defaults.
func DefaultCircuitBreakerConfig() CircuitBreakerConfig {
	return CircuitBreakerConfig{
		Enabled:            false,
		FailureThreshold:   5,
		Timeout:            60 * time.Second,
		Scope:              CircuitScopeEndpoint,
		SlowThreshold:      5000 * time.Millisecond,
		ErrorCodes:         []int{500, 502, 503, 504},
		FallbackStatusCode: 503,
		MaxCircuits:        1024,
	}
}

// CircuitDecision is the generation-fenced evaluation returned by
// [CircuitBreaker.Evaluate]. Pass it back to [CircuitBreaker.RecordSuccess],
// [CircuitBreaker.RecordFailure], or [CircuitBreaker.ReleaseUnfinishedProbe].
type CircuitDecision struct {
	// State is the state observed for this request.
	State CircuitState
	// RetryAfterSeconds is the remaining open duration in whole seconds when State is CircuitOpen.
	RetryAfterSeconds int64
	// Generation fences completions so stale or superseded requests cannot alter newer state.
	Generation uint64
}

// CircuitMetrics reports cumulative circuit breaker counters for one circuit.
type CircuitMetrics struct {
	// Failures is the current consecutive failure count.
	Failures uint32
	// Opens is the number of times the circuit opened.
	Opens uint64
	// Rejections is the number of requests rejected while open.
	Rejections uint64
}

type circuitEntry struct {
	id            string
	state         CircuitState
	failures      uint32
	openedAt      time.Time
	generation    uint64
	probeInFlight bool
	opens         uint64
	rejections    uint64
	elem          *list.Element
}

// CircuitBreaker is a thread-safe, bounded, generation-fenced circuit breaker
// state machine supporting closed, open, and exclusive half-open probing.
type CircuitBreaker struct {
	mu      sync.Mutex
	cfg     CircuitBreakerConfig
	entries map[string]*circuitEntry
	order   *list.List
	nextGen uint64
}

// NewCircuitBreaker constructs a [CircuitBreaker] from cfg.
func NewCircuitBreaker(cfg CircuitBreakerConfig) *CircuitBreaker {
	if cfg.FailureThreshold == 0 {
		cfg.FailureThreshold = 1
	}
	if cfg.FallbackStatusCode == 0 {
		cfg.FallbackStatusCode = 503
	}
	if cfg.MaxCircuits < 1 {
		cfg.MaxCircuits = 1024
	}
	cfg.ErrorCodes = slices.Clone(cfg.ErrorCodes)
	return &CircuitBreaker{
		cfg:     cfg,
		entries: make(map[string]*circuitEntry),
		order:   list.New(),
		nextGen: 1,
	}
}

// Config returns a copy of the breaker's configuration.
func (cb *CircuitBreaker) Config() CircuitBreakerConfig {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	out := cb.cfg
	out.ErrorCodes = slices.Clone(cb.cfg.ErrorCodes)
	return out
}

// CircuitID derives the circuit identifier for method, path, and optional routeName.
func (cb *CircuitBreaker) CircuitID(method, path, routeName string) string {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		trimmed = "/"
	}
	upperMethod := strings.ToUpper(method)
	switch cb.cfg.Scope {
	case CircuitScopeRoute:
		if routeName != "" {
			return routeName
		}
		return upperMethod + ":" + trimmed
	case CircuitScopePath:
		return trimmed
	default:
		return upperMethod + ":" + trimmed
	}
}

// IsFailure reports whether status or elapsed response time counts as a failure.
func (cb *CircuitBreaker) IsFailure(status int, elapsed time.Duration) bool {
	if slices.Contains(cb.cfg.ErrorCodes, status) {
		return true
	}
	return cb.cfg.SlowThreshold > 0 && elapsed > cb.cfg.SlowThreshold
}

// Evaluate inspects circuitID at time now and returns a generation-fenced
// [CircuitDecision]. When an open circuit's timeout has elapsed, exactly one
// caller receives [CircuitHalfOpen]; concurrent callers receive [CircuitOpen]
// until that probe completes or is released.
func (cb *CircuitBreaker) Evaluate(circuitID string, now time.Time) CircuitDecision {
	if now.IsZero() {
		now = time.Now()
	}

	cb.mu.Lock()
	defer cb.mu.Unlock()

	ent := cb.getOrCreateLocked(circuitID)
	cb.order.MoveToBack(ent.elem)

	switch ent.state {
	case CircuitClosed:
		return CircuitDecision{
			State:      CircuitClosed,
			Generation: ent.generation,
		}

	case CircuitHalfOpen:
		// A probe is already in flight; concurrent callers fail fast.
		ent.rejections++
		return CircuitDecision{
			State:             CircuitOpen,
			RetryAfterSeconds: retryAfterSeconds(cb.cfg.Timeout, now.Sub(ent.openedAt)),
			Generation:        ent.generation,
		}

	case CircuitOpen:
		elapsed := now.Sub(ent.openedAt)
		if !ent.probeInFlight && elapsed >= cb.cfg.Timeout {
			ent.state = CircuitHalfOpen
			ent.probeInFlight = true
			ent.generation = cb.bumpGenLocked()
			return CircuitDecision{
				State:      CircuitHalfOpen,
				Generation: ent.generation,
			}
		}
		ent.rejections++
		return CircuitDecision{
			State:             CircuitOpen,
			RetryAfterSeconds: retryAfterSeconds(cb.cfg.Timeout, elapsed),
			Generation:        ent.generation,
		}
	}

	return CircuitDecision{State: CircuitClosed, Generation: ent.generation}
}

// RecordSuccess records a successful request for circuitID if decision matches
// the entry's active generation.
func (cb *CircuitBreaker) RecordSuccess(circuitID string, decision CircuitDecision, now time.Time) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	ent, ok := cb.entries[circuitID]
	if !ok || ent.generation != decision.Generation {
		return
	}
	if decision.State == CircuitHalfOpen && ent.state == CircuitHalfOpen {
		ent.state = CircuitClosed
		ent.failures = 0
		ent.probeInFlight = false
		ent.generation = cb.bumpGenLocked()
		return
	}
	if ent.state == CircuitClosed {
		ent.failures = 0
	}
}

// RecordFailure records a failed request for circuitID if decision matches the
// entry's active generation. Returns true when this failure caused the circuit
// to open (or re-open from half-open).
func (cb *CircuitBreaker) RecordFailure(circuitID string, decision CircuitDecision, now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}

	cb.mu.Lock()
	defer cb.mu.Unlock()

	ent, ok := cb.entries[circuitID]
	if !ok || ent.generation != decision.Generation {
		return false
	}

	if decision.State == CircuitHalfOpen && ent.state == CircuitHalfOpen {
		ent.state = CircuitOpen
		ent.openedAt = now
		ent.probeInFlight = false
		ent.opens++
		ent.generation = cb.bumpGenLocked()
		return true
	}

	if ent.state == CircuitClosed {
		ent.failures++
		if ent.failures >= cb.cfg.FailureThreshold {
			ent.state = CircuitOpen
			ent.openedAt = now
			ent.probeInFlight = false
			ent.opens++
			ent.generation = cb.bumpGenLocked()
			return true
		}
	}
	return false
}

// ReleaseUnfinishedProbe re-opens the circuit if a half-open probe panicked or
// exited without calling [CircuitBreaker.RecordSuccess] or
// [CircuitBreaker.RecordFailure], preventing a permanently stuck half-open state.
func (cb *CircuitBreaker) ReleaseUnfinishedProbe(circuitID string, decision CircuitDecision, now time.Time) {
	if decision.State != CircuitHalfOpen {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	cb.mu.Lock()
	defer cb.mu.Unlock()

	ent, ok := cb.entries[circuitID]
	if !ok || ent.generation != decision.Generation || ent.state != CircuitHalfOpen {
		return
	}
	ent.state = CircuitOpen
	ent.openedAt = now
	ent.probeInFlight = false
	ent.generation = cb.bumpGenLocked()
}

// Metrics returns current counters for circuitID.
func (cb *CircuitBreaker) Metrics(circuitID string) CircuitMetrics {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	ent, ok := cb.entries[circuitID]
	if !ok {
		return CircuitMetrics{}
	}
	return CircuitMetrics{
		Failures:   ent.failures,
		Opens:      ent.opens,
		Rejections: ent.rejections,
	}
}

func (cb *CircuitBreaker) getOrCreateLocked(circuitID string) *circuitEntry {
	if ent, ok := cb.entries[circuitID]; ok {
		return ent
	}
	for len(cb.entries) >= cb.cfg.MaxCircuits {
		// Avoid evicting a circuit with an active half-open probe when other entries exist.
		victim := cb.order.Front()
		for victim != nil && victim.Value.(*circuitEntry).probeInFlight {
			victim = victim.Next()
		}
		if victim == nil {
			victim = cb.order.Front()
		}
		if victim == nil {
			break
		}
		oldest := victim.Value.(*circuitEntry)
		delete(cb.entries, oldest.id)
		cb.order.Remove(victim)
	}
	ent := &circuitEntry{
		id:         circuitID,
		state:      CircuitClosed,
		generation: cb.bumpGenLocked(),
	}
	ent.elem = cb.order.PushBack(ent)
	cb.entries[circuitID] = ent
	return ent
}

func (cb *CircuitBreaker) bumpGenLocked() uint64 {
	gen := cb.nextGen
	cb.nextGen++
	return gen
}

func retryAfterSeconds(timeout, elapsed time.Duration) int64 {
	rem := timeout - elapsed
	if rem <= 0 {
		return 1
	}
	secs := int64(rem / time.Second)
	if rem%time.Second != 0 {
		secs++
	}
	if secs < 1 {
		secs = 1
	}
	return secs
}
