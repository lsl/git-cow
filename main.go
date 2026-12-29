// git-cow makes copy-on-write git worktrees.
package main

import "github.com/lsl/git-cow/internal/cow"

// version is set by the Homebrew formula, which builds from a tarball with no git
// history to read it from. Every other build works it out.
var version string

func main() { cow.Main(version) }
