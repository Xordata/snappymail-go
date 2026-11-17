# Инвентарь фронтенда SnappyMail 3.0.1

Источник: `U:\AISess\snappymail\snappymail\v\3.0.1\`
Цель: полный список UI-функций и контрактов фронт↔бэк для планирования Go-бэкенда с совместимым API (фронт переиспользуется как есть).

---

## 1. SPA-архитектура (`static/js/app.js`, ~17 000 строк, dev-сборка)

Один большой IIFE без модульной сборки. Все классы — в области видимости замыкания; глобальный вход — `bootstrap(new AppUser)` в конце файла. Загружается динамически из `boot.js` (см. §8).

### 1.1 Слои

- **Модели** (наследники `AbstractModel` / `AbstractCollectionModel extends Array`, поля — Knockout-обсерваблы):
  `EmailModel`, `EmailCollectionModel`, `AttachmentModel`, `AttachmentCollectionModel`, `MimeHeaderModel`, `MimeHeaderCollectionModel`, `MessageModel`, `MessageCollectionModel`, `FolderModel`, `FolderCollectionModel`, `FolderACLModel`, `FolderACLRightsModel`, `AccountModel`, `IdentityModel`, `ContactModel`, `OpenPgpKeyModel`, `ComposeAttachmentModel`, `MimePart` (+ парсер `ParseMime`), `VCardProperty`, `JCard` (парсер/сериализатор vCard 4 JSON-формата), `MimeHeaderAutocryptModel`.
- **Stores** (синглтоны-обсерваблы): `Settings`, `SettingsUserStore`, `SettingsAdminStore`, `FolderUserStore`, `MessagelistUserStore`, `MessageUserStore`, `AccountUserStore`, `ContactUserStore`, `PgpUserStore`, `SMimeUserStore`, `NotificationUserStore`, `LanguageStore`, `ThemeStore`, `AppUserStore`.
- **Remote (API-слой)**: `AbstractFetchRemote` → `RemoteUserFetch` (экземпляр `Remote`). Методы `request(action, cb, params, timeout, getAdd)`, `post(action, cb, params)`, `streamPerLine()` (построчный JSON-стриминг, напр. для длинных списков), `abort(action)` через `AbortController`. Ошибки — числовые коды `Notifications.*` + `i18n`-сообщения.
- **Views** (базы: `AbstractView`, `AbstractViewPopup`, `AbstractViewLeft`, `AbstractViewRight`, `AbstractViewSettings`, `AbstractViewLogin`).
- **Screens** (`AbstractScreen`): `LoginUserScreen`, `MailBoxUserScreen`, `SettingsUserScreen` (+ абстрактный `AbstractSettingsScreen`).
- **Компоненты KO**: `SelectComponent`, `CheckboxComponent` (шаблоны `Views/Components/*.html`), `EmailAddressesComponent` (чипы адресатов в Compose).
- **Редактор**: `HtmlEditor` — обёртка над WYSIWYG-реестром `WYSIWYGS`; встроен только **Squire** (`SquireUI`, вендорится в libs.js), плагины могут регистрировать свои (`rl.registerWYSIWYG`). Режимы html/plain (plain — `<pre>` + `TurndownService` для html→text).

### 1.2 Ключевые view-model'ы экранов/попапов (всего в app.js ~70 классов)

| Класс | Шаблон | Функциональность |
|---|---|---|
| `LoginUserView` | User/Login.html | логин (email+pass, 2FA-поле, выбор языка, `mailToHelper`) |
| `MailFolderList` | User/MailFolderList.html | дерево папок слева: подписка, счётчики unread, drag&drop переноса писем, контекст-меню, создание/переименование/удаление папок, системные папки (Drafts/Sent/Trash/Junk/Archive) |
| `MailMessageList` | User/MailMessageList.html | список писем: сортировка, треды (`UseThreads`, алгоритмы), пагинация, поиск в папке, массовые действия (seen/flag/delete/move/copy/keyword-метки), авто-обновление (`CheckMailInterval`), выделение диапазона, drag&drop |
| `MailMessageView` | User/MailMessageView.html | просмотр письма: рендер MIME (iframe-изоляция), вложения (view/download/zip), картинки-прокси, автозагрузка внешних изображений + whitelist, ответы/fwd, печать, тред-навигация, PGP/SMime-бейджи, кнопки «нежелательное/удалить», msgDefaultAction |
| `ComposePopupView` | User/PopupsCompose.html | написание: To/Cc/Bcc-чипы, автодополнение из контактов, WYSIWYG/plain, подписи, вложения (upload через `MessageUploadAttachments`, drag&drop, лимиты), сохранение черновиков (`SaveMessage`), отправка (`SendMessage`), PGP/SMime-панель, запрос read receipt, шаблон-плейсхолдеры |
| `UserSettingsGeneral` | SettingsGeneral.html | язык, тема оформления (layout: desktop/mobile, preview-pane, width), подписи, автоответ (через sieve vacation), чтение писем, звуковые/десктоп-уведомления, часовой пояс/hourCycle, редактор, выход из аккаунта |
| `UserSettingsContacts` | SettingsContacts.html | карточки контактов, группировка, аватары, экспорт/импорт vCard, CardDAV-синхронизация (`TestContactsSyncData`, `SaveContactsSyncData`) |
| `UserSettingsAccounts` | SettingsAccounts.html | доп. аккаунты (IMAP/SMTP-параметры, `AccountModel`) и идентичности (`IdentityModel`, `IdentityUpdate/Delete`) |
| `UserSettingsFilters` | SettingsFilters.html | UI над Sieve: список фильтров, включение/выключение скриптов (см. §4) |
| `UserSettingsSecurity` | SettingsSecurity.html | двухфакторка (TOTP, `AdminQRCode`-аналог для юзера), PGP-ключи (генерация/импорт/удаление), SMime-сертификаты, опасные действия |
| `UserSettingsFolders` | SettingsFolders.html | системные папки, автоподписка, метки/keywords, ACL-права |
| `UserSettingsThemes` | SettingsThemes.html | выбор темы из списка (`?/Css/...`), кастомный фон (`UserBackground`, `ClearUserBackground`) |
| `SettingsMenuUserView` / `SettingsPaneUserView` | SettingsMenu/SettingsPane.html | левое меню настроек + контейнер вкладки (`settingsAddViewModel` регистрирует вкладки: general/contacts/accounts/filters/security/folders/themes) |
| `SystemDropDownUserView` | SystemDropDown.html | верхняя панель: аккаунт, шорткаты, логаут, админка-ссылка |

**Попапы**: `AccountPopupView` (быстрая смена аккаунта), `AdvancedSearchPopupView` (расширенный поиск: from/to/subject/body, период, подпапки), `AskPopupView` (универсальный confirm + ввод пароля `AskPopupView.password` + `cryptkey` для reseal крипто-ключа), `FolderCreatePopupView`, `FolderPopupView` (rename/move/delete), `FolderClearPopupView`, `FolderSystemPopupView` (назначение системных папок), `FolderACLPopupView`, `IdentityPopupView`, `ContactsPopupView` (карточка контакта), `FilterPopupView` (из sieve.js), `LanguagesPopupView`, `KeyboardShortcutsHelpPopupView` (41 `addShortcut` — глобальные клавиши: j/k/x/e/r/a/c/s/u/f/#/del, g+i/s/t, n — новая почта, ? — помощь), `OpenPgpGeneratePopupView`, `OpenPgpImportPopupView`, `OpenPgpKeyPopupView`, `SMimeImportPopupView`.

### 1.3 Маршрутизация (хэши)

Реализация: **hasher.js + crossroads.js** (вендорятся в libs.js). Единый корневой роут `/^([^/]*)\/?(.*)$/` (`startScreens`), дальше каждый экран парсит свою часть (`vmScreen.__cross.parse(subPart)`).

Хэш-префикс `#/` (`HASH_PREFIX`). URL-билдеры: `mailbox(folder)` → `#/mailbox/<INBOX>`, `settings(sub)` → `#/settings/<sub>`.

Роуты `MailBoxUserScreen.routes()` (после `#/mailbox/`):
- `` (пусто) → INBOX, стр. 1
- `<folder>` — папка (INBOX, INBOX.sub, Sent, fullNameHash)
- `<folder>/<search>` — поиск в папке
- `<folder>/m<uid>(/<search>)` — открытие письма (m = uid)
- `<folder>/p<page>(/<search>)` — страница списка

Роуты `SettingsUserScreen.routes()`: `#/settings/<subname>`, subname ∈ {general, contacts, accounts, filters, security, folders, themes}; пусто → вкладка по умолчанию.
Логин: экран `login` без под-роутов. Админка — отдельные `#/`-роуты в admin.js (`login`, вкладки `settings/<sub>`).

---

## 2. Шаблоны `app/templates/Views/` — 65 файлов

### Views/Admin (17)
| Файл | Экран |
|---|---|
| AdminLogin.html | логин в админку |
| AdminMenu.html / AdminPane.html | левое меню админки + контейнер разделов |
| AdminSettingsGeneral.html | общие: название, домены по умолчанию, сессии |
| AdminSettingsLogin.html | опции страницы логина (captcha, default domain, etc.) |
| AdminSettingsDomains.html | таблица доменов + `PopupsDomain.html` (IMAP/SMTP/Sieve/белый список), `PopupsDomainAlias.html` |
| AdminSettingsContacts.html | контакт-бэкэнд (CardDAV/File/SQL) |
| AdminSettingsSecurity.html | 2FA админа, белый список, опасные действия |
| AdminSettingsPackages.html (+PackagesTable, +PluginProperty) | установка/обновление ядер и плагинов, конфиг плагинов (`PopupsPlugin.html`) |
| AdminSettingsBranding.html | логотип/брендирование |
| AdminSettingsConfig.html | дамп/скачивание конфигурации |
| AdminSettingsAbout.html | о системе, проверка обновлений |

### Views/User (43)
Перечислены в §1.2 (экраны+попапы) плюс: `MailFolderListItem.html`, `SettingsFolderItem.html` (строки списков), `PopupsIdentity.html`, `PopupsAccount.html`, `PopupsFilter.html` (UI фильтра), `PopupsOpenPgp*.html` (3), `PopupsSMimeImport.html`, `PopupsKeyboardShortcutsHelp.html`.

### Views/Common (3) + Components (2)
`Paginator.html` (пагинация списка писем), `PopupsAsk.html`, `PopupsLanguages.html`; `Checkbox.html`, `Select.html` — KO-компоненты форм.

**Календаря (Calendar) в 3.0.1 нет** — только почта/контакты/фильтры.

---

## 3. Админка (`static/js/admin.js`, 3365 строк)

Отдельная сборка (boot.js грузит `admin.js` вместо `app.js`, если `data-admin=1`). ~30 классов: `AdminApp`, `LoginAdminScreen`/`AdminLoginView`, `SettingsAdminScreen` + вкладки `AdminSettingsGeneral|Domains|Login|Contacts|Security|Packages|About|Branding|Config`, попапы `DomainPopupView`, `DomainAliasPopupView`, `PluginPopupView`, `AskPopupView`, `LanguagesPopupView`.

API-действия (`Remote.request/post`): `AdminLogin`, `AdminLogout`, `AdminInfo`, `AdminSettingsGet`, `AdminSettingsSet`, `AdminPasswordUpdate`, `AdminDomainList/Load/Save/Delete/Disable/Test/Match/Autoconfig`, `AdminDomainAliasSave`, `AdminPackagesList`, `AdminPackageInstall`, `AdminPackageDelete`, `AdminUpgradeCore`, `AdminPluginLoad/Disable/SettingsUpdate`, `AdminContactsTest`, `AdminQRCode`, `AdminClearCache`, `saveSetting('languageAdmin'|'capaOpenPGP'|'capaGnuPG')`. Функции: управление доменами (IMAP/SMTP/Sieve/aliases), плагины и пакеты (загрузка zip, обновление ядра), смена пароля админа, 2FA (QR), тест контакт-бэкэнда, просмотр конфига, логотип.

---

## 4. Sieve-редактор (`static/js/sieve.js`, 3975 строк)

Подключается как плагин-скрипт к экрану настроек Filters (`UserSettingsFilters`). Две половины:

1. **UI фильтров**: `FilterModel`, `FilterConditionModel`, `FilterPopupView`; условия — поля `From/Recipient/Subject/Header/Body/Size` × типы `Contains/NotContains/EqualTo/NotEqualTo/Regex/Over/Under`; действия `MoveTo/Forward/Vacation/Reject/Discard` (+ none).
2. **Полный парсер/генератор грамматики Sieve** (классы `Grammar*`, `*Command`, `*Test` — 39+ команд): require/if/elsif/else/stop; действия fileinto, redirect, keep, discard, reject, ereject, notify, addheader, deleteheader, enclose, extracttext, replace, error, break, return, include, global, foreachpart; тесты address, envelope, exists, header, size, allof, anyof, true, false, authenticated, spam, virus, date, currentdate, validnotifymethod, ihave, mailboxexists, metadata, metadataexists, validextlist. Покрывает RFC 5228 + расширения (fileinto, reject, vacation, notify, imap4flags, relational, variables, editheader, envelope, body, imapflags, mailbox, metadata, regex, subaddress, spamtest, virustest, replace, enclose, extracttext, include, environment...).

API: `Filters` (загрузка скриптов+активного), `FiltersScriptSave`, `FiltersScriptDelete`, `FiltersScriptActivate`. Модель `SieveScriptModel` хранит исходник скрипта; UI генерирует Sieve из визуальных правил и обратно (round-trip парсинг).

---

## 5. OpenPGP (`static/js/openpgp.js`)

Это **вендоренная библиотека OpenPGP.js v5.11.1** (43 508 строк, сборка `var openpgp = (function...)`), без кода SnappyMail. Интеграция — в app.js: `PgpUserStore`, `OpenPgpKeyModel`, попапы Generate/Import/Key; операции: генерация ключей (RSA/ECC), импорт/экспорт (ASCII-armored), шифрование/подпись при отправке, дешифрование/верификация входящих (парольная фраза → `AskPopupView.password`). Серверные ключи (секреты, запечатанные passphrase) — действия `GetPGPKeys`, `GetStoredPGPKeys`, `PgpStoreKeyPair`, `PgpImportKey`, `PgpSearchKey` (HKP), `DeletePGPKey`, `PgpVerifyMessage`, `ResealCryptKey`. GnuPG-серверный режим: `GnupgGetKeys`, `GnupgDeleteKey`, `GnupgDecrypt`, `GnupgExportKey`. S/MIME: `SMimeGetCertificates`, `SMimeImportCertificate`, `SMimeCreateCertificate`, `SMimeExportPrivateKey`, `SMimeVerifyMessage`, `SMimeDecryptMessage`.

---

## 6. Вендорные библиотеки (`static/js/libs.js`, 6986 строк)

- **Knockout 3.5.1-sm** (форк SnappyMail) — MVVM-ядро;
- **hasher 1.1.2** + **crossroads 0.7.1** (+ signals) — хэш-роутинг;
- **Squire** (WYSIWYG-редактор, `window.Squire`);
- **DOMPurify** — санитайзинг HTML писем;
- **Turndown** — HTML→Markdown/plain;
- **punycode.js 2.3.1** (модифицированный) — IDN;
- **dragdroptouch** (модифицированный) — drag&drop на тач-устройствах;
- утилиты: `Date.prototype.format` (Intl.DateTimeFormat вместо moment.js), regex-escaping, `Array.unique`.
В `static/js/min/` — минифицированные + `.gz`/`.br` версии всех скриптов, `sri.json` с SRI-хэшами.

---

## 7. Темы (`themes/`)

**21 тема**: A, BlackWood, Blurred, BlurredDark, Clear, DarkShine, Default, Linen, Love, LoveDark, Magnetic, NextcloudV25+, NightShine, Snow, SnowDarkV1, Squares, SquaresDark, Stripes, StripesDark, Wood, Xv.

Структура (Default): `styles.css` + `images/` (background.*, preview.png). Тема может хранить `styles.less` вместо css. Обнаружение и рендер — `app/libraries/RainLoop/Actions/Themes.php`: если есть `styles.less` — компилируется на лету вендорным **lessphp** (`app/libraries/lessphp/lessc.php`, `\LessPHP\lessc()->compile()`), плюс CSS плагинов (`Plugins()->CompileCss`). Отдача по спец-URL `?/Css/0/User/-/<theme>/-/<ts>/Hash/-/Json/` (функция `cssLink()`). Поддержка nextcloud-тем (`@nextcloud`) и кастомных (`@custom`). Выбор темы — `UserSettingsThemes`, тема хранится в настройках юзера, внедряется в `<style id="app-theme-style">` на этапе отдачи Index.html (`{{BaseAppThemeCss}}`).

---

## 8. `Index.html`, boot, PWA

`app/templates/Index.html` — шаблон с плейсхолдерами `{{BaseAppBootCss}}`, `{{BaseAppMainCssLink}}`, `{{BaseAppThemeCss}}`, `{{BaseTemplates}}` (все KO-шаблоны инлайнятся сервером), `{{BaseAppBootScript}}` (boot.js inline), `{{BaseLanguage}}` (i18n-данные inline). Каркас: `#rl-left` / `#rl-right` / `#rl-popups`, экраны ошибок (bad browser, no cookies, noscript).

`boot.js`: генерация/хранение **CSRF-токена `smctoken`** (cookie + localStorage, SameSite=Strict); глобальный `window.rl` (`fetch`/`fetchJSON` с заголовком `X-SM-Token`, `settings`, `loadScript`); загрузка `AppData` (GET `?/<[Admin]>AppData/0/<rnd>/` — начальный конфиг: System-настройки, token, StaticLibsJs, PluginsLink), затем последовательно libs.js → app.js/admin.js → плагины → `rl.app.bootstart()`.

**PWA минимальная**: `static/manifest.json` (display standalone, иконки 64/192/512, start_url) + `serviceworker.js` (15 строк — **не кэширует ничего**, только пересылает клики/закрытие `Notification` в окно через `postMessage`). Offline-режима нет; реальные фоновые функции: desktop notifications, звук (`static/sounds/`), авто-рефреш папок, `AppDelayStart` (keep-alive через 35 с), авто-reload при обнаружении новой версии (`Version` раз в час).

---

## 9. Локализация (`app/localization/`)

**39 языков** (ar, be, bg, ca, cs, da, de, el, en, eo, es, et, ...). На язык — папка с JSON: `user.json` (UI юзера, секции `GLOBAL`, `TITLES`, `POPUPS_*`, `SETTINGS_*`, `MAIL_*`, `FILTERS`, `CRYPTO`...), `admin.json`, `static.json` (заголовок, описания страниц), `relativetimeformat.js` (Intl.PluralRules-формат «N минут назад»); `admin.json` есть не у всех. Корневой `langs.json` — карта кода → нативного названия + `LANG_DIR` (ltr/rtl). Загрузка по требованию через `?/Lang/0/<App|Admin>/<lang>/<version>/` (`langLink()`); i18n-функция `rl.i18n('SECTION/KEY')`.

---

## 10. Контракт фронт↔бэк

Единая JSON-точка: **`GET/POST <base>/?/Json/&q[]=/0/`** (`serverRequest('Json')`; `&q[]=` — SUB_QUERY_PREFIX, обход фильтров безопасности). В query может быть путь действия (`getURL(sGetAdd)`). Тело POST — JSON `{Action: "<ИмяДействия>", ...params}` + заголовок `X-SM-Token` (CSRF). Ответ: `{Result, Code, Message...}`, коды — enum `Notifications`.

**Действия user-API (74 уникальных вызова в app.js + 4 в sieve.js)**, группировки:
- Auth: `Login`, `Logout`, `Version`, `AppDelayStart`
- Folders: `Folders`, `FolderInformation(Multiply)`, `FolderCreate*`(через FolderSettings), `FolderDelete`, `FolderRename`, `FolderSubscribe`, `FolderClear`, `FolderAppend`, `FolderCheckable`, `FolderSettings`, `FolderSetMetadata`, `FolderSetACL`, `FolderDeleteACL`, `FolderIdentifierRights`, `SystemFoldersUpdate`, `AccountUnread`
- Messages: `MessageList`, `MessageView` (streamPerLine), `MessageMove`, `MessageCopy`, `MessageDelete`, `MessageSetSeen(ToAll)`, `MessageSetFlagged`, `MessageSetKeyword`, `MessageSetDeleted`, `SaveMessage`, `SendMessage`, `SendReadReceiptMessage`, `MessageUploadAttachments`, `AttachmentsActions`
- Settings: `saveSetting(...)` — language, hourCycle, UseThreads, threadAlgorithm, ShowUnreadCount, HideUnsubscribed, UnhideKolabFolders, NotificationSound, ViewImagesWhitelist
- Identities/Accounts: `IdentityUpdate`, `IdentityDelete`
- Contacts: `ContactSave`, `ContactsDelete`, `TestContactsSyncData`, `SaveContactsSyncData`
- PGP/S-MIME/GnuPG: см. §5
- Filters/Sieve: `Filters`, `FiltersScriptSave`, `FiltersScriptDelete`, `FiltersScriptActivate`
- Прочее: `Plugin` (эндпоинт плагинов), `ClearUserBackground`, `UserBackground`

**Спец-URL (не JSON)** — все через `index.php` роутинг `?/<Type>/...` (бэкенд — `Actions/Raw.php` и др.):
- `?/Raw/&q[]=/0/View/<hash>` — inline-просмотр вложения; `Download/<hash>` — скачивание; `ViewAsPlain/<hash>` — text-версия; `ViewThumbnail/<hash>` — миниатюра; `UserBackground/<hash>` — фон юзера
- `?/ProxyExternal/<base64url>` — прокси внешних изображений писем (обход mixed-content/приватности)
- `?/Css/0/User/-/<theme>/-/<ts>/Hash/-/Json/` — CSS темы (lessphp-компиляция)
- `?/Lang/0/<App|Admin>/<lang>/<ver>/` — языковой JSON
- `?/AppData/0/<rnd>/`, `?/AdminAppData/0/<rnd>/` — начальный boot-конфиг
- `?/Manifest/...` — manifest; плагины: `?/Plugin/<name>/...` (`PluginsLink`)

Хэш письма/вложения (`requestHash`, `download`) — короткие токены, выдаваемые сервером в `MessageView`-ответе; Go-бэкенд должен эмулировать эту схему (uid+part-индекс, подписанные хэши).

---

## Итоговые числа

- Классов в app.js: **~70** (модели + stores + views + screens + components); view-model'ов экранов/попапов/настроек: **~30**.
- Шаблонов KO: **65** (Admin 17, User 43, Common 3, Components 2).
- Ключевые экраны: Login → MailBox (FolderList + MessageList + MessageView) → Compose (попап) → Settings (7 вкладок) → Admin (9 разделов) → Filters/Sieve (попап + редактор).
- API-действий: user ~78, admin ~28, sieve 4; спец-URL 8 типов.
- Тем 21, языков 39, вендорных JS-библиотек 8.
