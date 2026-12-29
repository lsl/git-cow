// Package cow is git-cow: it keeps one ready-to-use "base layer" worktree per
// repository and makes new
// worktrees as copy-on-write clones of it, so they start with whatever was
// installed there.
package cow

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

var version string

// usage is the short list of commands, printed after a mistyped one. guide follows
// it on bare 'git cow' and says how to use git-cow well, so that an agent needs
// nothing else. Both are read in a terminal, so they are plain text.
var (
	//go:embed usage.txt
	usage string
	//go:embed guide.txt
	guide string
)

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
	if version == "" {
		version = buildVersion()
	}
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
		fmt.Print(usage + "\n" + guide)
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
