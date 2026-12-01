package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/project"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/render"
	"github.com/shestakov2103/sitectl/internal/system"
)

// AddOptions describe a new site.
type AddOptions struct {
	Domain  string
	Slug    string            // empty: from the domain
	Type    registry.SiteType // empty: php
	PHP     string            // empty: the default of the server
	Memory  string            // empty: by type
	Webroot string            // empty: detected
	// NoWWW skips the www alias of a second-level domain.
	NoWWW bool
	// App is the image, command and port of a type "app" site.
	App *registry.App
}

// AddSite creates a site: Linux user, folders, site.yaml, network, container. The site starts right away; an empty
// folder answers 404 until files are uploaded.
func (a *App) AddSite(ctx context.Context, opt AddOptions) (_ *registry.Site, err error) {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return nil, err
	}
	if err := a.stackReady(ctx, cfg); err != nil {
		return nil, err
	}

	domain, err := naming.NormalizeDomain(opt.Domain)
	if err != nil {
		return nil, err
	}
	slug := opt.Slug
	if slug == "" {
		slug = naming.SuggestSlug(domain)
	}
	if err := naming.ValidateSlug(slug); err != nil {
		return nil, err
	}

	s := registry.NewSite()
	s.Slug = slug
	if opt.Type != "" {
		s.Type = opt.Type
	}
	s.PHP.Version = opt.PHP
	s.Memory = opt.Memory
	s.Webroot = opt.Webroot
	s.App = opt.App
	s.Domains.Primary = domain
	if naming.IsSecondLevel(domain) && !opt.NoWWW {
		s.Domains.Aliases = []registry.Alias{{Host: "www." + domain, Mode: registry.AliasRedirect}}
	}
	s.Created = a.now().Format(time.DateOnly)

	// the defaults and every check before anything is created
	data, err := marshalSite(s)
	if err != nil {
		return nil, err
	}
	if s, err = registry.ParseSite(data, cfg); err != nil {
		return nil, err
	}
	if err := a.checkFree(ctx, cfg, s); err != nil {
		return nil, err
	}

	// from here on a failure removes what was made, so "add" can simply be run again
	var acc system.Account
	created, saved := false, false
	defer func() {
		if err == nil || saved {
			return
		}
		_ = os.RemoveAll(a.Layout.SiteDir(slug))
		if created {
			_ = a.Users.Remove(ctx, s.LinuxUser())
		}
	}()

	if acc, err = a.Users.Create(ctx, s.LinuxUser(), a.Layout.SiteDir(slug)); err != nil {
		return nil, err
	}
	created = true

	if err = a.makeSiteDirs(s.Slug, acc); err != nil {
		return nil, err
	}
	if err = registry.SaveSite(a.Layout, cfg, s); err != nil {
		return nil, err
	}
	if err = (registry.Secrets{}).Save(a.Layout.SecretsFile(slug)); err != nil {
		return nil, err
	}
	saved = true

	a.say("Сайт %s: %s, файлы в %s", slug, strings.Join(s.Hosts(), ", "), a.Layout.WWWDir(slug))
	a.journal("site add", "%s %s", slug, strings.Join(s.Hosts(), ","))

	if err = a.apply(ctx, cfg, s); err != nil {
		// the site is saved; the user fixes the problem and runs apply, nothing is rolled back
		return s, err
	}
	return s, nil
}

// checkFree makes sure nothing of the new site exists yet: folder, Linux user, container, domains.
func (a *App) checkFree(ctx context.Context, cfg *registry.Config, s *registry.Site) error {
	if _, err := os.Stat(a.Layout.SiteDir(s.Slug)); err == nil {
		return fmt.Errorf("сайт %s уже есть", s.Slug)
	}
	if s.Slug == cfg.Stack.Traefik || s.Slug == cfg.Stack.MySQL || s.Slug == cfg.Stack.Project {
		return fmt.Errorf("имя %s занято контейнером сервера, выберите другое (--slug)", s.Slug)
	}
	if _, err := a.Users.Lookup(s.LinuxUser()); err == nil {
		return fmt.Errorf("пользователь Linux %s уже есть, выберите другое имя сайта (--slug)", s.LinuxUser())
	} else if !errors.Is(err, system.ErrNoUser) {
		return err
	}
	if st, err := a.Docker.Inspect(ctx, s.Slug); err != nil {
		return err
	} else if st.Exists {
		return fmt.Errorf("контейнер %s уже есть, выберите другое имя сайта (--slug)", s.Slug)
	}
	return a.checkDomains(cfg, s)
}

// checkDomains makes sure no other site uses the domains of s.
func (a *App) checkDomains(cfg *registry.Config, s *registry.Site) error {
	slugs, err := registry.ListSites(a.Layout)
	if err != nil {
		return err
	}
	mine := map[string]bool{}
	for _, h := range s.Hosts() {
		mine[h] = true
	}
	for _, slug := range slugs {
		if slug == s.Slug {
			continue
		}
		other, err := registry.LoadSite(a.Layout, cfg, slug)
		if err != nil {
			continue
		}
		for _, h := range other.Hosts() {
			if mine[h] {
				return fmt.Errorf("домен %s уже у сайта %s", h, slug)
			}
		}
	}
	return nil
}

// makeSiteDirs creates the folders of a site with their owners (docs/security.md).
func (a *App) makeSiteDirs(slug string, acc system.Account) error {
	if err := mkdir(a.Layout.SitesDir, 0o755, 0, 0); err != nil {
		return err
	}
	if err := mkdir(a.Layout.SiteDir(slug), 0o750, 0, acc.GID); err != nil {
		return err
	}
	if err := mkdir(a.Layout.WWWDir(slug), 0o750, acc.UID, acc.GID); err != nil {
		return err
	}
	return mkdir(a.Layout.HomeDir(slug), 0o700, acc.UID, acc.GID)
}

// Apply brings the container of a site in line with site.yaml and .config/: it writes compose.yaml and msmtprc,
// checks the rules and the crontab of the site in its image, then recreates the container if anything changed.
// A broken .config/ stops it before the running container is touched.
func (a *App) Apply(ctx context.Context, slug string) error {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return err
	}
	s, err := registry.LoadSite(a.Layout, cfg, slug)
	if err != nil {
		return err
	}
	if err := a.stackReady(ctx, cfg); err != nil {
		return err
	}
	if err := a.checkDomains(cfg, s); err != nil {
		return err
	}
	return a.apply(ctx, cfg, s)
}

func (a *App) apply(ctx context.Context, cfg *registry.Config, s *registry.Site) error {
	acc, err := a.Users.Lookup(s.LinuxUser())
	if err != nil {
		return fmt.Errorf("сайт %s: %w", s.Slug, err)
	}
	if err := a.makeSiteDirs(s.Slug, acc); err != nil {
		return err
	}

	secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(s.Slug))
	if err != nil {
		return err
	}

	if s.Type == registry.TypePHP {
		serverPassword := ""
		if cfg.Mail != nil {
			if data, err := os.ReadFile(a.Layout.SMTPPasswordFile()); err == nil {
				serverPassword = strings.TrimSpace(string(data))
			}
		}
		rc, err := render.Msmtprc(render.MailInput{
			Site: s, Config: cfg,
			SitePassword: secrets[registry.SecretSMTPPassword], ServerPassword: serverPassword,
		})
		if err != nil {
			return err
		}
		if err := writeFile(a.Layout.MsmtpFile(s.Slug), rc, 0o640, 0, acc.GID); err != nil {
			return err
		}
	}

	www := a.Layout.WWWDir(s.Slug)
	webroot := project.Webroot(www, s.Webroot)
	pc, err := project.ReadConfig(www)
	if err != nil {
		return err
	}
	for _, name := range pc.Foreign {
		a.say("Внимание: в %s/.config/ лишнее: %s (настройки проекта — только rules.caddy, php.ini, crontab, deploy)", s.Slug, name)
	}

	compose, err := render.Compose(render.SiteInput{
		Site: s, Config: cfg, Layout: a.Layout,
		UID: acc.UID, GID: acc.GID,
		Webroot:    webroot,
		DBPassword: secrets[registry.SecretDBPassword],
	})
	if err != nil {
		return err
	}

	if s.Enabled {
		if err := a.checkProject(ctx, cfg, s, acc, webroot, pc); err != nil {
			return err
		}
	}

	if err := writeFile(a.Layout.ComposeFile(s.Slug), compose, 0o600, 0, 0); err != nil {
		return err
	}
	if err := a.connectSite(ctx, cfg, s); err != nil {
		return err
	}

	if !s.Enabled {
		if err := a.Docker.ComposeStop(ctx, a.Layout.ComposeFile(s.Slug)); err != nil {
			return err
		}
		a.say("Сайт %s выключен.", s.Slug)
		return nil
	}

	if err := a.Docker.ComposeUp(ctx, a.Layout.ComposeFile(s.Slug)); err != nil {
		return err
	}
	if err := a.Docker.WaitReady(ctx, s.Slug, a.readyTimeout()); err != nil {
		return err
	}
	where := "/app"
	if webroot != "" {
		where += "/" + webroot
	}
	a.say("Сайт %s работает: %s (корень %s).", s.Slug, strings.Join(s.ServeHosts(), ", "), where)
	a.journal("site apply", "%s", s.Slug)
	return nil
}

// checkProject validates .config/rules.caddy and .config/crontab in the image of the site, in a throwaway
// container without network, before the running container is recreated.
func (a *App) checkProject(ctx context.Context, cfg *registry.Config, s *registry.Site, acc system.Account,
	webroot string, pc project.Config) error {

	if s.Type == registry.TypeApp || (!pc.Rules && !pc.Crontab) {
		return nil
	}

	image := cfg.StaticImage()
	caddyCheck := "caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile"
	if s.Type == registry.TypePHP {
		image = cfg.PHPImage(s.PHP.Version)
		caddyCheck = "frankenphp validate --config /etc/frankenphp/Caddyfile --adapter caddyfile"
	}

	var script []string
	if pc.Rules {
		script = append(script, "SITECTL_RULES=/app/.config/rules.caddy "+caddyCheck+" >/dev/null 2>/tmp/caddy.log || "+
			"{ grep -o '\"error\":\"[^\"]*\"\\|Error:.*' /tmp/caddy.log | tail -1 >&2; exit 2; }")
	}
	if pc.Crontab {
		script = append(script, "supercronic -test /app/.config/crontab >/dev/null 2>/tmp/cron.log || { tail -3 /tmp/cron.log >&2; exit 3; }")
	}

	_, err := a.Docker.Run(ctx, "run", "--rm", "--network", "none", "--cap-drop", "ALL",
		"--user", strconv.Itoa(acc.UID)+":"+strconv.Itoa(acc.GID),
		"-v", a.Layout.WWWDir(s.Slug)+":/app:ro",
		"-e", "SITECTL_WEBROOT="+project.ContainerWebroot(webroot),
		"--entrypoint", "sh", image, "-c", strings.Join(script, " && "))
	if err != nil {
		return fmt.Errorf("сайт %s не перезапущен, работает на прежних настройках: ошибка в .config/ — %s",
			s.Slug, describeCheck(err))
	}
	return nil
}

func describeCheck(err error) string {
	text := strings.TrimSpace(errorOutput(err))
	switch {
	case strings.Contains(err.Error(), "exit status 2"):
		return "rules.caddy: " + text
	case strings.Contains(err.Error(), "exit status 3"):
		return "crontab: " + text
	}
	if text == "" {
		return err.Error()
	}
	return text
}

// Start enables a site and starts it.
func (a *App) Start(ctx context.Context, slug string) error {
	return a.setEnabled(ctx, slug, true)
}

// Stop disables a site and stops its container; it stays stopped after a reboot.
func (a *App) Stop(ctx context.Context, slug string) error {
	return a.setEnabled(ctx, slug, false)
}

func (a *App) setEnabled(ctx context.Context, slug string, enabled bool) error {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return err
	}
	s, err := registry.LoadSite(a.Layout, cfg, slug)
	if err != nil {
		return err
	}
	if err := a.stackReady(ctx, cfg); err != nil {
		return err
	}
	if s.Enabled != enabled {
		s.Enabled = enabled
		if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
			return err
		}
	}
	return a.apply(ctx, cfg, s)
}

// Restart restarts the container of a site, after checking its .config/; php.ini, rules.caddy and crontab are read
// again.
func (a *App) Restart(ctx context.Context, slug string) error {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return err
	}
	s, err := registry.LoadSite(a.Layout, cfg, slug)
	if err != nil {
		return err
	}
	if !s.Enabled {
		return fmt.Errorf("сайт %s выключен: sitectl site start %s", slug, slug)
	}
	acc, err := a.Users.Lookup(s.LinuxUser())
	if err != nil {
		return err
	}
	www := a.Layout.WWWDir(slug)
	pc, err := project.ReadConfig(www)
	if err != nil {
		return err
	}
	if err := a.checkProject(ctx, cfg, s, acc, project.Webroot(www, s.Webroot), pc); err != nil {
		return err
	}
	if err := a.Docker.ComposeRestart(ctx, a.Layout.ComposeFile(slug)); err != nil {
		return err
	}
	if err := a.Docker.WaitReady(ctx, slug, a.readyTimeout()); err != nil {
		return err
	}
	a.say("Сайт %s перезапущен.", slug)
	a.journal("site restart", "%s", slug)
	return nil
}

// Remove deletes a site: databases and their MySQL user, container, network, folder with all files, Linux user.
// The caller asks for confirmation.
func (a *App) Remove(ctx context.Context, slug string) error {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return err
	}
	s, err := registry.LoadSite(a.Layout, cfg, slug)
	if err != nil {
		return err
	}

	// the databases first: if MySQL does not answer, nothing is removed and the command can be repeated
	if err := a.dropSiteDatabases(ctx, cfg, s); err != nil {
		return err
	}
	if fileExists(a.Layout.ComposeFile(slug)) {
		if err := a.Docker.ComposeDown(ctx, a.Layout.ComposeFile(slug)); err != nil {
			return err
		}
	}
	for _, c := range []string{cfg.Stack.Traefik, cfg.Stack.MySQL} {
		if err := a.Docker.NetworkDisconnect(ctx, s.Network(), c); err != nil {
			return err
		}
	}
	if err := a.Docker.NetworkRemove(ctx, s.Network()); err != nil {
		return err
	}
	if err := os.RemoveAll(a.Layout.SiteDir(slug)); err != nil {
		return err
	}
	// a user given explicitly (a site moved from the old script) existed before the site and is kept
	if s.Access.User == "" {
		if err := a.Users.Remove(ctx, s.LinuxUser()); err != nil {
			return err
		}
	}
	a.say("Сайт %s удалён.", slug)
	a.journal("site remove", "%s", slug)
	return nil
}

// SiteStatus is a site with the state of its container.
type SiteStatus struct {
	Slug    string
	Site    *registry.Site // nil when site.yaml is broken
	Err     error          // why site.yaml can not be read
	State   string         // running, stopped, starting, unhealthy, none
	Webroot string
}

// Status returns all sites with the state of their containers.
func (a *App) Status(ctx context.Context) ([]SiteStatus, error) {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return nil, err
	}
	slugs, err := registry.ListSites(a.Layout)
	if err != nil {
		return nil, err
	}

	var out []SiteStatus
	for _, slug := range slugs {
		st := SiteStatus{Slug: slug}
		st.Site, st.Err = registry.LoadSite(a.Layout, cfg, slug)
		if st.Site != nil {
			st.Webroot = project.Webroot(a.Layout.WWWDir(slug), st.Site.Webroot)
		}
		cs, err := a.Docker.Inspect(ctx, slug)
		if err != nil {
			return nil, err
		}
		st.State = containerState(cs.Exists, cs.Status, cs.Health)
		out = append(out, st)
	}
	return out, nil
}

func containerState(exists bool, status, health string) string {
	switch {
	case !exists:
		return "none"
	case status != "running":
		return "stopped"
	case health == "starting":
		return "starting"
	case health == "unhealthy":
		return "unhealthy"
	}
	return "running"
}
