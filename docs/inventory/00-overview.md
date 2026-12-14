# SnappyMail 3.0.1 → Go: мастер-инвентарь и стратегия порта

> **Примечание (14.12.2026):** инвентарь исторически снят с pristine 3.0.1 и остаётся
> описанием именно его контрактов (порт делался против 3.0.1). Поставляемый статический
> бандл обновлён до **3.3.1** (security-релиз upstream): PHP-экшены идентичны, переименованные
> в 3.3.x JS-вызовы (`PGPKeys`, `StoredPGPKeys`, `GnupgKeys`, `SMimeCertificates`) закрыты
> алиасами в Go, добавлен `MessageUnsubscribe` (RFC 8058). Актуальный статус — README/wiki.

Дата: 2026-11-16. Источник: `U:\AISess\snappymail\snappymail\v\3.0.1` (pristine 3.0.1), боевые данные: `Z:\data`.
Разделы: [01 API](01-api-actions.md) · [02 ядро](02-core-libraries.md) · [02b Go-стратегия библиотек](02b-libraries-go-strategy.md) · [03 конфиг/хранилища](03-config-providers.md) · [04 фронтенд](04-frontend.md) · [05 админка/плагины](05-admin-plugins-integrations.md)

## 1. Масштаб (фактические цифры)

| Слой | Объём |
|---|---|
| JSON-экшены (`Do*`) | **108** (94 в trait'ах Actions/ + 2 Actions.php + 12 ActionsAdmin.php), из них 21 только-админских |
| Прочие HTTP-эндпоинты | 7 raw (`?/raw/...`), 3 upload, ~13 service (`?/appdata`, `?/lang`, `?/css`, `?/proxyexternal`, `?/sso`, ...) |
| PHP-файлы ядра | ~433: MailSo 119, RainLoop 81, snappymail 93, Sabre 103, OAuth2 6, TNEF 9, lessphp 1, polyfill 4 |
| Фронтенд | app.js ~17k строк, ~70 классов / ~30 view-model'ов, 65 KO-шаблонов, 21 тема, 39 языков |
| Конфиг | application.ini: 16 секций / 136 параметров; домены — JSON; пользовательские настройки — плоский JSON ~60 ключей |
| Плагины | 40+ хуков Manager.php; боевые: change-password (+poppassd driver) |

## 2. Ключевые находки, меняющие план порта

1. **Фронт переиспользуется как есть.** Knockout SPA общается только через `POST ?/json` (поле `Action`, ответ `{Result, ErrorCode, Error, Action, epoch}`), спец-URL'ы `?/raw|upload|appdata|lang|css|plugins|proxyexternal|mailto|sso` и cookies (`smaccount`, `smadditional`, `smadmin`, `smctoken`/`X-SM-Token`). Go-бэкенд, воспроизводящий этот контракт 1-в-1, получает все 21 тему, 39 языков, sieve-редактор и openpgp.js бесплатно. Это главный рычаг: **порт = Go-бэкенд + тот же статик**.
2. **Календаря в 3.0.1 нет.** Sabre VObject используется только для vCard (контакты) и ITip-разбора .ics-вложений; `dav/client.php` — только CardDAV-синхронизация. Календарь из скоупа выпадает.
3. **OAuth2-библиотека мертва** (не вызывается). Реальный XOAUTH2 — SASL-механизм: пароль = access token; в Go это `emersion/go-sasl` + `x/oauth2` для получения токенов.
4. **LDAP в ядре отсутствует** — только драйвер плагина change-password. Не критичный путь.
5. **PGP двойственный**: браузерный OpenPGP.js (основной путь, сервер не нужен) + серверный GnuPG (`DoGnupg*`, 13 экшенов Pgp). В Go — `ProtonMail/go-crypto`, отказ от бинаря gpg; S/MIME — stdlib `pkcs7`/`x509` + `gpgsm` опционально.
6. **Хранилище простое и совместимое**: файловое layout (`storage/<domain>/<user>/`, `domains/*.json`, `configs/application.ini`) можно читать/писать 1-в-1 — **боевой Z:\data мигрирует без конвертации**. PDO — только адресная книга (опционально) и system/users.
7. **Фильтры живут только на сервере Sieve** (`rainloop.user` script) — в Go нужен Sieve-клиент (`emersion/go-managesieve`) + совместимый генератор скриптов из UI-модели.
8. **Шифрование секретов**: `.cryptkey` на аккаунт, `encrypt_cipher=aes-128-cfb8`, APP_SALT из SALT.php, bcrypt для админа — крипто-контракт совместимости со старыми данными (см. 03 §замечания).

## 3. Go-архитектура (целевая карта модулей)

```
snappymail-go/
├─ cmd/server/            # main: http, статик, graceful shutdown
├─ internal/config/       # application.ini (go-ini), domains/*.json, SALT, VERSION/INSTALLED
├─ internal/storage/      # FileStorage KV (StorageType CONFIG/NOBODY/SIGN_ME/SESSION/PGP/ROOT), GC
├─ internal/crypt/        # cryptkey, aes-128-cfb8, sensitivestring, bcrypt
├─ internal/imap/         # emersion/go-imap v2: connection pool, IDLE, QRESYNC/CONDSTORE, mUTF7
├─ internal/smtp/         # emersion/go-smtp + go-sasl (PLAIN/LOGIN/CRAM/SCRAM/XOAUTH2/OAUTHBEARER)
├─ internal/sieve/        # emersion/go-managesieve + генератор rainloop.user
├─ internal/mime/         # emersion/go-message: парсер multipart/RFC2047/2231/3676, генератор писем
├─ internal/vcard/        # emersion/go-vcard + CardDAV-клиент (advancedlogic/webdav-golang)
├─ internal/pgp/          # ProtonMail/go-crypto (серверный PGP-движок)
├─ internal/rtf/          # RTF→HTML (писать с нуля, ~10 файлов аналог)
├─ internal/tnef/         # winmail.dat (порт TNEFDecoder)
├─ internal/api/          # диспетчер ?/json: Action->handler, XToken/CSRF, envelope-ответы
├─ internal/api/actions/  # 108 Do* хендлеров по группам (accounts, messages, folders, ...)
├─ internal/api/raw.go    # ?/raw/* (RawKey — шифрованный токен folder/uid/mimeIndex)
├─ internal/api/service.go# appdata/adminappdata/lang/css/plugins/proxyexternal/mailto/sso/ping
├─ internal/session/      # smaccount/smadditional/smremember cookies, 3ч GC
├─ internal/plugins/      # hook-механизм (40+ точек) — Go-интерфейсы вместо PHP-плагинов
├─ internal/admin/        # 26 DoAdmin*, TOTP 2FA, repository (скачка плагинов — переосмыслить)
└─ web/                   # embed.FS: static/, themes/, localization/ из релиза (без изменений)
```

Вендор-замены (детали в 02b): MailSo→emersion-стек; Sabre/VObject→go-vcard (vCard-часть); OAuth2→x/oauth2; lessphp→**build-time** компиляция тем (заготовить CSS при сборке, `?/css` отдаёт кэш); polyfill→не нужен.

## 4. Фазы порта (каждая — деплоепригодный инкремент)

- **Ф0 Каркас**: config+domains loader (читает Z:\data 1-в-1), session, `DoLogin/DoLogout/DoAppData`, `?/lang`, статик — **фронт открывается и логинится**.
- **Ф1 Почтовое ядро**: folders (list/create/rename/delete/subscribe), message list/view/flags/move/copy/delete, attachments raw, compose→SMTP send, identities, подписи. Первый боевой use-case.
- **Ф2 Настройки пользователя**: все `saveSetting`, contacts (локальные vCard + CardDAV sync + CSV/VCF import-export raw), filters↔Sieve, autocomplete/suggestions.
- **Ф3 Админка**: 26 DoAdmin*, домены CRUD, security/TOTP, themes `?/css`, плагины-хуки нативно (change-password как первый «встроенный» плагин), HIBP.
- **Ф4 Крипто и прочее**: серверный PGP (go-crypto), S/MIME, `?/proxyexternal`, backgrounds, mailto, SSO, imapsync-аналог (опционально), multi-account (additionalaccounts).
- **Ф5 Паритет-хвосты**: RTF/tlbody, TNEF, sounds/notifications/serviceworker (статик), cpanel-автоконфиг (скорее skip), стресс-тест против maddy + Gmail/Outlook XOAUTH2.

## 5. Риски / открытые вопросы

- **QRESYNC/CONDSTORE/IDLE** — в PHP-версии IDLE нет; go-imap v2 покрывает, но пул соединений и инвалидация кэша — новая для оригинала механика (можно позже).
- **Envelope-совместимость** ответов: 108 экшенов, каждый со своим форматом `Result` — нужен пофайловый сверочный тест против живого 3.0.1 (Playwright/срав JSON).
- **Совместимость шифрования** (cryptkey/aes-128-cfb8/APP_SALT) — обязательна, иначе старые пользователи потеряют сессии/секреты; покрыть golden-тестами на данных Z:\data.
- **Плагины**: PHP-плагины в Go не запустить; решение — hook-интерфейсы + нативная реализация нужных (change-password). Полная совместимость с PHP-плагунами объявляется вне скоупа (зафиксировать!).
- **Repository/самообновление** плагинов — в Go-модели бессмысленно; заменить на статический набор встроенных плагинов.
