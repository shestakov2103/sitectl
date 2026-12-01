// Package render turns the settings of a site into the files the server runs: compose.yaml now, Traefik and
// msmtp files later. It only builds bytes; writing them and running docker is done by the caller.
package render

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/project"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// Paths in the container.
const (
	homeInContainer   = "/home/site"
	msmtpInContainer  = "/etc/msmtprc"
	mysqlHost         = "mysql"
	mysqlPort         = "3306"
	certResolver      = "le"
	httpsEntryPoint   = "websecure"
	containerPidLimit = 512
)

// SiteInput is everything needed to build compose.yaml of a site. Values that come from the server (the user ids,
// the detected web root, the database password) are resolved by the caller, so rendering has no side effects.
type SiteInput struct {
	Site   *registry.Site
	Config *registry.Config
	Layout registry.Layout

	UID, GID int
	// Webroot is the resolved web root relative to the site files, "" for the root (project.Webroot).
	Webroot string
	// DBPassword is passed to the container when database.env is on.
	DBPassword string
}

// Compose builds /srv/sites/<slug>/compose.yaml.
func Compose(in SiteInput) ([]byte, error) {
	s := in.Site
	if s.Database.Env && in.DBPassword == "" {
		return nil, fmt.Errorf("%s: database.env включён, но пароля базы нет в secrets.env", s.Slug)
	}

	svc := service{
		ContainerName: s.Slug,
		Restart:       "unless-stopped",
		User:          quoted(fmt.Sprintf("%d:%d", in.UID, in.GID)),
		WorkingDir:    project.MountPoint,
		MemLimit:      s.Memory,
		CPUs:          s.CPUs,
		PidsLimit:     containerPidLimit,
		CapDrop:       []string{"ALL"},
		SecurityOpt:   []string{"no-new-privileges:true"},
		Environment:   environment(in),
		Volumes: []string{
			in.Layout.WWWDir(s.Slug) + ":" + project.MountPoint,
			in.Layout.HomeDir(s.Slug) + ":" + homeInContainer,
		},
		Networks: []string{"site"},
		Labels:   labels(s),
	}

	switch s.Type {
	case registry.TypePHP:
		svc.Image = in.Config.PHPImage(s.PHP.Version)
		svc.Volumes = append(svc.Volumes, in.Layout.MsmtpFile(s.Slug)+":"+msmtpInContainer+":ro")
	case registry.TypeStatic:
		svc.Image = in.Config.StaticImage()
	case registry.TypeApp:
		svc.Image = s.App.Image
		svc.Command = escapeAll(s.App.Command)
	default:
		return nil, fmt.Errorf("%s: неизвестный тип %q", s.Slug, s.Type)
	}

	file := composeFile{
		Name:     naming.ComposeProject(s.Slug),
		Services: map[string]service{"site": svc},
		Networks: map[string]network{"site": {Name: s.Network(), External: true}},
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Сгенерировано sitectl из site.yaml, руками не править: sitectl site apply %s\n", s.Slug)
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

func environment(in SiteInput) map[string]string {
	s := in.Site
	env := map[string]string{
		"HOME":         homeInContainer,
		"TZ":           in.Config.Timezone,
		"SITECTL_SLUG": s.Slug,
	}

	if s.Type != registry.TypeApp {
		env["SITECTL_WEBROOT"] = project.ContainerWebroot(in.Webroot)
		env["SITECTL_CRON"] = boolEnv(s.Cron.Enabled)
		env["SITECTL_CRON_OVERLAPPING"] = boolEnv(s.Cron.Overlapping)
	}

	if s.Database.Env {
		env["DB_HOST"] = mysqlHost
		env["DB_PORT"] = mysqlPort
		env["DB_DATABASE"] = s.Database.Names[0]
		env["DB_USERNAME"] = s.DBUser()
		env["DB_PASSWORD"] = in.DBPassword
	}

	for k, v := range s.Env {
		env[k] = v
	}
	for k, v := range env {
		env[k] = escape(v)
	}
	return env
}

// labels configure Traefik: one router per domain, so every domain gets its own certificate and a domain that does
// not point to the server yet does not block the others. Redirect aliases share a middleware that sends a 301 to
// the primary domain with the path kept.
func labels(s *registry.Site) map[string]string {
	id := s.Slug
	l := map[string]string{
		"sitectl.site":           s.Slug,
		"traefik.enable":         "true",
		"traefik.docker.network": s.Network(),
		"traefik.http.services." + id + ".loadbalancer.server.port": strconv.Itoa(s.Port()),
	}

	router := func(name, host string) string {
		prefix := "traefik.http.routers." + name + "."
		l[prefix+"rule"] = "Host(`" + host + "`)"
		l[prefix+"entrypoints"] = httpsEntryPoint
		l[prefix+"tls.certresolver"] = certResolver
		l[prefix+"service"] = id
		return prefix
	}

	for i, host := range s.ServeHosts() {
		router(fmt.Sprintf("%s-%d", id, i), host)
	}

	redirects := s.RedirectHosts()
	if len(redirects) > 0 {
		mw := id + "-to-primary"
		prefix := "traefik.http.middlewares." + mw + ".redirectregex."
		l[prefix+"regex"] = `^https?://[^/]+(.*)$`
		l[prefix+"replacement"] = "https://" + s.Domains.Primary + "${1}"
		l[prefix+"permanent"] = "true"

		for i, host := range redirects {
			p := router(fmt.Sprintf("%s-r%d", id, i), host)
			l[p+"middlewares"] = mw
		}
	}

	for k, v := range l {
		l[k] = escape(v)
	}
	return l
}

// escape protects "$" from the variable substitution of docker compose.
func escape(s string) string {
	return strings.ReplaceAll(s, "$", "$$")
}

func escapeAll(list []string) []string {
	if list == nil {
		return nil
	}
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = escape(s)
	}
	return out
}

func boolEnv(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

type composeFile struct {
	Name     string             `yaml:"name"`
	Services map[string]service `yaml:"services"`
	Networks map[string]network `yaml:"networks"`
	Volumes  map[string]volume  `yaml:"volumes,omitempty"`
}

type service struct {
	Image         string            `yaml:"image"`
	ContainerName string            `yaml:"container_name"`
	Restart       string            `yaml:"restart"`
	User          quoted            `yaml:"user,omitempty"`
	Command       []string          `yaml:"command,omitempty"`
	WorkingDir    string            `yaml:"working_dir,omitempty"`
	MemLimit      string            `yaml:"mem_limit,omitempty"`
	CPUs          float64           `yaml:"cpus,omitempty"`
	PidsLimit     int               `yaml:"pids_limit,omitempty"`
	CapDrop       []string          `yaml:"cap_drop,omitempty"`
	SecurityOpt   []string          `yaml:"security_opt,omitempty"`
	Ports         []string          `yaml:"ports,omitempty"`
	Environment   map[string]string `yaml:"environment,omitempty"`
	Volumes       []string          `yaml:"volumes,omitempty"`
	Networks      []string          `yaml:"networks,omitempty"`
	Labels        map[string]string `yaml:"labels,omitempty"`
	Healthcheck   *healthcheck      `yaml:"healthcheck,omitempty"`
}

type healthcheck struct {
	Test          []string `yaml:"test"`
	Interval      string   `yaml:"interval"`
	Timeout       string   `yaml:"timeout"`
	Retries       int      `yaml:"retries"`
	StartPeriod   string   `yaml:"start_period"`
	StartInterval string   `yaml:"start_interval"`
}

type volume struct {
	Name string `yaml:"name"`
}

// quoted is written in double quotes: "1001:1001" unquoted is a base-60 number for YAML 1.1 parsers.
type quoted string

func (q quoted) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Style: yaml.DoubleQuotedStyle, Value: string(q)}, nil
}

type network struct {
	Name     string `yaml:"name"`
	External bool   `yaml:"external,omitempty"`
}
