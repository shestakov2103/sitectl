package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fullSite = `
version: 1
slug: stim
type: php
domains:
  primary: stim-tricotage.ru
  aliases:
    - host: www.stim-tricotage.ru
    - host: new.stim-tricotage.ru
      mode: serve
php:
  version: "8.3"
cron:
  enabled: true
  overlapping: true
database:
  names: [stim__main]
  env: true
access:
  sftp: true
  keys:
    - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample ivan@laptop
git:
  url: git@github.com:owner/stim.git
mail:
  mode: site
  host: smtp.yandex.ru
  port: 465
  user: noreply@stim-tricotage.ru
env:
  APP_ENV: production
created: 2026-12-01
`

func TestParseSiteDefaults(t *testing.T) {
	cfg := DefaultConfig()
	s, err := ParseSite([]byte(fullSite), cfg)
	if err != nil {
		t.Fatal(err)
	}

	if !s.Enabled {
		t.Error("enabled must default to true")
	}
	if s.Memory != "1g" {
		t.Errorf("memory = %q, want the php default 1g", s.Memory)
	}
	if s.Domains.Aliases[0].Mode != AliasRedirect {
		t.Errorf("alias mode = %q, want redirect by default", s.Domains.Aliases[0].Mode)
	}
	if s.Git.Branch != "main" {
		t.Errorf("git.branch = %q", s.Git.Branch)
	}
	if s.Mail.TLS != "smtps" || s.Mail.From != "noreply@stim-tricotage.ru" {
		t.Errorf("mail defaults: %+v", s.Mail)
	}
	if s.LinuxUser() != "stim" || s.DBUser() != "stim" {
		t.Errorf("user = %q, db user = %q", s.LinuxUser(), s.DBUser())
	}

	if got := strings.Join(s.ServeHosts(), ","); got != "stim-tricotage.ru,new.stim-tricotage.ru" {
		t.Errorf("ServeHosts = %s", got)
	}
	if got := strings.Join(s.RedirectHosts(), ","); got != "www.stim-tricotage.ru" {
		t.Errorf("RedirectHosts = %s", got)
	}
}

func TestParseSiteMinimal(t *testing.T) {
	cfg := DefaultConfig()
	s, err := ParseSite([]byte("version: 1\nslug: land\ntype: static\ndomains:\n  primary: land.ru\n"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if s.Memory != "128m" || s.PHP.Version != "" || s.Mail.Mode != MailServer {
		t.Errorf("static defaults: memory %q, php %q, mail %q", s.Memory, s.PHP.Version, s.Mail.Mode)
	}
}

func TestParseSiteUnknownField(t *testing.T) {
	_, err := ParseSite([]byte("version: 1\nslug: stim\ndomains:\n  primary: a.ru\nmemroy: 1g\n"), DefaultConfig())
	if err == nil || !strings.Contains(err.Error(), "memroy") {
		t.Fatalf("a typo in a field name must be an error, got %v", err)
	}
}

func TestValidateErrors(t *testing.T) {
	cfg := DefaultConfig()
	tests := map[string]string{
		"bad slug":          "slug: Stim\ndomains: {primary: a.ru}",
		"unknown php":       "slug: stim\ndomains: {primary: a.ru}\nphp: {version: '7.4'}",
		"domain not normal": "slug: stim\ndomains: {primary: A.ru}",
		"duplicate domain":  "slug: stim\ndomains: {primary: a.ru, aliases: [{host: a.ru}]}",
		"bad alias mode":    "slug: stim\ndomains: {primary: a.ru, aliases: [{host: b.ru, mode: proxy}]}",
		"webroot escapes":   "slug: stim\ndomains: {primary: a.ru}\nwebroot: ../etc",
		"webroot absolute":  "slug: stim\ndomains: {primary: a.ru}\nwebroot: /etc",
		"bad memory":        "slug: stim\ndomains: {primary: a.ru}\nmemory: 1tb",
		"foreign database":  "slug: stim\ndomains: {primary: a.ru}\ndatabase: {names: [shop__main]}",
		"db env without db": "slug: stim\ndomains: {primary: a.ru}\ndatabase: {env: true}",
		"bad key":           "slug: stim\ndomains: {primary: a.ru}\naccess: {keys: ['hello']}",
		"bad git url":       "slug: stim\ndomains: {primary: a.ru}\ngit: {url: 'ftp://x'}",
		"reserved env":      "slug: stim\ndomains: {primary: a.ru}\nenv: {HOME: /root}",
		"sitectl env":       "slug: stim\ndomains: {primary: a.ru}\nenv: {SITECTL_CRON: '0'}",
		"db env conflict":   "slug: stim\ndomains: {primary: a.ru}\ndatabase: {names: [stim__main], env: true}\nenv: {DB_HOST: x}",
		"site mail no host": "slug: stim\ndomains: {primary: a.ru}\nmail: {mode: site, port: 465, user: u@a.ru}",
		"app without image": "slug: api\ntype: app\ndomains: {primary: a.ru}\napp: {port: 3000}",
		"app block on php":  "slug: stim\ndomains: {primary: a.ru}\napp: {image: node, port: 3000}",
		"bad type":          "slug: stim\ntype: python\ndomains: {primary: a.ru}",
		"bad created":       "slug: stim\ndomains: {primary: a.ru}\ncreated: yesterday",
	}
	for name, body := range tests {
		if _, err := ParseSite([]byte("version: 1\n"+body+"\n"), cfg); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestValidateMigratedNames(t *testing.T) {
	// a site moved from the old script keeps its database and user names
	body := "version: 1\nslug: stim-tricotage\ndomains: {primary: stim-tricotage.ru}\n" +
		"database: {user: stim_tricotage, names: [stim_tricotage]}\naccess: {user: stim-tricotage}\n"
	if _, err := ParseSite([]byte(body), DefaultConfig()); err != nil {
		t.Fatal(err)
	}
}

func TestValidateReportsAllErrors(t *testing.T) {
	_, err := ParseSite([]byte("version: 1\nslug: Stim\ndomains: {primary: A.ru}\nmemory: x\n"), DefaultConfig())
	if err == nil {
		t.Fatal("want errors")
	}
	if n := strings.Count(err.Error(), "\n") + 1; n < 3 {
		t.Errorf("want all three problems reported, got %d: %v", n, err)
	}
}

func TestSaveLoadSite(t *testing.T) {
	l := LayoutAt(t.TempDir())
	cfg := DefaultConfig()

	s, err := ParseSite([]byte(fullSite), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSite(l, cfg, s); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(l.SiteFile("stim"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("site.yaml mode = %o, want 600", info.Mode().Perm())
	}

	got, err := LoadSite(l, cfg, "stim")
	if err != nil {
		t.Fatal(err)
	}
	if got.Domains.Primary != s.Domains.Primary || len(got.Domains.Aliases) != 2 || got.Mail.Host != "smtp.yandex.ru" {
		t.Errorf("round trip changed the site: %+v", got)
	}

	slugs, err := ListSites(l)
	if err != nil || len(slugs) != 1 || slugs[0] != "stim" {
		t.Errorf("ListSites = %v, %v", slugs, err)
	}
}

func TestLoadSiteWrongFolder(t *testing.T) {
	l := LayoutAt(t.TempDir())
	cfg := DefaultConfig()
	s, _ := ParseSite([]byte(fullSite), cfg)
	if err := SaveSite(l, cfg, s); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(l.SiteDir("stim"), l.SiteDir("other")); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSite(l, cfg, "other"); err == nil {
		t.Error("a slug that does not match the folder must be an error")
	}
	if _, err := LoadSite(l, cfg, "missing"); err == nil {
		t.Error("a missing site must be an error")
	}
}

func TestLoadConfig(t *testing.T) {
	l := LayoutAt(t.TempDir())

	cfg, err := LoadConfig(l)
	if err != nil || cfg.PHP.Default != "8.4" {
		t.Fatalf("missing config.yaml must give the defaults: %+v, %v", cfg, err)
	}

	cfg.ACMEEmail = "admin@example.ru"
	cfg.Mail = &SMTP{Host: "smtp.yandex.ru", Port: 465, TLS: "smtps", User: "noreply@example.ru", From: "noreply@example.ru"}
	if err := SaveConfig(l, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(l)
	if err != nil || got.ACMEEmail != "admin@example.ru" || got.Mail.Host != "smtp.yandex.ru" {
		t.Fatalf("round trip: %+v, %v", got, err)
	}

	if err := os.WriteFile(l.ConfigFile(), []byte("version: 1\nphp: {versions: ['8.4'], default: '8.3'}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(l); err == nil {
		t.Error("a default PHP version outside the list must be an error")
	}
}

func TestSecrets(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secrets.env")

	empty, err := LoadSecrets(file)
	if err != nil || len(empty) != 0 {
		t.Fatalf("missing file: %v, %v", empty, err)
	}

	s := Secrets{SecretDBPassword: "p@ss=word", SecretSMTPPassword: "x"}
	if err := s.Save(file); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSecrets(file)
	if err != nil || got[SecretDBPassword] != "p@ss=word" || got[SecretSMTPPassword] != "x" {
		t.Fatalf("round trip: %v, %v", got, err)
	}

	if err := (Secrets{"A": "line\nbreak"}).Save(file); err == nil {
		t.Error("a value with a line break must be refused")
	}
}

func TestParseMemory(t *testing.T) {
	tests := map[string]int64{"512m": 512 << 20, "1g": 1 << 30, "2G": 2 << 30, "64k": 64 << 10}
	for in, want := range tests {
		if got, err := ParseMemory(in); err != nil || got != want {
			t.Errorf("ParseMemory(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "0m", "1", "1tb", "-1g", "1.5g"} {
		if _, err := ParseMemory(in); err == nil {
			t.Errorf("ParseMemory(%q) = nil error", in)
		}
	}
}

func TestConfigValidateErrors(t *testing.T) {
	tests := map[string]func(c *Config){
		"version":        func(c *Config) { c.Version = 2 },
		"no php":         func(c *Config) { c.PHP.Versions = nil },
		"default not in": func(c *Config) { c.PHP.Default = "7.4" },
		"no registry":    func(c *Config) { c.Images.Registry = "" },
		"bad email":      func(c *Config) { c.ACMEEmail = "admin" },
		"bad timezone":   func(c *Config) { c.Timezone = "Mars/Base" },
		"smtp no host":   func(c *Config) { c.Mail = &SMTP{Port: 465, TLS: "smtps", User: "a@b.ru", From: "a@b.ru"} },
		"smtp bad port": func(c *Config) {
			c.Mail = &SMTP{Host: "smtp.b.ru", Port: 70000, TLS: "smtps", User: "a@b.ru", From: "a@b.ru"}
		},
		"smtp bad tls": func(c *Config) {
			c.Mail = &SMTP{Host: "smtp.b.ru", Port: 465, TLS: "ssl", User: "a@b.ru", From: "a@b.ru"}
		},
		"smtp no user": func(c *Config) { c.Mail = &SMTP{Host: "smtp.b.ru", Port: 465, TLS: "smtps", From: "a@b.ru"} },
		"smtp bad from": func(c *Config) {
			c.Mail = &SMTP{Host: "smtp.b.ru", Port: 465, TLS: "smtps", User: "a@b.ru", From: "robot"}
		},
		"bad port":       func(c *Config) { c.Traefik.HTTPSPort = 0 },
		"bad stack name": func(c *Config) { c.Stack.MySQL = "My SQL" },
	}
	for name, change := range tests {
		c := DefaultConfig()
		change(c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if err := DefaultConfig().Validate(); err != nil {
		t.Errorf("the default config must be valid: %v", err)
	}
}

func TestConfigMailDefaults(t *testing.T) {
	l := LayoutAt(t.TempDir())
	if err := os.MkdirAll(l.EtcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "version: 1\nphp: {versions: ['8.4'], default: '8.4'}\nimages: {registry: ghcr.io/x}\n" +
		"mail: {host: smtp.yandex.ru, port: 465, user: robot@example.ru}\n"
	if err := os.WriteFile(l.ConfigFile(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(l)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mail.TLS != "smtps" || cfg.Mail.From != "robot@example.ru" {
		t.Errorf("server mail defaults: %+v", cfg.Mail)
	}
}

func TestConfigUnknownField(t *testing.T) {
	l := LayoutAt(t.TempDir())
	if err := os.MkdirAll(l.EtcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.ConfigFile(), []byte("version: 1\nacme_emial: a@b.ru\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(l); err == nil || !strings.Contains(err.Error(), "acme_emial") {
		t.Errorf("a typo in config.yaml must be an error: %v", err)
	}
}

func TestSecretsBadLine(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secrets.env")
	if err := os.WriteFile(file, []byte("# comment\n\nDB_PASSWORD=x\nnot a pair\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSecrets(file); err == nil || !strings.Contains(err.Error(), ":4:") {
		t.Errorf("a broken line must be reported with its number: %v", err)
	}
	if err := (Secrets{"bad key": "x"}).Save(file); err == nil {
		t.Error("a bad key must be refused")
	}
}

func TestSiteHelpers(t *testing.T) {
	s, err := ParseSite([]byte("version: 1\nslug: api\ntype: app\ndomains: {primary: api.ru}\napp: {image: node, port: 3000}\n"), DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if s.Port() != 3000 || s.Network() != "sitectl-api" || s.Memory != "512m" {
		t.Errorf("app: port %d, network %s, memory %s", s.Port(), s.Network(), s.Memory)
	}
	cfg := DefaultConfig()
	if cfg.PHPImage("8.3") != "ghcr.io/shestakov2103/sitectl-php:8.3" || cfg.StaticImage() != "ghcr.io/shestakov2103/sitectl-static:latest" {
		t.Errorf("images: %s %s", cfg.PHPImage("8.3"), cfg.StaticImage())
	}
}

func TestWriteFileAtomicKeepsOldOnError(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.yaml")
	if err := WriteFileAtomic(file, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(file, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != "new" {
		t.Errorf("content %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temporary files are left: %v", entries)
	}
	// a folder in place of the file: the write fails, nothing is left behind
	if err := WriteFileAtomic(dir, []byte("x"), 0o600); err == nil {
		t.Error("writing over a folder must fail")
	}
}
