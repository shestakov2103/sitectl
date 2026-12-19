package render

import (
	"bytes"
	"fmt"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/shestakov2103/sitectl/internal/registry"
)

// Labels sitectl puts on the containers it owns, so it never takes over containers made by hand.
const (
	RoleLabel   = "sitectl.role"
	RoleTraefik = "traefik"
	RoleMySQL   = "mysql"
)

// Paths in the containers of the stack.
const (
	traefikConfigInContainer  = "/etc/traefik/traefik.yml"
	traefikDynamicInContainer = "/etc/traefik/dynamic"
	acmeInContainer           = "/acme.json"
	mysqlPasswordInContainer  = MySQLPasswordInContainer
	dockerSocket              = "/var/run/docker.sock"
)

// MySQLPasswordInContainer is where the root password of MySQL is in its container.
const MySQLPasswordInContainer = "/run/secrets/root_password"

// TraefikConfig builds the static configuration of Traefik: HTTP goes to HTTPS, certificates from Let's Encrypt
// (TLS challenge), routes from the labels of site containers and from the dynamic folder.
func TraefikConfig(cfg *registry.Config) ([]byte, error) {
	acme := map[string]any{
		"storage":      acmeInContainer,
		"tlsChallenge": map[string]any{},
	}
	if cfg.ACMEEmail != "" {
		acme["email"] = cfg.ACMEEmail
	}
	if cfg.Traefik.ACMEServer != "" {
		acme["caServer"] = cfg.Traefik.ACMEServer
	}

	conf := map[string]any{
		"global": map[string]any{"checkNewVersion": false, "sendAnonymousUsage": false},
		"log":    map[string]any{"level": "WARN", "format": "json"}, // sitectl reads the ACME errors (status)
		"entryPoints": map[string]any{
			"web": map[string]any{
				"address": ":80",
				"http": map[string]any{
					"redirections": map[string]any{
						"entryPoint": map[string]any{"to": "websecure", "scheme": "https", "permanent": true},
					},
				},
			},
			"websecure": map[string]any{"address": ":443"},
		},
		"certificatesResolvers": map[string]any{
			certResolver: map[string]any{"acme": acme},
		},
		"providers": map[string]any{
			"docker": map[string]any{
				"exposedByDefault": false,
				"watch":            true,
			},
			"file": map[string]any{
				"directory": traefikDynamicInContainer,
				"watch":     true,
			},
		},
	}

	var buf bytes.Buffer
	buf.WriteString("# Сгенерировано sitectl из /etc/sitectl/config.yaml, руками не править\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(conf); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// StackCompose builds compose.yaml of the shared containers: Traefik (ports 80 and 443) and MySQL (no port
// outside; it is attached to the network of each site with a database).
func StackCompose(cfg *registry.Config, l registry.Layout) ([]byte, error) {
	st := cfg.Stack

	traefik := service{
		Image:         cfg.Traefik.Image,
		ContainerName: st.Traefik,
		Restart:       "unless-stopped",
		Ports: []string{
			strconv.Itoa(cfg.Traefik.HTTPPort) + ":80",
			strconv.Itoa(cfg.Traefik.HTTPSPort) + ":443",
		},
		SecurityOpt: []string{"no-new-privileges:true"},
		Volumes: []string{
			dockerSocket + ":" + dockerSocket + ":ro",
			l.TraefikConfigFile() + ":" + traefikConfigInContainer + ":ro",
			l.TraefikDynamicDir() + ":" + traefikDynamicInContainer + ":ro",
			l.ACMEFile() + ":" + acmeInContainer,
		},
		Labels: map[string]string{RoleLabel: RoleTraefik},
	}

	mysql := service{
		Image:         cfg.MySQL.Image,
		ContainerName: st.MySQL,
		Restart:       "unless-stopped",
		Command: []string{
			"--innodb-buffer-pool-size=" + cfg.MySQL.BufferPool,
			"--performance-schema=OFF",
			"--sql-mode=NO_ENGINE_SUBSTITUTION",
			"--max-allowed-packet=64M",
			"--character-set-server=utf8mb4",
			"--collation-server=utf8mb4_unicode_ci",
			// one server without replicas: binary logs are not needed, and a site that rewrites its tables often
			// (a catalog import) fills the disk with them in days
			"--disable-log-bin",
		},
		SecurityOpt: []string{"no-new-privileges:true"},
		Environment: map[string]string{"MYSQL_ROOT_PASSWORD_FILE": mysqlPasswordInContainer},
		Volumes: []string{
			st.MySQLVolume + ":/var/lib/mysql",
			l.MySQLRootPasswordFile() + ":" + mysqlPasswordInContainer + ":ro",
		},
		Labels: map[string]string{RoleLabel: RoleMySQL},
		Healthcheck: &healthcheck{
			Test: []string{"CMD-SHELL",
				`MYSQL_PWD="$$(cat ` + mysqlPasswordInContainer + `)" mysqladmin -uroot -h127.0.0.1 ping --silent`},
			Interval:      "30s",
			Timeout:       "5s",
			Retries:       3,
			StartPeriod:   "120s",
			StartInterval: "2s",
		},
	}

	file := composeFile{
		Name: st.Project,
		Services: map[string]service{
			"traefik": traefik,
			"mysql":   mysql,
		},
		Networks: map[string]network{"default": {Name: st.Project}},
		Volumes:  map[string]volume{st.MySQLVolume: {Name: st.MySQLVolume}},
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Сгенерировано sitectl: общие контейнеры сервера, руками не править (sitectl init)\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(file); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
