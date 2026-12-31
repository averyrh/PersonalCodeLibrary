package quality

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
)

func mustInspect(t *testing.T, dir string) *golang.PackageInfo {
	t.Helper()
	info, err := golang.InspectDir(dir, "pcl.local/library")
	if err != nil {
		t.Fatalf("InspectDir(%s): %v", dir, err)
	}
	return info
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func hasRule(findings []model.QualityFinding, rule string) bool {
	for _, f := range findings {
		if f.Rule == rule {
			return true
		}
	}
	return false
}

func baseCleanMeta(category, name string) *model.EntryMeta {
	return &model.EntryMeta{
		SchemaVersion: model.SchemaVersion,
		ID:            category + "/" + name,
		Language:      "go",
		Category:      category,
		Name:          name,
		Version:       "0.1.0",
		Title:         "Sample Entry",
		Summary:       "A sample package used for testing.",
		Stability:     "stable",
	}
}

func TestValidateGoPackageCleanPass(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "sample.go", `// Package sample provides simple arithmetic helpers.
package sample

// Add returns the sum of a and b.
func Add(a, b int) int {
	return a + b
}
`)
	writeFile(t, dir, "sample_test.go", `package sample

import "testing"

func TestAdd(t *testing.T) {
	if got := Add(2, 3); got != 5 {
		t.Fatalf("Add(2, 3) = %d, want 5", got)
	}
}
`)

	called := false
	report, err := ValidateGoPackage(context.Background(), ValidateOptions{
		Dir:           dir,
		Category:      "math",
		Name:          "sample",
		LibraryModule: "pcl.local/library",
		Policy:        config.DefaultPolicy(),
		Meta:          baseCleanMeta("math", "sample"),
		FindSimilar: func(candidate model.EntryMeta, limit int) []model.SimilarMatch {
			called = true
			return []model.SimilarMatch{
				{ID: "math/other", Title: "Other", Score: 0.75, Reason: "overlapping tags"},
				{ID: candidate.ID, Title: "Self", Score: 1.0, Reason: "exact self"},
			}
		},
	})
	if err != nil {
		t.Fatalf("ValidateGoPackage error: %v", err)
	}
	if !report.Passed {
		t.Fatalf("expected clean pass, got errors: %+v", report.Errors)
	}
	if !report.Metrics.GofmtClean || !report.Metrics.GoVetClean || !report.Metrics.TestsPassed {
		t.Fatalf("unexpected metrics: %+v", report.Metrics)
	}
	if report.Metrics.CoveragePct != 100 {
		t.Fatalf("expected 100%% coverage, got %.1f%%", report.Metrics.CoveragePct)
	}
	if report.Metrics.DocCoveragePct != 100 {
		t.Fatalf("expected 100%% doc coverage, got %.1f%%", report.Metrics.DocCoveragePct)
	}
	if !called || len(report.SimilarEntries) != 1 || !hasRule(report.Warnings, "similar-entry") {
		t.Fatalf("expected 1 similar entry warning (excluding self), got %+v / %+v", report.SimilarEntries, report.Warnings)
	}
}

func TestValidateGoPackageGofmtAndFix(t *testing.T) {
	dir := t.TempDir()
	unformatted := `// Package fmtcheck tests formatting.
package fmtcheck

// Val returns x.
func Val( x   int ) int {
return x
}
`
	writeFile(t, dir, "fmtcheck.go", unformatted)
	writeFile(t, dir, "fmtcheck_test.go", `package fmtcheck

import "testing"

func TestVal(t *testing.T) {
	if Val(1) != 1 {
		t.Fatal("unexpected")
	}
}
`)

	report, err := ValidateGoPackage(context.Background(), ValidateOptions{
		Dir:       dir,
		Policy:    config.DefaultPolicy(),
		SkipTests: true,
	})
	if err != nil {
		t.Fatalf("ValidateGoPackage error: %v", err)
	}
	if report.Passed || !hasRule(report.Errors, "gofmt") {
		t.Fatalf("expected gofmt error, got passed=%v errors=%+v", report.Passed, report.Errors)
	}

	fixedReport, err := ValidateGoPackage(context.Background(), ValidateOptions{
		Dir:       dir,
		Policy:    config.DefaultPolicy(),
		Fix:       true,
		SkipTests: true,
	})
	if err != nil {
		t.Fatalf("ValidateGoPackage --fix error: %v", err)
	}
	if !fixedReport.Passed || !fixedReport.Metrics.GofmtClean {
		t.Fatalf("expected pass after --fix, got errors=%+v metrics=%+v", fixedReport.Errors, fixedReport.Metrics)
	}
}

func TestValidateGoPackageASTRulesAndAllowDirective(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "bad.go", `package bad

import (
	"fmt"
	"log"
)

func init() {}

// MissingPrefix is not starting with the right word.
// Actually wrong prefix.
func WrongPrefix(a, b, c, d, e, f int) int {
	fmt.Println(a)
	log.Printf("%d", b)
	// TODO fix this later
	//pcl:allow panic
	panic("boom")
}

// AllowedPanic intentionally uses panic with an auditable reason.
func AllowedPanic() {
	//pcl:allow panic required by test fixture
	panic("allowed")
}

// MustParse is allowed to panic.
func MustParse() {
	panic("must")
}

func NoDoc() int {
	return 1
}
`)

	policy := config.DefaultPolicy()
	report, err := ValidateGoPackage(context.Background(), ValidateOptions{
		Dir:       dir,
		Category:  "util",
		Name:      "bad",
		Policy:    policy,
		SkipTests: true,
	})
	if err != nil {
		t.Fatalf("ValidateGoPackage error: %v", err)
	}

	for _, rule := range []string{"package-doc", "godoc-missing", "panic", "debug-io", "todo-comment", "allow-directive"} {
		if !hasRule(report.Errors, rule) {
			t.Errorf("expected error rule %q, got errors: %+v", rule, report.Errors)
		}
	}
	for _, rule := range []string{"init-func", "param-count"} {
		if !hasRule(report.Warnings, rule) {
			t.Errorf("expected warning rule %q, got warnings: %+v", rule, report.Warnings)
		}
	}

	// Ensure AllowedPanic and MustParse did NOT emit panic errors.
	for _, f := range report.Errors {
		if f.Rule == "panic" && (f.Symbol == "AllowedPanic" || f.Symbol == "MustParse") {
			t.Errorf("unexpected panic error on %s: %+v", f.Symbol, f)
		}
	}
}

func TestValidateGoPackageDebugIORelaxedForCLIAndLogging(t *testing.T) {
	for _, cat := range []string{"cli", "logging"} {
		t.Run(cat, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "io.go", `// Package iohelper writes output.
package iohelper

import "fmt"

// Greet prints a greeting.
func Greet() {
	fmt.Println("hi")
}
`)
			report, err := ValidateGoPackage(context.Background(), ValidateOptions{
				Dir:       dir,
				Category:  cat,
				Name:      "iohelper",
				Policy:    config.DefaultPolicy(),
				SkipTests: true,
			})
			if err != nil {
				t.Fatalf("ValidateGoPackage error: %v", err)
			}
			if hasRule(report.Errors, "debug-io") {
				t.Fatalf("expected debug-io relaxed for category %s, got %+v", cat, report.Errors)
			}
		})
	}
}

func TestValidateGoPackageComplexityNestingAndFuncLines(t *testing.T) {
	dir := t.TempDir()

	var body strings.Builder
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&body, "\tif x == %d {\n\t\tx++\n\t}\n", i)
	}

	writeFile(t, dir, "complex.go", `// Package complex checks readability thresholds.
package complex

// FlatElseIf stays at nesting depth 1.
func FlatElseIf(x int) int {
	if x == 1 {
		return 1
	} else if x == 2 {
		return 2
	} else if x == 3 {
		return 3
	} else if x == 4 {
		return 4
	}
	return 0
}

// DeepNest exceeds max nesting depth.
func DeepNest(x int) int {
	if x > 0 {
		for i := 0; i < x; i++ {
			switch i {
			case 1:
				if i == 1 {
					return i
				}
			}
		}
	}
	return 0
}

// TooComplex exceeds max cyclomatic complexity.
func TooComplex(x int) int {
`+body.String()+`	return x
}
`)

	policy := config.DefaultPolicy()
	policy.WarnCyclomatic = 3
	policy.MaxCyclomatic = 5
	policy.WarnNestingDepth = 2
	policy.MaxNestingDepth = 3
	policy.WarnFuncLines = 6
	policy.MaxFuncLines = 12

	report, err := ValidateGoPackage(context.Background(), ValidateOptions{
		Dir:       dir,
		Policy:    policy,
		SkipTests: true,
	})
	if err != nil {
		t.Fatalf("ValidateGoPackage error: %v", err)
	}

	for _, rule := range []string{"cyclomatic", "nesting-depth", "func-lines"} {
		if !hasRule(report.Errors, rule) {
			t.Errorf("expected error rule %q, got errors: %+v", rule, report.Errors)
		}
	}

	// Verify FlatElseIf did NOT trigger nesting-depth warning or error.
	for _, f := range append(append([]model.QualityFinding{}, report.Errors...), report.Warnings...) {
		if f.Rule == "nesting-depth" && f.Symbol == "FlatElseIf" {
			t.Errorf("flat else-if chain should stay at depth 1, got finding: %+v", f)
		}
	}
}

func TestValidateGoPackagePortability(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "port.go", `// Package port checks portability rules.
package port

import (
	"example.com/some/internal/secret"
	"github.com/example/extpkg"
)

// Use references imported packages and hardcoded paths.
func Use() string {
	_ = secret.Value
	_ = extpkg.Value
	return `+"`"+`C:\Users\alice\file.txt`+"`"+` + "/Users/bob/file" + "/home/carol/file"
}
`)

	policy := config.DefaultPolicy()
	policy.AllowExternalDeps = false

	res, err := checkPortability(dir, mustInspect(t, dir), policy, newAllowIndex())
	if err != nil {
		t.Fatalf("checkPortability error: %v", err)
	}
	if !hasRule(res.errors, "coupled-import") {
		t.Errorf("expected coupled-import error, got %+v", res.errors)
	}
	if !hasRule(res.errors, "external-dep") {
		t.Errorf("expected external-dep error when AllowExternalDeps=false, got %+v", res.errors)
	}
	pathCount := 0
	for _, f := range res.errors {
		if f.Rule == "hardcoded-path" {
			pathCount++
		}
	}
	if pathCount != 3 {
		t.Errorf("expected 3 hardcoded-path errors, got %d (%+v)", pathCount, res.errors)
	}

	policy.AllowExternalDeps = true
	res2, err := checkPortability(dir, mustInspect(t, dir), policy, newAllowIndex())
	if err != nil {
		t.Fatalf("checkPortability error: %v", err)
	}
	if !hasRule(res2.warnings, "external-dep") {
		t.Errorf("expected external-dep warning when AllowExternalDeps=true, got %+v", res2.warnings)
	}
}

func TestValidateGoPackageCoverageAndIntraLibraryImport(t *testing.T) {
	libRoot := t.TempDir()
	libMod := "pcl.local/library"

	helperDir := filepath.Join(libRoot, "pkg", "core", "helper")
	writeFile(t, helperDir, "helper.go", `// Package helper provides a greeting string.
package helper

// Hello returns a greeting for name.
func Hello(name string) string {
	return "hello " + name
}
`)
	writeFile(t, libRoot, "go.mod", "module "+libMod+"\n\ngo 1.24\n")

	candDir := filepath.Join(libRoot, "pkg", "app", "greeter")
	writeFile(t, candDir, "greeter.go", `// Package greeter formats greetings using helper.
package greeter

import "pcl.local/library/pkg/core/helper"

// Greet returns a greeting.
func Greet(name string) string {
	return helper.Hello(name)
}
`)
	writeFile(t, candDir, "greeter_test.go", `package greeter

import "testing"

func TestGreet(t *testing.T) {
	if got := Greet("go"); got != "hello go" {
		t.Fatalf("Greet(go) = %q", got)
	}
}
`)

	report, err := ValidateGoPackage(context.Background(), ValidateOptions{
		Dir:           candDir,
		Category:      "app",
		Name:          "greeter",
		LibraryRoot:   libRoot,
		LibraryModule: libMod,
		Policy:        config.DefaultPolicy(),
		Meta:          baseCleanMeta("app", "greeter"),
	})
	if err != nil {
		t.Fatalf("ValidateGoPackage error: %v", err)
	}
	if !report.Passed {
		t.Fatalf("expected intra-library package to pass, got errors: %+v", report.Errors)
	}
	if report.Metrics.CoveragePct != 100 {
		t.Fatalf("expected 100%% coverage, got %.1f%%", report.Metrics.CoveragePct)
	}
}

func TestValidateGoPackageLowCoverageAndMetadataErrors(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "cov.go", `// Package cov has an untested branch.
package cov

// Check returns 1 or 2.
func Check(flag bool) int {
	if flag {
		return 1
	}
	return 2
}
`)
	writeFile(t, dir, "cov_test.go", `package cov

import "testing"

func TestCheck(t *testing.T) {
	if Check(true) != 1 {
		t.Fatal("unexpected")
	}
}
`)

	policy := config.DefaultPolicy()
	policy.MinCoveragePct = 90
	badMeta := &model.EntryMeta{ID: "INVALID"}

	report, err := ValidateGoPackage(context.Background(), ValidateOptions{
		Dir:    dir,
		Policy: policy,
		Meta:   badMeta,
	})
	if err != nil {
		t.Fatalf("ValidateGoPackage error: %v", err)
	}
	if report.Passed {
		t.Fatal("expected failure for low coverage and invalid metadata")
	}
	if !hasRule(report.Errors, "coverage") {
		t.Errorf("expected coverage error, got %+v", report.Errors)
	}
	if !hasRule(report.Errors, "metadata") {
		t.Errorf("expected metadata error, got %+v", report.Errors)
	}
}
