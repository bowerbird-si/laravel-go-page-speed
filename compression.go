// Provenance: ported from src/Middleware/ApiResponseCompression.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"bytes"
	"compress/gzip"
	"math"
	"strconv"
	"strings"
)

// CompressionConfig configures gzip API response compression.
//
// PHP equivalent: config('laravel-page-speed.api') compression keys.
type CompressionConfig struct {
	// MinSize is the minimum body size in bytes required to attempt compression.
	MinSize int
	// ShowMetrics adds X-Original-Size, X-Compressed-Size, and
	// X-Compression-Savings headers when true.
	ShowMetrics bool
	// SkipErrorCompression skips compressing 4xx and 5xx responses when true.
	SkipErrorCompression bool
	// Level is the gzip compression level (defaults to gzip.DefaultCompression
	// when 0).
	Level int
}

// DefaultCompressionConfig returns the PHP v4.4.4 default compression settings
// (1024-byte threshold, metrics off, error compression enabled).
func DefaultCompressionConfig() CompressionConfig {
	return CompressionConfig{
		MinSize:              1024,
		ShowMetrics:          false,
		SkipErrorCompression: false,
		Level:                gzip.DefaultCompression,
	}
}

// CompressionResult holds the gzip-compressed bytes and savings metrics.
type CompressionResult struct {
	// Body holds the gzip-compressed payload.
	Body []byte
	// OriginalSize is the uncompressed byte length.
	OriginalSize int
	// CompressedSize is the compressed byte length.
	CompressedSize int
	// SavingsPercent is the percentage size reduction rounded to two decimals.
	SavingsPercent float64
}

// AcceptsGzip reports whether an Accept-Encoding header value allows gzip
// compression per RFC 9110 §12.5.3 (respecting explicit q=0 rejections).
func AcceptsGzip(acceptEncoding string) bool {
	if strings.TrimSpace(acceptEncoding) == "" {
		return false
	}

	gzipExplicit := false
	gzipWeight := 0.0
	starExplicit := false
	starWeight := 0.0

	for part := range strings.SplitSeq(acceptEncoding, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		coding, params, _ := strings.Cut(part, ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		q, ok := parseQValue(params)
		if !ok {
			continue
		}
		switch coding {
		case "gzip", "x-gzip":
			if !gzipExplicit || q > gzipWeight {
				gzipExplicit = true
				gzipWeight = q
			}
		case "*":
			if !starExplicit || q > starWeight {
				starExplicit = true
				starWeight = q
			}
		}
	}

	if gzipExplicit {
		return gzipWeight > 0
	}
	if starExplicit {
		return starWeight > 0
	}
	return false
}

func parseQValue(params string) (float64, bool) {
	if strings.TrimSpace(params) == "" {
		return 1.0, true
	}
	for param := range strings.SplitSeq(params, ";") {
		k, v, hasEq := strings.Cut(param, "=")
		if !hasEq {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "q") {
			q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil || math.IsNaN(q) || q < 0 || q > 1 {
				return 0, false
			}
			return q, true
		}
	}
	return 1.0, true
}

// CompressGzip compresses body with gzip when len(body) >= cfg.MinSize and the
// compressed output is strictly smaller than body.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Middleware\ApiResponseCompression::compressResponse().
func CompressGzip(body []byte, cfg CompressionConfig) (CompressionResult, bool) {
	minSize := cfg.MinSize
	if minSize < 0 {
		minSize = 0
	}
	if len(body) == 0 || len(body) < minSize {
		return CompressionResult{}, false
	}

	level := cfg.Level
	if level == 0 {
		level = gzip.DefaultCompression
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, level)
	if err != nil {
		return CompressionResult{}, false
	}
	if _, err := zw.Write(body); err != nil {
		return CompressionResult{}, false
	}
	if err := zw.Close(); err != nil {
		return CompressionResult{}, false
	}

	compressed := buf.Bytes()
	if len(compressed) >= len(body) {
		return CompressionResult{}, false
	}

	savings := math.Round((1.0-float64(len(compressed))/float64(len(body)))*10000) / 100
	return CompressionResult{
		Body:           compressed,
		OriginalSize:   len(body),
		CompressedSize: len(compressed),
		SavingsPercent: savings,
	}, true
}
