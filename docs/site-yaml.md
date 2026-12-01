# site.yaml — настройки сайта

`/srv/sites/<slug>/site.yaml` описывает, как запускать сайт. Его ведёт администратор: через меню, команды или
`sitectl site edit <slug>` (открывает файл в редакторе, после сохранения проверяет и применяет). Права — root, 600:
пользователь сайта этот файл не видит и не меняет.

Из `site.yaml` и папки `.config/` сайта утилита генерирует `compose.yaml`. Пароли сюда не пишутся, они лежат рядом
в `secrets.env`.

## Пример: PHP-сайт

```yaml
# sitectl site, версия формата
version: 1

slug: stim
type: php                       # php | static | app
enabled: true                   # false — контейнер остановлен, домены отвечают 503

domains:
  primary: stim-tricotage.ru
  aliases:
    - host: www.stim-tricotage.ru
      mode: redirect            # redirect — 301 на основной домен; serve — открывает тот же сайт
    - host: new.stim-tricotage.ru
      mode: serve

php:
  version: "8.4"

webroot: ""                     # пусто — автоопределение (public/ или корень); иначе подпапка: public, web, dist
memory: 1g                      # лимит памяти контейнера: сайт + cron + shell
cpus: 0                         # 0 — без лимита; 1.5 — полтора ядра

cron:
  enabled: true                 # false — не запускать .config/crontab (например, на время переезда)
  overlapping: false            # true — следующий запуск задачи не ждёт окончания предыдущего

database:
  user: stim                    # пользователь MySQL; по умолчанию slug
  names: [stim__main]           # базы сайта: <slug>__<имя>, дефис slug → _
  env: false                    # true — передать DB_HOST, DB_DATABASE, ... (первая база) в контейнер

access:
  user: stim                    # Linux-пользователь, владелец файлов; по умолчанию slug
  sftp: true
  shell: false
  keys:                         # SSH-ключи для входа (SFTP и shell)
    - ssh-ed25519 AAAA... ivan@laptop

git:
  url: git@github.com:owner/stim.git
  branch: main

mail:                           # отправка через PHP mail() (msmtp)
  mode: site                    # server — общий SMTP сервера (по умолчанию); site — свой, ниже; off — не отправлять
  host: smtp.yandex.ru
  port: 465
  tls: smtps                    # smtps (465) | starttls (587) | none
  user: noreply@stim-tricotage.ru
  from: noreply@stim-tricotage.ru   # адрес отправителя по умолчанию; пароль — в secrets.env (SMTP_PASSWORD)

env:                            # свои переменные окружения в контейнер
  APP_ENV: production
  JSMART_TASKS_DISABLED: ""

created: 2026-12-01
```

## Пример: статический сайт

```yaml
version: 1
slug: land
type: static
enabled: true
domains:
  primary: land.ru
  aliases:
    - host: www.land.ru
      mode: redirect
webroot: dist
memory: 128m
access:
  sftp: true
```

## Пример: приложение (Node)

```yaml
version: 1
slug: api
type: app
enabled: true
domains:
  primary: api.example.ru
app:
  image: node:22-alpine
  command: ["node", "server.js"]
  port: 3000                    # порт, на котором приложение слушает HTTP внутри контейнера
memory: 512m
git:
  url: git@github.com:owner/api.git
  branch: main
```

Для `app` файлы сайта тоже монтируются в `/app`, работают `.config/crontab` и `.config/deploy`;
`rules.caddy` и `php.ini` не используются.

## Поля

| Поле | Тип | По умолчанию | Описание |
|---|---|---|---|
| `version` | число | 1 | версия формата файла |
| `slug` | строка | — | имя сайта, не меняется (см. spec.md, раздел 5) |
| `type` | `php`, `static`, `app` | `php` | тип сайта |
| `enabled` | bool | `true` | запущен ли сайт |
| `domains.primary` | домен | — | основной домен |
| `domains.aliases[].host` | домен | — | дополнительный домен |
| `domains.aliases[].mode` | `serve`, `redirect` | `redirect` | открыть сайт или 301 на основной |
| `php.version` | строка | из `config.yaml` | версия PHP, только для `php` |
| `webroot` | путь | авто | подпапка, которая отдаётся в браузер |
| `memory` | `512m`, `1g` | `1g` (`php`), `128m` (`static`) | лимит памяти |
| `cpus` | число | 0 | лимит CPU, 0 — без лимита |
| `cron.enabled` | bool | `true` | запускать ли `.config/crontab` |
| `cron.overlapping` | bool | `false` | разрешить перекрытие запусков |
| `database.user` | строка | slug | пользователь MySQL |
| `database.names` | список | `[]` | базы сайта |
| `database.env` | bool | `false` | передать данные первой базы в окружение |
| `access.user` | строка | slug | Linux-пользователь сайта |
| `access.sftp` | bool | `false` | вход по SFTP |
| `access.shell` | bool | `false` | вход в shell контейнера |
| `access.keys` | список | `[]` | публичные SSH-ключи |
| `git.url` | строка | — | репозиторий; нет поля — git не подключён |
| `git.branch` | строка | `main` | ветка |
| `app.image` | строка | — | образ, только для `app` |
| `app.command` | список | из образа | команда запуска |
| `app.port` | число | — | порт HTTP внутри контейнера |
| `mail.mode` | `server`, `site`, `off` | `server` | чей SMTP использует `mail()` |
| `mail.host`, `mail.port` | строка, число | — | SMTP-сервер (для `site`) |
| `mail.tls` | `smtps`, `starttls`, `none` | `smtps` | шифрование |
| `mail.user` | строка | — | логин SMTP |
| `mail.from` | адрес | `mail.user` | отправитель по умолчанию |
| `env` | словарь | `{}` | переменные окружения |
| `created` | дата | — | дата создания |

Поля `database.user`, `database.names` и `access.user` обычно равны префиксу и не заполняются руками. Явные значения
нужны сайтам, перенесённым со старого скрипта (`migrate`), где имена были другими.

## Проверки при сохранении

- `slug` совпадает с именем папки и не менялся.
- Домены — корректные имена; ни один домен не занят другим сайтом; основной домен не повторяется в алиасах.
- `php.version` — из списка доступных версий; `memory` — вида `512m` или `1g` и не больше памяти сервера.
- `webroot` — подпапка внутри `www/`, без `..`.
- Базы из `database.names` существуют (или будут созданы командой `db add`, не правкой файла).
- `env` не переопределяет служебные переменные (`HOME`, `PHP_INI_SCAN_DIR`, `SERVER_NAME` и т.п.).

При ошибке файл не сохраняется, контейнер не трогается, ошибка показывается с номером строки.

## secrets.env

`/srv/sites/<slug>/secrets.env`, root, 600. Пишет только утилита.

```
DB_PASSWORD=...
SFTP_PASSWORD_SET=2026-12-01        # дата, сам пароль хранится только как хеш в /etc/shadow
```

## Общие настройки сервера: /etc/sitectl/config.yaml

```yaml
version: 1
acme_email: admin@example.ru
timezone: Europe/Moscow
php:
  versions: ["8.3", "8.4", "8.5"]
  default: "8.4"
images:
  registry: ghcr.io/<owner>
mysql:
  image: mysql:9.7.4
  buffer_pool: 512M
traefik:
  image: traefik:v3.8.0
firewall:
  allow: [10050]            # TCP-порты кроме SSH, 80, 443: например агент мониторинга хостинга (Timeweb)
mail:                       # общий SMTP для сайтов с mail.mode: server; пароль — /var/lib/sitectl/smtp_password
  host: smtp.yandex.ru
  port: 465
  tls: smtps
  user: noreply@example.ru
  from: noreply@example.ru
```
