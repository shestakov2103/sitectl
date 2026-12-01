package render

import (
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/registry"
)

const siteSMTP = `
version: 1
slug: stim
domains: {primary: stim-tricotage.ru}
mail:
  mode: site
  host: smtp.yandex.ru
  port: 465
  user: noreply@stim-tricotage.ru
`

func TestMsmtprcSite(t *testing.T) {
	out, err := Msmtprc(MailInput{Site: site(t, siteSMTP), Config: registry.DefaultConfig(), SitePassword: `pa"ss\word`})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "site.msmtprc", out)

	text := string(out)
	for _, want := range []string{
		"account default\n",
		`host "smtp.yandex.ru"`,
		"port 465\n",
		"tls on\ntls_starttls off\n",
		"tls_trust_file /etc/ssl/certs/ca-certificates.crt\n",
		"auth on\n",
		`user "noreply@stim-tricotage.ru"`,
		`password "pa\"ss\\word"`,
		`from "noreply@stim-tricotage.ru"`,
		"logfile -\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("msmtprc has no %q:\n%s", want, text)
		}
	}
}

func TestMsmtprcStartTLS(t *testing.T) {
	s := site(t, siteSMTP)
	s.Mail.Port = 587
	s.Mail.TLS = "starttls"
	out, err := Msmtprc(MailInput{Site: s, Config: registry.DefaultConfig(), SitePassword: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "tls on\ntls_starttls on\n") {
		t.Errorf("starttls:\n%s", out)
	}
}

func TestMsmtprcNoTLSNoAuth(t *testing.T) {
	s := site(t, siteSMTP)
	s.Mail.TLS = "none"
	s.Mail.User = ""
	s.Mail.From = "robot@example.ru"
	out, err := Msmtprc(MailInput{Site: s, Config: registry.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if !strings.Contains(text, "tls off\n") || !strings.Contains(text, "auth off\n") || strings.Contains(text, "tls_trust_file") {
		t.Errorf("plain SMTP:\n%s", text)
	}
}

func TestMsmtprcServer(t *testing.T) {
	cfg := registry.DefaultConfig()
	cfg.Mail = &registry.SMTP{Host: "smtp.mail.ru", Port: 465, TLS: "smtps", User: "robot@example.ru", From: "robot@example.ru"}
	s := site(t, "version: 1\nslug: shop\ndomains: {primary: shop.ru}\n")

	out, err := Msmtprc(MailInput{Site: s, Config: cfg, ServerPassword: "server-secret", SitePassword: "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if !strings.Contains(text, `host "smtp.mail.ru"`) || !strings.Contains(text, `password "server-secret"`) {
		t.Errorf("server SMTP:\n%s", text)
	}
}

func TestMsmtprcWithoutAccount(t *testing.T) {
	cases := map[string]struct {
		body string
		cfg  *registry.Config
	}{
		"mail off":            {"version: 1\nslug: shop\ndomains: {primary: shop.ru}\nmail: {mode: 'off'}\n", registry.DefaultConfig()},
		"server without SMTP": {"version: 1\nslug: shop\ndomains: {primary: shop.ru}\n", registry.DefaultConfig()},
	}
	for name, c := range cases {
		out, err := Msmtprc(MailInput{Site: site(t, c.body), Config: c.cfg})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(string(out), "account") {
			t.Errorf("%s: there must be no account, mail() has to fail loudly:\n%s", name, out)
		}
	}
}

func TestMsmtprcErrors(t *testing.T) {
	if _, err := Msmtprc(MailInput{Site: site(t, siteSMTP), Config: registry.DefaultConfig()}); err == nil {
		t.Error("an SMTP user without a password must be an error")
	}
	if _, err := Msmtprc(MailInput{Site: site(t, siteSMTP), Config: registry.DefaultConfig(), SitePassword: "a\nauth off"}); err == nil {
		t.Error("a password with a line break must be refused: it would inject settings")
	}
}

func TestMsmtprcPlainAuthWithoutTLS(t *testing.T) {
	s := site(t, siteSMTP)
	s.Mail.TLS = "none"
	out, err := Msmtprc(MailInput{Site: s, Config: registry.DefaultConfig(), SitePassword: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "tls off\nauth plain\n") {
		t.Errorf("a password without TLS needs auth plain, msmtp refuses it otherwise:\n%s", out)
	}
}
