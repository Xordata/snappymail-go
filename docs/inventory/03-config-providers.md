# Инвентарь: конфигурация, провайдеры и хранилища данных SnappyMail 3.0.1

Источник кода: `U:\AISess\snappymail\snappymail\v\3.0.1\`
Боевой каталог данных (копия `/var/www/snappymail`): `Z:\data\`

---

## 0. Обзор архитектуры хранения

SnappyMail не имеет собственной БД обязательной — всё состояние делится на:

| Слой | Где живёт | Формат |
|---|---|---|
| Конфиг приложения | `data/_data_/_default_/configs/application.ini` | INI (поддерживается и JSON) |
| Конфиги плагинов | `data/_data_/_default_/configs/plugin-<name>.json` | JSON |
| Конфиги доменов | `data/_data_/_default_/domains/<domain>.json` (+ `.ini`, `.alias`) | JSON |
| Данные пользователей | `data/_data_/_default_/storage/<domain>/<user>/...` | плоские файлы (JSON / бинарные / .eml) |
| Адресная книга | `AddressBook.sqlite` (или MySQL/PostgreSQL) | SQLite/PDO |
| Кэш | `data/_data_/_default_/cache/...` | файловый шейдинг по sha1 |
| Фильтры | **не на диске** — на сервере Sieve (RFC 5804/5803) | sieve-скрипты |
| Маркеры установки | `data/INSTALLED`, `data/SALT.php`, `data/VERSION` | текст/PHP |

Все пути задаются в `include.php`:
- `APP_DATA_FOLDER_PATH` — корень данных (по умолчанию `APP_INDEX_ROOT_PATH.'data/'`);
- `APP_PRIVATE_DATA = APP_DATA_FOLDER_PATH.'_data_/'.APP_PRIVATE_DATA_NAME.'/'`, `APP_PRIVATE_DATA_NAME` по умолчанию `_default_`;
- `APP_PLUGINS_PATH = APP_PRIVATE_DATA.'plugins/'`;
- `APP_SALT = md5($sSalt.APP_PRIVATE_DATA_NAME.$sSalt)`, где `$sSalt` — содержимое `data/SALT.php` (генерируется при первом запуске, `<?php //` + 128 hex);
- `APP_VERSION` — имя каталога версии (`3.0.1`); `data/INSTALLED` содержит строку версии (боевой: `3.0.1`), `data/VERSION` — версию приложения (боевой: `2.38.2` — легаси-номер RainLoop-совместимости).
- Если `INSTALLED` не совпадает с `APP_VERSION` или каталога нет — срабатывает установщик/апгрейд.

---

## 1. Модель конфигурации: `RainLoop\Config\`

### 1.1 `AbstractConfig` (`Config/AbstractConfig.php`)

Базовый класс. Хранит `$aData` — вложенный массив `[section][param] = [value, description]`.

- Файл: `APP_PRIVATE_DATA.'configs/'.$fileName` (для Application — `application.ini`).
- Дополнительно можно указать «additional file» (`APP_CONFIGURATION_NAME`, боевой не используется) — догружается поверх основного.
- `Load()`: если файл `.json` отсутствует — пробует `.ini`; читает через `json_decode` или `parse_ini_file(..., true)`, каждый параметр прогоняет через `Set()` (приведение к типу значения по умолчанию: bool/float/int/string). Если файла нет — `Save()` (создаёт конфиг из дефолтов).
- `Save()`: сериализует все секции/параметры обратно в INI с комментариями-описаниями (`; ...`), bool → `On/Off`, строки в кавычках. **Пользовательские произвольные параметры теряются** («Please don't add custom parameters here, those will be overwritten»). Для `.json` — `json_encode(JSON_PRETTY_PRINT)`.
- Кэширование в APCu (`APP_USE_APCU_CACHE`), ключ по sha1 пути + md5 mtime обоих файлов.
- `getDecrypted()/setEncrypted()` — шифрование значений (`SnappyMail\Crypt::EncryptToJSON`) с солью `APP_SALT` (для секретов в плагин-конфигах).
- Реализует `ArrayAccess` (`$config['section/param']`) и `JsonSerializable`.

### 1.2 `Application` (`Config/Application.php`)

Конфиг приложения. `defaultValues()` — единственный источник истины по списку секций/параметров/дефолтов/описаний (см. §2). Особенности `Load()`:

- `security/max_sys_getloadavg` > 0 и `sys_getloadavg()` выше порога → HTTP 503.
- `labs/replace_env_in_configuration` — список `section.param`, в значениях которых `$VAR` подменяется из `$_ENV`/`$_SERVER`.
- `security/encrypt_cipher` валидируется через `SnappyMail\Crypt::cipherSupported()`; неподдерживаемый → случайный из доступных и **перезапись конфига** (в бою из-за этого стоит `aes-128-cfb8` вместо дефолтного `aes-256-cbc-hmac-sha1`).
- `logs/time_zone` валидируется, иначе `UTC`.
- `Set()` содержит карту переименований легаси-ключей (webmail/language_admin→admin_panel/language, security/admin_panel_*→admin_panel/*, labs/imap_*→imap/*, labs/use_app_debug_*→debug/*, labs/cache_system_data→cache/system_data, labs/force_https→security/force_https, labs/check_new_messages→imap/fetch_new_messages, labs/login_fault_delay→login/fault_delay, labs/log_ajax_response_write_limit→logs/json_response_write_limit).
- `SetPassword()` — `password_hash()` (bcrypt) в `security/admin_password`; `ValidatePassword()` — `password_verify()`.
- `Save()` проставляет `[version] current/saved`.

### 1.3 `Plugin` (`Config/Plugin.php`)

`plugin-<name>.json` в том же `configs/`. Дефолты строятся из массива `RainLoop\Plugins\Property` (секция всегда `plugin`). Значения сериализуются плоским JSON `{param: value}`. Боевой пример — `plugin-change-password.json` (см. §2.17).

---

## 2. Полный список секций и параметров `application.ini`

Боевой `Z:\data\_data_/_default_/configs/application.ini`: **16 секций, 136 параметров**.
Дефолты в `Application::defaultValues()`: 16 секций, 140 параметров (4 из них — закомментированные `admin_panel.enabled/login/password/totp`, в файл не пишутся → фактически те же 136).

В таблицах: **Тип**, **Дефолт** (из исходников), **Бой** (Z:\data), **Назначение**. Колонка Δ = значение отличается от дефолта.

### [webmail] — интерфейс веб-клиента (17)

| Параметр | Тип | Дефолт | Бой | Δ | Назначение |
|---|---|---|---|---|---|
| title | string | `SnappyMail Webmail` | `Example MAIL` | ✔ | Заголовок страницы |
| loading_description | string | `SnappyMail` | `` | ✔ | Текст на заставке при старте |
| favicon_url | string | `` | `` | | URL фавиконки |
| app_path | string | `` | `` | | Путь к приложению (для вложенных установок) |
| theme | string | `Default` | `BlackWood` | ✔ | Тема по умолчанию |
| allow_themes | bool | On | On | | Разрешить выбор темы в настройках |
| allow_user_background | bool | Off | Off | | Разрешить пользовательский фон |
| language | string | `en` | `en` | | Язык по умолчанию |
| allow_languages_on_settings | bool | On | On | | Разрешить выбор языка в настройках |
| allow_additional_accounts | bool | On | Off | ✔ | Разрешить доп. аккаунты (Capa::ADDITIONAL_ACCOUNTS) |
| allow_additional_identities | bool | On | On | | Разрешить доп. идентичности (Capa::IDENTITIES) |
| popup_identity | bool | On | On | | Открывать окно идентичности после логина, если не задана |
| messages_per_page | int | 20 | 50 | ✔ | Сообщений на странице по умолчанию |
| message_read_delay | int | 5 | 5 | | Помечать прочитанным через N сек. |
| min_refresh_interval | int | 5 | 5 | | Минимальный интервал проверки почты, мин |
| attachment_size_limit | number | min(upload_max_filesize, 25) | 50 | ✔ | Лимит загрузки вложений, МБ (0 = безлимит) |
| compress_output | bool | Off | Off | | Brotli/gzip сжатие вывода (если веб-сервер не делает) |

### [interface] (1)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| show_attachment_thumbnail | bool | On | On | Миниатюры вложений (Capa::ATTACHMENT_THUMBNAILS) |

### [contacts] — адресная книга (12)

| Параметр | Тип | Дефолт | Бой | Δ | Назначение |
|---|---|---|---|---|---|
| enable | bool | Off | Off | | Включить контакты (Capa::CONTACTS) |
| allow_sync | bool | Off | On | ✔ | Разрешить CardDAV-синхронизацию |
| sync_interval | int | 20 | 20 | | Интервал синхронизации, мин (клампится 20..320) |
| type | string | `sqlite` | `sqlite` | | Драйвер PDO: sqlite/mysql/pgsql |
| pdo_dsn | string | `host=127.0.0.1;port=3306;dbname=snappymail` | так же | | DSN для mysql/pgsql |
| pdo_user | string | `root` | `root` | | Пользователь БД |
| pdo_password | string | `` | `` | | Пароль БД |
| mysql_ssl_ca | string | `` | `` | | PEM CA-сертификат для MySQL |
| mysql_ssl_verify | bool | On | On | | Проверять сертификат MySQL |
| mysql_ssl_ciphers | string | `` | `` | | Шифры MySQL TLS (`HIGH`) |
| sqlite_global | bool | is_file(AddressBook.sqlite) | Off | | Глобальная SQLite vs per-user (см. §5) |
| suggestions_limit | int | 20 | 20 | | Лимит автоподсказок адресов |

### [security] (19)

| Параметр | Тип | Дефолт | Бой | Δ | Назначение |
|---|---|---|---|---|---|
| custom_server_signature | string | `SnappyMail` | `SnappyMail` | | Подпись сервера |
| x_xss_protection_header | string | `1; mode=block` | так же | | Значение заголовка X-XSS-Protection |
| gnupg | bool | On | Off | ✔ | GnuPG (Capa::GNUPG) |
| openpgp | bool | On | Off | ✔ | OpenPGP (Capa::OPENPGP) |
| auto_verify_signatures | bool | Off | Off | | Автопроверка подписей |
| trusted_authserv_ids | string | `` | `` | | Какие authserv-id (DKIM/SPF/DMARC) считать доверенными |
| allow_admin_panel | bool | On | On | | Доступ к админке |
| admin_login | string | `admin` | `admin` | | Логин админ-панели |
| admin_password | string | `` | `$2y$10$ytT4...` (bcrypt) | ✔ | Хеш пароля админа |
| admin_totp | string | `` | `` | | Secret TOTP для админа |
| insecure_cryptkey | bool | Off | Off | | Ключ шифрования = email вместо пароля IMAP |
| force_https | bool | Off | On | ✔ | Принудительный HTTPS |
| hide_x_mailer_header | bool | On | On | | Убирать X-Mailer |
| max_sys_getloadavg | float | 0.0 | 0 | | Порог загрузки сервера для 503 |
| content_security_policy | string | `` | `` | | Значение CSP-заголовка |
| csp_report | bool | Off | Off | | Логировать CSP-нарушения |
| encrypt_cipher | string | `aes-256-cbc-hmac-sha1` | `aes-128-cfb8` | ✔ | OpenSSL-шифр для шифрования секретов (подбирается автоматически при Load) |
| cookie_samesite | string | `Strict` | `Strict` | | SameSite для cookie (`Strict/Lax/None`) |
| secfetch_allow | string | `` | `` | | Доп. разрешённые комбинации Sec-Fetch-* |

### [admin_panel] (4 в файле; в дефолтах ещё 4 закомментированы)

| Параметр | Тип | Дефолт | Бой | Δ | Назначение |
|---|---|---|---|---|---|
| host | string | `` | `` | | Виртуальный хост, на котором доступна админка |
| key | string | `admin` | `admin` | | URL-ключ админки (`?admin=<key>`) |
| allow_update | bool | Off | Off | | Разрешить обновление из админки |
| language | string | `en` | `ru` | ✔ | Язык админ-панели |
| ~~enabled / login / password / totp~~ | — | — | — | | закомментированы в исходнике (переехали в [security]) |

### [ssl] — параметры TLS для исходящих соединений (7)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| verify_certificate | bool | On | On | Требовать проверку сертификата |
| allow_self_signed | bool | Off | Off | Допустить self-signed |
| security_level | int | 1 | 1 | OpenSSL security level |
| cafile | string | `` | `` | Путь к CA bundle |
| capath | string | `` | `` | Хэшированный CA-каталог |
| local_cert | string | `` | `` | Клиентский сертификат (pem с приватным ключом) |
| disable_compression | bool | On | On | Отключить TLS-компрессию (CRIME) |

### [capa] (2)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| dangerous_actions | bool | On | On | Очистка папки / удаление мимо корзины (Capa::DANGEROUS_ACTIONS) |
| attachments_actions | bool | On | On | Скачивание вложений zip-архивом (Capa::ATTACHMENTS_ACTIONS) |

### [login] (6)

| Параметр | Тип | Дефолт | Бой | Δ | Назначение |
|---|---|---|---|---|---|
| default_domain | string | `` | `example.com` | ✔ | Домен по умолчанию при логине без `@domain` (спец-значения: `HTTP_HOST`, `SERVER_NAME`, `gethostname`) |
| allow_languages_on_login | bool | On | On | | Выбор языка на экране логина |
| determine_user_language | bool | On | On | | Язык из `Accept-Language` |
| determine_user_domain | bool | Off | Off | | Домен из HTTP_HOST без `www.` |
| sign_me_auto | enum | `DefaultOff` | `DefaultOff` | | «Запомнить меня»: `DefaultOff/DefaultOn/Unused` (SignMeType) |
| fault_delay | int | 5 | 5 | | Задержка ответа при неудачном логине, сек |

### [plugins] (2)

| Параметр | Тип | Дефолт | Бой | Δ | Назначение |
|---|---|---|---|---|---|
| enable | bool | Off | On | ✔ | Включить поддержку плагинов |
| enabled_list | string | `` | `` | | Список включённых плагинов через запятую |

### [defaults] — значения пользовательских настроек по умолчанию (16)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| view_editor_type | string | `Html` | `Html` | Режим редактора (Plain/Html) |
| view_layout | int | 1 | 1 | 0 — без превью, 1 — сбоку, 2 — снизу |
| view_use_checkboxes | bool | On | On | Чекбоксы в списке писем |
| view_show_next_message | bool | On | On | Показывать следующее письмо после (пере)мещения |
| autologout | int | 30 | 30 | Автологаут, мин |
| view_html | bool | On | On | Рендерить HTML по умолчанию |
| show_images | bool | Off | Off | Показывать изображения |
| view_images | enum | `ask` | `ask` | Внешние изображения: `ask/match/always` |
| contacts_autosave | bool | On | On | Автосохранение контактов из писем |
| mail_list_grouped | bool | Off | Off | Группировка списка писем |
| mail_use_threads | bool | Off | Off | Треды по умолчанию |
| allow_draft_autosave | bool | On | On | Автосохранение черновиков |
| mail_reply_same_folder | bool | Off | Off | Отвечать в ту же папку |
| msg_default_action | int | 1 | 1 | 1 — reply, 2 — reply all |
| collapse_blockquotes | bool | On | On | Сворачивать цитаты |
| allow_spellcheck | bool | Off | Off | Разрешить проверку орфографии |

### [logs] (12)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| enable | bool | Off | Off | Включить логирование |
| path | string | `` | `` | Каталог логов (пусто — не писать) |
| level | int | 4 | 4 | Мин. уровень RFC 5424 (0=Emergency..7=Debug) |
| hide_passwords | bool | On | On | Маскировать пароли в логе |
| time_zone | string | `UTC` | `UTC` | Таймзона логов |
| filename | string | `log-{date:Y-m-d}.txt` | так же | Шаблон имени файла (`{date:...}`, `{user:email/login/domain/uid/ip}`, `{request:ip}`, `{imap:login/host/port}`, `{smtp:...}`, спец-значения `syslog`, `stderr`) |
| auth_logging | bool | Off | Off | Отдельный лог неудачных логинов (fail2ban) |
| auth_logging_filename | string | `fail2ban/auth-{date:Y-m-d}.txt` | так же | Файл auth-лога |
| auth_logging_format | string | `[{date...}] Auth failed: ip={request:ip} user={imap:login} host={imap:host} port={imap:port}` | так же | Формат строки |
| auth_syslog | bool | Off | Off | Auth-лог в syslog |
| syslog_ident | string | `snappymail` | `snappymail` | Имя процесса для syslog/fail2ban |
| json_response_write_limit | int | 300 | 300 | Лимит записи JSON-ответов в лог |

### [debug] (3)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| enable | bool | Off | Off | Режим разработки |
| javascript | bool | Off | Off | Несжатый JS |
| css | bool | Off | Off | Несжатый CSS |

### [cache] (8)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| enable | bool | On | On | Включить кэширование |
| path | string | `` | `` | Каталог кэша (пусто → `APP_PRIVATE_DATA.'cache'`) |
| index | string | `v1` | `v1` | Ключ кэша (смена = очистка) |
| fast_cache_index | string | `v1` | `v1` | Ключ быстрого кэша |
| http | bool | On | On | Browser-level cache (Expires/ETag без файлов) |
| http_expires | int | 3600 | 3600 | TTL браузерного кэша, сек |
| server_uids | bool | On | On | Кэш UID при поиске/сортировке (боевой файл — JSON `{FolderHash, Uids:[...]}`) |
| system_data | bool | On | On | Кэш системных данных |

### [imap] (7)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| use_force_selection | bool | Off | Off | FORCE при SELECT |
| use_expunge_all_on_delete | bool | Off | Off | EXPUNGE-ALL при удалении |
| message_list_fast_simple_search | bool | On | On | Быстрый простой поиск по списку |
| message_list_permanent_filter | string | `` | `` | Постоянный фильтр списка писем |
| message_all_headers | bool | Off | Off | Загружать все заголовки |
| show_login_alert | bool | On | On | Показывать alert при логине |
| fetch_new_messages | bool | On | On | Проверять новые сообщения |

### [labs] (18)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| allow_message_append | bool | Off | Off | Drag&drop .eml в список писем |
| smtp_show_server_errors | bool | Off | Off | Показывать сырые ошибки SMTP |
| mail_func_clear_headers | bool | On | On | PHP mail(): убирать To/Subject из тела |
| mail_func_additional_parameters | bool | Off | Off | PHP mail(): `-f <email>` |
| folders_spec_limit | int | 50 | 50 | Лимит папок в спецификации |
| curl_proxy | string | `` | `` | Прокси для curl-запросов |
| curl_proxy_auth | string | `` | `` | Авторизация прокси |
| curl_verify_peer | bool | On | On | Проверять пира в curl |
| custom_login_link | string | `` | `` | Кастомная ссылка логина (SSO) |
| custom_logout_link | string | `` | `` | Кастомная ссылка логаута |
| use_local_proxy_for_external_images | bool | On | On | Проксировать внешние изображения через себя |
| image_exif_auto_rotate | bool | Off | Off | Автоповорот изображений по EXIF |
| cookie_default_path | string | `` | `` | Путь cookie |
| cookie_default_secure | bool | Off | Off | Secure для cookie |
| replace_env_in_configuration | string | `` | `` | Список `section.param`, в которых `$ENVVAR` подменяется из окружения |
| boundary_prefix | string | `` | `` | Префикс MIME-boundary |
| dev_email | string | `` | `` | Отладочный ящик |
| dev_password | string | `` | `` | Отладочный пароль |

### [version] (2)

| Параметр | Тип | Дефолт | Бой | Назначение |
|---|---|---|---|---|
| current | string | `` | `3.0.1` | Версия, записавшая конфиг |
| saved | string | `` | `Mon, 16 Nov 2026 11:14:11 +0000` | Время последнего Save() |

### 2.17 Итог сопоставления «бой vs дефолт»

Реально переопределено (13): `webmail.title=Example MAIL`, `webmail.loading_description=""`, `webmail.theme=BlackWood`, `webmail.allow_additional_accounts=Off`, `webmail.messages_per_page=50`, `webmail.attachment_size_limit=50`, `contacts.allow_sync=On`, `security.gnupg=Off`, `security.openpgp=Off`, `security.admin_password=<bcrypt>`, `security.force_https=On`, `security.encrypt_cipher=aes-128-cfb8` (авто-подбор OpenSSL), `admin_panel.language=ru`, `login.default_domain=example.com`, `plugins.enable=On`, `[version]` (служебные). Остальные параметры = дефолт.

### 2.18 Конфиг плагина `plugin-change-password.json` (бой)

Секция `plugin`: `pass_min_length=10`, `pass_min_strength=70`, `check_hibp=false`, `driver_pdo_enabled=false`, `driver_pdo_allowed_emails="*"`, `pdo_dsn="mysql:host=localhost;dbname=snappymail;charset=utf8"`, `pdo_user=""`, `pdo_password=""`, `pdo_sql="UPDATE table SET password = :password WHERE ..."`, `pdo_encrypt=""`, `pdo_encryptprefix=""`, `pdo_mysql_ssl=false`, `pdo_mysql_ssl_verify=false`, `pdo_mysql_ssl_ca="/etc/pki/tls/certs/ca-bundle.crt"`, `driver_poppassd_enabled=false`, `driver_poppassd_allowed_emails="*"`, `poppassd_host="127.0.0.1"`, `poppassd_port=106`, `poppassd_allowed_emails="*"`. Плагины на диске: `plugins/change-password/`, `plugins/change-password-poppassd/`.

---

## 3. Конфиг доменов: `data/_data_/_default_/domains/`

Файл на домен: `<punycode>.json` (приоритет), легаси `.ini`, алиасы `.alias` (содержимое = имя целевого домена). `default.json` = wildcard `*`. Файл `disabled` — список отключённых доменов (через `,`/`\n`). Поддержка `_wildcard_` → `*` в именах. Провайдер: `Providers\Domain\DefaultDomain` (см. §4).

Боевые файлы: `default.json`, `example.com.json`, `example.org.json`, `disabled`.

Структура JSON (модель `RainLoop\Model\Domain` → `MailSo\Imap/Smtp/Sieve\Settings`):

- **IMAP** (`MailSo\Imap\Settings extends Net\ConnectSettings`): `host`, `port` (дефолт 143), `type` (ConnectionSecurityType: 0 NONE/STARTTLS-auto, 1 SSL/TLS...), `timeout` (300), `shortLogin`, `lowerLogin`, `stripLogin`, `sasl[]` (по умолчанию `SCRAM-SHA3-512, SCRAM-SHA-512, SCRAM-SHA-256, SCRAM-SHA-1, PLAIN, LOGIN`), `ssl{verify_peer, verify_peer_name, allow_self_signed, SNI_enabled, disable_compression, security_level}`, `use_expunge_all_on_delete`, `fast_simple_search`, `force_select`, `message_all_headers`, `message_list_limit` (10000), `search_filter`, `spam_headers` (дефолт `rspamd,spamassassin,bogofilter`), `virus_headers` (`rspamd,clamav`), `disabled_capabilities[]` (в бою: `METADATA, OBJECTID, PREVIEW, STATUS=SIZE`), а также `body_text_limit`, `thread_limit` (50), `fetch_new_messages` в модели.
- **SMTP** (`MailSo\Smtp\Settings`): те же базовые поля + `port` (25), `timeout` (60), `useAuth`, `setSender`, `usePhpMail`, `authPlainLine`, `viewErrors`, `Ehlo`.
- **Sieve** (`MailSo\Sieve\Settings`): базовые + `port` (4190), `enabled`, `authLiteral`.
- **whiteList** — маска допустимых адресов (`ValidateWhiteList`).

Бой `example.com.json`: IMAP localhost:993 type=1 (SSL), SMTP localhost:465 type=1 useAuth=true, Sieve выключен. `default.json`/`example.org.json`: localhost:143/25 type=0, SMTP без авторизации.

`Domain\Autoconfig` — discovery по email: autoconfig (`.well-known/mail-v1.xml`, `config-v1.1.xml`, thunderbird.net), autodiscover (Microsoft), DNS SRV (`_submissions._tcp`, `_imaps._tcp`); кэш publicsuffix в CacheClient.

---

## 4. Провайдеры: `RainLoop\Providers\`

Все провайдеры собираются лениво в `Actions::fabrica($name)` (`Actions.php:170`) с хуками плагинов `main.fabrica` / `filter.fabrica` — т.е. любой провайдер заменяем плагином. Общая база `AbstractProvider` (`IsActive()`).

### 4.1 Storage (`Storage.php` + `Storage/FileStorage.php`, `IStorage`, `Enumerations/StorageType`)

Ключевое KV-хранилище пользовательских данных. `StorageType`: `CONFIG=1, NOBODY=2, SIGN_ME=3, SESSION=4, PGP=5, ROOT=6`.

Драйвер `Storage\FileStorage` (единственный; два экземпляра: `storage` и `storage-local`, различаются флагом `bLocal`):

- `CONFIG` → `storage/<domain>/<user>/` (файл по имени ключа);
- `SIGN_ME` → `.../.sign_me/<uuid>`; `SESSION` → `.../.sessions/<token>` (touch при чтении — продление GC); `PGP` → `.../.pgp/`; `ROOT` → каталог аккаунта;
- `NOBODY` → `storage/__nobody__/<sha1(key)>`;
- для AdditionalAccount локальные данные кладутся в подкаталог по email доп. аккаунта;
- `GC()`: `.sign_me` чистится старше 30 дней, `.sessions` — 3 часов.

Ключи CONFIG, используемые приложением (важно для портирования):
`settings`, `settings_local`, `identities`, `identities_order`, `additionalaccounts`, `accounts_identities_order` (легаси), `contacts_sync` (CardDAV-настройки, пароль зашифрован CryptKey), `background` (фон пользователя, JSON `{ContentType, Raw(base64)}`), `.cryptkey` (ROOT).

### 4.2 Settings (`Settings.php`, `Settings/DefaultSettings.php`, `ISettings`)

Модель пользовательских настроек (см. §6). `DefaultSettings` хранит JSON в `settings` (глобальный Storage) или `settings_local` (local-Storage) — выбор по `Storage::IsLocal()`.

### 4.3 Identities (`Identities.php`, `Identities/FileIdentities.php`, `IIdentities`)

`FileIdentities` — единственный встроенный драйвер: JSON-массив идентичностей в `identities` (local storage). Поле идентичности (`Model\Identity::ToSimpleJSON`): `Id, Label, Email, Name, ReplyTo, Bcc, Signature, SignatureInsertBefore, sentFolder, pgpEncrypt, pgpSign, smimeKey, smimeCertificate, smimeCertificateChain`. Подпись хранится здесь. Порядок — `identities_order`.

### 4.4 Filters (`Filters.php`, `Filters/SieveStorage.php`, `FiltersInterface`)

**Локального хранилища нет.** `SieveStorage` подключается к серверу Sieve (`MailSo\Sieve\SieveClient`, логин через аккаунт), `Load/Save/Activate/Delete` работают со скриптами на сервере; основной скрипт — `rainloop.user`. Capa::SIEVE включается, когда у домена `Sieve.enabled`.

### 4.5 Files (`Files.php`, `Files/FileStorage.php`, `IFiles`)

Временные файлы (upload вложений compose, скачивание): `storage/<domain>/<user>/.files/<sha1(key)>`; GC по возрасту (по умолчанию 24 ч). `MoveUploadedFile`, `GetFile(resource)`, `PutFile`.

### 4.6 AddressBook (`AddressBook.php`, `AddressBook/*`)

- `PdoAddressBook` (драйвер по умолчанию, fabrica `'address-book'`) — наследует `RainLoop\Pdo\Base`, использует PDO; таблицы `rainloop_ab_contacts` + `rainloop_ab_properties` (см. §5). DSN: sqlite → глобальный `APP_PRIVATE_DATA/AddressBook.sqlite` (если `contacts/sqlite_global`) либо per-user `<storage>/<domain>/<user>/AddressBook.sqlite`; mysql/pgsql → из `[contacts]`.
- `CardDAV` (trait) — синхронизация с внешним CardDAV-сервером (propFind *.vcf, sync-токены); конфиг хранится в `contacts_sync` (зашифрованный пароль через CryptKey аккаунта).
- `Legacy` — конвертация VCard ↔ набор `Property` (PropertyType: UID=9, FULLNAME=10, FIRST/LAST/MIDDLE_NAME=15/16/17, NICK_NAME=18, NAME_PREFIX/SUFFIX=20/21, EMAIL=30, PHONE=31, WEB_PAGE=32, BIRTHDAY=40, FACEBOOK/SKYPE/GITHUB=90/91/92, NOTE=110, CUSTOM=250, JCARD=251).
- `Classes\Contact` — id, IdContactStr, Changed, ReadOnly, Etag + VCard; `Classes\Property`.
- `Utils` — поиск/подсказки.

### 4.7 Domain (`Domain.php`, `Domain/DefaultDomain.php`, `Domain/Autoconfig.php`, `DomainInterface`)

Описано в §3. `DefaultDomain` читает/пишет `domains/*.json`, кэширует список wildcard-доменов в CacheClient (`/WildCardDomainsCache/`), поддерживает `.alias` и `disabled`.

### 4.8 Suggestions (`Suggestions.php`, `ISuggestions`)

Автоподсказки адресатов: агрегирует AddressBook (`GetSuggestions`) + плагины-драйверы; лимит `contacts/suggestions_limit`.

---

## 5. `RainLoop\Pdo\` — сущности БД и драйверы

- `Pdo\Settings` — DTO подключения: `driver, dsn, user, password, sslCa, sslVerify, sslCiphers`.
- `Pdo\Base` — базовый PDO-класс: `getAvailableDrivers()` = **mysql, pgsql, sqlite** (пересечение с `PDO::getAvailableDrivers()`); mysql: `SET NAMES utf8mb4 COLLATE utf8mb4_general_ci`, SSL-опции; транзакции, `prepareAndExecute`, EXPLAIN-отладка; версионирование схемы через таблицу `rainloop_system` (`getVersion/setVersion/dataBaseUpgrade`).
- `Pdo\Schema` — системные таблицы (для всех трёх диалектов):
  - `rainloop_system(sys_name, value_int)` — версии схем;
  - `rainloop_users(id_user, rl_email UNIQUE)` — сопоставление email ↔ числовой id_user (используется адресной книгой).
- `AddressBook/PdoSchema` — таблицы контактов:
  - `rainloop_ab_contacts(id_contact PK, id_contact_str, id_user, display, changed, deleted, etag)`;
  - `rainloop_ab_properties(id_prop PK, id_contact, id_user, prop_type, prop_type_str, prop_value, prop_value_custom, prop_frec)` + индексы по id_user / (id_user,id_contact) / (id_contact,prop_type).

Сущностей «домены в БД» **нет** — домены только файловые.

---

## 6. Модель пользовательских настроек (`RainLoop\Settings`)

`Settings` — тонкая обёртка над плоским ассоциативным массивом (`GetConf/SetConf`), сериализуется в JSON в файл `settings` (глобальные) / `settings_local` (локальные аккаунта). При загрузке — легаси-маппинг: `SpamFolder→JunkFolder`, `DraftFolder→DraftsFolder`, `Language→language`.

Полный набор ключей, встречающихся в коде (`GetConf/SetConf` по всем `RainLoop/Actions*`):

- **Папки**: `SentFolder`, `DraftsFolder`, `JunkFolder`, `TrashFolder`, `ArchiveFolder`, `CheckableFolder`, `UnhideKolabFolders`, `HideDeleted`, `HideUnsubscribed`
- **Интерфейс**: `Theme`, `language`, `Layout`, `Resizer4Width`, `Resizer5Width`, `Resizer5Height`, `MessagesPerPage`/`MPP`, `UseCheckboxesInList`, `listGrouped`, `ShowUnreadCount`, `hourCycle`, `UserBackgroundName`, `UserBackgroundHash`, `fontMono`, `fontSansSerif`, `fontSerif`, `minFontSize`, `simpleAttachmentsList`, `ListInlineAttachments`, `messageNewWindow`
- **Чтение**: `ViewHTML`, `ShowImages`, `ViewImages`, `ViewImagesWhitelist`, `MessageReadDelay`, `messageReadAuto`, `showNextMessage`, `CollapseBlockquotes`, `MaxBlockquotesLevel`, `RemoveColors`, `AllowStyles`, `markdown`, `defaultSort`, `threadAlgorithm` (`ORDEREDSUBJECT` и т.п.), `UseThreads`
- **Написание**: `EditorDefaultType`, `editorWysiwyg`, `AllowDraftAutosave`, `allowCtrlEnterOnCompose`, `allowSpellcheck`, `ReplySameFolder`, `MsgDefaultAction`, `requestDsn`, `requestReadReceipt`, `requireTLS`
- **Прочее**: `AutoLogout`, `CheckMailInterval`, `DesktopNotifications`, `NotificationSound`/`SoundNotification`, `ContactsAutosave`, `keyPassForget`, `pgpEncrypt`, `pgpSign`, `Plugins`

Боевой пример (`storage/example.com/a/settings`): `{"Resizer4Width":200,"Resizer5Width":597,"hourCycle":""}`; `settings_local`: `{"SentFolder":"","DraftsFolder":"","JunkFolder":"","TrashFolder":"","ArchiveFolder":"","threadAlgorithm":"ORDEREDSUBJECT"}`.

Настройки IMAP/SMTP/Sieve **в пользовательских настройках не хранятся** — они берутся из конфига домена (§3); пароль аккаунта держится только в сессии/токене и в `.cryptkey`.

---

## 7. Фактический layout данных на диске (Z:\data)

```
Z:\data\                              # = /var/www/snappymail/data
├── .htaccess, index.php, index.html  # заглушки доступа
├── INSTALLED                         # "3.0.1" (APP_VERSION установки)
├── VERSION                           # "2.38.2"
├── SALT.php                          # "<?php //"+128 hex → источник APP_SALT
├── README.md
└── _data_/_default_/                 # APP_PRIVATE_DATA
    ├── .htaccess
    ├── configs/
    │   ├── application.ini           # 16 секций / 136 параметров (§2)
    │   └── plugin-change-password.json
    ├── domains/
    │   ├── default.json              # wildcard *
    │   ├── example.com.json
    │   ├── example.org.json
    │   └── disabled                  # список отключённых доменов
    ├── plugins/
    │   ├── change-password/          # index.php, drivers/, js/, langs/, templates/, style.css
    │   └── change-password-poppassd/
    ├── cache/                        # MailSo\Cache\Drivers\File
    │   ├── CACHEDIR.TAG
    │   ├── <xx>/<yy>/<sha1(key)>     # без привязки к аккаунту
    │   └── __/<pp>/<ff>/<prefix>/<xx>/<yy>/<sha1>   # префикс = email (Cacher->setPrefix)
    │                                   # напр. __/f_/ex/f_example_com/... — кэш UID (JSON {FolderHash,Uids})
    └── storage/                      # Providers\Storage\FileStorage + Files\FileStorage
        ├── __nobody__/<sha1(key)>    # StorageType::NOBODY (напр. Cache/Timers: "ts,ts")
        └── <domain>/<user>/          # напр. example.com/a/
            ├── settings              # глобальные настройки (JSON)
            ├── settings_local        # локальные настройки аккаунта (JSON)
            ├── identities            # идентичности + подписи (JSON map)
            ├── identities_order      # порядок идентичностей (JSON)
            ├── additionalaccounts    # доп. аккаунты (JSON) [отсутствует, если не используются]
            ├── contacts_sync         # CardDAV-конфиг (зашифрован) [опц.]
            ├── background            # фон пользователя (JSON base64) [опц.]
            ├── .cryptkey             # ROOT: запечатанный CryptKey (EncryptedJSON) [опц.]
            ├── AddressBook.sqlite    # per-user адресная книга (если sqlite_global=Off)
            ├── .sessions/<sha1>      # маркеры сессий (содержимое "true", GC 3 ч)
            ├── .sign_me/<uuid>       # токены «запомни меня» (зашифрованы, GC 30 дн)
            ├── .files/<sha1>         # временные файлы вложений (.eml/MIME, GC 24 ч)
            ├── .gnupg/pubring.kbx    # GnuPG keyring аккаунта
            ├── .pgp/                 # каталог PGP (StorageType::PGP)
            └── .smime/certificates.json   # S/MIME сертификаты (OpenSSL homedir)
```

Правила имён: domain/user прогоняются через `MailSo\Base\Utils::SecureFileName`; домен берётся из email, для AdditionalAccount добавляется подкаталог с полным email доп. аккаунта.

---

## 8. Замечания для Go-порта

1. `application.ini` — не только конфиг, но и кэш дефолтов: загрузчик **перезаписывает** файл при каждом `Save()` и выбрасывает неизвестные параметры → в Go достаточно хранить структурированный конфиг (struct + map), формат INI нужен лишь для совместимого чтения/записи (включая On/Off и комментарии).
2. Ключ шифрования секретов: `APP_SALT` (файл `SALT.php`) + per-user `.cryptkey`, запечатанный паролем IMAP (или email при `insecure_cryptkey`); `encrypt_cipher` может меняться автоматически — Go-реализация обязана уметь расшифровывать старые шифры.
3. `security/admin_password` — bcrypt (`password_hash`), TOTP в `admin_totp`.
4. Хуки `main.fabrica`/`filter.fabrica` — все провайдеры заменяемы; в Go стоит сделать аналог DI-регистра.
5. Хранилище KV (`StorageType` + ключи из §4.1) — минимально достаточная абстракция для переноса в любую БД/файловый backend; пути детерминированы (`domain/user/.dir/key`).
6. Фильтры не хранятся локально — только Sieve-клиент.
7. GC-политики: sessions 3 ч, sign_me 30 дн, .files 24 ч — должны остаться.
