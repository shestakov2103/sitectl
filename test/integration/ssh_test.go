//go:build integration

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
)

// sshBox is a Debian host with a real sshd, sudo and sitectl: what a server is for a site user. It reads the
// sites of a test server (mounted at the real paths) and reaches their containers through the Docker socket.
type sshBox struct {
	t    *testing.T
	name string
	port string
	key  string // private key of the site user, on this machine
	dir  string
}

func newSSHBox(t *testing.T, srv *server) *sshBox {
	t.Helper()
	for _, tool := range []string{"ssh", "sftp", "ssh-keygen"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}

	arch := strings.TrimSpace(mustDocker(t, "version", "-f", "{{.Server.Arch}}"))
	dir := t.TempDir()
	bin := filepath.Join(dir, "sitectl")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/sitectl")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	b := &sshBox{t: t, name: randomSlug() + "-ssh", dir: dir}
	l := srv.app.Layout
	mustDocker(t, "run", "-d", "--name", b.name, "-p", "127.0.0.1::22",
		"-v", "/var/run/docker.sock:/var/run/docker.sock",
		"-v", l.SitesDir+":/srv/sites",
		"-v", l.EtcDir+":/etc/sitectl",
		debianImage, "sleep", "infinity")
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := docker("exec", b.name, "sh", "-c", "tail -20 /var/log/sitectl.log; tail -30 /tmp/sshd.log")
			t.Logf("ssh box:\n%s", out)
		}
		_, _ = docker("rm", "-f", b.name)
	})
	mustDocker(t, "cp", bin, b.name+":/usr/local/bin/sitectl")

	b.root("apt-get update -q >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends " +
		"openssh-server sudo docker-cli >/dev/null")
	// root has a key: this is where sitectl used to close the password of root; the login of root is never touched
	b.root("mkdir -p /root/.ssh && echo 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIvanIvanIvanIvanIvanIvanIvanIvanIvanIvan admin@mac' > /root/.ssh/authorized_keys")
	rootLogin := `sshd -T -C user=root,host=client,addr=203.0.113.5 | grep -E '^(permitrootlogin|passwordauthentication|pubkeyauthentication) '`
	b.root("mkdir -p /run/sshd")
	before := b.root(rootLogin)
	out := b.root("sitectl init --skip-stack --only ssh")
	if !strings.Contains(out, "вход root и остальных не менялся") {
		t.Errorf("init output:\n%s", out)
	}
	if after := b.root(rootLogin); after != before {
		t.Errorf("init changed the login of root:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	b.root("mkdir -p /run/sshd && /usr/sbin/sshd -E /tmp/sshd.log")

	port := strings.TrimSpace(mustDocker(t, "port", b.name, "22/tcp"))
	b.port = port[strings.LastIndex(port, ":")+1:]

	b.key = filepath.Join(dir, "id_ed25519")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "ivan@laptop", "-f", b.key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v %s", err, out)
	}
	mustDocker(t, "cp", b.key+".pub", b.name+":/tmp/ivan.pub")
	return b
}

// root runs a shell command as root in the box.
func (b *sshBox) root(script string) string {
	b.t.Helper()
	out, err := docker("exec", b.name, "sh", "-c", script)
	if err != nil {
		b.t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return out
}

// user creates the Linux user of a site in the box, as "site add" does on a server, with the uid and gid the
// container of the site runs as.
func (b *sshBox) user(slug string) {
	b.t.Helper()
	// the user owns the files of the test, so it gets the uid and gid of this machine; the box may have no group
	// with that gid (a CI runner: 1001), it is made first
	gid := strconv.Itoa(os.Getgid())
	b.root("groupadd --force --system sitectl-users && { getent group " + gid + " >/dev/null || groupadd --gid " + gid +
		" " + slug + "; } && useradd --system --no-create-home --home-dir /srv/sites/" + slug +
		" --uid " + strconv.Itoa(os.Getuid()) + " --gid " + gid + " --shell /usr/sbin/nologin --groups sitectl-users " + slug)
}

func (b *sshBox) sshArgs(user string, extra ...string) []string {
	args := []string{"-p", b.port, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR", "-o", "ConnectTimeout=10"}
	args = append(args, extra...)
	return append(args, user+"@127.0.0.1")
}

// ssh runs a command over SSH with the key.
func (b *sshBox) ssh(user, command string, extra ...string) (string, error) {
	args := b.sshArgs(user, append([]string{"-i", b.key, "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes"}, extra...)...)
	out, err := exec.Command("ssh", append(args, command)...).CombinedOutput()
	return string(out), err
}

// forward asks sshd for a forwarding channel to target (ssh -W) and returns what came back within a few seconds.
func (b *sshBox) forward(user, target string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	args := b.sshArgs(user, "-i", b.key, "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", "-o", "LogLevel=INFO", "-W", target)
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Stdin = strings.NewReader("")
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// sshPassword runs a command over SSH logging in with a password (through SSH_ASKPASS, no key).
func (b *sshBox) sshPassword(user, password, command string) (string, error) {
	askpass := filepath.Join(b.dir, "askpass-"+user)
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\necho '"+password+"'\n"), 0o700); err != nil {
		b.t.Fatal(err)
	}
	args := b.sshArgs(user, "-o", "PubkeyAuthentication=no", "-o", "PreferredAuthentications=password",
		"-o", "NumberOfPasswordPrompts=1")
	cmd := exec.Command("ssh", append(args, command)...)
	cmd.Env = append(os.Environ(), "SSH_ASKPASS="+askpass, "SSH_ASKPASS_REQUIRE=force", "DISPLAY=:0")
	cmd.Stdin = nil
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// sftp runs an sftp batch with the key.
func (b *sshBox) sftp(user, batch string) (string, error) {
	file := filepath.Join(b.dir, "batch")
	if err := os.WriteFile(file, []byte(batch), 0o600); err != nil {
		b.t.Fatal(err)
	}
	args := []string{"-P", b.port, "-i", b.key, "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR", "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", "-b", file, user + "@127.0.0.1"}
	out, err := exec.Command("sftp", args...).CombinedOutput()
	return string(out), err
}

func TestSSHIntoSiteContainer(t *testing.T) {
	if testing.Short() {
		t.Skip("installs packages")
	}
	t.Parallel()
	srv := newServer(t)
	ctx := context.Background()

	site, err := srv.app.AddSite(ctx, app.AddOptions{Domain: randomSlug() + ".test", NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	slug := site.Slug
	srv.write(slug, "index.php", `<?php echo "hello";`)

	box := newSSHBox(t, srv)
	box.user(slug)

	// nothing is open before access is turned on
	box.root("sitectl access key add " + slug + " /tmp/ivan.pub")
	if out, err := box.ssh(slug, "id"); err == nil {
		t.Fatalf("login before access is on: %s", out)
	}

	box.root("sitectl access sftp on " + slug)

	// SFTP: the files of the site, uploads work and belong to the site user
	local := filepath.Join(box.dir, "upload.php")
	if err := os.WriteFile(local, []byte(`<?php echo "uploaded over sftp";`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := box.sftp(slug, "pwd\nls\nput "+local+" upload.php\nget index.php "+filepath.Join(box.dir, "index.php")+"\n")
	if err != nil {
		t.Fatalf("sftp: %v\n%s", err, out)
	}
	if !strings.Contains(out, "/app") || !strings.Contains(out, "index.php") {
		t.Errorf("sftp must start in the files of the site:\n%s", out)
	}
	if got, _ := os.ReadFile(filepath.Join(box.dir, "index.php")); string(got) != `<?php echo "hello";` {
		t.Errorf("downloaded %q", got)
	}
	if code, body := siteGet(t, slug, "/upload.php"); code != "200" || body != "uploaded over sftp" {
		t.Errorf("uploaded file: %s %q", code, body)
	}

	// the shell is off: SFTP only
	if out, err := box.ssh(slug, "id"); err == nil || !strings.Contains(out, "shell для сайта") {
		t.Errorf("shell must be refused with a reason: %v %s", err, out)
	}

	box.root("sitectl access shell on " + slug)
	out, err = box.ssh(slug, `id -u; pwd; whoami; php -r 'echo PHP_VERSION, "\n";'; test -e /var/run/docker.sock && echo SOCKET; ls /srv 2>&1 | head -1`)
	if err != nil {
		t.Fatalf("ssh command: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 4 || lines[0] != strconv.Itoa(os.Getuid()) || lines[1] != "/app" || lines[2] != slug || !strings.HasPrefix(lines[3], "8.4.") {
		t.Errorf("the session must be inside the site container as its user:\n%s", out)
	}
	if strings.Contains(out, "SOCKET") || strings.Contains(out, "sites") {
		t.Errorf("the host is visible from the session:\n%s", out)
	}

	// the command of the user stays inside the container, quotes and all
	if out, err := box.ssh(slug, `echo "a b"; echo '$HOME'; echo $HOME`); err != nil || out != "a b\n$HOME\n/home/site\n" {
		t.Errorf("quoting: %v %q", err, out)
	}

	// no tunnels through the server: -W opens a forwarding channel at once (ForceCommand does not apply to it);
	// allowed, the banner of the sshd of the box comes back; refused after login, ssh says "stdio forwarding failed"
	if out := box.forward(slug, "127.0.0.1:22"); strings.Contains(out, "SSH-2.0") || !strings.Contains(out, "stdio forwarding failed") {
		t.Errorf("port forwarding must be refused:\n%s", out)
	}

	// a password, set once
	pwOut := box.root("sitectl access password " + slug)
	password := ""
	for _, line := range strings.Split(pwOut, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "Пароль" {
			password = f[1]
		}
	}
	if len(password) != 20 {
		t.Fatalf("password output:\n%s", pwOut)
	}
	if out, err := box.sshPassword(slug, password, "whoami"); err != nil || strings.TrimSpace(out) != slug {
		t.Errorf("password login: %v %q", err, out)
	}
	if out, err := box.sshPassword(slug, password+"x", "whoami"); err == nil {
		t.Errorf("a wrong password logged in: %s", out)
	}

	// everything off: neither the key nor the password works
	box.root("sitectl access sftp off " + slug + " && sitectl access shell off " + slug)
	if out, err := box.ssh(slug, "id"); err == nil {
		t.Errorf("key login after access off: %s", out)
	}
	if out, err := box.sshPassword(slug, password, "id"); err == nil {
		t.Errorf("password login after access off: %s", out)
	}

	// an ordinary user of the server is not affected by the rules for sites
	box.root("useradd -m -s /bin/sh admin && echo 'admin:Admin-Pass-123' | chpasswd")
	if out, err := box.sshPassword("admin", "Admin-Pass-123", "hostname; id -un"); err != nil || !strings.Contains(out, "admin") {
		t.Errorf("an ordinary user must keep a normal login: %v %q", err, out)
	}

	// the journal of the server names the site user and what they did
	if log := box.root("cat /var/log/sitectl.log"); !strings.Contains(log, slug+" via gate gate sftp") || !strings.Contains(log, slug+" via gate gate command") {
		t.Errorf("journal:\n%s", log)
	}
}

func siteGet(t *testing.T, slug, path string) (string, string) {
	t.Helper()
	var code, body string
	eventually(t, 10*time.Second, func() string {
		out, _ := docker("exec", slug, "curl", "-s", "-w", "\n%{http_code}", "http://127.0.0.1:8080"+path)
		i := strings.LastIndex(out, "\n")
		if i < 0 {
			return "no answer"
		}
		code, body = out[i+1:], out[:i]
		return ""
	})
	return code, body
}
