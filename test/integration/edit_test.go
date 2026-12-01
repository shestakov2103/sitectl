//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// TestDomainsAndSettings changes a running site: domains through Traefik, limits of the container, cron, and a
// failed change rolled back while the site keeps answering.
func TestDomainsAndSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newServer(t)
	id := randomSlug()
	primary, extra, old := "a-"+id+".test", "b-"+id+".test", "c-"+id+".test"
	s, err := srv.app.AddSite(ctx, app.AddOptions{Domain: primary, NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	slug := s.Slug
	srv.write(slug, "index.php", `<?php echo "host=", $_SERVER['HTTP_HOST'];`)
	srv.write(slug, ".config/crontab", "* * * * * * * echo tick\n")
	if err := srv.app.Restart(ctx, slug); err != nil {
		t.Fatal(err)
	}
	srv.expect(primary, "/", 200, "host="+primary)

	// domains
	if err := srv.app.AddDomain(ctx, slug, extra, registry.AliasServe); err != nil {
		t.Fatal(err)
	}
	if err := srv.app.AddDomain(ctx, slug, old, registry.AliasRedirect); err != nil {
		t.Fatal(err)
	}
	srv.expect(extra, "/", 200, "host="+extra)
	eventually(t, 20*time.Second, func() string {
		code, _, h := srv.get(old, "/page?x=1")
		if code != 301 || h.Get("Location") != "https://"+primary+"/page?x=1" {
			return "redirect: " + h.Get("Location")
		}
		return ""
	})
	if err := srv.app.SetPrimary(ctx, slug, extra); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, func() string {
		code, _, h := srv.get(primary, "/")
		if code != 301 || h.Get("Location") != "https://"+extra+"/" {
			return "the old primary must redirect to the new one: " + h.Get("Location")
		}
		return ""
	})
	if err := srv.app.RemoveDomain(ctx, slug, old); err != nil {
		t.Fatal(err)
	}
	srv.expect(old, "/", 404, "")

	// limits: the container is recreated with them
	if err := srv.app.SetSiteValue(ctx, slug, "memory", "640m"); err != nil {
		t.Fatal(err)
	}
	if mem := strings.TrimSpace(mustDocker(t, "inspect", "-f", "{{.HostConfig.Memory}}", slug)); mem != "671088640" {
		t.Errorf("memory limit %s", mem)
	}
	srv.expect(extra, "/", 200, "host="+extra)

	// a broken rules.caddy: the change is refused, site.yaml and the container stay
	srv.write(slug, ".config/rules.caddy", "this is not caddy {\n")
	if err := srv.app.SetSiteValue(ctx, slug, "memory", "700m"); err == nil {
		t.Error("a change with broken rules applied")
	}
	if s, _ := registry.LoadSite(srv.app.Layout, srv.cfg, slug); s.Memory != "640m" {
		t.Errorf("site.yaml memory %s", s.Memory)
	}
	srv.expect(extra, "/", 200, "host="+extra)
	srv.write(slug, ".config/rules.caddy", "")

	// cron: the jobs, their next run, the last run seen in the real log
	eventually(t, 20*time.Second, func() string {
		info, err := srv.app.CronJobs(ctx, slug)
		if err != nil || len(info.Jobs) != 1 {
			return "cron: " + err.Error()
		}
		j := info.Jobs[0]
		if j.Command != "echo tick" || j.Next.IsZero() || j.Last.IsZero() || j.LastFailed {
			return "cron job: " + j.Command
		}
		if time.Since(j.Last) > time.Minute {
			return "last run too old: " + j.Last.String()
		}
		return ""
	})
}
