package cli

import (
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/run"
)

// gitEnv is a site whose repository answers ls-remote only after `denied` attempts (the key is added meanwhile).
func gitEnv(t *testing.T, denied int, tty bool) (*env, *int) {
	t.Helper()
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")

	calls := 0
	e.sim.Hook = func(c run.Cmd) (string, error, bool) {
		if !strings.Contains(c.String(), " git ls-remote ") {
			return "", nil, false
		}
		calls++
		if calls <= denied {
			return "", &run.Error{Cmd: "docker run", Err: errExit, Output: "git@github.com: Permission denied (publickey).\n"}, true
		}
		return "3f2a1c9\trefs/heads/main\n", nil, true
	}
	orig := interactive
	interactive = func() bool { return tty }
	t.Cleanup(func() { interactive = orig })
	return e, &calls
}

var errExit = &exitError{}

type exitError struct{}

func (*exitError) Error() string { return "exit status 128" }

func TestGitConnectWithoutAccess(t *testing.T) {
	e, _ := gitEnv(t, 100, false)
	out, err := e.sitectl("", "git", "connect", "stim", "git@github.com:owner/stim.git")
	if err == nil || !strings.Contains(err.Error(), "Permission denied") || !strings.Contains(err.Error(), "sitectl deploy stim") {
		t.Errorf("want the reason and the next step: %v", err)
	}
	if !strings.Contains(out, "ssh-ed25519 ") || !strings.Contains(out, "только на чтение") {
		t.Errorf("the deploy key must be shown:\n%s", out)
	}
	if key := e.must("git", "key", "stim"); !strings.HasPrefix(key, "ssh-ed25519 ") || !strings.Contains(out, strings.TrimSpace(key)) {
		t.Errorf("git key: %q", key)
	}
	out, err = e.sitectl("", "git", "status", "stim")
	if err == nil || !hasLine(out, "Коммит", "ещё не получены") || !hasLine(out, "Доступ", "Permission denied") ||
		!hasLine(out, "Deploy key", "ssh-ed25519") {
		t.Errorf("status without access: %v\n%s", err, out)
	}
}

func TestGitConnectWaitsForKey(t *testing.T) {
	e, calls := gitEnv(t, 2, true)
	out, err := e.sitectl("\n\n", "git", "connect", "stim", "git@github.com:owner/stim.git", "--branch", "main")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if *calls != 3 || strings.Count(out, "нажмите Enter") != 2 || !strings.Contains(out, "Доступ к репозиторию есть") {
		t.Errorf("calls %d:\n%s", *calls, out)
	}
	if out := e.must("git", "status", "stim"); !hasLine(out, "Доступ", "есть") || !hasLine(out, "Ветка", "main") {
		t.Errorf("status:\n%s", out)
	}
	e.must("git", "disconnect", "stim")
	if _, err := e.sitectl("", "git", "key", "stim"); err == nil {
		t.Error("the key must be gone after disconnect")
	}
	if _, err := e.sitectl("", "deploy", "stim"); err == nil || !strings.Contains(err.Error(), "git connect") {
		t.Errorf("deploy without a repository: %v", err)
	}
}

func TestGitConnectHTTPS(t *testing.T) {
	e, _ := gitEnv(t, 0, false)
	out := e.must("git", "connect", "stim", "https://github.com/owner/stim.git")
	if strings.Contains(out, "Deploy key") || !strings.Contains(out, "sitectl deploy stim") {
		t.Errorf("https connect:\n%s", out)
	}
}

func TestDeployFlags(t *testing.T) {
	e, _ := gitEnv(t, 0, false)
	e.must("git", "connect", "stim", "https://github.com/owner/stim.git")
	if _, err := e.sitectl("", "deploy", "stim", "--discard", "--stash-branch"); err == nil {
		t.Error("--discard with --stash-branch accepted")
	}
	if _, err := e.sitectl("", "git", "connect", "stim", "ext::sh -c id"); err == nil {
		t.Error("a bad address accepted")
	}
}
