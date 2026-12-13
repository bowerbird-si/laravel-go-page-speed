package pagespeed

import "slices"

// Transform identifies one of the eight HTML optimization passes.
type Transform uint8

const (
	// TransformInlineCSS extracts inline style attributes into a <style> block in <head>.
	TransformInlineCSS Transform = iota + 1
	// TransformElideAttributes removes method=get on forms and simplifies disabled/selected.
	TransformElideAttributes
	// TransformInsertDNSPrefetch injects <link rel="dns-prefetch"> tags in <head>.
	TransformInsertDNSPrefetch
	// TransformRemoveComments removes HTML, CSS, and JavaScript comments.
	TransformRemoveComments
	// TransformTrimURLs strips http: and https: from src, href, and action URLs.
	TransformTrimURLs
	// TransformRemoveQuotes strips void-element /> and safe quotes on targeted attributes.
	TransformRemoveQuotes
	// TransformCollapseWhitespace removes comments and collapses redundant HTML whitespace.
	TransformCollapseWhitespace
	// TransformDeferJavascript adds defer to external <script src="..."> tags.
	TransformDeferJavascript
)

// String returns the transform's canonical name.
func (t Transform) String() string {
	switch t {
	case TransformInlineCSS:
		return "InlineCSS"
	case TransformElideAttributes:
		return "ElideAttributes"
	case TransformInsertDNSPrefetch:
		return "InsertDNSPrefetch"
	case TransformRemoveComments:
		return "RemoveComments"
	case TransformTrimURLs:
		return "TrimURLs"
	case TransformRemoveQuotes:
		return "RemoveQuotes"
	case TransformCollapseWhitespace:
		return "CollapseWhitespace"
	case TransformDeferJavascript:
		return "DeferJavascript"
	default:
		return "Unknown"
	}
}

// Apply runs the transform on input under limits.
func (t Transform) Apply(input string, limits Limits) (string, error) {
	return t.applyWithTokenBudget(input, limits, 0, false)
}

func (t Transform) applyWithTokenBudget(input string, limits Limits, maxHTMLTokens int, allowHTTPS bool) (string, error) {
	switch t {
	case TransformInlineCSS:
		return inlineCSS(input, limits, maxHTMLTokens)
	case TransformElideAttributes:
		return elideAttributes(input, limits, maxHTMLTokens)
	case TransformInsertDNSPrefetch:
		return insertDNSPrefetch(input, limits, maxHTMLTokens)
	case TransformRemoveComments:
		return removeComments(input, limits, maxHTMLTokens)
	case TransformTrimURLs:
		return trimURLs(input, limits, TrimURLsOptions{AllowHTTPS: allowHTTPS}, maxHTMLTokens)
	case TransformRemoveQuotes:
		return removeQuotes(input, limits, maxHTMLTokens)
	case TransformCollapseWhitespace:
		return collapseWhitespace(input, limits, maxHTMLTokens)
	case TransformDeferJavascript:
		return deferJavascript(input, limits, maxHTMLTokens)
	default:
		if err := limits.CheckLen(len(input)); err != nil {
			return "", err
		}
		return input, nil
	}
}

var defaultTransformOrder = []Transform{
	TransformElideAttributes,
	TransformInsertDNSPrefetch,
	TransformRemoveComments,
	TransformTrimURLs,
	TransformRemoveQuotes,
	TransformCollapseWhitespace,
	TransformDeferJavascript,
}

var fullTransformOrder = []Transform{
	TransformInlineCSS,
	TransformElideAttributes,
	TransformInsertDNSPrefetch,
	TransformRemoveComments,
	TransformTrimURLs,
	TransformRemoveQuotes,
	TransformCollapseWhitespace,
	TransformDeferJavascript,
}

// Pipeline runs an ordered sequence of HTML [Transform] passes with shared
// resource [Limits].
type Pipeline struct {
	transforms    []Transform
	limits        Limits
	httpsDocument bool
	maxHTMLTokens int
}

// DefaultPipeline returns a [Pipeline] containing the seven cascade-preserving
// HTML transforms in recommended execution order with [DefaultLimits].
//
// [TransformInlineCSS] is opt-in (see [FullPipeline] or [NewPipeline]) because
// moving inline style attributes into a <style> class rule lowers their CSS
// cascade specificity relative to stylesheet selectors.
func DefaultPipeline() Pipeline {
	return Pipeline{
		transforms: slices.Clone(defaultTransformOrder),
		limits:     DefaultLimits(),
	}
}

// FullPipeline returns a [Pipeline] containing all eight HTML transforms
// (including [TransformInlineCSS]) in recommended execution order with
// [DefaultLimits].
func FullPipeline() Pipeline {
	return Pipeline{
		transforms: slices.Clone(fullTransformOrder),
		limits:     DefaultLimits(),
	}
}

// NewPipeline returns a [Pipeline] running transforms in order with [DefaultLimits].
func NewPipeline(transforms ...Transform) Pipeline {
	return Pipeline{
		transforms: slices.Clone(transforms),
		limits:     DefaultLimits(),
	}
}

// WithLimits returns a copy of p with limits applied to every step.
func (p Pipeline) WithLimits(limits Limits) Pipeline {
	p.limits = limits
	return p
}

// WithMaxHTMLTokens returns a copy of p with an opt-in per-pass HTML tokenizer
// token budget. Non-positive values disable the token cap (the v0.1.x default);
// pass a positive value such as [DefaultMaxHTMLTokens] to return
// [ErrTooManyHTMLTokens] when an HTML pass exceeds that count.
func (p Pipeline) WithMaxHTMLTokens(maxHTMLTokens int) Pipeline {
	if maxHTMLTokens < 0 {
		maxHTMLTokens = 0
	}
	p.maxHTMLTokens = maxHTMLTokens
	return p
}

// MaxHTMLTokens returns the per-pass HTML token budget configured on p, or 0
// when no token cap is enabled.
func (p Pipeline) MaxHTMLTokens() int {
	return p.maxHTMLTokens
}

// WithHTTPSDocument returns a copy of p configured with whether the document is
// served over HTTPS. When true, [TransformTrimURLs] may also strip "https:" into
// protocol-relative "//" URLs (unless an overriding non-HTTPS <base href> exists).
func (p Pipeline) WithHTTPSDocument(isHTTPS bool) Pipeline {
	p.httpsDocument = isHTTPS
	return p
}

// HTTPSDocument reports whether p treats input documents as served over HTTPS.
func (p Pipeline) HTTPSDocument() bool {
	return p.httpsDocument
}

// Limits returns the [Limits] configured on p.
func (p Pipeline) Limits() Limits {
	return p.limits
}

// Transforms returns a copy of the ordered transform slice in p.
func (p Pipeline) Transforms() []Transform {
	return slices.Clone(p.transforms)
}

// Run executes every transform in p sequentially against input.
func (p Pipeline) Run(input string) (string, error) {
	if err := p.limits.CheckLen(len(input)); err != nil {
		return "", err
	}
	current := input
	var err error
	for _, t := range p.transforms {
		current, err = t.applyWithTokenBudget(current, p.limits, p.maxHTMLTokens, p.httpsDocument)
		if err != nil {
			return "", err
		}
	}
	return current, nil
}
