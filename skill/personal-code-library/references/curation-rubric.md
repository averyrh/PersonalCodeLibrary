# Curation Rubric

Use this guide when deciding whether code belongs in the Personal Code Library (`pcl`) and how to generalize it before running `pcl validate` and `pcl stage`.

## Library-Grade vs Project-Local

| Criterion | Library-Grade (Curate) | Project-Local (Keep in Project) |
| --- | --- | --- |
| Scope | Useful across 2+ independent projects | Tied to one product, schema, or domain model |
| Size & Complexity | Non-trivial (`> 15` lines or subtle edge cases like cancellation, jitter, overflow, escaping) | Trivial wrapper or one-liner easily re-written in seconds |
| Dependencies | Pure Go stdlib preferred; minimal well-justified deps only | Pulls in project frameworks, ORM models, or internal packages |
| API Surface | Small, cohesive, self-contained package with clear invariants | Sprawling helpers coupled to caller state or globals |
| Stability | Clear contract, deterministic tests, edge cases handled | Rapidly changing prototype or one-off migration script |

## Deduplication Check

Before generalizing new code:

1. Run `pcl search "<intent>" --json` with 2–3 synonyms (e.g., `"retry backoff"`, `"exponential retry"`).
2. Inspect close matches with `pcl show <id> --api --json`.
3. Decide:
   - **Reuse as-is** if the exported API already satisfies the need.
   - **Update existing entry** (`pcl update <id> <dir>`) if a small, backward-compatible addition solves the gap.
   - **Create a new entry** only when semantics, dependency profile, or invariants are genuinely distinct.

## Go Generalization Checklist

Before staging a package in a temporary directory:

- [ ] **No project imports**: remove any `internal/...`, relative imports, or references to the origin repo module.
- [ ] **Replace domain types**: use concrete stdlib types or tight Go generics (`[T any]`, `[S ~[]E, E any]`).
- [ ] **Inject side effects**: accept `context.Context`, clocks/sleeps, RNGs, or `io.Reader`/`io.Writer` via config or parameters so tests run fast and deterministically.
- [ ] **No global mutable state**: avoid `init()` side effects and package-level mutable caches/clients.
- [ ] **Return explicit errors**: never `panic` in normal library paths (only explicit `Must*` constructors if truly needed); wrap underlying errors with `%w` when helpful.
- [ ] **No stray output**: remove `fmt.Print*` and `log.Print*` calls; return values/errors or accept a callback/logger if observability is part of the API.
- [ ] **Complete GoDoc**: package comment in `doc.go` plus doc comments on every exported type, constant, variable, function, and method.
- [ ] **Tests and examples**: add table-driven unit tests covering edge cases and cancellation/error paths, plus at least one runnable `Example*` function.
- [ ] **Metadata hygiene**: pick a lowercase `<category>/<name>` ID (`[a-z0-9][a-z0-9_-]*`), concise `title` and `summary`, actionable `when_to_use` / `when_not_to_use`, and explicit `invariants`.
- [ ] **Formatting and static checks**: run `gofmt -l`, `go vet`, and `go test -count=1 -cover`.
