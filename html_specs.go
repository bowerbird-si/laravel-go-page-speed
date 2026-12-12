// Provenance: ported from src/Entities/HtmlSpecs.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import "slices"

var html5VoidElements = []string{
	"area",
	"base",
	"br",
	"col",
	"embed",
	"hr",
	"img",
	"input",
	"link",
	"meta",
	"param",
	"source",
	"track",
	"wbr",
}

// VoidElements returns the 14 lowercase HTML5 void element tag names.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Entities\HtmlSpecs::voidElements().
func VoidElements() []string {
	return slices.Clone(html5VoidElements)
}

// IsVoidElement reports whether tag is one of the 14 HTML5 void elements
// (ASCII case-insensitive).
func IsVoidElement(tag string) bool {
	switch len(tag) {
	case 2:
		return equalASCIIFold(tag, "br") || equalASCIIFold(tag, "hr")
	case 3:
		return equalASCIIFold(tag, "col") || equalASCIIFold(tag, "img") || equalASCIIFold(tag, "wbr")
	case 4:
		return equalASCIIFold(tag, "area") || equalASCIIFold(tag, "base") ||
			equalASCIIFold(tag, "link") || equalASCIIFold(tag, "meta")
	case 5:
		return equalASCIIFold(tag, "embed") || equalASCIIFold(tag, "input") ||
			equalASCIIFold(tag, "param") || equalASCIIFold(tag, "track")
	case 6:
		return equalASCIIFold(tag, "source")
	default:
		return false
	}
}
