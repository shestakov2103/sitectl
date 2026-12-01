# sitectl

Замена хостинг-панели для своего VDS. Каждый сайт работает в своём контейнере: FrankenPHP для PHP, Caddy для статики
или любой образ для Node. Впереди Traefik с сертификатами Let's Encrypt, базы — в общей MySQL. Утилита умеет SFTP
и shell внутри контейнера сайта, деплой из git, cron и отправку почты через внешний SMTP. Управление — через меню
в терминале или командами.

Статус: в разработке, первая версия.

## Что уже работает

```bash
sitectl init [--email admin@example.ru]   # система (Docker, firewall, fail2ban, swap, логи) + Traefik и MySQL
sitectl site add stim-tricotage.ru       # пользователь, папка, сеть, контейнер; www → 301 на основной
sitectl site list / show <сайт>
sitectl site apply <сайт>|--all          # применить site.yaml и .config/ (с проверкой)
sitectl site start|stop|restart <сайт>
sitectl site remove <сайт>

sitectl db add <сайт> [имя]             # база <сайт>_<имя> и пользователь MySQL сайта
sitectl db list [сайт] / info <сайт>     # базы; данные для подключения, блоки для .env и database.php
sitectl db import <сайт> <база> dump.sql.gz
sitectl db export <сайт> <база> [файл|-]
sitectl db password <сайт>
sitectl db remove <сайт> <база>
```

Дальше по ТЗ: SFTP и shell, деплой из git, почта сервера, логи, TUI, перенос со старого `site`.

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
Traefik с доменами и редиректами, cron, почта через SMTP (mailpit), SFTP внутрь контейнера, права и лимиты контейнера.
Каждый тест работает в своей временной папке, сети и compose-проекте и убирает их за собой.

Показать compose.yaml, который будет сгенерирован из site.yaml:

```bash
go run ./cmd/sitectl debug compose path/to/site.yaml --www path/to/files
```

`SITECTL_ROOT=/tmp/sitectl` переносит все папки sitectl (`/srv/sites`, `/etc/sitectl`, ...) под другой корень,
для опытов на своей машине.

Структура кода — [docs/spec.md, раздел 17](docs/spec.md#17-требования-к-коду).
