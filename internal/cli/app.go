package cli

import (
	"errors"
	"io"
	"os"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/system"
)

// newApp builds the app for this machine. Tests replace it with one on a simulated docker.
var newApp = func(out io.Writer) (*app.App, error) {
	l := layout()
	a := &app.App{Layout: l, Docker: docker.New(), Out: out}

	if os.Getenv(rootEnv) != "" {
		// trying sitectl out under another root: no Linux users are made, every site runs as the current user
		a.Users = experimentUsers(l)
		return a, nil
	}
	if os.Geteuid() != 0 {
		return nil, errors.New("sitectl меняет сервер, запустите его от root: sudo sitectl ...")
	}
	a.Users = &system.LinuxUsers{R: run.Exec{}}
	return a, nil
}

// experimentUsers knows the users of the sites that already exist under SITECTL_ROOT.
func experimentUsers(l registry.Layout) *system.StaticUsers {
	u := &system.StaticUsers{UID: os.Getuid(), GID: os.Getgid(), Known: map[string]bool{}}
	cfg, err := registry.LoadConfig(l)
	if err != nil {
		return u
	}
	slugs, _ := registry.ListSites(l)
	for _, slug := range slugs {
		if s, err := registry.LoadSite(l, cfg, slug); err == nil {
			u.Known[s.LinuxUser()] = true
		}
	}
	return u
}
