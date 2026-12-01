package registry

import "slices"

// Config is /etc/sitectl/config.yaml: settings of the whole server.
type Config struct {
	Version   int       `yaml:"version"`
	ACMEEmail string    `yaml:"acme_email"`
	Timezone  string    `yaml:"timezone"`
	PHP       PHPConfig `yaml:"php"`
	Images    Images    `yaml:"images"`
	MySQL     MySQL     `yaml:"mysql"`
	Traefik   Traefik   `yaml:"traefik"`
	Mail      *SMTP     `yaml:"mail,omitempty"`
	Stack     Stack     `yaml:"stack,omitempty"`
	Firewall  Firewall  `yaml:"firewall,omitempty"`
}

// Firewall: incoming TCP ports opened besides SSH, 80 and 443 (e.g. 10050 for the monitoring agent of the hosting).
type Firewall struct {
	Allow []int `yaml:"allow,omitempty"`
}

type PHPConfig struct {
	Versions []string `yaml:"versions"`
	Default  string   `yaml:"default"`
}

type Images struct {
	// Registry is where the sitectl-php and sitectl-static images are pulled from, e.g. ghcr.io/owner.
	Registry string `yaml:"registry"`
}

type MySQL struct {
	Image      string `yaml:"image"`
	BufferPool string `yaml:"buffer_pool"`
}

type Traefik struct {
	Image string `yaml:"image"`
	// HTTPPort and HTTPSPort are the ports of the server Traefik listens on.
	HTTPPort  int `yaml:"http_port,omitempty"`
	HTTPSPort int `yaml:"https_port,omitempty"`
	// ACMEServer is the Let's Encrypt directory; empty is the production one. Tests point it elsewhere.
	ACMEServer string `yaml:"acme_server,omitempty"`
}

// Stack names the shared containers of the server. The defaults are for a real server; tests run several stacks
// side by side under other names.
type Stack struct {
	Project     string `yaml:"project,omitempty"`      // compose project of Traefik and MySQL
	Traefik     string `yaml:"traefik,omitempty"`      // container of Traefik
	MySQL       string `yaml:"mysql,omitempty"`        // container of MySQL
	MySQLVolume string `yaml:"mysql_volume,omitempty"` // volume with the MySQL data
}

// DefaultConfig is the config of a fresh server; init fills the email and the buffer pool size.
func DefaultConfig() *Config {
	return &Config{
		Version:  FormatVersion,
		Timezone: "Europe/Moscow",
		PHP: PHPConfig{
			Versions: []string{"8.3", "8.4", "8.5"},
			Default:  "8.4",
		},
		Images:  Images{Registry: "ghcr.io/shestakov2103"},
		MySQL:   MySQL{Image: "mysql:9.7.4", BufferPool: "256M"},
		Traefik: Traefik{Image: "traefik:v3.8.0", HTTPPort: 80, HTTPSPort: 443},
		Stack:   Stack{Project: "sitectl", Traefik: "traefik", MySQL: "mysql", MySQLVolume: "sitectl-mysql"},
	}
}

// HasPHP reports whether a PHP version is available on the server.
func (c *Config) HasPHP(version string) bool {
	return slices.Contains(c.PHP.Versions, version)
}

// applyDefaults fills what config.yaml may leave out.
func (c *Config) applyDefaults() {
	def := DefaultConfig()
	if c.Stack == (Stack{}) {
		c.Stack = def.Stack
	}
	if c.Traefik.HTTPPort == 0 {
		c.Traefik.HTTPPort = def.Traefik.HTTPPort
	}
	if c.Traefik.HTTPSPort == 0 {
		c.Traefik.HTTPSPort = def.Traefik.HTTPSPort
	}
	if c.Mail != nil {
		if c.Mail.TLS == "" {
			c.Mail.TLS = "smtps"
		}
		if c.Mail.From == "" {
			c.Mail.From = c.Mail.User
		}
	}
}

// PHPImage is the image of PHP sites of a version.
func (c *Config) PHPImage(version string) string {
	return c.Images.Registry + "/sitectl-php:" + version
}

// StaticImage is the image of static sites.
func (c *Config) StaticImage() string {
	return c.Images.Registry + "/sitectl-static:latest"
}
