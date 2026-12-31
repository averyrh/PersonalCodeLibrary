package golang

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/avery/personal-code-library/internal/model"
)

func TestIsStdlibImport(t *testing.T) {
	if !IsStdlibImport("fmt") {
		t.Error("expected fmt to be stdlib")
	}
	if !IsStdlibImport("context") {
		t.Error("expected context to be stdlib")
	}
	if !IsStdlibImport("net/http") {
		t.Error("expected net/http to be stdlib")
	}
	if IsStdlibImport("github.com/avery/personal-code-library/pkg/foo") {
		t.Error("expected github.com module not to be stdlib")
	}
	if IsStdlibImport("") {
		t.Error("expected empty string not to be stdlib")
	}
}

func TestInspectDirGenericsDocsAndExamples(t *testing.T) {
	dir := t.TempDir()
	src := `// Package sample provides generic helpers.
package sample

import (
	"fmt"
	"pcl.local/library/pkg/core/errs"
	"github.com/example/ext"
)

// DefaultLimit is the default batch size.
const DefaultLimit = 10

// GlobalErr is a sentinel error.
var GlobalErr = errs.New("boom")

// Box holds a value of type T.
type Box[T any] struct {
	Value T
}

// Get returns the contained value.
func (b Box[T]) Get() T {
	return b.Value
}

// Map transforms a slice using fn.
func Map[A, B any](in []A, fn func(A) B) []B {
	_ = fmt.Sprintf("%v", ext.Version)
	return nil
}

func UndocumentedHelper() {}
`
	testSrc := `package sample_test

import (
	"fmt"
	"testing"
)

func TestSomething(t *testing.T) {}

func ExampleMap() {
	fmt.Println("ok")
	// Output: ok
}
`
	if err := os.WriteFile(filepath.Join(dir, "sample.go"), []byte(src), 0o644); err != nil {
		t.Fatalf("write sample.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sample_test.go"), []byte(testSrc), 0o644); err != nil {
		t.Fatalf("write sample_test.go: %v", err)
	}

	info, err := InspectDir(dir, "pcl.local/library")
	if err != nil {
		t.Fatalf("InspectDir error: %v", err)
	}

	if info.PackageName != "sample" {
		t.Errorf("PackageName = %q, want sample", info.PackageName)
	}
	if !strings.Contains(info.PackageDoc, "generic helpers") {
		t.Errorf("PackageDoc = %q, missing expected text", info.PackageDoc)
	}
	if !reflect.DeepEqual(info.StdlibImports, []string{"fmt"}) {
		t.Errorf("StdlibImports = %v, want [fmt]", info.StdlibImports)
	}
	if !reflect.DeepEqual(info.InternalImports, []string{"pcl.local/library/pkg/core/errs"}) {
		t.Errorf("InternalImports = %v", info.InternalImports)
	}
	if !reflect.DeepEqual(info.ExternalImports, []string{"github.com/example/ext"}) {
		t.Errorf("ExternalImports = %v", info.ExternalImports)
	}
	if !info.HasTests || !info.HasExamples {
		t.Errorf("HasTests=%v HasExamples=%v, want both true", info.HasTests, info.HasExamples)
	}
	if _, ok := info.ExampleSnippets["ExampleMap"]; !ok {
		t.Errorf("ExampleSnippets missing ExampleMap: %v", info.ExampleSnippets)
	}
	if len(info.MissingDocSymbols) != 1 || info.MissingDocSymbols[0] != "UndocumentedHelper" {
		t.Errorf("MissingDocSymbols = %v, want [UndocumentedHelper]", info.MissingDocSymbols)
	}
	if len(info.ExportedSymbols) != 6 {
		t.Errorf("len(ExportedSymbols) = %d, want 6: %+v", len(info.ExportedSymbols), info.ExportedSymbols)
	}
	if info.DocCoveragePct < 83 || info.DocCoveragePct > 84 {
		t.Errorf("DocCoveragePct = %.2f, want ~83.33", info.DocCoveragePct)
	}

	// Verify generic signature was preserved.
	foundMap := false
	for _, sym := range info.ExportedSymbols {
		if sym.Name == "Map" {
			foundMap = true
			if !strings.Contains(sym.Signature, "[A, B any]") {
				t.Errorf("Map signature missing generics: %q", sym.Signature)
			}
		}
	}
	if !foundMap {
		t.Error("Map symbol not found")
	}
}

func TestDiffAPI(t *testing.T) {
	oldSyms := []model.ExportedSymbol{
		{Kind: "func", Name: "Foo", Signature: "func Foo(a int) error"},
		{Kind: "func", Name: "Bar", Signature: "func Bar()"},
		{Kind: "type", Name: "Cfg", Signature: "type Cfg struct{}"},
	}

	// Identical -> patch
	d := DiffAPI(oldSyms, oldSyms)
	if d.RecommendedBump != "patch" || len(d.Breaking) != 0 || len(d.Added) != 0 {
		t.Errorf("identical diff = %+v, want patch", d)
	}

	// Addition -> minor
	withAdd := append(append([]model.ExportedSymbol{}, oldSyms...), model.ExportedSymbol{
		Kind: "func", Name: "Baz", Signature: "func Baz() int",
	})
	d = DiffAPI(oldSyms, withAdd)
	if d.RecommendedBump != "minor" || len(d.Added) != 1 || len(d.Breaking) != 0 {
		t.Errorf("addition diff = %+v, want minor", d)
	}

	// Removal + signature change + kind change -> major
	broken := []model.ExportedSymbol{
		{Kind: "func", Name: "Foo", Signature: "func Foo(a string) error"},
		{Kind: "var", Name: "Cfg", Signature: "var Cfg int"},
	}
	d = DiffAPI(oldSyms, broken)
	if d.RecommendedBump != "major" || len(d.Breaking) != 3 {
		t.Errorf("breaking diff = %+v, want major with 3 breaking changes", d)
	}
}

func TestRewriteFilePackageImportsAndBuildConstraints(t *testing.T) {
	src := `//go:build linux || darwin
// +build linux darwin

// Package orig does things.
package orig

import (
	"fmt"
	alias "pcl.local/library/pkg/core/util"
)

func Hello() {
	fmt.Println(alias.Name())
}
`
	out, err := RewriteFile("orig.go", []byte(src), RewriteOptions{
		NewPackageName: "custom",
		ImportMap: map[string]string{
			"pcl.local/library/pkg/core/util": "example.com/app/internal/util",
		},
		HeaderLines: []string{
			"// Code vendored by pcl from core/orig@1.0.0. DO NOT EDIT.",
			"// Source hash: deadbeef",
		},
	})
	if err != nil {
		t.Fatalf("RewriteFile error: %v", err)
	}
	got := string(out)

	// Build constraints must appear BEFORE injected HeaderLines.
	buildIdx := strings.Index(got, "//go:build linux || darwin")
	plusBuildIdx := strings.Index(got, "// +build linux darwin")
	headerIdx := strings.Index(got, "// Code vendored by pcl")
	pkgIdx := strings.Index(got, "package custom")

	if buildIdx < 0 || plusBuildIdx < 0 || headerIdx < 0 || pkgIdx < 0 {
		t.Fatalf("missing expected sections in output:\n%s", got)
	}
	if !(buildIdx < plusBuildIdx && plusBuildIdx < headerIdx && headerIdx < pkgIdx) {
		t.Errorf("incorrect ordering in output:\n%s", got)
	}
	if !strings.Contains(got, "// +build linux darwin\n\n// Code vendored by pcl") {
		t.Errorf("expected blank line separating build constraints and header:\n%s", got)
	}
	if !strings.Contains(got, `alias "example.com/app/internal/util"`) {
		t.Errorf("import alias or rewritten path missing:\n%s", got)
	}
}

func TestRewriteFileBlackBoxTestPackage(t *testing.T) {
	src := `package retry_test

import "testing"

func TestOk(t *testing.T) {}
`
	out, err := RewriteFile("retry_test.go", []byte(src), RewriteOptions{
		NewPackageName: "myretry",
	})
	if err != nil {
		t.Fatalf("RewriteFile error: %v", err)
	}
	if !strings.Contains(string(out), "package myretry_test") {
		t.Errorf("expected package myretry_test, got:\n%s", string(out))
	}
}
