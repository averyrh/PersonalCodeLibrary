---
name: personal-code-library
description: Searches, inspects, vendors, generalizes, and promotes reusable Go utilities in the local Personal Code Library (pcl). Use when implementing reusable Go infrastructure or utilities (search before reinventing), packaging or vendoring library code into a project, syncing vendored entries, or generalizing and promoting reusable project code into the library.
---

# Personal Code Library (`pcl`)

Reuse verified Go utilities across projects while minimizing context tokens and eliminating copy-paste drift.

Global flags: `--json` (structured output; errors emit `{"error": "..."}`), `--home <dir>` (overrides `$PCL_HOME` and `~/.pcl`). Exit codes: `0` OK, `1` runtime/usage error, `2` quality validation failure.

## Token-Efficiency Decision Rule

**Skip `pcl`** when:
- The helper is trivial (`<= 15` lines of straightforward stdlib code).
- The code is domain-specific business logic, tied to project types, or unlikely to be reused.

**Use `pcl`** when:
- Implementing reusable infrastructure or utilities (retry/backoff, chunking, concurrency helpers, parsing, rate limiting, caching, filesystem/HTTP helpers).
- Bringing an existing library package into a project.
- Extracting a battle-tested helper from a project for cross-project reuse.

Prefer compact outputs (`--compact`, `--api`, `--json`). `pcl show` defaults to `--api`; read `--full` only when adapting or reviewing internals.

## Workflow 1: Search & Consume

1. **Discover** (lowest token cost):
   ```powershell
   pcl list --compact
   pcl search "<intent>" --json
   ```
2. **Inspect API first** (never dump full source unless adapting):
   ```powershell
   pcl show <id> --api --json
   ```
   Other modes: `--examples`, `--readme`, `--full`.
3. **Consume** (choose the lowest-friction integration):
   - **Vendor** into the project (default, zero external dependency, tracked in `.pcl-manifest.json`):
     ```powershell
     pcl vendor <id> --into internal/<pkg> --with-tests --json
     ```
   - **Module import hint** (shared library module path + `go.mod` `replace`):
     ```powershell
     pcl import-hint <id>
     ```
   - **Full source** (only when adapting code that does not fit as-is):
     ```powershell
     pcl show <id> --full
     ```

See [consumption-patterns.md](./references/consumption-patterns.md) for the token cost and duplication matrix.

## Workflow 2: Curate & Promote

1. **Overlap check** (prevent duplicates):
   ```powershell
   pcl search "<intent>" --json
   ```
   If an existing entry is close, prefer `pcl update` over adding a near-duplicate.
2. **Generalize in an isolated temp directory**:
   - Strip project-specific types, globals, config structs, and logging.
   - Add full GoDoc, focused unit tests, and runnable `Example*` tests.
   - Follow [curation-rubric.md](./references/curation-rubric.md).
3. **Validate** against quality gates (exit code `2` on failure; `--fix` auto-formats):
   ```powershell
   pcl validate <temp-dir> --json
   ```
   Fix errors or document justified exceptions with `//pcl:allow <rule> <reason>`. See [quality-standards.md](./references/quality-standards.md).
4. **Stage** for review (validates and writes to `_drafts/`; exits `2` if validation fails):
   ```powershell
   pcl stage <temp-dir> --category <cat> --name <name> \
     --title "<Title>" \
     --summary "<One-sentence summary>" \
     --tags <tag1>,<tag2> \
     --when-to-use "<Use case>" \
     --json
   ```
5. **Present scorecard and exported signatures to the user**. Include validation metrics, coverage, warnings, and any `//pcl:allow` suppressions.
6. **Promote after user approval** (re-validates strictly; use `pcl add` only if the user explicitly asks to skip staging):
   ```powershell
   pcl promote <cat>/<name>
   ```

## Workflow 3: Sync & Health

```powershell
# Check drift between vendored packages and the library
pcl diff --project .

# Pull updated library versions (refuses local edits unless --force)
pcl sync [id] --project .

# Publish a new version with DiffAPI SemVer enforcement (auto|patch|minor|major)
pcl update <id> <dir> --bump auto

# Verify library tests, content hash drift, index presence, and git status
pcl doctor
```

## Reference Guides

- [curation-rubric.md](./references/curation-rubric.md) — library-grade bar, deduplication check, and Go generalization checklist.
- [quality-standards.md](./references/quality-standards.md) — `pcl validate` rules, default thresholds, and `//pcl:allow` policy.
- [consumption-patterns.md](./references/consumption-patterns.md) — token cost matrix, vendor vs import-hint vs full source, and `.pcl-manifest.json` sync workflow.
