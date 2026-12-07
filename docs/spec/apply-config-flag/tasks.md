# Tasks: Apply config flag

Requirements are numbered in [requirements.md](requirements.md); the implementation is described in [design.md](design.md).

- [x] 1. Add a config-path resolver to `internal/config`.
  - Components: `internal/config/path.go` (new).
  - Implement `ResolvePath(raw string) (string, error)`: trim surrounding whitespace, empty → `config path is empty` error, `~` → home directory, `~/` prefix → `filepath.Join(home, rest)`, any other `~`-prefixed value left literal, no `$VAR` expansion, final `filepath.Abs` with a wrapped error. No file I/O.
  - _Boundary:_ `internal/config` path normalization only; no command wiring, no stat/read/create.
  - Done: absolute, relative, `~`, and `~/` inputs all return absolute paths; `""` and whitespace-only inputs return the empty-path error; with `HOME` empty, `~/a.yaml` returns an error naming the home directory and the raw path; `~root/a.yaml` and `$HOME/a.yaml` come back literal.
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 2.5, 2.6, 2.7_

- [x] 2. Unit-test the resolver.
  - Components: `internal/config/path_test.go` (new).
  - Table-driven coverage of absolute, relative, `~/`, `~`, whitespace, empty, `~user`, `$HOME`-prefixed, and unresolvable-home inputs. Use `t.Setenv("HOME", …)`; do not use `t.Parallel`.
  - _Depends:_ 1.
  - _Boundary:_ tests only; no production change.
  - Done: `go test ./internal/config/` passes and no case reads the developer's real home directory.
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 2.5, 2.6, 2.7_

- [x] 3. **Integration task** — connect `internal/config.ResolvePath` to the `apply` command.
  - Components: `internal/app/app.go` (modified).
  - Add `&cli.StringFlag{Name: "config", Aliases: []string{"c"}, Usage: "Path to the config file (default: config.yaml in the current directory)"}` to `applyCommand().Flags`. Add `applyConfigPath(c *cli.Context) (string, error)`: when `c.IsSet("config")` is false return `defaultConfigPath` unchanged; otherwise return `config.ResolvePath(c.String("config"))` wrapped as `--config: %w`. Replace the load section of `apply` with `configPath, err := applyConfigPath(c)` then `config.Load(configPath)` wrapped as `load config %s: %w`, keeping the load as the first step of `apply`.
  - _Depends:_ 1.
  - _Boundary:_ deliberate `internal/config` → `internal/app` integration; `loadOptionalConfig`, `init`, `install`, and `uninstall` are untouched.
  - Done: `apply --help` lists `--config value, -c value` with the default note; `--config ""` returns an error naming the flag; with no flag `apply` still resolves `defaultConfigPath`; the config load is textually the first step of `apply`, before conflict detection, plan, confirmation, and acquisition; every load failure is wrapped as `load config <path>: <cause>`.
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5, 3.1, 3.2, 3.3, 3.4, 3.5_

- [x] 4. Integration-test the three config-source scenarios.
  - Components: `internal/app/apply_config_test.go` (new).
  - In-process `app.Run` tests using `changeDirectory` and `t.Setenv("HOME", root)`; no `t.Parallel`. Place a config outside the working directory and do not create `./config.yaml`.
  - _Depends:_ 3.
  - _Boundary:_ tests only, this file.
  - Done: `apply --config <outside>/alt.yaml` and `apply -c <same>` both list the custom file's skill in the plan, proving `./config.yaml` was never read; `apply` with no flag lists the skill from `./config.yaml`.
  - _Requirements: 1.1, 1.2, 1.3, 4.2_

- [x] 5. Integration-test load-failure diagnostics.
  - Components: `internal/app/apply_config_test.go`.
  - Cover missing file, unreadable file (`chmod 000`, skipped when running as root), and unparsable/invalid content via a custom `--config`.
  - _Depends:_ 4.
  - _Boundary:_ tests only, this file.
  - Done: each case returns a non-zero error whose message contains `load config <resolved path>:` and no `Skills to install` heading is printed.
  - _Requirements: 3.1, 3.2, 3.3, 3.4, 3.5_

- [x] 6. Integration-test conflict fail-fast and dry-run under a custom config.
  - Components: `internal/app/apply_config_test.go`.
  - Custom config with a configuration-detectable state conflict, and a `--dry-run --config` run against a valid custom config.
  - _Depends:_ 5.
  - _Boundary:_ tests only, this file.
  - Done: the conflicting custom config returns non-zero with the conflict report and no plan heading; the dry run creates and removes no files.
  - _Requirements: 4.1, 4.3_

- [x] 7. Integration-test flag equivalence and config immutability.
  - Components: `internal/app/apply_config_test.go`.
  - Exercise `--yes`, `--overwrite`, `--skill-dirs`, and `--agents` with a custom `--config`, mirroring the existing no-flag tests.
  - _Depends:_ 6.
  - _Boundary:_ tests only, this file.
  - Done: each flag produces the same observable result as its no-flag counterpart, and the custom config file's bytes are unchanged after a real (non-dry) run.
  - _Requirements: 4.4, 4.5, 4.6_

- [x] 8. Integration-test the remaining path forms.
  - Components: `internal/app/apply_config_test.go`.
  - Run `apply --config ""` and `apply --config "~/alt.yaml"` with `HOME` pointed at the temp root.
  - _Depends:_ 7.
  - _Boundary:_ tests only, this file.
  - Done: the blank value fails with a message naming the flag and reads no file; the `~/` value loads and applies from the temp-root config.
  - _Requirements: 1.4, 2.3_

- [x] 9. Integration-test the other-command invariants.
  - Components: `internal/app/apply_config_test.go`.
  - Run `install --config x`, and confirm `install`/`uninstall` still resolve their optional config from `./config.yaml` and `init` still writes it.
  - _Depends:_ 8.
  - _Boundary:_ tests only, this file.
  - Done: `install --config x` returns an error; install/uninstall succeed using only `./config.yaml`; `init` creates `config.yaml` in the working directory.
  - _Requirements: 5.1, 5.2, 5.3_

- [x] 10. (P) Add the release changelog fragment.
  - Components: `.changes/unreleased/apply-config-flag.yaml` (new).
  - Changie fragment with `kind: feat` and a `body:` line describing the flag; the repo sets no custom kinds, so the default conventional kinds apply.
  - _Depends:_ none.
  - _Boundary:_ changelog only.
  - Done: the fragment is valid YAML with `kind` and `body`, and describes the `--config`/`-c` flag.

- [x] 11. Final verification.
  - Run `gofmt -l .` / `goimports -l`, `go test ./...`, and `golangci-lint run ./...`.
  - _Depends:_ 1-10.
  - Done: formatters report no files, the full test suite passes, and the linter is clean.

## Implementation Notes

- `config.Load` already names its path in parse errors (`parsing %s: %w`), so the `apply` wrapper produces `load config <path>: parsing <path>: …`. That duplication is deliberate — see `research.md`.
- With no flag, `configPath` stays the relative `"config.yaml"`, so the file read and the flow are unchanged; only the message prefix becomes `load config config.yaml:`.
- In-process app tests must not use `t.Parallel`: `changeDirectory` and `t.Setenv("HOME", …)` mutate process-global state.
- The configurable-store environment variable `SKILL_MANAGER_STORE_DIR` is unrelated to config loading and needs no change.
