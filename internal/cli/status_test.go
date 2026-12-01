package cli

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/run"
)

func TestLogsCommand(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	var args string
	e.sim.Hook = func(c run.Cmd) (string, error, bool) {
		if c.Args[0] != "logs" {
			return "", nil, false
		}
		args = strings.Join(c.Args, " ")
		_, _ = io.WriteString(c.Stdout,
			`2026-12-01T10:00:00Z {"level":"info","ts":1,"logger":"http.log.access.log0","request":{"method":"GET","host":"stim.ru","uri":"/"},"status":200,"duration":0.01}`+"\n"+
				`2026-12-01T10:00:01Z time="2026-12-01T10:00:01Z" level=error msg="error running command: exit status 1" job.command=false`+"\n")
		return "", nil, true
	}
	out := e.must("logs", "stim", "--cron", "--since", "2h", "-n", "50")
	if args != "logs --timestamps --tail 50 --since 2h stim" {
		t.Errorf("args: %s", args)
	}
	if !strings.Contains(out, "cron ✗ false") || strings.Contains(out, "GET") {
		t.Errorf("out:\n%s", out)
	}
	if out := e.must("logs", "stim", "--raw"); !strings.Contains(out, `"logger":"http.log.access.log0"`) {
		t.Errorf("raw:\n%s", out)
	}
}

func TestStatusAndShow(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	e.must("site", "add", "land.ru", "--slug", "land", "--type", "static")
	e.must("site", "stop", "land")
	e.sim.Hook = func(c run.Cmd) (string, error, bool) {
		switch c.Args[0] {
		case "stats":
			return `{"Name":"stim","CPUPerc":"3.10%","MemUsage":"210MiB / 1GiB"}` + "\n", nil, true
		case "version":
			return "29.4.0\n", nil, true
		}
		return "", nil, false
	}
	out := e.must("status")
	for _, want := range [][2]string{{"Docker", "29.4.0"}, {"Traefik", "работает"}, {"MySQL", "работает"},
		{"stim", "210.0 МБ / 1.0 ГБ"}, {"land", "выключен"}} {
		if !hasLine(out, want[0], want[1]) {
			t.Errorf("status lacks %v:\n%s", want, out)
		}
	}

	out = e.must("site", "show", "stim")
	for _, want := range [][2]string{{"Ресурсы", "CPU 3.1%"}, {"Сертификат", "stim.ru — нет"}, {"Сертификат", "www.stim.ru"},
		{"Почта", "sitectl mail server"}, {"Работает", ""}} {
		if !hasLine(out, want[0], want[1]) {
			t.Errorf("show lacks %v:\n%s", want, out)
		}
	}
}

func TestShellCommand(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	var ran []string
	orig := execGate
	execGate = func(argv []string) error { ran = argv; return nil }
	t.Cleanup(func() { execGate = orig })

	e.must("shell", "stim", "--", "php", "-v")
	if got := strings.Join(ran, " "); !strings.HasSuffix(got, "stim php -v") || !strings.Contains(got, "-u 1001:1001") {
		t.Errorf("shell: %s", got)
	}
}

func TestSince(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{30 * time.Second: "меньше минуты", 5 * time.Minute: "5 мин",
		3 * time.Hour: "3 ч", 72 * time.Hour: "3 дн"} {
		if got := since(now.Add(-d), now); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
}
