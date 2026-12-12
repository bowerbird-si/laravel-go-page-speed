package pagespeed_test

import (
	"fmt"
	"strings"

	pagespeed "github.com/bowerbird-si/laravel-go-page-speed"
)

func ExampleDefaultPipeline() {
	html := `<!DOCTYPE html>
<html>
<head>
    <!-- meta comment -->
    <title>Welcome</title>
</head>
<body>
    <div style="color: red; padding: 10px;">
        <a href="https://example.com/docs">Docs</a>
    </div>
    <form method="get">
        <input type="text" disabled="true"/>
    </form>
    <script src="https://cdn.example.com/app.js"></script>
</body>
</html>`

	optimized, err := pagespeed.DefaultPipeline().Run(html)
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Contains(optimized, `<style>.page_speed_1{ color: red; padding: 10px; }</style>`))
	fmt.Println(strings.Contains(optimized, `<link rel="dns-prefetch" href="//example.com">`))
	fmt.Println(strings.Contains(optimized, `src=//cdn.example.com/app.js defer></script>`))
	// Output:
	// true
	// true
	// true
}

func ExampleMinifyJSON() {
	out, err := pagespeed.MinifyJSON("{\n  \"id\": 1,\n  \"url\": \"https://example.com/docs\"\n}")
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output:
	// {"id":1,"url":"https://example.com/docs"}
}
