# Design: Apply config flag

## Overview

`apply` gains a `--config`/`-c` flag. A small resolver in `internal/config` turns the supplied value into an absolute path (trimming whitespace, expanding `~`, resolving against the working directory), and `apply` loads exactly that file, naming it in every failure. With no flag, `apply` reads `./config.yaml` exactly as today. See [requirements.md](requirements.md) and [research.md](research.md).

## Architecture

### Components

**`internal/config.ResolvePath(raw string) (string, error)`** — new, in `internal/config/path.go`, the only new seam.

Contract:

- Trim surrounding whitespace first (`strings.TrimSpace`).
- Result of trimming is empty → `error`: `config path is empty`.
- Exactly `~` → the user's home directory. Prefix `~/` → `filepath.Join(home, raw[2:])`.
- Any other `~`-prefixed value (e.g. `~root/x`) is **not** expanded; it is returned literally after the remaining steps. No `os/user` lookup, no environment-variable expansion.
- `os.UserHomeDir()` failure while expanding `~`/`~/` → `error`: `resolve home directory for %q: %w`.
- Final step: `filepath.Abs`, wrapping failure as `resolve %q: %w`. Errors from `filepath.Abs` are practically unreachable after trimming and expansion, but wrapping keeps the function total.
- The function performs no I/O: it does not stat, read, or create anything. Existence, readability, and validity stay `config.Load`'s job, so a `--dry-run` never requires the file to be writable and no new error class appears.

**`internal/app.applyConfigPath(c *cli.Context) (string, error)`** — new helper in `internal/app/app.go`, the only new command logic.

Contract:

- `c.IsSet("config")` false → return `defaultConfigPath` unchanged (`"config.yaml"`, relative). This keeps today's file and I/O identical for the no-flag case (Requirement 1.3); only the error prefix differs.
- `c.IsSet("config")` true → return `config.ResolvePath(c.String("config"))`, wrapped as `--config: %w` so a blank value or an unresolvable `~` names the flag (Requirements 1.4, 2.5).

**`internal/app.apply`** — modified load section only:

```go
configPath, err := applyConfigPath(c)
if err != nil {
    return err
}
cfg, err := config.Load(configPath)
if err != nil {
    return fmt.Errorf("load config %s: %w", configPath, err)
}
```

The load stays first in `apply`, before configuration-level conflict detection, `targetdirs.Resolve`, `printApplyPlan`, and confirmation, so a bad config path is reported before anything else happens (Requirement 3.5) and a good one is in effect for conflict fail-fast (Requirement 4.1). Everything after the load is untouched.

**Flag declaration** — appended to `applyCommand().Flags`:

```go
&cli.StringFlag{
    Name:    "config",
    Aliases: []string{"c"},
    Usage:   "Path to the config file (default: config.yaml in the current directory)",
},
```

`urfave/cli` renders this in `apply --help` as `--config value, -c value` with the usage string, satisfying Requirement 1.5. `install`/`uninstall` keep `directCommandFlags` untouched, so the flag stays unknown to them (Requirement 5.3).

### Data flow

```
cli flag --config/-c
  → c.IsSet("config")?  no → "config.yaml" (relative, unchanged)
                        yes → config.ResolvePath(raw)
                                 → trim → expand ~ → filepath.Abs → absolute path
  → config.Load(path)  → os.ReadFile(path) → yaml.Unmarshal → Validate → defaults
  → on error: fmt.Errorf("load config %s: %w", path, err) → non-zero exit, no plan
  → on success: existing apply flow (conflict fail-fast, plan, confirm, act)
```

## Boundary Commitments

- **This spec owns**: the `apply` config flag and alias, trimming/`~`/relative/absolute resolution, and the path-named load error for `apply`.
- It does **not** change how any configuration is interpreted, validated, or normalized; `config.Load`'s content behavior is untouched.
- It resolves the path but performs no existence check of its own — the only "does it exist/read/parse" authority remains `config.Load`.
- It reads at most one file per `apply` invocation; there is no fallback, merge, or search.

## Out of Boundary

- `--config` on `install`, `uninstall`, or the remove-skill path; `loadOptionalConfig()` keeps its hardcoded default (Requirement 5.1).
- `init`'s write location and the `created config.yaml` message.
- A root-level/persistent flag, environment-variable selection (e.g. `SKILL_MANAGER_CONFIG`), XDG or parent-directory discovery, `.skill-manager/` lookups, and merging a custom file with the default.
- `~user` expansion, `$VAR` expansion, and shell-style globbing.
- Exporting or unifying the duplicated `expandHome` in `internal/targetdirs` and `internal/skilldirs`.

## Allowed Dependencies

- Go standard library: `os` (home directory only), `path/filepath`, `strings`, `errors`/`fmt`.
- `github.com/urfave/cli/v2`: `StringFlag`, `Context.IsSet`, `Context.String` — already used throughout `internal/app`.
- `internal/config.Load` — existing, unchanged signature.
- No new third-party module; `go.mod` is not modified.

## Revalidation Triggers

- Adding `--config` to `install`/`uninstall` (follow-up) must reuse `config.ResolvePath` and must decide whether `loadOptionalConfig`'s "missing file means empty config" rule survives a custom path.
- Any change to `internal/config.Load`'s signature or its error wording invalidates Requirement 3.3/3.4 and the wrapper.
- Any change that moves the config load later in `apply` (e.g. after plan printing) invalidates Requirements 3.5 and 4.1.
- Any change to `expandHome` semantics in `internal/targetdirs` must not be assumed to apply to `config.ResolvePath`.

## Requirement Traceability

| Requirement | Backed by |
| --- | --- |
| 1.1, 1.2 | `applyCommand` flag (`config` + alias `c`); `applyConfigPath` passes the resolved value to `config.Load` and never consults `defaultConfigPath` when the flag is set |
| 1.3 | `applyConfigPath` returns `defaultConfigPath` when `c.IsSet("config")` is false |
| 1.4 | `applyConfigPath` uses `c.IsSet` and wraps `config.ResolvePath`'s empty error as `--config: config path is empty` |
| 1.5 | `StringFlag.Usage` text; `urfave/cli` generated help |
| 2.1, 2.2 | `filepath.Abs` in `config.ResolvePath` (absolute passthrough after `Clean`) |
| 2.3, 2.4 | `~` / `~/` branches using `os.UserHomeDir` |
| 2.5 | `resolve home directory for %q: %w` error, surfaced by `applyConfigPath` |
| 2.6 | No `os.ExpandEnv`, no `os/user` lookup, no search loop |
| 2.7 | `strings.TrimSpace` at entry |
| 3.1, 3.2, 3.3 | `fmt.Errorf("load config %s: %w", configPath, err)` around `config.Load` |
| 3.4 | Single `configPath` value used for both read and message; no literal `"config.yaml"` left in the custom-path branch |
| 3.5 | Load remains the first step of `apply`, before conflict detection, plan, confirmation, and acquisition |
| 4.1 | Load precedes `configStateConflicts`; conflict logic unchanged |
| 4.2 | `printApplyPlan(c.App.Writer, cfg)` receives the loaded `cfg` unchanged |
| 4.3, 4.4, 4.5 | No change to dry-run, confirmation, `--overwrite`, `--skill-dirs`, or `--agents` paths |
| 4.6 | `applyConfigPath`/`ResolvePath` perform reads only; no write API is introduced |
| 5.1 | `loadOptionalConfig` and its three call sites untouched |
| 5.2 | `init` action untouched |
| 5.3 | `directCommandFlags` untouched; `urfave/cli` rejects unknown flags |

## File Structure Plan

| File | Status | Responsibility |
| --- | --- | --- |
| `internal/config/path.go` | new | `ResolvePath`: trim, `~` expansion with honest errors, `filepath.Abs`. No I/O. |
| `internal/config/path_test.go` | new | Table tests for every path form and both error cases; `t.Setenv("HOME", ...)` to avoid depending on the real home directory. |
| `internal/app/app.go` | modified | `--config`/`-c` flag on `apply`; new `applyConfigPath`; `config.Load` call and error wrapper. No other function changes. |
| `internal/app/apply_config_test.go` | new | In-process integration tests: custom config used (plan reflects its contents, no `./config.yaml` needed), missing custom path fails with the path in the message, default path still works, custom config still fails fast on conflicts, blank `--config` rejected, `~` path resolves. |
| `.changes/unreleased/apply-config-flag.yaml` | new | Changie `feat` fragment for the release notes. |

## Error handling

- Blank explicit value: `--config: config path is empty` (non-zero, no plan).
- Unresolvable home for `~`: `--config: resolve home directory for "~/x.yaml": <cause>`.
- Missing file: `load config /abs/x.yaml: open /abs/x.yaml: no such file or directory`.
- Unreadable file: `load config /abs/x.yaml: open /abs/x.yaml: permission denied`.
- Parse/validate failure: `load config /abs/x.yaml: parsing /abs/x.yaml: <cause>` (the inner path comes from `config.Load`; the duplicate is deliberate — see research risks).
- No-flag default: `load config config.yaml: ...`, the same file and the same flow as today with a uniform prefix.
- No new error types are introduced; all failures continue to return an `error` from `apply`, so `cli` exit status stays non-zero.

## Testing strategy

Derived from the acceptance criteria, not generic patterns:

- `internal/config/path_test.go`
  - Absolute path returned cleaned and absolute (2.1).
  - Relative path joined to the working directory (2.2).
  - `~/x` and bare `~` map under the test `HOME` (2.3, 2.4).
  - `HOME` unset/empty → error mentioning the home directory and the raw path (2.5).
  - `$HOME/x` stays literal, no expansion (2.6).
  - `"  ./x.yaml  "` yields the path for `./x.yaml` (2.7).
  - Empty and whitespace-only input → `config path is empty` (1.4 support).
- `internal/app/apply_config_test.go` (in-process, `changeDirectory` + `t.Setenv("HOME", root)`)
  - Custom config outside the working directory with `--config` and with `-c`: the plan lists the custom file's skill and the default `./config.yaml` is absent from the tree, proving it was never read (1.1, 1.2, 4.2).
  - Missing custom path: `app.Run` returns an error containing the resolved path; no "Skills to install" heading appears (3.1, 3.5).
  - Default path: no flag, `./config.yaml` present → plan from it; existing `TestApplyInstallsConfiguredLocalSkill` continues to cover the install end-to-end (1.3).
  - Custom config carrying a configuration-detectable state conflict → non-zero error naming conflicting skills, and no plan heading, proving fail-fast ran on the custom file (4.1).
  - `--config ""` → error naming the flag (1.4).
  - `~`-prefixed path with `HOME` pointed at the temp root → loads successfully (2.3).
  - `install` with `--config` → error (unknown flag), proving 5.3.
- Verification: `go test ./...` and `golangci-lint run ./...` pass; existing suites are unmodified except where a fixture must additionally assert the default path.

## Verification notes

- Seq: 5.1/5.2/5.3 are proven by *not* touching those code paths plus the unknown-flag test, not by new behavior.
- 4.6 is proven by the absence of any write call on the loaded path plus the custom-path test running without a writable config.
