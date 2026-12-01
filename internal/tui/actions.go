package tui

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/naming"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/view"
)

func (m Model) updateList(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.flash = ""
	if key, ok := fkeyAction(k.String()); ok {
		if key == "f9" {
			return m.openBar(0)
		}
		return press(key)(m)
	}
	switch k.String() {
	case "q":
		return m, tea.Quit
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
		return m, m.loadCard()
	case "down", "j":
		if m.cursor < len(m.sites)-1 {
			m.cursor++
		}
		return m, m.loadCard()
	case "a":
		return m.addSite()
	case "S":
		return m.run("Сервер", false, func(a *app.App) (string, error) {
			info, err := a.ServerInfo(m.ctx, true)
			if err != nil {
				return "", err
			}
			var b bytes.Buffer
			view.Server(&b, info)
			return b.String(), nil
		})
	case "R", "ctrl+r":
		m.flash = "обновлено"
		return m, m.loadSites()
	case "?":
		return m.show("Помощь", help)
	}

	st := m.selected()
	if st == nil {
		return m, nil
	}
	slug := st.Slug
	if st.Site == nil && k.String() != "e" && k.String() != "D" {
		m.flash = "site.yaml сайта " + slug + " с ошибкой: e — исправить"
		return m, nil
	}

	switch k.String() {
	case "enter":
		return m.siteActions(st.Site)
	case "l":
		return m.openLogs(slug)
	case "e":
		return m.editSite(slug)
	case "s":
		if st.Site.Enabled {
			return m.run("Выключение "+slug, true, func(a *app.App) (string, error) { return "", a.Stop(m.ctx, slug) })
		}
		return m.run("Запуск "+slug, true, func(a *app.App) (string, error) { return "", a.Start(m.ctx, slug) })
	case "r":
		return m.run("Перезапуск "+slug, true, func(a *app.App) (string, error) { return "", a.Restart(m.ctx, slug) })
	case "u":
		return m.deploy(slug, app.DeployOptions{})
	case "d":
		return m.databases(slug)
	case "i":
		return m.run("Данные БД "+slug, false, func(a *app.App) (string, error) {
			info, err := a.DatabaseInfo(m.ctx, slug)
			if err != nil {
				return "", err
			}
			return dbText(info), nil
		})
	case "c":
		return m.access(slug)
	case "o":
		return m.domains(st.Site)
	case "p":
		return m.settings(st.Site)
	case "g":
		return m.git(st.Site)
	case "m":
		return m.mail(st.Site)
	case "t":
		return m.run("Cron "+slug, false, func(a *app.App) (string, error) {
			info, err := a.CronJobs(m.ctx, slug)
			if err != nil {
				return "", err
			}
			var b bytes.Buffer
			view.Cron(&b, info)
			return b.String(), nil
		})
	case "x":
		argv, err := m.app.ShellArgv(m.ctx, slug, nil, true)
		if err != nil {
			m.flash = err.Error()
			return m, nil
		}
		return m.execute(exec.Command(argv[0], argv[1:]...), nil)
	case "D":
		return m.confirmWord("Удаление сайта "+slug,
			"Будут удалены контейнер, файлы, базы, пользователь MySQL и Linux-пользователь сайта. Это не отменить.", slug,
			func(m Model) (Model, tea.Cmd) {
				return m.run("Удаление "+slug, true, func(a *app.App) (string, error) { return "", a.Remove(m.ctx, slug) })
			})
	}
	return m, nil
}

// siteActions is the menu of everything that can be done with a site, in words, grouped; each action keeps its key.
func (m Model) siteActions(s *registry.Site) (Model, tea.Cmd) {
	toggle := "Выключить сайт"
	if !s.Enabled {
		toggle = "Включить сайт"
	}
	items := []menuItem{
		heading("Сайт"),
		{"l", "Логи: запросы, ошибки, cron, почта", press("l")},
		{"r", "Перезапустить (перечитать .config/)", press("r")},
		{"s", toggle, press("s")},
		{"o", "Домены", press("o")},
		{"p", "Настройки: PHP, память, корень, cron", press("p")},
		{"e", "Изменить site.yaml в редакторе", press("e")},
		{"t", "Задачи cron", press("t")},
		heading("Файлы и доступ"),
		{"c", "SFTP и shell: вкл/выкл, пароль, ключи", press("c")},
		{"x", "Открыть shell в контейнере сайта", press("x")},
		heading("Базы данных"),
		{"d", "Базы: добавить, удалить, новый пароль", press("d")},
		{"i", "Данные для подключения", press("i")},
		heading("Git"),
		{"g", "Репозиторий: подключить, состояние, ключ", press("g")},
	}
	if s.Git != nil {
		items = append(items, menuItem{"u", "Обновить из git", press("u")})
	}
	if s.Type == registry.TypePHP {
		items = append(items, heading("Почта"), menuItem{"m", "Почта mail(): тестовое письмо, SMTP", press("m")})
	}
	items = append(items, heading("Опасно"), menuItem{"D", "Удалить сайт", press("D")})
	return m.openMenu("Действия · "+s.Slug+" · "+s.Domains.Primary, items)
}

func (m Model) addSite() (Model, tea.Cmd) {
	cfg, err := m.app.Config()
	if err != nil {
		m.flash = err.Error()
		return m, nil
	}
	return m.ask("Новый сайт", []field{
		{label: "Домен", hint: "например example.com; www добавится сам и будет переводить на основной",
			check: func(s string) string {
				if _, err := naming.NormalizeDomain(s); err != nil {
					return err.Error()
				}
				return ""
			}},
		{label: "Имя сайта (slug)", hint: "Enter — из домена; латиница и цифры, не меняется потом",
			check: func(s string) string {
				if s == "" {
					return ""
				}
				if err := naming.ValidateSlug(s); err != nil {
					return err.Error()
				}
				return ""
			}},
		{label: "Тип: php или static", value: "php", check: func(s string) string {
			if s != "php" && s != "static" {
				return "php или static (сайт на Node — командой sitectl site add --type app)"
			}
			return ""
		}},
		{label: "Версия PHP", value: cfg.PHP.Default, hint: "доступны: " + strings.Join(cfg.PHP.Versions, ", "),
			check: func(s string) string {
				if !cfg.HasPHP(s) {
					return "нет такой версии: " + strings.Join(cfg.PHP.Versions, ", ")
				}
				return ""
			}},
	}, func(m Model, v []string) (Model, tea.Cmd) {
		opt := app.AddOptions{Domain: v[0], Slug: v[1], Type: registry.SiteType(v[2])}
		if opt.Type == registry.TypePHP {
			opt.PHP = v[3]
		}
		return m.run("Новый сайт "+v[0], true, func(a *app.App) (string, error) {
			s, err := a.AddSite(m.ctx, opt)
			if err != nil {
				return "", err
			}
			_ = s
			return "Дальше: загрузить файлы по SFTP (c), база (d), git (g).", nil
		})
	})
}

func (m Model) editSite(slug string) (Model, tea.Cmd) {
	orig, err := os.ReadFile(m.app.Layout.SiteFile(slug))
	if err != nil {
		m.flash = err.Error()
		return m, nil
	}
	dir, err := os.MkdirTemp("", "sitectl-edit-")
	if err != nil {
		m.flash = err.Error()
		return m, nil
	}
	tmp := filepath.Join(dir, "site.yaml")
	if err := os.WriteFile(tmp, orig, 0o600); err != nil {
		m.flash = err.Error()
		return m, nil
	}
	return m.execute(editorCmd(tmp), func(m Model, err error) (Model, tea.Cmd) {
		data, rerr := os.ReadFile(tmp)
		_ = os.RemoveAll(dir)
		switch {
		case err != nil:
			m.flash = "редактор: " + err.Error()
			return m, nil
		case rerr != nil:
			m.flash = rerr.Error()
			return m, nil
		case bytes.Equal(data, orig):
			m.flash = "site.yaml: изменений нет"
			return m, nil
		}
		return m.run("Изменение "+slug, true, func(a *app.App) (string, error) {
			if err := a.ReplaceSite(m.ctx, slug, data); err != nil {
				return "", fmt.Errorf("%w\nsite.yaml не изменён; e — открыть снова", err)
			}
			return "", nil
		})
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

func (m Model) deploy(slug string, opt app.DeployOptions) (Model, tea.Cmd) {
	return m.run("Обновление "+slug+" из git", true, func(a *app.App) (string, error) {
		_, err := a.Deploy(m.ctx, slug, opt)
		return "", err
	})
}

// deployChoice is what to do with changes made on the server that stopped a deploy.
func deployChoice(slug string) func(Model) (Model, tea.Cmd) {
	return func(m Model) (Model, tea.Cmd) {
		return m.openMenu("Правки на сервере "+slug, []menuItem{
			{"b", "Сохранить их в ветку server-changes-… и обновить", func(m Model) (Model, tea.Cmd) {
				return m.deploy(slug, app.DeployOptions{StashBranch: true})
			}},
			{"x", "Сбросить их и обновить", func(m Model) (Model, tea.Cmd) {
				return m.confirmWord("Сброс правок "+slug, "Правки файлов из git на сервере пропадут.", slug,
					func(m Model) (Model, tea.Cmd) { return m.deploy(slug, app.DeployOptions{Discard: true}) })
			}},
			{"esc", "Ничего не делать", func(m Model) (Model, tea.Cmd) { return m, nil }},
		})
	}
}

func (m Model) databases(slug string) (Model, tea.Cmd) {
	info, err := m.app.DatabaseInfo(m.ctx, slug)
	if err != nil && !strings.Contains(err.Error(), "нет баз") {
		m.flash = err.Error()
		return m, nil
	}
	items := []menuItem{
		{"a", "Добавить базу", func(m Model) (Model, tea.Cmd) {
			return m.ask("Новая база "+slug, []field{{label: "Имя базы: " + slug + "_…", value: "main",
				check: func(s string) string {
					if err := naming.ValidateDBSuffix(s); err != nil {
						return err.Error()
					}
					return ""
				}}}, func(m Model, v []string) (Model, tea.Cmd) {
				return m.run("Новая база", true, func(a *app.App) (string, error) {
					if _, err := a.AddDatabase(m.ctx, slug, v[0]); err != nil {
						return "", err
					}
					info, err := a.DatabaseInfo(m.ctx, slug)
					return dbText(info), err
				})
			})
		}},
	}
	for _, db := range info.Databases {
		name := db.Name
		items = append(items, menuItem{"", "Удалить " + name + " (" + view.Bytes(db.Bytes) + ")", func(m Model) (Model, tea.Cmd) {
			return m.confirmWord("Удаление базы "+name, "База и все её данные будут удалены. Это не отменить.", name,
				func(m Model) (Model, tea.Cmd) {
					return m.run("Удаление базы "+name, true, func(a *app.App) (string, error) {
						return "", a.RemoveDatabase(m.ctx, slug, name)
					})
				})
		}})
	}
	if len(info.Databases) > 0 {
		items = append(items,
			menuItem{"i", "Данные для подключения", func(m Model) (Model, tea.Cmd) { return m.show("Данные БД "+slug, dbText(info)) }},
			menuItem{"p", "Новый пароль MySQL", func(m Model) (Model, tea.Cmd) {
				return m.run("Новый пароль MySQL "+slug, false, func(a *app.App) (string, error) {
					pw, err := a.ResetDBPassword(m.ctx, slug)
					if err != nil {
						return "", err
					}
					return "Пароль: " + pw + "\nСайты с database.env получили его сами; в конфиге сайта его нужно заменить.", nil
				})
			}})
	}
	return m.openMenu("Базы "+slug, items)
}

func dbText(info app.DBInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Хост      %s\nПорт      %d\nЛогин     %s\nПароль    %s\n", info.Host, info.Port, info.User, info.Password)
	for _, db := range info.Databases {
		fmt.Fprintf(&b, "База      %s (%s)\n", db.Name, view.Bytes(db.Bytes))
	}
	return b.String()
}

func (m Model) access(slug string) (Model, tea.Cmd) {
	info, err := m.app.Access(slug)
	if err != nil {
		m.flash = err.Error()
		return m, nil
	}
	onOff := map[bool]string{true: "выключить", false: "включить"}
	toggle := func(kind string, on bool) func(Model) (Model, tea.Cmd) {
		return func(m Model) (Model, tea.Cmd) {
			return m.run("Доступ "+slug, true, func(a *app.App) (string, error) {
				return "", a.SetAccess(m.ctx, slug, kind, !on)
			})
		}
	}
	items := []menuItem{
		{"f", "SFTP: " + onOff[info.SFTP], toggle(app.AccessSFTP, info.SFTP)},
		{"h", "Shell: " + onOff[info.Shell], toggle(app.AccessShell, info.Shell)},
		{"p", "Новый пароль SSH/SFTP", func(m Model) (Model, tea.Cmd) {
			return m.run("Пароль SSH "+slug, false, func(a *app.App) (string, error) {
				pw, err := a.SetSSHPassword(m.ctx, slug)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("Логин   %s\nПароль  %s\n\nПароль показан один раз и нигде не хранится — сохраните его сейчас.", info.User, pw), nil
			})
		}},
		{"k", "Добавить SSH-ключ", func(m Model) (Model, tea.Cmd) {
			return m.ask("SSH-ключ "+slug, []field{{label: "Публичный ключ (строка ssh-ed25519 AAAA… комментарий)"}},
				func(m Model, v []string) (Model, tea.Cmd) {
					return m.run("SSH-ключ "+slug, false, func(a *app.App) (string, error) { return "", a.AddKey(m.ctx, slug, v[0]) })
				})
		}},
	}
	for i, k := range info.Keys {
		n := fmt.Sprint(i + 1)
		items = append(items, menuItem{"", "Удалить ключ " + n + ": " + k, func(m Model) (Model, tea.Cmd) {
			return m.run("SSH-ключ "+slug, false, func(a *app.App) (string, error) { return "", a.RemoveKey(m.ctx, slug, n) })
		}})
	}
	return m.openMenu("Доступ "+slug+" · пользователь "+info.User, items)
}

func (m Model) domains(s *registry.Site) (Model, tea.Cmd) {
	slug := s.Slug
	add := func(mode registry.AliasMode) func(Model) (Model, tea.Cmd) {
		return func(m Model) (Model, tea.Cmd) {
			return m.ask("Новый домен "+slug, []field{{label: "Домен"}}, func(m Model, v []string) (Model, tea.Cmd) {
				return m.run("Домен "+v[0], true, func(a *app.App) (string, error) { return "", a.AddDomain(m.ctx, slug, v[0], mode) })
			})
		}
	}
	items := []menuItem{
		{"a", "Добавить домен, открывает сайт", add(registry.AliasServe)},
		{"r", "Добавить домен, переводит на основной (301)", add(registry.AliasRedirect)},
	}
	for _, al := range s.Domains.Aliases {
		host := al.Host
		items = append(items,
			menuItem{"", "Сделать основным " + host, func(m Model) (Model, tea.Cmd) {
				return m.run("Основной домен "+host, true, func(a *app.App) (string, error) { return "", a.SetPrimary(m.ctx, slug, host) })
			}},
			menuItem{"", "Удалить " + host, func(m Model) (Model, tea.Cmd) {
				return m.run("Удаление домена "+host, true, func(a *app.App) (string, error) { return "", a.RemoveDomain(m.ctx, slug, host) })
			}})
	}
	return m.openMenu("Домены "+slug+" · основной "+s.Domains.Primary, items)
}

func (m Model) settings(s *registry.Site) (Model, tea.Cmd) {
	slug := s.Slug
	set := func(key, value string) func(Model) (Model, tea.Cmd) {
		return func(m Model) (Model, tea.Cmd) {
			return m.run(slug+": "+key+"="+value, true, func(a *app.App) (string, error) {
				return "", a.SetSiteValue(m.ctx, slug, key, value)
			})
		}
	}
	askValue := func(key, label, start string) func(Model) (Model, tea.Cmd) {
		return func(m Model) (Model, tea.Cmd) {
			return m.ask(slug+": "+key, []field{{label: label, value: start}}, func(m Model, v []string) (Model, tea.Cmd) {
				return set(key, v[0])(m)
			})
		}
	}
	var items []menuItem
	if s.Type == registry.TypePHP {
		if cfg, err := m.app.Config(); err == nil {
			for _, v := range cfg.PHP.Versions {
				if v != s.PHP.Version {
					items = append(items, menuItem{"", "PHP " + v + " (сейчас " + s.PHP.Version + ")", set("php", v)})
				}
			}
		}
	}
	onOff := map[bool]string{true: "off", false: "on"}
	items = append(items,
		menuItem{"M", "Память контейнера (сейчас " + s.Memory + ")", askValue("memory", "Память: 512m, 1g, 2g", s.Memory)},
		menuItem{"w", "Корень сайта (папка с index.php)", askValue("webroot", "Подпапка, например public; пусто — определять самому", s.Webroot)},
		menuItem{"c", "Cron: " + map[bool]string{true: "выключить", false: "включить"}[s.Cron.Enabled], set("cron", onOff[s.Cron.Enabled])},
		menuItem{"o", "Перекрытие задач cron: " + map[bool]string{true: "запретить", false: "разрешить"}[s.Cron.Overlapping],
			set("overlapping", onOff[s.Cron.Overlapping])},
	)
	return m.openMenu("Настройки "+slug, items)
}

func (m Model) git(s *registry.Site) (Model, tea.Cmd) {
	slug := s.Slug
	connect := func(m Model) (Model, tea.Cmd) {
		start := ""
		branch := "main"
		if s.Git != nil {
			start, branch = s.Git.URL, s.Git.Branch
		}
		return m.ask("Репозиторий "+slug, []field{
			{label: "Адрес", value: start, hint: "git@github.com:owner/repo.git или https://… (публичный)"},
			{label: "Ветка", value: branch},
		}, func(m Model, v []string) (Model, tea.Cmd) {
			return m.run("Репозиторий "+slug, true, func(a *app.App) (string, error) {
				info, err := a.ConnectGit(m.ctx, slug, v[0], v[1])
				if err != nil {
					return "", err
				}
				var b strings.Builder
				if info.PublicKey != "" {
					fmt.Fprintf(&b, "Deploy key (добавьте в репозиторий, только чтение):\n\n%s\n\n", info.PublicKey)
				}
				if info.Access != nil {
					fmt.Fprintf(&b, "Доступа пока нет: %v\nДобавьте ключ, затем g → «Проверить доступ».", info.Access)
				} else {
					b.WriteString("Доступ есть. u — получить файлы.")
				}
				return b.String(), nil
			})
		})
	}
	if s.Git == nil {
		return m.openMenu("Git "+slug, []menuItem{{"c", "Подключить репозиторий", connect}})
	}
	return m.openMenu("Git "+slug+" · "+s.Git.URL+" @ "+s.Git.Branch, []menuItem{
		{"u", "Обновить из git", func(m Model) (Model, tea.Cmd) { return m.deploy(slug, app.DeployOptions{}) }},
		{"s", "Состояние и проверка доступа", func(m Model) (Model, tea.Cmd) {
			return m.run("Git "+slug, false, func(a *app.App) (string, error) {
				st, err := a.GitState(m.ctx, slug)
				if err != nil {
					return "", err
				}
				var b bytes.Buffer
				view.GitStatus(&b, st)
				if err := a.CheckGit(m.ctx, slug); err != nil {
					fmt.Fprintf(&b, "Доступ        нет: %v\nDeploy key    %s\n", err, a.DeployKey(slug))
				} else {
					b.WriteString("Доступ        есть\n")
				}
				return b.String(), nil
			})
		}},
		{"k", "Показать deploy key", func(m Model) (Model, tea.Cmd) {
			key := m.app.DeployKey(slug)
			if key == "" {
				key = "нет: репозиторий по HTTPS"
			}
			return m.show("Deploy key "+slug, key)
		}},
		{"c", "Другой адрес или ветка", connect},
		{"a", "Привязать файлы, которые уже лежат на сервере (--attach)", func(m Model) (Model, tea.Cmd) {
			return m.deploy(slug, app.DeployOptions{Attach: true})
		}},
		{"x", "Отключить репозиторий (файлы останутся)", func(m Model) (Model, tea.Cmd) {
			return m.run("Git "+slug, true, func(a *app.App) (string, error) { return "", a.DisconnectGit(slug) })
		}},
	})
}

func (m Model) mail(s *registry.Site) (Model, tea.Cmd) {
	slug := s.Slug
	if s.Type != registry.TypePHP {
		m.flash = "mail() есть только у сайтов php"
		return m, nil
	}
	mode := func(mode registry.MailMode) func(Model) (Model, tea.Cmd) {
		return func(m Model) (Model, tea.Cmd) {
			return m.run("Почта "+slug, true, func(a *app.App) (string, error) {
				return "", a.SetSiteMail(m.ctx, slug, app.SiteMailOptions{Mode: mode})
			})
		}
	}
	state, _, _ := m.app.MailState(slug)
	return m.openMenu("Почта "+slug+" · "+state, []menuItem{
		{"t", "Тестовое письмо", func(m Model) (Model, tea.Cmd) {
			return m.ask("Тестовое письмо "+slug, []field{{label: "Кому"}}, func(m Model, v []string) (Model, tea.Cmd) {
				return m.run("Тестовое письмо", false, func(a *app.App) (string, error) {
					log, err := a.TestMail(m.ctx, slug, v[0])
					if err == nil {
						log += "\nПисьмо на " + v[0] + " отправлено."
					}
					return log, err
				})
			})
		}},
		{"s", "Отправлять через SMTP сервера", mode(registry.MailServer)},
		{"o", "Не отправлять (тестовая копия сайта)", mode(registry.MailOff)},
		{"", "Свой SMTP сайта или SMTP сервера — командой: sitectl mail set / sitectl mail server", func(m Model) (Model, tea.Cmd) {
			return m.show("Почта", "Пароль SMTP вводится в терминале без эха:\n\n  sitectl mail server --host smtp.yandex.ru --user noreply@example.com\n  sitectl mail set "+slug+" --host smtp.yandex.ru --user noreply@example.com")
		}},
	})
}

const help = `Как в Midnight Commander: меню сверху — F9 (или 9), клавиши внизу — F1–F10 (или цифры 1–0).

F1  помощь                 F2  все действия с сайтом (или Enter)
F3  логи                   F4  изменить site.yaml
F5  перезапустить          F6  включить / выключить
F7  новый сайт             F8  удалить сайт
F9  меню                   F10 выход (или q)

Буквы работают прямо из списка сайтов:
l  логи                    r  перезапустить          s  вкл/выкл
o  домены                  p  настройки: PHP, память, корень, cron
e  site.yaml в редакторе   t  задачи cron            x  shell в контейнере
c  доступ: SFTP, shell, пароль, ключи
d  базы                    i  данные для подключения к базе
g  git                     u  обновить из git        m  почта
a  новый сайт              D  удалить сайт           S  состояние сервера
R  обновить список         ↑↓ выбрать сайт

Логи: a все, e ошибки, c cron, w запросы, m почта, f следить, r обновить.
Всё то же делается командами: sitectl --help.`
