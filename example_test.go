package pagespeed_test

import (
	"fmt"

	"github.com/bowerbird-si/laravel-go-page-speed"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	fmt.Println(pagespeed.Version != "")
	// Output: true
}
