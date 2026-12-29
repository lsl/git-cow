package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func (c *cow) runSeed(tree string) error {
	if command := c.cfg("cow.seed"); command != "" {
		say("running the seed hook: %s", command)
		if err := shell(tree, command); err != nil {
			return err
		}
	}
	// Setup may rewrite tracked files such as lockfiles. Clones must start clean.
	return git("-C", tree, "reset", "-q", "--hard")
}

func (c *cow) enable(args []string) error {
	var base, seed, setup, teardown string
	var allow bool
	var excludes, rerun []string
	for len(args) > 0 {
		switch flag := args[0]; flag {
		case "--base", "--seed", "--setup", "--teardown", "--exclude", "--rerun-on":
			if len(args) < 2 {
				return fail("%s needs a value", flag)
			}
			value := args[1]
			switch flag {
			case "--base":
				base = value
			case "--seed":
				seed = value
			case "--setup":
				setup = value
			case "--teardown":
				teardown = value
			case "--rerun-on":
				rerun = append(rerun, value)
			case "--exclude":
				if err := checkExclude(value); err != nil {
					return err
				}
				excludes = append(excludes, value)
			}
			args = args[2:]
		case "--allow-copy":
			allow = true
			args = args[1:]
		default:
			return fail("enable: unknown argument: %s", flag)
		}
	}
	if c.enabled() {
		return fail("already enabled; run 'git cow disable' first to change it")
	}

	if base == "" {
		base = c.cfg("cow.base")
	}
	if base == "" {
		var ok bool
		if base, ok = gitTry("symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); !ok {
			if base, ok = gitTry("symbolic-ref", "-q", "--short", "HEAD"); !ok {
				return fail("no default branch found; pass --base <ref>")
			}
		}
	}
	if _, ok := gitTry("rev-parse", "-q", "--verify", base+"^{commit}"); !ok {
		return fail("no such commit: %s", base)
	}

	if err := c.lock("refresh"); err != nil {
		return err
	}
	if err := c.dropNext(); err != nil {
		return err
	}
	_ = os.Remove(c.stateFile("ready"))
	if !canClone(c.state, c.state) {
		if !allow && c.cfg("cow.allowCopy") != "true" {
			return fail("this disk (%s) has no copy-on-write.\nRun 'git cow clone %s' to set up a disk that does and copy this repo there.",
				fsType(c.state), filepath.Dir(c.common))
		}
		warn("copy-on-write unavailable; worktrees will be full copies")
	}

	say("creating the seed from %s", base)
	// -f -f also replaces a seed that was deleted by hand.
	if err := git("worktree", "add", "-q", "-f", "-f", "--detach", c.seed, base); err != nil {
		return err
	}
	if err := git("worktree", "lock", "--reason", "git-cow seed", c.seed); err != nil {
		return err
	}
	settings := [][]string{{"cow.base", base}}
	for _, s := range [][]string{{"cow.seed", seed}, {"cow.setup", setup}, {"cow.teardown", teardown}} {
		if s[1] != "" {
			settings = append(settings, s)
		}
	}
	if allow {
		settings = append(settings, []string{"cow.allowCopy", "true"})
	}
	for _, e := range excludes {
		settings = append(settings, []string{"--add", "cow.exclude", e})
	}
	for _, e := range rerun {
		settings = append(settings, []string{"--add", "cow.rerunOn", e})
	}
	for _, s := range settings {
		if err := git(append([]string{"config", "--local"}, s...)...); err != nil {
			return err
		}
	}
	if err := c.runSeed(c.seed); err != nil {
		if sig := interruption(); sig != nil {
			return sig
		}
		return fail("the seed hook failed; fix it, then run 'git cow refresh'")
	}
	if err := writeLine(c.stateFile("seed-ran"), c.cfg("cow.seed")); err != nil {
		return err
	}
	if err := writeLine(c.stateFile("ready"), ""); err != nil {
		return err
	}
	say("enabled. Create a worktree with: git cow add <branch>")
	return nil
}

// autoRefresh brings the seed up to date for next time, without making this
// 'add' wait.
func (c *cow) autoRefresh() {
	if c.cfg("cow.autoRefresh") == "false" {
		return
	}
	if exists(c.stateFile("refresh-failed")) {
		warn("the last background refresh failed, so new worktrees use an older seed; see %s",
			c.stateFile("refresh.log"))
	}
	cmd := exec.Command("nice", c.self, "refresh", "--auto")
	cmd.Dir = c.common
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	ssh, _ := gitTry("config", "core.sshCommand")
	if os.Getenv("GIT_SSH_COMMAND") == "" && ssh == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -oBatchMode=yes") // never ask for a passphrase
	}
	// Its own session, so it keeps going if the terminal closes.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		warn("couldn't start the background refresh: %v", err)
		return
	}
	_ = cmd.Process.Release()
}

// seedNeeded reports whether the seed hook has to run to take the seed from
// commit old to commit new.
func (c *cow) seedNeeded(old, new string) bool {
	if !exists(c.stateFile("ready")) || readLine(c.stateFile("seed-ran")) != c.cfg("cow.seed") {
		return true
	}
	if old == new {
		return false
	}
	return len(c.cfgAll("cow.rerunOn")) == 0 || len(c.watchedChanges(old, new)) > 0
}

// watchedChanges lists the --rerun-on files that differ between two commits.
func (c *cow) watchedChanges(old, new string) []string {
	paths := c.cfgAll("cow.rerunOn")
	if len(paths) == 0 {
		return nil
	}
	out, _ := gitOutput(append([]string{"-C", c.seed, "diff", "--name-only", old, new, "--"}, paths...)...)
	return lines(out)
}

func (c *cow) refresh(args []string) (err error) {
	var force, auto bool
	if len(args) > 0 {
		switch args[0] {
		case "":
		case "-f", "--force":
			force = true
		case "--auto":
			auto = true
		default:
			return fail("refresh: unknown argument: %s", args[0])
		}
	}
	if auto {
		if held, err := c.takeLock("refresh", false); !held {
			return err
		}
		log, err := os.Create(c.stateFile("refresh.log"))
		if err != nil {
			return err
		}
		errOut = log
	} else if err := c.lock("refresh"); err != nil {
		return err
	}
	if err := c.needSeed(); err != nil {
		return err
	}
	base := c.cfg("cow.base")
	if remote, _, found := strings.Cut(base, "/"); found {
		remotes, _ := gitOutput("remote")
		for _, r := range lines(remotes) {
			if r == remote && git("fetch", "-q", remote) != nil {
				warn("fetch failed; using the last known %s", base)
			}
		}
	}
	old, err := gitOutput("-C", c.seed, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	new, err := gitOutput("rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		return err
	}
	setup := true
	if !force && !c.seedNeeded(old, new) {
		setup = false
		if old == new {
			_ = os.Remove(c.stateFile("refresh-failed"))
			say("seed is already current")
			return nil
		}
	}
	attempt := new + " " + c.cfg("cow.seed")
	// Don't repeat a failure on every 'add'; wait for something to change.
	if auto && readLine(c.stateFile("refresh-failed")) == attempt {
		say("skipped: the seed hook already failed for this commit; fix it and run 'git cow refresh'")
		return nil
	}

	// Build the replacement beside the current seed, which stays usable throughout.
	if err := c.dropNext(); err != nil {
		return err
	}
	oldDir := c.stateFile("old")
	if exists(oldDir) {
		if err := zap(oldDir); err != nil {
			return err
		}
	}
	swapped := false
	defer func() {
		if !swapped {
			_ = c.dropNext()
		}
	}()
	if err := git("worktree", "add", "-q", "-f", "-f", "--no-checkout", "--detach", c.next, new); err != nil {
		return err
	}
	if err := git("worktree", "lock", "--reason", "git-cow seed", c.next); err != nil {
		return err
	}
	if _, err := c.cloneTree(c.next); err != nil {
		return err
	}
	if err := git("-C", c.next, "reset", "-q", "--hard"); err != nil {
		return err
	}
	if setup {
		// Keeps ignored files such as node_modules.
		if err := git("-C", c.next, "clean", "-qfd"); err != nil {
			return err
		}
		if err := c.runSeed(c.next); err != nil {
			if sig := interruption(); sig != nil {
				return sig
			}
			if err := writeLine(c.stateFile("refresh-failed"), attempt); err != nil {
				return err
			}
			if exists(c.stateFile("ready")) {
				return fail("the seed hook failed; keeping the previous seed")
			}
			return fail("the seed hook failed; fix it, then run 'git cow refresh'")
		}
	} else {
		say("seed hook skipped: none of its files changed")
	}

	if err := c.lock("main"); err != nil {
		return err
	}
	if err := os.Rename(c.seed, oldDir); err != nil {
		return err
	}
	if err := os.Rename(c.next, c.seed); err != nil {
		return err
	}
	if err := c.healSeed(); err != nil {
		return err
	}
	swapped = true
	if err := writeLine(c.stateFile("ready"), ""); err != nil {
		return err
	}
	c.unlock("main")
	if err := writeLine(c.stateFile("seed-ran"), c.cfg("cow.seed")); err != nil {
		return err
	}
	_ = os.Remove(c.stateFile("refresh-failed"))
	if _, id := seedLink(oldDir); id != "" && id != "." {
		if err := os.RemoveAll(filepath.Join(c.common, "worktrees", id)); err != nil {
			return err
		}
	}
	if err := zap(oldDir); err != nil {
		return err
	}
	short, _ := gitOutput("rev-parse", "--short", new)
	say("seed is now at %s", short)
	return nil
}
