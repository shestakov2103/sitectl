package cli

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// mailEnv records SMTP logins instead of making them.
func mailEnv(t *testing.T) (*env, *[]string) {
	t.Helper()
	e := newEnv(t)
	var logins []string
	orig := newApp
	newApp = func(out io.Writer) (*app.App, error) {
		a, err := orig(out)
		if err != nil {
			return nil, err
		}
		a.Docker = &docker.Client{R: e.sim}
		a.CheckSMTP = func(_ context.Context, s registry.SMTP, password string) error {
			logins = append(logins, s.User+":"+password)
			return nil
		}
		return a, nil
	}
	t.Cleanup(func() { newApp = orig })
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	return e, &logins
}

func TestMailServerCommand(t *testing.T) {
	e, logins := mailEnv(t)
	if out := e.must("mail", "server"); !strings.Contains(out, "не настроен") {
		t.Errorf("empty: %s", out)
	}
	if out := e.must("site", "show", "stim"); !hasLine(out, "Почта", "не настроен") || !strings.Contains(out, "sitectl mail server") {
		t.Errorf("site show must warn:\n%s", out)
	}

	out, err := e.sitectl("s3cret\n", "mail", "server", "--host", "smtp.yandex.ru", "--user", "noreply@stim.ru", "--password-stdin")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(*logins) != 1 || (*logins)[0] != "noreply@stim.ru:s3cret" || strings.Contains(out, "s3cret") {
		t.Errorf("logins %v, out:\n%s", *logins, out)
	}
	out = e.must("mail", "server")
	if !hasLine(out, "Сервер", "smtp.yandex.ru:465") || !hasLine(out, "Отправитель", "noreply@stim.ru") || strings.Contains(out, "s3cret") {
		t.Errorf("show:\n%s", out)
	}
	if out := e.must("site", "show", "stim"); !hasLine(out, "Почта", "SMTP сервера smtp.yandex.ru:465") {
		t.Errorf("site show:\n%s", out)
	}

	// on a terminal the password is asked without echo
	orig, origTTY := readPassword, interactive
	t.Cleanup(func() { readPassword, interactive = orig, origTTY })
	interactive = func() bool { return true }
	asked := ""
	readPassword = func(prompt string, _ io.Writer) (string, error) { asked = prompt; return "tty-pw", nil }
	e.must("mail", "server", "--host", "smtp.mail.ru", "--tls", "starttls", "--user", "robot@mail.ru")
	if !strings.Contains(asked, "robot@mail.ru") || (*logins)[1] != "robot@mail.ru:tty-pw" {
		t.Errorf("prompt %q, logins %v", asked, *logins)
	}

	e.must("mail", "server", "--off")
	if _, err := os.Stat(e.layout().SMTPPasswordFile()); !os.IsNotExist(err) {
		t.Error("--off left the password")
	}
}

func TestMailSetCommand(t *testing.T) {
	e, _ := mailEnv(t)
	out, err := e.sitectl("pw\n", "mail", "set", "stim", "--host", "smtp.mail.ru", "--user", "shop@stim.ru", "--password-stdin")
	if err != nil || !strings.Contains(out, "свой SMTP smtp.mail.ru:465") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out := e.must("mail", "set", "stim"); !strings.Contains(out, "свой SMTP") {
		t.Errorf("show: %s", out)
	}
	if out := e.must("mail", "set", "stim", "--off"); !strings.Contains(out, "выключен") {
		t.Errorf("off: %s", out)
	}
	if _, err := e.sitectl("", "mail", "set", "stim", "--off", "--server"); err == nil {
		t.Error("--off with --server accepted")
	}
	if _, err := e.sitectl("", "mail", "set", "stim", "--host", "smtp.mail.ru", "--user", "a@b.ru"); err == nil ||
		!strings.Contains(err.Error(), "нужен пароль") {
		t.Errorf("no password, no terminal: %v", err)
	}
}
