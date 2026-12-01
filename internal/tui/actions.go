package tui

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/view"
)

// act runs what a key does on the list of sites; false when the key means nothing there.
func (u *UI) act(key string) bool {
	switch key {
	case "q":
		u.tv.Stop()
		return true
	case "a":
		u.addSite()
		return true
	case "f9":
		u.openTopMenu(0)
		return true
	case "S":
		u.run(tr("tui.server"), false, func(a *app.App) (string, error) {
			info, err := a.ServerInfo(u.ctx, u.server)
			if err != nil {
				return "", err
			}
			var b bytes.Buffer
			view.Server(&b, info)
			return b.String(), nil
		})
		return true
	case "R":
		u.reload()
		u.flash(tr("tui.reloaded"))
		return true
	case "?":
		u.showOutput(tr("tui.help.title"), tr("tui.help"), false, nil)
		return true
	}

	st := u.selected()
	if st == nil {
		return false
	}
	slug := st.Slug
	if st.Site == nil {
		if key != "e" && key != "D" {
			u.flash("[yellow]" + tr("tui.broken_site", slug) + "[-]")
			return true
		}
	}

	switch key {
	case "enter":
		u.siteActions(st.Site)
	case "l":
		u.openLogs(slug)
	case "e":
		u.editSite(slug)
	case "s":
		if st.Site.Enabled {
			u.run(tr("tui.run.stop", slug), true, func(a *app.App) (string, error) { return "", a.Stop(u.ctx, slug) })
		} else {
			u.run(tr("tui.run.start", slug), true, func(a *app.App) (string, error) { return "", a.Start(u.ctx, slug) })
		}
	case "r":
		u.run(tr("tui.run.restart", slug), true, func(a *app.App) (string, error) { return "", a.Restart(u.ctx, slug) })
	case "u":
		u.deploy(slug, app.DeployOptions{})
	case "d":
		u.databases(slug)
	case "i":
		u.run(tr("tui.run.dbinfo", slug), false, func(a *app.App) (string, error) {
			info, err := a.DatabaseInfo(u.ctx, slug)
			if err != nil {
				return "", err
			}
			return dbText(info), nil
		})
	case "c":
		u.access(slug)
	case "o":
		u.domains(st.Site)
	case "p":
		u.settings(st.Site)
	case "g":
		u.git(st.Site)
	case "m":
		u.mail(st.Site)
	case "t":
		u.run(tr("tui.run.cron", slug), false, func(a *app.App) (string, error) {
			info, err := a.CronJobs(u.ctx, slug)
			if err != nil {
				return "", err
			}
			var b bytes.Buffer
			view.Cron(&b, info)
			return b.String(), nil
		})
	case "x":
		argv, err := u.app.ShellArgv(u.ctx, slug, nil, true)
		if err != nil {
			u.flash("[red]" + err.Error() + "[-]")
			return true
		}
		_ = u.exec(exec.Command(argv[0], argv[1:]...))
		u.reload()
	case "D":
		u.confirmWord(tr("tui.delete.title", slug), tr("tui.delete.warning"), slug, func() {
			u.run(tr("tui.run.delete", slug), true, func(a *app.App) (string, error) { return "", a.Remove(u.ctx, slug) })
		})
	default:
		return false
	}
	return true
}

// siteActions is everything that can be done with a site, in words, grouped; each action keeps its key.
func (u *UI) siteActions(s *registry.Site) {
	do := func(key string) func() { return func() { u.act(key) } }
	toggle := tr("tui.act.stop")
	if !s.Enabled {
		toggle = tr("tui.act.start")
	}
	items := []menuItem{
		heading("tui.group.site"),
		{"l", tr("tui.act.logs"), do("l")},
		{"r", tr("tui.act.restart"), do("r")},
		{"s", toggle, do("s")},
		{"o", tr("tui.act.domains"), do("o")},
		{"p", tr("tui.act.settings"), do("p")},
		{"e", tr("tui.act.edit"), do("e")},
		{"t", tr("tui.act.cron"), do("t")},
		heading("tui.group.access"),
		{"c", tr("tui.act.access"), do("c")},
		{"x", tr("tui.act.shell"), do("x")},
		heading("tui.group.db"),
		{"d", tr("tui.act.databases"), do("d")},
		{"i", tr("tui.act.dbinfo"), do("i")},
		heading("tui.group.git"),
		{"g", tr("tui.act.git"), do("g")},
	}
	if s.Git != nil {
		items = append(items, menuItem{"u", tr("tui.act.deploy"), do("u")})
	}
	if s.Type == registry.TypePHP {
		items = append(items, heading("tui.group.mail"), menuItem{"m", tr("tui.act.mail"), do("m")})
	}
	items = append(items, heading("tui.group.danger"), menuItem{"D", tr("tui.act.delete"), do("D")})
	u.showMenu(tr("tui.actions.title", s.Slug, s.Domains.Primary), items)
}

func checkErr(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

func (u *UI) addSite() {
	cfg, err := u.app.Config()
	if err != nil {
		u.flash("[red]" + err.Error() + "[-]")
		return
	}
	u.showForm(tr("tui.add.title"), tr("tui.add.button"), []field{
		{label: tr("tui.add.domain"), hint: tr("tui.add.domain_hint"),
			check: func(s string) string { _, err := naming.NormalizeDomain(s); return checkErr(err) }},
		{label: tr("tui.add.slug"), hint: tr("tui.add.slug_hint"), width: 16,
			check: func(s string) string {
				if s == "" {
					return ""
				}
				return checkErr(naming.ValidateSlug(s))
			}},
		{label: tr("tui.add.type"), options: []string{"php", "static"}, value: "php"},
		{label: tr("tui.add.php"), options: cfg.PHP.Versions, value: cfg.PHP.Default},
	}, func(v []string) {
		opt := app.AddOptions{Domain: v[0], Slug: v[1], Type: registry.SiteType(v[2])}
		if opt.Type == registry.TypePHP {
			opt.PHP = v[3]
		}
		u.run(tr("tui.run.add", v[0]), true, func(a *app.App) (string, error) {
			if _, err := a.AddSite(u.ctx, opt); err != nil {
				return "", err
			}
			return tr("tui.add.next"), nil
		})
	})
}

func (u *UI) editSite(slug string) {
	orig, err := os.ReadFile(u.app.Layout.SiteFile(slug))
	if err != nil {
		u.flash("[red]" + err.Error() + "[-]")
		return
	}
	dir, err := os.MkdirTemp("", "sitectl-edit-")
	if err != nil {
		u.flash("[red]" + err.Error() + "[-]")
		return
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "site.yaml")
	if err := os.WriteFile(tmp, orig, 0o600); err != nil {
		u.flash("[red]" + err.Error() + "[-]")
		return
	}
	if err := u.exec(editorCmd(tmp)); err != nil {
		u.flash("[red]" + tr("tui.editor_failed", err.Error()) + "[-]")
		return
	}
	data, err := os.ReadFile(tmp)
	switch {
	case err != nil:
		u.flash("[red]" + err.Error() + "[-]")
		return
	case bytes.Equal(data, orig):
		u.flash(tr("tui.edit.unchanged"))
		return
	}
	u.run(tr("tui.run.edit", slug), true, func(a *app.App) (string, error) {
		if err := a.ReplaceSite(u.ctx, slug, data); err != nil {
			return "", fmt.Errorf("%w\n%s", err, tr("tui.edit.refused"))
		}
		return "", nil
	})
}

func editorCmd(path string) *exec.Cmd {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "nano"
		if _, err := exec.LookPath("nano"); err != nil {
			editor = "vi"
		}
	}
	parts := strings.Fields(editor)
	return exec.Command(parts[0], append(parts[1:], path)...)
}

func (u *UI) deploy(slug string, opt app.DeployOptions) {
	u.run(tr("tui.run.deploy", slug), true, func(a *app.App) (string, error) {
		_, err := a.Deploy(u.ctx, slug, opt)
		return "", err
	})
}

// deployChoice is what to do with changes made on the server that stopped a deploy.
func (u *UI) deployChoice(slug string) {
	u.showMenu(tr("tui.deploy.changes", slug), []menuItem{
		{"b", tr("tui.deploy.stash"), func() { u.deploy(slug, app.DeployOptions{StashBranch: true}) }},
		{"x", tr("tui.deploy.discard"), func() {
			u.confirmWord(tr("tui.deploy.discard_title", slug), tr("tui.deploy.discard_warning"), slug,
				func() { u.deploy(slug, app.DeployOptions{Discard: true}) })
		}},
		{"n", tr("tui.deploy.nothing"), func() {}},
	})
}

func (u *UI) databases(slug string) {
	info, err := u.app.DatabaseInfo(u.ctx, slug)
	if err != nil {
		u.flash("[red]" + err.Error() + "[-]")
		return
	}
	items := []menuItem{{"a", tr("tui.db.add"), func() {
		u.showForm(tr("tui.db.add_title", slug), tr("tui.db.add_button"), []field{{
			label: tr("tui.db.name", naming.Database(slug, "")), value: "main", width: 16,
			check: func(s string) string { return checkErr(naming.ValidateDBSuffix(s)) }}},
			func(v []string) {
				u.run(tr("tui.run.dbadd", slug), true, func(a *app.App) (string, error) {
					if _, err := a.AddDatabase(u.ctx, slug, v[0]); err != nil {
						return "", err
					}
					info, err := a.DatabaseInfo(u.ctx, slug)
					return dbText(info), err
				})
			})
	}}}
	for _, db := range info.Databases {
		name := db.Name
		items = append(items, menuItem{"", tr("tui.db.remove", name, view.Bytes(db.Bytes)), func() {
			u.confirmWord(tr("tui.db.remove_title", name), tr("tui.db.remove_warning"), name, func() {
				u.run(tr("tui.run.dbremove", name), true, func(a *app.App) (string, error) {
					return "", a.RemoveDatabase(u.ctx, slug, name)
				})
			})
		}})
	}
	if len(info.Databases) > 0 {
		items = append(items,
			menuItem{"i", tr("tui.act.dbinfo"), func() { u.showOutput(tr("tui.run.dbinfo", slug), dbText(info), false, nil) }},
			menuItem{"p", tr("tui.db.password"), func() {
				u.run(tr("tui.run.dbpassword", slug), false, func(a *app.App) (string, error) {
					pw, err := a.ResetDBPassword(u.ctx, slug)
					if err != nil {
						return "", err
					}
					return tr("tui.db.password_done", pw), nil
				})
			}})
	}
	u.showMenu(tr("tui.db.title", slug), items)
}

func dbText(info app.DBInfo) string {
	var b strings.Builder
	b.WriteString(tr("tui.db.info", info.Host, info.Port, info.User, info.Password))
	for _, db := range info.Databases {
		b.WriteString(tr("tui.db.info_db", db.Name, view.Bytes(db.Bytes)))
	}
	return b.String()
}

func (u *UI) access(slug string) {
	info, err := u.app.Access(slug)
	if err != nil {
		u.flash("[red]" + err.Error() + "[-]")
		return
	}
	toggle := func(kind string, on bool) func() {
		return func() {
			u.run(tr("tui.run.access", slug), true, func(a *app.App) (string, error) {
				return "", a.SetAccess(u.ctx, slug, kind, !on)
			})
		}
	}
	verb := func(on bool) string {
		if on {
			return tr("tui.turn_off")
		}
		return tr("tui.turn_on")
	}
	items := []menuItem{
		{"f", tr("tui.access.sftp", verb(info.SFTP)), toggle(app.AccessSFTP, info.SFTP)},
		{"h", tr("tui.access.shell", verb(info.Shell)), toggle(app.AccessShell, info.Shell)},
		{"p", tr("tui.access.password"), func() {
			u.run(tr("tui.run.sshpassword", slug), false, func(a *app.App) (string, error) {
				pw, err := a.SetSSHPassword(u.ctx, slug)
				if err != nil {
					return "", err
				}
				return tr("tui.access.password_done", info.User, pw), nil
			})
		}},
		{"k", tr("tui.access.add_key"), func() {
			u.showForm(tr("tui.access.key_title", slug), tr("tui.access.add_button"), []field{{
				label: tr("tui.access.key"), hint: tr("tui.access.key_hint"), width: 60}},
				func(v []string) {
					u.run(tr("tui.run.key", slug), false, func(a *app.App) (string, error) { return "", a.AddKey(u.ctx, slug, v[0]) })
				})
		}},
	}
	for i, k := range info.Keys {
		n := fmt.Sprint(i + 1)
		items = append(items, menuItem{"", tr("tui.access.remove_key", n, k), func() {
			u.run(tr("tui.run.key", slug), false, func(a *app.App) (string, error) { return "", a.RemoveKey(u.ctx, slug, n) })
		}})
	}
	u.showMenu(tr("tui.access.title", slug, info.User), items)
}

func (u *UI) domains(s *registry.Site) {
	slug := s.Slug
	add := func(mode registry.AliasMode) func() {
		return func() {
			u.showForm(tr("tui.domain.add_title", slug), tr("tui.domain.add_button"), []field{{
				label: tr("tui.domain.domain"),
				check: func(v string) string { _, err := naming.NormalizeDomain(v); return checkErr(err) }}},
				func(v []string) {
					u.run(tr("tui.run.domain", v[0]), true, func(a *app.App) (string, error) {
						return "", a.AddDomain(u.ctx, slug, v[0], mode)
					})
				})
		}
	}
	items := []menuItem{
		{"a", tr("tui.domain.add_serve"), add(registry.AliasServe)},
		{"r", tr("tui.domain.add_redirect"), add(registry.AliasRedirect)},
	}
	for _, al := range s.Domains.Aliases {
		host := al.Host
		items = append(items,
			menuItem{"", tr("tui.domain.primary", host), func() {
				u.run(tr("tui.run.primary", host), true, func(a *app.App) (string, error) { return "", a.SetPrimary(u.ctx, slug, host) })
			}},
			menuItem{"", tr("tui.domain.remove", host), func() {
				u.run(tr("tui.run.domain_remove", host), true, func(a *app.App) (string, error) {
					return "", a.RemoveDomain(u.ctx, slug, host)
				})
			}})
	}
	u.showMenu(tr("tui.domain.title", slug, s.Domains.Primary), items)
}

func (u *UI) settings(s *registry.Site) {
	slug := s.Slug
	set := func(key, value string) func() {
		return func() {
			u.run(slug+": "+key+"="+value, true, func(a *app.App) (string, error) {
				return "", a.SetSiteValue(u.ctx, slug, key, value)
			})
		}
	}
	ask := func(key, label, start string) func() {
		return func() {
			u.showForm(slug+": "+key, tr("tui.save"), []field{{label: label, value: start, width: 24}},
				func(v []string) { set(key, v[0])() })
		}
	}
	var items []menuItem
	if s.Type == registry.TypePHP {
		if cfg, err := u.app.Config(); err == nil {
			for _, v := range cfg.PHP.Versions {
				if v != s.PHP.Version {
					items = append(items, menuItem{"", tr("tui.settings.php", v, s.PHP.Version), set("php", v)})
				}
			}
		}
	}
	next := map[bool]string{true: "off", false: "on"}
	cronVerb := tr("tui.turn_on")
	if s.Cron.Enabled {
		cronVerb = tr("tui.turn_off")
	}
	overlap := tr("tui.settings.allow")
	if s.Cron.Overlapping {
		overlap = tr("tui.settings.forbid")
	}
	items = append(items,
		menuItem{"M", tr("tui.settings.memory", s.Memory), ask("memory", tr("tui.settings.memory_label"), s.Memory)},
		menuItem{"w", tr("tui.settings.webroot"), ask("webroot", tr("tui.settings.webroot_label"), s.Webroot)},
		menuItem{"c", tr("tui.settings.cron", cronVerb), set("cron", next[s.Cron.Enabled])},
		menuItem{"o", tr("tui.settings.overlapping", overlap), set("overlapping", next[s.Cron.Overlapping])},
	)
	u.showMenu(tr("tui.settings.title", slug), items)
}

func (u *UI) git(s *registry.Site) {
	slug := s.Slug
	connect := func() {
		url, branch := "", "main"
		if s.Git != nil {
			url, branch = s.Git.URL, s.Git.Branch
		}
		u.showForm(tr("tui.git.title", slug), tr("tui.git.connect_button"), []field{
			{label: tr("tui.git.url"), value: url, hint: tr("tui.git.url_hint"), width: 50},
			{label: tr("tui.git.branch"), value: branch, width: 20},
		}, func(v []string) {
			u.run(tr("tui.run.git", slug), true, func(a *app.App) (string, error) {
				info, err := a.ConnectGit(u.ctx, slug, v[0], v[1])
				if err != nil {
					return "", err
				}
				var b strings.Builder
				if info.PublicKey != "" {
					b.WriteString(tr("tui.git.key_text", info.PublicKey))
				}
				if info.Access != nil {
					b.WriteString(tr("tui.git.no_access", info.Access))
				} else {
					b.WriteString(tr("tui.git.access_ok"))
				}
				return b.String(), nil
			})
		})
	}
	if s.Git == nil {
		u.showMenu(tr("tui.git.title", slug), []menuItem{{"c", tr("tui.git.connect"), connect}})
		return
	}
	u.showMenu(tr("tui.git.title_url", slug, s.Git.URL, s.Git.Branch), []menuItem{
		{"u", tr("tui.act.deploy"), func() { u.deploy(slug, app.DeployOptions{}) }},
		{"s", tr("tui.git.state"), func() {
			u.run(tr("tui.run.git", slug), false, func(a *app.App) (string, error) {
				st, err := a.GitState(u.ctx, slug)
				if err != nil {
					return "", err
				}
				var b bytes.Buffer
				view.GitStatus(&b, st)
				if err := a.CheckGit(u.ctx, slug); err != nil {
					b.WriteString(tr("tui.git.state_no_access", err, a.DeployKey(slug)))
				} else {
					b.WriteString(tr("tui.git.state_access"))
				}
				return b.String(), nil
			})
		}},
		{"k", tr("tui.git.show_key"), func() {
			key := u.app.DeployKey(slug)
			if key == "" {
				key = tr("tui.git.no_key")
			}
			u.showOutput(tr("tui.git.key_title", slug), key, false, nil)
		}},
		{"c", tr("tui.git.change"), connect},
		{"a", tr("tui.git.attach"), func() { u.deploy(slug, app.DeployOptions{Attach: true}) }},
		{"x", tr("tui.git.disconnect"), func() {
			u.run(tr("tui.run.git", slug), true, func(a *app.App) (string, error) { return "", a.DisconnectGit(slug) })
		}},
	})
}

func (u *UI) mail(s *registry.Site) {
	slug := s.Slug
	if s.Type != registry.TypePHP {
		u.flash(tr("tui.mail.php_only"))
		return
	}
	mode := func(mode registry.MailMode) func() {
		return func() {
			u.run(tr("tui.run.mail", slug), true, func(a *app.App) (string, error) {
				return "", a.SetSiteMail(u.ctx, slug, app.SiteMailOptions{Mode: mode})
			})
		}
	}
	state, _, _ := u.app.MailState(slug)
	u.showMenu(tr("tui.mail.title", slug, state), []menuItem{
		{"t", tr("tui.mail.test"), func() {
			u.showForm(tr("tui.mail.test_title", slug), tr("tui.mail.send"), []field{{label: tr("tui.mail.to"), width: 36}},
				func(v []string) {
					u.run(tr("tui.mail.test_title", slug), false, func(a *app.App) (string, error) {
						log, err := a.TestMail(u.ctx, slug, v[0])
						if err == nil {
							log += "\n" + tr("tui.mail.sent", v[0])
						}
						return log, err
					})
				})
		}},
		{"s", tr("tui.mail.server"), mode(registry.MailServer)},
		{"o", tr("tui.mail.off"), mode(registry.MailOff)},
		{"h", tr("tui.mail.own"), func() { u.showOutput(tr("tui.mail.own_title"), tr("tui.mail.own_text", slug), false, nil) }},
	})
}
