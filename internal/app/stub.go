package app

import (
	"html"
	"os"
	"path/filepath"
	"strings"

	"github.com/shestakov2103/sitectl/internal/i18n"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/system"
)

// The page a new site shows until its files are uploaded: the site answers, so the domain, the certificate and the
// container are visibly fine. It is only written into an empty folder and goes away by itself on the first git deploy.
const (
	stubFile   = "index.html"
	stubMarker = "<!-- sitectl:stub -->"
)

// writeStub puts the page into www/ of a new php or static site, if the folder is empty.
func (a *App) writeStub(s *registry.Site, acc system.Account) error {
	if s.Type == registry.TypeApp {
		return nil // the application serves its own pages
	}
	www := a.Layout.WWWDir(s.Slug)
	if entries, err := os.ReadDir(www); err != nil || len(entries) > 0 {
		return err
	}
	page := stubMarker + "\n" + i18n.T("app.stub.page", html.EscapeString(s.Domains.Primary))
	return writeFile(filepath.Join(www, stubFile), []byte(page), 0o644, acc.UID, acc.GID)
}

// onlyStub reports whether the folder holds nothing but the page of a new site.
func onlyStub(www string) bool {
	entries, err := os.ReadDir(www)
	if err != nil || len(entries) != 1 || entries[0].Name() != stubFile {
		return false
	}
	data, err := os.ReadFile(filepath.Join(www, stubFile))
	return err == nil && strings.HasPrefix(string(data), stubMarker)
}
