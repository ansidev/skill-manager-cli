# Tasks: Install target mode

- [x] 1. Configuration foundation
- [x] 1.1 (P) Extend the configuration schema with the mode and exclusion keys
  - Add the top-level install mode value and the per-skill exclusion list to the configuration model, with the existing YAML naming preserved for every other key.
  - Accept only `universal-only` and `agent-specific`; an absent mode is valid and means the default.
  - Reject an exclusion list naming a directory identifier that the configuration does not define, and name the skill, the unknown identifier, and the known identifiers in the error.
  - Keep the target-graph check separate from the shape check, so a synthetic single-entry configuration without a directory map is not falsely rejected.
  - Reject empty or whitespace-only exclusion entries.
  - Update the example configuration emitted by `init` to document the mode (both values, default) and the exclusion list with a commented illustration.
  - Observable completion: `go test ./internal/config` passes, including cases for both valid modes, an unknown mode, an unknown exclusion identifier, and the updated example config parsing successfully.
  - _Boundary: config_
  - _Requirements: 1.4, 3.2, 7.3, 7.4, 8.1_

- [x] 1.2 (P) Consolidate the directory resolver into one package
  - Remove the second, byte-identical directory-resolution package that nothing imports, and move its test cases to the package the commands actually use.
  - Preserve every existing resolution rule and its error text while moving the tests.
  - Observable completion: a package-wide search finds exactly one directory-resolution package; `go test ./...` still passes and the moved cases run against the live package.
  - _Boundary: targetdirs_
  - _Requirements: 4.1_

- [x] 2. Resolution semantics
- [x] 2.1 Resolve the effective mode with its source
  - Resolve the effective mode from the command-line value first, then from configuration, then from the default.
  - Record where the value came from so reporting can distinguish an explicit choice from an inherited default.
  - Reject an unrecognized command-line value before any filesystem work, naming the rejected value and both accepted values.
  - Observable completion: unit tests show default, configured, and flag-supplied modes resolving correctly, and an invalid flag value producing an error that converts to a nonzero exit.
  - _Boundary: targetdirs_
  - _Depends: 1.1_
  - _Requirements: 1.3, 1.4, 2.1, 2.2, 7.3_

- [x] 2.2 Produce a per-skill target plan that applies exclusions
  - Return, for one skill, the effective mode, the mode source, the target directories that remain after exclusions, and the directories removed by exclusion.
  - Under `universal-only`, return no target directories at all and leave exclusions without effect.
  - Apply exclusions after explicit directory or agent selection, so an explicitly named but excluded directory is still skipped.
  - Error when the mode is `agent-specific` and no target directory remains, naming the skill and the reason.
  - Keep the existing unexcluded resolution available for the cleanup path that sweeps every configured directory.
  - Observable completion: unit tests cover both modes, one exclusion, an exclusion that empties the set, explicit selection plus exclusion, and the unchanged legacy resolution behavior.
  - _Boundary: targetdirs_
  - _Depends: 2.1_
  - _Requirements: 1.1, 1.2, 3.1, 3.3, 3.4, 3.5, 4.1, 7.1, 7.2_

- [x] 3. Command wiring
- [x] 3.1 Expose the mode and prune options on every target-resolving command
  - Add a mode override option and a prune option to `install`, `uninstall`, and `apply`, with help text stating the accepted values and the pruning consequence.
  - Carry both options through the shared options value used by the direct commands, and read them directly for `apply`.
  - Observable completion: `skill-manager-cli install --help`, `uninstall --help`, and `apply --help` list both options; passing an invalid mode exits nonzero before touching any file.
  - _Boundary: app_
  - _Depends: 2.1_
  - _Requirements: 2.1, 2.2, 5.2_

- [x] 3.2 Make install honor the plan, including the no-link mode
  - Build one plan per selected skill from that skill's exclusions and the effective mode.
  - Under `agent-specific`, store the skill and link it only into the planned directories.
  - Under `universal-only`, store the skill and create no link anywhere, reporting the operation as installed or skipped on the same rules as today.
  - Surface plan errors per skill through the existing failure outcome rather than aborting unrelated skills.
  - Observable completion: installing one skill under `universal-only` leaves the store populated and every configured directory untouched; under `agent-specific` with one exclusion, exactly the non-excluded directories contain the link.
  - _Boundary: app_
  - _Depends: 2.2, 3.1_
  - _Requirements: 1.1, 1.2, 1.3, 3.1, 3.5, 4.1_

- [x] 3.3 Make uninstall honor the plan and report links the mode excludes
  - Build the same plan as install for each skill being removed.
  - Under `universal-only`, remove the stored skill without requiring a link; a managed link left by an earlier mode is reported per 4.2 and keeps the stored copy until `--prune` removes it.
  - Under `agent-specific`, remove links only from the planned directories, and report any managed link found in an excluded directory instead of claiming a clean removal.
  - Observable completion: after a mode switch, uninstalling reports the leftover link path and its destination and keeps the store copy; rerunning with `--prune` removes both.
  - _Boundary: app_
  - _Depends: 2.2, 3.1_
  - _Requirements: 1.5, 4.1, 4.2_

- [x] 3.4 Make apply use one mode for the whole run and reject empty targets
  - Resolve the effective mode once and apply it to every repository and skill in the run.
  - Build each skill's plan from its own exclusions.
  - Fail with an actionable error when `agent-specific` is effective and the configuration contributes no usable directory, matching the guard the direct commands already have.
  - Observable completion: an `apply` run over two repositories with different exclusions links each skill only into its planned directories, and a configuration with no directories fails with the mode named in the error.
  - _Boundary: app_
  - _Depends: 2.2, 3.1_
  - _Requirements: 2.3, 4.1, 7.1, 7.2_

- [x] 4. Reporting and reconciliation
- [x] 4.1 Report the effective plan in dry runs
  - Print the effective mode and whether it came from the flag, the configuration, or the default.
  - Print, per skill, the exact link paths a real run would create or remove, and an explicit statement when the mode produces no target directory.
  - Write this to the command output rather than the discarded diagnostic logger.
  - Keep dry runs non-mutating, including when pruning is also requested.
  - Observable completion: `install --dry-run` under each mode prints the mode, its source, and the exact paths; the filesystem, including the store, is unchanged afterwards.
  - _Boundary: app_
  - _Depends: 3.2, 3.3, 3.4_
  - _Requirements: 6.1, 6.2, 6.3, 5.4_

- [x] 4.2 Detect stale links, report them, and prune only on request
  - After an install or uninstall, inspect every configured directory outside the skill's plan for a symlink resolving to that skill's store path, using the configuration the invocation actually loaded (including `apply --config`).
  - Report each one with its full destination path in the summary, under a clearly labelled stale-link entry.
  - Remove them only when pruning is requested, reporting each removal as a deleted link; never remove a user-owned path that is not a managed symlink.
  - Under a dry run, list what pruning would remove without removing it.
  - Observable completion: an exclusion added after an install leaves the old link in place and reported; rerunning with pruning removes exactly that link and reports it, while a user-owned file at the same path survives.
  - _Boundary: app, store_
  - _Depends: 3.2, 3.3_
  - _Requirements: 4.2, 5.1, 5.2, 5.3, 5.4, 7.4_

- [x] 5. Integration and verification
- [x] 5.1 Verify both modes end to end
  - Drive the built CLI against temporary local sources, an isolated store, and isolated target directories.
  - Assert link placement for `universal-only` and `agent-specific`, including one exclusion, across install, uninstall, and dry run.
  - Assert that a configuration without the mode reproduces the pre-change link set.
  - Assert the stale-link report and the pruning removal, including a user-owned path that survives.
  - Observable completion: the new end-to-end cases pass in the existing suite and each one asserts filesystem effects plus output content.
  - _Boundary: app_
  - _Depends: 4.1, 4.2_
  - _Requirements: 1.1, 1.2, 1.3, 1.5, 3.1, 4.3, 5.1, 5.2, 5.3, 6.1, 6.2, 6.3_

- [x] 5.2 Document the dual-discovery conflict and the mode workflow
  - Add a documentation section explaining why linking a stored skill into a directory an agent already reads duplicates discovery, what each mode does about it, and that switching modes leaves links that pruning removes.
  - Reference the workflow from the example configuration comment added in the first task.
  - Add an unreleased changelog fragment describing the feature.
  - Observable completion: the documentation describes both modes and the prune workflow with no stale terminology, the example configuration points to it, and the changelog fragment is present.
  - _Boundary: docs_
  - _Depends: 1.1_
  - _Requirements: 8.1, 8.2_

- [x] 5.3 Run the full verification suite
  - Run the full Go test suite and the repository linter.
  - Confirm no stale references to the removed resolution package remain.
  - Observable completion: the full test suite and lint both pass with no leftover reference to the deleted package.
  - _Boundary: repo_
  - _Depends: 5.1, 5.2_
  - _Requirements: 4.1, 7.4_
