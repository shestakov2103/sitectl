package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/docker/dockertest"
)

func TestMigrateCommand(t *testing.T) {
	e := newEnv(t)
	l := e.layout()
	dir := filepath.Join(l.SitesDir, "stim-tricotage.ru")
	_ = os.MkdirAll(filepath.Join(dir, "www", "system", "caddy"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "www", "system", "caddy", "jsmart.caddy"), []byte("# rules"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "site.env"), []byte("DOMAIN=stim-tricotage.ru\nHOSTS=stim-tricotage.ru,www.stim-tricotage.ru\n"+
		"SITE_USER=stim-tricotage\nSITE_USER_CREATED=1\nDB_NAME=stim_tricotage\nDB_USER=stim_tricotage\nDB_PASSWORD=x\nMEMORY=1g\nCRON=1\n"), 0o600)
	_ = os.MkdirAll(filepath.Join(filepath.Dir(l.SitesDir), "mysql"), 0o700)
	_ = os.WriteFile(filepath.Join(filepath.Dir(l.SitesDir), "mysql", "root_password"), []byte("pw"), 0o600)
	e.sim.Add("traefik", &dockertest.Container{Status: "running"})
	e.sim.Add("mysql", &dockertest.Container{Status: "running"})
	e.users.Known = map[string]bool{"stim-tricotage": true}

	out := e.must("migrate", "--dry-run", "--slug", "stim-tricotage.ru=stim")
	for _, want := range []string{"Traefik и MySQL: заменить", "том mysql-data", "→ stim-tricotage.ru → сайт stim",
		"пользователь stim-tricotage, база stim_tricotage", "import jsmart.caddy", "mail()", "ничего не изменено"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %q:\n%s", want, out)
		}
	}
	if _, err := e.sitectl("no\n", "migrate", "--slug", "stim-tricotage.ru=stim"); err == nil || !fileExistsCLI(filepath.Join(dir, "site.env")) {
		t.Errorf("an unconfirmed migrate ran: %v", err)
	}
	out, err := e.sitectl("migrate\n", "migrate", "--slug", "stim-tricotage.ru=stim")
	if err != nil || !strings.Contains(out, "Переезд закончен") {
		t.Fatalf("%v\n%s", err, out)
	}
	if !fileExistsCLI(l.SiteFile("stim")) || fileExistsCLI(dir) {
		t.Error("the site was not moved")
	}
	if out := e.must("site", "show", "stim"); !hasLine(out, "Пользователь", "stim-tricotage") {
		t.Errorf("show:\n%s", out)
	}
}

func fileExistsCLI(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
