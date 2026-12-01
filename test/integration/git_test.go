//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
)

// gitServer is a git host reached over SSH, like GitHub: a bare repository /srv/site.git of the user git, and a
// developer copy inside the same container that pushes to it.
type gitServer struct {
	t    *testing.T
	name string
	url  string
}

const gitServerSetup = `set -e
apk add --no-cache openssh git >/dev/null
ssh-keygen -A >/dev/null
adduser -D -s /bin/sh git
sed -i 's/^git:!/git:*/' /etc/shadow
install -d -o git -m 700 /home/git/.ssh
install -o git -m 600 /dev/null /home/git/.ssh/authorized_keys
install -d -o git /srv
su git -c 'git init --quiet --bare --initial-branch main /srv/site.git &&
	git clone --quiet /srv/site.git /home/git/dev 2>/dev/null &&
	cd /home/git/dev && git switch --quiet -c main &&
	git config user.name dev && git config user.email dev@example.ru'
echo ready
exec /usr/sbin/sshd -D -e`

func newGitServer(t *testing.T) *gitServer {
	t.Helper()
	g := &gitServer{t: t, name: "sitectl-git-" + randomSlug()}
	mustDocker(t, "run", "-d", "--name", g.name, "alpine:3.22", "sh", "-c", gitServerSetup)
	t.Cleanup(func() { _, _ = docker("rm", "-f", g.name) })

	eventually(t, 90*time.Second, func() string {
		logs, _ := docker("logs", g.name)
		if strings.Contains(logs, "Server listening") {
			return ""
		}
		return "git server not ready: " + tail(logs, 5)
	})
	ip := strings.TrimSpace(mustDocker(t, "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", g.name))
	g.url = "ssh://git@" + ip + "/srv/site.git"
	return g
}

// push writes files in the developer copy ("" removes one), commits and pushes; it returns the commit.
func (g *gitServer) push(files map[string]string, msg string) string {
	g.t.Helper()
	for name, content := range files {
		if content == "" {
			mustDocker(g.t, "exec", "-u", "git", "-w", "/home/git/dev", g.name, "rm", "-f", name)
			continue
		}
		cmd := exec.Command("docker", "exec", "-i", "-u", "git", "-w", "/home/git/dev", g.name,
			"sh", "-c", `mkdir -p "$(dirname "$1")" && cat > "$1"`, "sh", name)
		cmd.Stdin = strings.NewReader(content)
		if out, err := cmd.CombinedOutput(); err != nil {
			g.t.Fatalf("write %s: %v %s", name, err, out)
		}
	}
	return strings.TrimSpace(mustDocker(g.t, "exec", "-u", "git", "-w", "/home/git/dev", g.name, "sh", "-c",
		`git add -A && git commit --quiet -m "$1" && git push --quiet origin main 2>&1 && git rev-parse HEAD`, "sh", msg))
}

func (g *gitServer) allow(key string) {
	g.t.Helper()
	cmd := exec.Command("docker", "exec", "-i", "-u", "git", g.name, "sh", "-c", "cat >> /home/git/.ssh/authorized_keys")
	cmd.Stdin = strings.NewReader(key + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		g.t.Fatalf("authorized_keys: %v %s", err, out)
	}
}

// TestGitDeploy is the whole path of a site that lives in git: connect, the deploy key, the first clone, updates
// with new settings, changes made on the server, the deploy script, all through real git over SSH.
func TestGitDeploy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := newGitServer(t)
	srv := newServer(t)
	host := "git-" + randomSlug() + ".test"
	s, err := srv.app.AddSite(ctx, app.AddOptions{Domain: host, NoWWW: true})
	if err != nil {
		t.Fatal(err)
	}
	slug := s.Slug
	www := srv.app.Layout.WWWDir(slug)

	v1 := repo.push(map[string]string{
		"public/index.php": "<?php echo 'v1 ', PHP_VERSION;",
		".config/deploy": "#!/bin/sh\nset -e\necho \"user=$(id -un) from=$DEPLOY_FROM to=$DEPLOY_TO branch=$DEPLOY_BRANCH\"\n" +
			"php -r 'echo ini_get(\"memory_limit\"), PHP_EOL;' > deployed.txt\n",
	}, "v1")
	mustDocker(t, "exec", "-u", "git", repo.name, "chmod", "+x", "/home/git/dev/.config/deploy")
	repo.push(map[string]string{"README": "site"}, "exec bit")
	v1 = strings.TrimSpace(mustDocker(t, "exec", "-u", "git", "-w", "/home/git/dev", repo.name, "git", "rev-parse", "HEAD"))

	// 1. connect: the key is new, the git server does not know it yet
	info, err := srv.app.ConnectGit(ctx, slug, repo.url, "main")
	if err != nil {
		t.Fatal(err)
	}
	if info.Access == nil || !strings.Contains(info.Access.Error(), "Permission denied") {
		t.Fatalf("access before the key is added: %v", info.Access)
	}
	if _, err := srv.app.Deploy(ctx, slug, app.DeployOptions{}); err == nil {
		t.Fatal("deploy without access must fail")
	}
	if entries, _ := os.ReadDir(www); len(entries) != 0 {
		t.Fatalf("a failed clone left files: %v", entries)
	}

	repo.allow(info.PublicKey)
	if err := srv.app.CheckGit(ctx, slug); err != nil {
		t.Fatalf("access with the key: %v", err)
	}
	if known, _ := os.ReadFile(filepath.Join(srv.app.Layout.HomeDir(slug), ".ssh", "known_hosts")); len(known) == 0 {
		t.Error("the key of the git server is not remembered")
	}

	// 2. the first deploy: clone, webroot public/, the script as the site user
	res, err := srv.app.Deploy(ctx, slug, app.DeployOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.First || res.To != v1 || !res.Script {
		t.Errorf("first deploy: %+v", res)
	}
	srv.expect(host, "/", 200, "v1 8.4")
	srv.expect(host, "/.git/config", 404, "")
	srv.expect(host, "/.config/deploy", 404, "")
	log, _ := os.ReadFile(srv.app.Layout.DeployLogFile(slug))
	if !strings.Contains(string(log), "user="+slug+" from= to="+v1+" branch=main") {
		t.Errorf("deploy.log:\n%s", log)
	}
	if data, _ := os.ReadFile(filepath.Join(www, "deployed.txt")); strings.TrimSpace(string(data)) != "256M" {
		t.Errorf("deployed.txt: %q", data)
	}

	// 3. new code with new settings: php.ini and rules.caddy are applied by a restart
	v2 := repo.push(map[string]string{
		"public/index.php":    "<?php echo 'v2';",
		".config/php.ini":     "memory_limit = 300M\n",
		".config/rules.caddy": "header X-Deployed v2\n",
	}, "v2")
	res, err = srv.app.Deploy(ctx, slug, app.DeployOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.From != v1 || res.To != v2 || !res.Restarted {
		t.Errorf("update: %+v", res)
	}
	srv.expect(host, "/", 200, "v2")
	if _, _, h := srv.get(host, "/"); h.Get("X-Deployed") != "v2" {
		t.Errorf("rules.caddy not applied: %v", h)
	}
	if data, _ := os.ReadFile(filepath.Join(www, "deployed.txt")); strings.TrimSpace(string(data)) != "300M" {
		t.Errorf("the script did not run with the new php.ini: %q", data)
	}

	// 4. a broken rules.caddy: the code is updated, the site keeps running on the old settings
	repo.push(map[string]string{".config/rules.caddy": "this is not caddy {\n"}, "broken rules")
	if _, err := srv.app.Deploy(ctx, slug, app.DeployOptions{}); err == nil || !strings.Contains(err.Error(), "rules.caddy") {
		t.Errorf("broken rules must be reported: %v", err)
	}
	srv.expect(host, "/", 200, "v2")
	repo.push(map[string]string{".config/rules.caddy": "header X-Deployed v3\n"}, "fixed rules")
	if _, err := srv.app.Deploy(ctx, slug, app.DeployOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, func() string {
		if _, _, h := srv.get(host, "/"); h.Get("X-Deployed") != "v3" {
			return "X-Deployed: " + h.Get("X-Deployed")
		}
		return ""
	})

	// 5. a hotfix made on the server (as the site user, like over SFTP) stops the deploy
	mustDocker(t, "exec", slug, "sh", "-c", "echo \"<?php echo 'hotfix';\" > public/index.php")
	srv.expect(host, "/", 200, "hotfix")
	v4 := repo.push(map[string]string{"public/index.php": "<?php echo 'v4';"}, "v4")
	_, err = srv.app.Deploy(ctx, slug, app.DeployOptions{})
	var lc *app.LocalChangesError
	if !errors.As(err, &lc) || len(lc.Changes) != 1 || lc.Changes[0].Path != "public/index.php" {
		t.Fatalf("want the hotfix listed: %v", err)
	}
	srv.expect(host, "/", 200, "hotfix")

	res, err = srv.app.Deploy(ctx, slug, app.DeployOptions{StashBranch: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.To != v4 || res.Stashed == "" {
		t.Errorf("stash-branch: %+v", res)
	}
	srv.expect(host, "/", 200, "v4")
	kept := mustDocker(t, "exec", "-w", "/app", slug, "git", "show", res.Stashed+":public/index.php")
	if !strings.Contains(kept, "hotfix") {
		t.Errorf("the hotfix is not kept in %s: %q", res.Stashed, kept)
	}

	// 6. the shell of the site has the same git: the key is configured for the user
	if out := mustDocker(t, "exec", "-w", "/app", slug, "git", "config", "core.sshCommand"); !strings.Contains(out, "deploy_key") {
		t.Errorf("core.sshCommand: %q", out)
	}
	if out, err := docker("exec", slug, "ssh", "-V"); err != nil {
		t.Errorf("no ssh in the site image: %v %s", err, out)
	}
	st, err := srv.app.GitState(ctx, slug)
	if err != nil || !strings.HasPrefix(st.Commit, v4[:7]) || len(st.Changes) != 0 {
		t.Errorf("state: %+v %v", st, err)
	}

	// 7. disconnect keeps the site and its files
	if err := srv.app.DisconnectGit(slug); err != nil {
		t.Fatal(err)
	}
	srv.expect(host, "/", 200, "v4")
}
