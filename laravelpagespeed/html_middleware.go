// Provenance: ported from src/Middleware/PageSpeed.php and HTML middleware
// classes in renatomarinho/laravel-page-speed v4.4.4 (MIT).

package laravelpagespeed

import (
	"cmp"
	"log/slog"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
	"go.laravel.com/web"
)

// InlineCSS extracts safe inline style="..." attributes into a <style> block
// before </head>.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\InlineCss.
type InlineCSS struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies [pagespeed.InlineCSSWithLimits] to eligible HTML responses.
func (m InlineCSS) Handle(r *web.Request, next web.Next) *web.Response {
	return applySingleHTMLTransform(r, next, m.Config, pagespeed.TransformInlineCSS)
}

// ElideAttributes removes method="get" on <form> elements and simplifies
// disabled/selected attributes inside HTML start tags.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ElideAttributes.
type ElideAttributes struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies [pagespeed.ElideAttributesWithLimits] to eligible HTML responses.
func (m ElideAttributes) Handle(r *web.Request, next web.Next) *web.Response {
	return applySingleHTMLTransform(r, next, m.Config, pagespeed.TransformElideAttributes)
}

// InsertDNSPrefetch injects <link rel="dns-prefetch"> tags for external
// resource hosts inside <head>.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\InsertDNSPrefetch.
type InsertDNSPrefetch struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies [pagespeed.InsertDNSPrefetchWithLimits] to eligible HTML responses.
func (m InsertDNSPrefetch) Handle(r *web.Request, next web.Next) *web.Response {
	return applySingleHTMLTransform(r, next, m.Config, pagespeed.TransformInsertDNSPrefetch)
}

// RemoveComments removes HTML, CSS, and JavaScript comments while preserving IE
// conditional comments and safe boundaries.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\RemoveComments.
type RemoveComments struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies [pagespeed.RemoveCommentsWithLimits] to eligible HTML responses.
func (m RemoveComments) Handle(r *web.Request, next web.Next) *web.Response {
	return applySingleHTMLTransform(r, next, m.Config, pagespeed.TransformRemoveComments)
}

// TrimURLs strips http: and https: prefixes from src, href, and action URLs.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\TrimUrls.
type TrimURLs struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies [pagespeed.TrimURLsWithLimits] to eligible HTML responses.
func (m TrimURLs) Handle(r *web.Request, next web.Next) *web.Response {
	return applySingleHTMLTransform(r, next, m.Config, pagespeed.TransformTrimURLs)
}

// RemoveQuotes strips /> on HTML5 void elements and safe double quotes on
// targeted attributes.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\RemoveQuotes.
type RemoveQuotes struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies [pagespeed.RemoveQuotesWithLimits] to eligible HTML responses.
func (m RemoveQuotes) Handle(r *web.Request, next web.Next) *web.Response {
	return applySingleHTMLTransform(r, next, m.Config, pagespeed.TransformRemoveQuotes)
}

// CollapseWhitespace strips comments and collapses redundant HTML whitespace
// while preserving pre, code, textarea, script, style, and attribute values.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\CollapseWhitespace.
type CollapseWhitespace struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies [pagespeed.CollapseWhitespaceWithLimits] to eligible HTML responses.
func (m CollapseWhitespace) Handle(r *web.Request, next web.Next) *web.Response {
	return applySingleHTMLTransform(r, next, m.Config, pagespeed.TransformCollapseWhitespace)
}

// DeferJavascript appends defer to external <script src="..."> start tags.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\DeferJavascript.
type DeferJavascript struct {
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and applies [pagespeed.DeferJavascriptWithLimits] to eligible HTML responses.
func (m DeferJavascript) Handle(r *web.Request, next web.Next) *web.Response {
	return applySingleHTMLTransform(r, next, m.Config, pagespeed.TransformDeferJavascript)
}

// PageSpeedPipeline runs a composite [pagespeed.Pipeline] in a single
// middleware pass (defaulting to [pagespeed.DefaultPipeline] when Pipeline is
// nil). When Pipeline carries custom [pagespeed.Limits], the stricter of the
// pipeline limit and [Config.MaxResponseBytes] is enforced.
type PageSpeedPipeline struct {
	// Pipeline specifies the ordered HTML transforms and optional custom limits.
	// When nil, [pagespeed.DefaultPipeline] is used.
	Pipeline *pagespeed.Pipeline
	// Config optionally overrides the application's registered [Config].
	Config *Config
}

// Handle runs next and executes every configured transform in Pipeline against
// eligible HTML responses.
func (m PageSpeedPipeline) Handle(r *web.Request, next web.Next) *web.Response {
	pipeline := pagespeed.DefaultPipeline()
	var customLimit *pagespeed.Limits
	if m.Pipeline != nil {
		pipeline = *m.Pipeline
		lim := pipeline.Limits()
		customLimit = &lim
	}
	return applyHTMLTransforms(r, next, m.Config, "PageSpeedPipeline", pipeline.Transforms(), customLimit, pipeline.MaxHTMLTokens())
}

func applySingleHTMLTransform(r *web.Request, next web.Next, override *Config, transform pagespeed.Transform) *web.Response {
	return applyHTMLTransforms(r, next, override, transform.String(), []pagespeed.Transform{transform}, nil, 0)
}

func applyHTMLTransforms(
	r *web.Request,
	next web.Next,
	override *Config,
	middlewareName string,
	transforms []pagespeed.Transform,
	customLimit *pagespeed.Limits,
	maxHTMLTokens int,
) *web.Response {
	ctx, flag := ensureSkipFlag(r.Context())
	req := r.WithContext(ctx)

	start := time.Now()
	res := next(req)
	if res == nil {
		return nil
	}

	cfg := resolveConfig(req, override)
	if !cfg.Enable || flag.skipped.Load() || pagespeed.ShouldSkipPath(req.URL.Path, cfg.Skip) {
		return res
	}

	// Streamed responses, files, downloads, proxies, and wrapped http.Handlers
	// have res.Body == nil in go.laravel.com/web; never touch or buffer them.
	if res.Body == nil {
		return res
	}

	effectiveMax := cfg.MaxResponseBytes
	if effectiveMax < 0 {
		effectiveMax = DefaultMaxResponseBytes
	}
	if customLimit != nil {
		if pipeMax := customLimit.EffectiveMax(); pipeMax < effectiveMax {
			effectiveMax = pipeMax
		}
	}
	if len(res.Body) > effectiveMax {
		return res
	}

	status := cmp.Or(res.Status, http.StatusOK)
	if !pagespeed.IsHTMLEligible(status, res.Header) {
		return res
	}
	if !utf8.Valid(res.Body) {
		return res
	}

	htmlStr := string(res.Body)
	if pagespeed.HasMetaCSPHashes(htmlStr) {
		return res
	}

	allowInlineCSS := pagespeed.CSPAllowsInlineCSSHoist(res.Header) &&
		pagespeed.MetaCSPAllowsInlineCSSHoist(htmlStr)

	limits := pagespeed.NewLimits(effectiveMax)
	current := htmlStr
	origLen := len(res.Body)
	ranAny := false

	for _, t := range transforms {
		if t == pagespeed.TransformInlineCSS && !allowInlineCSS {
			continue
		}
		var (
			updated string
			err     error
		)
		if maxHTMLTokens > 0 {
			updated, err = pagespeed.NewPipeline(t).
				WithLimits(limits).
				WithHTTPSDocument(req.IsSecure()).
				WithMaxHTMLTokens(maxHTMLTokens).
				Run(current)
		} else if t == pagespeed.TransformTrimURLs {
			updated, err = pagespeed.TrimURLsWithOptions(current, limits, pagespeed.TrimURLsOptions{
				AllowHTTPS: req.IsSecure(),
			})
		} else {
			updated, err = t.Apply(current, limits)
		}
		if err != nil {
			return res
		}
		current = updated
		ranAny = true
	}

	if !ranAny {
		return res
	}

	res.Body = []byte(current)
	if res.Header != nil && hasHeaderFold(res.Header, "Content-Length") {
		deleteHeaderFold(res.Header, "Content-Length")
		res.Header.Set("Content-Length", strconv.Itoa(len(res.Body)))
	}

	if isAppDebug(req) {
		elapsedMs := float64(time.Since(start).Microseconds()) / 1000.0
		logger := cfg.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.DebugContext(req, "LaravelPageSpeed optimization completed",
			"middleware", middlewareName,
			"original_size", pagespeed.FormatBytes(int64(origLen)),
			"final_size", pagespeed.FormatBytes(int64(len(res.Body))),
			"saved_bytes", origLen-len(res.Body),
			"duration_ms", elapsedMs,
		)
	}

	return res
}
