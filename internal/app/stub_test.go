package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/registry"
)

func TestStubOfNewSite(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "example.com", Slug: "example"})
	f.add(t, AddOptions{Domain: "landing.example.com", Slug: "landing", Type: registry.TypeStatic})
	f.add(t, AddOptions{Domain: "api.example.com", Slug: "api", Type: registry.TypeApp,
		App: &registry.App{Image: "node:22-alpine", Port: 3000}})

	for _, slug := range []string{"example", "landing"} {
		page, err := os.ReadFile(filepath.Join(f.app.Layout.WWWDir(slug), "index.html"))
		if err != nil {
			t.Fatalf("%s: no page: %v", slug, err)
		}
		st, _ := os.Stat(filepath.Join(f.app.Layout.WWWDir(slug), "index.html"))
		if !strings.HasPrefix(string(page), stubMarker) || !strings.Contains(string(page), "<title>"+f.site(t, slug).Domains.Primary) ||
			!strings.Contains(string(page), "noindex") || st.Mode().Perm() != 0o644 {
			t.Errorf("%s page:\n%s", slug, page)
		}
		if !onlyStub(f.app.Layout.WWWDir(slug)) {
			t.Errorf("%s: the page is not recognized", slug)
		}
	}
	if entries, _ := os.ReadDir(f.app.Layout.WWWDir("api")); len(entries) != 0 {
		t.Error("an app site got a page: the application serves its own")
	}

	// a file of the site next to the page: the folder is not "only the page" any more
	_ = os.WriteFile(filepath.Join(f.app.Layout.WWWDir("example"), "index.php"), []byte("<?php"), 0o644)
	if onlyStub(f.app.Layout.WWWDir("example")) {
		t.Error("a folder with files of the site counted as empty")
	}
	// an index.html of the site itself is never taken for the page
	_ = os.WriteFile(filepath.Join(f.app.Layout.WWWDir("landing"), "index.html"), []byte("<h1>my site</h1>"), 0o644)
	if onlyStub(f.app.Layout.WWWDir("landing")) {
		t.Error("the index.html of the site counted as the page")
	}
}

func TestDeployReplacesStub(t *testing.T) {
	g := newGitFixture(t) // the fixture site "stim" got the page when it was added
	if !onlyStub(g.www) {
		t.Fatal("the new site has no page")
	}
	g.connect(t, repoHTTPS)
	res := g.deploy(t, DeployOptions{})
	if !res.First || g.read(t, "index.php") != "<?php echo 'v1';" {
		t.Errorf("deploy over the page: %+v", res)
	}
	if fileExists(filepath.Join(g.www, "index.html")) {
		t.Error("the page stayed after the clone")
	}
}
