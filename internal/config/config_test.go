package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultPolicy(t *testing.T) {
	p := DefaultPolicy()
	if p.MinCoveragePct != 75.0 {
		t.Errorf("MinCoveragePct = %v, want 75.0", p.MinCoveragePct)
	}
	if p.WarnCyclomatic != 10 || p.MaxCyclomatic != 15 {
		t.Errorf("Cyclomatic = %d/%d, want 10/15", p.WarnCyclomatic, p.MaxCyclomatic)
	}
	if p.WarnNestingDepth != 3 || p.MaxNestingDepth != 4 {
		t.Errorf("NestingDepth = %d/%d, want 3/4", p.WarnNestingDepth, p.MaxNestingDepth)
	}
	if p.WarnFuncLines != 60 || p.MaxFuncLines != 100 {
		t.Errorf("FuncLines = %d/%d, want 60/100", p.WarnFuncLines, p.MaxFuncLines)
	}
	if p.WarnParamCount != 5 {
		t.Errorf("WarnParamCount = %d, want 5", p.WarnParamCount)
	}
	if p.RequireExamples {
		t.Errorf("RequireExamples = true, want false")
	}
	if p.RequireDocPercent != 100.0 {
		t.Errorf("RequireDocPercent = %v, want 100.0", p.RequireDocPercent)
	}
	if !p.AllowExternalDeps {
		t.Errorf("AllowExternalDeps = false, want true")
	}
}

func TestResolveHome(t *testing.T) {
	t.Setenv("PCL_HOME", "/env/pcl")

	got, err := ResolveHome("/override/pcl")
	if err != nil {
		t.Fatalf("ResolveHome(override) error: %v", err)
	}
	if got != filepath.Clean("/override/pcl") {
		t.Errorf("ResolveHome(override) = %q, want %q", got, filepath.Clean("/override/pcl"))
	}

	got, err = ResolveHome("")
	if err != nil {
		t.Fatalf("ResolveHome(env) error: %v", err)
	}
	if got != filepath.Clean("/env/pcl") {
		t.Errorf("ResolveHome(env) = %q, want %q", got, filepath.Clean("/env/pcl"))
	}

	t.Setenv("PCL_HOME", "")
	got, err = ResolveHome("")
	if err != nil {
		t.Fatalf("ResolveHome(default) error: %v", err)
	}
	if filepath.Base(got) != ".pcl" {
		t.Errorf("ResolveHome(default) = %q, expected base .pcl", got)
	}
}

func TestLoadAbsentReturnsDefault(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load(absent) error: %v", err)
	}
	want := DefaultConfig(dir)
	if cfg != want {
		t.Errorf("Load(absent) = %+v, want %+v", cfg, want)
	}
}

func TestLoadMergesPartialConfig(t *testing.T) {
	dir := t.TempDir()
	partial := `{
  "module_path": "example.com/my-lib",
  "auto_commit": true,
  "policy": {
    "min_coverage_pct": 85,
    "allow_external_deps": false
  }
}`
	if err := os.WriteFile(ConfigPath(dir), []byte(partial), 0o644); err != nil {
		t.Fatalf("write partial config: %v", err)
	}

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load(partial) error: %v", err)
	}
	if cfg.ModulePath != "example.com/my-lib" {
		t.Errorf("ModulePath = %q, want example.com/my-lib", cfg.ModulePath)
	}
	if cfg.LibraryRoot != filepath.Join(dir, "library") {
		t.Errorf("LibraryRoot = %q, want default", cfg.LibraryRoot)
	}
	if !cfg.AutoCommit {
		t.Errorf("AutoCommit = false, want true")
	}
	if cfg.Policy.MinCoveragePct != 85 {
		t.Errorf("MinCoveragePct = %v, want 85", cfg.Policy.MinCoveragePct)
	}
	if cfg.Policy.AllowExternalDeps {
		t.Errorf("AllowExternalDeps = true, want false")
	}
	if cfg.Policy.WarnCyclomatic != 10 {
		t.Errorf("WarnCyclomatic = %d, want default 10", cfg.Policy.WarnCyclomatic)
	}
	if cfg.Policy.RequireDocPercent != 100.0 {
		t.Errorf("RequireDocPercent = %v, want default 100.0", cfg.Policy.RequireDocPercent)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested-pcl")
	cfg := DefaultConfig(dir)
	cfg.ModulePath = "github.com/test/lib"
	cfg.AutoCommit = true
	cfg.Policy.RequireExamples = true
	cfg.Policy.MinCoveragePct = 90.0

	if err := Save(dir, cfg); err != nil {
		t.Fatalf("Save error: %v", err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if loaded != cfg {
		t.Errorf("round-trip mismatch:\ngot:  %+v\nwant: %+v", loaded, cfg)
	}
}

func TestLoadInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(ConfigPath(dir), []byte("{invalid"), 0o644); err != nil {
		t.Fatalf("write invalid config: %v", err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("Load(invalid JSON) expected error, got nil")
	}
}
