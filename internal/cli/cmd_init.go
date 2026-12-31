package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/store"
)

func (a *app) cmdInit(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	modulePath := fs.String("module", config.DefaultModulePath, "Go module path for library")
	withExamples := fs.Bool("with-examples", false, "Install gold-standard seed packages")
	noGit := fs.Bool("no-git", false, "Disable automatic git commit")

	norm := normalizeArgs(args, map[string]bool{"with-examples": true, "no-git": true})
	if err := fs.Parse(norm); err != nil {
		return err
	}

	libRoot := a.cfg.LibraryRoot
	if fs.NArg() > 0 {
		abs, err := filepath.Abs(fs.Arg(0))
		if err != nil {
			return err
		}
		libRoot = abs
	}

	cfg := a.cfg
	cfg.LibraryRoot = libRoot
	cfg.ModulePath = *modulePath
	if *noGit {
		cfg.AutoCommit = false
	}
	if err := config.Save(a.homeDir, cfg); err != nil {
		return err
	}
	a.cfg = cfg
	a.store = store.New(cfg)

	if err := a.store.Init(ctx, *withExamples); err != nil {
		return err
	}
	idx, err := a.rebuildIndexAndCatalog()
	if err != nil {
		return err
	}

	if a.jsonOut {
		return a.writeJSON(map[string]any{
			"home":          a.homeDir,
			"library_root":  cfg.LibraryRoot,
			"module_path":   cfg.ModulePath,
			"with_examples": *withExamples,
			"total_entries": idx.TotalEntries,
		})
	}
	_, _ = fmt.Fprintf(a.stdout, "Initialized pcl library at %s (%d entries)\n", cfg.LibraryRoot, idx.TotalEntries)
	return nil
}

func (a *app) cmdConfig(args []string) error {
	if len(args) == 0 || args[0] == "show" {
		if a.jsonOut {
			return a.writeJSON(a.cfg)
		}
		_, _ = fmt.Fprintf(a.stdout, "library_root=%s\nmodule_path=%s\nauto_commit=%t\n", a.cfg.LibraryRoot, a.cfg.ModulePath, a.cfg.AutoCommit)
		_, _ = fmt.Fprintf(a.stdout, "policy.min_coverage_pct=%.1f\npolicy.require_doc_percent=%.1f\npolicy.warn_cyclomatic=%d\npolicy.max_cyclomatic=%d\npolicy.warn_nesting_depth=%d\npolicy.max_nesting_depth=%d\npolicy.warn_func_lines=%d\npolicy.max_func_lines=%d\npolicy.warn_param_count=%d\npolicy.require_examples=%t\npolicy.allow_external_deps=%t\n",
			a.cfg.Policy.MinCoveragePct,
			a.cfg.Policy.RequireDocPercent,
			a.cfg.Policy.WarnCyclomatic,
			a.cfg.Policy.MaxCyclomatic,
			a.cfg.Policy.WarnNestingDepth,
			a.cfg.Policy.MaxNestingDepth,
			a.cfg.Policy.WarnFuncLines,
			a.cfg.Policy.MaxFuncLines,
			a.cfg.Policy.WarnParamCount,
			a.cfg.Policy.RequireExamples,
			a.cfg.Policy.AllowExternalDeps,
		)
		return nil
	}

	switch args[0] {
	case "get":
		if len(args) < 2 {
			return fmt.Errorf("usage: pcl config get <key>")
		}
		val, err := getConfigValue(a.cfg, args[1])
		if err != nil {
			return err
		}
		if a.jsonOut {
			return a.writeJSON(map[string]any{"key": args[1], "value": val})
		}
		_, _ = fmt.Fprintf(a.stdout, "%v\n", val)
		return nil
	case "set":
		if len(args) < 3 {
			return fmt.Errorf("usage: pcl config set <key> <value>")
		}
		cfg := a.cfg
		if err := setConfigValue(&cfg, args[1], args[2]); err != nil {
			return err
		}
		if err := config.Save(a.homeDir, cfg); err != nil {
			return err
		}
		a.cfg = cfg
		if a.jsonOut {
			return a.writeJSON(map[string]any{"key": args[1], "value": args[2], "saved": true})
		}
		_, _ = fmt.Fprintf(a.stdout, "Set %s = %s\n", args[1], args[2])
		return nil
	default:
		return fmt.Errorf("unknown config subcommand %q (expected show, get, or set)", args[0])
	}
}

func getConfigValue(cfg config.Config, key string) (any, error) {
	switch key {
	case "library_root":
		return cfg.LibraryRoot, nil
	case "module_path":
		return cfg.ModulePath, nil
	case "auto_commit":
		return cfg.AutoCommit, nil
	case "policy.min_coverage_pct":
		return cfg.Policy.MinCoveragePct, nil
	case "policy.warn_cyclomatic":
		return cfg.Policy.WarnCyclomatic, nil
	case "policy.max_cyclomatic":
		return cfg.Policy.MaxCyclomatic, nil
	case "policy.warn_nesting_depth":
		return cfg.Policy.WarnNestingDepth, nil
	case "policy.max_nesting_depth":
		return cfg.Policy.MaxNestingDepth, nil
	case "policy.warn_func_lines":
		return cfg.Policy.WarnFuncLines, nil
	case "policy.max_func_lines":
		return cfg.Policy.MaxFuncLines, nil
	case "policy.warn_param_count":
		return cfg.Policy.WarnParamCount, nil
	case "policy.require_examples":
		return cfg.Policy.RequireExamples, nil
	case "policy.require_doc_percent":
		return cfg.Policy.RequireDocPercent, nil
	case "policy.allow_external_deps":
		return cfg.Policy.AllowExternalDeps, nil
	default:
		return nil, fmt.Errorf("unknown config key %q", key)
	}
}

func setConfigValue(cfg *config.Config, key, raw string) error {
	switch key {
	case "library_root":
		cfg.LibraryRoot = raw
	case "module_path":
		cfg.ModulePath = raw
	case "auto_commit":
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		cfg.AutoCommit = b
	case "policy.min_coverage_pct":
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return err
		}
		cfg.Policy.MinCoveragePct = f
	case "policy.require_doc_percent":
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return err
		}
		cfg.Policy.RequireDocPercent = f
	case "policy.warn_cyclomatic":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return err
		}
		cfg.Policy.WarnCyclomatic = n
	case "policy.max_cyclomatic":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return err
		}
		cfg.Policy.MaxCyclomatic = n
	case "policy.warn_nesting_depth":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return err
		}
		cfg.Policy.WarnNestingDepth = n
	case "policy.max_nesting_depth":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return err
		}
		cfg.Policy.MaxNestingDepth = n
	case "policy.warn_func_lines":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return err
		}
		cfg.Policy.WarnFuncLines = n
	case "policy.max_func_lines":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return err
		}
		cfg.Policy.MaxFuncLines = n
	case "policy.warn_param_count":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return err
		}
		cfg.Policy.WarnParamCount = n
	case "policy.require_examples":
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		cfg.Policy.RequireExamples = b
	case "policy.allow_external_deps":
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		cfg.Policy.AllowExternalDeps = b
	default:
		return fmt.Errorf("unknown config key %q", key)
	}
	return nil
}

func (a *app) cmdReindex(_ []string) error {
	idx, err := a.rebuildIndexAndCatalog()
	if err != nil {
		return err
	}
	if a.jsonOut {
		return a.writeJSON(map[string]any{
			"library_root":  a.store.Root,
			"total_entries": idx.TotalEntries,
			"generated_at":  idx.GeneratedAt,
		})
	}
	_, _ = fmt.Fprintf(a.stdout, "Reindexed %d entries in %s\n", idx.TotalEntries, a.store.Root)
	return nil
}

func (a *app) cmdDoctor(ctx context.Context, _ []string) error {
	entries, err := a.store.ListEntries(false)
	if err != nil {
		return err
	}

	var hashDrift []string
	totalUses := 0
	goEntries := 0
	for _, e := range entries {
		totalUses += e.Provenance.UsageCount
		if e.Language == "" || strings.EqualFold(e.Language, "go") {
			goEntries++
		}
		dir := a.store.EntryDir(e.Language, e.ID)
		actual, hErr := store.DirHash(dir)
		if hErr == nil && e.Quality.ContentHash != "" && actual != e.Quality.ContentHash {
			hashDrift = append(hashDrift, e.ID)
		}
	}

	testsOK := true
	testOut := ""
	if goEntries > 0 {
		cmd := exec.CommandContext(ctx, "go", "test", "./pkg/...")
		cmd.Dir = a.store.Root
		out, tErr := cmd.CombinedOutput()
		testOut = strings.TrimSpace(string(out))
		if tErr != nil {
			testsOK = false
		}
	}

	indexFresh := false
	if _, statErr := os.Stat(filepath.Join(a.store.Root, "index.json")); statErr == nil {
		indexFresh = true
	}
	gitStatus, _ := store.GitStatus(ctx, a.store.Root)
	gitClean := strings.TrimSpace(gitStatus) == ""

	report := map[string]any{
		"library_root":  a.store.Root,
		"total_entries": len(entries),
		"total_uses":    totalUses,
		"tests_passed":  testsOK,
		"hash_drift":    hashDrift,
		"index_present": indexFresh,
		"git_clean":     gitClean,
		"healthy":       testsOK && len(hashDrift) == 0,
	}
	if testOut != "" && !testsOK {
		report["test_output"] = testOut
	}

	if a.jsonOut {
		return a.writeJSON(report)
	}
	_, _ = fmt.Fprintf(a.stdout, "Library: %s\nEntries: %d (total uses: %d)\nTests passed: %t\nHash drift: %d\nIndex present: %t\nGit clean: %t\n",
		a.store.Root, len(entries), totalUses, testsOK, len(hashDrift), indexFresh, gitClean)
	if len(hashDrift) > 0 {
		_, _ = fmt.Fprintf(a.stdout, "Drifted entries: %s\n", strings.Join(hashDrift, ", "))
	}
	if !testsOK && testOut != "" {
		_, _ = fmt.Fprintf(a.stdout, "\n%s\n", testOut)
	}
	return nil
}
