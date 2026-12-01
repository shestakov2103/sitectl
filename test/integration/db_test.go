//go:build integration

package integration

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// dbProbe runs one SQL statement with the credentials of creds.json (or of the DB_* environment when the file is
// missing) and prints the rows, "OK" or "ERR <code> <message>".
const dbProbe = `<?php
mysqli_report(MYSQLI_REPORT_OFF);
$f = __DIR__ . "/creds.json";
$c = file_exists($f) ? json_decode(file_get_contents($f), true)
	: ["host" => getenv("DB_HOST"), "user" => getenv("DB_USERNAME"), "pass" => getenv("DB_PASSWORD"), "db" => getenv("DB_DATABASE")];
$m = @new mysqli($c["host"], $c["user"], $c["pass"], $_GET["db"] ?? $c["db"]);
if ($m->connect_errno) { echo "ERR ", $m->connect_errno, " ", $m->connect_error; exit; }
$r = $m->query($_GET["q"]);
if ($r === false) { echo "ERR ", $m->errno, " ", $m->error; exit; }
if ($r === true) { echo "OK"; exit; }
while ($row = $r->fetch_row()) echo implode("|", $row), "\n";
`

// sql runs a statement through the PHP of a site, as the site itself would.
func (s *server) sql(slug, db, query string) string {
	s.t.Helper()
	u := "http://127.0.0.1:8080/db.php?q=" + url.QueryEscape(query)
	if db != "" {
		u += "&db=" + url.QueryEscape(db)
	}
	out, _ := docker("exec", slug, "curl", "-s", "--max-time", "20", u)
	return strings.TrimSpace(out)
}

func (s *server) creds(slug string, info app.DBInfo, db string) {
	s.t.Helper()
	data, _ := json.Marshal(map[string]string{"host": info.Host, "user": info.User, "pass": info.Password, "db": db})
	s.write(slug, "creds.json", string(data))
}

// rootSQL runs a query as root in the MySQL container of the server.
func (s *server) rootSQL(query string) string {
	s.t.Helper()
	return strings.TrimSpace(mustDocker(s.t, "exec", s.cfg.Stack.MySQL, "sh", "-c",
		`MYSQL_PWD="$(cat /run/secrets/root_password)" mysql -uroot -N -e "$1"`, "sh", query))
}

func (s *server) addSite(domain string) string {
	s.t.Helper()
	site, err := s.app.AddSite(context.Background(), app.AddOptions{Domain: domain, NoWWW: true})
	if err != nil {
		s.t.Fatal(err)
	}
	s.write(site.Slug, "db.php", dbProbe)
	return site.Slug
}

func TestDatabaseLifecycle(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	ctx := context.Background()
	slug := srv.addSite(randomSlug() + ".test")

	name, err := srv.app.AddDatabase(ctx, slug, "")
	if err != nil {
		t.Fatal(err)
	}
	info, err := srv.app.DatabaseInfo(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	srv.creds(slug, info, name)

	// the site works with its database
	if out := srv.sql(slug, "", "CREATE TABLE notes (id INT PRIMARY KEY, text VARCHAR(100)) ENGINE=InnoDB"); out != "OK" {
		t.Fatalf("create table: %s", out)
	}
	if out := srv.sql(slug, "", "INSERT INTO notes VALUES (1, 'привет'), (2, 'мир')"); out != "OK" {
		t.Fatalf("insert: %s", out)
	}
	if out := srv.sql(slug, "", "SELECT text FROM notes ORDER BY id"); out != "привет\nмир" {
		t.Errorf("select (utf8mb4): %q", out)
	}
	if out := srv.sql(slug, "", "SELECT @@character_set_database, @@collation_database"); out != "utf8mb4|utf8mb4_unicode_ci" {
		t.Errorf("charset: %q", out)
	}

	// a dump from another MySQL 8+/9 server: GTID lines, a reserved word as a table name, gzip
	dump := "-- MySQL dump\n" +
		"SET @@SESSION.SQL_LOG_BIN= 0;\n" +
		"SET @@GLOBAL.GTID_PURGED=/*!80000 '+'*/ '3E11FA47-71CA-11E1-9E33-C80AA9429562:1-5,\n" +
		"4E11FA47-71CA-11E1-9E33-C80AA9429562:1-9';\n" +
		"CREATE TABLE `groups` (id INT PRIMARY KEY, title VARCHAR(50));\n" +
		"INSERT INTO `groups` VALUES (1,'a'),(2,'b'),(3,'c');\n"
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(dump))
	_ = zw.Close()
	dumpFile := filepath.Join(t.TempDir(), "from-old-server.sql.gz")
	if err := os.WriteFile(dumpFile, gz.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := srv.app.ImportDatabase(ctx, slug, name, dumpFile); err != nil {
		t.Fatal(err)
	}
	if out := srv.sql(slug, "", "SELECT COUNT(*) FROM `groups`"); out != "3" {
		t.Errorf("imported rows: %q", out)
	}

	// export, then load the export into a second database: the same data
	var exported bytes.Buffer
	if err := srv.app.ExportDatabase(ctx, slug, name, &exported); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(exported.String(), "GTID_PURGED") {
		t.Error("an export must load into any server: no GTID lines")
	}
	copyName, err := srv.app.AddDatabase(ctx, slug, "copy")
	if err != nil {
		t.Fatal(err)
	}
	exportFile := filepath.Join(t.TempDir(), "export.sql")
	if err := os.WriteFile(exportFile, exported.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := srv.app.ImportDatabase(ctx, slug, copyName, exportFile); err != nil {
		t.Fatal(err)
	}
	if out := srv.sql(slug, copyName, "SELECT COUNT(*) FROM `groups` UNION ALL SELECT text FROM notes WHERE id=1"); out != "3\nпривет" {
		t.Errorf("copy: %q", out)
	}

	// a new password: the old one stops working
	oldInfo := info
	if _, err := srv.app.ResetDBPassword(ctx, slug); err != nil {
		t.Fatal(err)
	}
	if out := srv.sql(slug, "", "SELECT 1"); !strings.HasPrefix(out, "ERR 1045") {
		t.Errorf("the old password still works: %s", out)
	}
	info, _ = srv.app.DatabaseInfo(ctx, slug)
	if info.Password == oldInfo.Password {
		t.Fatal("password not changed")
	}
	srv.creds(slug, info, name)
	if out := srv.sql(slug, "", "SELECT 1"); out != "1" {
		t.Errorf("new password: %s", out)
	}

	// database.env: the site reads DB_* from its environment, without a config file
	if err := os.Remove(filepath.Join(srv.app.Layout.WWWDir(slug), "creds.json")); err != nil {
		t.Fatal(err)
	}
	s, _ := registry.LoadSite(srv.app.Layout, srv.cfg, slug)
	s.Database.Env = true
	if err := registry.SaveSite(srv.app.Layout, srv.cfg, s); err != nil {
		t.Fatal(err)
	}
	if err := srv.app.Apply(ctx, slug); err != nil {
		t.Fatal(err)
	}
	if out := srv.sql(slug, "", "SELECT DATABASE()"); out != name {
		t.Errorf("env connection: %q", out)
	}

	// removing the database and then the site leaves nothing in MySQL
	if err := srv.app.RemoveDatabase(ctx, slug, copyName); err != nil {
		t.Fatal(err)
	}
	if err := srv.app.Remove(ctx, slug); err != nil {
		t.Fatal(err)
	}
	if out := srv.rootSQL("SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE '" + slug + "\\_%'"); out != "0" {
		t.Errorf("databases left: %s", out)
	}
	if out := srv.rootSQL("SELECT COUNT(*) FROM mysql.user WHERE User = '" + slug + "'"); out != "0" {
		t.Errorf("user left: %s", out)
	}
}

// The user of a site sees only its own databases, even when the name of one site is the beginning of another
// ("_" is a wildcard in GRANT and must be escaped), and a site without databases does not even reach MySQL.
func TestDatabaseIsolation(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	ctx := context.Background()

	base := randomSlug()
	short, err := srv.app.AddSite(ctx, app.AddOptions{Domain: base + ".test", Slug: base, NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	long, err := srv.app.AddSite(ctx, app.AddOptions{Domain: base + "x.test", Slug: base + "x", NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	// a hyphen: its databases are <base>_x__*, which a careless "<base>_%" grant of the short site would match
	dashed, err := srv.app.AddSite(ctx, app.AddOptions{Domain: base + "-x.test", Slug: base + "-x", NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	other := srv.addSite(randomSlug() + ".test")
	for _, slug := range []string{short.Slug, long.Slug, dashed.Slug} {
		srv.write(slug, "db.php", dbProbe)
	}

	shortDB, err := srv.app.AddDatabase(ctx, short.Slug, "main")
	if err != nil {
		t.Fatal(err)
	}
	// "<base>x_main" would match the unescaped pattern "<base>_%" of the short site
	longDB, err := srv.app.AddDatabase(ctx, long.Slug, "main")
	if err != nil {
		t.Fatal(err)
	}
	dashedDB, err := srv.app.AddDatabase(ctx, dashed.Slug, "main")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.ReplaceAll(dashed.Slug, "-", "_") + "__main"; dashedDB != want {
		t.Errorf("database of %s: %s, want %s", dashed.Slug, dashedDB, want)
	}
	shortInfo, _ := srv.app.DatabaseInfo(ctx, short.Slug)
	longInfo, _ := srv.app.DatabaseInfo(ctx, long.Slug)
	dashedInfo, _ := srv.app.DatabaseInfo(ctx, dashed.Slug)
	if dashedInfo.User != strings.ReplaceAll(dashed.Slug, "-", "_") {
		t.Errorf("MySQL user of %s: %s", dashed.Slug, dashedInfo.User)
	}

	srv.creds(short.Slug, shortInfo, shortDB)
	srv.creds(long.Slug, longInfo, longDB)
	srv.creds(dashed.Slug, dashedInfo, dashedDB)
	if out := srv.sql(dashed.Slug, "", "SELECT 1"); out != "1" {
		t.Errorf("own database of %s: %s", dashed.Slug, out)
	}
	for _, c := range [][3]string{{short.Slug, dashedDB, dashed.Slug}, {dashed.Slug, shortDB, short.Slug}} {
		if out := srv.sql(c[0], c[1], "SELECT 1"); !strings.HasPrefix(out, "ERR 1044") {
			t.Errorf("site %s reached the database of %s: %s", c[0], c[2], out)
		}
	}

	if out := srv.sql(short.Slug, "", "SELECT 1"); out != "1" {
		t.Fatalf("own database: %s", out)
	}
	if out := srv.sql(short.Slug, longDB, "SELECT 1"); !strings.HasPrefix(out, "ERR 1044") {
		t.Errorf("site %s reached the database of %s: %s", short.Slug, long.Slug, out)
	}
	if out := srv.sql(long.Slug, shortDB, "SELECT 1"); !strings.HasPrefix(out, "ERR 1044") {
		t.Errorf("site %s reached the database of %s: %s", long.Slug, short.Slug, out)
	}
	if out := srv.sql(short.Slug, "", "SHOW DATABASES"); strings.Contains(out, longDB) || !strings.Contains(out, shortDB) {
		t.Errorf("SHOW DATABASES of %s: %s", short.Slug, out)
	}
	// a database of its own prefix made later is covered by the grant
	if _, err := srv.app.AddDatabase(ctx, short.Slug, "two"); err != nil {
		t.Fatal(err)
	}
	if out := srv.sql(short.Slug, short.Slug+"__two", "SELECT 1"); out != "1" {
		t.Errorf("second own database: %s", out)
	}

	// a site without a database has no route to MySQL, whatever it knows
	srv.creds(other, shortInfo, shortDB)
	if out := srv.sql(other, "", "SELECT 1"); !strings.HasPrefix(out, "ERR 2002") && !strings.HasPrefix(out, "ERR 2005") {
		t.Errorf("a site without databases reached MySQL: %s", out)
	}
	// and the sites do not see each other
	if out, err := docker("exec", other, "curl", "-s", "--max-time", "3", "http://"+short.Slug+":8080/"); err == nil {
		t.Errorf("site %s reached site %s directly: %s", other, short.Slug, out)
	}
}
