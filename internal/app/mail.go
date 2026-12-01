package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/shestakov2103/sitectl/internal/mail"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/render"
	"github.com/shestakov2103/sitectl/internal/system"
)

// MailCheck checks SMTP settings by logging in; nil means the real check (mail.Check). Tests replace it.
type MailCheck func(ctx context.Context, s registry.SMTP, password string) error

func (a *App) mailCheck() MailCheck {
	if a.CheckSMTP != nil {
		return a.CheckSMTP
	}
	return mail.Check
}

// writeMsmtprc writes msmtprc of a PHP site. The file is bind-mounted into the running container, so it is
// rewritten in place: a new file (rename) would leave the container with the old one until it is recreated.
func (a *App) writeMsmtprc(cfg *registry.Config, s *registry.Site, acc system.Account, secrets registry.Secrets) error {
	if s.Type != registry.TypePHP {
		return nil
	}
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
	file := a.Layout.MsmtpFile(s.Slug)
	if !changed(file, rc) {
		return nil
	}
	if !fileExists(file) {
		return writeFile(file, rc, 0o640, 0, acc.GID)
	}
	if err := os.WriteFile(file, rc, 0o640); err != nil {
		return err
	}
	if err := os.Chmod(file, 0o640); err != nil {
		return err
	}
	return chown(file, 0, acc.GID)
}

// ServerMail is the SMTP of the server, nil when there is none.
func (a *App) ServerMail() (*registry.SMTP, error) {
	cfg, err := a.Config()
	if err != nil {
		return nil, err
	}
	return cfg.Mail, nil
}

// SetServerMail sets the SMTP of the server (nil removes it) after logging in with it, then rewrites msmtprc of
// every PHP site that uses it. An empty password keeps the saved one when the login did not change.
func (a *App) SetServerMail(ctx context.Context, smtp *registry.SMTP, password string, check bool) error {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return err
	}

	if smtp == nil {
		cfg.Mail = nil
		if err := registry.SaveConfig(a.Layout, cfg); err != nil {
			return err
		}
		if err := os.Remove(a.Layout.SMTPPasswordFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		a.say("SMTP сервера удалён: mail() сайтов с общим SMTP больше не отправляет.")
		a.journal("mail server", "off")
		return a.refreshMail(cfg)
	}

	m := normalizeSMTP(*smtp)
	if password == "" && cfg.Mail != nil && cfg.Mail.User == m.User {
		if data, err := os.ReadFile(a.Layout.SMTPPasswordFile()); err == nil {
			password = strings.TrimSpace(string(data))
		}
	}
	if err := checkSMTPPassword(m, password); err != nil {
		return err
	}
	if errs := m.Validate("mail"); len(errs) > 0 {
		return errors.Join(errs...)
	}
	if check {
		if err := a.mailCheck()(ctx, m, password); err != nil {
			return fmt.Errorf("%w\nНастройки не сохранены. Сохранить без проверки: --no-check", err)
		}
	}

	if err := writeFile(a.Layout.SMTPPasswordFile(), []byte(password+"\n"), 0o600, 0, 0); err != nil {
		return err
	}
	cfg.Mail = &m
	if err := registry.SaveConfig(a.Layout, cfg); err != nil {
		return err
	}
	a.say("SMTP сервера: %s:%d (%s), отправитель %s.", m.Host, m.Port, m.TLS, m.From)
	a.journal("mail server", "%s:%d %s", m.Host, m.Port, m.User)
	return a.refreshMail(cfg)
}

// refreshMail rewrites msmtprc of the PHP sites that use the SMTP of the server.
func (a *App) refreshMail(cfg *registry.Config) error {
	slugs, err := registry.ListSites(a.Layout)
	if err != nil {
		return err
	}
	var errs []error
	for _, slug := range slugs {
		s, err := registry.LoadSite(a.Layout, cfg, slug)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if s.Type != registry.TypePHP || s.Mail.Mode != registry.MailServer {
			continue
		}
		if err := a.refreshSiteMail(cfg, s); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", slug, err))
		}
	}
	return errors.Join(errs...)
}

func (a *App) refreshSiteMail(cfg *registry.Config, s *registry.Site) error {
	acc, err := a.Users.Lookup(s.LinuxUser())
	if err != nil {
		return err
	}
	secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(s.Slug))
	if err != nil {
		return err
	}
	return a.writeMsmtprc(cfg, s, acc, secrets)
}

// SiteMailOptions change how PHP mail() of a site sends.
type SiteMailOptions struct {
	Mode registry.MailMode
	// SMTP and Password are the own SMTP of the site, for Mode site. An empty password keeps the saved one when the
	// login did not change.
	SMTP     registry.SMTP
	Password string
	Check    bool
}

// SetSiteMail switches mail() of a site between the SMTP of the server, its own SMTP and off. Only msmtprc
// changes: the running container reads it at the next letter, no restart.
func (a *App) SetSiteMail(ctx context.Context, slug string, opt SiteMailOptions) error {
	ctx = ctxOrBackground(ctx)
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return err
	}
	if s.Type != registry.TypePHP {
		return fmt.Errorf("mail() есть только у сайтов php; %s — %s, отправляйте почту по SMTP из кода", slug, s.Type)
	}
	secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(slug))
	if err != nil {
		return err
	}

	switch opt.Mode {
	case registry.MailServer, registry.MailOff:
		s.Mail = registry.Mail{Mode: opt.Mode}
		delete(secrets, registry.SecretSMTPPassword)
		if opt.Mode == registry.MailServer && cfg.Mail == nil {
			a.say("Внимание: SMTP сервера не настроен (sitectl mail server) — mail() сайта %s пока не отправляет.", slug)
		}
	case registry.MailSite:
		m := normalizeSMTP(opt.SMTP)
		password := opt.Password
		if password == "" && s.Mail.Mode == registry.MailSite && s.Mail.User == m.User {
			password = secrets[registry.SecretSMTPPassword]
		}
		if err := checkSMTPPassword(m, password); err != nil {
			return err
		}
		if errs := m.Validate("mail"); len(errs) > 0 {
			return errors.Join(errs...)
		}
		if opt.Check {
			if err := a.mailCheck()(ctx, m, password); err != nil {
				return fmt.Errorf("%w\nНастройки не сохранены. Сохранить без проверки: --no-check", err)
			}
		}
		s.Mail = registry.Mail{Mode: registry.MailSite, SMTP: m}
		secrets[registry.SecretSMTPPassword] = password
	default:
		return fmt.Errorf("почта: %q, допустимо server, site, off", opt.Mode)
	}

	if err := secrets.Save(a.Layout.SecretsFile(slug)); err != nil {
		return err
	}
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return err
	}
	if err := a.refreshSiteMail(cfg, s); err != nil {
		return err
	}
	a.say("Сайт %s: %s.", slug, describeMail(cfg, s))
	a.journal("mail site", "%s %s", slug, s.Mail.Mode)
	return nil
}

// MailState says how mail() of a site sends, for site show and the TUI.
func (a *App) MailState(slug string) (string, bool, error) {
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return "", false, err
	}
	works := s.Type == registry.TypePHP &&
		(s.Mail.Mode == registry.MailSite || (s.Mail.Mode == registry.MailServer && cfg.Mail != nil))
	return describeMail(cfg, s), works, nil
}

func describeMail(cfg *registry.Config, s *registry.Site) string {
	if s.Type != registry.TypePHP {
		return "mail() нет (тип " + string(s.Type) + ")"
	}
	switch s.Mail.Mode {
	case registry.MailOff:
		return "mail() выключен"
	case registry.MailSite:
		return fmt.Sprintf("mail() через свой SMTP %s:%d, от %s", s.Mail.Host, s.Mail.Port, s.Mail.From)
	}
	if cfg.Mail == nil {
		return "mail() через SMTP сервера — не настроен, письма не уходят"
	}
	return fmt.Sprintf("mail() через SMTP сервера %s:%d, от %s", cfg.Mail.Host, cfg.Mail.Port, cfg.Mail.From)
}

// TestMail sends a letter with PHP mail() from inside the running container of a site, as its user, and returns
// what msmtp said.
func (a *App) TestMail(ctx context.Context, slug, to string) (string, error) {
	ctx = ctxOrBackground(ctx)
	_, s, err := a.loadSite(slug)
	if err != nil {
		return "", err
	}
	if s.Type != registry.TypePHP {
		return "", fmt.Errorf("mail() есть только у сайтов php")
	}
	if !mailAddrRe(to) {
		return "", fmt.Errorf("адрес %q не похож на почту", to)
	}
	acc, err := a.Users.Lookup(s.LinuxUser())
	if err != nil {
		return "", err
	}
	st, err := a.Docker.Inspect(ctx, slug)
	if err != nil {
		return "", err
	}
	if !st.Running() {
		return "", fmt.Errorf("сайт %s не запущен", slug)
	}

	const probe = `$ok = mail($argv[1], "sitectl: тестовое письмо", "Письмо отправлено командой sitectl mail test с сайта " . $argv[2] . ".");` +
		` echo $ok ? "SITECTL-MAIL-OK" : "SITECTL-MAIL-FAILED", PHP_EOL;`
	out, err := a.Docker.Run(ctx, "exec", "-u", strconv.Itoa(acc.UID)+":"+strconv.Itoa(acc.GID), "-w", "/app",
		slug, "php", "-d", "display_errors=stderr", "-r", probe, to, s.Domains.Primary)
	text := strings.TrimSpace(strings.ReplaceAll(out+errorOutput(err), "SITECTL-MAIL-OK", ""))
	a.journal("mail test", "%s %s", slug, to)
	if err != nil || !strings.Contains(out, "SITECTL-MAIL-OK") {
		text = strings.TrimSpace(strings.ReplaceAll(text, "SITECTL-MAIL-FAILED", ""))
		if text == "" {
			text = "msmtp ничего не сообщил"
		}
		return text, fmt.Errorf("письмо не отправлено")
	}
	return text, nil
}

func mailAddrRe(s string) bool {
	at := strings.LastIndex(s, "@")
	return at > 0 && at < len(s)-3 && !strings.ContainsAny(s, " \t\r\n\"'<>,;\\") && strings.Contains(s[at:], ".") &&
		!strings.HasPrefix(s, "-")
}

// normalizeSMTP fills the defaults msmtp would use.
func normalizeSMTP(m registry.SMTP) registry.SMTP {
	if m.TLS == "" {
		m.TLS = "smtps"
	}
	if m.Port == 0 {
		switch m.TLS {
		case "smtps":
			m.Port = 465
		case "starttls":
			m.Port = 587
		default:
			m.Port = 25
		}
	}
	if m.From == "" {
		m.From = m.User
	}
	return m
}

func checkSMTPPassword(m registry.SMTP, password string) error {
	if m.User != "" && password == "" {
		return fmt.Errorf("нужен пароль SMTP для %s", m.User)
	}
	if strings.ContainsAny(password, "\r\n\x00") {
		return errors.New("пароль SMTP содержит перевод строки")
	}
	return nil
}
