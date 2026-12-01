//go:build integration

package integration

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPHPServesSite(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php": `<?php echo "front:", $_SERVER["REQUEST_URI"];`,
		"info.php":  `<?php echo PHP_VERSION, " uid=", posix_getuid(), " cwd=", getcwd();`,
		"style.css": "body{}",
	}}).start()

	s.expect("/", 200, "front:/")
	s.expect("/info.php", 200, "8.4.")
	s.expect("/info.php", 200, " uid="+strconv.Itoa(os.Getuid()))
	s.expect("/style.css", 200, "body{}")

	// front controller: a path that is not a file goes to index.php
	s.expect("/catalog/item-15?x=1", 200, "front:/catalog/item-15?x=1")

	// no X-Powered-By, the version of PHP is not shown to the world
	out := s.mustExec("curl", "-sI", "http://127.0.0.1:8080/info.php")
	if strings.Contains(strings.ToLower(out), "x-powered-by") {
		t.Errorf("expose_php must be off:\n%s", out)
	}
}

func TestPHPWebrootPublic(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"public/index.php": `<?php echo "laravel";`,
		".env":             "APP_KEY=secret",
		"config/app.php":   `<?php return ["secret" => 1];`,
	}}).start()

	s.expect("/", 200, "laravel")
	// code outside public/ is not reachable
	for _, path := range []string{"/.env", "/config/app.php", "/../.env", "/%2e%2e/.env"} {
		if code, body := s.get(path); strings.Contains(body, "secret") {
			t.Errorf("GET %s = %d, leaks a file outside public/: %q", path, code, short(body))
		}
	}
}

func TestPHPWebrootOverride(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml: "webroot: web\n",
		files: map[string]string{
			"web/index.php":    `<?php echo "web root";`,
			"public/index.php": `<?php echo "wrong root";`,
		},
	}).start()
	s.expect("/", 200, "web root")
}

func TestHiddenFilesAreClosed(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php":                    `<?php echo "ok";`,
		".env":                         "DB_PASSWORD=secret",
		".git/config":                  "secret",
		".config/php.ini":              "; secret",
		".config/crontab":              "# secret",
		"uploads/.htaccess":            "secret",
		"sub/.hidden/file.txt":         "secret",
		".well-known/acme-challenge/x": "challenge-ok",
	}}).start()

	for _, path := range []string{
		"/.env", "/.git/config", "/.config/php.ini", "/.config/crontab", "/uploads/.htaccess",
		"/sub/.hidden/file.txt", "/.git/", "/%2Eenv",
	} {
		code, body := s.get(path)
		if code != 404 || strings.Contains(body, "secret") {
			t.Errorf("GET %s = %d %q, want 404", path, code, short(body))
		}
	}
	s.expect("/.well-known/acme-challenge/x", 200, "challenge-ok")
}

func TestRulesCaddy(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php":          `<?php echo "front";`,
		"private/data.txt":   "secret",
		"uploads/shell.php":  `<?php echo "executed";`,
		"jsmart/rules.caddy": "@private path /private/*\nerror @private 403\n",
		".config/rules.caddy": "redir /old /new 301\n" +
			"@uploadsphp path /uploads/*.php\n" +
			"error @uploadsphp 403\n" +
			"import /app/jsmart/rules.caddy\n" +
			"header /index.php X-Site-Rule applied\n",
	}}).start()

	out := s.mustExec("curl", "-s", "-o", "/dev/null", "-w", "%{http_code} %{redirect_url}", "http://127.0.0.1:8080/old")
	if !strings.HasPrefix(out, "301 ") || !strings.HasSuffix(strings.TrimSpace(out), "/new") {
		t.Errorf("redir: %q", out)
	}
	if code, body := s.get("/uploads/shell.php"); code != 403 || strings.Contains(body, "executed") {
		t.Errorf("php in uploads: %d %q", code, body)
	}
	// an imported file works, as JSmart imports system/caddy/jsmart.caddy
	if code, _ := s.get("/private/data.txt"); code != 403 {
		t.Errorf("imported rule: %d", code)
	}
	if out := s.mustExec("curl", "-sI", "http://127.0.0.1:8080/index.php"); !strings.Contains(out, "X-Site-Rule: applied") {
		t.Errorf("header rule:\n%s", out)
	}
	// hidden files stay closed even with rules of the site
	if code, _ := s.get("/.config/rules.caddy"); code != 404 {
		t.Errorf("rules file is reachable: %d", code)
	}
}

func TestBrokenRulesStopTheStart(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php":           `<?php echo "ok";`,
		".config/rules.caddy": "this is not caddy {\n",
	}})
	if err := s.up(); err != nil {
		t.Fatal(err)
	}
	eventually(t, 30*time.Second, func() string {
		state := strings.TrimSpace(mustDocker(t, "inspect", "-f", "{{.State.Status}} {{.RestartCount}}", s.slug))
		if strings.HasPrefix(state, "running") && !strings.HasSuffix(state, " 0") {
			return ""
		}
		if strings.HasPrefix(state, "restarting") || strings.HasPrefix(state, "exited") {
			return ""
		}
		return "container with broken rules.caddy keeps running: " + state
	})
	if !strings.Contains(s.logs(), "rules.caddy") {
		t.Errorf("the log must name the broken file:\n%s", s.logs())
	}
}

func TestPHPIniOfSite(t *testing.T) {
	t.Parallel()
	probe := `<?php echo ini_get("memory_limit"), "|", ini_get("upload_max_filesize"), "|", ini_get("max_execution_time");`
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php":       probe,
		".config/php.ini": "memory_limit = 512M\nupload_max_filesize = 200M\n",
	}}).start()

	// the site value wins, the rest keeps the sitectl defaults
	s.expect("/", 200, "512M|200M|60")

	// the same in the CLI: cron, deploy and shell see the settings of the site
	if out := s.mustExec("php", "-r", `echo ini_get("memory_limit");`); strings.TrimSpace(out) != "512M" {
		t.Errorf("CLI memory_limit = %q", out)
	}
}

func TestPHPDefaults(t *testing.T) {
	t.Parallel()
	probe := `<?php
echo implode("|", [
	ini_get("memory_limit"), ini_get("upload_max_filesize"), ini_get("post_max_size"),
	date_default_timezone_get(), ini_get("display_errors"), ini_get("sendmail_path"),
	ini_get("opcache.enable"), ini_get("opcache.validate_timestamps"), ini_get("session.save_path"),
	implode(",", array_map("strtolower", get_loaded_extensions())),
]);`
	s := newSite(t, siteOptions{files: map[string]string{"index.php": probe}}).start()

	_, body := s.get("/")
	parts := strings.Split(body, "|")
	if len(parts) != 10 {
		t.Fatalf("probe: %q", body)
	}
	want := []string{"256M", "64M", "64M", "Europe/Moscow", "", "/usr/bin/msmtp -t -i", "1", "1", "/home/site/.php/sessions"}
	for i, w := range want {
		if parts[i] != w {
			t.Errorf("setting %d = %q, want %q", i, parts[i], w)
		}
	}
	for _, ext := range []string{"mysqli", "pdo_mysql", "gd", "intl", "zip", "zend opcache", "bcmath", "exif", "soap", "redis", "mbstring", "curl", "xml", "posix"} {
		if !strings.Contains(","+parts[9]+",", ","+ext+",") {
			t.Errorf("extension %s is missing: %s", ext, parts[9])
		}
	}
}

func TestPHPErrorsGoToLog(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php": `<?php trigger_error("sitectl-test-warning", E_USER_WARNING); echo "page";`,
	}}).start()

	code, body := s.get("/")
	if code != 200 || strings.Contains(body, "sitectl-test-warning") {
		t.Errorf("errors must not be shown on the page: %d %q", code, body)
	}
	eventually(t, 10*time.Second, func() string {
		if strings.Contains(s.logs(), "sitectl-test-warning") {
			return ""
		}
		return "the PHP warning is not in the container log"
	})
}

func TestRealClientIP(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php": `<?php echo $_SERVER["REMOTE_ADDR"];`,
	}}).start()

	// Traefik is on a private network: its X-Forwarded-For is trusted
	_, body := s.request("GET", "/", map[string]string{"X-Forwarded-For": "203.0.113.7"})
	if strings.TrimSpace(body) != "203.0.113.7" {
		t.Errorf("REMOTE_ADDR = %q, want the forwarded client 203.0.113.7", body)
	}
}

func TestSessionsSurviveRecreate(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php": `<?php session_start(); $_SESSION["n"] = ($_SESSION["n"] ?? 0) + 1; echo session_id(), "=", $_SESSION["n"];`,
	}}).start()

	jar := "/home/site/cookies.txt"
	call := func() string {
		return strings.TrimSpace(s.mustExec("curl", "-s", "-b", jar, "-c", jar, "http://127.0.0.1:8080/"))
	}
	first := call()
	if !strings.HasSuffix(first, "=1") {
		t.Fatalf("first request: %q", first)
	}

	mustDocker(t, "compose", "-f", s.compose, "up", "-d", "--force-recreate")
	s.waitHTTP()

	if second := call(); !strings.HasSuffix(second, "=2") {
		t.Errorf("the session is lost after the container was recreated: %q then %q", first, second)
	}
}

func TestDatabaseEnv(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml:       "database: {names: [{{slug}}__main], env: true}\nenv: {APP_ENV: production, PRICE: \"cost $5\"}\n",
		dbPassword: "p$ss",
		files:      map[string]string{"index.php": `<?php foreach (["DB_HOST","DB_PORT","DB_DATABASE","DB_USERNAME","DB_PASSWORD","APP_ENV","PRICE"] as $k) echo $k, "=", getenv($k), "\n";`},
	}).start()

	_, body := s.get("/")
	for _, want := range []string{
		"DB_HOST=mysql", "DB_PORT=3306", "DB_DATABASE=" + s.slug + "__main", "DB_USERNAME=" + s.slug,
		"DB_PASSWORD=p$ss", "APP_ENV=production", "PRICE=cost $5",
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("env %s is missing:\n%s", want, body)
		}
	}
}
