# smgo — порт SnappyMail 3.0.1 с PHP на Go

Полнофункциональный переписанный **бэкенд** веб-почты [SnappyMail 3.0.1](https://github.com/the-djmaze/snappymail) на Go. Фронтенд (Knockout.js SPA из оригинального релиза) используется **без изменений** — Go-сервер один в один воспроизводит JSON-API контракт PHP-версии, читает и пишет те же файлы данных, и совместим с живой PHP-установкой в обе стороны.

> Статус: порт завершён 17.11.2026, проведён полный security-аудит. На боевом сервере ещё **не развёрнут** (стенд). Использовать в проде после ревью владельцем.

## Что это и зачем

| | |
|---|---|
| **Цель** | Убрать зависимость веб-почты от PHP-стека (nginx + PHP-FPM), оставив тот же UX и те же данные на диске |
| **Результат** | Одна статическая Go-бинарная (~15 МБ), ~40 МБ RSS в покое, без OPcache/JIT |
| **Паритет UI** | 96/96 действий, которые вызывает фронтенд (app + admin), 17/17 сервисных маршрутов, 7/7 Raw-глаголов, 100% ключей AppData (сверка живым diff PHP-прод vs Go) |
| **Совместимость данных** | Тот же `data/`: `application.ini` (round-trip побайтно), `SALT.php`/`APP_SALT`, `.cryptkey` (sodium XChaCha20 + чтение PHP-шифров aes-128-cfb8), layout `storage/<domain>/<user>/`, SQLite-адресная книга PHP-схемы |
| **Лицензия** | AGPL-3.0 (см. ниже) |

Не портировано **сознательно**: рантайм PHP-плагинов (единственный боевой плагин `change-password` реализован нативно), Sieve/ManageSieve (в инфраструктуре нет сервера sieve — maddy не слушает 4190), PHP-установщик (конфиг управляется файлом/админкой), календаря в 3.0.1 нет (Sabre — только vCard).

## Архитектура

```
Браузер (Knockout SPA из релиза SnappyMail 3.0.1, не модифицирован)
   │  HTTPS
nginx ──/mail/──► smgo (Go)
                   ├─ ?/Json/&q[]=…  POST Action=…  (100 действий + админка ?admin)
                   ├─ ?/Raw/… ?/upload ?/Css ?/Lang ?/ProxyExternal ?/mailto ?/sso …
                   ├─ internal/api      — диспетчер, CSP, Sec-Fetch, CSRF (X-SM-Token)
                   ├─ internal/imapx    — go-imap v2 + самописный LSUB, LIST RETURN по капам
                   ├─ internal/smtpx    — go-smtp, STARTTLS/TLS, SASL
                   ├─ internal/cryptx   — APP_SALT, .cryptkey seal/unseal (sodium + PHP-шифры)
                   ├─ internal/gpgx     — wrapper GnuPG CLI (паритет PHP-семантики ошибок)
                   ├─ internal/smimex   — wrapper OpenSSL CLI (S/MIME sign/encrypt/verify/decrypt)
                   ├─ internal/contacts — modernc.org/sqlite, PHP-совместимая схема
                   ├─ internal/config   — ini-движок (чтение/запись round-trip с комментариями)
                   └─ internal/assets   — статика релиза, темы (CSS без LESS), 39 языков
                   │
                   ├─ IMAP :993 / SMTP :465 ──► maddy (тот же, что у PHP-версии)
                   └─ файловый data-каталог (общий с PHP — миграция = сменить upstream в nginx)
```

Ключевой принцип всего порта: **источник истины — исходники PHP 3.0.1, а не память и не догадки**. Контракты снимались грепом по `Actions*.php`, MailSo-моделям и фронтовому `app.min.js`; каждый этап проверялся живым браузером против боевого IMAP.

## Процесс: как это было сделано

Работа велась автономным AI-агентом (Hermes Agent) 16–17 ноября 2026, 11 сессий, ~2 500 API-вызовов модели. Порядок этапов:

1. **Инвентаризация PHP-исходников** (`docs/inventory/00–05`) — до строчки кода: 108 `Do*` JSON-действий, 17 сервисных маршрутов, envelope-контракты, 136 параметров `application.ini`, модель хранилищ, карта MailSo→Go-замен. Фронтенд решено было не трогать вообще — бэкенд обязан попадать в контракт 1:1.
2. **Фаза 0 — контракты**: index-рендер со всеми `{{...}}`-плейсхолдерами, диспетчер `?/Json` (включая легаси-маршрутизацию `&q[]=`), AppData, логин. Проверка: **оригинальный фронт в браузере** — логин → INBOX → чтение письма против живого maddy.
3. **Функциональные фазы** (каждая: реализация → API-харнесс → браузерная UI-верификация): папки CRUD → список/чтение писем (RFC2047, CTE, charset) → флаги/перемещение → compose с вложениями → темы/языки → DKIM/SPF/DMARC-бейджи (парсинг Authentication-Results по паритету с MailSo) → контакты (SQLite-схема PHP) → админ-панель (25 DoAdmin* + ini-движок round-trip) → мультиаккаунт (с совместимым запечатыванием `.cryptkey`) → PGP (GnuPG CLI + HKP + OpenPGP.js-паритет) → S/MIME (OpenSSL CLI) → серверный кросс-папочный поиск (порт SearchCriterias) → zip-вложения → sign-me → смена пароля (нативная замена PHP-плагина) → CSP из конфига + Sec-Fetch guard.
4. **Аудит полноты** (`docs/inventory/07, 09`) — машинное сравнение: PHP 108 действий vs Go; 96/96 вызовов фронта покрыты; 9 нереализованных PHP-действий разобраны (мёртвый код с закомментированными вызовами, Sieve-исключения, заглушки самого PHP).
5. **Security-аудит** (`docs/inventory/10`) — 8 категорий (XSS, SQLi, path traversal, SSRF, command injection, header/IMAP injection, auth/session, DoS/бомбы) статикой по Go + **живыми атаками** харнессами из `tests/security/`. Найдено и исправлено 6 реальных дыр/слабостей порта, 2 усиления сверх PHP (DNS-rebinding TOCTOU в прокси, gpg option-injection). Всё проверено на живом стенде.

Типичный цикл проверки одного действия: curl/Python-харнесс против стенда → `browser_exec` (реальный Chromium через CDP: клики, скриншоты, чтение DOM) → дифф с поведением PHP-прода. Многие контракты (например, что `FolderCreate` обязан возвращать JSON папки, а не `true`, или что `\subscribed` обязателен в нижнем регистре) всплыли только из браузерной верификации.

## Модель и токены (реальные цифры)

Все цифры — из `state.db` Hermes (поля usage провайдера), суммарно по 11 сессиям проекта (16–17.11.2026):

| Метрика | Значение |
|---|---|
| Модель | `halogen-qwen3.8-flash-next` (100 % работы) |
| Инференс | локальный сервер («Ньюк»), вне облака; $0 за токены |
| API-вызовов | **2 557** |
| Input-токенов | **6 451 410** |
| Output-токенов | **1 696 379** |
| Cache-read токенов | **393 770 660** (промпт-кэш — 98 % всего контекста) |
| Reasoning-токенов | **892 189** |
| Сообщений / tool-вызовов | 4 163 / 2 212 |
| Сессий | 11 (крупнейшая — 556 API-вызовов: security-аудит) |

Наибольший объём «неявных» затрат — перечитывание контекста на каждом шаге агентного цикла (отсюда 394 М cache-read при 6.4 М «свежих» input). Оценка для облачных тарифов при таком профиле — порядка $150–400 в зависимости от цены кэшированного input; локальный инференс стоил электричество.

## Инструменты

- **Hermes Agent** (агентная среда): `browser_exec` — управление реальным Chromium по CDP (главный инструмент верификации: SPA-клики, скриншоты, `js()`-выражения, cookie-jar логин); `terminal` (git-bash на Windows-машине); `execute_code` (Python-харнесс); `delegate_task` (субагенты для инвентаризации фронта).
- **Go 1.26.4** portable-тулчейн. Зависимости: `emersion/go-imap` v2 + `go-smtp`, `ProtonMail/go-crypto` (OpenPGP), `modernc.org/sqlite` (чистый Go, без cgo), `golang.org/x/crypto` (bcrypt/sodium), `golang.org/x/image` (webp).
- **Python 3.14** stdlib-харнессы (urllib + imaplib) — все security-тесты и API-регрессы; **Go-хелперы** `cmd/imapappend`, `cmd/imapdump` (IMAP APPEND/FETCH — python TLS к продакшн-хосту блокируется локальным фильтром).
- **openssl 3.5.5**, **GnuPG** (CLI-обёртки портируемых протоколов S/MIME и PGP), **curl**, **gh CLI**.
- Исходники истины: `snappymail v3.0.1` release zip (sha256 `ebafc43a…9ffdde`), копия боевого `data/`-каталога.

## Сборка и запуск (быстрый старт)

Требования: Go ≥ 1.24; дистрибутив SnappyMail **3.0.1** (только статика фронтенда — PHP не нужен); каталог данных `data/` (можно скопировать с живой PHP-установки).

```bash
cd server
go build -o smgo ./cmd/server
./smgo -data /path/to/data/_data_/_default_ \
       -static /path/to/snappymail-release \
       -listen 127.0.0.1:18090
```

Флаг `-host-override mail.example.com` переписывает `localhost` в хостах доменов JSON для локальных тестов (на боевом не нужен). Подробная инструкция по деплою на VPS (nginx, systemd, миграция с PHP, откат) — в wiki: **[Деплой](wiki/Деплой)**.

## Структура репозитория

```
server/            Go-модуль smgo (56 файлов, ~17.7k LOC)
  cmd/server       — точка входа (флаги выше)
  cmd/imapappend, imapdump, capdump, genhash, lsubprobe, searchprobe — тестовые хелперы
  internal/api     — HTTP-слой: диспетчер, 100 действий, CSP/SecFetch, raw-маршруты
  internal/imapx smtpx cryptx gpgx smimex contacts config assets — домены
docs/inventory/    12 документов инвентаризации и аудита (PHP-контракты, статусы фаз,
                   security-аудит) — читать с 00-overview.md
tests/security/    8 живых security-харнессов (XSS/SQLi/traversal/SSRF/cmd-inj/
                   header-injection/DoS) + eml-фикстуры; пароли берутся из
                   SM_TEST_PASS1/SM_TEST_PASS2
wiki/              исходники страниц wiki (зеркало)
```

## Известные особенности и upstream-наследие

- `dangerDescHtml` (имя IMAP-папки подставляется в html-биндинг фронта) и session fixation — **унаследованы от PHP 3.0.1 один в один**, не регрессы порта; детали в `docs/inventory/10-security-audit.md`.
- Мелкие косметические ini-параметры (список в wiki «Параметры application.ini») парсятся и round-trip'ятся, но влияют на поведение через дефолты.
- Фронтенд-бандл в репозиторий **не включён** (скачивается с релиза SnappyMail).

## Лицензия

AGPL-3.0 — как у SnappyMail. Порт написан с нуля на Go, но тесно связан с AGPL-фронтендом и контрактами SnappyMail; для определённости весь репозиторий публикуется под AGPL-3.0.
