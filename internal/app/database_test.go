package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/mysql/mysqltest"
	"github.com/shestakov2103/sitectl/internal/registry"
)

func newDBFixture(t *testing.T) (*fixture, *mysqltest.Fake) {
	t.Helper()
	f := newFixture(t, true)
	my := mysqltest.New()
	f.app.MySQL = my
	return f, my
}

func secrets(t *testing.T, f *fixture, slug string) registry.Secrets {
	t.Helper()
	s, err := registry.LoadSecrets(f.app.Layout.SecretsFile(slug))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAddDatabase(t *testing.T) {
	f, my := newDBFixture(t)
	s := f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})

	name, err := f.app.AddDatabase(ctx, "stim", "")
	if err != nil || name != "stim__main" {
		t.Fatalf("first database: %q %v", name, err)
	}
	pw := secrets(t, f, "stim")[registry.SecretDBPassword]
	if len(pw) != dbPasswordLength || my.Users["stim"] != pw {
		t.Errorf("user password: secrets %q, mysql %q", pw, my.Users["stim"])
	}
	if strings.Join(my.Grants["stim"], ",") != `stim\_\_%` {
		t.Errorf("grants: %v", my.Grants["stim"])
	}
	if !f.sim.Attached(s.Network(), "mysql") {
		t.Error("mysql must be attached to the network of a site with a database")
	}

	if _, err := f.app.AddDatabase(ctx, "stim", "shop"); err != nil {
		t.Fatal(err)
	}
	if secrets(t, f, "stim")[registry.SecretDBPassword] != pw {
		t.Error("a second database must keep the password")
	}
	saved, _ := registry.LoadSite(f.app.Layout, f.cfg, "stim")
	if strings.Join(saved.Database.Names, ",") != "stim__main,stim__shop" {
		t.Errorf("site.yaml: %v", saved.Database.Names)
	}

	for _, bad := range []string{"main", "Shop", "my-db", "x_y"} {
		if _, err := f.app.AddDatabase(ctx, "stim", bad); err == nil {
			t.Errorf("database %q accepted", bad)
		}
	}
	my.Databases["stim__orphan"] = ""
	if _, err := f.app.AddDatabase(ctx, "stim", "orphan"); err == nil || !strings.Contains(err.Error(), "не записана") {
		t.Errorf("a database left in MySQL must not be taken over silently: %v", err)
	}
	if _, err := f.app.AddDatabase(ctx, "missing", ""); err == nil {
		t.Error("missing site")
	}
}

func TestAddDatabaseLostPassword(t *testing.T) {
	f, my := newDBFixture(t)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	my.Users["stim"] = "old-unknown"

	if _, err := f.app.AddDatabase(ctx, "stim", ""); err != nil {
		t.Fatal(err)
	}
	pw := secrets(t, f, "stim")[registry.SecretDBPassword]
	if pw == "" || my.Users["stim"] != pw {
		t.Errorf("an existing user without a saved password gets a new one: %q %q", pw, my.Users["stim"])
	}
}

func TestAddDatabaseWithEnvRecreates(t *testing.T) {
	f, _ := newDBFixture(t)
	f.add(t, AddOptions{Domain: "app.ru", Slug: "laravel"})

	// database.env needs a database, so it is turned on after the first one
	if _, err := f.app.AddDatabase(ctx, "laravel", ""); err != nil {
		t.Fatal(err)
	}
	s, _ := registry.LoadSite(f.app.Layout, f.cfg, "laravel")
	s.Database.Env = true
	if err := registry.SaveSite(f.app.Layout, f.cfg, s); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Apply(ctx, "laravel"); err != nil {
		t.Fatal(err)
	}
	compose, _ := os.ReadFile(f.app.Layout.ComposeFile("laravel"))
	pw := secrets(t, f, "laravel")[registry.SecretDBPassword]
	if !strings.Contains(string(compose), "DB_DATABASE: laravel__main") || !strings.Contains(string(compose), "DB_PASSWORD: "+pw) {
		t.Errorf("compose.yaml has no database variables:\n%s", compose)
	}

	// a new password reaches the container
	newPw, err := f.app.ResetDBPassword(ctx, "laravel")
	if err != nil {
		t.Fatal(err)
	}
	compose, _ = os.ReadFile(f.app.Layout.ComposeFile("laravel"))
	if !strings.Contains(string(compose), "DB_PASSWORD: "+newPw) {
		t.Error("the new password is not in compose.yaml")
	}
}

func TestRemoveDatabase(t *testing.T) {
	f, my := newDBFixture(t)
	s := f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	_, _ = f.app.AddDatabase(ctx, "stim", "main")
	_, _ = f.app.AddDatabase(ctx, "stim", "shop")

	if err := f.app.RemoveDatabase(ctx, "stim", "stim__shop"); err != nil {
		t.Fatal(err)
	}
	if _, ok := my.Databases["stim__shop"]; ok {
		t.Error("database left")
	}
	if _, ok := my.Users["stim"]; !ok || !f.sim.Attached(s.Network(), "mysql") {
		t.Error("the user and the network stay while the site has databases")
	}

	if err := f.app.RemoveDatabase(ctx, "stim", "stim__main"); err != nil {
		t.Fatal(err)
	}
	if _, ok := my.Users["stim"]; ok {
		t.Error("the user must go with the last database")
	}
	if secrets(t, f, "stim")[registry.SecretDBPassword] != "" {
		t.Error("the password must go with the user")
	}
	if f.sim.Attached(s.Network(), "mysql") {
		t.Error("mysql must leave the network of a site without databases")
	}

	if err := f.app.RemoveDatabase(ctx, "stim", "other__db"); err == nil {
		t.Error("a database of another site must not be removed")
	}
}

func TestRemoveLastDatabaseTurnsEnvOff(t *testing.T) {
	f, _ := newDBFixture(t)
	f.add(t, AddOptions{Domain: "app.ru", Slug: "laravel"})
	_, _ = f.app.AddDatabase(ctx, "laravel", "")
	s, _ := registry.LoadSite(f.app.Layout, f.cfg, "laravel")
	s.Database.Env = true
	_ = registry.SaveSite(f.app.Layout, f.cfg, s)

	if err := f.app.RemoveDatabase(ctx, "laravel", "laravel__main"); err != nil {
		t.Fatal(err)
	}
	s, err := registry.LoadSite(f.app.Layout, f.cfg, "laravel")
	if err != nil || s.Database.Env {
		t.Errorf("database.env must be off without databases (site.yaml stays valid): %+v %v", s.Database, err)
	}
	if compose, _ := os.ReadFile(f.app.Layout.ComposeFile("laravel")); strings.Contains(string(compose), "DB_PASSWORD") {
		t.Error("compose.yaml still has DB_PASSWORD")
	}
}

func TestResetDBPassword(t *testing.T) {
	f, my := newDBFixture(t)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	if _, err := f.app.ResetDBPassword(ctx, "stim"); err == nil {
		t.Error("a site without databases has no password to reset")
	}
	_, _ = f.app.AddDatabase(ctx, "stim", "")
	old := my.Users["stim"]

	pw, err := f.app.ResetDBPassword(ctx, "stim")
	if err != nil || pw == old || my.Users["stim"] != pw || secrets(t, f, "stim")[registry.SecretDBPassword] != pw {
		t.Errorf("reset: %q (old %q, mysql %q) %v", pw, old, my.Users["stim"], err)
	}
}

func TestDatabaseInfo(t *testing.T) {
	f, my := newDBFixture(t)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	_, _ = f.app.AddDatabase(ctx, "stim", "")
	my.Databases["stim__main"] = "CREATE TABLE a;CREATE TABLE b;"

	info, err := f.app.DatabaseInfo(ctx, "stim")
	if err != nil {
		t.Fatal(err)
	}
	if info.Host != "mysql" || info.Port != 3306 || info.User != "stim" || info.Password != my.Users["stim"] ||
		len(info.Databases) != 1 || info.Databases[0].Tables != 2 {
		t.Errorf("info: %+v", info)
	}
}

func TestImportExport(t *testing.T) {
	f, my := newDBFixture(t)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	_, _ = f.app.AddDatabase(ctx, "stim", "")

	dump := filepath.Join(t.TempDir(), "dump.sql")
	if err := os.WriteFile(dump, []byte("CREATE TABLE groups (id int);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.app.ImportDatabase(ctx, "stim", "stim__main", dump); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.out.String(), "Загружено: 1 таблиц") {
		t.Errorf("output: %s", f.out)
	}

	var buf bytes.Buffer
	if err := f.app.ExportDatabase(ctx, "stim", "stim__main", &buf); err != nil || buf.String() != my.Databases["stim__main"] {
		t.Errorf("export: %q %v", buf.String(), err)
	}

	if err := f.app.ImportDatabase(ctx, "stim", "other__main", dump); err == nil {
		t.Error("import into a database of another site")
	}
	if err := f.app.ExportDatabase(ctx, "stim", "other__main", &buf); err == nil {
		t.Error("export of a database of another site")
	}
	if err := f.app.ImportDatabase(ctx, "stim", "stim__main", dump+".missing"); err == nil {
		t.Error("missing dump file")
	}
}

func TestMigratedSiteGrantsOneByOne(t *testing.T) {
	f, my := newDBFixture(t)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	s, _ := registry.LoadSite(f.app.Layout, f.cfg, "stim")
	s.Database.User = "stim_tricotage"
	_ = registry.SaveSite(f.app.Layout, f.cfg, s)

	if _, err := f.app.AddDatabase(ctx, "stim", "shop"); err != nil {
		t.Fatal(err)
	}
	// a user of the old script gets exactly its databases, never a pattern
	if g := strings.Join(my.Grants["stim_tricotage"], ","); g != "stim__shop" {
		t.Errorf("grants: %v", my.Grants["stim_tricotage"])
	}
	for _, g := range my.Grants["stim_tricotage"] {
		if strings.Contains(g, "%") {
			t.Errorf("pattern grant for an explicit user: %s", g)
		}
	}
}

func TestSiteRemoveDropsDatabases(t *testing.T) {
	f, my := newDBFixture(t)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	f.add(t, AddOptions{Domain: "shop.ru", Slug: "shop"})
	_, _ = f.app.AddDatabase(ctx, "stim", "main")
	_, _ = f.app.AddDatabase(ctx, "stim", "two")
	_, _ = f.app.AddDatabase(ctx, "shop", "main")

	// MySQL down: nothing is removed, the command can be repeated
	my.Down = true
	if err := f.app.Remove(ctx, "stim"); err == nil {
		t.Fatal("remove with MySQL down must fail")
	}
	if _, err := os.Stat(f.app.Layout.SiteDir("stim")); err != nil {
		t.Error("the site must stay when its databases can not be removed")
	}

	my.Down = false
	if err := f.app.Remove(ctx, "stim"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"stim__main", "stim__two"} {
		if _, ok := my.Databases[n]; ok {
			t.Errorf("%s left", n)
		}
	}
	if _, ok := my.Users["stim"]; ok {
		t.Error("user left")
	}
	if _, ok := my.Databases["shop__main"]; !ok {
		t.Error("the database of another site was removed")
	}
}

func TestDatabaseNeedsMySQL(t *testing.T) {
	f, my := newDBFixture(t)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	my.Down = true
	if _, err := f.app.AddDatabase(ctx, "stim", ""); !errors.Is(err, mysqltest.ErrDown) {
		t.Errorf("MySQL down: %v", err)
	}
}

func TestMigratedSiteGrantsEachNewDatabase(t *testing.T) {
	f, my := newDBFixture(t)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	s, _ := registry.LoadSite(f.app.Layout, f.cfg, "stim")
	s.Database.User = "stim_tricotage"
	_ = registry.SaveSite(f.app.Layout, f.cfg, s)

	_, _ = f.app.AddDatabase(ctx, "stim", "shop")
	if _, err := f.app.AddDatabase(ctx, "stim", "blog"); err != nil {
		t.Fatal(err)
	}
	if g := strings.Join(my.Grants["stim_tricotage"], ","); g != "stim__shop,stim__blog" {
		t.Errorf("an existing explicit user gets each new database: %s", g)
	}
}
