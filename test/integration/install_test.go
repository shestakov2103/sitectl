//go:build integration

package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// releaseServer serves releases the way GitHub does: /latest redirects to /tag/<v>, files at /download/<v>/.
// The binary is a real sitectl for Linux built with that version.
func releaseServer(t *testing.T, version string, tamper bool) string {
	t.Helper()
	arch := strings.TrimSpace(mustDocker(t, "version", "-f", "{{.Server.Arch}}"))
	dir := t.TempDir()
	bin := filepath.Join(dir, "sitectl-linux-"+arch)
	build := exec.Command("go", "build", "-ldflags", "-X main.version="+version, "-o", bin, "../../cmd/sitectl")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	data, _ := os.ReadFile(bin)
	sum := sha256.Sum256(data)
	if tamper {
		sum[0] ^= 0xff
	}
	sums := hex.EncodeToString(sum[:]) + "  sitectl-linux-" + arch + "\n"

	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/tag/"+version, http.StatusFound)
	})
	mux.HandleFunc("/download/"+version+"/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(sums)) })
	mux.HandleFunc("/download/"+version+"/sitectl-linux-"+arch, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) })
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://host.docker.internal:" + strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

// install runs scripts/install.sh in a fresh container of image, as root unless user is given.
func install(t *testing.T, image, releases, user string, args ...string) (string, error) {
	t.Helper()
	script, _ := filepath.Abs("../../scripts/install.sh")
	run := []string{"run", "--rm", "--add-host", "host.docker.internal:host-gateway", "-e", "SITECTL_RELEASES=" + releases,
		"-v", script + ":/install.sh:ro", "--entrypoint", "sh"}
	if user != "" {
		run = append(run, "--user", user)
	}
	cmd := `sh /install.sh "$@" && /usr/local/bin/sitectl version && ls -l /usr/local/bin/`
	run = append(run, image, "-c", cmd, "sh")
	run = append(run, args...)
	return docker(run...)
}

func TestInstallScript(t *testing.T) {
	t.Parallel()
	debian := testConfig().PHPImage("8.4") // Debian 13 with curl, root by default

	releases := releaseServer(t, "v9.8.7", false)
	out, err := install(t, debian, releases, "")
	if err != nil || !strings.Contains(out, "sitectl v9.8.7") || !strings.Contains(out, "Дальше: sitectl init") {
		t.Fatalf("latest: %v\n%s", err, out)
	}
	if strings.Contains(out, "sitectl.new") {
		t.Errorf("a temporary file stayed:\n%s", out)
	}
	if out, err := install(t, debian, releases, "", "v9.8.7"); err != nil || !strings.Contains(out, "sitectl v9.8.7") {
		t.Errorf("a given version: %v\n%s", err, out)
	}
	if out, err := install(t, debian, releases, "", "v1.0.0"); err == nil || !strings.Contains(out, "нет релиза v1.0.0") {
		t.Errorf("a missing version: %v\n%s", err, out)
	}
	if out, err := install(t, debian, releases, "", "latest; rm -rf /"); err == nil || !strings.Contains(out, "нужен вид v1.2.3") {
		t.Errorf("a bad version: %v\n%s", err, out)
	}

	tampered := releaseServer(t, "v9.8.8", true)
	if out, err := install(t, debian, tampered, ""); err == nil || !strings.Contains(out, "контрольная сумма не совпала") ||
		strings.Contains(out, "Установлено") {
		t.Errorf("a tampered binary: %v\n%s", err, out)
	}

	// self-update on a real Linux: v9.8.7 from install.sh, then the newer v9.9.0
	newer := releaseServer(t, "v9.9.0", false)
	script, _ := filepath.Abs("../../scripts/install.sh")
	out, err = docker("run", "--rm", "--add-host", "host.docker.internal:host-gateway", "-v", script+":/install.sh:ro",
		"--entrypoint", "sh", debian, "-c",
		`SITECTL_RELEASES=$1 sh /install.sh >/dev/null && export SITECTL_RELEASES=$2 && sitectl self-update && sitectl version && sitectl self-update`,
		"sh", releases, newer)
	if err != nil || !strings.Contains(out, "v9.8.7 → v9.9.0") || !strings.Contains(out, "sitectl v9.9.0") ||
		!strings.Contains(out, "Установлена последняя версия: v9.9.0") {
		t.Errorf("self-update: %v\n%s", err, out)
	}

	if out, err := install(t, debian, releases, "1000"); err == nil || !strings.Contains(out, "от root") {
		t.Errorf("not root: %v\n%s", err, out)
	}
	if out, err := install(t, "alpine:3.22", releases, ""); err == nil || !strings.Contains(out, "поддерживаются Debian 12+") {
		t.Errorf("alpine: %v\n%s", err, out)
	}
}
