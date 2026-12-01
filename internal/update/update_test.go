package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// release serves a fake GitHub release page set: /latest redirects to the tag, /download/<v>/ has the files.
func release(t *testing.T, tag string, binary []byte, sums string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		if tag == "" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/tag/"+tag, http.StatusFound)
	})
	mux.HandleFunc("/download/"+tag+"/"+Asset(), func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(binary) })
	mux.HandleFunc("/download/"+tag+"/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(sums)) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SITECTL_RELEASES", srv.URL)
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestLatestAndDownload(t *testing.T) {
	bin := []byte("#!/bin/sh\necho new sitectl\n")
	release(t, "v1.2.0", bin, sum([]byte("other"))+"  sitectl-linux-other\n"+sum(bin)+"  "+Asset()+"\n")

	tag, err := Latest(context.Background())
	if err != nil || tag != "v1.2.0" {
		t.Fatalf("latest: %q %v", tag, err)
	}

	dir := t.TempDir()
	dest := filepath.Join(dir, "sitectl")
	if err := os.WriteFile(dest, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	tmp, err := Download(context.Background(), tag, dest)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(tmp) != dir {
		t.Errorf("the new file must be next to the old one for an atomic rename: %s", tmp)
	}
	if err := Replace(tmp, dest); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(dest)
	st, _ := os.Stat(dest)
	if string(data) != string(bin) || st.Mode().Perm() != 0o755 {
		t.Errorf("replaced: %q %o", data, st.Mode().Perm())
	}
}

func TestDownloadRefusesBadChecksum(t *testing.T) {
	bin := []byte("tampered")
	release(t, "v1.2.0", bin, sum([]byte("original"))+"  "+Asset()+"\n")
	dir := t.TempDir()
	dest := filepath.Join(dir, "sitectl")
	_ = os.WriteFile(dest, []byte("old"), 0o755)

	if _, err := Download(context.Background(), "v1.2.0", dest); err == nil || !strings.Contains(err.Error(), "не совпала") {
		t.Fatalf("a wrong checksum must stop: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("a temporary file stayed: %v", entries)
	}
	if data, _ := os.ReadFile(dest); string(data) != "old" {
		t.Error("the old binary was touched")
	}
}

func TestDownloadRefusals(t *testing.T) {
	release(t, "v1.2.0", []byte("x"), "")
	dest := filepath.Join(t.TempDir(), "sitectl")
	if _, err := Download(context.Background(), "v1.2.0", dest); err == nil || !strings.Contains(err.Error(), "нет "+Asset()) {
		t.Errorf("no checksum line: %v", err)
	}
	if _, err := Download(context.Background(), "../../etc", dest); err == nil {
		t.Error("a path as a version accepted")
	}
	if _, err := Download(context.Background(), "v9.9.9", dest); err == nil {
		t.Error("a missing release accepted")
	}
}

func TestNoReleases(t *testing.T) {
	release(t, "", nil, "")
	if _, err := Latest(context.Background()); err == nil {
		t.Error("no releases must be an error")
	}
}

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v1.2.0", "v1.1.9", true}, {"v1.10.0", "v1.9.0", true}, {"v1.2.0", "v1.2.0", false},
		{"v1.2.0", "dev", true}, {"dev", "v0.0.1", false}, {"v2.0.0-rc.1", "v1.9.9", true}, {"v1.0.0", "v1.0.1", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}
