package system

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/shestakov2103/sitectl/internal/run"
)

// Host prepares a Debian or Ubuntu server: packages, Docker, firewall, fail2ban, swap. Every step checks first and
// changes only what is missing, so "sitectl init" can be run again at any time.
type Host struct {
	R   run.Runner
	Out io.Writer
	// Root prefixes every file path; "" on a real server, a temporary folder in tests.
	Root string
	// Timezone of the server, e.g. Europe/Moscow.
	Timezone string
	// Only limits Prepare to these steps (StepNames); empty runs all.
	Only []string
	// AllowPorts are TCP ports opened besides SSH, 80 and 443 (config.yaml firewall.allow).
	AllowPorts []int
}

// StepNames are the steps of Prepare, in order, as "sitectl init --only" takes them.
var StepNames = []string{"packages", "docker", "docker-logs", "swap", "timezone", "firewall", "fail2ban", "ssh", "upgrades"}

// Marker is the first line of every file sitectl writes on the host; a file with it may be rewritten.
const Marker = "# sitectl:"

func (h *Host) say(format string, args ...any) {
	if h.Out != nil {
		fmt.Fprintf(h.Out, format+"\n", args...)
	}
}

func (h *Host) path(p string) string { return filepath.Join(h.Root, p) }

func (h *Host) run(ctx context.Context, name string, args ...string) (string, error) {
	return h.R.Run(ctx, run.Cmd{Name: name, Args: args, Env: []string{"DEBIAN_FRONTEND=noninteractive", "LC_ALL=C"}})
}

// systemd reports whether the host runs systemd (not the case in a container).
func (h *Host) systemd() bool {
	_, err := os.Stat(h.path("/run/systemd/system"))
	return err == nil
}

// Prepare runs all steps in order.
func (h *Host) Prepare(ctx context.Context) error {
	osInfo, err := h.OS()
	if err != nil {
		return err
	}
	h.say("Система: %s", osInfo.Pretty)

	steps := []struct {
		id, name string
		fn       func(context.Context) error
	}{
		{"packages", "пакеты", h.Packages},
		{"docker", "Docker", func(ctx context.Context) error { return h.Docker(ctx, osInfo) }},
		{"docker-logs", "логи Docker", h.DockerLogs},
		{"swap", "swap", h.Swap},
		{"timezone", "часовой пояс", h.SetTimezone},
		{"firewall", "firewall", h.Firewall},
		{"fail2ban", "fail2ban", h.Fail2ban},
		{"ssh", "SSH", h.SSHD},
		{"upgrades", "обновления безопасности", h.AutoUpgrades},
	}
	for _, id := range h.Only {
		if !slices.Contains(StepNames, id) {
			return fmt.Errorf("шага %q нет, есть: %s", id, strings.Join(StepNames, ", "))
		}
	}
	for _, s := range steps {
		if len(h.Only) > 0 && !slices.Contains(h.Only, s.id) {
			continue
		}
		if err := s.fn(ctx); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	return nil
}

// OSInfo is what /etc/os-release says.
type OSInfo struct {
	ID       string // debian, ubuntu
	Version  string // 13, 24.04
	Codename string // trixie, noble
	Pretty   string
}

// OS reads /etc/os-release and checks that the system is supported: Debian 12+, Ubuntu 24.04+.
func (h *Host) OS() (OSInfo, error) {
	data, err := os.ReadFile(h.path("/etc/os-release"))
	if err != nil {
		return OSInfo{}, fmt.Errorf("не удалось определить систему: %w", err)
	}
	vals := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok {
			vals[k] = strings.Trim(v, `"'`)
		}
	}
	info := OSInfo{ID: vals["ID"], Version: vals["VERSION_ID"], Codename: vals["VERSION_CODENAME"], Pretty: vals["PRETTY_NAME"]}

	major, _ := strconv.Atoi(strings.Split(info.Version, ".")[0])
	switch {
	case info.ID == "debian" && major >= 12:
	case info.ID == "ubuntu" && major >= 24:
	default:
		return info, fmt.Errorf("система %q не поддерживается: нужен Debian 12+ или Ubuntu 24.04+", info.Pretty)
	}
	if info.Codename == "" {
		return info, errors.New("в /etc/os-release нет VERSION_CODENAME")
	}
	return info, nil
}

// basePackages are installed by init: tools for Docker's repository, fail2ban, firewall, security updates.
var basePackages = []string{"ca-certificates", "curl", "sudo", "fail2ban", "nftables", "unattended-upgrades", "python3-systemd"}

// missingPackages returns the packages of the list that are not installed.
func (h *Host) missingPackages(ctx context.Context, pkgs []string) []string {
	var missing []string
	for _, p := range pkgs {
		out, err := h.run(ctx, "dpkg-query", "-W", "-f", "${Status}", p)
		if err != nil || !strings.Contains(out, "install ok installed") {
			missing = append(missing, p)
		}
	}
	return missing
}

func (h *Host) install(ctx context.Context, pkgs []string) error {
	if _, err := h.run(ctx, "apt-get", "update", "-q"); err != nil {
		return err
	}
	args := append([]string{"install", "-y", "-q", "--no-install-recommends"}, pkgs...)
	_, err := h.run(ctx, "apt-get", args...)
	return err
}

// Packages installs the base packages that are missing.
func (h *Host) Packages(ctx context.Context) error {
	missing := h.missingPackages(ctx, basePackages)
	if len(missing) == 0 {
		h.say("Пакеты: всё установлено.")
		return nil
	}
	h.say("Пакеты: установка %s ...", strings.Join(missing, " "))
	return h.install(ctx, missing)
}

var dockerPackages = []string{"docker-ce", "docker-ce-cli", "containerd.io", "docker-buildx-plugin", "docker-compose-plugin"}

// Docker installs Docker Engine and the compose plugin from the official Docker repository, unless docker with
// compose already works.
func (h *Host) Docker(ctx context.Context, osInfo OSInfo) error {
	if _, err := h.run(ctx, "docker", "compose", "version"); err == nil {
		h.say("Docker: установлен.")
		return nil
	}

	h.say("Docker: установка из репозитория Docker ...")
	keyrings := h.path("/etc/apt/keyrings")
	if err := os.MkdirAll(keyrings, 0o755); err != nil {
		return err
	}
	key := filepath.Join(keyrings, "docker.asc")
	if _, err := h.run(ctx, "curl", "-fsSL", "-o", key, "https://download.docker.com/linux/"+osInfo.ID+"/gpg"); err != nil {
		return err
	}
	if err := os.Chmod(key, 0o644); err != nil {
		return err
	}

	arch, err := h.run(ctx, "dpkg", "--print-architecture")
	if err != nil {
		return err
	}
	sources := fmt.Sprintf("%s Docker Engine, installed by sitectl init\n"+
		"Types: deb\nURIs: https://download.docker.com/linux/%s\nSuites: %s\nComponents: stable\n"+
		"Architectures: %s\nSigned-By: /etc/apt/keyrings/docker.asc\n",
		Marker, osInfo.ID, osInfo.Codename, strings.TrimSpace(arch))
	if err := writeFile(h.path("/etc/apt/sources.list.d/docker.sources"), sources, 0o644); err != nil {
		return err
	}

	if err := h.install(ctx, dockerPackages); err != nil {
		return err
	}
	if h.systemd() {
		if _, err := h.run(ctx, "systemctl", "enable", "--now", "docker"); err != nil {
			return err
		}
	}
	h.say("Docker: установлен.")
	return nil
}

// DockerLogs sets log rotation for all containers in /etc/docker/daemon.json: the "local" driver, 10 MB x 5 files.
// Other settings of the file are kept; a log driver chosen by hand is not changed.
func (h *Host) DockerLogs(ctx context.Context) error {
	file := h.path("/etc/docker/daemon.json")
	conf := map[string]any{}
	if data, err := os.ReadFile(file); err == nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &conf); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if driver, ok := conf["log-driver"]; ok && driver != "local" {
		h.say("Логи Docker: драйвер %v задан вручную, не меняю.", driver)
		return nil
	}
	want := map[string]any{"max-size": "10m", "max-file": "5"}
	if conf["log-driver"] == "local" && fmt.Sprint(conf["log-opts"]) == fmt.Sprint(want) {
		h.say("Логи Docker: ротация настроена.")
		return nil
	}

	conf["log-driver"] = "local"
	conf["log-opts"] = want
	data, err := json.MarshalIndent(conf, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile(file, string(data)+"\n", 0o644); err != nil {
		return err
	}
	h.say("Логи Docker: ротация 10 МБ x 5 файлов для новых контейнеров.")
	if h.systemd() {
		// running containers keep their logging; with restart: unless-stopped they come back by themselves
		_, err := h.run(ctx, "systemctl", "restart", "docker")
		return err
	}
	return nil
}

// Swap creates /swapfile of the size of the memory, at most 2 GB, when the server has no swap.
func (h *Host) Swap(ctx context.Context) error {
	out, err := h.run(ctx, "swapon", "--show", "--noheadings")
	if err != nil {
		h.say("Swap: не удалось проверить (%v), пропускаю.", firstLine(err))
		return nil
	}
	if strings.TrimSpace(out) != "" {
		h.say("Swap: есть.")
		return nil
	}

	size := MemTotal()
	if size <= 0 || size > 2<<30 {
		size = 2 << 30
	}
	mb := strconv.FormatInt(size>>20, 10)
	h.say("Swap: создаю /swapfile на %s МБ ...", mb)
	for _, cmd := range [][]string{
		{"fallocate", "-l", mb + "M", "/swapfile"},
		{"chmod", "600", "/swapfile"},
		{"mkswap", "/swapfile"},
		{"swapon", "/swapfile"},
	} {
		if _, err := h.run(ctx, cmd[0], cmd[1:]...); err != nil {
			return err
		}
	}
	return appendLine(h.path("/etc/fstab"), "/swapfile none swap sw 0 0")
}

// SetTimezone sets the time zone of the server.
func (h *Host) SetTimezone(ctx context.Context) error {
	if h.Timezone == "" || !h.systemd() {
		return nil
	}
	cur, err := h.run(ctx, "timedatectl", "show", "-p", "Timezone", "--value")
	if err == nil && strings.TrimSpace(cur) == h.Timezone {
		return nil
	}
	if _, err := h.run(ctx, "timedatectl", "set-timezone", h.Timezone); err != nil {
		return err
	}
	h.say("Часовой пояс: %s.", h.Timezone)
	return nil
}

// SSHPorts returns the ports sshd listens on (sshd -T), 22 when they can not be read.
func (h *Host) SSHPorts(ctx context.Context) []int {
	out, err := h.run(ctx, "sshd", "-T")
	if err != nil {
		return []int{22}
	}
	var ports []int
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && f[0] == "port" {
			if p, err := strconv.Atoi(f[1]); err == nil && !slices.Contains(ports, p) {
				ports = append(ports, p)
			}
		}
	}
	if len(ports) == 0 {
		return []int{22}
	}
	return ports
}

// verdictRe finds rules that accept, drop or reject: a file without them is the empty stock configuration.
var verdictRe = regexp.MustCompile(`\b(accept|drop|reject)\b`)

// Firewall writes /etc/nftables.conf: incoming connections only to SSH, 80 and 443. It keeps a firewall configured
// by hand. The file never flushes the whole ruleset, which would remove the rules of Docker; it replaces only its
// own table.
func (h *Host) Firewall(ctx context.Context) error {
	if out, err := h.run(ctx, "ufw", "status"); err == nil && strings.Contains(out, "Status: active") {
		h.say("Firewall: включён ufw, оставляю его. Нужны открытые 22, 80 и 443.")
		return nil
	}

	file := h.path("/etc/nftables.conf")
	if data, err := os.ReadFile(file); err == nil && !strings.HasPrefix(string(data), "#!/usr/sbin/nft -f\n"+Marker) {
		if verdictRe.Match(stripComments(data)) {
			h.say("Firewall: /etc/nftables.conf настроен вручную, оставляю его. Нужны открытые 22, 80 и 443.")
			return nil
		}
	}

	ssh := h.SSHPorts(ctx)
	h.warnClosedPorts(ctx, append(append([]int{80, 443}, ssh...), h.AllowPorts...))
	conf := nftablesConf(ssh, h.AllowPorts)
	if old, err := os.ReadFile(file); err == nil && string(old) == conf {
		h.say("Firewall: настроен.")
		return nil
	}

	// the new file is checked by nft before it replaces the old one; the service loads it at boot (enable --now: also
	// marks it active now, the file is the same)
	tmp := file + ".sitectl-new"
	if err := writeFile(tmp, conf, 0o755); err != nil {
		return err
	}
	if _, err := h.run(ctx, "nft", "-c", "-f", tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		return err
	}
	if _, err := h.run(ctx, "nft", "-f", "/etc/nftables.conf"); err != nil {
		return err
	}
	if h.systemd() {
		if _, err := h.run(ctx, "systemctl", "enable", "--now", "nftables"); err != nil {
			return err
		}
	}
	extra := ""
	if len(h.AllowPorts) > 0 {
		extra = ", " + joinInts(h.AllowPorts)
	}
	h.say("Firewall: открыты SSH (%s), 80, 443%s.", joinInts(ssh), extra)
	return nil
}

// warnClosedPorts names the services that listen on all addresses and that the firewall will close, so a monitoring
// agent of the hosting or the like does not go silent unnoticed. Ports published by Docker are not affected.
func (h *Host) warnClosedPorts(ctx context.Context, open []int) {
	out, err := h.run(ctx, "ss", "-ltnpH")
	if err != nil {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || strings.Contains(line, "docker-proxy") {
			continue
		}
		local := f[3]
		i := strings.LastIndex(local, ":")
		if i < 0 {
			continue
		}
		addr, port := local[:i], local[i+1:]
		if !(addr == "0.0.0.0" || addr == "*" || addr == "[::]") {
			continue // only on localhost: not reachable from outside anyway
		}
		p, err := strconv.Atoi(port)
		if err != nil || slices.Contains(open, p) {
			continue
		}
		who := ""
		if m := procRe.FindStringSubmatch(line); m != nil {
			who = " (" + m[1] + ")"
		}
		h.say("Firewall: порт %d%s слушает снаружи и будет закрыт. Если он нужен — firewall.allow: [%d] в /etc/sitectl/config.yaml и sitectl init.", p, who, p)
	}
}

var procRe = regexp.MustCompile(`users:\(\("([^"]+)"`)

func nftablesConf(sshPorts, allow []int) string {
	ports := joinInts(sshPorts) + ", 80, 443"
	if len(allow) > 0 {
		ports += ", " + joinInts(allow)
	}
	return "#!/usr/sbin/nft -f\n" + Marker + ` firewall of the server, written by sitectl init.
# Incoming: SSH, HTTP, HTTPS. Docker keeps its own tables; this file replaces only "inet sitectl" and never
# flushes the whole ruleset.

table inet sitectl
delete table inet sitectl

table inet sitectl {
	chain input {
		type filter hook input priority filter; policy drop;

		ct state established,related accept
		ct state invalid drop
		iif "lo" accept
		meta l4proto { icmp, ipv6-icmp } accept

		# containers talk to the host through Docker bridges
		iifname { "docker0", "br-*" } accept

		tcp dport { ` + ports + ` } accept
	}
}
`
}

// Fail2ban bans addresses that guess SSH passwords; the jail reads the systemd journal (Debian 12+ has no
// auth.log).
func (h *Host) Fail2ban(ctx context.Context) error {
	conf := Marker + ` SSH jail, written by sitectl init
[sshd]
enabled = true
backend = systemd
maxretry = 5
findtime = 10m
bantime = 1h
banaction = nftables-multiport
`
	file := h.path("/etc/fail2ban/jail.d/sitectl.conf")
	if old, err := os.ReadFile(file); err == nil && string(old) == conf {
		h.say("fail2ban: настроен.")
		return nil
	}
	if err := writeFile(file, conf, 0o644); err != nil {
		return err
	}
	if _, err := h.run(ctx, "fail2ban-client", "--test"); err != nil {
		_ = os.Remove(file)
		return err
	}
	if h.systemd() {
		if _, err := h.run(ctx, "systemctl", "enable", "fail2ban"); err != nil {
			return err
		}
		if _, err := h.run(ctx, "systemctl", "restart", "fail2ban"); err != nil {
			return err
		}
	}
	h.say("fail2ban: SSH, 5 попыток за 10 минут — бан на час.")
	return nil
}

// AutoUpgrades turns on daily security updates (unattended-upgrades).
func (h *Host) AutoUpgrades(_ context.Context) error {
	conf := "// " + strings.TrimPrefix(Marker, "# ") + ` daily security updates, written by sitectl init
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
`
	file := h.path("/etc/apt/apt.conf.d/20auto-upgrades")
	if old, err := os.ReadFile(file); err == nil && string(old) == conf {
		return nil
	}
	if err := writeFile(file, conf, 0o644); err != nil {
		return err
	}
	h.say("Обновления безопасности: каждый день.")
	return nil
}

func writeFile(path, content string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// appendLine adds a line to a file unless it is there.
func appendLine(path, line string) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		data = append(data, '\n')
	}
	return writeFile(path, string(data)+line+"\n", 0o644)
}

func stripComments(data []byte) []byte {
	var out bytes.Buffer
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		out.WriteString(line + "\n")
	}
	return out.Bytes()
}

func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}

func firstLine(err error) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}
