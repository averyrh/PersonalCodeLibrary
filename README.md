# Personal Code Library (`pcl`)

A zero-dependency Go CLI and agent skill for curating, validating, discovering, and vendoring high-quality reusable code across projects.

## Install

```sh
go install ./cmd/pcl
```

## Quickstart

```sh
# Initialize ~/.pcl with gold-standard stdlib-only seed packages
pcl init --with-examples

# Install the bundled Gemini agent skill globally
pcl install-skill --global

# Discover existing utilities with minimal token usage
pcl list --compact
pcl search "exponential backoff retry" --compact
pcl show resilience/retry --api

# Vendor a package into a consumer project (rewrites imports & tracks .pcl-manifest.json)
pcl vendor resilience/retry --into internal/retry --with-tests

# Check for drift or upstream updates
pcl diff --project .
pcl sync --project .
```

## Commands

| Group | Command | Description |
| --- | --- | --- |
| Library | `init [dir] [--module] [--with-examples] [--no-git]` | Initialize library layout, `go.mod`, seeds, `CATALOG.md`, and `index.json` |
| Library | `config [show \| get <k> \| set <k> <v>]` | View or update configuration and quality thresholds |
| Library | `reindex` | Rebuild `index.json` and `CATALOG.md` |
| Library | `doctor` | Run `go test ./pkg/...`, check content hash drift, index, and git status |
| Discovery | `list [--compact] [--category] [--lang] [--tag] [--stdlib-only] [--drafts]` | List entries (compact single-line mode saves tokens) |
| Discovery | `search <query> [--compact] [--limit N] ...` | Weighted multi-field BM25 search |
| Discovery | `show <id> [--api \| --examples \| --readme \| --full]` | Inspect entry details (defaults to `--api`) |
| Discovery | `import-hint <id>` | Print Go `import` and `go.mod` `replace` lines |
| Curation | `validate <path-or-id> [--fix] [--skip-tests]` | Run strict quality gates (exits `2` on failure) |
| Curation | `stage <src-dir> --category <c> --name <n> [flags]` | Stage a candidate in `_drafts/` with validation scorecard |
| Curation | `promote <id> [--lang go] [--no-git]` | Re-validate and promote draft into the library |
| Curation | `add <src-dir> --category <c> --name <n> [flags]` | Validate and add directly to the library |
| Curation | `update <id> <src-dir> [--bump auto\|patch\|minor\|major]` | Diff API, enforce SemVer bump, re-validate, and update |
| Curation | `remove <id> [--force]` | Remove entry (guards reverse `InternalDeps`) |
| Consumption | `vendor <id> --into <dir> [--pkg] [--with-tests] [--dry-run]` | AST-rewrite & vendor entry (+ transitive intra-lib deps) |
| Consumption | `diff [--project .]` | Detect local edits and upstream library updates |
| Consumption | `sync [id] [--project .] [--force]` | Pull upstream updates (refuses overwriting local edits without `--force`) |
| Skill | `install-skill [--global \| --workspace \| --target <dir>] [--force]` | Extract the bundled `personal-code-library` agent skill |

## Default Quality Gates

- `gofmt` clean (auto-fixable with `--fix`)
- `go build ./...` & `go vet ./...` clean in an isolated temp module
- `go test -count=1` passing (uses `-race` when CGO + C compiler are available)
- Statement coverage ≥ `75%`
- Exported GoDoc coverage = `100%` (package comment + every exported symbol)
- Cyclomatic complexity: warn > `10`, error > `15`
- Control-flow nesting depth: warn > `3`, error > `4`
- Function body non-blank/non-comment LOC: warn > `60`, error > `100`
- Parameter count: warn > `5`
- Zero `/internal/` or relative imports, hardcoded user home paths, `TODO`/`FIXME`/`HACK`/`XXX`, non-`Must*` `panic`, or stray `fmt.Print*`/`log.Print*`
- Escape hatch: `//pcl:allow <rule> <non-empty reason>` on the same or preceding line
