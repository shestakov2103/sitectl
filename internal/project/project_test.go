package project

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func touch(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWebroot(t *testing.T) {
	plain := t.TempDir()
	touch(t, filepath.Join(plain, "index.php"))
	if got := Webroot(plain, ""); got != "" {
		t.Errorf("plain site: %q, want the root", got)
	}

	laravel := t.TempDir()
	touch(t, filepath.Join(laravel, "artisan"))
	touch(t, filepath.Join(laravel, "public", "index.php"))
	if got := Webroot(laravel, ""); got != "public" {
		t.Errorf("laravel: %q, want public", got)
	}

	spa := t.TempDir()
	touch(t, filepath.Join(spa, "public", "index.html"))
	if got := Webroot(spa, ""); got != "public" {
		t.Errorf("built front-end: %q, want public", got)
	}

	if got := Webroot(laravel, "web"); got != "web" {
		t.Errorf("override: %q, want web", got)
	}

	if got := Webroot(filepath.Join(t.TempDir(), "missing"), ""); got != "" {
		t.Errorf("missing folder: %q, want the root", got)
	}
}

func TestContainerWebroot(t *testing.T) {
	if got := ContainerWebroot(""); got != "/app" {
		t.Errorf("%q", got)
	}
	if got := ContainerWebroot("public"); got != "/app/public" {
		t.Errorf("%q", got)
	}
}

func TestReadConfig(t *testing.T) {
	www := t.TempDir()

	c, err := ReadConfig(www)
	if err != nil || c.Rules || c.Crontab || len(c.Foreign) != 0 {
		t.Fatalf("no .config: %+v, %v", c, err)
	}

	touch(t, filepath.Join(www, ConfigDir, RulesFile))
	touch(t, filepath.Join(www, ConfigDir, CrontabFile))
	touch(t, filepath.Join(www, ConfigDir, "composer", "auth.json"))

	c, err = ReadConfig(www)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Rules || !c.Crontab || c.PHPIni || c.Deploy {
		t.Errorf("files: %+v", c)
	}
	if !slices.Equal(c.Foreign, []string{"composer"}) {
		t.Errorf("foreign: %v, want [composer]", c.Foreign)
	}
}
