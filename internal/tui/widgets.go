package tui

import (
	"context"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/logs"
)

// menu is a list of actions; an item runs by its key or by Enter.
type menu struct {
	title  string
	items  []menuItem
	cursor int
}

// menuItem is an action; one without act is a heading of a group.
type menuItem struct {
	key   string
	label string
	act   func(Model) (Model, tea.Cmd)
}

func heading(label string) menuItem { return menuItem{label: label} }

// step moves the cursor by dir over the actions, past the headings.
func (mn *menu) step(dir int) {
	for range mn.items {
		mn.cursor = (mn.cursor + dir + len(mn.items)) % len(mn.items)
		if mn.items[mn.cursor].act != nil {
			return
		}
	}
}

func (m Model) openMenu(title string, items []menuItem) (Model, tea.Cmd) {
	m.menu = &menu{title: title, items: items, cursor: -1}
	m.menu.step(1)
	m.mode = modeMenu
	return m, nil
}

func (m Model) updateMenu(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	mn := m.menu
	// the keys of the items first: "k" may be an item, not "up"
	for _, it := range mn.items {
		if it.act != nil && it.key != "" && it.key == k.String() {
			m.mode = modeList
			return it.act(m)
		}
	}
	switch k.String() {
	case "esc", "q":
		m.mode = modeList
	case "up", "k":
		mn.step(-1)
	case "down", "j":
		mn.step(1)
	case "enter":
		if mn.cursor >= 0 && mn.items[mn.cursor].act != nil {
			m.mode = modeList
			return mn.items[mn.cursor].act(m)
		}
	}
	return m, nil
}

// prompt asks for one or more values, one after another; a confirmation asks to type a word.
type prompt struct {
	title  string
	fields []field
	step   int
	input  textinput.Model
	values []string
	errMsg string
	submit func(Model, []string) (Model, tea.Cmd)
}

type field struct {
	label    string
	value    string // the start value
	hint     string // shown under the input
	password bool
	check    func(string) string // "" when fine, else the message
}

func (m Model) ask(title string, fields []field, submit func(Model, []string) (Model, tea.Cmd)) (Model, tea.Cmd) {
	p := &prompt{title: title, fields: fields, submit: submit}
	p.start()
	m.prompt = p
	m.mode = modePrompt
	return m, nil
}

// confirmWord asks to type word before a dangerous action.
func (m Model) confirmWord(title, warning, word string, act func(Model) (Model, tea.Cmd)) (Model, tea.Cmd) {
	return m.ask(title, []field{{label: warning + "\nДля подтверждения введите " + word, check: func(s string) string {
		if s != word {
			return "не совпадает: нужно " + word
		}
		return ""
	}}}, func(m Model, _ []string) (Model, tea.Cmd) { return act(m) })
}

func (p *prompt) start() {
	f := p.fields[p.step]
	in := textinput.New()
	in.SetValue(f.value)
	in.CursorEnd()
	in.Width = 60
	if f.password {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
	}
	in.Cursor.SetMode(cursor.CursorStatic) // no blinking: nothing redraws the screen while the user thinks
	in.Focus()
	p.input = in
	p.errMsg = ""
}

func (m Model) updatePrompt(msg tea.Msg) (tea.Model, tea.Cmd) {
	p := m.prompt
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc":
			m.mode = modeList
			m.flash = p.title + ": отменено"
			return m, nil
		case "enter":
			v := strings.TrimSpace(p.input.Value())
			if f := p.fields[p.step]; f.check != nil {
				if e := f.check(v); e != "" {
					p.errMsg = e
					return m, nil
				}
			}
			p.values = append(p.values, v)
			if p.step+1 < len(p.fields) {
				p.step++
				p.start()
				return m, nil
			}
			m.mode = modeList
			return p.submit(m, p.values)
		}
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return m, cmd
}

// output shows the result of an action; then, if set, opens after it (a choice).
type output struct {
	title  string
	text   string
	failed bool
	scroll int
	then   func(Model) (Model, tea.Cmd)
}

func (m Model) show(title, text string) (Model, tea.Cmd) {
	m.output = &output{title: title, text: text}
	m.mode = modeOutput
	return m, nil
}

func (m Model) updateOutput(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	o := m.output
	lines := strings.Count(o.text, "\n") + 1
	switch k.String() {
	case "up", "k":
		o.scroll = max(0, o.scroll-1)
	case "down", "j":
		o.scroll = min(max(0, lines-m.bodyHeight()), o.scroll+1)
	case "pgup":
		o.scroll = max(0, o.scroll-m.bodyHeight())
	case "pgdown", " ":
		o.scroll = min(max(0, lines-m.bodyHeight()), o.scroll+m.bodyHeight())
	case "enter", "esc", "q":
		m.mode = modeList
		if o.then != nil {
			return o.then(m)
		}
	}
	return m, nil
}

// logView is the log of a site with a filter; follow reads it again every two seconds.
type logView struct {
	slug   string
	kind   logs.Kind // "" all
	text   string
	err    error
	scroll int
	follow bool
}

type (
	logsMsg struct {
		text string
		err  error
	}
	tickMsg struct{}
)

func tick() tea.Cmd { return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tickMsg{} }) }

func (m Model) openLogs(slug string) (Model, tea.Cmd) {
	m.logs = &logView{slug: slug}
	m.mode = modeLogs
	return m, m.readLogs()
}

func (m Model) readLogs() tea.Cmd {
	lv := *m.logs
	a := m.app
	ctx := m.ctx
	return func() tea.Msg {
		f := logs.Filter{}
		if lv.kind != "" {
			f.Kinds = []logs.Kind{lv.kind}
		}
		var b strings.Builder
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		err := a.Logs(cctx, lv.slug, app.LogOptions{Tail: 2000, Filter: f}, &b)
		return logsMsg{text: b.String(), err: err}
	}
}

func (m Model) updateLogs(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	lv := m.logs
	lines := strings.Count(lv.text, "\n")
	page := m.bodyHeight()
	switch k.String() {
	case "esc", "q":
		m.mode = modeList
		lv.follow = false
		return m, nil
	case "up", "k":
		lv.scroll = max(0, lv.scroll-1)
	case "down", "j":
		lv.scroll = min(max(0, lines-page), lv.scroll+1)
	case "pgup":
		lv.scroll = max(0, lv.scroll-page)
	case "pgdown", " ":
		lv.scroll = min(max(0, lines-page), lv.scroll+page)
	case "home", "g":
		lv.scroll = 0
	case "end", "G":
		lv.scroll = max(0, lines-page)
	case "f":
		lv.follow = !lv.follow
		if lv.follow {
			return m, tea.Batch(m.readLogs(), tick())
		}
	case "r":
		return m, m.readLogs()
	case "a", "e", "c", "w", "m":
		lv.kind = map[string]logs.Kind{"a": "", "e": logs.Error, "c": logs.Cron, "w": logs.Access, "m": logs.Mail}[k.String()]
		return m, m.readLogs()
	}
	return m, nil
}
