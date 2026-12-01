package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/render"
)

// The old "site" script (jsmart-docker): /srv/sites/<domain>/site.env and www/, containers named after the domain,
// Traefik "traefik" and MySQL "mysql" made with docker run, the data in the volume "mysql-data", the root password
// in /srv/mysql/root_password, certificates in /srv/traefik/acme.json.
const (
	oldEnvFile     = "site.env"
	oldMySQLVolume = "mysql-data"
	oldPHP         = "8.3"
	crunzCrontab   = "* * * * * php system/vendor/bin/crunz schedule:run\n"
	jsmartRules    = "import /app/system/caddy/jsmart.caddy\n"
)

// OldSite is site.env of the old script.
type OldSite struct {
	Dir         string // /srv/sites/<domain>
	Domain      string
	Hosts       []string
	User        string
	UserCreated bool
	DBName      string
	DBUser      string
	DBPassword  string
	Memory      string
	Cron        bool
	Created     string
}

var oldKeyRe = regexp.MustCompile(`^([A-Z_]+)=(.*)$`)

// ParseOldSite reads site.env of the old script: KEY=VALUE lines, as the script itself wrote them.
func ParseOldSite(file string) (OldSite, error) {
	f, err := os.Open(file)
	if err != nil {
		return OldSite{}, err
	}
	defer f.Close()
	v := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m := oldKeyRe.FindStringSubmatch(strings.TrimSpace(sc.Text())); m != nil {
			v[m[1]] = strings.Trim(m[2], `"'`)
		}
	}
	if err := sc.Err(); err != nil {
		return OldSite{}, err
	}
	o := OldSite{
		Dir: filepath.Dir(file), Domain: v["DOMAIN"], User: v["SITE_USER"], UserCreated: v["SITE_USER_CREATED"] == "1",
		DBName: v["DB_NAME"], DBUser: v["DB_USER"], DBPassword: v["DB_PASSWORD"], Memory: v["MEMORY"],
		Cron: v["CRON"] != "0", Created: v["CREATED"],
	}
	for _, h := range strings.Split(v["HOSTS"], ",") {
		if h = strings.TrimSpace(h); h != "" {
			o.Hosts = append(o.Hosts, h)
		}
	}
	switch {
	case o.Domain == "" || filepath.Base(o.Dir) != o.Domain:
		return o, fmt.Errorf("%s: DOMAIN %q не совпадает с папкой", file, o.Domain)
	case len(o.Hosts) == 0:
		return o, fmt.Errorf("%s: HOSTS пуст", file)
	case o.User == "":
		return o, fmt.Errorf("%s: нет SITE_USER", file)
	}
	if o.Memory == "" {
		o.Memory = "1g"
	}
	return o, nil
}

// MigrateSite is the plan for one old site.
type MigrateSite struct {
	Old      OldSite
	Slug     string
	Site     *registry.Site // the new site.yaml
	Rules    bool           // .config/rules.caddy with jsmart.caddy is added
	Crontab  bool           // .config/crontab with crunz is added
	Warnings []string
	Err      error // the site can not be moved: why
}

// MigratePlan is what sitectl migrate does.
type MigratePlan struct {
	Stack     bool   // the old Traefik and MySQL are replaced by the ones of sitectl, with the same data
	OldVolume string // the volume with the MySQL data of the old script
	Sites     []MigrateSite
	Warnings  []string
}

// MigrateOptions: slugs chosen by hand for some domains.
type MigrateOptions struct {
	Slugs     map[string]string // domain → slug
	OldVolume string            // default mysql-data
}

// oldSrv is /srv of the old script: the parent of the folder of sites.
func (a *App) oldSrv() string { return filepath.Dir(a.Layout.SitesDir) }

// PlanMigrate looks for sites of the old script and says what migrate would do, changing nothing.
func (a *App) PlanMigrate(ctx context.Context, opt MigrateOptions) (MigratePlan, error) {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return MigratePlan{}, err
	}
	files, _ := filepath.Glob(filepath.Join(a.Layout.SitesDir, "*", oldEnvFile))
	plan := MigratePlan{OldVolume: opt.OldVolume}
	if plan.OldVolume == "" {
		plan.OldVolume = oldMySQLVolume
	}

	// the same test as init: a container with the name but without the role label of sitectl is the old one
	for name, role := range map[string]string{cfg.Stack.Traefik: render.RoleTraefik, cfg.Stack.MySQL: render.RoleMySQL} {
		st, err := a.Docker.Inspect(ctx, name)
		if err != nil {
			return plan, err
		}
		if st.Exists && st.Labels[render.RoleLabel] != role {
			plan.Stack = true
		}
	}
	if plan.Stack {
		if !fileExists(filepath.Join(a.oldSrv(), "mysql", "root_password")) && !fileExists(a.Layout.MySQLRootPasswordFile()) {
			plan.Warnings = append(plan.Warnings, "нет пароля root MySQL старого скрипта ("+
				filepath.Join(a.oldSrv(), "mysql", "root_password")+"): MySQL не перенести")
		}
	}
	if len(files) == 0 && !plan.Stack {
		return plan, errors.New("сайтов старого скрипта нет (/srv/sites/*/site.env)")
	}

	taken := map[string]bool{}
	for _, file := range files {
		ms := MigrateSite{}
		ms.Old, ms.Err = ParseOldSite(file)
		if ms.Err == nil {
			a.planSite(cfg, &ms, opt, taken)
		}
		plan.Sites = append(plan.Sites, ms)
	}
	if _, err := os.Lstat("/usr/local/bin/site"); err == nil {
		plan.Warnings = append(plan.Warnings, "старый скрипт /usr/local/bin/site ещё на месте: после переезда его можно удалить")
	}
	return plan, nil
}

func (a *App) planSite(cfg *registry.Config, ms *MigrateSite, opt MigrateOptions, taken map[string]bool) {
	o := ms.Old
	slug := opt.Slugs[o.Domain]
	if slug == "" {
		slug = naming.SuggestSlug(o.Domain)
	}
	if err := naming.ValidateSlug(slug); err != nil {
		ms.Err = fmt.Errorf("имя %q: %w (задайте --slug %s=имя)", slug, err, o.Domain)
		return
	}
	if taken[slug] || fileExists(a.Layout.SiteDir(slug)) {
		ms.Err = fmt.Errorf("имя %s уже занято (задайте --slug %s=имя)", slug, o.Domain)
		return
	}
	taken[slug] = true
	ms.Slug = slug
	if _, err := a.Users.Lookup(o.User); err != nil {
		ms.Err = fmt.Errorf("пользователь %s: %w", o.User, err)
		return
	}

	s := registry.NewSite()
	s.Slug = slug
	s.Memory = o.Memory
	s.Created = o.Created
	s.Cron = registry.Cron{Enabled: o.Cron, Overlapping: true}
	s.Access.User = o.User
	if o.DBName != "" {
		s.Database = registry.Database{User: o.DBUser, Names: []string{o.DBName}}
	}
	s.PHP.Version = cfg.PHP.Default
	if cfg.HasPHP(oldPHP) {
		s.PHP.Version = oldPHP // the old image was PHP 8.3: the same version first, change it later on purpose
	}
	// the old script opened every host the same way: the primary is the folder domain, the rest open the site too
	primary := o.Domain
	if !slices.Contains(o.Hosts, primary) {
		primary = o.Hosts[0]
	}
	s.Domains.Primary = primary
	for _, h := range o.Hosts {
		if h != primary {
			s.Domains.Aliases = append(s.Domains.Aliases, registry.Alias{Host: h, Mode: registry.AliasServe})
		}
	}
	data, err := marshalSite(s)
	if err == nil {
		s, err = registry.ParseSite(data, cfg)
	}
	if err != nil {
		ms.Err = err
		return
	}
	if err := a.checkDomains(cfg, s); err != nil {
		ms.Err = err
		return
	}
	ms.Site = s

	www := filepath.Join(o.Dir, "www")
	config := filepath.Join(www, ".config")
	ms.Rules = fileExists(filepath.Join(www, "system", "caddy", "jsmart.caddy")) && !fileExists(filepath.Join(config, "rules.caddy"))
	if !ms.Rules && !fileExists(filepath.Join(config, "rules.caddy")) {
		ms.Warnings = append(ms.Warnings, "нет system/caddy/jsmart.caddy: правила .htaccess JSmart не подключены, "+
			"закрытые папки сайта будут открыты — добавьте .config/rules.caddy")
	}
	crunz := fileExists(filepath.Join(www, "system", "vendor", "bin", "crunz"))
	ms.Crontab = crunz && !fileExists(filepath.Join(config, "crontab"))
	if !crunz && fileExists(filepath.Join(www, "vendor", "bin", "crunz")) && !fileExists(filepath.Join(config, "crontab")) {
		ms.Warnings = append(ms.Warnings, "crunz в vendor/bin (старый JSmart): добавьте .config/crontab вручную")
	}
	if !o.UserCreated {
		ms.Warnings = append(ms.Warnings, "пользователь "+o.User+" создан не скриптом site: он остаётся как есть, "+
			"SFTP и shell для сайта не включатся")
	}
	if !jsmartSendsSMTP(www) {
		ms.Warnings = append(ms.Warnings, "JSmart отправляет почту через mail(): задайте SMTP (sitectl mail server или mail set "+slug+")")
	}
}

var smtpProtocolRe = regexp.MustCompile(`['"]protocol['"]\s*(=>|\]\s*=)\s*['"]smtp['"]`)

// jsmartSendsSMTP reports whether the email settings of a JSmart site use SMTP (not PHP mail()).
func jsmartSendsSMTP(www string) bool {
	data, err := os.ReadFile(filepath.Join(www, "application", "config", "email.php"))
	return err == nil && smtpProtocolRe.Match(data)
}

// Migrate carries out a plan: the shared Traefik and MySQL first (same data volume, password, certificates), then
// every site that can be moved: old container stopped, folder renamed to the slug, site.yaml and secrets.env written,
// container of sitectl started. Sites with errors in the plan are left as they are.
func (a *App) Migrate(ctx context.Context, plan MigratePlan) error {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return err
	}
	if plan.Stack {
		if err := a.migrateStack(ctx, cfg, plan.OldVolume); err != nil {
			return fmt.Errorf("Traefik и MySQL: %w", err)
		}
	} else if err := a.stackReady(ctx, cfg); err != nil {
		return err
	}

	var errs []error
	for _, ms := range plan.Sites {
		if ms.Err != nil || ms.Site == nil {
			continue
		}
		if err := a.migrateSite(ctx, cfg, ms); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ms.Old.Domain, err))
			continue
		}
		for _, w := range ms.Warnings {
			a.say("  ! %s", w)
		}
	}
	return errors.Join(errs...)
}

func (a *App) migrateStack(ctx context.Context, cfg *registry.Config, volume string) error {
	old := a.oldSrv()
	// the same MySQL data and root password, the same certificates
	if !fileExists(a.Layout.MySQLRootPasswordFile()) {
		data, err := os.ReadFile(filepath.Join(old, "mysql", "root_password"))
		if err != nil {
			return fmt.Errorf("пароль root MySQL старого скрипта: %w", err)
		}
		if err := mkdir(filepath.Dir(a.Layout.MySQLRootPasswordFile()), 0o700, 0, 0); err != nil {
			return err
		}
		if err := writeFile(a.Layout.MySQLRootPasswordFile(), []byte(strings.TrimSpace(string(data))), 0o600, 0, 0); err != nil {
			return err
		}
	}
	if st, err := os.Stat(a.Layout.ACMEFile()); err != nil || st.Size() == 0 {
		if data, err := os.ReadFile(filepath.Join(old, "traefik", "acme.json")); err == nil && len(data) > 0 {
			if err := mkdir(filepath.Dir(a.Layout.ACMEFile()), 0o700, 0, 0); err != nil {
				return err
			}
			if err := writeFile(a.Layout.ACMEFile(), data, 0o600, 0, 0); err != nil {
				return err
			}
		}
	}
	cfg.Stack.MySQLVolume = volume
	if err := registry.SaveConfig(a.Layout, cfg); err != nil {
		return err
	}

	a.say("Останавливаю старые Traefik и MySQL (сайты недоступны до конца переезда)…")
	for _, name := range []string{cfg.Stack.Traefik, cfg.Stack.MySQL} {
		if _, err := a.Docker.Run(ctx, "rm", "--force", name); err != nil {
			return err
		}
	}
	a.journal("migrate stack", "volume %s", volume)
	return a.InitStack(ctx, StackOptions{})
}

func (a *App) migrateSite(ctx context.Context, cfg *registry.Config, ms MigrateSite) error {
	o, s := ms.Old, ms.Site
	a.say("Сайт %s → %s", o.Domain, s.Slug)

	// the old container: its name is the domain, it is replaced by the one of sitectl
	if _, err := a.Docker.Run(ctx, "rm", "--force", o.Domain); err != nil {
		return err
	}
	if o.UserCreated {
		if err := a.Users.Adopt(ctx, o.User); err != nil {
			return err
		}
	}
	if err := os.Rename(o.Dir, a.Layout.SiteDir(s.Slug)); err != nil {
		return err
	}
	// the settings of the old script stay for reference, root only
	if err := os.Rename(filepath.Join(a.Layout.SiteDir(s.Slug), oldEnvFile),
		filepath.Join(a.Layout.SiteDir(s.Slug), oldEnvFile+".migrated")); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Join(a.Layout.SiteDir(s.Slug), oldEnvFile+".migrated"), 0o600)

	acc, err := a.Users.Lookup(o.User)
	if err != nil {
		return err
	}
	www := a.Layout.WWWDir(s.Slug)
	if ms.Rules || ms.Crontab {
		if err := mkdir(filepath.Join(www, ".config"), 0o755, acc.UID, acc.GID); err != nil {
			return err
		}
	}
	if ms.Rules {
		if err := writeFile(filepath.Join(www, ".config", "rules.caddy"), []byte(jsmartRules), 0o644, acc.UID, acc.GID); err != nil {
			return err
		}
	}
	if ms.Crontab {
		if err := writeFile(filepath.Join(www, ".config", "crontab"), []byte(crunzCrontab), 0o644, acc.UID, acc.GID); err != nil {
			return err
		}
	}

	secrets := registry.Secrets{}
	if o.DBPassword != "" {
		secrets[registry.SecretDBPassword] = o.DBPassword
	}
	if err := secrets.Save(a.Layout.SecretsFile(s.Slug)); err != nil {
		return err
	}
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return err
	}
	a.journal("migrate", "%s → %s", o.Domain, s.Slug)
	return a.apply(ctx, cfg, s)
}
