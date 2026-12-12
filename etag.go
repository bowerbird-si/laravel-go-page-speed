// Provenance: ported from src/Middleware/ApiETag.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"crypto/md5"  // #nosec G501 -- ETag compatibility with PHP md5 default; not used for security
	"crypto/sha1" // #nosec G505 -- ETag compatibility with PHP sha1 option; not used for security
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// ETagAlgorithm selects the hash algorithm used by [ComputeETag].
type ETagAlgorithm uint8

const (
	// ETagMD5 computes a quoted MD5 ETag (matches PHP's default api.etag_algorithm).
	ETagMD5 ETagAlgorithm = iota
	// ETagSHA1 computes a quoted SHA-1 ETag.
	ETagSHA1
	// ETagSHA256 computes a quoted SHA-256 ETag.
	ETagSHA256
)

// String returns the lowercase algorithm name ("md5", "sha1", or "sha256").
func (a ETagAlgorithm) String() string {
	switch a {
	case ETagSHA1:
		return "sha1"
	case ETagSHA256:
		return "sha256"
	default:
		return "md5"
	}
}

// ParseETagAlgorithm parses a configuration string ("md5", "sha1", "sha256",
// case-insensitive) into an [ETagAlgorithm], defaulting to [ETagMD5].
func ParseETagAlgorithm(s string) ETagAlgorithm {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "sha1":
		return ETagSHA1
	case "sha256":
		return ETagSHA256
	default:
		return ETagMD5
	}
}

// ComputeETag computes a strong quoted ETag for body using alg.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiETag::generateETag($content).
func ComputeETag(body []byte, alg ETagAlgorithm) string {
	switch alg {
	case ETagSHA1:
		sum := sha1.Sum(body)
		return `"` + hex.EncodeToString(sum[:]) + `"`
	case ETagSHA256:
		sum := sha256.Sum256(body)
		return `"` + hex.EncodeToString(sum[:]) + `"`
	default:
		sum := md5.Sum(body)
		return `"` + hex.EncodeToString(sum[:]) + `"`
	}
}

// ETagMatches reports whether an If-None-Match header value matches etag using
// RFC 9110 §13.1.2 weak comparison.
//
// Per RFC 9110:
//   - "*" matches only when it is the sole non-whitespace member of the field
//     value (malformed lists like `*, "other"` do not match as wildcard);
//   - commas and "*" inside quoted entity-tags are treated as opaque-tag bytes;
//   - legal non-ASCII opaque-tag bytes (obs-text 0x80..0xFF) are accepted;
//   - weak ("W/") prefixes are ignored during comparison.
func ETagMatches(header, etag string) bool {
	return ETagMatchesHeaders([]string{header}, etag)
}

// ETagMatchesHeaders reports whether any value across multiple If-None-Match
// header fields matches etag per RFC 9110 §13.1.2.
func ETagMatchesHeaders(headers []string, etag string) bool {
	targetOpaque, ok := parseSingleEntityTag(strings.TrimSpace(etag))
	if !ok {
		return false
	}

	// Count total meaningful list elements across all If-None-Match fields so
	// a wildcard '*' is only accepted when it is the sole element across the
	// combined header list.
	nonEmptyCount := 0
	wildcardSeen := false
	matched := false

	for _, raw := range headers {
		trimmed := trimOWS(raw)
		if trimmed == "" {
			continue
		}
		if trimmed == "*" {
			nonEmptyCount++
			wildcardSeen = true
			continue
		}

		i := 0
		n := len(raw)
		for i < n {
			for i < n && (raw[i] == ',' || isOWS(raw[i])) {
				i++
			}
			if i >= n {
				break
			}

			nonEmptyCount++
			if raw[i] == '*' {
				// Wildcard mixed with other members or trailing characters.
				i++
				for i < n && isOWS(raw[i]) {
					i++
				}
				if i < n && raw[i] == ',' {
					i++
					continue
				}
				// Malformed member; skip to next comma.
				for i < n && raw[i] != ',' {
					i++
				}
				continue
			}

			// Optional weak indicator "W/" (case-sensitive per RFC 9110 §8.8.3).
			if i+2 < n && raw[i] == 'W' && raw[i+1] == '/' {
				i += 2
			}
			if i >= n || raw[i] != '"' {
				// Malformed entity-tag; skip until next comma.
				for i < n && raw[i] != ',' {
					i++
				}
				continue
			}
			i++ // opening '"'
			valStart := i
			valid := true
			closed := false
			for i < n {
				c := raw[i]
				if c == '"' {
					closed = true
					break
				}
				if !isETagChar(c) {
					valid = false
				}
				i++
			}
			if !closed {
				break
			}
			opaque := raw[valStart:i]
			i++ // closing '"'

			for i < n && isOWS(raw[i]) {
				i++
			}
			if i < n && raw[i] != ',' {
				// Trailing junk after closing quote: malformed member.
				valid = false
				for i < n && raw[i] != ',' {
					i++
				}
			}
			if valid && opaque == targetOpaque {
				matched = true
			}
			if i < n && raw[i] == ',' {
				i++
			}
		}
	}

	if matched {
		return true
	}
	return wildcardSeen && nonEmptyCount == 1
}

// parseSingleEntityTag parses a single strong or weak RFC 9110 entity-tag and
// returns its inner opaque-tag bytes.
func parseSingleEntityTag(s string) (string, bool) {
	s = strings.TrimPrefix(s, "W/")
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", false
	}
	inner := s[1 : len(s)-1]
	for i := range len(inner) {
		if !isETagChar(inner[i]) {
			return "", false
		}
	}
	return inner, true
}

// isETagChar implements RFC 9110 §8.8.3 etagc = %x21 / %x23-7E / obs-text.
func isETagChar(b byte) bool {
	return b == 0x21 || (b >= 0x23 && b <= 0x7E) || b >= 0x80
}
