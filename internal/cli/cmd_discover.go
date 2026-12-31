package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/model"
	"github.com/avery/personal-code-library/internal/search"
)

func (a *app) cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	compact := fs.Bool("compact", false, "One short line per entry")
	category := fs.String("category", "", "Filter by category")
	lang := fs.String("lang", "", "Filter by language")
	tag := fs.String("tag", "", "Filter by tag")
	stdlibOnly := fs.Bool("stdlib-only", false, "Only stdlib-only Go entries")
	drafts := fs.Bool("drafts", false, "Include staged drafts")

	norm := normalizeArgs(args, map[string]bool{"compact": true, "stdlib-only": true, "drafts": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}

	var entries []search.IndexEntry
	if *drafts {
		metas, err := a.store.ListEntries(true)
		if err != nil {
			return err
		}
		for _, m := range metas {
			ie := indexEntryFromMeta(*m)
			if matchesListFilter(ie, *lang, *category, *tag, *stdlibOnly) {
				entries = append(entries, ie)
			}
		}
	} else {
		idx, err := a.loadOrBuildIndex()
		if err != nil {
			return err
		}
		var tags []string
		if *tag != "" {
			tags = []string{*tag}
		}
		hits := search.Search(idx, "", search.SearchOptions{
			Language:   *lang,
			Category:   *category,
			Tags:       tags,
			StdlibOnly: *stdlibOnly,
		})
		for _, h := range hits {
			entries = append(entries, h.Entry)
		}
	}

	if a.jsonOut {
		return a.writeJSON(entries)
	}
	if len(entries) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No matching entries found.")
		return nil
	}
	for _, e := range entries {
		if *compact {
			_, _ = fmt.Fprintln(a.stdout, search.FormatCompactLine(e))
		} else {
			_, _ = fmt.Fprintf(a.stdout, "%s  v%s  [%s]  %s\n", e.ID, e.Version, e.Language, e.Title)
		}
	}
	return nil
}

func (a *app) cmdSearch(args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	compact := fs.Bool("compact", false, "Compact single-line output")
	category := fs.String("category", "", "Filter by category")
	lang := fs.String("lang", "", "Filter by language")
	tag := fs.String("tag", "", "Filter by tag")
	stdlibOnly := fs.Bool("stdlib-only", false, "Only stdlib-only Go entries")
	stability := fs.String("stability", "", "Filter by stability")
	limit := fs.Int("limit", 20, "Maximum results")

	norm := normalizeArgs(args, map[string]bool{"compact": true, "stdlib-only": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	query := strings.Join(fs.Args(), " ")

	idx, err := a.loadOrBuildIndex()
	if err != nil {
		return err
	}
	var tags []string
	if *tag != "" {
		tags = []string{*tag}
	}
	results := search.Search(idx, query, search.SearchOptions{
		Language:   *lang,
		Category:   *category,
		Tags:       tags,
		StdlibOnly: *stdlibOnly,
		Stability:  *stability,
		Limit:      *limit,
	})

	if a.jsonOut {
		return a.writeJSON(results)
	}
	if len(results) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No matching entries found.")
		return nil
	}
	for _, r := range results {
		if *compact {
			_, _ = fmt.Fprintln(a.stdout, search.FormatCompactLine(r.Entry))
		} else {
			_, _ = fmt.Fprintf(a.stdout, "%.2f  %s\n", r.Score, search.FormatCompactLine(r.Entry))
		}
	}
	return nil
}

func (a *app) cmdShow(args []string) error {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	apiMode := fs.Bool("api", false, "Show API summary (default)")
	examplesMode := fs.Bool("examples", false, "Show Example* snippets")
	readmeMode := fs.Bool("readme", false, "Show README.md")
	fullMode := fs.Bool("full", false, "Show full source files")
	lang := fs.String("lang", "go", "Entry language")
	draft := fs.Bool("draft", false, "Read from _drafts/")

	norm := normalizeArgs(args, map[string]bool{
		"api":      true,
		"examples": true,
		"readme":   true,
		"full":     true,
		"draft":    true,
	})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: pcl show <id> [--api | --examples | --readme | --full]")
	}
	id := fs.Arg(0)
	if err := model.ValidateID(id); err != nil {
		return err
	}

	dir := a.store.EntryDir(*lang, id)
	if *draft {
		dir = a.store.DraftDir(*lang, id)
	}
	meta, err := a.store.ReadMeta(dir)
	if err != nil {
		return err
	}

	// Default to --api for token efficiency.
	if !*examplesMode && !*readmeMode && !*fullMode {
		*apiMode = true
	}

	switch {
	case *fullMode:
		files, err := readSourceFiles(dir)
		if err != nil {
			return err
		}
		if a.jsonOut {
			return a.writeJSON(map[string]any{"meta": meta, "files": files})
		}
		names := sortedKeys(files)
		for _, name := range names {
			_, _ = fmt.Fprintf(a.stdout, "=== %s ===\n%s\n", name, files[name])
		}
		return nil

	case *readmeMode:
		data, err := os.ReadFile(filepath.Join(dir, "README.md"))
		if err != nil {
			return err
		}
		if a.jsonOut {
			return a.writeJSON(map[string]any{"id": meta.ID, "readme": string(data)})
		}
		_, _ = fmt.Fprint(a.stdout, string(data))
		return nil

	case *examplesMode:
		var snippets map[string]string
		if *lang == "" || strings.EqualFold(*lang, "go") {
			info, err := golang.InspectDir(dir, a.store.ModulePath)
			if err == nil {
				snippets = info.ExampleSnippets
			}
		}
		if a.jsonOut {
			return a.writeJSON(map[string]any{"id": meta.ID, "examples": snippets})
		}
		if len(snippets) == 0 {
			_, _ = fmt.Fprintf(a.stdout, "No Example* functions found for %s.\n", meta.ID)
			return nil
		}
		for _, name := range sortedKeys(snippets) {
			_, _ = fmt.Fprintf(a.stdout, "=== %s ===\n%s\n\n", name, snippets[name])
		}
		return nil

	case *apiMode:
		if a.jsonOut {
			return a.writeJSON(map[string]any{
				"id":              meta.ID,
				"version":         meta.Version,
				"language":        meta.Language,
				"title":           meta.Title,
				"summary":         meta.Summary,
				"when_to_use":     meta.WhenToUse,
				"when_not_to_use": meta.WhenNotToUse,
				"invariants":      meta.Invariants,
				"go":              meta.Go,
			})
		}
		_, _ = fmt.Fprintf(a.stdout, "%s (v%s) [%s] — %s\n", meta.ID, meta.Version, meta.Language, meta.Summary)
		if meta.Go != nil && len(meta.Go.ExportedSymbols) > 0 {
			_, _ = fmt.Fprintln(a.stdout, "\nExported API:")
			for _, sym := range meta.Go.ExportedSymbols {
				_, _ = fmt.Fprintf(a.stdout, "  %s\n", sym.Signature)
			}
		}
		return nil
	}
	return nil
}

func (a *app) cmdImportHint(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: pcl import-hint <id>")
	}
	id := args[0]
	if err := model.ValidateID(id); err != nil {
		return err
	}
	dir := a.store.EntryDir("go", id)
	meta, err := a.store.ReadMeta(dir)
	if err != nil {
		return err
	}
	imp := a.store.ModulePath + "/pkg/" + id
	if meta.Go != nil && meta.Go.ImportPath != "" {
		imp = meta.Go.ImportPath
	}
	replaceLine := fmt.Sprintf("replace %s => %s", a.store.ModulePath, filepath.ToSlash(a.store.Root))
	if a.jsonOut {
		return a.writeJSON(map[string]string{
			"id":          id,
			"import_path": imp,
			"import_stmt": fmt.Sprintf("import %q", imp),
			"go_mod":      replaceLine,
		})
	}
	_, _ = fmt.Fprintf(a.stdout, "import %q\n\n// In go.mod:\n%s\n", imp, replaceLine)
	return nil
}

func indexEntryFromMeta(m model.EntryMeta) search.IndexEntry {
	e := search.IndexEntry{
		ID:          m.ID,
		Language:    m.Language,
		Category:    m.Category,
		Name:        m.Name,
		Version:     m.Version,
		Title:       m.Title,
		Summary:     m.Summary,
		WhenToUse:   m.WhenToUse,
		Tags:        m.Tags,
		Stability:   m.Stability,
		Invariants:  m.Invariants,
		UsageCount:  m.Provenance.UsageCount,
		ContentHash: m.Quality.ContentHash,
	}
	if m.Go != nil {
		e.StdlibOnly = m.Go.StdlibOnly
		e.ExternalDeps = m.Go.ExternalDeps
		e.InternalDeps = m.Go.InternalDeps
		for _, sym := range m.Go.ExportedSymbols {
			e.KeySymbols = append(e.KeySymbols, sym.Name)
		}
	}
	return e
}

func matchesListFilter(e search.IndexEntry, lang, category, tag string, stdlibOnly bool) bool {
	if lang != "" && !strings.EqualFold(e.Language, lang) {
		return false
	}
	if category != "" && !strings.EqualFold(e.Category, category) {
		return false
	}
	if stdlibOnly && !e.StdlibOnly {
		return false
	}
	if tag != "" {
		found := false
		for _, t := range e.Tags {
			if strings.EqualFold(t, tag) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func readSourceFiles(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make(map[string]string)
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if name == "meta.json" || name == "README.md" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		files[name] = string(data)
	}
	return files, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
