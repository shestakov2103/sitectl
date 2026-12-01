//go:build integration

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The container of a site runs as the owner of its files, without privileges and without a way to get them.
func TestContainerIsUnprivileged(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{"index.php": "<?php echo 1;"}}).start()

	uid := strconv.Itoa(os.Getuid())
	if got := strings.TrimSpace(s.mustExec("id", "-u")); got != uid {
		t.Errorf("uid = %s, want %s", got, uid)
	}

	status := s.mustExec("cat", "/proc/1/status")
	for _, want := range []string{"CapEff:\t0000000000000000", "CapPrm:\t0000000000000000", "CapBnd:\t0000000000000000", "NoNewPrivs:\t1"} {
		if !strings.Contains(status, want) {
			t.Errorf("/proc/1/status has no %q", want)
		}
	}

	// setuid binaries of the base image do not give root
	if out, err := s.exec("su", "-c", "id -u"); err == nil && strings.TrimSpace(out) == "0" {
		t.Error("su gave root inside the container")
	}

	inspect := mustDocker(t, "inspect", "-f", "{{.HostConfig.Memory}} {{.HostConfig.PidsLimit}} {{.HostConfig.Privileged}}", s.slug)
	if strings.TrimSpace(inspect) != strconv.Itoa(1<<30)+" 512 false" {
		t.Errorf("limits: %s", inspect)
	}

	// the docker socket is not there
	if _, err := s.exec("test", "-e", "/var/run/docker.sock"); err == nil {
		t.Error("the docker socket is in the container")
	}
}

// The user of the site has a name, a home and the tools for shell and deploys.
func TestUserAndTools(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{"index.php": "<?php echo 1;"}}).start()

	if got := strings.TrimSpace(s.mustExec("whoami")); got != s.slug {
		t.Errorf("whoami = %q, want the slug %q", got, s.slug)
	}
	if got := strings.TrimSpace(s.mustExec("sh", "-c", "echo $HOME; pwd")); got != "/home/site\n/app" {
		t.Errorf("home and workdir: %q", got)
	}
	for _, tool := range [][]string{
		{"composer", "--version"}, {"git", "--version"}, {"unzip", "-v"}, {"curl", "--version"},
		{"bash", "--version"}, {"supercronic", "-version"}, {"msmtp", "--version"},
		{"test", "-x", "/usr/local/bin/sitectl-sftp-server"},
	} {
		if out, err := s.exec(tool...); err != nil {
			t.Errorf("%v: %v\n%s", tool, err, out)
		}
	}

	// files created in the container belong to the owner of the site on the host
	s.mustExec("sh", "-c", "echo x > /app/created.txt && mkdir -p /home/site/.composer")
	info, err := os.Stat(s.file("created.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if owner := fileOwner(info); owner != os.Getuid() {
		t.Errorf("created.txt owner uid %d, want %d", owner, os.Getuid())
	}

	// composer writes into the home, not into /app/.config
	s.mustExec("composer", "config", "--global", "process-timeout", "600")
	if _, err := os.Stat(s.file(".config/composer")); err == nil {
		t.Error("composer wrote into /app/.config")
	}
}

// SFTP goes into the container: the sftp client talks to sftp-server started by docker exec, as sitectl gate does.
func TestSFTPIntoContainer(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("sftp"); err != nil {
		t.Skip("no sftp client")
	}
	s := newSite(t, siteOptions{files: map[string]string{"index.php": "<?php echo 1;", "readme.txt": "hello"}}).start()

	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "upload.php"), []byte(`<?php echo "uploaded";`), 0o644); err != nil {
		t.Fatal(err)
	}
	batch := filepath.Join(local, "batch")
	script := "cd /app\nls\nput " + filepath.Join(local, "upload.php") + " upload.php\nget readme.txt " + filepath.Join(local, "readme.txt") + "\n"
	if err := os.WriteFile(batch, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}

	server := "docker exec -i " + s.slug + " /usr/local/bin/sitectl-sftp-server"
	out, err := exec.Command("sftp", "-D", server, "-b", batch).CombinedOutput()
	if err != nil {
		t.Fatalf("sftp: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(local, "readme.txt")); string(got) != "hello" {
		t.Errorf("downloaded %q", got)
	}
	s.expect("/upload.php", 200, "uploaded")
}

// Traefik sends no traffic to a container that is not healthy: the container must become healthy quickly, also
// when the code of the site fails.
func TestContainerBecomesHealthy(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"php", "static"} {
		yaml := ""
		files := map[string]string{"index.php": `<?php http_response_code(500); throw new Exception("broken site");`}
		if kind == "static" {
			yaml = "type: static\n"
			files = map[string]string{"index.html": "x"}
		}
		s := newSite(t, siteOptions{yaml: yaml, files: files})
		if err := s.up(); err != nil {
			t.Fatal(err)
		}
		eventually(t, 15*time.Second, func() string {
			state := strings.TrimSpace(mustDocker(t, "inspect", "-f", "{{.State.Health.Status}}", s.slug))
			if state == "healthy" {
				return ""
			}
			return kind + " container is " + state + ", not healthy"
		})
	}
}
