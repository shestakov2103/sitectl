// Package system changes the host: Linux users of sites, packages, firewall, sshd, swap. Everything goes through
// a run.Runner, so the commands are checked in tests without root.
package system

import (
	"context"
	"errors"
	"fmt"
	"os/user"
	"strconv"
	"strings"

	"github.com/shestakov2103/sitectl/internal/run"
)

// UsersGroup is the group of all site users; sshd sends its members into the container of their site.
const UsersGroup = "sitectl-users"

// Account is a Linux user of a site.
type Account struct {
	Name string
	UID  int
	GID  int
}

// ErrNoUser means there is no such Linux user.
var ErrNoUser = errors.New("пользователя нет")

// Users manages the Linux users of sites.
type Users interface {
	Lookup(name string) (Account, error)
	// Create adds a system user without login and without a created home, member of UsersGroup.
	Create(ctx context.Context, name, home string) (Account, error)
	Remove(ctx context.Context, name string) error
	// AllowLogin opens SSH for the user (a shell sshd can run the ForceCommand with) or closes it (no shell,
	// password locked).
	AllowLogin(ctx context.Context, name string, allow bool) error
	// SetPassword sets the password of the user; it goes through stdin, never the command line.
	SetPassword(ctx context.Context, name, password string) error
	// Member reports whether the user is in UsersGroup: only members are sent into containers by sshd.
	Member(name string) (bool, error)
	// Adopt makes an existing user (made by the old "site" script) a site user: member of UsersGroup, login
	// closed until access is turned on.
	Adopt(ctx context.Context, name string) error
}

// Login shells of site users: sshd runs "sudo sitectl gate" through it; without access there is no shell at all.
const (
	ShellOpen   = "/bin/sh"
	ShellClosed = "/usr/sbin/nologin"
)

// LinuxUsers is Users on a real server (useradd, userdel).
type LinuxUsers struct {
	R run.Runner
}

func (u *LinuxUsers) Lookup(name string) (Account, error) {
	usr, err := user.Lookup(name)
	if err != nil {
		var unknown user.UnknownUserError
		if errors.As(err, &unknown) {
			return Account{}, fmt.Errorf("%s: %w", name, ErrNoUser)
		}
		return Account{}, err
	}
	uid, err1 := strconv.Atoi(usr.Uid)
	gid, err2 := strconv.Atoi(usr.Gid)
	if err1 != nil || err2 != nil {
		return Account{}, fmt.Errorf("пользователь %s: uid %q, gid %q", name, usr.Uid, usr.Gid)
	}
	return Account{Name: name, UID: uid, GID: gid}, nil
}

func (u *LinuxUsers) Create(ctx context.Context, name, home string) (Account, error) {
	if _, err := u.R.Run(ctx, run.Cmd{Name: "groupadd", Args: []string{"--force", "--system", UsersGroup}}); err != nil {
		return Account{}, err
	}
	// a system user: no password (locked), no shell, its own group; the home is the folder of the site, sitectl
	// creates it with the right owners itself
	_, err := u.R.Run(ctx, run.Cmd{Name: "useradd", Args: []string{
		"--system", "--user-group", "--no-create-home",
		"--home-dir", home,
		"--shell", "/usr/sbin/nologin",
		"--groups", UsersGroup,
		name,
	}})
	if err != nil {
		return Account{}, err
	}
	return u.Lookup(name)
}

func (u *LinuxUsers) Remove(ctx context.Context, name string) error {
	if _, err := u.Lookup(name); errors.Is(err, ErrNoUser) {
		return nil
	}
	// the files are removed by sitectl with the folder of the site; userdel also removes the user group
	_, err := u.R.Run(ctx, run.Cmd{Name: "userdel", Args: []string{name}})
	return err
}

func (u *LinuxUsers) AllowLogin(ctx context.Context, name string, allow bool) error {
	args := []string{"--shell", ShellClosed, "--lock", name}
	if allow {
		args = []string{"--shell", ShellOpen, name}
	}
	_, err := u.R.Run(ctx, run.Cmd{Name: "usermod", Args: args})
	return err
}

func (u *LinuxUsers) SetPassword(ctx context.Context, name, password string) error {
	if strings.ContainsAny(name+password, ":\n\r") {
		return fmt.Errorf("пароль или имя содержат недопустимые символы")
	}
	_, err := u.R.Run(ctx, run.Cmd{Name: "chpasswd", Stdin: strings.NewReader(name + ":" + password + "\n")})
	return err
}

func (u *LinuxUsers) Member(name string) (bool, error) {
	usr, err := user.Lookup(name)
	if err != nil {
		return false, err
	}
	grp, err := user.LookupGroup(UsersGroup)
	if err != nil {
		var unknown user.UnknownGroupError
		if errors.As(err, &unknown) {
			return false, nil
		}
		return false, err
	}
	ids, err := usr.GroupIds()
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if id == grp.Gid {
			return true, nil
		}
	}
	return false, nil
}

func (u *LinuxUsers) Adopt(ctx context.Context, name string) error {
	if _, err := u.R.Run(ctx, run.Cmd{Name: "groupadd", Args: []string{"--force", "--system", UsersGroup}}); err != nil {
		return err
	}
	_, err := u.R.Run(ctx, run.Cmd{Name: "usermod", Args: []string{"--append", "--groups", UsersGroup,
		"--shell", ShellClosed, "--lock", name}})
	return err
}

// StaticUsers maps every user to one uid and gid; it creates nothing. For tests and for trying sitectl on a
// machine where it can not add users.
type StaticUsers struct {
	UID, GID int
	Known    map[string]bool
	// Login and Passwords record AllowLogin and SetPassword, for tests.
	Login     map[string]bool
	Passwords map[string]string
	// Outsiders exist but are not in UsersGroup (users of the old script before Adopt).
	Outsiders map[string]bool
}

func (u *StaticUsers) Member(name string) (bool, error) {
	if _, err := u.Lookup(name); err != nil {
		return false, err
	}
	return !u.Outsiders[name], nil
}

func (u *StaticUsers) Adopt(_ context.Context, name string) error {
	if _, err := u.Lookup(name); err != nil {
		return err
	}
	delete(u.Outsiders, name)
	return nil
}

func (u *StaticUsers) Lookup(name string) (Account, error) {
	if !u.Known[name] {
		return Account{}, fmt.Errorf("%s: %w", name, ErrNoUser)
	}
	return Account{Name: name, UID: u.UID, GID: u.GID}, nil
}

func (u *StaticUsers) Create(_ context.Context, name, _ string) (Account, error) {
	if u.Known == nil {
		u.Known = map[string]bool{}
	}
	u.Known[name] = true
	return u.Lookup(name)
}

func (u *StaticUsers) Remove(_ context.Context, name string) error {
	delete(u.Known, name)
	return nil
}

func (u *StaticUsers) AllowLogin(_ context.Context, name string, allow bool) error {
	if u.Login == nil {
		u.Login = map[string]bool{}
	}
	u.Login[name] = allow
	return nil
}

func (u *StaticUsers) SetPassword(_ context.Context, name, password string) error {
	if u.Passwords == nil {
		u.Passwords = map[string]string{}
	}
	u.Passwords[name] = password
	return nil
}
