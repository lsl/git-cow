package cow

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// namedPath is where 'add <branch>' puts a worktree: ~/cow/<repo>/<branch> for
// repos made by 'clone', otherwise <repo>-<branch> beside the repo.
func (c *cow) namedPath(branch string) (string, error) {
	name := strings.ReplaceAll(branch, "/", "-")
	parent := filepath.Dir(filepath.Dir(c.common))
	switch {
	case strings.Contains(c.common, "/.git/modules/"):
		return "", fail("in a submodule, pass a path: git cow add -b %s ../<folder>", branch)
	case strings.HasSuffix(c.common, "/.git"):
		if exists(filepath.Join(parent, ".git-cow-root")) {
			return filepath.Join(parent, name), nil
		}
		return strings.TrimSuffix(c.common, "/.git") + "-" + name, nil
	}
	return strings.TrimSuffix(c.common, ".git") + "-" + name, nil
}

// prepareBase builds the base layer on first use, or finishes one that was interrupted.
func (c *cow) prepareBase() error {
	if c.enabled() && exists(c.stateFile("ready")) {
		return nil
	}
	if err := c.lock("refresh"); err != nil {
		return err
	}
	if !c.enabled() {
		if err := c.enable(nil); err != nil {
			return err
		}
	} else if !exists(c.stateFile("ready")) {
		say("finishing an interrupted base layer")
		if err := c.refresh([]string{"--force"}); err != nil {
			return err
		}
	}
	c.unlock("refresh")
	return nil
}

func hasRef(ref string) bool {
	_, ok := gitTry("show-ref", "-q", "--verify", ref)
	return ok
}

func (c *cow) add(args []string) (err error) {
	if err := c.prepareBase(); err != nil {
		return err
	}
	if len(args) == 1 && !strings.HasPrefix(args[0], "-") && !strings.HasPrefix(args[0], ".") &&
		!strings.HasPrefix(args[0], "/") {
		branch := args[0]
		path, err := c.namedPath(branch)
		if err != nil {
			return err
		}
		switch {
		case hasRef("refs/heads/" + branch):
			args = []string{path, branch}
		case hasRef("refs/remotes/origin/" + branch):
			args = []string{"--track", "-b", branch, path, "origin/" + branch}
		default:
			args = []string{"--no-track", "-b", branch, path, c.cfg("cow.from")}
		}
	}

	var path, newBranch string
	var forGit []string
	for len(args) > 0 {
		switch arg := args[0]; arg {
		case "-b", "-B":
			if len(args) < 2 {
				return fail("%s needs a branch name", arg)
			}
			if arg == "-b" {
				newBranch = args[1]
			}
			forGit = append(forGit, arg, args[1])
			args = args[2:]
		case "-d", "--detach", "-f", "--force", "--track", "--no-track", "--guess-remote", "--no-guess-remote":
			forGit = append(forGit, arg)
			args = args[1:]
		default:
			if strings.HasPrefix(arg, "-") {
				return fail("add: unsupported option: %s", arg)
			}
			if path == "" {
				path = arg
			}
			forGit = append(forGit, arg)
			args = args[1:]
		}
	}
	if path == "" {
		return fail("usage: git cow add [-b <branch>] <path> [<commit-ish>]")
	}

	if err := c.lock("main"); err != nil {
		return err
	}
	if err := git(append([]string{"worktree", "add", "-q", "--no-checkout"}, forGit...)...); err != nil {
		return err
	}
	dst, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if dst, err = filepath.EvalSymlinks(dst); err != nil {
		return err
	}
	complete := false
	defer func() {
		if complete {
			return
		}
		cleanupGit("--git-dir="+c.common, "worktree", "remove", "--force", dst)
		if newBranch != "" {
			cleanupGit("--git-dir="+c.common, "branch", "-q", "-D", newBranch)
		}
		say("failed; removed the incomplete worktree")
	}()

	cloned, err := c.fill(dst)
	if err != nil {
		return err
	}
	complete = true

	baseHead, err := gitOutput("-C", c.base, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	head, err := gitOutput("-C", dst, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	changed := strings.Join(c.watchedChanges(baseHead, head), " ")
	c.unlock("main")

	// 'worktree add --no-checkout' skips this hook; a normal add runs it.
	zeros := strings.Repeat("0", len(head))
	if git("-C", dst, "hook", "run", "--ignore-missing", "post-checkout", "--", zeros, head, "1") != nil {
		warn("post-checkout hook failed")
	}
	if cloned {
		say("cloned to %s", dst)
	} else {
		say("copied to %s", dst)
	}
	if base := c.cfg("cow.base"); changed != "" && base != "" {
		say("%s differs from the base layer here; to update this worktree, run in it: %s", changed, base)
	}
	c.autoRefresh()
	if err := c.runHook("setup", dst); err != nil {
		if sig := interruption(); sig != nil {
			return sig
		}
		return fail("the setup hook failed; the worktree is kept. Fix it, then run: git cow setup %s", dst)
	}
	return nil
}

// resetClone makes a cloned tree match its HEAD, writing only the files that
// differ from the base layer. A clone has its original's contents, size and
// modification time but a new inode and change time, which git by default takes
// to mean changed: it would write every file again, and none would share space.
func resetClone(tree string) error {
	return git("-C", tree, "-c", "core.checkStat=minimal", "-c", "core.trustctime=false", "reset", "-q", "--hard")
}

// fill turns a worktree with no checkout into a clean clone of the base layer.
func (c *cow) fill(dst string) (cloned bool, err error) {
	if cloned, err = c.cloneTree(dst); err != nil {
		return cloned, err
	}
	// os.Root keeps the removal inside the worktree, even through a symlink.
	root, err := os.OpenRoot(dst)
	if err != nil {
		return cloned, err
	}
	defer root.Close()
	for _, x := range c.cfgAll("cow.exclude") {
		if err := checkExclude(x); err != nil { // the setting may have been edited by hand
			return cloned, err
		}
		if err := root.RemoveAll(filepath.Clean(x)); err != nil {
			return cloned, err
		}
	}
	if err := resetClone(dst); err != nil {
		return cloned, err
	}
	marker, err := gitPath(dst, "cow-clone")
	if err != nil {
		return cloned, err
	}
	if err := writeLine(marker, ""); err != nil {
		return cloned, err
	}
	slot, err := gitPath(dst, "cow-slot")
	if err != nil {
		return cloned, err
	}
	return cloned, writeLine(slot, c.freeSlot())
}

// freeSlot is the lowest number no other worktree of this repo is using.
func (c *cow) freeSlot() string {
	used := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(c.common, "worktrees", "*", "cow-slot"))
	for _, f := range files {
		used[readLine(f)] = true
	}
	n := 1
	for used[strconv.Itoa(n)] {
		n++
	}
	return strconv.Itoa(n)
}

// runHook runs the setup or teardown hook in a worktree.
func (c *cow) runHook(kind, tree string) error {
	command := c.cfg("cow." + kind)
	if command == "" {
		return nil
	}
	slotFile, err := gitPath(tree, "cow-slot")
	if err != nil {
		return err
	}
	main := strings.TrimSuffix(c.common, "/.git")
	say("running the %s hook: %s", kind, command)
	branch, _ := gitTry("-C", tree, "symbolic-ref", "-q", "--short", "HEAD")
	return shell(tree, command,
		"GIT_COW_SLOT="+readLine(slotFile), "GIT_COW_PATH="+tree,
		"GIT_COW_MAIN="+main, "GIT_COW_BRANCH="+branch)
}

// findTree returns the worktree on that branch, or at that path.
func (c *cow) findTree(name string) (string, error) {
	if !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "/") {
		out, err := gitOutput("worktree", "list", "--porcelain")
		if err != nil {
			return "", err
		}
		path := ""
		for _, line := range lines(out) {
			if p, ok := strings.CutPrefix(line, "worktree "); ok {
				path = p
			} else if line == "branch refs/heads/"+name {
				return path, nil
			}
		}
		if named, err := c.namedPath(name); err == nil && exists(filepath.Join(named, ".git")) {
			return named, nil
		}
	}
	if info, err := os.Stat(name); err != nil || !info.IsDir() {
		return "", fail("no worktree for '%s'", name)
	}
	top, err := capture(io.Discard, "git", "-C", name, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fail("not a worktree: %s", name)
	}
	return top, nil
}

func isClone(tree string) bool {
	marker, err := gitPath(tree, "cow-clone")
	return err == nil && exists(marker)
}

func (c *cow) manualHook(kind string, args []string) error {
	if len(args) > 1 {
		return fail("usage: git cow %s [<branch|path>]", kind)
	}
	if c.cfg("cow."+kind) == "" {
		return fail("no %s hook; add one with: git config cow.%s '<cmd>'", kind, kind)
	}
	name := "."
	if len(args) == 1 && args[0] != "" {
		name = args[0]
	}
	tree, err := c.findTree(name)
	if err != nil {
		return err
	}
	if !isClone(tree) {
		return fail("%s wasn't created by git cow", tree)
	}
	if err := c.runHook(kind, tree); err != nil {
		return fail("the %s hook failed", kind)
	}
	return nil
}

func (c *cow) list([]string) error {
	if c.enabled() {
		from := c.cfg("cow.from")
		head, err := gitOutput("-C", c.base, "rev-parse", "HEAD")
		if err != nil {
			return err
		}
		behind, err := gitOutput("rev-list", "--count", head+".."+from)
		if err != nil {
			return err
		}
		switch {
		case !exists(c.stateFile("ready")):
			fmt.Println("base layer: incomplete; run 'git cow refresh'")
		case behind == "0":
			fmt.Println("base layer: current with " + from)
		default:
			fmt.Printf("base layer: %s commits behind %s; run 'git cow refresh'\n", behind, from)
		}
		if lockBusy(c.lockPath("refresh")) {
			fmt.Println("base layer: refreshing now")
		} else if exists(c.stateFile("refresh-failed")) {
			fmt.Println("base layer: last refresh failed; see " + c.stateFile("refresh.log"))
		}
	} else {
		fmt.Println("base layer: not enabled")
	}
	out, err := gitOutput("worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	for _, line := range lines(out) {
		path, ok := strings.CutPrefix(line, "worktree ")
		if !ok || path == c.base || path == c.next {
			continue
		}
		kind := "plain"
		if !exists(path) {
			kind = "missing"
		} else if isClone(path) {
			kind = "cow"
		}
		branch, ok := gitTry("-C", path, "symbolic-ref", "-q", "--short", "HEAD")
		if !ok {
			branch = "(detached)"
		}
		fmt.Printf("%-8s %-24s %s\n", kind, branch, path)
	}
	return nil
}

func (c *cow) remove(args []string) error {
	var force, trees []string
	for _, a := range args {
		switch {
		case a == "-f" || a == "--force":
			force = append(force, "-f")
		case strings.HasPrefix(a, "-"):
			return fail("rm: unknown option: %s", a)
		default:
			trees = append(trees, a)
		}
	}
	if len(trees) == 0 {
		return fail("usage: git cow rm [-f] <branch|path>")
	}
	gitRemove := func(tree string) error {
		return git(append(append([]string{"worktree", "remove"}, force...), tree)...)
	}
	for _, a := range trees {
		tree, err := c.findTree(a)
		if err != nil {
			// Already deleted by hand: nothing to tear down, just let git forget it.
			if !exists(a) {
				if err := gitRemove(a); err != nil {
					return err
				}
				continue
			}
			return err
		}
		if tree == c.base {
			return fail("that is the base layer; use 'git cow disable'")
		}
		if exists(tree) && isClone(tree) {
			// Check what git would refuse first, so a refusal leaves services running.
			if len(force) == 0 {
				dirty, err := gitOutput("-C", tree, "status", "--porcelain")
				if err != nil {
					return err
				}
				if dirty != "" {
					return fail("%s has uncommitted changes; commit them, or use -f to discard them", tree)
				}
				locked, err := gitPath(tree, "locked")
				if err != nil {
					return err
				}
				if exists(locked) {
					return fail("%s is locked; run 'git worktree unlock %s' first", tree, tree)
				}
			}
			if err := c.runHook("teardown", tree); err != nil {
				if sig := interruption(); sig != nil {
					return sig
				}
				if len(force) == 0 {
					return fail("the teardown hook failed, so %s is kept; fix it, or use -f to remove it anyway", tree)
				}
				warn("the teardown hook failed; removing anyway")
			}
		}
		if err := gitRemove(tree); err != nil {
			return err
		}
	}
	return nil
}

func (c *cow) disable([]string) error {
	if !exists(c.state) && c.cfg("cow.from") == "" {
		return fail("not enabled here")
	}
	if err := c.lock("refresh"); err != nil {
		return err
	}
	if err := c.lock("main"); err != nil {
		return err
	}
	if err := c.dropNext(); err != nil {
		return err
	}
	if exists(filepath.Join(c.base, ".git")) {
		if err := git("worktree", "remove", "--force", "--force", c.base); err != nil {
			return err
		}
	}
	// There is no section to remove if it was deleted by hand.
	gitTry("config", "--local", "--remove-section", "cow")
	if err := zap(c.state); err != nil {
		return err
	}
	say("disabled; existing worktrees are untouched")
	return nil
}

func (c *cow) doctor() error {
	if _, ok := gitTry("rev-parse", "--git-dir"); !ok {
		if err := os.MkdirAll(c.homeDir, 0o755); err != nil {
			return err
		}
		if canClone(c.homeDir, c.homeDir) {
			fmt.Println(c.homeDir + ": ready")
			return nil
		}
		fmt.Println(c.homeDir + ": no copy-on-write yet; 'git cow init' sets it up")
		if !isMac {
			if _, err := findTool("mkfs.btrfs"); err != nil {
				return err
			}
		}
		return exitCode(1)
	}
	if err := c.openRepo(); err != nil {
		return err
	}
	gitVersion, err := gitOutput("version")
	if err != nil {
		return err
	}
	if fields := strings.Fields(gitVersion); len(fields) > 2 {
		gitVersion = fields[2]
	}
	fmt.Println("git-cow:    " + version)
	fmt.Println("git:        " + gitVersion)
	fmt.Println("filesystem: " + fsType(c.common))
	clones := canClone(c.common, c.common)
	if clones {
		fmt.Println("cloning:    supported")
	} else {
		fmt.Println("cloning:    not supported")
	}
	if c.enabled() {
		fmt.Println("repo:       enabled")
	} else {
		fmt.Println("repo:       not enabled")
	}
	if !clones {
		return exitCode(1)
	}
	return nil
}
