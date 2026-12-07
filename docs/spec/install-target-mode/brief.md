# Brief: install-target-mode

## Problem

Skills are copied into the canonical store `~/.agents/skills` and then symlinked into every configured `dirs` entry. When the store (the "universal" folder that many agents read directly) and an agent-specific folder such as `~/.pi/agent/skills` are both on an agent's search path, that agent discovers the same skill twice and reports skill conflicts or duplicate discovery.

There is no way to express "this skill belongs in the universal folder only" or "this skill must not be linked into agent X". The only targeting controls are `--skill-dirs`, `-a/--agents`, which replace the whole dir set for one invocation and require repeating the choice every run.

## Current State

- `internal/targetdirs.Resolve` (and its byte-identical, unused twin `internal/skilldirs`) returns every non-empty `dirs` value when no agent is selected (`targetdirs.go:44-52`).
- `install` copies to the store (`store.StoreSkill`, app.go:918-950) and then links the store path into each resolved dir (`linkTargets`). `apply` does the same per configured repository.
- `uninstall` removes links from resolved dirs only; `removeSkill` (app.go:1231) resolves `("", "", cfg)` to sweep leftover links in unconfigured-but-configured dirs.
- There is no global target setting and no per-skill exclusion. `config.Validate` (config.go:61-92) validates providers and states but nothing about `dirs`.
- `--dry-run` suppresses mutation but prints no target dirs: `operationOutcome.Targets` is populated and never rendered.
- No `update`, `status`, or `list` command exists. `apply` is the batch equivalent.

## Desired Outcome

- `config.yaml` gains `install_mode: universal-only | agent-specific`. Absent means today's behaviour (agent-specific, every configured dir), so existing configs keep working.
- `universal-only` copies into the store and creates **no** symlinks: agents reading `~/.agents/skills` already see the skill.
- `agent-specific` copies into the store and symlinks into every configured dir except those excluded for that skill.
- A skill entry may set `excluded_dirs: [pi, claude]` naming agent identifiers from `dirs`; those dirs receive no link for that skill.
- `--install-mode` overrides the configured mode for one invocation on `install`, `uninstall`, and `apply`.
- Every target-resolving path (`install`, `uninstall`, `apply`, `--dry-run`) uses one resolver, so a skill cannot be installed by one rule and removed by another.
- Validation is actionable: unknown mode value, `universal-only` mode still expecting a symlink target, `agent-specific` with no usable dirs, `excluded_dirs` naming an unknown agent id, and a skill that excludes every dir.
- Switching modes reports symlinks left in now-excluded dirs and removes them only with an explicit opt-in.
- `--dry-run` states the effective mode and the exact directories that would be touched.
- Docs and the `init` example config explain the dual-load conflict and both modes.

## Approach

Extend the single `targetdirs.Resolve` chokepoint instead of adding a parallel resolver: mode and per-skill exclusions become inputs, and every caller already funnels through it. `install_mode` is validated in `config.Validate`; the per-command flag is resolved once into a small `targetplan` value that carries the effective mode and the resulting dir list for a skill, which is what dry-run renders and what stale-link pruning consults.

## Scope

- **In**: `install_mode` config key; `--install-mode` flag on `install`, `uninstall`, `apply`; per-skill `excluded_dirs`; validation for mode, exclusions, and empty target sets; dry-run output of mode plus target dirs; stale-link detection with an explicit prune opt-in; tests for both modes across install/uninstall/dry-run; doc + example config updates.
- **Out**: Relocating the store per skill (`install_dir`), changing the store root default, new `update`/`status`/`list` commands, per-skill overrides beyond `excluded_dirs`.

## Boundary Candidates

- Config schema and validation (`internal/config`).
- Directory resolution and mode semantics (`internal/targetdirs`; decide the fate of the unused `internal/skilldirs` twin).
- Command wiring and reporting (`internal/app`: flags, `--prune`, dry-run rendering).
- Stale-link reconciliation (store removal path plus reporting).

## Out of Boundary

- Making the store root configurable per skill (`install_dir`): deferred, it changes store identity, uninstall-by-name resolution, and conflict validation.
- Deduplicating what an agent's own search path already covers: the CLI cannot know a third-party agent's read order.
- Unifying `internal/skilldirs` with `internal/targetdirs` as a refactor, unless the mode work would otherwise be implemented twice.

## Upstream / Downstream

- **Upstream**: `config.Load`/`Validate`, `store.StoreSkill`/`LinkSkill`/`UnlinkManagedSkill`, existing conflict and overwrite machinery.
- **Downstream**: a future `install_dir` spec; any future `status`/`list` command that must report effective targets.

## Existing Spec Touchpoints

- **Extends**: none formally; behaviour is currently described in `docs/spec/direct-skill-selection` and `docs/spec/apply-conflict-reporting`.
- **Adjacent**: `docs/spec/parallel-skill-operations` (per-target failure reporting), `docs/spec/apply-conflict-reporting` (all-repositories-preflight before mutation).

## Constraints

- Backward compatible default: no config change may alter where existing installs put links.
- Dry runs stay non-mutating.
- User-owned non-symlink paths stay protected (`store.ErrPathConflict`).
- `go test ./...` and `golangci-lint run ./...` must pass; Conventional Commits and a `.changes/unreleased/` fragment are required.
