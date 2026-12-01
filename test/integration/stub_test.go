//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// TestStubPage: a new php or static site answers with its page right away, and the files of the site replace it.
func TestStubPage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newServer(t)
	id := randomSlug()

	php := "php-" + id + ".test"
	s, err := srv.app.AddSite(ctx, app.AddOptions{Domain: php, NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.expect(php, "/", 200, "Сайт работает и ждёт файлы")
	srv.expect(php, "/", 200, "<title>"+php)
	srv.write(s.Slug, "index.php", `<?php echo "the site itself";`)
	srv.expect(php, "/", 200, "the site itself")

	static := "static-" + id + ".test"
	st, err := srv.app.AddSite(ctx, app.AddOptions{Domain: static, NoWWW: true, Type: registry.TypeStatic})
	if err != nil {
		t.Fatal(err)
	}
	srv.expect(static, "/", 200, "Сайт работает и ждёт файлы")
	srv.write(st.Slug, "index.html", "<h1>static site</h1>")
	srv.expect(static, "/", 200, "static site")
}
