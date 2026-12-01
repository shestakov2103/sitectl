package tui

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/docker/dockertest"
	"github.com/shestakov2103/sitectl/internal/mysql/mysqltest"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/system"
)

// harness runs the menu on the simulated screen of tcell over a simulated server.
type harness struct {
	t   *testing.T
	u   *UI
	app *app.App
	sim *dockertest.Sim
	scr tcell.SimulationScreen

	mu    sync.Mutex
	ran   []string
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
	h.scr = tcell.NewSimulationScreen("UTF-8")
	if err := h.scr.Init(); err != nil {
		t.Fatal(err)
	}
	h.u = New(ctx, a)
	h.u.now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	h.u.exec = func(c *exec.Cmd) error {
		h.mu.Lock()
		h.ran = append(h.ran, strings.Join(c.Args, " "))
		onRun := h.onRun
		h.mu.Unlock()
		if onRun != nil {
			onRun(c)
		}
		return nil
	}
	h.u.tv.SetScreen(h.scr)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = h.u.tv.Run()
	}()
	t.Cleanup(func() {
		h.u.tv.Stop()
		<-done
	})
	h.resize(140, 40)
	return h
}

// resize changes the size of the simulated terminal, as a window resize does.
func (h *harness) resize(w, ht int) {
	h.scr.SetSize(w, ht)
	h.scr.PostEvent(tcell.NewEventResize(w, ht))
	time.Sleep(50 * time.Millisecond)
}

// setOnRun sets what the fake terminal program does; the menu reads it from its own goroutine.
func (h *harness) setOnRun(f func(c *exec.Cmd)) {
	h.mu.Lock()
	h.onRun = f
	h.mu.Unlock()
}

// screen is the text on the simulated screen, read on the goroutine of the menu, which draws it.
func (h *harness) screen() string {
	var cells []tcell.SimCell
	var w int
	done := make(chan struct{})
	h.u.tv.QueueUpdate(func() {
		c, width, _ := h.scr.GetContents()
		cells, w = append([]tcell.SimCell(nil), c...), width
		close(done)
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		return ""
	}
	var b strings.Builder
	for i, c := range cells {
		if len(c.Runes) > 0 && c.Runes[0] != 0 {
			b.WriteRune(c.Runes[0])
		} else {
			b.WriteByte(' ')
		}
		if (i+1)%w == 0 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// sees waits until the screen shows every text.
func (h *harness) sees(want ...string) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s := h.screen()
		missing := ""
		for _, w := range want {
			if !strings.Contains(s, w) {
				missing = w
				break
			}
		}
		if missing == "" {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("the screen lacks %q:\n%s", missing, s)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// eventually waits until check is true.
func (h *harness) eventually(what string, check func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			h.t.Fatalf("%s\n%s", what, h.screen())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *harness) idle() {
	h.t.Helper()
	h.eventually("still busy", func() bool {
		busy := true
		h.u.tv.QueueUpdate(func() { busy = h.u.busy != "" })
		time.Sleep(10 * time.Millisecond)
		return !busy
	})
}

func (h *harness) key(k tcell.Key) {
	h.scr.InjectKey(k, 0, tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
}

func (h *harness) keys(s string) {
	for _, r := range s {
		h.scr.InjectKey(tcell.KeyRune, r, tcell.ModNone)
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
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

func TestMainScreen(t *testing.T) {
	h := newHarness(t, "example.com", "shop.example.com")
	h.sees("sitectl", "Traefik", "MySQL", "Сайты", "Сайт", "Домен", "example", "shop", "shop.example.com",
		"F1 Помощь", "F2 Действия", "F10 Выход")
	// the card of the first site (sorted: example), read in the background
	h.sees("example · example.com", "Статус", "работает 2 ч", "www.example.com → основной нет сертификата",
		"PHP", "8.4", "Доступ", "SFTP выкл · shell выкл", "письма не уходят")
	h.key(tcell.KeyDown)
	h.sees("shop-example · shop.example.com")
	if strings.Contains(h.screen(), "Midnight") {
		t.Error("another product named on the screen")
	}

	h.key(tcell.KeyF1)
	h.sees("Помощь", "F9  меню разделов", "sitectl --help")
	h.key(tcell.KeyEnter)
	h.eventually("help did not close", func() bool { return !strings.Contains(h.screen(), "sitectl --help") })
}

func TestEmptyServer(t *testing.T) {
	h := newHarness(t)
	h.sees("Сайтов нет — F7")
	h.keys("9")
	h.sees("Новый сайт…", "Сервер")
	if strings.Contains(h.screen(), "Перезапустить") {
		t.Error("site actions offered without a site")
	}
	h.key(tcell.KeyEscape)
}

func TestAddSiteForm(t *testing.T) {
	h := newHarness(t, "example.com")
	h.key(tcell.KeyF7)
	h.sees("Новый сайт", "Домен", "Имя сайта", "Тип", "PHP", "Создать", "Отмена")

	// the domain is checked on Создать
	h.keys("not a domain")
	for i := 0; i < 4; i++ {
		h.key(tcell.KeyTab) // to the button Создать
	}
	h.key(tcell.KeyEnter)
	h.sees("Домен: домен")
	if _, err := os.Stat(h.app.Layout.SiteDir("notadomain")); err == nil {
		t.Fatal("a site was made from a bad domain")
	}
	h.key(tcell.KeyEscape)

	h.key(tcell.KeyF7)
	h.keys("shop.example.com")
	h.key(tcell.KeyTab)
	h.keys("shop")
	for i := 0; i < 3; i++ {
		h.key(tcell.KeyTab)
	}
	h.key(tcell.KeyEnter)
	h.idle()
	h.sees("Новый сайт shop.example.com", "Дальше")
	if s := h.site("shop"); s.Domains.Primary != "shop.example.com" || s.PHP.Version != "8.4" {
		t.Errorf("site: %+v", s)
	}
	h.key(tcell.KeyEnter)
	h.sees("shop.example.com")
}

func TestDeleteNeedsTheName(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	h.keys("8") // F8 by its digit
	h.sees("Удаление сайта example", "Введите example", "Это не отменить")
	h.keys("exampl")
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)
	h.sees("не совпадает")
	if _, err := os.Stat(h.app.Layout.SiteDir("example")); err != nil {
		t.Fatal("a wrong name removed the site")
	}
	h.keys("e") // the field with the error has the focus again
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)
	h.idle()
	h.eventually("the site is still there", func() bool {
		_, err := os.Stat(h.app.Layout.SiteDir("example"))
		return os.IsNotExist(err)
	})
	h.sees("Сайтов нет")
}

func TestActionsMenuAndKeys(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	h.key(tcell.KeyEnter)
	h.sees("Действия · example · example.com", "САЙТ", "(r) Перезапустить", "ФАЙЛЫ И ДОСТУП", "(D) Удалить сайт…")
	if strings.Contains(h.screen(), "Обновить из git") {
		t.Error("deploy offered without a repository")
	}
	h.keys("r") // the key of an item runs it
	h.idle()
	if !h.sim.Ran("docker compose -f " + h.app.Layout.ComposeFile("example") + " restart") {
		t.Error("r in the menu did not restart")
	}
	h.sees("Сайт example перезапущен")

	h.key(tcell.KeyF6)
	h.idle()
	h.eventually("F6 did not stop the site", func() bool { return !h.site("example").Enabled })
	h.sees("выключен")
	h.keys("6")
	h.idle()
	h.eventually("6 did not start the site", func() bool { return h.site("example").Enabled })
}

func TestTopMenu(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	h.key(tcell.KeyF9)
	h.sees("Сайт", "Базы", "Доступ", "Git", "Почта", "Сервер", "(l) Логи")
	h.key(tcell.KeyRight)
	h.sees("(d) Базы: добавить")
	h.key(tcell.KeyLeft)
	h.key(tcell.KeyLeft) // wraps to Сервер
	h.sees("(S) Состояние сервера")
	h.key(tcell.KeyEscape)
	h.eventually("Esc did not close the menu", func() bool { return !strings.Contains(h.screen(), "(S) Состояние") })
}

func TestDatabasesAndAccess(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	h.keys("d")
	h.sees("Базы · example", "Добавить базу")
	h.keys("a")
	h.sees("Новая база · example", "Имя: example_")
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)
	h.idle()
	h.sees("База example__main создана", "Логин", "Пароль")
	h.key(tcell.KeyEnter)
	if names := h.site("example").Database.Names; len(names) != 1 || names[0] != "example__main" {
		t.Errorf("databases: %v", names)
	}

	h.keys("c")
	h.sees("Доступ · example", "SFTP: включить")
	h.keys("f")
	h.idle()
	h.eventually("SFTP not on", func() bool { return h.site("example").Access.SFTP })
	h.keys("c")
	h.keys("p")
	h.idle()
	h.sees("Пароль", "показан один раз")
	h.key(tcell.KeyEnter)
	h.keys("c")
	h.keys("k")
	h.keys("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIvanIvanIvanIvanIvanIvanIvanIvanIvanIvan ivan@laptop")
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)
	h.idle()
	h.eventually("key not added", func() bool { return len(h.site("example").Access.Keys) == 1 })
}

func TestLogs(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sim.SetHook(func(c run.Cmd) (string, error, bool) {
		if c.Args[0] != "logs" {
			return "", nil, false
		}
		_, _ = io.WriteString(c.Stdout,
			`2026-12-01T10:00:00Z {"level":"info","ts":1,"logger":"http.log.access.log0","request":{"method":"GET","host":"example.com","uri":"/[x]"},"status":200,"duration":0.01}`+"\n"+
				`2026-12-01T10:00:01Z {"level":"warn","ts":2,"logger":"http.handlers.php","msg":"PHP Warning:  oops"}`+"\n")
		return "", nil, true
	})
	h.sees("example · example.com")
	h.key(tcell.KeyF3)
	h.sees("Логи example", "все", "200 GET example.com/[x]", "PHP Warning")
	h.keys("e")
	h.sees("ошибки")
	h.eventually("the error filter shows requests", func() bool { return !strings.Contains(h.screen(), "200 GET") })
	h.keys("f")
	h.sees("слежу")
	h.key(tcell.KeyEscape)
	h.sees("F1 Помощь")
}

func TestShellAndEditor(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	h.keys("x")
	h.eventually("no shell", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.ran) == 1 && strings.HasPrefix(h.ran[0], "docker exec -i -t -u 1001:1001")
	})

	t.Setenv("EDITOR", "my-editor --wait")
	h.setOnRun(func(c *exec.Cmd) {
		file := c.Args[len(c.Args)-1]
		data, _ := os.ReadFile(file)
		_ = os.WriteFile(file, []byte(strings.Replace(string(data), "memory: 1g", "memory: 3g", 1)), 0o600)
	})
	h.key(tcell.KeyF4)
	h.idle()
	h.eventually("the edit was not applied", func() bool { return h.site("example").Memory == "3g" })

	h.setOnRun(func(c *exec.Cmd) {
		file := c.Args[len(c.Args)-1]
		data, _ := os.ReadFile(file)
		_ = os.WriteFile(file, append(data, []byte("memroy: 1g\n")...), 0o600)
	})
	h.keys("4")
	h.idle()
	h.sees("Ошибка", "memroy", "site.yaml не изменён")
	if h.site("example").Memory != "3g" {
		t.Error("a refused edit changed the site")
	}
}

func TestDeployChoice(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	h.u.tv.QueueUpdateDraw(func() {
		h.u.showOutput("Обновление", (&app.LocalChangesError{Slug: "example"}).Error(), true, func() { h.u.deployChoice("example") })
	})
	h.sees("на сервере изменены файлы", "Enter — дальше")
	h.key(tcell.KeyEnter)
	h.sees("Правки на сервере · example", "Сохранить их в ветку", "Сбросить их")
	h.keys("x")
	h.sees("Сброс правок example", "Введите example")
	h.key(tcell.KeyEscape)
}

func TestNarrowTerminal(t *testing.T) {
	h := newHarness(t, "example.com")
	h.resize(80, 30)
	h.sees("Сайты", "example · example.com", "F1 Помощь", "F10 Выход")
}

// Windows are opaque: nothing of the main screen shows through them.
func TestDialogsAreOpaque(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	check := func(title string) {
		t.Helper()
		lines := strings.Split(h.screen(), "\n")
		top := -1
		for i, l := range lines {
			if strings.Contains(l, title) {
				top = i
				break
			}
		}
		if top < 0 {
			t.Fatalf("no window %q", title)
		}
		left := strings.Index(lines[top], "╔")
		right := strings.LastIndex(lines[top], "╗")
		for i := top + 1; i < len(lines) && !strings.Contains(lines[i], "╚"); i++ {
			inner := []rune(lines[i])
			l, r := len([]rune(lines[top][:left]))+1, len([]rune(lines[top][:right]))
			if l < len(inner) && r <= len(inner) && strings.ContainsAny(string(inner[l:r]), "│┌┐└┘─") {
				t.Errorf("the main screen shows through %q on line %d: %s", title, i, lines[i])
			}
		}
	}
	h.keys("8")
	h.sees("Удаление сайта example")
	check("Удаление сайта example")
	h.key(tcell.KeyEscape)
	h.key(tcell.KeyF7)
	h.sees("Новый сайт")
	check("Новый сайт")
	h.key(tcell.KeyEscape)
	h.key(tcell.KeyF1)
	h.sees("Помощь")
	check("Помощь")
}

// click presses the left mouse button on the first place the text is shown.
func (h *harness) click(text string) {
	h.t.Helper()
	lines := strings.Split(h.screen(), "\n")
	for y := len(lines) - 1; y >= 0; y-- {
		if i := strings.Index(lines[y], text); i >= 0 {
			x := len([]rune(lines[y][:i]))
			h.scr.InjectMouse(x, y, tcell.Button1, tcell.ModNone)
			time.Sleep(20 * time.Millisecond)
			h.scr.InjectMouse(x, y, tcell.ButtonNone, tcell.ModNone)
			// two clicks closer than half a second are a double click for tview
			time.Sleep(600 * time.Millisecond)
			return
		}
	}
	h.t.Fatalf("no %q on the screen", text)
}

func TestMouse(t *testing.T) {
	h := newHarness(t, "example.com", "shop.example.com")
	h.sees("example · example.com")
	// a row of the table
	h.click("shop.example.com")
	h.sees("shop-example · shop.example.com")
	// a click on the card leaves the arrows to the table
	h.click("Статус")
	h.key(tcell.KeyUp)
	h.sees("example · example.com")
	// the keys at the bottom
	h.click("F7 Новый")
	h.sees("Новый сайт", "Создать")
	// a click on a key under an open window does nothing
	h.click("F8 Удалить")
	if strings.Contains(h.screen(), "Удаление сайта") {
		t.Error("a key under a window opened another one")
	}
	h.click("Отмена")
	h.eventually("Отмена did not close the form", func() bool { return !strings.Contains(h.screen(), "Создать") })
	h.click("F1 Помощь")
	h.sees("F9  меню разделов")
}

func TestArrowsBetweenButtons(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	h.key(tcell.KeyF7)
	h.keys("shop.example.com")
	for i := 0; i < 4; i++ {
		h.key(tcell.KeyTab) // Создать
	}
	h.key(tcell.KeyRight) // Отмена
	h.key(tcell.KeyEnter)
	h.eventually("Enter on Отмена did not close the form", func() bool { return !strings.Contains(h.screen(), "Создать") })
	if _, err := os.Stat(h.app.Layout.SiteDir("shop-example")); err == nil {
		t.Fatal("Отмена created the site")
	}

	h.key(tcell.KeyF7)
	h.keys("shop.example.com")
	for i := 0; i < 4; i++ {
		h.key(tcell.KeyTab)
	}
	h.key(tcell.KeyLeft)  // wraps to Отмена
	h.key(tcell.KeyRight) // back to Создать
	h.key(tcell.KeyEnter)
	h.idle()
	h.eventually("Создать did not create the site", func() bool {
		_, err := os.Stat(h.app.Layout.SiteDir("shop-example"))
		return err == nil
	})
}

func TestFocusMarks(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")
	h.key(tcell.KeyF7)
	h.sees("▸ Домен", "php ▾")
	h.key(tcell.KeyTab)
	h.sees("▸ Имя сайта")
	if strings.Contains(h.screen(), "▸ Домен") {
		t.Error("the mark stayed on the field without focus")
	}
}

func TestEnterSendsForm(t *testing.T) {
	h := newHarness(t, "example.com")
	h.sees("example · example.com")

	// Esc closes the form and says nothing was done
	h.key(tcell.KeyF7)
	h.keys("shop.example.com")
	h.key(tcell.KeyEscape)
	h.sees("Новый сайт: отменено, ничего не изменено.")

	// Enter right in the field of the domain creates the site; the name comes from the domain
	h.key(tcell.KeyF7)
	h.keys("stim-tricotage.ru")
	h.key(tcell.KeyEnter)
	h.idle()
	h.eventually("Enter in the field did not create the site", func() bool {
		_, err := os.Stat(h.app.Layout.SiteDir("stim-tricotage"))
		return err == nil
	})
	h.sees("Новый сайт stim-tricotage.ru")

	// a wrong value is shown, nothing is created, the form stays
	h.key(tcell.KeyEnter)
	h.key(tcell.KeyF7)
	h.keys("bad domain")
	h.key(tcell.KeyEnter)
	h.sees("Домен: домен", "Создать")
}
