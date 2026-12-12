// Provenance: ported from src/Traits/FormatsBytes.php in
// renatomarinho/laravel-page-speed v4.4.4 (MIT).

package pagespeed

import (
	"math"
	"strconv"
	"strings"
)

var byteUnits = [...]string{"B", "KB", "MB", "GB", "TB"}

// FormatBytes formats a byte count in human-readable B/KB/MB/GB/TB units,
// rounded to at most two decimal places with trailing fractional zeros trimmed.
// Negative inputs are clamped to 0.
//
// PHP equivalent: VinkiusLabs\LaravelPageSpeed\Traits\FormatsBytes::formatBytes($bytes).
func FormatBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	f := float64(bytes)
	pow := int(math.Floor(math.Log(f) / math.Log(1024)))
	if pow < 0 {
		pow = 0
	}
	if pow >= len(byteUnits) {
		pow = len(byteUnits) - 1
	}
	divisor := math.Pow(1024, float64(pow))
	scaled := math.Round((f/divisor)*100) / 100
	formatted := strconv.FormatFloat(scaled, 'f', 2, 64)
	formatted = strings.TrimRight(formatted, "0")
	formatted = strings.TrimRight(formatted, ".")
	return formatted + " " + byteUnits[pow]
}
