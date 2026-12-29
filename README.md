# git-cow

Instant, space-efficient git worktrees with dependencies already installed.
No FUSE and no kernel extensions.

## Install

There's no release yet, so `brew install` doesn't work. Until v0.1.0, run it
from a clone:

```sh
git clone https://github.com/lsl/git-cow
export PATH="$PWD/git-cow:$PATH"
```

## Use

```sh
cd my-repo
git cow enable --seed 'npm ci' --rerun-on package-lock.json
git cow add ../worktrees/my-feature   # branch my-feature, in that folder
git cow list
git cow rm my-feature
```

`git cow add my-feature`, with no path, creates `../my-repo-my-feature`.

`enable` builds a seed worktree in `.git/cow/seed` and runs your seed hook
there. `add` clones the seed, then lets git rewrite only the files that differ.

After each `add`, the seed is brought up to the latest base in the background,
ready for next time. `add` never waits for it, and if the seed hook fails the previous
seed stays in use. With `--rerun-on`, the hook only reruns when one of those files
changes. To refresh by hand instead, run `git config cow.autoRefresh false` and
use `git cow refresh`.

Change the seed hook at any time with `git config cow.seed '<cmd>'`.

## Hooks

| Hook | Runs | Use it for |
|---|---|---|
| `--seed` | once, in the seed | installing, building, `docker build` |
| `--setup` | in each new worktree | ports, `.env`, `docker compose up -d` |
| `--teardown` | in a worktree, before `rm` deletes it | `docker compose down -v` |

```sh
git cow enable \
  --seed 'npm ci' --rerun-on package-lock.json \
  --setup './scripts/pick-ports.sh && docker compose up -d --wait' \
  --teardown 'docker compose down -v'
```

To change one later: `git config cow.setup '<cmd>'` (or `cow.seed`,
`cow.teardown`). Setup and teardown hooks get these variables:

- `GIT_COW_SLOT`: a small number no other worktree of the repo is using, so
  `$((3000 + GIT_COW_SLOT))` is a port of its own
- `GIT_COW_BRANCH`, `GIT_COW_PATH`, and `GIT_COW_MAIN` (the main checkout)

To give each worktree the main checkout's `.env` with a port of its own:

```sh
git config cow.setup '(cat "$GIT_COW_MAIN/.env"; echo; echo "PORT=$((3000 + GIT_COW_SLOT))") > .env'
```

Keep `.env` in `.gitignore`, or the new worktree counts as having uncommitted
changes.

If setup fails, the worktree is kept; rerun it with `git cow setup <branch>`. If
teardown fails, nothing is deleted unless you use `rm -f`. Teardown runs for
`git cow rm`, not for `git worktree remove`.

## Linux on ext4

```sh
git cow clone . --seed 'npm ci'
```

This creates a Btrfs store at `~/cow`, mounts it at every boot, and copies your
repo to `~/cow/my-repo/main` with all its branches. Uncommitted changes stay in
the original, which isn't modified. It needs `btrfs-progs`, and uses `sudo` to
mount the store and add it to `/etc/fstab`.

## Settings

- `--exclude .venv` leaves out folders that store absolute paths.
- Files that exist only in your main checkout, such as `.env`, can be created by
  the seed or setup hook.
- Needs git 2.36 or newer.

## Development

`git-cow` is one bash script that works with bash 3.2, so there is nothing to
build.

```sh
./test.sh         # macOS, or Linux on any filesystem
./test-store.sh   # Linux with btrfs-progs; uses sudo to mount
```

`test.sh` uses your git config, so a global `core.hooksPath` makes the
post-checkout check fail. Run `GIT_CONFIG_GLOBAL=/dev/null ./test.sh` instead.

## License

[MIT](LICENSE)

## Releasing

Run `./release.sh 0.1.0`. The repo has to be public, or the release tarball
can't be downloaded. After the first release, `brew install` works:

```sh
brew tap lsl/git-cow https://github.com/lsl/git-cow
brew install lsl/git-cow/git-cow
```
