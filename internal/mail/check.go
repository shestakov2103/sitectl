// Package mail checks SMTP settings before sitectl saves them: the server answers, TLS works, the login and the
// password are accepted. Nothing is sent. The letters themselves leave through msmtp inside the site containers.
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/shestakov2103/sitectl/internal/registry"
)

// Timeout limits the whole check.
const Timeout = 20 * time.Second

// Check connects to an SMTP server the way msmtp will (smtps, starttls or none) and logs in.
func Check(ctx context.Context, s registry.SMTP, password string) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("SMTP %s: нет соединения: %v", addr, err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	tlsConfig := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	if s.TLS == "smtps" {
		tc := tls.Client(conn, tlsConfig)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return fmt.Errorf("SMTP %s: TLS: %v (порт 465 — smtps, 587 — starttls)", addr, err)
		}
		conn = tc
	}

	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("SMTP %s: сервер не ответил как SMTP: %v", addr, err)
	}
	defer c.Close()
	if err := c.Hello("localhost"); err != nil {
		return fmt.Errorf("SMTP %s: %v", addr, err)
	}

	if s.TLS == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return fmt.Errorf("SMTP %s: сервер не поддерживает STARTTLS", addr)
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("SMTP %s: STARTTLS: %v", addr, err)
		}
	}

	if s.User != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return fmt.Errorf("SMTP %s: сервер не принимает логин (нет AUTH)", addr)
		}
		if err := c.Auth(plainAuth{user: s.User, password: password}); err != nil {
			return fmt.Errorf("SMTP %s: вход %s не принят: %v", addr, s.User, err)
		}
	}
	_ = c.Quit()
	return nil
}

// plainAuth is AUTH PLAIN. Unlike smtp.PlainAuth it does not refuse a connection without TLS: "tls: none" is
// a choice made in the settings (a relay on a private network), and msmtp then sends the password the same way.
type plainAuth struct{ user, password string }

func (a plainAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	if strings.ContainsAny(a.user+a.password, "\x00") {
		return "", nil, errors.New("логин или пароль содержит нулевой символ")
	}
	return "PLAIN", []byte("\x00" + a.user + "\x00" + a.password), nil
}

func (a plainAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("сервер ждёт продолжения AUTH PLAIN")
	}
	return nil, nil
}
