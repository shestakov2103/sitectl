package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/docker/dockertest"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/render"
	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/system"
)

var ctx = context.Background()

type fixture struct {
	app   *App
	sim   *dockertest.Sim
	users *system.StaticUsers
	out   *bytes.Buffer
	cfg   *registry.Config
}

// newFixture is an app on a temporary layout with simulated docker; with init it runs InitStack first.
func newFixture(t *testing.T, init bool) *fixture {
	t.Helper()
	l := registry.LayoutAt(t.TempDir())
	sim := dockertest.New()
	users := &system.StaticUsers{UID: 1001, GID: 1001}
	out := &bytes.Buffer{}
	f := &fixture{
		app: &App{
			Layout: l, Docker: &docker.Client{R: sim}, Users: users, Out: out,
			ReadyTimeout: time.Second,
			Now:          func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) },
		},
		sim: sim, users: users, out: out,
	}
	if init {
		if err := f.app.InitStack(ctx, StackOptions{Email: "admin@example.ru"}); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := f.app.Config()
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = cfg
	return f
}

func (f *fixture) add(t *testing.T, opt AddOptions) *registry.Site {
	t.Helper()
	s, err := f.app.AddSite(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestInitStack(t *testing.T) {
	f := newFixture(t, true)
	l := f.app.Layout

	if f.cfg.ACMEEmail != "admin@example.ru" {
		t.Errorf("email not saved: %q", f.cfg.ACMEEmail)
	}
	for path, mode := range map[string]os.FileMode{
		l.MySQLRootPasswordFile(): 0o600, l.ACMEFile(): 0o600, l.StackComposeFile(): 0o600, l.TraefikConfigFile(): 0o644,
	} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v, want mode %o", path, err, mode)
		}
	}
	password, _ := os.ReadFile(l.MySQLRootPasswordFile())
	if len(password) != 32 {
		t.Errorf("root password length %d", len(password))
	}
	if !f.sim.Ran("docker compose -f " + l.StackComposeFile() + " up") {
		t.Error("the stack was not started")
	}

	// a second run keeps the password and the email
	if err := f.app.InitStack(ctx, StackOptions{}); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(l.MySQLRootPasswordFile())
	cfg, _ := f.app.Config()
	if string(again) != string(password) || cfg.ACMEEmail != "admin@example.ru" {
		t.Error("init again changed the root password or the email")
	}
	if journal, _ := os.ReadFile(l.LogFile); !strings.Contains(string(journal), "root init:") {
		t.Errorf("journal: %q", journal)
	}
}

// A server of an older sitectl: MySQL wrote binary logs; init turns them off and deletes the old files.
func TestInitStackRemovesBinlogs(t *testing.T) {
	f := newFixture(t, true)
	if strings.Contains(f.out.String(), "двоичные логи") {
		t.Errorf("a server without binary logs: %s", f.out)
	}
	stack, _ := os.ReadFile(f.app.Layout.StackComposeFile())
	if !strings.Contains(string(stack), "--disable-log-bin") {
		t.Errorf("binary logs are not off:\n%s", stack)
	}
	f.sim.SetHook(func(c run.Cmd) (string, error, bool) {
		if len(c.Args) > 1 && c.Args[0] == "exec" && strings.Contains(strings.Join(c.Args, " "), "binlog") {
			return "14G\n", nil, true
		}
		return "", nil, false
	})
	if err := f.app.InitStack(ctx, StackOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.out.String(), "старые файлы удалены (14G)") {
		t.Errorf("output:\n%s", f.out)
	}
	f.journalHas(t, "удалены двоичные логи mysql 14G")
}

func TestInitStackRefusesForeignContainers(t *testing.T) {
	f := newFixture(t, false)
	// the old "site" script made "traefik" with docker run, without sitectl labels
	f.sim.Add("traefik", &dockertest.Container{Status: "running"})

	err := f.app.InitStack(ctx, StackOptions{})
	if err == nil || !strings.Contains(err.Error(), "migrate") {
		t.Errorf("a foreign traefik must stop init and point to migrate: %v", err)
	}
	if f.sim.Ran("docker compose") {
		t.Error("nothing may be started over a foreign container")
	}
}

func TestAddSite(t *testing.T) {
	f := newFixture(t, true)
	s := f.add(t, AddOptions{Domain: "Stim-Tricotage.RU"})
	l := f.app.Layout

	if s.Slug != "stim-tricotage" || s.Domains.Primary != "stim-tricotage.ru" || s.PHP.Version != "8.4" || s.Created != "2026-12-01" {
		t.Errorf("site: %+v", s)
	}
	if len(s.Domains.Aliases) != 1 || s.Domains.Aliases[0].Host != "www.stim-tricotage.ru" || s.Domains.Aliases[0].Mode != registry.AliasRedirect {
		t.Errorf("www alias: %+v", s.Domains.Aliases)
	}
	if _, err := f.users.Lookup("stim-tricotage"); err != nil {
		t.Errorf("linux user: %v", err)
	}
	for path, mode := range map[string]os.FileMode{
		l.SiteDir(s.Slug): 0o750, l.WWWDir(s.Slug): 0o750, l.HomeDir(s.Slug): 0o700,
	} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v, want %o", path, err, mode)
		}
	}
	saved, err := registry.LoadSite(l, f.cfg, s.Slug)
	if err != nil || saved.Domains.Primary != "stim-tricotage.ru" {
		t.Errorf("site.yaml: %+v %v", saved, err)
	}
	if !f.sim.Attached("sitectl-stim-tricotage", "traefik") {
		t.Error("traefik is not attached to the network of the site")
	}
	if f.sim.Attached("sitectl-stim-tricotage", "mysql") {
		t.Error("mysql is attached to a site without databases")
	}
	if c := f.sim.Containers["stim-tricotage"]; c == nil || c.Status != "running" {
		t.Errorf("container: %+v", c)
	}
	if !strings.Contains(f.out.String(), "Сайт stim-tricotage работает") {
		t.Errorf("output: %s", f.out)
	}
}

func TestAddSiteOptions(t *testing.T) {
	f := newFixture(t, true)

	s := f.add(t, AddOptions{Domain: "new.shop.ru", Slug: "shop", PHP: "8.3", Memory: "2g", Webroot: "web"})
	if s.Slug != "shop" || len(s.Domains.Aliases) != 0 || s.PHP.Version != "8.3" || s.Memory != "2g" || s.Webroot != "web" {
		t.Errorf("a subdomain gets no www, options are kept: %+v", s)
	}

	s = f.add(t, AddOptions{Domain: "land.ru", Type: registry.TypeStatic, NoWWW: true})
	if s.Type != registry.TypeStatic || s.PHP.Version != "" || len(s.Domains.Aliases) != 0 {
		t.Errorf("static without www: %+v", s)
	}

	s = f.add(t, AddOptions{Domain: "api.ru", Type: registry.TypeApp, App: &registry.App{Image: "node:22-alpine", Command: []string{"node", "server.js"}, Port: 3000}})
	if s.Type != registry.TypeApp || s.App.Port != 3000 {
		t.Errorf("app: %+v", s)
	}
}

func TestAddSiteRefusals(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru"})
	f.sim.Add("taken", &dockertest.Container{Status: "running"})
	f.users.Known["olduser"] = true

	cases := map[string]AddOptions{
		"same slug":         {Domain: "other.ru", Slug: "stim"},
		"same domain":       {Domain: "stim.ru", Slug: "other"},
		"domain is www":     {Domain: "www.stim.ru", Slug: "other"},
		"container exists":  {Domain: "taken.ru"},
		"linux user exists": {Domain: "olduser.ru"},
		"stack container":   {Domain: "x.ru", Slug: "traefik"},
		"bad domain":        {Domain: "-x-"},
		"bad slug":          {Domain: "x.ru", Slug: "X"},
		"unknown php":       {Domain: "x.ru", PHP: "5.6"},
		"app without image": {Domain: "x.ru", Type: registry.TypeApp},
	}
	for name, opt := range cases {
		if _, err := f.app.AddSite(ctx, opt); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	slugs, _ := registry.ListSites(f.app.Layout)
	if len(slugs) != 1 {
		t.Errorf("refusals left sites: %v", slugs)
	}
}

func TestAddSiteNeedsInit(t *testing.T) {
	f := newFixture(t, false)
	if _, err := f.app.AddSite(ctx, AddOptions{Domain: "x.ru"}); !errors.Is(err, ErrNotInitialized) {
		t.Errorf("add before init: %v", err)
	}
}

type failingUsers struct{ system.StaticUsers }

func (failingUsers) Create(context.Context, string, string) (system.Account, error) {
	return system.Account{}, errors.New("useradd failed")
}

func TestAddSiteRollsBack(t *testing.T) {
	f := newFixture(t, true)
	f.app.Users = &failingUsers{}
	if _, err := f.app.AddSite(ctx, AddOptions{Domain: "x.ru"}); err == nil {
		t.Fatal("want the useradd error")
	}
	if _, err := os.Stat(f.app.Layout.SiteDir("x")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder of a failed site is left: %v", err)
	}
}

func TestAddSiteKeepsSiteWhenStartFails(t *testing.T) {
	f := newFixture(t, true)
	f.sim.FailUp = "Error: pull access denied"
	_, err := f.app.AddSite(ctx, AddOptions{Domain: "x.ru", Slug: "xsite"})
	if err == nil || !strings.Contains(err.Error(), "pull access denied") {
		t.Fatalf("want the compose error: %v", err)
	}
	// the site is saved: the problem is fixed and "apply" is run, no need to add again
	if _, err := registry.LoadSite(f.app.Layout, f.cfg, "xsite"); err != nil {
		t.Errorf("site.yaml must stay: %v", err)
	}
	f.sim.FailUp = ""
	if err := f.app.Apply(ctx, "xsite"); err != nil {
		t.Errorf("apply after the fix: %v", err)
	}
}

func TestApplyChecksProject(t *testing.T) {
	f := newFixture(t, true)
	s := f.add(t, AddOptions{Domain: "x.ru", Slug: "xsite"})
	l := f.app.Layout

	// without .config/ nothing is checked
	if f.sim.Ran("docker run") {
		t.Error("a site without .config/ was checked")
	}

	if err := os.MkdirAll(l.WWWDir(s.Slug)+"/.config", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.WWWDir(s.Slug)+"/.config/rules.caddy", []byte("broken {"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.sim.FailRun = `"error":"Caddyfile:3 - unexpected token"`
	compose := l.ComposeFile(s.Slug)
	before, _ := os.ReadFile(compose)

	// a changed site.yaml with broken rules: nothing is written or restarted
	saved, _ := registry.LoadSite(l, f.cfg, s.Slug)
	saved.Memory = "2g"
	if err := registry.SaveSite(l, f.cfg, saved); err != nil {
		t.Fatal(err)
	}
	f.sim.Calls = nil
	err := f.app.Apply(ctx, s.Slug)
	if err == nil || !strings.Contains(err.Error(), "работает на прежних настройках") {
		t.Fatalf("broken rules: %v", err)
	}
	if after, _ := os.ReadFile(compose); string(after) != string(before) {
		t.Error("compose.yaml was rewritten despite broken rules")
	}
	if f.sim.Ran("docker compose") {
		t.Error("the container was touched despite broken rules")
	}
	if err := f.app.Restart(ctx, s.Slug); err == nil {
		t.Error("restart with broken rules must fail")
	}

	f.sim.FailRun = ""
	if err := f.app.Apply(ctx, s.Slug); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(compose); !strings.Contains(string(after), "mem_limit: 2g") {
		t.Error("compose.yaml not updated after the fix")
	}
}

func TestStartStop(t *testing.T) {
	f := newFixture(t, true)
	s := f.add(t, AddOptions{Domain: "x.ru", Slug: "xsite"})

	if err := f.app.Stop(ctx, s.Slug); err != nil {
		t.Fatal(err)
	}
	if c := f.sim.Containers["xsite"]; c.Status != "exited" {
		t.Errorf("stopped: %+v", c)
	}
	saved, _ := registry.LoadSite(f.app.Layout, f.cfg, s.Slug)
	if saved.Enabled {
		t.Error("enabled: false must be saved, so the site stays off after a reboot")
	}
	st, _ := f.app.Status(ctx)
	if st[0].State != "stopped" {
		t.Errorf("status: %+v", st[0])
	}
	if err := f.app.Restart(ctx, s.Slug); err == nil {
		t.Error("restart of a disabled site must say it is disabled")
	}

	if err := f.app.Start(ctx, s.Slug); err != nil {
		t.Fatal(err)
	}
	if c := f.sim.Containers["xsite"]; c.Status != "running" {
		t.Errorf("started: %+v", c)
	}
}

func TestRemove(t *testing.T) {
	f := newFixture(t, true)
	s := f.add(t, AddOptions{Domain: "x.ru", Slug: "xsite"})

	if err := f.app.Remove(ctx, s.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.app.Layout.SiteDir(s.Slug)); !errors.Is(err, os.ErrNotExist) {
		t.Error("folder left")
	}
	if _, ok := f.sim.Containers["xsite"]; ok {
		t.Error("container left")
	}
	if _, ok := f.sim.Networks["sitectl-xsite"]; ok {
		t.Error("network left")
	}
	if _, err := f.users.Lookup("xsite"); err == nil {
		t.Error("linux user left")
	}
	if _, ok := f.sim.Containers["traefik"]; !ok {
		t.Error("removing a site must not touch traefik")
	}

	// the domain is free again
	f.add(t, AddOptions{Domain: "x.ru", Slug: "xsite2"})
}

func TestRemoveKeepsExplicitUser(t *testing.T) {
	f := newFixture(t, true)
	s := f.add(t, AddOptions{Domain: "x.ru", Slug: "xsite"})

	// a site moved from the old script names its existing user explicitly
	saved, _ := registry.LoadSite(f.app.Layout, f.cfg, s.Slug)
	saved.Access.User = "xsite"
	if err := registry.SaveSite(f.app.Layout, f.cfg, saved); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Remove(ctx, s.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := f.users.Lookup("xsite"); err != nil {
		t.Error("an explicit user existed before the site and must be kept")
	}
}

func TestInitReconnectsSites(t *testing.T) {
	f := newFixture(t, true)
	s := f.add(t, AddOptions{Domain: "x.ru", Slug: "xsite"})

	// the stack recreated: traefik loses the site networks
	_, _ = f.sim.Run(ctx, runCmd("docker", "compose", "-f", f.app.Layout.StackComposeFile(), "down"))
	if f.sim.Attached(s.Network(), "traefik") {
		t.Fatal("simulation: down must detach")
	}
	if err := f.app.InitStack(ctx, StackOptions{}); err != nil {
		t.Fatal(err)
	}
	if !f.sim.Attached(s.Network(), "traefik") {
		t.Error("init must attach traefik to the networks of sites again")
	}
}

func TestStatus(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "a.ru", Slug: "asite"})
	f.add(t, AddOptions{Domain: "b.ru", Slug: "bsite"})
	f.sim.Containers["bsite"].Health = "unhealthy"

	// a broken site.yaml is listed with its error
	if err := os.MkdirAll(f.app.Layout.SiteDir("csite"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.app.Layout.SiteFile("csite"), []byte("version: 1\nslug: csite\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := f.app.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 3 || st[0].State != "running" || st[1].State != "unhealthy" || st[2].Err == nil || st[2].State != "none" {
		t.Errorf("status: %+v", st)
	}
}

func TestBufferPool(t *testing.T) {
	tests := map[int64]string{
		1 << 30:                 "256M",
		2 << 30:                 "512M",
		4 << 30:                 "1024M",
		300 << 20:               "128M",
		(3 << 30) + (100 << 20): "768M",
	}
	for mem, want := range tests {
		if got := bufferPool(mem); got != want {
			t.Errorf("bufferPool(%d MB) = %s, want %s", mem>>20, got, want)
		}
	}
}

func TestNewPassword(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		p := NewPassword(24)
		if len(p) != 24 || strings.Trim(p, passwordChars) != "" || seen[p] {
			t.Fatalf("password %q", p)
		}
		seen[p] = true
	}
}

func TestContainerState(t *testing.T) {
	tests := []struct {
		exists         bool
		status, health string
		want           string
	}{
		{false, "", "", "none"},
		{true, "exited", "", "stopped"},
		{true, "running", "starting", "starting"},
		{true, "running", "unhealthy", "unhealthy"},
		{true, "running", "healthy", "running"},
		{true, "running", "", "running"},
	}
	for _, tt := range tests {
		if got := containerState(tt.exists, tt.status, tt.health); got != tt.want {
			t.Errorf("%+v = %s", tt, got)
		}
	}
}

func TestStackLabelsUsedForRefusal(t *testing.T) {
	// the labels init checks are the ones the stack compose puts on the containers
	out, err := render.StackCompose(registry.DefaultConfig(), registry.DefaultLayout())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), render.RoleLabel+": "+render.RoleTraefik) {
		t.Error("stack compose has no role label")
	}
}

func runCmd(name string, args ...string) run.Cmd {
	return run.Cmd{Name: name, Args: args}
}
