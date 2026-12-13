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
