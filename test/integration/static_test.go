//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"
)

func TestStaticSite(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml: "type: static\n",
		files: map[string]string{
			"index.html":   "<h1>landing</h1>",
			"app.js":       "console.log(1)",
			"config.php":   `<?php $password = "secret";`,
			".env":         "secret",
			".git/HEAD":    "secret",
			"img/logo.svg": "<svg/>",
		},
	}).start()

	s.expect("/", 200, "landing")
	s.expect("/app.js", 200, "console.log")
	s.expect("/img/logo.svg", 200, "<svg/>")

	// no PHP here: the source of a .php file must not be sent as text
	for _, path := range []string{"/config.php", "/.env", "/.git/HEAD"} {
		code, body := s.get(path)
		if code != 404 || strings.Contains(body, "secret") {
			t.Errorf("GET %s = %d %q, want 404", path, code, short(body))
		}
	}
	s.expect("/missing", 404, "")

	if got := strings.TrimSpace(s.mustExec("whoami")); got != s.slug {
		t.Errorf("whoami = %q", got)
	}
	for _, tool := range [][]string{{"git", "--version"}, {"supercronic", "-version"}, {"test", "-x", "/usr/local/bin/sitectl-sftp-server"}} {
		if out, err := s.exec(tool...); err != nil {
			t.Errorf("%v: %v\n%s", tool, err, out)
		}
	}
}

func TestStaticSPA(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml: "type: static\nwebroot: dist\n",
		files: map[string]string{
			"dist/index.html":     "<div id=app>spa</div>",
			"dist/assets/a.js":    "js",
			"src/main.js":         "source",
			".config/rules.caddy": "try_files {path} /index.html\n",
		},
	}).start()

	s.expect("/", 200, "spa")
	s.expect("/users/15", 200, "spa")
	s.expect("/assets/a.js", 200, "js")
	if _, body := s.get("/src/main.js"); strings.Contains(body, "source") {
		t.Error("files outside the web root are served")
	}
}

func TestStaticCron(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml: "type: static\n",
		files: map[string]string{
			"index.html":      "x",
			".config/crontab": "*/1 * * * * * * date > /app/now.txt\n",
		},
	}).start()

	eventually(t, 20*time.Second, func() string {
		if code, _ := s.get("/now.txt"); code == 200 {
			return ""
		}
		return "the cron of a static site did not run"
	})
}
