package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/docker/dockertest"
	"github.com/shestakov2103/sitectl/internal/mysql/mysqltest"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/system"
)

type harness struct {
	t     *testing.T
	m     Model
	app   *app.App
	sim   *dockertest.Sim
	ran   []string // programs run in the terminal (editor, shell)
	onRun func(c *exec.Cmd)
}

func newHarness(t *testing.T, sites ...string) *harness {
	t.Helper()
	l := registry.LayoutAt(t.TempDir())
	sim := dockertest.New()
	a := &app.App{Layout: l, Docker: &docker.Client{R: sim}, Users: &system.StaticUsers{UID: 1001, GID: 1001},
		MySQL: mysqltest.New(), Out: io.Discard, ReadyTimeout: time.Second}
	ctx := context.Background()
	if err := a.InitStack(ctx, app.StackOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.SSHKeysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range sites {
		if _, err := a.AddSite(ctx, app.AddOptions{Domain: d}); err != nil {
			t.Fatal(err)
		}
	}
	h := &harness{t: t, app: a, sim: sim}
	h.m = New(ctx, a)
	h.m.now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	h.m.exec = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
		h.ran = append(h.ran, strings.Join(c.Args, " "))
		if h.onRun != nil {
			h.onRun(c)
		}
		return func() tea.Msg { return done(nil) }
	}
	h.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	h.do(h.m.Init())
	return h
}

// send feeds a message and runs the commands it starts, the way the program would, until nothing is left.
func (h *harness) send(msg tea.Msg) {
	h.t.Helper()
	next, cmd := h.m.Update(msg)
	h.m = next.(Model)
	h.do(cmd)
}

func (h *harness) do(cmd tea.Cmd) {
	h.t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	switch msg := msg.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			h.do(c)
		}
	case spinner.TickMsg, tickMsg:
		// timers: the tests do not wait for them
	default:
		// the cursor of text inputs blinks forever
		if strings.Contains(strings.ToLower(reflect.TypeOf(msg).String()), "blink") {
			return
		}
		h.send(msg)
	}
}

func (h *harness) keys(keys ...string) {
	h.t.Helper()
	for _, k := range keys {
		switch k {
		case "enter":
			h.send(tea.KeyMsg{Type: tea.KeyEnter})
		case "esc":
			h.send(tea.KeyMsg{Type: tea.KeyEsc})
		case "up":
			h.send(tea.KeyMsg{Type: tea.KeyUp})
		case "down":
			h.send(tea.KeyMsg{Type: tea.KeyDown})
		case "backspace":
			h.send(tea.KeyMsg{Type: tea.KeyBackspace})
		default:
			h.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		}
	}
}

// typeText types into a text input, clearing what is there first.
func (h *harness) typeText(s string) {
	h.t.Helper()
	h.send(tea.KeyMsg{Type: tea.KeyCtrlU})
	for _, r := range s {
		h.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func (h *harness) screen() string { return h.m.View() }

func (h *harness) sees(want ...string) {
	h.t.Helper()
	s := h.screen()
	for _, w := range want {
		if !strings.Contains(s, w) {
			h.t.Errorf("the screen lacks %q:\n%s", w, s)
		}
	}
}

func (h *harness) site(slug string) *registry.Site {
	h.t.Helper()
	cfg, _ := h.app.Config()
	s, err := registry.LoadSite(h.app.Layout, cfg, slug)
	if err != nil {
		h.t.Fatal(err)
	}
	return s
}

func TestListAndCard(t *testing.T) {
	h := newHarness(t, "stim.ru", "shop.ru")
	// sorted by name: shop first; the card is of the selected site
	h.sees("Сайты", "stim", "shop", "shop · shop.ru", "Статус", "работает 2 ч", "PHP", "8.4", "Доступ", "SFTP выкл",
		"нет сертификата", "www.shop.ru → основной", "Cron", "нет задач", "Git", "не подключён", "письма не уходят")
	if h.m.mode != modeList || h.m.cursor != 0 {
		t.Fatal("not on the list")
	}
	h.keys("down")
	h.sees("stim · stim.ru")
	h.keys("down") // stays on the last one
	if h.m.cursor != 1 {
		t.Errorf("cursor %d", h.m.cursor)
	}

	// narrow terminals stack the card under the list, nothing breaks
	h.send(tea.WindowSizeMsg{Width: 70, Height: 20})
	h.sees("stim · stim.ru")
	h.keys("?")
	h.sees("Помощь", "новый сайт")
	h.keys("enter")
	if h.m.mode != modeList {
		t.Error("help did not close")
	}
}

func TestAddSiteWizard(t *testing.T) {
	h := newHarness(t)
	h.sees("Сайтов нет")
	h.keys("a")
	h.sees("Новый сайт", "Домен")
	h.keys("enter") // empty domain is refused
	if h.m.mode != modePrompt || h.m.prompt.errMsg == "" {
		t.Fatal("an empty domain passed")
	}
	h.typeText("Stim-Tricotage.RU")
	h.keys("enter")
	h.sees("Имя сайта")
	h.keys("enter") // from the domain
	h.sees("Тип")
	h.keys("enter")
	h.sees("Версия PHP")
	h.typeText("7.4")
	h.keys("enter")
	h.sees("нет такой версии")
	h.typeText("8.4")
	h.keys("enter")

	h.sees("Новый сайт Stim-Tricotage.RU", "srv/sites/stimtricotage/www", "Дальше")
	h.keys("enter")
	h.sees("stimtricotage", "stim-tricotage.ru")
	if s := h.site("stimtricotage"); s.PHP.Version != "8.4" || len(s.Domains.Aliases) != 1 {
		t.Errorf("site: %+v", s)
	}
}

func TestDeleteNeedsTheName(t *testing.T) {
	h := newHarness(t, "stim.ru")
	h.keys("D")
	h.sees("Удаление сайта stim", "введите stim")
	h.typeText("stm")
	h.keys("enter")
	h.sees("не совпадает")
	h.keys("esc")
	h.sees("отменено")
	if _, err := os.Stat(h.app.Layout.SiteDir("stim")); err != nil {
		t.Fatal("a cancelled delete removed the site")
	}

	h.keys("D")
	h.typeText("stim")
	h.keys("enter")
	if _, err := os.Stat(h.app.Layout.SiteDir("stim")); !os.IsNotExist(err) {
		t.Error("the site is still there")
	}
	h.sees("Сайтов нет")
}

func TestToggleRestartAndSettings(t *testing.T) {
	h := newHarness(t, "stim.ru")
	h.keys("s")
	if h.site("stim").Enabled {
		t.Fatal("s did not stop the site")
	}
	h.sees("Сайт stim выключен", "○ stim")
	h.keys("s")
	if !h.site("stim").Enabled {
		t.Fatal("s did not start the site")
	}
	h.keys("r")
	if !h.sim.Ran("docker compose -f " + h.app.Layout.ComposeFile("stim") + " restart") {
		t.Error("r did not restart")
	}

	h.keys("p")
	h.sees("Настройки stim", "Память контейнера")
	h.keys("M")
	h.typeText("2g")
	h.keys("enter")
	if h.site("stim").Memory != "2g" {
		t.Error("memory not set")
	}
	h.keys("p", "c")
	if h.site("stim").Cron.Enabled {
		t.Error("cron not turned off")
	}
	h.keys("p", "M")
	h.typeText("lots")
	h.keys("enter")
	h.sees("Ошибка", "memory")
}

func TestDatabasesAndAccess(t *testing.T) {
	h := newHarness(t, "stim.ru")
	h.keys("d")
	h.sees("Базы stim", "Добавить базу")
	h.keys("a")
	h.sees("stim_…")
	h.keys("enter") // main
	h.sees("Логин", "stim", "stim_main")
	h.keys("enter")
	if names := h.site("stim").Database.Names; len(names) != 1 || names[0] != "stim_main" {
		t.Errorf("databases: %v", names)
	}

	h.keys("c")
	h.sees("Доступ stim", "SFTP: включить")
	h.keys("f")
	if !h.site("stim").Access.SFTP {
		t.Error("SFTP not on")
	}
	h.keys("c", "p")
	h.sees("Пароль", "показан один раз")
	h.keys("enter")
	h.keys("c", "k")
	h.typeText("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIvanIvanIvanIvanIvanIvanIvanIvanIvanIvan ivan@laptop")
	h.keys("enter")
	if keys := h.site("stim").Access.Keys; len(keys) != 1 {
		t.Errorf("keys: %v\n%s", keys, h.screen())
	}
}

func TestDomainsMenu(t *testing.T) {
	h := newHarness(t, "stim.ru")
	h.keys("o", "a")
	h.typeText("stim-tricotage.ru")
	h.keys("enter")
	s := h.site("stim")
	if len(s.Domains.Aliases) != 2 || s.Domains.Aliases[1].Host != "stim-tricotage.ru" {
		t.Fatalf("aliases: %+v", s.Domains.Aliases)
	}
	// the menu lists "make primary" and "remove" for each alias: pick by moving down
	h.keys("o")
	h.sees("Сделать основным stim-tricotage.ru")
	for i := 0; i < 4; i++ { // a, r, www primary, www remove → stim-tricotage.ru primary
		h.keys("down")
	}
	h.keys("enter")
	if h.site("stim").Domains.Primary != "stim-tricotage.ru" {
		t.Errorf("primary: %s", h.site("stim").Domains.Primary)
	}
}

func TestLogsView(t *testing.T) {
	h := newHarness(t, "stim.ru")
	h.sim.Hook = func(c run.Cmd) (string, error, bool) {
		if c.Args[0] != "logs" {
			return "", nil, false
		}
		_, _ = io.WriteString(c.Stdout,
			`2026-12-01T10:00:00Z {"level":"info","ts":1,"logger":"http.log.access.log0","request":{"method":"GET","host":"stim.ru","uri":"/"},"status":200,"duration":0.01}`+"\n"+
				`2026-12-01T10:00:01Z {"level":"warn","ts":2,"logger":"http.handlers.php","msg":"PHP Warning:  oops"}`+"\n")
		return "", nil, true
	}
	h.keys("l")
	h.sees("Логи stim", "200 GET stim.ru/", "PHP Warning")
	h.keys("e")
	h.sees("ошибки", "PHP Warning")
	if strings.Contains(h.screen(), "200 GET") {
		t.Error("the error filter shows requests")
	}
	h.keys("f")
	h.sees("слежу")
	h.keys("esc")
	if h.m.mode != modeList || h.m.logs.follow {
		t.Error("esc did not leave the logs or stop following")
	}
}

func TestShellAndEditor(t *testing.T) {
	h := newHarness(t, "stim.ru")
	h.keys("x")
	if len(h.ran) != 1 || !strings.HasPrefix(h.ran[0], "docker exec -i -t -u 1001:1001") {
		t.Fatalf("shell: %v", h.ran)
	}

	t.Setenv("EDITOR", "my-editor --wait")
	h.onRun = func(c *exec.Cmd) {
		file := c.Args[len(c.Args)-1]
		data, _ := os.ReadFile(file)
		_ = os.WriteFile(file, []byte(strings.Replace(string(data), "memory: 1g", "memory: 3g", 1)), 0o600)
	}
	h.keys("e")
	if !strings.HasPrefix(h.ran[1], "my-editor --wait ") {
		t.Errorf("editor: %s", h.ran[1])
	}
	if h.site("stim").Memory != "3g" {
		t.Error("the edit was not applied")
	}

	// a broken edit is refused and says so
	h.onRun = func(c *exec.Cmd) {
		file := c.Args[len(c.Args)-1]
		data, _ := os.ReadFile(file)
		_ = os.WriteFile(file, append(data, []byte("memroy: 1g\n")...), 0o600)
	}
	h.keys("e")
	h.sees("Ошибка", "memroy", "site.yaml не изменён")
	if h.site("stim").Memory != "3g" {
		t.Error("a refused edit changed the site")
	}
}

func TestDeployChoice(t *testing.T) {
	h := newHarness(t, "stim.ru")
	// a deploy refused because of changes made on the server ends in the choice
	h.send(doneMsg{title: "Обновление stim из git", err: &app.LocalChangesError{Slug: "stim"}})
	h.sees("на сервере изменены файлы")
	h.keys("enter")
	h.sees("Правки на сервере stim", "Сохранить их в ветку", "Сбросить их")
	h.keys("x")
	h.sees("Сброс правок stim", "введите stim")
	h.keys("esc")
	if h.m.mode != modeList {
		t.Error("esc did not cancel")
	}
}

func TestMailAndGitMenus(t *testing.T) {
	h := newHarness(t, "stim.ru")
	h.keys("m")
	h.sees("Почта stim", "не настроен", "Тестовое письмо")
	h.keys("o")
	if h.site("stim").Mail.Mode != registry.MailOff {
		t.Error("mail not off")
	}

	h.keys("g")
	h.sees("Подключить репозиторий")
	h.keys("c")
	h.typeText("ext::sh -c id")
	h.keys("enter", "enter")
	h.sees("Ошибка", "адрес репозитория")
	if h.site("stim").Git != nil {
		t.Error("a bad address was saved")
	}
}

func TestServerScreen(t *testing.T) {
	h := newHarness(t, "stim.ru")
	h.sim.Hook = func(c run.Cmd) (string, error, bool) {
		if c.Args[0] == "version" {
			return "29.4.0\n", nil, true
		}
		return "", nil, false
	}
	h.keys("S")
	h.sees("Сервер", "Docker", "29.4.0", "Traefik", "stim")
}

func TestPlural(t *testing.T) {
	for n, want := range map[int]string{1: "1 задача", 2: "2 задачи", 5: "5 задач", 11: "11 задач", 21: "21 задача"} {
		if got := count(n, "задача", "задачи", "задач"); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
	_ = fmt.Sprint()
}

func TestSiteActionsMenu(t *testing.T) {
	h := newHarness(t, "example.ru")
	h.sees("1Помощь", "2Действия", "9Меню", "0Выход", "Сайт", "Базы", "Сервер")
	h.keys("enter")
	h.sees("Действия · example · example.ru", "САЙТ", "Перезапустить", "ФАЙЛЫ И ДОСТУП", "Удалить сайт", "Почта mail()")
	if strings.Contains(h.screen(), "Обновить из git") {
		t.Error("deploy offered without a repository")
	}
	// the cursor starts on the first action, not on a heading; moving down skips headings
	if it := h.m.menu.items[h.m.menu.cursor]; it.key != "l" {
		t.Errorf("cursor on %q", it.label)
	}
	for i := 0; i < 7; i++ {
		h.keys("down")
	}
	if it := h.m.menu.items[h.m.menu.cursor]; it.key != "c" {
		t.Errorf("after 7 downs the cursor is on %q, want SFTP and shell", it.label)
	}
	h.keys("up", "up", "up", "up", "up", "up", "up", "up") // wraps around past the top heading
	if it := h.m.menu.items[h.m.menu.cursor]; it.act == nil {
		t.Error("the cursor stopped on a heading")
	}
	h.keys("esc", "enter", "down", "enter") // second action: restart
	if !h.sim.Ran("docker compose -f " + h.app.Layout.ComposeFile("example") + " restart") {
		t.Error("Enter on an action did not run it")
	}
	h.keys("enter", "s") // a key inside the menu runs its action
	if h.site("example").Enabled {
		t.Error("s in the menu did not stop the site")
	}
	h.keys("enter")
	h.sees("Включить сайт")
}

func TestMenuBarAndFunctionKeys(t *testing.T) {
	h := newHarness(t, "example.com")
	h.keys("9")
	if h.m.mode != modeBar {
		t.Fatal("9 did not open the menu bar")
	}
	h.sees("Новый сайт…", "Перезапустить", "Удалить сайт…")
	h.keys("right") // Базы
	h.sees("Данные для подключения")
	h.keys("left", "left") // wraps to Сервер
	h.sees("Состояние сервера", "Все клавиши")
	h.keys("esc")
	if h.m.mode != modeList {
		t.Error("esc did not close the bar")
	}

	// F9, down to Перезапустить, Enter
	h.send(tea.KeyMsg{Type: tea.KeyF9})
	h.keys("down", "down", "enter")
	if !h.sim.Ran("docker compose -f " + h.app.Layout.ComposeFile("example") + " restart") {
		t.Error("the restart item did not run")
	}

	// the function keys and their digits
	h.send(tea.KeyMsg{Type: tea.KeyF1})
	h.sees("Midnight Commander", "F9  меню")
	h.keys("enter")
	h.keys("2")
	h.sees("Действия · example")
	h.keys("esc")
	h.send(tea.KeyMsg{Type: tea.KeyF6})
	if h.site("example").Enabled {
		t.Error("F6 did not stop the site")
	}
	h.keys("6")
	if !h.site("example").Enabled {
		t.Error("6 did not start the site")
	}
	h.keys("8")
	h.sees("Удаление сайта example")
	h.keys("esc")

	// digits typed into a field are text, not keys
	h.keys("7")
	h.sees("Новый сайт", "Домен")
	h.typeText("shop1.example.com")
	if v := h.m.prompt.input.Value(); v != "shop1.example.com" {
		t.Errorf("typed %q", v)
	}
	h.keys("esc")

	// without sites the bar has only what makes sense
	h2 := newHarness(t)
	h2.keys("9")
	if strings.Contains(h2.screen(), "Перезапустить") || !strings.Contains(h2.screen(), "Новый сайт…") {
		t.Errorf("bar without sites:\n%s", h2.screen())
	}
}
