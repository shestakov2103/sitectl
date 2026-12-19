package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/docker/dockertest"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// oldSite writes a site of the old script: site.env and www with the files of a JSmart site.
func oldSite(t *testing.T, l registry.Layout, domain, env string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(l.SitesDir, domain)
	if err := os.MkdirAll(filepath.Join(dir, "www"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "site.env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		p := filepath.Join(dir, "www", name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const stimEnv = `# JSmart site, made by "site add".
DOMAIN=stim-tricotage.ru
HOSTS=stim-tricotage.ru,www.stim-tricotage.ru
SITE_USER=stim-tricotage
SITE_UID=1001
SITE_GID=1001
SITE_USER_CREATED=1
DB_NAME=stim_tricotage
DB_USER=stim_tricotage
DB_PASSWORD=Old0Password0Of0Stim0Site000000
MEMORY=768m
CRON=1
CREATED=2026-11-26
`

// migrateFixture is a server of the old script: foreign traefik and mysql, the root password and certificates in
// /srv, two sites. sitectl is not initialized.
func migrateFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, false)
	l := f.app.Layout
	srv := filepath.Dir(l.SitesDir)
	_ = os.MkdirAll(filepath.Join(srv, "mysql"), 0o700)
	_ = os.MkdirAll(filepath.Join(srv, "traefik"), 0o700)
	_ = os.WriteFile(filepath.Join(srv, "mysql", "root_password"), []byte("OldRootPassword\n"), 0o600)
	_ = os.WriteFile(filepath.Join(srv, "traefik", "acme.json"), []byte(`{"le":{"Certificates":[]}}`), 0o600)
	f.sim.Add("traefik", &dockertest.Container{Status: "running"})
	f.sim.Add("mysql", &dockertest.Container{Status: "running"})
	f.sim.Add("stim-tricotage.ru", &dockertest.Container{Status: "running"})

	oldSite(t, l, "stim-tricotage.ru", stimEnv, map[string]string{
		"index.php":                    "<?php // JSmart",
		"system/caddy/jsmart.caddy":    "# rules",
		"system/vendor/bin/crunz":      "<?php",
		"application/config/email.php": "<?php $config['protocol'] = 'smtp';",
	})
	oldSite(t, l, "test.shop.ru", strings.NewReplacer("stim-tricotage.ru,www.stim-tricotage.ru", "new.shop.ru",
		"DOMAIN=stim-tricotage.ru", "DOMAIN=test.shop.ru", "SITE_USER=stim-tricotage", "SITE_USER=deploy",
		"SITE_USER_CREATED=1", "SITE_USER_CREATED=0", "stim_tricotage", "shop", "CRON=1", "CRON=0").Replace(stimEnv),
		map[string]string{"index.php": "<?php"})

	f.users.Known = map[string]bool{"stim-tricotage": true, "deploy": true}
	f.users.Outsiders = map[string]bool{"stim-tricotage": true, "deploy": true}
	return f
}

func TestParseOldSite(t *testing.T) {
	f := migrateFixture(t)
	o, err := ParseOldSite(filepath.Join(f.app.Layout.SitesDir, "stim-tricotage.ru", "site.env"))
	if err != nil {
		t.Fatal(err)
	}
	if o.Domain != "stim-tricotage.ru" || len(o.Hosts) != 2 || o.User != "stim-tricotage" || !o.UserCreated ||
		o.DBName != "stim_tricotage" || o.DBPassword != "Old0Password0Of0Stim0Site000000" || o.Memory != "768m" || !o.Cron {
		t.Errorf("%+v", o)
	}
	bad := filepath.Join(t.TempDir(), "other.ru", "site.env")
	_ = os.MkdirAll(filepath.Dir(bad), 0o755)
	_ = os.WriteFile(bad, []byte(stimEnv), 0o600)
	if _, err := ParseOldSite(bad); err == nil {
		t.Error("DOMAIN of another folder accepted")
	}
}

func TestPlanMigrate(t *testing.T) {
	f := migrateFixture(t)
	plan, err := f.app.PlanMigrate(ctx, MigrateOptions{Slugs: map[string]string{"test.shop.ru": "shoptest"}})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Stack || plan.OldVolume != "mysql-data" || len(plan.Sites) != 2 {
		t.Fatalf("plan: %+v", plan)
	}
	stim, shop := plan.Sites[0], plan.Sites[1]
	if stim.Err != nil || stim.Slug != "stim-tricotage" || !stim.Rules || !stim.Crontab || len(stim.Warnings) != 0 {
		t.Errorf("stim: %+v", stim)
	}
	s := stim.Site
	if s.Access.User != "stim-tricotage" || s.Database.User != "stim_tricotage" || s.Database.Names[0] != "stim_tricotage" ||
		s.PHP.Version != "8.3" || s.Memory != "768m" || !s.Cron.Enabled || s.Cron.Overlapping || s.Domains.Primary != "stim-tricotage.ru" ||
		s.Domains.Aliases[0] != (registry.Alias{Host: "www.stim-tricotage.ru", Mode: registry.AliasServe}) {
		t.Errorf("stim site: %+v", s)
	}
	// the test copy: its own slug, another primary, cron off, a user of its own and mail() warnings
	if shop.Err != nil || shop.Slug != "shoptest" || shop.Site.Domains.Primary != "new.shop.ru" || shop.Site.Cron.Enabled {
		t.Errorf("shop: %+v %v", shop.Site, shop.Err)
	}
	joined := strings.Join(shop.Warnings, "\n")
	for _, w := range []string{"jsmart.caddy", "создан не скриптом", "mail()"} {
		if !strings.Contains(joined, w) {
			t.Errorf("shop warnings lack %q:\n%s", w, joined)
		}
	}
	// nothing changed by the plan
	if !fileExists(filepath.Join(f.app.Layout.SitesDir, "stim-tricotage.ru", "site.env")) || f.sim.Ran("docker rm") {
		t.Error("the plan changed something")
	}

	// a slug that is taken is an error of that site only
	if err := os.MkdirAll(f.app.Layout.SiteDir("stim-tricotage"), 0o755); err != nil {
		t.Fatal(err)
	}
	plan, _ = f.app.PlanMigrate(ctx, MigrateOptions{})
	if plan.Sites[0].Err == nil || !strings.Contains(plan.Sites[0].Err.Error(), "--slug") || plan.Sites[1].Err != nil {
		t.Errorf("taken slug: %v / %v", plan.Sites[0].Err, plan.Sites[1].Err)
	}
}

func TestMigrate(t *testing.T) {
	f := migrateFixture(t)
	l := f.app.Layout
	plan, err := f.app.PlanMigrate(ctx, MigrateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.app.Migrate(ctx, plan); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}

	// the stack: the old containers replaced, the same password, volume and certificates
	for _, c := range []string{"docker rm --force traefik", "docker rm --force mysql", "docker rm --force stim-tricotage.ru",
		"docker rm --force test.shop.ru"} {
		if !f.sim.Ran(c) {
			t.Errorf("not run: %s", c)
		}
	}
	if pw, _ := os.ReadFile(l.MySQLRootPasswordFile()); string(pw) != "OldRootPassword" {
		t.Errorf("root password %q", pw)
	}
	if acme, _ := os.ReadFile(l.ACMEFile()); !strings.Contains(string(acme), `"le"`) {
		t.Errorf("acme.json %q", acme)
	}
	cfg, _ := f.app.Config()
	if cfg.Stack.MySQLVolume != "mysql-data" {
		t.Errorf("volume %s", cfg.Stack.MySQLVolume)
	}
	stack, _ := os.ReadFile(l.StackComposeFile())
	if !strings.Contains(string(stack), "mysql-data:/var/lib/mysql") {
		t.Errorf("stack compose:\n%s", stack)
	}

	// the site: renamed folder, its settings, the old file kept, rules and cron, the container of sitectl
	if fileExists(filepath.Join(l.SitesDir, "stim-tricotage.ru")) || !fileExists(l.WWWDir("stim-tricotage")+"/index.php") {
		t.Error("the folder was not renamed")
	}
	if st, err := os.Stat(filepath.Join(l.SiteDir("stim-tricotage"), "site.env.migrated")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("site.env.migrated: %v", err)
	}
	secrets, _ := registry.LoadSecrets(l.SecretsFile("stim-tricotage"))
	if secrets[registry.SecretDBPassword] != "Old0Password0Of0Stim0Site000000" {
		t.Errorf("secrets: %v", secrets)
	}
	rules, _ := os.ReadFile(l.WWWDir("stim-tricotage") + "/.config/rules.caddy")
	cron, _ := os.ReadFile(l.WWWDir("stim-tricotage") + "/.config/crontab")
	if string(rules) != jsmartRules || string(cron) != crunzCrontab {
		t.Errorf("rules %q cron %q", rules, cron)
	}
	if !f.sim.Ran("docker compose -f " + l.ComposeFile("stim-tricotage") + " up") {
		t.Error("the site was not started by sitectl")
	}
	compose, _ := os.ReadFile(l.ComposeFile("stim-tricotage"))
	if !strings.Contains(string(compose), "sitectl-php:8.3") {
		t.Errorf("PHP image:\n%s", compose)
	}

	// the user made by the old script is a site user now; one that existed before stays outside
	if f.users.Outsiders["stim-tricotage"] || !f.users.Outsiders["deploy"] {
		t.Errorf("outsiders: %v", f.users.Outsiders)
	}
	if err := os.MkdirAll(l.SSHKeysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.app.SetAccess(ctx, "stim-tricotage", AccessSFTP, true); err != nil {
		t.Errorf("SFTP for an adopted user: %v", err)
	}
	if err := f.app.SetAccess(ctx, "test-shop", AccessShell, true); err == nil || !strings.Contains(err.Error(), "shell на сервере") {
		t.Errorf("SSH for a user outside the group: %v", err)
	}
	f.journalHas(t, "migrate: stim-tricotage.ru → stim-tricotage")

	// nothing is left to move
	if _, err := f.app.PlanMigrate(ctx, MigrateOptions{}); err == nil {
		t.Error("a second migrate found something")
	}
}
