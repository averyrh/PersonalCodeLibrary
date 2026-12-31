package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
	"github.com/avery/personal-code-library/internal/seed"
)

const metaFileName = "meta.json"

// Store manages the on-disk Personal Code Library repository.
type Store struct {
	Root       string
	ModulePath string
	AutoCommit bool
}

// New constructs a Store configured from cfg.
func New(cfg config.Config) *Store {
	return &Store{
		Root:       cfg.LibraryRoot,
		ModulePath: cfg.ModulePath,
		AutoCommit: cfg.AutoCommit,
	}
}

func normalizeLang(lang string) string {
	if lang == "" {
		return "go"
	}
	return strings.ToLower(lang)
}

// EntryDir returns the canonical directory for a promoted library entry.
func (s *Store) EntryDir(lang, id string) string {
	l := normalizeLang(lang)
	rel := filepath.FromSlash(id)
	if l == "go" {
		return filepath.Join(s.Root, "pkg", rel)
	}
	return filepath.Join(s.Root, "lang", l, rel)
}

// DraftDir returns the staging directory for an entry awaiting promotion.
func (s *Store) DraftDir(lang, id string) string {
	l := normalizeLang(lang)
	rel := filepath.FromSlash(id)
	if l == "go" {
		return filepath.Join(s.Root, "_drafts", rel)
	}
	return filepath.Join(s.Root, "_drafts", "lang", l, rel)
}

// Init creates the library directory layout, .gitignore, go.mod, optional git
// repository, optional seed packages, per-entry READMEs, and root CATALOG.md.
func (s *Store) Init(ctx context.Context, withExamples bool) error {
	for _, sub := range []string{"pkg", "_drafts", "lang"} {
		if err := os.MkdirAll(filepath.Join(s.Root, sub), 0o755); err != nil {
			return fmt.Errorf("create %s directory: %w", sub, err)
		}
	}

	gitignorePath := filepath.Join(s.Root, ".gitignore")
	if _, err := os.Stat(gitignorePath); errors.Is(err, os.ErrNotExist) {
		gi := "_drafts/\n*.cover\n*.out\n.DS_Store\n"
		if err := atomicWriteFile(gitignorePath, []byte(gi), 0o644); err != nil {
			return err
		}
	}

	goModPath := filepath.Join(s.Root, "go.mod")
	if _, err := os.Stat(goModPath); errors.Is(err, os.ErrNotExist) {
		mod := fmt.Sprintf("module %s\n\ngo %s\n", s.ModulePath, detectGoVersion())
		if err := atomicWriteFile(goModPath, []byte(mod), 0o644); err != nil {
			return err
		}
	}

	if err := GitInit(ctx, s.Root); err != nil {
		return err
	}

	if withExamples {
		ids, err := seed.InstallInto(s.Root, s.ModulePath)
		if err != nil {
			return fmt.Errorf("install seed packages: %w", err)
		}
		for _, id := range ids {
			dir := s.EntryDir("go", id)
			meta, err := s.ReadMeta(dir)
			if err != nil {
				return err
			}
			hash, err := DirHash(dir)
			if err != nil {
				return err
			}
			meta.Quality.ContentHash = hash
			examples := s.inspectAndEnrichGoMeta(dir, meta)
			if err := s.WriteMeta(dir, meta); err != nil {
				return err
			}
			if err := s.GenerateEntryREADME(dir, meta, examples); err != nil {
				return err
			}
		}
	}

	entries, err := s.ListEntries(false)
	if err != nil {
		return err
	}
	if err := s.GenerateCatalog(entries); err != nil {
		return err
	}

	if s.AutoCommit {
		_, err := GitCommitAll(ctx, s.Root, "chore(lib): initialize personal code library")
		return err
	}
	return nil
}

// ReadMeta reads and parses meta.json inside dir.
func (s *Store) ReadMeta(dir string) (*model.EntryMeta, error) {
	path := filepath.Join(dir, metaFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var meta model.EntryMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &meta, nil
}

// WriteMeta atomically writes meta.json inside dir.
func (s *Store) WriteMeta(dir string, meta *model.EntryMeta) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal meta.json: %w", err)
	}
	data = append(data, '\n')
	return atomicWriteFile(filepath.Join(dir, metaFileName), data, 0o644)
}

// DirHash computes a deterministic SHA-256 hex digest over all files in dir,
// sorted by relative forward-slash path, excluding meta.json and README.md.
func DirHash(dir string) (string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		base := d.Name()
		if base == metaFileName || base == "README.md" {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("walk %s for hash: %w", dir, err)
	}
	sort.Strings(files)

	h := sha256.New()
	for _, rel := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			return "", fmt.Errorf("read %s for hash: %w", full, err)
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Stage copies candidate files from srcDir into the entry's draft directory,
// writes meta.json, and returns the draft directory path.
func (s *Store) Stage(srcDir string, meta *model.EntryMeta) (string, error) {
	if err := model.ValidateID(meta.ID); err != nil {
		return "", err
	}
	draftDir := s.DraftDir(meta.Language, meta.ID)
	if err := replaceDirFrom(srcDir, draftDir); err != nil {
		return "", fmt.Errorf("stage %s: %w", meta.ID, err)
	}
	hash, err := DirHash(draftDir)
	if err != nil {
		return "", err
	}
	meta.Quality.ContentHash = hash
	now := time.Now().UTC().Format(time.RFC3339)
	if meta.Provenance.CreatedAt == "" {
		meta.Provenance.CreatedAt = now
	}
	meta.Provenance.UpdatedAt = now
	if err := s.WriteMeta(draftDir, meta); err != nil {
		return "", err
	}
	return draftDir, nil
}

// Promote moves a staged draft into its canonical library directory, generates
// README.md and updates CATALOG.md, and optionally commits the change.
func (s *Store) Promote(ctx context.Context, lang, id string, commit bool) (string, error) {
	if err := model.ValidateID(id); err != nil {
		return "", err
	}
	draftDir := s.DraftDir(lang, id)
	if _, err := os.Stat(draftDir); err != nil {
		return "", fmt.Errorf("draft %s not found: %w", id, err)
	}
	entryDir := s.EntryDir(lang, id)
	if err := os.MkdirAll(filepath.Dir(entryDir), 0o755); err != nil {
		return "", fmt.Errorf("create target parent for %s: %w", id, err)
	}
	if err := os.RemoveAll(entryDir); err != nil {
		return "", fmt.Errorf("clear existing entry dir %s: %w", entryDir, err)
	}
	if err := os.Rename(draftDir, entryDir); err != nil {
		return "", fmt.Errorf("promote %s: %w", id, err)
	}

	meta, err := s.ReadMeta(entryDir)
	if err != nil {
		return "", err
	}
	examples := s.inspectAndEnrichGoMeta(entryDir, meta)
	if err := s.WriteMeta(entryDir, meta); err != nil {
		return "", err
	}
	if err := s.GenerateEntryREADME(entryDir, meta, examples); err != nil {
		return "", err
	}
	if err := s.refreshCatalog(); err != nil {
		return "", err
	}
	if commit {
		if _, err := GitCommitAll(ctx, s.Root, fmt.Sprintf("feat(lib): add %s", id)); err != nil {
			return "", err
		}
	}
	return entryDir, nil
}

// AddDirect copies srcDir directly into the canonical library directory, writes
// meta.json and README.md, updates CATALOG.md, and optionally commits.
func (s *Store) AddDirect(ctx context.Context, srcDir string, meta *model.EntryMeta, commit bool) (string, error) {
	if err := model.ValidateID(meta.ID); err != nil {
		return "", err
	}
	entryDir := s.EntryDir(meta.Language, meta.ID)
	if err := replaceDirFrom(srcDir, entryDir); err != nil {
		return "", fmt.Errorf("add %s: %w", meta.ID, err)
	}
	hash, err := DirHash(entryDir)
	if err != nil {
		return "", err
	}
	meta.Quality.ContentHash = hash
	now := time.Now().UTC().Format(time.RFC3339)
	if meta.Provenance.CreatedAt == "" {
		meta.Provenance.CreatedAt = now
	}
	meta.Provenance.UpdatedAt = now
	examples := s.inspectAndEnrichGoMeta(entryDir, meta)
	if err := s.WriteMeta(entryDir, meta); err != nil {
		return "", err
	}
	if err := s.GenerateEntryREADME(entryDir, meta, examples); err != nil {
		return "", err
	}
	if err := s.refreshCatalog(); err != nil {
		return "", err
	}
	if commit {
		if _, err := GitCommitAll(ctx, s.Root, fmt.Sprintf("feat(lib): add %s", meta.ID)); err != nil {
			return "", err
		}
	}
	return entryDir, nil
}

// Update replaces an existing entry's files cleanly from srcDir while preserving
// Provenance.CreatedAt and Provenance.UsageCount.
func (s *Store) Update(ctx context.Context, lang, id, srcDir string, meta *model.EntryMeta, commit bool) (string, error) {
	if err := model.ValidateID(id); err != nil {
		return "", err
	}
	entryDir := s.EntryDir(lang, id)
	existing, err := s.ReadMeta(entryDir)
	if err != nil {
		return "", fmt.Errorf("entry %s not found: %w", id, err)
	}

	if err := replaceDirFrom(srcDir, entryDir); err != nil {
		return "", fmt.Errorf("update %s: %w", id, err)
	}
	hash, err := DirHash(entryDir)
	if err != nil {
		return "", err
	}

	meta.ID = id
	meta.Language = normalizeLang(lang)
	meta.Quality.ContentHash = hash
	meta.Provenance.CreatedAt = existing.Provenance.CreatedAt
	meta.Provenance.UsageCount = existing.Provenance.UsageCount
	meta.Provenance.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	examples := s.inspectAndEnrichGoMeta(entryDir, meta)
	if err := s.WriteMeta(entryDir, meta); err != nil {
		return "", err
	}
	if err := s.GenerateEntryREADME(entryDir, meta, examples); err != nil {
		return "", err
	}
	if err := s.refreshCatalog(); err != nil {
		return "", err
	}
	if commit {
		if _, err := GitCommitAll(ctx, s.Root, fmt.Sprintf("feat(lib): update %s", id)); err != nil {
			return "", err
		}
	}
	return entryDir, nil
}

// Remove deletes an entry from the library. For Go entries it refuses deletion
// when another entry lists id in Go.InternalDeps unless force is true.
func (s *Store) Remove(ctx context.Context, lang, id string, force, commit bool) error {
	if err := model.ValidateID(id); err != nil {
		return err
	}
	l := normalizeLang(lang)
	if l == "go" && !force {
		deps, err := s.findReverseDeps(id)
		if err != nil {
			return err
		}
		if len(deps) > 0 {
			return fmt.Errorf("cannot remove %s: depended on by %s (use --force to override)", id, strings.Join(deps, ", "))
		}
	}
	entryDir := s.EntryDir(l, id)
	if _, err := os.Stat(entryDir); err != nil {
		return fmt.Errorf("entry %s not found: %w", id, err)
	}
	if err := os.RemoveAll(entryDir); err != nil {
		return fmt.Errorf("remove %s: %w", id, err)
	}
	if err := s.refreshCatalog(); err != nil {
		return err
	}
	if commit {
		if _, err := GitCommitAll(ctx, s.Root, fmt.Sprintf("feat(lib): remove %s", id)); err != nil {
			return err
		}
	}
	return nil
}

// IncrementUsage increments Provenance.UsageCount for the specified entry.
func (s *Store) IncrementUsage(lang, id string) error {
	entryDir := s.EntryDir(lang, id)
	meta, err := s.ReadMeta(entryDir)
	if err != nil {
		return err
	}
	meta.Provenance.UsageCount++
	meta.Provenance.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return s.WriteMeta(entryDir, meta)
}

// ListEntries returns all entries sorted by (Language, ID). Drafts inside
// _drafts/ are included only when includeDrafts is true.
func (s *Store) ListEntries(includeDrafts bool) ([]*model.EntryMeta, error) {
	roots := []string{
		filepath.Join(s.Root, "pkg"),
		filepath.Join(s.Root, "lang"),
	}
	if includeDrafts {
		roots = append(roots, filepath.Join(s.Root, "_drafts"))
	}

	var entries []*model.EntryMeta
	for _, root := range roots {
		if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || d.Name() != metaFileName {
				return nil
			}
			meta, err := s.ReadMeta(filepath.Dir(p))
			if err != nil {
				return err
			}
			entries = append(entries, meta)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk %s: %w", root, err)
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		li, lj := normalizeLang(entries[i].Language), normalizeLang(entries[j].Language)
		if li != lj {
			return li < lj
		}
		return entries[i].ID < entries[j].ID
	})
	return entries, nil
}

func (s *Store) findReverseDeps(targetID string) ([]string, error) {
	entries, err := s.ListEntries(false)
	if err != nil {
		return nil, err
	}
	var users []string
	for _, e := range entries {
		if normalizeLang(e.Language) != "go" || e.ID == targetID || e.Go == nil {
			continue
		}
		for _, dep := range e.Go.InternalDeps {
			if dep == targetID {
				users = append(users, e.ID)
				break
			}
		}
	}
	sort.Strings(users)
	return users, nil
}

func (s *Store) refreshCatalog() error {
	entries, err := s.ListEntries(false)
	if err != nil {
		return err
	}
	return s.GenerateCatalog(entries)
}

func (s *Store) inspectAndEnrichGoMeta(dir string, meta *model.EntryMeta) map[string]string {
	if normalizeLang(meta.Language) != "go" {
		return nil
	}
	info, err := golang.InspectDir(dir, s.ModulePath)
	if err != nil {
		return nil
	}
	if meta.Go == nil {
		meta.Go = &model.GoMeta{}
	}
	if meta.Go.PackageName == "" {
		meta.Go.PackageName = info.PackageName
	}
	if len(meta.Go.ExportedSymbols) == 0 && len(info.ExportedSymbols) > 0 {
		meta.Go.ExportedSymbols = info.ExportedSymbols
	}
	if meta.Quality.DocCoveragePct == 0 && info.DocCoveragePct > 0 {
		meta.Quality.DocCoveragePct = info.DocCoveragePct
	}
	return info.ExampleSnippets
}

func replaceDirFrom(srcDir, dstDir string) error {
	if err := os.RemoveAll(dstDir); err != nil {
		return err
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return atomicWriteFile(target, data, 0o644)
	})
}

func detectGoVersion() string {
	v := strings.TrimPrefix(runtime.Version(), "go")
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return "1.24"
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return "1.24"
	}
	if major < 1 || (major == 1 && minor < 24) {
		return "1.24"
	}
	return fmt.Sprintf("%d.%d", major, minor)
}
