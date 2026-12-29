package cow

// The store: repos in ~/cow, on a Btrfs image where the disk can't clone files.

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const mountOpts = "loop,noatime,nosuid,nodev,compress=zstd,discard=async"

const isMac = runtime.GOOS == "darwin"

// findTool resolves a system tool before it is handed to sudo, which ignores
// the caller's PATH.
func findTool(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	for _, dir := range []string{"/usr/sbin", "/sbin"} {
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return path, nil
		}
	}
	return "", fail("%s is missing; install btrfs-progs with your package manager", name)
}

func asRoot(name string, args ...string) error {
	path, err := findTool(name)
	if err != nil {
		return err
	}
	return passThrough("sudo", append([]string{path}, args...)...)
}

// sudoWrite writes text to a root-owned file through tee.
func sudoWrite(path, text string, extra ...string) error {
	tee, err := findTool("tee")
	if err != nil {
		return err
	}
	cmd := exec.Command("sudo", append(append([]string{tee}, extra...), path)...)
	cmd.Stdin, cmd.Stderr = strings.NewReader(text), errOut
	return execute(cmd)
}

func (c *cow) storeMounted() bool {
	info, err := os.Stat(c.homeDir)
	// Joined by hand: filepath.Join would resolve ".." without looking.
	return err == nil && info.IsDir() && !sameDevice(c.homeDir, c.homeDir+"/..")
}

func fstabPath(path string) string { return strings.ReplaceAll(path, " ", `\040`) }

// makeHome creates the store's folder and replaces homeDir with its real path.
func (c *cow) makeHome() error {
	if err := os.MkdirAll(c.homeDir, 0o755); err != nil {
		return err
	}
	abs, err := filepath.Abs(c.homeDir)
	if err != nil {
		return err
	}
	c.homeDir, err = filepath.EvalSymlinks(abs)
	return err
}

// inFstab reports whether fstab mounts the image, and returns its other lines.
func (c *cow) inFstab() (found bool, rest []string) {
	data, _ := os.ReadFile(c.fstab)
	for _, line := range lines(strings.TrimRight(string(data), "\n")) {
		if strings.Contains(line, fstabPath(c.image)+" ") {
			found = true
		} else {
			rest = append(rest, line)
		}
	}
	return found, rest
}

var validSize = regexp.MustCompile(`^[1-9][0-9]*[gG]$`)

func (c *cow) initStore(args []string) error {
	size := ""
	for len(args) > 0 {
		if args[0] != "--size" {
			return fail("init: unknown argument: %s", args[0])
		}
		if len(args) < 2 {
			return fail("--size needs a value")
		}
		size, args = args[1], args[2:]
	}
	if err := c.makeHome(); err != nil {
		return err
	}
	if c.storeMounted() {
		say("the store is already mounted at %s", c.homeDir)
		return nil
	}
	if !exists(c.image) {
		if isMac || canClone(c.homeDir, c.homeDir) {
			if !canClone(c.homeDir, c.homeDir) {
				return fail("%s must be on an APFS disk", c.homeDir)
			}
			say("nothing to do: this disk already supports copy-on-write")
			return nil
		}
		if err := c.createImage(size); err != nil {
			return err
		}
	}
	if err := asRoot("mount", "-t", "btrfs", "-o", mountOpts, c.image, c.homeDir); err != nil {
		return err
	}
	if err := asRoot("chown", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), c.homeDir); err != nil {
		return err
	}
	if found, _ := c.inFstab(); !found {
		line := fmt.Sprintf("%s %s btrfs %s,nofail 0 0\n", fstabPath(c.image), fstabPath(c.homeDir), mountOpts)
		if err := sudoWrite(c.fstab, line, "-a"); err != nil {
			return err
		}
		say("added the store to %s so it mounts at boot", c.fstab)
	}
	say("the store is ready at %s", c.homeDir)
	return nil
}

func (c *cow) createImage(size string) error {
	if entries, err := os.ReadDir(c.homeDir); err != nil || len(entries) > 0 {
		return fail("%s must be empty", c.homeDir)
	}
	dir := filepath.Dir(c.image)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// The image is sparse. Capping it at today's free space keeps it honest.
	if size == "" {
		var s syscall.Statfs_t
		if err := syscall.Statfs(dir, &s); err != nil {
			return err
		}
		size = strconv.FormatUint(uint64(s.Bavail)*uint64(s.Bsize)>>30, 10) + "g"
	}
	gigs, err := strconv.ParseInt(strings.TrimRight(size, "gG"), 10, 64)
	if !validSize.MatchString(size) || err != nil {
		return fail("invalid size: %s (for example 100g)", size)
	}
	say("creating a Btrfs store of up to %s at %s (uses sudo)", size, c.homeDir)
	mkfs, err := findTool("mkfs.btrfs")
	if err != nil {
		return err
	}
	// Built under another name, so a failure never leaves a half-made store.
	partial := c.image + ".new"
	defer os.Remove(partial)
	f, err := os.Create(partial)
	if err != nil {
		return err
	}
	err = f.Truncate(gigs << 30)
	f.Close()
	if err != nil {
		return err
	}
	if err := passThrough(mkfs, "-q", "-L", "git-cow", partial); err != nil {
		return err
	}
	return os.Rename(partial, c.image)
}

func (c *cow) deinit(args []string) error {
	if !exists(c.image) {
		return fail("there is no store to remove")
	}
	if len(args) == 0 || args[0] != "--yes" {
		if !isTerminal(os.Stdin) {
			return fail("pass --yes to confirm")
		}
		if c.storeMounted() {
			entries, err := os.ReadDir(c.homeDir)
			if err != nil {
				return err
			}
			for _, e := range entries {
				fmt.Fprintln(errOut, e.Name())
			}
		}
		fmt.Fprintf(errOut, "Permanently delete every repo in %s? Type 'delete': ", c.homeDir)
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(answer) != "delete" {
			return fail("cancelled")
		}
	}
	if err := os.Chdir("/"); err != nil {
		return err
	}
	if c.storeMounted() {
		// Let background refreshes finish; they'd keep the store busy.
		locks, _ := filepath.Glob(filepath.Join(c.homeDir, "*/main/.git/cow/refresh.lock"))
		for said := false; len(locks) > 0; {
			if !lockBusy(locks[0]) {
				locks = locks[1:]
				continue
			}
			if !said {
				say("waiting for a background refresh to finish")
				said = true
			}
			if err := interruption(); err != nil {
				return err
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err := asRoot("umount", c.homeDir); err != nil {
			return fail("the store is in use; close the programs using it and retry")
		}
	}
	if found, rest := c.inFstab(); found {
		if err := sudoWrite(c.fstab, strings.Join(rest, "\n")+"\n"); err != nil {
			return err
		}
	}
	if err := os.Remove(c.image); err != nil {
		return err
	}
	_ = syscall.Rmdir(c.homeDir)
	say("removed the store")
	return nil
}

func (c *cow) clone(args []string) error {
	var src, name string
	var opts []string
	copies := false
	for len(args) > 0 {
		switch a := args[0]; a {
		case "--base", "--setup", "--teardown", "--from", "--exclude", "--rebuild-on":
			if len(args) < 2 {
				return fail("%s needs a value", a)
			}
			opts = append(opts, a, args[1])
			args = args[2:]
		case "--allow-copy":
			copies = true
			opts = append(opts, a)
			args = args[1:]
		default:
			switch {
			case strings.HasPrefix(a, "-"):
				return fail("clone: unknown option: %s", a)
			case src == "":
				src = a
			case name == "":
				name = a
			default:
				return fail("clone: too many arguments")
			}
			args = args[1:]
		}
	}
	if src == "" {
		return fail("usage: git cow clone <url|path> [<name>]")
	}
	local := false
	if info, err := os.Stat(src); err == nil && info.IsDir() {
		abs, err := filepath.Abs(src)
		if err != nil {
			return err
		}
		if src, err = filepath.EvalSymlinks(abs); err != nil {
			return err
		}
		local = true
	}
	if name == "" {
		name = strings.TrimSuffix(strings.TrimSuffix(src, "/"), "/.git")
		name = strings.TrimSuffix(name[strings.LastIndexAny(name, "/:")+1:], ".git")
	}
	if name == "" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "-") || strings.Contains(name, "/") {
		return fail("can't use '%s' as a folder name; pass a name after the source", name)
	}

	if exists(c.image) && !c.storeMounted() {
		if err := c.initStore(nil); err != nil {
			return err
		}
	}
	if err := c.makeHome(); err != nil {
		return err
	}
	if !copies && !canClone(c.homeDir, c.homeDir) {
		if err := c.initStore(nil); err != nil {
			return err
		}
	}

	root := filepath.Join(c.homeDir, name)
	if exists(root) {
		return fail("%s already exists; pass another name", root)
	}
	main := filepath.Join(root, "main")
	if err := c.fetchInto(src, local, root, main); err != nil {
		return err
	}
	if err := os.Chdir(main); err != nil {
		return err
	}
	if err := c.openRepo(); err != nil {
		return err
	}
	if err := c.enable(opts); err != nil {
		return err
	}
	say("ready: %s", main)
	return nil
}

// fetchInto clones src to main, removing root again if that fails.
func (c *cow) fetchInto(src string, local bool, root, main string) (err error) {
	if err := os.Mkdir(root, 0o755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = zap(root)
		}
	}()
	if err := writeLine(filepath.Join(root, ".git-cow-root"), ""); err != nil {
		return err
	}
	if err := git("clone", "-q", "--", src, main); err != nil {
		return err
	}
	if !local {
		return nil
	}
	// Keep every local branch, and point origin at the real remote.
	if err := git("-C", main, "fetch", "-q", "--update-head-ok", "origin", "refs/heads/*:refs/heads/*"); err != nil {
		return err
	}
	url, _ := gitTry("-C", src, "config", "--get", "remote.origin.url")
	if url == "" {
		return nil
	}
	if err := git("-C", main, "remote", "remove", "origin"); err != nil {
		return err
	}
	if err := git("-C", main, "remote", "add", "origin", url); err != nil {
		return err
	}
	if git("-C", main, "fetch", "-q", "origin") != nil {
		warn("couldn't reach %s; run 'git fetch' when it's available", url)
		return nil
	}
	gitTry("-C", main, "remote", "set-head", "origin", "--auto")
	return nil
}
