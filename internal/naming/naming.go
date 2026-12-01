// Package naming holds the rules for the names sitectl derives from a site slug: the Linux user, the container,
// the Docker network, the MySQL databases and user. Everything a site owns carries its slug as a prefix, so a site
// can be removed completely by that prefix.
package naming

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	// MaxSlugLen keeps "<slug>_<db>" within MySQL limits and the Linux user name short.
	MaxSlugLen = 16
	// MaxDBSuffixLen is the longest database name after the "<slug>_" prefix.
	MaxDBSuffixLen = 16
	// DefaultDBSuffix is the name of the first database of a site: <slug>_main.
	DefaultDBSuffix = "main"

	networkPrefix = "sitectl-"
)

var (
	slugRe     = regexp.MustCompile(`^[a-z][a-z0-9]{1,15}$`)
	dbSuffixRe = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
)

// reserved are names a slug can not take: system users, service containers and names that would confuse people.
var reserved = map[string]bool{
	"root": true, "admin": true, "sitectl": true, "mysql": true, "traefik": true, "docker": true,
	"www": true, "wwwdata": true, "mail": true, "ftp": true, "git": true, "ssh": true, "sshd": true,
	"daemon": true, "bin": true, "sys": true, "sync": true, "games": true, "man": true, "lp": true,
	"news": true, "uucp": true, "proxy": true, "backup": true, "list": true, "irc": true, "nobody": true,
	"systemd": true, "messagebus": true, "postfix": true, "nginx": true, "apache": true, "caddy": true,
	"db": true, "localhost": true, "default": true, "test": true,
}

// ValidateSlug checks a site slug: latin lower case letters and digits, starts with a letter, 2-16 chars,
// not a reserved name. There is no "-" or "_", so the "<slug>_" prefix of databases is unambiguous.
func ValidateSlug(slug string) error {
	if !slugRe.MatchString(slug) {
		return fmt.Errorf("имя сайта %q: латинские буквы в нижнем регистре и цифры, начинается с буквы, от 2 до %d символов",
			slug, MaxSlugLen)
	}
	if reserved[slug] {
		return fmt.Errorf("имя сайта %q зарезервировано, выберите другое", slug)
	}
	return nil
}

// SuggestSlug proposes a slug from a domain: the zone and a leading "www" are dropped, everything except letters
// and digits is removed, the result is cut to MaxSlugLen. stim-tricotage.ru -> stimtricotage.
// The result is valid unless it hits a reserved name or a site that already exists; the caller checks that.
func SuggestSlug(domain string) string {
	labels := strings.Split(strings.ToLower(strings.TrimSuffix(domain, ".")), ".")
	if len(labels) > 1 {
		labels = labels[:len(labels)-1]
	}
	if len(labels) > 1 && labels[0] == "www" {
		labels = labels[1:]
	}

	var b strings.Builder
	for _, label := range labels {
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			}
		}
	}

	slug := b.String()
	if slug == "" || slug[0] < 'a' || slug[0] > 'z' {
		slug = "site" + slug
	}
	if reserved[slug] {
		slug += "site"
	}
	if len(slug) > MaxSlugLen {
		slug = slug[:MaxSlugLen]
	}
	return slug
}

// ValidateDBSuffix checks the part of a database name after "<slug>_".
func ValidateDBSuffix(suffix string) error {
	if !dbSuffixRe.MatchString(suffix) {
		return fmt.Errorf("имя базы %q: латинские буквы в нижнем регистре и цифры, до %d символов", suffix, MaxDBSuffixLen)
	}
	return nil
}

// Database is the full name of a site database: <slug>_<suffix>.
func Database(slug, suffix string) string {
	return slug + "_" + suffix
}

// DatabaseSuffix returns the part of a database name after the "<slug>_" prefix, or false when the name does not
// belong to the site.
func DatabaseSuffix(slug, database string) (string, bool) {
	return strings.CutPrefix(database, slug+"_")
}

// GrantPattern is the database pattern for GRANT that matches exactly the databases of the site. In GRANT "_" is a
// wildcard, it is escaped so that "stim_%" does not also match "stimx...".
func GrantPattern(slug string) string {
	return slug + `\_%`
}

// Network is the Docker network of the site. Traefik and, when the site has a database, MySQL are attached to it;
// sites do not share networks and do not see each other.
func Network(slug string) string {
	return networkPrefix + slug
}

// ComposeProject is the docker compose project name of the site.
func ComposeProject(slug string) string {
	return networkPrefix + slug
}
