//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/naming"
)

const traefikImage = "traefik:v3.8.0"

// traefik starts Traefik configured as sitectl init does, attached to the network of the site. The ACME server is
// unreachable on purpose: routers with certresolver "le" must still serve, with the default certificate, until the
// domain points to the server.
func traefik(t *testing.T, s *site) string {
	t.Helper()
	name := s.slug + "-traefik"
	mustDocker(t, "run", "-d", "--rm", "--name", name, "--network", naming.Network(s.slug),
		"-v", "/var/run/docker.sock:/var/run/docker.sock:ro",
		traefikImage,
		"--entrypoints.web.address=:80",
		"--entrypoints.websecure.address=:443",
		"--entrypoints.web.http.redirections.entryPoint.to=websecure",
		"--entrypoints.web.http.redirections.entryPoint.scheme=https",
		"--certificatesresolvers.le.acme.tlschallenge=true",
		"--certificatesresolvers.le.acme.email=test@example.ru",
		"--certificatesresolvers.le.acme.storage=/tmp/acme.json",
		"--certificatesresolvers.le.acme.caserver=https://127.0.0.1:1/directory",
		"--log.level=DEBUG",
		"--log.nocolor=true",
		"--providers.docker=true",
		"--providers.docker.exposedbydefault=false",
		"--providers.docker.constraints=Label(`sitectl.site`,`"+s.slug+"`)",
	)
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := docker("logs", name)
			t.Logf("traefik log:\n%s", grepLines(logs, s.slug, "ERR", "WRN"))
		}
		_, _ = docker("rm", "-f", name)
	})
	return name
}

// via makes an HTTPS request through Traefik with the given Host, from a container on the network of the site.
// It returns "<code> <redirect url>\n<body>".
func via(t *testing.T, s *site, traefikName, scheme, host, path string) string {
	t.Helper()
	port := "443"
	if scheme == "http" {
		port = "80"
	}
	out, _ := docker("run", "--rm", "--network", naming.Network(s.slug), "--entrypoint", "curl",
		s.cfg.StaticImage(),
		"-sk", "--max-time", "5",
		"--connect-to", host+":"+port+":"+traefikName+":"+port,
		"-o", "/dev/stdout", "-w", "\n%{http_code} %{redirect_url}",
		scheme+"://"+host+path)
	return out
}

func TestTraefikRoutesDomainsAndAliases(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml: "domains:\n  primary: {{slug}}.test\n  aliases:\n" +
			"    - {host: www.{{slug}}.test}\n" +
			"    - {host: new.{{slug}}.test, mode: serve}\n",
		files: map[string]string{"index.php": `<?php echo "host=", $_SERVER["HTTP_HOST"], " https=", $_SERVER["HTTPS"] ?? "", " uri=", $_SERVER["REQUEST_URI"];`},
	}).start()
	tr := traefik(t, s)

	primary := s.slug + ".test"
	var out string
	eventually(t, 30*time.Second, func() string {
		out = via(t, s, tr, "https", primary, "/page?a=1")
		if strings.Contains(out, "host="+primary) {
			return ""
		}
		return "Traefik does not route the primary domain: " + short(out)
	})
	if !strings.Contains(out, "uri=/page?a=1") || !strings.HasSuffix(strings.TrimSpace(out), "200") {
		t.Errorf("primary: %s", out)
	}

	// a "serve" alias opens the same site under its own name
	if out := via(t, s, tr, "https", "new."+primary, "/"); !strings.Contains(out, "host=new."+primary) {
		t.Errorf("serve alias: %s", out)
	}

	// a "redirect" alias sends 301 to the primary domain and keeps the path and the query
	out = via(t, s, tr, "https", "www."+primary, "/catalog/item?id=5")
	if !strings.Contains(out, "301 https://"+primary+"/catalog/item?id=5") {
		t.Errorf("redirect alias: %s", out)
	}

	// plain HTTP goes to HTTPS
	if out := via(t, s, tr, "http", primary, "/x"); !strings.Contains(out, "https://"+primary+"/x") {
		t.Errorf("http -> https: %s", out)
	}

	// a domain of nobody is not routed to this site
	if out := via(t, s, tr, "https", "other.test", "/"); strings.Contains(out, "host=") {
		t.Errorf("unknown domain reached the site: %s", out)
	}
}

// grepLines returns the lines of s that contain any of the words.
func grepLines(s string, words ...string) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		for _, w := range words {
			if strings.Contains(line, w) {
				out = append(out, short(line))
				break
			}
		}
	}
	return strings.Join(out, "\n")
}
