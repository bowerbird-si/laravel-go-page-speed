package pagespeed_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCorePackageHasNoFrameworkImports verifies the root package stays free of
// go.laravel.com imports so 32-bit GOARCH=386 builds stay clean.
func TestCorePackageHasNoFrameworkImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Clean(name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if path == "go.laravel.com" || strings.HasPrefix(path, "go.laravel.com/") {
				t.Fatalf("root core file %s imports framework package %q", name, path)
			}
		}
	}
}
