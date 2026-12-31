# Consumption Patterns

Choose the integration pattern that minimizes both **context tokens** and **cross-project duplication**.

## Token Cost & Duplication Matrix

| Step / Command | Relative Token Cost | Duplication Risk | When to Use |
| --- | --- | --- | --- |
| `pcl list --compact` | Very low | None | Quick inventory (`<id> (v<ver>) [<lang>, stdlib\|<N> ext] — <summary> \| <symbols>`). |
| `pcl search "<intent>" --json` | Low | Prevents duplication | Finding matching entries before writing new code. |
| `pcl show <id> --api --json` | Low | None | **Default `show` mode.** Exported signatures, invariants, and `when_to_use` without loading implementation code. |
| `pcl vendor <id> --into internal/<pkg> --with-tests --json` | Minimal | Low (tracked via manifest) | **Default consumption.** Copies the package (plus transitive intra-library deps), rewrites package name & imports, preserves `//go:build` lines, and records hashes in `.pcl-manifest.json`. |
| `pcl import-hint <id>` | Very low | Zero | Prints Go `import` line + `go.mod` `replace` directive for sharing the local library module directly. |
| `pcl show <id> --full` | High | Medium–High if copied manually | **Last resort.** Only when adapting internals or auditing an implementation before vendoring. |

## Recommended Agent Sequence

1. Check if a suitable package exists:
   ```powershell
   pcl search "retry backoff" --json
   ```
2. Verify it fits using **API-only** inspection (`--api` is the default):
   ```powershell
   pcl show resilience/retry --api --json
   ```
3. Vendor directly into `internal/<pkg>` with tests so the project stays self-contained with zero external dependency:
   ```powershell
   pcl vendor resilience/retry --into internal/retry --with-tests --json
   ```
4. Import the newly vendored package and write only the project-specific caller code.

## `.pcl-manifest.json` & Sync Workflow

Every `pcl vendor` command (unless `--dry-run` or `--no-manifest`) records entry metadata in `.pcl-manifest.json` at the consumer project root:

- `entry_id`, `language`, `version`, and `source_hash` from the library at vendor time.
- `target_dir`, `target_package`, `target_import_path`, and `with_tests`.
- `file_hashes` (SHA-256 per vendored file) so local edits are detected accurately.

### Detecting and Applying Updates

```powershell
# Compare vendored copies against the current library
pcl diff --project .

# Update cleanly vendored entries (refuses locally modified files unless --force)
pcl sync [id] --project .
```

`pcl diff` statuses:
- `up-to-date` — local files match the manifest and library version/hash.
- `upstream-available` — local files are unmodified and a newer library revision exists.
- `locally-modified` — local files were edited since vendoring; upstream is unchanged.
- `diverged` — both local files and the library changed since vendoring.
- `missing-in-library` — the vendored entry no longer exists in the library.

When a vendored file has local edits:
- If the edit is project-specific, keep it isolated or adapt after reviewing the diff.
- If the edit is generally useful, generalize it and publish back to the library with `pcl update <id> <dir> --bump auto`, then re-sync other projects.
