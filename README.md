# git-cow

`git worktree add` gives you a checkout with no `node_modules`, no build output
and no `.env`. You install and configure it all again, for every branch and
every agent, and pay for the disk space each time.

`git cow add` gives you a worktree that's ready to work in. It's a
copy-on-write clone of one you've already set up, so it appears in seconds and
only uses space for what you change. It runs on macOS and Linux, with no FUSE
and no kernel extensions.

## Install

```sh
brew tap lsl/git-cow https://github.com/lsl/git-cow
brew install --HEAD lsl/git-cow/git-cow
```

There's no tagged release yet, so `--HEAD` builds from `main`.

## Quick start

```sh
cd my-repo
git cow enable --seed 'npm ci' --rerun-on package-lock.json   # once per repo
git cow add ../worktrees/my-feature      # branch my-feature, node_modules included
git cow list
git cow rm my-feature
```

`enable` builds a hidden **seed** worktree and installs into it. `add` clones the
seed, then git rewrites only the files that differ on your branch. The seed
updates itself in the background after each `add`, so `add` never waits for it.

## Hooks

Each hook is any shell command.

| Hook | Runs | Use it for |
|---|---|---|
| `--seed` | once, in the seed | installing, building, `docker build` |
| `--setup` | in each new worktree | ports, `.env`, starting containers |
| `--teardown` | in a worktree, before `rm` deletes it | stopping containers |

### Example: ports, env and Docker

Every worktree gets the main checkout's `.env`, ports of its own and its own
containers and database.

```sh
git cow enable \
  --seed 'npm ci && docker compose build' \
  --rerun-on package-lock.json --rerun-on Dockerfile \
  --setup './scripts/worktree-up.sh' \
  --teardown 'docker compose down -v'
```

`scripts/worktree-up.sh` (commit it, and `chmod +x` it):

```sh
#!/bin/sh
set -e
cp "$GIT_COW_MAIN/.env" .env
cat >> .env <<EOF

WEB_PORT=$((3000 + GIT_COW_SLOT))
DB_PORT=$((5400 + GIT_COW_SLOT))
EOF
docker compose up -d --wait
```

`compose.yaml`:

```yaml
services:
  web:
    build: .
    ports: ["${WEB_PORT:-3000}:3000"]
  db:
    image: postgres:16
    ports: ["${DB_PORT:-5400}:5432"]
    environment:
      POSTGRES_PASSWORD: dev
```

Keep `.env` in `.gitignore`. Compose names each set of containers after its
worktree's folder, so they stay apart. `down -v` also deletes that worktree's
database.

### What hooks can see

`--setup` and `--teardown` get:

| Variable | Value |
|---|---|
| `GIT_COW_SLOT` | a small number no other worktree of the repo is using |
| `GIT_COW_BRANCH` | the worktree's branch |
| `GIT_COW_PATH` | the worktree |
| `GIT_COW_MAIN` | the main checkout |

Change a hook later with `git config cow.setup '<cmd>'` (or `cow.seed`,
`cow.teardown`). If setup fails, the worktree is kept; rerun it with
`git cow setup <branch>`. If teardown fails, nothing is deleted unless you use
`rm -f`.

## Where worktrees live

This is the path to point your agent at. `add` prints it, and `git cow list`
shows them all. For a repo at `~/code/my-app`:

| Command | Worktree |
|---|---|
| `git cow add my-feature` | `~/code/my-app-my-feature` |
| `git cow add fix/login` | `~/code/my-app-fix-login` |
| `git cow add ../worktrees/my-feature` | `~/code/worktrees/my-feature` |

In a repo made by `git cow clone`, `git cow add my-feature` creates
`~/cow/my-app/my-feature`, beside the main checkout in `~/cow/my-app/main`.

## Linux

On Btrfs, or XFS with reflinks, `enable` works where your repo already is. ext4
can't share space between files, so run this inside your repo instead:

```sh
git cow clone . --seed 'npm ci'
```

It creates a Btrfs disk image mounted at `~/cow` (using `sudo`, and adding it to
`/etc/fstab`) and copies your repo there with all its branches. The original
isn't modified, and uncommitted changes stay in it. `git cow doctor` tells you
which case you're in.

## Commands

| Command | Does |
|---|---|
| `add <branch>` or `add <path>` | new worktree (`git worktree add` arguments work) |
| `list` | worktrees, and whether the seed is current |
| `rm [-f] <branch\|path>` | run teardown, then remove |
| `setup`, `teardown` | run that hook again by hand |
| `refresh [--force]` | update the seed now |
| `enable`, `disable` | turn on or off for this repo |
| `clone <url\|path>` | clone into `~/cow` and enable |
| `init`, `deinit` | create or delete the ext4 store |
| `doctor` | check this machine and repo |

`enable` also takes `--base <ref>`, `--exclude <path>` (for folders that store
absolute paths, such as `.venv`) and `--allow-copy`. `man git-cow` has the rest.

## When to use something else

- **[git sprout](https://github.com/alltuner/git-sprout)** if your repo's size is
  mostly tracked files. It clones those, with the same arguments as
  `git worktree add`. It doesn't bring ignored files such as `node_modules` or
  `.env`, and on ext4 it makes an ordinary worktree.
- **`git worktree add`** if there's nothing to install or configure.

## Development

Needs Go and git 2.36 or newer.

```sh
go build -o git-cow .
./test.sh         # macOS, or Linux on any filesystem
./test-store.sh   # Linux with btrfs-progs; uses sudo to mount
```

`test.sh` uses your git config, so a global `core.hooksPath` makes the
post-checkout check fail. Run `GIT_CONFIG_GLOBAL=/dev/null ./test.sh` instead.

## Releasing

Run `./release.sh 0.1.0`, then take `--HEAD` out of the install command. The repo
has to be public, or the release tarball can't be downloaded.

## License

[MIT](LICENSE)
