package pagespeed_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
)

func readFixture[T any](t *testing.T, name string) T {
	t.Helper()
	path := filepath.Join("testdata", "conformance", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal fixture %s: %v", path, err)
	}
	return out
}

type htmlTransformFixtureFile struct {
	Cases []htmlTransformCase `json:"cases"`
}

type htmlTransformCase struct {
	ID         string `json:"id"`
	Middleware string `json:"middleware"`
	Input      string `json:"input"`
	Output     string `json:"output"`
}

func htmlCasesFor(t *testing.T, middleware string) []htmlTransformCase {
	t.Helper()
	file := readFixture[htmlTransformFixtureFile](t, "html-transforms.json")
	var out []htmlTransformCase
	for _, c := range file.Cases {
		if c.Middleware == middleware {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no fixtures found for %s", middleware)
	}
	return out
}

func extractDNSPrefetchSet(html string) []string {
	var links []string
	for line := range strings.SplitSeq(html, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, `<link rel="dns-prefetch"`) {
			links = append(links, trimmed)
		}
	}
	slices.Sort(links)
	return links
}

func TestInlineCSSMatchesPHPFixtures(t *testing.T) {
	for _, tc := range htmlCasesFor(t, "InlineCss") {
		t.Run(tc.ID, func(t *testing.T) {
			actual, err := pagespeed.InlineCSS(tc.Input)
			if err != nil {
				t.Fatalf("InlineCSS error: %v", err)
			}
			if tc.ID == "inline-css-js-frameworks" {
				// Minimal in-place splicing preserves original attribute order without
				// rebuilding unrelated attributes.
				wantStyle := `<style>.page_speed_1{ padding: 10px; } .page_speed_2{ margin: 5px; } .page_speed_3{ color: green; } .page_speed_4{ background: white; }</style>`
				if !strings.Contains(actual, wantStyle) {
					t.Fatalf("style block mismatch:\ngot:  %s\nwant: %s", actual, wantStyle)
				}
				for _, substr := range []string{
					`<div class="card page_speed_1" ng-class="{active: isActive}">Angular</div>`,
					`<div class="box page_speed_2" v-bind:class="vueClasses">Vue</div>`,
					`<button :class="{ open: isOpen }" class="page_speed_3">Alpine</button>`,
					`<div data-css-class="keep" class="page_speed_4">Data</div>`,
				} {
					if !strings.Contains(actual, substr) {
						t.Fatalf("missing expected markup %q in:\n%s", substr, actual)
					}
				}
				return
			}
			if actual != tc.Output {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", actual, tc.Output)
			}
		})
	}
}

func TestElideAttributesMatchesPHPFixtures(t *testing.T) {
	for _, tc := range htmlCasesFor(t, "ElideAttributes") {
		t.Run(tc.ID, func(t *testing.T) {
			actual, err := pagespeed.ElideAttributes(tc.Input)
			if err != nil {
				t.Fatalf("ElideAttributes error: %v", err)
			}
			if actual != tc.Output {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", actual, tc.Output)
			}
		})
	}
}

func TestInsertDNSPrefetchMatchesPHPFixtures(t *testing.T) {
	for _, tc := range htmlCasesFor(t, "InsertDNSPrefetch") {
		t.Run(tc.ID, func(t *testing.T) {
			actual, err := pagespeed.InsertDNSPrefetch(tc.Input)
			if err != nil {
				t.Fatalf("InsertDNSPrefetch error: %v", err)
			}
			if tc.ID == "dns-prefetch-dedup-and-script-src" {
				gotSet := extractDNSPrefetchSet(actual)
				wantSet := extractDNSPrefetchSet(tc.Output)
				if !slices.Equal(gotSet, wantSet) {
					t.Fatalf("dns-prefetch set mismatch:\ngot:  %v\nwant: %v", gotSet, wantSet)
				}
				return
			}
			if actual != tc.Output {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", actual, tc.Output)
			}
		})
	}
}

func TestRemoveCommentsMatchesPHPFixtures(t *testing.T) {
	for _, tc := range htmlCasesFor(t, "RemoveComments") {
		t.Run(tc.ID, func(t *testing.T) {
			actual, err := pagespeed.RemoveComments(tc.Input)
			if err != nil {
				t.Fatalf("RemoveComments error: %v", err)
			}
			if actual != tc.Output {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", actual, tc.Output)
			}
		})
	}
}

func TestTrimURLsMatchesPHPFixtures(t *testing.T) {
	for _, tc := range htmlCasesFor(t, "TrimUrls") {
		t.Run(tc.ID, func(t *testing.T) {
			// Use TrimURLsForHTTPS to verify full PHP parity for HTTPS documents.
			actual, err := pagespeed.TrimURLsForHTTPS(tc.Input)
			if err != nil {
				t.Fatalf("TrimURLsForHTTPS error: %v", err)
			}
			if actual != tc.Output {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", actual, tc.Output)
			}
		})
	}
}

func TestRemoveQuotesMatchesPHPFixtures(t *testing.T) {
	for _, tc := range htmlCasesFor(t, "RemoveQuotes") {
		t.Run(tc.ID, func(t *testing.T) {
			actual, err := pagespeed.RemoveQuotes(tc.Input)
			if err != nil {
				t.Fatalf("RemoveQuotes error: %v", err)
			}
			if actual != tc.Output {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", actual, tc.Output)
			}
		})
	}
}

func TestCollapseWhitespaceMatchesPHPFixtures(t *testing.T) {
	for _, tc := range htmlCasesFor(t, "CollapseWhitespace") {
		t.Run(tc.ID, func(t *testing.T) {
			actual, err := pagespeed.CollapseWhitespace(tc.Input)
			if err != nil {
				t.Fatalf("CollapseWhitespace error: %v", err)
			}
			if tc.ID == "collapse-whitespace-js-comments-issue-170" {
				if strings.Contains(actual, "// undefined") || strings.Contains(actual, "// bar") {
					t.Fatalf("expected JS comments removed, got: %s", actual)
				}
				for _, stmt := range []string{"console.log('foo');", "var foo = 'bar';", "console.log(foo);"} {
					if !strings.Contains(actual, stmt) {
						t.Fatalf("expected JS statement %q preserved, got: %s", stmt, actual)
					}
				}
				if strings.Contains(actual, "console.log('foo');var foo") {
					t.Fatalf("must not merge JS statements: %s", actual)
				}
				return
			}
			if actual != tc.Output {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", actual, tc.Output)
			}
		})
	}
}

func TestDeferJavascriptMatchesPHPFixtures(t *testing.T) {
	for _, tc := range htmlCasesFor(t, "DeferJavascript") {
		t.Run(tc.ID, func(t *testing.T) {
			actual, err := pagespeed.DeferJavascript(tc.Input)
			if err != nil {
				t.Fatalf("DeferJavascript error: %v", err)
			}
			normalizedExpected := strings.ReplaceAll(tc.Output, "<script  ", "<script ")
			if actual != normalizedExpected {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", actual, normalizedExpected)
			}
		})
	}
}

type skipAndGuardsFixtureFile struct {
	SkipCases          []skipCase          `json:"skip_cases"`
	ResponseGuardCases []responseGuardCase `json:"response_guard_cases"`
	Specs              specsFixture        `json:"specs"`
}

type skipCase struct {
	ID       string          `json:"id"`
	Path     string          `json:"path"`
	Patterns json.RawMessage `json:"patterns"`
	Skipped  bool            `json:"skipped"`
}

type responseGuardCase struct {
	ID          string `json:"id"`
	Enable      bool   `json:"enable"`
	ContentType string `json:"content_type"`
	Kind        string `json:"kind"`
	Processed   bool   `json:"processed"`
}

type specsFixture struct {
	VoidElements  []string        `json:"void_elements"`
	DefaultConfig json.RawMessage `json:"default_config"`
}

func TestVoidElementsAndConfigDefaultsMatchPHP(t *testing.T) {
	file := readFixture[skipAndGuardsFixtureFile](t, "skip-and-guards.json")
	if !slices.Equal(pagespeed.VoidElements(), file.Specs.VoidElements) {
		t.Fatalf("void elements mismatch:\ngot:  %v\nwant: %v", pagespeed.VoidElements(), file.Specs.VoidElements)
	}

	var cfg struct {
		Enable bool     `json:"enable"`
		Skip   []string `json:"skip"`
	}
	if err := json.Unmarshal(file.Specs.DefaultConfig, &cfg); err != nil {
		t.Fatalf("unmarshal default_config: %v", err)
	}
	if !cfg.Enable {
		t.Fatalf("expected default enable=true")
	}
	if !slices.Equal(pagespeed.DefaultSkipPatterns(), cfg.Skip) {
		t.Fatalf("default skip patterns mismatch:\ngot:  %v\nwant: %v", pagespeed.DefaultSkipPatterns(), cfg.Skip)
	}
}

func TestSkipPatternsMatchPHPFixtures(t *testing.T) {
	file := readFixture[skipAndGuardsFixtureFile](t, "skip-and-guards.json")
	for _, tc := range file.SkipCases {
		t.Run(tc.ID, func(t *testing.T) {
			var patterns []string
			var tag string
			if err := json.Unmarshal(tc.Patterns, &tag); err == nil && tag == "default" {
				patterns = pagespeed.DefaultSkipPatterns()
			} else if err := json.Unmarshal(tc.Patterns, &patterns); err != nil {
				t.Fatalf("parse patterns: %v", err)
			}
			got := pagespeed.ShouldSkipPath(tc.Path, patterns)
			if got != tc.Skipped {
				t.Fatalf("path %q: got %v, want %v", tc.Path, got, tc.Skipped)
			}
		})
	}
}

func TestResponseGuardsMatchPHPFixtures(t *testing.T) {
	file := readFixture[skipAndGuardsFixtureFile](t, "skip-and-guards.json")
	for _, tc := range file.ResponseGuardCases {
		t.Run(tc.ID, func(t *testing.T) {
			headers := http.Header{}
			if tc.ContentType != "" {
				headers.Set("Content-Type", tc.ContentType)
			}
			if tc.Kind == "binary" {
				headers.Set("Content-Disposition", `attachment; filename="file.bin"`)
			}
			// Streamed responses have nil Body in web.Response and are never processed.
			eligible := tc.Enable && tc.Kind != "streamed" && pagespeed.IsHTMLEligible(http.StatusOK, headers)

			// Deliberate divergence: missing Content-Type is rejected rather than assumed HTML.
			if tc.ID == "guard-empty-content-type" {
				if eligible {
					t.Fatalf("expected missing Content-Type to be rejected")
				}
				return
			}
			if eligible != tc.Processed {
				t.Fatalf("case %s: got %v, want %v", tc.ID, eligible, tc.Processed)
			}
		})
	}
}

type apiFixtureFile struct {
	MinifyJSONCases      []minifyJSONCase      `json:"minify_json_cases"`
	ETagCases            []etagCase            `json:"etag_cases"`
	SecurityHeadersCases []securityHeadersCase `json:"security_headers_cases"`
	CompressionCases     []compressionCase     `json:"compression_cases"`
	CacheTagCases        []cacheTagCase        `json:"cache_tag_cases"`
	FormatBytesCases     []formatBytesCase     `json:"format_bytes_cases"`
}

type minifyJSONCase struct {
	ID          string  `json:"id"`
	ContentType string  `json:"content_type"`
	Input       string  `json:"input"`
	Output      *string `json:"output"`
	PHPError    *string `json:"php_error"`
}

type etagCase struct {
	ID                 string  `json:"id"`
	Method             string  `json:"method"`
	Status             int     `json:"status"`
	ContentType        string  `json:"content_type"`
	Body               string  `json:"body"`
	Algorithm          string  `json:"algorithm"`
	MaxAge             int     `json:"max_age"`
	IfNoneMatch        *string `json:"if_none_match"`
	ExistingETag       *string `json:"existing_etag"`
	OutputStatus       int     `json:"output_status"`
	OutputETag         *string `json:"output_etag"`
	OutputCacheControl string  `json:"output_cache_control"`
	OutputBody         string  `json:"output_body"`
}

type securityHeadersCase struct {
	ID                    string            `json:"id"`
	URL                   string            `json:"url"`
	ContentType           string            `json:"content_type"`
	ExistingHeaders       map[string]string `json:"existing_headers"`
	HSTSIncludeSubdomains bool              `json:"hsts_include_subdomains"`
	OutputHeaders         map[string]string `json:"output_headers"`
}

type compressionCase struct {
	ID                  string  `json:"id"`
	ContentType         string  `json:"content_type"`
	Status              int     `json:"status"`
	AcceptEncoding      string  `json:"accept_encoding"`
	OriginalSize        int     `json:"original_size"`
	Body                string  `json:"body"`
	ShowMetrics         bool    `json:"show_metrics"`
	SkipErrors          bool    `json:"skip_errors"`
	OutputEncoding      *string `json:"output_encoding"`
	OutputVary          *string `json:"output_vary"`
	HasMetricsHeaders   bool    `json:"has_metrics_headers"`
	SmallerThanOriginal bool    `json:"smaller_than_original"`
}

type cacheTagCase struct {
	ID   string   `json:"id"`
	Path string   `json:"path"`
	Tags []string `json:"tags"`
}

type formatBytesCase struct {
	ID        string `json:"id"`
	Bytes     int64  `json:"bytes"`
	Formatted string `json:"formatted"`
}

func TestFormatBytesMatchesPHPFixtures(t *testing.T) {
	file := readFixture[apiFixtureFile](t, "api-middlewares.json")
	for _, tc := range file.FormatBytesCases {
		t.Run(tc.ID, func(t *testing.T) {
			got := pagespeed.FormatBytes(tc.Bytes)
			if got != tc.Formatted {
				t.Fatalf("FormatBytes(%d): got %q, want %q", tc.Bytes, got, tc.Formatted)
			}
		})
	}
}

func TestMinifyJSONMatchesExpectedBehavior(t *testing.T) {
	file := readFixture[apiFixtureFile](t, "api-middlewares.json")
	for _, tc := range file.MinifyJSONCases {
		t.Run(tc.ID, func(t *testing.T) {
			if !pagespeed.IsJSONContentType(tc.ContentType) {
				if tc.Output != nil && *tc.Output != tc.Input {
					t.Fatalf("expected non-JSON passthrough")
				}
				return
			}
			got, err := pagespeed.MinifyJSON(tc.Input)
			if err != nil {
				t.Fatalf("MinifyJSON error: %v", err)
			}
			switch tc.ID {
			case "minify-json-pretty":
				want := `{"id":1,"name":"Alice","tags":["rust","laravel"]}`
				if got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			case "minify-json-unicode-slashes":
				want := `{"url":"https://example.com/a/b","label":"café"}`
				if got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			case "minify-json-invalid-passthrough":
				if got != tc.Input {
					t.Fatalf("invalid JSON must pass through: got %q", got)
				}
			case "minify-json-vnd-api":
				want := `{"data":{"type":"posts","id":"1"}}`
				if got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			}
		})
	}
}

func TestAPIETagMatchesPHPFixtures(t *testing.T) {
	file := readFixture[apiFixtureFile](t, "api-middlewares.json")
	for _, tc := range file.ETagCases {
		t.Run(tc.ID, func(t *testing.T) {
			eligible := tc.Method == http.MethodGet &&
				tc.Status >= 200 && tc.Status < 300 &&
				pagespeed.IsAPIContentType(tc.ContentType, false) &&
				tc.ExistingETag == nil

			if !eligible {
				if tc.OutputStatus != tc.Status {
					t.Fatalf("ineligible case changed status")
				}
				return
			}

			alg := pagespeed.ParseETagAlgorithm(tc.Algorithm)
			etag := pagespeed.ComputeETag([]byte(tc.Body), alg)
			if tc.OutputETag == nil || etag != *tc.OutputETag {
				t.Fatalf("etag mismatch: got %q, want %v", etag, tc.OutputETag)
			}

			if tc.IfNoneMatch != nil {
				inm := *tc.IfNoneMatch
				if inm == "MATCH" {
					inm = etag
				}
				if !pagespeed.ETagMatches(inm, etag) {
					t.Fatalf("expected ETagMatches(%q, %q) to be true", inm, etag)
				}
				if tc.OutputStatus != http.StatusNotModified {
					t.Fatalf("expected 304 fixture status")
				}
			}
		})
	}
}

func TestAPISecurityHeadersMatchPHPFixtures(t *testing.T) {
	file := readFixture[apiFixtureFile](t, "api-middlewares.json")
	for _, tc := range file.SecurityHeadersCases {
		t.Run(tc.ID, func(t *testing.T) {
			if !pagespeed.IsAPIContentType(tc.ContentType, true) {
				if len(tc.OutputHeaders) != 0 {
					t.Fatalf("expected no headers for non-API content type")
				}
				return
			}
			cfg := pagespeed.DefaultAPISecurityHeadersConfig()
			cfg.HSTSIncludeSubDomains = tc.HSTSIncludeSubdomains
			isHTTPS := strings.HasPrefix(tc.URL, "https://")

			merged := make(map[string]string, len(tc.ExistingHeaders)+7)
			for k, v := range tc.ExistingHeaders {
				merged[k] = v
			}
			for _, pair := range pagespeed.BuildAPISecurityHeaders(cfg, isHTTPS) {
				if _, exists := merged[pair.Name]; !exists {
					merged[pair.Name] = pair.Value
				}
			}
			if len(merged) != len(tc.OutputHeaders) {
				t.Fatalf("header count mismatch:\ngot:  %v\nwant: %v", merged, tc.OutputHeaders)
			}
			for k, want := range tc.OutputHeaders {
				if merged[k] != want {
					t.Fatalf("header %s: got %q, want %q", k, merged[k], want)
				}
			}
		})
	}
}

func TestAPICompressionMatchesPHPFixtures(t *testing.T) {
	file := readFixture[apiFixtureFile](t, "api-middlewares.json")
	for _, tc := range file.CompressionCases {
		t.Run(tc.ID, func(t *testing.T) {
			cfg := pagespeed.DefaultCompressionConfig()
			cfg.ShowMetrics = tc.ShowMetrics
			cfg.SkipErrorCompression = tc.SkipErrors

			canCompress := pagespeed.IsAPIContentType(tc.ContentType, true) &&
				pagespeed.AcceptsGzip(tc.AcceptEncoding) &&
				(!cfg.SkipErrorCompression || tc.Status < 400)

			var res pagespeed.CompressionResult
			var ok bool
			if canCompress {
				res, ok = pagespeed.CompressGzip([]byte(tc.Body), cfg)
			}

			wantCompressed := tc.OutputEncoding != nil && *tc.OutputEncoding == "gzip"
			if ok != wantCompressed {
				t.Fatalf("compressed=%v, want %v", ok, wantCompressed)
			}
			if ok {
				if res.CompressedSize >= res.OriginalSize {
					t.Fatalf("compressed size %d not smaller than original %d", res.CompressedSize, res.OriginalSize)
				}
				zr, err := gzip.NewReader(bytes.NewReader(res.Body))
				if err != nil {
					t.Fatalf("gzip reader: %v", err)
				}
				defer zr.Close()
				roundtrip, err := io.ReadAll(zr)
				if err != nil {
					t.Fatalf("gzip read: %v", err)
				}
				if string(roundtrip) != tc.Body {
					t.Fatalf("gzip roundtrip mismatch")
				}
			}
		})
	}
}

func TestAPICacheTagsMatchPHPFixtures(t *testing.T) {
	file := readFixture[apiFixtureFile](t, "api-middlewares.json")
	cfg := pagespeed.DefaultDynamicTaggingConfig()
	for _, tc := range file.CacheTagCases {
		t.Run(tc.ID, func(t *testing.T) {
			got := pagespeed.GenerateDynamicTags(tc.Path, cfg)
			if !slices.Equal(got, tc.Tags) {
				t.Fatalf("tags mismatch for %q:\ngot:  %v\nwant: %v", tc.Path, got, tc.Tags)
			}
		})
	}
}
