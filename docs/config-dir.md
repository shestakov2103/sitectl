# .config/ — настройки проекта

Папка `.config/` лежит в корне файлов сайта (`/srv/sites/<slug>/www/.config/`, в контейнере — `/app/.config/`).
В ней то, что относится к самому проекту: правила веб-сервера, настройки PHP, задачи cron, скрипт деплоя. Её загружают
по SFTP вместе с сайтом или держат в git проекта.

```
.config/
  rules.caddy     правила Caddy вместо .htaccess
  php.ini         настройки PHP
  crontab         задачи cron
  deploy          скрипт после обновления из git
```

Все файлы необязательны: если файла нет, действует стандартное поведение. Форматы обычные — Caddyfile, ini, crontab,
shell, — примеры из документации подходят без переделки.

Общие правила:

- Папка закрыта для браузера, как и все скрытые файлы и папки (`.env`, `.git`), кроме `/.well-known/`.
- Всё из `.config/` работает **внутри контейнера сайта от пользователя сайта**. Root на сервере эти файлы не выполняет.
- `rules.caddy`, `php.ini`, `crontab` применяются при перезапуске сайта (меню, `sitectl site restart`, или сам деплой,
  если файлы изменились). Перед перезапуском утилита проверяет их; с ошибкой сайт не перезапускается, работает
  на старых настройках.
- В контейнере `HOME=/home/site`, поэтому служебные папки программ (`~/.config/composer` и т.п.) сюда не попадают.
  Если в `.config/` окажутся чужие файлы или папки, утилита предупредит.

## rules.caddy

Фрагмент Caddyfile, который вставляется в блок сайта. Используется для типов `php` и `static`.

Как устроен блок сайта (генерирует sitectl, правится только через `rules.caddy`):

```caddyfile
:8080 {
	root * /app/{webroot}
	encode zstd br gzip

	# скрытые файлы и папки закрыты, кроме /.well-known/
	@hidden {
		path */.*
		not path /.well-known/*
	}
	error @hidden 404

	# скрипт старта подставляет /app/.config/rules.caddy, если файл есть, иначе пустой файл
	import {$SITECTL_RULES}

	php_server                         # для php; для static — file_server
}
```

**Без `rules.caddy`**: статические файлы отдаются как есть, `*.php` выполняются, всё остальное, чего нет на диске,
уходит в `index.php` (фронт-контроллер). Этого хватает для Laravel, Symfony, WordPress и большинства скриптов.

Документация по директивам: https://caddyserver.com/docs/caddyfile/directives

### Частые правила .htaccess → Caddy

| .htaccess | rules.caddy |
|---|---|
| `Deny from all` для папки | `@private path /private/*`<br>`error @private 403` |
| `Redirect 301 /old /new` | `redir /old /new 301` |
| `RewriteRule ^old/(.*)$ /new/$1 [R=301]` | `@old path_regexp old ^/old/(.*)$`<br>`redir @old /new/{re.old.1} 301` |
| `Options -Indexes` | ничего: Caddy не показывает списки файлов |
| `php_flag engine off` в `uploads/` | `@uploadsphp path /uploads/*.php`<br>`error @uploadsphp 403` |
| `ExpiresActive` / `Cache-Control` | `@static path *.css *.js *.png *.jpg *.webp *.svg *.woff2`<br>`header @static Cache-Control "public, max-age=2592000"` |
| `AuthType Basic` | `basic_auth /admin/* { user $2a$14$хеш }` (хеш: `caddy hash-password`) |

## php.ini

Настройки PHP поверх стандартных (production). Используется для типа `php`.

```ini
memory_limit = 512M
upload_max_filesize = 128M
post_max_size = 128M
max_execution_time = 120
```

- Экран «Настройки PHP» в меню редактирует этот же файл: частые параметры — формой, остальное — как есть.
- `memory_limit` не может быть больше лимита памяти контейнера (`memory` в `site.yaml`); утилита предупредит.
- Файл читается после настроек образа (`PHP_INI_SCAN_DIR`), поэтому переопределить можно любой параметр. Настройки
  действуют только внутри контейнера сайта: снять его ограничения (пользователь, память, привилегии) из php.ini нельзя.

## crontab

Задачи cron. Выполняет supercronic внутри контейнера от пользователя сайта, рабочая папка — `/app`, часовой пояс — сервера.

```cron
# мин час день месяц день_недели команда
*/5 * * * * php artisan schedule:run
0 3 * * *   php bin/cleanup.php
```

- Формат — обычный crontab (5 полей) или с секундами (6–7 полей).
- Вывод задач попадает в логи сайта с пометкой задачи (меню → Логи → cron).
- По умолчанию задача не запускается, пока не закончился её предыдущий запуск; `cron.overlapping: true` в `site.yaml`
  это разрешает.
- `cron.enabled: false` в `site.yaml` выключает все задачи, не трогая файл.
- Задача «вызвать URL» — обычная строка с `curl`:
  `*/10 * * * * curl -fsS http://localhost:8080/cron.php?key=...`

## deploy

Скрипт, который выполняется после каждого обновления из git (`sitectl deploy`). Внутри контейнера, от пользователя
сайта, рабочая папка — `/app`.

```sh
#!/bin/sh
set -e
composer install --no-dev --optimize-autoloader --no-interaction
php artisan migrate --force
php artisan optimize
```

- Если у файла нет права на выполнение, он запускается как `sh -e .config/deploy`.
- Переменные: `DEPLOY_FROM` и `DEPLOY_TO` — коммиты до и после, `DEPLOY_BRANCH` — ветка.
- Ограничение по времени — 15 минут. Вывод показывается на экране и сохраняется в журнале деплоев.
- Скрипт выполняется после перезапуска, если деплой изменил `php.ini`, `rules.caddy` или `crontab`, — то есть уже
  с новыми настройками.
- Если скрипт завершился с ошибкой, код уже обновлён: утилита показывает ошибку, код возврата ненулевой; вывод —
  в `/srv/sites/<slug>/deploy.log`.

## Примеры

### JSmart

```
.config/rules.caddy
```
```caddyfile
import /app/system/caddy/jsmart.caddy
```
```
.config/crontab
```
```cron
* * * * * php system/vendor/bin/crunz schedule:run
```
`cron.overlapping` не включайте: если база подвиснет (например, кончилось место), запуски crunz будут копиться каждую
минуту. Долгий импорт каталога просто задержит следующие запуски.

### Laravel

Корень сайта определится сам (`public/`), правила не нужны.

```
.config/crontab
```
```cron
* * * * * php artisan schedule:run
```
```
.config/deploy
```
```sh
#!/bin/sh
set -e
composer install --no-dev --optimize-autoloader --no-interaction
php artisan migrate --force
php artisan optimize
```
`site.yaml`: `database.env: true` — данные базы придут в окружение, в `.env` их можно не писать.

### WordPress

Ничего не нужно: стандартное поведение (`index.php` как фронт-контроллер) совпадает с правилами WordPress.
Опционально закрыть выполнение PHP в загрузках:

```caddyfile
@uploadsphp path /wp-content/uploads/*.php
error @uploadsphp 403
```

### Простой PHP-скрипт

Ничего не нужно: закинуть файлы в `www/` по SFTP.

### Статический сайт с SPA (Vue, React)

Тип `static`, `webroot: dist`.

```caddyfile
try_files {path} /index.html
```
