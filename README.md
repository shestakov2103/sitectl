# sitectl

Замена хостинг-панели для своего VDS. Каждый сайт работает в своём контейнере: FrankenPHP для PHP, Caddy для статики
или любой образ для Node. Впереди Traefik с сертификатами Let's Encrypt, базы — в общей MySQL. Утилита умеет SFTP
и shell внутри контейнера сайта, деплой из git, cron и отправку почты через внешний SMTP. Управление — через меню
в терминале или командами.

Статус: в разработке, первая версия.

## Установка

```bash
curl -fsSL https://raw.githubusercontent.com/shestakov2103/sitectl/main/scripts/install.sh | sh
sitectl init --email admin@example.com
```

Обновление: `sitectl self-update`, образы сайтов: `sitectl images pull --apply`.

## Что уже работает

`sitectl` без аргументов открывает меню в терминале: таблица сайтов с карточкой выбранного (состояние, память,
сертификаты, базы, cron, git, доступ, почта), окна действий и формы по центру, меню разделов (F9) и клавиши F1–F10 снизу
(или цифры 1–0). Тексты меню — в каталоге `internal/i18n`, перевод на другой язык — новый файл каталога.
То же доступно командами:

```bash
sitectl init [--email admin@example.com]   # система (Docker, firewall, fail2ban, swap, логи) + Traefik и MySQL
sitectl site add example.com       # пользователь, папка, сеть, контейнер; www → 301 на основной
sitectl site list / show <сайт>
sitectl site apply <сайт>|--all          # применить site.yaml и .config/ (с проверкой)
sitectl site set <сайт> php=8.3 memory=2g cron=off   # или site edit <сайт> — site.yaml в редакторе
sitectl site start|stop|restart <сайт>
sitectl site remove <сайт>

sitectl db add <сайт> [имя]             # база <сайт>_<имя> и пользователь MySQL сайта
sitectl db list [сайт] / info <сайт>     # базы; данные для подключения, блоки для .env и database.php
sitectl db import <сайт> <база> dump.sql.gz
sitectl db export <сайт> <база> [файл|-]
sitectl db password <сайт>
sitectl db remove <сайт> <база>
sitectl access sftp on|off <сайт>         # SFTP внутрь контейнера сайта
sitectl access shell on|off <сайт>        # shell в контейнере (composer, php, git)
sitectl access password <сайт>           # пароль, показывается один раз
sitectl access key add <сайт> ivan.pub   # или remove <сайт> <номер|комментарий>
sitectl access show <сайт>

sitectl git connect <сайт> git@github.com:owner/repo.git [--branch main]   # deploy key, проверка доступа
sitectl git status|key|disconnect <сайт>
sitectl deploy <сайт> [--discard | --stash-branch] [--attach]   # fetch, правки на сервере, ff-only, .config/deploy

sitectl mail server [--host smtp.yandex.ru --user noreply@example.com | --off]   # общий SMTP для PHP mail()
sitectl mail set <сайт> [--host … | --server | --off]
sitectl mail test <сайт> me@example.ru  # письмо через mail() изнутри контейнера

sitectl status                           # сервер: память, диск, Traefik, MySQL, fail2ban; сайты: память, CPU
sitectl logs <сайт> [-f] [--errors|--cron|--access|--mail] [--grep текст] [--since 1h]
sitectl shell <сайт> [-- composer install]
sitectl domain add <сайт> <домен> [--redirect] / remove / primary
sitectl cron list <сайт>                 # задачи, следующий и последний запуск

sitectl migrate [--dry-run] [--slug домен=имя]   # сайты старого скрипта site → sitectl
```

Все пункты первой версии по ТЗ сделаны.

## Документация

- [docs/spec.md](docs/spec.md) — ТЗ первой версии
- [docs/site-yaml.md](docs/site-yaml.md) — настройки сайта и сервера
- [docs/config-dir.md](docs/config-dir.md) — папка `.config/` в проекте сайта
- [docs/security.md](docs/security.md) — пользователи, права, изоляция

## Разработка

Нужен Go 1.27+.

```bash
make check     # gofmt, go vet, тесты
make build     # dist/sitectl
make linux     # dist/sitectl-linux-amd64, dist/sitectl-linux-arm64
make integration        # тестовые образы и проверка в настоящих контейнерах (нужен Docker), с init в Debian
make integration-fast   # то же без init в Debian (он несколько минут качает пакеты)
```

Интеграционные тесты (`test/integration`) поднимают сайты из сгенерированного compose.yaml: PHP, статика, Node,
Traefik с доменами и редиректами, cron, почта через SMTP (mailpit), SFTP внутрь контейнера, деплой из git-сервера по SSH, права и лимиты контейнера.
Каждый тест работает в своей временной папке, сети и compose-проекте и убирает их за собой.

Показать compose.yaml, который будет сгенерирован из site.yaml:

```bash
go run ./cmd/sitectl debug compose path/to/site.yaml --www path/to/files
```

`SITECTL_ROOT=/tmp/sitectl` переносит все папки sitectl (`/srv/sites`, `/etc/sitectl`, ...) под другой корень,
для опытов на своей машине.

Структура кода — [docs/spec.md, раздел 17](docs/spec.md#17-требования-к-коду).
