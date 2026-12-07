# Research: Apply config flag

## Summary

Light discovery for an extension to an existing CLI. The repository has no `docs/steering/` documents and no `docs/settings/templates/specs/`, so this log and the design follow the document conventions already used by `docs/spec/apply-conflict-reporting` and `docs/spec/install-target-mode`. No external libraries, APIs, or version changes are involved: the work is confined to Go standard library path handling plus one `urfave/cli` flag.

## Research Log

### Config loading call sites

- `internal/app/app.go:181-183` — `apply` calls `config.Load("config.yaml")` and wraps failures with the literal `load config.yaml: %w`.
- `internal/app/app.go:23` — `const defaultConfigPath = "config.yaml"`, used by `init` (`app.go:33`), `loadOptionalConfig` (`app.go:1055-1060`), and the `created config.yaml` message.
- `internal/app/app.go:1054` `loadOptionalConfig()` is called by `install` (`app.go:785`), `uninstall` (`app.go:961`), and `removeSkill` (`app.go:1227`). It stats `defaultConfigPath` and treats a missing file as an empty config.
- `internal/config/config.go:96` `Load(path string)` already takes a path; its parse error is `parsing %s: %w` and it does no path normalization.
- Implication: `apply` alone needs new plumbing. `loadOptionalConfig`'s default-path behaviour is a boundary commitment, not a call site to change (Requirement 5.1).

### Tilde handling precedents

- `internal/targetdirs/targetdirs.go:85-100` and `internal/skilldirs/skilldirs.go:85-100` each hold an identical unexported `expandHome` that trims spaces, expands `~` and `~/`, and silently returns the input unchanged when `os.UserHomeDir` fails.
- Both are unexported and neither package may be imported by `internal/config` without an ownership smell (they are target-directory resolvers).
- Requirement 2.5 demands an honest failure, which the existing `expandHome` cannot provide; reusing it would either violate 2.5 or force a behavior change on the target-directory callers.
- Implication: introduce a resolver with honest errors in `internal/config`; leave the duplicated `expandHome` alone (explicitly out of boundary).

### Test seams

- `internal/app/app_test.go:341` `changeDirectory(t, path)` and `:357` `writeFile(t, path, contents)`; in-process tests run `New("dev","test").Run([]string{...})` with `t.Setenv("HOME", root)`.
- `internal/app/cli_integration_test.go` builds the binary and runs it as a subprocess when real process behaviour (exit status, streaming) matters.
- No test asserts the text `load config.yaml`, so the wrapper's wording can change without breaking fixtures.
- `internal/config/config_test.go` writes real files in `t.TempDir()` and calls `config.Load` directly — the natural home for resolver unit tests is a sibling `path_test.go`.

### Changelog convention

- `.changie.yaml` with `changesDir: .changes`, `unreleasedDir: unreleased`; no fragment currently exists in `.changes/unreleased/`, so a new fragment is expected for a `feat` change.

## Decisions

- **Build vs adopt**: build a ~20-line resolver; no existing export, no new dependency.
- **Where the seam lives**: `internal/config` (config path knowledge), not `internal/app`. `apply` keeps only flag wiring, so the `install`/`uninstall` follow-up needs no duplicated logic.
- **Uniform message shape**: `load config <path>: <cause>` for every load failure, with the default case naming `config.yaml`. This satisfies Requirement 3.4 at the cost of a prefix change in the default case, which Requirement 1.3 was tightened to allow.
- **Resolution only for supplied paths**: `ResolvePath` is applied only when the flag is set, so the no-flag path performs exactly today's I/O (`os.ReadFile("config.yaml")`) and only the message prefix differs.
- **Empty explicit value rejected**: distinguish "flag absent" (`c.IsSet` false → default) from "flag present but blank" (error), so no silent fallback contradicts Requirement 1.1.

## Risks

- **`~user` forms**: POSIX shell expands `~other`, but implementing passwd lookups is out of scope. The resolver leaves any `~`-prefixed-but-not-`~`/`~/` value literal; a user typing `~root/x` gets an obvious "no such file" error naming that literal path.
- **`HOME` unset**: `os.UserHomeDir` fails, so a `~` path errors (Requirement 2.5) while an absolute or relative path still works. Tests must set `HOME` explicitly to avoid depending on the developer machine.
- **Error wrapping depth**: `config.Load` already names the path in parse errors, so the wrapper produces `load config /abs/x.yaml: parsing /abs/x.yaml: ...`. The duplication is accepted: it keeps the read-failure message labelled while leaving `config.Load` self-describing for its other callers.
