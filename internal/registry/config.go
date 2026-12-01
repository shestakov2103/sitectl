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
		Traefik: Traefik{Image: "traefik:v3.8.0"},
	}
}

// HasPHP reports whether a PHP version is available on the server.
func (c *Config) HasPHP(version string) bool {
	return slices.Contains(c.PHP.Versions, version)
}

// applyDefaults fills what config.yaml may leave out.
func (c *Config) applyDefaults() {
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
