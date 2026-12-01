package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/run"
)

func TestDomainCommands(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	if out := e.must("domain", "add", "stim", "old-stim.ru", "--redirect"); !strings.Contains(out, "301 на основной") {
		t.Errorf("add: %s", out)
	}
	e.must("domain", "add", "stim", "stim-tricotage.ru")
	e.must("domain", "primary", "stim", "stim-tricotage.ru")
	out := e.must("site", "show", "stim")
	if !hasLine(out, "Основной домен", "stim-tricotage.ru") || !hasLine(out, "Алиас", "stim.ru — 301 на основной") {
		t.Errorf("show:\n%s", out)
	}
	e.must("domain", "remove", "stim", "old-stim.ru")
	if _, err := e.sitectl("", "domain", "remove", "stim", "stim-tricotage.ru"); err == nil {
		t.Error("the primary domain removed")
	}
}

func TestSiteSetAndEdit(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	e.must("site", "set", "stim", "memory=2g", "cron=off")
	out := e.must("site", "show", "stim")
	if !hasLine(out, "Память", "2g") || !hasLine(out, "Cron", "выключен") {
		t.Errorf("set:\n%s", out)
	}
	if _, err := e.sitectl("", "site", "set", "stim", "memory"); err == nil {
		t.Error("no value accepted")
	}

	orig := editFile
	t.Cleanup(func() { editFile = orig })
	edits := []func(string) string{
		func(s string) string { return s + "memroy: 1g\n" },                                // a typo: refused, asked again
		func(s string) string { return strings.Replace(s, "memory: 2g", "memory: 3g", 1) }, // the fix
	}
	calls := 0
	editFile = func(path string) error {
		data, _ := os.ReadFile(path)
		if calls == 1 {
			data = []byte(strings.Replace(string(data), "memroy: 1g\n", "", 1))
		}
		out := edits[calls](string(data))
		calls++
		return os.WriteFile(path, []byte(out), 0o600)
	}
	origTTY := interactive
	interactive = func() bool { return true }
	t.Cleanup(func() { interactive = origTTY })

	out, err := e.sitectl("\n", "site", "edit", "stim")
	if err != nil || calls != 2 || !strings.Contains(out, "memroy") || !strings.Contains(out, "изменения применены") {
		t.Fatalf("edit: %v calls %d\n%s", err, calls, out)
	}
	if out := e.must("site", "show", "stim"); !hasLine(out, "Память", "3g") {
		t.Errorf("after edit:\n%s", out)
	}

	// no change, no apply
	editFile = func(string) error { return nil }
	if out := e.must("site", "edit", "stim"); !strings.Contains(out, "Изменений нет") {
		t.Errorf("unchanged: %s", out)
	}
}

func TestCronList(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	if out := e.must("cron", "list", "stim"); !strings.Contains(out, "Задач нет") {
		t.Errorf("empty: %s", out)
	}
	dir := filepath.Join(e.layout().WWWDir("stim"), ".config")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "crontab"), []byte("*/5 * * * * php artisan schedule:run\n"), 0o644)
	e.sim.Hook = func(c run.Cmd) (string, error, bool) {
		if c.Args[0] != "logs" {
			return "", nil, false
		}
		_, _ = io.WriteString(c.Stdout, `2026-12-01T09:00:00Z time="2026-12-01T09:00:00Z" level=error msg="error running command: exit status 1" job.command="php artisan schedule:run"`+"\n")
		return "", nil, true
	}
	out := e.must("cron", "list", "stim")
	if !hasLine(out, "*/5 * * * *", "php artisan schedule:run") || !strings.Contains(out, "✗ ошибка") {
		t.Errorf("list:\n%s", out)
	}
	e.must("site", "set", "stim", "cron=off")
	if out := e.must("cron", "list", "stim"); !strings.Contains(out, "Cron выключен") {
		t.Errorf("off:\n%s", out)
	}
}
