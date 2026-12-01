package render

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/shestakov2103/sitectl/internal/registry"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func site(t *testing.T, body string) *registry.Site {
	t.Helper()
	s, err := registry.ParseSite([]byte(body), registry.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func input(t *testing.T, body string) SiteInput {
	return SiteInput{
		Site:   site(t, body),
		Config: registry.DefaultConfig(),
		Layout: registry.DefaultLayout(),
		UID:    1001,
		GID:    1001,
	}
}

func parse(t *testing.T, data []byte) composeFile {
	t.Helper()
	var f composeFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		t.Fatalf("compose.yaml is not valid YAML: %v\n%s", err, data)
	}
	return f
}

// golden compares the output with testdata/<name>; go test ./internal/render -update rewrites it.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	file := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(file, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(got) != string(want) {
		t.Errorf("%s differs from the output (run with -update after checking):\n%s", file, got)
	}
}

const phpSite = `
version: 1
slug: stim
domains:
  primary: stim-tricotage.ru
  aliases:
    - host: www.stim-tricotage.ru
    - host: new.stim-tricotage.ru
      mode: serve
php: {version: "8.3"}
cron: {overlapping: true}
database: {names: [stim__main], env: true}
env:
  PRICE: "cost $5"
`

func TestComposePHP(t *testing.T) {
	in := input(t, phpSite)
	in.DBPassword = "secret"

	out, err := Compose(in)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "php.compose.yaml", out)

	f := parse(t, out)
	svc := f.Services["site"]

	if f.Name != "sitectl-stim" || svc.ContainerName != "stim" {
		t.Errorf("names: project %q, container %q", f.Name, svc.ContainerName)
	}
	if svc.Image != "ghcr.io/shestakov2103/sitectl-php:8.3" {
		t.Errorf("image %q", svc.Image)
	}
	if svc.User != "1001:1001" || svc.MemLimit != "1g" {
		t.Errorf("user %q, memory %q", svc.User, svc.MemLimit)
	}
	if f.Networks["site"].Name != "sitectl-stim" || !f.Networks["site"].External {
		t.Errorf("network %+v", f.Networks["site"])
	}
	if !strings.Contains(strings.Join(svc.Volumes, " "), "/srv/sites/stim/msmtprc:/etc/msmtprc:ro") {
		t.Errorf("php sites get msmtprc: %v", svc.Volumes)
	}

	env := svc.Environment
	if env["SITECTL_WEBROOT"] != "/app" || env["SITECTL_CRON"] != "1" || env["SITECTL_CRON_OVERLAPPING"] != "1" {
		t.Errorf("sitectl env: %v", env)
	}
	if env["DB_HOST"] != "mysql" || env["DB_DATABASE"] != "stim__main" || env["DB_USERNAME"] != "stim" || env["DB_PASSWORD"] != "secret" {
		t.Errorf("database env: %v", env)
	}
	if env["PRICE"] != "cost $$5" {
		t.Errorf("$ must be escaped for compose: %q", env["PRICE"])
	}

	l := svc.Labels
	if l["traefik.http.routers.stim-0.rule"] != "Host(`stim-tricotage.ru`)" ||
		l["traefik.http.routers.stim-1.rule"] != "Host(`new.stim-tricotage.ru`)" {
		t.Errorf("serve routers: %v", l)
	}
	if l["traefik.http.routers.stim-r0.rule"] != "Host(`www.stim-tricotage.ru`)" ||
		l["traefik.http.routers.stim-r0.middlewares"] != "stim-to-primary" {
		t.Errorf("redirect router: %v", l)
	}
	if l["traefik.http.middlewares.stim-to-primary.redirectregex.replacement"] != "https://stim-tricotage.ru$${1}" {
		t.Errorf("redirect replacement must keep the path and escape $: %q",
			l["traefik.http.middlewares.stim-to-primary.redirectregex.replacement"])
	}
	if l["traefik.http.services.stim.loadbalancer.server.port"] != "8080" {
		t.Errorf("port label: %v", l)
	}
}

func TestComposeWebroot(t *testing.T) {
	in := input(t, "version: 1\nslug: shop\ndomains: {primary: shop.ru}\n")
	in.Webroot = "public"
	out, err := Compose(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := parse(t, out).Services["site"].Environment["SITECTL_WEBROOT"]; got != "/app/public" {
		t.Errorf("webroot %q", got)
	}
}

func TestComposeNoRedirects(t *testing.T) {
	out, err := Compose(input(t, "version: 1\nslug: shop\ndomains: {primary: new.shop.ru}\n"))
	if err != nil {
		t.Fatal(err)
	}
	for k := range parse(t, out).Services["site"].Labels {
		if strings.Contains(k, "middlewares") {
			t.Errorf("a site without redirect aliases must have no middleware: %s", k)
		}
	}
}

func TestComposeStatic(t *testing.T) {
	out, err := Compose(input(t, "version: 1\nslug: land\ntype: static\ndomains: {primary: land.ru}\nwebroot: dist\n"))
	if err != nil {
		t.Fatal(err)
	}
	svc := parse(t, out).Services["site"]
	if svc.Image != "ghcr.io/shestakov2103/sitectl-static:latest" || svc.MemLimit != "128m" {
		t.Errorf("static: image %q, memory %q", svc.Image, svc.MemLimit)
	}
	if strings.Contains(strings.Join(svc.Volumes, " "), "msmtprc") {
		t.Error("static sites have no PHP mail")
	}
}

func TestComposeApp(t *testing.T) {
	body := "version: 1\nslug: api\ntype: app\ndomains: {primary: api.example.ru}\n" +
		"app: {image: 'node:22-alpine', command: [node, server.js], port: 3000}\n"
	out, err := Compose(input(t, body))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "app.compose.yaml", out)

	svc := parse(t, out).Services["site"]
	if svc.Image != "node:22-alpine" || strings.Join(svc.Command, " ") != "node server.js" {
		t.Errorf("app: image %q, command %v", svc.Image, svc.Command)
	}
	if svc.Labels["traefik.http.services.api.loadbalancer.server.port"] != "3000" {
		t.Errorf("app port: %v", svc.Labels)
	}
	if _, ok := svc.Environment["SITECTL_CRON"]; ok {
		t.Error("app images have no sitectl start script")
	}
}

func TestComposeDBEnvNeedsPassword(t *testing.T) {
	if _, err := Compose(input(t, phpSite)); err == nil {
		t.Error("database.env without a password must be an error")
	}
}
