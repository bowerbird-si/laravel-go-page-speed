# HTML middlewares

Detailed reference for the eight HTML optimization transforms in `pagespeed` and their Laravel for Go middleware wrappers in `laravelpagespeed`.

## How HTML transforms work

Every transform tokenizes input in a single linear pass with `golang.org/x/net/html.Tokenizer` and performs exact byte-span splicing. None of the transforms use regular expressions, so malformed markup cannot trigger backtracking.

All eight functions enforce `Limits.MaxInputBytes` (2 MiB by default) and return `*pagespeed.InputTooLargeError` (matching `errors.Is(err, pagespeed.ErrInputTooLarge)`) when exceeded. Every transform also exposes a `*WithLimits(input string, limits Limits)` variant.

To bound token metadata on tag-dense input independently of the byte limit, configure `Pipeline.WithMaxHTMLTokens` (for example `pagespeed.DefaultPipeline().WithMaxHTMLTokens(pagespeed.DefaultMaxHTMLTokens)` for 131,072 tokens per pass). Token budgeting defaults to `0` (disabled) in `0.1.x` to preserve `0.1.0` compatibility. When enabled and exceeded, `Pipeline.Run` returns `pagespeed.ErrTooManyHTMLTokens` and `laravelpagespeed.PageSpeedPipeline` passes the original response through.

## Recommended order and single-pass pipeline

In `go.laravel.com/web`, middleware runs around `next(r)`, so the innermost middleware transforms the response body first and the outermost middleware runs last. Use `laravelpagespeed.PageSpeedPipeline{}` to run `pagespeed.DefaultPipeline()` in one middleware pass with the seven cascade-preserving transforms:

1. `ElideAttributes`
2. `InsertDNSPrefetch`
3. `RemoveComments`
4. `TrimURLs`
5. `RemoveQuotes`
6. `CollapseWhitespace`
7. `DeferJavascript`

`InlineCSS` is opt-in because moving inline `style="..."` attributes into a `<style>` class rule lowers their CSS cascade precedence relative to stylesheet selectors. To include `InlineCSS`, pass `full := pagespeed.FullPipeline()` (which prepends `TransformInlineCSS` before the seven stages above) or a custom `pagespeed.NewPipeline(...)` to `laravelpagespeed.PageSpeedPipeline{Pipeline: &full}`. When a custom `Pipeline` configures `WithLimits`, `PageSpeedPipeline` enforces the stricter of the pipeline limit and `Config.MaxResponseBytes`.

## Transform reference

### InlineCSS

- **Core:** `pagespeed.InlineCSS(html)`
- **Middleware:** `laravelpagespeed.InlineCSS{}`
- **What it does:** Extracts safe double-quoted `style="..."` attributes into a `<style>` block inserted right before `</head>`, assigning deterministic per-call class names (`page_speed_1`, `page_speed_2`, …) starting past any existing `page_speed_N` token in the document. Merges into existing `class` attributes in place without reordering unrelated attributes or altering framework bindings (`ng-class`, `:class`, `v-bind:class`, `data-*-class`).
- **What it skips:** Documents without a real `</head>` tag; elements inside foreign `<svg>` or `<math>` subtrees; elements carrying duplicate `style` attributes; any `style` value containing CSS comments (`/*`, `*/`), HTML entities (`&`), escapes (`\`), braces, angle brackets, `@import`, closing tags, NUL bytes, or unbalanced quotes/parentheses; and responses whose HTTP or `<meta>` CSP distinguishes `style-src-attr` from `style-src-elem` or uses style nonces/hashes.

The delimiter guard applies inside quotes too. Moving an attribute value into a stylesheet changes its parsing context. HTML can end the generated `<style>` element even inside a CSS string, and CSS error recovery for malformed URLs or strings can change which bytes are treated as part of a declaration. Quoted values containing braces or angle brackets stay inline to preserve the existing output and keep each generated rule isolated.

### ElideAttributes

- **Core:** `pagespeed.ElideAttributes(html)`
- **Middleware:** `laravelpagespeed.ElideAttributes{}`
- **What it does:** Removes `method="get"` / `method=get` on `<form>` start tags and simplifies `disabled=...` and `selected=...` to boolean `disabled` and `selected` inside HTML start tags.
- **What it skips:** Non-`<form>` elements for `method="get"`, `ng-disabled`, text nodes, comments, and `<script>`/`<style>` contents.

### InsertDNSPrefetch

- **Core:** `pagespeed.InsertDNSPrefetch(html)`
- **Middleware:** `laravelpagespeed.InsertDNSPrefetch{}`
- **What it does:** Collects unique external `http://` and `https://` hostnames in document order from `src`/`href` on `<link>`, `<img>`, `<a>`, `<iframe>`, `<video>`, `<audio>`, `<source>` and from `src` on `<script>`, then injects `<link rel="dns-prefetch" href="//host">` tags directly after the first `<head...>` start tag.
- **What it skips:** Relative URLs, URLs inside inline `<script>`, JSON-LD, `<style>`, comments, or text nodes, URLs with userinfo (`user:pass@host`), and malformed hostnames.

### RemoveComments

- **Core:** `pagespeed.RemoveComments(html)`
- **Middleware:** `laravelpagespeed.RemoveComments{}`
- **What it does:** Strips HTML comments, CSS `/* ... */` comments inside `<style>`, and JavaScript `/* ... */` and `//` comments inside JavaScript `<script>` elements.
- **What it preserves:** IE conditional comments (`<!--[if ...]>`, `<!--[if !IE]><!-->`, `<!--<![endif]-->`), bogus comments and XML declarations (`<?xml ...?>`), non-JavaScript `<script>` blocks (such as `application/ld+json`), CSS strings, URLs (`url(//...)`), and token boundaries (`a/**/.active`, `1px/*c*/solid`), JS strings, template literals (including nested `${...}` expressions), regex literals, ECMAScript ASI line terminators (`\n`, `\r`, U+2028, U+2029), and boundaries where deleting a comment would fuse adjacent text into HTML or closing-tag markup.

### TrimURLs

- **Core:** `pagespeed.TrimURLs(html)`, `pagespeed.TrimURLsForHTTPS(html)`, `pagespeed.TrimURLsWithOptions(html, limits, opts)`
- **Middleware:** `laravelpagespeed.TrimURLs{}`
- **What it does:** Strips `http:` from exact `src`, `href`, and `action` attributes inside HTML start tags. Strips `https:` only when the document is known to be served over HTTPS (`TrimURLsForHTTPS`, `Pipeline.WithHTTPSDocument(true)`, or `r.IsSecure()` in middleware) and has no overriding non-HTTPS `<base href>`.
- **What it preserves:** Explicit `https://` URLs on HTTP or unknown-scheme documents, `xmlns`, `data-src`, `data-href`, non-hierarchical `http:` values, inline `<script>` and `<style>`, and text nodes.

### RemoveQuotes

- **Core:** `pagespeed.RemoveQuotes(html)`
- **Middleware:** `laravelpagespeed.RemoveQuotes{}`
- **What it does:** Strips trailing `/>` on the 14 HTML5 void elements (`pagespeed.VoidElements()`) and removes double quotes from `src`, `width`, `height`, `name`, `charset`, `align`, `border`, `crossorigin`, and `type` when valid unquoted HTML5.
- **What it preserves:** Non-void self-closing tags such as SVG `<path .../>`, `/>` inside quoted attribute values, framework bindings (`:src`, `:type`, `:width`), empty values, values containing whitespace, quotes, `=`, `<`, `>`, `` ` ``, or NUL, trailing `/` on the final attribute, and attributes not separated by whitespace or `>` from the next attribute.

### CollapseWhitespace

- **Core:** `pagespeed.CollapseWhitespace(html)`
- **Middleware:** `laravelpagespeed.CollapseWhitespace{}`
- **What it does:** Checks that the input contains `<html` or `<!doctype` (case-insensitive), runs `RemoveComments`, and collapses redundant whitespace in text nodes while keeping a single space between indented tags (`> <`) for Livewire and Alpine compatibility.
- **What it preserves:** Non-HTML documents, all HTML attribute values, `<pre>`, `<code>`, `<textarea>`, `<xmp>`, `<plaintext>`, `<script>`, `<style>`, `<iframe>`, `<noembed>`, `<noframes>`, and `<noscript>` contents verbatim.

### DeferJavascript

- **Core:** `pagespeed.DeferJavascript(html)`
- **Middleware:** `laravelpagespeed.DeferJavascript{}`
- **What it does:** Appends ` defer` to external `<script src="...">` start tags unless `defer` or `data-pagespeed-no-defer` is already present.
- **What it preserves:** Inline `<script>` blocks, `<script data-src="...">`, already-deferred scripts, opted-out scripts, and `<script>` strings embedded inside JavaScript literals.

## Opting out per request

Inside any handler wrapped by an HTML PageSpeed middleware, call `laravelpagespeed.MarkSkipPageSpeed(r)` to leave that response unmodified. Upstream middleware can also disable HTML optimization for downstream routes with `r = r.WithContext(laravelpagespeed.WithSkipPageSpeed(r))`.
