#!/usr/bin/env bash
# release.sh <version>: test, tag, push, then point the formula at the tag.
set -euo pipefail
cd "$(dirname "$0")"
v=${1:?usage: ./release.sh <version>}
owner=$(git remote get-url origin | sed -E 's#^.*github\.com[:/]([^/]+)/.*$#\1#')
go build -o git-cow .
[ -z "$(git status --porcelain)" ] || { echo "commit your changes first" >&2; exit 1; }
[ "$(./git-cow version)" = "git-cow $v" ] || { echo "set version = \"$v\" in main.go first" >&2; exit 1; }
./test.sh
git tag "v$v"
git push origin HEAD "v$v"
url=https://github.com/$owner/git-cow/archive/refs/tags/v$v.tar.gz
tarball=$(mktemp)
trap 'rm -f "$tarball"' EXIT
curl -fsSL --retry 5 --retry-all-errors "$url" -o "$tarball"
sha=$( (shasum -a 256 "$tarball" 2>/dev/null || sha256sum "$tarball") | cut -d' ' -f1)
sed -i.bak -E "s#^  url .*#  url \"$url\"#; s#^  sha256 .*#  sha256 \"$sha\"#" Formula/git-cow.rb
rm -f Formula/git-cow.rb.bak
git commit -qam "Release v$v"
git push origin HEAD
echo "Released. Install with: brew tap $owner/git-cow https://github.com/$owner/git-cow && brew install $owner/git-cow/git-cow"
