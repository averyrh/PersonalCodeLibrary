package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/model"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	root := filepath.Join(t.TempDir(), "library")
	cfg := config.Config{
		LibraryRoot: root,
		ModulePath:  "example.local/pcl",
		AutoCommit:  false,
	}
	return New(cfg)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestInitWithExamplesAndCatalog(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	if err := s.Init(ctx, true); err != nil {
		t.Fatalf("Init: %v", err)
	}

	for _, rel := range []string{"pkg", "_drafts", "lang", ".gitignore", "go.mod", "CATALOG.md"} {
		if _, err := os.Stat(filepath.Join(s.Root, rel)); err != nil {
			t.Fatalf("expected %s to exist: %v", rel, err)
		}
	}

	goMod, err := os.ReadFile(filepath.Join(s.Root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	if !strings.Contains(string(goMod), "module example.local/pcl") {
		t.Fatalf("unexpected go.mod:\n%s", goMod)
	}

	entries, err := s.ListEntries(false)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) < 2 {
		t.Fatalf("expected at least 2 seed entries, got %d", len(entries))
	}

	for _, e := range entries {
		readmePath := filepath.Join(s.EntryDir(e.Language, e.ID), "README.md")
		data, err := os.ReadFile(readmePath)
		if err != nil {
			t.Fatalf("expected README for %s: %v", e.ID, err)
		}
		if !strings.Contains(string(data), "pcl vendor "+e.ID) {
			t.Fatalf("README for %s missing vendor snippet", e.ID)
		}
	}

	catalog, err := os.ReadFile(filepath.Join(s.Root, "CATALOG.md"))
	if err != nil {
		t.Fatalf("read CATALOG.md: %v", err)
	}
	if !strings.Contains(string(catalog), "resilience/retry") || !strings.Contains(string(catalog), "slicesx/chunk") {
		t.Fatalf("CATALOG.md missing seed entries:\n%s", catalog)
	}
}

func TestStagePromoteUpdateIncrementAndRemove(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if err := s.Init(ctx, false); err != nil {
		t.Fatalf("Init: %v", err)
	}

	src1 := t.TempDir()
	writeFile(t, filepath.Join(src1, "mathx.go"), "// Package mathx has helpers.\npackage mathx\n\n// Add returns a + b.\nfunc Add(a, b int) int { return a + b }\n")
	writeFile(t, filepath.Join(src1, "old.txt"), "remove me on update")

	meta1 := &model.EntryMeta{
		SchemaVersion: model.SchemaVersion,
		ID:            "mathx/add",
		Language:      "go",
		Category:      "mathx",
		Name:          "add",
		Version:       "1.0.0",
		Title:         "Add Helper",
		Summary:       "Adds two ints.",
		Stability:     "stable",
		Go: &model.GoMeta{
			PackageName: "mathx",
			ImportPath:  "example.local/pcl/pkg/mathx/add",
			StdlibOnly:  true,
		},
	}

	draftDir, err := s.Stage(src1, meta1)
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if _, err := os.Stat(draftDir); err != nil {
		t.Fatalf("draft dir missing: %v", err)
	}

	// Drafts excluded by default, included when requested.
	noDrafts, err := s.ListEntries(false)
	if err != nil || len(noDrafts) != 0 {
		t.Fatalf("expected 0 promoted entries, got %d (err=%v)", len(noDrafts), err)
	}
	withDrafts, err := s.ListEntries(true)
	if err != nil || len(withDrafts) != 1 {
		t.Fatalf("expected 1 draft entry, got %d (err=%v)", len(withDrafts), err)
	}

	entryDir, err := s.Promote(ctx, "go", "mathx/add", false)
	if err != nil {
		t.Fatalf("Promote: %v", err)
	}
	if _, err := os.Stat(filepath.Join(entryDir, "mathx.go")); err != nil {
		t.Fatalf("promoted file missing: %v", err)
	}
	if err := s.IncrementUsage("go", "mathx/add"); err != nil {
		t.Fatalf("IncrementUsage: %v", err)
	}
	beforeUpdate, err := s.ReadMeta(entryDir)
	if err != nil {
		t.Fatalf("ReadMeta: %v", err)
	}
	if beforeUpdate.Provenance.UsageCount != 1 {
		t.Fatalf("expected UsageCount=1, got %d", beforeUpdate.Provenance.UsageCount)
	}

	// Update with new source dir and verify CreatedAt & UsageCount preserved.
	time.Sleep(10 * time.Millisecond)
	src2 := t.TempDir()
	writeFile(t, filepath.Join(src2, "mathx.go"), "// Package mathx has helpers.\npackage mathx\n\n// Add returns a + b.\nfunc Add(a, b int) int { return a + b }\n\n// Sub returns a - b.\nfunc Sub(a, b int) int { return a - b }\n")
	meta2 := *beforeUpdate
	meta2.Version = "1.1.0"
	meta2.Provenance = model.Provenance{}

	if _, err := s.Update(ctx, "go", "mathx/add", src2, &meta2, false); err != nil {
		t.Fatalf("Update: %v", err)
	}
	afterUpdate, err := s.ReadMeta(entryDir)
	if err != nil {
		t.Fatalf("ReadMeta after update: %v", err)
	}
	if afterUpdate.Provenance.CreatedAt != beforeUpdate.Provenance.CreatedAt {
		t.Fatalf("CreatedAt changed: %q -> %q", beforeUpdate.Provenance.CreatedAt, afterUpdate.Provenance.CreatedAt)
	}
	if afterUpdate.Provenance.UsageCount != 1 {
		t.Fatalf("UsageCount lost: got %d", afterUpdate.Provenance.UsageCount)
	}
	if _, err := os.Stat(filepath.Join(entryDir, "old.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected old.txt to be removed on Update")
	}

	// Add a dependent entry and verify Remove blocks without force.
	depSrc := t.TempDir()
	writeFile(t, filepath.Join(depSrc, "calc.go"), "// Package calc uses add.\npackage calc\n")
	depMeta := &model.EntryMeta{
		SchemaVersion: model.SchemaVersion,
		ID:            "mathx/calc",
		Language:      "go",
		Category:      "mathx",
		Name:          "calc",
		Version:       "1.0.0",
		Title:         "Calc",
		Summary:       "Depends on mathx/add.",
		Stability:     "stable",
		Go: &model.GoMeta{
			PackageName:  "calc",
			ImportPath:   "example.local/pcl/pkg/mathx/calc",
			InternalDeps: []string{"mathx/add"},
			StdlibOnly:   true,
		},
	}
	if _, err := s.AddDirect(ctx, depSrc, depMeta, false); err != nil {
		t.Fatalf("AddDirect dep: %v", err)
	}

	if err := s.Remove(ctx, "go", "mathx/add", false, false); err == nil {
		t.Fatal("expected Remove to fail when another entry depends on mathx/add")
	}
	if err := s.Remove(ctx, "go", "mathx/add", true, false); err != nil {
		t.Fatalf("expected forced Remove to succeed: %v", err)
	}
}

func TestDirHashDeterminismIgnoresMetaAndREADME(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "b.go"), "package x\n")
	writeFile(t, filepath.Join(dir, "a.go"), "package x\nvar A = 1\n")

	h1, err := DirHash(dir)
	if err != nil {
		t.Fatalf("DirHash 1: %v", err)
	}

	writeFile(t, filepath.Join(dir, "meta.json"), `{"title":"changed"}`)
	writeFile(t, filepath.Join(dir, "README.md"), "# changed\n")

	h2, err := DirHash(dir)
	if err != nil {
		t.Fatalf("DirHash 2: %v", err)
	}
	if h1 != h2 {
		t.Fatalf("DirHash changed after meta.json/README.md edits: %s != %s", h1, h2)
	}

	writeFile(t, filepath.Join(dir, "a.go"), "package x\nvar A = 2\n")
	h3, err := DirHash(dir)
	if err != nil {
		t.Fatalf("DirHash 3: %v", err)
	}
	if h1 == h3 {
		t.Fatalf("DirHash did not change after source edit")
	}
}

func TestGitIntegration(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git not available")
	}
	ctx := context.Background()
	dir := t.TempDir()

	if err := GitInit(ctx, dir); err != nil {
		t.Fatalf("GitInit: %v", err)
	}
	status, err := GitStatus(ctx, dir)
	if err != nil {
		t.Fatalf("GitStatus: %v", err)
	}
	if strings.TrimSpace(status) != "" {
		t.Fatalf("expected clean status, got %q", status)
	}

	committed, err := GitCommitAll(ctx, dir, "empty")
	if err != nil {
		t.Fatalf("GitCommitAll empty: %v", err)
	}
	if committed {
		t.Fatal("expected no commit on empty repo")
	}
}
