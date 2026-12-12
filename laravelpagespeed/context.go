package laravelpagespeed

import (
	"context"
	"sync/atomic"
)

type skipFlagKey struct{}

type skipFlag struct {
	skipped atomic.Bool
}

// WithSkipPageSpeed returns a derived context that disables HTML PageSpeed
// optimization for the request. Call it from upstream middleware when a route
// or request should opt out dynamically.
func WithSkipPageSpeed(ctx context.Context) context.Context {
	flag := &skipFlag{}
	flag.skipped.Store(true)
	return context.WithValue(ctx, skipFlagKey{}, flag)
}

// MarkSkipPageSpeed opts the active request out of HTML PageSpeed transforms.
// Handlers call MarkSkipPageSpeed(r) when returning HTML that must remain
// untouched even though HTML PageSpeed middleware wraps the route.
func MarkSkipPageSpeed(ctx context.Context) {
	if ctx == nil {
		return
	}
	if flag, ok := ctx.Value(skipFlagKey{}).(*skipFlag); ok && flag != nil {
		flag.skipped.Store(true)
	}
}

func ensureSkipFlag(ctx context.Context) (context.Context, *skipFlag) {
	if flag, ok := ctx.Value(skipFlagKey{}).(*skipFlag); ok && flag != nil {
		return ctx, flag
	}
	flag := &skipFlag{}
	return context.WithValue(ctx, skipFlagKey{}, flag), flag
}

type cacheUserIDKey struct{}

// WithCacheUserID attaches an explicit user identifier to ctx for per-user
// [APIResponseCache] partitioning. When unset, [APIResponseCache] falls back to
// [go.laravel.com/auth.ID].
func WithCacheUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, cacheUserIDKey{}, userID)
}

func cacheUserIDFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	uid, ok := ctx.Value(cacheUserIDKey{}).(string)
	return uid, ok && uid != ""
}

type queryCounterKey struct{}

type queryCounter struct {
	count atomic.Int64
	set   atomic.Bool
}

// WithQueryCount returns a derived context initialized with count executed
// queries for [APIPerformanceHeaders] when [Config.APITrackQueries] is enabled.
func WithQueryCount(ctx context.Context, count int) context.Context {
	qc := &queryCounter{}
	qc.count.Store(int64(count))
	qc.set.Store(true)
	return context.WithValue(ctx, queryCounterKey{}, qc)
}

// RecordQueries sets the query count observed on the active request for
// [APIPerformanceHeaders].
func RecordQueries(ctx context.Context, count int) {
	if ctx == nil {
		return
	}
	if qc, ok := ctx.Value(queryCounterKey{}).(*queryCounter); ok && qc != nil {
		qc.count.Store(int64(count))
		qc.set.Store(true)
	}
}

// IncrementQueries adds delta to the query count observed on the active request
// for [APIPerformanceHeaders].
func IncrementQueries(ctx context.Context, delta int) {
	if ctx == nil {
		return
	}
	if qc, ok := ctx.Value(queryCounterKey{}).(*queryCounter); ok && qc != nil {
		qc.count.Add(int64(delta))
		qc.set.Store(true)
	}
}

func ensureQueryCounter(ctx context.Context) (context.Context, *queryCounter) {
	if qc, ok := ctx.Value(queryCounterKey{}).(*queryCounter); ok && qc != nil {
		return ctx, qc
	}
	qc := &queryCounter{}
	return context.WithValue(ctx, queryCounterKey{}, qc), qc
}
