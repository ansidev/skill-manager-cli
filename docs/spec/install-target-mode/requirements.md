# Requirements: Install target mode

## Project description

A CLI user who manages skills across several coding agents has a canonical store at `~/.agents/skills` that doubles as a universal skill folder, plus agent-specific folders such as `~/.pi/agent/skills`. Today `install` copies a skill into the store and then symlinks that copy into every configured `dirs` entry, so an agent that reads both the store and its own folder discovers the same skill twice and reports a conflict. The user has no way to say which folders a skill should reach, and repeating `-a/--agents` for every invocation is error-prone. Install must gain a durable target mode — `universal-only` (the store copy only) or `agent-specific` (the store copy plus links) — with per-command override and per-skill directory exclusions, applied consistently by every command that resolves targets.

## 1. Install target modes

1.1 When the effective mode is `universal-only`, the CLI shall copy the skill into the store and shall not create any symlink for it in any configured directory.

1.2 When the effective mode is `agent-specific`, the CLI shall copy the skill into the store and shall create or update a symlink for it in every resolved target directory that is not excluded for that skill.

1.3 When `config.yaml` declares no install target mode, the CLI shall behave as `agent-specific`, so existing configurations keep installing and removing the same links they do today.

1.4 When `install_mode` is declared in `config.yaml`, the CLI shall accept only the values `universal-only` and `agent-specific`.

1.5 When the effective mode is `universal-only`, `uninstall` shall remove the stored skill without creating or requiring a symlink in any configured directory. A managed symlink left in a configured directory by an earlier mode falls under 4.2: it is reported, and the stored copy is kept until `--prune` removes the link, so a reported link never dangles.

## 2. Per-command mode override

2.1 When `--install-mode` is supplied to `install`, `uninstall`, or `apply`, the CLI shall use that value as the effective mode for the whole invocation, overriding the configured value.

2.2 When `--install-mode` supplies a value other than `universal-only` or `agent-specific`, the CLI shall reject the invocation before any filesystem change and shall name the rejected value and the accepted values.

2.3 When a single `apply` invocation processes several repositories or skills, the CLI shall apply the same effective mode to every one of them.

## 3. Per-skill directory exclusions

3.1 Where a skill entry declares `excluded_dirs`, the CLI shall not create, update, or require a symlink for that skill in the named directories when the effective mode is `agent-specific`.

3.2 If a skill entry's `excluded_dirs` names an identifier that is absent from `dirs`, the CLI shall reject the configuration and shall name the skill, the unknown identifier, and the known identifiers.

3.3 If the exclusions for a skill leave no target directory to link under `agent-specific` mode, the CLI shall reject the operation with an actionable error naming the skill and the reason no directory remains.

3.4 While `universal-only` mode is effective, the CLI shall ignore `excluded_dirs` without failing, because no links are created in any directory.

3.5 When `-a/--agents` or `--skill-dirs` explicitly selects a directory for a skill, the CLI shall still honor that skill's exclusions and shall not silently link an explicitly selected but excluded directory.

## 4. One resolution for every command

4.1 The CLI shall derive the target directories for a skill from the same effective mode, the same configuration, and the same per-skill exclusions for `install`, `uninstall`, and `apply`.

4.2 When `uninstall` runs under a mode that excludes a directory still holding a managed link for the skill, the CLI shall report that link and its path instead of reporting a clean removal.

4.3 When `--dry-run` is requested, the CLI shall resolve exactly the directories a real run would touch.

## 5. Stale links after a mode change

5.1 When a mode change or a new exclusion leaves a managed symlink for a skill in a now-excluded directory, the CLI shall list that link and its destination path in its report.

5.2 When `--prune` is supplied, the CLI shall remove managed symlinks found in now-excluded directories and shall report each removal with its path.

5.3 The CLI shall never remove a user-owned path that is not a managed symlink, with or without `--prune`.

5.4 When `--dry-run` and `--prune` are combined, the CLI shall list the links it would remove without removing them.

## 6. Dry-run reporting

6.1 The CLI shall state the effective mode and whether it came from configuration or from the command line in `--dry-run` output.

6.2 The CLI shall list, per skill, the exact directory paths a real run would link into or unlink from, including an explicit statement when the effective mode results in no directory.

6.3 A `--dry-run` invocation shall leave the filesystem unchanged, including the store, target directories, and any pruned locations.

## 7. Validation and error reporting

7.1 If `agent-specific` mode is effective and the configuration contributes no usable directory, the CLI shall fail with an actionable error naming the mode and the configuration key that supplies directories.

7.2 The CLI shall ignore empty or whitespace-only directory values and shall report an error when no usable directory remains.

7.3 The CLI shall reject an unknown mode value supplied by configuration at load time, before any skill operation begins.

7.4 The CLI shall report every mode, exclusion, and empty-target failure against the offending key, skill name, or flag value so the user can correct the configuration without guessing.

## 8. Documentation and example configuration

8.1 The configuration example emitted by `init` shall document `install_mode` and the per-skill `excluded_dirs` key with the accepted values and the default.

8.2 The documentation shall explain the dual-discovery conflict, how `universal-only` and `agent-specific` each resolve it, and that switching modes leaves links that `--prune` removes.

## Scope boundaries

- This feature owns how an existing skill copy in the store is linked into configured directories. The store copy is not itself a "link into the universal folder": `universal-only` mode suppresses links, it does not suppress the copy. The store location remains `~/.agents/skills` or `SKILL_MANAGER_STORE_DIR`.
- Configuring a per-skill store location (`install_dir`) is explicitly out of scope; it would change store identity, uninstall-by-name resolution, and conflict validation.
- The CLI does not claim to know a third-party agent's own search order; it only stops creating the links that cause duplicate discovery.
- No `update`, `status`, or `list` command exists today. `apply` is the batch path and must honor the mode; adding new reporting commands is out of scope.
