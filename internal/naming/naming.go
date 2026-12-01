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
	// MaxSlugLen keeps "<slug>__<db>" within MySQL limits and the Linux user name short.
	MaxSlugLen = 16
	// MaxDBSuffixLen is the longest database name after the "<slug>__" prefix.
	MaxDBSuffixLen = 16
	// DefaultDBSuffix is the name of the first database of a site: <slug>__main.
	DefaultDBSuffix = "main"

	networkPrefix = "sitectl-"
	// dbSeparator stands between the site and the database in a database name. A slug turns into a MySQL name with
	// single "_" (stim-tricotage → stim_tricotage), so "__" appears only here: the databases of "stim" (stim__*) and
	// of "stim-tricotage" (stim_tricotage__*) never match each other's pattern.
	dbSeparator = "__"
)

var (
	// letters and digits in words joined by single hyphens, a letter first
	slugRe     = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	dbSuffixRe = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
)

// reserved are names a slug can not take: system users, service containers and names that would confuse people.
var reserved = map[string]bool{
	"root": true, "admin": true, "sitectl": true, "mysql": true, "traefik": true, "docker": true,
	"www": true, "wwwdata": true, "www-data": true, "mail": true, "ftp": true, "git": true, "ssh": true, "sshd": true,
	"daemon": true, "bin": true, "sys": true, "sync": true, "games": true, "man": true, "lp": true,
	"news": true, "uucp": true, "proxy": true, "backup": true, "list": true, "irc": true, "nobody": true,
	"systemd": true, "messagebus": true, "postfix": true, "nginx": true, "apache": true, "caddy": true,
	"db": true, "localhost": true, "default": true, "test": true,
}

// ValidateSlug checks a site slug: latin lower case letters and digits, words joined by single hyphens, a letter
// first, 2-16 chars, not a reserved name.
func ValidateSlug(slug string) error {
	if len(slug) < 2 || len(slug) > MaxSlugLen || !slugRe.MatchString(slug) {
		return fmt.Errorf("имя сайта %q: латинские буквы в нижнем регистре, цифры и дефис, начинается с буквы, "+
			"дефис не в начале, не в конце и не два подряд, от 2 до %d символов", slug, MaxSlugLen)
	}
	if reserved[slug] {
		return fmt.Errorf("имя сайта %q зарезервировано, выберите другое", slug)
	}
	return nil
}

// SuggestSlug proposes a slug from a domain: the zone and a leading "www" are dropped, the words of the name are
// joined by hyphens, everything except letters, digits and single hyphens goes, the result is cut to MaxSlugLen.
// stim-tricotage.ru -> stim-tricotage, shop.example.com -> shop-example.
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
	for _, r := range strings.Join(labels, "-") {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '-' && b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteRune('-')
		}
	}

	slug := strings.Trim(b.String(), "-")
	if slug == "" || slug[0] < 'a' || slug[0] > 'z' {
		slug = "site-" + slug
		slug = strings.TrimSuffix(slug, "-")
	}
	if reserved[slug] {
		slug += "-site"
	}
	if len(slug) > MaxSlugLen {
		slug = strings.TrimRight(slug[:MaxSlugLen], "-")
	}
	if len(slug) < 2 {
		slug += "-site"
	}
	return slug
}

// MySQLName is the slug as a MySQL name: hyphens become "_" (a hyphen needs backquotes in MySQL, many sites do not
// quote). It is the MySQL user of the site and the prefix of its databases.
func MySQLName(slug string) string {
	return strings.ReplaceAll(slug, "-", "_")
}

// ValidateDBSuffix checks the part of a database name after "<slug>__".
func ValidateDBSuffix(suffix string) error {
	if !dbSuffixRe.MatchString(suffix) {
		return fmt.Errorf("имя базы %q: латинские буквы в нижнем регистре и цифры, до %d символов", suffix, MaxDBSuffixLen)
	}
	return nil
}

// Database is the full name of a site database: <slug as MySQL name>__<suffix>.
func Database(slug, suffix string) string {
	return MySQLName(slug) + dbSeparator + suffix
}

// DatabaseSuffix returns the part of a database name after the prefix of the site, or false when the name does not
// belong to the site.
func DatabaseSuffix(slug, database string) (string, bool) {
	suffix, ok := strings.CutPrefix(database, MySQLName(slug)+dbSeparator)
	return suffix, ok && suffix != ""
}

// GrantPattern is the database pattern for GRANT that matches exactly the databases of the site. In GRANT "_" is a
// wildcard, every "_" is escaped, so "stim\_\_%" matches stim__main and not stim_tricotage__main or stimx__main.
func GrantPattern(slug string) string {
	return strings.ReplaceAll(MySQLName(slug)+dbSeparator, "_", `\_`) + "%"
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
