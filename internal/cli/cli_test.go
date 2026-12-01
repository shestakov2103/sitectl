package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/docker/dockertest"
	"github.com/shestakov2103/sitectl/internal/mysql/mysqltest"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/system"
)

// env is a command line on a simulated server.
type env struct {
	t     *testing.T
	root  string
	sim   *dockertest.Sim
	users *system.StaticUsers
	my    *mysqltest.Fake
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, root: t.TempDir(), sim: dockertest.New(), users: &system.StaticUsers{UID: 1001, GID: 1001}, my: mysqltest.New()}
	t.Setenv(rootEnv, e.root)

	orig := newApp
	newApp = func(out io.Writer) (*app.App, error) {
		return &app.App{
			Layout: registry.LayoutAt(e.root), Docker: &docker.Client{R: e.sim}, Users: e.users, MySQL: e.my, Out: out,
			ReadyTimeout: time.Second,
		}, nil
	}
	t.Cleanup(func() { newApp = orig })
	return e
}

// sitectl runs the command line with stdin and returns its output and error.
func (e *env) sitectl(stdin string, args ...string) (string, error) {
	e.t.Helper()
	cmd := newRoot("v-test")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func (e *env) must(args ...string) string {
	e.t.Helper()
	out, err := e.sitectl("", args...)
	if err != nil {
		e.t.Fatalf("sitectl %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (e *env) layout() registry.Layout { return registry.LayoutAt(e.root) }

func TestVersion(t *testing.T) {
	e := newEnv(t)
	for _, args := range [][]string{{"version"}, {"--version"}} {
		if out := e.must(args...); strings.TrimSpace(out) != "sitectl v-test" {
			t.Errorf("%v: %q", args, out)
		}
	}
}

func TestInitAndAdd(t *testing.T) {
	e := newEnv(t)

	out, err := e.sitectl("", "site", "add", "stim-tricotage.ru")
	if err == nil || !strings.Contains(err.Error(), "sitectl init") {
		t.Errorf("add before init must point to init: %v %s", err, out)
	}

	out = e.must("init", "--email", "admin@example.ru")
	if !strings.Contains(out, "Traefik и MySQL: работают") {
		t.Errorf("init: %s", out)
	}

	out = e.must("site", "add", "stim-tricotage.ru")
	for _, want := range []string{"Сайт stim-tricotage работает", "Дальше: загрузите файлы в " + e.layout().WWWDir("stim-tricotage")} {
		if !strings.Contains(out, want) {
			t.Errorf("add output has no %q:\n%s", want, out)
		}
	}

	out = e.must("site", "add", "new.shop.ru", "--slug", "shop", "--php", "8.3", "--memory", "2g", "--webroot", "web")
	s, err := registry.LoadSite(e.layout(), registry.DefaultConfig(), "shop")
	if err != nil || s.PHP.Version != "8.3" || s.Memory != "2g" || s.Webroot != "web" || len(s.Domains.Aliases) != 0 {
		t.Errorf("flags: %+v %v\n%s", s, err, out)
	}

	e.must("site", "add", "land.ru", "--type", "static", "--no-www")
	e.must("site", "add", "api.ru", "--type", "app", "--image", "node:22-alpine", "--command", "node server.js", "--port", "3000")
	api, _ := registry.LoadSite(e.layout(), registry.DefaultConfig(), "api")
	if api.App == nil || strings.Join(api.App.Command, " ") != "node server.js" || api.App.Port != 3000 {
		t.Errorf("app flags: %+v", api.App)
	}

	if _, err := e.sitectl("", "site", "add", "x.ru", "--image", "node"); err == nil {
		t.Error("--image without --type app must be refused")
	}
	if _, err := e.sitectl("", "site", "add"); err == nil {
		t.Error("add without a domain must be refused")
	}
}

func TestSiteList(t *testing.T) {
	e := newEnv(t)
	if out := e.must("site", "list"); !strings.Contains(out, "Сайтов пока нет") {
		t.Errorf("empty list: %q", out)
	}

	e.must("init")
	e.must("site", "add", "stim-tricotage.ru", "--slug", "stim")
	e.must("site", "add", "land.ru", "--type", "static")
	e.must("site", "stop", "land")

	// a broken site.yaml is listed with the reason, not hidden
	l := e.layout()
	if err := os.MkdirAll(l.SiteDir("bad"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.SiteFile("bad"), []byte("version: 1\nslug: bad\ndomains: {primary: Bad.ru}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// a folder without site.yaml is not a site
	if err := os.MkdirAll(filepath.Join(l.SitesDir, "notasite"), 0o755); err != nil {
		t.Fatal(err)
	}

	out := e.must("site", "list")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("want a header and 3 sites:\n%s", out)
	}
	if !strings.HasPrefix(lines[1], "bad") || !strings.Contains(lines[1], `"Bad.ru" нужно записать как "bad.ru"`) {
		t.Errorf("broken: %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "land") || !strings.Contains(lines[2], "остановлен") || !strings.Contains(lines[2], "static") {
		t.Errorf("land: %q", lines[2])
	}
	if !strings.HasPrefix(lines[3], "stim") || !strings.Contains(lines[3], "работает") || !strings.Contains(lines[3], "php 8.4") ||
		!strings.Contains(lines[3], "stim-tricotage.ru, www.stim-tricotage.ru") {
		t.Errorf("stim: %q", lines[3])
	}
}

func TestSiteShow(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim-tricotage.ru", "--slug", "stim")

	out := e.must("site", "show", "stim")
	for _, want := range []string{"работает", "php 8.4", "stim-tricotage.ru", "www.stim-tricotage.ru — 301 на основной", "/app (определён сам)", e.layout().WWWDir("stim")} {
		if !strings.Contains(out, want) {
			t.Errorf("show has no %q:\n%s", want, out)
		}
	}
	if _, err := e.sitectl("", "site", "show", "missing"); err == nil {
		t.Error("show of a missing site must fail")
	}
}

func TestStartStopRestartApply(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "x.ru", "--slug", "xsite")

	e.must("site", "stop", "xsite")
	if e.sim.Containers["xsite"].Status != "exited" {
		t.Error("stop")
	}
	if _, err := e.sitectl("", "site", "restart", "xsite"); err == nil {
		t.Error("restart of a stopped site must fail")
	}
	e.must("site", "start", "xsite")
	e.must("site", "restart", "xsite")
	e.must("site", "apply", "xsite")
	e.must("site", "apply", "--all")

	if _, err := e.sitectl("", "site", "apply"); err == nil {
		t.Error("apply without a site and without --all must fail")
	}
	if _, err := e.sitectl("", "site", "apply", "xsite", "--all"); err == nil {
		t.Error("apply with a site and --all must fail")
	}
	if _, err := e.sitectl("", "site", "start", "missing"); err == nil {
		t.Error("start of a missing site must fail")
	}
}

func TestSiteRemoveConfirmation(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "x.ru", "--slug", "xsite")

	out, err := e.sitectl("wrong\n", "site", "remove", "xsite")
	if err == nil || !strings.Contains(err.Error(), "ничего не удалено") {
		t.Errorf("a wrong answer must cancel: %v", err)
	}
	if !strings.Contains(out, "без возможности восстановления") || !strings.Contains(out, e.layout().SiteDir("xsite")) {
		t.Errorf("the prompt must say what is deleted:\n%s", out)
	}
	if _, err := os.Stat(e.layout().SiteDir("xsite")); err != nil {
		t.Fatal("cancelled remove deleted the site")
	}

	if _, err := e.sitectl("", "site", "remove", "xsite"); err == nil {
		t.Error("no answer (EOF) must cancel")
	}

	if out, err := e.sitectl("xsite\n", "site", "remove", "xsite"); err != nil || !strings.Contains(out, "удалён") {
		t.Errorf("confirmed remove: %v\n%s", err, out)
	}
	if _, err := os.Stat(e.layout().SiteDir("xsite")); err == nil {
		t.Error("the site is still there")
	}

	e.must("site", "add", "y.ru", "--slug", "ysite")
	e.must("site", "remove", "ysite", "--yes")
}

func TestBrokenServerConfig(t *testing.T) {
	e := newEnv(t)
	l := e.layout()
	if err := os.MkdirAll(l.EtcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.ConfigFile(), []byte("version: 1\nphp: {default: '9.9'}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.sitectl("", "site", "list"); err == nil || !strings.Contains(err.Error(), "php.default") {
		t.Errorf("a broken config.yaml must stop the command: %v", err)
	}
}

func TestDebugCompose(t *testing.T) {
	e := newEnv(t)
	l := e.layout()
	if err := os.MkdirAll(l.SiteDir("shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := l.SiteFile("shop")
	if err := os.WriteFile(file, []byte("version: 1\nslug: shop\ndomains: {primary: shop.ru}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	www := filepath.Join(e.root, "files")
	if err := os.MkdirAll(filepath.Join(www, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(www, "public", "index.php"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	out := e.must("debug", "compose", file, "--uid", "1005", "--gid", "1006", "--www", www)
	for _, want := range []string{`user: "1005:1006"`, "SITECTL_WEBROOT: /app/public", "container_name: shop", "name: sitectl-shop"} {
		if !strings.Contains(out, want) {
			t.Errorf("compose has no %q:\n%s", want, out)
		}
	}
	if _, err := e.sitectl("", "debug", "compose", filepath.Join(e.root, "missing.yaml")); err == nil {
		t.Error("a missing file must be an error")
	}
}

func TestUnknownCommand(t *testing.T) {
	e := newEnv(t)
	if _, err := e.sitectl("", "nope"); err == nil {
		t.Error("an unknown command must be an error")
	}
}

func TestExecuteExitCode(t *testing.T) {
	newEnv(t)
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"sitectl", "nope"}
	if code := Execute("v"); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
}

func TestExperimentUsers(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "x.ru", "--slug", "xsite")

	u := experimentUsers(e.layout())
	if _, err := u.Lookup("xsite"); err != nil {
		t.Errorf("users of existing sites must be known under SITECTL_ROOT: %v", err)
	}
	if _, err := u.Lookup("other"); err == nil {
		t.Error("unknown user")
	}
}
