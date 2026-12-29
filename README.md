# git-cow

Copy-on-write git worktrees that start with your dependencies already
installed. macOS and Linux, no FUSE.

## Install

```sh
brew install lsl/tap/git-cow
```

```sh
go install github.com/lsl/git-cow@latest
```

Needs git 2.36 or newer.

## Example

For an app with a `package-lock.json` and a Compose file that publishes
`${WEB_PORT}`. Every worktree gets `node_modules`, its own web port and its own
containers.

Enable it:

```sh
# npm ci runs in the base layer, so node_modules is installed there
git cow enable \
  --base 'npm ci && docker compose build' \
  --setup 'WEB_PORT=$((3000 + GIT_COW_SLOT)) docker compose up -d --wait' \
  --teardown 'docker compose down -v' \
  --rebuild-on package-lock.json --rebuild-on Dockerfile
```

Use it:

```sh
git cow add ../worktrees/my-feature   # clones the base layer, node_modules and all
git cow list
git cow rm my-feature
```

## CLAUDE.md

```md
## Worktrees

Use `git cow`, not `git worktree`.

- Create: `git cow add ../worktrees/<name>`, on branch `<name>`. Dependencies are
  already installed and the repo's setup hook has run. Don't reinstall, unless
  `add` says
  a file differs from the base layer: then run the command it prints.
- Work only inside that folder. Never touch `.git/cow/`.
- Remove: `git cow rm <name>` (not `git worktree remove`, which skips teardown).
```

## Commands

| Command | Description |
|---|---|
| `git cow add <branch>` | Create a worktree at `../<repo>-<branch>` |
| `git cow add [options] <path> [<commit-ish>]` | Create a worktree at a path, as `git worktree add` does |
| `git cow list` | Show worktrees and whether the base layer is current |
| `git cow rm [-f] <branch\|path>...` | Run the teardown hook, then remove. Also `remove` |
| `git cow setup [<branch\|path>]` | Run the setup hook again (default: current worktree) |
| `git cow teardown [<branch\|path>]` | Run the teardown hook |
| `git cow refresh [-f]` | Update the base layer now |
| `git cow enable [options]` | Enable for this repo and build the base layer |
| `git cow disable` | Remove the base layer and settings; worktrees stay |
| `git cow clone <url\|path> [<name>] [enable options]` | Clone into `~/cow/<name>/main` and enable it |
| `git cow init [--size <n>g]` | ext4 only: create the store at `~/cow` (uses `sudo`) |
| `git cow deinit [--yes]` | Delete the store and every repo in it |
| `git cow doctor` | Check this machine and repo |
| `git cow version` | Print the version |
| `git cow help` | Print usage |

| Option | For | Description |
|---|---|---|
| `--base <cmd>` | `enable`, `clone` | Run once in the base layer |
| `--setup <cmd>` | `enable`, `clone` | Run in each new worktree |
| `--teardown <cmd>` | `enable`, `clone` | Run before a worktree is removed |
| `--rebuild-on <path>` | `enable`, `clone` | Rebuild the base layer only when this file changes. Repeatable |
| `--from <ref>` | `enable`, `clone` | What the base layer tracks (default: the default branch) |
| `--exclude <path>` | `enable`, `clone` | Leave out of new worktrees, such as `.venv`. Repeatable |
| `--allow-copy` | `enable`, `clone` | Make full copies if the disk can't share space |
| `-b <branch>`, `-B <branch>` | `add` | Create, or reset, a branch |
| `-d`, `--detach` | `add` | Detached HEAD |
| `-f`, `--force` | `add` | As `git worktree add -f` |
| `--track`, `--no-track` | `add` | Upstream tracking for a new branch |
| `--guess-remote`, `--no-guess-remote` | `add` | As `git worktree add` |
| `-f`, `--force` | `rm` | Remove despite uncommitted changes or a failed teardown |
| `-f`, `--force` | `refresh` | Rebuild the base layer even if nothing changed |
| `--size <n>g` | `init` | Largest size of the store (default: the free space) |
| `--yes` | `deinit` | Don't ask for confirmation |

## Notes

- `--setup` and `--teardown` get `GIT_COW_SLOT` (a number unique among the repo's
  worktrees), `GIT_COW_BRANCH`, `GIT_COW_PATH` and `GIT_COW_MAIN` (the main
  checkout).
- Settings are in the repo's git config: `cow.base`, `cow.setup`,
  `cow.teardown`, `cow.from`, `cow.rebuildOn`, `cow.exclude`, `cow.allowCopy` and
  `cow.autoRefresh`.
- On ext4, use `git cow clone . --base 'npm ci'` instead of `enable`.
  Uncommitted changes stay in the original.
- The base layer updates in the background after each `add`.
