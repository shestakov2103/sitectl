//go:build integration

package integration

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/mail"
	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// TestMailSettings: the SMTP of the server and of a site, set while the site runs, reach mail() without a restart;
// "mail test" sends through the real msmtp of the container; the login check talks to a real SMTP server.
func TestMailSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newServer(t)
	slug := srv.addSite("mail-" + randomSlug() + ".test")

	smtp := slug + "-smtp"
	mustDocker(t, "run", "-d", "--rm", "--name", smtp, "--network", naming.Network(slug), "--network-alias", "smtp.test",
		"-p", "127.0.0.1::1025", "-p", "127.0.0.1::8025",
		mailpitImage, "--smtp-auth-accept-any", "--smtp-auth-allow-insecure")
	t.Cleanup(func() { _, _ = docker("rm", "-f", smtp) })
	port := func(inner string) int {
		out := strings.TrimSpace(mustDocker(t, "port", smtp, inner))
		_, p, _ := net.SplitHostPort(strings.Split(out, "\n")[0])
		n, _ := strconv.Atoi(p)
		return n
	}
	smtpPort, apiPort := port("1025/tcp"), port("8025/tcp")

	// the login check of the settings, against the real server
	eventually(t, 20*time.Second, func() string {
		err := mail.Check(ctx, registry.SMTP{Host: "127.0.0.1", Port: smtpPort, TLS: "none", User: "robot@example.ru"}, "pw")
		if err != nil {
			return err.Error()
		}
		return ""
	})
	if err := mail.Check(ctx, registry.SMTP{Host: "127.0.0.1", Port: smtpPort, TLS: "smtps", User: "robot@example.ru"}, "pw"); err == nil {
		t.Error("smtps against a plain SMTP server must fail")
	}

	messages := func() string {
		resp, err := http.Get("http://127.0.0.1:" + strconv.Itoa(apiPort) + "/api/v1/messages")
		if err != nil {
			return err.Error()
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	letterTo := func(to string) {
		eventually(t, 15*time.Second, func() string {
			if out := messages(); !strings.Contains(out, to) {
				return "no letter to " + to + ": " + short(out)
			}
			return ""
		})
	}

	// 1. no SMTP anywhere: the test letter fails with the reason
	if _, err := srv.app.TestMail(ctx, slug, "first@example.ru"); err == nil {
		t.Fatal("mail without any SMTP must fail")
	}

	// 2. the SMTP of the server, set while the site runs
	started := mustDocker(t, "inspect", "-f", "{{.State.StartedAt}}", slug)
	server := registry.SMTP{Host: "smtp.test", Port: 1025, TLS: "none", User: "robot@example.ru", From: "robot@example.ru"}
	if err := srv.app.SetServerMail(ctx, &server, "pw", false); err != nil {
		t.Fatal(err)
	}
	if log, err := srv.app.TestMail(ctx, slug, "server@example.ru"); err != nil {
		t.Fatalf("server SMTP: %v\n%s", err, log)
	}
	letterTo("server@example.ru")

	// 3. own SMTP of the site, then off
	own := registry.SMTP{Host: "smtp.test", Port: 1025, TLS: "none", User: "shop@example.ru", From: "shop@example.ru"}
	if err := srv.app.SetSiteMail(ctx, slug, app.SiteMailOptions{Mode: registry.MailSite, SMTP: own, Password: "pw2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.app.TestMail(ctx, slug, "own@example.ru"); err != nil {
		t.Fatal(err)
	}
	letterTo("own@example.ru")
	if !strings.Contains(messages(), "shop@example.ru") {
		t.Error("the letter is not from the sender of the site")
	}

	if err := srv.app.SetSiteMail(ctx, slug, app.SiteMailOptions{Mode: registry.MailOff}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.app.TestMail(ctx, slug, "off@example.ru"); err == nil {
		t.Error("mail off must fail")
	}

	if now := mustDocker(t, "inspect", "-f", "{{.State.StartedAt}}", slug); now != started {
		t.Error("changing mail settings restarted the site")
	}
}
