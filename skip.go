// Provenance: ported from config/laravel-page-speed.php and
// src/Middleware/PageSpeed.php in renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"slices"
	"strings"
	"unicode/utf8"
)

var defaultSkipPatterns = []string{
	"_debugbar/*",
	"horizon/*",
	"_ignition/*",
	"clockwork/*",
	"telescope/*",
	"*.xml",
	"*.less",
	"*.pdf",
	"*.doc",
	"*.txt",
	"*.ico",
	"*.rss",
	"*.zip",
	"*.mp3",
	"*.rar",
	"*.exe",
	"*.wmv",
	"*.avi",
	"*.ppt",
	"*.mpg",
	"*.mpeg",
	"*.tif",
	"*.wav",
	"*.mov",
	"*.psd",
	"*.ai",
	"*.xls",
	"*.mp4",
	"*.m4a",
	"*.swf",
	"*.dat",
	"*.dmg",
	"*.iso",
	"*.flv",
	"*.m4v",
	"*.torrent",
}

// DefaultSkipPatterns returns the 35 default route and file extension patterns
// skipped by PageSpeed middleware (5 debug tool prefixes plus 30 binary and
// document file extensions).
//
// PHP equivalent: config('laravel-page-speed.skip').
func DefaultSkipPatterns() []string {
	return slices.Clone(defaultSkipPatterns)
}

// ShouldSkipPath reports whether path matches any wildcard pattern in patterns.
//
// It matches Laravel's $request->is($pattern) semantics: percent-decodes path
// once (rejecting invalid UTF-8 sequences safely), trims leading and trailing
// "/" ("/" represents the root path), and matches "*" as a zero-or-more
// wildcard in linear O(n + m) time without backtracking.
//
// PHP equivalent: PageSpeed::shouldProcessPageSpeed() skip pattern check.
func ShouldSkipPath(path string, patterns []string) bool {
	decoded, ok := percentDecodeOnce(path)
	if !ok {
		return false
	}
	normalized := strings.Trim(decoded, "/")
	if normalized == "" {
		normalized = "/"
	}
	for _, pattern := range patterns {
		if wildcardMatch(pattern, normalized) {
			return true
		}
	}
	return false
}

func percentDecodeOnce(path string) (string, bool) {
	if !strings.ContainsRune(path, '%') {
		if !utf8.ValidString(path) {
			return "", false
		}
		return path, true
	}
	out := make([]byte, 0, len(path))
	for i := 0; i < len(path); {
		if path[i] == '%' && i+2 < len(path) {
			hi, ok1 := hexVal(path[i+1])
			lo, ok2 := hexVal(path[i+2])
			if ok1 && ok2 {
				out = append(out, (hi<<4)|lo)
				i += 3
				continue
			}
		}
		out = append(out, path[i])
		i++
	}
	if !utf8.Valid(out) {
		return "", false
	}
	return string(out), true
}

func hexVal(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

// wildcardMatch matches pattern against value in linear time, where '*' stands
// for any sequence of bytes (case-sensitive).
func wildcardMatch(pattern, value string) bool {
	if pattern == "*" || pattern == value {
		return true
	}
	prefix, rest, hasStar := strings.Cut(pattern, "*")
	if !hasStar {
		return pattern == value
	}
	if !strings.HasPrefix(value, prefix) {
		return false
	}
	value = value[len(prefix):]
	for {
		piece, after, more := strings.Cut(rest, "*")
		if !more {
			return strings.HasSuffix(value, piece)
		}
		idx := strings.Index(value, piece)
		if idx < 0 {
			return false
		}
		value = value[idx+len(piece):]
		rest = after
	}
}
