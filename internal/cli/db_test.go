package cli

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDBCommands(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim-tricotage.ru", "--slug", "stim")

	if out := e.must("db", "list"); !strings.Contains(out, "Баз пока нет") {
		t.Errorf("empty list: %s", out)
	}
	if out := e.must("db", "info", "stim"); !strings.Contains(out, "нет баз") {
		t.Errorf("info without databases: %s", out)
	}

	out := e.must("db", "add", "stim")
	pw := e.my.Users["stim"]
	if !hasLine(out, "Пароль", pw) {
		t.Errorf("no password line:\n%s", out)
	}
	for _, want := range []string{
		"База stim__main создана", "DB_DATABASE=stim__main", "DB_USERNAME=stim", "DB_PASSWORD=" + pw,
		"'database' => 'stim__main'", "'password' => '" + pw + "'",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("db add output has no %q:\n%s", want, out)
		}
	}
	e.must("db", "add", "stim", "shop")
	e.my.Databases["stim__shop"] = "CREATE TABLE a;"

	out = e.must("db", "list")
	if !hasLine(out, "stim__main", "stim") || !hasLine(out, "stim__shop", " 1 ") {
		t.Errorf("list:\n%s", out)
	}
	if out := e.must("site", "show", "stim"); !strings.Contains(out, "stim__main, stim__shop") {
		t.Errorf("show must list the databases:\n%s", out)
	}

	out = e.must("db", "password", "stim")
	if e.my.Users["stim"] == pw || !strings.Contains(out, "DB_PASSWORD="+e.my.Users["stim"]) {
		t.Errorf("password:\n%s", out)
	}

	if _, err := e.sitectl("no\n", "db", "remove", "stim", "stim__shop"); err == nil {
		t.Error("remove without confirmation")
	}
	if _, ok := e.my.Databases["stim__shop"]; !ok {
		t.Fatal("cancelled remove dropped the database")
	}
	if out, err := e.sitectl("stim__shop\n", "db", "remove", "stim", "stim__shop"); err != nil || !strings.Contains(out, "sitectl db export stim stim__shop") {
		t.Errorf("remove: %v\n%s", err, out)
	}
	e.must("db", "remove", "stim", "stim__main", "--yes")
	if len(e.my.Databases) != 0 || len(e.my.Users) != 0 {
		t.Errorf("left: %v %v", e.my.Databases, e.my.Users)
	}
}

func TestDBImportExport(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	e.must("db", "add", "stim")

	dir := t.TempDir()
	dump := filepath.Join(dir, "in.sql")
	content := "CREATE TABLE groups (id int);\n"
	if err := os.WriteFile(dump, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := e.must("db", "import", "stim", "stim__main", dump); !strings.Contains(out, "Загружено: 1 таблиц") {
		t.Errorf("import: %s", out)
	}

	// gzip by the name, mode 600, no temporary files left
	gzFile := filepath.Join(dir, "out.sql.gz")
	if out := e.must("db", "export", "stim", "stim__main", gzFile); !strings.Contains(out, "Дамп stim__main: "+gzFile) {
		t.Errorf("export: %s", out)
	}
	info, err := os.Stat(gzFile)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("dump file: %v %v", info, err)
	}
	r, err := gzip.NewReader(mustOpen(t, gzFile))
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := io.ReadAll(r); string(data) != content {
		t.Errorf("gz dump: %q", data)
	}

	plain := filepath.Join(dir, "out.sql")
	e.must("db", "export", "stim", "stim__main", plain)
	if data, _ := os.ReadFile(plain); string(data) != content {
		t.Errorf("plain dump: %q", data)
	}

	if _, err := e.sitectl("", "db", "export", "stim", "stim__main", plain); err == nil {
		t.Error("an existing file must not be overwritten")
	}
	out := e.must("db", "export", "stim", "stim__main", "-")
	if out != content {
		t.Errorf("stdout dump: %q", out)
	}

	entries, _ := os.ReadDir(dir)
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), ".") {
			t.Errorf("temporary file left: %s", en.Name())
		}
	}

	if _, err := e.sitectl("", "db", "export", "stim", "other__main", filepath.Join(dir, "x.sql")); err == nil {
		t.Error("export of a foreign database")
	}
	if _, err := os.Stat(filepath.Join(dir, "x.sql")); err == nil {
		t.Error("a failed export left a file")
	}
}

func mustOpen(t *testing.T, file string) io.Reader {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(data)
}

func TestSiteRemoveListsDatabases(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	e.must("db", "add", "stim")

	out, _ := e.sitectl("no\n", "site", "remove", "stim")
	if !strings.Contains(out, "база stim__main со всеми данными") || !strings.Contains(out, "пользователь MySQL stim") {
		t.Errorf("the prompt must name the databases:\n%s", out)
	}
	e.must("site", "remove", "stim", "--yes")
	if len(e.my.Databases) != 0 {
		t.Errorf("databases left: %v", e.my.Databases)
	}
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 Б", 1023: "1023 Б", 2048: "2.0 КБ", 5 << 20: "5.0 МБ", 3 << 30: "3.0 ГБ"} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %s", n, got)
		}
	}
}

// hasLine reports whether a line starts with prefix and contains all words, whatever the column padding.
func hasLine(out, prefix string, words ...string) bool {
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		ok := true
		for _, w := range words {
			if !strings.Contains(line, w) {
				ok = false
			}
		}
		if ok {
			return true
		}
	}
	return false
}
