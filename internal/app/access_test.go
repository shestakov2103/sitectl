package app

import (
	"os"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/docker/dockertest"
	"github.com/shestakov2103/sitectl/internal/registry"
)

const (
	keyIvan = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIvanIvanIvanIvanIvanIvanIvanIvanIvanIvan ivan@laptop"
	keyOlga = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOlgaOlgaOlgaOlgaOlgaOlgaOlgaOlgaOlgaOlga olga@work"
)

func newAccessFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, true)
	if err := os.MkdirAll(f.app.Layout.SSHKeysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	return f
}

func TestSetAccess(t *testing.T) {
	f := newAccessFixture(t)

	if err := f.app.SetAccess(ctx, "stim", AccessSFTP, true); err != nil {
		t.Fatal(err)
	}
	if !f.users.Login["stim"] {
		t.Error("SFTP on must open the login")
	}
	s, _ := registry.LoadSite(f.app.Layout, f.cfg, "stim")
	if !s.Access.SFTP || s.Access.Shell {
		t.Errorf("site.yaml: %+v", s.Access)
	}

	_ = f.app.SetAccess(ctx, "stim", AccessShell, true)
	_ = f.app.SetAccess(ctx, "stim", AccessSFTP, false)
	if !f.users.Login["stim"] {
		t.Error("the shell is still on: login stays open")
	}
	_ = f.app.SetAccess(ctx, "stim", AccessShell, false)
	if f.users.Login["stim"] {
		t.Error("both off: login must be closed")
	}

	if err := f.app.SetAccess(ctx, "stim", "ftp", true); err == nil {
		t.Error("unknown kind")
	}
}

func TestSetAccessNeedsInit(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	if err := f.app.SetAccess(ctx, "stim", AccessSFTP, true); err == nil || !strings.Contains(err.Error(), "sitectl init") {
		t.Errorf("without the SSH setup: %v", err)
	}
}

func TestSFTPRefusedForApp(t *testing.T) {
	f := newAccessFixture(t)
	f.add(t, AddOptions{Domain: "api.ru", Slug: "api", Type: registry.TypeApp, App: &registry.App{Image: "node:22-alpine", Port: 3000}})
	if err := f.app.SetAccess(ctx, "api", AccessSFTP, true); err == nil {
		t.Error("SFTP into an app container is not supported")
	}
	if err := f.app.SetAccess(ctx, "api", AccessShell, true); err != nil {
		t.Errorf("shell into an app container: %v", err)
	}
}

func TestKeys(t *testing.T) {
	f := newAccessFixture(t)
	file := f.app.Layout.KeysFile("stim")

	if err := f.app.AddKey(ctx, "stim", "  "+keyIvan+"\n"); err != nil {
		t.Fatal(err)
	}
	// access off: keys are kept in site.yaml but sshd gets none
	if _, err := os.Stat(file); err == nil {
		t.Error("a keys file exists while access is off")
	}

	_ = f.app.SetAccess(ctx, "stim", AccessSFTP, true)
	_ = f.app.AddKey(ctx, "stim", keyOlga)
	data, _ := os.ReadFile(file)
	if !strings.Contains(string(data), keyIvan+"\n") || !strings.Contains(string(data), keyOlga+"\n") {
		t.Errorf("keys file:\n%s", data)
	}

	if err := f.app.AddKey(ctx, "stim", strings.Replace(keyIvan, "ivan@laptop", "same key, other comment", 1)); err == nil {
		t.Error("the same key twice")
	}
	if err := f.app.AddKey(ctx, "stim", "not a key"); err == nil {
		t.Error("a broken key must be refused")
	}
	if err := f.app.AddKey(ctx, "stim", keyIvan+"\nssh-ed25519 AAAA evil"); err == nil {
		t.Error("two keys in one must be refused")
	}

	info, _ := f.app.Access("stim")
	if strings.Join(info.Keys, ",") != "ivan@laptop,olga@work" {
		t.Errorf("keys: %v", info.Keys)
	}

	if err := f.app.RemoveKey(ctx, "stim", "olga"); err != nil {
		t.Fatal(err)
	}
	if err := f.app.RemoveKey(ctx, "stim", "5"); err == nil {
		t.Error("a key number out of range")
	}
	if err := f.app.RemoveKey(ctx, "stim", "nobody"); err == nil {
		t.Error("a missing key")
	}
	if err := f.app.RemoveKey(ctx, "stim", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("no keys: no keys file")
	}
}

func TestRemoveKeyAmbiguous(t *testing.T) {
	f := newAccessFixture(t)
	_ = f.app.AddKey(ctx, "stim", keyIvan)
	_ = f.app.AddKey(ctx, "stim", strings.Replace(keyOlga, "olga@work", "ivan@work", 1))
	if err := f.app.RemoveKey(ctx, "stim", "ivan"); err == nil || !strings.Contains(err.Error(), "несколько") {
		t.Errorf("ambiguous: %v", err)
	}
}

func TestSSHPassword(t *testing.T) {
	f := newAccessFixture(t)
	pw, err := f.app.SetSSHPassword(ctx, "stim")
	if err != nil || len(pw) != sshPasswordLength || f.users.Passwords["stim"] != pw {
		t.Fatalf("password: %q %v", pw, err)
	}
	secrets, _ := registry.LoadSecrets(f.app.Layout.SecretsFile("stim"))
	if secrets[registry.SecretSSHPasswordSet] != "2026-12-01" {
		t.Errorf("date: %v", secrets)
	}
	for _, v := range secrets {
		if v == pw {
			t.Error("the password itself must not be stored")
		}
	}
	// access is off: the new password does not open the login
	if f.users.Login["stim"] {
		t.Error("a password must not open a closed login")
	}
}

func TestRemoveSiteRemovesKeys(t *testing.T) {
	f := newAccessFixture(t)
	_ = f.app.SetAccess(ctx, "stim", AccessSFTP, true)
	_ = f.app.AddKey(ctx, "stim", keyIvan)
	if err := f.app.Remove(ctx, "stim"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.app.Layout.KeysFile("stim")); err == nil {
		t.Error("the keys of a removed site are left for sshd")
	}
}

func TestGate(t *testing.T) {
	f := newAccessFixture(t)
	_ = f.app.SetAccess(ctx, "stim", AccessSFTP, true)

	sftp, err := f.app.Gate(ctx, GateRequest{User: "stim", UID: 1001, Command: "/usr/lib/openssh/sftp-server", TTY: true})
	if err != nil {
		t.Fatal(err)
	}
	want := "docker exec -i -u 1001:1001 -w /app -e HOME=/home/site stim /usr/local/bin/sitectl-sftp-server"
	if sftp.Kind != AccessSFTP || strings.Join(sftp.Argv, " ") != want {
		t.Errorf("sftp: %s\nwant %s", strings.Join(sftp.Argv, " "), want)
	}
	if s, _ := f.app.Gate(ctx, GateRequest{User: "stim", UID: 1001, Command: "internal-sftp"}); s.Kind != AccessSFTP {
		t.Error("internal-sftp is SFTP too")
	}

	// shell is off
	if _, err := f.app.Gate(ctx, GateRequest{User: "stim", UID: 1001}); err == nil || !strings.Contains(err.Error(), "shell") {
		t.Errorf("shell off: %v", err)
	}
	if _, err := f.app.Gate(ctx, GateRequest{User: "stim", UID: 1001, Command: "cat /etc/passwd"}); err == nil {
		t.Error("a command is a shell: off")
	}

	_ = f.app.SetAccess(ctx, "stim", AccessShell, true)
	sh, err := f.app.Gate(ctx, GateRequest{User: "stim", UID: 1001, TTY: true, Term: "xterm-256color"})
	if err != nil {
		t.Fatal(err)
	}
	argv := strings.Join(sh.Argv, " ")
	if sh.Kind != AccessShell || !strings.Contains(argv, "exec -i -t -u 1001:1001") || !strings.Contains(argv, "-e TERM=xterm-256color") {
		t.Errorf("shell: %s", argv)
	}

	// the command of the user is a single argument inside the container
	cmd, err := f.app.Gate(ctx, GateRequest{User: "stim", UID: 1001, Command: "composer install; rm -rf / # $(evil)"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Argv[len(cmd.Argv)-1] != "composer install; rm -rf / # $(evil)" || cmd.Argv[len(cmd.Argv)-2] != "-c" {
		t.Errorf("command: %q", cmd.Argv)
	}
	if strings.Contains(strings.Join(cmd.Argv, " "), " -t ") {
		t.Error("no tty requested, no -t")
	}

	// a strange TERM is not passed
	if s, _ := f.app.Gate(ctx, GateRequest{User: "stim", UID: 1001, Term: "x;rm -rf /"}); strings.Contains(strings.Join(s.Argv, " "), "TERM=") {
		t.Error("TERM with odd characters passed")
	}
	f.journalHas(t, "stim via gate gate sftp: stim")
}

func (f *fixture) journalHas(t *testing.T, want string) {
	t.Helper()
	data, _ := os.ReadFile(f.app.Layout.LogFile)
	if !strings.Contains(string(data), want) {
		t.Errorf("journal has no %q:\n%s", want, data)
	}
}

func TestGateRefusals(t *testing.T) {
	f := newAccessFixture(t)
	_ = f.app.SetAccess(ctx, "stim", AccessSFTP, true)
	_ = f.app.SetAccess(ctx, "stim", AccessShell, true)
	f.users.Known["stranger"] = true

	cases := map[string]GateRequest{
		"root":         {User: "root", UID: 0},
		"uid 0":        {User: "stim", UID: 0},
		"no site":      {User: "stranger", UID: 1001},
		"uid mismatch": {User: "stim", UID: 1002},
		"empty user":   {User: "", UID: 1001},
	}
	for name, req := range cases {
		if _, err := f.app.Gate(ctx, req); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}

	// the site is stopped
	f.sim.Containers["stim"] = &dockertest.Container{Status: "exited"}
	if _, err := f.app.Gate(ctx, GateRequest{User: "stim", UID: 1001}); err == nil || !strings.Contains(err.Error(), "не запущен") {
		t.Errorf("stopped site: %v", err)
	}
}

func TestGateKind(t *testing.T) {
	for cmd, want := range map[string]string{
		"":                                 AccessShell,
		"  ":                               AccessShell,
		"internal-sftp":                    AccessSFTP,
		"/usr/lib/openssh/sftp-server":     AccessSFTP,
		"/usr/lib/ssh/sftp-server -l INFO": AccessSFTP,
		"sftp-server":                      AccessSFTP,
		"php artisan migrate":              "command",
		"scp -t /app":                      "command",
		"sftp-server-evil":                 "command",
	} {
		if got := gateKind(cmd); got != want {
			t.Errorf("gateKind(%q) = %s, want %s", cmd, got, want)
		}
	}
}

func TestKeyComment(t *testing.T) {
	if keyComment(keyIvan) != "ivan@laptop" {
		t.Error(keyComment(keyIvan))
	}
	if got := keyComment("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIabcdefghijkl"); got != "ssh-ed25519 …abcdefghijkl" {
		t.Errorf("no comment: %q", got)
	}
}
