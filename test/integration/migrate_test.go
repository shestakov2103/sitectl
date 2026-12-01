//go:build integration

package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
	dockercli "github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/system"
)

// TestMigrateFromOldScript builds a server the way the old "site" script did — MySQL and Traefik made with docker
// run, the data in a named volume, a site container named after the domain, site.env — then moves it to sitectl.
// The site must come back with the same database contents, its JSmart rules and its cron.
func TestMigrateFromOldScript(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	id := randomSlug()
	root, err := os.MkdirTemp("", "sitectl-migrate-")
	if err != nil {
		t.Fatal(err)
	}
	l := registry.LayoutAt(root)
	srv := filepath.Dir(l.SitesDir) // /srv of the old script
	volume := id + "-mysql-data"
	dbNet := id + "-db"
	domain := "old-" + id + ".test"

	cfg := testConfig()
	cfg.Stack = registry.Stack{Project: id, Traefik: id + "-traefik", MySQL: id + "-mysql", MySQLVolume: id + "-unused"}
	cfg.Traefik.HTTPPort, cfg.Traefik.HTTPSPort = freePort(t), freePort(t)
	cfg.Traefik.ACMEServer = "https://127.0.0.1:1/directory"
	cfg.MySQL.BufferPool = "128M"
	cfg.PHP.Versions = []string{"8.4"} // no 8.3 test image: the default is taken
	if err := registry.SaveConfig(l, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// the sites first: removing one drops its databases, MySQL must still run
		if slugs, _ := registry.ListSites(l); len(slugs) > 0 {
			a := &app.App{Layout: l, Docker: dockercli.New(), Users: &system.StaticUsers{UID: os.Getuid(), GID: os.Getgid(),
				Known: map[string]bool{"oldsite": true}}}
			for _, s := range slugs {
				if err := a.Remove(ctx, s); err != nil {
					t.Logf("remove %s: %v", s, err)
					_, _ = docker("rm", "-f", s)
					_, _ = docker("network", "rm", "sitectl-"+s)
				}
			}
		}
		for _, c := range []string{domain, cfg.Stack.Traefik, cfg.Stack.MySQL} {
			_, _ = docker("rm", "-f", c)
		}
		_, _ = docker("compose", "-f", l.StackComposeFile(), "down", "--timeout", "2")
		_, _ = docker("volume", "rm", "-f", volume)
		_, _ = docker("network", "rm", dbNet)
		_ = os.RemoveAll(root)
	})

	// --- the old server ---
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(srv, "mysql"), 0o700))
	must(os.MkdirAll(filepath.Join(srv, "traefik"), 0o700))
	must(os.WriteFile(filepath.Join(srv, "mysql", "root_password"), []byte("OldRoot"+id), 0o644))
	must(os.WriteFile(filepath.Join(srv, "traefik", "acme.json"), []byte(""), 0o600))
	mustDocker(t, "network", "create", dbNet)
	mustDocker(t, "run", "-d", "--name", cfg.Stack.MySQL, "--network", dbNet, "-v", volume+":/var/lib/mysql",
		"-v", filepath.Join(srv, "mysql", "root_password")+":/run/secrets/root_password:ro",
		"-e", "MYSQL_ROOT_PASSWORD_FILE=/run/secrets/root_password", cfg.MySQL.Image,
		"--innodb-buffer-pool-size=128M", "--performance-schema=OFF")
	mustDocker(t, "run", "-d", "--name", cfg.Stack.Traefik, cfg.Traefik.Image, "--entrypoints.web.address=:80")
	mustDocker(t, "run", "-d", "--name", domain, "alpine:3.22", "sleep", "3600")

	oldSQL := func(q string) (string, error) {
		return docker("exec", cfg.Stack.MySQL, "sh", "-c",
			`MYSQL_PWD="$(cat /run/secrets/root_password)" mysql -uroot -N --default-character-set=utf8mb4 -e "$1"`, "sh", q)
	}
	eventually(t, 120*time.Second, func() string {
		if out, err := oldSQL("SELECT 1"); err != nil {
			return "old MySQL: " + out
		}
		return ""
	})
	// what "site add" did: database, user with a grant on exactly this database, and the data of the site
	if out, err := oldSQL("CREATE DATABASE old_site; CREATE USER 'old_site'@'%' IDENTIFIED BY 'OldSitePassword1';" +
		"GRANT ALL PRIVILEGES ON `old\\_site`.* TO 'old_site'@'%';" +
		"CREATE TABLE old_site.goods (name VARCHAR(50)); INSERT INTO old_site.goods VALUES ('пряжа-из-старой-базы');"); err != nil {
		t.Fatalf("old data: %v %s", err, out)
	}

	dir := filepath.Join(l.SitesDir, domain)
	files := map[string]string{
		"site.env": "DOMAIN=" + domain + "\nHOSTS=" + domain + "\nSITE_USER=oldsite\nSITE_UID=1001\nSITE_GID=1001\n" +
			"SITE_USER_CREATED=1\nDB_NAME=old_site\nDB_USER=old_site\nDB_PASSWORD=OldSitePassword1\nMEMORY=512m\nCRON=1\nCREATED=2026-11-26\n",
		"www/index.php": `<?php $db = new mysqli("mysql", "old_site", "OldSitePassword1", "old_site"); $db->set_charset("utf8mb4");` +
			` echo "goods=", $db->query("SELECT name FROM goods")->fetch_row()[0];`,
		"www/system/caddy/jsmart.caddy": "@closed path_regexp ^/(application|system)(/|$)\nerror @closed 403\n",
		"www/system/secret.txt":         "must not be served",
		"www/system/vendor/bin/crunz":   "<?php file_put_contents('/app/crunz-ran.txt', date('c'));",
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		must(os.MkdirAll(filepath.Dir(p), 0o755))
		must(os.WriteFile(p, []byte(content), 0o644))
	}

	// --- migrate ---
	a := &app.App{Layout: l, Docker: dockercli.New(), Out: testLog{t}, ReadyTimeout: 90 * time.Second,
		Users: &system.StaticUsers{UID: os.Getuid(), GID: os.Getgid(), Known: map[string]bool{"oldsite": true},
			Outsiders: map[string]bool{"oldsite": true}}}
	plan, err := a.PlanMigrate(ctx, app.MigrateOptions{Slugs: map[string]string{domain: "oldsite"}, OldVolume: volume})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Stack || len(plan.Sites) != 1 || plan.Sites[0].Err != nil || !plan.Sites[0].Rules || !plan.Sites[0].Crontab {
		t.Fatalf("plan: %+v", plan)
	}
	if err := a.Migrate(ctx, plan); err != nil {
		t.Fatal(err)
	}

	// --- the site under sitectl ---
	s := &server{t: t, app: a, cfg: cfg, http: cfg.Traefik.HTTPPort, https: cfg.Traefik.HTTPSPort}
	s.expect(domain, "/", 200, "goods=пряжа-из-старой-базы")
	s.expect(domain, "/system/secret.txt", 403, "")
	if out := mustDocker(t, "ps", "-a", "--filter", "name=^"+domain+"$", "--format", "{{.Names}}"); strings.TrimSpace(out) != "" {
		t.Errorf("the old container is still there: %s", out)
	}
	labels := mustDocker(t, "inspect", "-f", "{{index .Config.Labels \"sitectl.role\"}}", cfg.Stack.MySQL)
	if strings.TrimSpace(labels) != "mysql" {
		t.Errorf("MySQL is not the one of sitectl: %q", labels)
	}
	eventually(t, 90*time.Second, func() string {
		if _, err := os.Stat(filepath.Join(l.WWWDir("oldsite"), "crunz-ran.txt")); err != nil {
			return "crunz did not run from .config/crontab"
		}
		return ""
	})
	info, err := a.DatabaseInfo(ctx, "oldsite")
	if err != nil || info.User != "old_site" || info.Password != "OldSitePassword1" || len(info.Databases) != 1 {
		t.Errorf("database info: %+v %v", info, err)
	}
}
