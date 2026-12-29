package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

// fsType names the filesystem holding dir, for example "btrfs".
func fsType(dir string) string {
	name, _ := capture(io.Discard, "stat", "-f", "-c", "%T", dir)
	return name
}

// canClone reports whether files can be cloned from src into dst, by trying it.
func canClone(src, dst string) bool {
	a := fmt.Sprintf("%s/.cow-probe.%d", src, os.Getpid())
	b := fmt.Sprintf("%s/.cow-probe-out.%d", dst, os.Getpid())
	defer os.Remove(a)
	defer os.Remove(b)
	if os.WriteFile(a, []byte("probe\n"), 0o644) != nil {
		return false
	}
	return exec.Command("cp", "--reflink=always", a, b).Run() == nil
}

// cloneEntry clones one file or folder into dir.
func cloneEntry(src, dir, name string, clone bool) error {
	args := []string{"-a"}
	if clone {
		args = append(args, "--reflink=always")
	}
	cmd := exec.Command("cp", append(args, src, dir+"/")...)
	cmd.Stderr = errOut
	return execute(cmd)
}

func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
