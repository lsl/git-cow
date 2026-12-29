package cow

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Two locks. 'refresh' is held while a new base layer is built, which can be slow.
// 'main' is held only while cloning the base layer or swapping in a new one.
// When both are needed, take 'refresh' first.
//
// Each is a kernel lock on a file, so it is released however its owner dies.
// The owner removes the file when it is done, so that the file's presence still
// means "busy" to anything watching from a shell.

func (c *cow) lockPath(name string) string { return filepath.Join(c.state, name+".lock") }

// tryFlock locks path without waiting. It returns a nil file if another process
// holds it.
func tryFlock(path string) (*os.File, error) {
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return nil, err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err != nil {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, nil
			}
			return nil, err
		}
		// The previous owner may have removed the file between our open and our
		// lock. A lock on a file nobody can see excludes nobody, so start again.
		ours, err1 := f.Stat()
		there, err2 := os.Stat(path)
		if err1 == nil && err2 == nil && os.SameFile(ours, there) {
			return f, nil
		}
		f.Close()
	}
}

// clearScriptLock removes the directory lock left by the shell script version of
// git-cow, if its owner is gone. Unlink and rmdir both refuse to touch a lock
// file, so this can never remove a lock that is held now.
func clearScriptLock(path string) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return
	}
	data, _ := os.ReadFile(filepath.Join(path, "pid"))
	if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && syscall.Kill(pid, 0) == nil {
		return
	}
	_ = syscall.Unlink(filepath.Join(path, "pid"))
	_ = syscall.Rmdir(path)
}

// takeLock waits for a lock. With wait false it gives up at once and reports
// false if someone else has it.
func (c *cow) takeLock(name string, wait bool) (bool, error) {
	if c.held[name] != nil {
		return true, nil
	}
	path := c.lockPath(name)
	deadline := time.Now().Add(time.Hour)
	for said := false; ; {
		if err := os.MkdirAll(c.state, 0o755); err != nil {
			return false, err
		}
		clearScriptLock(path)
		f, err := tryFlock(path)
		// 'disable' in another process can remove the directory under us.
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.EISDIR) {
			return false, err
		}
		if f != nil {
			c.held[name] = f
			return true, nil
		}
		if !wait {
			return false, nil
		}
		if !said {
			say("waiting for another git-cow process")
			said = true
		}
		if time.Now().After(deadline) {
			return false, fail("gave up waiting for %s", path)
		}
		if err := interruption(); err != nil {
			return false, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (c *cow) lock(name string) error {
	_, err := c.takeLock(name, true)
	return err
}

func (c *cow) unlock(name string) {
	f := c.held[name]
	if f == nil {
		return
	}
	// Remove before closing: once closed, the file may be someone else's.
	_ = os.Remove(c.lockPath(name))
	f.Close()
	delete(c.held, name)
}

func (c *cow) unlockAll() {
	c.unlock("main")
	c.unlock("refresh")
}

// lockBusy reports whether another process holds the lock at path. A file left
// by a killed process is not busy.
func lockBusy(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	f, err := tryFlock(path)
	if err != nil {
		return false
	}
	if f == nil {
		return true
	}
	_ = os.Remove(path)
	f.Close()
	return false
}
