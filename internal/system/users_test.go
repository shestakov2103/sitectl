package system

import (
	"context"
	"errors"
	"os/user"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/run"
)

func TestLinuxUsersCreate(t *testing.T) {
	f := &run.Fake{}
	u := &LinuxUsers{R: f}
	// the user does not exist on the test machine, Lookup after useradd fails: only the commands are checked
	_, _ = u.Create(context.Background(), "stimtest", "/srv/sites/stimtest")

	want := []string{
		"groupadd --force --system sitectl-users",
		"useradd --system --user-group --no-create-home --home-dir /srv/sites/stimtest --shell /usr/sbin/nologin --groups sitectl-users stimtest",
	}
	if strings.Join(f.Calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s", strings.Join(f.Calls, "\n"))
	}
}

func TestLinuxUsersCreateFails(t *testing.T) {
	f := (&run.Fake{}).Fail("useradd", "useradd: user 'stim' already exists")
	if _, err := (&LinuxUsers{R: f}).Create(context.Background(), "stim", "/srv/sites/stim"); err == nil {
		t.Error("a failed useradd must be an error")
	}
}

func TestLinuxUsersLookup(t *testing.T) {
	u := &LinuxUsers{R: &run.Fake{}}

	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	acc, err := u.Lookup(me.Username)
	if err != nil || acc.Name != me.Username || acc.UID < 0 {
		t.Errorf("lookup of the current user: %+v, %v", acc, err)
	}

	if _, err := u.Lookup("sitectl-no-such-user"); !errors.Is(err, ErrNoUser) {
		t.Errorf("missing user: %v", err)
	}
}

func TestLinuxUsersRemoveMissing(t *testing.T) {
	f := &run.Fake{}
	if err := (&LinuxUsers{R: f}).Remove(context.Background(), "sitectl-no-such-user"); err != nil || f.Ran("userdel") {
		t.Errorf("removing a missing user must do nothing: %v %v", err, f.Calls)
	}
}

func TestStaticUsers(t *testing.T) {
	u := &StaticUsers{UID: 1001, GID: 1002}
	if _, err := u.Lookup("stim"); !errors.Is(err, ErrNoUser) {
		t.Errorf("unknown: %v", err)
	}
	acc, err := u.Create(context.Background(), "stim", "/x")
	if err != nil || acc.UID != 1001 || acc.GID != 1002 {
		t.Errorf("create: %+v %v", acc, err)
	}
	_ = u.Remove(context.Background(), "stim")
	if _, err := u.Lookup("stim"); err == nil {
		t.Error("removed user is still there")
	}
}
