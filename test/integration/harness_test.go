//go:build integration

// Package integration runs real containers: the sitectl images, started from the compose.yaml that sitectl
// generates, behind a real Traefik. It needs Docker and the test images:
//
//	make images-test
//	go test -tags integration ./test/integration
//
// Every test works in its own temporary folder, Docker network and compose project, and removes them.
package integration

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/project"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/render"
)

// testRegistry is the prefix of the locally built test images (make images-test).
const testRegistry = "sitectl-test"

func testConfig() *registry.Config {
	cfg := registry.DefaultConfig()
	cfg.Images.Registry = testRegistry
	cfg.PHP.Versions = []string{"8.4"}
	cfg.PHP.Default = "8.4"
	return cfg
}

func TestMain(m *testing.M) {
	cfg := testConfig()
	for _, image := range []string{cfg.PHPImage("8.4"), cfg.StaticImage()} {
		if err := exec.Command("docker", "image", "inspect", image).Run(); err != nil {
			fmt.Fprintf(os.Stderr, "no test image %s: make images-test\n", image)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

// docker runs a docker command and returns its combined output.
func docker(args ...string) (string, error) {
	cmd := exec.Command("docker", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

func mustDocker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := docker(args...)
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func randomSlug() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "it" + hex.EncodeToString(b)
}

// site is one site of a test: its folders, its files and its running container.
type site struct {
	t       *testing.T
	cfg     *registry.Config
	layout  registry.Layout
	site    *registry.Site
	slug    string
	compose string
}

// siteOptions describe a site of a test.
type siteOptions struct {
	// yaml is site.yaml without version and slug; "{{slug}}" is replaced. Without "domains:" the site gets
	// <slug>.test.
	yaml string
	// files are written into www before the start, path -> content.
	files map[string]string
	// cfg is the server config, testConfig() when nil.
	cfg *registry.Config
	// smtpPassword is the password of the SMTP of the site or the server.
	smtpPassword string
	// dbPassword is passed when database.env is on.
	dbPassword string
}

// newSite prepares a site: folders, files, msmtprc, network, compose.yaml. It does not start it.
func newSite(t *testing.T, opt siteOptions) *site {
	t.Helper()

	slug := randomSlug()
	body := strings.ReplaceAll(opt.yaml, "{{slug}}", slug)
	if !strings.Contains(body, "domains:") {
		body = "domains: {primary: " + slug + ".test}\n" + body
	}
	body = "version: 1\nslug: " + slug + "\n" + body

	cfg := opt.cfg
	if cfg == nil {
		cfg = testConfig()
	}
	s, err := registry.ParseSite([]byte(body), cfg)
	if err != nil {
		t.Fatalf("site.yaml:\n%s\n%v", body, err)
	}

	// a folder Docker Desktop shares on macOS and that is short enough for sockets
	root, err := os.MkdirTemp("", "sitectl-it-")
	if err != nil {
		t.Fatal(err)
	}
	l := registry.LayoutAt(root)

	for _, dir := range []string{l.WWWDir(slug), l.HomeDir(slug)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range opt.files {
		file := filepath.Join(l.WWWDir(slug), name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if s.Type == registry.TypePHP {
		rc, err := render.Msmtprc(render.MailInput{Site: s, Config: cfg, SitePassword: opt.smtpPassword, ServerPassword: opt.smtpPassword})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(l.MsmtpFile(slug), rc, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	data, err := render.Compose(render.SiteInput{
		Site:       s,
		Config:     cfg,
		Layout:     l,
		UID:        os.Getuid(),
		GID:        os.Getgid(),
		Webroot:    project.Webroot(l.WWWDir(slug), s.Webroot),
		DBPassword: opt.dbPassword,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.ComposeFile(slug), data, 0o600); err != nil {
		t.Fatal(err)
	}

	mustDocker(t, "network", "create", naming.Network(slug))

	st := &site{t: t, cfg: cfg, layout: l, site: s, slug: slug, compose: l.ComposeFile(slug)}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("logs of %s (end):\n%s", slug, tail(st.logs(), 40))
		}
		_, _ = docker("compose", "-f", st.compose, "down", "--remove-orphans", "--timeout", "2")
		_, _ = docker("network", "rm", naming.Network(slug))
		_ = os.RemoveAll(root)
	})
	return st
}

// up starts the container with docker compose, as sitectl does.
func (s *site) up() error {
	out, err := docker("compose", "-f", s.compose, "up", "-d", "--quiet-pull")
	if err != nil {
		return fmt.Errorf("%v\n%s", err, out)
	}
	return nil
}

// start starts the site and waits until it answers HTTP.
func (s *site) start() *site {
	s.t.Helper()
	if err := s.up(); err != nil {
		s.t.Fatal(err)
	}
	s.waitHTTP()
	return s
}

func (s *site) waitHTTP() {
	s.t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		if code, _ := s.request("GET", "/", nil); code != 0 {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	s.t.Fatalf("%s does not answer on :%d", s.slug, s.site.Port())
}

// exec runs a command in the container as its user.
func (s *site) exec(args ...string) (string, error) {
	return docker(append([]string{"exec", s.slug}, args...)...)
}

func (s *site) mustExec(args ...string) string {
	s.t.Helper()
	out, err := s.exec(args...)
	if err != nil {
		s.t.Fatalf("exec %v: %v\n%s", args, err, out)
	}
	return out
}

// request makes an HTTP request to the site from inside its container; code 0 means no answer.
func (s *site) request(method, path string, headers map[string]string) (int, string) {
	args := []string{"exec", s.slug, "curl", "-s", "-X", method, "-o", "-", "-w", "\n%{http_code}", "--max-time", "10"}
	for k, v := range headers {
		args = append(args, "-H", k+": "+v)
	}
	args = append(args, "http://127.0.0.1:"+strconv.Itoa(s.site.Port())+path)

	out, _ := docker(args...)
	i := strings.LastIndex(out, "\n")
	if i < 0 {
		return 0, out
	}
	code, err := strconv.Atoi(strings.TrimSpace(out[i+1:]))
	if err != nil {
		return 0, out
	}
	return code, out[:i]
}

func (s *site) get(path string) (int, string) {
	return s.request("GET", path, nil)
}

// expect checks the status code and that the body contains want.
func (s *site) expect(path string, code int, want string) {
	s.t.Helper()
	got, body := s.get(path)
	if got != code || !strings.Contains(body, want) {
		s.t.Errorf("GET %s = %d %q, want %d containing %q", path, got, short(body), code, want)
	}
}

func (s *site) logs() string {
	out, _ := docker("logs", s.slug)
	return out
}

func (s *site) file(name string) string {
	return filepath.Join(s.layout.WWWDir(s.slug), name)
}

func (s *site) writeFile(name, content string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.file(name)), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(s.file(name), []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// eventually retries check until it returns "" or the time is over; the last message is the failure.
func eventually(t *testing.T, timeout time.Duration, check func() string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	msg := ""
	for time.Now().Before(deadline) {
		if msg = check(); msg == "" {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal(msg)
}

func short(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

// tail returns the last n lines of s.
func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
