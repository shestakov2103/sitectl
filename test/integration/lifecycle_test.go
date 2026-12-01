//go:build integration

package integration

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
	dockercli "github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/system"
)

// server is a whole sitectl server of a test: its own folders, Traefik and MySQL under unique names and ports.
type server struct {
	t     *testing.T
	app   *app.App
	cfg   *registry.Config
	https int
	http  int
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

type testLog struct{ t *testing.T }

func (w testLog) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// newServer prepares config.yaml for a test server and runs InitStack.
func newServer(t *testing.T) *server {
	t.Helper()
	root, err := os.MkdirTemp("", "sitectl-srv-")
	if err != nil {
		t.Fatal(err)
	}
	l := registry.LayoutAt(root)

	id := randomSlug()
	cfg := testConfig()
	cfg.Stack = registry.Stack{Project: id, Traefik: id + "-traefik", MySQL: id + "-mysql", MySQLVolume: id + "-mysql"}
	cfg.Traefik.HTTPPort = freePort(t)
	cfg.Traefik.HTTPSPort = freePort(t)
	cfg.Traefik.ACMEServer = "https://127.0.0.1:1/directory" // no certificates in tests: the default one is served
	cfg.MySQL.BufferPool = "128M"
	if err := registry.SaveConfig(l, cfg); err != nil {
		t.Fatal(err)
	}

	srv := &server{
		t:     t,
		cfg:   cfg,
		http:  cfg.Traefik.HTTPPort,
		https: cfg.Traefik.HTTPSPort,
		app: &app.App{
			Layout:       l,
			Docker:       dockercli.New(),
			Users:        &system.StaticUsers{UID: os.Getuid(), GID: os.Getgid()},
			Out:          testLog{t},
			ReadyTimeout: 60 * time.Second,
		},
	}

	t.Cleanup(func() {
		ctx := context.Background()
		if slugs, _ := registry.ListSites(l); len(slugs) > 0 {
			for _, slug := range slugs {
				_ = srv.app.Remove(ctx, slug)
			}
		}
		_, _ = docker("compose", "-f", l.StackComposeFile(), "down", "--volumes", "--timeout", "2")
		_ = os.RemoveAll(root)
	})

	if err := srv.app.InitStack(context.Background(), app.StackOptions{Email: "admin@example.ru"}); err != nil {
		t.Fatal(err)
	}
	return srv
}

// get makes an HTTPS request through the Traefik of the server, as a browser would to host.
func (s *server) get(host, path string) (int, string, http.Header) {
	s.t.Helper()
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: host},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+strconv.Itoa(s.https))
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get("https://" + host + path)
	if err != nil {
		return 0, err.Error(), nil
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

// expect waits until host+path answers code with a body containing want: Traefik picks up changes within
// a second or two.
func (s *server) expect(host, path string, code int, want string) {
	s.t.Helper()
	eventually(s.t, 20*time.Second, func() string {
		got, body, _ := s.get(host, path)
		if got == code && strings.Contains(body, want) {
			return ""
		}
		return "GET https://" + host + path + " = " + strconv.Itoa(got) + " " + short(body) +
			", want " + strconv.Itoa(code) + " with " + strconv.Quote(want)
	})
}

func (s *server) write(slug, name, content string) {
	s.t.Helper()
	file := s.app.Layout.WWWDir(slug) + "/" + name
	if err := os.MkdirAll(file[:strings.LastIndex(file, "/")], 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func TestServerAndSiteLifecycle(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	ctx := context.Background()
	l := srv.app.Layout

	// init can be run again without recreating anything
	before := mustDocker(t, "inspect", "-f", "{{.State.StartedAt}}", srv.cfg.Stack.Traefik)
	if err := srv.app.InitStack(ctx, app.StackOptions{}); err != nil {
		t.Fatal(err)
	}
	if after := mustDocker(t, "inspect", "-f", "{{.State.StartedAt}}", srv.cfg.Stack.Traefik); after != before {
		t.Error("a second init recreated Traefik")
	}

	// MySQL works with the generated root password, which is root-only
	if info, err := os.Stat(l.MySQLRootPasswordFile()); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("root password file: %v %v", info, err)
	}
	out := mustDocker(t, "exec", srv.cfg.Stack.MySQL, "sh", "-c", `MYSQL_PWD="$(cat /run/secrets/root_password)" mysql -uroot -N -e "SELECT 40+2"`)
	if strings.TrimSpace(out) != "42" {
		t.Errorf("mysql: %q", out)
	}

	domain := randomSlug() + ".test"
	s, err := srv.app.AddSite(ctx, app.AddOptions{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	slug := s.Slug
	if len(s.Domains.Aliases) != 1 || s.Domains.Aliases[0].Host != "www."+domain {
		t.Errorf("a second-level domain gets www: %+v", s.Domains)
	}
	for path, mode := range map[string]os.FileMode{
		l.SiteFile(slug): 0o600, l.SecretsFile(slug): 0o600, l.ComposeFile(slug): 0o600, l.MsmtpFile(slug): 0o640,
	} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v, want mode %o", path, err, mode)
		}
	}

	// an empty site answers 404; uploaded files work at once, without apply
	srv.expect(domain, "/", 404, "")
	srv.write(slug, "index.php", `<?php echo "site ", $_SERVER["HTTP_HOST"], " ", $_SERVER["REMOTE_ADDR"];`)
	srv.expect(domain, "/", 200, "site "+domain)

	// www redirects to the primary domain with the path
	code, _, hdr := srv.get("www."+domain, "/a/b?c=1")
	if code != 301 || hdr.Get("Location") != "https://"+domain+"/a/b?c=1" {
		t.Errorf("www: %d %s", code, hdr.Get("Location"))
	}

	// a new serve alias through site.yaml and apply
	cfg := srv.cfg
	site, _ := registry.LoadSite(l, cfg, slug)
	site.Domains.Aliases = append(site.Domains.Aliases, registry.Alias{Host: "new." + domain, Mode: registry.AliasServe})
	if err := registry.SaveSite(l, cfg, site); err != nil {
		t.Fatal(err)
	}
	if err := srv.app.Apply(ctx, slug); err != nil {
		t.Fatal(err)
	}
	srv.expect("new."+domain, "/", 200, "site new."+domain)

	// status
	st, err := srv.app.Status(ctx)
	if err != nil || len(st) != 1 || st[0].State != "running" {
		t.Errorf("status: %+v %v", st, err)
	}

	// stop and start
	if err := srv.app.Stop(ctx, slug); err != nil {
		t.Fatal(err)
	}
	srv.expect(domain, "/", 404, "")
	if st, _ := srv.app.Status(ctx); st[0].State != "stopped" || st[0].Site.Enabled {
		t.Errorf("stopped status: %+v", st[0])
	}
	if err := srv.app.Start(ctx, slug); err != nil {
		t.Fatal(err)
	}
	srv.expect(domain, "/", 200, "site ")

	// a broken rules.caddy stops apply and restart before the running container is touched
	started := mustDocker(t, "inspect", "-f", "{{.State.StartedAt}}", slug)
	srv.write(slug, ".config/rules.caddy", "redir /old\n  this is { broken\n")
	if err := srv.app.Apply(ctx, slug); err == nil || !strings.Contains(err.Error(), "rules.caddy") {
		t.Errorf("apply with broken rules: %v", err)
	}
	if err := srv.app.Restart(ctx, slug); err == nil || !strings.Contains(err.Error(), "rules.caddy") {
		t.Errorf("restart with broken rules: %v", err)
	}
	if now := mustDocker(t, "inspect", "-f", "{{.State.StartedAt}}", slug); now != started {
		t.Error("the running container was restarted despite broken rules")
	}
	srv.expect(domain, "/", 200, "site ")

	// the same for a broken crontab
	srv.write(slug, ".config/rules.caddy", "redir /old /new 301\n")
	srv.write(slug, ".config/crontab", "not a cron line\n")
	if err := srv.app.Apply(ctx, slug); err == nil || !strings.Contains(err.Error(), "crontab") {
		t.Errorf("apply with broken crontab: %v", err)
	}

	// fixed: apply works, the rule is live after restart
	srv.write(slug, ".config/crontab", "*/5 * * * * echo ok\n")
	if err := srv.app.Restart(ctx, slug); err != nil {
		t.Fatal(err)
	}
	// Traefik routes to the restarted container again within its provider delay (2 s)
	eventually(t, 20*time.Second, func() string {
		code, _, hdr := srv.get(domain, "/old")
		if code == 301 && strings.HasSuffix(hdr.Get("Location"), "/new") {
			return ""
		}
		return "rule after restart: " + strconv.Itoa(code) + " " + hdr.Get("Location")
	})

	// remove: container, network and folder are gone, the domain is free
	if err := srv.app.Remove(ctx, slug); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.SiteDir(slug)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("folder left: %v", err)
	}
	if _, err := docker("inspect", slug); err == nil {
		t.Error("container left")
	}
	if _, err := docker("network", "inspect", "sitectl-"+slug); err == nil {
		t.Error("network left")
	}
	srv.expect(domain, "/", 404, "")
}

func TestAddSiteRefusals(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	ctx := context.Background()

	domain := randomSlug() + ".test"
	s, err := srv.app.AddSite(ctx, app.AddOptions{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]app.AddOptions{
		"same slug":             {Domain: "other-" + domain, Slug: s.Slug},
		"same domain":           {Domain: domain, Slug: randomSlug()},
		"domain is a www alias": {Domain: "www." + domain, Slug: randomSlug()},
		"bad domain":            {Domain: "not a domain"},
		"bad slug":              {Domain: randomSlug() + ".test", Slug: "Bad-Slug"},
		"stack name":            {Domain: randomSlug() + ".test", Slug: srv.cfg.Stack.Project},
		"unknown php":           {Domain: randomSlug() + ".test", PHP: "7.4"},
	}
	for name, opt := range cases {
		if _, err := srv.app.AddSite(ctx, opt); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}

	// refused sites leave nothing behind
	slugs, _ := registry.ListSites(srv.app.Layout)
	if len(slugs) != 1 {
		t.Errorf("sites after refusals: %v", slugs)
	}
}

func TestInitRestoresNetworks(t *testing.T) {
	t.Parallel()
	srv := newServer(t)
	ctx := context.Background()

	domain := randomSlug() + ".test"
	s, err := srv.app.AddSite(ctx, app.AddOptions{Domain: domain, NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.write(s.Slug, "index.html", "<p>kept</p>")
	srv.write(s.Slug, "index.php", `<?php echo "kept";`)
	srv.expect(domain, "/", 200, "kept")

	// Traefik recreated (an update of its image, a manual "down"): it loses the network of the site
	mustDocker(t, "compose", "-f", srv.app.Layout.StackComposeFile(), "down", "--timeout", "2")
	if err := srv.app.InitStack(ctx, app.StackOptions{}); err != nil {
		t.Fatal(err)
	}
	srv.expect(domain, "/", 200, "kept")
}

func TestSiteNeedsInit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	l := registry.LayoutAt(root)
	cfg := testConfig()
	cfg.Stack = registry.Stack{Project: "none" + randomSlug(), Traefik: "none-traefik-" + randomSlug(), MySQL: "none-mysql", MySQLVolume: "none-mysql"}
	if err := registry.SaveConfig(l, cfg); err != nil {
		t.Fatal(err)
	}
	a := &app.App{Layout: l, Docker: dockercli.New(), Users: &system.StaticUsers{}}
	if _, err := a.AddSite(context.Background(), app.AddOptions{Domain: "x.test"}); !errors.Is(err, app.ErrNotInitialized) {
		t.Errorf("add before init: %v", err)
	}
}
