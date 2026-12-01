package mail

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/registry"
)

// fakeSMTP is a plain SMTP server for one test: it offers AUTH PLAIN (unless noAuth) and accepts one password.
type fakeSMTP struct {
	addr     string
	password string
	noAuth   bool
	got      chan string // the decoded AUTH PLAIN of each login
}

func newFakeSMTP(t *testing.T, password string, noAuth bool) *fakeSMTP {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	f := &fakeSMTP{addr: l.Addr().String(), password: password, noAuth: noAuth, got: make(chan string, 10)}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	say := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
	say("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			if f.noAuth {
				say("250 fake")
			} else {
				say("250-fake")
				say("250 AUTH PLAIN")
			}
		case strings.HasPrefix(cmd, "AUTH PLAIN "):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(cmd, "AUTH PLAIN "))
			f.got <- string(raw)
			parts := strings.Split(string(raw), "\x00")
			if len(parts) == 3 && parts[2] == f.password {
				say("235 ok")
			} else {
				say("535 5.7.8 authentication failed")
			}
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("502 no")
		}
	}
}

func (f *fakeSMTP) settings(tls, user string) registry.SMTP {
	host, port, _ := net.SplitHostPort(f.addr)
	p, _ := strconv.Atoi(port)
	return registry.SMTP{Host: host, Port: p, TLS: tls, User: user, From: user}
}

func TestCheckLogin(t *testing.T) {
	f := newFakeSMTP(t, "secret", false)
	if err := Check(context.Background(), f.settings("none", "robot@example.ru"), "secret"); err != nil {
		t.Fatal(err)
	}
	if got := <-f.got; got != "\x00robot@example.ru\x00secret" {
		t.Errorf("AUTH PLAIN %q", got)
	}

	err := Check(context.Background(), f.settings("none", "robot@example.ru"), "wrong")
	if err == nil || !strings.Contains(err.Error(), "не принят") || !strings.Contains(err.Error(), "535") {
		t.Errorf("wrong password: %v", err)
	}
}

func TestCheckWithoutLogin(t *testing.T) {
	f := newFakeSMTP(t, "", true)
	if err := Check(context.Background(), f.settings("none", ""), ""); err != nil {
		t.Errorf("a relay without login: %v", err)
	}
	if err := Check(context.Background(), f.settings("none", "robot@example.ru"), "x"); err == nil ||
		!strings.Contains(err.Error(), "AUTH") {
		t.Errorf("a login on a server without AUTH: %v", err)
	}
}

func TestCheckTLSMismatch(t *testing.T) {
	f := newFakeSMTP(t, "secret", false)
	if err := Check(context.Background(), f.settings("smtps", "robot@example.ru"), "secret"); err == nil ||
		!strings.Contains(err.Error(), "TLS") {
		t.Errorf("smtps against a plain server: %v", err)
	}
	if err := Check(context.Background(), f.settings("starttls", "robot@example.ru"), "secret"); err == nil ||
		!strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("starttls not offered: %v", err)
	}
}

func TestCheckNoServer(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().(*net.TCPAddr)
	l.Close()
	err := Check(context.Background(), registry.SMTP{Host: "127.0.0.1", Port: addr.Port, TLS: "none"}, "")
	if err == nil || !strings.Contains(err.Error(), "нет соединения") {
		t.Errorf("closed port: %v", err)
	}
}
