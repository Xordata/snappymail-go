# Инвентарь протокольного/ядрового слоя SnappyMail 3.0.1

Источник: `U:\AISess\snappymail\snappymail\v\3.0.1\app\libraries\`
Цель: карта ядровых библиотек для планирования Go-архитектуры портирования.

Обзор: ядро — это `MailSo` (протокольные клиенты IMAP/SMTP/Sieve, MIME, сеть, логирование, кэш),
поверх него `SnappyMail\*` (вспомогательные сервисы: SASL, HTTP, PGP/S-MIME, RTF, IDN, образы и т.д.),
плюс вендорные `OAuth2` (adoy/PHP-OAuth2) и `Sabre\VObject` (парсер/генератор iCalendar/vCard, реально используется только для vCard).

---

## A. MailSo — протокольное ядро

### A.1 MailSo/Base — утилиты общего назначения

| Файл/класс | Назначение |
|---|---|
| `Utils` | Центральный утилитарный класс: конвертация кодировок (mb_* / iconv fallback), `DecodeHeaderValue`/`EncodeHeaderValue` (RFC 2047), `DecodeFlowedFormat` (RFC 3676), `AttributeRfc2231Encode` (RFC 2231), **`Utf7ModifiedToUtf8` / `Utf8ToUtf7Modified` — модифицированный UTF-7 (mUTF7, RFC 3501) для имён IMAP-папок**, Base64/UrlSafeBase64, `ValidateIP`, безопасные имена файлов, рекурсивное удаление каталогов и пр. |
| `Collection` | Generic-коллекция (ArrayAccess/Iterator) — базовый контейнер для папок/писем/заголовков. |
| `DateTimeHelper` | Разбор/форматирование дат RFC 2822/RFC 3339, таймзоны. |
| `Enumerations/Charset`, `Encoding` | Списки кодировок и transfer-encoding (7bit/8bit/base64/quoted-printable). |
| `HtmlUtils` | Санитайзер HTML писем (разрешённые теги/атрибуты/CSS, блокировка JS) — используется `RainLoop\Actions\Messages`. |
| `Http` | Синглтон-обёртка над cURL (загрузка внешних ресурсов: аватары, localization feeds). |
| `Locale` | Локале-зависимые форматы (даты/числа) для PHP-слоя. |
| `ResourceRegistry` | Реестр PHP-ресурсов (сокеты/потоки) для корректного освобождения. |
| `StreamFilters/LineEndings` | `php_user_filter`: нормализация CRLF/LF в потоках (парсинг ответов IMAP/SMTP). |
| `StreamWrappers/Binary` | Обёртка `mailsobinary://` — побайтовое чтение из потока (чтение literals). |
| `StreamWrappers/Literal` | Обёртка `mailsosharedstream://` — извлечение подпотока фиксированной длины из сокета (**IMAP literals** `{N}` / `{N+}` при APPEND/FETCH, используется в `Traits/ResponseParser`). |
| `StreamWrappers/SubStreams` | Вложенные подпотоки (сегменты большого потока, multipart). |
| `StreamWrappers/TempFile` | Буферизация потока во временный файл (большие вложения). |
| `Xxtea` | Блок-шиифр XXTEA — обфускация/шифрование значений в ini-конфигах (используется `SnappyMail\Crypt`). |

Особенности: весь MailSo построен на PHP stream API (`fsockopen`/`stream_socket_client`, `stream_filter_append`, кастомные stream wrappers). В Go это соответствует `net.Conn` + `bufio` + `io.Reader`-обёртки; literals — `io.LimitReader`; mUTF7 — `golang.org/x/text/encoding` не покрывает mUTF7 напрямую, но есть готовые реализации (см. ниже).

### A.2 MailSo/Cache — файловый кэш

- `CacheClient` — API: `Set/Get/Delete/Exists`, `SetTimer` (TTL), `GetLock/SetLock/RemoveLock` (advisory-локауты), `GC`, `Verify`, индекс кэша.
- `DriverInterface` + `Drivers/File` — единственный драйвер (кэш на диске, ini-файлы).
- Потребители: `RainLoop\Actions` (кэш листингов папок/сообщений, `MessageListParams`), `Providers/Domain/DefaultDomain`.

### A.3 MailSo/Imap — IMAP4rev1/rev2-клиент

Ключевые классы:
- `ImapClient` — соединение/состояние: `Connect`, `StartTLS`, `Login` (PLAIN/CRAM-MD5/XOAUTH2/OAUTHBEARER/SCRAM-* через `SnappyMail\SASL`), `Logout`, `Capability/Capabilities` (парсинг `* CAPABILITY`), `Enable`, `GetNamespaces`, `Noop`, `ServerID` (команда ID), `Compress` (COMPRESS=DEFLATE), `SendRequest/SendRequestGetResponse` (тегирование команд `getNewTag`), `EscapeFolderName` (mUTF7), `toUTF8` (UTF-8 mode).
- Тректы команд: `Commands/Folders`, `Commands/Messages`, `Commands/ACL`, `Commands/Metadata`, `Commands/Quota`, `Commands/UrlAuth` (микшируются в `ImapClient`).
- Парсинг: `Traits/ResponseParser` (унтегированные ответы, literals, `yieldUntaggedResponses`), `Traits/Status`, `Response`, `ResponseCollection`, `FetchResponse` (разбор FETCH-атрибутов, вкл. X-DKIM/Authentication-Results), `BodyStructure` (RFC 3501 BODYSTRUCTURE → дерево частей), `SequenceSet` (диапазоны `1:5,7`).
- Модели: `Folder`, `FolderCollection`, `FolderInformation`, `NamespaceResult`.
- Запросы: `Requests/Request`, `Requests/ESEARCH` (RFC 4731), `Requests/SORT` (RFC 5257), `Requests/THREAD` (RFC 5256), `SearchCriterias` (конструктор SEARCH-критериев).
- Enumerations: `FetchType` (UID/SEQ), `MessageFlag`, `FolderStatus`, `FolderType`, `FolderACL`, `MetadataKeys`, `ResponseStatus`, `ResponseType`, `StoreAction`.
- Exceptions: `Login*`, `NegativeResponse`, `InvalidResponse`, `ResponseNotFound`.

**Полный список IMAP-команд, реализованных в коде:**

| Состояние (RFC 3501) | Команды |
|---|---|
| Not authenticated | `CAPABILITY`, `LOGIN`, `AUTHENTICATE` (PLAIN, CRAM-MD5, XOAUTH2, OAUTHBEARER, SCRAM-SHA-1/256), `STARTTLS`, `LOGOUT`, `ID` (RFC 2971) |
| Authenticated | `ENABLE` (`UTF8=ACCEPT`, RFC 6855), `COMPRESS DEFLATE` (RFC 4978), `NAMESPACE` (RFC 2342), `NOOP`, `LIST`, `LSUB`, `SUBSCRIBE`, `UNSUBSCRIBE`, `CREATE`, `DELETE`, `RENAME`, `STATUS`, `APPEND` (с literals, `APPENDLIMIT` RFC 7889), `UID REPLACE` (UIDPLUS, RFC 4315) |
| Selected | `SELECT`, `EXAMINE`, `CHECK`, `CLOSE`, `UNSELECT` (RFC 3691), `EXPUNGE`, `FETCH` (UID/SEQ, BODY[], BODYSTRUCTURE, ENVELOPE, FLAGS, INTERNALDATE, RFC822.SIZE, BINARY.SIZE), `COPY`, `MOVE` (RFC 6851, fallback COPY+STORE+EXPUNGE), `STORE` (`+FLAGS`/`-FLAGS`/`FLAGS`, `.SILENT`), `SEARCH`, `ESEARCH` (RFC 4731), `SORT` (RFC 5257), `THREAD REFERENCES/ORDEREDSUBJECT` (RFC 5256) |
| Расширения | `GETMETADATA`/`SETMETADATA` (RFC 5497), `GETQUOTA`/`GETQUOTAROOT`/`SETQUOTA`/`QUOTA` (RFC 2087), `GETACL`/`SETACL`/`DELETEACL`/`LISTRIGHTS`/`MYRIGHTS` (RFC 4314), `GENURLAUTH`/`URLFETCH`/`RESETKEY` (RFC 4467/4554) |

Особенности:
- **IDLE не реализован** — `IDLE` упоминается только в примере строки capabilities; клиент работает через `NOOP`-поллинг (в Go при портировании можно добавить `emersion/go-imap`-style IDLE или оставить поллинг).
- **Literals**: чтение через `StreamWrappers\Literal` (подпоток из сокета), запись `{N+}` (non-sync literals, LITERAL+ RFC 2616); `SASL-IR` используется для AUTHENTICATE с начальным ответом.
- **mUTF7** (`Utils::Utf7ModifiedToUtf8`) — кодирование имён папок.
- `UTF8=ACCEPT` (IMAP4rev2), `BINARY` (BINARY.SIZE), `UIDPLUS`, `MOVE`, `IDLE` capability детектируются, но не все используются.

### A.4 MailSo/Log — логирование

- `Logger` + `Driver` (абстракция) + драйверы `File`, `StderrStream`, `Syslog`; `Enumerations/Type` (уровни), `Inherit` (наследование контекста).
- Пишет протокольные дампы IMAP/SMTP/Sieve (каждый клиент вызывает `writeLog/writeLogWithCrlf`) с маскированием паролей.

### A.5 MailSo/Mail — фасад «почтовый клиент»

- `MailClient` — высокоуровневый фасад поверх `ImapClient`/`SmtpClient`: `MessageList`, `MessageListUnseen`, `Message` (полное разобранное письмо), `MessageMimeStream`, `MessageAppendFile`, `MessageSetFlag`, `MessageThread`/`ThreadsMap`, `Folders`, `FolderCreate/Rename`, `FindMessageUidByMessageId`, кэш-интеграция (`FolderHash`).
- Модели: `Message` (извлечённое письмо: заголовки, DKIM-статус из `Authentication-Results`, вложения), `MessageCollection`, `MessageListParams`, `Attachment`, `AttachmentCollection`, `Exceptions/NonEmptyFolder`.

### A.6 MailSo/Mime — парсер и генератор MIME

- `Parser` — потоковый рекурсивный парсер (`parseStream`, `parseStreamRecursive`, `writeBody`) — разбирает raw RFC 822 в дерево `Message`/`Part`.
- `Message` — построение/сборка письма (MIME-дерево, `toStream`), `Part`, `PartCollection`, `Header`, `HeaderCollection` (RFC 2047 decode/encode), `Parameter(Collection)` (RFC 2231), `Email(Collection)` (адреса, DKIM-статус), `Attachment(Collection)`.
- Enumerations: `ContentType`, `Header`, `Parameter`, `Encoding`, `MessagePriority`, `DkimStatus` (NONE/FAILED/PASS/... — статус приходит от серверного DKIM-фильтра, сам DKIM не проверяется).

### A.7 MailSo/Net — сетевой слой

- `NetClient` — базовый сокет-клиент поверх PHP streams: `Connect` (tcp/ssl, таймауты), `EnableCrypto` (пост-подключение STARTTLS через `stream_socket_enable_crypto`), `sendRaw`, `getNextBuffer` (построчное чтение с CRLF-фильтром), буфер непрочитанного, `supportsAuthType` (сопоставление capability и механизмов SASL).
- `ConnectSettings` — host/port/security (`Enumerations/ConnectionSecurityType`: None/Auto/SSL/TLS), прокси, таймауты, сертификат.
- `SSLContext` — параметры SSL-контекста (verify peer, SNI, CA).
- Exceptions: `Connection`, `Socket*` (read/write/timeout/unread buffer и пр.).

### A.8 MailSo/Sieve — MANAGESIEVE-клиент (RFC 5804)

- `SieveClient` — `Connect`, `StartTLS`, `Login` (`AUTHENTICATE`: PLAIN/CRAM-MD5/OAUTHBEARER/SCRAM), `Logout`, `Capability`, `Modules` (парсинг capability `ACTIVESCRIPT`, `MAXSCRIPT`, `SIEVE` версии), `ListScripts`, `GetScript`, `PutScript` (**с literal `{N+}`**), `CheckScript`, `SetActiveScript`, `DeleteScript`, `RenameScript`, `Noop`; парсер ответов `parseLine/parseResponse` (цикл `* ...` → `OK`).
- Реализованные команды MANAGESIEVE: `STARTTLS`, `AUTHENTICATE`, `CAPABILITY`, `NOOP`, `LOGOUT`, `LISTSCRIPTS`, `GETSCRIPT`, `PUTSCRIPT`, `CHECKSCRIPT`, `SETACTIVE`, `DELETESCRIPT`, `RENAMESCRIPT`.
- `Settings`, `Exceptions/*` — аналогично Smtp.
- Сама генерация/валидация текста скриптов sieve живёт выше (Actions), библиотека — только транспорт.

### A.9 MailSo/Smtp — SMTP-клиент

- `SmtpClient` — команды: `EHLO`/`HELO` (парсинг расширений `hasCapability`, `maxSize` из `SIZE=`), `STARTTLS`, `AUTH` (PLAIN, LOGIN, CRAM-MD5, XOAUTH2, OAUTHBEARER, SCRAM — через `SnappyMail\SASL`, с SASL-IR/баз64-челенджем 334/235), `MAIL FROM:` (с `BODY=8BITMIME`, `SMTPUTF8` по capability), `RCPT TO:` (250/251), `DATA` / `DataWithStream` (потоковая отправка с byte-stuffing), `RSET`, `VRFY`, `EXPN`, `NOOP`, `QUIT`.
- `Settings`, `Exceptions/*` (Login*, NegativeResponse, ResponseException).

---

## B. snappymail — вспомогательные сервисы ядра

Пространство имён `SnappyMail\*`. Колонка «Вариант на Go» — кандидат для портирования.

| Подмодуль/файл | Ключевые классы | Назначение | Вариант на Go |
|---|---|---|---|
| `imap/sync.php` | `SnappyMail\Imap\Sync` | IMAP→IMAP импорт (`imapsync.php`): перенос папок/писем между серверами, literal-стримы | `emersion/go-imap` (два клиента + io.Copy) |
| `http/*` | `HTTP\Request` (+`Request\CURL`, `Request\Socket`), `Response`, `CSP`, `SecFetch`, `Stream`, `Exception` | HTTP-клиент (фабрика curl\|socket) для внешних запросов; CSP/Sec-Fetch заголовки безопасности ответов | stdlib `net/http` + `net/http/httputil`; CSP — писать с нуля (мало кода) |
| `dav/client.php` | `DAV\Client` | WebDAV/CardDAV-клиент (форк `Sabre\DAV\Client`: PROPFIND/REPORT, NS CARDDAV) — адресная книга CardDAV | `advancedlogic/webdav-golang` или писать с нуля (XML PROPFIND) |
| `gpg/*` | `GPG\Base`, `GPG\PGP`, `GPG\SMIME`, `GPG\PgpKeySettings`, `GPG\ProcPipes` | PGP/S-MIME через внешний бинарь `gpg`/`openssl` (proc pipes): sign/verify/encrypt/decrypt, список ключей | `ProtonMail/go-crypto` (openpgp) — нативно, без внешнего бинаря; S-MIME — stdlib `crypto/x509`+`mime` |
| `pgp/*` | `PGP\PGPInterface`, `PGP\GnuPG`, `PGP\PECL`, `PGP\Keyservers`, `PGP\Backup` | Абстракция бэкендов PGP (gpg binary / PECL gnupg), HKP-ключи, бэкап ключей | `ProtonMail/go-crypto` + `emersion/go-hkp` (или писать HKP-клиент) |
| `smime/*` | `SMime\OpenSSL`, `SMime\Certificate` (+ openssl.cnf, snappymail.crt/key) | S/MIME через CLI `openssl`: pkcs7 sign/verify/decrypt, X.509 сертификаты, приватные ключи | stdlib: `crypto/pkcs7` (go-stdlib нет — `go-x509utils/pkcs7`) + `crypto/x509`, `encoding/pem` |
| `sasl/*` | `SASL` (base), `Plain`, `Login`, `Cram`, `Scram`, `XOAuth2`, `OAuthBearer` | SASL-механизмы для IMAP/SMTP/Sieve: PLAIN, LOGIN, CRAM-MD5, SCRAM-SHA-1/256, XOAUTH2, OAUTHBEARER | `emersion/go-sasl` (покрывает всё, кроме XOAUTH2 — 10 строк) |
| `intl/idn.php` + `intl/unidata/*` | `Intl\Idn`, `Intl\Info` | IDNA 2008 (punycode, nameprep/UTS #46) на данных Unicode (port Symfony/Idn) | `golang.org/x/net/idna` — готово |
| `idn.php` | `SnappyMail\IDN` | Тонкая обёртка: email↔UTF-8/punycode (`emailToPunycode`, `emailToUtf8`) | `golang.org/x/net/idna` + `net/mail` |
| `image/*` + `image.php` | `Image` (интерфейс), `Image\GD2`, `Image\IMagick`, `Image\GMagick`, `Image\Exif` | Ресайз превью вложений (thumbnail), чтение EXIF | stdlib `image` (+`github.com/rwcarlsen/goexif`) |
| `file/*` | `File\MimeType`, `File\Temporary`, `magic.mime.php` | Детект MIME по содержимому (magic database), временные файлы | `h2non/filetype` + stdlib `mime`; временные файлы — `os.CreateTemp` |
| `rtf/*` | `Rtf\Document`, `Group`, `ControlWord`, `HtmlFormatter`, `Groups\*` | Парсер RTF (письма Outlook RTF) → HTML | писать с нуля (аналогов мало; есть `lxn/rtf` — незрелый) |
| `tar.php`, `stream/tar.php`, `stream/zip.php` | `TAR`, `Stream\TAR`, `Stream\ZIP` (+ ZipResource/ZipEntry) | Потоковые stream-wrappers tar/zip (экспорт писем, апгрейд) | stdlib `archive/tar`, `archive/zip` |
| `crypt.php` | `Crypt`, `Encrypts` | Шифрование секретов в конфиге: OpenSSL/sodium/XXTEA, passphrase-derive | stdlib `crypto/aes`+`crypto/hmac` (или `golang.org/x/crypto/nacl`) |
| `cookies.php` | `Cookies` | Установка/валидация cookies (сессионные, SameSite) | stdlib `net/http` SetCookie |
| `jwt.php` | `JWT` | JWT encode/decode/sign/verify (HS256) — мобильные API-токены | `golang-jwt/jwt` |
| `totp.php` | `TOTP` | 2FA TOTP (RFC 6238) verify | `pquerna/otp` |
| `base32.php` | `Base32` | Base32-кодек для секретов TOTP | `github.com/multiformats/go-base32` или 20 строк stdlib |
| `uuid.php` | `UUID` | Генерация UUID v1/v4 (PECL-фолбэк) | `google/uuid` |
| `qrcode.php` | `QRCode`, `QRUtil`, `QRMath`, `QRPolynomial` | Генерация QR (порт php qrcode) — 2FA-секреты | `skip2/go-qrcode` |
| `dns.php` | `DNS` | DNS-запросы: MX, SRV, A/AAAA, BIMI (SVG-логотипы) | stdlib `net` (MX/SRV/TXT) + `bufio` для BIMI |
| `hibp.php` | `Hibp` | Проверка паролей/почт по HaveIBeenPwned (k-anonymity range API) | `net/http` + `crypto/sha1` (писать с нуля, ~30 строк) |
| `host.php` | `Host` | Автоопределение base URL / хоста приложения, прокси-заголовки | `net/http` `Request.Host`/`X-Forwarded-*` (писать с нуля) |
| `integrity.php` | `Integrity` | Самопроверка установки: phpVersion, расширения, SRI-хеши файлов | писать с нуля (sha256 + manifest) |
| `l10n.php` | `L10n` | Загрузка/парсинг ini-файлов локализации, форматтеры дат/чисел | `go-i18n` или свой ini-лоадер (`gopkg.in/ini.v1`) |
| `log.php` | `Log` | Приложение-логгер (RFC 5424 уровни), поверх MailSo\Log | stdlib `log/slog` |
| `nextcloud.php` | `Nextcloud` | Интеграция с Nextcloud (OC-окружение, темы, webroot) | N/A в Go-порте (писать с нуля при необходимости) |
| `repository.php`, `repository/signature.php`, `upgrade.php` | `Repository`, `Repository\Signature`, `Upgrade` | Автосамообновление: репозиторий snappymail.eu/v2, GPG-подписанные релизы (.asc/.gpg/.pub), распаковка tar, миграция конфигов | писать с нуля (tuf-подобная проверка подписи + `archive/tar`) |
| `sensitivestring.php` | `SensitiveString` | Строка-обёртка: шифрование в памяти, стирание при деструкторе, не попадает в var_dump/json | писать с нуля (в Go — `[]byte` + `memguard`) |
| `stream/*` (см. tar/zip) | — | — | — |
| `shutdown.php` | `Shutdown` | Хуки завершения запроса (сессия, очистка temp) | `defer`/`context` |
| `attachmentsaction.php` | `AttachmentsAction` | Общая логика отдачи/парсинга вложений (download, preview, zip-архив) | часть Go-сервера HTTP (handler) |

---

## C. OAuth2 — adoi/PHP-OAuth2 (вендорная библиотека)

- `OAuth2\Client` — лёгкий клиент OAuth 2.0 (draft v2.15): методы `initiate()`, `retrieveAccessToken()`, `refreshAccessToken()`, `authenticateClient()` (basic/form/uri), поддержка Bearer.
- Гранты (`OAuth2\GrantType\*`): `AuthorizationCode`, `RefreshToken`, `ClientCredentials`, `Password` (+ интерфейс `IGrantType`).
- Провайдеры: **в самой библиотеке не заданы** — это generic-транспорт; конкретные эндпоинты (Google/Microsoft/Yandex/Mail.ru) приходят из конфигурации плагинов OAuth (в этом дереве плагины не поставлены; в дистрибутиве — `plugins/oauth/*`). В коде ядра библиотека фактически не вызывается напрямую (единственная строковая отсылка — `snappymail/sasl/xoauth2.php`, которая сама лишь форматирует SASL-строку XOAUTH2).
- **Вариант на Go:** `golang.org/x/oauth2` (гранты authorization_code + refresh, PKCE) — покрывает полностью; client_credentials — `clientcredentials` из того же пакета.

---

## D. Sabre\VObject — календарь/контакты (вендор, fork sabre/vobject 4.x)

Структура: `Component/` (`VCalendar`, `VEvent`, `VTodo`, `VJournal`, `VFreeBusy`, `VAlarm`, `VAvailability`, `VTimeZone`), `VCard` (в Component), `ITip/` (`Broker`, `Message` — iTip-методы REQUEST/REPLY/CANCEL), `Recur/` (`EventIterator`, `RRuleIterator`, `RDateIterator` — развёртывание рекуррентных событий), `Parser/` (`MimeDir`, `Json`, `XML`), `Property/` (Text, Binary, Uri, Time, UtcOffset, VCard, ICalendar...), `Splitter/` (`ICalendar`, `VCard` — потоковая нарезка больших файлов), `TimezoneGuesser/`, `FreeBusyGenerator`, `BirthdayCalendarGenerator`, `VCardConverter`, `Reader`/`Writer`, `Document`, `Component`, `Property`, `UuidUtil`, `DateTimeParser`, `TimeZoneUtil`.

**Фактическое использование в SnappyMail 3.0.1** (проверено grep по `app/`):
- Только **vCard**: `RainLoop\Actions\Contacts`, `Providers\AddressBook\{Classes\Contact, Legacy, PdoAddressBook, Utils}` — импортоэкспорт адресной книги (`Sabre\VObject\Component\VCard`, `Reader`, `Splitter\VCard`).
- **VCALENDAR / ITip / Recur в ядре не используются** (календаря в SnappyMail нет; CardDAV-клиент `SnappyMail\DAV` ходит за vCard). В Go-порте можно ограничиться vCard-частью.
- **Вариант на Go:** `github.com/yantra-core/vcard` или `emersion/go-vcard` (чтение/запись VCARD 3.0/4.0 — закрывает реальное использование); на будущее для календаря — `github.com/lusis/go-ical` / `icann`/`arran4/golang-ical` (VEVENT/VTODO/RRULE), либо «писать с нуля» минимальный MimeDir-парсер.

---

## Сводные заметки для Go-архитектуры

1. `MailSo\Net` + `MailSo\Imap/Smtp/Sieve` → `emersion/go-imap` (v2), `emersion/go-smtp`, `emersion/go-managesieve` — покрывают ~все команды, включая IDLE (которого в PHP-версии нет).
2. `MailSo\Mime` (парсер+генератор, RFC 2047/2231/3676) → `github.com/emersion/go-message` (+`go-textproto`).
3. mUTF7 → `github.com/emersion/go-imap/utf7` (в go-imap v2 — `go-imap/v2/utf7`).
4. SASL → `emersion/go-sasl` + XOAUTH2/OAuthBearer из `x/oauth2`.
5. PGP/S-MIME → `ProtonMail/go-crypto` + stdlib pkcs7/x509 (уход от внешних бинарей gpg/openssl).
6. Sabre\VObject → `emersion/go-vcard` (нужна только vCard-часть).
7. Писать с нуля: RTF→HTML, HTML-sanitizer (`HtmlUtils`), Repository/Upgrade (самообновление), Integrity/SRI, SensitiveString, DAV/CardDAV-клиент (или advancedlogic/webdav-golang).
