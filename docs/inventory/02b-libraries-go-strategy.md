# Инвентарь ядровых библиотек SnappyMail 3.0.1 (для Go-порта)

Источник: `U:\AISess\snappymail\snappymail\v\3.0.1\app\libraries\` (416 PHP-файлов в app/, из них ~433 в libraries по подкаталогам ниже).

## Обзор слоёв

| Библиотека | Файлов | Роль | Стратегия Go-порта |
|---|---|---|---|
| MailSo | 119 | Сетевой стек: IMAP/SMTP/Sieve/MIME/Net | Переписать (критично) |
| RainLoop | 81 | Ядро приложения: Actions/Model/Providers/Config | Переписать (критично) |
| snappymail | 93 | Надстройки: крипто, DAV, HTTP, RTF, SASL и пр. | Переписать + частичные аналоги Go |
| Sabre | 103 | VObject (iCal/vCard) + Xml парсер | Порт/замена (baobaz/ics, icalendar) |
| OAuth2 | 6 | OAuth-клиент (XOAUTH2 для Gmail/Yahoo) | golang.org/x/oauth2 |
| lessphp | 1 | Компиляция LESS тем | build-time (lessc) или go-less |
| polyfill | 4 | Совместимость PHP 8.4/intl/pdo | Не нужен |
| TNEFDecoder | 9 | Расшифровка MS-TNEF (winmail.dat) | Порт (немного кода) |

## MailSo (сетевой стек) — 119 файлов

- **Imap (41)**: `ImapClient.php`, `Commands/` (полный набор RFC-команд), `Responses/`, `FetchResponse.php`, `BodyStructure.php`, `Folder.php`, `FolderCollection.php`, `FolderInformation.php`, `NamespaceResult.php`, `ResponseCollection.php`, `SearchCriterias.php`, `SequenceSet.php`, `Settings.php`, `Enumerations/`, `Traits/` (IDLE, QRESYNC, CONDSTORE, SORT, THREAD, LITERAL+, BINARY и т.д.).
  Go-аналог: emersion/go-imap (не полон для IDLE/QRESYNC/CONDSTORE) — скорее собственный клиент поверх TCP/TLS.
- **Mime (17)**: `Message.php`, `Part.php`, `Header.php`, `Parser.php`, `Email.php`, `Attachment.php` + коллекции/параметры. Go: `net/mail` + `mime/multipart` покрывают частично; нужен свой парсер вложенных multipart/RFC2231.
- **Smtp (7)**: `SmtpClient.php` (PIPELINING, AUTH-механизмы, STARTTLS). Go: `net/smtp` беден — свой или emersion/go-smtp-клиент.
- **Sieve (7)**: `SieveClient.php` (управление фильтрами, RFC 5804). Go: нет зрелого клиента — порт.
- **Net (13)**: `NetClient.php` (сокеты, TLS, прокси-настройки), `SSLContext.php`, `ConnectSettings.php`. Go: `net`/`crypto/tls`.
- **Mail (7)**: `MailClient.php` — фасад IMAP+SMTP.
- **Base (15)**: `Utils.php`, `DateTimeHelper.php`, `HtmlUtils.php`, `Http.php`, `Locale.php`, `Collection.php`, `ResourceRegistry.php`, `StreamFilters/`, `StreamWrappers/`, `Xxtea.php`.
- **Cache (3)**: `CacheClient.php` + драйверы (файл/ APCu и т.п.).
- **Log (7)**: `Logger.php` + драйверы.
- **Config.php**: корневой конфиг-класс.

## RainLoop (ядро приложения) — 81 файл

- **Actions/** (17): `Accounts`, `Admin`, `AdminDomains`, `AdminExtensions`, `Attachments`, `Contacts`, `Filters`, `Folders`, `Localization`, `Messages`, `Pgp`, `Raw`, `Response`, `SMime`, `Themes`, `User`, `UserAuth` — все эндпоинты API веблайна.
- **Actions.php / ActionsAdmin.php / Api.php**: роутинг JSON-API.
- **Model/**: `Account.php`, `MainAccount.php`, `AdditionalAccount.php`, `Identity.php`, `Domain.php`.
- **Providers/** (подключаемые бэкенды): `AddressBook` (Dav, Facebook, Google, Pdo), `Domain`, `Files`, `Filters`, `Identities`, `Settings` (Pdo, Weblogin), `Storage` (IMAP-хранилище), `Suggestions`.
- **Config/**: `AbstractConfig`, `Application`, `Plugin` (INI-конфиги).
- Прочее: `Service.php`, `ServiceActions.php`, `Settings.php`, `Utils.php`, `KeyPathHelper.php`, `Notifications.php` (push-уведомления), `Enumerations/`, `Exceptions/`.

## snappymail (надстройки) — 93 файла

- **Крипто/PGP**: `gpg/` (base, pgp, smime, procpipes — вызов gpg-бинаря), `pgp/` (gnupg, pecl, keyservers, backup, pgpinterface), `smime/`, `crypt.php`, `hibp.php` (HaveIBeenPwned). Go: `golang.org/x/openpgp`.
- **SASL (6)**: `plain`, `login`, `cram`, `scram`, `oauthbearer`, `xoauth2`. Go: `github.com/xdg-go/scram` + порт остальных.
- **DAV**: `dav/client.php` (CardDAV/CalDAV-клиент) + `nextcloud.php`. Go: свой поверх WebDAV или `go-webdav`.
- **HTTP**: `http/` (request, response, csp, secfetch, stream) — обработка входящих запросов/заголовков безопасности. Go: `net/http`.
- **RTF (10)**: парсер RTF → HTML (controlword, controlsymbol, group, fontinfo, htmlformatter…). Порт обязателен (чтение RTF-tlbody из Outlook).
- **Image**: `gd2/`, `imagick.php`, `gmagick.php`, `exif.php`. Go: `image/...` stdlib + exif.
- **Sabre-обвязка**: `dav`, `vobject`-мосты для контактов/календаря.
- **Прочее**: `base32.php`, `totp.php` (2FA), `jwt.php`, `qrcode.php`, `uuid.php`, `idn.php`, `intl/`, `l10n.php`, `log.php`, `cookies.php`, `host.php`, `dns.php`, `imap/sync.php` (IMAP-sync), `stream/` (tar, zip), `tar.php`, `file/` (mimetype, magic.mime, temporary), `attachmentsaction.php`, `repository/` (проверка подписи обновлений: signature.php, releases.gpg/asc/pub), `sensitivestring.php`, `shutdown.php`, `integrity.php`, `upgrade.php`, `image.php`, `sasl.php`, `pgp`, `cookies`.

## Sabre (внешний, 103 файла)

- **VObject**: парсер/генератор iCalendar (RFC 5545) и vCard (RFC 6350), `Recur/` (RRULE!), `ITip/` (организация встреч), `FreeBusyGenerator`, `Splitter`, `timezonedata/`. Самый тяжёлый кусок для порта; Go-кандидаты: `github.com/icrowley/ics` слабые — реально `github.com/luse/...`/`github.com/rdf...`; вероятнее всего порт `Recur` вручную.
- **Xml**: безопасный SAX-парсер поверх libxml (защита от XXE). Go: `encoding/xml`.

## Прочее

- **OAuth2 (6)**: `Client.php` + GrantType (AuthorizationCode, RefreshToken, Password, ClientCredentials). Заменяется `golang.org/x/oauth2`.
- **TNEFDecoder (9)**: winmail.dat (TNEFAttachment, TNEFFileRTF, TNEFvCard…). Порт небольшой.
- **lessphp (1)**: компиляция LESS в CSS для тем. Заменить build-шагом (less.js/go-less).
- **polyfill (4)**: не нужен в Go.

## Ключевые зависимости от PHP-рантайма (учесть в Go-архитектуре)

- Потоки/стрим-фильтры PHP (stream/zip, stream/tar, StreamFilters) → `io.Reader`-цепочки.
- Драйверы Storage/Settings/AddressBook на PDO (MySQL/PostgreSQL/SQLite) → `database/sql`.
- Вызов внешних бинарей (gpg, imapsync.php) → `os/exec`.
- LESS/темы/локализация (app/localization, 40+ языков, JSON/ini) → embed.FS.
- Обновления: `repository/signature.php` + GPG-проверка релизов → own update mechanism.
