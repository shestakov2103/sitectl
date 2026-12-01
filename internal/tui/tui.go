// Package tui is the menu of sitectl in the terminal (bubbletea): the list of sites with the card of the selected
// one, and every action on one key. It calls the same app functions as the command line; nothing is done here that
// the commands can not do.
package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/shestakov2103/sitectl/internal/app"
)

// Run opens the menu and returns when the user quits.
func Run(ctx context.Context, a *app.App) error {
	_, err := tea.NewProgram(New(ctx, a), tea.WithAltScreen(), tea.WithContext(ctx)).Run()
	if errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}
	return err
}

type mode int

const (
	modeList mode = iota
	modeMenu
	modePrompt
	modeOutput
	modeLogs
	modeBar
)

// Model is the whole menu.
type Model struct {
	ctx    context.Context
	app    *app.App
	width  int
	height int

	sites  []app.SiteStatus
	cursor int
	cards  map[string]*card
	err    error // the last error of loading the list

	mode   mode
	menu   *menu
	prompt *prompt
	output *output
	logs   *logView
	bar    *barState

	busy  string // what runs now, with a spinner
	spin  spinner.Model
	flash string // one line under the list: the result of the last action

	// exec runs a program in the terminal (editor, shell); tests replace it
	exec func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd
	now  func() time.Time
}

// New returns the menu over an app.
func New(ctx context.Context, a *app.App) Model {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	return Model{
		ctx: ctx, app: a, cards: map[string]*card{}, spin: sp,
		exec: func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd { return tea.ExecProcess(c, done) },
		now:  time.Now,
	}
}

// messages of the work that runs in the background
type (
	sitesMsg struct {
		sites []app.SiteStatus
		err   error
	}
	cardMsg struct {
		slug string
		card *card
	}
	doneMsg struct {
		title  string
		out    string
		err    error
		reload bool
		next   func(Model) (Model, tea.Cmd) // what to open after the result, e.g. a choice after a refused deploy
	}
	execDoneMsg struct {
		after func(Model, error) (Model, tea.Cmd)
		err   error
	}
)

func (m Model) Init() tea.Cmd { return m.loadSites() }

func (m Model) loadSites() tea.Cmd {
	return func() tea.Msg {
		sites, err := m.app.Status(m.ctx)
		return sitesMsg{sites, err}
	}
}

func (m Model) selected() *app.SiteStatus {
	if m.cursor < 0 || m.cursor >= len(m.sites) {
		return nil
	}
	return &m.sites[m.cursor]
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case sitesMsg:
		m.sites, m.err = msg.sites, msg.err
		if m.cursor >= len(m.sites) {
			m.cursor = max(0, len(m.sites)-1)
		}
		m.cards = map[string]*card{}
		return m, m.loadCard()

	case cardMsg:
		m.cards[msg.slug] = msg.card
		return m, nil

	case doneMsg:
		m.busy = ""
		var reload tea.Cmd
		if msg.reload {
			reload = m.loadSites()
		}
		if msg.err == nil && msg.next != nil {
			next, cmd := msg.next(m)
			return next, tea.Batch(reload, cmd)
		}
		text := strings.TrimSpace(msg.out)
		if msg.err != nil {
			text = strings.TrimSpace(text + "\n\nОшибка: " + msg.err.Error())
		}
		var lc *app.LocalChangesError
		if errors.As(msg.err, &lc) {
			// changes made on the server stop a deploy: the choice comes after the list of files
			text = strings.TrimSpace(msg.out + "\n\n" + msg.err.Error())
			m.output = &output{title: msg.title, text: text, failed: true, then: deployChoice(lc.Slug)}
			m.mode = modeOutput
			return m, reload
		}
		if msg.err == nil && strings.Count(text, "\n") < 2 {
			// a short result stays on the list as one line: start, stop, a setting
			m.flash = msg.title + ": готово"
			if text != "" {
				m.flash = strings.ReplaceAll(text, "\n", " ")
			}
			m.mode = modeList
			return m, reload
		}
		m.output = &output{title: msg.title, text: text, failed: msg.err != nil}
		m.mode = modeOutput
		return m, reload

	case execDoneMsg:
		m.mode = modeList
		if msg.after != nil {
			return msg.after(m, msg.err)
		}
		return m, m.loadSites()

	case logsMsg:
		if m.logs != nil {
			m.logs.text, m.logs.err = msg.text, msg.err
			m.logs.scroll = max(0, strings.Count(m.logs.text, "\n")-m.bodyHeight())
		}
		return m, nil

	case tickMsg:
		if m.mode == modeLogs && m.logs != nil && m.logs.follow {
			return m, tea.Batch(m.readLogs(), tick())
		}
		return m, nil

	case spinner.TickMsg:
		if m.busy == "" {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.busy != "" {
			return m, nil // one action at a time
		}
		switch m.mode {
		case modeMenu:
			return m.updateMenu(msg)
		case modePrompt:
			return m.updatePrompt(msg)
		case modeOutput:
			return m.updateOutput(msg)
		case modeLogs:
			return m.updateLogs(msg)
		case modeBar:
			return m.updateBar(msg)
		}
		return m.updateList(msg)
	}

	if m.mode == modePrompt && m.prompt != nil {
		return m.updatePrompt(msg)
	}
	return m, nil
}

// run starts an action in the background with a spinner; its progress messages and result go to the output view.
func (m Model) run(title string, reload bool, f func(a *app.App) (string, error)) (Model, tea.Cmd) {
	m.busy = title
	m.mode = modeList
	a := *m.app
	return m, tea.Batch(m.spin.Tick, func() tea.Msg {
		var buf bytes.Buffer
		a.Out = &buf
		text, err := f(&a)
		out := buf.String()
		if text != "" {
			out = strings.TrimRight(out, "\n") + "\n" + text
		}
		return doneMsg{title: title, out: out, err: err, reload: reload}
	})
}

// runThen is run with what to open next on success, instead of the output.
func (m Model) runThen(title string, f func(a *app.App) error, next func(Model) (Model, tea.Cmd)) (Model, tea.Cmd) {
	m.busy = title
	m.mode = modeList
	a := *m.app
	return m, tea.Batch(m.spin.Tick, func() tea.Msg {
		var buf bytes.Buffer
		a.Out = &buf
		err := f(&a)
		return doneMsg{title: title, out: buf.String(), err: err, reload: true, next: next}
	})
}

func (m Model) execute(c *exec.Cmd, after func(Model, error) (Model, tea.Cmd)) (Model, tea.Cmd) {
	return m, m.exec(c, func(err error) tea.Msg { return execDoneMsg{after: after, err: err} })
}

func (m Model) bodyHeight() int {
	if m.height <= 0 {
		return 30
	}
	return max(5, m.height-7)
}

func plural(n int, one, few, many string) string {
	n %= 100
	switch {
	case n >= 11 && n <= 14:
		return many
	case n%10 == 1:
		return one
	case n%10 >= 2 && n%10 <= 4:
		return few
	}
	return many
}

func count(n int, one, few, many string) string {
	return fmt.Sprintf("%d %s", n, plural(n, one, few, many))
}
