# git cow

> A replacement for `git worktree` whose new worktrees are copy-on-write clones,
> so they start with dependencies already installed. macOS and Linux.

git-cow keeps one ready-to-use worktree per repository, the "base layer", in
`.git/cow/base`. `git cow add` clones it: tracked files at the commit you asked
for, plus the ignored files built in the base layer, such as `node_modules`.
Clones share disk space until a file is changed.

Ignored files come from the base layer, never from your main checkout: a `.env`
there isn't in a new worktree unless a hook puts it there.

## Everyday use

```sh
git cow add ../worktrees/my-feature   # new branch my-feature at that path
git cow list
git cow rm my-feature                 # by branch or path
```

- Don't reinstall or rebuild after `add`. If `add` says a file differs from the
  base layer, it names the command that updates the worktree.
- Remove with `git cow rm`, not `git worktree remove`, which skips teardown.
- Leave `.git/cow/` alone.
- `add` in a repository that isn't enabled enables it first, with no hooks.

## Using it well

- **One task, one worktree.** A worktree is cheap: make one for each agent, each
  attempt at a problem or each branch to review, and several at once are fine.
- **Start working straight away.** Dependencies and build output are there, so
  run the tests first to see where you start from.
- **Stay in your worktree.** Other worktrees and the main checkout may be in use.
- **Commit there.** It's one repository: the branch is visible from the main
  checkout at once, ready to `git merge` or push.
- **Remove it when the work is merged or dropped.** `rm` keeps the branch and
  lets teardown stop what setup started.
- **Fix the hooks, not the worktree.** If every new worktree needs the same
  manual step, that step belongs in `--base` or `--setup`.

## Setting up a repository

`git cow list` says whether it is enabled; `git config --get-regexp '^cow\.'`
shows the hooks. If it isn't enabled, read how the project installs, builds and
runs, then pass `enable` what applies:

- **`--base`: slow and the same for every worktree.** Installing dependencies,
  generating code, warming build caches, building images.
- **`--setup`: different for each worktree.** Ports, containers, databases,
  copying untracked config. Number them with `$GIT_COW_SLOT`.
- **`--teardown`: undo setup.** Slots are reused, so drop what setup made.
- **`--rebuild-on`: the files `--base` reads**, such as lockfiles and
  Dockerfiles, so other commits don't rebuild the base layer.
- **`--exclude`: what can't be moved**, because it records its own absolute path
  (a Python `.venv`). Make it again in `--setup`.

Then `git cow add` a throwaway worktree, check the project runs in it, and
`git cow rm` it.

## Commands

- `git cow add <branch>`: worktree at `../<repo>-<branch>` (`/` becomes `-`;
  `~/cow/<repo>/<branch>` in a repository made by `clone`). Uses the local
  branch, else tracks `origin/<branch>`, else creates it from `--from`.
- `git cow add [-b|-B <branch>] <path> [<commit-ish>]`: worktree at a path, as
  `git worktree add` does. A path given alone starts with `./`, `../` or `/`.
  Also takes `-d`, `--detach`, `-f`, `--force`, `--track`, `--no-track`,
  `--guess-remote` and `--no-guess-remote`.
- `git cow list`: whether the base layer is current, then each worktree as
  `cow`, `plain` or `missing`, with its branch and path.
- `git cow rm [-f] <branch|path>...`: run teardown, then remove. Refuses a
  worktree with uncommitted changes or a failed teardown unless `-f`. Also
  `remove`.
- `git cow setup [<branch|path>]`: run the setup hook again (default: the
  current worktree).
- `git cow teardown [<branch|path>]`: run the teardown hook.
- `git cow refresh [-f]`: update the base layer now. `-f` rebuilds it even if
  nothing changed.
- `git cow enable [options]`: enable for this repository and build the base
  layer.
- `git cow disable`: remove the base layer and settings. Worktrees stay.
- `git cow clone <url|path> [<name>] [enable options]`: clone into
  `~/cow/<name>/main` and enable it there.
- `git cow doctor`: check this machine and repository. Exits 1 if it can't
  clone.
- `git cow version`: print the version.
- `git cow help`: print this.

Linux on ext4 only (`clone` runs `init` for you):

- `git cow init [--size <n>g]`: create a Btrfs store at `~/cow`, mounted at
  every boot. Uses `sudo`.
- `git cow deinit [--yes]`: permanently delete the store and every repository in
  it.

## Options for enable and clone

- `--base <cmd>`: hook run in the base layer (install, build).
- `--setup <cmd>`: hook run in each new worktree (ports, containers, `.env`).
- `--teardown <cmd>`: hook run in a worktree before it is removed.
- `--rebuild-on <path>`: run the base hook again only when this file changes.
  Repeatable. Without it, whenever `--from` moves.
- `--from <ref>`: what the base layer tracks (default: the default branch).
- `--exclude <path>`: leave out of new worktrees, such as `.venv`. Repeatable.
- `--allow-copy`: make full copies if the disk can't share space.

## Hooks

Hooks are shell commands, run with `sh -c` in the worktree they are for.

- **base** runs when the base layer is first built, and again as `--rebuild-on`
  says or when the command changes. Its output belongs in ignored paths: changes
  to tracked files are reset. If it fails, the previous base layer stays in use.
- **setup** runs at the end of `add`. If it fails, the worktree is kept: fix it
  and run `git cow setup`.
- **teardown** runs before `rm` deletes the worktree.

setup and teardown get:

- `GIT_COW_SLOT`: a number no other worktree of the repository is using, for
  ports and names.
- `GIT_COW_BRANCH`: the worktree's branch.
- `GIT_COW_PATH`: the worktree.
- `GIT_COW_MAIN`: the main checkout.

## Examples

Node app with Compose, each worktree with its own port and containers:

```sh
git cow enable \
  --base 'npm ci && docker compose build' \
  --setup 'WEB_PORT=$((3000 + GIT_COW_SLOT)) docker compose up -d --wait' \
  --teardown 'docker compose down -v' \
  --rebuild-on package-lock.json --rebuild-on Dockerfile
```

A database for each worktree:

```sh
git cow enable \
  --setup 'createdb "app_$GIT_COW_SLOT"' \
  --teardown 'dropdb --if-exists "app_$GIT_COW_SLOT"'
```

A Python virtualenv, made in each worktree:

```sh
git cow enable --exclude .venv \
  --setup 'python3 -m venv .venv && .venv/bin/pip install -r requirements.txt'
```

Copy the main checkout's `.env` into each worktree:

```sh
git cow enable --setup 'cp "$GIT_COW_MAIN/.env" .'
```

## Settings

Kept in the repository's git config, and editable with `git config`:
`cow.base`, `cow.setup`, `cow.teardown`, `cow.from`, `cow.rebuildOn`,
`cow.exclude`, `cow.allowCopy` and `cow.autoRefresh`. To run `enable` again,
`git cow disable` first.

## Notes

- After each `add` the base layer updates in the background, fetching first if
  it tracks a remote branch. `cow.autoRefresh=false` turns this off.
- Needs git 2.36 or newer. Uses APFS on macOS, and Btrfs or XFS on Linux. On
  ext4, use `git cow clone`; uncommitted changes stay in the original.
- Messages and hook output go to stderr.
