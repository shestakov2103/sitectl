//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/naming"
)

const mailpitImage = "axllent/mailpit:v1.27"

// mailpit starts a test SMTP server on the network of the site, as host "smtp.test".
func mailpit(t *testing.T, s *site) {
	t.Helper()
	name := s.slug + "-smtp"
	mustDocker(t, "run", "-d", "--rm", "--name", name, "--network", naming.Network(s.slug), "--network-alias", "smtp.test",
		mailpitImage, "--smtp-auth-accept-any", "--smtp-auth-allow-insecure")
	t.Cleanup(func() { _, _ = docker("rm", "-f", name) })
}

func TestMailThroughSMTP(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml:         "mail: {mode: site, host: smtp.test, port: 1025, tls: none, user: robot@example.ru, from: robot@example.ru}\n",
		smtpPassword: "any",
		files: map[string]string{
			"index.php": `<?php var_dump(mail("client@example.ru", "Order 15", "Тело письма", "From: shop@example.ru"));`,
		},
	})
	mailpit(t, s)
	s.start()

	_, body := s.get("/")
	if !strings.Contains(body, "bool(true)") {
		t.Fatalf("mail() = %q\nlog:\n%s", body, s.logs())
	}

	eventually(t, 10*time.Second, func() string {
		out := s.mustExec("curl", "-s", "http://smtp.test:8025/api/v1/messages")
		if strings.Contains(out, "client@example.ru") && strings.Contains(out, "Order 15") {
			return ""
		}
		return "the letter did not reach the SMTP server: " + short(out)
	})
}

func TestMailOffFailsLoudly(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml:  "mail: {mode: 'off'}\n",
		files: map[string]string{"index.php": `<?php var_dump(mail("client@example.ru", "s", "b"));`},
	}).start()

	_, body := s.get("/")
	if !strings.Contains(body, "bool(false)") {
		t.Errorf("mail() with mail off = %q, want false", body)
	}
}

func TestMailServerNotConfigured(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{"index.php": `<?php var_dump(mail("client@example.ru", "s", "b"));`}}).start()

	_, body := s.get("/")
	if !strings.Contains(body, "bool(false)") {
		t.Errorf("mail() without any SMTP = %q, want false", body)
	}
}
