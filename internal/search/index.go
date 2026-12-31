package search

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/avery/personal-code-library/internal/model"
)

const indexFileName = "index.json"

// Index stores the searchable metadata snapshot for all entries in a library.
type Index struct {
	SchemaVersion int          `json:"schema_version"`
	GeneratedAt   string       `json:"generated_at"`
	ModulePath    string       `json:"module_path"`
	TotalEntries  int          `json:"total_entries"`
	Entries       []IndexEntry `json:"entries"`
}

// IndexEntry holds flattened searchable metadata for a single library entry.
type IndexEntry struct {
	ID               string   `json:"id"`
	Language         string   `json:"language"`
	Category         string   `json:"category"`
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Title            string   `json:"title"`
	Summary          string   `json:"summary"`
	WhenToUse        []string `json:"when_to_use,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Stability        string   `json:"stability"`
	StdlibOnly       bool     `json:"stdlib_only"`
	ExternalDeps     []string `json:"external_deps,omitempty"`
	InternalDeps     []string `json:"internal_deps,omitempty"`
	KeySymbols       []string `json:"key_symbols,omitempty"`
	SymbolSignatures []string `json:"symbol_signatures,omitempty"`
	SymbolDocs       []string `json:"symbol_docs,omitempty"`
	Invariants       []string `json:"invariants,omitempty"`
	UsageCount       int      `json:"usage_count"`
	ContentHash      string   `json:"content_hash,omitempty"`
}

// BuildIndex walks pkg/ and lang/ under libraryRoot, reading meta.json files
// while skipping any _drafts/ directory, and returns a deterministically sorted Index.
func BuildIndex(libraryRoot, modulePath string) (*Index, error) {
	var entries []IndexEntry

	roots := []string{
		filepath.Join(libraryRoot, "pkg"),
		filepath.Join(libraryRoot, "lang"),
	}

	for _, root := range roots {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("stat %s: %w", root, err)
		}

		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "_drafts" {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() != "meta.json" {
				return nil
			}

			meta, err := readMetaFile(path)
			if err != nil {
				return fmt.Errorf("read %s: %w", path, err)
			}
			entries = append(entries, indexEntryFromMeta(meta))
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk %s: %w", root, err)
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Language != entries[j].Language {
			return entries[i].Language < entries[j].Language
		}
		return entries[i].ID < entries[j].ID
	})

	return &Index{
		SchemaVersion: model.SchemaVersion,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		ModulePath:    modulePath,
		TotalEntries:  len(entries),
		Entries:       entries,
	}, nil
}

// SaveIndex atomically writes idx to <libraryRoot>/index.json via a temporary file
// and rename.
func SaveIndex(libraryRoot string, idx *Index) error {
	if idx == nil {
		return fmt.Errorf("index must not be nil")
	}
	if err := os.MkdirAll(libraryRoot, 0o755); err != nil {
		return fmt.Errorf("create library root %s: %w", libraryRoot, err)
	}

	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal index: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(libraryRoot, "index-*.json.tmp")
	if err != nil {
		return fmt.Errorf("create temp index file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp index file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp index file: %w", err)
	}

	target := filepath.Join(libraryRoot, indexFileName)
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("rename index file to %s: %w", target, err)
	}
	cleanup = false
	return nil
}

// LoadIndex reads and parses <libraryRoot>/index.json.
func LoadIndex(libraryRoot string) (*Index, error) {
	path := filepath.Join(libraryRoot, indexFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read index %s: %w", path, err)
	}

	var idx Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("unmarshal index %s: %w", path, err)
	}
	return &idx, nil
}

// FormatCompactLine formats an IndexEntry as a single token-efficient line:
// <id> (v<version>) [<lang>, stdlib|<N> ext] — <summary> | <up to 4 KeySymbols>
func FormatCompactLine(e IndexEntry) string {
	depLabel := fmt.Sprintf("%d ext", len(e.ExternalDeps))
	if e.StdlibOnly {
		depLabel = "stdlib"
	}

	version := strings.TrimPrefix(e.Version, "v")
	line := fmt.Sprintf("%s (v%s) [%s, %s] — %s", e.ID, version, e.Language, depLabel, e.Summary)

	if len(e.KeySymbols) > 0 {
		limit := len(e.KeySymbols)
		if limit > 4 {
			limit = 4
		}
		line += " | " + strings.Join(e.KeySymbols[:limit], ", ")
	}
	return line
}

func readMetaFile(path string) (model.EntryMeta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return model.EntryMeta{}, err
	}
	var meta model.EntryMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return model.EntryMeta{}, err
	}
	return meta, nil
}

func indexEntryFromMeta(meta model.EntryMeta) IndexEntry {
	entry := IndexEntry{
		ID:          meta.ID,
		Language:    meta.Language,
		Category:    meta.Category,
		Name:        meta.Name,
		Version:     meta.Version,
		Title:       meta.Title,
		Summary:     meta.Summary,
		WhenToUse:   cloneStrings(meta.WhenToUse),
		Tags:        cloneStrings(meta.Tags),
		Stability:   meta.Stability,
		Invariants:  cloneStrings(meta.Invariants),
		UsageCount:  meta.Provenance.UsageCount,
		ContentHash: meta.Quality.ContentHash,
	}

	if meta.Go != nil {
		entry.StdlibOnly = meta.Go.StdlibOnly
		entry.ExternalDeps = cloneStrings(meta.Go.ExternalDeps)
		entry.InternalDeps = cloneStrings(meta.Go.InternalDeps)

		for _, sym := range meta.Go.ExportedSymbols {
			if sym.Name != "" {
				entry.KeySymbols = append(entry.KeySymbols, sym.Name)
			}
			if sym.Signature != "" {
				entry.SymbolSignatures = append(entry.SymbolSignatures, sym.Signature)
			}
			if sym.Doc != "" {
				entry.SymbolDocs = append(entry.SymbolDocs, sym.Doc)
			}
		}
	}

	return entry
}

func cloneStrings(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}
