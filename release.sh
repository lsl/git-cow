#!/usr/bin/env bash
# release.sh <version>: test, tag, push, then point the formula at the tag.
# The formula is written here, in full, into a fresh clone of the owner's
# homebrew-tap; no other formula there is touched.
# This repo has to be public, or the release tarball can't be downloaded.
set -euo pipefail
cd "$(dirname "$0")"
v=${1:?usage: ./release.sh <version>}
owner=$(git remote get-url origin | sed -E 's#^.*github\.com[:/]([^/]+)/.*$#\1#')
go build -o git-cow .
[ -z "$(git status --porcelain)" ] || { echo "commit your changes first" >&2; exit 1; }
[ "$(./git-cow version)" = "git-cow $v" ] || { echo "set version = \"$v\" in main.go first" >&2; exit 1; }

work=$(mktemp -d)
# git's object files are read-only, so make them writable rather than force rm.
trap 'chmod -R u+w "$work"; rm -r "$work"' EXIT
# Cloned before anything is tagged, so that no access to the tap stops the release early.
tap=$work/tap
git clone -q "git@github.com:$owner/homebrew-tap" "$tap"
# An empty tap has no branch yet.
git -C "$tap" rev-parse -q --verify HEAD >/dev/null || git -C "$tap" symbolic-ref HEAD refs/heads/main

./test.sh
git tag "v$v"
git push origin HEAD "v$v"
url=https://github.com/$owner/git-cow/archive/refs/tags/v$v.tar.gz
curl -fsSL --retry 5 --retry-all-errors "$url" -o "$work/tarball"
sha=$( (shasum -a 256 "$work/tarball" 2>/dev/null || sha256sum "$work/tarball") | cut -d' ' -f1)

mkdir -p "$tap/Formula"
cat > "$tap/Formula/git-cow.rb" <<EOF
class GitCow < Formula
  desc "Copy-on-write git worktrees that start with your dependencies installed"
  homepage "https://github.com/$owner/git-cow"
  url "$url"
  sha256 "$sha"
  license "MIT"
  head "https://github.com/$owner/git-cow.git", branch: "main"

  depends_on "go" => :build

  on_linux do
    depends_on "btrfs-progs"
  end

  def install
    system "go", "build", *std_go_args(ldflags: "-s -w -X main.version=#{version}")
    man1.install "git-cow.1"
  end

  test do
    assert_match version.to_s, shell_output("git cow version")
    system "git", "init", "-q", "repo"
    cd "repo" do
      assert_match "not enabled", shell_output("git cow list")
    end
  end
end
EOF
git -C "$tap" add Formula/git-cow.rb
git -C "$tap" commit -qm "git-cow v$v"
git -C "$tap" push -q origin HEAD
echo "Released. Install with: brew install $owner/tap/git-cow"
