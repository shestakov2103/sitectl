package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/shestakov2103/sitectl/internal/mysql"
	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// MySQL is what the app needs from the shared MySQL; mysql.Client is the real one.
type MySQL interface {
	Ping(ctx context.Context) error
	DatabaseExists(ctx context.Context, name string) (bool, error)
	UserExists(ctx context.Context, user string) (bool, error)
	CreateDatabase(ctx context.Context, name string) error
	DropDatabase(ctx context.Context, name string) error
	CreateUser(ctx context.Context, user, password, pattern string) error
	Grant(ctx context.Context, user, pattern string) error
	SetPassword(ctx context.Context, user, password string) error
	DropUser(ctx context.Context, user string) error
	Sizes(ctx context.Context, names []string) ([]mysql.Size, error)
	Import(ctx context.Context, name string, dump io.Reader) error
	Export(ctx context.Context, name string, w io.Writer) error
}

// dbPasswordLength is the length of generated database passwords.
const dbPasswordLength = 24

func (a *App) mysql(cfg *registry.Config) MySQL {
	if a.MySQL != nil {
		return a.MySQL
	}
	return &mysql.Client{R: a.Docker.R, Container: cfg.Stack.MySQL}
}

// grantPattern is what the MySQL user of a site may access: all <slug>_* databases, or, for a site moved from the
// old script with its own user, exactly its databases (granted one by one).
func grantPattern(s *registry.Site, database string) string {
	if s.Database.User == "" {
		return naming.GrantPattern(s.Slug)
	}
	return database
}

// DBInfo is how a site connects to its databases.
type DBInfo struct {
	Host      string
	Port      int
	User      string
	Password  string
	Databases []mysql.Size
}

// AddDatabase creates <slug>_<suffix> for a site. The first database also creates the MySQL user of the site and
// attaches MySQL to the network of the site.
func (a *App) AddDatabase(ctx context.Context, slug, suffix string) (string, error) {
	ctx = ctxOrBackground(ctx)
	if suffix == "" {
		suffix = naming.DefaultDBSuffix
	}
	if err := naming.ValidateDBSuffix(suffix); err != nil {
		return "", err
	}

	cfg, s, my, err := a.siteWithMySQL(ctx, slug)
	if err != nil {
		return "", err
	}
	name := naming.Database(s.Slug, suffix)
	if slices.Contains(s.Database.Names, name) {
		return "", fmt.Errorf("база %s уже есть у сайта %s", name, slug)
	}
	if exists, err := my.DatabaseExists(ctx, name); err != nil {
		return "", err
	} else if exists {
		return "", fmt.Errorf("база %s уже есть в MySQL, но не записана в сайт %s: удалите её или выберите другое имя", name, slug)
	}

	secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(slug))
	if err != nil {
		return "", err
	}
	created, err := a.ensureDBUser(ctx, my, s, name, secrets)
	if err != nil {
		return "", err
	}

	if err := my.CreateDatabase(ctx, name); err != nil {
		return "", err
	}
	// a pattern covers new databases by itself; an explicit user gets each database one by one
	if s.Database.User != "" && !created {
		if err := my.Grant(ctx, s.DBUser(), name); err != nil {
			_ = my.DropDatabase(ctx, name)
			return "", err
		}
	}

	s.Database.Names = append(s.Database.Names, name)
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		_ = my.DropDatabase(ctx, name)
		return "", err
	}

	if err := a.connectSite(ctx, cfg, s); err != nil {
		return name, err
	}
	a.say("База %s создана, пользователь %s.", name, s.DBUser())
	a.journal("db add", "%s %s", slug, name)

	// the variables of the first database reach the container only when it is recreated
	if s.Database.Env && len(s.Database.Names) == 1 {
		return name, a.apply(ctx, cfg, s)
	}
	return name, nil
}

// ensureDBUser makes sure the MySQL user of the site exists and its password is in secrets.env.
func (a *App) ensureDBUser(ctx context.Context, my MySQL, s *registry.Site, database string, secrets registry.Secrets) (created bool, err error) {
	user := s.DBUser()
	exists, err := my.UserExists(ctx, user)
	if err != nil {
		return false, err
	}

	password := secrets[registry.SecretDBPassword]
	switch {
	case !exists:
		password = NewPassword(dbPasswordLength)
		if err := my.CreateUser(ctx, user, password, grantPattern(s, database)); err != nil {
			return false, err
		}
		created = true
	case password == "":
		// the user is there but its password is lost: a new one, so the site can be given it
		password = NewPassword(dbPasswordLength)
		if err := my.SetPassword(ctx, user, password); err != nil {
			return false, err
		}
		a.say("У пользователя MySQL %s не было сохранённого пароля: задан новый.", user)
	default:
		return false, nil
	}

	secrets[registry.SecretDBPassword] = password
	return created, secrets.Save(a.Layout.SecretsFile(s.Slug))
}

// RemoveDatabase drops a database of a site. With the last database the MySQL user goes too and MySQL is detached
// from the network of the site.
func (a *App) RemoveDatabase(ctx context.Context, slug, name string) error {
	ctx = ctxOrBackground(ctx)
	cfg, s, my, err := a.siteWithMySQL(ctx, slug)
	if err != nil {
		return err
	}
	if !slices.Contains(s.Database.Names, name) {
		return fmt.Errorf("у сайта %s нет базы %s (sitectl db list %s)", slug, name, slug)
	}

	if err := my.DropDatabase(ctx, name); err != nil {
		return err
	}
	s.Database.Names = slices.DeleteFunc(s.Database.Names, func(n string) bool { return n == name })

	last := len(s.Database.Names) == 0
	envChanged := false
	if last {
		if err := my.DropUser(ctx, s.DBUser()); err != nil {
			return err
		}
		secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(slug))
		if err != nil {
			return err
		}
		delete(secrets, registry.SecretDBPassword)
		if err := secrets.Save(a.Layout.SecretsFile(slug)); err != nil {
			return err
		}
		if s.Database.Env {
			s.Database.Env = false
			envChanged = true
		}
	}
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return err
	}
	if last {
		if err := a.Docker.NetworkDisconnect(ctx, s.Network(), cfg.Stack.MySQL); err != nil {
			return err
		}
	}
	a.say("База %s удалена.", name)
	a.journal("db remove", "%s %s", slug, name)

	if envChanged {
		a.say("Переменные DB_* убраны из окружения сайта.")
		return a.apply(ctx, cfg, s)
	}
	return nil
}

// ResetDBPassword gives the MySQL user of a site a new password. The site config (.env, database.php) must be
// updated with it, unless the site reads DB_PASSWORD from its environment (then the container is recreated).
func (a *App) ResetDBPassword(ctx context.Context, slug string) (string, error) {
	ctx = ctxOrBackground(ctx)
	cfg, s, my, err := a.siteWithMySQL(ctx, slug)
	if err != nil {
		return "", err
	}
	if len(s.Database.Names) == 0 {
		return "", fmt.Errorf("у сайта %s нет баз: sitectl db add %s", slug, slug)
	}

	password := NewPassword(dbPasswordLength)
	if err := my.SetPassword(ctx, s.DBUser(), password); err != nil {
		return "", err
	}
	secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(slug))
	if err != nil {
		return "", err
	}
	secrets[registry.SecretDBPassword] = password
	if err := secrets.Save(a.Layout.SecretsFile(slug)); err != nil {
		return "", err
	}
	a.journal("db password", "%s", slug)

	if s.Database.Env {
		return password, a.apply(ctx, cfg, s)
	}
	return password, nil
}

// DatabaseInfo returns how a site connects to its databases.
func (a *App) DatabaseInfo(ctx context.Context, slug string) (DBInfo, error) {
	ctx = ctxOrBackground(ctx)
	_, s, my, err := a.siteWithMySQL(ctx, slug)
	if err != nil {
		return DBInfo{}, err
	}
	secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(slug))
	if err != nil {
		return DBInfo{}, err
	}
	sizes, err := my.Sizes(ctx, s.Database.Names)
	if err != nil {
		return DBInfo{}, err
	}
	return DBInfo{Host: "mysql", Port: 3306, User: s.DBUser(), Password: secrets[registry.SecretDBPassword], Databases: sizes}, nil
}

// ImportDatabase loads a dump file (.sql or gzip) into a database of a site.
func (a *App) ImportDatabase(ctx context.Context, slug, name, file string) error {
	ctx = ctxOrBackground(ctx)
	_, s, my, err := a.siteWithMySQL(ctx, slug)
	if err != nil {
		return err
	}
	if !slices.Contains(s.Database.Names, name) {
		return fmt.Errorf("у сайта %s нет базы %s", slug, name)
	}
	dump, err := mysql.OpenDump(file)
	if err != nil {
		return err
	}
	defer dump.Close()

	a.say("Загрузка %s в %s ...", file, name)
	if err := my.Import(ctx, name, dump); err != nil {
		return err
	}
	sizes, err := my.Sizes(ctx, []string{name})
	if err == nil && len(sizes) == 1 {
		a.say("Загружено: %d таблиц в %s.", sizes[0].Tables, name)
	}
	a.journal("db import", "%s %s %s", slug, name, file)
	return nil
}

// ExportDatabase writes a dump of a database of a site to w.
func (a *App) ExportDatabase(ctx context.Context, slug, name string, w io.Writer) error {
	ctx = ctxOrBackground(ctx)
	_, s, my, err := a.siteWithMySQL(ctx, slug)
	if err != nil {
		return err
	}
	if !slices.Contains(s.Database.Names, name) {
		return fmt.Errorf("у сайта %s нет базы %s", slug, name)
	}
	if err := my.Export(ctx, name, w); err != nil {
		return err
	}
	a.journal("db export", "%s %s", slug, name)
	return nil
}

// dropSiteDatabases removes all databases and the MySQL user of a site, for "site remove".
func (a *App) dropSiteDatabases(ctx context.Context, cfg *registry.Config, s *registry.Site) error {
	if len(s.Database.Names) == 0 {
		return nil
	}
	my := a.mysql(cfg)
	if err := my.Ping(ctx); err != nil {
		return fmt.Errorf("базы сайта %s не удалены: %w", s.Slug, err)
	}
	for _, name := range s.Database.Names {
		if err := my.DropDatabase(ctx, name); err != nil {
			return err
		}
	}
	return my.DropUser(ctx, s.DBUser())
}

func (a *App) siteWithMySQL(ctx context.Context, slug string) (*registry.Config, *registry.Site, MySQL, error) {
	cfg, err := a.Config()
	if err != nil {
		return nil, nil, nil, err
	}
	s, err := registry.LoadSite(a.Layout, cfg, slug)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := a.stackReady(ctx, cfg); err != nil {
		return nil, nil, nil, err
	}
	my := a.mysql(cfg)
	if err := my.Ping(ctx); err != nil {
		return nil, nil, nil, err
	}
	return cfg, s, my, nil
}

// fileExists reports whether a path exists.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
