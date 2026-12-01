package tui

import (
	"context"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/logs"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// logView is the log of a site on the whole screen; follow reads it again every two seconds.
type logView struct {
	slug   string
	kind   logs.Kind
	follow bool
	stop   context.CancelFunc
	head   *tview.TextView
	body   *tview.TextView
}

func (u *UI) openLogs(slug string) {
	lv := &logView{slug: slug}
	lv.head = tview.NewTextView().SetDynamicColors(true)
	lv.body = tview.NewTextView().SetDynamicColors(true).SetScrollable(true).SetWrap(false)
	lv.body.SetBorder(true).SetBorderPadding(0, 0, 1, 1)
	keys := tview.NewTextView().SetDynamicColors(true).SetText(tr("tui.logs.keys"))
	page := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(lv.head, 1, 0, false).AddItem(lv.body, 0, 1, true).
		AddItem(keys, 1, 0, false)
	u.logs = lv
	lv.body.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch {
		case ev.Key() == tcell.KeyEscape || ev.Rune() == 'q':
			u.closeLogs()
		case ev.Rune() == 'f':
			lv.follow = !lv.follow
			if lv.follow {
				u.followLogs()
			} else if lv.stop != nil {
				lv.stop()
			}
			u.logsHead()
		case ev.Rune() == 'r':
			u.readLogs()
		case strings.ContainsRune("aecwm", ev.Rune()) && ev.Rune() != 0:
			lv.kind = map[rune]logs.Kind{'a': "", 'e': logs.Error, 'c': logs.Cron, 'w': logs.Access, 'm': logs.Mail}[ev.Rune()]
			u.logsHead()
			u.readLogs()
		default:
			return ev
		}
		return nil
	})
	u.pages.AddPage("logs", page, true, true)
	u.tv.SetFocus(lv.body)
	u.logsHead()
	u.readLogs()
}

func (u *UI) closeLogs() {
	if u.logs != nil && u.logs.stop != nil {
		u.logs.stop()
	}
	u.logs = nil
	u.pages.RemovePage("logs")
	u.tv.SetFocus(u.table)
}

func (u *UI) logsHead() {
	lv := u.logs
	names := map[logs.Kind]string{"": "tui.logs.all", logs.Error: "tui.logs.errors", logs.Cron: "tui.logs.cron",
		logs.Access: "tui.logs.access", logs.Mail: "tui.logs.mail"}
	text := " [::b]" + tr("tui.logs.title", lv.slug) + "[::-] [gray]·[-] " + tr(names[lv.kind])
	if lv.follow {
		text += " [gray]·[-] [green]" + tr("tui.logs.following") + "[-]"
	}
	lv.head.SetText(text)
}

// readLogs reads the log of the site in the background and shows its end.
func (u *UI) readLogs() {
	lv := u.logs
	if lv == nil {
		return
	}
	slug, kind := lv.slug, lv.kind
	go func() {
		f := logs.Filter{}
		if kind != "" {
			f.Kinds = []logs.Kind{kind}
		}
		var b strings.Builder
		ctx, cancel := context.WithTimeout(u.ctx, 15*time.Second)
		defer cancel()
		err := u.app.Logs(ctx, slug, app.LogOptions{Tail: 2000, Filter: f}, &b)
		u.tv.QueueUpdateDraw(func() {
			if u.logs != lv {
				return // closed meanwhile
			}
			switch {
			case err != nil:
				lv.body.SetText("[red]" + tview.Escape(err.Error()) + "[-]")
			case strings.TrimSpace(b.String()) == "":
				lv.body.SetText("[gray]" + tr("tui.logs.empty") + "[-]")
			default:
				lv.body.SetText(tview.Escape(strings.TrimRight(b.String(), "\n")))
				lv.body.ScrollToEnd()
			}
		})
	}()
}

func (u *UI) followLogs() {
	lv := u.logs
	ctx, cancel := context.WithCancel(u.ctx)
	lv.stop = cancel
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				u.tv.QueueUpdate(u.readLogs)
			}
		}
	}()
}

// openTopMenu opens the menu of sections over the screen (F9): ←→ between sections, ↑↓ and Enter inside one.
func (u *UI) openTopMenu(i int) {
	sections := u.sections()
	i = (i + len(sections)) % len(sections)
	var titles []string
	for j, s := range sections {
		if j == i {
			titles = append(titles, "[black:#5fafff] "+tr(s.title)+" [-:-]")
		} else {
			titles = append(titles, " "+tr(s.title)+" ")
		}
	}
	list := tview.NewList().ShowSecondaryText(false).SetHighlightFullLine(true).
		SetSelectedBackgroundColor(accent).SetSelectedTextColor(tcell.ColorBlack).SetShortcutColor(accent).
		SetMainTextColor(tcell.ColorWhite)
	list.SetBackgroundColor(dialogBg)
	width := 30
	for _, it := range sections[i].items {
		var r rune
		if len([]rune(it.key)) == 1 {
			r = []rune(it.key)[0]
		}
		act := it.act
		list.AddItem(it.label, "", r, func() {
			u.pages.RemovePage("topmenu")
			u.tv.SetFocus(u.table)
			act()
		})
		width = max(width, len([]rune(it.label))+14)
	}
	list.SetBorder(true).SetTitle(strings.Join(titles, "")).SetTitleAlign(tview.AlignLeft)
	list.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEscape, tcell.KeyF9, tcell.KeyF10:
			u.pages.RemovePage("topmenu")
			u.tv.SetFocus(u.table)
			return nil
		case tcell.KeyLeft:
			u.pages.RemovePage("topmenu")
			u.openTopMenu(i - 1)
			return nil
		case tcell.KeyRight, tcell.KeyTab:
			u.pages.RemovePage("topmenu")
			u.openTopMenu(i + 1)
			return nil
		}
		return ev
	})
	titleWidth := 0
	for _, s := range sections {
		titleWidth += len([]rune(tr(s.title))) + 2
	}
	width = max(width, titleWidth+4)
	frame := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(nil, 1, 0, false).
		AddItem(tview.NewFlex().AddItem(list, width, 0, true).AddItem(nil, 0, 1, false), len(sections[i].items)+2, 0, true).
		AddItem(nil, 0, 1, false)
	u.pages.AddPage("topmenu", frame, true, true)
	u.tv.SetFocus(list)
}

type section struct {
	title string
	items []menuItem
}

// sections are the menus of F9; the actions of a site are there only when a site is selected.
func (u *UI) sections() []section {
	do := func(key string) func() { return func() { u.act(key) } }
	st := u.selected()
	site := []menuItem{{"a", tr("tui.act.new"), do("a")}}
	var s *registry.Site
	if st != nil && st.Site != nil {
		s = st.Site
		toggle := tr("tui.act.stop")
		if !s.Enabled {
			toggle = tr("tui.act.start")
		}
		site = append(site,
			menuItem{"l", tr("tui.act.logs"), do("l")}, menuItem{"r", tr("tui.act.restart"), do("r")},
			menuItem{"s", toggle, do("s")}, menuItem{"o", tr("tui.act.domains"), do("o")},
			menuItem{"p", tr("tui.act.settings"), do("p")}, menuItem{"e", tr("tui.act.edit"), do("e")},
			menuItem{"t", tr("tui.act.cron"), do("t")}, menuItem{"x", tr("tui.act.shell"), do("x")},
			menuItem{"D", tr("tui.act.delete"), do("D")})
	}
	out := []section{{"tui.section.site", site}}
	if s != nil {
		out = append(out,
			section{"tui.section.db", []menuItem{{"d", tr("tui.act.databases"), do("d")}, {"i", tr("tui.act.dbinfo"), do("i")}}},
			section{"tui.section.access", []menuItem{{"c", tr("tui.act.access"), do("c")}}})
		git := []menuItem{{"g", tr("tui.act.git"), do("g")}}
		if s.Git != nil {
			git = append(git, menuItem{"u", tr("tui.act.deploy"), do("u")})
		}
		out = append(out, section{"tui.section.git", git})
		if s.Type == registry.TypePHP {
			out = append(out, section{"tui.section.mail", []menuItem{{"m", tr("tui.act.mail"), do("m")}}})
		}
	}
	return append(out, section{"tui.section.server", []menuItem{
		{"S", tr("tui.act.server"), do("S")}, {"R", tr("tui.act.reload"), do("R")},
		{"?", tr("tui.act.help"), do("?")}, {"q", tr("tui.act.quit"), do("q")},
	}})
}
