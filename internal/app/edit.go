package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// UpdateSite changes site.yaml of a site with change, checks the result, saves it and applies it. If applying fails,
// the previous site.yaml is put back and applied again, so a wrong setting never stays half done.
func (a *App) UpdateSite(ctx context.Context, slug string, change func(s *registry.Site) error) error {
	ctx = ctxOrBackground(ctx)
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return err
	}
	before, err := os.ReadFile(a.Layout.SiteFile(slug))
	if err != nil {
		return err
	}
	if err := change(s); err != nil {
		return err
	}
	// the defaults and every check, as when the file is loaded
	data, err := marshalSite(s)
	if err != nil {
		return err
	}
	if s, err = registry.ParseSite(data, cfg); err != nil {
		return err
	}
	if s.Slug != slug {
		return errors.New("имя сайта (slug) не меняется")
	}
	return a.replaceSite(ctx, cfg, s, before)
}

// ReplaceSite saves a whole new site.yaml (sitectl site edit) and applies it, with the same rollback.
func (a *App) ReplaceSite(ctx context.Context, slug string, data []byte) error {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return err
	}
	before, err := os.ReadFile(a.Layout.SiteFile(slug))
	if err != nil {
		return err
	}
	s, err := registry.ParseSite(data, cfg)
	if err != nil {
		return err
	}
	if s.Slug != slug {
		return fmt.Errorf("slug: %q, имя сайта не меняется (%s)", s.Slug, slug)
	}
	return a.replaceSite(ctx, cfg, s, before)
}

func (a *App) replaceSite(ctx context.Context, cfg *registry.Config, s *registry.Site, before []byte) error {
	if err := a.stackReady(ctx, cfg); err != nil {
		return err
	}
	if err := a.checkDomains(cfg, s); err != nil {
		return err
	}
	old, err := registry.ParseSite(before, cfg)
	if err != nil {
		return err
	}
	if err := a.checkAccessChange(old, s); err != nil {
		return err
	}
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return err
	}
	if err := a.apply(ctx, cfg, s); err != nil {
		if werr := registry.WriteFileAtomic(a.Layout.SiteFile(s.Slug), before, 0o644); werr != nil {
			return errors.Join(err, werr)
		}
		if rerr := a.apply(ctx, cfg, old); rerr != nil {
			return fmt.Errorf("%w\nпрежние настройки возвращены, но не применились: %v", err, rerr)
		}
		return fmt.Errorf("%w\nизменения не применены, сайт работает на прежних настройках", err)
	}
	if !slices.Equal(old.Access.Keys, s.Access.Keys) || old.Access.SFTP != s.Access.SFTP || old.Access.Shell != s.Access.Shell {
		if err := a.syncAccess(ctx, s); err != nil {
			return err
		}
	}
	a.journal("site update", "%s", s.Slug)
	return nil
}

// checkAccessChange refuses what needs other commands: the user and the databases are made by them, not by a file.
func (a *App) checkAccessChange(old, s *registry.Site) error {
	switch {
	case old.LinuxUser() != s.LinuxUser():
		return errors.New("access.user не меняется правкой файла")
	case old.DBUser() != s.DBUser() || !slices.Equal(old.Database.Names, s.Database.Names):
		return errors.New("базы меняются командами sitectl db add/remove, не правкой файла")
	case old.Type != s.Type:
		return errors.New("тип сайта не меняется: создайте новый сайт")
	}
	if (s.Access.SFTP || s.Access.Shell) && !fileExists(a.Layout.SSHKeysDir) {
		return errors.New("SSH для сайтов не настроен: sitectl init")
	}
	return nil
}

// AddDomain adds a domain to a site: it opens the site (serve) or sends a 301 to the primary domain (redirect).
func (a *App) AddDomain(ctx context.Context, slug, domain string, mode registry.AliasMode) error {
	host, err := naming.NormalizeDomain(domain)
	if err != nil {
		return err
	}
	err = a.UpdateSite(ctx, slug, func(s *registry.Site) error {
		if slices.Contains(s.Hosts(), host) {
			return fmt.Errorf("домен %s уже у сайта %s", host, slug)
		}
		s.Domains.Aliases = append(s.Domains.Aliases, registry.Alias{Host: host, Mode: mode})
		return nil
	})
	if err == nil {
		a.say("Сайт %s: добавлен домен %s (%s). Сертификат выпускается при первом запросе, если DNS указывает на сервер.",
			slug, host, aliasWords(mode))
		a.journal("domain add", "%s %s %s", slug, host, mode)
	}
	return err
}

// RemoveDomain removes an extra domain of a site; the primary one changes with SetPrimary.
func (a *App) RemoveDomain(ctx context.Context, slug, domain string) error {
	host, err := naming.NormalizeDomain(domain)
	if err != nil {
		return err
	}
	err = a.UpdateSite(ctx, slug, func(s *registry.Site) error {
		if s.Domains.Primary == host {
			return fmt.Errorf("%s — основной домен; сначала сделайте основным другой: sitectl domain primary %s <домен>", host, slug)
		}
		i := slices.IndexFunc(s.Domains.Aliases, func(al registry.Alias) bool { return al.Host == host })
		if i < 0 {
			return fmt.Errorf("у сайта %s нет домена %s", slug, host)
		}
		s.Domains.Aliases = slices.Delete(s.Domains.Aliases, i, i+1)
		return nil
	})
	if err == nil {
		a.say("Сайт %s: домен %s удалён.", slug, host)
		a.journal("domain remove", "%s %s", slug, host)
	}
	return err
}

// SetPrimary makes a domain the primary one; the old primary stays as a redirect to it (old links keep working).
func (a *App) SetPrimary(ctx context.Context, slug, domain string) error {
	host, err := naming.NormalizeDomain(domain)
	if err != nil {
		return err
	}
	err = a.UpdateSite(ctx, slug, func(s *registry.Site) error {
		if s.Domains.Primary == host {
			return fmt.Errorf("%s уже основной", host)
		}
		old := s.Domains.Primary
		s.Domains.Aliases = slices.DeleteFunc(s.Domains.Aliases, func(al registry.Alias) bool { return al.Host == host })
		s.Domains.Primary = host
		s.Domains.Aliases = append([]registry.Alias{{Host: old, Mode: registry.AliasRedirect}}, s.Domains.Aliases...)
		return nil
	})
	if err == nil {
		a.say("Сайт %s: основной домен %s, прежний переводит на него (301).", slug, host)
		a.journal("domain primary", "%s %s", slug, host)
	}
	return err
}

func aliasWords(mode registry.AliasMode) string {
	if mode == registry.AliasServe {
		return "открывает сайт"
	}
	return "301 на основной"
}

// SiteSetting is one setting "sitectl site set" changes.
var SiteSettings = []string{"php", "memory", "cpus", "webroot", "cron", "overlapping", "db-env"}

// SetSiteValue changes one setting of a site: php=8.3, memory=2g, cpus=1.5, webroot=public, cron=on, overlapping=on,
// db-env=on.
func (a *App) SetSiteValue(ctx context.Context, slug, key, value string) error {
	onOff := func() (bool, error) {
		switch strings.ToLower(value) {
		case "on", "yes", "true", "1", "вкл":
			return true, nil
		case "off", "no", "false", "0", "выкл":
			return false, nil
		}
		return false, fmt.Errorf("%s: on или off", key)
	}
	err := a.UpdateSite(ctx, slug, func(s *registry.Site) error {
		var err error
		switch key {
		case "php":
			if s.Type != registry.TypePHP {
				return fmt.Errorf("версия PHP есть только у сайтов php")
			}
			s.PHP.Version = value
		case "memory":
			s.Memory = value
		case "cpus":
			s.CPUs, err = strconv.ParseFloat(value, 64)
			if err != nil {
				err = fmt.Errorf("cpus: %q, нужно число, например 1.5", value)
			}
		case "webroot":
			s.Webroot = strings.Trim(value, "/")
		case "cron":
			s.Cron.Enabled, err = onOff()
		case "overlapping":
			s.Cron.Overlapping, err = onOff()
		case "db-env":
			s.Database.Env, err = onOff()
		default:
			err = fmt.Errorf("настройка %q: можно %s", key, strings.Join(SiteSettings, ", "))
		}
		return err
	})
	if err == nil {
		a.say("Сайт %s: %s = %s.", slug, key, value)
	}
	return err
}
