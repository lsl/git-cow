#!/usr/bin/env bash
# Runs git-cow against throwaway repos. Where the filesystem can't clone files,
# it tests the same logic with --allow-copy.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
export PATH="$here:$PATH"
# Your own git config stays out: a global core.hooksPath would replace the
# throwaway repos' hooks.
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
tmp=$(mktemp -d "${TMPDIR:-/tmp}/git cow.XXXXXX")   # the space is deliberate
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
n=0
ok()   { n=$((n + 1)); echo "ok $n - $1"; }
is()   { [ "$2" = "$3" ] || { echo "FAIL: $1: expected [$3], got [$2]"; exit 1; }; ok "$1"; }
fails() { local d=$1; shift; if "$@" >/dev/null 2>&1; then echo "FAIL: $d"; exit 1; fi; ok "$d"; }

git init -q -b main "$tmp/repo"
cd "$tmp/repo"
echo deps > .gitignore; echo one > a; echo two > b; ln -s a link; echo hid > .hidden
git add .; git commit -qm 1
git switch -qc feat; echo changed > a; git rm -q b; git commit -qam 2; git switch -q main

flag=
[ -z "${REQUIRE_COW:-}" ] || git cow doctor
if git cow doctor; then echo "# testing real clones"; else
  echo "# testing with full copies"; flag=--allow-copy
  fails "enable refuses without copy-on-write" git cow enable
  fails "add refuses without copy-on-write" git cow add ../x
fi
git cow enable $flag --exclude deps/skip \
  --base 'mkdir -p deps/skip && echo dep > deps/d && echo x > deps/skip/x && echo dirty >> a'

git config cow.autoRefresh false   # tested on its own below
git cow add -b new ../new
is "new tree is clean" "$(git -C ../new status --porcelain)" ""
is "new branch checked out" "$(git -C ../new branch --show-current)" new
is "ignored deps cloned" "$(cat ../new/deps/d)" dep
is "excluded path left out" "$(test -e ../new/deps/skip && echo yes || echo no)" no
is "symlink kept" "$(readlink ../new/link)" a
is "dotfile cloned" "$(cat ../new/.hidden)" hid

git cow add ../feat feat
is "existing branch is clean" "$(git -C ../feat status --porcelain)" ""
is "changed file is right" "$(cat ../feat/a)" changed
is "deleted file is gone" "$(test -e ../feat/b && echo yes || echo no)" no

echo edit > ../new/b
is "edits stay out of the seed" "$(cat .git/cow/base/b)" two
fails "rm refuses a dirty tree" git cow rm ../new
fails "branch already in use" git cow add ../dup feat
is "a failed add leaves nothing" "$(test -e ../dup && echo yes || echo no)" no

(cd ../feat && git cow add -b sub ../from-worktree)
is "add works from a linked worktree" "$(cat ../from-worktree/a)" changed

echo three > c; git add c; git commit -qm 3
is "list sees a stale seed" "$(git cow list | head -1)" "base layer: 1 commits behind main; run 'git cow refresh'"
git cow refresh
is "refresh updates the seed" "$(cat .git/cow/base/c)" three
is "list counts clones" "$(git cow list | grep -c '^cow ')" 3

printf '#!/bin/sh\necho "$3" > hook-ran\n' > .git/hooks/post-checkout; chmod +x .git/hooks/post-checkout
git cow add --detach ../hooked
is "post-checkout hook runs" "$(cat ../hooked/hook-ran)" 1
rm .git/hooks/post-checkout

fails "rm refuses the seed" git cow rm .git/cow/base
git cow rm ../feat
is "rm removes a tree" "$(test -e ../feat && echo yes || echo no)" no
git config cow.base false
fails "failed setup is reported" git cow refresh --force
git cow add -b still ../still
is "a failed refresh keeps the old seed" "$(cat ../still/deps/d)" dep
rm .git/cow/ready   # as if the first setup had failed
fails "a broken seed is not cloned" git cow add -b bad ../bad
git config cow.base 'mkdir -p deps && echo dep > deps/d'
git cow add healed
is "add repairs an unfinished seed" "$(cat ../repo-healed/deps/d)" dep
is "branch name picks the folder" "$(git -C ../repo-healed branch --show-current)" healed
git cow rm healed
is "rm takes a branch name" "$(test -e ../repo-healed && echo yes || echo no)" no

for l in main refresh; do mkdir .git/cow/$l.lock; sh -c 'echo $$' > .git/cow/$l.lock/pid; done
mkdir .git/cow/next .git/cow/old
git cow refresh --force
ok "recovers after a killed process"

# git-cow itself, not 'git cow': kill -9 on git would leave its child running.
git config cow.base 'sleep 5'
git-cow refresh --force >/dev/null 2>&1 & p=$!
sleep 1; kill -9 $p; wait $p 2>/dev/null || true
git config cow.base 'mkdir -p deps && echo dep > deps/d'
git cow refresh --force
ok "recovers after a refresh is killed outright"

chmod -R u+w .git/cow/base; rm -rf .git/cow/base
git cow add reseeded
is "rebuilds a deleted seed" "$(git -C ../repo-reseeded status --porcelain)" ""

git cow add par1 & p1=$!; git cow add par2 & p2=$!; git cow add par3 & p3=$!
wait $p1; wait $p2; wait $p3
is "parallel adds all work" "$(cat ../repo-par[123]/deps/d | wc -l | tr -d ' ')" 3

git config core.splitIndex true; git cow refresh --force; git cow add split
is "split index works" "$(git -C ../repo-split status --porcelain)" ""
git config --unset core.splitIndex

cp -R ../repo ../copied
orig=$(cat .git/worktrees/*/gitdir)
(cd ../copied && git cow add in-copy)
is "a copied repo uses its own seed" "$(git -C ../copied-in-copy rev-parse --path-format=absolute --git-common-dir)" "$tmp/copied/.git"
is "the original is untouched" "$(cat .git/worktrees/*/gitdir)" "$orig"
mv ../copied ../moved
(cd ../moved && git cow refresh --force && git cow add after-move)
is "a moved repo keeps working" "$(git -C ../moved-after-move status --porcelain)" ""

# --- when setup reruns
git config cow.base 'mkdir -p deps && echo run >> deps/runs'
git config cow.rebuildOn a
runs() { wc -l < .git/cow/base/deps/runs | tr -d ' '; }
git cow refresh; is "a new setup command runs" "$(runs)" 1
git cow refresh; is "nothing changed, no rerun" "$(runs)" 1
echo four > c; git commit -qam 4; git cow refresh
is "other files don't rerun setup" "$(runs) $(cat .git/cow/base/c)" "1 four"
echo five > a; git commit -qam 5; git cow refresh
is "a watched file reruns setup" "$(runs) $(cat .git/cow/base/a)" "2 five"
is "refreshes leave no strays" "$(git worktree list | grep -c '/cow/') $(ls -d .git/cow/next .git/cow/old 2>/dev/null)" "1 "

# --- background refresh
settle() { for _ in $(seq 100); do sleep 0.2; [ -e .git/cow/refresh.lock ] || break; done; }
git config --unset cow.autoRefresh
git config cow.base 'sleep 4; echo slow > deps/slow'
echo six > a; git commit -qam 6
start=$(date +%s); hint=$(git cow add quick1 2>&1); git cow add quick2; took=$(( $(date +%s) - start ))
is "add doesn't wait for setup" "$([ $took -lt 4 ] && echo yes || echo "$took s")" yes
is "add says when watched files differ" "$(echo "$hint" | grep -c "a differs from the base layer")" 1
is "stale seed still gives the right commit" "$(git -C ../repo-quick2 status --porcelain; cat ../repo-quick2/a)" six
settle; is "seed updated in the background" "$(cat .git/cow/base/a .git/cow/base/deps/slow | xargs)" "six slow"
git config cow.base 'echo tried >> ../tries; false'
git cow add quick3; settle; git cow add quick4; settle
is "a failing setup isn't retried each time" "$(wc -l < .git/cow/tries | tr -d ' ')" 1
is "list reports the failure" "$(git cow list | grep -c 'last refresh failed')" 1
is "add still works meanwhile" "$(cat ../repo-quick4/deps/slow)" slow
git config cow.autoRefresh false
git config cow.base 'mkdir -p deps && echo dep > deps/d'; git cow refresh
is "fixing setup clears the failure" "$(git cow list | grep -c 'last refresh failed' || true)" 0

# --- per-worktree hooks
git config cow.setup 'echo "$GIT_COW_SLOT $GIT_COW_BRANCH" > deps/slot; test -d "$GIT_COW_MAIN/.git"'
git config cow.teardown 'test "$PWD" = "$GIT_COW_PATH" && cat deps/slot >> "$GIT_COW_MAIN/.git/torn"'
git cow add h1 & p1=$!; git cow add h/2 & p2=$!; wait $p1; wait $p2
is "setup hook sees its branch" "$(cut -d' ' -f2 ../repo-h-2/deps/slot)" h/2
is "slots are unique" "$(cat .git/worktrees/*/cow-slot | sort | uniq -d)" ""
is "setup hook skips the seed" "$(test -e .git/cow/base/deps/slot && echo yes || echo no)" no
slot=$(cat ../repo-h1/deps/slot)
echo x > ../repo-h1/c
fails "rm refuses uncommitted changes" git cow rm h1
is "a refused rm runs no teardown" "$(test -e .git/torn && echo yes || echo no)" no
git -C ../repo-h1 checkout -q c
git cow rm h1
is "teardown runs before rm" "$(cat .git/torn)" "$slot"
is "rm removed the tree" "$(test -e ../repo-h1 && echo yes || echo no)" no
git cow add h3
is "a freed slot is reused" "$(cut -d' ' -f1 ../repo-h3/deps/slot)" "${slot%% *}"
git config cow.teardown false
fails "failed teardown stops rm" git cow rm h3
is "and keeps the tree" "$(test -e ../repo-h3/a && echo yes)" yes
git cow rm -f h3
is "rm -f removes it anyway" "$(test -e ../repo-h3 && echo yes || echo no)" no
git config cow.setup false
fails "failed setup is reported by add" git cow add h4
is "but keeps the worktree" "$(git -C ../repo-h4 branch --show-current)" h4
git config cow.setup 'echo again > deps/again'
git cow setup h4
is "setup can be rerun by branch" "$(cat ../repo-h4/deps/again)" again
(cd ../repo-h4 && git cow setup && git cow list >/dev/null)
ok "setup can be rerun from inside"
git config --unset cow.setup; git config --unset cow.teardown

git clone -q --bare . ../bare.git
(cd ../bare.git && git cow enable $flag && git cow add from-bare)
is "bare repos work" "$(cat ../bare-from-bare/a)" six
for _ in $(seq 50); do sleep 0.2; [ -e ../bare.git/cow/refresh.lock ] || break; done

GIT_COW_HOME=$tmp/home git cow clone . project $flag --base 'mkdir -p deps && echo dep > deps/d'
is "clone keeps local branches" "$(git -C ../home/project/main show feat:a)" changed
(cd ../home/project/main && git config cow.autoRefresh false && git cow add feature/x)
is "cloned repos group worktrees" "$(cat ../home/project/feature-x/deps/d)" dep
git config --add cow.exclude ../new
fails "unsafe exclude is rejected" git cow add -b unsafe ../unsafe
is "rejected add is cleaned up" "$(git branch --list unsafe; ls -d ../unsafe 2>/dev/null || true)" ""
is "nothing outside was deleted" "$(cat ../new/deps/d)" dep
git config --unset-all cow.exclude

if [ -z "$flag" ]; then
  used() { sync; df -Pk . | awk 'NR==2 { print $3 }'; }
  dd if=/dev/urandom of=.git/cow/base/deps/big bs=1048576 count=200 2>/dev/null
  before=$(used); git cow add -b big ../big; after=$(used)
  echo "# cloning a 200 MB file used $((after - before)) KB"
  is "clone shares disk space" "$([ $((after - before)) -lt 100000 ] && echo yes || echo no)" yes
  # Tracked files too: git must not write them again after the clone.
  dd if=/dev/urandom of=big-tracked bs=1048576 count=200 2>/dev/null
  git add big-tracked; git commit -qm big; git cow refresh >/dev/null 2>&1
  before=$(used); git cow add -b big-tracked ../big-tracked; after=$(used)
  echo "# cloning a 200 MB tracked file used $((after - before)) KB"
  is "tracked file shares disk space" "$([ $((after - before)) -lt 100000 ] && echo yes || echo no)" yes
fi

git cow disable
is "disable keeps worktrees" "$(cat ../new/deps/d)" dep
is "disable clears config" "$(git config --local --get-regexp '^cow\.' || true)" ""
echo "all $n checks passed"
