package tui

import (
	"fmt"
	"strings"

	"github.com/rivo/tview"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/i18n"
	"github.com/shestakov2103/sitectl/internal/project"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/view"
)

// card is what the right side shows about the selected site; it is read in the background.
type card struct {
	info   app.SiteInfo
	cron   app.CronInfo
	access app.AccessInfo
	err    error
}

// showCard shows the card of the selected site, reading it first if it is not known yet.
func (u *UI) showCard() {
	st := u.selected()
	if st == nil {
		return
	}
	u.card.SetTitle(" " + tview.Escape(st.Slug) + " ")
	if st.Site == nil {
		u.card.SetText("[red]" + tview.Escape(fmt.Sprint(st.Err)) + "[-]\n\n" + tr("tui.card.fix_yaml"))
		return
	}
	u.card.SetTitle(" " + tview.Escape(st.Slug+" · "+st.Site.Domains.Primary) + " ")
	c, ok := u.cards[st.Slug]
	u.card.SetText(u.cardText(*st, c))
	u.card.ScrollToBeginning()
	if ok {
		return
	}
	u.cards[st.Slug] = nil
	slug := st.Slug
	go func() {
		c := &card{}
		c.info, c.err = u.app.SiteInfo(u.ctx, slug)
		c.cron, _ = u.app.CronJobs(u.ctx, slug)
		c.access, _ = u.app.Access(slug)
		u.tv.QueueUpdateDraw(func() {
			u.cards[slug] = c
			if cur := u.selected(); cur != nil && cur.Slug == slug {
				u.card.SetText(u.cardText(*cur, c))
			}
		})
	}()
}

func (u *UI) cardText(st app.SiteStatus, c *card) string {
	s := st.Site
	var b strings.Builder
	row := func(k, v string) {
		label := ""
		if k != "" {
			label = tr(k)
		}
		fmt.Fprintf(&b, "[gray]%-10s[-]%s\n", label, v)
	}
	esc := tview.Escape

	state := view.State(st.State)
	if !s.Enabled {
		state = tr("tui.state.off")
	}
	if c != nil && c.err == nil {
		if !c.info.Started.IsZero() {
			state += " " + view.Since(c.info.Started, u.now())
		}
		if c.info.Stat != nil {
			state += " · " + view.Bytes(c.info.Stat.MemUsed) + " / " + view.Bytes(c.info.Stat.MemLimit)
		}
	}
	row("tui.card.state", state)

	if c != nil && c.err == nil {
		for i, cert := range c.info.Certs {
			k := ""
			if i == 0 {
				k = "tui.card.domains"
			}
			row(k, esc(cert.Domain)+" "+u.certMark(cert, s))
		}
	} else {
		row("tui.card.domains", esc(strings.Join(s.Hosts(), ", ")))
	}
	switch s.Type {
	case registry.TypePHP:
		row("tui.card.php", s.PHP.Version+" · "+tr("tui.card.root", project.ContainerWebroot(st.Webroot)))
	case registry.TypeApp:
		row("tui.card.image", esc(s.App.Image))
	default:
		row("tui.card.static", tr("tui.card.root", project.ContainerWebroot(st.Webroot)))
	}

	if c == nil {
		b.WriteString("[gray]" + tr("tui.loading") + "[-]\n")
		return b.String()
	}
	if c.err != nil {
		b.WriteString("[red]" + esc(c.err.Error()) + "[-]\n")
		return b.String()
	}
	if len(c.info.Databases) == 0 {
		row("tui.card.databases", tr("tui.none"))
	}
	for i, db := range c.info.Databases {
		k := ""
		if i == 0 {
			k = "tui.card.databases"
		}
		row(k, esc(db.Name)+" "+view.Bytes(db.Bytes))
	}
	row("tui.card.cron", cronLine(c.cron))
	if g := c.info.Git; g != nil {
		state := tr("tui.git.not_cloned")
		if g.Cloned {
			state = esc(g.Commit)
			if len(g.Changes) == 0 {
				state += " · " + tr("tui.git.clean")
			} else {
				state += " · [yellow]" + i18n.N("tui.git.changes", len(g.Changes)) + "[-]"
			}
		}
		row("tui.card.git", esc(g.Branch)+" @ "+state)
	} else {
		row("tui.card.git", tr("tui.git.none"))
	}
	row("tui.card.access", tr("tui.card.access_value", onOff(c.access.SFTP), onOff(c.access.Shell)))
	mail := esc(c.info.Mail)
	if !c.info.MailWorks && s.Type == registry.TypePHP && s.Mail.Mode != registry.MailOff {
		mail = "[yellow]" + mail + "[-]"
	}
	row("tui.card.mail", mail)
	if c.info.FilesSize >= 0 {
		row("tui.card.files", view.Bytes(c.info.FilesSize))
	}
	return b.String()
}

func onOff(on bool) string {
	if on {
		return tr("tui.on")
	}
	return tr("tui.off")
}

func (u *UI) certMark(c app.Cert, s *registry.Site) string {
	prefix := ""
	for _, al := range s.Domains.Aliases {
		if al.Host == c.Domain && al.Mode == registry.AliasRedirect {
			prefix = tr("tui.cert.redirect") + " "
		}
	}
	switch {
	case !c.NotAfter.IsZero() && c.NotAfter.Before(u.now()):
		return prefix + "[red]" + tr("tui.cert.expired") + "[-]"
	case !c.NotAfter.IsZero():
		return prefix + "[green]" + tr("tui.cert.until", c.NotAfter.Local().Format("02.01")) + "[-]"
	}
	return prefix + "[yellow]" + tr("tui.cert.none") + "[-]"
}

func cronLine(c app.CronInfo) string {
	if len(c.Jobs) == 0 {
		return tr("tui.cron.none")
	}
	text := i18n.N("tui.cron.jobs", len(c.Jobs))
	if !c.Enabled {
		return text + " · [yellow]" + tr("tui.cron.off") + "[-]"
	}
	var last app.CronJob
	for _, j := range c.Jobs {
		if j.Last.After(last.Last) {
			last = j
		}
	}
	if !last.Last.IsZero() {
		mark := "[green]✓[-]"
		if last.LastFailed {
			mark = "[red]✗[-]"
		}
		text += " · " + tr("tui.cron.last", last.Last.Local().Format("15:04")) + " " + mark
	}
	return text
}
