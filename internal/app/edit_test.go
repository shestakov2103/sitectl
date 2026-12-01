package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
)

func (f *fixture) site(t *testing.T, slug string) *registry.Site {
	t.Helper()
	s, err := registry.LoadSite(f.app.Layout, f.cfg, slug)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *fixture) compose(t *testing.T, slug string) string {
	t.Helper()
	data, err := os.ReadFile(f.app.Layout.ComposeFile(slug))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDomains(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	f.add(t, AddOptions{Domain: "shop.ru", Slug: "shop"})

	if err := f.app.AddDomain(ctx, "stim", "Stim-Tricotage.RU", registry.AliasServe); err != nil {
		t.Fatal(err)
	}
	if err := f.app.AddDomain(ctx, "stim", "старый-стим.рф", registry.AliasRedirect); err != nil {
		t.Fatal(err)
	}
	rf, _ := naming.NormalizeDomain("старый-стим.рф")
	s := f.site(t, "stim")
	if len(s.Domains.Aliases) != 3 || s.Domains.Aliases[1] != (registry.Alias{Host: "stim-tricotage.ru", Mode: registry.AliasServe}) ||
		s.Domains.Aliases[2].Host != rf || !strings.HasPrefix(rf, "xn--") {
		t.Errorf("aliases: %+v", s.Domains.Aliases)
	}
	if c := f.compose(t, "stim"); !strings.Contains(c, "stim-tricotage.ru") || !strings.Contains(c, rf) {
		t.Errorf("the new domains are not in compose.yaml:\n%s", c)
	}

	for _, c := range []struct{ slug, host string }{{"stim", "stim.ru"}, {"stim", "www.stim.ru"}, {"stim", "shop.ru"}, {"stim", "not a domain"}} {
		if err := f.app.AddDomain(ctx, c.slug, c.host, registry.AliasServe); err == nil {
			t.Errorf("%s accepted for %s", c.host, c.slug)
		}
	}

	if err := f.app.SetPrimary(ctx, "stim", "stim-tricotage.ru"); err != nil {
		t.Fatal(err)
	}
	s = f.site(t, "stim")
	if s.Domains.Primary != "stim-tricotage.ru" || s.Domains.Aliases[0] != (registry.Alias{Host: "stim.ru", Mode: registry.AliasRedirect}) ||
		len(s.Domains.Aliases) != 3 {
		t.Errorf("primary: %+v", s.Domains)
	}
	if err := f.app.RemoveDomain(ctx, "stim", "stim-tricotage.ru"); err == nil || !strings.Contains(err.Error(), "основной") {
		t.Errorf("removing the primary: %v", err)
	}
	if err := f.app.RemoveDomain(ctx, "stim", "stim.ru"); err != nil {
		t.Fatal(err)
	}
	if err := f.app.RemoveDomain(ctx, "stim", "stim.ru"); err == nil {
		t.Error("removing a missing domain")
	}
	f.journalHas(t, "domain primary: stim stim-tricotage.ru")
}

func TestSetSiteValue(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	f.add(t, AddOptions{Domain: "land.ru", Slug: "land", Type: registry.TypeStatic})

	for kv, check := range map[[2]string]func(*registry.Site) bool{
		{"memory", "2g"}:      func(s *registry.Site) bool { return s.Memory == "2g" },
		{"cpus", "1.5"}:       func(s *registry.Site) bool { return s.CPUs == 1.5 },
		{"webroot", "/web/"}:  func(s *registry.Site) bool { return s.Webroot == "web" },
		{"cron", "off"}:       func(s *registry.Site) bool { return !s.Cron.Enabled },
		{"overlapping", "on"}: func(s *registry.Site) bool { return s.Cron.Overlapping },
	} {
		if err := f.app.SetSiteValue(ctx, "stim", kv[0], kv[1]); err != nil {
			t.Errorf("%v: %v", kv, err)
			continue
		}
		if !check(f.site(t, "stim")) {
			t.Errorf("%v not saved", kv)
		}
	}
	if c := f.compose(t, "stim"); !strings.Contains(c, "mem_limit: 2g") || !strings.Contains(c, "cpus: 1.5") {
		t.Errorf("limits not applied:\n%s", c)
	}

	f.cfg.PHP.Versions = []string{"8.3", "8.4"}
	if err := registry.SaveConfig(f.app.Layout, f.cfg); err != nil {
		t.Fatal(err)
	}
	if err := f.app.SetSiteValue(ctx, "stim", "php", "8.3"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.compose(t, "stim"), "sitectl-php:8.3") {
		t.Error("the PHP image did not change")
	}

	for _, kv := range [][3]string{{"stim", "php", "7.4"}, {"stim", "memory", "lots"}, {"stim", "cpus", "1.5x"},
		{"stim", "webroot", "../etc"}, {"stim", "cron", "maybe"}, {"stim", "color", "red"}, {"land", "php", "8.4"}} {
		if err := f.app.SetSiteValue(ctx, kv[0], kv[1], kv[2]); err == nil {
			t.Errorf("%v accepted", kv)
		}
	}
	if s := f.site(t, "stim"); s.PHP.Version != "8.3" || s.Memory != "2g" {
		t.Errorf("a refused value changed the site: %+v", s)
	}
}

func TestUpdateSiteRollsBack(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	before, _ := os.ReadFile(f.app.Layout.SiteFile("stim"))
	compose := f.compose(t, "stim")

	f.sim.FailUp = "Error response from daemon: no space left on device"
	err := f.app.SetSiteValue(ctx, "stim", "memory", "3g")
	// the simulated docker fails every time: the old file is back even though it could not be applied either
	if err == nil || !strings.Contains(err.Error(), "прежние настройки возвращены") {
		t.Fatalf("want a rollback: %v", err)
	}
	after, _ := os.ReadFile(f.app.Layout.SiteFile("stim"))
	if string(after) != string(before) {
		t.Errorf("site.yaml not restored:\n%s", after)
	}
	if f.compose(t, "stim") != compose {
		t.Error("compose.yaml kept the refused settings")
	}
	f.sim.FailUp = ""

	// a broken .config/ stops before anything changes: the message says the site runs on the old settings
	dir := filepath.Join(f.app.Layout.WWWDir("stim"), ".config")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "rules.caddy"), []byte("broken {"), 0o644)
	f.sim.FailRun = "Error: unrecognized directive"
	err = f.app.SetSiteValue(ctx, "stim", "memory", "3g")
	if err == nil || !strings.Contains(err.Error(), "работает на прежних настройках") {
		t.Errorf("broken config: %v", err)
	}
	if after, _ := os.ReadFile(f.app.Layout.SiteFile("stim")); string(after) != string(before) {
		t.Error("site.yaml not restored after a failed check")
	}
}

func TestReplaceSite(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	data, _ := os.ReadFile(f.app.Layout.SiteFile("stim"))

	edited := strings.Replace(string(data), "memory: 1g", "memory: 768m", 1)
	if edited == string(data) {
		t.Fatalf("no memory line:\n%s", data)
	}
	if err := f.app.ReplaceSite(ctx, "stim", []byte(edited)); err != nil {
		t.Fatal(err)
	}
	if f.site(t, "stim").Memory != "768m" {
		t.Error("not saved")
	}

	for name, bad := range map[string]string{
		"slug":    strings.Replace(edited, "slug: stim", "slug: other", 1),
		"typo":    edited + "memroy: 1g\n",
		"type":    strings.Replace(edited, "type: php", "type: static", 1),
		"user":    strings.Replace(edited, "access:\n", "access:\n    user: root\n", 1),
		"no yaml": "{{{",
	} {
		if err := f.app.ReplaceSite(ctx, "stim", []byte(bad)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if f.site(t, "stim").Memory != "768m" {
		t.Error("a refused edit changed the site")
	}
}

func TestCronJobs(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	info, err := f.app.CronJobs(ctx, "stim")
	if err != nil || len(info.Jobs) != 0 || !info.Enabled {
		t.Fatalf("no crontab: %+v %v", info, err)
	}

	dir := filepath.Join(f.app.Layout.WWWDir("stim"), ".config")
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "crontab"),
		[]byte("*/5 * * * * php artisan schedule:run\n0 3 * * * php cleanup.php\n0 0 L * * php last.php\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.sim.Hook = func(c run.Cmd) (string, error, bool) {
		if c.Args[0] != "logs" {
			return "", nil, false
		}
		_, _ = io.WriteString(c.Stdout, strings.Join([]string{
			`2026-12-01T08:55:00Z time="2026-12-01T08:55:00Z" level=info msg="job succeeded" job.command="php artisan schedule:run"`,
			`2026-12-01T00:00:01Z time="2026-12-01T00:00:01Z" level=error msg="error running command: exit status 2" job.command="php cleanup.php"`,
			`2026-12-01T09:00:00Z time="2026-12-01T09:00:00Z" level=error msg="error running command: exit status 1" job.command="php artisan schedule:run"`,
			`2026-12-01T09:05:00Z time="2026-12-01T09:05:00Z" level=info msg="job succeeded" job.command="php artisan schedule:run"`,
		}, "\n")+"\n")
		return "", nil, true
	}
	info, err = f.app.CronJobs(ctx, "stim")
	if err != nil || len(info.Jobs) != 3 {
		t.Fatalf("%+v %v", info, err)
	}
	// the fixture clock is 12:00 UTC = 15:00 in Moscow, the time zone of the server
	msk, _ := time.LoadLocation("Europe/Moscow")
	j := info.Jobs[0]
	if !j.Next.Equal(time.Date(2026, 12, 1, 15, 5, 0, 0, msk)) || j.LastFailed ||
		!j.Last.Equal(time.Date(2026, 12, 1, 9, 5, 0, 0, time.UTC)) {
		t.Errorf("schedule:run: next %v last %v failed %v", j.Next, j.Last, j.LastFailed)
	}
	if j := info.Jobs[1]; !j.Next.Equal(time.Date(2026, 12, 2, 3, 0, 0, 0, msk)) || !j.LastFailed {
		t.Errorf("cleanup: %+v", j)
	}
	if j := info.Jobs[2]; j.NextErr == nil || !j.Last.IsZero() {
		t.Errorf("L: %+v", j)
	}
}
