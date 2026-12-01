package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/update"
)

func TestSelfUpdate(t *testing.T) {
	bin := []byte("new binary")
	h := sha256.Sum256(bin)
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/tag/v1.3.0", http.StatusFound) })
	mux.HandleFunc("/download/v1.3.0/"+update.Asset(), func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(bin) })
	mux.HandleFunc("/download/v1.3.0/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(hex.EncodeToString(h[:]) + "  " + update.Asset() + "\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("SITECTL_RELEASES", srv.URL)

	self := filepath.Join(t.TempDir(), "sitectl")
	_ = os.WriteFile(self, []byte("old binary"), 0o755)
	orig := selfPath
	selfPath = func() (string, error) { return self, nil }
	t.Cleanup(func() { selfPath = orig })

	newEnv(t)
	run := func(version string, args ...string) string {
		cmd := newRoot(version)
		var out strings.Builder
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return out.String()
	}
	if out := run("v1.3.0", "self-update"); !strings.Contains(out, "последняя версия") {
		t.Errorf("same version: %s", out)
	}
	if data, _ := os.ReadFile(self); string(data) != "old binary" {
		t.Error("the same version replaced the binary")
	}
	if out := run("v1.2.0", "self-update"); !strings.Contains(out, "v1.2.0 → v1.3.0") {
		t.Errorf("update: %s", out)
	}
	if data, _ := os.ReadFile(self); string(data) != "new binary" {
		t.Errorf("binary: %q", data)
	}
}

func TestImagesPull(t *testing.T) {
	e := newEnv(t)
	e.must("init")
	e.must("site", "add", "stim.ru", "--slug", "stim")
	pulled := map[string]bool{}
	e.sim.Hook = func(c run.Cmd) (string, error, bool) {
		switch {
		case c.Args[0] == "pull":
			pulled[c.Args[len(c.Args)-1]] = true
			return "", nil, true
		case c.Args[0] == "image" && c.Args[1] == "inspect":
			img := c.Args[len(c.Args)-1]
			// the PHP image gets a new build, the static one stays
			if strings.Contains(img, "sitectl-php") && pulled[img] {
				return "sha256:new\n", nil, true
			}
			return "sha256:old\n", nil, true
		}
		return "", nil, false
	}
	out := e.must("images", "pull")
	if !strings.Contains(out, "↑ ghcr.io/") || !strings.Contains(out, "[stim]") || !strings.Contains(out, "= ") ||
		!strings.Contains(out, "site apply --all") {
		t.Errorf("pull:\n%s", out)
	}
	for k := range pulled {
		delete(pulled, k) // another new build appears
	}
	before := len(e.sim.Calls)
	out = e.must("images", "pull", "--apply")
	applied := false
	for _, c := range e.sim.Calls[before:] {
		applied = applied || strings.Contains(c, "compose -f "+e.layout().ComposeFile("stim")+" up")
	}
	if !applied || strings.Contains(out, "site apply --all") {
		t.Errorf("--apply did not recreate the site:\n%s", out)
	}
}
