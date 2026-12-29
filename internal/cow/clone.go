package cow

import (
	"os"
	"path/filepath"
	"syscall"
)

func device(path string) (uint64, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(s.Dev), true
}

func sameDevice(a, b string) bool {
	da, ok1 := device(a)
	db, ok2 := device(b)
	return ok1 && ok2 && da == db
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

// cloneTree fills an empty worktree from the base layer, ready for git to rewrite only
// the files that differ. It reports false if it had to make full copies.
func (c *cow) cloneTree(dst string) (cloned bool, err error) {
	cloned = canClone(c.state, dst)
	if !cloned {
		warn("%s can't share space with the repo, so this is a full copy", dst)
	}
	entries, err := os.ReadDir(c.base)
	if err != nil {
		return cloned, err
	}
	for _, e := range entries {
		// .git identifies the worktree, so the new tree keeps its own.
		if e.Name() == ".git" {
			continue
		}
		if err := cloneEntry(filepath.Join(c.base, e.Name()), dst, e.Name(), cloned); err != nil {
			return cloned, err
		}
	}
	from, err := gitPath(c.base, "index")
	if err != nil {
		return cloned, err
	}
	to, err := gitPath(dst, "index")
	if err != nil {
		return cloned, err
	}
	if err := copyFile(from, to); err != nil {
		return cloned, err
	}
	// core.splitIndex keeps part of the index in files beside it.
	baseDir, err := gitOutput("-C", c.base, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return cloned, err
	}
	dstDir, err := gitOutput("-C", dst, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return cloned, err
	}
	shared, _ := filepath.Glob(filepath.Join(baseDir, "sharedindex.*"))
	for _, path := range shared {
		if err := copyFile(path, filepath.Join(dstDir, filepath.Base(path))); err != nil {
			return cloned, err
		}
	}
	return cloned, nil
}
