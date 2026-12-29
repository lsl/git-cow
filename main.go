// git-cow makes copy-on-write git worktrees that are ready to work in.
package main

import "github.com/lsl/git-cow/internal/cow"

// version is overwritten by the Homebrew formula at build time.
var version = "0.1.0"

func main() { cow.Main(version) }
