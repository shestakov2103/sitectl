package registry

import "path/filepath"

// Layout says where sitectl keeps its files on the server. Tests point it to a temporary folder.
type Layout struct {
	SitesDir string // /srv/sites: one folder per site
	EtcDir   string // /etc/sitectl: config.yaml
	LibDir   string // /var/lib/sitectl: MySQL root password, certificates, Traefik dynamic files
	LogFile  string // /var/log/sitectl.log: journal of actions
	// SSHKeysDir holds the SSH keys of site users, one file per user (sshd AuthorizedKeysFile).
	SSHKeysDir string
}

// DefaultLayout is the layout of a real server.
func DefaultLayout() Layout {
	return Layout{
		SitesDir:   "/srv/sites",
		EtcDir:     "/etc/sitectl",
		LibDir:     "/var/lib/sitectl",
		LogFile:    "/var/log/sitectl.log",
		SSHKeysDir: "/etc/ssh/sitectl/authorized_keys",
	}
}

// LayoutAt is a layout with every folder under root, for tests and local experiments.
func LayoutAt(root string) Layout {
	return Layout{
		SitesDir:   filepath.Join(root, "srv/sites"),
		EtcDir:     filepath.Join(root, "etc/sitectl"),
		LibDir:     filepath.Join(root, "var/lib/sitectl"),
		LogFile:    filepath.Join(root, "var/log/sitectl.log"),
		SSHKeysDir: filepath.Join(root, "etc/ssh/sitectl/authorized_keys"),
	}
}

func (l Layout) ConfigFile() string { return filepath.Join(l.EtcDir, "config.yaml") }

func (l Layout) SiteDir(slug string) string     { return filepath.Join(l.SitesDir, slug) }
func (l Layout) SiteFile(slug string) string    { return filepath.Join(l.SiteDir(slug), "site.yaml") }
func (l Layout) SecretsFile(slug string) string { return filepath.Join(l.SiteDir(slug), "secrets.env") }
func (l Layout) ComposeFile(slug string) string {
	return filepath.Join(l.SiteDir(slug), "compose.yaml")
}
func (l Layout) MsmtpFile(slug string) string { return filepath.Join(l.SiteDir(slug), "msmtprc") }

// WWWDir holds the files of the site, mounted to /app in the container.
func (l Layout) WWWDir(slug string) string { return filepath.Join(l.SiteDir(slug), "www") }

// HomeDir is the home of the site user in the container (/home/site): composer, ssh, shell history.
func (l Layout) HomeDir(slug string) string { return filepath.Join(l.SiteDir(slug), "home") }

func (l Layout) MySQLRootPasswordFile() string {
	return filepath.Join(l.LibDir, "mysql", "root_password")
}
func (l Layout) SMTPPasswordFile() string  { return filepath.Join(l.LibDir, "smtp_password") }
func (l Layout) ACMEFile() string          { return filepath.Join(l.LibDir, "traefik", "acme.json") }
func (l Layout) TraefikDynamicDir() string { return filepath.Join(l.LibDir, "traefik", "dynamic") }

// StackComposeFile is compose.yaml of the shared containers of the server: Traefik and MySQL.
func (l Layout) StackComposeFile() string { return filepath.Join(l.LibDir, "compose.yaml") }

// TraefikConfigFile is the static configuration of Traefik.
func (l Layout) TraefikConfigFile() string { return filepath.Join(l.LibDir, "traefik", "traefik.yml") }

// KeysFile is the authorized_keys file of a site user.
func (l Layout) KeysFile(user string) string { return filepath.Join(l.SSHKeysDir, user) }

// DeployKeyFile is the private deploy key of a site, in its home (/home/site/.ssh/deploy_key in the container).
func (l Layout) DeployKeyFile(slug string) string {
	return filepath.Join(l.HomeDir(slug), ".ssh", "deploy_key")
}

// DeployLogFile is the journal of the deploys of a site: what changed and the output of .config/deploy.
func (l Layout) DeployLogFile(slug string) string {
	return filepath.Join(l.SiteDir(slug), "deploy.log")
}
