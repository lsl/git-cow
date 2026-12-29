package cow

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func (c *cow) runBase(tree string) error {
	if command := c.cfg("cow.base"); command != "" {
		say("running the base hook: %s", command)
		if err := shell(tree, command); err != nil {
			return err
		}
	}
	// Setup may rewrite tracked files such as lockfiles. Clones must start clean.
	return git("-C", tree, "reset", "-q", "--hard")
}

func (c *cow) enable(args []string) error {
	var from, base, setup, teardown string
	var allow bool
	var excludes, rebuild []string
	for len(args) > 0 {
		switch flag := args[0]; flag {
		case "--from", "--base", "--setup", "--teardown", "--exclude", "--rebuild-on":
			if len(args) < 2 {
				return fail("%s needs a value", flag)
			}
			value := args[1]
			switch flag {
			case "--from":
				from = value
			case "--base":
				base = value
			case "--setup":
				setup = value
			case "--teardown":
				teardown = value
			case "--rebuild-on":
				rebuild = append(rebuild, value)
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

	if from == "" {
		from = c.cfg("cow.from")
	}
	if from == "" {
		var ok bool
		if from, ok = gitTry("symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); !ok {
			if from, ok = gitTry("symbolic-ref", "-q", "--short", "HEAD"); !ok {
				return fail("no default branch found; pass --from <ref>")
			}
		}
	}
	if _, ok := gitTry("rev-parse", "-q", "--verify", from+"^{commit}"); !ok {
		return fail("no such commit: %s", from)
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

	say("creating the base layer from %s", from)
	// -f -f also replaces a base layer that was deleted by hand.
	if err := git("worktree", "add", "-q", "-f", "-f", "--detach", c.base, from); err != nil {
		return err
	}
	if err := git("worktree", "lock", "--reason", "git-cow base layer", c.base); err != nil {
		return err
	}
	settings := [][]string{{"cow.from", from}}
	for _, s := range [][]string{{"cow.base", base}, {"cow.setup", setup}, {"cow.teardown", teardown}} {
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
	for _, e := range rebuild {
		settings = append(settings, []string{"--add", "cow.rebuildOn", e})
	}
	for _, s := range settings {
		if err := git(append([]string{"config", "--local"}, s...)...); err != nil {
			return err
		}
	}
	if err := c.runBase(c.base); err != nil {
		if sig := interruption(); sig != nil {
			return sig
		}
		return fail("the base hook failed; fix it, then run 'git cow refresh'")
	}
	if err := writeLine(c.stateFile("base-ran"), c.cfg("cow.base")); err != nil {
		return err
	}
	if err := writeLine(c.stateFile("ready"), ""); err != nil {
		return err
	}
	say("enabled. Create a worktree with: git cow add <branch>")
	return nil
}

// autoRefresh brings the base layer up to date for next time, without making this
// 'add' wait.
func (c *cow) autoRefresh() {
	if c.cfg("cow.autoRefresh") == "false" {
		return
	}
	if exists(c.stateFile("refresh-failed")) {
		warn("the last background refresh failed, so new worktrees use an older base layer; see %s",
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

// baseNeeded reports whether the base hook has to run to take the base layer from
// commit old to commit new.
func (c *cow) baseNeeded(old, new string) bool {
	if !exists(c.stateFile("ready")) || readLine(c.stateFile("base-ran")) != c.cfg("cow.base") {
		return true
	}
	if old == new {
		return false
	}
	return len(c.cfgAll("cow.rebuildOn")) == 0 || len(c.watchedChanges(old, new)) > 0
}

// watchedChanges lists the --rebuild-on files that differ between two commits.
func (c *cow) watchedChanges(old, new string) []string {
	paths := c.cfgAll("cow.rebuildOn")
	if len(paths) == 0 {
		return nil
	}
	out, _ := gitOutput(append([]string{"-C", c.base, "diff", "--name-only", old, new, "--"}, paths...)...)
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
	if err := c.needBase(); err != nil {
		return err
	}
	from := c.cfg("cow.from")
	if remote, _, found := strings.Cut(from, "/"); found {
		remotes, _ := gitOutput("remote")
		for _, r := range lines(remotes) {
			if r == remote && git("fetch", "-q", remote) != nil {
				warn("fetch failed; using the last known %s", from)
			}
		}
	}
	old, err := gitOutput("-C", c.base, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	new, err := gitOutput("rev-parse", "--verify", from+"^{commit}")
	if err != nil {
		return err
	}
	setup := true
	if !force && !c.baseNeeded(old, new) {
		setup = false
		if old == new {
			_ = os.Remove(c.stateFile("refresh-failed"))
			say("base layer is already current")
			return nil
		}
	}
	attempt := new + " " + c.cfg("cow.base")
	// Don't repeat a failure on every 'add'; wait for something to change.
	if auto && readLine(c.stateFile("refresh-failed")) == attempt {
		say("skipped: the base hook already failed for this commit; fix it and run 'git cow refresh'")
		return nil
	}

	// Build the replacement beside the current base layer, which stays usable throughout.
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
	if err := git("worktree", "lock", "--reason", "git-cow base layer", c.next); err != nil {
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
		if err := c.runBase(c.next); err != nil {
			if sig := interruption(); sig != nil {
				return sig
			}
			if err := writeLine(c.stateFile("refresh-failed"), attempt); err != nil {
				return err
			}
			if exists(c.stateFile("ready")) {
				return fail("the base hook failed; keeping the previous base layer")
			}
			return fail("the base hook failed; fix it, then run 'git cow refresh'")
		}
	} else {
		say("base hook skipped: none of its files changed")
	}

	if err := c.lock("main"); err != nil {
		return err
	}
	if err := os.Rename(c.base, oldDir); err != nil {
		return err
	}
	if err := os.Rename(c.next, c.base); err != nil {
		return err
	}
	if err := c.healBase(); err != nil {
		return err
	}
	swapped = true
	if err := writeLine(c.stateFile("ready"), ""); err != nil {
		return err
	}
	c.unlock("main")
	if err := writeLine(c.stateFile("base-ran"), c.cfg("cow.base")); err != nil {
		return err
	}
	_ = os.Remove(c.stateFile("refresh-failed"))
	if _, id := baseLink(oldDir); id != "" && id != "." {
		if err := os.RemoveAll(filepath.Join(c.common, "worktrees", id)); err != nil {
			return err
		}
	}
	if err := zap(oldDir); err != nil {
		return err
	}
	short, _ := gitOutput("rev-parse", "--short", new)
	say("base layer is now at %s", short)
	return nil
}
