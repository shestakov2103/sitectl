package registry

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/shestakov2103/sitectl/internal/git"
	"github.com/shestakov2103/sitectl/internal/naming"
)

var (
	linuxUserRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	mysqlNameRe  = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	mysqlUserRe  = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
	dockerNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	envKeyRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	sshKeyRe     = regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/=]+( .*)?$`)
)

// reservedEnv are variables the container needs for itself; env of site.yaml can not set them.
var reservedEnv = map[string]bool{
	"HOME": true, "PATH": true, "USER": true, "PHP_INI_SCAN_DIR": true, "SERVER_NAME": true, "TZ": true,
}

// dbEnv are the variables passed to the container when database.env is on.
var dbEnv = []string{"DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"}

// Validate checks a site against the rules of docs/site-yaml.md and returns all problems at once.
// Checks that need other sites or the server (a domain taken by another site, memory of the server) are done by
// the caller.
func (s *Site) Validate(cfg *Config) error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if s.Version != FormatVersion {
		add("version: %d, эта версия sitectl понимает %d", s.Version, FormatVersion)
	}
	if err := naming.ValidateSlug(s.Slug); err != nil {
		errs = append(errs, err)
	}

	switch s.Type {
	case TypePHP:
		if !cfg.HasPHP(s.PHP.Version) {
			add("php.version: %q, доступны %s", s.PHP.Version, strings.Join(cfg.PHP.Versions, ", "))
		}
	case TypeStatic:
	case TypeApp:
		if s.App == nil {
			add("app: для type: app нужны image и port")
		} else {
			if strings.TrimSpace(s.App.Image) == "" {
				add("app.image не указан")
			}
			if s.App.Port < 1 || s.App.Port > 65535 {
				add("app.port: %d, нужен порт 1–65535", s.App.Port)
			}
		}
	default:
		add("type: %q, допустимо php, static, app", s.Type)
	}
	if s.Type != TypeApp && s.App != nil {
		add("app: только для type: app")
	}

	errs = append(errs, s.validateDomains()...)

	if s.Webroot != "" {
		if path.IsAbs(s.Webroot) || path.Clean(s.Webroot) != s.Webroot || s.Webroot == ".." || strings.HasPrefix(s.Webroot, "../") {
			add("webroot: %q, нужна подпапка внутри файлов сайта, например public", s.Webroot)
		}
	}
	if _, err := ParseMemory(s.Memory); err != nil {
		add("memory: %v", err)
	}
	if s.CPUs < 0 {
		add("cpus: %v, нужно 0 (без лимита) или больше", s.CPUs)
	}

	errs = append(errs, s.validateDatabase()...)
	errs = append(errs, s.validateAccess()...)

	if s.Git != nil {
		if _, err := git.CheckURL(s.Git.URL); err != nil {
			add("git.url: %v", err)
		}
		if err := git.CheckBranch(s.Git.Branch); err != nil {
			add("git.branch: %v", err)
		}
	}

	errs = append(errs, s.validateMail()...)

	for k := range s.Env {
		switch {
		case !envKeyRe.MatchString(k):
			add("env: имя переменной %q", k)
		case reservedEnv[k] || strings.HasPrefix(k, "SITECTL_"):
			add("env: %s задаёт sitectl, переопределить нельзя", k)
		case s.Database.Env && slices.Contains(dbEnv, k):
			add("env: %s передаётся из базы (database.env: true)", k)
		}
	}

	if s.Created != "" {
		if _, err := time.Parse(time.DateOnly, s.Created); err != nil {
			add("created: %q, нужна дата вида 2026-12-01", s.Created)
		}
	}

	return errors.Join(errs...)
}

func (s *Site) validateDomains() []error {
	var errs []error
	seen := map[string]bool{}

	check := func(field, host string) {
		norm, err := naming.NormalizeDomain(host)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", field, err))
		case norm != host:
			errs = append(errs, fmt.Errorf("%s: %q нужно записать как %q", field, host, norm))
		case seen[host]:
			errs = append(errs, fmt.Errorf("%s: %s указан дважды", field, host))
		}
		seen[host] = true
	}

	check("domains.primary", s.Domains.Primary)
	for i, a := range s.Domains.Aliases {
		field := fmt.Sprintf("domains.aliases[%d]", i)
		check(field, a.Host)
		if a.Mode != AliasServe && a.Mode != AliasRedirect {
			errs = append(errs, fmt.Errorf("%s.mode: %q, допустимо serve или redirect", field, a.Mode))
		}
	}
	return errs
}

func (s *Site) validateDatabase() []error {
	var errs []error
	if !mysqlUserRe.MatchString(s.DBUser()) {
		errs = append(errs, fmt.Errorf("database.user: %q", s.DBUser()))
	}
	for _, name := range s.Database.Names {
		if !mysqlNameRe.MatchString(name) {
			errs = append(errs, fmt.Errorf("database.names: %q", name))
			continue
		}
		// a site with the standard user owns only <slug>_* databases; a site moved from the old script keeps its
		// names, it has database.user set explicitly
		if s.Database.User == "" {
			if _, ok := naming.DatabaseSuffix(s.Slug, name); !ok {
				errs = append(errs, fmt.Errorf("database.names: %q, базы сайта называются %s", name, naming.Database(s.Slug, "<имя>")))
			}
		}
	}
	if s.Database.Env && len(s.Database.Names) == 0 {
		errs = append(errs, fmt.Errorf("database.env: у сайта нет баз"))
	}
	return errs
}

func (s *Site) validateAccess() []error {
	var errs []error
	if !linuxUserRe.MatchString(s.LinuxUser()) {
		errs = append(errs, fmt.Errorf("access.user: %q", s.LinuxUser()))
	}
	for i, key := range s.Access.Keys {
		if strings.ContainsAny(key, "\r\n") || !sshKeyRe.MatchString(key) {
			errs = append(errs, fmt.Errorf("access.keys[%d]: нужен публичный ключ одной строкой, например ssh-ed25519 AAAA... user@host", i))
		}
	}
	return errs
}

func (s *Site) validateMail() []error {
	switch s.Mail.Mode {
	case MailServer, MailOff:
		return nil
	case MailSite:
		return s.Mail.SMTP.validate("mail")
	default:
		return []error{fmt.Errorf("mail.mode: %q, допустимо server, site, off", s.Mail.Mode)}
	}
}

// Validate checks SMTP settings; field names the place in the file for the messages.
func (m SMTP) Validate(field string) []error { return m.validate(field) }

func (m SMTP) validate(field string) []error {
	var errs []error
	if _, err := naming.NormalizeDomain(m.Host); err != nil {
		errs = append(errs, fmt.Errorf("%s.host: %w", field, err))
	}
	if m.Port < 1 || m.Port > 65535 {
		errs = append(errs, fmt.Errorf("%s.port: %d", field, m.Port))
	}
	switch m.TLS {
	case "smtps", "starttls", "none":
	default:
		errs = append(errs, fmt.Errorf("%s.tls: %q, допустимо smtps, starttls, none", field, m.TLS))
	}
	if m.User == "" {
		errs = append(errs, fmt.Errorf("%s.user не указан", field))
	}
	if !strings.Contains(m.From, "@") {
		errs = append(errs, fmt.Errorf("%s.from: %q, нужен адрес почты", field, m.From))
	}
	return errs
}

// Validate checks the server config.
func (c *Config) Validate() error {
	var errs []error
	if c.Version != FormatVersion {
		errs = append(errs, fmt.Errorf("version: %d, эта версия sitectl понимает %d", c.Version, FormatVersion))
	}
	if len(c.PHP.Versions) == 0 {
		errs = append(errs, fmt.Errorf("php.versions пуст"))
	}
	if !c.HasPHP(c.PHP.Default) {
		errs = append(errs, fmt.Errorf("php.default: %q нет в php.versions", c.PHP.Default))
	}
	if c.Images.Registry == "" {
		errs = append(errs, fmt.Errorf("images.registry не указан"))
	}
	if c.ACMEEmail != "" && !strings.Contains(c.ACMEEmail, "@") {
		errs = append(errs, fmt.Errorf("acme_email: %q", c.ACMEEmail))
	}
	if c.Timezone != "" {
		if _, err := time.LoadLocation(c.Timezone); err != nil {
			errs = append(errs, fmt.Errorf("timezone: %q", c.Timezone))
		}
	}
	for _, p := range []struct {
		name string
		port int
	}{{"traefik.http_port", c.Traefik.HTTPPort}, {"traefik.https_port", c.Traefik.HTTPSPort}} {
		if p.port < 1 || p.port > 65535 {
			errs = append(errs, fmt.Errorf("%s: %d", p.name, p.port))
		}
	}
	for field, name := range map[string]string{
		"stack.project": c.Stack.Project, "stack.traefik": c.Stack.Traefik,
		"stack.mysql": c.Stack.MySQL, "stack.mysql_volume": c.Stack.MySQLVolume,
	} {
		if !dockerNameRe.MatchString(name) {
			errs = append(errs, fmt.Errorf("%s: %q", field, name))
		}
	}
	for _, port := range c.Firewall.Allow {
		if port < 1 || port > 65535 {
			errs = append(errs, fmt.Errorf("firewall.allow: порт %d", port))
		}
	}
	if c.Mail != nil {
		errs = append(errs, c.Mail.validate("mail")...)
	}
	return errors.Join(errs...)
}
