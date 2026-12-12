package pagespeed_test

import (
	"net/http"
	"strings"
	"testing"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
)

func FuzzHTMLTransforms(f *testing.F) {
	seeds := []string{
		`<!DOCTYPE html><html><head><!-- c --><title>T</title></head><body><div style="color: red;"><a href="https://example.com/a">L</a></div><form method="get"><input type="text" disabled="true"/></form><script src="https://cdn.example.com/a.js"></script></body></html>`,
		`<!DOCTYPE html><html><head></head><body><div style="color:red;</style><script>alert(1)</script>">X</div><svg><rect style="fill:red;"/></svg></body></html>`,
		`<!DOCTYPE html><html><body><p>< <!-- x -->em>hi</em></p><pre/>  a   b  </pre><script/>var s="<!-- keep -->";</script></body></html>`,
		`</div a="><img src=https://example.test/a>"><!-- note --!><img src="a"alt="b"><input src="https://example.com/">`,
		`<style>a/**/.active{border:1px/*c*/solid;background:url(//cdn.example/a.png)}</style>`,
		"<script>function f(){return/*\n*/1;} // comment\u2028const x = /a\\/b/g;</script>",
		`<div a="`,
		`<!-- unclosed`,
		``,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	limits := pagespeed.NewLimits(64 * 1024)
	pipeline := pagespeed.DefaultPipeline().WithLimits(limits)

	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 64*1024 {
			return
		}
		if inlined, err := pagespeed.InlineCSSWithLimits(input, limits); err == nil && inlined != input {
			// Semantic invariant: generated <style> rules never contain </style or nested braces inside a declaration.
			if start := strings.Index(inlined, "\n<style>.page_speed_"); start >= 0 {
				rest := inlined[start+len("\n<style>"):]
				if body, _, ok := strings.Cut(rest, "</style>\n"); ok {
					if strings.Count(body, "{") != strings.Count(body, "}") {
						t.Fatalf("unbalanced braces in generated style block: %q", body)
					}
					if strings.Contains(strings.ToLower(body), "</style") {
						t.Fatalf("closing style tag leaked into generated style block: %q", body)
					}
				}
			}
		}
		_, _ = pagespeed.ElideAttributesWithLimits(input, limits)
		_, _ = pagespeed.InsertDNSPrefetchWithLimits(input, limits)
		if noComments, err := pagespeed.RemoveCommentsWithLimits(input, limits); err == nil {
			// Semantic invariant: removing comments must never introduce extra </script tags.
			if strings.Count(strings.ToLower(noComments), "</script") > strings.Count(strings.ToLower(input), "</script") {
				t.Fatalf("RemoveComments introduced new </script: in=%q out=%q", input, noComments)
			}
		}
		if trimmed, err := pagespeed.TrimURLsWithLimits(input, limits); err == nil {
			// Semantic invariant: default TrimURLs never reduces the count of explicit https:// URLs.
			if strings.Count(strings.ToLower(trimmed), "https://") < strings.Count(strings.ToLower(input), "https://") {
				t.Fatalf("default TrimURLs downgraded https:// URL: in=%q out=%q", input, trimmed)
			}
		}
		_, _ = pagespeed.RemoveQuotesWithLimits(input, limits)
		_, _ = pagespeed.CollapseWhitespaceWithLimits(input, limits)
		_, _ = pagespeed.DeferJavascriptWithLimits(input, limits)
		_, _ = pipeline.Run(input)

		// Invariant: newly injected dns-prefetch links never contain unsafe host characters or percent-zones.
		if prefetched, err := pagespeed.InsertDNSPrefetchWithLimits(input, limits); err == nil && prefetched != input {
			const marker = `<link rel="dns-prefetch" href="//`
			for line := range strings.SplitSeq(prefetched, "\n") {
				if rest, ok := strings.CutPrefix(line, marker); ok && !strings.Contains(input, marker+rest) {
					host, _, found := strings.Cut(rest, `">`)
					if !found || strings.ContainsAny(host, "\"'<> \t\r\n@%") {
						t.Fatalf("unsafe dns-prefetch link emitted: %q", line)
					}
				}
			}
		}
	})
}

func FuzzSkipAndResponseGuards(f *testing.F) {
	f.Add("/_debugbar/open", "_debugbar/*", "text/html; charset=utf-8", "public, max-age=60", "default-src 'self'")
	f.Add("/%5Fdebugbar/open", "*.pdf", "application/json", `private, ext="foo, public"`, "style-src-attr 'none'; style-src-elem 'unsafe-inline'")
	f.Add("/%FFinvalid", "a*a*a*z", "text/html", "no-transform", "script-src 'sha256-abc'")

	f.Fuzz(func(t *testing.T, path, pattern, contentType, cacheControl, csp string) {
		if len(path) > 4096 || len(pattern) > 4096 || len(csp) > 4096 {
			return
		}
		_ = pagespeed.ShouldSkipPath(path, []string{pattern})
		h := http.Header{
			"Content-Type":            {contentType},
			"Cache-Control":           {cacheControl},
			"Content-Security-Policy": {csp},
		}
		_ = pagespeed.IsHTMLEligible(http.StatusOK, h)
		_ = pagespeed.IsAPITransformEligible(http.StatusOK, h)
		_ = pagespeed.CSPAllowsInlineCSSHoist(h)
		_ = pagespeed.CacheControlHasDirective(cacheControl, "no-transform")
		_, _ = pagespeed.CacheControlDirectiveUint64(cacheControl, "max-age")
		_ = pagespeed.HasMetaCSPHashes(csp)
		_ = pagespeed.MetaCSPAllowsInlineCSSHoist(csp)
	})
}

func FuzzAPIHelpers(f *testing.F) {
	f.Add(`{"a": 1, "url": "https://example.com/a"}`, `"abc", W/"def"`, "gzip, br;q=0.5", "/api/users/42/posts/99")
	f.Add(`{ invalid`, `*, "other"`, "gzip;q=0, *", "/api/orders/550e8400-e29b-41d4-a716-446655440000")
	f.Add(`[1, 2, 3]`, `"a,*,b"`, "", "/api/items/01ARZ3NDEKTSV4RRFFQ69G5FAV")

	limits := pagespeed.NewLimits(64 * 1024)
	tagCfg := pagespeed.DefaultDynamicTaggingConfig()
	compCfg := pagespeed.DefaultCompressionConfig()

	f.Fuzz(func(t *testing.T, payload, ifNoneMatch, acceptEnc, reqPath string) {
		if len(payload) > 64*1024 || len(ifNoneMatch) > 4096 || len(reqPath) > 4096 {
			return
		}
		_, _ = pagespeed.MinifyJSONWithLimits(payload, limits)
		etag := pagespeed.ComputeETag([]byte(payload), pagespeed.ETagSHA256)
		_ = pagespeed.ETagMatches(ifNoneMatch, etag)
		_ = pagespeed.AcceptsGzip(acceptEnc)
		_, _ = pagespeed.CompressGzip([]byte(payload), compCfg)
		_ = pagespeed.GenerateDynamicTags(reqPath, tagCfg)
	})
}
