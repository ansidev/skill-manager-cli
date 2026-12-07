# Design: Install target mode

## Overview

Install target mode decides, per skill, whether a stored skill is linked into configured agent directories. Two modes exist: `universal-only` (store copy only, no links) and `agent-specific` (store copy plus a link in every resolved, non-excluded directory). The mode comes from `config.yaml` (`install_mode`), from `--install-mode` on `install`/`uninstall`/`apply`, or from the backward-compatible default `agent-specific`. Per-skill `excluded_dirs` removes individual `dirs` entries for that skill.

The change is an extension: the store layer, conflict detection, and reporting already exist and are reused unchanged.

## Goals and non-goals

**Goals**

- One resolver produces every command's target directory set, so install and uninstall cannot disagree.
- Default behaviour is byte-identical to today for a configuration without `install_mode`.
- Failures name the offending key, skill, or flag value.
- `--dry-run` states the effective mode, its source, and the exact paths a real run would touch.
- Symlinks stranded by a mode change are reported, and removed only with `--prune`.

**Non-goals**

- Relocating the store per skill (`install_dir`), changing the store default, or adding `update`/`status`/`list`.
- Predicting a third-party agent's own search order.
- Reworking overwrite/conflict policy (`--overwrite`, `ErrPathConflict`) — reused as-is.

## Boundary commitments

- **Owned**: mode vocabulary and its validation; the mapping from (mode, dirs, exclusions, explicit selection) to a per-skill target directory set; dry-run and summary reporting of that set; stale-link detection and the `--prune` opt-in; the `install_mode`/`excluded_dirs` config surface.
- **Not owned**: the store root and its copy semantics (`internal/store`); source fetching; selection of which skills to operate on (`resolveSelection`); user-owned path protection.
- **Allowed dependencies**: `internal/app` → `internal/targetdirs` → `internal/config`; `internal/app` → `internal/store`. No dependency may point from `config` or `store` back into `app` or `targetdirs`.
- **Revalidation trigger**: any change to store identity (a per-skill or configurable store root) invalidates the stale-link detection and the uninstall-by-name path in this design.

## Out of boundary

- Per-skill store relocation (`install_dir`), store root default changes, and any `update`/`status`/`list` command.
- Agent-side configuration: the CLI does not read or modify how a coding agent composes its skill search path.
- Source acquisition, repository selection, and overwrite/conflict policy.

## Architecture

Mode resolution is a pure function of (flag, config); directory resolution is a pure function of (selection flags, config, mode, per-skill exclusions). Commands consume a `Plan` and never inspect the mode again.

```mermaid
graph TB
    Config[config.yaml] --> Validate[config validation]
    Flag[--install-mode] --> ResolveMode[effective mode]
    Config --> ResolveMode
    ResolveMode --> Plan[target plan per skill]
    Selection[--skill-dirs and --agents] --> Plan
    Exclusions[excluded_dirs per skill] --> Plan
    Plan --> Install[install]
    Plan --> Uninstall[uninstall]
    Plan --> Apply[apply]
    Plan --> DryRun[dry-run report]
    Plan --> Prune[stale link detection]
    Store[internal store] --> Install
    Store --> Uninstall
    Store --> Prune
```

## Technology stack

Go 1.27.3, stdlib plus the already-vendored `urfave/cli/v2`, `yaml.v3`, `mpb`, `slog`. No new dependency.

## File structure plan

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/config/config.go` | modify | `InstallMode` top-level key, `ExcludedDirs` on `SkillEntry`, mode-shape validation, target-graph validation entry point. |
| `internal/config/config_test.go` | modify | Mode value, unknown exclusion, and example-config coverage. |
| `internal/targetdirs/targetdirs.go` | modify | `Mode` type and constants, `ResolveMode`, `Plan`, `ResolveFor`; legacy `Resolve` retained as the unexcluded agent-specific wrapper. |
| `internal/targetdirs/targetdirs_test.go` | create | Moved `skilldirs` tests plus mode/exclusion/default cases. |
| `internal/skilldirs/skilldirs.go`, `internal/skilldirs/skilldirs_test.go` | delete | Unused byte-identical duplicate; leaving it would duplicate mode logic. |
| `internal/app/app.go` | modify | `--install-mode` and `--prune` flags, plan construction for `install`/`uninstall`/`apply`, universal-only short-circuit, dry-run plan rendering, stale-link reporting/pruning, empty-target guard on `apply`. |
| `internal/app/app_test.go` | modify | Both modes across install/uninstall/dry-run, exclusion behavior, default compatibility, prune safety. |
| `internal/app/cli_integration_test.go` | modify | End-to-end: symlink placement per mode, dry-run text, prune removal, user-owned path preservation. |
| `docs/install-target-mode.md` | create | Dual-discovery explanation, mode semantics, `--prune` workflow. |
| `.changes/unreleased/<timestamp>.yaml` | create | Changie fragment for the feature. |
| `internal/store/store.go` | none | Reused unchanged: `StoreSkill`, `LinkSkill`, `UnlinkManagedSkill`, `ErrPathConflict`. |

## Data models

Configuration surface (YAML):

| Key | Type | Default | Rule |
| --- | --- | --- | --- |
| `install_mode` | string | absent | `universal-only` or `agent-specific`; any other value rejected at load. |
| `skills[].skills[].excluded_dirs` | []string | empty | Each entry must name a key of `dirs`; empty or whitespace entries rejected. |

Issues (internal):

| Type | Fields | Invariant |
| --- | --- | --- |
| `targetdirs.Mode` | string constant | One of the two declared constants. |
| `targetdirs.Plan` | `Mode`, `ModeSource` (`flag`/`config`/`default`), `Dirs`, `Excluded` | `Dirs` and `Excluded` are disjoint, absolute, deduplicated. `Dirs` empty if and only if `Mode` is `universal-only`. |

## Components and interfaces

| Component | Intent | Requirements |
| --- | --- | --- |
| `config` | Parse and shape-validate the new keys; expose a target-graph validator | 1.4, 3.2, 7.1-7.4 |
| `targetdirs.ResolveMode` | Decide the effective mode and record where it came from | 1.4, 2.1-2.2, 7.3 |
| `targetdirs.ResolveFor` | Produce one skill's directory plan | 1.1-1.3, 2.3, 3.1-3.5, 4.1 |
| `app` (command wiring) | Build the plan per skill, honor universal-only, add the `apply` empty guard | 1.1-1.5, 2.3, 4.1, 7.1 |
| `app` dry-run reporter | Print mode, source, and per-skill paths to the command writer | 6.1-6.3 |
| `app` stale-link reconciler | Detect managed links in excluded dirs; report, or remove under `--prune` | 4.2, 5.1-5.4 |
| `app` summary | Surface stale links and pruned removals with paths | 5.1-5.2, 7.4 |

### `internal/config`

```go
type Config struct {
    InstallMode string            `yaml:"install_mode"`
    Dirs        map[string]string `yaml:"dirs"`
    Skills      []Repository      `yaml:"skills"`
}

type SkillEntry struct {
    Name         string   `yaml:"name"`
    BasePath     string   `yaml:"base_path"`
    State        string   `yaml:"state"`
    ExcludedDirs []string `yaml:"excluded_dirs"`
}

// ValidateTargetGraph checks rules that need both `dirs` and skill entries.
// Callers that build a synthetic config without `dirs` (direct selection
// validation) must not call it.
func ValidateTargetGraph(c *Config) error
```

Rules: `Validate` rejects an `install_mode` outside the two constants (empty means default). `ValidateTargetGraph` rejects an `excluded_dirs` entry that is not a key of `Dirs`. The empty-target rule lives in `targetdirs.ResolveFor` instead of `ValidateTargetGraph`: the same config can be agent-specific for one invocation and overridden to `universal-only` by `--install-mode`, so the check belongs to resolution, not to loading.

### `internal/targetdirs`

```go
type Mode string

const (
    ModeUniversalOnly Mode = "universal-only"
    ModeAgentSpecific Mode = "agent-specific"
)

type Plan struct {
    Mode       Mode
    ModeSource string   // "flag", "config", or "default"
    Dirs       []string // absolute, deduplicated, exclusion-free
    Excluded   []string // configured dirs removed for this skill
}

// ResolveMode validates the flag, falling back to config, then to the default.
func ResolveMode(flagValue string, cfg *config.Config) (Mode, string, error)

// ResolveFor returns the plan for one skill. Explicit --skill-dirs still wins
// over dirs lookup, but exclusions are applied afterwards and never re-added.
func ResolveFor(skillDirsFlag, agentsFlag string, exclusions []string, cfg *config.Config, flagMode string) (Plan, error)
```

Postconditions: for `universal-only`, `Dirs` is empty and `Excluded` is empty — `excluded_dirs` is still validated for unknown identifiers at config load (a typo is a typo in any mode) but has no effect, because no link is ever created (requirement 3.4). For `agent-specific`, `Dirs` is every selected configured directory minus `Excluded`; an empty `Dirs` is an error unless the caller is the `removeSkill` sweep, which uses the legacy `Resolve` and therefore never sees exclusions.

Stale-link semantics for an exclusion: switching `agent-specific` plus `excluded_dirs: [pi]` does **not** delete the existing `pi` link as part of that install. The install simply stops creating or updating it; if a managed link already sits in the `pi` directory it is reported as stale (4.2, 5.1) and removed only when `--prune` is supplied (5.2).

### `internal/app`

- `commandOptions` gains `installMode string` and `prune bool`; `directCommandFlags` adds `--install-mode` and `--prune`; `applyCommand` flags do the same.
- `install`/`uninstall` build one `Plan` per entry via `ResolveFor(..., entry.ExcludedDirs, cfg, opts.installMode)` and return the plan's error unchanged so the message reaches the user.
- `installSkill` in `universal-only` mode stores the skill and returns `actionInstalled`/`actionSkipped` without calling `linkTargets`.
- `apply` replaces its single `targetdirs.Resolve` call with a per-entry `ResolveFor`; the run-level mode is resolved once and reused for every repository (requirement 2.3). `apply` gains the empty-target guard that `install`/`uninstall` already have.
- New `printTargetPlan(w io.Writer, plan Plan, skills []string)`: writes `Target mode: <mode> (from <source>)` and, per skill, the exact link paths; writes `no target directories (store copy only)` for `universal-only`.
- New `reconcileExcludedLinks(storeRoot, skillName string, cfg *config.Config, plan Plan, prune bool) (stale []staleLink, deleted []string, err error)`: for each configured directory outside `plan.Dirs`, `Lstat` `<dir>/<skill>`; keep it when it is a symlink resolving to the store path. With `--prune`, `store.UnlinkManagedSkill` removes it and the path is appended to `outcome.DeletedLinks`; without `--prune` it is appended to `outcome.StaleLinks` and rendered by `logSummary` as `stale symlink (excluded by mode): <link> -> <store>`.
- `removeSkill` reuses that reconciler with the configuration the invocation loaded, so `apply --config <path>` reports and prunes the same links the install created.
- `--prune` with `--dry-run` reports the paths without invoking the store mutation.

## Requirements traceability

| Requirement | Component | Interfaces |
| --- | --- | --- |
| 1.1, 1.5 | `app`, `targetdirs` | `Plan.Mode`, `installSkill`, `uninstall` |
| 1.2, 1.3 | `targetdirs`, `app` | `ResolveFor`, `linkTargets` |
| 1.4, 7.3 | `config`, `targetdirs` | `Validate`, `ResolveMode` |
| 2.1-2.3 | `app` | `directCommandFlags`, `applyCommand`, `optionsFromContext` |
| 3.1-3.5 | `targetdirs`, `config` | `ResolveFor`, `Plan.Excluded`, `ValidateTargetGraph` |
| 4.1-4.3 | `targetdirs`, `app` | single `ResolveFor` path, `printTargetPlan` |
| 5.1-5.4 | `app`, `store` | `staleLinks`, `UnlinkManagedSkill`, `outcome.StaleLinks` |
| 6.1-6.3 | `app` | `printTargetPlan`, dry-run short-circuits |
| 7.1, 7.2, 7.4 | `config`, `targetdirs`, `app` | `ValidateTargetGraph`, `ResolveFor` errors |
| 8.1, 8.2 | `config.ExampleConfig`, docs | example text, `docs/install-target-mode.md` |

## Testing strategy

- `internal/targetdirs/targetdirs_test.go`: default mode is `agent-specific`; `universal-only` yields an empty dir set regardless of `dirs`; exclusions subtract from the selected set; explicit `--skill-dirs` still honors exclusions; unknown mode and empty-result errors name the cause; the moved legacy cases keep passing.
- `internal/config/config_test.go`: `install_mode` accepts both constants and rejects others; `excluded_dirs` naming an unknown `dirs` key is rejected; the example config parses and documents both keys.
- `internal/app/app_test.go`: install under each mode writes the expected symlinks (none vs. all configured); exclusion skips exactly one dir; absent `install_mode` reproduces today's link set; uninstall under `universal-only` removes the store copy and leaves no link; `--dry-run` mutates nothing in either mode; `--prune` removes only managed links and leaves a user-owned file in place.
- `internal/app/cli_integration_test.go`: end-to-end both modes across install/uninstall, dry-run output contains the mode, its source, and the exact paths; stale link is reported without `--prune` and removed with it.
- Full suite and lint: `go test ./...`, `golangci-lint run ./...`.

## Migration and integration notes

- Existing configurations need no change; absent `install_mode` behaves as `agent-specific`.
- Switching to `universal-only` leaves links created earlier. The next `install`/`uninstall` for that skill reports each one; `--prune` removes them. No command removes links silently.
- `internal/skilldirs` is deleted; its tests move to `internal/targetdirs`. No other package imports it.
- Changes ship with a `.changes/unreleased/` fragment under the `feat` type.

## Open questions and risks

- Should `--install-mode` also accept `universal-only` as an alias for the store copy when the store root is overridden by `SKILL_MANAGER_STORE_DIR`? Current decision: yes, by definition — the mode never names a directory.
- A skill excluded from every directory while `--skill-dirs` is explicit errors rather than silently installing nothing; this is deliberate (3.3) but may surprise users who expect a no-op.
