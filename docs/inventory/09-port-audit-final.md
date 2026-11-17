# Порт-аудит: PHP SnappyMail 3.0.1 → Go (smgo) — финальный срез

Дата: 2026-11-17 (ночь). Метод: программное сравнение исходников PHP
(`U:\AISess\snappymail\snappymail\v\3.0.1`) с Go (`U:\AISess\snappymail-port\server`),
живые вызовы (Go :18100 против PHP-прода mail.example.com, один аккаунт test1).

## 1. JSON-действия (источник истины — PHP `function Do*`)

PHP: **108** действий (Actions.php + Actions/*.php + ActionsAdmin.php).
Go зарегистрировано: **100** + `AdminBackup` как route (`?/backup`) + `PluginChangePassword` нативный.

### Не реализованы в Go — 9, все обоснованы:

| Действие | Вердикт |
|---|---|
| `Filters`, `FiltersScriptActivate/Delete/Save` | **Отложено (решение владельца)**: Sieve. UI 3.0.1 их не вызывает; maddy без ManageSieve. Фронт скрывает раздел при Capa.Sieve=false ✓ |
| `AccountImport` | **Мёртвый код PHP**: единственный call-site в app.js закомментирован |
| `GetSMimeCertificate` | **Заглушка PHP**: возвращает пустые key/pkey/cert; UI не зовёт (используется `SMimeGetCertificates`) |
| `SMimeImportCertificatesFromMessage` | **Мёртвый код PHP**: тело целиком в `/* */`; UI не зовёт |
| `GnupgGenerateKey` | UI 3.0.1 не зовёт (генерация PGP — клиентская, OpenPGP.js) |
| `AdminBackup` | Реализован как **route** `?/backup` (browser-verified), не JSON-действие |

### Вызовы фронтенда (app.min.js 69 + admin.min.js 27):
покрыты **100%**. Единственный динамический `Plugin`+name → нативный
`PluginChangePassword` (плагин change-password в проде — единственный).

## 2. Сервисные маршруты (`?/Service/...`)

PHP `Service*` в ServiceActions.php: **17**. Go: **17/17** —
AdminAppData, AppData, Backup, CspReport, Css, Json, Lang, Mailto, Ping,
Plugins, ProxyExternal, Raw, Sso, Test, Upload, UploadBackground, UploadContacts.

Raw-глаголы: PHP 7 (View, Download, ViewAsPlain, ViewThumbnail, UserBackground,
ContactsVcf, ContactsCsv) — Go **7/7** ✓.

## 3. AppData — живой diff Go vs PHP-прод (test1)

Ключи `System`: **полное совпадение** (0 PHP-only, 0 Go-only).
Верхний уровень: Go отдаёт доп. `ContactsSync` (контакты локально включены — конфиг-зависимо, не баг).

Отличия значений — все объяснены:
- `Capa.*` — локальная копия ini имеет On там, где VPS Off (additional accounts, GnuPG, OpenPGP, thumbnails) — конфиг, не код;
- `PluginsLink` — Go нативно отдаёт change-password (решение владельца), PHP при выключенных драйверах '';
- `Theme`, `loadingDescription` — локальная копия ini расходится с VPS;
- `themes` — разный порядок (Go сортирует; PHP — порядком ФС) — косметика;
- `Resizer5Width` — PHP считает по шрифтовым метрикам, Go отдаёт из settings — косметика;
- `phpUploadSizes` — PHP из php.ini (250M), Go из `attachment_size_limit` (50M) — на VPS синхронизировать конфигами.

## 4. application.ini: 137 параметров

Все 137 **разбираются и round-trip'ятся** (движок админки). Из них **50 парсятся,
но не влияют на рантайм** Go. Разбор:

### 4a. Не применимы к Go (PHP-специфика) — 26
`webmail/app_path`, `security/custom_server_signature`, `security/max_sys_getloadavg`,
`security/x_xss_protection_header` (устаревший заголовок), `debug/javascript`,
`cache/fast_cache_index`, `labs/mail_func_*` (2, PHP mail()), `labs/curl_proxy*` (2),
`labs/curl_verify_peer`, `labs/replace_env_in_configuration`, `labs/dev_email`,
`labs/dev_password`, `version/current`, `version/saved`, `admin_panel/allow_update`
(+`AdminUpgradeCore` → осознанный stub `false`, самообновления Go-бинарника нет),
`ssl/cafile`, `ssl/capath`, `ssl/local_cert`, `logs/auth_logging`,
`logs/auth_logging_filename`, `logs/auth_logging_format`, `logs/auth_syslog`,
`logs/syslog_ident`, `logs/json_response_write_limit`, `logs/hide_passwords`
(Go пароли в логи не пишет в принципе).

### 4b. Реальные пропуски — безопасность (мелкие, но стоит доделать)
- `security/content_security_policy` + `security/csp_report` — PHP вешает CSP
  заголовок из конфига на ответы (`SnappyMail\HTTP\CSP`, Api.php:41); Go имеет
  только захардкоженный CSP на `?/Raw`.
- `security/secfetch_allow` — PHP режет cross-site запросы к сервисам
  (`Service.php:115`, кроме mailto); Go полагается только на CSRF-токен.

### 4c. Backlog-мелочи (косметика/дефолты)
`webmail/compress_output` (в проде gzip делает nginx), `cache/http_expires`,
`webmail/popup_identity` (Go использует поведение дефолта On, не читая ini),
`defaults/show_images`, `defaults/mail_reply_same_folder` (дефолты новых
пользователей), `imap/message_all_headers`, `imap/fetch_new_messages`,
`imap/show_login_alert`, `imap/use_force_selection`, `imap/use_expunge_all_on_delete`
(дефолт Off), `imap/message_list_fast_simple_search` (доменный уровень из domain JSON
реализован; ini-уровень = дефолт true, как в проде), `labs/smtp_show_server_errors`,
`labs/custom_login_link` (ключ `customLoginLink` отдаётся, но всегда ''),
`labs/cookie_default_path`, `labs/cookie_default_secure`, `labs/boundary_prefix`,
`labs/image_exif_auto_rotate` (тумбнейлы без EXIF-поворота), `logs/level`.

## 5. Прочие поверхности PHP

- **TNEF (winmail.dat) и RTF→HTML**: в 3.0.1 оба вызова закомментированы в
  Messages.php — мёртвый код, Go не нужен.
- **Плагины**: PHP-рантайм плагинов не портируется (архитектурно). В проде
  установлен только change-password → реализован нативно (UI+бэкенд).
- **Sieve/ManageSieve**: исключено решением владельца (maddy без 4190).
- **Календарь**: в 3.0.1 отсутствует (Sabre = только vCard/CardDAV).
- **LDAP**: только через change-password (драйверы в проде выключены).
- **OAuth2-либа**: мёртвая в 3.0.1 (реальный путь — SASL XOAUTH2, не за что цепляться).
- **Установщик PHP (install flow)**: не портирован намеренно — конфиг Go управляется
  файлом/админкой.
- **Темы 21 / языки 39**: отдаются полностью (styles.css без LESS, compileLanguage).

## 6. Итог

| Категория | Счёт |
|---|---|
| JSON-действия UI (источник истины) | 96/96 покрыто (100% вызовов app+admin) |
| PHP-действия всего | 99/108 + 1 route; 9 пропущенных = мёртвый код PHP / Sieve / stub |
| Сервисные маршруты | 17/17 |
| Raw-глаголы | 7/7 |
| Ключи AppData | 100% |
| Параметры ini | 137/137 парсятся; 87 реально работают, 26 N/A, 2 security-мелочи, ~15 косметики |

**Рекомендованный остаток перед деплоем**: (1) CSP из конфига + Sec-Fetch guard
(по 1 небольшому файлу каждый); (2) на VPS сверить `attachment_size_limit` с
php.ini-лимитами и `loading_description`/`theme` с боевым ini. Остальное —
по желанию, на поведение UI в проде не влияет.
