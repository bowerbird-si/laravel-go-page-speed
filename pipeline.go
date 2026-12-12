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
	switch t {
	case TransformInlineCSS:
		return InlineCSSWithLimits(input, limits)
	case TransformElideAttributes:
		return ElideAttributesWithLimits(input, limits)
	case TransformInsertDNSPrefetch:
		return InsertDNSPrefetchWithLimits(input, limits)
	case TransformRemoveComments:
		return RemoveCommentsWithLimits(input, limits)
	case TransformTrimURLs:
		return TrimURLsWithLimits(input, limits)
	case TransformRemoveQuotes:
		return RemoveQuotesWithLimits(input, limits)
	case TransformCollapseWhitespace:
		return CollapseWhitespaceWithLimits(input, limits)
	case TransformDeferJavascript:
		return DeferJavascriptWithLimits(input, limits)
	default:
		if err := limits.CheckLen(len(input)); err != nil {
			return "", err
		}
		return input, nil
	}
}

var defaultTransformOrder = []Transform{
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
	transforms []Transform
	limits     Limits
}

// DefaultPipeline returns a [Pipeline] containing all eight HTML transforms in
// recommended execution order with [DefaultLimits].
func DefaultPipeline() Pipeline {
	return Pipeline{
		transforms: slices.Clone(defaultTransformOrder),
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
		current, err = t.Apply(current, p.limits)
		if err != nil {
			return "", err
		}
	}
	return current, nil
}
