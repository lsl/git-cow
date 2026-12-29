#!/usr/bin/env bash
# release.sh <version>: test, tag, push, then point the formula at the tag.
# The formula is in lsl/homebrew-tap, checked out beside this repo (or at $TAP).
# This repo has to be public, or the release tarball can't be downloaded.
# v1 only: a v2 gets its own directory, formula and release script.
set -euo pipefail
cd "$(dirname "$0")"
v=${1:?usage: ./release.sh <version>}
case $v in 0.*|1.*) ;; *) echo "this releases v1; $v is not a v1 version" >&2; exit 1 ;; esac
tap=${TAP:-../homebrew-tap}
[ -f "$tap/Formula/git-cow.rb" ] || { echo "no formula in $tap; clone lsl/homebrew-tap there" >&2; exit 1; }
[ -z "$(git -C "$tap" status --porcelain)" ] || { echo "commit your changes in $tap first" >&2; exit 1; }
owner=$(git remote get-url origin | sed -E 's#^.*github\.com[:/]([^/]+)/.*$#\1#')
go build -C v1/git-cow
[ -z "$(git status --porcelain)" ] || { echo "commit your changes first" >&2; exit 1; }
[ "$(v1/git-cow/git-cow version)" = "git-cow $v" ] || { echo "set version = \"$v\" in v1/git-cow/main.go first" >&2; exit 1; }
v1/git-cow/test.sh
git tag "v$v"
git push origin HEAD "v$v"
url=https://github.com/$owner/git-cow/archive/refs/tags/v$v.tar.gz
tarball=$(mktemp)
trap 'rm -f "$tarball"' EXIT
curl -fsSL --retry 5 --retry-all-errors "$url" -o "$tarball"
sha=$( (shasum -a 256 "$tarball" 2>/dev/null || sha256sum "$tarball") | cut -d' ' -f1)
sed -i.bak -E "s#^  url .*#  url \"$url\"#; s#^  sha256 .*#  sha256 \"$sha\"#" "$tap/Formula/git-cow.rb"
rm -f "$tap/Formula/git-cow.rb.bak"
git -C "$tap" commit -qm "git-cow v$v" Formula/git-cow.rb
git -C "$tap" push origin HEAD
echo "Released. Install with: brew install $owner/tap/git-cow"
