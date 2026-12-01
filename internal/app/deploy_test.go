package app

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
)

// The addresses the sites of these tests use; the hook below sends both to a local bare repository.
const (
	repoSSH   = "git@github.com:owner/stim.git"
	repoHTTPS = "https://github.com/owner/stim.git"
)

// gitFixture is a site with a repository: a bare "remote", a developer copy that pushes to it, and docker
// commands that run the real git and the real deploy script on the folders of the site.
type gitFixture struct {
	*fixture
	remote, dev string
	www, home   string
}

func newGitFixture(t *testing.T) *gitFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	g := &gitFixture{
		fixture: f,
		remote:  filepath.Join(t.TempDir(), "stim.git"),
		dev:     filepath.Join(t.TempDir(), "dev"),
		www:     f.app.Layout.WWWDir("stim"),
		home:    f.app.Layout.HomeDir("stim"),
	}
	hostGit(t, "", "init", "--quiet", "--bare", "--initial-branch", "main", g.remote)
	hostGit(t, "", "clone", "--quiet", g.remote, g.dev)
	hostGit(t, g.dev, "switch", "--quiet", "-c", "main")
	g.commit(t, map[string]string{"index.php": "<?php echo 'v1';"}, "v1")

	f.sim.Hook = g.hook
	return g
}

// hostGit runs git on the host for the test itself (the developer side).
func hostGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=dev", "-c", "user.email=dev@example.ru"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// commit writes files in the developer copy ("" removes one), commits and pushes them.
func (g *gitFixture) commit(t *testing.T, files map[string]string, msg string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(g.dev, name)
		if content == "" {
			_ = os.Remove(path)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hostGit(t, g.dev, "add", "-A")
	hostGit(t, g.dev, "commit", "--quiet", "-m", msg)
	hostGit(t, g.dev, "push", "--quiet", "origin", "main")
	return strings.TrimSpace(hostGit(t, g.dev, "rev-parse", "HEAD"))
}

// hook answers the git container and "docker exec" of the deploy script with the real programs on the host,
// in the folders the command mounts.
func (g *gitFixture) hook(c run.Cmd) (string, error, bool) {
	a := c.Args
	env := map[string]string{}
	for i := 0; i < len(a)-1; i++ {
		if a[i] == "-e" {
			k, v, _ := strings.Cut(a[i+1], "=")
			env[k] = v
		}
	}

	var cmd *exec.Cmd
	switch {
	case a[0] == "run" && env["GIT_SSH_COMMAND"] != "":
		// the git container: everything after the image is "git <args>"
		i := len(a) - 1
		for a[i] != "git" {
			i--
		}
		if a[i-1] != g.cfg.PHPImage(g.cfg.PHP.Default) {
			return "", errors.New("git runs in another image: " + a[i-1]), true
		}
		if !contains(a, g.www+":/app") || !contains(a, g.home+":/home/site") || !contains(a, "--cap-drop") ||
			!contains(a, "1001:1001") {
			return "", errors.New("git container without the site user and mounts: " + strings.Join(a, " ")), true
		}
		cmd = exec.Command("git", a[i+1:]...)
		cmd.Env = append(os.Environ(), "HOME="+g.home, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
			"GIT_CONFIG_COUNT=2",
			"GIT_CONFIG_KEY_0=url."+g.remote+".insteadOf", "GIT_CONFIG_VALUE_0="+repoSSH,
			"GIT_CONFIG_KEY_1=url."+g.remote+".insteadOf", "GIT_CONFIG_VALUE_1="+repoHTTPS)

	case a[0] == "exec" && a[len(a)-3] == "sh" && a[len(a)-2] == "-c":
		if !contains(a, "1001:1001") || !contains(a, "/app") {
			return "", errors.New("deploy script not as the site user in /app"), true
		}
		cmd = exec.Command("sh", "-c", a[len(a)-1])
		cmd.Env = append(os.Environ(), "DEPLOY_FROM="+env["DEPLOY_FROM"], "DEPLOY_TO="+env["DEPLOY_TO"],
			"DEPLOY_BRANCH="+env["DEPLOY_BRANCH"])

	default:
		return "", nil, false
	}

	cmd.Dir = g.www
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if c.Stdout != nil {
		cmd.Stdout = c.Stdout
	}
	if err := cmd.Run(); err != nil {
		return stdout.String(), &run.Error{Cmd: "docker " + a[0], Err: err, Output: stderr.String() + stdout.String()}, true
	}
	return stdout.String(), nil, true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (g *gitFixture) connect(t *testing.T, url string) GitInfo {
	t.Helper()
	info, err := g.app.ConnectGit(ctx, "stim", url, "main")
	if err != nil {
		t.Fatal(err)
	}
	if info.Access != nil {
		t.Fatalf("no access: %v", info.Access)
	}
	return info
}

func (g *gitFixture) deploy(t *testing.T, opt DeployOptions) DeployResult {
	t.Helper()
	res, err := g.app.Deploy(ctx, "stim", opt)
	if err != nil {
		t.Fatalf("deploy: %v\n%s", err, g.out)
	}
	return res
}

func (g *gitFixture) read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(g.www, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (g *gitFixture) write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(g.www, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (g *gitFixture) siteGit(t *testing.T, args ...string) string {
	t.Helper()
	return hostGit(t, g.www, args...)
}

func TestConnectGitSSH(t *testing.T) {
	g := newGitFixture(t)
	info := g.connect(t, repoSSH)

	if !strings.HasPrefix(info.PublicKey, "ssh-ed25519 ") || !strings.HasSuffix(info.PublicKey, " sitectl-stim") {
		t.Errorf("public key: %q", info.PublicKey)
	}
	key := g.app.Layout.DeployKeyFile("stim")
	for path, mode := range map[string]os.FileMode{key: 0o600, key + ".pub": 0o644, filepath.Dir(key): 0o700} {
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: %v, mode %o, want %o", path, err, st.Mode().Perm(), mode)
		}
	}
	s, _ := registry.LoadSite(g.app.Layout, g.cfg, "stim")
	if s.Git == nil || s.Git.URL != repoSSH || s.Git.Branch != "main" {
		t.Errorf("site.yaml git: %+v", s.Git)
	}

	// connecting again keeps the key: it is already added to the repository
	again := g.connect(t, repoSSH)
	if again.PublicKey != info.PublicKey || g.app.DeployKey("stim") != info.PublicKey {
		t.Error("the deploy key changed on reconnect")
	}
	g.journalHas(t, "git connect: stim "+repoSSH+" main")

	if err := g.app.DisconnectGit("stim"); err != nil {
		t.Fatal(err)
	}
	s, _ = registry.LoadSite(g.app.Layout, g.cfg, "stim")
	if s.Git != nil || fileExists(key) || fileExists(key+".pub") {
		t.Error("disconnect left the repository or the key")
	}
	if err := g.app.DisconnectGit("stim"); err == nil {
		t.Error("disconnect without a repository must fail")
	}
}

func TestConnectGitHTTPSHasNoKey(t *testing.T) {
	g := newGitFixture(t)
	info := g.connect(t, repoHTTPS)
	if info.PublicKey != "" || fileExists(g.app.Layout.DeployKeyFile("stim")) {
		t.Error("an HTTPS repository needs no deploy key")
	}
}

func TestConnectGitRefusals(t *testing.T) {
	g := newGitFixture(t)
	for _, c := range []struct{ url, branch string }{
		{"/srv/sites/other/www", "main"},
		{"ext::sh -c id", "main"},
		{"https://user:token@github.com/o/r.git", "main"},
		{repoSSH, "--upload-pack=id"},
		{repoSSH, "a..b"},
	} {
		if _, err := g.app.ConnectGit(ctx, "stim", c.url, c.branch); err == nil {
			t.Errorf("%s %s accepted", c.url, c.branch)
		}
	}
	s, _ := registry.LoadSite(g.app.Layout, g.cfg, "stim")
	if s.Git != nil || g.sim.Ran("docker run --rm --cap-drop") {
		t.Error("a refused address was saved or used")
	}
}

func TestConnectGitNoBranch(t *testing.T) {
	g := newGitFixture(t)
	info, err := g.app.ConnectGit(ctx, "stim", repoSSH, "develop")
	if err != nil {
		t.Fatal(err)
	}
	if info.Access == nil || !strings.Contains(info.Access.Error(), "нет ветки develop") {
		t.Errorf("access: %v", info.Access)
	}
	// the site is connected anyway: the branch may be pushed later
	if _, err := g.app.Deploy(ctx, "stim", DeployOptions{}); err == nil {
		t.Error("deploy of a missing branch must fail")
	}
}

func TestDeployFirstClone(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoSSH)
	head := g.commit(t, map[string]string{
		"public/index.php": "<?php echo 'app';",
		".config/deploy":   "echo \"deploying $DEPLOY_FROM..$DEPLOY_TO on $DEPLOY_BRANCH\"\necho done > deployed.txt\n",
	}, "app")

	upBefore := len(g.sim.Calls)
	res := g.deploy(t, DeployOptions{})
	if !res.First || res.From != "" || res.To != head || !res.Script || res.Restarted {
		t.Errorf("result: %+v", res)
	}
	if g.read(t, "public/index.php") != "<?php echo 'app';" || g.read(t, "deployed.txt") != "done\n" {
		t.Error("files or the deploy script are missing")
	}
	// the user's git in the shell of the site uses the same key
	if cfg := strings.TrimSpace(g.siteGit(t, "config", "core.sshCommand")); !strings.Contains(cfg, "deploy_key") {
		t.Errorf("core.sshCommand: %q", cfg)
	}
	// the webroot public/ is found: the container is recreated with it
	compose, _ := os.ReadFile(g.app.Layout.ComposeFile("stim"))
	if !strings.Contains(string(compose), "SITECTL_WEBROOT: /app/public") {
		t.Errorf("webroot not applied:\n%s", compose)
	}
	upAfter := false
	for _, c := range g.sim.Calls[upBefore:] {
		upAfter = upAfter || strings.Contains(c, "compose -f "+g.app.Layout.ComposeFile("stim")+" up")
	}
	if !upAfter {
		t.Error("the first deploy did not apply the site")
	}

	log, _ := os.ReadFile(g.app.Layout.DeployLogFile("stim"))
	if !strings.Contains(string(log), "deploy main —.."+head[:7]) || !strings.Contains(string(log), "deploying .."+head+" on main") {
		t.Errorf("deploy.log:\n%s", log)
	}
	if !strings.Contains(g.out.String(), "deploying ..") {
		t.Error("the output of the script is not shown")
	}
	g.journalHas(t, "deploy: stim —.."+head[:7])
}

func TestDeployUpdates(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	first := g.deploy(t, DeployOptions{})
	g.write(t, "upload.jpg", "picture") // untracked files of the site stay

	// nothing new
	res := g.deploy(t, DeployOptions{})
	if res.First || res.From != first.To || res.To != first.To || res.Restarted {
		t.Errorf("no-op deploy: %+v", res)
	}

	// new code without settings: no restart
	v2 := g.commit(t, map[string]string{"index.php": "<?php echo 'v2';", "lib.php": "<?php"}, "v2")
	res = g.deploy(t, DeployOptions{})
	if res.From != first.To || res.To != v2 || res.Restarted || g.read(t, "index.php") != "<?php echo 'v2';" {
		t.Errorf("update: %+v", res)
	}
	if !strings.Contains(g.out.String(), "v2") {
		t.Error("the new commits are not listed")
	}

	// php.ini changed: restart
	restarts := countCalls(g.sim.Calls, "restart")
	g.commit(t, map[string]string{".config/php.ini": "memory_limit = 512M\n"}, "php")
	res = g.deploy(t, DeployOptions{})
	if !res.Restarted || countCalls(g.sim.Calls, "restart") != restarts+1 {
		t.Errorf("php.ini change did not restart: %+v", res)
	}

	// a removed file goes away
	g.commit(t, map[string]string{"lib.php": ""}, "rm lib")
	g.deploy(t, DeployOptions{})
	if fileExists(filepath.Join(g.www, "lib.php")) {
		t.Error("a removed file stayed")
	}
	if g.read(t, "upload.jpg") != "picture" {
		t.Error("an untracked file of the site was touched")
	}
}

func countCalls(calls []string, verb string) int {
	n := 0
	for _, c := range calls {
		if strings.Contains(c, " compose ") || strings.HasPrefix(c, "docker compose") {
			if strings.Contains(c, " "+verb) {
				n++
			}
		}
	}
	return n
}

func TestDeployStopsOnLocalChanges(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	g.deploy(t, DeployOptions{})
	v2 := g.commit(t, map[string]string{"index.php": "<?php echo 'v2';"}, "v2")

	g.write(t, "index.php", "<?php echo 'hotfix';")
	before := strings.TrimSpace(g.siteGit(t, "rev-parse", "HEAD"))
	_, err := g.app.Deploy(ctx, "stim", DeployOptions{})
	var lc *LocalChangesError
	if !errors.As(err, &lc) || len(lc.Changes) != 1 || lc.Changes[0].Path != "index.php" {
		t.Fatalf("want the list of changes: %v", err)
	}
	for _, want := range []string{"M index.php", "--discard", "--stash-branch", "ничего не изменено"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message lacks %q:\n%v", want, err)
		}
	}
	if strings.TrimSpace(g.siteGit(t, "rev-parse", "HEAD")) != before || g.read(t, "index.php") != "<?php echo 'hotfix';" {
		t.Error("a stopped deploy changed the site")
	}

	// keep the hotfix in a branch and go on
	res := g.deploy(t, DeployOptions{StashBranch: true})
	if res.Stashed != "server-changes-20261201-120000" || res.To != v2 || g.read(t, "index.php") != "<?php echo 'v2';" {
		t.Errorf("stash-branch: %+v", res)
	}
	if kept := g.siteGit(t, "show", res.Stashed+":index.php"); kept != "<?php echo 'hotfix';" {
		t.Errorf("the branch does not keep the hotfix: %q", kept)
	}
	if b := strings.TrimSpace(g.siteGit(t, "symbolic-ref", "--short", "HEAD")); b != "main" {
		t.Errorf("left on branch %s", b)
	}

	// drop a change
	g.commit(t, map[string]string{"index.php": "<?php echo 'v3';"}, "v3")
	g.write(t, "index.php", "<?php echo 'again';")
	if err := os.Remove(filepath.Join(g.www, "deployed.txt")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	g.deploy(t, DeployOptions{Discard: true})
	if g.read(t, "index.php") != "<?php echo 'v3';" {
		t.Error("--discard kept the change")
	}

	if _, err := g.app.Deploy(ctx, "stim", DeployOptions{Discard: true, StashBranch: true}); err == nil {
		t.Error("--discard with --stash-branch must fail")
	}
}

func TestDeployDiverged(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	g.deploy(t, DeployOptions{})
	g.commit(t, map[string]string{"index.php": "<?php echo 'remote';"}, "remote")

	// someone committed on the server
	g.write(t, "local.php", "<?php")
	g.siteGit(t, "add", "local.php")
	g.siteGit(t, "commit", "--quiet", "-m", "local")
	head := strings.TrimSpace(g.siteGit(t, "rev-parse", "HEAD"))

	_, err := g.app.Deploy(ctx, "stim", DeployOptions{})
	if err == nil || !strings.Contains(err.Error(), "разошлась") {
		t.Fatalf("want diverged history: %v", err)
	}
	if strings.TrimSpace(g.siteGit(t, "rev-parse", "HEAD")) != head {
		t.Error("a refused deploy moved HEAD")
	}
}

func TestDeployUntrackedFileInTheWay(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	g.deploy(t, DeployOptions{})
	g.write(t, "new.php", "<?php // uploaded by hand")
	g.commit(t, map[string]string{"new.php": "<?php // from git"}, "new")

	_, err := g.app.Deploy(ctx, "stim", DeployOptions{})
	if err == nil || !strings.Contains(err.Error(), "new.php") {
		t.Fatalf("git must refuse to overwrite an untracked file: %v", err)
	}
	if g.read(t, "new.php") != "<?php // uploaded by hand" {
		t.Error("the untracked file was overwritten")
	}
}

func TestDeployNonEmptyFolder(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	g.write(t, "index.php", "<?php echo 'v1';") // the same as in git
	g.write(t, "upload.jpg", "picture")         // not in git

	_, err := g.app.Deploy(ctx, "stim", DeployOptions{})
	if err == nil || !strings.Contains(err.Error(), "--attach") || fileExists(filepath.Join(g.www, ".git")) {
		t.Fatalf("a folder with files needs --attach: %v", err)
	}

	res := g.deploy(t, DeployOptions{Attach: true})
	if !res.First || g.read(t, "upload.jpg") != "picture" {
		t.Errorf("attach: %+v", res)
	}
	if st, err := g.app.GitState(ctx, "stim"); err != nil || !st.Cloned || len(st.Changes) != 0 ||
		!strings.HasSuffix(st.Commit, " v1") {
		t.Errorf("state after attach: %+v %v", st, err)
	}
}

func TestDeployAttachWithDifferences(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	g.write(t, "index.php", "<?php echo 'edited on the server';")

	_, err := g.app.Deploy(ctx, "stim", DeployOptions{Attach: true})
	var lc *LocalChangesError
	if !errors.As(err, &lc) {
		t.Fatalf("differences from git must be shown: %v", err)
	}
	// the copy is attached; the next deploy decides about the differences
	g.deploy(t, DeployOptions{Discard: true})
	if g.read(t, "index.php") != "<?php echo 'v1';" {
		t.Error("--discard did not take the version from git")
	}
}

func TestDeployScriptFails(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	head := g.commit(t, map[string]string{".config/deploy": "echo migrating\nexit 3\n"}, "bad script")

	_, err := g.app.Deploy(ctx, "stim", DeployOptions{})
	if err == nil || !strings.Contains(err.Error(), "код 3") || !strings.Contains(err.Error(), "обновлён") {
		t.Fatalf("script failure: %v", err)
	}
	if strings.TrimSpace(g.siteGit(t, "rev-parse", "HEAD")) != head {
		t.Error("the code must stay updated after a failed script")
	}
	log, _ := os.ReadFile(g.app.Layout.DeployLogFile("stim"))
	if !strings.Contains(string(log), "migrating") || !strings.Contains(string(log), "код 3") {
		t.Errorf("deploy.log:\n%s", log)
	}
}

func TestDeployScriptWithoutExecBit(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	// sh -e: the first failing command stops the script
	g.commit(t, map[string]string{".config/deploy": "false\necho should-not-run > ran.txt\n"}, "script")
	if _, err := g.app.Deploy(ctx, "stim", DeployOptions{}); err == nil {
		t.Error("sh -e must stop at false")
	}
	if fileExists(filepath.Join(g.www, "ran.txt")) {
		t.Error("the script went on after an error")
	}
}

func TestDeployDisabledSite(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	g.commit(t, map[string]string{".config/deploy": "echo ran > ran.txt\n"}, "script")
	if err := g.app.Stop(ctx, "stim"); err != nil {
		t.Fatal(err)
	}
	res := g.deploy(t, DeployOptions{})
	if res.Script || res.Restarted || fileExists(filepath.Join(g.www, "ran.txt")) {
		t.Errorf("a disabled site got its script run: %+v", res)
	}
	if g.read(t, ".config/deploy") == "" {
		t.Error("files of a disabled site are not updated")
	}
}

func TestDeployWrongBranchCheckedOut(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	g.deploy(t, DeployOptions{})
	g.siteGit(t, "switch", "--quiet", "-c", "experiment")

	_, err := g.app.Deploy(ctx, "stim", DeployOptions{})
	if err == nil || !strings.Contains(err.Error(), `"experiment"`) {
		t.Errorf("want the checked out branch named: %v", err)
	}
}

func TestDeployLock(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	unlock, err := lockFile(filepath.Join(g.app.Layout.SiteDir("stim"), ".deploy.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.app.Deploy(ctx, "stim", DeployOptions{}); err == nil || !strings.Contains(err.Error(), "уже идёт") {
		t.Errorf("a second deploy must wait for none: %v", err)
	}
	unlock()
	g.deploy(t, DeployOptions{})
}

func TestDeployWithoutRepository(t *testing.T) {
	g := newGitFixture(t)
	_, err := g.app.Deploy(ctx, "stim", DeployOptions{})
	if err == nil || !strings.Contains(err.Error(), "git connect") {
		t.Errorf("want a hint to connect: %v", err)
	}
}

func TestGitState(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	st, err := g.app.GitState(ctx, "stim")
	if err != nil || st.Cloned {
		t.Fatalf("before deploy: %+v %v", st, err)
	}
	g.deploy(t, DeployOptions{})
	g.write(t, "index.php", "<?php // edited")
	st, err = g.app.GitState(ctx, "stim")
	if err != nil || !st.Cloned || len(st.Changes) != 1 || st.Branch != "main" || st.URL != repoHTTPS {
		t.Errorf("state: %+v %v", st, err)
	}
}

func TestConnectGitChangesRemoteOfClone(t *testing.T) {
	g := newGitFixture(t)
	g.connect(t, repoHTTPS)
	g.deploy(t, DeployOptions{})
	g.connect(t, repoSSH)
	if url := strings.TrimSpace(g.siteGit(t, "remote", "get-url", "origin")); url != repoSSH {
		t.Errorf("origin is %q after reconnect", url)
	}
}

func TestFiles(t *testing.T) {
	for n, want := range map[int]string{0: "0 файлов", 1: "1 файл", 2: "2 файла", 4: "4 файла", 5: "5 файлов",
		11: "11 файлов", 12: "12 файлов", 21: "21 файл", 22: "22 файла", 111: "111 файлов", 101: "101 файл"} {
		if got := Files(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}
