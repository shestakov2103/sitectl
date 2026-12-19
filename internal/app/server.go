package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/render"
	"github.com/shestakov2103/sitectl/internal/system"
)

// StackOptions are the answers of "sitectl init" for the shared containers.
type StackOptions struct {
	// Email for Let's Encrypt; empty keeps the one in config.yaml.
	Email string
}

// InitStack prepares the shared part of the server: config.yaml, folders, the MySQL root password, Traefik and
// MySQL. It can be run again: it only adds what is missing and applies changes of config.yaml.
func (a *App) InitStack(ctx context.Context, opt StackOptions) error {
	ctx = ctxOrBackground(ctx)

	_, statErr := os.Stat(a.Layout.ConfigFile())
	fresh := errors.Is(statErr, os.ErrNotExist)

	cfg, err := a.Config()
	if err != nil {
		return err
	}
	if opt.Email != "" {
		cfg.ACMEEmail = opt.Email
	}
	if fresh {
		if mem := system.MemTotal(); mem > 0 {
			cfg.MySQL.BufferPool = bufferPool(mem)
		}
	}
	if err := registry.SaveConfig(a.Layout, cfg); err != nil {
		return err
	}
	if fresh {
		a.say("Настройки сервера: %s", a.Layout.ConfigFile())
	}

	for _, d := range []struct {
		path string
		mode os.FileMode
	}{
		{a.Layout.SitesDir, 0o755},
		{a.Layout.LibDir, 0o700},
		{filepath.Dir(a.Layout.MySQLRootPasswordFile()), 0o700},
		{filepath.Dir(a.Layout.TraefikConfigFile()), 0o700},
		{a.Layout.TraefikDynamicDir(), 0o755},
	} {
		if err := mkdir(d.path, d.mode, 0, 0); err != nil {
			return err
		}
	}

	if _, err := os.Stat(a.Layout.MySQLRootPasswordFile()); errors.Is(err, os.ErrNotExist) {
		if err := writeFile(a.Layout.MySQLRootPasswordFile(), []byte(NewPassword(32)), 0o600, 0, 0); err != nil {
			return err
		}
		a.say("Пароль root MySQL: %s (сохраните копию в менеджере паролей)", a.Layout.MySQLRootPasswordFile())
	}
	if _, err := os.Stat(a.Layout.ACMEFile()); errors.Is(err, os.ErrNotExist) {
		if err := writeFile(a.Layout.ACMEFile(), nil, 0o600, 0, 0); err != nil {
			return err
		}
	}

	traefikConf, err := render.TraefikConfig(cfg)
	if err != nil {
		return err
	}
	if err := writeFile(a.Layout.TraefikConfigFile(), traefikConf, 0o644, 0, 0); err != nil {
		return err
	}
	stack, err := render.StackCompose(cfg, a.Layout)
	if err != nil {
		return err
	}
	if err := writeFile(a.Layout.StackComposeFile(), stack, 0o600, 0, 0); err != nil {
		return err
	}

	// containers with these names made by hand (the old "site" script) are not taken over silently
	for name, role := range map[string]string{cfg.Stack.Traefik: render.RoleTraefik, cfg.Stack.MySQL: render.RoleMySQL} {
		st, err := a.Docker.Inspect(ctx, name)
		if err != nil {
			return err
		}
		if st.Exists && st.Labels[render.RoleLabel] != role {
			return fmt.Errorf("контейнер %s уже есть, но создан не sitectl (старый скрипт site?): перенесите сайты командой sitectl migrate", name)
		}
	}

	a.say("Traefik и MySQL: запуск ...")
	if err := a.Docker.ComposeUp(ctx, a.Layout.StackComposeFile()); err != nil {
		return err
	}
	if err := a.Docker.WaitReady(ctx, cfg.Stack.MySQL, 4*time.Minute); err != nil {
		return err
	}
	if err := a.Docker.WaitReady(ctx, cfg.Stack.Traefik, time.Minute); err != nil {
		return err
	}
	a.say("Traefik и MySQL: работают.")
	a.removeBinlogs(ctx, cfg.Stack.MySQL)

	if err := a.connectSites(ctx, cfg); err != nil {
		return err
	}
	a.journal("init", "traefik и mysql запущены")
	return nil
}

// connectSites attaches Traefik to the network of every site and MySQL to the networks of sites with databases.
// A recreated Traefik or MySQL container loses these attachments, so init and apply restore them.
func (a *App) connectSites(ctx context.Context, cfg *registry.Config) error {
	slugs, err := registry.ListSites(a.Layout)
	if err != nil {
		return err
	}
	for _, slug := range slugs {
		s, err := registry.LoadSite(a.Layout, cfg, slug)
		if err != nil {
			a.say("Сайт %s пропущен: %v", slug, err)
			continue
		}
		if err := a.connectSite(ctx, cfg, s); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) connectSite(ctx context.Context, cfg *registry.Config, s *registry.Site) error {
	if err := a.Docker.NetworkEnsure(ctx, s.Network()); err != nil {
		return err
	}
	if err := a.Docker.NetworkConnect(ctx, s.Network(), cfg.Stack.Traefik); err != nil {
		return err
	}
	if len(s.Database.Names) > 0 {
		return a.Docker.NetworkConnect(ctx, s.Network(), cfg.Stack.MySQL, "mysql")
	}
	return nil
}

// stackReady checks that Traefik runs; sites can not be started before init.
func (a *App) stackReady(ctx context.Context, cfg *registry.Config) error {
	st, err := a.Docker.Inspect(ctx, cfg.Stack.Traefik)
	if err != nil {
		return err
	}
	if !st.Exists {
		return ErrNotInitialized
	}
	return nil
}

// bufferPool is the InnoDB buffer pool for a server with mem bytes: a quarter of the memory, in steps of 64 MB,
// at least 128 MB.
func bufferPool(mem int64) string {
	mb := mem / 4 >> 20
	mb -= mb % 64
	if mb < 128 {
		mb = 128
	}
	return fmt.Sprintf("%dM", mb)
}

// removeBinlogs deletes the binary logs a MySQL of an older sitectl (or of the old script) wrote before they were
// turned off: on a busy site they are gigabytes. Only when MySQL runs with them off; a failure is only reported.
func (a *App) removeBinlogs(ctx context.Context, mysql string) {
	script := `MYSQL_PWD="$(cat ` + render.MySQLPasswordInContainer + `)" mysql -uroot -h127.0.0.1 -N -e "SELECT @@log_bin" ` +
		`| grep -qx 0 || exit 0; cd /var/lib/mysql; ls binlog.[0-9]* >/dev/null 2>&1 || exit 0; ` +
		`du -ch binlog.[0-9]* | tail -1 | cut -f1; rm -f binlog.[0-9]* binlog.index`
	out, err := a.Docker.Run(ctx, "exec", mysql, "sh", "-c", script)
	if err != nil {
		a.say("MySQL: не удалось удалить старые двоичные логи: %v", err)
		return
	}
	if size := strings.TrimSpace(out); size != "" {
		a.say("MySQL: двоичные логи выключены, старые файлы удалены (%s).", size)
		a.journal("init", "удалены двоичные логи mysql %s", size)
	}
}
