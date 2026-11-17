# Фаза 0 — точные контракты запросов/ответов (SnappyMail 3.0.1)

Источник: `snappymail/v/3.0.1` (PHP). Имена полей — регистр-в-регистр из PHP/JS.

---

## 0. Общие механизмы (нужны для всех пунктов)

### 0.1 Маршрутизация

Всё идёт через `index.php`; маршрут берётся из QUERY_STRING: `?/Segment/arg1/arg2/...`
вызывает `ServiceActions::Service<Segment>()`. Доп. сегменты могут приходить как
`&q[]=`-параметры (склеиваются в путь). Практически используются:

| URL (относительно base) | Обработчик | Назначение |
|---|---|---|
| `/` (пустой query) | inline в `Service::RunResult()` | HTML-страница |
| `?/AppData/0/<rand>/` | `ServiceAppData` | AppData (GET) |
| `?/Lang/0/App/<lang>/<ver>/` | `ServiceLang` | JS-файл локализации |
| `?/Json/&q[]=/0/` | `ServiceJson` | все Action=... (POST и GET-варианты) |
| `?/Raw/&q[]=/0/<RawAction>/&q[]=/<RawKey>` | `ServiceRaw` | вложения/сырые части |
| `?/Upload/&q[]=/0/` | `ServiceUpload` | multipart-загрузка |
| `?/ProxyExternal/<b64url>` | `ServiceProxyExternal` | прокси внешних картинок |
| `?/Css/...`, `?/Plugins/...` | `ServiceCss`, `ServicePlugins` | тема, JS плагинов |

GET-вариант Json: `?/Json/&q[]=/0/MessageList/&q[]=/<b64>` разбирается в
`aPaths=['Json','0','MessageList','<b64>']`; при GET без POST-тела действие берётся
из `aPaths[2]`, а `RawKey = aPaths[3]` (передаётся в `SetActionParams`).

### 0.2 Конверт JSON-ответа (`ServiceJson` + `Actions\Response`)

УСПОКОЙТЕСЬ: в 3.0.1 НЕТ полей `ErrorCode`/`Error` (это был старый RainLoop). Реально:

```json
{ "Action": "Login", "Result": ..., "epoch": 1731744000 }
```

- `Action` (string) — имя действия (или `"Unknown"`).
- `Result` (any) — результат; при ошибке всегда `false`.
- `epoch` (int, unix-секунды) — добавляется всегда к массивному ответу; фронт по нему
  определяет «закэшированный» ответ (`epoch < start-60s`).
- При ошибке дополнительно (из `ExceptionResponse`):
  - `code` (int) — код из `RainLoop\Notifications` (см. §11),
  - `message` (string) — текст исключения,
  - `messageAdditional` (string) — доп. текст (напр. IMAP ALERT),
  - `ExceptionCode` (int) — код внутреннего исключения (обычно 0).
- При `Result:false` без исключения (`FalseResponse`): `code:0, message:""` (+`messageAdditional` у `FalseResponse`).
- Content-Type: `application/json; charset=utf-8`.

ВАЖНО: `?/AppData` и `?/Lang` идут МИМО `ServiceJson` — у них нет конверта
`{Action,Result,epoch}` (AppData отдаёт объект напрямую, Lang — JS).

### 0.3 CSRF / X-SM-Token

`ServiceJson` для всех действий кроме `Logout` требует токен:
- заголовок `X-SM-Token: <token>` (фронт шлёт всегда, `rl.fetch` берёт из
  `RL_APP_DATA.System.token`), либо, если заголовка нет, поле `XToken` в POST/GET.
- Неправильный → `code:101 (InvalidToken), messageAdditional:"HTTP Token mismatch"|"XToken mismatch"`.

Значение токена = `Utils::GetConnectionToken()`:
- залогинен main-аккаунт: `'1-' . sha1(APP_SALT . accountHash)`;
- additional-аккаунт: `'2-' . sha1(APP_SALT . accountHash)`;
- гость: cookie `smtoken` (30 дней, генерируется `Sha1Rand(APP_SALT)`) →
  `'0-' . sha1('Connection' . APP_SALT . smtoken . 'Token' . APP_SALT)`.

Т.о. токен МЕНЯЕТСЯ после логина; фронт обновляет его из `Result.System.token`
ответа Login/AppData.

### 0.4 Cookies (все: path=/, httponly=true, secure=если HTTPS, samesite=Strict по умолчанию)

| Имя | Кто ставит | Содержимое |
|---|---|---|
| `smctoken` | **JS boot.js** (httponly=false!) | 16 случайных байт, base64 (из localStorage или сгенерирован); дублируется в localStorage |
| `smsession` | PHP (`Utils::GetSessionToken`) | случайный sha1-рандом; серверный ключ сессии = `sha1('Session'+APP_SALT+smsession+'Token'+APP_SALT)` |
| `smaccount` | PHP (`SetAuthToken`) | `urlsafe_b64( Crypt::EncryptToJSON(account) )`, ключ — из `smctoken` (см. §4.3) |
| `smadditional` | PHP | то же для AdditionalAccount (опц.) |
| `smremember` | PHP (`SetSignMeToken`) | `Crypt::EncryptUrlSafe({e,u,c,d}, 'signme')`, 30 дней |
| `smtoken` | PHP (гость) | рандом, база CSRF-токена гостя |

Серверная проверка сессии (`getMainAccountFromToken`): расшифровать `smaccount` →
восстановить MainAccount → проверить, что на storage есть файл
`SESSION/<sha1(smsession...)>` со значением `'true'`; нет → `code:101 "Session gone"`
и очистка cookies.

---

## 1. GET начальной страницы

`Service::RunResult()` рендерит `app/templates/Index.html` подстановкой
`str_replace` плейсхолдеров `{{...}}` (кэшируется по sha1 параметров):

| Плейсхолдер | Значение |
|---|---|
| `{{BaseAppThemeName}}` | имя темы (string, напр. `"Default"`) |
| `{{BaseAppFaviconPngLinkTag}}` | `<link type="image/png" rel="shortcut icon" href="...">` или `` |
| `{{BaseAppFaviconTouchLinkTag}}` | `<link ... rel="apple-touch-icon" ...>` или `` |
| `{{BaseAppManifestLink}}` | URL `static/manifest.json` |
| `{{BaseFavIconSvg}}` | URL `static/favicon.svg` или `` |
| `{{LoadingDescriptionEsc}}` | htmlspecialchars(loading_description) |
| `{{BaseAppAdmin}}` | `1`/`0` |
| `{{BaseAppBootCss}}` | инлайн CSS boot (содержимое `static/css/boot.min.css`) |
| `{{BaseAppBootScript}}` | инлайн JS boot (содержимое `static/js/min/boot.min.js`) |
| `{{BaseAppMainCssLink}}` | URL `static/css/app.min.css` |
| `{{BaseAppMainCssSri}}` | ` integrity="sha384-..."` или `` |
| `{{BaseAppThemeCss}}` | скомпилированный CSS темы (минифицированный) |
| `{{BaseLanguage}}` | JS-код локализации (см. §2 формат, `rl.I18N=...`) |
| `{{BaseTemplates}}` | все HTML-шаблоны `<template id="...">...</template>` |
| `{{NO_SCRIPT_DESC}}`, `{{NO_COOKIE_TITLE}}`, `{{NO_COOKIE_DESC}}`, `{{BAD_BROWSER_TITLE}}`, `{{BAD_BROWSER_DESC}}` | статичные i18n-строки (`app/localization/<lang>/static.json`) |

После подстановки: `samesite=strict` → настроенный SameSite (+`;secure`), `nonce=""` →
сгенерированный UUID (CSP). Ответ `text/html`, ServerNoCache.

**Порядок boot.js** (инлайн в `<body>`):
1. Обеспечить `smctoken`: cookie → localStorage → сгенерировать
   `encodeURIComponent(btoa(16 random bytes))`; записать в localStorage и cookie
   (`path=/;samesite=strict`, НЕ httponly).
2. `GET ?/AppData/0/<Math.random()>/"` (cache-buster) → `RL_APP_DATA`.
3. Загрузить скрипты: `StaticLibsJs` (libs.min.js) → `app.min.js` →
   `?/Plugins/0/User/<etag>/` (если `PluginsLink` непустой).
4. `rl.app.bootstart()` → `AppUser.start()`: если `Auth` — POST `Folders` и запуск
   UI; иначе экран логина.

Языка отдельным запросом на старте НЕТ — он уже встроен в HTML (`{{BaseLanguage}}`).
`?/Lang/...` фронт дёргает только при смене языка в настройках.

---

## 2. `?/Lang/0/App/<lang>/<version>/`

- Метод GET, ответ `Content-Type: application/javascript`.
- Тело — JS на из:

```js
document.documentElement.lang = 'ru';
rl.I18N={...};
rl.relativeTime = {...};
```

`rl.I18N` = merge (array_replace_recursive):
1. `app/localization/langs.json`:

| Ключ | Тип | Пример |
|---|---|---|
| `LANGS_NAMES` | object `<langCode>: string` | `"ru": "Русский"` (только доступные языки) |
| `LANGS_NAMES_EN` | object `<langCode>: string` | `"ru": "Russian"` |

2. `app/localization/<lang>/user.json` с цепочкой фолбэков `en` → `<lang>` → `<lang-REGION>`
   (`L10n::load`). Верхнеуровневые секции (значения — плоские object KEY→string):
   `LANG_DIR` (`"ltr"`/`"rtl"`), `GLOBAL`, `LOGIN`, `TOP_TOOLBAR`, `SEARCH`,
   `FOLDER_LIST`, `IMAP`, `MESSAGE_LIST`, `MESSAGE`, `MESSAGE_TAGS`, `READ_RECEIPT`,
   `SUGGESTIONS`, `CONTACTS`, `COMPOSE`, `POPUPS_ASK`, `POPUPS_LANGUAGES`,
   `POPUPS_ADD_ACCOUNT`, `POPUPS_IDENTITY`, `POPUPS_CREATE_FOLDER`,
   `POPUPS_CLEAR_FOLDER`, `CRYPTO`, `OPENPGP`, `SMIME`, `POPUPS_FILTER`,
   `POPUPS_SIEVE_SCRIPT`, `POPUPS_SYSTEM_FOLDERS`, `TITLES`, `UPLOAD`, `EDITOR`,
   `SETTINGS_*`, `SHORTCUTS_HELP`, `NOTIFICATIONS` (последняя — сообщения для кодов
   ошибок, ключ = имя константы: `AuthError`, `InvalidToken`, ...).
3. Языки плагинов (`Plugins()->ReadLang`).

`rl.relativeTime` — содержимое `app/localization/<lang>/relativetimeformat.js`:
объект `{ long: { year: { past: {one, other}, future: {one, other} }, month: ..., week/day/hour/minute/second }, plural: <функция Plural-Rules, напр. n===1?5:2> }`
(это JS-литерал, не чистый JSON — в `rl.relativeTime` входит функция).

---

## 3. `?/AppData/0/<rand>/` (GET)

Ответ — объект AppData НАПРЯМУЮ (без `{Result:...}`). Контент `application/json`, no-cache.

### 3.1 Незалогиненный

| Поле | Тип | Пример / источник |
|---|---|---|
| `Auth` | bool | `false` |
| `title` | string | `"SnappyMail Webmail"` (config webmail.title) |
| `loadingDescription` | string | `"SnappyMail"` |
| `Plugins` | array | `[]` (плагины) |
| `System` | object | см. 3.3 (базовый набор) |
| `allowLanguagesOnLogin` | bool | config login.allow_languages_on_login |
| `DevEmail` | string | `""` (кроме dev-режима) |
| `DevPassword` | string | `""` |
| `signMe` | int | 0=DefaultOff, 1=DefaultOn, 2=Unused |
| `Theme` | string | имя темы |
| `language` | string | `"en"` |
| `clientLanguage` | string | из Accept-Language |
| `PluginsLink` | string | `"Plugins/0/User/<md5etag>/"` или `""` |
| `StaticLibsJs` | string | URL `static/js/min/libs.min.js` |
| `StaticLibsJsSri` | string | `"sha384-..."` или `""` |
| `StaticAppJsSri` | string | то же для app.min.js |

### 3.2 Залогиненный (`Auth:true`)

Всё из 3.1 кроме Dev*/signMe, ПЛЮС (всё плоским слоем верхнего уровня):

| Поле | Тип | Примечание |
|---|---|---|
| `accountSignMe` | bool | есть ли cookie `smremember` |
| `Email` | string | email аккаунта |
| `accountHash` | string | `sha1(implode(APP_SALT,[email, imapUser]))` — используется в rawKey и CSRF |
| `mainEmail` | string | email main-аккаунта (≠ Email у additional) |
| `contactsAllowed` | bool | адресная книга активна |
| `SentFolder`,`DraftsFolder`,`JunkFolder`,`TrashFolder`,`ArchiveFolder` | string | системные папки (local settings) |
| `HideUnsubscribed`,`HideDeleted`,`ShowUnreadCount`,`UnhideKolabFolders` | bool | |
| `defaultSort` | string | напр. `""`/`"DATE,DESC"` |
| `useThreads` | bool; `threadAlgorithm` string | |
| `ReplySameFolder` | bool | |
| `CheckMailInterval` | int | сек, ≥ min_refresh_interval |
| `allowSpellcheck`,`ViewHTML`,`RemoveColors`,`AllowStyles`,`ListInlineAttachments`,`CollapseBlockquotes`,`simpleAttachmentsList`,`listGrouped`,`messageNewWindow`,`markdown`,`messageReadAuto`,`SoundNotification`,`DesktopNotifications`,`UseCheckboxesInList`,`showNextMessage`,`AllowDraftAutosave`,`ContactsAutosave`,`requestReadReceipt`,`requestDsn`,`requireTLS`,`pgpSign`,`pgpEncrypt` | bool | из defaults+settings |
| `ViewImages` | string | `"ask"`\|`"always"`\|`"never"` |
| `ViewImagesWhitelist` | string | |
| `MaxBlockquotesLevel`,`minFontSize`,`MessageReadDelay`,`MsgDefaultAction`,`AutoLogout`,`keyPassForget`,`MessagesPerPage`,`Layout`,`Resizer4Width`,`Resizer5Width`,`Resizer5Height` | int | Layout: 0=no preview,1=side,2=bottom |
| `NotificationSound` | string | `"new-mail"` |
| `EditorDefaultType` | string | напр. `"Html"`/`"Plain"` |
| `editorWysiwyg` | string | `"Squire"` |
| `hourCycle` | string | `""`/`"h11"`... |
| `fontSansSerif`,`fontSerif`,`fontMono` | string | |
| `newMailSounds` | string[] | имена mp3 из static/sounds |
| `proxyExternalImages` | bool | |
| `autoVerifySignatures` | bool | |
| `allowLanguagesOnSettings` | bool | |
| `minRefreshInterval` | int | сек |
| `attachmentLimit` | int | байт |
| `phpUploadSizes` | object | `{upload_max_filesize:"20M", post_max_size:"20M"}` (PHP-специфика; в Go-порте — заглушка) |
| `ContactsSync` | object | `{Mode:int,Url:string,User:string,Password:"********"|"",Interval:int}` — только если contacts allow_sync |
| `mailToEmail` | string | только при mailto: входе |
| `userBackgroundName`,`userBackgroundHash` | string | только Capa UserBackground |
| `Capa` | object | см. 3.4 |

### 3.3 `System` (всегда)

| Поле | Тип | Пример |
|---|---|---|
| `version` | string | `"3.0.1"` |
| `token` | string | CSRF-токен (§0.3) |
| `languages` | string[] | `["en","ru",...]` |
| `webPath` | string | `"./"` (базовый URL приложения) |
| `webVersionPath` | string | `"./"` (URL версии) |

Только залогиненный, дополняется: `allowAppendMessage` bool, `folderSpecLimit` int,
`listPermanentFiltered` bool, `attachmentsActions` string[] (`["zip"]`),
`customLogoutLink` string, `themes` string[] (список имён тем).

### 3.4 `Capa` (только залогиненный)

Объект (не массив!) с bool-ключами: `AdditionalAccounts`, `AttachmentThumbnails`,
`AttachmentsActions`, `Contacts`, `DangerousActions`, `GnuPG`, `Identities`,
`OpenPGP`, `Sieve`, `Themes`, `UserBackground`, `Kolab`.

### 3.5 Без сессии

`?/AppData` без сессии возвращает HTTP 200 и `Auth:false` — НИКАКОЙ ошибки.
Ошибку `101 InvalidToken` отдают только Action-вызовы (`?/Json`), где
`getAccountFromToken()` бросает исключение. `102 AuthError` — это ошибка IMAP-логина,
не «нет сессии».

---

## 4. Action=Login

### 4.1 Запрос

`POST <base>/?/Json/&q[]=/0/` , заголовок `X-SM-Token: <гостевой токен>`,
`Content-Type: application/json`:

```json
{ "Action": "Login", "Email": "user@example.com", "Password": "secret",
  "signMe": 0, "language": "ru" }
```

Поля: `Email`, `Password` (имена из формы логина), `signMe` (0/1), `language`
(`""` если не менять). `XToken` в теле не нужен (есть заголовок). Фронт шлёт это как
JSON (FormData без файлов конвертируется в JSON в rl.fetch).

### 4.2 Ответ

`Result` = ПОЛНЫЙ AppData залогиненного (§3.2) — фронт делает `rl.setData(oData.Result)`.
Ошибки: `102` (неверный пароль; `messageAdditional` — IMAP ALERT), `104` (нет связи),
`109` DomainNotAllowed, `110` AccountNotAllowed, `903` InvalidInputArgument (нет @/пароля),
`111` CryptKeyError.

### 4.3 Cookies после успешного логина

1. `smsession` — если ещё нет (рандом).
2. `smaccount` (session-cookie, httponly):
   `urlsafe_b64( json_encode([algo, b64(nonce/iv), b64(ciphertext)]) )`, где
   plaintext = `json_encode(MainAccount::jsonSerialize())`:
   ```json
   { "email":"user@example.com", "login":"imapUser", "pass":"imapPassword",
     "name":"", "smtp": {"user":"...", "pass":"..."} }
   ```
   (пароль внутри в открытом виде — вся защита в шифре).
   Шифрование `SnappyMail\Crypt::EncryptToJSON` без явного ключа → ключ
   `sha1(smctoken + APP_VERSION + APP_SALT)` в raw binary (20 байт; для sodium
   дополняется нулями до 32 байт, для openssl используется как есть).
   Алгоритм (1-й элемент массива): `sodium` (xchacha20-poly1305, AAD=APP_SALT) если
   доступна, иначе `openssl` (cipher из config `security.encrypt_cipher`, по умолчанию
   `aes-256-cbc-hmac-sha1`, с фолбэком aes-*-cbc), иначе `xxtea`.
3. Серверный маркер сессии: файл `storage/<domain>/<local>/.sessions/<sha1('Session'+APP_SALT+smsession+'Token'+APP_SALT)>` = `"true"`.
4. Если `signMe=1`: `smremember` (30 дней) = `Crypt::EncryptUrlSafe({e:email, u:uuid, c:..., d:...}, 'signme')`; секрет восстановления хранится в storage `.sign_me/<uuid>`.
5. `smadditional` очищается.

CSRF-токен после логина = `'1-'+sha1(APP_SALT+accountHash)` — приходит в
`Result.System.token`.

### 4.4 smctoken

Ставится ФРОНТОМ (boot.js) до любых запросов: cookie + localStorage, httponly=false.
Go-бэкенд должен принимать его от клиента и использовать как ключ `smaccount`
(совместимость с существующими сессиями) — либо выработать свою схему.

---

## 5. Action=Logout

`POST ?/Json/&q[]=/0/` телом `{"Action":"Logout"}` — токен НЕ проверяется.
Ответ: `{"Action":"Logout","Result":true,"epoch":...}`.
Сервер очищает `smaccount`, `smadditional`, `smremember` (данные sign-me тоже удаляются).
Фронт затем перезагружает страницу (`rl.logoutReload`, опц. customLogoutLink).

---

## 6. Action=Folders

Запрос: `POST ?/Json/&q[]=/0/` + `X-SM-Token`, тело `{"Action":"Folders"}` (без полей).

`Result` (сборка `DoFolders`):

| Поле | Тип | Описание |
|---|---|---|
| `@Object` | string | `"Collection/FolderCollection"` |
| `@Collection` | array | плоский список папок (ниже). ДЕРЕВА НЕТ — иерархию фронт строит из `fullName`+`delimiter`. Корневого элемента нет |
| `quotaUsage` | int\|null | байты (KB*1024) или null |
| `quotaLimit` | int\|null | байты или null |
| `namespace` | string | personal prefix (`""` обычно) |
| `namespaces` | object\|null | `{"@Object":"Object/Namespaces","personal":[{"prefix":"","delimiter":"/"}],"users":[...],"shared":[...]}` |
| `capabilities` | string[] | IMAP capabilities без IMAP/AUTH/LOGIN/SASL-префиксов, напр. `["UIDPLUS","LIST-EXTENDED","ENABLE","IDLE"]` |

Элемент `@Collection` = `MailSo\Imap\Folder::jsonSerialize` (+`checkable` из Response):

| Поле | Тип | Пример |
|---|---|---|
| `@Object` | string | `"Object/Folder"` |
| `name` | string | `"Inbox"` (последний сегмент) |
| `fullName` | string | `"INBOX"` / `"Folder/Sub"` (UTF-7 на IMAP, здесь utf8) |
| `delimiter` | string | `"/"` |
| `attributes` | string[] | `["\\haschildren","\\subscribed","\\noselect","\\sent"]` (нижний регистр) |
| `metadata` | object | RFC5464, напр. `{"/specialuse":"\\Sent","/comment":"..."}` |
| `uidNext` | int\|null | |
| `totalEmails` | int\|null | STATUS MESSAGES |
| `unreadEmails` | int\|null | STATUS UNSEEN |
| `id` | string\|null | MAILBOXID (b64) |
| `size` | int\|null | STATUS SIZE |
| `role` | string\|null | `"inbox","sent","drafts","junk","trash","archive","flagged","important","all"` или null |
| `etag` | string | опц. (LIST-EXTENDED) `md5('FolderHash/...')` |
| `checkable` | bool | папка в списке «проверять почту» |

---

## 7. Action=MessageList

### 7.1 POST-вариант (обычный)

`POST ?/Json/&q[]=/0/`, тело:

```json
{ "Action":"MessageList", "folder":"INBOX", "offset":0, "limit":25,
  "uidNext":1234, "sort":"DATE,DESC", "search":"",
  "useThreads":1, "threadUid":0, "threadAlgorithm":"refs" }
```

`useThreads/threadUid/threadAlgorithm` — только при включённых тредах. `sort` — строка
IMAP-сортировки (`"DATE,DESC"`, `"ARRIVAL,ASC"`, ...). `uidNext` — из прошлого ответа
(для детекта новых писем).

### 7.2 GET-вариант (с ETag-кэшем)

Если у папки есть `etag`, фронт шлёт GET
`?/Json/&q[]=/0/MessageList/&q[]=/` + `b64url(json)`, json:
`{"hash":"<folderEtag>-<accountHash>","folder":...,"offset":...,"limit":...,"search":...,"sort":...,"uidNext":...,"useThreads":...,"threadUid":...,"threadAlgorithm":...}`
(сервер требует >6 ключей). Ответ может быть 304/закэширован (проверка по `epoch`).

### 7.3 Ответ

`Result` = `MessageCollection`:

| Поле | Тип | Описание |
|---|---|---|
| `@Object` | string | `"Collection/MessageCollection"` |
| `@Collection` | array | элементы — `Message::jsonSerialize` (см. §7.4; в списке заполнены envelope-поля) |
| `totalEmails` | int | всего писем в папке |
| `totalThreads` | int\|null | |
| `threadUid` | int | |
| `newMessages` | array | `[{folder, uid, subject, from:[Email]}]` — новые с прошлого uidNext (только INBOX) |
| `offset` | int | эхо |
| `limit` | int | эхо (min 10) |
| `search` | string | эхо |
| `sort` | string | применённая сортировка |
| `limited` | bool | список усечён оптимизацией |
| `folder` | object | `FolderInformation::jsonSerialize`: `{id, name(=fullName), uidNext, uidValidity, totalEmails?, unreadEmails?, highestModSeq?, appendLimit?, size?, etag?, permanentFlags?[]}` |

`uidValidity` присутствует в `folder` — это «UidValid?» из ТЗ.

### 7.4 Элемент сообщения (`MailSo\Mail\Message::jsonSerialize`)

| Поле | Тип | Пример |
|---|---|---|
| `@Object` | string | `"Object/Message"` |
| `folder` | string | `"INBOX"` |
| `uid` | int | `42` |
| `hash` | string | `md5(folder.uid)` — клиентский id |
| `subject` | string | |
| `encrypted` | bool | PGP/S-MIME |
| `messageId` | string | `"<...@...>"` |
| `spamScore` | int 0..100 | |
| `spamResult` | string | `"4.5 / 5"` |
| `isSpam` | bool | |
| `dateTimestamp` | int | unix UTC |
| `dateTimestampSource` | string | `"header"`\|`"internal"` |
| `from`,`replyTo`,`to`,`cc`,`bcc`,`sender`,`deliveredTo` | array\|null | элементы `{"@Object":"Object/Email","name":"Иван","email":"a@b.c","dkimStatus":"pass"\|"none"\|...}` |
| `readReceipt` | string | email запроса прочтения или `""` |
| `attachments` | array\|null | см. §8.2 |
| `spf`,`dkim`,`dmarc` | array | результаты Auth-заголовков |
| `localDelivery` | bool | |
| `flags` | string[] | нижний регистр: `["\\seen","\\flagged","\\answered","$label1"]` |
| `inReplyTo` | string | |
| `id` | string\|null | RFC8474 EMAILID |
| `size` | int | байт |
| `preview` | string\|null | RFC8970 PREVIEW |
| `headers` | object/null | заголовки (полное письмо) |
| `draftInfo` | array\|opt | `[type, uid, folder]` |
| `references` | string\|opt | |
| `html`,`plain` | string\|opt | только в полном просмотре |
| `pgpSigned`/`pgpEncrypted`/`smimeSigned`/`smimeEncrypted` | object\|opt | `{partId, sigPartId?, micAlg?, fingerprint?, success?, body?, keyIds?}` |
| `threads` | int[]\|opt | uids треда |
| `threadUnseen` | int[]\|opt | непрочитанные uids треда |

---

## 8. Action=Message

### 8.1 Запрос

GET (основной у фронта): `?/Json/&q[]=/0/Message/&q[]=/` + `b64url(json_array)`,
массив: `[folder, uid, useThreads?1:0, accountHash]`
(сервер: `decodeRawKey`, `aValues[0]`, `aValues[1]`).
POST-альтернатива: `{"Action":"Message","folder":"INBOX","uid":42}`.

### 8.2 Ответ

`Result` = полный `Message::jsonSerialize` (§7.4) + `html`/`plain`. Вложения —
элементы `attachments` (`MailSo\Mail\Attachment`):

| Поле | Тип | Пример |
|---|---|---|
| `@Object` | string | `"Object/Attachment"` |
| `folder` | string | |
| `uid` | int | |
| `mimeIndex` | string | `"1.2"` (PartID) |
| `mimeType` | string | `"application/pdf"` |
| `fileName` | string | `"doc.pdf"` (SecureFileName) |
| `estimatedSize` | int | |
| `cId` | string | `"<abc>"` или `""` |
| `contentLocation` | string | |
| `isInline` | bool | |

### 8.3 rawKey — ТОЧНЫЙ алгоритм

`Actions::encodeRawKey(aValues)`:
`aValues['accountHash'] = $oAccount->Hash();` затем
`url_safe_base64(json_encode(aValues))` (без `+/=`: `+`→`-`, `/`→`_`, `=` режется).
ШИФРОВАНИЯ НЕТ — только base64url. `decodeRawKey` — обратная операция.
`accountHash = sha1(implode(APP_SALT, [email, imapUser]))`.

Фронт строит rawKey САМ (тот же формат):
- вложение: `b64url({folder, uid, mimeIndex, mimeType, fileName, accountHash})`;
- письмо целиком (.eml): `b64url({folder, uid, mimeType:"message/rfc822", fileName:"<subject>-<hash>.eml", accountHash})`.

Сервер в `rawSmart` проверяет `aValues['accountHash'] === $oAccount->Hash()` — это и
есть «авторизация» ссылки. Ключевые поля rawKey для Raw-действий: `folder`, `uid`,
`mimeIndex`, `mimeType`, `fileName`, `fileHash` (для временных файлов upload'а),
`accountHash`.

---

## 9. Флаги сообщений

Действия `MessageSetSeen`, `MessageSetFlagged`, `MessageSetDeleted`,
`MessageSetKeyword` — POST `?/Json/&q[]=/0/`:

```json
{ "Action":"MessageSetSeen", "folder":"INBOX", "uids":"41,42", "setAction":1 }
```

- `uids` — строка через запятую (IMAP sequence).
- `setAction`: **1 = выставить флаг, 0 (или нет) = снять** (`!empty(setAction)` → add).
  Значений 2 нет. (Перечисление `MessageSetAction` 0..5 в app.js — чисто UI-уровень:
  SetSeen:0, UnsetSeen:1, SetFlag:2, UnsetFlag:3, SetDeleted:4, UnsetDeleted:5; на
  провод уходит пара (действие, setAction 0/1).)
- `MessageSetKeyword` дополнительно `keyword:"$label1"`.
- `MessageSetSeenToAll`: `{folder, threadUids:"1,2"|"" , setAction}` ("" → `1:*`).
- Ответ: `Result:true`; ошибка → `code:901 MailServerError`.

---

## 10. Action=SettingsUpdate

POST `{"Action":"SettingsUpdate", <имя>: <значение>, ...}` — принимаются (только
присланные поля): `language`(str), `hourCycle`(str), `Theme`(str, local),
`fontSansSerif/fontSerif/fontMono`(str), `MessagesPerPage`(int 10..100),
`Layout`(int 0..2), `EditorDefaultType`,`editorWysiwyg`(str),
`requestReadReceipt,requestDsn,requireTLS,pgpSign,pgpEncrypt,allowSpellcheck`(bool),
`ViewHTML`(bool), `ViewImages`(str), `ViewImagesWhitelist`(str), `RemoveColors`,
`AllowStyles`,`ListInlineAttachments`,`CollapseBlockquotes`(bool),
`MaxBlockquotesLevel,minFontSize`(int), `simpleAttachmentsList,listGrouped,
ContactsAutosave,DesktopNotifications,SoundNotification`(bool), `NotificationSound`(str),
`UseCheckboxesInList,AllowDraftAutosave`(bool), `AutoLogout,keyPassForget`(int),
`messageNewWindow,messageReadAuto`(bool), `MessageReadDelay,MsgDefaultAction`(int),
`showNextMessage,markdown`(bool), `Resizer4Width,Resizer5Width,Resizer5Height`(int),
`defaultSort`(str, local), `UseThreads`(bool, local), `threadAlgorithm`(str, local),
`ReplySameFolder,HideUnsubscribed,HideDeleted,UnhideKolabFolders,ShowUnreadCount`(bool, local),
`CheckMailInterval`(int, local).

bool-интерпретация: `!empty(v) && v !== 'false'`. Ответ: `Result: bool` (успех save).
Минимальный набор для Go-фазы 0: `language`, `MessagesPerPage`, `Layout`,
`ViewHTML`, `ViewImages`, `useThreads/UseThreads`, `defaultSort`, `CheckMailInterval`.

---

## 11. Определение залогиненности и коды ошибок

- Фронт определяет логин ИСКЛЮЧИТЕЛЬНО по `AppData.Auth === true`
  (`SettingsGet('Auth')` в `AppUser.start()`). Поля `account`/`webmail`/`system`
  (в нижнем регистре) в ответе нет — структура плоская + `System`/`Capa`.
- `checkResponseError(data)` в app.js:
  - `code:101 InvalidToken` → console.error + `rl.logoutReload` через 5 с
    (это и есть «сессия протухла»; при `?/appdata` без сессии кода НЕТ — просто `Auth:false`);
  - `code ∈ {102,104,109,110,901,999}` → после 7 подряд — `logoutReload`;
  - `code:111 CryptKeyError` → модалка пароля → POST `ResealCryptKey {passphrase}` → повтор запроса.
- Полная таблица `RainLoop\Notifications`:

| Код | Имя | Смысл |
|---|---|---|
| 101 | InvalidToken | нет/протухла сессия, неверный CSRF |
| 102 | AuthError | IMAP-логин отвергнут |
| 104 | ConnectionError | сокет не открыт |
| 109 | DomainNotAllowed | домен не в списке |
| 110 | AccountNotAllowed | аккаунт заблокирован фильтром |
| 111 | CryptKeyError | не расшифровать ключ шифрования аккаунта |
| 140 | ContactsSyncError | |
| 201 | CantGetMessageList | |
| 202 | CantGetMessage | |
| 203/204/205 | CantDelete/Move/CopyMessage | |
| 301/302/303 | CantSaveMessage/CantSendMessage/InvalidRecipients | |
| 351–354 | Filters* | |
| 400–405 | CantCreate/Rename/Delete/Subscribe/UnsubscribeFolder, CantDeleteNonEmptyFolder | |
| 601 | DomainAlreadyExists | |
| 750/751 | Demo* | |
| 801–804 | AccountAlreadyExists/DoesNotExist/SwitchFailed/FilterError | |
| 901 | MailServerError | негативный IMAP/SMTP ответ |
| 902 | ClientViewError | текст ошибки сервера наружу |
| 903 | InvalidInputArgument | |
| 999 | UnknownError | |

(Клиентские псевдокоды app.js: 1 RequestError, 2 RequestAborted, 3 RequestTimeout.)

---

## 12. Загрузка вложений (Raw)

URL (фронт `serverRequestRaw`):

```
<base>/?/Raw/&q[]=/0/View/&q[]=/   <rawKey>   — inline-просмотр (View)
<base>/?/Raw/&q[]=/0/Download/&q[]=/ <rawKey>  — attachment; filename=...
<base>/?/Raw/&q[]=/0/ViewThumbnail/&q[]=/ <rawKey> — png 48px превью
<base>/?/Raw/&q[]=/0/ViewAsPlain/&q[]=/ <rawKey>   — text/plain (mimeIndex обязателен)
```

Других query-параметров НЕТ (FILES_PROVIDER в 3.0.1 отсутствует; временные файлы
upload'а адресуются полем `fileHash` внутри rawKey). Аутентификация — cookie-сессия +
проверка `accountHash` внутри rawKey. Поддерживается `Range: bytes=...` (206).
Content-Type whitelisted для inline (изображения raster, pdf, text/*→text/plain,
audio/video); остальное — download. CSP жёсткая, `X-Raw-Action` заголовок.

---

## 13. Минимальный набор: login + просмотр писем (последовательность фронта)

1. `GET /` → HTML (встроенные boot.js, i18n, шаблоны).
2. JS ставит cookie `smctoken`.
3. `GET ?/AppData/0/<rand>/` → `Auth:false`, `System.token` (гостевой CSRF).
4. (опц. dev-автологин пропущен) Пользователь жмёт «Sign in»:
   `POST ?/Json/&q[]=/0/` + `X-SM-Token` + `{Action:"Login",Email,Password,signMe,language}`
   → Set-Cookie `smsession`,`smaccount` (+`smremember`) → `Result` = новый AppData
   (`Auth:true`, `accountHash`, новый `System.token`).
5. `rl.setData(Result)` → `start()` видит `Auth` →
   `POST {Action:"Folders"}` → дерево (плоский список) папок.
6. Роут `#/mailbox/INBOX` → `POST {Action:"MessageList", folder, offset:0, limit, uidNext:0, sort, search:""}` → список.
7. Клик по письму → `GET ?/Json/&q[]=/0/Message/&q[]=/b64url([folder,uid,0,accountHash])` → полное письмо.
8. Вложение: ссылка `<base>/?/Raw/&q[]=/0/View/&q[]=/b64url({folder,uid,mimeIndex,mimeType,fileName,accountHash})` (браузер идёт с cookie).
9. Фоновое: `FolderInformation`/`FolderInformationMultiply` (через 1 с),
   `AppDelayStart` (через 35 с), периодический `MessageList` по `CheckMailInterval`
   (GET-вариант с `hash` для 304), `MessageSetSeen` при открытии.

При клике на другую папку — только шаг 6 (с `uidNext`/`etag` из кэша папок); при
срабатывании `101` на любом шаге — редирект на `/` (экран логина).

---

### Замечания для Go-порта

- Конверт ответа: `{Action, Result, epoch}` + `code/message/messageAdditional` — НЕ
  `ErrorCode/Error`.
- `?/AppData` и `?/Lang` — вне конверта.
- Все Action'ы — один endpoint `?/Json/&q[]=/0/`, POST JSON (реже GET с `&q[]=`).
- `accountHash` = sha1 с APP_SALT — нужен и для CSRF, и для rawKey.
- `smaccount` шифруется ключом, производным от клиентского `smctoken` — для
  совместимости с фронтом без изменений схему менять нельзя (или менять обе стороны).
- `phpUploadSizes`, `StaticLibsJs*`, `nonce`/SRI — места, где Go-ответ можно упростить,
  но фронт читает `StaticLibsJs` (обязательно) и `PluginsLink`.
