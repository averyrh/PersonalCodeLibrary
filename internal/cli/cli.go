package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/avery/personal-code-library/internal/config"
	"github.com/avery/personal-code-library/internal/search"
	"github.com/avery/personal-code-library/internal/store"
)

const (
	exitOK               = 0
	exitErr              = 1
	exitValidationFailed = 2
)

var errValidationFailed = errors.New("validation failed")

type app struct {
	stdout  io.Writer
	stderr  io.Writer
	jsonOut bool
	homeDir string
	cfg     config.Config
	store   *store.Store
}

// Run executes the pcl CLI and returns the process exit code:
// 0 = success, 1 = runtime/usage error, 2 = quality validation failure.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	jsonOut, homeOverride, rest, err := extractGlobalFlags(args)
	if err != nil {
		return emitError(stdout, stderr, jsonOut, err)
	}

	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		printUsage(stdout)
		return exitOK
	}

	cmd := rest[0]
	cmdArgs := rest[1:]

	homeDir, err := config.ResolveHome(homeOverride)
	if err != nil {
		return emitError(stdout, stderr, jsonOut, err)
	}
	cfg, err := config.Load(homeDir)
	if err != nil {
		return emitError(stdout, stderr, jsonOut, err)
	}

	a := &app{
		stdout:  stdout,
		stderr:  stderr,
		jsonOut: jsonOut,
		homeDir: homeDir,
		cfg:     cfg,
		store:   store.New(cfg),
	}

	switch cmd {
	case "init":
		err = a.cmdInit(ctx, cmdArgs)
	case "config":
		err = a.cmdConfig(cmdArgs)
	case "reindex":
		err = a.cmdReindex(cmdArgs)
	case "doctor":
		err = a.cmdDoctor(ctx, cmdArgs)
	case "list":
		err = a.cmdList(cmdArgs)
	case "search":
		err = a.cmdSearch(cmdArgs)
	case "show":
		err = a.cmdShow(cmdArgs)
	case "import-hint":
		err = a.cmdImportHint(cmdArgs)
	case "validate":
		err = a.cmdValidate(ctx, cmdArgs)
	case "stage":
		err = a.cmdStage(ctx, cmdArgs)
	case "promote":
		err = a.cmdPromote(ctx, cmdArgs)
	case "add":
		err = a.cmdAdd(ctx, cmdArgs)
	case "update":
		err = a.cmdUpdate(ctx, cmdArgs)
	case "remove":
		err = a.cmdRemove(ctx, cmdArgs)
	case "vendor":
		err = a.cmdVendor(cmdArgs)
	case "diff":
		err = a.cmdDiff(cmdArgs)
	case "sync":
		err = a.cmdSync(cmdArgs)
	case "install-skill":
		err = a.cmdInstallSkill(cmdArgs)
	default:
		err = fmt.Errorf("unknown command %q (run `pcl help` for usage)", cmd)
	}

	if err != nil {
		if errors.Is(err, errValidationFailed) {
			return exitValidationFailed
		}
		return emitError(stdout, stderr, jsonOut, err)
	}
	return exitOK
}

func extractGlobalFlags(args []string) (bool, string, []string, error) {
	jsonOut := false
	homeOverride := ""
	rest := make([]string, 0, len(args))

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		switch {
		case arg == "--json" || arg == "-json":
			jsonOut = true
		case arg == "--home" || arg == "-home":
			if i+1 >= len(args) {
				return false, "", nil, fmt.Errorf("flag %s requires a value", arg)
			}
			i++
			homeOverride = args[i]
		case strings.HasPrefix(arg, "--home="):
			homeOverride = strings.TrimPrefix(arg, "--home=")
		case strings.HasPrefix(arg, "-home="):
			homeOverride = strings.TrimPrefix(arg, "-home=")
		default:
			rest = append(rest, arg)
		}
	}
	return jsonOut, homeOverride, rest, nil
}

func (a *app) writeJSON(v any) error {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func emitError(stdout, stderr io.Writer, jsonOut bool, err error) int {
	if jsonOut {
		payload := map[string]string{"error": err.Error()}
		data, mErr := json.MarshalIndent(payload, "", "  ")
		if mErr == nil {
			_, _ = fmt.Fprintf(stdout, "%s\n", string(data))
			return exitErr
		}
	}
	_, _ = fmt.Fprintf(stderr, "error: %s\n", err.Error())
	return exitErr
}

func (a *app) rebuildIndexAndCatalog() (*search.Index, error) {
	entries, err := a.store.ListEntries(false)
	if err != nil {
		return nil, err
	}
	if err := a.store.GenerateCatalog(entries); err != nil {
		return nil, err
	}
	idx, err := search.BuildIndex(a.store.Root, a.store.ModulePath)
	if err != nil {
		return nil, err
	}
	if err := search.SaveIndex(a.store.Root, idx); err != nil {
		return nil, err
	}
	return idx, nil
}

func (a *app) loadOrBuildIndex() (*search.Index, error) {
	idx, err := search.LoadIndex(a.store.Root)
	if err == nil {
		return idx, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		// Still rebuild if missing/unreadable.
		idx, buildErr := search.BuildIndex(a.store.Root, a.store.ModulePath)
		if buildErr != nil {
			return nil, err
		}
		return idx, nil
	}
	return search.BuildIndex(a.store.Root, a.store.ModulePath)
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `pcl - Personal Code Library CLI

Usage:
  pcl <command> [flags] [args]

Global flags:
  --json             Emit structured JSON output
  --home <dir>       Override pcl home directory (default: $PCL_HOME or ~/.pcl)

Library management:
  init [dir] [--module <path>] [--with-examples] [--no-git]
  config [show | get <key> | set <key> <val>]
  reindex
  doctor

Discovery:
  list [--compact] [--category <c>] [--lang <l>] [--tag <t>] [--stdlib-only] [--drafts]
  search <query> [--compact] [--category <c>] [--lang <l>] [--tag <t>] [--stdlib-only] [--stability <s>] [--limit N]
  show <id> [--api | --examples | --readme | --full] [--lang <l>] [--draft]
  import-hint <id>

Curation & quality:
  validate <path-or-id> [--fix] [--lang <l>] [--category <c>] [--skip-tests]
  stage <source-dir> --category <c> --name <n> [--lang go] [--title ...] [--summary ...] [--tags a,b]
  promote <id> [--lang go] [--no-git]
  add <source-dir> --category <c> --name <n> [--lang go] [--title ...] [--summary ...] [--tags a,b]
  update <id> <source-dir> [--bump auto|patch|minor|major] [--lang go] [--no-git]
  remove <id> [--lang go] [--force] [--no-git]

Consumption & sync:
  vendor <id> --into <dir> [--project <dir>] [--pkg <name>] [--with-tests] [--dry-run] [--no-manifest] [--lang go]
  diff [--project .]
  sync [id] [--project .] [--force]

Agent skill:
  install-skill [--global | --workspace | --target <dir>] [--force] [--dry-run]
`)
}
