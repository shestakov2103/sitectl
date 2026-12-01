package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/shestakov2103/sitectl/internal/registry"
)

// The screen follows Midnight Commander: a menu bar on top (F9), the list and the card, the function keys at the
// bottom (F1–F10, or the digits 1–0 where the terminal takes the F keys for itself).

// barMenu is one menu of the top bar.
type barMenu struct {
	title string
	items []menuItem
}

// fkeys are the actions of the bottom bar, as in MC: the number and one word.
var fkeys = []struct{ num, key, label string }{
	{"1", "f1", "Помощь"}, {"2", "f2", "Действия"}, {"3", "f3", "Логи"}, {"4", "f4", "Правка"},
	{"5", "f5", "Перезап"}, {"6", "f6", "Вкл/Выкл"}, {"7", "f7", "Новый"}, {"8", "f8", "Удалить"},
	{"9", "f9", "Меню"}, {"0", "f10", "Выход"},
}

// fkeyAction maps F1–F10 and 1–0 to the letter keys of the list.
func fkeyAction(k string) (string, bool) {
	switch k {
	case "f1", "1":
		return "?", true
	case "f2", "2":
		return "enter", true
	case "f3", "3":
		return "l", true
	case "f4", "4":
		return "e", true
	case "f5", "5":
		return "r", true
	case "f6", "6":
		return "s", true
	case "f7", "7":
		return "a", true
	case "f8", "8":
		return "D", true
	case "f9", "9":
		return "f9", true
	case "f10", "0":
		return "q", true
	}
	return "", false
}

// press runs what a key does on the list.
func press(key string) func(Model) (Model, tea.Cmd) {
	return func(m Model) (Model, tea.Cmd) {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
		if key == "enter" {
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		}
		next, cmd := m.updateList(msg)
		return next.(Model), cmd
	}
}

// barMenus are the menus of the top bar; the actions of a site are there only when a site is selected.
func (m Model) barMenus() []barMenu {
	st := m.selected()
	site := st != nil && st.Site != nil
	var s *registry.Site
	if site {
		s = st.Site
	}

	siteItems := []menuItem{{"a", "Новый сайт…", press("a")}}
	if site {
		toggle := "Выключить"
		if !s.Enabled {
			toggle = "Включить"
		}
		siteItems = append(siteItems,
			menuItem{"l", "Логи", press("l")},
			menuItem{"r", "Перезапустить", press("r")},
			menuItem{"s", toggle, press("s")},
			menuItem{"o", "Домены…", press("o")},
			menuItem{"p", "Настройки: PHP, память, cron…", press("p")},
			menuItem{"e", "Изменить site.yaml", press("e")},
			menuItem{"t", "Задачи cron", press("t")},
			menuItem{"x", "Shell в контейнере", press("x")},
			menuItem{"D", "Удалить сайт…", press("D")},
		)
	}
	menus := []barMenu{{title: "Сайт", items: siteItems}}
	if site {
		menus = append(menus,
			barMenu{"Базы", []menuItem{
				{"d", "Базы: добавить, удалить, пароль…", press("d")},
				{"i", "Данные для подключения", press("i")},
			}},
			barMenu{"Доступ", []menuItem{{"c", "SFTP и shell, пароль, ключи…", press("c")}}},
		)
		git := []menuItem{{"g", "Репозиторий, состояние, deploy key…", press("g")}}
		if s.Git != nil {
			git = append(git, menuItem{"u", "Обновить из git", press("u")})
		}
		menus = append(menus, barMenu{"Git", git})
		if s.Type == registry.TypePHP {
			menus = append(menus, barMenu{"Почта", []menuItem{{"m", "Почта mail(): письмо, SMTP…", press("m")}}})
		}
	}
	menus = append(menus, barMenu{"Сервер", []menuItem{
		{"S", "Состояние сервера", press("S")},
		{"R", "Обновить список", press("R")},
		{"?", "Все клавиши", press("?")},
		{"q", "Выход", press("q")},
	}})
	return menus
}

// openBar opens the top menu bar on menu i.
func (m Model) openBar(i int) (Model, tea.Cmd) {
	m.bar = &barState{menu: i}
	m.mode = modeBar
	return m, nil
}

type barState struct {
	menu, cursor int
}

func (m Model) updateBar(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	menus := m.barMenus()
	b := m.bar
	b.menu = min(b.menu, len(menus)-1)
	items := menus[b.menu].items
	switch k.String() {
	case "esc", "f9", "9", "f10":
		m.mode = modeList
	case "left", "h":
		b.menu = (b.menu - 1 + len(menus)) % len(menus)
		b.cursor = 0
	case "right", "l", "tab":
		b.menu = (b.menu + 1) % len(menus)
		b.cursor = 0
	case "up", "k":
		b.cursor = (b.cursor - 1 + len(items)) % len(items)
	case "down", "j":
		b.cursor = (b.cursor + 1) % len(items)
	case "enter":
		m.mode = modeList
		return items[b.cursor].act(m)
	default:
		for _, it := range items {
			if it.key == k.String() {
				m.mode = modeList
				return it.act(m)
			}
		}
	}
	return m, nil
}

var (
	barStyle    = lipgloss.NewStyle().Background(lipgloss.Color("6")).Foreground(lipgloss.Color("0"))
	barSelStyle = lipgloss.NewStyle().Background(lipgloss.Color("0")).Foreground(lipgloss.Color("15")).Bold(true)
	fnumStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Bold(true)
	flabelStyle = lipgloss.NewStyle().Background(lipgloss.Color("6")).Foreground(lipgloss.Color("0"))
)

// topBar is the menu bar; the open menu is highlighted. It returns the column of each title, for the dropdown.
func (m Model) topBar() (string, []int) {
	menus := m.barMenus()
	var b strings.Builder
	var cols []int
	col := 0
	for i, mn := range menus {
		cols = append(cols, col)
		title := "  " + mn.title + "  "
		if m.mode == modeBar && m.bar != nil && m.bar.menu == i {
			b.WriteString(barSelStyle.Render(title))
		} else {
			b.WriteString(barStyle.Render(title))
		}
		col += ansi.StringWidth(title)
	}
	width := max(m.width, col)
	b.WriteString(barStyle.Render(strings.Repeat(" ", max(0, width-col))))
	return b.String(), cols
}

// bottomBar is the line of function keys, cut to the width of the terminal.
func (m Model) bottomBar() string {
	var b strings.Builder
	for _, f := range fkeys {
		b.WriteString(fnumStyle.Render(f.num) + flabelStyle.Render(f.label) + " ")
	}
	line := b.String()
	if m.width > 0 && ansi.StringWidth(line) > m.width {
		line = ansi.Truncate(line, m.width, "")
	}
	return line
}

// dropdown is the box of the open menu.
func (m Model) dropdown() string {
	menus := m.barMenus()
	b := m.bar
	items := menus[min(b.menu, len(menus)-1)].items
	width := 0
	for _, it := range items {
		width = max(width, ansi.StringWidth(it.label))
	}
	var lines []string
	for i, it := range items {
		line := " " + it.label + strings.Repeat(" ", width-ansi.StringWidth(it.label)) + "   " + it.key + " "
		if i == b.cursor {
			line = selStyle.Render(line)
		}
		lines = append(lines, line)
	}
	return lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Render(strings.Join(lines, "\n"))
}

// overlay draws box over base with its top left corner at column x, line y.
func overlay(base, box string, x, y int) string {
	lines := strings.Split(base, "\n")
	for i, bl := range strings.Split(box, "\n") {
		row := y + i
		for row >= len(lines) {
			lines = append(lines, "")
		}
		line := lines[row]
		if w := ansi.StringWidth(line); w < x {
			line += strings.Repeat(" ", x-w)
		}
		left := ansi.Truncate(line, x, "")
		right := ansi.TruncateLeft(line, x+ansi.StringWidth(bl), "")
		lines[row] = left + bl + right
	}
	return strings.Join(lines, "\n")
}
