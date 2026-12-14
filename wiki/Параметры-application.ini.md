# Параметры application.ini — что реально работает в Go

`smgo` использует тот же `application.ini`, что и PHP-версия: **16 секций / 136 параметров**
(плюс служебная `[version]`). Движок конфигов (`internal/config`) читает и **перезаписывает файл
побайтно-совместимо** (On/Off, кавычки, комментарии-описания) — админка Go правит тот же файл,
что и админка PHP. Неизвестные PHP-параметры теряются при Save() — ровно как в PHP.

Легенда: **✅** — параметр влияет на рантайм Go · **🟡** — парсится и round-trip'ится, но поведение
Go фиксировано дефолтом (безопасно, но knob не крутится) · **➖** — осмыслен только в PHP (не
применим: PHP-FPM/curl/mail()/syslog-специфика) · **⚙️** — служебный.

Счёт: **82 ✅ (из них 4 добавлены на security-аудите) / 27 🟡 / 25 ➖ / 2 ⚙️** из 136.


## [webmail]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `title` | `SnappyMail Webmail` | `Example MAIL` | ✅ | Заголовок страницы |
| `loading_description` | `SnappyMail` | `` | ✅ | Текст на заставке при старте |
| `favicon_url` | `` | `` | ✅ | URL фавиконки |
| `app_path` | `` | `` | ➖ PHP-only | Путь к приложению (для вложенных установок) |
| `theme` | `Default` | `BlackWood` | ✅ | Тема по умолчанию |
| `allow_themes` | On | On | ✅ | Разрешить выбор темы в настройках |
| `allow_user_background` | Off | Off | ✅ | Разрешить пользовательский фон. гейт фонов пользователя |
| `language` | `en` | `en` | ✅ | Язык по умолчанию |
| `allow_languages_on_settings` | On | On | ✅ | Разрешить выбор языка в настройках |
| `allow_additional_accounts` | On | Off | ✅ | Разрешить доп. аккаунты (Capa::ADDITIONAL_ACCOUNTS). Capa мультиаккаунта |
| `allow_additional_identities` | On | On | ✅ | Разрешить доп. идентичности (Capa::IDENTITIES) |
| `popup_identity` | On | On | 🟡 парсится, поведение = дефолт | Открывать окно идентичности после логина, если не задана |
| `messages_per_page` | 20 | 50 | ✅ | Сообщений на странице по умолчанию. дефолт листания |
| `message_read_delay` | 5 | 5 | ✅ | Помечать прочитанным через N сек. |
| `min_refresh_interval` | 5 | 5 | ✅ | Минимальный интервал проверки почты, мин |
| `attachment_size_limit` | min(upload_max_filesize, 25) | 50 | ✅ | Лимит загрузки вложений, МБ (0 = безлимит). кап загрузки вложений и zip (live-тест 50 МБ/+1КБ) |
| `compress_output` | Off | Off | 🟡 парсится, поведение = дефолт | Brotli/gzip сжатие вывода (если веб-сервер не делает) |

## [interface]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `show_attachment_thumbnail` | On | On | ✅ | Миниатюры вложений (Capa::ATTACHMENT_THUMBNAILS). Capa миниатюр |

## [contacts]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `enable` | Off | Off | ✅ | Включить контакты (Capa::CONTACTS). Capa контактов (Go: встроенный SQLite) |
| `allow_sync` | Off | On | ✅ | Разрешить CardDAV-синхронизацию |
| `sync_interval` | 20 | 20 | ✅ | Интервал синхронизации, мин (клампится 20..320) |
| `type` | `sqlite` | `sqlite` | ✅ | Драйвер PDO: sqlite/mysql/pgsql |
| `pdo_dsn` | `host=127.0.0.1;port=3306;dbname=snappymail` | так же | ✅ | DSN для mysql/pgsql |
| `pdo_user` | `root` | `root` | ✅ | Пользователь БД |
| `pdo_password` | `` | `` | ✅ | Пароль БД |
| `mysql_ssl_ca` | `` | `` | ✅ | PEM CA-сертификат для MySQL |
| `mysql_ssl_verify` | On | On | ✅ | Проверять сертификат MySQL |
| `mysql_ssl_ciphers` | `` | `` | ✅ | Шифры MySQL TLS (`HIGH`) |
| `sqlite_global` | is_file(AddressBook.sqlite) | Off | ✅ | Глобальная SQLite vs per-user (см. §5) |
| `suggestions_limit` | 20 | 20 | ✅ | Лимит автоподсказок адресов |

## [security]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `custom_server_signature` | `SnappyMail` | `SnappyMail` | ➖ PHP-only | Подпись сервера |
| `x_xss_protection_header` | `1; mode=block` | так же | ➖ PHP-only | Значение заголовка X-XSS-Protection |
| `gnupg` | On | Off | ✅ | GnuPG (Capa::GNUPG). Capa GnuPG (+ наличие бинарника gpg) |
| `openpgp` | On | Off | ✅ | OpenPGP (Capa::OPENPGP). Capa OpenPGP.js |
| `auto_verify_signatures` | Off | Off | ✅ | Автопроверка подписей |
| `trusted_authserv_ids` | `` | `` | ✅ | Какие authserv-id (DKIM/SPF/DMARC) считать доверенными |
| `allow_admin_panel` | On | On | ✅ | Доступ к админке |
| `admin_login` | `admin` | `admin` | ✅ | Логин админ-панели |
| `admin_password` | `` | `$2y$10$ytT4...` (bcrypt) | ✅ | Хеш пароля админа. bcrypt-хеш, x/crypto/bcrypt совместим |
| `admin_totp` | `` | `` | ✅ | Secret TOTP для админа |
| `insecure_cryptkey` | Off | Off | ✅ | Ключ шифрования = email вместо пароля IMAP |
| `force_https` | Off | On | ✅ | Принудительный HTTPS. редирект на HTTPS (на куки Secure НЕ влияет — паритет PHP) |
| `hide_x_mailer_header` | On | On | ✅ | Убирать X-Mailer |
| `max_sys_getloadavg` | 0.0 | 0 | ➖ PHP-only | Порог загрузки сервера для 503 |
| `content_security_policy` | `` | `` | ✅ *(добавлено на security-аудите)* | Значение CSP-заголовка |
| `csp_report` | Off | Off | ✅ *(добавлено на security-аудите)* | Логировать CSP-нарушения |
| `encrypt_cipher` | `aes-256-cbc-hmac-sha1` | `aes-128-cfb8` | ✅ | OpenSSL-шифр для шифрования секретов (подбирается автоматически при Load). шифр .cryptkey; Go читает и sodium, и PHP-шифры |
| `cookie_samesite` | `Strict` | `Strict` | ✅ | SameSite для cookie (`Strict/Lax/None`). Strict/Lax/None для всех cookie |
| `secfetch_allow` | `` | `` | ✅ *(добавлено на security-аудите)* | Доп. разрешённые комбинации Sec-Fetch-* |

## [admin_panel]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `host` | `` | `` | ✅ | Виртуальный хост, на котором доступна админка |
| `key` | `admin` | `admin` | ✅ | URL-ключ админки (`?admin=<key>`) |
| `allow_update` | Off | Off | ➖ PHP-only | Разрешить обновление из админки |
| `language` | `en` | `ru` | ✅ | Язык админ-панели |

## [ssl]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `verify_certificate` | On | On | ✅ | Требовать проверку сертификата |
| `allow_self_signed` | Off | Off | ✅ | Допустить self-signed |
| `security_level` | 1 | 1 | ✅ | OpenSSL security level |
| `cafile` | `` | `` | ➖ PHP-only | Путь к CA bundle |
| `capath` | `` | `` | ➖ PHP-only | Хэшированный CA-каталог |
| `local_cert` | `` | `` | ➖ PHP-only | Клиентский сертификат (pem с приватным ключом) |
| `disable_compression` | On | On | ✅ | Отключить TLS-компрессию (CRIME) |

## [capa]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `dangerous_actions` | On | On | ✅ | Очистка папки / удаление мимо корзины (Capa::DANGEROUS_ACTIONS). очистка папки / удаление мимо корзины |
| `attachments_actions` | On | On | ✅ | Скачивание вложений zip-архивом (Capa::ATTACHMENTS_ACTIONS). гейт «скачать zip» |

## [login]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `default_domain` | `` | `example.com` | ✅ | Домен по умолчанию при логине без `@domain` (спец-значения: `HTTP_HOST`, `SERVER_NAME`, `gethostname`). домен при логине без @ (вкл. спец-значения) |
| `allow_languages_on_login` | On | On | ✅ | Выбор языка на экране логина |
| `determine_user_language` | On | On | ✅ | Язык из `Accept-Language` |
| `determine_user_domain` | Off | Off | ✅ | Домен из HTTP_HOST без `www.` |
| `sign_me_auto` | `DefaultOff` | `DefaultOff` | ✅ | «Запомнить меня»: `DefaultOff/DefaultOn/Unused` (SignMeType). поведение «Запомнить меня» |
| `fault_delay` | 5 | 5 | ✅ | Задержка ответа при неудачном логине, сек |

## [plugins]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `enable` | Off | On | ✅ | Включить поддержку плагинов. показ UI плагина смены пароля |
| `enabled_list` | `` | `` | ✅ | Список включённых плагинов через запятую |

## [defaults]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `view_editor_type` | `Html` | `Html` | ✅ | Режим редактора (Plain/Html) |
| `view_layout` | 1 | 1 | ✅ | 0 — без превью, 1 — сбоку, 2 — снизу |
| `view_use_checkboxes` | On | On | ✅ | Чекбоксы в списке писем |
| `view_show_next_message` | On | On | ✅ | Показывать следующее письмо после (пере)мещения |
| `autologout` | 30 | 30 | ✅ | Автологаут, мин |
| `view_html` | On | On | ✅ | Рендерить HTML по умолчанию |
| `show_images` | Off | Off | 🟡 парсится, поведение = дефолт | Показывать изображения |
| `view_images` | `ask` | `ask` | ✅ | Внешние изображения: `ask/match/always` |
| `contacts_autosave` | On | On | ✅ | Автосохранение контактов из писем |
| `mail_list_grouped` | Off | Off | ✅ | Группировка списка писем |
| `mail_use_threads` | Off | Off | ✅ | Треды по умолчанию |
| `allow_draft_autosave` | On | On | ✅ | Автосохранение черновиков |
| `mail_reply_same_folder` | Off | Off | 🟡 парсится, поведение = дефолт | Отвечать в ту же папку |
| `msg_default_action` | 1 | 1 | ✅ | 1 — reply, 2 — reply all |
| `collapse_blockquotes` | On | On | ✅ | Сворачивать цитаты |
| `allow_spellcheck` | Off | Off | ✅ | Разрешить проверку орфографии |

## [logs]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `enable` | Off | Off | 🟡 парсится, поведение = дефолт | Включить логирование |
| `path` | `` | `` | 🟡 парсится, поведение = дефолт | Каталог логов (пусто — не писать) |
| `level` | 4 | 4 | 🟡 парсится, поведение = дефолт | Мин. уровень RFC 5424 (0=Emergency..7=Debug) |
| `hide_passwords` | On | On | ➖ PHP-only | Маскировать пароли в логе |
| `time_zone` | `UTC` | `UTC` | 🟡 парсится, поведение = дефолт | Таймзона логов |
| `filename` | `log-{date:Y-m-d}.txt` | так же | 🟡 парсится, поведение = дефолт | Шаблон имени файла (`{date:...}`, `{user:email/login/domain/uid/ip}`, `{request:ip}`, `{imap:login/host/port}`, `{smtp:...}`, спец-значения `syslog`, `stderr`) |
| `auth_logging` | Off | Off | ➖ PHP-only | Отдельный лог неудачных логинов (fail2ban) |
| `auth_logging_filename` | `fail2ban/auth-{date:Y-m-d}.txt` | так же | ➖ PHP-only | Файл auth-лога |
| `auth_logging_format` | `[{date...}] Auth failed: ip={request:ip} user={imap:login} host={imap:host} port={imap:port}` | так же | ➖ PHP-only | Формат строки |
| `auth_syslog` | Off | Off | ➖ PHP-only | Auth-лог в syslog |
| `syslog_ident` | `snappymail` | `snappymail` | ➖ PHP-only | Имя процесса для syslog/fail2ban |
| `json_response_write_limit` | 300 | 300 | ➖ PHP-only | Лимит записи JSON-ответов в лог |

## [debug]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `enable` | Off | Off | ✅ | Режим разработки |
| `javascript` | Off | Off | ➖ PHP-only | Несжатый JS |
| `css` | Off | Off | ✅ | Несжатый CSS |

## [cache]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `enable` | On | On | 🟡 парсится, поведение = дефолт | Включить кэширование |
| `path` | `` | `` | 🟡 парсится, поведение = дефолт | Каталог кэша (пусто → `APP_PRIVATE_DATA.'cache'`) |
| `index` | `v1` | `v1` | 🟡 парсится, поведение = дефолт | Ключ кэша (смена = очистка) |
| `fast_cache_index` | `v1` | `v1` | ➖ PHP-only | Ключ быстрого кэша |
| `http` | On | On | 🟡 парсится, поведение = дефолт | Browser-level cache (Expires/ETag без файлов) |
| `http_expires` | 3600 | 3600 | 🟡 парсится, поведение = дефолт | TTL браузерного кэша, сек |
| `server_uids` | On | On | 🟡 парсится, поведение = дефолт | Кэш UID при поиске/сортировке (боевой файл — JSON `{FolderHash, Uids:[...]}`) |
| `system_data` | On | On | 🟡 парсится, поведение = дефолт | Кэш системных данных |

## [imap]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `use_force_selection` | Off | Off | 🟡 парсится, поведение = дефолт | FORCE при SELECT |
| `use_expunge_all_on_delete` | Off | Off | 🟡 парсится, поведение = дефолт | EXPUNGE-ALL при удалении |
| `message_list_fast_simple_search` | On | On | 🟡 парсится, поведение = дефолт | Быстрый простой поиск по списку |
| `message_list_permanent_filter` | `` | `` | ✅ | Постоянный фильтр списка писем |
| `message_all_headers` | Off | Off | 🟡 парсится, поведение = дефолт | Загружать все заголовки |
| `show_login_alert` | On | On | 🟡 парсится, поведение = дефолт | Показывать alert при логине |
| `fetch_new_messages` | On | On | 🟡 парсится, поведение = дефолт | Проверять новые сообщения |

## [labs]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `allow_message_append` | Off | Off | ✅ | Drag&drop .eml в список писем |
| `smtp_show_server_errors` | Off | Off | 🟡 парсится, поведение = дефолт | Показывать сырые ошибки SMTP |
| `mail_func_clear_headers` | On | On | ➖ PHP-only | PHP mail(): убирать To/Subject из тела |
| `mail_func_additional_parameters` | Off | Off | ➖ PHP-only | PHP mail(): `-f <email>` |
| `folders_spec_limit` | 50 | 50 | ✅ | Лимит папок в спецификации. порог колонки checkable в настройках папок |
| `curl_proxy` | `` | `` | ➖ PHP-only | Прокси для curl-запросов |
| `curl_proxy_auth` | `` | `` | ➖ PHP-only | Авторизация прокси |
| `curl_verify_peer` | On | On | ➖ PHP-only | Проверять пира в curl |
| `custom_login_link` | `` | `` | 🟡 парсится, поведение = дефолт | Кастомная ссылка логина (SSO) |
| `custom_logout_link` | `` | `` | ✅ | Кастомная ссылка логаута |
| `use_local_proxy_for_external_images` | On | On | ✅ | Проксировать внешние изображения через себя. гейт ProxyExternal |
| `image_exif_auto_rotate` | Off | Off | 🟡 парсится, поведение = дефолт | Автоповорот изображений по EXIF |
| `cookie_default_path` | `` | `` | 🟡 парсится, поведение = дефолт | Путь cookie |
| `cookie_default_secure` | Off | Off | ✅ *(добавлено на security-аудите)* | Secure для cookie |
| `replace_env_in_configuration` | `` | `` | ➖ PHP-only | Список `section.param`, в которых `$ENVVAR` подменяется из окружения |
| `boundary_prefix` | `` | `` | 🟡 парсится, поведение = дефолт | Префикс MIME-boundary |
| `dev_email` | `` | `` | ➖ PHP-only | Отладочный ящик |
| `dev_password` | `` | `` | ➖ PHP-only | Отладочный пароль |

## [version]

| Параметр | Дефолт | Бой | Go | Назначение |
|---|---|---|---|---|
| `current` | `` | `3.0.1` | ⚙️ служебный | Версия, записавшая конфиг (Go-сервер пишет версию выбранного бандла — с 14.12.2026 `3.3.1`) |
| `saved` | `` | `Mon, 16 Nov 2026 11:14:11 +0000` | ⚙️ служебный | Время последнего Save() |

## Параметры, которых в PHP нет (Go-only)

| Параметр | Секция | Назначение |
|---|---|---|
| `change_password_command` | `[security]` | shell-команда смены пароля: `{email}` подставляется, **новый пароль передаётся по stdin** (никогда в argv). Выход 0 = успех. Пример для maddy: `script -qec 'maddy creds password {email}' /dev/null`. Пусто = функция скрыта. |

## Что устарело / не портировано и почему

- **`labs/force_https`, `labs/login_fault_delay`, `webmail/language_admin` и т.п.** — легаси-имена,
  PHP переименовывает их при загрузке (карта в `Config/Application.php::Set`). Go читает только
  современные имена; если в вашем ini остались легаси-ключи — переименуйте (или откройте/сохраните
  админку PHP, она перепишет файл современными именами).
- **`security/x_xss_protection_header`** — заголовок `X-XSS-Protection` мёртв в современных браузерах,
  Go его не отдаёт даже в PHP-совместимом виде (в PHP по умолчанию `1; mode=block`).
- **`labs/mail_func_*`, `labs/curl_*`** — про PHP-рантайм (`mail()`, curl-настройки). В Go все
  исходящие — нативный net/http с собственными гейтами (см. `security`-аудит: SSRF-фильтр).
- **`logs/*` (кроме `time_zone`-валидации)** — PHP пишет логи в файл по шаблону имени. Go пишет
  в **stderr** (systemd journal / `>> file 2>&1`), маскировка паролей не нужна — Go их не логирует.
- **`cache/*`** — файловый кэш PHP (APCu/shading, UID-кэш). Go кэширует в памяти или не кэширует
  вовсе (IMAP — источник истины); параметр `cache/path` не используется, каталог `cache/` в data
  Go использует только для одноразовых Sso-маркеров.
- **`ssl/cafile`/`capath`/`local_cert`** — пути OpenSSL-контекста PHP. В Go CA берётся из системного
  хранилища (`x509.SystemCertPool`), client-cert/mTLS к внешним IMAP/SMTP не портирован (нет
  боевого применения). `ssl/verify_certificate` — работает (гейт InsecureSkipVerify на всех
  исходящих IMAP/SMTP/LDAP-подключениях).
- **`contacts/pdo_*`, `mysql_ssl_*`** — Go использует только встроенный SQLite (схема PHP-совместима);
  MySQL/PostgreSQL-драйверы не портированы (в бою и не использовались: `type=sqlite`).
- **`admin_panel/allow_update`** — самообновления Go-бинарника нет намеренно (обновление =
  замена бинаря + рестарт сервиса).

## Миграция ini с PHP на Go

1. Ничего конвертировать не нужно — Go читает боевой `application.ini` как есть.
2. После первого запуска сравните поведение по 🟡-списку: если какой-то knob критичен — это
   кандидат на реализацию (или захардкожьте эквивалент поведением PHP-дефолта).
3. Откат на PHP всегда возможен: Go не меняет формат данных (см. wiki «Деплой», раздел «Откат»).