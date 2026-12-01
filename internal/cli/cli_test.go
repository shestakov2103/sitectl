package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/registry"
)

// run executes the command line with SITECTL_ROOT set to root and returns stdout and the error.
func run(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	t.Setenv(rootEnv, root)

	cmd := newRoot("v-test")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func writeSite(t *testing.T, root, slug, body string) string {
	t.Helper()
	l := registry.LayoutAt(root)
	if err := os.MkdirAll(l.SiteDir(slug), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.SiteFile(slug), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return l.SiteFile(slug)
}

func TestVersion(t *testing.T) {
	out, err := run(t, t.TempDir(), "version")
	if err != nil || strings.TrimSpace(out) != "sitectl v-test" {
		t.Errorf("version: %q, %v", out, err)
	}
	out, err = run(t, t.TempDir(), "--version")
	if err != nil || strings.TrimSpace(out) != "sitectl v-test" {
		t.Errorf("--version: %q, %v", out, err)
	}
}

func TestSiteListEmpty(t *testing.T) {
	out, err := run(t, t.TempDir(), "site", "list")
	if err != nil || !strings.Contains(out, "Сайтов пока нет") {
		t.Errorf("empty list: %q, %v", out, err)
	}
}

func TestSiteList(t *testing.T) {
	root := t.TempDir()
	writeSite(t, root, "stim", "version: 1\nslug: stim\ndomains: {primary: stim-tricotage.ru, aliases: [{host: www.stim-tricotage.ru}]}\n")
	writeSite(t, root, "land", "version: 1\nslug: land\ntype: static\ndomains: {primary: land.ru}\n")
	writeSite(t, root, "bad", "version: 1\nslug: bad\ndomains: {primary: Bad.ru}\n")
	// a folder without site.yaml is not a site
	if err := os.MkdirAll(filepath.Join(root, "srv/sites/notasite"), 0o755); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, root, "site", "list")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("want a header and 3 sites:\n%s", out)
	}
	// sorted by slug; a broken site is listed with the reason, not hidden
	if !strings.HasPrefix(lines[1], "bad") || !strings.Contains(lines[1], `"Bad.ru" нужно записать как "bad.ru"`) {
		t.Errorf("broken site: %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "land") || !strings.Contains(lines[2], "static") {
		t.Errorf("land: %q", lines[2])
	}
	if !strings.HasPrefix(lines[3], "stim") || !strings.Contains(lines[3], "php 8.4") ||
		!strings.Contains(lines[3], "stim-tricotage.ru, www.stim-tricotage.ru") {
		t.Errorf("stim: %q", lines[3])
	}
}

func TestSiteListBrokenServerConfig(t *testing.T) {
	root := t.TempDir()
	l := registry.LayoutAt(root)
	if err := os.MkdirAll(l.EtcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.ConfigFile(), []byte("version: 1\nphp: {default: '9.9'}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, root, "site", "list"); err == nil || !strings.Contains(err.Error(), "php.default") {
		t.Errorf("a broken config.yaml must stop the command: %v", err)
	}
}

func TestDebugCompose(t *testing.T) {
	root := t.TempDir()
	file := writeSite(t, root, "shop", "version: 1\nslug: shop\ndomains: {primary: shop.ru}\n")
	www := filepath.Join(root, "files")
	if err := os.MkdirAll(filepath.Join(www, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(www, "public", "index.php"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, root, "debug", "compose", file, "--uid", "1005", "--gid", "1006", "--www", www)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`user: "1005:1006"`, "SITECTL_WEBROOT: /app/public", "container_name: shop", "name: sitectl-shop"} {
		if !strings.Contains(out, want) {
			t.Errorf("compose has no %q:\n%s", want, out)
		}
	}

	if _, err := run(t, root, "debug", "compose", filepath.Join(root, "missing.yaml")); err == nil {
		t.Error("a missing file must be an error")
	}
}

func TestUnknownCommand(t *testing.T) {
	if _, err := run(t, t.TempDir(), "nope"); err == nil {
		t.Error("an unknown command must be an error")
	}
}

func TestExecuteExitCode(t *testing.T) {
	t.Setenv(rootEnv, t.TempDir())
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"sitectl", "nope"}
	if code := Execute("v"); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
}
