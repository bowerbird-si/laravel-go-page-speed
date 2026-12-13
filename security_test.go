package pagespeed_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
	"golang.org/x/net/html"
)

func TestHTMLTokenBudgetRejectsTagDenseInput(t *testing.T) {
	atLimit := "<html>" + strings.Repeat("<b>", pagespeed.DefaultMaxHTMLTokens-2) + "</html>"
	overLimit := atLimit + "<b>"
	if err := pagespeed.DefaultLimits().CheckLen(len(overLimit)); err != nil {
		t.Fatalf("test input must be within the byte limit: %v", err)
	}

	// Default limits preserve v0.1.0 behavior (no token cap unless configured).
	if got, err := pagespeed.CollapseWhitespace(overLimit); err != nil || got != overLimit {
		t.Fatalf("default limits must preserve v0.1.0 acceptance: returned %d bytes, err = %v", len(got), err)
	}

	limits := pagespeed.DefaultLimits().WithMaxHTMLTokens(pagespeed.DefaultMaxHTMLTokens)
	if got, err := pagespeed.CollapseWhitespaceWithLimits(atLimit, limits); err != nil || got != atLimit {
		t.Fatalf("transform at the token boundary returned %d bytes, err = %v", len(got), err)
	}
	if got, err := pagespeed.CollapseWhitespaceWithLimits(overLimit, limits); !errors.Is(err, pagespeed.ErrTooManyHTMLTokens) || got != "" {
		t.Fatalf("transform over the token budget returned %d bytes, err = %v", len(got), err)
	}
}

func TestMetaCSPDetectionBeyondHTMLTokenBudget(t *testing.T) {
	input := strings.Repeat("<b>", pagespeed.DefaultMaxHTMLTokens) +
		`<META http-equiv="Content-Security-Policy" content="style-src 'sha256-test'">`
	if !pagespeed.HasMetaCSPHashes(input) || pagespeed.MetaCSPAllowsInlineCSSHoist(input) {
		t.Fatal("meta CSP after the transform token budget must still be detected")
	}
}

func TestScannerTagDenseAllocations(t *testing.T) {
	// Measure allocations on a 64 KiB tag-dense HTML document (21,845 <b> tokens)
	// both uncapped and with a strict MaxHTMLTokens budget.
	const tagCount = 21845
	doc := "<html>" + strings.Repeat("<b>", tagCount) + "</html>"

	uncapped := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := pagespeed.CollapseWhitespace(doc); err != nil {
				b.Fatalf("uncapped scan failed: %v", err)
			}
		}
	})
	cappedLimits := pagespeed.DefaultLimits().WithMaxHTMLTokens(1024)
	capped := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := pagespeed.CollapseWhitespaceWithLimits(doc, cappedLimits); !errors.Is(err, pagespeed.ErrTooManyHTMLTokens) {
				b.Fatalf("capped scan returned %v, want ErrTooManyHTMLTokens", err)
			}
		}
	})

	uncappedBytes := uncapped.AllocedBytesPerOp()
	cappedBytes := capped.AllocedBytesPerOp()
	t.Logf("tag-dense 64 KiB (%d tokens): uncapped=%d B/op (%d allocs/op), capped(1024)=%d B/op (%d allocs/op)",
		tagCount, uncappedBytes, uncapped.AllocsPerOp(), cappedBytes, capped.AllocsPerOp())

	if uncappedBytes == 0 || cappedBytes == 0 {
		t.Fatalf("expected non-zero measured allocations: uncapped=%d capped=%d", uncappedBytes, cappedBytes)
	}
	if cappedBytes >= uncappedBytes/4 {
		t.Fatalf("token cap did not materially reduce allocations: capped=%d B/op vs uncapped=%d B/op", cappedBytes, uncappedBytes)
	}
}

func TestSizeLimitRejectsOversizedInputs(t *testing.T) {
	limits := pagespeed.NewLimits(64)
	large := "<!DOCTYPE html><html><body>" + strings.Repeat("a", 100) + "</body></html>"

	for name, fn := range map[string]func(string, pagespeed.Limits) (string, error){
		"InlineCSS":          pagespeed.InlineCSSWithLimits,
		"ElideAttributes":    pagespeed.ElideAttributesWithLimits,
		"InsertDNSPrefetch":  pagespeed.InsertDNSPrefetchWithLimits,
		"RemoveComments":     pagespeed.RemoveCommentsWithLimits,
		"TrimURLs":           pagespeed.TrimURLsWithLimits,
		"RemoveQuotes":       pagespeed.RemoveQuotesWithLimits,
		"CollapseWhitespace": pagespeed.CollapseWhitespaceWithLimits,
		"DeferJavascript":    pagespeed.DeferJavascriptWithLimits,
		"MinifyJSON":         pagespeed.MinifyJSONWithLimits,
	} {
		_, err := fn(large, limits)
		if !errors.Is(err, pagespeed.ErrInputTooLarge) {
			t.Fatalf("%s: expected ErrInputTooLarge, got %v", name, err)
		}
		var sizeErr *pagespeed.InputTooLargeError
		if !errors.As(err, &sizeErr) || sizeErr.Max != 64 || sizeErr.Actual != len(large) {
			t.Fatalf("%s: unexpected InputTooLargeError: %#v", name, sizeErr)
		}
	}

	if _, err := pagespeed.DefaultPipeline().WithLimits(limits).Run(large); !errors.Is(err, pagespeed.ErrInputTooLarge) {
		t.Fatalf("Pipeline: expected ErrInputTooLarge, got %v", err)
	}
}

func TestInlineCSSGuardsValuesClassesForeignSubtreesAndHead(t *testing.T) {
	// Missing </head> leaves document unchanged.
	noHead := `<div style="color: red;">Hi</div>`
	gotNoHead, err := pagespeed.InlineCSS(noHead)
	if err != nil || gotNoHead != noHead {
		t.Fatalf("missing </head>: got (%q, %v), want %q", gotNoHead, err, noHead)
	}

	// Unsafe style values remain inline instead of being hoisted into <style>,
	// including bad-URL quote recovery and braces inside quoted strings.
	guarded := `<!DOCTYPE html><html><head></head><body>` +
		`<div style="color:red;</style><p>x</p>">A</div>` +
		`<div style="color:red}body{color:blue">B</div>` +
		`<div style="@import url(https://example.test/x.css)">C</div>` +
		`<div style="color:red; /* unterminated">D</div>` +
		`<div style="font-family:&quot;Fira&quot;">E</div>` +
		`<div style="content:'\7d'">F</div>` +
		`<div style="background: url(x'y)}body{color:red;">G</div>` +
		`<div style="content:'}body{color:red'">H</div>` +
		`<div style="color: blue;">Safe</div>` +
		`</body></html>`
	out, err := pagespeed.InlineCSS(guarded)
	if err != nil {
		t.Fatalf("InlineCSS: %v", err)
	}
	for _, keep := range []string{
		`style="color:red;</style><p>x</p>"`,
		`style="color:red}body{color:blue"`,
		`style="@import url(https://example.test/x.css)"`,
		`style="color:red; /* unterminated"`,
		`style="font-family:&quot;Fira&quot;"`,
		`style="content:'\7d'"`,
		`style="background: url(x'y)}body{color:red;"`,
		`style="content:'}body{color:red'"`,
		`<style>.page_speed_1{ color: blue; }</style>`,
		`<div class="page_speed_1">Safe</div>`,
	} {
		if !strings.Contains(out, keep) {
			t.Fatalf("expected %q in:\n%s", keep, out)
		}
	}

	// Core InlineCSS also honours document <meta http-equiv="Content-Security-Policy">.
	metaSplit := `<!DOCTYPE html><html><head><meta http-equiv="Content-Security-Policy" content="style-src-attr 'none'; style-src-elem 'unsafe-inline'"></head><body><div style="color: red;">X</div></body></html>`
	if gotMeta, err := pagespeed.InlineCSS(metaSplit); err != nil || gotMeta != metaSplit {
		t.Fatalf("core InlineCSS must respect meta CSP split: got (%q, %v)", gotMeta, err)
	}

	// Existing page_speed_1 token must not collide with generated IDs.
	collision := `<!DOCTYPE html><html><head></head><body><p class="page_speed_1" style="margin: 0;">X</p></body></html>`
	outCol, err := pagespeed.InlineCSS(collision)
	if err != nil {
		t.Fatalf("InlineCSS collision: %v", err)
	}
	if !strings.Contains(outCol, `.page_speed_2{ margin: 0; }`) ||
		!strings.Contains(outCol, `class="page_speed_1 page_speed_2"`) {
		t.Fatalf("unexpected collision output: %s", outCol)
	}

	// Single-quoted, unquoted, duplicate class/style, CSS string newline, unquoted attr before />, and SVG foreign subtree.
	quoteStyles := "<!DOCTYPE html><html><head></head><body>" +
		`<div class='alpha' style="color: green;">Single</div>` +
		`<div class=beta style="color: green;">Unquoted</div>` +
		`<div class="first" class="ignored" style="color: green;">Dup</div>` +
		`<div style="color: green;" style="color: purple;">DupStyle</div>` +
		"<div style=\"content:'a\nb'\">BadStr</div>" +
		`<img class="pic" src=/img style="color: green;"/>` +
		`<svg><rect style="fill: red;"/></svg>` +
		`</body></html>`
	outQS, err := pagespeed.InlineCSS(quoteStyles)
	if err != nil {
		t.Fatalf("InlineCSS quoteStyles: %v", err)
	}
	for _, want := range []string{
		`<div class='alpha page_speed_1'>Single</div>`,
		`<div class="beta page_speed_1">Unquoted</div>`,
		`<div class="first page_speed_1" class="ignored">Dup</div>`,
		`<div style="color: green;" style="color: purple;">DupStyle</div>`,
		"<div style=\"content:'a\nb'\">BadStr</div>",
		`<img class="pic page_speed_1" src=/img />`,
		`<svg><rect style="fill: red;"/></svg>`,
	} {
		if !strings.Contains(outQS, want) {
			t.Fatalf("expected %q in:\n%s", want, outQS)
		}
	}
}

func TestHTML5ScannerAlignmentProtectsRawtextEndTagsAndAttributes(t *testing.T) {
	// Leading '=' in attribute name is part of the name (=style), never promoted to style.
	leadingEq := `<!DOCTYPE html><html><head></head><body><div =style="color: red;">X</div></body></html>`
	if out, err := pagespeed.InlineCSS(leadingEq); err != nil || out != leadingEq {
		t.Fatalf("leading = attribute: got (%q, %v)", out, err)
	}

	// Self-closing rawtext <script/> and <iframe> rawtext are not scanned as normal markup.
	rawtext := `<!DOCTYPE html><html><head></head><body>` +
		`<script/>var s = "<!-- keep -->";</script>` +
		`<iframe src="/a"><a href="https://example.test/x">fallback</a></iframe>` +
		`</body></html>`
	outRaw, err := pagespeed.DefaultPipeline().Run(rawtext)
	if err != nil {
		t.Fatalf("pipeline rawtext: %v", err)
	}
	if !strings.Contains(outRaw, `var s = "<!-- keep -->";`) {
		t.Fatalf("script rawtext damaged: %s", outRaw)
	}
	if !strings.Contains(outRaw, `<a href="https://example.test/x">fallback</a>`) {
		t.Fatalf("iframe rawtext damaged: %s", outRaw)
	}

	// Quoted '>' inside an end-tag attribute must not expose inert content as a start tag.
	endTagAttr := `<!DOCTYPE html><html><body></div a="><img src=https://example.test/a>"></body></html>`
	if out, err := pagespeed.TrimURLs(endTagAttr); err != nil || out != endTagAttr {
		t.Fatalf("end-tag attr: got (%q, %v)", out, err)
	}

	// Unquoted attribute value keeps its trailing '/' (not treated as self-closing).
	unquotedSlash := `<!DOCTYPE html><html><body><img src=https://example.test/img/></body></html>`
	if out, err := pagespeed.RemoveQuotes(unquotedSlash); err != nil || out != unquotedSlash {
		t.Fatalf("unquoted slash: got (%q, %v)", out, err)
	}

	// HTML5 '--!>' bang-closed comment closes at '--!>' without swallowing following markup.
	bangComment := `<!DOCTYPE html><html><body><!-- note --!><p>Visible</p></body></html>`
	wantBang := `<!DOCTYPE html><html><body><p>Visible</p></body></html>`
	if out, err := pagespeed.RemoveComments(bangComment); err != nil || out != wantBang {
		t.Fatalf("bang comment: got (%q, %v), want %q", out, err, wantBang)
	}

	// HTML5 '<pre/>' opens a <pre> element and preserves inner whitespace.
	preSelfClose := "<!DOCTYPE html><html><body><pre/>  keep   spaces\n</pre></body></html>"
	outPre, err := pagespeed.CollapseWhitespace(preSelfClose)
	if err != nil {
		t.Fatalf("pre self-close: %v", err)
	}
	if !strings.Contains(outPre, "<pre/>  keep   spaces\n</pre>") {
		t.Fatalf("<pre/> whitespace not preserved: %q", outPre)
	}
}

func TestInsertDNSPrefetchRejectsMalformedAndUserinfoURLs(t *testing.T) {
	doc := `<!DOCTYPE html><html><head lang="en"></head><body>` +
		`<a href="https://user:pass@secret.example.com/a">Userinfo</a>` +
		`<a href='https://bad.example" data-x="1/x'>Bad</a>` +
		`<a href="https://[::1%25%22%3E%3Cscript%3E]/x">IPv6ZoneInjection</a>` +
		`<a href="https://[fe80::1%25eth0]/x">IPv6Zone</a>` +
		`<a href="https://[2001:db8::1]/x">IPv6Clean</a>` +
		`<a href="https://valid.example.com/page">Good</a>` +
		`<!-- <a href="https://commented.example.com/x">Commented</a> -->` +
		`</body></html>`
	out, err := pagespeed.InsertDNSPrefetch(doc)
	if err != nil {
		t.Fatalf("InsertDNSPrefetch: %v", err)
	}
	if !strings.Contains(out, "<head lang=\"en\">\n<link rel=\"dns-prefetch\" href=\"//[2001:db8::1]\">\n<link rel=\"dns-prefetch\" href=\"//valid.example.com\">") {
		t.Fatalf("expected clean IPv6 and valid host injected after <head lang=\"en\">: %s", out)
	}
	for _, forbidden := range []string{`href="//secret.example.com"`, `href="//bad.example`, `href="//commented.example.com"`, `<script>`, `href="//[fe80::1`, `href="//[::1`} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("forbidden host/markup leaked (%s): %s", forbidden, out)
		}
	}

	// Verify parsed DOM has exactly two <link> elements inside <head> with only rel & href attributes.
	parsed, err := html.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatalf("html.Parse: %v", err)
	}
	var links []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "link" {
			links = append(links, n)
		}
		if n.Type == html.ElementNode && n.Data == "script" {
			t.Fatalf("unexpected <script> element parsed in output: %s", out)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(parsed)
	if len(links) != 2 {
		t.Fatalf("expected 2 <link> elements, got %d", len(links))
	}
	for _, link := range links {
		if len(link.Attr) != 2 || link.Attr[0].Key != "rel" || link.Attr[1].Key != "href" {
			t.Fatalf("unexpected <link> attributes: %+v", link.Attr)
		}
	}
}

func TestRemoveCommentsPreservesMarkupCSSTokensAndJSASI(t *testing.T) {
	// Inert '<', '<!', '&' followed by comment must not fuse into HTML markup or entity.
	htmlFuse := `<!DOCTYPE html><html><body><p>< <!-- comment -->em>hi</em></p>` +
		`<p><!<!-- x -->--</p><p>&<!-- x -->lt;</p></body></html>`
	outFuse, err := pagespeed.RemoveComments(htmlFuse)
	if err != nil {
		t.Fatalf("RemoveComments fuse: %v", err)
	}
	if strings.Contains(outFuse, `<em>hi`) || strings.Contains(outFuse, `&lt;`) {
		t.Fatalf("comment removal fused inert markup: %s", outFuse)
	}

	// CSS url(//...), strings, adjacent tokens, and compound selectors stay intact.
	cssHTML := `<!DOCTYPE html><html><head><style>` +
		`a/**/.active { background: url(//cdn.example.com/a.png); content: "/* keep */ // keep"; border: 1px/*c*/solid/*c*/#000; }` +
		`/* remove me */` +
		`</style></head><body></body></html>`
	outCSS, err := pagespeed.RemoveComments(cssHTML)
	if err != nil {
		t.Fatalf("RemoveComments css: %v", err)
	}
	for _, want := range []string{
		`a/**/.active`,
		`url(//cdn.example.com/a.png)`,
		`"/* keep */ // keep"`,
		`border: 1px/*c*/solid/*c*/#000;`,
	} {
		if !strings.Contains(outCSS, want) {
			t.Fatalf("expected %q in CSS output: %s", want, outCSS)
		}
	}
	if strings.Contains(outCSS, "remove me") {
		t.Fatalf("expected CSS comment removed: %s", outCSS)
	}

	// JS ASI line terminators (\n, U+2028), template expressions, non-JS script preservation, and </script> splice safety.
	jsHTML := "<!DOCTYPE html><html><body>" +
		"<script>function f(){return/*\n*/1;} function g(){return/*c*/x;} var a = `t ${1 /* inner */} // keep`; // note\u2028const z = 1;</script>" +
		`<script type="application/ld+json">{"comment":"/* keep */ // keep"}</script>` +
		`</body></html>`
	outJS, err := pagespeed.RemoveComments(jsHTML)
	if err != nil {
		t.Fatalf("RemoveComments js: %v", err)
	}
	for _, want := range []string{
		"return\n1;",
		"return x;",
		"`t ${1 } // keep`",
		"\u2028const z = 1;",
		`{"comment":"/* keep */ // keep"}`,
	} {
		if !strings.Contains(outJS, want) {
			t.Fatalf("expected %q in JS output: %q", want, outJS)
		}
	}

	scriptSplice := `<script>var s = '<'/*c*/+'/script>'; var t = < /* c */ /script>;</script>`
	outSplice, err := pagespeed.RemoveComments(scriptSplice)
	if err != nil {
		t.Fatalf("RemoveComments splice: %v", err)
	}
	if strings.Count(outSplice, "</script>") != 1 {
		t.Fatalf("comment removal created extra </script>: %s", outSplice)
	}

	// Unicode JS identifiers (ID_Start, Other_ID_Start ℘, Letter_Number Ⅰ, Other_ID_Continue ·)
	// must stay separated across stripped block comments in both RemoveComments and CollapseWhitespace.
	unicodeJS := `<!DOCTYPE html><html><body><script>var π = 3; var t1 = typeof/**/π; var t2 = typeof/**/℘; var t3 = typeof/**/Ⅰ;</script></body></html>`
	for name, fn := range map[string]func(string) (string, error){
		"RemoveComments":     pagespeed.RemoveComments,
		"CollapseWhitespace": pagespeed.CollapseWhitespace,
	} {
		outUni, err := fn(unicodeJS)
		if err != nil {
			t.Fatalf("%s unicode JS: %v", name, err)
		}
		for _, want := range []string{"typeof π;", "typeof ℘;", "typeof Ⅰ;"} {
			if !strings.Contains(outUni, want) {
				t.Fatalf("%s fused Unicode JS identifier (%q): %q", name, want, outUni)
			}
		}
	}

	// Foreign <svg> CDATA and <script> HTML escape-state transitions must preserve exact parsed DOM.
	countElements := func(doc string, tag string) int {
		root, err := html.Parse(strings.NewReader(doc))
		if err != nil {
			t.Fatalf("html.Parse: %v", err)
		}
		count := 0
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && n.Data == tag {
				count++
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(root)
		return count
	}

	svgCDATA := `<!DOCTYPE html><html><body><svg><![CDATA[ ]<!-- x -->]> <marker-el>inert</marker-el> ]]></svg><svg><script><![CDATA[/* keep svg script */ var a = 1;]]></script><style><![CDATA[/* keep svg style */]]></style></svg></body></html>`
	for name, fn := range map[string]func(string) (string, error){
		"RemoveComments":     pagespeed.RemoveComments,
		"CollapseWhitespace": pagespeed.CollapseWhitespace,
	} {
		outSVG, err := fn(svgCDATA)
		if err != nil {
			t.Fatalf("%s svg CDATA: %v", name, err)
		}
		if countElements(outSVG, "marker-el") != countElements(svgCDATA, "marker-el") {
			t.Fatalf("%s changed SVG CDATA parsing boundary:\nin:  %s\nout: %s", name, svgCDATA, outSVG)
		}
		if !strings.Contains(outSVG, "/* keep svg script */") || !strings.Contains(outSVG, "/* keep svg style */") {
			t.Fatalf("%s altered foreign SVG rawtext content: %s", name, outSVG)
		}
	}

	scriptEscape := "<!DOCTYPE html><html><body><script>// <!--\nvar a = \"<script></script><marker-el>inert</marker-el>\";\n// -->\n</script></body></html>"
	for name, fn := range map[string]func(string) (string, error){
		"RemoveComments":     pagespeed.RemoveComments,
		"CollapseWhitespace": pagespeed.CollapseWhitespace,
	} {
		outEsc, err := fn(scriptEscape)
		if err != nil {
			t.Fatalf("%s script escape: %v", name, err)
		}
		if countElements(outEsc, "marker-el") != countElements(scriptEscape, "marker-el") {
			t.Fatalf("%s changed script escape-state boundary:\nin:  %s\nout: %s", name, scriptEscape, outEsc)
		}
	}
}

func TestCollapseWhitespacePreservesFormattedAndRawtextElements(t *testing.T) {
	html := "<!DOCTYPE html><html><body>" +
		"<p>literal-marker-0</p>" +
		"<pre>  keep   spaces\n  and lines</pre>" +
		"<textarea>  keep\n  textarea  </textarea>" +
		"<xmp>  keep <tags>  </xmp>" +
		"<script>\nconst a = 1\nconst b = 2\nreturn/*\n*/3\n</script>" +
		"<style>\n.a { content: \"a   b\"; border: 1px/*c*/solid; }\n</style>" +
		"</body></html>"
	out, err := pagespeed.CollapseWhitespace(html)
	if err != nil {
		t.Fatalf("CollapseWhitespace: %v", err)
	}
	for _, want := range []string{
		"<p>literal-marker-0</p>",
		"<pre>  keep   spaces\n  and lines</pre>",
		"<textarea>  keep\n  textarea  </textarea>",
		"<xmp>  keep <tags>  </xmp>",
		"const a = 1\nconst b = 2\nreturn\n3",
		`content: "a   b"; border: 1px/*c*/solid;`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in:\n%s", want, out)
		}
	}
}

func TestElideTrimQuotesAndDeferStayWithinHTMLStartTags(t *testing.T) {
	elideIn := `<!DOCTYPE html><html><body>` +
		`<p> method="get" disabled=true selected=1</p>` +
		`<div method="get"></div>` +
		`<form method="get"><input disabled="foo bar"></form>` +
		`<form method="get" method="post"></form>` +
		`<script>var s = ' method="get" disabled=true';</script>` +
		`</body></html>`
	elideOut, err := pagespeed.ElideAttributes(elideIn)
	if err != nil {
		t.Fatalf("ElideAttributes: %v", err)
	}
	for _, want := range []string{
		`<p> method="get" disabled=true selected=1</p>`,
		`<div method="get"></div>`,
		`<form><input disabled></form>`,
		`<form method="get" method="post"></form>`,
		`var s = ' method="get" disabled=true';`,
	} {
		if !strings.Contains(elideOut, want) {
			t.Fatalf("ElideAttributes expected %q in %s", want, elideOut)
		}
	}

	// Default TrimURLs preserves explicit https:// URLs so HTTP documents are never downgraded,
	// while trimming http:// URLs. TrimURLsForHTTPS trims https:// unless a non-HTTPS <base href> exists.
	trimIn := `<!DOCTYPE html><html><body>` +
		`<img data-src="https://keep.example/a.png" src="https://https.example/a.png">` +
		`<img src="http://http.example/b.png">` +
		`<form action="https://secure.example/login"></form>` +
		`<a href="http:not-protocol-relative">X</a>` +
		`<p>href="http://text.example/a"</p>` +
		`</body></html>`
	trimDefaultOut, err := pagespeed.TrimURLs(trimIn)
	if err != nil {
		t.Fatalf("TrimURLs default: %v", err)
	}
	for _, want := range []string{
		`data-src="https://keep.example/a.png"`,
		`src="https://https.example/a.png"`,
		`src="//http.example/b.png"`,
		`action="https://secure.example/login"`,
		`href="http:not-protocol-relative"`,
		`<p>href="http://text.example/a"</p>`,
	} {
		if !strings.Contains(trimDefaultOut, want) {
			t.Fatalf("TrimURLs default expected %q in %s", want, trimDefaultOut)
		}
	}
	trimHTTPSOut, err := pagespeed.TrimURLsForHTTPS(trimIn)
	if err != nil {
		t.Fatalf("TrimURLsForHTTPS: %v", err)
	}
	for _, want := range []string{
		`data-src="https://keep.example/a.png"`,
		`src="//https.example/a.png"`,
		`src="//http.example/b.png"`,
		`action="//secure.example/login"`,
	} {
		if !strings.Contains(trimHTTPSOut, want) {
			t.Fatalf("TrimURLsForHTTPS expected %q in %s", want, trimHTTPSOut)
		}
	}
	for _, baseDoc := range []string{
		`<!DOCTYPE html><html><head><base href="http://legacy.example/"></head><body><form action="https://secure.example/pay"></form></body></html>`,
		`<!DOCTYPE html><html><head><base href="&#x68;ttp://legacy.example/"></head><body><form action="https://secure.example/pay"></form></body></html>`,
		`<!DOCTYPE html><html><head><base href="https://same.example/"></head><body><form action="https://secure.example/pay"></form></body></html>`,
	} {
		if gotBase, err := pagespeed.TrimURLsForHTTPS(baseDoc); err != nil || !strings.Contains(gotBase, `action="https://secure.example/pay"`) {
			t.Fatalf("<base href> must preserve https:// URLs: got (%q, %v)", gotBase, err)
		}
	}

	quotesIn := `<!DOCTYPE html><html><body>` +
		`<input type="" name="a=b" src="https://example.com/">` +
		`<img src="a"alt="b">` +
		`<img src="a'b" width="100" alt="x/>y"/>` +
		`<svg><path src="a"/></svg>` +
		`</body></html>`
	quotesOut, err := pagespeed.RemoveQuotes(quotesIn)
	if err != nil {
		t.Fatalf("RemoveQuotes: %v", err)
	}
	for _, want := range []string{
		`type=""`,
		`name="a=b"`,
		`src="https://example.com/"`,
		`<img src="a"alt="b">`,
		`src="a'b"`,
		`width=100`,
		`alt="x/>y">`,
		`<svg><path src="a"/></svg>`,
	} {
		if !strings.Contains(quotesOut, want) {
			t.Fatalf("RemoveQuotes expected %q in %s", want, quotesOut)
		}
	}

	deferIn := `<!DOCTYPE html><html><body>` +
		`<script>document.write('<script src="/inner.js"><\/script>');</script>` +
		`<script data-src="/lazy.js">init();</script>` +
		`<script src="/real.js"></script>` +
		`</body></html>`
	deferOut, err := pagespeed.DeferJavascript(deferIn)
	if err != nil {
		t.Fatalf("DeferJavascript: %v", err)
	}
	for _, want := range []string{
		`document.write('<script src="/inner.js"><\/script>');`,
		`<script data-src="/lazy.js">init();</script>`,
		`<script src="/real.js" defer></script>`,
	} {
		if !strings.Contains(deferOut, want) {
			t.Fatalf("DeferJavascript expected %q in %s", want, deferOut)
		}
	}
}

func TestHTMLAndAPIEligibilityAndCSPGuards(t *testing.T) {
	hdr := func(kv ...string) http.Header {
		h := http.Header{}
		for i := 0; i+1 < len(kv); i += 2 {
			h.Add(kv[i], kv[i+1])
		}
		return h
	}

	if pagespeed.IsHTMLEligible(200, hdr()) {
		t.Fatal("missing Content-Type must be ineligible")
	}
	for _, status := range []int{102, 204, 205, 206, 304} {
		if pagespeed.IsHTMLEligible(status, hdr("Content-Type", "text/html")) {
			t.Fatalf("status %d must be ineligible", status)
		}
	}
	for _, h := range []http.Header{
		hdr("Content-Type", "text/html", "Content-Disposition", "attachment"),
		hdr("Content-Type", "text/html", "Content-Encoding", "gzip"),
		hdr("Content-Type", "text/html", "Cache-Control", "no-transform"),
		hdr("Content-Type", "text/html", "ETag", `"abc"`),
		hdr("Content-Type", "text/html", "Content-Security-Policy", "script-src 'sha256-xyz'"),
		hdr("Content-Type", "text/htmlish"),
	} {
		if pagespeed.IsHTMLEligible(200, h) {
			t.Fatalf("expected headers %v ineligible", h)
		}
	}
	if !pagespeed.IsHTMLEligible(200, hdr("Content-Type", "text/html; charset=utf-8", "Content-Encoding", "identity")) {
		t.Fatal("explicit text/html with identity encoding must be eligible")
	}

	// Meta CSP hash detection (including HTML character references) and style-src-attr vs elem.
	metaHash := `<!DOCTYPE html><html><head><meta http-equiv="Content-Security-Policy" content="script-src 'sha256-abc'"></head><body></body></html>`
	metaEntityHash := `<!DOCTYPE html><html><head><meta http-equiv="Content-Security-Policy" content="script-src &#x27;sha256-abc&#x27;"></head><body></body></html>`
	if !pagespeed.HasMetaCSPHashes(metaHash) || !pagespeed.HasMetaCSPHashes(metaEntityHash) {
		t.Fatal("expected meta CSP hashes detected")
	}
	if pagespeed.HasMetaCSPHashes(`<!DOCTYPE html><html><head></head><body></body></html>`) {
		t.Fatal("plain HTML must not report meta CSP hashes")
	}

	// RFC 9111 quoted Cache-Control argument must not match top-level directive.
	if pagespeed.CacheControlHasDirective(`private, ext="foo, public"`, "public") {
		t.Fatal("quoted directive argument must not match public")
	}
	if !pagespeed.CacheControlHasDirective(`private, public`, "public") {
		t.Fatal("top-level public directive must match")
	}

	if pagespeed.CSPAllowsInlineCSSHoist(hdr("Content-Security-Policy", "style-src-attr 'none'; style-src-elem 'unsafe-inline'")) {
		t.Fatal("split style-src-attr vs style-src-elem must block hoisting")
	}
	if pagespeed.CSPAllowsInlineCSSHoist(hdr("Content-Security-Policy", "style-src 'unsafe-hashes' 'sha256-abc'")) {
		t.Fatal("unsafe-hashes must block hoisting")
	}
	if !pagespeed.CSPAllowsInlineCSSHoist(hdr("Content-Security-Policy", "default-src 'self' 'unsafe-inline'")) {
		t.Fatal("uniform unsafe-inline must allow hoisting")
	}
	metaSplitCSP := `<!DOCTYPE html><html><head><meta http-equiv="Content-Security-Policy" content="style-src-attr 'none'; style-src-elem 'unsafe-inline'"></head><body></body></html>`
	if pagespeed.MetaCSPAllowsInlineCSSHoist(metaSplitCSP) {
		t.Fatal("meta split CSP must block hoisting")
	}

	// API transform guards.
	if !pagespeed.IsAPITransformEligible(200, hdr("Content-Type", "application/json")) {
		t.Fatal("plain 200 JSON must be API transform eligible")
	}
	if pagespeed.IsAPITransformEligible(206, hdr("Content-Type", "application/json")) ||
		pagespeed.IsAPITransformEligible(200, hdr("Content-Type", "application/json", "ETag", `"1"`)) ||
		pagespeed.IsAPITransformEligible(200, hdr("Content-Type", "application/json", "Content-Disposition", "attachment")) ||
		pagespeed.IsAPITransformEligible(200, hdr("Content-Type", "application/json", "Cache-Control", "public, no-transform")) {
		t.Fatal("guarded API responses must be ineligible")
	}
}

func TestSkipPathAndAdversarialInputsScaleLinearly(t *testing.T) {
	if !pagespeed.ShouldSkipPath("/_debugbar/open", []string{"_debugbar/*"}) {
		t.Fatal("expected /_debugbar/open skipped")
	}
	if !pagespeed.ShouldSkipPath("/%5Fdebugbar/open", []string{"_debugbar/*"}) {
		t.Fatal("expected percent-encoded /%5Fdebugbar/open skipped")
	}
	if pagespeed.ShouldSkipPath("/%FFinvalid", []string{"*"}) {
		t.Fatal("invalid UTF-8 percent-encoding must not match")
	}

	pattern := strings.Repeat("a*", 200) + "z"
	input := strings.Repeat("a", 2000)
	start := time.Now()
	if pagespeed.ShouldSkipPath(input, []string{pattern}) {
		t.Fatal("pattern should not match")
	}
	if time.Since(start) > time.Second {
		t.Fatal("wildcard matching took too long")
	}

	manyComments := "<!DOCTYPE html><html><body>" + strings.Repeat("<!---->", 30000) + "<p>ok</p></body></html>"
	manyClasses := "<!DOCTYPE html><html><head></head><body><div " + strings.Repeat(`class="a" `, 5000) + `style="color:red">x</div></body></html>`
	samples := []string{
		strings.Repeat(`<div a="`, 5000),
		strings.Repeat("<!-- ", 5000),
		"<script>" + strings.Repeat("/a", 5000),
		strings.Repeat("<div ", 5000),
		manyComments,
		manyClasses,
	}
	pipeline := pagespeed.DefaultPipeline()
	for i, sample := range samples {
		t0 := time.Now()
		if _, err := pipeline.Run(sample); err != nil {
			t.Fatalf("sample %d unexpected err: %v", i, err)
		}
		if time.Since(t0) > 2*time.Second {
			t.Fatalf("sample %d took too long: %v", i, time.Since(t0))
		}
	}
}

func TestAPIETagCacheCircuitBreakerAndHealthBehavior(t *testing.T) {
	// ETag RFC 9110 weak, quoted comma/wildcard, malformed wildcard list, non-ASCII obs-text, and multi-header.
	tag := pagespeed.ComputeETag([]byte("hello"), pagespeed.ETagSHA256)
	if !pagespeed.ETagMatches("W/"+tag, tag) {
		t.Fatal("weak ETag must match")
	}
	if !pagespeed.ETagMatches(`"other", `+tag, tag) {
		t.Fatal("comma-separated ETag list must match")
	}
	if !pagespeed.ETagMatches("*", tag) {
		t.Fatal("sole wildcard must match")
	}
	if pagespeed.ETagMatches(`*, "other"`, tag) {
		t.Fatal("malformed wildcard list must not match")
	}
	if pagespeed.ETagMatches(`"other"`, tag) || pagespeed.ETagMatches(`"a,*,b"`, tag) {
		t.Fatal("non-matching or quoted-star ETag must not match")
	}
	if !pagespeed.ETagMatchesHeaders([]string{`"first"`, tag}, tag) {
		t.Fatal("multi-header ETag must match")
	}
	nonASCII := "\"caf\xc3\xa9\""
	if !pagespeed.ETagMatches(nonASCII, nonASCII) {
		t.Fatal("legal non-ASCII obs-text entity-tag must match")
	}

	// AcceptsGzip q-value handling.
	if pagespeed.AcceptsGzip("gzip;q=0, *") {
		t.Fatal("explicit gzip;q=0 must reject gzip even with wildcard")
	}
	if !pagespeed.AcceptsGzip("br, gzip;q=0.5") {
		t.Fatal("positive gzip q-value must accept gzip")
	}

	// Bounded ResponseCache eviction, tag-index cleanup, and case-insensitive Connection hop-by-hop stripping.
	cache := pagespeed.NewResponseCache(1)
	for i := range 50 {
		h := http.Header{
			"Content-Type": {"application/json"},
			"connection":   {"x-secret-hop, keep-alive"},
			"X-Secret-Hop": {"internal"},
			"X-Keep":       {"yes"},
		}
		cache.Put(
			"k"+string(rune('a'+i%26))+time.Duration(i).String(),
			pagespeed.CachedResponse{Body: []byte("payload"), Status: 200, Header: h},
			[]string{"path:u" + time.Duration(i).String(), "fqn:u" + time.Duration(i).String()},
			time.Minute,
		)
	}
	if cache.Len() != 1 {
		t.Fatalf("cache.Len()=%d, want 1", cache.Len())
	}
	if cache.TagIndexLen() != 2 {
		t.Fatalf("stale tag buckets leaked: TagIndexLen()=%d, want 2", cache.TagIndexLen())
	}
	lastKey := "k" + string(rune('a'+49%26)) + time.Duration(49).String()
	entry, ok := cache.Get(lastKey)
	if !ok {
		t.Fatal("expected newest entry present")
	}
	if entry.Header.Get("X-Secret-Hop") != "" || entry.Header.Get("Connection") != "" {
		t.Fatalf("Connection-nominated hop-by-hop header was not stripped: %v", entry.Header)
	}
	if entry.Header.Get("X-Keep") != "yes" {
		t.Fatalf("expected X-Keep preserved: %v", entry.Header)
	}
	if removed := cache.InvalidateTags([]string{"path:u" + time.Duration(49).String()}); removed != 1 {
		t.Fatalf("InvalidateTags removed=%d, want 1", removed)
	}
	if cache.Len() != 0 || cache.TagIndexLen() != 0 {
		t.Fatalf("expected empty cache and tag index, got len=%d tags=%d", cache.Len(), cache.TagIndexLen())
	}

	// CircuitBreaker exclusive half-open probe, generation fencing, and eviction recreation.
	cbCfg := pagespeed.DefaultCircuitBreakerConfig()
	cbCfg.Enabled = true
	cbCfg.FailureThreshold = 2
	cbCfg.Timeout = 30 * time.Second
	cbCfg.Scope = pagespeed.CircuitScopeEndpoint
	cb := pagespeed.NewCircuitBreaker(cbCfg)
	cid := cb.CircuitID("GET", "/api/users", "")
	if cid != "GET:api/users" {
		t.Fatalf("CircuitID=%q, want GET:api/users", cid)
	}

	base := time.Unix(100, 0)
	s1 := cb.Evaluate(cid, base)
	cb.RecordFailure(cid, s1, base)
	s2 := cb.Evaluate(cid, base.Add(time.Second))
	cb.RecordFailure(cid, s2, base.Add(2*time.Second))

	open := cb.Evaluate(cid, base.Add(10*time.Second))
	if open.State != pagespeed.CircuitOpen || open.RetryAfterSeconds != 22 {
		t.Fatalf("expected open with 22s retry, got %+v", open)
	}

	probe1 := cb.Evaluate(cid, base.Add(35*time.Second))
	if probe1.State != pagespeed.CircuitHalfOpen {
		t.Fatalf("expected HalfOpen probe, got %+v", probe1)
	}
	if concurrent := cb.Evaluate(cid, base.Add(35*time.Second)); concurrent.State != pagespeed.CircuitOpen {
		t.Fatalf("concurrent caller during probe must get Open, got %+v", concurrent)
	}

	cb.RecordFailure(cid, probe1, base.Add(36*time.Second))
	cb.RecordSuccess(cid, s1, base.Add(37*time.Second))
	cb.RecordSuccess(cid, probe1, base.Add(37*time.Second))
	if st := cb.Evaluate(cid, base.Add(40*time.Second)).State; st != pagespeed.CircuitOpen {
		t.Fatalf("stale success must not close open circuit, got %v", st)
	}

	probe2 := cb.Evaluate(cid, base.Add(70*time.Second))
	if probe2.State != pagespeed.CircuitHalfOpen {
		t.Fatalf("expected second probe, got %+v", probe2)
	}
	cb.RecordSuccess(cid, probe2, base.Add(71*time.Second))
	if st := cb.Evaluate(cid, base.Add(72*time.Second)).State; st != pagespeed.CircuitClosed {
		t.Fatalf("successful probe must close circuit, got %v", st)
	}

	// Unfinished probe release prevents wedging.
	zeroCfg := pagespeed.DefaultCircuitBreakerConfig()
	zeroCfg.Enabled = true
	zeroCfg.FailureThreshold = 1
	zeroCfg.Timeout = 0
	zeroCfg.MaxCircuits = 1
	zcb := pagespeed.NewCircuitBreaker(zeroCfg)
	z0 := zcb.Evaluate("c1", base)
	zcb.RecordFailure("c1", z0, base)
	zp := zcb.Evaluate("c1", base)
	if zp.State != pagespeed.CircuitHalfOpen {
		t.Fatalf("expected half-open, got %v", zp.State)
	}
	zcb.ReleaseUnfinishedProbe("c1", zp, base)
	if zpNext := zcb.Evaluate("c1", base); zpNext.State != pagespeed.CircuitHalfOpen {
		t.Fatalf("released probe should allow new half-open attempt, got %v", zpNext.State)
	}
	// Evict c1 with c2, recreate c1; stale token zp cannot affect recreated entry.
	_ = zcb.Evaluate("c2", base.Add(time.Second))
	c1New := zcb.Evaluate("c1", base.Add(2*time.Second))
	if c1New.Generation == zp.Generation {
		t.Fatal("recreated circuit must receive a fresh generation")
	}
	zcb.RecordFailure("c1", zp, base.Add(3*time.Second))
	if st := zcb.Evaluate("c1", base.Add(4*time.Second)).State; st != pagespeed.CircuitClosed {
		t.Fatalf("stale token affected recreated circuit: %v", st)
	}

	// HealthChecker 200 vs 503 and caching.
	hCfg := pagespeed.DefaultHealthCheckConfig()
	hCfg.CacheResults = true
	checker := pagespeed.NewHealthChecker(hCfg).
		WithProbe("db", func(context.Context) pagespeed.CheckResult {
			return pagespeed.CheckResult{Status: pagespeed.CheckOK, Message: "ok", ResponseTime: "1ms"}
		}).
		WithProbe("queue", func(context.Context) pagespeed.CheckResult {
			return pagespeed.CheckResult{Status: pagespeed.CheckError, Message: "down"}
		})
	if !checker.MatchesEndpoint("/health") {
		t.Fatal("expected /health match")
	}
	first := checker.Run(context.Background())
	if first.StatusCode != 503 || first.Status != "unhealthy" || first.FromCache {
		t.Fatalf("unexpected first health report: %+v", first)
	}
	second := checker.Run(context.Background())
	if !second.FromCache || second.StatusCode != 503 {
		t.Fatalf("expected cached 503 report: %+v", second)
	}

	// MinifyJSON preserves arbitrary precision decimals.
	compacted, err := pagespeed.MinifyJSON("{\n  \"v\": 0.123456789012345678901234\n}")
	if err != nil || compacted != `{"v":0.123456789012345678901234}` {
		t.Fatalf("MinifyJSON decimal precision: got (%q, %v)", compacted, err)
	}
}

func TestFullPipelineRunsAllEightTransformsCleanly(t *testing.T) {
	doc := "<!DOCTYPE html>\n<html>\n<head>\n<!-- comment -->\n<title>Demo</title>\n</head>\n<body>\n" +
		`<form method="get"><input type="text" disabled="true"/></form>` + "\n" +
		`<div style="color: red;"><a href="https://example.com/a">Link</a></div>` + "\n" +
		`<script src="https://cdn.example.com/app.js"></script>` + "\n" +
		"</body>\n</html>"

	// DefaultPipeline runs the 7 cascade-preserving transforms and keeps explicit https:// URLs.
	def := pagespeed.DefaultPipeline()
	if len(def.Transforms()) != 7 {
		t.Fatalf("expected 7 default transforms, got %v", def.Transforms())
	}
	defOut, err := def.Run(doc)
	if err != nil {
		t.Fatalf("DefaultPipeline.Run: %v", err)
	}
	for _, want := range []string{
		`<link rel="dns-prefetch" href="//example.com">`,
		`<link rel="dns-prefetch" href="//cdn.example.com">`,
		`<form><input type=text disabled></form>`,
		`style="color: red;"`,
		`href="https://example.com/a"`,
		`src=https://cdn.example.com/app.js defer></script>`,
	} {
		if !strings.Contains(defOut, want) {
			t.Fatalf("expected %q in default pipeline output:\n%s", want, defOut)
		}
	}
	if strings.Contains(defOut, "<!-- comment -->") {
		t.Fatalf("comment should be removed: %s", defOut)
	}

	// FullPipeline().WithHTTPSDocument(true) runs all 8 transforms including opt-in InlineCSS and HTTPS trimming.
	full := pagespeed.FullPipeline().WithHTTPSDocument(true)
	if len(full.Transforms()) != 8 || full.Transforms()[0] != pagespeed.TransformInlineCSS {
		t.Fatalf("unexpected full pipeline transforms: %v", full.Transforms())
	}
	out, err := full.Run(doc)
	if err != nil {
		t.Fatalf("FullPipeline.Run: %v", err)
	}
	for _, want := range []string{
		`<link rel="dns-prefetch" href="//example.com">`,
		`<link rel="dns-prefetch" href="//cdn.example.com">`,
		`<style>.page_speed_1{ color: red; }</style>`,
		`<form><input type=text disabled></form>`,
		`href="//example.com/a"`,
		`src=//cdn.example.com/app.js defer></script>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in full pipeline output:\n%s", want, out)
		}
	}
}
