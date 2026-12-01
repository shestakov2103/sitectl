package mysql

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/run"
)

var ctx = context.Background()

const prefix = `docker exec -i mysql sh -c MYSQL_PWD="$(cat /run/secrets/root_password)" exec "$@" sh `

func client(f *run.Fake) *Client { return &Client{R: f, Container: "mysql"} }

func TestRootPasswordNeverOnCommandLine(t *testing.T) {
	f := &run.Fake{}
	_ = client(f).CreateUser(ctx, "stim", "secret-pass", `stim\_%`)
	if strings.Contains(f.Calls[0], "secret-pass") {
		t.Error("a password must go through stdin, not the command line")
	}
	if !strings.HasPrefix(f.Calls[0], prefix+"mysql -uroot") {
		t.Errorf("command: %s", f.Calls[0])
	}
}

func TestSQL(t *testing.T) {
	f := &run.Fake{}
	c := client(f)

	_ = c.CreateDatabase(ctx, "stim_main")
	_ = c.CreateUser(ctx, "stim", "p'a\\ss", `stim\_%`)
	_ = c.Grant(ctx, "stim_tricotage", "stim_tricotage")
	_ = c.SetPassword(ctx, "stim", "new")
	_ = c.DropUser(ctx, "stim")
	_ = c.DropDatabase(ctx, "stim_main")

	want := []string{
		"CREATE DATABASE `stim_main` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;",
		"CREATE USER 'stim'@'%' IDENTIFIED BY 'p\\'a\\\\ss';\nGRANT ALL PRIVILEGES ON `stim\\_%`.* TO 'stim'@'%';",
		"GRANT ALL PRIVILEGES ON `stim_tricotage`.* TO 'stim_tricotage'@'%';",
		"ALTER USER 'stim'@'%' IDENTIFIED BY 'new';",
		"DROP USER IF EXISTS 'stim'@'%';",
		"DROP DATABASE IF EXISTS `stim_main`;",
	}
	for i, w := range want {
		if f.Stdin[i] != w {
			t.Errorf("statement %d:\n got %q\nwant %q", i, f.Stdin[i], w)
		}
	}
}

func TestNamesAreChecked(t *testing.T) {
	f := &run.Fake{}
	c := client(f)
	bad := []string{"stim`; DROP DATABASE x; --", "Stim", "a b", "", strings.Repeat("a", 65)}
	for _, n := range bad {
		if c.CreateDatabase(ctx, n) == nil || c.DropDatabase(ctx, n) == nil {
			t.Errorf("database name %q accepted", n)
		}
		if _, err := c.DatabaseExists(ctx, n); err == nil {
			t.Errorf("exists %q accepted", n)
		}
	}
	for _, u := range []string{"stim'@'%", "a-b", strings.Repeat("a", 33)} {
		if c.CreateUser(ctx, u, "p", "x") == nil || c.DropUser(ctx, u) == nil || c.SetPassword(ctx, u, "p") == nil {
			t.Errorf("user %q accepted", u)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("bad names reached MySQL: %v", f.Calls)
	}
}

func TestExists(t *testing.T) {
	f := (&run.Fake{}).On(prefix+"mysql", "1\n", nil)
	if ok, err := client(f).DatabaseExists(ctx, "stim_main"); !ok || err != nil {
		t.Errorf("exists: %v %v", ok, err)
	}
	if f.Stdin[0] != "SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = 'stim_main';" {
		t.Errorf("query: %q", f.Stdin[0])
	}

	f = (&run.Fake{}).On(prefix+"mysql", "", nil)
	if ok, err := client(f).UserExists(ctx, "stim"); ok || err != nil {
		t.Errorf("missing user: %v %v", ok, err)
	}
}

func TestSizes(t *testing.T) {
	f := (&run.Fake{}).On(prefix+"mysql", "stim_shop\t2048\t3\nstim_main\t1048576\t12\n", nil)
	sizes, err := client(f).Sizes(ctx, []string{"stim_main", "stim_shop", "stim_empty"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 3 || sizes[0].Name != "stim_empty" || sizes[0].Bytes != 0 ||
		sizes[1].Name != "stim_main" || sizes[1].Bytes != 1048576 || sizes[1].Tables != 12 || sizes[2].Tables != 3 {
		t.Errorf("sizes: %+v", sizes)
	}
	if !strings.Contains(f.Stdin[0], "IN ('stim_main', 'stim_shop', 'stim_empty')") {
		t.Errorf("query: %s", f.Stdin[0])
	}
	if s, err := client(&run.Fake{}).Sizes(ctx, nil); s != nil || err != nil {
		t.Error("no databases, no query")
	}
}

func TestPing(t *testing.T) {
	f := (&run.Fake{}).Fail(prefix+"mysqladmin", "error: Can't connect")
	if err := client(f).Ping(ctx); err == nil || !strings.Contains(err.Error(), "не отвечает") {
		t.Errorf("ping: %v", err)
	}
}

func TestExportImportCommands(t *testing.T) {
	f := (&run.Fake{}).On(prefix+"mysqldump", "-- dump\nCREATE TABLE t (id int);\n", nil)
	var buf bytes.Buffer
	if err := client(f).Export(ctx, "stim_main", &buf); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "-- dump\nCREATE TABLE t (id int);\n" {
		t.Errorf("export streamed %q", buf.String())
	}
	for _, flag := range []string{"--single-transaction", "--routines", "--triggers", "--set-gtid-purged=OFF", "stim_main"} {
		if !strings.Contains(f.Calls[0], flag) {
			t.Errorf("mysqldump has no %s: %s", flag, f.Calls[0])
		}
	}

	f = &run.Fake{}
	dump := "SET @@SESSION.SQL_LOG_BIN= 0;\nSET @@GLOBAL.GTID_PURGED=/*!80000 '+'*/ 'a:1-5';\nCREATE TABLE t (id int);\n"
	if err := client(f).Import(ctx, "stim_main", strings.NewReader(dump)); err != nil {
		t.Fatal(err)
	}
	if f.Stdin[0] != "CREATE TABLE t (id int);\n" || !strings.HasSuffix(f.Calls[0], "mysql -uroot --default-character-set=utf8mb4 stim_main") {
		t.Errorf("import: %q %s", f.Stdin[0], f.Calls[0])
	}
}

func TestFilterDump(t *testing.T) {
	long := "INSERT INTO t VALUES " + strings.Repeat("(1,'x'),", 400_000) + "(2,'y');\n"
	dump := "-- MySQL dump\n" +
		"SET @@SESSION.SQL_LOG_BIN= 0;\n" +
		"SET @@GLOBAL.GTID_PURGED=/*!80000 '+'*/ 'a1:1-5,\n" +
		"b2:1-9,\n" +
		"c3:1-2';\n" +
		"CREATE TABLE `groups` (id int);\n" +
		long +
		"  SET @@GLOBAL.GTID_PURGED='x';\n" +
		"SET @saved = 1;\n" +
		"-- no newline at the end"

	out, err := io.ReadAll(FilterDump(strings.NewReader(dump)))
	if err != nil {
		t.Fatal(err)
	}
	want := "-- MySQL dump\nCREATE TABLE `groups` (id int);\n" + long + "SET @saved = 1;\n-- no newline at the end"
	if string(out) != want {
		t.Errorf("filtered dump differs: %d bytes, want %d\n%q", len(out), len(want), short(string(out)))
	}
}

func short(s string) string {
	if len(s) > 200 {
		return s[:100] + " ... " + s[len(s)-100:]
	}
	return s
}

func TestOpenDump(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "dump.sql")
	if err := os.WriteFile(plain, []byte("SELECT 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// gzip without .gz in the name: recognized by content
	gz := filepath.Join(dir, "dump.sql.backup")
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write([]byte("SELECT 2;\n"))
	_ = w.Close()
	if err := os.WriteFile(gz, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	for file, want := range map[string]string{plain: "SELECT 1;\n", gz: "SELECT 2;\n"} {
		r, err := OpenDump(file)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(r)
		r.Close()
		if string(data) != want {
			t.Errorf("%s: %q", file, data)
		}
	}
	if _, err := OpenDump(filepath.Join(dir, "missing.sql")); err == nil {
		t.Error("missing file")
	}
}
