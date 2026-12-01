package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/system"
)

// Kinds of access of a site user.
const (
	AccessSFTP  = "sftp"
	AccessShell = "shell"
)

// sshPasswordLength is the length of generated SSH/SFTP passwords.
const sshPasswordLength = 20

// SetAccess turns SFTP or the shell of a site on or off. The Linux user of the site can log in while either is on.
func (a *App) SetAccess(ctx context.Context, slug, kind string, on bool) error {
	ctx = ctxOrBackground(ctx)
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return err
	}
	if !fileExists(a.Layout.SSHKeysDir) {
		return errors.New("SSH для сайтов не настроен: sitectl init")
	}

	if on {
		// sshd sends only members of the group into containers: anyone else would get a shell on the host
		member, err := a.Users.Member(s.LinuxUser())
		if err != nil {
			return err
		}
		if !member {
			return fmt.Errorf("пользователь %s не в группе %s: SSH для него открыл бы shell на сервере. "+
				"Пользователя сайта, перенесённого со старого скрипта, нужно перевести командой sitectl migrate", s.LinuxUser(), system.UsersGroup)
		}
	}

	switch kind {
	case AccessSFTP:
		if on && s.Type == registry.TypeApp {
			return fmt.Errorf("SFTP внутрь контейнера доступен для сайтов php и static; файлы сайта %s — %s",
				slug, a.Layout.WWWDir(slug))
		}
		s.Access.SFTP = on
	case AccessShell:
		s.Access.Shell = on
	default:
		return fmt.Errorf("доступ %q: sftp или shell", kind)
	}

	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return err
	}
	if err := a.syncAccess(ctx, s); err != nil {
		return err
	}
	state := "выключен"
	if on {
		state = "включён"
	}
	a.say("Сайт %s: %s %s.", slug, kind, state)
	a.journal("access "+kind, "%s %s", slug, state)
	return nil
}

// syncAccess brings the Linux user and its keys file in line with site.yaml.
func (a *App) syncAccess(ctx context.Context, s *registry.Site) error {
	open := s.Access.SFTP || s.Access.Shell
	if err := a.Users.AllowLogin(ctx, s.LinuxUser(), open); err != nil {
		return err
	}
	file := a.Layout.KeysFile(s.LinuxUser())
	if !open || len(s.Access.Keys) == 0 {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	content := registry.SystemMarker + " keys of site " + s.Slug + ", written by sitectl (sitectl access key)\n" +
		strings.Join(s.Access.Keys, "\n") + "\n"
	return writeFile(file, []byte(content), 0o644, 0, 0)
}

// SetSSHPassword gives the user of a site a new random password and returns it; it is shown once and not kept.
func (a *App) SetSSHPassword(ctx context.Context, slug string) (string, error) {
	ctx = ctxOrBackground(ctx)
	_, s, err := a.loadSite(slug)
	if err != nil {
		return "", err
	}
	password := NewPassword(sshPasswordLength)
	if err := a.Users.SetPassword(ctx, s.LinuxUser(), password); err != nil {
		return "", err
	}
	// a new password unlocks a user closed before: keep the login state of site.yaml
	if err := a.syncAccess(ctx, s); err != nil {
		return "", err
	}

	secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(slug))
	if err != nil {
		return "", err
	}
	secrets[registry.SecretSSHPasswordSet] = a.now().Format(time.DateOnly)
	if err := secrets.Save(a.Layout.SecretsFile(slug)); err != nil {
		return "", err
	}
	a.journal("access password", "%s", slug)
	return password, nil
}

// AddKey adds an SSH public key of a site user.
func (a *App) AddKey(ctx context.Context, slug, key string) error {
	ctx = ctxOrBackground(ctx)
	key = strings.Join(strings.Fields(strings.TrimSpace(key)), " ")
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return err
	}
	for _, k := range s.Access.Keys {
		if keyBody(k) == keyBody(key) {
			return fmt.Errorf("этот ключ уже есть у сайта %s", slug)
		}
	}
	s.Access.Keys = append(s.Access.Keys, key)
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return err
	}
	if err := a.syncAccess(ctx, s); err != nil {
		return err
	}
	a.journal("access key add", "%s %s", slug, keyComment(key))
	return nil
}

// RemoveKey removes a key of a site user, chosen by its number in the list (from 1) or by a part of its comment.
func (a *App) RemoveKey(ctx context.Context, slug, which string) error {
	ctx = ctxOrBackground(ctx)
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return err
	}

	index := -1
	if n, err := strconv.Atoi(which); err == nil {
		if n < 1 || n > len(s.Access.Keys) {
			return fmt.Errorf("у сайта %s %d ключей", slug, len(s.Access.Keys))
		}
		index = n - 1
	} else {
		for i, k := range s.Access.Keys {
			if which != "" && strings.Contains(keyComment(k), which) {
				if index >= 0 {
					return fmt.Errorf("под %q подходит несколько ключей, укажите номер (sitectl access show %s)", which, slug)
				}
				index = i
			}
		}
		if index < 0 {
			return fmt.Errorf("ключа %q у сайта %s нет", which, slug)
		}
	}

	removed := s.Access.Keys[index]
	s.Access.Keys = slices.Delete(s.Access.Keys, index, index+1)
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return err
	}
	if err := a.syncAccess(ctx, s); err != nil {
		return err
	}
	a.journal("access key remove", "%s %s", slug, keyComment(removed))
	return nil
}

// AccessInfo is the SSH access of a site.
type AccessInfo struct {
	User        string
	SFTP, Shell bool
	Keys        []string // comments of the keys, in order
	PasswordSet string   // date of the last password, "" when never set
}

// Access returns the SSH access of a site.
func (a *App) Access(slug string) (AccessInfo, error) {
	_, s, err := a.loadSite(slug)
	if err != nil {
		return AccessInfo{}, err
	}
	secrets, err := registry.LoadSecrets(a.Layout.SecretsFile(slug))
	if err != nil {
		return AccessInfo{}, err
	}
	info := AccessInfo{User: s.LinuxUser(), SFTP: s.Access.SFTP, Shell: s.Access.Shell, PasswordSet: secrets[registry.SecretSSHPasswordSet]}
	for _, k := range s.Access.Keys {
		info.Keys = append(info.Keys, keyComment(k))
	}
	return info, nil
}

func (a *App) loadSite(slug string) (*registry.Config, *registry.Site, error) {
	cfg, err := a.Config()
	if err != nil {
		return nil, nil, err
	}
	s, err := registry.LoadSite(a.Layout, cfg, slug)
	return cfg, s, err
}

// keyBody is the type and the key itself, without the comment.
func keyBody(key string) string {
	f := strings.Fields(key)
	if len(f) < 2 {
		return key
	}
	return f[0] + " " + f[1]
}

// keyComment is what names a key for people: its comment, or the end of the key.
func keyComment(key string) string {
	f := strings.Fields(key)
	if len(f) >= 3 {
		return strings.Join(f[2:], " ")
	}
	if len(f) == 2 && len(f[1]) > 12 {
		return f[0] + " …" + f[1][len(f[1])-12:]
	}
	return key
}

// Gate sessions.

// GateRequest is what sshd hands to "sitectl gate": who logged in and what they asked for.
type GateRequest struct {
	User string // Linux user (from SUDO_UID, never from the client)
	UID  int
	// Command is SSH_ORIGINAL_COMMAND: empty for a shell, the sftp subsystem, or a command.
	Command string
	TTY     bool
	Term    string
}

// GateSession is the docker command that opens the session inside the container of the site.
type GateSession struct {
	Slug string
	Kind string // sftp, shell, command
	Argv []string
}

var termRe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

// Gate decides what a site user gets: SFTP or a shell inside the container of their site, if site.yaml allows it.
// The result is a "docker exec" command the caller runs in place of itself.
func (a *App) Gate(ctx context.Context, req GateRequest) (GateSession, error) {
	ctx = ctxOrBackground(ctx)
	if req.UID == 0 || req.User == "" || req.User == "root" {
		return GateSession{}, errors.New("gate только для пользователей сайтов")
	}

	cfg, err := a.Config()
	if err != nil {
		return GateSession{}, err
	}
	s, err := a.siteOfUser(cfg, req.User)
	if err != nil {
		return GateSession{}, err
	}
	acc, err := a.Users.Lookup(req.User)
	if err != nil {
		return GateSession{}, err
	}
	if acc.UID != req.UID {
		return GateSession{}, fmt.Errorf("пользователь %s: uid %d, а не %d", req.User, acc.UID, req.UID)
	}

	kind := gateKind(req.Command)
	switch {
	case kind == AccessSFTP && !s.Access.SFTP:
		return GateSession{}, fmt.Errorf("SFTP для сайта %s выключен", s.Slug)
	case kind != AccessSFTP && !s.Access.Shell:
		return GateSession{}, fmt.Errorf("shell для сайта %s выключен, доступен только SFTP", s.Slug)
	case kind == AccessSFTP && s.Type == registry.TypeApp:
		return GateSession{}, fmt.Errorf("SFTP недоступен для сайта %s типа app", s.Slug)
	}

	st, err := a.Docker.Inspect(ctx, s.Slug)
	if err != nil {
		return GateSession{}, err
	}
	if !st.Running() {
		return GateSession{}, fmt.Errorf("сайт %s не запущен", s.Slug)
	}

	argv := []string{"docker", "exec", "-i"}
	if req.TTY && kind != AccessSFTP {
		argv = append(argv, "-t")
	}
	argv = append(argv, "-u", strconv.Itoa(acc.UID)+":"+strconv.Itoa(acc.GID), "-w", "/app", "-e", "HOME=/home/site")
	if req.Term != "" && termRe.MatchString(req.Term) {
		argv = append(argv, "-e", "TERM="+req.Term)
	}
	argv = append(argv, s.Slug)

	const anyShell = `if command -v bash >/dev/null 2>&1; then exec bash -l "$@"; else exec sh -l "$@"; fi`
	switch kind {
	case AccessSFTP:
		argv = append(argv, "/usr/local/bin/sitectl-sftp-server")
	case AccessShell:
		argv = append(argv, "sh", "-c", anyShell, "sh")
	default:
		// the command of the user is one argument of the shell inside the container; it never reaches the host
		argv = append(argv, "sh", "-c", anyShell, "sh", "-c", req.Command)
	}

	a.Actor = req.User + " via gate"
	a.journal("gate "+kind, "%s", s.Slug)
	return GateSession{Slug: s.Slug, Kind: kind, Argv: argv}, nil
}

// gateKind tells what the client asked for: the sftp subsystem, a shell, or a command.
func gateKind(command string) string {
	c := strings.TrimSpace(command)
	if c == "" {
		return AccessShell
	}
	first := strings.Fields(c)[0]
	if first == "internal-sftp" || strings.HasSuffix(first, "/sftp-server") || first == "sftp-server" {
		return AccessSFTP
	}
	return "command"
}

// siteOfUser finds the site whose Linux user this is.
func (a *App) siteOfUser(cfg *registry.Config, user string) (*registry.Site, error) {
	slugs, err := registry.ListSites(a.Layout)
	if err != nil {
		return nil, err
	}
	for _, slug := range slugs {
		s, err := registry.LoadSite(a.Layout, cfg, slug)
		if err == nil && s.LinuxUser() == user {
			return s, nil
		}
	}
	return nil, fmt.Errorf("пользователь %s не принадлежит ни одному сайту", user)
}

// ShellArgv is the docker command of an admin shell in the container of a site, as its user, in /app: always
// allowed for root, whatever the access settings of the site. With command it runs that instead of a shell.
func (a *App) ShellArgv(ctx context.Context, slug string, command []string, tty bool) ([]string, error) {
	ctx = ctxOrBackground(ctx)
	_, s, err := a.loadSite(slug)
	if err != nil {
		return nil, err
	}
	acc, err := a.Users.Lookup(s.LinuxUser())
	if err != nil {
		return nil, err
	}
	st, err := a.Docker.Inspect(ctx, slug)
	if err != nil {
		return nil, err
	}
	if !st.Running() {
		return nil, fmt.Errorf("сайт %s не запущен: sitectl site start %s", slug, slug)
	}
	argv := []string{"docker", "exec", "-i"}
	if tty {
		argv = append(argv, "-t")
	}
	argv = append(argv, "-u", strconv.Itoa(acc.UID)+":"+strconv.Itoa(acc.GID), "-w", "/app", "-e", "HOME=/home/site")
	if t := os.Getenv("TERM"); t != "" && termRe.MatchString(t) {
		argv = append(argv, "-e", "TERM="+t)
	}
	argv = append(argv, slug)
	if len(command) > 0 {
		argv = append(argv, command...)
	} else {
		argv = append(argv, "sh", "-c", `if command -v bash >/dev/null 2>&1; then exec bash -l; else exec sh -l; fi`)
	}
	a.journal("shell", "%s %s", slug, strings.Join(command, " "))
	return argv, nil
}
