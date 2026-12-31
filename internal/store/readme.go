package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/avery/personal-code-library/internal/model"
)

// GenerateEntryREADME writes README.md inside dir summarizing meta and optional
// runnable Example* snippets.
func (s *Store) GenerateEntryREADME(dir string, meta *model.EntryMeta, examples map[string]string) error {
	var b strings.Builder
	title := meta.Title
	if title == "" {
		title = meta.ID
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	if meta.Summary != "" {
		fmt.Fprintf(&b, "%s\n\n", meta.Summary)
	}

	writeMetaLine(&b, meta)
	writeBulletSection(&b, "When to Use", meta.WhenToUse)
	writeBulletSection(&b, "When Not to Use", meta.WhenNotToUse)
	writeBulletSection(&b, "Invariants", meta.Invariants)

	if meta.Go != nil && len(meta.Go.ExportedSymbols) > 0 {
		b.WriteString("## Exported API\n\n")
		b.WriteString("| Kind | Symbol | Signature |\n")
		b.WriteString("| --- | --- | --- |\n")
		for _, sym := range meta.Go.ExportedSymbols {
			sig := strings.ReplaceAll(strings.ReplaceAll(sym.Signature, "\n", " "), "|", "\\|")
			name := sym.Name
			if sym.Receiver != "" {
				name = sym.Receiver + "." + sym.Name
			}
			fmt.Fprintf(&b, "| %s | `%s` | `%s` |\n", sym.Kind, name, sig)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Usage\n\n")
	b.WriteString("```sh\n")
	fmt.Fprintf(&b, "pcl vendor %s --into internal/%s --with-tests\n", meta.ID, meta.Name)
	b.WriteString("```\n\n")
	if meta.Go != nil && meta.Go.ImportPath != "" {
		b.WriteString("```go\n")
		fmt.Fprintf(&b, "import %q\n", meta.Go.ImportPath)
		b.WriteString("```\n\n")
	}

	if len(examples) > 0 {
		names := make([]string, 0, len(examples))
		for k := range examples {
			names = append(names, k)
		}
		sort.Strings(names)
		b.WriteString("## Examples\n\n")
		for _, name := range names {
			fmt.Fprintf(&b, "### %s\n\n```go\n%s\n```\n\n", name, strings.TrimSpace(examples[name]))
		}
	}

	readmePath := filepath.Join(dir, "README.md")
	return atomicWriteFile(readmePath, []byte(b.String()), 0o644)
}

// GenerateCatalog writes CATALOG.md at s.Root grouped alphabetically by category.
func (s *Store) GenerateCatalog(entries []*model.EntryMeta) error {
	var b strings.Builder
	b.WriteString("# Personal Code Library Catalog\n\n")

	if len(entries) == 0 {
		b.WriteString("No entries in library yet.\n")
		return atomicWriteFile(filepath.Join(s.Root, "CATALOG.md"), []byte(b.String()), 0o644)
	}

	grouped := make(map[string][]*model.EntryMeta)
	for _, e := range entries {
		cat := e.Category
		if cat == "" {
			cat = "uncategorized"
		}
		grouped[cat] = append(grouped[cat], e)
	}

	cats := make([]string, 0, len(grouped))
	for c := range grouped {
		cats = append(cats, c)
	}
	sort.Strings(cats)

	for _, cat := range cats {
		list := grouped[cat]
		sort.Slice(list, func(i, j int) bool {
			return list[i].ID < list[j].ID
		})
		fmt.Fprintf(&b, "## %s\n\n", cat)
		b.WriteString("| Entry | Version | Language | Summary |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, e := range list {
			summary := strings.ReplaceAll(strings.ReplaceAll(e.Summary, "\n", " "), "|", "\\|")
			fmt.Fprintf(&b, "| `%s` | `v%s` | `%s` | %s |\n", e.ID, e.Version, normalizeLang(e.Language), summary)
		}
		b.WriteString("\n")
	}

	return atomicWriteFile(filepath.Join(s.Root, "CATALOG.md"), []byte(b.String()), 0o644)
}

func writeMetaLine(b *strings.Builder, meta *model.EntryMeta) {
	parts := []string{
		fmt.Sprintf("**ID:** `%s`", meta.ID),
		fmt.Sprintf("**Version:** `v%s`", meta.Version),
		fmt.Sprintf("**Language:** `%s`", normalizeLang(meta.Language)),
	}
	if meta.Stability != "" {
		parts = append(parts, fmt.Sprintf("**Stability:** `%s`", meta.Stability))
	}
	if meta.Go != nil {
		if meta.Go.StdlibOnly {
			parts = append(parts, "**Deps:** stdlib")
		} else {
			parts = append(parts, fmt.Sprintf("**Deps:** %d external", len(meta.Go.ExternalDeps)))
		}
	}
	if meta.Quality.CoveragePct > 0 {
		parts = append(parts, fmt.Sprintf("**Coverage:** %.1f%%", meta.Quality.CoveragePct))
	}
	if meta.Quality.DocCoveragePct > 0 {
		parts = append(parts, fmt.Sprintf("**GoDoc:** %.0f%%", meta.Quality.DocCoveragePct))
	}
	fmt.Fprintf(b, "%s\n\n", strings.Join(parts, " | "))
}

func writeBulletSection(b *strings.Builder, heading string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", heading)
	for _, item := range items {
		fmt.Fprintf(b, "- %s\n", item)
	}
	b.WriteString("\n")
}

func atomicWriteFile(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".pcl-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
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
		return fmt.Errorf("write temp file %s: %w", tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file %s: %w", tmpPath, err)
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("rename %s to %s: %w", tmpPath, target, err)
	}
	cleanup = false
	return nil
}
