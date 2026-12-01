package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/run"
)

var bg = context.Background()

func newHost(t *testing.T, f *run.Fake) *Host {
	t.Helper()
	return &Host{R: f, Root: t.TempDir(), Timezone: "Europe/Moscow"}
}

func (h *Host) write(t *testing.T, path, content string) {
	t.Helper()
	if err := writeFile(h.path(path), content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (h *Host) read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(h.path(path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const debian13 = `PRETTY_NAME="Debian GNU/Linux 13 (trixie)"
NAME="Debian GNU/Linux"
VERSION_ID="13"
VERSION_CODENAME=trixie
ID=debian
`

func TestOS(t *testing.T) {
	cases := map[string]bool{
		debian13: true,
		"ID=debian\nVERSION_ID=\"12\"\nVERSION_CODENAME=bookworm\n": true,
		"ID=ubuntu\nVERSION_ID=\"24.04\"\nVERSION_CODENAME=noble\n": true,
		"ID=debian\nVERSION_ID=\"11\"\nVERSION_CODENAME=bullseye\n": false,
		"ID=ubuntu\nVERSION_ID=\"22.04\"\nVERSION_CODENAME=jammy\n": false,
		"ID=centos\nVERSION_ID=\"9\"\nVERSION_CODENAME=stream\n":    false,
		"ID=debian\nVERSION_ID=\"13\"\n":                            false,
	}
	for content, ok := range cases {
		h := newHost(t, &run.Fake{})
		h.write(t, "/etc/os-release", content)
		info, err := h.OS()
		if (err == nil) != ok {
			t.Errorf("%q: %+v %v, want ok=%v", content, info, err, ok)
		}
	}

	h := newHost(t, &run.Fake{})
	h.write(t, "/etc/os-release", debian13)
	info, _ := h.OS()
	if info.ID != "debian" || info.Codename != "trixie" || info.Version != "13" {
		t.Errorf("parsed: %+v", info)
	}
	if _, err := newHost(t, &run.Fake{}).OS(); err == nil {
		t.Error("no os-release must be an error")
	}
}

func TestPackages(t *testing.T) {
	f := (&run.Fake{}).
		On("dpkg-query", "install ok installed", nil).
		Fail("dpkg-query -W -f ${Status} fail2ban", "dpkg-query: no packages found matching fail2ban").
		On("dpkg-query -W -f ${Status} nftables", "deinstall ok config-files", nil)
	if err := newHost(t, f).Packages(bg); err != nil {
		t.Fatal(err)
	}
	if !f.Ran("apt-get update") || !f.Ran("apt-get install -y -q --no-install-recommends fail2ban nftables") {
		t.Errorf("only the missing packages are installed: %v", f.Calls)
	}

	f = (&run.Fake{}).On("dpkg-query", "install ok installed", nil)
	if err := newHost(t, f).Packages(bg); err != nil || f.Ran("apt-get") {
		t.Errorf("nothing missing, nothing installed: %v %v", err, f.Calls)
	}
}

func TestDockerInstalled(t *testing.T) {
	f := (&run.Fake{}).On("docker compose version", "Docker Compose version v2.40.0", nil)
	if err := newHost(t, f).Docker(bg, OSInfo{ID: "debian", Codename: "trixie"}); err != nil || f.Ran("apt-get") {
		t.Errorf("an installed docker is kept: %v %v", err, f.Calls)
	}
}

func TestDockerInstall(t *testing.T) {
	f := (&run.Fake{}).
		Fail("docker compose version", "docker: command not found").
		On("dpkg --print-architecture", "arm64\n", nil)
	h := newHost(t, f)
	// curl writes the key; the fake does not, so the file is made here
	h.write(t, "/etc/apt/keyrings/docker.asc", "key")

	if err := h.Docker(bg, OSInfo{ID: "debian", Codename: "trixie"}); err != nil {
		t.Fatal(err)
	}
	if !f.Ran("curl -fsSL -o " + h.path("/etc/apt/keyrings/docker.asc") + " https://download.docker.com/linux/debian/gpg") {
		t.Errorf("key: %v", f.Calls)
	}
	sources := h.read(t, "/etc/apt/sources.list.d/docker.sources")
	for _, want := range []string{"URIs: https://download.docker.com/linux/debian", "Suites: trixie", "Architectures: arm64", "Signed-By: /etc/apt/keyrings/docker.asc"} {
		if !strings.Contains(sources, want) {
			t.Errorf("sources has no %q:\n%s", want, sources)
		}
	}
	if !f.Ran("apt-get install -y -q --no-install-recommends docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin") {
		t.Errorf("packages: %v", f.Calls)
	}
}

func TestDockerLogs(t *testing.T) {
	f := &run.Fake{}
	h := newHost(t, f)
	h.write(t, "/etc/docker/daemon.json", `{"registry-mirrors": ["https://mirror.example"]}`)

	if err := h.DockerLogs(bg); err != nil {
		t.Fatal(err)
	}
	conf := h.read(t, "/etc/docker/daemon.json")
	for _, want := range []string{`"log-driver": "local"`, `"max-size": "10m"`, `"max-file": "5"`, `"registry-mirrors"`} {
		if !strings.Contains(conf, want) {
			t.Errorf("daemon.json has no %s:\n%s", want, conf)
		}
	}

	// unchanged on the second run
	info1, _ := os.Stat(h.path("/etc/docker/daemon.json"))
	if err := h.DockerLogs(bg); err != nil {
		t.Fatal(err)
	}
	info2, _ := os.Stat(h.path("/etc/docker/daemon.json"))
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Error("daemon.json rewritten without changes")
	}

	// a driver chosen by hand is kept
	h.write(t, "/etc/docker/daemon.json", `{"log-driver": "journald"}`)
	if err := h.DockerLogs(bg); err != nil {
		t.Fatal(err)
	}
	if conf := h.read(t, "/etc/docker/daemon.json"); conf != `{"log-driver": "journald"}` {
		t.Errorf("hand-made driver changed: %s", conf)
	}

	h.write(t, "/etc/docker/daemon.json", `{broken`)
	if err := h.DockerLogs(bg); err == nil {
		t.Error("a broken daemon.json must be an error, not overwritten")
	}
}

func TestSwap(t *testing.T) {
	f := (&run.Fake{}).On("swapon --show", "/swapfile file 2G 0B -2\n", nil)
	if err := newHost(t, f).Swap(bg); err != nil || f.Ran("fallocate") {
		t.Errorf("existing swap is kept: %v %v", err, f.Calls)
	}

	f = (&run.Fake{}).On("swapon --show", "", nil)
	h := newHost(t, f)
	h.write(t, "/etc/fstab", "UUID=abc / ext4 defaults 0 1")
	if err := h.Swap(bg); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"fallocate -l", "chmod 600 /swapfile", "mkswap /swapfile", "swapon /swapfile"} {
		if !f.Ran(cmd) {
			t.Errorf("%s not run: %v", cmd, f.Calls)
		}
	}
	_ = h.Swap(bg) // fstab line not doubled
	fstab := h.read(t, "/etc/fstab")
	if strings.Count(fstab, "/swapfile none swap sw 0 0") != 1 || !strings.HasPrefix(fstab, "UUID=abc / ext4 defaults 0 1\n") {
		t.Errorf("fstab:\n%s", fstab)
	}
}

func TestFirewall(t *testing.T) {
	sshd := "port 22\nport 2222\npermitrootlogin prohibit-password\n"

	f := (&run.Fake{}).On("sshd -T", sshd, nil).Fail("ufw", "ufw: command not found")
	h := newHost(t, f)
	h.write(t, "/etc/nftables.conf", "#!/usr/sbin/nft -f\n\nflush ruleset\n\ntable inet filter {\n\tchain input {\n\t\ttype filter hook input priority filter;\n\t}\n}\n")

	if err := h.Firewall(bg); err != nil {
		t.Fatal(err)
	}
	conf := h.read(t, "/etc/nftables.conf")
	for _, want := range []string{"tcp dport { 22, 2222, 80, 443 } accept", "policy drop", "ct state established,related accept", `iif "lo" accept`, "delete table inet sitectl"} {
		if !strings.Contains(conf, want) {
			t.Errorf("nftables.conf has no %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "flush ruleset") {
		t.Error("flush ruleset would remove the rules of Docker")
	}
	if f.Index("nft -c -f") < 0 || f.Index("nft -c -f") > f.Index("nft -f /etc/nftables.conf") {
		t.Errorf("the file must be checked before it is loaded: %v", f.Calls)
	}
	if _, err := os.Stat(h.path("/etc/nftables.conf.sitectl-new")); err == nil {
		t.Error("temporary file left")
	}

	// second run: nothing changes
	f.Calls = nil
	if err := h.Firewall(bg); err != nil || f.Ran("nft") {
		t.Errorf("unchanged firewall reloaded: %v %v", err, f.Calls)
	}
}

func TestFirewallKeepsManualRules(t *testing.T) {
	manual := "#!/usr/sbin/nft -f\nflush ruleset\ntable inet filter {\n chain input {\n  type filter hook input priority 0; policy drop;\n  tcp dport 5355 accept\n }\n}\n"
	f := (&run.Fake{}).Fail("ufw", "not found")
	h := newHost(t, f)
	h.write(t, "/etc/nftables.conf", manual)
	if err := h.Firewall(bg); err != nil {
		t.Fatal(err)
	}
	if h.read(t, "/etc/nftables.conf") != manual || f.Ran("nft") {
		t.Error("a firewall made by hand must be kept")
	}

	f = (&run.Fake{}).On("ufw status", "Status: active\n", nil)
	h = newHost(t, f)
	if err := h.Firewall(bg); err != nil || f.Ran("nft") {
		t.Errorf("an active ufw must be kept: %v %v", err, f.Calls)
	}
}

func TestFirewallCheckFails(t *testing.T) {
	f := (&run.Fake{}).Fail("ufw", "not found").Fail("nft -c", "Error: syntax error")
	h := newHost(t, f)
	h.write(t, "/etc/nftables.conf", "#!/usr/sbin/nft -f\n")
	if err := h.Firewall(bg); err == nil {
		t.Fatal("a failed check must be an error")
	}
	if h.read(t, "/etc/nftables.conf") != "#!/usr/sbin/nft -f\n" || f.Ran("nft -f") {
		t.Error("a file that failed the check must not be installed or loaded")
	}
	if _, err := os.Stat(h.path("/etc/nftables.conf.sitectl-new")); err == nil {
		t.Error("temporary file left")
	}
}

func TestSSHPortsFallback(t *testing.T) {
	f := (&run.Fake{}).Fail("sshd -T", "sshd: no hostkeys available")
	if got := newHost(t, f).SSHPorts(bg); len(got) != 1 || got[0] != 22 {
		t.Errorf("fallback: %v", got)
	}
}

func TestFail2ban(t *testing.T) {
	f := &run.Fake{}
	h := newHost(t, f)
	if err := h.Fail2ban(bg); err != nil {
		t.Fatal(err)
	}
	conf := h.read(t, "/etc/fail2ban/jail.d/sitectl.conf")
	if !strings.Contains(conf, "[sshd]") || !strings.Contains(conf, "backend = systemd") {
		t.Errorf("jail:\n%s", conf)
	}

	f = (&run.Fake{}).Fail("fail2ban-client --test", "ERROR No section: 'sshd'")
	h = newHost(t, f)
	if err := h.Fail2ban(bg); err == nil {
		t.Fatal("a failed test must be an error")
	}
	if _, err := os.Stat(h.path("/etc/fail2ban/jail.d/sitectl.conf")); err == nil {
		t.Error("a jail that failed the test must be removed")
	}
}

func TestAutoUpgrades(t *testing.T) {
	h := newHost(t, &run.Fake{})
	if err := h.AutoUpgrades(bg); err != nil {
		t.Fatal(err)
	}
	if conf := h.read(t, "/etc/apt/apt.conf.d/20auto-upgrades"); !strings.Contains(conf, `APT::Periodic::Unattended-Upgrade "1";`) {
		t.Errorf("auto upgrades:\n%s", conf)
	}
}

func TestPrepareStopsOnUnsupportedOS(t *testing.T) {
	f := &run.Fake{}
	h := newHost(t, f)
	h.write(t, "/etc/os-release", "ID=centos\nVERSION_ID=\"9\"\nVERSION_CODENAME=x\n")
	if err := h.Prepare(bg); err == nil || len(f.Calls) != 0 {
		t.Errorf("unsupported OS: %v, calls %v", err, f.Calls)
	}
}

func TestPrepareAll(t *testing.T) {
	f := (&run.Fake{}).
		On("dpkg-query", "install ok installed", nil).
		On("docker compose version", "v2", nil).
		On("swapon --show", "/swapfile", nil).
		Fail("ufw", "not found")
	h := newHost(t, f)
	h.write(t, "/etc/os-release", debian13)
	if err := h.Prepare(bg); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"/etc/docker/daemon.json", "/etc/nftables.conf", "/etc/fail2ban/jail.d/sitectl.conf", "/etc/apt/apt.conf.d/20auto-upgrades"} {
		if _, err := os.Stat(filepath.Join(h.Root, file)); err != nil {
			t.Errorf("%s: %v", file, err)
		}
	}
}

func TestMemTotal(t *testing.T) {
	file := filepath.Join(t.TempDir(), "meminfo")
	if err := os.WriteFile(file, []byte("MemTotal:        2014908 kB\nMemFree:  100 kB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := memTotal(file); got != 2014908<<10 {
		t.Errorf("memTotal = %d", got)
	}
	if memTotal(filepath.Join(t.TempDir(), "missing")) != 0 {
		t.Error("missing file must give 0")
	}
}

func TestPrepareOnly(t *testing.T) {
	f := &run.Fake{}
	h := newHost(t, f)
	h.write(t, "/etc/os-release", debian13)
	h.Only = []string{"upgrades"}
	if err := h.Prepare(bg); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 0 {
		t.Errorf("only upgrades: no commands, got %v", f.Calls)
	}
	if _, err := os.Stat(h.path("/etc/apt/apt.conf.d/20auto-upgrades")); err != nil {
		t.Error("the chosen step did not run")
	}
	h.Only = []string{"nope"}
	if err := h.Prepare(bg); err == nil {
		t.Error("an unknown step must be an error")
	}
}

func TestFirewallAllowAndWarn(t *testing.T) {
	// ss of a fresh Timeweb server: sshd, the resolver on localhost, the monitoring agent of the hosting
	ss, err := os.ReadFile("testdata/ss-timeweb.txt")
	if err != nil {
		t.Fatal(err)
	}
	f := (&run.Fake{}).On("sshd -T", "port 22\n", nil).Fail("ufw", "not found").On("ss -ltnpH", string(ss), nil)
	h := newHost(t, f)
	var out strings.Builder
	h.Out = &out
	if err := h.Firewall(bg); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "порт 10050 (zabbix_agentd)") || strings.Contains(got, "порт 53") ||
		strings.Contains(got, "порт 22 ") {
		t.Errorf("warnings:\n%s", got)
	}

	h.AllowPorts = []int{10050}
	out.Reset()
	if err := h.Firewall(bg); err != nil {
		t.Fatal(err)
	}
	if conf := h.read(t, "/etc/nftables.conf"); !strings.Contains(conf, "tcp dport { 22, 80, 443, 10050 } accept") {
		t.Errorf("nftables.conf:\n%s", conf)
	}
	if got := out.String(); strings.Contains(got, "будет закрыт") || !strings.Contains(got, "443, 10050") {
		t.Errorf("output:\n%s", got)
	}
}
