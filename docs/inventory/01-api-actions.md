# Инвентарь AJAX-API действий бэкенда SnappyMail 3.0.1

Источник: `U:\AISess\snappymail\snappymail\v\3.0.1\` (pristine release).
Дата составления: 2026-11-16.

## Сводка

- **JSON-экшенов (`Do*`, вызываются через `?/json`): 108**
  - из каталога `app/libraries/RainLoop/Actions/` — 94;
  - в самом `RainLoop/Actions.php` — 2 (`Ping`, `Version`);
  - в `RainLoop/ActionsAdmin.php` — 12 (только админ-эндпоинт).
- **Raw-эндпоинтов (`?/raw/<Action>/<RawKey>`): 7** — `View`, `Download`, `ViewAsPlain`, `ViewThumbnail`, `UserBackground` (Raw.php), `ContactsVcf`, `ContactsCsv` (Contacts.php).
- **Upload-эндпоинтов (`multipart/form-data`, поле `uploader`): 3** — `?/upload` (`Actions::Upload`), `?/uploadcontacts` (`UploadContacts`), `?/uploadbackground` (`UploadBackground`).
- **Прочих service-эндпоинтов**: `?/appdata`, `?/adminappdata`, `?/lang`, `?/css`, `?/plugins`, `?/proxyexternal`, `?/mailto`, `?/ping`, `?/sso`, `?/csp-report`, `?/test` (класс `RainLoop\ServiceActions`).

### Группировка JSON-экшенов по классам (трейтам)

| Класс/файл | Экшенов | Область |
|---|---:|---|
| `Actions/Accounts.php` (trait `Accounts`) | 9 | доп. аккаунты, идентичности |
| `Actions/Admin.php` (trait `Admin`) | 0 | только хелпер `IsAdminLoggined` |
| `Actions/AdminDomains.php` (trait `AdminDomains`) | 9 | домены (админ) |
| `Actions/AdminExtensions.php` (trait `AdminExtensions`) | 6 | плагины/пакеты (админ) |
| `Actions/Attachments.php` (trait `Attachments`) | 1 | операции с вложениями (zip) |
| `Actions/Contacts.php` (trait `Contacts`) | 6 | адресная книга (+2 raw, +1 upload) |
| `Actions/Filters.php` (trait `Filters`) | 4 | Sieve-фильтры |
| `Actions/Folders.php` (trait `Folders`) | 16 | папки IMAP |
| `Actions/Localization.php` (trait `Localization`) | 0 | только хелперы i18n |
| `Actions/Messages.php` (trait `Messages`) | 14 | письма, отправка |
| `Actions/Pgp.php` (trait `Pgp`) | 13 | OpenPGP/GnuPG |
| `Actions/Raw.php` (trait `Raw`) | 0 | только 5 raw-эндпоинтов |
| `Actions/Response.php` (trait `Response`) | 0 | только формирование ответов |
| `Actions/SMime.php` (trait `SMime`) | 8 | S/MIME |
| `Actions/Themes.php` (trait `Themes`) | 0 | хелперы тем + 1 upload-эндпоинт |
| `Actions/User.php` (trait `User`) | 7 | логин, настройки |
| `Actions/UserAuth.php` (trait `UserAuth`) | 1 | аутентификация (остальное — хелперы) |
| `RainLoop/Actions.php` (class `Actions`) | 2 | Ping, Version |
| `RainLoop/ActionsAdmin.php` (class `ActionsAdmin`) | 12 | админ-панель |
| **Итого** | **108** | |

Композиция: `class Actions` использует трейты `Admin, User, UserAuth, Raw, Response, Localization, Themes`; трейт `User` дополнительно использует `Accounts, Contacts, Filters, Folders, Messages, Attachments, Pgp, SMime`. `class ActionsAdmin extends Actions` добавляет трейты `AdminDomains, AdminExtensions`.

## Маршрутизация (как устроён вызов)

**Важно: в SnappyMail 3.0.1 легаси-механизм RainLoop `POST ?/ajax.php` с параметром `m=Namespace.Action` ОТСУТСТВУЕТ.** Маршрутизация переписана:

1. Точка входа — `include.php` → `RainLoop\Service::Handle()` (`app/libraries/RainLoop/Service.php`). Разбирается `QUERY_STRING`: первый сегмент пути после `?/` определяет `Service{Segment}` в `RainLoop\ServiceActions`. Примеры: `?/json`, `?/raw/View/<RawKey>`, `?/upload`, `?/appdata`, `?/lang`, `?/css`.
2. **JSON-API**: `POST ?/json` (или `?/json/<Action>` GET). Имя действия берётся из **`$_POST['Action']`** (тело — form или JSON; `ServiceActions::ServiceJson()`), либо из 3-го сегмента пути при GET. К имени добавляется префикс `Do`: `Action=Login` → `Actions::DoLogin()`. Параметры экшен читает через `GetActionParam('имя')` из `$_POST` (весь POST передаётся в `SetActionParams`).
3. **CSRF**: все экшены, кроме `Logout`, требуют заголовок `X-SM-Token` (значение — `Utils::GetCsrfToken()`) либо параметр `XToken` в POST/GET.
4. **Админ-панель**: если первый сегмент пути совпадает с `security/admin_panel/key` (по умолчанию `admin`) или запрос пришёл на `admin_panel/host`, используется `ActionsAdmin`. Экшены с префиксом `Admin*` (кроме `AdminLogin`/`AdminLogout`) требуют `IsAdminLoggined()`.
5. **Формат ответа**: JSON `{Result: mixed, ErrorCode?, Error?, Action, epoch}`. Хелперы трейта `Response`: `DefaultResponse($m)` (truthy → `Result:true/данные`, falsy → ошибка), `TrueResponse()`, `FalseResponse($code,$msg)`, `ExceptionResponse($e)`.
6. **Raw-эндпоинт**: `?/raw/<Action>/<RawKey>` → метод `Raw<Action>()`. `RawKey` — зашифрованный токен (`encodeRawKey`/`decodeRawKey` в `Actions.php`), кодирующий папку/UID/mime-индекс вложения. Ответ — бинарный поток (не JSON).
7. **Сессия/аутентификация**: cookies `smaccount` (основной аккаунт, зашифрованный JSON), `smadditional` (доп. аккаунт), `smremember` (sign-me, 30 дней), `smmailtoauth` (mailto-авторизация). Разбор — `UserAuth::getAccountFromToken()/getMainAccountFromToken()`.
8. **Плагины**: хуки `json.before-{Action}` / `json.after-{Action}`, `filter.action-params`, `filter.http-paths`, `filter.upload-response`; плагин может зарегистрировать собственные JSON-методы (`HasAdditionalJson`) и service-пути (`RunAdditionalPart`).
9. `app/libraries/snappymail/attachmentsaction.php` — **не экшены**: это простой data-класс `SnappyMail\AttachmentsAction` (поля `account, action, items, filesProvider, result`), контейнер для плагинов `filter.attachments-actions`.

---

## Actions/Accounts.php (trait `Accounts`) — 9 экшенов

| Action (`m=`) | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `AccountSetup` | `DoAccountSetup` | Подключить/проверить доп. аккаунт (imap-тест, сохранение) | `email`, `password`, `name`, `new` | True/False | IMAP, FS (storage) |
| `AccountUnread` | `DoAccountUnread` | Число непрочитанных в INBOX доп. аккаунта | `email` | `{unreadEmails}` | IMAP |
| `AccountImport` | `DoAccountImport` | Импортировать папки доп. аккаунта в основной (`SnappyMail\Imap\Sync`) | `email`, `rootfolder` | потока нет (`exit` после импорта) | IMAP↔IMAP |
| `AccountDelete` | `DoAccountDelete` | Удалить доп. аккаунт | `emailToDelete` | True/False | FS (storage) |
| `AccountSwitch` | `DoAccountSwitch` | Переключить активный аккаунт (main/additional) | `Email` | данные аккаунта / False | IMAP (переподключение), cookies |
| `IdentityUpdate` | `DoIdentityUpdate` | Создать/обновить идентичность | весь ActionParams как JSON идентичности (`Id`, `Email`, `Name`, `ReplyTo`, `Bcc`, `Signature`, `htmlSignature`, `sign`, `smimeCertificate`, `smimeKey`, …) | True | FS (storage) |
| `IdentityDelete` | `DoIdentityDelete` | Удалить идентичность | `idToDelete` | True/False | FS |
| `AccountsAndIdentitiesSortOrder` | `DoAccountsAndIdentitiesSortOrder` | Сохранить порядок сортировки аккаунтов/идентичностей | `Accounts[]`, `Identities[]` | Result(bool) | FS |
| `AccountsAndIdentities` | `DoAccountsAndIdentities` | Список доп. аккаунтов и идентичностей | — | `{Accounts:[{email,name}], Identities:[…]}` | FS |

Публичные не-экшены: `IdentitiesProvider()`, `GetAccounts()`, `SetAccounts()`, `getAccountData()`, `GetIdentities()`, `GetIdentityByID()`.

## Actions/Admin.php (trait `Admin`) — 0 экшенов

Только хелпер `IsAdminLoggined(bool $bThrowExceptionOnFalse)` — проверка админ-сессии (cookie админ-токена).

## Actions/AdminDomains.php (trait `AdminDomains`) — 9 экшенов (админ)

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `AdminDomainLoad` | `DoAdminDomainLoad` | Загрузить конфигурацию домена | `name` | JSON домена / False | FS (domains/*.ini) |
| `AdminDomainList` | `DoAdminDomainList` | Список доменов | `includeAliases` (default 1) | список | FS |
| `AdminDomainDelete` | `DoAdminDomainDelete` | Удалить домен | `name` | Result(bool) | FS |
| `AdminDomainDisable` | `DoAdminDomainDisable` | Вкл/выкл домен | `name`, `disabled` | Result(bool) | FS |
| `AdminDomainSave` | `DoAdminDomainSave` | Сохранить домен (вся форма: IMAP/SMTP/Sieve/whitelist и т.д. — `DomainProvider::LoadOrCreateNewFromAction`) | `Name` + поля конфигурации домена | Result(bool) | FS |
| `AdminDomainAliasSave` | `DoAdminDomainAliasSave` | Сохранить алиас домена | `name`, `alias` | Result(bool) | FS |
| `AdminDomainMatch` | `DoAdminDomainMatch` | Подбор домена/логина по имени пользователя (`resolveLoginCredentials`) | `username` | `{email, login, name, whitelist}` | FS |
| `AdminDomainAutoconfig` | `DoAdminDomainAutoconfig` | Автообнаружение настроек домена (autodiscover/MX) | `domain` | `{email, config}` | HTTP (autodiscover), DNS |
| `AdminDomainTest` | `DoAdminDomainTest` | Тест подключения домена | конфигурация домена + `auth` | `{imap, smtp, sieve}` результаты | IMAP, SMTP, Sieve |

## Actions/AdminExtensions.php (trait `AdminExtensions`) — 6 экшенов (админ)

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `AdminPackagesList` | `DoAdminPackagesList` | Список пакетов репозитория (плагины/темы) | — | список пакетов | HTTP (repository), FS |
| `AdminPackageDelete` | `DoAdminPackageDelete` | Удалить установленный пакет | `id` | Result(bool) | FS |
| `AdminPackageInstall` | `DoAdminPackageInstall` | Установить пакет из репозитория | `type` (`plugin`/`theme`/`admin`), `id`, `file` | True или `{Reload:true}` | HTTP (скачивание), FS (распаковка) |
| `AdminPluginDisable` | `DoAdminPluginDisable` | Вкл/выкл плагин | `id`, `disabled` | True/False | FS |
| `AdminPluginLoad` | `DoAdminPluginLoad` | Загрузить плагин с его настройками | `id` | JSON плагина | FS |
| `AdminPluginSettingsUpdate` | `DoAdminPluginSettingsUpdate` | Сохранить настройки плагина | `id`, `settings` | True | FS |

## Actions/Attachments.php (trait `Attachments`) — 1 экшен

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `AttachmentsActions` | `DoAttachmentsActions` | Пакетные операции с вложениями: `target=zip` — упаковка выбранных вложений в архив (требует `Capa::ATTACHMENTS_ACTIONS` + активный FilesProvider) | `target`, `folder`, `filename`, `hashes[]` (rawKey вложений) | `{hash, …}` для скачивания архива / False | IMAP (чтение MIME), FS (ZipArchive, FilesProvider) |

## Actions/Contacts.php (trait `Contacts`) — 6 экшенов + 2 raw + 1 upload

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `SaveContactsSyncData` | `DoSaveContactsSyncData` | Сохранить параметры синхронизации CardDAV | `Mode`, `Url`, `User`, `Password` (`'********'` = не менять) | True/False | FS (storage), (DAV при сохранении) |
| `TestContactsSyncData` | `DoTestContactsSyncData` | Проверить подключение CardDAV | `Url`, `User`, `Password` | True | DAV (HTTP) |
| `ContactsSync` | `DoContactsSync` | Запустить синхронизацию адресной книги (потоковый прогресс-JSON) | — | True (поток `Stream::JSON`) | DAV (HTTP), SQL/FS |
| `Contacts` | `DoContacts` | Список контактов | `Limit`, `Offset`, `Search` | список контактов | SQL (PDO) / DAV |
| `ContactsDelete` | `DoContactsDelete` | Удалить контакты | `uids[]` | Result(bool) | SQL / DAV |
| `ContactSave` | `DoContactSave` | Создать/обновить контакт | `jCard`, `uid` | сохранённый контакт | SQL / DAV |

Raw-эндпоинты: `?/raw/ContactsVcf` → `RawContactsVcf()` (экспорт vCard, `text/x-vcard`), `?/raw/ContactsCsv` → `RawContactsCsv()` (CSV). Upload: `?/uploadcontacts` → `UploadContacts($aFile,$iError)` (импорт .vcf/.csv). Не-экшены: `AddressBookProvider()`, `setContactsSyncData()`.

## Actions/Filters.php (trait `Filters`) — 4 экшена

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `Filters` | `DoFilters` | Загрузить Sieve-скрипты (список + активный) | — | `{scripts, active}` / False (нет `Capa::SIEVE`) | Sieve |
| `FiltersScriptSave` | `DoFiltersScriptSave` | Сохранить скрипт | `name`, `body`, `active` | Result(bool) | Sieve |
| `FiltersScriptActivate` | `DoFiltersScriptActivate` | Активировать скрипт | `name` | Result(bool) | Sieve |
| `FiltersScriptDelete` | `DoFiltersScriptDelete` | Удалить скрипт | `name` | Result(bool) | Sieve |

## Actions/Folders.php (trait `Folders`) — 16 экшенов

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `Folders` | `DoFolders` | Дерево папок с статусами | — | дерево папок | IMAP (LIST/STATUS) |
| `FolderCreate` | `DoFolderCreate` | Создать папку | `parent`, `folder`, `subscribe` | дерево/False | IMAP CREATE |
| `FolderSetMetadata` | `DoFolderSetMetadata` | IMAP METADATA (аннотация/цвет/Kolab) | `folder`, `key`, `value` | True | IMAP METADATA |
| `FolderSettings` | `DoFolderSettings` | Настройки папки (подписка, чекбокс, Kolab-тип) | `folder`, `checkable`, `subscribe`, `kolab` | True | IMAP, FS (settings) |
| `FolderSubscribe` | `DoFolderSubscribe` | Подписка/отписка | `folder`, `subscribe` | True | IMAP SUBSCRIBE |
| `FolderCheckable` | `DoFolderCheckable` | Флаг «чекбокс» у папки (локально) | `folder`, `checkable` | True | FS (settings) |
| `FolderRename` | `DoFolderRename` | Переименовать папку | `oldName`, `newName`, `subscribe`, `checkable`, `kolab` | True | IMAP RENAME |
| `FolderDelete` | `DoFolderDelete` | Удалить папку | `folder` | True | IMAP DELETE |
| `FolderClear` | `DoFolderClear` | Очистить папку (пометить deleted + expunge) | `folder` | True | IMAP STORE/EXPUNGE |
| `FolderInformation` | `DoFolderInformation` | Статус папки (unseen/total/uidnext/flags) | `folder`, `uidNext`, `flagsUids` | `{Unseen, Total, …}` | IMAP STATUS |
| `FolderInformationMultiply` | `DoFolderInformationMultiply` | Статусы нескольких папок | `folders[]` | map статусов | IMAP STATUS |
| `SystemFoldersUpdate` | `DoSystemFoldersUpdate` | Назначить системные папки | `sent`, `drafts`, `junk`, `trash`, `archive` | Result(bool) | FS (settings) |
| `FolderACL` | `DoFolderACL` | Список ACL папки | `folder` | список ACL | IMAP ACL |
| `FolderSetACL` | `DoFolderSetACL` | Выдать ACL | `folder`, `identifier`, `rights` | True | IMAP ACL |
| `FolderDeleteACL` | `DoFolderDeleteACL` | Отозвать ACL | `folder`, `identifier` | True | IMAP ACL |
| `FolderAppend` | `DoFolderAppend` | APPEND .eml-файла в папку (labs `allow_message_append`) | `folder`; файл `$_FILES['appendFile']` | True/False(999) | IMAP APPEND, FS (upload) |

## Actions/Localization.php (trait `Localization`) — 0 экшенов

Только хелперы: `GetLanguage()`, `ValidateLanguage()`, `detectClientLanguage()`, `StaticI18N()`, `compileLanguage()` (сборка i18n для index, читает FS-ловали).

## Actions/Messages.php (trait `Messages`) — 14 экшенов

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `MessageList` | `DoMessageList` | Список писем папки (страницы, сортировка, поиск, треды) | `folder`, `offset`, `limit`, `sort`, `search`, `useThreads`, `threadUid`, `threadAlgorithm`, `uidNext`, `RawKey` | `{messages, UIDs, UidNext, …}` | IMAP (SEARCH/SORT/THREAD/FETCH) |
| `Message` | `DoMessage` | Получить письмо (разобранный MIME) | `RawKey` или `folder`+`uid` | JSON письма | IMAP FETCH |
| `SaveMessage` | `DoSaveMessage` | Сохранить черновик | `saveFolder`, `draftInfo` + все compose-параметры `buildMessage` (см. ниже) | `{uid, …}` | IMAP APPEND |
| `SendMessage` | `DoSendMessage` | Отправить письмо | compose-параметры + `saveFolder`, `draftInfo[3]`, `dsn`, `requireTLS` | True | SMTP (MAIL/RCPT/DATA), IMAP (сохранение в Sent) |
| `SendReadReceiptMessage` | `DoSendReadReceiptMessage` | Отправить MDN (подтверждение прочтения) | `messageFolder`, `messageUid` | True | IMAP (чтение), SMTP |
| `MessageSetSeen` | `DoMessageSetSeen` | Флаг \Seen | `folder`, `uids`, `setAction` | True | IMAP STORE |
| `MessageSetSeenToAll` | `DoMessageSetSeenToAll` | \Seen для всех/тредов (`1:*` при пустом `threadUids`) | `folder`, `threadUids`, `setAction` | True | IMAP STORE |
| `MessageSetFlagged` | `DoMessageSetFlagged` | Флаг \Flagged | `folder`, `uids`, `setAction` | True | IMAP STORE |
| `MessageSetDeleted` | `DoMessageSetDeleted` | Флаг \Deleted | `folder`, `uids`, `setAction` | True | IMAP STORE |
| `MessageSetKeyword` | `DoMessageSetKeyword` | Произвольный keyword-флаг | `folder`, `uids`, `keyword`, `setAction` | True | IMAP STORE |
| `MessageDelete` | `DoMessageDelete` | Удалить письма (+expunge) | `folder`, `uids` | `{uidNext, …}` | IMAP STORE/EXPUNGE |
| `MessageMove` | `DoMessageMove` | Переместить письма (MOVE или COPY+DELETE; «обучение» при переносе в Junk) | `fromFolder`, `toFolder`, `uids`, `markAsRead`, `learning` | `{uidNext, …}` | IMAP MOVE/COPY |
| `MessageCopy` | `DoMessageCopy` | Копировать письма | `fromFolder`, `toFolder`, `uids` | `{uidNext, …}` | IMAP COPY |
| `MessageUploadAttachments` | `DoMessageUploadAttachments` | Скопировать вложения из писем во временное хранилище (для compose) | `attachments[]` (rawKey `folder/uid/mimeIndex`) | `{attachments:[{hash,…}]}` | IMAP FETCH, FS (FilesProvider) |

**Compose-параметры `buildMessage()`** (общие для `SaveMessage`/`SendMessage`): `from`, `to`, `cc`, `bcc`, `replyTo`, `subject`, `plain`, `html`, `attachments[]`, `inReplyTo`, `references`, `boundary`, `identityID`, `signed`, `sign`, `signFingerprint`, `signPrivateKey`, `signPassphrase`, `signCertificate`, `signCertificateChain`, `attachCertificate`, `attachPublicKey`, `publicKey`, `autocrypt`, `encrypted`, `encryptFingerprints`, `encryptCertificates`, `pgpSignature`, `linkedData`, `readReceiptRequest`, `markAsImportant`.

## Actions/Pgp.php (trait `Pgp`) — 13 экшенов

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `GetPGPKeys` | `DoGetPGPKeys` | Список сохранённых PGP-ключей (backup-хранилище) | — | список ключей | FS (storage) |
| `PgpSearchKey` | `DoPgpSearchKey` | Поиск ключей на ключевых серверах | `query` | список ключей / False | HTTP (HKP keyservers) |
| `GnupgDecrypt` | `DoGnupgDecrypt` | Расшифровать PGP-часть письма через GnuPG | `folder`, `uid`, `partId`, `keyId`, `passphrase`, `data` | расшифрованный текст / False | IMAP, GnuPG, FS |
| `GnupgGetKeys` | `DoGnupgGetKeys` | Список ключей в keyring GnuPG | — | список | GnuPG |
| `GnupgExportKey` | `DoGnupgExportKey` | Экспортировать ключ GnuPG | `keyId`, `isPrivate`, `passphrase` | ASCII-armored ключ | GnuPG |
| `GnupgGenerateKey` | `DoGnupgGenerateKey` | Сгенерировать пару ключей | `name`, `email`, `passphrase` | ключи | GnuPG |
| `GnupgDeleteKey` | `DoGnupgDeleteKey` | Удалить ключ GnuPG | `keyId`, `isPrivate` | Result(bool) | GnuPG |
| `PgpImportKey` | `DoPgpImportKey` | Импортировать ключ (в хранилище и/или GnuPG) | `key`, `keyId`, `email`, `gnuPG`, `backup` | Result | FS, GnuPG |
| `GetStoredPGPKeys` | `DoGetStoredPGPKeys` | Ключи из резервного хранилища (`Backup::getKeys`) | — | `{public[], private[]}` | FS (storage) |
| `PgpStoreKeyPair` | `DoPgpStoreKeyPair` | Сохранить пару ключей OpenPGP | `publicKey`, `privateKey`, `revocationCertificate`, `onServer`, `inGnuPG` | Result | FS, GnuPG |
| `StorePGPKey` | `DoStorePGPKey` | Сохранить один PGP-ключ | `key`, `keyId` | Result | FS |
| `DeletePGPKey` | `DoDeletePGPKey` | Удалить PGP-ключ из хранилища | `keyId`, `key` | Result | FS |
| `PgpVerifyMessage` | `DoPgpVerifyMessage` | Проверить PGP-подпись письма | `folder`, `uid`, `bodyPart`, `sigPart`, `partId`, `sigPartId`, `micAlg`, `tryGnuPG` | результат проверки | IMAP, GnuPG/OpenPGP |

Не-экшен: `GnuPG()` — ленивый конструктор обёртки gnupg.

## Actions/Raw.php (trait `Raw`) — 0 JSON-экшенов, 5 raw-эндпоинтов

Вызов: `GET ?/raw/<Action>/<RawKey>` (параметры `RawKey`, `Params`=сегменты пути).

| URL | Метод | Назначение | Протоколы |
|---|---|---|---|
| `?/raw/View/<RawKey>` | `RawView` | Отдать вложение/часть письма inline (по content-type) | IMAP FETCH, FS (FilesProvider) |
| `?/raw/Download/<RawKey>` | `RawDownload` | То же с `Content-Disposition: attachment` | IMAP, FS |
| `?/raw/ViewAsPlain/<RawKey>` | `RawViewAsPlain` | Часть письма как `text/plain` | IMAP |
| `?/raw/ViewThumbnail/<RawKey>` | `RawViewThumbnail` | Превью изображения вложения | IMAP, FS, генерация превью |
| `?/raw/UserBackground/<RawKey>` | `RawUserBackground` | Фоновое изображение пользователя | FS (storage) |

## Actions/Response.php (trait `Response`) — 0 экшенов

Формирование ответов: `DefaultResponse($mResult, $aAdditionalParams)`, `TrueResponse()`, `FalseResponse($iErrorCode, $sErrorMessage, …)`, `ExceptionResponse($oException)`. Формат: `{"Result":…, "ErrorCode":…, "Error":…, "Action":…, "epoch":…}`.

## Actions/SMime.php (trait `SMime`) — 8 экшенов

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `GetSMimeCertificate` | `DoGetSMimeCertificate` | (заглушка) сертификат по identity | — | пустой набор | — |
| `SMimeGetCertificates` | `DoSMimeGetCertificates` | Список сохранённых S/MIME-сертификатов | — | список | FS (storage) |
| `SMimeCreateCertificate` | `DoSMimeCreateCertificate` | Сгенерировать самоподписанный сертификат+ключ | `name`, `email`, `passphrase`, `privateKey` | PEM-пара | FS (openssl) |
| `SMimeExportPrivateKey` | `DoSMimeExportPrivateKey` | Перешифровать/экспортировать приватный ключ | `privateKey`, `oldPassphrase`, `newPassphrase` | PEM | openssl |
| `SMimeDecryptMessage` | `DoSMimeDecryptMessage` | Расшифровать S/MIME-письмо | `folder`, `uid`, `certificate`, `privateKey`, `passphrase` | расшифрованное | IMAP, openssl |
| `SMimeVerifyMessage` | `DoSMimeVerifyMessage` | Проверить S/MIME-подпись | `folder`, `uid`, `bodyPart`, `sigPart`, `detached`, `micAlg` | результат проверки | IMAP, openssl |
| `SMimeImportCertificate` | `DoSMimeImportCertificate` | Импортировать сертификат из PEM | `pem` | Result | FS |
| `SMimeImportCertificatesFromMessage` | `DoSMimeImportCertificatesFromMessage` | Извлечь сертификаты отправителей из письма | `folder`, `uid`, `sigPart` | список | IMAP, FS |

Не-экшен: `SMIME()` — конструктор хранилища сертификатов (FS).

## Actions/Themes.php (trait `Themes`) — 0 JSON-экшенов

Хелперы: `GetTheme()`, `GetThemes()`, `ValidateTheme()`, `compileCss()` (сборка CSS темы, FS/lessphp). Upload-эндпоинт: `?/uploadbackground` → `UploadBackground($aFile,$iError)` — загрузка фона пользователя (FS, `Capa::USER_BACKGROUND`).

## Actions/User.php (trait `User`) — 7 экшенов

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `Login` | `DoLogin` | Логин (`LoginProcess` → IMAP CONNECT), выдача токенов | `Email`, `Password`, `signMe`, `language` | данные аккаунта + `auth` | IMAP (+SMTP-проверка), cookies |
| `Logout` | `DoLogout` | Выход, сброс cookies | — | True | IMAP LOGOUT, cookies |
| `AppDelayStart` | `DoAppDelayStart` | Отложенные фоновые задачи после старта (таймеры кеша, GC) | — | True | FS (storage/cache) |
| `SettingsUpdate` | `DoSettingsUpdate` | Обновить пользовательские настройки (белый список ключей через `setSettingsFromParams`) | `language`, `hourCycle`, `Theme`, `fontSansSerif/Serif/Mono`, `MessagesPerPage`, `Layout`, `EditorName`, `ViewMode`, `Timezone`, `PreviewPane`, `ListMode`, `SignMe`, `CachePgpKeys`, `AutoRefresh`, `LoginDisplay` и др. | обновлённые настройки | FS (settings) |
| `Quota` | `DoQuota` | QUOTA ROOT | — | `[quotaRoot, used, …]` | IMAP QUOTA |
| `Suggestions` | `DoSuggestions` | Автоподбор адресов | `Query` | список адресов | SQL (PDO)/DAV/локально |
| `ClearUserBackground` | `DoClearUserBackground` | Удалить фон пользователя | — | Result / False (нет `Capa::USER_BACKGROUND`) | FS (storage) |

Не-экшен: `SuggestionsProvider()`.

## Actions/UserAuth.php (trait `UserAuth`) — 1 экшен

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `ResealCryptKey` | `DoResealCryptKey` | Перепечатать (reseal) криптоключ аккаунта новой passphrase | `passphrase` | Result(bool) | FS (storage), crypto |

Публичные не-экшены (используются другими экшенами и `Service.php`): `LoginProcess()`, `switchAccount()`, `getAccountFromToken()`, `getMainAccountFromToken()`, `SetMainAuthAccount()`, `SetAuthToken()`, `SetAdditionalAuthToken()`, `SetSignMeToken()`, `GetAccountFromSignMeToken()`, `Logout()`.

## RainLoop/Actions.php (class `Actions`) — 2 экшена

| Action | Метод | Назначение | Параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `Ping` | `DoPing` | Проверка живости | — | `'Pong'` | — |
| `Version` | `DoVersion` | Сверка версии клиента с серверной | `version` | bool | — |

Плюс upload-эндпоинт `?/upload` → `Upload($aFile,$iError)` — загрузка вложения при compose в FilesProvider (FS), и `AppData()` — bootstrap-данные приложения для `?/appdata`/`?/adminappdata` (конфиг, capabilities, папки, настройки; FS/IMAP).

## RainLoop/ActionsAdmin.php (class `ActionsAdmin`) — 12 экшенов (админ)

| Action | Метод | Назначение | Ключевые параметры | Возвращает | Протоколы |
|---|---|---|---|---|---|
| `AdminLogin` | `DoAdminLogin` | Логин админ-панели (пароль + TOTP) | `Login`, `Password`, `TOTP` | `{token}` | FS (config), cookies |
| `AdminLogout` | `DoAdminLogout` | Выход админа | — | True | cookies |
| `AdminSettingsGet` | `DoAdminSettingsGet` | Полный конфиг (jsonSerialize + справочники) | — | конфиг | FS |
| `AdminSettingsSet` | `DoAdminSettingsSet` | Пакетная установка значений | `config: {section: {key: value}}` | Result(bool) | FS (config.ini) |
| `AdminSettingsUpdate` | `DoAdminSettingsUpdate` | Обновление настроек по одному полю (`setConfigFromParams`) | `language`, `theme`, `webmail/*`, `security/*`, `ldap/*`, `contacts/*`, `captcha/*` и мн. др. | конфиг | FS |
| `AdminPasswordUpdate` | `DoAdminPasswordUpdate` | Смена пароля админа | `Login`, `Password`, `newPassword` | Result(bool) | FS (`admin_password.txt`/config) |
| `AdminContactsTest` | `DoAdminContactsTest` | Тест PDO-подключения адресной книги | `PdoDsn`, `PdoUser`, `PdoPassword`, `PdoType`, `MySQLSSLCA`, `MySQLSSLVerify`, `MySQLSSLCiphers` | Result | SQL (PDO) |
| `AdminBackup` | `DoAdminBackup` | Скачать бэкап данных (tar.gz, `SnappyMail\Upgrade::backup`) | — | поток gzip | FS |
| `AdminClearCache` | `DoAdminClearCache` | Очистить кеш | — | True | FS |
| `AdminInfo` | `DoAdminInfo` | Сводка о системе + проверка новой версии ядра | — | info | FS, HTTP (repository) |
| `AdminUpgradeCore` | `DoAdminUpgradeCore` | Самообновление ядра | — | Result | HTTP (загрузка), FS |
| `AdminQRCode` | `DoAdminQRCode` | QR-код для настройки TOTP | `username`, `TOTP` | SVG-строка | — |

## app/libraries/snappymail/attachmentsaction.php — 0 экшенов

Класс `SnappyMail\AttachmentsAction` — plain data-объект (публичные поля `account`, `action`, `items`, `filesProvider`, `result`) для плагинов, расширяющих `AttachmentsActions`. Экшенов не содержит.

## Замечания для портирования на Go

- Имена Action регистрозависимы при резолве `method_exists('Do'.$Action)`; параметры в `GetActionParam` — с сохранением регистра (`Email` vs `email` — разные ключи в разных экшенах, исторически несогласованно).
- `AccountImport`, `ContactsSync` используют потоковый ответ (`SnappyMail\HTTP\Stream::JSON`) до возврата JSON-результата.
- `FolderAppend` читает `$_FILES` внутри JSON-экшена (гибрид JSON/multipart).
- `AdminBackup` — JSON-роутинг, но пишет бинарный поток и не возвращает массив.
- Гейтинг возможностей через `Capa` (`ADDITIONAL_ACCOUNTS`, `SIEVE`, `ATTACHMENTS_ACTIONS`, `USER_BACKGROUND`, `THEMES`) — зависит от конфига и домена.
