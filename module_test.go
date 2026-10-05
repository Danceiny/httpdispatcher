package httpdispatcher

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// This module must be usable without hotel. Building it from the monorepo root
// does not prove that: from there `hotel/...` resolves, so a nested package that
// imports it still compiles. Building the module on its own does (the import
// cannot be resolved), and these tests state the rule where a reviewer sees it,
// including for files the default build skips (build tags) and for go.mod, where
// the quick way to silence the build error is to require hotel.

func isHotelPath(importPath string) bool {
	return importPath == "hotel" || strings.HasPrefix(importPath, "hotel/")
}

// hotelImports returns the hotel import paths in a Go source file.
func hotelImports(filename string, src any) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), filename, src, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err == nil && isHotelPath(path) {
			found = append(found, path)
		}
	}
	return found, nil
}

// goModMentionsHotel reports whether a go.mod requires, replaces or excludes the
// hotel module.
func goModMentionsHotel(goMod string) bool {
	for _, line := range strings.Split(goMod, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		for _, field := range strings.Fields(line) {
			if isHotelPath(field) {
				return true
			}
		}
	}
	return false
}

func TestModuleImportsNothingFromHotel(t *testing.T) {
	var violations []string
	files := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		files++
		found, err := hotelImports(path, nil)
		if err != nil {
			return err
		}
		for _, imp := range found {
			violations = append(violations, path+" imports "+imp)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 3 {
		t.Fatalf("the scan saw only %d Go files; it is not looking at the module", files)
	}
	if len(violations) > 0 {
		t.Fatalf("this module must not import hotel; ask the host for it through a function value or an interface "+
			"it installs (see AGENTS.md):\n%s", strings.Join(violations, "\n"))
	}
}

func TestModuleDoesNotRequireHotel(t *testing.T) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if goModMentionsHotel(string(data)) {
		t.Fatal("go.mod mentions the hotel module; this module must build without it")
	}
}

// TestBoundaryChecksCanFail proves the two checks above are not vacuous.
func TestBoundaryChecksCanFail(t *testing.T) {
	found, err := hotelImports("x.go", "package p\nimport (\n\t\"fmt\"\n\t\"hotel/common/log\"\n\t_ \"hotel\"\n)\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 {
		t.Fatalf("a file importing hotel/common/log and hotel must be flagged twice, got %v", found)
	}
	found, err = hotelImports("y.go", "package p\nimport (\n\t\"fmt\"\n\t\"hotelier/x\"\n\t\"github.com/x/hotel/y\"\n)\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Fatalf("lookalike paths must not be flagged, got %v", found)
	}

	for name, goMod := range map[string]string{
		"require line":  "module m\nrequire hotel v0.0.0\n",
		"require block": "module m\nrequire (\n\thotel v0.0.0-00010101000000-000000000000\n)\n",
		"replace":       "module m\nreplace hotel => ../..\n",
	} {
		if !goModMentionsHotel(goMod) {
			t.Fatalf("%s: a go.mod that mentions hotel must be flagged", name)
		}
	}
	if goModMentionsHotel("module github.com/Danceiny/httpdispatcher\n\n// hotel is the host, not a dependency\nrequire github.com/redis/go-redis/v9 v9.20.1\n") {
		t.Fatal("a comment and unrelated requirements must not be flagged")
	}
}
