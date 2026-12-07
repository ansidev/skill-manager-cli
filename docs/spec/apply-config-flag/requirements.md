# Requirements: Apply config flag

## User story

As a CLI user who keeps skill state in more than one place, I want `apply` to read the config file I choose, so I can run it against a per-project, shared, or CI config without changing directory or copying the file.

## Background

Today `apply` always reads `config.yaml` from the process working directory and names that hardcoded literal in its errors, so an alternate config can only be used by `cd`-ing into its directory (which changes the meaning of the run's working directory) or by copying it (which duplicates state that then drifts). `apply` already covers conflict fail-fast, plan output, dry runs, confirmation, overwrite, and target selection; none of that may change when the config comes from another file.

## Requirement 1: Choosing the config source

1.1 When the user runs `apply --config <path>`, the CLI shall load the configuration from exactly `<path>` and shall not read `./config.yaml`.
1.2 When the user runs `apply -c <path>`, the CLI shall behave identically to `apply --config <path>`.
1.3 When the user supplies no config flag, the CLI shall load the configuration from `config.yaml` relative to the current working directory, reading the same file and producing the same plan, prompts, actions, and exit status as today. (Message wording is governed by Requirement 3.)
1.4 When the user supplies the config flag with an empty value, the CLI shall exit non-zero with a message naming the config flag, rather than silently reading `./config.yaml`.
1.5 The `apply` help output shall document the `--config`/`-c` flag and shall state that omitting it means `./config.yaml` in the current working directory.

## Requirement 2: Accepted path forms

2.1 When the supplied path is absolute, the CLI shall read that exact file.
2.2 When the supplied path is relative, the CLI shall resolve it against the current working directory.
2.3 When the supplied path begins with `~/`, the CLI shall resolve it against the user's home directory.
2.4 When the supplied path is exactly `~`, the CLI shall resolve it to the user's home directory.
2.5 If the user's home directory cannot be determined while resolving a `~`-form path, the CLI shall exit non-zero with a message naming the unresolved path, and shall not attempt to read a literal path containing `~`.
2.6 The CLI shall treat the supplied path literally: it shall not expand environment variables such as `$HOME` and shall not search for alternative locations of the file.
2.7 When the supplied path contains leading or trailing whitespace, the CLI shall treat the trimmed value as the path.

## Requirement 3: Diagnostics naming the file used

3.1 When the configuration cannot be loaded because the file does not exist, the CLI shall exit non-zero with a message naming the resolved path it attempted to read.
3.2 When the configuration cannot be loaded because the file exists but cannot be read, the CLI shall exit non-zero with a message naming the resolved path and the underlying cause.
3.3 When the configuration cannot be loaded because its content cannot be parsed or fails validation, the CLI shall exit non-zero with a message naming the resolved path and the underlying cause.
3.4 Every error and diagnostic message about the configuration shall name the resolved path actually used, and shall not name a different file.
3.5 When the configuration fails to load, the CLI shall exit non-zero before printing an apply plan, before requesting confirmation, and before acquiring any repository.

## Requirement 4: Apply behaviour is unaffected by config source

4.1 When a custom configuration is loaded, configuration-detectable conflict detection shall run against that configuration and shall still fail fast, before plan output, confirmation, and repository acquisition.
4.2 When a custom configuration is loaded, the printed plan shall reflect that file's skills and states.
4.3 When `--dry-run` is combined with a custom configuration, the CLI shall report the plan and perform no filesystem mutation.
4.4 The confirmation prompt and `--yes` shall behave identically regardless of which configuration file was loaded.
4.5 `--overwrite`, `--skill-dirs`, and `--agents` shall behave identically regardless of which configuration file was loaded.
4.6 The CLI shall not create, modify, or delete the configuration file it reads, whether the path is custom or the default.

## Requirement 5: Other commands keep their current config source

5.1 `install`, `uninstall`, and the remove-skill path shall continue to load the optional configuration only from `./config.yaml` in the current working directory.
5.2 `init` shall continue to write `config.yaml` in the current working directory.
5.3 `install` and `uninstall` shall not offer the config flag in this feature; supplying it to them shall be rejected as an unknown flag with a non-zero exit.

## Constraints

- **Compatibility**: the no-flag invocation must remain byte-identical in behaviour, so the existing `apply` tests and their fixtures keep passing unchanged.
- **Boundary — in**: the `apply` config flag, path resolution for absolute/relative/`~` forms, and path-named load errors.
- **Boundary — out**: giving `install`/`uninstall` the same flag, config discovery or search paths (XDG, parent-directory walk, `.skill-manager/`), environment-variable selection of the config path, merging a custom file with the default, a root-level persistent flag, and any change to how a configuration's own contents (relative `dirs`/`repo` values) are interpreted.
- Requirement 4.1 clarifies the interaction with `docs/spec/apply-conflict-reporting`: the fail-fast path runs after a successful load from the chosen source, so a bad config path is reported before any conflict report.
- Requirement 5.1 records the deliberate boundary with `internal/app.loadOptionalConfig`; revisiting it is follow-up work, not part of this feature.
