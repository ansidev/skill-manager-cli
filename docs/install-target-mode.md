# Install target mode

`skill-manager-cli` stores every installed skill once, in the canonical store
(`~/.agents/skills`, or `SKILL_MANAGER_STORE_DIR`), and then links that stored
copy into the agent directories listed under `dirs` in `config.yaml`.

## The duplicate-discovery problem

Many coding agents read more than one skill directory. An agent that reads both
`~/.agents/skills` and its own folder (`~/.pi/agent/skills`, `~/.claude/skills`,
…) sees the same skill twice: once as the stored copy and once through the
symlink created for it. Agents that do not reconcile duplicates then report a
skill conflict or list the skill twice.

The store location itself does not change. What changes is whether the CLI
creates the extra links.

## Modes

`install_mode` in `config.yaml` selects the behaviour:

```yaml
install_mode: universal-only   # or agent-specific
dirs:
  pi: ~/.pi/agent/skills
  claude: ~/.claude/skills
```

| Mode | Store copy | Symlinks in `dirs` |
| --- | --- | --- |
| `universal-only` | yes | none |
| `agent-specific` | yes | every directory, minus per-skill `excluded_dirs` |
| absent (default) | yes | every directory — the pre-1.2 behaviour |

`universal-only` is not "link into the universal folder": the universal folder
*is* the store, and a symlink from the store into itself is invalid. The mode
means "store copy only", which is what removes the duplicate for agents that
already read the store.

Override the configured mode for one invocation with `--install-mode` on
`install`, `uninstall`, and `apply`:

```bash
skill-manager-cli install --repo owner/repo --skill demo --install-mode agent-specific -y
```

## Per-skill exclusions

A skill entry may opt out of individual directories. The names are the
identifiers configured under `dirs`:

```yaml
skills:
  - repo: owner/repo
    skills:
      - name: demo
        excluded_dirs:
          - pi
```

With `agent-specific` mode, `demo` is copied to the store and linked into every
configured directory except `~/.pi/agent/skills`. An unknown identifier is a
configuration error naming the skill, the unknown value, and the known values.
Excluding every directory is also an error: the skill would have nowhere to go.

`excluded_dirs` has no effect under `universal-only`, because no link is created
at all. It is still validated, so a typo fails in either mode.

## Switching modes leaves links behind

Changing the mode, or adding an exclusion, does not delete links that were
created earlier. The next `install` or `uninstall` for that skill reports each
one:

```
      - demo (installed)
        - stale symlink (excluded by mode): /Users/me/.pi/agent/skills/demo -> /Users/me/.agents/skills/demo
```

Pass `--prune` to remove them in the same run:

```bash
skill-manager-cli install -y --prune
```

Removed links get their own report section instead of appearing as part of the
install:

```
Pruned symlinks
  - Repository: owner/repo
    - symlink deleted: /Users/me/.pi/agent/skills/demo
```

Pruning only removes symlinks that point at the managed store copy for that
skill. A real directory or file at the same path is user-owned and is never
removed. `--dry-run --prune` lists what would be removed without removing it.

While a stale link exists, `uninstall` refuses to remove the stored skill and
asks for `--prune` (or for that agent to be selected). This keeps the store from
disappearing while a link still points at it.

## Dry runs

A dry run states the effective mode, where it came from, and the exact paths a
real run would touch:

```
Target mode: agent-specific (from config.yaml install_mode)
…
      - demo (installed)
        - would link: /Users/me/.pi/agent/skills/demo
        - would link: /Users/me/.claude/skills/demo
```

Under `universal-only` it reports `no target directories (store copy only)`.
`uninstall` renders the same directory list as `would unlink:` lines instead of
`would link:` ones.

## Not covered

- The store location is not configurable per skill; see the `install_target_mode`
  spec for the deferred `install_dir` work.
- The CLI cannot know a third-party agent's own search order. It only stops
  creating the links that cause the duplicate.
