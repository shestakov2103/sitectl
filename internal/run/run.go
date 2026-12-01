// Package run starts external commands (docker, useradd, apt-get, ...). Everything sitectl runs goes through
// a Runner, so tests can record and answer the commands instead of touching the machine.
package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Cmd is one command.
type Cmd struct {
	Name  string
	Args  []string
	Stdin io.Reader
	// Stdout, when set, gets the standard output instead of the returned string (large dumps are streamed).
	Stdout io.Writer
	// Stderr, when set, gets the standard error as it comes instead of keeping it for the error (docker logs).
	Stderr io.Writer
	// Env is added to the environment of sitectl.
	Env []string
}

func (c Cmd) String() string {
	return strings.TrimSpace(c.Name + " " + strings.Join(c.Args, " "))
}

// Runner runs commands and returns their standard output.
type Runner interface {
	Run(ctx context.Context, c Cmd) (string, error)
}

// Error is a failed command with the end of its output, so the reason is visible to the user.
type Error struct {
	Cmd    string
	Err    error
	Output string
}

func (e *Error) Error() string {
	out := strings.TrimSpace(e.Output)
	if out == "" {
		return fmt.Sprintf("%s: %v", e.Cmd, e.Err)
	}
	return fmt.Sprintf("%s: %v\n%s", e.Cmd, e.Err, tail(out, 20))
}

func (e *Error) Unwrap() error { return e.Err }

// Exec runs commands on this machine.
type Exec struct{}

func (Exec) Run(ctx context.Context, c Cmd) (string, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Stdin = c.Stdin
	if len(c.Env) > 0 {
		cmd.Env = append(os.Environ(), c.Env...)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	if c.Stdout != nil {
		cmd.Stdout = c.Stdout
	}
	cmd.Stderr = &stderr
	if c.Stderr != nil {
		cmd.Stderr = c.Stderr
	}

	if err := cmd.Run(); err != nil {
		return stdout.String(), &Error{Cmd: c.String(), Err: err, Output: stderr.String() + stdout.String()}
	}
	return stdout.String(), nil
}

// ExitCode returns the exit code of a failed command, or -1.
func ExitCode(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// Output returns the output kept in a command error, "" for other errors.
func Output(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Output
	}
	return ""
}

func tail(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
