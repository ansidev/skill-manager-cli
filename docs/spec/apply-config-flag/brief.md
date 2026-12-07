# Brief: apply-config-flag

## Problem

`apply` can only read `config.yaml` from the process working directory, so a user who keeps per-project state, a shared dotfile config, or a CI fixture config must `cd` into that file's directory or copy it into the current directory before every run. Copying silently duplicates state that then drifts out of sync, and `cd`-ing changes the meaning of relative `dirs`/`repo` values the config may rely on.

## Current State

- `internal/app/app.go:23` declares `const defaultConfigPath = "config.yaml"`.
- `internal/app/app.go:181` calls `config.Load("config.yaml")` and wraps the failure as `load config.yaml: %w`, naming a hardcoded literal rather than the file actually read.
- `internal/app/app.go:1054-1061` has `loadOptionalConfig()`, which also hardcodes `defaultConfigPath` and is used by `install` (`app.go:785`), `uninstall` (`app.go:961`), and `removeSkill` (`app.go:1227`).
- `internal/config/config.go:96` `Load(path string)` already takes a path and names it in its parse error (`parsing %s: %w`); it does not expand `~` and its read error is the bare `os.ReadFile` error, so a missing file reports an `*os.PathError`, not a labelled message.
- `apply`'s flag set (`internal/app/app.go:163-176`) has no config-path flag; the only path-shaping flags are `--skill-dirs` and `--agents`.
- `internal/targetdirs/targetdirs.go:85-100` and the unused twin `internal/skilldirs/skilldirs.go:85-100` each contain an unexported `expandHome` that trims spaces and expands `~`/`~/`, swallowing a `os.UserHomeDir` failure by returning the input unchanged. Neither is exported, so `internal/app` cannot reuse them.
- `config.Load` is also called directly by tests (`internal/config/config_test.go`, `internal/app/app_test.go:847`), and in-process app tests write `config.yaml` into a temp working directory (`changeDirectory`).

## Desired Outcome

- `apply` accepts `--config <path>` with alias `-c`.
- With the flag, `apply` loads exactly that file and never falls back to `./config.yaml`.
- Without the flag, `apply` keeps reading `./config.yaml` — no behaviour or test change.
- Absolute paths, paths relative to the working directory, and `~/`-prefixed paths (and bare `~`) all resolve.
- Every error and diagnostic that mentions the config names the path actually used, e.g. `load config /abs/path/config.yaml: <cause>`, and a missing or unreadable file exits non-zero with a clear message.
- Nothing else about `apply` changes: fail-fast conflict detection, `printApplyPlan`, `--dry-run`, `--yes`/confirmation, `--overwrite`, `--skill-dirs`, and `--agents` behave identically regardless of config source.
- `apply` help text documents the flag.
- When a `~` path cannot be expanded because the home directory is unresolvable, `apply` fails with a clear error instead of silently reading a literal `~` path.

## Approach

Add one reusable resolver in `internal/config` — `ResolvePath(raw string) (string, error)` — that trims the input, expands a leading `~`/`~/` via `os.UserHomeDir` (erroring on failure rather than returning the input), and returns an absolute path via `filepath.Abs` so messages are unambiguous. `apply` resolves `c.String("config")` through it only when the flag was actually set (`c.IsSet`); when the flag is absent it uses the existing `defaultConfigPath` relative to the working directory, so the same file is read with the same plan, prompts, and exit status as today. A flag that is present but blank is rejected rather than treated as absent. `apply` then calls `config.Load(resolved)` and wraps failures with the path it used. Because `config.Load` already names its path in parse errors, the wrapper only needs to add the labelled read failure (`load config %s: %w`) once.

This is the smallest change that solves the issue and leaves exactly one seam: giving `install`/`uninstall` the same flag becomes a flag declaration plus a call to the same helper, with no duplicated path logic.

## Scope

- **In**: `--config`/`-c` on `apply`; `config.ResolvePath` (tilde expansion with honest errors, cwd-relative, absolute); path-labelled load errors from `apply`; help text; unit tests for the resolver; integration tests for custom path used, missing custom path, and the default path still working; a `.changes/unreleased/` fragment.
- **Out**: `--config` on `install`, `uninstall`, or `removeSkill` (`loadOptionalConfig()` keeps its hardcoded path; explicit follow-up); `init` writing anywhere but `./config.yaml`; a root-level persistent flag; config discovery/search paths (XDG, `.skill-manager/`, parent-directory walk); env-var configuration of the path; merging a custom config with the default one; changing `dirs`/`repo` relative-path semantics inside the config.

## Boundary Candidates

- Config path resolution and its error semantics (`internal/config`).
- `apply` flag declaration and the load call site, including which path each message names (`internal/app`).
- Test seams: `internal/config` unit tests for the resolver, `internal/app` integration tests for the three acceptance scenarios.

## Out of Boundary

- Renaming or unifying the duplicated `expandHome` in `internal/targetdirs` and `internal/skilldirs` — a separate refactor; this spec introduces its own honest-error variant and does not touch the existing swallow-the-error behaviour callers rely on.
- Making `defaultConfigPath` a shared exported constant or moving the `init` write path.
- Any change to how `config.Load` validates or normalizes content.

## Upstream / Downstream

- **Upstream**: `internal/config.Load` (path-taking, already labels parse errors), `internal/app.apply` flag set and error wrapping, `os.UserHomeDir`.
- **Downstream**: the follow-up that gives `install`/`uninstall` the same flag via the shared resolver; any future config-discovery feature.

## Existing Spec Touchpoints

- **Extends**: none.
- **Adjacent**: `docs/spec/apply-conflict-reporting` (fail-fast path must run after a successful custom-config load, and the plan heading's presence/absence is an existing test signal), `docs/spec/parallel-skill-operations` (resolve-before-act flow reads `cfg.Skills`, so the config must be loaded from the chosen source before any acquisition), `docs/spec/direct-skill-selection` (`--skill-dirs`/`--agents` behaviour must be unaffected).

## Constraints

- Backward compatible: with no flag, `apply` reads exactly `./config.yaml`; existing tests in `internal/app` must pass unchanged. Error wording for a bad config path is allowed to change to the uniform `load config <path>: <cause>` form.
- `--dry-run` stays non-mutating and must not require the custom file to be writable.
- Loading a custom config must happen before fail-fast conflict detection and before `printApplyPlan`, so plan output always reflects the selected file.
- Tests must not depend on a developer's real home directory or real `$HOME` contents.
- `go test ./...` and `golangci-lint run ./...` must pass; Conventional Commits and a `.changes/unreleased/` fragment are required.
