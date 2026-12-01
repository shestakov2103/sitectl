package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/project"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/view"
)

var (
	titleStyle = lipgloss.NewStyle().Bold(true)
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	badStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	selStyle   = lipgloss.NewStyle().Reverse(true)
	boxStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	keyStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
)

// card is what the right side shows about the selected site.
type card struct {
	info   app.SiteInfo
	cron   app.CronInfo
	access app.AccessInfo
	err    error
}

func (m Model) loadCard() tea.Cmd {
	s := m.selected()
	if s == nil || s.Site == nil {
		return nil
	}
	if _, ok := m.cards[s.Slug]; ok {
		return nil
	}
	slug, a, ctx := s.Slug, m.app, m.ctx
	return func() tea.Msg {
		c := &card{}
		c.info, c.err = a.SiteInfo(ctx, slug)
		c.cron, _ = a.CronJobs(ctx, slug)
		c.access, _ = a.Access(slug)
		return cardMsg{slug: slug, card: c}
	}
}

func (m Model) View() string {
	switch m.mode {
	case modeOutput:
		return m.viewOutput()
	case modeLogs:
		return m.viewLogs()
	}
	top, cols := m.topBar()
	body := m.viewList()
	switch m.mode {
	case modeMenu:
		body = m.viewMenu()
	case modePrompt:
		body = m.viewPrompt()
	}
	screen := top + "\n" + body + "\n" + m.footer()
	if m.mode == modeBar && m.bar != nil {
		screen = overlay(screen, m.dropdown(), cols[min(m.bar.menu, len(cols)-1)], 1)
	}
	return screen
}

func (m Model) footer() string {
	var b strings.Builder
	switch {
	case m.busy != "":
		b.WriteString(m.spin.View() + " " + m.busy + "…")
	case m.flash != "":
		b.WriteString(m.flash)
	}
	b.WriteString("\n")
	switch m.mode {
	case modeMenu, modePrompt:
		b.WriteString(dimStyle.Render("↑↓ выбрать  Enter — выполнить  Esc — назад"))
	case modeBar:
		b.WriteString(dimStyle.Render("←→ меню  ↑↓ пункт  Enter — выполнить  Esc — закрыть"))
	default:
		b.WriteString(m.bottomBar())
	}
	return b.String()
}

func (m Model) viewList() string {
	if m.err != nil {
		return badStyle.Render("Ошибка: "+m.err.Error()) + "\n"
	}
	if len(m.sites) == 0 {
		return titleStyle.Render("Сайты") + "\n\nСайтов нет. a — добавить первый.\n"
	}
	var left strings.Builder
	left.WriteString(titleStyle.Render("Сайты") + "\n")
	for i, s := range m.sites {
		dot, kind, domain := stateDot(s), "", ""
		if s.Site != nil {
			kind, domain = string(s.Site.Type), s.Site.Domains.Primary
		} else {
			domain = "ошибка в site.yaml"
		}
		line := fmt.Sprintf("%s %-12s %-26s %-6s", dot, s.Slug, cut(domain, 26), kind)
		if i == m.cursor {
			line = selStyle.Render(line)
		}
		left.WriteString(line + "\n")
	}
	right := m.viewCard()
	leftBox := boxStyle.Render(strings.TrimRight(left.String(), "\n"))
	if m.width > 0 && m.width < 110 {
		return leftBox + "\n" + boxStyle.Render(right)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, leftBox, boxStyle.Render(right))
}

func stateDot(s app.SiteStatus) string {
	switch {
	case s.Site == nil:
		return badStyle.Render("!")
	case !s.Site.Enabled:
		return dimStyle.Render("○")
	case s.State == "running":
		return okStyle.Render("●")
	case s.State == "starting":
		return warnStyle.Render("●")
	}
	return badStyle.Render("●")
}

func (m Model) viewCard() string {
	st := m.selected()
	if st == nil {
		return ""
	}
	if st.Site == nil {
		return titleStyle.Render(st.Slug) + "\n" + badStyle.Render(fmt.Sprint(st.Err)) + "\n\ne — исправить site.yaml"
	}
	s := st.Site
	var b strings.Builder
	b.WriteString(titleStyle.Render(s.Slug+" · "+s.Domains.Primary) + "\n")
	row := func(k, v string) { fmt.Fprintf(&b, "%-10s%s\n", k, v) }

	c := m.cards[s.Slug]
	state := view.State(st.State)
	if !s.Enabled {
		state = "выключен"
	}
	if c != nil && c.err == nil {
		if !c.info.Started.IsZero() {
			state += " " + view.Since(c.info.Started, m.now())
		}
		if c.info.Stat != nil {
			state += " · " + view.Bytes(c.info.Stat.MemUsed) + " / " + view.Bytes(c.info.Stat.MemLimit)
		}
	}
	row("Статус", state)

	if c != nil && c.err == nil {
		for i, cert := range c.info.Certs {
			k := ""
			if i == 0 {
				k = "Домены"
			}
			row(k, cert.Domain+" "+certMark(cert, s, m))
		}
	} else {
		row("Домены", strings.Join(s.Hosts(), ", "))
	}

	switch s.Type {
	case registry.TypePHP:
		row("PHP", s.PHP.Version+" · корень "+project.ContainerWebroot(st.Webroot))
	case registry.TypeApp:
		row("Образ", s.App.Image)
	default:
		row("Статика", "корень "+project.ContainerWebroot(st.Webroot))
	}

	if c == nil {
		b.WriteString(dimStyle.Render("загрузка…") + "\n")
		return strings.TrimRight(b.String(), "\n")
	}
	if c.err != nil {
		b.WriteString(badStyle.Render(c.err.Error()) + "\n")
		return strings.TrimRight(b.String(), "\n")
	}
	if len(c.info.Databases) == 0 {
		row("Базы", "нет")
	}
	for i, db := range c.info.Databases {
		k := ""
		if i == 0 {
			k = "Базы"
		}
		row(k, db.Name+" "+view.Bytes(db.Bytes))
	}
	row("Cron", cronLine(c.cron, m))
	if g := c.info.Git; g != nil {
		state := "не получен"
		if g.Cloned {
			state = g.Commit
			if len(g.Changes) == 0 {
				state += " · чисто"
			} else {
				state += " · " + warnStyle.Render("правки: "+app.Files(len(g.Changes)))
			}
		}
		row("Git", g.Branch+" @ "+cut(state, 50))
	} else {
		row("Git", "не подключён")
	}
	onOff := map[bool]string{true: "вкл", false: "выкл"}
	row("Доступ", "SFTP "+onOff[c.access.SFTP]+" · shell "+onOff[c.access.Shell])
	mail := c.info.Mail
	if !c.info.MailWorks && s.Type == registry.TypePHP && s.Mail.Mode != registry.MailOff {
		mail = warnStyle.Render(mail)
	}
	row("Почта", mail)
	if c.info.FilesSize >= 0 {
		row("Файлы", view.Bytes(c.info.FilesSize))
	}
	return strings.TrimRight(b.String(), "\n")
}

func certMark(c app.Cert, s *registry.Site, m Model) string {
	redirect := false
	for _, al := range s.Domains.Aliases {
		redirect = redirect || (al.Host == c.Domain && al.Mode == registry.AliasRedirect)
	}
	prefix := ""
	if redirect {
		prefix = "→ основной "
	}
	switch {
	case !c.NotAfter.IsZero() && c.NotAfter.Before(m.now()):
		return prefix + badStyle.Render("✗ истёк")
	case !c.NotAfter.IsZero():
		return prefix + okStyle.Render("✓ до "+c.NotAfter.Local().Format("02.01"))
	}
	return prefix + warnStyle.Render("нет сертификата")
}

func cronLine(c app.CronInfo, m Model) string {
	if len(c.Jobs) == 0 {
		return "нет задач"
	}
	text := count(len(c.Jobs), "задача", "задачи", "задач")
	if !c.Enabled {
		return text + " · " + warnStyle.Render("выключен")
	}
	var last app.CronJob
	for _, j := range c.Jobs {
		if j.Last.After(last.Last) {
			last = j
		}
	}
	if !last.Last.IsZero() {
		mark := okStyle.Render("✓")
		if last.LastFailed {
			mark = badStyle.Render("✗")
		}
		text += " · последний " + last.Last.Local().Format("15:04") + " " + mark
	}
	return text
}

func (m Model) viewMenu() string {
	mn := m.menu
	width := 0
	for _, it := range mn.items {
		width = max(width, lipgloss.Width(it.label))
	}
	var b strings.Builder
	b.WriteString(titleStyle.Render(mn.title) + "\n")
	for i, it := range mn.items {
		if it.act == nil {
			b.WriteString("\n" + dimStyle.Render(strings.ToUpper(it.label)) + "\n")
			continue
		}
		label := it.label + strings.Repeat(" ", width-lipgloss.Width(it.label))
		if i == mn.cursor {
			label = selStyle.Render(" " + label + " ")
		} else {
			label = " " + label + " "
		}
		key := ""
		if it.key != "" && it.key != "esc" {
			key = "  " + keyStyle.Render(it.key)
		}
		b.WriteString(label + key + "\n")
	}
	if mn.title != "" && strings.HasPrefix(mn.title, "Действия") {
		b.WriteString("\n" + dimStyle.Render("клавиша справа работает и из списка сайтов"))
	}
	return boxStyle.Render(strings.TrimRight(b.String(), "\n"))
}

func (m Model) viewPrompt() string {
	p := m.prompt
	f := p.fields[p.step]
	var b strings.Builder
	b.WriteString(titleStyle.Render(p.title))
	if len(p.fields) > 1 {
		b.WriteString(dimStyle.Render(fmt.Sprintf("  (%d из %d)", p.step+1, len(p.fields))))
	}
	b.WriteString("\n\n" + f.label + "\n" + p.input.View() + "\n")
	if f.hint != "" {
		b.WriteString(dimStyle.Render(f.hint) + "\n")
	}
	if p.errMsg != "" {
		b.WriteString(badStyle.Render(p.errMsg) + "\n")
	}
	return boxStyle.Render(strings.TrimRight(b.String(), "\n"))
}

func (m Model) viewOutput() string {
	o := m.output
	title := titleStyle.Render(o.title)
	if o.failed {
		title = badStyle.Render(o.title)
	}
	lines := strings.Split(o.text, "\n")
	end := min(len(lines), o.scroll+m.bodyHeight())
	body := strings.Join(lines[min(o.scroll, len(lines)):end], "\n")
	hint := "Enter — закрыть"
	if o.then != nil {
		hint = "Enter — дальше"
	}
	if len(lines) > m.bodyHeight() {
		hint += "  ↑↓ PgUp PgDn — прокрутка"
	}
	return title + "\n\n" + body + "\n\n" + dimStyle.Render(hint)
}

func (m Model) viewLogs() string {
	lv := m.logs
	names := map[string]string{"": "все", "error": "ошибки", "cron": "cron", "access": "запросы", "mail": "почта"}
	head := titleStyle.Render("Логи "+lv.slug) + " · " + names[string(lv.kind)]
	if lv.follow {
		head += " · " + okStyle.Render("слежу")
	}
	if lv.err != nil {
		return head + "\n\n" + badStyle.Render(lv.err.Error()) + "\n\n" + dimStyle.Render("Esc — назад")
	}
	lines := strings.Split(strings.TrimRight(lv.text, "\n"), "\n")
	end := min(len(lines), lv.scroll+m.bodyHeight())
	body := strings.Join(lines[min(lv.scroll, len(lines)):end], "\n")
	if strings.TrimSpace(lv.text) == "" {
		body = dimStyle.Render("строк нет")
	}
	keys := "a все  e ошибки  c cron  w запросы  m почта  f следить  r обновить  ↑↓ PgUp PgDn g G  Esc назад"
	return head + "\n\n" + body + "\n\n" + dimStyle.Render(keys)
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
