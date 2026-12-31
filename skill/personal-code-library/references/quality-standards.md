# Quality Standards (`pcl validate`)

Every package staged, promoted, updated, or added to `pcl` is checked by `pcl validate`. Validation failure exits with code `2` and blocks promotion until fixed or explicitly waived with an inline `//pcl:allow` directive.

## Default Thresholds

| Metric | Warning | Error | Config Key |
| --- | --- | --- | --- |
| Test coverage | — | `< 75%` | `policy.min_coverage_pct` |
| GoDoc coverage | — | `< 100%` | `policy.require_doc_percent` |
| Cyclomatic complexity | `> 10` | `> 15` | `policy.warn_cyclomatic` / `policy.max_cyclomatic` |
| Nesting depth | `> 3` | `> 4` | `policy.warn_nesting_depth` / `policy.max_nesting_depth` |
| Function length (LOC) | `> 60` | `> 100` | `policy.warn_func_lines` / `policy.max_func_lines` |
| Parameter count | `> 5` | — | `policy.warn_param_count` |
| Runnable examples | optional | — | `policy.require_examples` (default `false`) |
| External dependencies | warn | — | `policy.allow_external_deps` (default `true`; error when `false`) |

## Validation Rules

| Rule | Severity | What It Checks |
| --- | --- | --- |
| `package-doc` | Error | Package has a package-level GoDoc comment (`// Package <name> ...`). |
| `godoc-missing` | Error | Every exported func, method, type, const, or var has a GoDoc comment. |
| `godoc-prefix` | Warning | Exported symbol GoDoc comment starts with the symbol name. |
| `cyclomatic` | Warn / Error | Per-function cyclomatic complexity (`warn > 10`, `err > 15`). |
| `nesting-depth` | Warn / Error | Per-function control-flow nesting depth (`warn > 3`, `err > 4`; flat `else if` stays at same depth). |
| `func-lines` | Warn / Error | Per-function non-blank, non-comment body LOC (`warn > 60`, `err > 100`). |
| `param-count` | Warning | Function parameter count (`warn > 5`). |
| `coupled-import` | Error | Forbids imports containing `/internal/` or starting with `.`. |
| `hardcoded-path` | Error | Forbids hardcoded user paths (`C:\Users\`, `c:/users/`, `/Users/`, `/home/`) in non-test string literals. |
| `todo-comment` | Error | Forbids `TODO`, `FIXME`, `HACK`, or `XXX` comments in non-test files. |
| `panic` | Error | Forbids `panic(...)` outside `Must*` functions. |
| `debug-io` | Error | Forbids `fmt.Print*` / `log.Print*` calls in non-test library code (relaxed for categories `cli` and `logging`). |
| `init-func` | Warning | Flags `init()` functions that may introduce hidden side effects. |
| `external-dep` | Warn / Error | Flags external module imports (warning when `allow_external_deps` is `true`, error when `false`). |
| `allow-directive` | Error | Rejects bare `//pcl:allow <rule>` directives missing a non-empty reason. |

In addition to AST/portability rules, `pcl validate` checks `gofmt` formatting (auto-fixed with `--fix`), isolated `go build ./...`, `go vet ./...`, `go test -count=1 -coverprofile=cover.out ./...` (skipped with `--skip-tests`), statement coverage threshold, and similar existing entries.

## Suppression Policy: `//pcl:allow`

Use inline suppressions only when fixing the finding would make the code worse (for example, a clean state machine or protocol parser).

Syntax:

```go
//pcl:allow <rule> <clear justification>
```

Rules for using `//pcl:allow`:
1. Place the comment directly on or above the offending line/declaration.
2. Always include a concrete non-empty reason explaining *why* the rule does not apply (a bare `//pcl:allow <rule>` fails with `allow-directive`).
3. Never use `//pcl:allow` to silence failing tests, missing GoDoc, `gofmt`, `go vet`, or hardcoded paths.
4. Surface every `//pcl:allow` directive to the user during the staging review before `pcl promote`.
