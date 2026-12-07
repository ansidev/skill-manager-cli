# Research: install-target-mode

## Summary

Extension of an existing CLI. Discovery was light: the change has one natural chokepoint (`targetdirs.Resolve`), an existing per-outcome `Targets` field that is populated but never rendered, and a store layer that already exposes managed-link detection (`store.UnlinkManagedSkill`, `linkPointsTo`). No new dependency is required.

## Research log

### Target resolution chokepoint

- `targetdirs.Resolve(skillDirsFlag, agentsFlag, cfg)` at `internal/targetdirs/targetdirs.go:17` is the only resolver imported by the app. Call sites: `apply` (app.go:193), `install` (793), `uninstall` (969), `removeSkill` sweep (1231).
- `internal/skilldirs` is a byte-identical copy with zero importers; only `skilldirs` has tests. Adding mode logic to one copy would leave a stale mirror, so the design deletes `skilldirs` and moves its tests next to the live package.
- `removeSkill` deliberately resolves `("", "", cfg)` — the full configured dir set — to sweep links left behind in directories the user did not select. That behaviour is retained and becomes the basis of stale-link detection.

### Config validation constraints

- `config.Validate` (config.go:61-92) runs at `config.Load`, and also runs against a synthetic single-entry config built by `validateDirectSelection` (app.go:1130-1138) that carries **no `Dirs` map**. Cross-field validation of `excluded_dirs` inside `Validate` would therefore reject valid direct-command selections. The design separates shape validation (mode value, empty exclusion names) from target-graph validation (`excluded_dirs` refers to a real `dirs` key; `agent-specific` has a usable dir), the latter running only where a loaded user config exists.

### Dry-run reality

- `commandLogger` returns a `slog` handler over `io.Discard` (app.go:1437-1439); the existing `logger.Info("dry-run: would link skill", ...)` lines are invisible to the user. Dry-run output must be written to `commandWriter(c)` directly, not through the logger.
- `operationOutcome.Targets` is set at ten sites and read nowhere; `logSummary` only prints `CreatedLinks`/`DeletedLinks`. This is the natural hook for reporting the effective plan.

### Store primitives available for pruning

- `store.UnlinkManagedSkill(storePath, linkPath)` removes only a symlink that resolves to `storePath` and leaves user-owned paths untouched (store.go:87-111). `store.LinkSkill` refuses non-symlink destinations (`ErrPathConflict`).
- `linkPointsTo` is unexported; stale detection reuses `UnlinkManagedSkill`'s return value (`bool` changed) rather than duplicating readlink logic in `app`.

### Name collision found

- `universal` was the issue author's word for `~/.agents/skills`, which is the **store root** (`storeRoot`, app.go:1143-1151), not a link target. Install copies there and then links elsewhere; a symlink from the store into itself is invalid. The user settled the ambiguity: `universal` is renamed **`universal-only`** and means "store copy, no links". Recorded because the issue text's acceptance criterion ("universal mode creates a symlink under the universal folder") cannot be implemented literally.

### Decisions taken during synthesis

- **Generalization**: every command needs the same three inputs (mode, dir set, per-skill exclusions), so one `Plan` value carries mode, mode source, and dirs; callers never re-derive.
- **Build vs adopt**: no library; the rule is ~30 lines over an existing map.
- **Simplification**: no third `all` mode value. Absent key = `agent-specific`, preserving today's behaviour without new vocabulary.
- **Deferred**: per-skill `install_dir`. It changes store identity and uninstall-by-name resolution; it would need its own spec and migration story.

## Risks

- Silent behaviour change would be the worst failure mode; the default keeps the current dir set, and every mode/exclusion decision is printed under `--dry-run`.
- `--prune` deletes links. Mitigation: prune only touches symlinks resolving to the managed store path, and `--dry-run --prune` previews removals.
- Two resolution wrappers could drift again (the `skilldirs` mistake). Mitigation: delete the duplicate and test the live package.
