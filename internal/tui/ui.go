// Package tui is the menu of sitectl in the terminal (tview): the table of sites with the card of the selected one,
// dialogs in the middle of the screen, the function keys at the bottom. It calls the same app functions as the command
// line; nothing is done here that the commands can not do. Every text comes from the i18n catalog.
package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/i18n"
	"github.com/shestakov2103/sitectl/internal/system"
	"github.com/shestakov2103/sitectl/internal/view"
)

var tr = i18n.T

// Colors of the theme: one accent, gray for what is secondary.
var (
	accent    = tcell.NewRGBColor(0x5f, 0xaf, 0xff)
	muted     = tcell.NewRGBColor(0x80, 0x84, 0x96)
	fieldBg   = tcell.NewRGBColor(0x3a, 0x3c, 0x4c) // fields and inactive buttons, clearly lighter than a window
	listBg    = tcell.NewRGBColor(0x2a, 0x2c, 0x38) // the open list of a drop-down
	borderCol = tcell.NewRGBColor(0x58, 0x58, 0x68)
	// dialogBg fills the windows: without it the main screen shows through them
	dialogBg = tcell.NewRGBColor(0x1c, 0x1c, 0x24)
)

func theme() {
	tview.Styles.PrimitiveBackgroundColor = tcell.ColorDefault
	tview.Styles.ContrastBackgroundColor = fieldBg
	tview.Styles.MoreContrastBackgroundColor = fieldBg
	tview.Styles.BorderColor = borderCol
	tview.Styles.TitleColor = accent
	tview.Styles.GraphicsColor = borderCol
	tview.Styles.PrimaryTextColor = tcell.ColorDefault
	tview.Styles.SecondaryTextColor = accent
	tview.Styles.TertiaryTextColor = muted
	tview.Styles.InverseTextColor = tcell.ColorBlack
	tview.Styles.ContrastSecondaryTextColor = accent
}

// UI is the whole menu.
type UI struct {
	ctx context.Context
	app *app.App
	tv  *tview.Application

	pages         *tview.Pages
	body          *tview.Flex
	main          *tview.Flex
	headerLeft    *tview.TextView
	headerRight   *tview.TextView
	table         *tview.Table
	card          *tview.TextView
	status        *tview.TextView
	keys          *tview.TextView
	width, height int

	sites  []app.SiteStatus
	cards  map[string]*card
	busy   string
	stack  []dialog
	logs   *logView
	server bool // the machine is the server: /proc is read for the header

	// exec runs a program in the terminal (editor, shell); tests replace it
	exec func(c *exec.Cmd) error
	now  func() time.Time
}

// Run opens the menu and returns when the user quits or ctx ends.
func Run(ctx context.Context, a *app.App) error {
	i18n.SetLang(i18n.FromEnv())
	u := New(ctx, a)
	u.server = runtime.GOOS == "linux" && os.Getenv("SITECTL_ROOT") == ""
	go func() {
		<-ctx.Done()
		u.tv.Stop()
	}()
	return u.tv.Run()
}

// New builds the menu over an app; Run or a test screen starts it.
func New(ctx context.Context, a *app.App) *UI {
	theme()
	u := &UI{ctx: ctx, app: a, tv: tview.NewApplication(), cards: map[string]*card{}, now: time.Now}
	u.exec = func(c *exec.Cmd) error {
		var err error
		u.tv.Suspend(func() {
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			err = c.Run()
		})
		return err
	}

	u.headerLeft = tview.NewTextView().SetDynamicColors(true)
	u.headerRight = tview.NewTextView().SetDynamicColors(true).SetTextAlign(tview.AlignRight)
	header := tview.NewFlex().AddItem(u.headerLeft, 0, 1, false).AddItem(u.headerRight, 0, 2, false)

	u.table = tview.NewTable().SetSelectable(true, false).SetFixed(1, 0)
	u.table.SetBorder(true).SetTitle(" "+tr("tui.sites")+" ").SetBorderPadding(0, 0, 1, 1)
	u.table.SetSelectedStyle(tcell.StyleDefault.Background(accent).Foreground(tcell.ColorBlack))
	u.table.SetSelectionChangedFunc(func(row, _ int) { u.showCard() })

	u.card = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	u.card.SetBorder(true).SetBorderPadding(0, 0, 1, 1)

	u.body = tview.NewFlex().AddItem(u.table, 0, 5, true).AddItem(u.card, 0, 6, false)
	u.status = tview.NewTextView().SetDynamicColors(true)
	u.keys = tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetWordWrap(true).SetRegions(true)
	u.keys.SetHighlightedFunc(u.clickKey)
	u.keys.SetText(u.keyLine())

	u.main = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(header, 1, 0, false).AddItem(u.body, 0, 1, true).
		AddItem(u.status, 1, 0, false).AddItem(u.keys, 1, 0, false)
	u.pages = tview.NewPages().AddPage("main", u.main, true, true)

	// the mouse: rows of the table, items of menus, buttons and the keys at the bottom are clickable. A click on the
	// card, the header or the keys gives the focus back to the table: the arrows keep moving between sites.
	u.tv.SetRoot(u.pages, true).SetFocus(u.table).EnableMouse(true)
	for _, p := range []*tview.TextView{u.card, u.keys, u.status, u.headerLeft, u.headerRight} {
		p.SetFocusFunc(u.backToTable)
	}
	u.tv.SetInputCapture(u.capture)
	u.tv.SetBeforeDrawFunc(func(s tcell.Screen) bool {
		u.width, u.height = s.Size()
		dir := tview.FlexColumn
		if u.width < 100 {
			dir = tview.FlexRow // a narrow terminal: the card under the table
		}
		u.body.SetDirection(dir)
		// the function keys wrap to a second line when the terminal is narrow
		lines := 1
		if tview.TaggedStringWidth(u.keyLine()) > u.width {
			lines = 2
		}
		u.main.ResizeItem(u.keys, lines, 0)
		return false
	})
	u.headerLeft.SetText(" [::b]sitectl[::-]")
	u.reload()
	return u
}

// keyLine is the line of function keys at the bottom; each key is a region, a click on it acts like the key (the F
// keys of a Mac need Fn, a click does not).
func (u *UI) keyLine() string {
	var b strings.Builder
	for i, k := range fkeys {
		fmt.Fprintf(&b, `["k%d"] [#5fafff::b]%s[-::-] %s [""]`, i, k.name, tr(k.label))
	}
	return b.String()
}

// backToTable moves the focus to the table once the current event is handled, unless a window opened meanwhile.
func (u *UI) backToTable() {
	go u.tv.QueueUpdateDraw(func() {
		if name, _ := u.pages.GetFrontPage(); name == "main" && len(u.stack) == 0 {
			u.tv.SetFocus(u.table)
		}
	})
}

// clickKey runs the key clicked in the bottom line, when the list is in front and nothing runs.
func (u *UI) clickKey(added, _, _ []string) {
	if len(added) == 0 {
		return
	}
	u.keys.Highlight() // the line does not stay highlighted
	var i int
	if _, err := fmt.Sscanf(added[0], "k%d", &i); err != nil || i < 0 || i >= len(fkeys) {
		return
	}
	if name, _ := u.pages.GetFrontPage(); name != "main" || u.busy != "" {
		return
	}
	u.flash("")
	u.act(fkeys[i].action)
}

// fkeys are the function keys of the bottom line and what each does on the list.
var fkeys = []struct{ name, label, action string }{
	{"F1", "tui.key.help", "?"}, {"F2", "tui.key.actions", "enter"}, {"F3", "tui.key.logs", "l"},
	{"F4", "tui.key.edit", "e"}, {"F5", "tui.key.restart", "r"}, {"F6", "tui.key.toggle", "s"},
	{"F7", "tui.key.new", "a"}, {"F8", "tui.key.delete", "D"}, {"F9", "tui.key.menu", "f9"},
	{"F10", "tui.key.quit", "q"},
}

// keyName turns a key event into the name the actions use: a letter, "enter", "f1"…"f10"; digits 1–0 stand for the
// F keys, which some terminals keep for themselves.
func keyName(ev *tcell.EventKey) string {
	switch ev.Key() {
	case tcell.KeyEnter:
		return "enter"
	case tcell.KeyRune:
		r := ev.Rune()
		if r >= '0' && r <= '9' {
			i := int(r - '1')
			if r == '0' {
				i = 9
			}
			return fkeys[i].action
		}
		return string(r)
	}
	if ev.Key() >= tcell.KeyF1 && ev.Key() <= tcell.KeyF10 {
		return fkeys[ev.Key()-tcell.KeyF1].action
	}
	return ""
}

// capture sees every key first: Ctrl+C quits, a running action blocks the rest, the list gets its keys here.
func (u *UI) capture(ev *tcell.EventKey) *tcell.EventKey {
	if ev.Key() == tcell.KeyCtrlC {
		u.tv.Stop()
		return nil
	}
	if u.busy != "" {
		return nil
	}
	if name, _ := u.pages.GetFrontPage(); name != "main" {
		return ev // dialogs and the logs handle their own keys
	}
	key := keyName(ev)
	if key == "" {
		return ev // arrows, PgUp, Home: the table moves
	}
	u.flash("")
	if u.act(key) {
		return nil
	}
	return ev
}

func (u *UI) flash(text string) {
	u.status.SetText(" " + text)
}

// selected is the site under the cursor of the table.
func (u *UI) selected() *app.SiteStatus {
	row, _ := u.table.GetSelection()
	if row < 1 || row > len(u.sites) {
		return nil
	}
	return &u.sites[row-1]
}

// reload reads the sites and the state of the server again, in the background.
func (u *UI) reload() {
	go func() {
		sites, err := u.app.Status(u.ctx)
		head := u.headerState()
		u.tv.QueueUpdateDraw(func() {
			u.headerRight.SetText(head)
			if err != nil {
				u.flash("[red]" + tview.Escape(err.Error()))
				return
			}
			u.fillTable(sites)
		})
	}()
}

func (u *UI) headerState() string {
	cfg, err := u.app.Config()
	if err != nil {
		return ""
	}
	dot := func(name string) string {
		st, err := u.app.Docker.Inspect(u.ctx, name)
		switch {
		case err != nil || !st.Exists:
			return "[red]●[-]"
		case st.Running():
			return "[green]●[-]"
		}
		return "[yellow]●[-]"
	}
	parts := []string{"Traefik " + dot(cfg.Stack.Traefik), "MySQL " + dot(cfg.Stack.MySQL)}
	if u.server {
		if h, err := system.ReadHostStats("/proc", u.app.Layout.SitesDir); err == nil {
			parts = append(parts, tr("tui.header.ram", view.Bytes(h.MemTotal-h.MemAvailable), view.Bytes(h.MemTotal)),
				tr("tui.header.disk", view.Bytes(h.DiskAvailable)))
		}
	}
	host, _ := os.Hostname()
	return strings.Join(parts, "  [gray]·[-]  ") + "  [gray]· " + tview.Escape(host) + "[-] "
}

// fillTable shows the sites, keeping the selected one selected.
func (u *UI) fillTable(sites []app.SiteStatus) {
	keep := ""
	if s := u.selected(); s != nil {
		keep = s.Slug
	}
	u.sites = sites
	u.cards = map[string]*card{}
	u.table.Clear()
	for i, h := range []string{"", "tui.col.site", "tui.col.domain", "tui.col.type", "tui.col.state"} {
		text := ""
		if h != "" {
			text = tr(h)
		}
		u.table.SetCell(0, i, tview.NewTableCell(text).SetTextColor(muted).SetSelectable(false))
	}
	sel := 1
	for r, s := range sites {
		domain, kind := tr("tui.broken_yaml"), ""
		if s.Site != nil {
			domain, kind = s.Site.Domains.Primary, string(s.Site.Type)
		}
		u.table.SetCell(r+1, 0, tview.NewTableCell(stateDot(s)))
		u.table.SetCell(r+1, 1, tview.NewTableCell(tview.Escape(s.Slug)))
		u.table.SetCell(r+1, 2, tview.NewTableCell(tview.Escape(domain)).SetExpansion(1))
		u.table.SetCell(r+1, 3, tview.NewTableCell(kind))
		u.table.SetCell(r+1, 4, tview.NewTableCell(stateWord(s)))
		if s.Slug == keep {
			sel = r + 1
		}
	}
	if len(sites) == 0 {
		u.table.SetCell(1, 1, tview.NewTableCell(tr("tui.no_sites")).SetTextColor(muted).SetSelectable(false))
		u.card.SetTitle("")
		u.card.SetText("")
		return
	}
	u.table.Select(sel, 0)
	u.showCard()
}

func stateDot(s app.SiteStatus) string {
	switch {
	case s.Site == nil:
		return "[red]![-]"
	case !s.Site.Enabled:
		return "[gray]○[-]"
	case s.State == "running":
		return "[green]●[-]"
	case s.State == "starting":
		return "[yellow]●[-]"
	}
	return "[red]●[-]"
}

func stateWord(s app.SiteStatus) string {
	if s.Site != nil && !s.Site.Enabled {
		return "[gray]" + tr("tui.state.off") + "[-]"
	}
	return view.State(s.State)
}
