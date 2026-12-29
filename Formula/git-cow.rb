class GitCow < Formula
  desc "Copy-on-write git worktrees with dependencies already in place"
  homepage "https://github.com/lsl/git-cow"
  url "https://github.com/lsl/git-cow/archive/refs/tags/v0.1.0.tar.gz"
  sha256 "0000000000000000000000000000000000000000000000000000000000000000"
  license "MIT"
  head "https://github.com/lsl/git-cow.git", branch: "main"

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
