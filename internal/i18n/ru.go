package i18n

// The Russian catalog: the language of the project and the fallback for every other one.
func init() {
	Register("ru", ruTUI)
	Register("ru", ruApp)
}

// ruApp are texts of the app layer that end up outside the terminal.
var ruApp = map[string]string{
	// the page of a new site (www/index.html), until its files are uploaded; %s is the domain
	"app.stub.page": `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>%[1]s</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font:16px/1.5 -apple-system,"Segoe UI",Roboto,sans-serif;background:#f5f6f8;color:#2b2f36}
main{max-width:34rem;padding:2rem}
h1{font-size:1.6rem;margin:0 0 .5rem}
p{margin:.4rem 0;color:#5b6270}
</style>
</head>
<body>
<main>
<h1>%[1]s</h1>
<p>Сайт работает и ждёт файлы.</p>
<p>Загрузите их по SFTP или подключите git — эта страница исчезнет.</p>
</main>
</body>
</html>
`,
}

// ruTUI are the texts of the menu (internal/tui).
var ruTUI = map[string]string{
	// main screen
	"tui.sites":         "Сайты",
	"tui.no_sites":      "Сайтов нет — F7, чтобы добавить первый",
	"tui.broken_yaml":   "ошибка в site.yaml",
	"tui.col.site":      "Сайт",
	"tui.col.domain":    "Домен",
	"tui.col.type":      "Тип",
	"tui.col.state":     "Состояние",
	"tui.state.off":     "выключен",
	"tui.header.ram":    "память %s / %s",
	"tui.header.disk":   "диск: свободно %s",
	"tui.loading":       "загрузка…",
	"tui.none":          "нет",
	"tui.on":            "вкл",
	"tui.off":           "выкл",
	"tui.turn_on":       "включить",
	"tui.turn_off":      "выключить",
	"tui.reloaded":      "Список обновлён.",
	"tui.broken_site":   "site.yaml сайта %s с ошибкой: F4 — исправить",
	"tui.done":          "%s: готово",
	"tui.error":         "Ошибка",
	"tui.cancel":        "Отмена",
	"tui.cancelled":     "%s: отменено, ничего не изменено.",
	"tui.save":          "Сохранить",
	"tui.server":        "Сервер",
	"tui.editor_failed": "редактор: %s",

	// function keys
	"tui.key.help":    "Помощь",
	"tui.key.actions": "Действия",
	"tui.key.logs":    "Логи",
	"tui.key.edit":    "Правка",
	"tui.key.restart": "Перезапуск",
	"tui.key.toggle":  "Вкл/Выкл",
	"tui.key.new":     "Новый",
	"tui.key.delete":  "Удалить",
	"tui.key.menu":    "Меню",
	"tui.key.quit":    "Выход",

	// card
	"tui.card.state":        "Статус",
	"tui.card.domains":      "Домены",
	"tui.card.php":          "PHP",
	"tui.card.image":        "Образ",
	"tui.card.static":       "Статика",
	"tui.card.root":         "корень %s",
	"tui.card.databases":    "Базы",
	"tui.card.cron":         "Cron",
	"tui.card.git":          "Git",
	"tui.card.access":       "Доступ",
	"tui.card.access_value": "SFTP %s · shell %s",
	"tui.card.mail":         "Почта",
	"tui.card.files":        "Файлы",
	"tui.card.fix_yaml":     "F4 — исправить site.yaml",
	"tui.cert.redirect":     "→ основной",
	"tui.cert.expired":      "✗ истёк",
	"tui.cert.until":        "✓ до %s",
	"tui.cert.none":         "нет сертификата",
	"tui.cron.none":         "нет задач",
	"tui.cron.jobs.one":     "%d задача",
	"tui.cron.jobs.few":     "%d задачи",
	"tui.cron.jobs.many":    "%d задач",
	"tui.cron.off":          "выключен",
	"tui.cron.last":         "последний %s",
	"tui.git.none":          "не подключён",
	"tui.git.not_cloned":    "файлы не получены",
	"tui.git.clean":         "чисто",
	"tui.git.changes.one":   "правки: %d файл",
	"tui.git.changes.few":   "правки: %d файла",
	"tui.git.changes.many":  "правки: %d файлов",

	// actions
	"tui.actions.title":  "Действия · %s · %s",
	"tui.group.site":     "Сайт",
	"tui.group.access":   "Файлы и доступ",
	"tui.group.db":       "Базы данных",
	"tui.group.git":      "Git",
	"tui.group.mail":     "Почта",
	"tui.group.danger":   "Опасно",
	"tui.act.new":        "Новый сайт…",
	"tui.act.logs":       "Логи: запросы, ошибки, cron, почта",
	"tui.act.restart":    "Перезапустить (перечитать .config/)",
	"tui.act.stop":       "Выключить сайт",
	"tui.act.start":      "Включить сайт",
	"tui.act.domains":    "Домены…",
	"tui.act.settings":   "Настройки: PHP, память, корень, cron…",
	"tui.act.edit":       "Изменить site.yaml в редакторе",
	"tui.act.cron":       "Задачи cron",
	"tui.act.access":     "SFTP и shell: вкл/выкл, пароль, ключи…",
	"tui.act.shell":      "Открыть shell в контейнере сайта",
	"tui.act.databases":  "Базы: добавить, удалить, новый пароль…",
	"tui.act.dbinfo":     "Данные для подключения к базе",
	"tui.act.git":        "Репозиторий: подключить, состояние, ключ…",
	"tui.act.deploy":     "Обновить из git",
	"tui.act.mail":       "Почта mail(): тестовое письмо, SMTP…",
	"tui.act.delete":     "Удалить сайт…",
	"tui.act.server":     "Состояние сервера",
	"tui.act.reload":     "Обновить список",
	"tui.act.help":       "Помощь",
	"tui.act.quit":       "Выход",
	"tui.section.site":   "Сайт",
	"tui.section.db":     "Базы",
	"tui.section.access": "Доступ",
	"tui.section.git":    "Git",
	"tui.section.mail":   "Почта",
	"tui.section.server": "Сервер",

	// running actions
	"tui.run.stop":          "Выключение %s",
	"tui.run.start":         "Запуск %s",
	"tui.run.restart":       "Перезапуск %s",
	"tui.run.dbinfo":        "Данные БД %s",
	"tui.run.cron":          "Cron %s",
	"tui.run.delete":        "Удаление %s",
	"tui.run.add":           "Новый сайт %s",
	"tui.run.edit":          "Изменение %s",
	"tui.run.deploy":        "Обновление %s из git",
	"tui.run.dbadd":         "Новая база %s",
	"tui.run.dbremove":      "Удаление базы %s",
	"tui.run.dbpassword":    "Новый пароль MySQL %s",
	"tui.run.access":        "Доступ %s",
	"tui.run.sshpassword":   "Пароль SSH %s",
	"tui.run.key":           "SSH-ключ %s",
	"tui.run.domain":        "Домен %s",
	"tui.run.primary":       "Основной домен %s",
	"tui.run.domain_remove": "Удаление домена %s",
	"tui.run.git":           "Git %s",
	"tui.run.mail":          "Почта %s",

	// dialogs
	"tui.confirm":          "Подтвердить",
	"tui.confirm.type":     "Введите %s",
	"tui.confirm.mismatch": "не совпадает: нужно %s",
	"tui.output.close":     "Enter — закрыть  ↑↓ PgUp PgDn — прокрутка",
	"tui.output.next":      "Enter — дальше",
	"tui.delete.title":     "Удаление сайта %s",
	"tui.delete.warning":   "Будут удалены контейнер, файлы, базы, пользователь MySQL и Linux-пользователь сайта. Это не отменить.",

	// new site
	"tui.add.title":       "Новый сайт",
	"tui.add.button":      "Создать",
	"tui.add.domain":      "Домен",
	"tui.add.domain_hint": "например example.com; www добавится сам и будет переводить на основной. Enter — создать, Tab — следующее поле",
	"tui.add.slug":        "Имя сайта",
	"tui.add.slug_hint":   "пусто — из домена; латиница, цифры и дефис, потом не меняется",
	"tui.add.type":        "Тип",
	"tui.add.php":         "PHP",
	"tui.add.next":        "Дальше: файлы по SFTP (Доступ), база (Базы), git (Git) — F2 на сайте.",

	// edit
	"tui.edit.unchanged": "site.yaml: изменений нет.",
	"tui.edit.refused":   "site.yaml не изменён; F4 — открыть снова.",

	// deploy
	"tui.deploy.changes":         "Правки на сервере · %s",
	"tui.deploy.stash":           "Сохранить их в ветку server-changes-… и обновить",
	"tui.deploy.discard":         "Сбросить их и обновить…",
	"tui.deploy.discard_title":   "Сброс правок %s",
	"tui.deploy.discard_warning": "Правки файлов из git на сервере пропадут.",
	"tui.deploy.nothing":         "Ничего не делать",

	// databases
	"tui.db.title":          "Базы · %s",
	"tui.db.add":            "Добавить базу…",
	"tui.db.add_title":      "Новая база · %s",
	"tui.db.add_button":     "Создать",
	"tui.db.name":           "Имя: %s",
	"tui.db.remove":         "Удалить %s (%s)…",
	"tui.db.remove_title":   "Удаление базы %s",
	"tui.db.remove_warning": "База и все её данные будут удалены. Это не отменить.",
	"tui.db.password":       "Новый пароль MySQL",
	"tui.db.password_done":  "Пароль: %s\nСайты с database.env получили его сами; в конфиге сайта его нужно заменить.",
	"tui.db.info":           "Хост      %s\nПорт      %d\nЛогин     %s\nПароль    %s\n",
	"tui.db.info_db":        "База      %s (%s)\n",

	// access
	"tui.access.title":         "Доступ · %s · пользователь %s",
	"tui.access.sftp":          "SFTP: %s",
	"tui.access.shell":         "Shell: %s",
	"tui.access.password":      "Новый пароль SSH/SFTP",
	"tui.access.password_done": "Логин   %s\nПароль  %s\n\nПароль показан один раз и нигде не хранится — сохраните его сейчас.",
	"tui.access.add_key":       "Добавить SSH-ключ…",
	"tui.access.key_title":     "SSH-ключ · %s",
	"tui.access.add_button":    "Добавить",
	"tui.access.key":           "Ключ",
	"tui.access.key_hint":      "публичный ключ: ssh-ed25519 AAAA… комментарий",
	"tui.access.remove_key":    "Удалить ключ %s: %s",

	// domains
	"tui.domain.title":        "Домены · %s · основной %s",
	"tui.domain.add_serve":    "Добавить домен, открывает сайт…",
	"tui.domain.add_redirect": "Добавить домен, переводит на основной (301)…",
	"tui.domain.add_title":    "Новый домен · %s",
	"tui.domain.add_button":   "Добавить",
	"tui.domain.domain":       "Домен",
	"tui.domain.primary":      "Сделать основным %s",
	"tui.domain.remove":       "Удалить %s",

	// settings
	"tui.settings.title":         "Настройки · %s",
	"tui.settings.php":           "PHP %s (сейчас %s)",
	"tui.settings.memory":        "Память контейнера (сейчас %s)…",
	"tui.settings.memory_label":  "Память: 512m, 1g, 2g",
	"tui.settings.webroot":       "Корень сайта (папка с index.php)…",
	"tui.settings.webroot_label": "Подпапка, например public; пусто — определять самому",
	"tui.settings.cron":          "Cron: %s",
	"tui.settings.overlapping":   "Перекрытие задач cron: %s",
	"tui.settings.allow":         "разрешить",
	"tui.settings.forbid":        "запретить",

	// git
	"tui.git.title":           "Git · %s",
	"tui.git.title_url":       "Git · %s · %s @ %s",
	"tui.git.connect":         "Подключить репозиторий…",
	"tui.git.connect_button":  "Подключить",
	"tui.git.url":             "Адрес",
	"tui.git.url_hint":        "git@github.com:owner/repo.git или https://… (публичный)",
	"tui.git.branch":          "Ветка",
	"tui.git.key_text":        "Deploy key (добавьте в репозиторий, только чтение):\n\n%s\n\n",
	"tui.git.no_access":       "Доступа пока нет: %v\nДобавьте ключ, затем Git → «Состояние и проверка доступа».",
	"tui.git.access_ok":       "Доступ есть. Обновить из git — получить файлы.",
	"tui.git.state":           "Состояние и проверка доступа",
	"tui.git.state_no_access": "Доступ        нет: %v\nDeploy key    %s\n",
	"tui.git.state_access":    "Доступ        есть\n",
	"tui.git.show_key":        "Показать deploy key",
	"tui.git.no_key":          "нет: репозиторий по HTTPS",
	"tui.git.key_title":       "Deploy key · %s",
	"tui.git.change":          "Другой адрес или ветка…",
	"tui.git.attach":          "Привязать файлы, которые уже лежат на сервере",
	"tui.git.disconnect":      "Отключить репозиторий (файлы останутся)",

	// mail
	"tui.mail.title":      "Почта · %s · %s",
	"tui.mail.php_only":   "mail() есть только у сайтов php.",
	"tui.mail.test":       "Тестовое письмо…",
	"tui.mail.test_title": "Тестовое письмо · %s",
	"tui.mail.send":       "Отправить",
	"tui.mail.to":         "Кому",
	"tui.mail.sent":       "Письмо на %s отправлено.",
	"tui.mail.server":     "Отправлять через SMTP сервера",
	"tui.mail.off":        "Не отправлять (тестовая копия сайта)",
	"tui.mail.own":        "Свой SMTP или SMTP сервера…",
	"tui.mail.own_title":  "SMTP",
	"tui.mail.own_text":   "Пароль SMTP вводится в терминале без эха, командой:\n\n  sitectl mail server --host smtp.yandex.ru --user noreply@example.com\n  sitectl mail set %s --host smtp.yandex.ru --user noreply@example.com",

	// logs
	"tui.logs.title":     "Логи %s",
	"tui.logs.all":       "все",
	"tui.logs.errors":    "ошибки",
	"tui.logs.cron":      "cron",
	"tui.logs.access":    "запросы",
	"tui.logs.mail":      "почта",
	"tui.logs.following": "слежу",
	"tui.logs.empty":     "строк нет",
	"tui.logs.keys":      " [#5fafff::b]a[-::-] все  [#5fafff::b]e[-::-] ошибки  [#5fafff::b]c[-::-] cron  [#5fafff::b]w[-::-] запросы  [#5fafff::b]m[-::-] почта  [#5fafff::b]f[-::-] следить  [#5fafff::b]r[-::-] обновить  [#5fafff::b]Esc[-::-] назад",

	// help
	"tui.help.title": "Помощь",
	"tui.help": `Внизу — функциональные клавиши; каждую можно нажать цифрой (1–0), если терминал занял F-клавишу.

F1  помощь                  F2  все действия с сайтом (или Enter)
F3  логи                    F4  изменить site.yaml
F5  перезапустить           F6  включить / выключить
F7  новый сайт              F8  удалить сайт
F9  меню разделов           F10 выход (или q)

Буквы работают прямо из списка сайтов:
l  логи                     r  перезапустить          s  вкл/выкл
o  домены                   p  настройки: PHP, память, корень, cron
e  site.yaml в редакторе    t  задачи cron            x  shell в контейнере
c  доступ: SFTP, shell, пароль, ключи
d  базы                     i  данные для подключения к базе
g  git                      u  обновить из git        m  почта
a  новый сайт               D  удалить сайт           S  состояние сервера
R  обновить список          ↑↓ выбрать сайт

Логи: a все, e ошибки, c cron, w запросы, m почта, f следить, r обновить.
Всё то же делается командами: sitectl --help.`,
}
