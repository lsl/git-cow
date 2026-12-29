package cow

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func (c *cow) openRepo() error {
	common, ok := gitTry("rev-parse", "--path-format=absolute", "--git-common-dir")
	if !ok {
		return fail("not in a git repository (git 2.36 or newer is required)")
	}
	// Hooks and aliases can export these, which would misdirect 'git -C'.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_PREFIX"} {
		os.Unsetenv(name)
	}
	c.common = common
	c.state = filepath.Join(common, "cow")
	c.base = filepath.Join(c.state, "base")
	c.next = filepath.Join(c.state, "next")
	return c.healBase()
}

func (c *cow) stateFile(name string) string { return filepath.Join(c.state, name) }

func (c *cow) cfg(key string) string {
	v, _ := gitTry("--git-dir="+c.common, "config", "--local", "--get", key)
	return v
}

func (c *cow) cfgAll(key string) []string {
	v, _ := gitTry("--git-dir="+c.common, "config", "--local", "--get-all", key)
	var all []string
	for _, line := range lines(v) {
		if line != "" {
			all = append(all, line)
		}
	}
	return all
}

func gitPath(tree, name string) (string, error) {
	return gitOutput("-C", tree, "rev-parse", "--path-format=absolute", "--git-path", name)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// readLine returns a small state file's contents, or "" if it isn't there.
func readLine(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimRight(string(data), "\n")
}

func writeLine(path, text string) error {
	if text != "" {
		text += "\n"
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

func (c *cow) enabled() bool {
	return c.cfg("cow.from") != "" && exists(filepath.Join(c.base, ".git"))
}

func (c *cow) needBase() error {
	if !c.enabled() {
		return fail("not enabled here; run 'git cow enable' first")
	}
	return nil
}

func checkExclude(path string) error {
	wrapped := "/" + path + "/"
	if strings.HasPrefix(wrapped, "//") || strings.Contains(wrapped, "/../") || strings.Contains(wrapped, "/./") {
		return fail("excluded paths must be inside the repo: %s", path)
	}
	return nil
}

// zap removes a tree. Some tools write read-only folders (Go's module cache,
// for one), so it makes them writable and tries again.
func zap(path string) error {
	if os.RemoveAll(path) == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			if info, err := d.Info(); err == nil {
				_ = os.Chmod(p, info.Mode().Perm()|0o200)
			}
		}
		return nil
	})
	return os.RemoveAll(path)
}

func (c *cow) dropNext() error {
	cleanupGit("--git-dir="+c.common, "worktree", "remove", "-f", "-f", c.next)
	if exists(c.next) {
		return zap(c.next)
	}
	return nil
}

// baseLink reads which of the repository's worktree records a base layer points at.
func baseLink(tree string) (link, id string) {
	link = strings.TrimPrefix(readLine(filepath.Join(tree, ".git")), "gitdir: ")
	return link, filepath.Base(link)
}

// healBase fixes the base layer's two-way link after the repository has been moved or
// copied, which would otherwise leave it pointing at the old location.
func (c *cow) healBase() error {
	dotGit := filepath.Join(c.base, ".git")
	if info, err := os.Stat(dotGit); err != nil || info.IsDir() {
		return nil
	}
	link, id := baseLink(c.base)
	record := filepath.Join(c.common, "worktrees", id)
	if info, err := os.Stat(record); err != nil || !info.IsDir() {
		return nil
	}
	if link == record && readLine(filepath.Join(record, "gitdir")) == dotGit {
		return nil
	}
	if err := writeLine(dotGit, "gitdir: "+record); err != nil {
		return err
	}
	return writeLine(filepath.Join(record, "gitdir"), dotGit)
}
