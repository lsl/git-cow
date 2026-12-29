package main

import (
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

// fsType names the filesystem holding dir, for example "apfs".
func fsType(dir string) string {
	var s unix.Statfs_t
	if unix.Statfs(dir, &s) != nil {
		return ""
	}
	return unix.ByteSliceToString(s.Fstypename[:])
}

// canClone reports whether files can be cloned from src into dst. 'cp -c' may
// silently fall back to a full copy, so this checks the filesystem.
func canClone(src, dst string) bool {
	return sameDevice(src, dst) && fsType(src) == "apfs"
}

// cloneEntry clones one file or folder into dir. clonefile(2) does a whole
// folder such as node_modules in a single call; cp covers what it refuses.
func cloneEntry(src, dir, name string, clone bool) error {
	flags := "-RpP"
	if clone {
		if unix.Clonefile(src, dir+"/"+name, unix.CLONE_NOFOLLOW) == nil {
			return nil
		}
		flags = "-cRpP"
	}
	// The system cp by path: GNU versions on PATH take other flags.
	cmd := exec.Command("/bin/cp", flags, src, dir+"/")
	cmd.Stderr = errOut
	return execute(cmd)
}

func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}
