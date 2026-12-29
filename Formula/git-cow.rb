class GitCow < Formula
  desc "Copy-on-write git worktrees with dependencies already in place"
  homepage "https://github.com/OWNER/homebrew-git-cow"
  url "https://github.com/OWNER/homebrew-git-cow/archive/refs/tags/v0.1.0.tar.gz"
  sha256 "0000000000000000000000000000000000000000000000000000000000000000"
  license "MIT"

  on_linux do
    depends_on "btrfs-progs"
  end

  def install
    bin.install "git-cow"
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
