package pagespeed_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
)

func TestHealthCheckerSharesProbeAcrossConcurrentMisses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := pagespeed.DefaultHealthCheckConfig()
		var calls atomic.Int32
		var clock atomic.Int64
		started := make(chan context.Context, 1)
		release := make(chan struct{})
		checker := pagespeed.NewHealthChecker(cfg).
			WithClock(func() time.Time { return time.Unix(0, clock.Load()) }).
			WithProbe("db", func(ctx context.Context) pagespeed.CheckResult {
				if calls.Add(1) == 1 {
					started <- ctx
				}
				<-release
				return pagespeed.CheckResult{Status: pagespeed.CheckOK}
			})

		firstCtx, cancelFirst := context.WithCancel(context.Background())
		defer cancelFirst()
		first := make(chan pagespeed.HealthReport, 1)
		go func() { first <- checker.Run(firstCtx) }()
		probeCtx := <-started

		const followers = 8
		reports := make(chan pagespeed.HealthReport, followers)
		for range followers {
			go func() { reports <- checker.Run(context.Background()) }()
		}
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			close(release)
			t.Fatalf("probe called %d times during concurrent misses", got)
		}
		cancelFirst()
		if report := <-first; report.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("canceled caller got status %d", report.StatusCode)
		}
		if err := probeCtx.Err(); err != nil {
			t.Fatalf("shared probe canceled with callers still waiting: %v", err)
		}
		close(release)

		for range followers {
			report := <-reports
			if report.StatusCode != http.StatusOK || report.FromCache || report.Checks["db"].Status != pagespeed.CheckOK {
				t.Fatalf("unexpected shared report: %+v", report)
			}
			// Each caller owns its returned report.
			delete(report.Checks, "db")
		}
		if report := checker.Run(context.Background()); !report.FromCache || report.Checks["db"].Status != pagespeed.CheckOK {
			t.Fatalf("unexpected cached report: %+v", report)
		}
		clock.Add(int64(cfg.CacheTTL))
		if report := checker.Run(context.Background()); report.FromCache || calls.Load() != 2 {
			t.Fatalf("cache expiry did not start a new probe, calls = %d, report = %+v", calls.Load(), report)
		}
	})
}

func TestHealthCheckerCancelsProbeWhenAllCallersCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		started := make(chan struct{})
		stopped := make(chan struct{})
		checker := pagespeed.NewHealthChecker(pagespeed.DefaultHealthCheckConfig()).
			WithProbe("db", func(ctx context.Context) pagespeed.CheckResult {
				if calls.Add(1) == 1 {
					close(started)
					<-ctx.Done()
					close(stopped)
					return pagespeed.CheckResult{Status: pagespeed.CheckError}
				}
				return pagespeed.CheckResult{Status: pagespeed.CheckOK}
			})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan pagespeed.HealthReport, 1)
		go func() { done <- checker.Run(ctx) }()
		<-started
		cancel()
		if report := <-done; report.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("canceled caller got status %d", report.StatusCode)
		}
		<-stopped
		synctest.Wait()
		if report := checker.Run(context.Background()); report.FromCache || report.StatusCode != http.StatusOK {
			t.Fatalf("canceled probe polluted the next run: %+v", report)
		}
	})
}

func TestHealthCheckerProbeReplacementFencesOldReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		checker := pagespeed.NewHealthChecker(pagespeed.DefaultHealthCheckConfig()).
			WithProbe("db", func(context.Context) pagespeed.CheckResult {
				close(started)
				<-release
				return pagespeed.CheckResult{Status: pagespeed.CheckError, Message: "old"}
			})

		done := make(chan pagespeed.HealthReport, 1)
		go func() { done <- checker.Run(context.Background()) }()
		<-started
		checker.WithProbe("db", func(context.Context) pagespeed.CheckResult {
			return pagespeed.CheckResult{Status: pagespeed.CheckOK, Message: "new"}
		})
		newReport := checker.Run(context.Background())
		close(release)
		if oldReport := <-done; oldReport.Checks["db"].Message != "old" {
			t.Fatalf("in-flight caller got the wrong report: %+v", oldReport)
		}
		if newReport.FromCache || newReport.Checks["db"].Message != "new" {
			t.Fatalf("new caller got the wrong report: %+v", newReport)
		}
		if report := checker.Run(context.Background()); !report.FromCache || report.Checks["db"].Message != "new" {
			t.Fatalf("old probe overwrote fresh report: %+v", report)
		}
	})
}

func TestHealthCheckerPropagatesProbePanicAndRetries(t *testing.T) {
	var calls int
	checker := pagespeed.NewHealthChecker(pagespeed.DefaultHealthCheckConfig()).
		WithProbe("db", func(context.Context) pagespeed.CheckResult {
			calls++
			if calls == 1 {
				panic("probe failed")
			}
			return pagespeed.CheckResult{Status: pagespeed.CheckOK}
		})

	func() {
		defer func() {
			if got := recover(); got != "probe failed" {
				t.Errorf("recovered %v, want the probe panic", got)
			}
		}()
		checker.Run(context.Background())
	}()
	if report := checker.Run(context.Background()); report.FromCache || report.StatusCode != http.StatusOK {
		t.Fatalf("probe panic prevented a fresh run: %+v", report)
	}
}

func TestHealthCheckerDoesNotAccumulateAbandonedProbes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		var active atomic.Int32
		var maxConcurrent atomic.Int32
		started := make(chan struct{})
		release := make(chan struct{})
		checker := pagespeed.NewHealthChecker(pagespeed.DefaultHealthCheckConfig()).
			WithProbe("db", func(ctx context.Context) pagespeed.CheckResult {
				cur := active.Add(1)
				for {
					prev := maxConcurrent.Load()
					if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer active.Add(-1)

				if calls.Add(1) == 1 {
					close(started)
					// Deliberately ignore ctx.Done() until release is closed.
					<-release
					return pagespeed.CheckResult{Status: pagespeed.CheckError, Message: "abandoned"}
				}
				return pagespeed.CheckResult{Status: pagespeed.CheckOK, Message: "fresh"}
			})

		ctx1, cancel1 := context.WithCancel(context.Background())
		done1 := make(chan pagespeed.HealthReport, 1)
		go func() { done1 <- checker.Run(ctx1) }()
		<-started
		cancel1()
		if report := <-done1; report.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("first canceled caller got status %d", report.StatusCode)
		}

		// A second caller while the first probe is still blocked must not spawn another probe.
		ctx2, cancel2 := context.WithCancel(context.Background())
		done2 := make(chan pagespeed.HealthReport, 1)
		go func() { done2 <- checker.Run(ctx2) }()
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			close(release)
			t.Fatalf("expected 1 probe while abandoned pass is still running, got %d", got)
		}
		cancel2()
		if report := <-done2; report.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("second canceled caller got status %d", report.StatusCode)
		}

		// Re-registering a probe while the abandoned pass is still running must keep tracking it.
		checker.WithProbe("db", func(context.Context) pagespeed.CheckResult {
			calls.Add(1)
			return pagespeed.CheckResult{Status: pagespeed.CheckOK, Message: "replaced"}
		})

		// A third caller waits until the abandoned pass exits, then runs the new probe without caching the abandoned one.
		done3 := make(chan pagespeed.HealthReport, 1)
		go func() { done3 <- checker.Run(context.Background()) }()
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			close(release)
			t.Fatalf("third caller spawned concurrent probe while abandoned pass ran: calls=%d", got)
		}
		close(release)
		report3 := <-done3
		if report3.FromCache || report3.StatusCode != http.StatusOK || report3.Checks["db"].Message != "replaced" {
			t.Fatalf("unexpected report after abandoned pass exited: %+v", report3)
		}
		if got := maxConcurrent.Load(); got != 1 {
			t.Fatalf("max concurrent probes = %d, want 1", got)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("total probe calls = %d, want 2", got)
		}
	})
}
