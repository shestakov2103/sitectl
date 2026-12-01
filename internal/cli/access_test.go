package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIvanIvanIvanIvanIvanIvanIvanIvanIvanIvan ivan@laptop"

func accessEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.must("init")
	if err := os.MkdirAll(e.layout().SSHKeysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	e.must("site", "add", "stim.ru", "--slug", "stim")
	return e
}

func TestAccessCommands(t *testing.T) {
	e := accessEnv(t)

	out := e.must("access", "show", "stim")
	if !hasLine(out, "SFTP", "выключен") || !hasLine(out, "Пароль", "не задан") || !hasLine(out, "Ключи", "нет") {
		t.Errorf("show:\n%s", out)
	}

	out = e.must("access", "sftp", "on", "stim")
	if !strings.Contains(out, "sftp включён") || !strings.Contains(out, "sitectl access password stim") {
		t.Errorf("sftp on must say how to log in:\n%s", out)
	}
	if !e.users.Login["stim"] {
		t.Error("login not opened")
	}

	out = e.must("access", "password", "stim")
	pw := e.users.Passwords["stim"]
	if pw == "" || !hasLine(out, "Пароль", pw) || !strings.Contains(out, "сохраните его сейчас") {
		t.Errorf("password:\n%s", out)
	}
	if strings.Contains(e.must("access", "show", "stim"), pw) {
		t.Error("show must never print the password")
	}

	keyFile := filepath.Join(t.TempDir(), "ivan.pub")
	if err := os.WriteFile(keyFile, []byte(testKey+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := e.must("access", "key", "add", "stim", keyFile); !strings.Contains(out, "ключей у сайта: 1") {
		t.Errorf("key from a file: %s", out)
	}
	other := strings.Replace(testKey, "AAAAIIvan", "AAAAIOlga", 1)
	other = strings.Replace(other, "ivan@laptop", "olga@work", 1)
	if out, err := e.sitectl(other+"\n", "access", "key", "add", "stim", "-"); err != nil || !strings.Contains(out, "ключей у сайта: 2") {
		t.Errorf("key from stdin: %v %s", err, out)
	}

	out = e.must("access", "show", "stim")
	if !hasLine(out, "Ключ 1", "ivan@laptop") || !hasLine(out, "Ключ 2", "olga@work") || !strings.Contains(out, "sftp stim@") {
		t.Errorf("show with keys:\n%s", out)
	}

	e.must("access", "key", "remove", "stim", "olga")
	e.must("access", "key", "remove", "stim", "1")
	e.must("access", "sftp", "off", "stim")
	if e.users.Login["stim"] {
		t.Error("login stays open after sftp off")
	}
}

func TestAccessKeyRefusals(t *testing.T) {
	e := accessEnv(t)
	private := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(private, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.sitectl("", "access", "key", "add", "stim", private); err == nil || !strings.Contains(err.Error(), "закрытый ключ") {
		t.Errorf("a private key must be refused with a hint: %v", err)
	}
	if _, err := e.sitectl("", "access", "key", "add", "stim", "/no/such/file.pub"); err == nil {
		t.Error("missing file")
	}
	if _, err := e.sitectl("", "access", "sftp", "maybe", "stim"); err == nil {
		t.Error("on/off only")
	}
}

func fakeGate(t *testing.T, uid, command string, euid int) *[]string {
	t.Helper()
	var ran []string
	origExec, origEnv, origLookup := execGate, gateEnv, lookupUID
	execGate = func(argv []string) error { ran = argv; return nil }
	gateEnv = func() (string, string, bool, string, int) { return uid, command, false, "xterm", euid }
	lookupUID = func(id string) (string, error) {
		if id == "1001" {
			return "stim", nil
		}
		return "", errors.New("unknown user")
	}
	t.Cleanup(func() { execGate, gateEnv, lookupUID = origExec, origEnv, origLookup })
	return &ran
}

func TestGateCommand(t *testing.T) {
	e := accessEnv(t)
	e.must("access", "sftp", "on", "stim")

	ran := fakeGate(t, "1001", "/usr/lib/openssh/sftp-server", 0)
	out, err := e.sitectl("", "gate")
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Errorf("gate must print nothing on stdout, it carries the SFTP stream: %q", out)
	}
	if strings.Join(*ran, " ") != "docker exec -i -u 1001:1001 -w /app -e HOME=/home/site -e TERM=xterm stim /usr/local/bin/sitectl-sftp-server" {
		t.Errorf("exec: %v", *ran)
	}

	// shell is off
	ran = fakeGate(t, "1001", "", 0)
	if _, err := e.sitectl("", "gate"); err == nil || len(*ran) != 0 {
		t.Errorf("shell off: %v %v", err, *ran)
	}
}

func TestGateNeedsSudo(t *testing.T) {
	e := accessEnv(t)
	for name, args := range map[string][3]any{
		"not root":    {"1001", "", 1000},
		"no SUDO_UID": {"", "", 0},
		"bad uid":     {"abc", "", 0},
		"unknown uid": {"4242", "", 0},
	} {
		ran := fakeGate(t, args[0].(string), args[1].(string), args[2].(int))
		if _, err := e.sitectl("", "gate"); err == nil || len(*ran) != 0 {
			t.Errorf("%s: %v %v", name, err, *ran)
		}
	}
}
