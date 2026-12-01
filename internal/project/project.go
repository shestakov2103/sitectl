// Package project knows the layout of the files of a site: where its web root is and what is in its .config/
// folder (docs/config-dir.md). It only reads the folder, it never changes it.
package project

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// ConfigDir is the folder of project settings in the root of the site files.
const ConfigDir = ".config"

// Files of .config/.
const (
	RulesFile   = "rules.caddy" // Caddy rules instead of .htaccess
	PHPIniFile  = "php.ini"     // PHP settings on top of the defaults
	CrontabFile = "crontab"     // cron tasks, run by supercronic
	DeployFile  = "deploy"      // script run after an update from git
)

// MountPoint is where the site files are mounted in the container.
const MountPoint = "/app"

// Webroot returns the folder served to the browser, relative to the site files:
//
//  1. override (webroot of site.yaml), when it is set;
//  2. "public", when there is public/index.php or public/index.html (Laravel, Symfony, built front-ends);
//  3. "" — the root of the files (JSmart, plain scripts).
func Webroot(wwwDir, override string) string {
	if override != "" {
		return override
	}
	for _, index := range []string{"index.php", "index.html"} {
		if isFile(filepath.Join(wwwDir, "public", index)) {
			return "public"
		}
	}
	return ""
}

// ContainerWebroot is the web root as a path in the container.
func ContainerWebroot(webroot string) string {
	return path.Join(MountPoint, webroot)
}

// Config tells which files of .config/ a site has.
type Config struct {
	Rules   bool
	PHPIni  bool
	Crontab bool
	Deploy  bool
	// Foreign are entries of .config/ sitectl does not know, e.g. left by a program that used /app as its home.
	Foreign []string
}

// ReadConfig looks into <www>/.config/. A site without the folder has an empty Config.
func ReadConfig(wwwDir string) (Config, error) {
	var c Config

	entries, err := os.ReadDir(filepath.Join(wwwDir, ConfigDir))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}

	for _, e := range entries {
		regular := e.Type().IsRegular()
		switch {
		case e.Name() == RulesFile && regular:
			c.Rules = true
		case e.Name() == PHPIniFile && regular:
			c.PHPIni = true
		case e.Name() == CrontabFile && regular:
			c.Crontab = true
		case e.Name() == DeployFile && regular:
			c.Deploy = true
		default:
			c.Foreign = append(c.Foreign, e.Name())
		}
	}
	return c, nil
}

func isFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}
