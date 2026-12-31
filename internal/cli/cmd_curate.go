package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/avery/personal-code-library/internal/golang"
	"github.com/avery/personal-code-library/internal/lang"
	"github.com/avery/personal-code-library/internal/model"
	"github.com/avery/personal-code-library/internal/quality"
	"github.com/avery/personal-code-library/internal/search"
)

func (a *app) cmdValidate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fix := fs.Bool("fix", false, "Auto-format Go files with gofmt")
	language := fs.String("lang", "go", "Language adapter")
	category := fs.String("category", "", "Category override")
	skipTests := fs.Bool("skip-tests", false, "Skip running go test")

	norm := normalizeArgs(args, map[string]bool{"fix": true, "skip-tests": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: pcl validate <path-or-id> [--fix] [--lang <l>] [--category <c>] [--skip-tests]")
	}

	target := fs.Arg(0)
	dir := target
	cat := *category
	name := ""
	var meta *model.EntryMeta

	if _, statErr := os.Stat(target); statErr != nil {
		if err := model.ValidateID(target); err != nil {
			return fmt.Errorf("path %q does not exist and is not a valid entry id", target)
		}
		dir = a.store.EntryDir(*language, target)
		parts := strings.Split(target, "/")
		if cat == "" {
			cat = parts[0]
		}
		name = parts[1]
		meta, _ = a.store.ReadMeta(dir)
	} else {
		meta, _ = a.store.ReadMeta(dir)
		if meta != nil {
			if cat == "" {
				cat = meta.Category
			}
			name = meta.Name
		}
	}

	reg := lang.DefaultRegistry()
	adapter, ok := reg.Get(*language)
	if !ok {
		return fmt.Errorf("unsupported language %q", *language)
	}

	opts := quality.ValidateOptions{
		Dir:           dir,
		Category:      cat,
		Name:          name,
		LibraryRoot:   a.store.Root,
		LibraryModule: a.store.ModulePath,
		Policy:        a.cfg.Policy,
		Meta:          meta,
		Fix:           *fix,
		SkipTests:     *skipTests,
		FindSimilar:   a.similarFinder(),
	}
	report, err := adapter.Validate(ctx, opts)
	if err != nil {
		return err
	}

	a.printQualityReport(report)
	if !report.Passed {
		return errValidationFailed
	}
	return nil
}

type curateFlags struct {
	category     string
	name         string
	language     string
	title        string
	summary      string
	tags         stringSliceFlag
	whenToUse    stringSliceFlag
	whenNotToUse stringSliceFlag
	invariants   stringSliceFlag
	origin       string
	version      string
	stability    string
	noGit        bool
}

func registerCurateFlags(fs *flag.FlagSet, cf *curateFlags) {
	fs.StringVar(&cf.category, "category", "", "Entry category")
	fs.StringVar(&cf.name, "name", "", "Entry name")
	fs.StringVar(&cf.language, "lang", "go", "Entry language")
	fs.StringVar(&cf.title, "title", "", "Human-readable title")
	fs.StringVar(&cf.summary, "summary", "", "Concise one-line summary")
	fs.Var(&cf.tags, "tags", "Comma-separated tags")
	fs.Var(&cf.whenToUse, "when-to-use", "When to use (repeatable or comma-separated)")
	fs.Var(&cf.whenNotToUse, "when-not-to-use", "When not to use (repeatable or comma-separated)")
	fs.Var(&cf.invariants, "invariants", "Invariants (repeatable or comma-separated)")
	fs.StringVar(&cf.origin, "origin", "", "Origin project")
	fs.StringVar(&cf.version, "version", "1.0.0", "Initial SemVer version")
	fs.StringVar(&cf.stability, "stability", "stable", "Stability label")
	fs.BoolVar(&cf.noGit, "no-git", false, "Skip git commit")
}

func (a *app) cmdStage(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("stage", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	var cf curateFlags
	registerCurateFlags(fs, &cf)

	norm := normalizeArgs(args, map[string]bool{"no-git": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: pcl stage <source-dir> --category <c> --name <n> [flags]")
	}
	srcDir := fs.Arg(0)

	meta, err := a.buildEntryMeta(srcDir, cf)
	if err != nil {
		return err
	}

	report, err := a.validateCandidate(ctx, srcDir, meta, false)
	if err != nil {
		return err
	}
	meta.Quality = report.Metrics

	draftDir, err := a.store.Stage(srcDir, meta)
	if err != nil {
		return err
	}

	if a.jsonOut {
		return a.writeJSON(map[string]any{
			"id":        meta.ID,
			"draft_dir": draftDir,
			"meta":      meta,
			"report":    report,
		})
	}
	_, _ = fmt.Fprintf(a.stdout, "Staged %s at %s\n", meta.ID, draftDir)
	a.printQualityReport(report)
	if !report.Passed {
		return errValidationFailed
	}
	return nil
}

func (a *app) cmdPromote(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("promote", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	language := fs.String("lang", "go", "Entry language")
	noGit := fs.Bool("no-git", false, "Skip git commit")

	norm := normalizeArgs(args, map[string]bool{"no-git": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: pcl promote <id> [--lang go] [--no-git]")
	}
	id := fs.Arg(0)
	if err := model.ValidateID(id); err != nil {
		return err
	}

	draftDir := a.store.DraftDir(*language, id)
	meta, err := a.store.ReadMeta(draftDir)
	if err != nil {
		return err
	}
	report, err := a.validateCandidate(ctx, draftDir, meta, false)
	if err != nil {
		return err
	}
	if !report.Passed {
		a.printQualityReport(report)
		return errValidationFailed
	}
	meta.Quality = report.Metrics
	if err := a.store.WriteMeta(draftDir, meta); err != nil {
		return err
	}

	commit := a.cfg.AutoCommit && !*noGit
	entryDir, err := a.store.Promote(ctx, *language, id, commit)
	if err != nil {
		return err
	}
	if _, err := a.rebuildIndexAndCatalog(); err != nil {
		return err
	}

	if a.jsonOut {
		return a.writeJSON(map[string]any{
			"id":        id,
			"entry_dir": entryDir,
			"version":   meta.Version,
			"report":    report,
		})
	}
	_, _ = fmt.Fprintf(a.stdout, "Promoted %s@%s to %s\n", id, meta.Version, entryDir)
	return nil
}

func (a *app) cmdAdd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	var cf curateFlags
	registerCurateFlags(fs, &cf)

	norm := normalizeArgs(args, map[string]bool{"no-git": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: pcl add <source-dir> --category <c> --name <n> [flags]")
	}
	srcDir := fs.Arg(0)

	meta, err := a.buildEntryMeta(srcDir, cf)
	if err != nil {
		return err
	}

	report, err := a.validateCandidate(ctx, srcDir, meta, false)
	if err != nil {
		return err
	}
	if !report.Passed {
		a.printQualityReport(report)
		return errValidationFailed
	}
	meta.Quality = report.Metrics

	commit := a.cfg.AutoCommit && !cf.noGit
	entryDir, err := a.store.AddDirect(ctx, srcDir, meta, commit)
	if err != nil {
		return err
	}
	if _, err := a.rebuildIndexAndCatalog(); err != nil {
		return err
	}

	if a.jsonOut {
		return a.writeJSON(map[string]any{
			"id":        meta.ID,
			"entry_dir": entryDir,
			"version":   meta.Version,
			"report":    report,
		})
	}
	_, _ = fmt.Fprintf(a.stdout, "Added %s@%s to %s\n", meta.ID, meta.Version, entryDir)
	return nil
}

func (a *app) cmdUpdate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	bump := fs.String("bump", "auto", "SemVer bump: auto, patch, minor, major")
	language := fs.String("lang", "go", "Entry language")
	noGit := fs.Bool("no-git", false, "Skip git commit")

	norm := normalizeArgs(args, map[string]bool{"no-git": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: pcl update <id> <source-dir> [--bump auto|patch|minor|major] [--lang go] [--no-git]")
	}
	id := fs.Arg(0)
	srcDir := fs.Arg(1)
	if err := model.ValidateID(id); err != nil {
		return err
	}

	entryDir := a.store.EntryDir(*language, id)
	existing, err := a.store.ReadMeta(entryDir)
	if err != nil {
		return err
	}

	meta := *existing
	var apiDiff golang.APIDiff
	chosenBump := *bump

	if *language == "" || strings.EqualFold(*language, "go") {
		pkgInfo, err := golang.InspectDir(srcDir, a.store.ModulePath)
		if err != nil {
			return err
		}
		var oldSyms []model.ExportedSymbol
		if existing.Go != nil {
			oldSyms = existing.Go.ExportedSymbols
		}
		apiDiff = golang.DiffAPI(oldSyms, pkgInfo.ExportedSymbols)
		if chosenBump == "auto" {
			chosenBump = apiDiff.RecommendedBump
		}
		if len(apiDiff.Breaking) > 0 && chosenBump != "major" {
			return fmt.Errorf("breaking API changes require --bump major (or auto): %s", strings.Join(apiDiff.Breaking, "; "))
		}
		minGoVersion := "1.24"
		if existing.Go != nil && existing.Go.MinGoVersion != "" {
			minGoVersion = existing.Go.MinGoVersion
		}
		meta.Go = &model.GoMeta{
			PackageName:     pkgInfo.PackageName,
			ImportPath:      path.Join(a.store.ModulePath, "pkg", id),
			MinGoVersion:    minGoVersion,
			StdlibOnly:      len(pkgInfo.ExternalImports) == 0,
			ExternalDeps:    pkgInfo.ExternalImports,
			InternalDeps:    a.normalizeInternalDeps(pkgInfo.InternalImports),
			ExportedSymbols: pkgInfo.ExportedSymbols,
		}
	} else if chosenBump == "auto" {
		chosenBump = "patch"
	}

	newVersion, err := model.BumpSemVer(existing.Version, chosenBump)
	if err != nil {
		return err
	}
	meta.Version = newVersion

	report, err := a.validateCandidate(ctx, srcDir, &meta, false)
	if err != nil {
		return err
	}
	if !report.Passed {
		a.printQualityReport(report)
		return errValidationFailed
	}
	meta.Quality = report.Metrics

	commit := a.cfg.AutoCommit && !*noGit
	updatedDir, err := a.store.Update(ctx, *language, id, srcDir, &meta, commit)
	if err != nil {
		return err
	}
	if _, err := a.rebuildIndexAndCatalog(); err != nil {
		return err
	}

	if a.jsonOut {
		return a.writeJSON(map[string]any{
			"id":          id,
			"old_version": existing.Version,
			"new_version": newVersion,
			"bump":        chosenBump,
			"api_diff":    apiDiff,
			"entry_dir":   updatedDir,
			"report":      report,
		})
	}
	_, _ = fmt.Fprintf(a.stdout, "Updated %s: v%s -> v%s (%s)\n", id, existing.Version, newVersion, chosenBump)
	return nil
}

func (a *app) cmdRemove(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	language := fs.String("lang", "go", "Entry language")
	force := fs.Bool("force", false, "Remove even if depended on by other entries")
	noGit := fs.Bool("no-git", false, "Skip git commit")

	norm := normalizeArgs(args, map[string]bool{"force": true, "no-git": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: pcl remove <id> [--lang go] [--force] [--no-git]")
	}
	id := fs.Arg(0)

	commit := a.cfg.AutoCommit && !*noGit
	if err := a.store.Remove(ctx, *language, id, *force, commit); err != nil {
		return err
	}
	if _, err := a.rebuildIndexAndCatalog(); err != nil {
		return err
	}
	if a.jsonOut {
		return a.writeJSON(map[string]any{"id": id, "removed": true})
	}
	_, _ = fmt.Fprintf(a.stdout, "Removed %s\n", id)
	return nil
}

func (a *app) buildEntryMeta(srcDir string, cf curateFlags) (*model.EntryMeta, error) {
	if err := model.ValidateSegment(cf.category); err != nil {
		return nil, fmt.Errorf("--category: %w", err)
	}
	if err := model.ValidateSegment(cf.name); err != nil {
		return nil, fmt.Errorf("--name: %w", err)
	}
	id := cf.category + "/" + cf.name
	l := strings.ToLower(strings.TrimSpace(cf.language))
	if l == "" {
		l = "go"
	}

	title := strings.TrimSpace(cf.title)
	if title == "" {
		title = id
	}
	summary := strings.TrimSpace(cf.summary)

	meta := &model.EntryMeta{
		SchemaVersion: model.SchemaVersion,
		ID:            id,
		Language:      l,
		Category:      cf.category,
		Name:          cf.name,
		Version:       cf.version,
		Title:         title,
		Summary:       summary,
		WhenToUse:     cf.whenToUse,
		WhenNotToUse:  cf.whenNotToUse,
		Tags:          cf.tags,
		Stability:     cf.stability,
		Invariants:    cf.invariants,
		Provenance: model.Provenance{
			OriginProject: cf.origin,
		},
	}

	if l == "go" {
		pkgInfo, err := golang.InspectDir(srcDir, a.store.ModulePath)
		if err != nil {
			return nil, err
		}
		if meta.Summary == "" && pkgInfo.PackageDoc != "" {
			line := strings.Split(pkgInfo.PackageDoc, "\n")[0]
			meta.Summary = strings.TrimSpace(line)
		}
		meta.Go = &model.GoMeta{
			PackageName:     pkgInfo.PackageName,
			ImportPath:      path.Join(a.store.ModulePath, "pkg", id),
			MinGoVersion:    "1.24",
			StdlibOnly:      len(pkgInfo.ExternalImports) == 0,
			ExternalDeps:    pkgInfo.ExternalImports,
			InternalDeps:    a.normalizeInternalDeps(pkgInfo.InternalImports),
			ExportedSymbols: pkgInfo.ExportedSymbols,
		}
	}
	return meta, nil
}

func (a *app) validateCandidate(ctx context.Context, dir string, meta *model.EntryMeta, skipTests bool) (*model.QualityReport, error) {
	reg := lang.DefaultRegistry()
	adapter, ok := reg.Get(meta.Language)
	if !ok {
		return nil, fmt.Errorf("unsupported language %q", meta.Language)
	}
	return adapter.Validate(ctx, quality.ValidateOptions{
		Dir:           dir,
		Category:      meta.Category,
		Name:          meta.Name,
		LibraryRoot:   a.store.Root,
		LibraryModule: a.store.ModulePath,
		Policy:        a.cfg.Policy,
		Meta:          meta,
		SkipTests:     skipTests,
		FindSimilar:   a.similarFinder(),
	})
}

func (a *app) similarFinder() quality.SimilarFinder {
	idx, err := a.loadOrBuildIndex()
	if err != nil || idx == nil {
		return nil
	}
	return func(candidate model.EntryMeta, limit int) []model.SimilarMatch {
		return search.FindSimilar(idx, candidate, limit)
	}
}

func (a *app) normalizeInternalDeps(imports []string) []string {
	prefix := strings.TrimSuffix(a.store.ModulePath, "/") + "/pkg/"
	out := make([]string, 0, len(imports))
	for _, imp := range imports {
		out = append(out, strings.TrimPrefix(imp, prefix))
	}
	return out
}

func (a *app) printQualityReport(report *model.QualityReport) {
	if a.jsonOut {
		_ = a.writeJSON(report)
		return
	}
	status := "PASS"
	if !report.Passed {
		status = "FAIL"
	}
	_, _ = fmt.Fprintf(a.stdout, "Quality: %s (cov: %.1f%%, doc: %.0f%%, max-cc: %d, max-depth: %d, max-lines: %d)\n",
		status,
		report.Metrics.CoveragePct,
		report.Metrics.DocCoveragePct,
		report.Metrics.MaxCyclomatic,
		report.Metrics.MaxNestingDepth,
		report.Metrics.MaxFuncLines,
	)
	for _, e := range report.Errors {
		loc := e.File
		if e.Line > 0 {
			loc = fmt.Sprintf("%s:%d", e.File, e.Line)
		}
		_, _ = fmt.Fprintf(a.stdout, "  [ERROR] %s (%s): %s\n", e.Rule, loc, e.Message)
	}
	for _, w := range report.Warnings {
		_, _ = fmt.Fprintf(a.stdout, "  [WARN]  %s: %s\n", w.Rule, w.Message)
	}
}
