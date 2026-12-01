// Package app holds what sitectl does: set up the server, add, apply, start, stop and remove sites. The command
// line and the TUI only call it. It works through adapters (docker, system users), so it runs in tests on any
// machine with Docker.
package app

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/system"
)

// App is sitectl on one server.
type App struct {
	Layout registry.Layout
	Docker *docker.Client
	Users  system.Users
	// MySQL is the shared database server; nil means the real one in its container.
	MySQL MySQL
	// Out gets the progress messages for the user.
	Out io.Writer
	// Actor is who runs the action, for the journal ("root", "stim via gate").
	Actor string
	// ReadyTimeout is how long a started site container may take to become healthy.
	ReadyTimeout time.Duration
	// Now is the clock, for tests.
	Now func() time.Time
	// CheckSMTP logs in to an SMTP server before its settings are saved; nil is the real check.
	CheckSMTP MailCheck
	// Sys runs programs of the host for the state of the server (fail2ban, apt); nil runs them for real.
	Sys run.Runner
}

func (a *App) say(format string, args ...any) {
	if a.Out != nil {
		fmt.Fprintf(a.Out, format+"\n", args...)
	}
}

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *App) readyTimeout() time.Duration {
	if a.ReadyTimeout > 0 {
		return a.ReadyTimeout
	}
	return 90 * time.Second
}

// Config reads the server config.
func (a *App) Config() (*registry.Config, error) {
	return registry.LoadConfig(a.Layout)
}

// journal appends a line to /var/log/sitectl.log. A journal that can not be written does not stop the action.
func (a *App) journal(action, format string, args ...any) {
	actor := a.Actor
	if actor == "" {
		actor = "root"
	}
	line := fmt.Sprintf("%s %s %s: %s\n", a.now().Format(time.RFC3339), actor, action, fmt.Sprintf(format, args...))

	if err := os.MkdirAll(filepath.Dir(a.Layout.LogFile), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(a.Layout.LogFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

// chown sets the owner of a path when sitectl runs as root; without root (tests, trying it out) owners stay.
func chown(path string, uid, gid int) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Chown(path, uid, gid)
}

// mkdir creates a folder with the given mode and owner; an existing folder gets them too.
func mkdir(path string, mode os.FileMode, uid, gid int) error {
	if err := os.MkdirAll(path, mode); err != nil {
		return err
	}
	if err := os.Chmod(path, mode); err != nil {
		return err
	}
	return chown(path, uid, gid)
}

// writeFile writes a file atomically with the given mode and owner.
func writeFile(path string, data []byte, mode os.FileMode, uid, gid int) error {
	if err := registry.WriteFileAtomic(path, data, mode); err != nil {
		return err
	}
	return chown(path, uid, gid)
}

// changed reports whether a file differs from data (a missing file differs).
func changed(path string, data []byte) bool {
	old, err := os.ReadFile(path)
	return err != nil || string(old) != string(data)
}

const passwordChars = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// NewPassword returns a random password of n letters and digits (no look-alike characters).
func NewPassword(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system has no randomness, nothing can be done safely
	}
	var s strings.Builder
	for _, c := range b {
		// 256 is not a multiple of len(passwordChars): the tiny bias does not matter for 24+ characters
		s.WriteByte(passwordChars[int(c)%len(passwordChars)])
	}
	return s.String()
}

// ErrNotInitialized means the server stack is missing: sitectl init was not run.
var ErrNotInitialized = fmt.Errorf("сервер не подготовлен: sitectl init")

func ctxOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// marshalSite writes a site as YAML, to run it through ParseSite (defaults and checks) before it is saved.
func marshalSite(s *registry.Site) ([]byte, error) {
	return yaml.Marshal(s)
}

// errorOutput is the output kept in a failed command.
func errorOutput(err error) string {
	return run.Output(err)
}

// Files is "1 файл", "3 файла", "11 файлов".
func Files(n int) string {
	return fmt.Sprintf("%d %s", n, plural(n, "файл", "файла", "файлов"))
}

// plural picks the Russian form for n: one (1, 21), few (2–4, 22–24), many (0, 5–20, 25…).
func plural(n int, one, few, many string) string {
	n %= 100
	switch {
	case n >= 11 && n <= 14:
		return many
	case n%10 == 1:
		return one
	case n%10 >= 2 && n%10 <= 4:
		return few
	}
	return many
}
