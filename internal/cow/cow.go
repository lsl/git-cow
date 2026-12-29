// Package cow is git-cow: it keeps one ready-to-use "base layer" worktree per
// repository and makes new
// worktrees as copy-on-write clones of it, so they start with dependencies
// already installed.
package cow

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

var version string

const usage = `usage: git cow <command>

  add <branch>        Create a worktree for a new or existing branch
  add [-b <branch>] <path> [<commit-ish>]
                      The same, with 'git worktree add' arguments
                      (start a lone path with ./ ../ or /)
  list                Show worktrees and whether the base layer is current
  rm [-f] <branch|path>
                      Run its teardown hook, then remove it
  setup [<branch|path>]
  teardown [<branch|path>]
                      Run that hook by hand (default: the current worktree)
  refresh [--force]   Update the base layer now ('add' does it in the background)

  enable [options]    Turn on for this repo and build the base layer worktree
      --base <cmd>        hook: run once in the base layer (install, build); every
                          worktree starts with the result
      --rebuild-on <path> rebuild the base layer only if this file changed
                          (repeatable; default: whenever --from moves)
      --setup <cmd>       hook: run in each new worktree (ports, containers)
      --teardown <cmd>    hook: run in a worktree before it is removed
      --from <ref>        what the base layer tracks (default: the default branch)
      --exclude <path>    leave out of new worktrees (repeatable)
      --allow-copy        make full copies if the disk can't share space
  disable             Remove the base layer and settings; your worktrees stay
  clone <url|path> [<name>] [enable options]
                      Clone into ~/cow/<name>/main and enable it there
  doctor              Check whether this machine and repo can use it
  version             Print the version

Linux on ext4 only ('clone' runs init for you):
  init [--size <n>g]  Create a Btrfs store at ~/cow, mounted at every boot
  deinit              Permanently delete the store and every repo in it
`

// errOut takes every message and hook output. A background refresh points it at
// its log file.
var errOut io.Writer = os.Stderr

// exitCode ends the program with a status and no message of our own, because
// whatever failed has already printed one.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func say(format string, a ...any) { fmt.Fprintf(errOut, "git-cow: "+format+"\n", a...) }

func warn(format string, a ...any) { say("warning: "+format, a...) }

func fail(format string, a ...any) error { return fmt.Errorf(format, a...) }

// interrupted holds Ctrl-C or TERM until the current subprocess returns, so the
// error path can remove half-made worktrees before the program exits.
var interrupted = make(chan os.Signal, 1)

var caught os.Signal

func interruption() error {
	if caught == nil {
		select {
		case caught = <-interrupted:
		default:
			return nil
		}
	}
	if caught == syscall.SIGTERM {
		return exitCode(143)
	}
	return exitCode(130)
}

// Main runs git-cow with the process arguments and exits on failure.
func Main(v string) {
	version = v
	signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM)
	err := run(os.Args[1:])
	if sig := interruption(); sig != nil {
		err = sig
	}
	if err == nil {
		return
	}
	var code exitCode
	if errors.As(err, &code) {
		os.Exit(int(code))
	}
	fmt.Fprintf(errOut, "git-cow: %v\n", err)
	os.Exit(1)
}

func run(args []string) error {
	cmd := "help"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	c := newCow()
	defer c.unlockAll()

	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "--version":
		fmt.Println("git-cow " + version)
		return nil
	case "init":
		return c.initStore(args)
	case "deinit":
		return c.deinit(args)
	case "clone":
		return c.clone(args)
	case "doctor":
		return c.doctor()
	}

	commands := map[string]func([]string) error{
		"enable":   c.enable,
		"disable":  c.disable,
		"add":      c.add,
		"list":     c.list,
		"refresh":  c.refresh,
		"rm":       c.remove,
		"remove":   c.remove,
		"setup":    func(a []string) error { return c.manualHook("setup", a) },
		"teardown": func(a []string) error { return c.manualHook("teardown", a) },
	}
	command, ok := commands[cmd]
	if !ok {
		fmt.Fprint(errOut, usage)
		return fail("unknown command: %s", cmd)
	}
	if err := c.openRepo(); err != nil {
		return err
	}
	return command(args)
}

// cow is one invocation: where the store lives and, once openRepo has run, the
// repository it is working on.
type cow struct {
	self    string // this binary, for the background refresh
	homeDir string // repos made by 'git cow clone'
	// Linux without a copy-on-write disk: a Btrfs image, mounted at homeDir.
	image string
	fstab string

	common string // the repository's shared .git directory
	state  string
	base   string
	next   string // the replacement base layer, while it is being built

	held map[string]*os.File
}

func newCow() *cow {
	home, _ := os.UserHomeDir()
	env := func(name, fallback string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return fallback
	}
	self, err := os.Executable()
	if err != nil {
		self = "git-cow"
	}
	return &cow{
		self:    self,
		homeDir: env("GIT_COW_HOME", filepath.Join(home, "cow")),
		image: env("GIT_COW_IMAGE", filepath.Join(
			env("XDG_DATA_HOME", filepath.Join(home, ".local/share")), "git-cow/store.img")),
		fstab: env("GIT_COW_FSTAB", "/etc/fstab"),
		held:  map[string]*os.File{},
	}
}
