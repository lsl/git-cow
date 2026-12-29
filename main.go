// git-cow makes copy-on-write git worktrees.
package main

import "github.com/lsl/git-cow/internal/cow"

// version is overwritten by the Homebrew formula at build time.
var version = "0.1.1"

func main() { cow.Main(version) }
