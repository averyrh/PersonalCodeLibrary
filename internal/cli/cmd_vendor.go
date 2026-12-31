package cli

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/avery/personal-code-library/internal/vendor"
)

func (a *app) cmdVendor(args []string) error {
	fs := flag.NewFlagSet("vendor", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	into := fs.String("into", "", "Target directory inside consumer project")
	project := fs.String("project", "", "Consumer project root (defaults to detected go.mod dir)")
	pkgName := fs.String("pkg", "", "Override Go package name")
	withTests := fs.Bool("with-tests", false, "Also vendor *_test.go files")
	dryRun := fs.Bool("dry-run", false, "Preview without writing files")
	noManifest := fs.Bool("no-manifest", false, "Do not update .pcl-manifest.json")
	language := fs.String("lang", "go", "Entry language")

	norm := normalizeArgs(args, map[string]bool{
		"with-tests":  true,
		"dry-run":     true,
		"no-manifest": true,
	})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	if fs.NArg() < 1 || *into == "" {
		return fmt.Errorf("usage: pcl vendor <id> --into <dir> [--project <dir>] [--pkg <name>] [--with-tests] [--dry-run] [--no-manifest]")
	}
	id := fs.Arg(0)

	res, err := vendor.Vendor(vendor.VendorOptions{
		LibraryRoot:   a.store.Root,
		LibraryModule: a.store.ModulePath,
		EntryID:       id,
		Language:      *language,
		IntoDir:       *into,
		ProjectRoot:   *project,
		PackageName:   *pkgName,
		WithTests:     *withTests,
		DryRun:        *dryRun,
		NoManifest:    *noManifest,
	})
	if err != nil {
		return err
	}

	if !*dryRun {
		_ = a.store.IncrementUsage(*language, id)
	}

	if a.jsonOut {
		return a.writeJSON(res)
	}
	action := "Vendored"
	if res.DryRun {
		action = "Dry-run vendor"
	}
	_, _ = fmt.Fprintf(a.stdout, "%s %s@%s (%d package(s))\n", action, res.EntryID, res.Version, len(res.VendoredPackages))
	for _, vp := range res.VendoredPackages {
		_, _ = fmt.Fprintf(a.stdout, "  %s -> %s (%d file(s))\n", vp.EntryID, vp.TargetDir, len(vp.Files))
	}
	if len(res.MissingExternalDeps) > 0 {
		_, _ = fmt.Fprintf(a.stdout, "Missing external deps in go.mod: %s\n", strings.Join(res.MissingExternalDeps, ", "))
	}
	for _, w := range res.Warnings {
		_, _ = fmt.Fprintf(a.stdout, "Warning: %s\n", w)
	}
	return nil
}

func (a *app) cmdDiff(args []string) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	project := fs.String("project", ".", "Consumer project root")

	norm := normalizeArgs(args, map[string]bool{})
	if err := fs.Parse(norm); err != nil {
		return err
	}

	root := *project
	if root == "" {
		root, _ = os.Getwd()
	}
	diffs, err := vendor.DiffProject(a.store.Root, root)
	if err != nil {
		return err
	}
	if a.jsonOut {
		return a.writeJSON(diffs)
	}
	if len(diffs) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No vendored entries found.")
		return nil
	}
	for _, d := range diffs {
		_, _ = fmt.Fprintf(a.stdout, "%-20s %-20s %s\n", d.EntryID, d.Status, d.Message)
	}
	return nil
}

func (a *app) cmdSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	project := fs.String("project", ".", "Consumer project root")
	force := fs.Bool("force", false, "Overwrite locally modified files")

	norm := normalizeArgs(args, map[string]bool{"force": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}
	entryID := ""
	if fs.NArg() > 0 {
		entryID = fs.Arg(0)
	}

	results, err := vendor.SyncProject(a.store.Root, a.store.ModulePath, *project, entryID, *force)
	if err != nil {
		return err
	}
	if a.jsonOut {
		return a.writeJSON(results)
	}
	if len(results) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No vendored entries to sync.")
		return nil
	}
	for _, r := range results {
		_, _ = fmt.Fprintf(a.stdout, "%-20s %-20s %s\n", r.EntryID, r.Status, r.Message)
	}
	return nil
}
