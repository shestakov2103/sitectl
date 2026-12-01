package render

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/shestakov2103/sitectl/internal/registry"
)

func TestTraefikConfig(t *testing.T) {
	cfg := registry.DefaultConfig()
	cfg.ACMEEmail = "admin@example.ru"

	out, err := TraefikConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "traefik.yml", out)

	var conf struct {
		EntryPoints map[string]struct {
			Address string
			HTTP    struct {
				Redirections struct {
					EntryPoint struct {
						To        string
						Scheme    string
						Permanent bool
					} `yaml:"entryPoint"`
				}
			} `yaml:"http"`
		} `yaml:"entryPoints"`
		CertificatesResolvers map[string]struct {
			ACME map[string]any `yaml:"acme"`
		} `yaml:"certificatesResolvers"`
		Providers struct {
			Docker map[string]any
			File   map[string]any
		}
	}
	if err := yaml.Unmarshal(out, &conf); err != nil {
		t.Fatal(err)
	}

	web := conf.EntryPoints["web"]
	if web.Address != ":80" || web.HTTP.Redirections.EntryPoint.To != "websecure" || !web.HTTP.Redirections.EntryPoint.Permanent {
		t.Errorf("web entry point: %+v", web)
	}
	if conf.EntryPoints["websecure"].Address != ":443" {
		t.Errorf("websecure: %+v", conf.EntryPoints["websecure"])
	}

	acme := conf.CertificatesResolvers["le"].ACME
	if acme["email"] != "admin@example.ru" || acme["storage"] != "/acme.json" || acme["tlsChallenge"] == nil {
		t.Errorf("acme: %v", acme)
	}
	if _, ok := acme["caServer"]; ok {
		t.Error("production config must use the default Let's Encrypt server")
	}
	// containers made by hand are never published by accident
	if conf.Providers.Docker["exposedByDefault"] != false {
		t.Errorf("docker provider: %v", conf.Providers.Docker)
	}
	if conf.Providers.File["directory"] != "/etc/traefik/dynamic" {
		t.Errorf("file provider: %v", conf.Providers.File)
	}
}

func TestTraefikConfigOptional(t *testing.T) {
	cfg := registry.DefaultConfig()
	cfg.Traefik.ACMEServer = "https://acme-staging-v02.api.letsencrypt.org/directory"
	out, err := TraefikConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if strings.Contains(text, "email:") {
		t.Error("no email in config.yaml: Traefik must not get an empty one")
	}
	if !strings.Contains(text, "caServer: https://acme-staging-v02") {
		t.Errorf("caServer:\n%s", text)
	}
}

func TestStackCompose(t *testing.T) {
	cfg := registry.DefaultConfig()
	out, err := StackCompose(cfg, registry.DefaultLayout())
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "stack.compose.yaml", out)

	f := parse(t, out)
	tr, my := f.Services["traefik"], f.Services["mysql"]

	if f.Name != "sitectl" || f.Networks["default"].Name != "sitectl" || f.Volumes["sitectl-mysql"].Name != "sitectl-mysql" {
		t.Errorf("project: %+v", f)
	}
	if tr.ContainerName != "traefik" || strings.Join(tr.Ports, ",") != "80:80,443:443" || tr.Labels[RoleLabel] != RoleTraefik {
		t.Errorf("traefik: %+v", tr)
	}
	vols := strings.Join(tr.Volumes, "\n")
	for _, want := range []string{
		"/var/run/docker.sock:/var/run/docker.sock:ro",
		"/var/lib/sitectl/traefik/traefik.yml:/etc/traefik/traefik.yml:ro",
		"/var/lib/sitectl/traefik/acme.json:/acme.json",
	} {
		if !strings.Contains(vols, want) {
			t.Errorf("traefik volume %s is missing", want)
		}
	}

	if my.ContainerName != "mysql" || len(my.Ports) != 0 {
		t.Errorf("mysql must not publish ports: %+v", my)
	}
	if !strings.Contains(strings.Join(my.Command, " "), "--innodb-buffer-pool-size=256M") {
		t.Errorf("mysql command: %v", my.Command)
	}
	if my.Environment["MYSQL_ROOT_PASSWORD_FILE"] != "/run/secrets/root_password" {
		t.Errorf("the root password goes as a file, never as a value: %v", my.Environment)
	}
	if my.Healthcheck == nil || !strings.Contains(my.Healthcheck.Test[1], "$$(cat /run/secrets/root_password)") {
		t.Errorf("mysql health check: %+v", my.Healthcheck)
	}
}

func TestStackComposeCustomNames(t *testing.T) {
	cfg := registry.DefaultConfig()
	cfg.Traefik.HTTPPort, cfg.Traefik.HTTPSPort = 18080, 18443
	cfg.Stack = registry.Stack{Project: "t1", Traefik: "t1-traefik", MySQL: "t1-mysql", MySQLVolume: "t1-mysql-data"}

	out, err := StackCompose(cfg, registry.DefaultLayout())
	if err != nil {
		t.Fatal(err)
	}
	f := parse(t, out)
	if f.Name != "t1" || f.Services["traefik"].ContainerName != "t1-traefik" || f.Services["mysql"].ContainerName != "t1-mysql" {
		t.Errorf("names: %+v", f)
	}
	if strings.Join(f.Services["traefik"].Ports, ",") != "18080:80,18443:443" {
		t.Errorf("ports: %v", f.Services["traefik"].Ports)
	}
	if !strings.HasPrefix(f.Services["mysql"].Volumes[0], "t1-mysql-data:") {
		t.Errorf("volume: %v", f.Services["mysql"].Volumes)
	}
}
