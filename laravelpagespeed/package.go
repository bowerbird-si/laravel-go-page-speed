// Provenance: ported from src/ServiceProvider.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package laravelpagespeed

import (
	"cmp"
	"context"
	"slices"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
	"go.laravel.com"
	"go.laravel.com/config"
)

// Package installs PageSpeed configuration and isolated per-application
// services (cache, circuit breaker, health checker) into a Laravel for Go
// application via [laravel.Options.Packages].
//
// Its zero value installs PHP v4.4.4 defaults loaded from environment
// variables. Pass configure callbacks to [New] to customize settings in code.
// Package is safe to reuse across parallel test applications because Register
// builds isolated state for each application.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\ServiceProvider.
type Package struct {
	configure []func(cfg *Config)
}

// New returns a PageSpeed [laravel.Package]. Each configure callback runs after
// environment variables have been read from the application's [config.Env].
func New(configure ...func(cfg *Config)) *Package {
	return &Package{configure: slices.Clone(configure)}
}

// Register loads configuration from app.Env(), runs configure callbacks,
// validates settings, and registers an isolated [*Service] on app.
func (p *Package) Register(app *laravel.Registrar) error {
	cfg := ConfigFromEnv(app.Env())
	for _, fn := range p.configure {
		if fn != nil {
			fn(&cfg)
		}
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	appInfo := pagespeed.ApplicationInfo{
		Name:        "Laravel",
		Environment: "production",
		Version:     "1.0.0",
	}
	if appCfg := app.Config(); appCfg != nil {
		appInfo.Name = cmp.Or(appCfg.App.Name, "Laravel")
		appInfo.Environment = cmp.Or(string(appCfg.App.Env), "production")
	}

	svc := buildService(cfg, appInfo)
	app.Services(svc)
	return nil
}

// Service exposes the resolved, application-scoped PageSpeed configuration and
// shared stateful API helpers ([pagespeed.ResponseCache],
// [pagespeed.CircuitBreaker], [pagespeed.HealthChecker]).
//
// Retrieve it from any request, job, command, or application context with [From].
type Service struct {
	cfg     Config
	cache   *pagespeed.ResponseCache
	breaker *pagespeed.CircuitBreaker
	health  *pagespeed.HealthChecker
}

// NewService constructs a standalone [*Service] without booting a full
// [laravel.App]. Attach it to a context with [WithService].
func NewService(configure ...func(cfg *Config)) (*Service, error) {
	cfg := DefaultConfig()
	for _, fn := range configure {
		if fn != nil {
			fn(&cfg)
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return buildService(cfg, pagespeed.DefaultHealthCheckConfig().Application), nil
}

func buildService(cfg Config, appInfo pagespeed.ApplicationInfo) *Service {
	cloned := cfg.Clone()
	cacheCfg := cloned.CacheConfig()
	cache := pagespeed.NewResponseCache(cacheCfg.MaxEntries)
	breaker := pagespeed.NewCircuitBreaker(cloned.CircuitBreakerConfig())
	health := pagespeed.NewHealthChecker(cloned.HealthCheckConfig(appInfo))
	for name, probe := range cloned.HealthProbes {
		health.WithProbe(name, probe)
	}
	return &Service{
		cfg:     cloned,
		cache:   cache,
		breaker: breaker,
		health:  health,
	}
}

// Config returns a copy of the resolved [Config].
func (s *Service) Config() Config {
	return s.cfg.Clone()
}

// Cache returns the application-scoped [*pagespeed.ResponseCache].
func (s *Service) Cache() *pagespeed.ResponseCache {
	return s.cache
}

// Breaker returns the application-scoped [*pagespeed.CircuitBreaker].
func (s *Service) Breaker() *pagespeed.CircuitBreaker {
	return s.breaker
}

// HealthChecker returns the application-scoped [*pagespeed.HealthChecker].
func (s *Service) HealthChecker() *pagespeed.HealthChecker {
	return s.health
}

type serviceKey struct{}

// WithService returns a copy of ctx bound to svc, useful for standalone
// middleware tests without booting a full [laravel.App].
func WithService(ctx context.Context, svc *Service) context.Context {
	return context.WithValue(ctx, serviceKey{}, svc)
}

// From returns the [*Service] registered on ctx's Laravel application (or bound
// with [WithService]). Like [laravel.ServicesOf], From panics if no service is
// available on ctx.
func From(ctx context.Context) *Service {
	if svc, ok := ctx.Value(serviceKey{}).(*Service); ok && svc != nil {
		return svc
	}
	return laravel.ServicesOf[*Service](ctx)
}

func lookupService(ctx context.Context) (svc *Service) {
	if ctx == nil {
		return nil
	}
	if v, ok := ctx.Value(serviceKey{}).(*Service); ok && v != nil {
		return v
	}
	defer func() {
		if recover() != nil {
			svc = nil
		}
	}()
	return laravel.ServicesOf[*Service](ctx)
}

func resolveConfig(ctx context.Context, override *Config) Config {
	if override != nil {
		return override.Clone()
	}
	if svc := lookupService(ctx); svc != nil {
		return svc.Config()
	}
	return DefaultConfig()
}

func isAppDebug(ctx context.Context) (debug bool) {
	if ctx == nil {
		return false
	}
	defer func() {
		if recover() != nil {
			debug = false
		}
	}()
	return config.From(ctx).App.Debug
}
