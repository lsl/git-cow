#!/usr/bin/env bash
# Linux without copy-on-write: creates, remounts and removes a Btrfs store.
# Uses sudo to mount. /etc/fstab is not touched.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
export PATH="$here:$PATH"
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
tmp=$(mktemp -d "${TMPDIR:-/tmp}/cow store.XXXXXX")
export GIT_COW_HOME=$tmp/cow GIT_COW_IMAGE=$tmp/data/store.img GIT_COW_FSTAB=$tmp/fstab
echo "# keep me" > "$GIT_COW_FSTAB"
trap 'cd /; git cow deinit --yes >/dev/null 2>&1 || true' EXIT
is() { [ "$2" = "$3" ] || { echo "FAIL: $1: expected [$3], got [$2]"; exit 1; }; echo "ok - $1"; }

git init -q -b main "$tmp/app"; cd "$tmp/app"
echo deps > .gitignore; echo hello > a; git add .; git commit -qm 1
git cow init --size 2g
git cow clone . --seed 'mkdir -p deps && echo dep > deps/d' ${COW_FLAGS:-}
cd "$GIT_COW_HOME/app/main"
git cow add feature/one
is "worktree has dependencies" "$(cat ../feature-one/deps/d)" dep
is "worktree is clean" "$(git -C ../feature-one status --porcelain)" ""
is "store is in fstab once" "$(grep -c btrfs "$GIT_COW_FSTAB")" 1
cd "$tmp"
for _ in $(seq 100); do sleep 0.2; [ -e "$GIT_COW_HOME/app/main/.git/cow/refresh.lock" ] || break; done
sudo umount "$GIT_COW_HOME"   # as after a reboot without the fstab entry
git cow init
is "contents survive a remount" "$(cat "$GIT_COW_HOME/app/feature-one/a")" hello
is "fstab is not duplicated" "$(grep -c btrfs "$GIT_COW_FSTAB")" 1
git config --file "$GIT_COW_HOME/app/main/.git/config" cow.seed 'sleep 3'
(cd "$GIT_COW_HOME/app/main" && git cow add busy)   # starts a background refresh
sleep 1
git cow deinit --yes
is "deinit removes the image" "$(ls "$tmp/data")" ""
is "deinit restores fstab" "$(cat "$GIT_COW_FSTAB")" "# keep me"
echo "store checks passed"
