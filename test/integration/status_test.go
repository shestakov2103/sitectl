//go:build integration

package integration

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/logs"
)

// TestLogsAndState reads the real log of a site (requests, PHP errors, cron) through the filters, and its state:
// docker stats, file size, certificates with the reason Traefik gives for a missing one.
func TestLogsAndState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newServer(t)
	host := "logs-" + randomSlug() + ".test"
	s, err := srv.app.AddSite(ctx, app.AddOptions{Domain: host, NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	slug := s.Slug
	srv.write(slug, "index.php", `<?php if (isset($_GET['boom'])) { trigger_error("boom-warning", E_USER_WARNING); undefined_fn(); } echo "ok";`)
	srv.write(slug, ".config/crontab", "* * * * * * * echo cron-tick\n")
	if err := srv.app.Restart(ctx, slug); err != nil {
		t.Fatal(err)
	}
	srv.expect(host, "/", 200, "ok")
	srv.get(host, "/?boom=1")

	read := func(f logs.Filter) string {
		var out bytes.Buffer
		if err := srv.app.Logs(ctx, slug, app.LogOptions{Filter: f}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	eventually(t, 20*time.Second, func() string {
		all := read(logs.Filter{})
		for _, want := range []string{"200 GET " + host + "/", "500 GET " + host + "/?boom=1", "boom-warning",
			"PHP Fatal error", "cron echo cron-tick: cron-tick", "cron ✓ echo cron-tick"} {
			if !strings.Contains(all, want) {
				return "the log lacks " + want + ":\n" + tail(all, 15)
			}
		}
		return ""
	})

	errs := read(logs.Filter{Kinds: []logs.Kind{logs.Error}})
	if !strings.Contains(errs, "boom-warning") || !strings.Contains(errs, "500 GET") || strings.Contains(errs, "200 GET") ||
		strings.Contains(errs, "cron-tick") {
		t.Errorf("errors:\n%s", errs)
	}
	if cron := read(logs.Filter{Kinds: []logs.Kind{logs.Cron}}); strings.Contains(cron, "GET") || !strings.Contains(cron, "cron-tick") {
		t.Errorf("cron:\n%s", cron)
	}
	if got := read(logs.Filter{Grep: "BOOM=1"}); strings.Count(got, "\n") != 1 {
		t.Errorf("grep:\n%s", got)
	}

	// follow stops with the context, as Ctrl+C does
	fctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var followed bytes.Buffer
	start := time.Now()
	if err := srv.app.Logs(fctx, slug, app.LogOptions{Follow: true, Tail: 1, Filter: logs.Filter{Kinds: []logs.Kind{logs.Cron}}}, &followed); err != nil {
		t.Errorf("follow: %v", err)
	}
	if time.Since(start) > 10*time.Second || !strings.Contains(followed.String(), "cron-tick") {
		t.Errorf("follow did not stream new lines or did not stop: %q", followed.String())
	}

	info, err := srv.app.SiteInfo(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	if info.Status.State != "running" || info.Stat == nil || info.Stat.MemUsed <= 0 || info.Stat.MemLimit != 1<<30 {
		t.Errorf("container: %+v %+v", info.Status, info.Stat)
	}
	if info.FilesSize <= 0 || info.Started.IsZero() {
		t.Errorf("files %d, started %v", info.FilesSize, info.Started)
	}
	// the test Traefik asks a CA that does not exist: no certificate, and the reason from its log
	if len(info.Certs) != 1 || !info.Certs[0].NotAfter.IsZero() {
		t.Fatalf("certs: %+v", info.Certs)
	}
	eventually(t, 30*time.Second, func() string {
		info, _ := srv.app.SiteInfo(ctx, slug)
		if info.Certs[0].Problem == "" {
			out, _ := docker("logs", "--tail", "5", srv.cfg.Stack.Traefik)
			return "no reason for the missing certificate; traefik:\n" + out
		}
		t.Logf("missing certificate: %s", info.Certs[0].Problem)
		return ""
	})

	server, err := srv.app.ServerInfo(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if server.Traefik != "running" || server.MySQL != "running" || server.Docker == "" || len(server.Sites) != 1 ||
		server.Stats[slug].MemUsed <= 0 {
		t.Errorf("server: %+v", server)
	}
}
