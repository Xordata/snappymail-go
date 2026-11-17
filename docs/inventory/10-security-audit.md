# Security-аудит Go-порта (smgo) — сводный отчёт

Дата: 2026-11-17. Метод: PHP SnappyMail **3.0.1** как источник истины (паритет + его же адвизорные правки), статический аудит всех точек риска в Go + **живые атаки** harness'ами на тестовом стенде (`smgoNN.exe :18100 -host-override mail.example.com`, аккаунт test1@example.com). Все harness'ы перенесены в `tests/security/` (RAM-диск Z: не переживает перезагрузку) и прогнаны зелёными на финальной сборке.

## Итог по пунктам

| # | Область | Вердикт | Что сделано |
|---|---------|---------|-------------|
| 1 | XSS | 🔴 дыра → исправлена (smgo63) | `Raw/View` отдавал attacker Content-Type inline. Портирован whitelist `inlineContentType` (text/html→text/plain, вне списка→download), SVG `foreignObject`-санитайз (GHSA-cjq6-6gwv-qxjj), `clearFileName`/`SecureFileName`, RFC5987 filename. Live: html/svg/кириллица-фикстуры |
| 2 | SQLi | ✅ чисто | Весь SQL — `internal/contacts/store.go`, 100% parameterized; `IN()` — генерируемые плейсхолдеры; LIKE экранирован (`ESCAPE '='` как PHP); `AdminContactsTest` не подключается к DSN из запроса. Live: DROP/UNION-пейлоады — нейтрализованы |
| 3 | Path traversal | 🟡 паритет-дыра → исправлена (smgo64) | `StorageDir/UserDir` теперь применяют `securePathPart` (= PHP `SecureFileName`, FileStorage.php:114-115). Live: fileHash `../`×5, Sso hash, theme-сегмент, traversal-email в логине |
| 4 | SSRF | ✅ чисто + усиление (smgo65) | Инвентаризация всех исходящих HTTP. ProxyExternal: только public unicast, редиректы перепроверяются. **Сверх PHP**: `proxyDial` (DialContext) резолвит хост один раз при коннекте и диалит проверенный IP — закрыт DNS-rebinding TOCTOU. HKP/GitHub — фиксированные хосты; autoconfig — admin-only; ContactsSync URL в Go никуда не ходит (CardDAV не портирован) |
| 5 | Command injection | 🟡 усилено (smgo66) | `gpgx.ValidKeySpec` (hex key-spec) на KeyInfo/Export/DeleteKey/SignDetached/Encrypt — до этого `keyId=--output=...` был option-injection в gpg argv (в PHP-апстриме так же). `change_password`: regex-гейт email перед подстановкой в `sh -c`. smimex чист (данные только как содержимое temp-файлов). Live: инъекции → 999, реальный экспорт ключа работает |
| 6 | Header/IMAP injection | 🔴 дыра → исправлена (smgo67) | send.go писал user-строки в MIME-заголовки raw (textproto CRLF не фильтрует). Портирован центральный санитайзер PHP `Header::initInputData` (`hv()`: `[\r\n\0]+`→пробел) на Subject/Reply-To/In-Reply-To/References/Draft-Info/Autocrypt. Live: инъекция в Subject доставленного письма осталась частью значения. SMTP-конверт (go-smtp `validateLine`), go-imap кавычки, keyword-валидация — чисто |
| 7 | Auth/session | 🟡 ×3 исправлено (smgo68→70) | **Cookie Secure** по точной формуле PHP `Cookies::init`: HTTPS (прямой или `X-Forwarded-Proto`) || SameSite=None || `labs/cookie_default_secure` (не `force_https`!). **fault_delay** добавлен на пользовательский логин (PHP `loginErrorDelay`; live: 5029 мс). SameSite default → Strict. CSRF-сверка `subtle.ConstantTimeCompare`. Чисто: 128-bit crypto/rand ID/токен, GC 12ч, sign-me AES-GCM+revocation, admin bcrypt+TOTP+delay |
| 8 | DoS/бомбы | 🟡 ×3 исправлено (smgo70) | Thumbnail-бомба: `DecodeConfig` + бюджет 16 Мп (live: 385-байтный PNG 60000×60000 → 500 за 0.2 с). `handleUpload`: кап `attachment_size_limit` (live: 50 МБ ок, +1 КБ → «size»). `rawKeyUID` wrap. Чисто: RE2-регулярки, лимиты 5/1/20 МБ, multipart-spool 32 МБ |

## Наследие upstream (одинаково в PHP, не регресс порта)
- `dangerDescHtml`: имя папки подставляется в `html:`-биндинг без экранирования (вектор = вредоносное имя папки на IMAP-сервере).
- Autoconfig ходит на admin-заданный домен — модель доверия «админ трастится».
- *(уточнение 18.11)* Ранее отмеченная «session fixation» для 3.0.1 **не подтвердилась**: PHP-сессий в 3.0.1
  нет вообще (`session_start` в `app/` отсутствует), а auth-cookie `smaccount` генерируется на сервере
  при логине (`UserAuth.php::SetAuthToken` → `Cookies::setSecure`) — фиксировать нечего. Кука `smctoken` —
  криптографический ключ (16 random bytes), не идентификатор сессии. Go-порт не использует ни то, ни другое.

## Заметки для деплоя (пункт deploy-vps)
1. **nginx → Go**: добавить `proxy_set_header X-Forwarded-Proto $scheme;` (иначе за TLS-терминацией куки без Secure; альтернатива — `labs/cookie_default_secure = On`).
2. Пересобрать linux-артефакт из исходников ≥ smgo70 (старый `dist/smgo-linux-amd64` собран до CSP/SecFetch и всех фиксов).
3. Сверить на VPS `attachment_size_limit` (прод-копия: 50) с лимитами nginx (`client_max_body_size`).
4. CSP + SecFetch (smgo62) уже в стенде — заголовки и гейт проверены матрицей curl + живым SPA (0 нарушений).

## Регресс
- `go test ./internal/...` — зелёные (api: crypto-detect, searchcriteria).
- `tests/security/*.py` — 6 harness'ов (xss, sqli, traversal, proxy/ssrf, cmdinj, hdrinj, dos), все прогнаны на smgo70; фикстуры (письма/контакты) после прогонов удалены из ящика test1.
- Хелперы, нужные harness'ам: `Z:/imapappend2.exe`, `Z:/imapdump.exe` (пересобираются из `cmd/imapappend`, `cmd/imapdump` после чистки RAM-диска).
