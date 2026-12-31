package vendor

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avery/personal-code-library/internal/model"
)

func writeLibEntry(t *testing.T, libRoot string, meta model.EntryMeta, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(libRoot, "pkg", filepath.FromSlash(meta.ID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	hash, err := computeDirHash(dir)
	if err != nil {
		t.Fatalf("hash %s: %v", dir, err)
	}
	meta.Quality.ContentHash = hash
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), data, 0o644); err != nil {
		t.Fatalf("write meta.json: %v", err)
	}
	return dir
}

func TestVendorSingleAndPackageRename(t *testing.T) {
	libRoot := t.TempDir()
	projRoot := t.TempDir()

	if err := os.WriteFile(filepath.Join(projRoot, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	writeLibEntry(t, libRoot, model.EntryMeta{
		SchemaVersion: 1,
		ID:            "mathx/add",
		Language:      "go",
		Category:      "mathx",
		Name:          "add",
		Version:       "1.0.0",
		Go: &model.GoMeta{
			PackageName:  "add",
			ImportPath:   "pcl.local/library/pkg/mathx/add",
			MinGoVersion: "1.24",
			StdlibOnly:   true,
			ExternalDeps: []string{"github.com/missing/dep"},
		},
	}, map[string]string{
		"add.go":      "package add\n\n// Sum returns a + b.\nfunc Sum(a, b int) int { return a + b }\n",
		"add_test.go": "package add_test\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {}\n",
	})

	into := filepath.Join(projRoot, "internal", "myadd")
	res, err := Vendor(VendorOptions{
		LibraryRoot:   libRoot,
		LibraryModule: "pcl.local/library",
		EntryID:       "mathx/add",
		IntoDir:       into,
		ProjectRoot:   projRoot,
		PackageName:   "myadd",
		WithTests:     true,
	})
	if err != nil {
		t.Fatalf("Vendor error: %v", err)
	}
	if len(res.VendoredPackages) != 1 {
		t.Fatalf("expected 1 vendored package, got %d", len(res.VendoredPackages))
	}
	if res.TargetModule != "example.com/app" {
		t.Errorf("TargetModule = %q, want example.com/app", res.TargetModule)
	}
	if len(res.MissingExternalDeps) != 1 || res.MissingExternalDeps[0] != "github.com/missing/dep" {
		t.Errorf("MissingExternalDeps = %v, want [github.com/missing/dep]", res.MissingExternalDeps)
	}

	addSrc, err := os.ReadFile(filepath.Join(into, "add.go"))
	if err != nil {
		t.Fatalf("read vendored add.go: %v", err)
	}
	got := string(addSrc)
	if !strings.Contains(got, "package myadd") {
		t.Errorf("expected package myadd, got:\n%s", got)
	}
	if !strings.Contains(got, "// Code vendored from Personal Code Library (pcl).") {
		t.Errorf("missing provenance header:\n%s", got)
	}

	testSrc, err := os.ReadFile(filepath.Join(into, "add_test.go"))
	if err != nil {
		t.Fatalf("read vendored add_test.go: %v", err)
	}
	if !strings.Contains(string(testSrc), "package myadd_test") {
		t.Errorf("expected package myadd_test, got:\n%s", string(testSrc))
	}

	if _, err := os.Stat(filepath.Join(projRoot, ManifestFileName)); err != nil {
		t.Errorf("expected %s to exist: %v", ManifestFileName, err)
	}
}

func TestVendorTransitiveDepsCompilesAndPassesGoTest(t *testing.T) {
	libRoot := t.TempDir()
	projRoot := t.TempDir()

	if err := os.WriteFile(filepath.Join(projRoot, "go.mod"), []byte("module example.com/consumer\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	writeLibEntry(t, libRoot, model.EntryMeta{
		SchemaVersion: 1,
		ID:            "core/errs",
		Language:      "go",
		Category:      "core",
		Name:          "errs",
		Version:       "1.0.0",
		Go: &model.GoMeta{
			PackageName:  "errs",
			ImportPath:   "pcl.local/library/pkg/core/errs",
			MinGoVersion: "1.24",
			StdlibOnly:   true,
		},
	}, map[string]string{
		"errs.go": `package errs

import "errors"

// Wrap attaches a prefix to an error.
func Wrap(prefix string, err error) error {
	if err == nil {
		return nil
	}
	return errors.New(prefix + ": " + err.Error())
}
`,
	})

	writeLibEntry(t, libRoot, model.EntryMeta{
		SchemaVersion: 1,
		ID:            "resilience/guard",
		Language:      "go",
		Category:      "resilience",
		Name:          "guard",
		Version:       "1.0.0",
		Go: &model.GoMeta{
			PackageName:  "guard",
			ImportPath:   "pcl.local/library/pkg/resilience/guard",
			MinGoVersion: "1.24",
			StdlibOnly:   true,
			InternalDeps: []string{"core/errs"},
		},
	}, map[string]string{
		"guard.go": `package guard

import "pcl.local/library/pkg/core/errs"

// Run invokes fn and wraps any returned error.
func Run(fn func() error) error {
	return errs.Wrap("guard", fn())
}
`,
		"guard_test.go": `package guard

import (
	"errors"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	err := Run(func() error { return errors.New("boom") })
	if err == nil || !strings.Contains(err.Error(), "guard: boom") {
		t.Fatalf("unexpected err: %v", err)
	}
}
`,
	})

	into := filepath.Join(projRoot, "internal", "vendorlib")
	res, err := Vendor(VendorOptions{
		LibraryRoot:   libRoot,
		LibraryModule: "pcl.local/library",
		EntryID:       "resilience/guard",
		IntoDir:       into,
		ProjectRoot:   projRoot,
		WithTests:     true,
	})
	if err != nil {
		t.Fatalf("Vendor transitive error: %v", err)
	}
	if len(res.VendoredPackages) != 2 {
		t.Fatalf("expected 2 vendored packages, got %d", len(res.VendoredPackages))
	}

	guardSrc, err := os.ReadFile(filepath.Join(into, "guard", "guard.go"))
	if err != nil {
		t.Fatalf("read guard.go: %v", err)
	}
	if !strings.Contains(string(guardSrc), `"example.com/consumer/internal/vendorlib/errs"`) {
		t.Errorf("expected rewritten internal import, got:\n%s", string(guardSrc))
	}

	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = projRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go test ./... in vendored project failed: %v\n%s", err, string(out))
	}
}

func TestDiffAndSyncProject(t *testing.T) {
	libRoot := t.TempDir()
	projRoot := t.TempDir()

	if err := os.WriteFile(filepath.Join(projRoot, "go.mod"), []byte("module example.com/syncapp\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	meta := model.EntryMeta{
		SchemaVersion: 1,
		ID:            "util/greet",
		Language:      "go",
		Category:      "util",
		Name:          "greet",
		Version:       "1.0.0",
		Go: &model.GoMeta{
			PackageName:  "greet",
			ImportPath:   "pcl.local/library/pkg/util/greet",
			MinGoVersion: "1.24",
			StdlibOnly:   true,
		},
	}
	writeLibEntry(t, libRoot, meta, map[string]string{
		"greet.go": "package greet\n\nfunc Hello() string { return \"v1\" }\n",
	})

	into := filepath.Join(projRoot, "internal", "greet")
	if _, err := Vendor(VendorOptions{
		LibraryRoot:   libRoot,
		LibraryModule: "pcl.local/library",
		EntryID:       "util/greet",
		IntoDir:       into,
		ProjectRoot:   projRoot,
	}); err != nil {
		t.Fatalf("initial Vendor error: %v", err)
	}

	// Up-to-date
	diffs, err := DiffProject(libRoot, projRoot)
	if err != nil {
		t.Fatalf("DiffProject error: %v", err)
	}
	if len(diffs) != 1 || diffs[0].Status != "up-to-date" {
		t.Fatalf("expected up-to-date, got %+v", diffs)
	}

	// Local modification
	greetFile := filepath.Join(into, "greet.go")
	if err := os.WriteFile(greetFile, []byte("package greet\n\nfunc Hello() string { return \"local\" }\n"), 0o644); err != nil {
		t.Fatalf("edit local file: %v", err)
	}
	diffs, err = DiffProject(libRoot, projRoot)
	if err != nil {
		t.Fatalf("DiffProject after local edit error: %v", err)
	}
	if diffs[0].Status != "locally-modified" {
		t.Fatalf("expected locally-modified, got %+v", diffs[0])
	}

	// Upstream update -> diverged
	meta.Version = "1.1.0"
	writeLibEntry(t, libRoot, meta, map[string]string{
		"greet.go": "package greet\n\nfunc Hello() string { return \"v2\" }\n",
	})
	diffs, err = DiffProject(libRoot, projRoot)
	if err != nil {
		t.Fatalf("DiffProject diverged error: %v", err)
	}
	if diffs[0].Status != "diverged" {
		t.Fatalf("expected diverged, got %+v", diffs[0])
	}

	// Sync without force refuses overwrite
	sres, err := SyncProject(libRoot, "pcl.local/library", projRoot, "util/greet", false)
	if err != nil {
		t.Fatalf("SyncProject(force=false) error: %v", err)
	}
	if len(sres) != 1 || sres[0].Status != "diverged" {
		t.Fatalf("expected refused diverged result, got %+v", sres)
	}
	content, _ := os.ReadFile(greetFile)
	if !strings.Contains(string(content), "local") {
		t.Fatalf("expected local file to be preserved without --force, got:\n%s", string(content))
	}

	// Sync with force overwrites
	sres, err = SyncProject(libRoot, "pcl.local/library", projRoot, "util/greet", true)
	if err != nil {
		t.Fatalf("SyncProject(force=true) error: %v", err)
	}
	if len(sres) != 1 || sres[0].Status != "updated" || sres[0].NewVersion != "1.1.0" {
		t.Fatalf("expected updated 1.1.0 result, got %+v", sres)
	}
	content, _ = os.ReadFile(greetFile)
	if !strings.Contains(string(content), "v2") {
		t.Fatalf("expected updated v2 content after --force, got:\n%s", string(content))
	}
}
