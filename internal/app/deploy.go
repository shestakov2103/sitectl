package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/shestakov2103/sitectl/internal/git"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/system"
)

// Paths of git inside the throwaway container: the home of the site is /home/site.
const (
	containerDeployKey  = "/home/site/.ssh/deploy_key"
	containerKnownHosts = "/home/site/.ssh/known_hosts"
	// gitSSH is how git reaches SSH repositories: only the deploy key of the site, the key of the git server is
	// remembered on first use, never a question on the terminal.
	gitSSH = "ssh -i " + containerDeployKey + " -o IdentitiesOnly=yes -o BatchMode=yes" +
		" -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=" + containerKnownHosts
	// deployScriptTimeout limits .config/deploy (docs/config-dir.md).
	deployScriptTimeout = 15 * time.Minute
	maxListedChanges    = 20
)

// configFiles are the files of .config/ that the container reads at start: a deploy that changes them restarts it.
var configFiles = []string{".config/php.ini", ".config/rules.caddy", ".config/crontab"}

// GitInfo is what the user needs to know after connecting a repository.
type GitInfo struct {
	URL, Branch string
	Kind        git.Kind
	// PublicKey is the deploy key to add to the repository (read access), for SSH addresses.
	PublicKey string
	// Access is nil when the branch could be read from the repository.
	Access error
}

// ConnectGit links a site to a repository and a branch. For an SSH address it creates the deploy key of the site
// (once: reconnecting keeps it) and then checks that the branch can be read. Files are not touched: the first
// sitectl deploy gets them.
func (a *App) ConnectGit(ctx context.Context, slug, url, branch string) (GitInfo, error) {
	ctx = ctxOrBackground(ctx)
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return GitInfo{}, err
	}
	if branch == "" {
		branch = "main"
	}
	kind, err := git.CheckURL(url)
	if err != nil {
		return GitInfo{}, err
	}
	if err := git.CheckBranch(branch); err != nil {
		return GitInfo{}, err
	}
	acc, err := a.Users.Lookup(s.LinuxUser())
	if err != nil {
		return GitInfo{}, err
	}

	info := GitInfo{URL: url, Branch: branch, Kind: kind}
	if kind == git.KindSSH {
		if info.PublicKey, err = a.ensureDeployKey(s, acc); err != nil {
			return GitInfo{}, err
		}
	}

	s.Git = &registry.Git{URL: url, Branch: branch}
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return GitInfo{}, err
	}
	a.journal("git connect", "%s %s %s", slug, url, branch)

	// a repository that was cloned before keeps working with the new address
	if fileExists(filepath.Join(a.Layout.WWWDir(slug), ".git")) {
		if _, err := a.git(ctx, cfg, s, acc, "remote", "set-url", "origin", url); err != nil {
			return info, err
		}
	}
	info.Access = a.checkGitAccess(ctx, cfg, s, acc)
	return info, nil
}

// CheckGit checks that the branch of the site can be read from its repository (after the deploy key was added).
func (a *App) CheckGit(ctx context.Context, slug string) error {
	ctx = ctxOrBackground(ctx)
	cfg, s, acc, err := a.gitSite(slug)
	if err != nil {
		return err
	}
	return a.checkGitAccess(ctx, cfg, s, acc)
}

func (a *App) checkGitAccess(ctx context.Context, cfg *registry.Config, s *registry.Site, acc system.Account) error {
	out, err := a.git(ctx, cfg, s, acc, "ls-remote", "--heads", s.Git.URL, "refs/heads/"+s.Git.Branch)
	if err != nil {
		return fmt.Errorf("нет доступа к репозиторию %s: %s", s.Git.URL, gitReason(err))
	}
	if strings.TrimSpace(out) == "" {
		return fmt.Errorf("в репозитории %s нет ветки %s", s.Git.URL, s.Git.Branch)
	}
	return nil
}

// DisconnectGit unlinks a site from its repository and removes the deploy key; the files and .git stay.
func (a *App) DisconnectGit(slug string) error {
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return err
	}
	if s.Git == nil {
		return fmt.Errorf("у сайта %s нет репозитория", slug)
	}
	s.Git = nil
	if err := registry.SaveSite(a.Layout, cfg, s); err != nil {
		return err
	}
	key := a.Layout.DeployKeyFile(slug)
	for _, f := range []string{key, key + ".pub"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	a.say("Сайт %s отключён от git, deploy key удалён; файлы остались на месте.", slug)
	a.journal("git disconnect", "%s", slug)
	return nil
}

// ensureDeployKey creates the deploy key of a site unless it has one, and returns its public part.
func (a *App) ensureDeployKey(s *registry.Site, acc system.Account) (string, error) {
	key := a.Layout.DeployKeyFile(s.Slug)
	if pub, err := os.ReadFile(key + ".pub"); err == nil && fileExists(key) {
		return strings.TrimSpace(string(pub)), nil
	}
	if err := mkdir(filepath.Dir(key), 0o700, acc.UID, acc.GID); err != nil {
		return "", err
	}
	private, public, err := git.NewDeployKey("sitectl-" + s.Slug)
	if err != nil {
		return "", err
	}
	// the key belongs to the site user: git runs as this user, never as root
	if err := writeFile(key, private, 0o600, acc.UID, acc.GID); err != nil {
		return "", err
	}
	if err := writeFile(key+".pub", public, 0o644, acc.UID, acc.GID); err != nil {
		return "", err
	}
	a.journal("git key", "%s", s.Slug)
	return strings.TrimSpace(string(public)), nil
}

// DeployKey returns the public deploy key of a site, "" when it has none.
func (a *App) DeployKey(slug string) string {
	pub, err := os.ReadFile(a.Layout.DeployKeyFile(slug) + ".pub")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(pub))
}

// DeployOptions say what to do with changes made on the server and with a folder that is not a git copy yet.
type DeployOptions struct {
	// Discard drops the changes of tracked files made on the server.
	Discard bool
	// StashBranch keeps the changes made on the server in a local branch server-changes-<time> and goes on.
	StashBranch bool
	// Attach turns a non-empty folder into a copy of the repository instead of refusing.
	Attach bool
}

// DeployResult is what a deploy did.
type DeployResult struct {
	From, To  string // commits before and after; From is "" on the first deploy
	First     bool
	Stashed   string // the branch with the changes made on the server
	Restarted bool
	Script    bool // .config/deploy ran
}

// LocalChangesError stops a deploy: files of the site were changed on the server and are not in git.
type LocalChangesError struct {
	Slug    string
	Changes []git.Change
}

func (e *LocalChangesError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "на сервере изменены файлы сайта %s, которых нет в git:\n", e.Slug)
	for i, c := range e.Changes {
		if i == maxListedChanges {
			fmt.Fprintf(&b, "  … и ещё %d\n", len(e.Changes)-maxListedChanges)
			break
		}
		fmt.Fprintf(&b, "  %s\n", c)
	}
	fmt.Fprintf(&b, "Деплой остановлен, ничего не изменено. Дальше на выбор:\n"+
		"  sitectl deploy %s --discard        сбросить эти правки\n"+
		"  sitectl deploy %s --stash-branch   сохранить их в ветку server-changes-… и продолжить", e.Slug, e.Slug)
	return b.String()
}

// Deploy updates a site from its repository (docs/spec.md, section 11): fetch, stop on changes made on the server,
// fast-forward only, restart when .config/ changed, run .config/deploy. Every git command runs in a throwaway
// container as the user of the site.
func (a *App) Deploy(ctx context.Context, slug string, opt DeployOptions) (res DeployResult, err error) {
	ctx = ctxOrBackground(ctx)
	if opt.Discard && opt.StashBranch {
		return res, errors.New("--discard и --stash-branch вместе не бывают")
	}
	cfg, s, acc, err := a.gitSite(slug)
	if err != nil {
		return res, err
	}
	unlock, err := lockFile(filepath.Join(a.Layout.SiteDir(slug), ".deploy.lock"))
	if err != nil {
		return res, fmt.Errorf("сайт %s: деплой уже идёт", slug)
	}
	defer unlock()

	branch := s.Git.Branch
	www := a.Layout.WWWDir(slug)
	g := func(args ...string) (string, error) { return a.git(ctx, cfg, s, acc, args...) }

	if !fileExists(filepath.Join(www, ".git")) {
		res.First = true
		if err := a.firstCopy(ctx, cfg, s, acc, opt.Attach); err != nil {
			return res, err
		}
	} else {
		a.say("Получаю изменения %s (%s)…", s.Git.URL, branch)
		if _, err := g("fetch", "--prune", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch); err != nil {
			return res, fmt.Errorf("git fetch: %s", gitReason(err))
		}
	}

	current, err := g("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || strings.TrimSpace(current) != branch {
		return res, fmt.Errorf("в www/ сайта %s выбрана ветка %q, а в site.yaml — %s: переключите ветку в shell сайта "+
			"или sitectl git connect с нужной веткой", slug, strings.TrimSpace(current), branch)
	}

	if res.Stashed, err = a.localChanges(ctx, cfg, s, acc, opt); err != nil {
		return res, err
	}

	if !res.First {
		out, err := g("rev-parse", "HEAD")
		if err != nil {
			return res, fmt.Errorf("git rev-parse: %s", gitReason(err))
		}
		res.From = strings.TrimSpace(out)
	}
	if _, err := g("merge", "--ff-only", "--quiet", "origin/"+branch); err != nil {
		reason := gitReason(err)
		if strings.Contains(reason, "Not possible to fast-forward") || strings.Contains(reason, "diverg") {
			reason = "история ветки на сервере и в репозитории разошлась (в www/ есть коммиты, которых нет в " +
				"origin/" + branch + "). Разберитесь в shell сайта: git log origin/" + branch + "..HEAD"
		}
		return res, fmt.Errorf("сайт %s не обновлён: %s", slug, reason)
	}
	out, err := g("rev-parse", "HEAD")
	if err != nil {
		return res, err
	}
	res.To = strings.TrimSpace(out)
	if res.First {
		// git used by the user in the shell of the site works with the same key
		if _, err := g("config", "core.sshCommand", gitSSH); err != nil {
			return res, err
		}
	}

	switch {
	case res.First:
		a.say("Сайт %s получен из git: %s.", slug, short(res.To))
	case res.From == res.To:
		a.say("Новых коммитов нет: %s.", short(res.To))
	default:
		log, _ := g("log", "--oneline", "--no-decorate", "-n", "20", res.From+".."+res.To)
		a.say("Сайт %s обновлён: %s → %s\n%s", slug, short(res.From), short(res.To), strings.TrimRight(log, "\n"))
	}
	a.journal("deploy", "%s %s..%s", slug, short(res.From), short(res.To))
	a.deployLog(slug, fmt.Sprintf("deploy %s %s..%s", branch, short(res.From), short(res.To)), "")

	if !s.Enabled {
		a.say("Сайт выключен: перезапуск и .config/deploy пропущены.")
		return res, nil
	}

	// the new settings first: the deploy script then runs with them (php.ini limits, the new webroot)
	restart, err := a.configChanged(ctx, cfg, s, acc, res)
	if err != nil {
		return res, err
	}
	if res.First {
		// the files are new: the webroot (public/, web/) and .config/ are detected again
		if err := a.apply(ctx, cfg, s); err != nil {
			return res, err
		}
	}
	if restart {
		if err := a.Restart(ctx, slug); err != nil {
			return res, fmt.Errorf("код обновлён, но %w", err)
		}
		res.Restarted = true
	}

	if fileExists(filepath.Join(www, ".config", "deploy")) {
		res.Script = true
		if err := a.runDeployScript(ctx, s, acc, res); err != nil {
			return res, err
		}
	}
	return res, nil
}

// firstCopy turns www/ into a copy of the repository: clone into an empty folder, or, with attach, git init in a
// folder that already has the files; their differences from the repository then count as changes made on the server.
func (a *App) firstCopy(ctx context.Context, cfg *registry.Config, s *registry.Site, acc system.Account, attach bool) error {
	www := a.Layout.WWWDir(s.Slug)
	entries, err := os.ReadDir(www)
	if err != nil {
		return err
	}
	g := func(args ...string) (string, error) { return a.git(ctx, cfg, s, acc, args...) }
	branch := s.Git.Branch

	// the page of a new site is not a file of the site: the clone takes its place
	if onlyStub(www) {
		if err := os.Remove(filepath.Join(www, stubFile)); err != nil {
			return err
		}
		entries = nil
	}
	if len(entries) == 0 {
		a.say("Клонирую %s (%s)…", s.Git.URL, branch)
		if _, err := g("clone", "--quiet", "--branch", branch, "--", s.Git.URL, "."); err != nil {
			return fmt.Errorf("git clone: %s", gitReason(err))
		}
		return nil
	}
	if !attach {
		return fmt.Errorf("в www/ сайта %s уже есть файлы (%s), а репозиторий ещё не получен. Дальше на выбор:\n"+
			"  очистить %s и запустить sitectl deploy %s ещё раз\n"+
			"  sitectl deploy %s --attach   привязать файлы к репозиторию: отличия от него покажутся как правки на сервере",
			s.Slug, Files(len(entries)), www, s.Slug, s.Slug)
	}

	a.say("Привязываю файлы сайта к %s (%s)…", s.Git.URL, branch)
	steps := [][]string{
		{"init", "--quiet", "--initial-branch", branch},
		{"remote", "add", "origin", s.Git.URL},
		{"fetch", "--quiet", "origin", "+refs/heads/" + branch + ":refs/remotes/origin/" + branch},
		// HEAD and the index of the repository, the files stay as they are
		{"reset", "--quiet", "origin/" + branch},
	}
	for _, args := range steps {
		if _, err := g(args...); err != nil {
			// a half made .git would turn the next deploy into a normal one: start again from scratch
			_ = os.RemoveAll(filepath.Join(www, ".git"))
			return fmt.Errorf("git %s: %s", args[0], gitReason(err))
		}
	}
	return nil
}

// localChanges stops on tracked files changed on the server, or drops them, or keeps them in a branch.
// Untracked files (uploads, caches) are not changes: git refuses on its own if a commit would overwrite one.
func (a *App) localChanges(ctx context.Context, cfg *registry.Config, s *registry.Site, acc system.Account,
	opt DeployOptions) (string, error) {

	g := func(args ...string) (string, error) { return a.git(ctx, cfg, s, acc, args...) }
	out, err := g("status", "--porcelain=v1", "-z", "--untracked-files=no")
	if err != nil {
		return "", fmt.Errorf("git status: %s", gitReason(err))
	}
	changes := git.ParseStatus(out)
	if len(changes) == 0 {
		return "", nil
	}

	switch {
	case opt.Discard:
		if _, err := g("reset", "--quiet", "--hard", "HEAD"); err != nil {
			return "", fmt.Errorf("git reset: %s", gitReason(err))
		}
		a.say("Правки на сервере сброшены: %s.", Files(len(changes)))
		a.journal("deploy discard", "%s %d files", s.Slug, len(changes))
		return "", nil

	case opt.StashBranch:
		name := "server-changes-" + a.now().Format("20060102-150405")
		who := []string{"-c", "user.name=sitectl", "-c", "user.email=sitectl@localhost"}
		steps := [][]string{
			{"switch", "--quiet", "-c", name},
			append(append([]string{}, who...), "commit", "--quiet", "--all", "--no-verify",
				"-m", "Правки на сервере перед деплоем"),
			{"switch", "--quiet", s.Git.Branch},
		}
		for _, args := range steps {
			if _, err := g(args...); err != nil {
				return "", fmt.Errorf("сохранение правок в ветку %s: %s", name, gitReason(err))
			}
		}
		a.say("Правки на сервере сохранены в ветку %s (%s).", name, Files(len(changes)))
		a.journal("deploy stash", "%s %s", s.Slug, name)
		return name, nil
	}
	return "", &LocalChangesError{Slug: s.Slug, Changes: changes}
}

// configChanged reports whether the deploy brought settings the container reads at start.
func (a *App) configChanged(ctx context.Context, cfg *registry.Config, s *registry.Site, acc system.Account,
	res DeployResult) (bool, error) {

	if res.First {
		for _, f := range configFiles {
			if fileExists(filepath.Join(a.Layout.WWWDir(s.Slug), f)) {
				return true, nil
			}
		}
		return false, nil
	}
	if res.From == res.To {
		return false, nil
	}
	args := append([]string{"diff", "--name-only", res.From, res.To, "--"}, configFiles...)
	out, err := a.git(ctx, cfg, s, acc, args...)
	if err != nil {
		return false, fmt.Errorf("git diff: %s", gitReason(err))
	}
	if names := strings.Fields(out); len(names) > 0 {
		a.say("Изменились настройки: %s — сайт будет перезапущен.", strings.Join(names, ", "))
		return true, nil
	}
	return false, nil
}

// runDeployScript runs .config/deploy in the running container of the site, as its user, in /app. The output goes to
// the screen and to deploy.log.
func (a *App) runDeployScript(ctx context.Context, s *registry.Site, acc system.Account, res DeployResult) error {
	st, err := a.Docker.Inspect(ctx, s.Slug)
	if err != nil {
		return err
	}
	if !st.Running() {
		return fmt.Errorf("код обновлён, но .config/deploy не выполнен: сайт %s не запущен", s.Slug)
	}

	a.say("Выполняю .config/deploy…")
	logFile, err := os.OpenFile(a.Layout.DeployLogFile(s.Slug), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	var out io.Writer = logFile
	if a.Out != nil {
		out = io.MultiWriter(a.Out, logFile)
	}

	ctx, cancel := context.WithTimeout(ctx, deployScriptTimeout)
	defer cancel()
	const script = `if [ -x .config/deploy ]; then exec ./.config/deploy 2>&1; else exec sh -e .config/deploy 2>&1; fi`
	err = a.Docker.Stream(ctx, out, "exec", "-i",
		"-u", strconv.Itoa(acc.UID)+":"+strconv.Itoa(acc.GID), "-w", "/app", "-e", "HOME=/home/site",
		"-e", "DEPLOY_FROM="+res.From, "-e", "DEPLOY_TO="+res.To, "-e", "DEPLOY_BRANCH="+s.Git.Branch,
		s.Slug, "sh", "-c", script)
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		err = fmt.Errorf("остановлен через %s", deployScriptTimeout)
	case err != nil:
		err = fmt.Errorf("завершился с ошибкой (код %d)", run.ExitCode(err))
	}
	if err != nil {
		a.deployLog(s.Slug, "", ".config/deploy: "+err.Error())
		a.journal("deploy script", "%s failed", s.Slug)
		return fmt.Errorf("код сайта %s обновлён, но .config/deploy %w; вывод — в %s", s.Slug, err,
			a.Layout.DeployLogFile(s.Slug))
	}
	a.say(".config/deploy выполнен.")
	return nil
}

// GitStatus is the state of the copy of the repository in www/, without asking the repository.
type GitStatus struct {
	URL, Branch string
	Cloned      bool
	Commit      string // short hash and subject of HEAD
	Changes     []git.Change
}

// GitState reads the state of the working copy of a site.
func (a *App) GitState(ctx context.Context, slug string) (GitStatus, error) {
	ctx = ctxOrBackground(ctx)
	cfg, s, acc, err := a.gitSite(slug)
	if err != nil {
		return GitStatus{}, err
	}
	st := GitStatus{URL: s.Git.URL, Branch: s.Git.Branch}
	if !fileExists(filepath.Join(a.Layout.WWWDir(slug), ".git")) {
		return st, nil
	}
	st.Cloned = true
	out, err := a.git(ctx, cfg, s, acc, "log", "-1", "--format=%h %s")
	if err != nil {
		return st, fmt.Errorf("git log: %s", gitReason(err))
	}
	st.Commit = strings.TrimSpace(out)
	out, err = a.git(ctx, cfg, s, acc, "status", "--porcelain=v1", "-z", "--untracked-files=no")
	if err != nil {
		return st, fmt.Errorf("git status: %s", gitReason(err))
	}
	st.Changes = git.ParseStatus(out)
	return st, nil
}

func (a *App) gitSite(slug string) (*registry.Config, *registry.Site, system.Account, error) {
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return nil, nil, system.Account{}, err
	}
	if s.Git == nil {
		return nil, nil, system.Account{}, fmt.Errorf("у сайта %s нет репозитория: sitectl git connect %s <url>", slug, slug)
	}
	acc, err := a.Users.Lookup(s.LinuxUser())
	if err != nil {
		return nil, nil, system.Account{}, err
	}
	return cfg, s, acc, nil
}

// git runs git as the user of the site in a throwaway container of the PHP image: it has git and ssh for every
// type of site, works while the site is stopped, and sees only www/ (/app) and the home of the site.
func (a *App) git(ctx context.Context, cfg *registry.Config, s *registry.Site, acc system.Account, args ...string) (string, error) {
	argv := []string{"run", "--rm", "--cap-drop", "ALL", "--security-opt", "no-new-privileges:true",
		"--user", strconv.Itoa(acc.UID) + ":" + strconv.Itoa(acc.GID),
		"-v", a.Layout.WWWDir(s.Slug) + ":/app", "-v", a.Layout.HomeDir(s.Slug) + ":/home/site",
		"-w", "/app", "-e", "HOME=/home/site", "-e", "SITECTL_SLUG=" + s.Slug, "-e", "SITECTL_CRON=0",
		"-e", "GIT_TERMINAL_PROMPT=0", "-e", "GIT_SSH_COMMAND=" + gitSSH,
		cfg.PHPImage(cfg.PHP.Default), "git"}
	return a.Docker.Run(ctx, append(argv, args...)...)
}

// deployLog appends to deploy.log of a site; a log that can not be written does not stop the deploy.
func (a *App) deployLog(slug, header, text string) {
	f, err := os.OpenFile(a.Layout.DeployLogFile(slug), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	if header != "" {
		fmt.Fprintf(f, "=== %s %s\n", a.now().Format(time.RFC3339), header)
	}
	if text != "" {
		fmt.Fprintln(f, text)
	}
}

// gitReason is the message of git from a failed command, without the docker command line.
func gitReason(err error) string {
	out := strings.TrimSpace(errorOutput(err))
	if out == "" {
		return err.Error()
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "Warning: Permanently added") {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	return strings.Join(lines, "\n")
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	if commit == "" {
		return "—"
	}
	return commit
}

// lockFile takes an exclusive lock that the system drops when sitectl exits, even after a crash.
func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
