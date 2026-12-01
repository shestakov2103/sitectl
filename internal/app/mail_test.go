package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
)

// mailFixture has a PHP site "stim" and a static site "land"; SMTP logins are recorded, not made.
func mailFixture(t *testing.T) (*fixture, *[]string) {
	t.Helper()
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	f.add(t, AddOptions{Domain: "land.ru", Slug: "land", Type: registry.TypeStatic})
	var logins []string
	f.app.CheckSMTP = func(_ context.Context, s registry.SMTP, password string) error {
		logins = append(logins, s.Host+" "+s.User+" "+password)
		if password == "wrong" {
			return errors.New("SMTP: вход не принят: 535")
		}
		return nil
	}
	return f, &logins
}

func (f *fixture) msmtprc(t *testing.T, slug string) string {
	t.Helper()
	data, err := os.ReadFile(f.app.Layout.MsmtpFile(slug))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Sys().(*syscall.Stat_t).Ino
}

var yandex = registry.SMTP{Host: "smtp.yandex.ru", User: "noreply@stim.ru"}

func TestServerMail(t *testing.T) {
	f, logins := mailFixture(t)
	l := f.app.Layout
	if !strings.Contains(f.msmtprc(t, "stim"), "SMTP сервера не настроен") {
		t.Fatalf("before: %s", f.msmtprc(t, "stim"))
	}
	ino := inode(t, l.MsmtpFile("stim"))

	if err := f.app.SetServerMail(ctx, &yandex, "s3cret", true); err != nil {
		t.Fatal(err)
	}
	if len(*logins) != 1 || (*logins)[0] != "smtp.yandex.ru noreply@stim.ru s3cret" {
		t.Errorf("login check: %v", *logins)
	}
	cfg, _ := f.app.Config()
	if cfg.Mail == nil || cfg.Mail.Port != 465 || cfg.Mail.TLS != "smtps" || cfg.Mail.From != "noreply@stim.ru" {
		t.Errorf("config mail: %+v", cfg.Mail)
	}
	if st, err := os.Stat(l.SMTPPasswordFile()); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("password file: %v", err)
	}
	if data, _ := os.ReadFile(l.ConfigFile()); strings.Contains(string(data), "s3cret") {
		t.Error("the password got into config.yaml")
	}

	rc := f.msmtprc(t, "stim")
	if !strings.Contains(rc, `host "smtp.yandex.ru"`) || !strings.Contains(rc, `password "s3cret"`) {
		t.Errorf("msmtprc:\n%s", rc)
	}
	// the running container sees the file it mounted: the same inode, rewritten in place
	if inode(t, l.MsmtpFile("stim")) != ino {
		t.Error("msmtprc was replaced by a new file: the container keeps the old one")
	}
	if st, _ := os.Stat(l.MsmtpFile("stim")); st.Mode().Perm() != 0o640 {
		t.Errorf("msmtprc mode %o", st.Mode().Perm())
	}
	if fileExists(l.MsmtpFile("land")) {
		t.Error("a static site got msmtprc")
	}
	f.journalHas(t, "mail server: smtp.yandex.ru:465 noreply@stim.ru")
	if j, _ := os.ReadFile(l.LogFile); strings.Contains(string(j), "s3cret") {
		t.Error("the password is in the journal")
	}

	// a new sender with the same login keeps the password
	again := yandex
	again.From = "shop@stim.ru"
	if err := f.app.SetServerMail(ctx, &again, "", true); err != nil {
		t.Fatal(err)
	}
	if rc := f.msmtprc(t, "stim"); !strings.Contains(rc, `from "shop@stim.ru"`) || !strings.Contains(rc, `password "s3cret"`) {
		t.Errorf("from change:\n%s", rc)
	}
	// another login needs its password
	other := registry.SMTP{Host: "smtp.mail.ru", User: "robot@mail.ru"}
	if err := f.app.SetServerMail(ctx, &other, "", true); err == nil || !strings.Contains(err.Error(), "нужен пароль") {
		t.Errorf("new login without password: %v", err)
	}

	// a refused login saves nothing
	if err := f.app.SetServerMail(ctx, &other, "wrong", true); err == nil || !strings.Contains(err.Error(), "--no-check") {
		t.Errorf("refused login: %v", err)
	}
	cfg, _ = f.app.Config()
	if cfg.Mail.Host != "smtp.yandex.ru" {
		t.Error("refused settings were saved")
	}
	// unless asked
	if err := f.app.SetServerMail(ctx, &other, "wrong", false); err != nil {
		t.Fatal(err)
	}

	if err := f.app.SetServerMail(ctx, nil, "", false); err != nil {
		t.Fatal(err)
	}
	cfg, _ = f.app.Config()
	if cfg.Mail != nil || fileExists(l.SMTPPasswordFile()) || !strings.Contains(f.msmtprc(t, "stim"), "не настроен") {
		t.Error("--off left the server SMTP")
	}
}

func TestServerMailRefusals(t *testing.T) {
	f, _ := mailFixture(t)
	for _, m := range []registry.SMTP{
		{Host: "smtp.yandex.ru"},                                         // no login
		{Host: "smtp yandex.ru", User: "a@b.ru"},                         // host
		{Host: "smtp.yandex.ru", User: "a@b.ru", TLS: "ssl"},             // tls
		{Host: "smtp.yandex.ru", User: "a@b.ru", Port: 70000},            // port
		{Host: "smtp.yandex.ru", User: "a@b.ru", From: "not an address"}, // from
	} {
		m := m
		if err := f.app.SetServerMail(ctx, &m, "pw", false); err == nil {
			t.Errorf("%+v accepted", m)
		}
	}
	if err := f.app.SetServerMail(ctx, &yandex, "line\nbreak", false); err == nil {
		t.Error("a password with a line break accepted")
	}
}

func TestSiteMail(t *testing.T) {
	f, _ := mailFixture(t)
	l := f.app.Layout
	own := registry.SMTP{Host: "smtp.mail.ru", Port: 587, TLS: "starttls", User: "shop@stim.ru"}
	if err := f.app.SetSiteMail(ctx, "stim", SiteMailOptions{Mode: registry.MailSite, SMTP: own, Password: "own-pw", Check: true}); err != nil {
		t.Fatal(err)
	}
	s, _ := registry.LoadSite(l, f.cfg, "stim")
	secrets, _ := registry.LoadSecrets(l.SecretsFile("stim"))
	if s.Mail.Mode != registry.MailSite || s.Mail.Host != "smtp.mail.ru" || secrets[registry.SecretSMTPPassword] != "own-pw" {
		t.Errorf("site mail: %+v %v", s.Mail, secrets)
	}
	if rc := f.msmtprc(t, "stim"); !strings.Contains(rc, "tls_starttls on") || !strings.Contains(rc, `password "own-pw"`) {
		t.Errorf("msmtprc:\n%s", rc)
	}
	if state, works, _ := f.app.MailState("stim"); !works || !strings.Contains(state, "свой SMTP smtp.mail.ru:587") {
		t.Errorf("state: %s %v", state, works)
	}

	// the server SMTP is not set: switching to it warns
	if err := f.app.SetSiteMail(ctx, "stim", SiteMailOptions{Mode: registry.MailServer}); err != nil {
		t.Fatal(err)
	}
	secrets, _ = registry.LoadSecrets(l.SecretsFile("stim"))
	if _, ok := secrets[registry.SecretSMTPPassword]; ok {
		t.Error("the own password stays after switching to the server SMTP")
	}
	if !strings.Contains(f.out.String(), "SMTP сервера не настроен") {
		t.Error("no warning about the missing server SMTP")
	}
	if _, works, _ := f.app.MailState("stim"); works {
		t.Error("mail works without any SMTP")
	}

	if err := f.app.SetSiteMail(ctx, "stim", SiteMailOptions{Mode: registry.MailOff}); err != nil {
		t.Fatal(err)
	}
	if rc := f.msmtprc(t, "stim"); !strings.Contains(rc, "выключена") || strings.Contains(rc, "account") {
		t.Errorf("off:\n%s", rc)
	}

	if err := f.app.SetSiteMail(ctx, "land", SiteMailOptions{Mode: registry.MailOff}); err == nil {
		t.Error("a static site has no mail()")
	}
	if err := f.app.SetSiteMail(ctx, "stim", SiteMailOptions{Mode: registry.MailSite, SMTP: own, Password: "wrong", Check: true}); err == nil {
		t.Error("a refused login was saved")
	}
}

func TestTestMail(t *testing.T) {
	f, _ := mailFixture(t)
	var argv []string
	answer := "SITECTL-MAIL-OK\n"
	f.sim.Hook = func(c run.Cmd) (string, error, bool) {
		if c.Args[0] != "exec" {
			return "", nil, false
		}
		argv = c.Args
		if answer == "" {
			return "", &run.Error{Cmd: "docker exec", Err: errors.New("exit status 1"),
				Output: "msmtp: cannot connect to smtp.yandex.ru, port 465\nSITECTL-MAIL-FAILED\n"}, true
		}
		return answer, nil, true
	}

	if _, err := f.app.TestMail(ctx, "stim", "me@example.ru"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "-u 1001:1001") || argv[len(argv)-2] != "me@example.ru" || argv[len(argv)-1] != "stim.ru" {
		t.Errorf("exec: %v", argv)
	}

	answer = ""
	out, err := f.app.TestMail(ctx, "stim", "me@example.ru")
	if err == nil || !strings.Contains(out, "cannot connect") || strings.Contains(out, "SITECTL-MAIL") {
		t.Errorf("failure: %v %q", err, out)
	}

	for _, bad := range []string{"me", "-oX@a.ru", "a@b", "a b@c.ru", "a@b.ru, c@d.ru"} {
		if _, err := f.app.TestMail(ctx, "stim", bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := f.app.TestMail(ctx, "land", "me@example.ru"); err == nil {
		t.Error("static site has no mail()")
	}
}
