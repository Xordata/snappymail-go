# Инвентарь: админка, плагины и внешние интеграции SnappyMail 3.0.1

Источник: `U:\AISess\snappymail\snappymail\v\3.0.1\`, боевые данные: `Z:\data\_data_\_default_\`.

---

## 1. Админ-панель

### 1.1 Код и маршрутизация

- `app/libraries/RainLoop/ActionsAdmin.php` — класс `ActionsAdmin extends Actions`, содержит основные админ-экшены.
- `app/libraries/RainLoop/Actions/Admin.php` — trait: только аутентификация админа (`IsAdminLoggined()`, `getAdminAuthKey()`).
- `app/libraries/RainLoop/Actions/AdminDomains.php` — trait: домены.
- `app/libraries/RainLoop/Actions/AdminExtensions.php` — trait: пакеты/плагины.
- Маршрут: `Service.php` — админка доступна по пути `/{admin_panel.key}` (по умолчанию `admin`), хост можно ограничить через `admin_panel.host`. При `security.allow_admin_panel = false` — 403.
- Аутентификация: cookie `smadmin` (токен `Utils::EncodeKeyValuesQ(['token', rand])`, сессия хранится в Cacher под `KeyPathHelper::SessionAdminKey`). Логин: `security.admin_login` + `security.admin_password` (password_hash/`password_verify`) + опциональный TOTP `security.admin_totp`. При первом входе без пароля генерируется случайный (12 символов), пишется в `_data_/admin_password.txt` → флаг «weak password».

### 1.2 Полный список админ-экшенов (DoAdmin*)

| Экшен | Файл | Назначение |
|---|---|---|
| `DoAdminLogin` | ActionsAdmin.php | Логин (Login/Password/TOTP), выдаёт токен + AppData |
| `DoAdminLogout` | ActionsAdmin.php | Выход, чистка cookie `smadmin` |
| `DoAdminSettingsGet` | ActionsAdmin.php | Отдать весь application.ini как JSON (секции/ключи/значения/комментарии) |
| `DoAdminSettingsSet` | ActionsAdmin.php | Массовая запись произвольных `section.key` из параметра `config` (raw-редактор «Config») |
| `DoAdminSettingsUpdate` | ActionsAdmin.php | Точечное сохранение полей вкладок (см. 1.3) |
| `DoAdminPasswordUpdate` | ActionsAdmin.php | Смена логина/пароля/TOTP админа |
| `DoAdminInfo` | ActionsAdmin.php | Сводка: load average, версия ядра и наличие обновления (`Repository::getLatestCoreInfo`), список PHP-расширений (APCu, cURL, Fileinfo, iconv, intl, LDAP, redis, Tidy, uuid, Zip, Phar, pdo_mysql/pgsql/sqlite, Sodium, OpenSSL, XXTEA, GnuPG, GD/Gmagick/Imagick), предупреждения о правах записи |
| `DoAdminUpgradeCore` | ActionsAdmin.php | Самообновление ядра (`SnappyMail\Upgrade::core()`) |
| `DoAdminBackup` | ActionsAdmin.php | Отдача tar.gz-бэкапа данных (`Upgrade::backup()`) |
| `DoAdminClearCache` | ActionsAdmin.php | Очистка каталога `_data_/cache` + GC кэша |
| `DoAdminQRCode` | ActionsAdmin.php | QR для TOTP-секрета (`otpauth://totp/...`) через `SnappyMail\QRCode` |
| `DoAdminContactsTest` | ActionsAdmin.php | Тест подключения к PDO-БД контактов |
| `DoAdminDomainLoad/List/Save/Delete/Disable` | AdminDomains.php | CRUD доменов (`_data_/domains/*.json`) |
| `DoAdminDomainAliasSave` | AdminDomains.php | Алиас домена |
| `DoAdminDomainMatch` | AdminDomains.php | Резолв логина → домен/imapUser/whitelist (диагностика) |
| `DoAdminDomainAutoconfig` | AdminDomains.php | Автообнаружение настроек IMAP/SMTP (`Providers\Domain\Autoconfig::discover`, ISPDB+MX) |
| `DoAdminDomainTest` | AdminDomains.php | Тест IMAP/SMTP/Sieve: connect + CAPABILITY до и после AUTH |
| `DoAdminPackagesList` | AdminExtensions.php | Список пакетов из репозитория + установленных |
| `DoAdminPackageInstall` | AdminExtensions.php | Установка пакета (`type`,`id`,`file`) |
| `DoAdminPackageDelete` | AdminExtensions.php | Удаление пакета |
| `DoAdminPluginDisable` | AdminExtensions.php | Вкл/выкл плагина (проверка `Supported()`) |
| `DoAdminPluginLoad` | AdminExtensions.php | Карточка плагина + ConfigMap (пароли скрыты `APP_DUMMY`) |
| `DoAdminPluginSettingsUpdate` | AdminExtensions.php | Сохранение настроек плагина в `configs/plugin-{id}.json` (шифр. через `setEncrypted`) |

### 1.3 Вкладки админки и что они настраивают

Вкладки 3.0.1 (см. `app/localization/en/admin.json`, `app/templates/Views/Admin/`): **General, Login, Branding, Contacts, Domains, Security, Packages, Config, About**. Отдельных вкладок Social/Labs/Debug нет — секции `labs`, `debug`, `cache`, `logs`, `imap`, `ssl`, `capa`, `version` редактируются только через вкладку **Config** (raw-редактор всего `application.ini`, `DoAdminSettingsGet/Set`).

Секции конфигурации (`RainLoop\Config\Application::defaultValues()`):

- **General** (`webmail`, `interface`, `login` частично): title, loading_description, favicon_url, theme/allow_themes/allow_user_background, language/allow_languages_on_settings, allow_additional_accounts/identities, popup_identity, messages_per_page, message_read_delay, min_refresh_interval, attachment_size_limit, compress_output, show_attachment_thumbnail; determine_user_language/determine_user_domain.
- **Login** (`login`): default_domain (спец. значения HTTP_HOST/SERVER_NAME/gethostname), allow_languages_on_login, sign_me_auto (DefaultOff/DefaultOn/Unused), fault_delay (задержка после неудачного логина).
- **Branding** (`webmail`): title, loading_description, favicon_url.
- **Contacts** (`contacts`): enable, allow_sync, sync_interval, type (sqlite/mysql/pgsql), pdo_dsn/pdo_user/pdo_password, mysql_ssl_ca/verify/ciphers, sqlite_global, suggestions_limit.
- **Domains** (per-domain JSON): IMAP/SMTP/Sieve (host, port, type ssl, sasl-механизмы, shortLogin/lowerLogin/stripLogin, таймауты, ssl-опции, disabled_capabilities, message_list_limit, spam/virus headers), whiteList, Sieve (enable scripts и т.д.).
- **Security** (`security`, `ssl`, `admin_panel`): allow_admin_panel, admin_login/admin_password/admin_totp, gnupg/openpgp (включить серверные движки), auto_verify_signatures, trusted_authserv_ids (DKIM/SPF/DMARC), custom_server_signature, x_xss_protection_header, content_security_policy + csp_report, force_https, hide_x_mailer_header, max_sys_getloadavg (защита от перегрузки — 503), encrypt_cipher (шифр для паролей/настроек), cookie_samesite, secfetch_allow, insecure_cryptkey; ssl.* (verify_certificate, allow_self_signed, security_level, cafile/capath/local_cert, disable_compression); admin_panel.host/key/allow_update/language.
- **Packages** (`plugins`): enable, enabled_list; установка/обновление из `https://snappymail.eu/repository/v2/`.
- **About**: версия, проверка обновлений ядра, changelog.
- Прочие секции (только Config): `labs` (custom_login_link/logout_link, curl_proxy, use_local_proxy_for_external_images, replace_env_in_configuration, dev_email/dev_password, allow_message_append, smtp_show_server_errors, mail_func_* и др.), `debug` (enable/javascript/css), `logs` (enable/path/level/hide_passwords/time_zone/filename с шаблонами {user:email} и т.п., auth_logging для fail2ban, syslog), `cache`, `imap`, `capa` (dangerous_actions, attachments_actions), `defaults` (настройки писем по умолчанию: view_editor_type, view_layout, autologout, view_images, contacts_autosave, mail_use_threads, allow_draft_autosave, allow_spellcheck...).

---

## 2. Система плагинов

### 2.1 Менеджер (`RainLoop\Plugins\Manager`)

- Включается конфигом `plugins.enable`; список — `plugins.enabled_list` + `Repository::getEnabledPackagesNames()`.
- **Расположение на диске**: `APP_PLUGINS_PATH = APP_PRIVATE_DATA.'plugins/'` (`include.php:85`), т.е. в бою `Z:\data\_data_\_default_\plugins\`. В дистрибутиве папки `plugins/` нет — создаётся setup.php. Формат: каталог `plugins/<id>/index.php` **или** единый Phar `plugins/<id>.phar`.
- Имя класса из имени папки: `convertPluginFolderNameToClassName()` — `change-password` → `ChangePasswordPlugin` (обязательное соглашение).
- Загрузка: `include_once <path>/index.php`, класс должен наследовать `RainLoop\Plugins\AbstractPlugin`.
- Ресурсы: `AddCss/AddJs/AddTemplate` (отдельно для user/admin scope), компиляция в один min-файл (`CompileCss/CompileJs`, поддержка .less), `ReadLang()` — подмешивание `langs/{lang}.ini|json` плагина в L10n.
- Дополнительные маршруты: `AddAdditionalJsonAction` → вызывается как `?/{action}/Plugin{Id}` (в `ServiceActions.php`: `HasAdditionalJson("DoPlugin{$sAction}")`); `AddAdditionalPartAction` → произвольные non-JSON URL-пути (`Service.php: RunAdditionalPart`).
- Пользовательские настройки плагина: `GetUserPluginSettings/SaveUserPluginSettings` — хранятся в настройках аккаунта (`SettingsProvider`, ключ `Plugins`).
- Хук-механизм: `AddHook(name, callable)` / `RunHook(name, args)` (имена регистронезависимые, аргументы по ссылке).

### 2.2 `AbstractPlugin`

- Мета-константы: `NAME, AUTHOR, URL, VERSION, RELEASE, REQUIRED, CATEGORY, LICENSE, DESCRIPTION`.
- `Init()` — плагин регистрирует хуки/ресурсы; `Supported(): string` — причина несовместимости (пусто = ок); `configMapping(): array` — массив `Property`/`PropertyCollection` (типы `PluginPropertyType`: STRING, INT, BOOL, PASSWORD, SELECTION, STRING_TEXT...; свойства `AllowedInJs`, `encrypted`).
- Protected-хелперы: `addHook`, `addCss`, `addJs`, `addTemplate`, `addPartHook`, `addJsonHook`, `jsonResponse`, `jsonParam`, `getUserSettings`, `saveUserSettings`.
- `FilterAppDataPluginSection()` — что из конфига плагина попадает в `AppData['Plugins']` на клиент.
- Конфиг плагина: `RainLoop\Config\Plugin` → файл `_data_/configs/plugin-{id}.json` (секция `plugin`).

### 2.3 Полный список хуков (точки расширения)

Обычные хуки (`RunHook`):

| Хук | Где запускается |
|---|---|
| `filter.application-config` | Actions.php — доступ к Config при инициализации |
| `filter.app-data` | Manager::InitAppData — модификация AppData (admin/user) |
| `filter.action-params` | Actions.php — перед вызовом любого JSON-экшена (можно менять параметры) |
| `filter.http-paths` | переопределение путей статических ресурсов |
| `filter.language` | выбор языка |
| `filter.domain` | Providers/Domain — модификация загруженного домена |
| `filter.account` | UserAuth.php — после создания модели аккаунта |
| `filter.fabrica` / `main.fabrica` | Actions.php — подмена «фабричных» объектов (клиенты, провайдеры) |
| `login.credentials.step-1` | UserAuth.php — резолв email до пароля |
| `login.credentials.step-2` | UserAuth.php — email+пароль |
| `login.credentials` | UserAuth.php — финальный набор (email, imapUser, password, smtpUser) |
| `login.success` | UserAuth.php — успешный логин |
| `{imap,smtp,sieve}.before-connect` / `.after-connect` | Model/Account.php (клиент, настройки) |
| `{imap,smtp,sieve}.before-login` / `.after-login` | Model/Account.php (`"{$client_name}.before-login"`) |
| `imap.message-headers` | обработка заголовков сообщения |
| `filter.build-message` / `filter.send-message` / `filter.send-message-stream` | построение/отправка письма |
| `filter.smtp-from` / `filter.smtp-hidden-rcpt` / `filter.smtp-message-stream` | MailSo SMTP-конвейер |
| `filter.save-message` | сохранение (черновики/отправленные) |
| `filter.result-message` / `filter.message-html` / `filter.message-plain` / `filter.message-rcpt` | отображение/парсинг письма |
| `filter.build-read-receipt-message` / `filter.read-receipt-message-plain` / `filter.send-read-receipt-message` | read receipts |
| `filter.upload-response` | Attachments.php — ответ на загрузку |
| `json.attachments` | Actions/Attachments.php |
| `json.suggestions-input-parameters` | автодополнение адресов |
| `main.content-security-policy` | CSP |
| `json.before-{action}` / `json.after-{action}` (динамические) | ServiceActions.php — до/после любого JSON-экшена, `after` получает `&$aResponse` |

Спец-механизмы: **json-hook** (`addJsonHook('X')` → экшен `PluginX`, плагин возвращает JSON сам) и **part-hook** (`addPartHook` → non-JSON путь).

### 2.4 Что ставит AdminExtensions / Repository

`Repository::installPackage($type, ...)` фактически поддерживает **только `type='plugin'`** (все пакеты репозитория v2 — плагины; `getPackagesList()` отдаёт `'type' => 'plugin'`). Темы и языки — не пакеты: языки подключаются плагинами `language-*` (`l10n.php` ищет `APP_PLUGINS_PATH.'language-*'`), темы лежат в `themes/`. Обновление ядра — отдельный путь (`Upgrade::core()`, `core.json`). Установка плагина проверяет **PGP-подпись `.asc`** пакета (фолбэк — x509 `.sig`, `Repository\Signature`), распаковка PharData/TAR в `plugins/`.

### 2.5 Эталон структуры плагина (боевые данные `Z:\data\_data_\_default_\plugins\`)

**change-password v2.38** (эталон):
```
plugins/change-password/
  index.php            # class ChangePasswordPlugin extends AbstractPlugin
  drivers/             # ldap.php, pdo.php, example.phps (пример)
  js/ChangePasswordUserSettings.js(.min.js)
  langs/{de,en,fr,...}.ini
  templates/SettingsChangePassword.html
  style.css, LICENSE
```
- `Init()`: `UseLangs(true)`, `addJs(...)`, `addJsonHook('ChangePassword','ChangePassword')`, `addTemplate('templates/SettingsChangePassword.html')` — т.е. UI-вкладка в пользовательских настройках + JSON-эндпоинт `?/json/PluginChangePassword`.
- Драйверы: класс `ChangePasswordDriver{name}` с `isSupported()`, `configMapping()`, `ChangePassword($oAccount, $prev, $new)`; подключаются по `driver_{name}_enabled` из конфига; внешние плагины-надстройки `change-password-*/driver.php` подхватываются автоматически (класс `ChangePassword{name}Driver`).
- Проверки: совпадение текущего пароля с паролем аккаунта, min length, strength, HIBP (`SnappyMail\Hibp::password`); после смены — `SetAuthToken` + `resealCryptKey`.
- Конфиг: `Z:\data\_data_\_default_\configs\plugin-change-password.json` (секция `plugin`: pass_min_length=10, pass_min_strength=70, check_hibp, pdo_* , poppassd_*; в бою драйверы выключены).
- **change-password-poppassd**: «заглушка»-плагин (`Supported()` возвращает 'Use Change Password plugin'), несёт только `driver.php` (протокол poppassd, TCP 106) для основного плагина.
- LDAP-драйвер (`drivers/ldap.php`): конфиг `ldap_uri`, `ldap_use_start_tls`, `ldap_user_dn_format` (токены `{email}`, `{domain:dc}`, `{imap:login}`...), `ldap_password_field`, `ldap_password_enc_type` (SHA/SSHA/MD5/Crypt/Clear).

---

## 3. OAuth2

- Библиотека `app/libraries/OAuth2/` (Client.php + GrantType: AuthorizationCode, ClientCredentials, Password, RefreshToken) — **в 3.0.1 никем не вызывается** (grep по `OAuth2\` вне библиотеки пуст; в minified JS тоже 0 упоминаний oauth). Наследие RainLoop (соцсети/социальный логин удалены — секции `social` в конфиге нет).
- Реальная поддержка OAuth — только **SASL-механизмы**:
  - `snappymail/sasl/xoauth2.php` — XOAUTH2 (RFC 7628 / Gmail): `user=...\x01auth=Bearer {token}\x01\x01`;
  - `snappymail/sasl/oauthbearer.php` — OAUTHBEARER;
  - применение: `MailSo\Imap\ImapClient` (`'XOAUTH2'|'OAUTHBEARER'` в AUTHENTICATE), `MailSo\Smtp\SmtpClient`, `MailSo\Sieve\SieveClient`; список механизмов задаётся в домене (`"sasl": [...]` в `domains/*.json`, в бою example.com — SCRAM/PLAIN/LOGIN).
  - `snappymail/http/request/socket.php` умеет `Authorization: Bearer` (для DAV/HTTP).
- **Вывод для порта**: OAuth2-клиента (Google/Microsoft/Yandex flow) в бэкенде нет; токен должен добываться снаружи и подаваться как «пароль» с механизмом XOAUTH2/OAUTHBEARER.

---

## 4. LDAP

- В ядре LDAP **отсутствует**: единственное упоминание — проверка наличия PHP-расширения `LDAP` в `DoAdminInfo`. Провайдеров LDAP для контактов/автодополнения/аутентификации в 3.0.1 нет (исторический RainLoop-`ldap_*` в доменах удалён; в боевых `domains/*.json` ключей `ldap_*` нет).
- LDAP живёт только в плагине **change-password/drivers/ldap.php** — смена пароля в LDAP/DS (см. 2.5).
- Контакты: `Providers/AddressBook` — PDO (sqlite/mysql/pgsql) и CardDAV; автодополнение (`Providers/Suggestions`) — из адресной книги PDO/CardDAV, не из LDAP.

---

## 5. CalDAV / CardDAV

- `snappymail/dav/client.php` — собственный HTTP/WebDAV-клиент (на базе Sabre\DAV\Client, но Sabre\DAV в дереве **нет** — только `Sabre/VObject` + `Sabre/Xml` для vCard). Методы: propFind, request, NS_CARDDAV и т.д.; Basic-preemptive + Digest, proxy.
- Использование — **только CardDAV** (`RainLoop\Providers\AddressBook\CardDAV` trait): синхронизация контактов пользователя с внешним CardDAV-сервером (Nextcloud и т.п.): обнаружение addressbook-set (`detectionPropFind`, `.vcf`-объекты, getetag), режимы Mode 0/1 (read-only/read-write), действия `DoContactsSync`, `DoSaveContactsSyncData`, `DoTestContactsSyncData` (Actions/Contacts.php).
- **Календаря в 3.0.1 нет**: CalDAV не реализован; в `static/js/app.js` «calendar» встречается только как тип вложения (`text/calendar`, `.ics` → FileType.Calendar, фильтр «event»). Sabre\VObject используется лишь для vCard (и VCalendar-классы — часть библиотеки, UI отсутствует). Вывод: фронтенд-календаря портировать не нужно, нужен только CardDAV-клиент.

---

## 6. PGP / GPG / S-MIME

Два движка PGP:
1. **Браузерный OpenPGP.js** (`static/js/openpgp.js`, ~105 упоминаний в app.js): генерация ключей, шифрование/расшифровка, подпись/верификация — на клиенте; ключи хранятся у пользователя (backup в хранилище аккаунта).
2. **Серверный GnuPG** (`snappymail/pgp/`, `snappymail/gpg/`): `GnuPG::getInstance()` выбирает `GPG\PGP` (запуск бинарника `gpg` через `procpipes.php`, требуется gpg ≥2.2.5) или PECL `gnupg` (`pecl.php`). Homedir — `<storage>/ROOT/.gnupg` аккаунта. Включается флагами `security.gnupg` / `security.openpgp` (капа `capaGnuPG`/`capaOpenPGP` в админке).

Экшены (`Actions/Pgp.php`): `DoGetPGPKeys`, `DoPgpSearchKey` (HKP-кейсерверы `keys.openpgp.org`, webkey, `pgp/keyservers.php`), `DoGnupgDecrypt`, `DoGnupgGetKeys`, `DoGnupgExportKey`, `DoGnupgGenerateKey`, `DoGnupgDeleteKey`, `DoPgpImportKey`, `DoGetStoredPGPKeys`, `DoPgpStoreKeyPair`, `DoStorePGPKey`, `DoDeletePGPKey`, `DoPgpVerifyMessage`; `pgp/backup.php` — хранение ключей в `StorageType::PGP`.

S/MIME (`Actions/SMime.php` + `snappymail/smime/`): полностью **серверный** через OpenSSL (`openssl.php`: PKCS#7 sign/verify/decrypt, AES-128/256-CBC; `certificate.php`: генерация ключей RSA-4096/CSR/самоподписанных сертификатов, `openssl.cnf`). Экшены: `DoGetSMimeCertificate`, `DoSMimeGetCertificates`, `DoSMimeCreateCertificate`, `DoSMimeExportPrivateKey`, `DoSMimeDecryptMessage`, `DoSMimeVerifyMessage`, `DoSMimeImportCertificate`, `DoSMimeImportCertificatesFromMessage`. Дополнительно `snappymail/gpg/smime.php` — S/MIME через `gpgsm`.

---

## 7. Отдельные скрипты (корень)

- **setup.php** — установщик/апгрейд-чекер: проверка версии PHP и расширений (`Integrity::phpVersion/phpExtensions`, коды выхода 301/302), проверка прав на `_data_` (создание с chmod 0700, тестовые mkdir/write), запись `INSTALLED`, `.htaccess`/`index.php`-заглушки, создание каталогов `configs/ domains/ plugins/ storage/`, очистка кэша после апгрейда, копирование `app/domains/default.json` → домен по hostname, опциональное обновление плагинов (`SNAPPYMAIL_UPDATE_PLUGINS`). Вызывается автоматически из `include.php`, если `_data_` не настроен.
- **cpanel.php** — автоконфигурация под cPanel (`$_ENV['CPANEL']`): включает плагины, `login.default_domain=cpanel`, пути логов/кэша из HOME/TMPDIR, ставит плагин `login-cpanel` из репозитория, создаёт `domains/cpanel.json` (shortLogin), редирект `?cPanelAutoLogin`. Подключается из `include.php:147`.
- **imapsync.php** — CLI-аналог imapsync (shebang php): перенос папок между двумя IMAP-серверами (`--host1/--user1/--password1/--host2...`, ssl/tls флаги, `--rootfolder`, `--justconnect/--justlogin`), использует MailSo\Imap + `SnappyMail\Imap\Sync` (`$oSync->import()`).

---

## 8. Прочие интеграции

- **Nextcloud** (`snappymail/nextcloud.php`): интеграция встроена в ядро — обнаружение тем Nextcloud (`OC::$SERVERROOT/themes/*/snappymail/style.css`), webRoot, маппинг уровней логирования. Только для запуска внутри Nextcloud (PHP-класс `OC`).
- **HIBP** (`snappymail/hibp.php`): `Hibp::password()` — k-anonymity проверка SHA1-префикса через `api.pwnedpasswords.com/range/`. Используется плагином change-password (`check_hibp`).
- **2FA/TOTP**: `snappymail/totp.php` (RFC 6238, SHA1/6 цифр/±1 шаг) + `base32.php` + `qrcode.php` (генерация QR). Область применения — **только админка** (`security.admin_totp`, `DoAdminQRCode`, поле TOTP при логине). Пользовательского 2FA в ядре нет (капча отсутствует полностью — grep пуст).
- **JWT** (`snappymail/jwt.php`) — утилита (в core почти не задействована).
- **Repository** (`snappymail/repository.php` + `repository/`): клиент `https://snappymail.eu/repository/v2/` — список пакетов, загрузка с проверкой PGP/x509-подписи, `core.json` для обновлений ядра.
- **Autoconfig** (`Providers/Domain/Autoconfig.php`): автоконфигурация IMAP/SMTP по email (ISPDB `autoconfig.{domain}/mail/config-v1.1.xml`, `autodiscover.{domain}`, MX-эвристика) — используется и `DoAdminDomainAutoconfig`.
- **Sieve**: полноценный клиент `MailSo\Sieve` + `static/js/sieve.js` (управление фильтрами на сервере) — часть доменной конфигурации (см. боевые `domains/*.json`: секция `Sieve` с sasl SCRAM/... и портом 4190).
- **Боевые домены** (`Z:\data\_data_\_default_\domains\`): `default.json`, `example.com.json`, `example.org.json` — структура: `IMAP/SMTP/Sieve` (host, port, type=1 ssl, sasl-массив, ssl.verify_peer=false, disabled_capabilities, message_list_limit=10000, shortLogin/lowerLogin) + `whiteList`. LDAP/change-password-настроек в доменах нет (всё в конфиге плагина).

---

## 9. Итог для Go-порта (кратко)

1. Админка: ~26 DoAdmin* эндпоинтов + 9 вкладок; конфиг — «плоский» INI с секциями, нужен raw-редактор (SettingsGet/Set) + типизированный SettingsUpdate.
2. Плагины: PHP-хуки (40+ имён) — для Go-паритета нужен либо перенос плагинов как внешних процессов, либо реализация эквивалентов хуков в ядре; структура `_data_/plugins/<id>/index.php` + `configs/plugin-<id>.json`.
3. OAuth2-клиента в бэкенде нет — только SASL XOAUTH2/OAUTHBEARER (пароль = access token).
4. LDAP — только драйвер плагина change-password.
5. Календаря нет — только CardDAV-синхронизация контактов.
6. PGP — двойной путь (браузер openpgp.js + серверный GnuPG); S/MIME — серверный OpenSSL/gpgsm.
7. Скрипты setup/cpanel/imapsync — CLI/инсталляционные, portуются отдельно.
8. 2FA — только TOTP для админа; капчи нет; HIBP и Nextcloud — тонкие интеграции.
