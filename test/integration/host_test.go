//go:build integration

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const debianImage = "debian:13"

// TestHostInitInDebian runs "sitectl init" (the system part) as root in a clean Debian 13 container: real apt,
// the Docker repository, nft and fail2ban checks. There is no systemd in a container, so services are not started;
// the container has only NET_ADMIN (for nft in its own network namespace), it can not change the machine.
func TestHostInitInDebian(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads packages")
	}
	t.Parallel()

	arch := strings.TrimSpace(mustDocker(t, "version", "-f", "{{.Server.Arch}}"))
	bin := filepath.Join(t.TempDir(), "sitectl")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/sitectl")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	name := randomSlug() + "-debian"
	mustDocker(t, "run", "-d", "--name", name, "--cap-add", "NET_ADMIN", debianImage, "sleep", "infinity")
	t.Cleanup(func() { _, _ = docker("rm", "-f", name) })
	mustDocker(t, "cp", bin, name+":/usr/local/bin/sitectl")

	sh := func(script string) (string, error) { return docker("exec", name, "sh", "-c", script) }
	mustSh := func(script string) string {
		t.Helper()
		out, err := sh(script)
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return out
	}

	// an SSH server on a second port: the firewall must keep it open
	mustSh("apt-get update -q >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends openssh-server >/dev/null" +
		" && echo 'Port 22' > /etc/ssh/sshd_config.d/ports.conf && echo 'Port 2222' >> /etc/ssh/sshd_config.d/ports.conf")
	// a hand-made daemon.json setting must survive
	mustSh(`mkdir -p /etc/docker && echo '{"registry-mirrors": ["https://mirror.example"]}' > /etc/docker/daemon.json`)

	out, err := sh("sitectl init --skip-stack 2>&1")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	t.Log(out)
	for _, want := range []string{"Debian GNU/Linux 13", "Docker: установлен", "Firewall: открыты SSH (22, 2222), 80, 443", "fail2ban: SSH"} {
		if !strings.Contains(out, want) {
			t.Errorf("init output has no %q", want)
		}
	}

	// packages and Docker from its repository
	for _, pkg := range []string{"fail2ban", "nftables", "unattended-upgrades", "docker-ce", "docker-compose-plugin"} {
		if out, err := sh("dpkg-query -W -f '${Status}' " + pkg); err != nil || !strings.Contains(out, "install ok installed") {
			t.Errorf("package %s: %s %v", pkg, out, err)
		}
	}
	if out := mustSh("cat /etc/apt/sources.list.d/docker.sources"); !strings.Contains(out, "Suites: trixie") || !strings.Contains(out, "Architectures: "+arch) {
		t.Errorf("docker.sources:\n%s", out)
	}
	mustSh("docker compose version")

	// the firewall is loaded into nft: only its own table, SSH ports from sshd
	rules := mustSh("nft list table inet sitectl")
	for _, want := range []string{"policy drop", "22, 80, 443, 2222", "ct state established,related accept"} {
		if !strings.Contains(rules, want) {
			t.Errorf("nft has no %q:\n%s", want, rules)
		}
	}
	// loading the file again works and does not duplicate the table
	mustSh("nft -f /etc/nftables.conf && nft -f /etc/nftables.conf")
	if n := strings.Count(mustSh("nft list tables"), "inet sitectl"); n != 1 {
		t.Errorf("table inet sitectl %d times", n)
	}

	if out := mustSh("cat /etc/docker/daemon.json"); !strings.Contains(out, `"log-driver": "local"`) || !strings.Contains(out, "registry-mirrors") {
		t.Errorf("daemon.json:\n%s", out)
	}
	mustSh("fail2ban-client --test >/dev/null")
	mustSh("grep -q 'Unattended-Upgrade \"1\"' /etc/apt/apt.conf.d/20auto-upgrades")

	// a second run changes nothing
	again, err := sh("sitectl init --skip-stack 2>&1")
	if err != nil {
		t.Fatalf("second init: %v\n%s", err, again)
	}
	for _, want := range []string{"Пакеты: всё установлено", "Docker: установлен", "Логи Docker: ротация настроена", "Firewall: настроен", "fail2ban: настроен"} {
		if !strings.Contains(again, want) {
			t.Errorf("second init has no %q:\n%s", want, again)
		}
	}
	if strings.Contains(again, "установка") {
		t.Errorf("second init installed something:\n%s", again)
	}
}
