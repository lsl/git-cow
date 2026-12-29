package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
)

// execute runs a command and turns its failure into our exit status.
func execute(cmd *exec.Cmd) error {
	err := cmd.Run()
	if sig := interruption(); sig != nil {
		return sig
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if code := exit.ExitCode(); code > 0 {
			return exitCode(code)
		}
		return exitCode(1)
	}
	return err
}

// passThrough runs a command with our own input and output.
func passThrough(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, errOut
	return execute(cmd)
}

// capture returns a command's output without its trailing newlines.
func capture(stderr io.Writer, name string, args ...string) (string, error) {
	var out strings.Builder
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = &out, stderr
	err := execute(cmd)
	return strings.TrimRight(out.String(), "\n"), err
}

func git(args ...string) error { return passThrough("git", args...) }

func gitOutput(args ...string) (string, error) { return capture(errOut, "git", args...) }

// gitTry is for questions where "no" is a normal answer: nothing is printed.
func gitTry(args ...string) (string, bool) {
	out, err := capture(io.Discard, "git", args...)
	return out, err == nil
}

// cleanupGit ignores failures and interruption: it is how half-made work is
// removed on the way out.
func cleanupGit(args ...string) {
	_ = exec.Command("git", args...).Run()
}

// shell runs a hook in dir. Its output goes to stderr so that it never mixes
// with anything a script reads from git-cow.
func shell(dir, command string, env ...string) error {
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "PWD="+dir), env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, errOut, errOut
	return execute(cmd)
}

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
