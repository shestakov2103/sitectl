// Package registry reads, checks and writes the files that describe the server and its sites:
// /etc/sitectl/config.yaml, /srv/sites/<slug>/site.yaml and secrets.env (docs/site-yaml.md).
package registry

import "github.com/shestakov2103/sitectl/internal/naming"

// FormatVersion is the version of the site.yaml and config.yaml formats this build writes and reads.
const FormatVersion = 1

// SiteType says what runs in the container of a site.
type SiteType string

const (
	TypePHP    SiteType = "php"    // FrankenPHP: Caddy + PHP
	TypeStatic SiteType = "static" // Caddy without PHP
	TypeApp    SiteType = "app"    // any image that serves HTTP on a port (Node, Python, ...)
)

// AliasMode says what an extra domain does.
type AliasMode string

const (
	AliasServe    AliasMode = "serve"    // opens the same site
	AliasRedirect AliasMode = "redirect" // 301 to the primary domain, the path is kept
)

// MailMode says which SMTP server PHP mail() of the site uses.
type MailMode string

const (
	MailServer MailMode = "server" // the SMTP of the server (config.yaml)
	MailSite   MailMode = "site"   // the SMTP of the site (site.yaml)
	MailOff    MailMode = "off"    // mail() sends nothing
)

// Site is site.yaml: how the site is run. Passwords are not here, they are in secrets.env.
type Site struct {
	Version  int               `yaml:"version"`
	Slug     string            `yaml:"slug"`
	Type     SiteType          `yaml:"type"`
	Enabled  bool              `yaml:"enabled"`
	Domains  Domains           `yaml:"domains"`
	PHP      PHP               `yaml:"php,omitempty"`
	Webroot  string            `yaml:"webroot,omitempty"`
	Memory   string            `yaml:"memory,omitempty"`
	CPUs     float64           `yaml:"cpus,omitempty"`
	Cron     Cron              `yaml:"cron"`
	Database Database          `yaml:"database,omitempty"`
	Access   Access            `yaml:"access"`
	Git      *Git              `yaml:"git,omitempty"`
	Mail     Mail              `yaml:"mail,omitempty"`
	App      *App              `yaml:"app,omitempty"`
	Env      map[string]string `yaml:"env,omitempty"`
	Created  string            `yaml:"created,omitempty"`
}

type Domains struct {
	Primary string  `yaml:"primary"`
	Aliases []Alias `yaml:"aliases,omitempty"`
}

type Alias struct {
	Host string    `yaml:"host"`
	Mode AliasMode `yaml:"mode"`
}

type PHP struct {
	Version string `yaml:"version,omitempty"`
}

type Cron struct {
	Enabled     bool `yaml:"enabled"`
	Overlapping bool `yaml:"overlapping"`
}

type Database struct {
	User  string   `yaml:"user,omitempty"`
	Names []string `yaml:"names,omitempty"`
	Env   bool     `yaml:"env,omitempty"`
}

type Access struct {
	User  string   `yaml:"user,omitempty"`
	SFTP  bool     `yaml:"sftp"`
	Shell bool     `yaml:"shell"`
	Keys  []string `yaml:"keys,omitempty"`
}

type Git struct {
	URL    string `yaml:"url"`
	Branch string `yaml:"branch"`
}

type Mail struct {
	Mode MailMode `yaml:"mode,omitempty"`
	SMTP `yaml:",inline"`
}

// SMTP is an outgoing mail server, of a site or of the whole server. The password is kept apart.
type SMTP struct {
	Host string `yaml:"host,omitempty"`
	Port int    `yaml:"port,omitempty"`
	TLS  string `yaml:"tls,omitempty"` // smtps | starttls | none
	User string `yaml:"user,omitempty"`
	From string `yaml:"from,omitempty"`
}

type App struct {
	Image   string   `yaml:"image"`
	Command []string `yaml:"command,omitempty"`
	Port    int      `yaml:"port"`
}

// Default memory limits of the container by site type.
var defaultMemory = map[SiteType]string{
	TypePHP:    "1g",
	TypeStatic: "128m",
	TypeApp:    "512m",
}

// NewSite returns a site with the defaults for fields site.yaml may leave out. Loading decodes on top of it.
func NewSite() *Site {
	return &Site{
		Version: FormatVersion,
		Type:    TypePHP,
		Enabled: true,
		Cron:    Cron{Enabled: true},
	}
}

// applyDefaults fills what depends on other fields or on the server config.
func (s *Site) applyDefaults(cfg *Config) {
	if s.Memory == "" {
		s.Memory = defaultMemory[s.Type]
	}
	if s.Type == TypePHP && s.PHP.Version == "" {
		s.PHP.Version = cfg.PHP.Default
	}
	if s.Mail.Mode == "" {
		s.Mail.Mode = MailServer
	}
	if s.Mail.Mode == MailSite {
		if s.Mail.TLS == "" {
			s.Mail.TLS = "smtps"
		}
		if s.Mail.From == "" {
			s.Mail.From = s.Mail.User
		}
	}
	if s.Git != nil && s.Git.Branch == "" {
		s.Git.Branch = "main"
	}
	for i := range s.Domains.Aliases {
		if s.Domains.Aliases[i].Mode == "" {
			s.Domains.Aliases[i].Mode = AliasRedirect
		}
	}
}

// LinuxUser is the owner of the site files: the container, SFTP and shell run as this user.
func (s *Site) LinuxUser() string {
	if s.Access.User != "" {
		return s.Access.User
	}
	return s.Slug
}

// DBUser is the MySQL user of the site, it has access to all <slug>_* databases.
func (s *Site) DBUser() string {
	if s.Database.User != "" {
		return s.Database.User
	}
	return naming.MySQLName(s.Slug)
}

// Network is the Docker network of the site.
func (s *Site) Network() string {
	return naming.Network(s.Slug)
}

// ServeHosts are the domains that open the site: the primary one first, then the "serve" aliases.
func (s *Site) ServeHosts() []string {
	hosts := []string{s.Domains.Primary}
	for _, a := range s.Domains.Aliases {
		if a.Mode == AliasServe {
			hosts = append(hosts, a.Host)
		}
	}
	return hosts
}

// RedirectHosts are the domains that redirect to the primary one.
func (s *Site) RedirectHosts() []string {
	var hosts []string
	for _, a := range s.Domains.Aliases {
		if a.Mode == AliasRedirect {
			hosts = append(hosts, a.Host)
		}
	}
	return hosts
}

// Hosts are all domains of the site.
func (s *Site) Hosts() []string {
	return append(s.ServeHosts(), s.RedirectHosts()...)
}

// Port is the HTTP port of the container that Traefik sends requests to.
func (s *Site) Port() int {
	if s.Type == TypeApp && s.App != nil {
		return s.App.Port
	}
	return 8080
}
