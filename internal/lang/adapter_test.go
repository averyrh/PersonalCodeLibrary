package lang

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/quality"
)

func TestDefaultRegistry(t *testing.T) {
	reg := DefaultRegistry()
	for _, name := range []string{"go", "python", "typescript", "javascript", "sql", "shell", "rust"} {
		a, ok := reg.Get(name)
		if !ok {
			t.Errorf("expected adapter for %q", name)
			continue
		}
		if a.Language() != name {
			t.Errorf("adapter.Language() = %q, want %q", a.Language(), name)
		}
		if a.CommentPrefix() == "" {
			t.Errorf("adapter %q returned empty comment prefix", name)
		}
	}
	if len(reg.Languages()) < 7 {
		t.Errorf("expected at least 7 languages, got %v", reg.Languages())
	}
}

func TestGoAdapterInspectAndValidate(t *testing.T) {
	dir := t.TempDir()
	src := `// Package hello provides a greeting.
package hello

// World returns "world".
func World() string {
	return "world"
}
`
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	adapter := GoAdapter{}
	if err := adapter.InspectMetadata(dir); err != nil {
		t.Fatalf("InspectMetadata error: %v", err)
	}

	report, err := adapter.Validate(context.Background(), quality.ValidateOptions{
		Dir:       dir,
		Policy:    config.DefaultPolicy(),
		SkipTests: true,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if !report.Passed {
		t.Fatalf("expected GoAdapter pass, got errors: %+v", report.Errors)
	}
}

func TestGenericAdapterValidation(t *testing.T) {
	reg := DefaultRegistry()
	py, ok := reg.Get("python")
	if !ok {
		t.Fatal("missing python adapter")
	}

	cleanDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(cleanDir, "util.py"), []byte("def add(a, b):\n    return a + b\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cleanDir, "README.md"), []byte("# util\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cleanDir, "meta.json"), []byte("{}\n"), 0o644)

	if err := py.InspectMetadata(cleanDir); err != nil {
		t.Fatalf("InspectMetadata error: %v", err)
	}
	report, err := py.Validate(context.Background(), quality.ValidateOptions{Dir: cleanDir})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if !report.Passed {
		t.Fatalf("expected clean python entry to pass, got errors: %+v", report.Errors)
	}

	badDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(badDir, "empty.py"), []byte("   \n"), 0o644)
	_ = os.WriteFile(filepath.Join(badDir, "bad.py"), []byte("# TODO clean up\nPATH = '/home/alice/data'\n"), 0o644)

	badReport, err := py.Validate(context.Background(), quality.ValidateOptions{Dir: badDir})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if badReport.Passed {
		t.Fatal("expected bad python entry to fail")
	}

	rules := map[string]bool{}
	for _, f := range badReport.Errors {
		rules[f.Rule] = true
	}
	if !rules["empty-source"] || !rules["hardcoded-path"] {
		t.Fatalf("expected empty-source and hardcoded-path errors, got %+v", badReport.Errors)
	}

	warnRules := map[string]bool{}
	for _, f := range badReport.Warnings {
		warnRules[f.Rule] = true
	}
	if !warnRules["missing-meta"] || !warnRules["missing-readme"] || !warnRules["todo-comment"] {
		t.Fatalf("expected missing-meta, missing-readme, todo-comment warnings, got %+v", badReport.Warnings)
	}
}
