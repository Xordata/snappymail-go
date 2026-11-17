# Порт-аудит: что портировано, что нет (2026-11-17)

Метод: полный grep `Do*` по PHP-исходнику 3.0.1 (Actions.php, ActionsAdmin.php, Actions/*.php)
против `s.Register("...")` в Go (`internal/api/actions.go`), плюс извлечение фактических
вызовов фронтенда из `app.min.js` / `admin.min.js` (`Xs.request("<Action>", ...)`).
Роуты: `ServiceActions.php` против `ServeHTTP` switch в `internal/api/server.go`.
Живая проверка против Z:/smgo18.exe на 127.0.0.1:18090 (2026-11-17): Ping/Version/AppData OK,
непортированное действие → `{Result:false, code:903, "unknown action"}`.

## Итог цифр

| Слой | PHP | Go | Статус |
|---|---|---|---|
| JSON-действия (всего) | 108 | 33 (32 + PluginChangePassword) | 30 % |
| …из них вызывает app.min.js | 64 | 32 | **32 gap** |
| …из них вызывает admin.min.js | 25 (+Plugin) | 0 | **25 gap** |
| …не вызываются UI 3.0.1 вообще | 19 | 0 | legacy/бэкенд-хелперы |
| Service-роуты | 20 | 11 | см. ниже |
| Raw sub-actions | 4 | 3 | нет ViewThumbnail |

## Роуты (`?/<Seg>/...`)

Реализованы в Go: `Json` (+admin-префикс сегмента), `AppData`, `AdminAppData` (оболочка,
`Admin:{}` — стаб), `Lang`, `Ping`, `Css`, `Upload`, `Plugins`, `ProxyExternal`, `Raw`.

Нет в Go (из ServiceActions.php):
- `Raw/ViewThumbnail` — sub-action Raw (PHP: imagick/GD-миниатюры). В Go raw.go только
  viewasplain/download/view. Низкий приоритет (нужен только при превью картинок).
- `UploadBackground` + экшен `ClearUserBackground` — фоновые картинки пользователя (настройки).
- `UploadContacts` — импорт CSV в контакты (контакты в prod выключены).
- `Backup` — скачивание админ-бэкапа (парный к AdminBackup).
- `Mailto` — обработка `mailto:` как webmail-обработчик.
- `Sso` — SSO-вход (labs, в prod выключен).
- `CspReport` — приём CSP-репортов (если w/o report-only CSP — не нужен).
- `Test` — диагностика (phpinfo-аналог).
- `ErrorTemplates` — рендер error-страниц.

## Портированные действия (32 + 1)

Ping, Version, AppDelayStart, Login, Logout, SettingsUpdate,
Folders, FolderCreate, FolderDelete, FolderRename, FolderSubscribe, FolderClear,
FolderInformation, FolderInformationMultiply, SystemFoldersUpdate,
AccountsAndIdentities, AccountsAndIdentitiesSortOrder, IdentityUpdate, IdentityDelete,
MessageList, Message, MessageSetSeen, MessageSetFlagged, MessageSetDeleted,
MessageDelete, MessageMove, MessageCopy, SaveMessage, SendMessage,
Quota, AttachmentsActions, SMimeGetCertificates (стаб `[]`), AppDelayStart,
PluginChangePassword (нативная замена PHP-плагина).

## Гэпы, которые вызывает пользовательский UI (32)

### Мультиаккаунт (4) — крупный функциональный гэп
- `AccountSwitch`, `AccountSetup`, `AccountDelete`, `AccountUnread`
  (в Go сейчас один аккаунт на сессию; AccountsAndIdentities возвращает единственный).

### PGP (7) — UI появляется при включении PGP в настройках пользователя
- `GetPGPKeys`, `DeletePGPKey`, `PgpImportKey`, `PgpSearchKey` (HKP-поиск),
  `PgpStoreKeyPair`, `GnupgGetKeys`, `GnupgDeleteKey`
  (браузерный openpgp.js + серверный GnuPG; хранение ключей — storage).

### S/MIME (3 + стаб) — UI при включённом smime в настройках
- `SMimeCreateCertificate`, `SMimeImportCertificate`, `SMimeExportPrivateKey`
  (SMimeGetCertificates уже стаб `[]`).

### Папки/IMAP-расширения (7)
- `FolderSettings`, `FolderCheckable` — pane «настройки папок» (checkable folders).
- `FolderAppend` — APPEND raw-письма (используется, напр., при пересылке вложений).
- `FolderSetMetadata` — IMAP ANNOTATION (maddy может не поддерживать — проверить).
- `FolderACL`, `FolderSetACL`, `FolderDeleteACL` — shared folders (мaddy ACL не поддерживает —
  PHP сам возвращает пусто без ACL-возможности; parity = пустой ответ).

### Прочее пользовательское (11)
- `MessageSetKeyword` — произвольные keywords/labels (обёртка messageSetFlag).
- `MessageSetSeenToAll` — снять unread по всем аккаунтам (клик по уведомлению).
- `MessageUploadAttachments` — загрузка вложений сообщения на сервер (для пересылки).
- `SendReadReceiptMessage` — отправка MDN (read receipt) из просмотрщика.
- `Suggestions` — автодополнение адресов из контактов (в prod [contacts] enable=Off → UI скрыт).
- `ClearUserBackground` — сброс фона (парный к роуту UploadBackground).
- `Contacts`, `ContactSave`, `ContactsDelete`, `TestContactsSyncData`, `SaveContactsSyncData`
  — контакты + CardDAV-sync (в prod выключены, UI скрыт — отложены решением).

## Гэпы админ-панели (25 + Plugin + AdminAppData-контент)

Все 26 `DoAdmin*` не портированы; оболочка `?/admin/` отдаётся, `AdminAppData` — пустой
`Admin:{}` → панель не работает (нельзя войти). Группы:
- Сессия/инфо: AdminLogin, AdminLogout, AdminInfo, AdminQRCode (2FA TOTP), AdminClearCache,
  AdminPasswordUpdate, ResealCryptKey.
- Настройки: AdminSettingsGet/Update/Set (Set не вызывается UI).
- Домены: AdminDomainList/Load/Save/Delete/Disable/Test/Match/AliasSave/Autoconfig.
- Плагины/пакеты: AdminPluginLoad/Disable/SettingsUpdate, AdminPackagesList/Install/Delete,
  AdminUpgradeCore, AdminBackup (+роут Backup).
- AdminContactsTest (тест драйвера контактов).
- `Plugin` (админ-вариант динамических плагин-экшенов).

## Не вызываются UI 3.0.1 (19) — можно не портировать или делать по остаточному принципу

AccountImport, ContactsSync (вызывается только из выключенных контактов),
Filters, FiltersScriptSave/Activate/Delete (**в 3.0.1 app.min.js UI фильтров отсутствует
в вообще** — только бэкенд-экшены; sieve на maddy мёртв — подтверждено ранее),
GetStoredPGPKeys, StorePGPKey, GnupgDecrypt/ExportKey/GenerateKey, PgpVerifyMessage,
GetSMimeCertificate, SMimeDecryptMessage, SMimeVerifyMessage, SMimeImportCertificatesFromMessage,
ResealCryptKey, AdminBackup, AdminSettingsSet.

## Админ-панель: статус портирования (2026-11-17, см. также 08-admin-panel.md)

Реализовано в Go (smgo19+, файлы internal/api/admin.go, admin_domains.go, admin_plugins.go,
backup.go, internal/config/engine.go): все 25 DoAdmin* + роут ?/admin/Backup + полный
AdminAppData + конфиг-движок (порт AbstractConfig: defaults 16 секций, typed Set,
ini-regen Save — round-trip прод-файла побайтово совпадает, кроме позиции кастомного ключа
change_password_command). Проверено без пароля админа: форма логина SPA рендерится,
гейты 102/903, fault_delay 5с, пользовательский регресс (login+MessageList) чистый.
Аутентифицированный прогон (настройки/домены/плагины/QR/backup) — ждёт пароль админа.

## РЕШЕНИЕ ВЛАДЕЛЬЦА (2026-11-17)
Портировать ВСЁ по порядку ниже. UI sieve (Filters*) — ИСКЛЮЧЁН НАВСЕГДА: в 3.0.1 бандле
фронтенда его нет, ManageSieve на maddy отсутствует. Contacts — остаются выключенными
в prod-конфиге (экшены не портируем, пока владелец не включит).

## СТАТУС ДОБОРА (2026-11-17, смgo36)

Пункты 1-3 выполнены:
1. ✅ Админ-панель (см. 08-admin-panel.md).
2. ✅ Мультиаккаунт: AccountSetup/AccountSwitch/AccountDelete/AccountUnread + ResealCryptKey,
   пакет internal/cryptx (PHP Crypt-совместимость: sodium XChaCha20-Poly1305 + openssl
   aes-128-cfb8/cbc чтение), .cryptkey печать, storage additionalaccounts (пароль заперт
   cryptkey+HMAC), локальные папки storage/<main>/<доп-email>/ для settings_local/identities,
   accountHash доп-аккаунта = sha1(hash+parentEmail). Локально allow_additional_accounts=On.
3. ✅ MessageSetKeyword / MessageSetSeenToAll (вкл. 1:*) / MessageUploadAttachments
   (part и whole-message rawKey, переиспользование по sha1(rawKey)) / FolderAppend
   (гейт labs allow_message_append, prod Off) / SendReadReceiptMessage (MDN-письма как PHP —
   plain text от primary identity + флаг $mdnsent).
   ПОБОЧНЫЙ ФИКС: handleJSON теперь парсит multipart/form-data (Go ParseForm его НЕ
   парсит!) — чинит и IdentityUpdate из FormData.

Осталось: 4. PGP (7) → S/MIME (3); 5. FolderSettings/FolderCheckable, ACL/metadata;
6. фон пользователя, Mailto, Sso, CspReport, Test.

## СТАТУС ДОБОРА 2 (2026-11-17 evening, smgo57)

4. ✅ PGP + S/MIME (см. skill «S/MIME phase», «PGP ported & verified» + доп. фиксы:
   -noout в ExtractCertificates, micAlg из части, pgp-дети не вложения).
5. ✅ Folder-расширения (smgo57, internal/api/folderext.go, API-тест
   Z:\Temp\smetest\test_folders_search.py ALL PASS):
   - FolderCheckable/FolderSettings — CheckableFolder в settings_local (JSON-строка
     массива, PHP SetConf-квирка), флаг `checkable` добавлен в вывод Folders
     (PHP responseObject); FolderRename мигрирует список (дети пересоздаются под
     new name; сама папка остаётся checkable только если передан checkable=1 — PHP-квирка).
   - FolderSetMetadata/kolab — no-op+true: maddy НЕ имеет METADATA (проверено capdump,
     cmd/capdump); PHP hasCapability('METADATA') точно так же пропускает команду.
   - FolderACL — без ACL-возможности PHP отдаёт ОДНУ запись MYRIGHTS
     {identifier=imap-login, rights:'', mine:true} — воспроизведено 1:1.
     FolderSetACL/FolderDeleteACL — no-op+true (PHP ACLAllow=false → молча пропускает).
   - Server-side поиск (пункт «cross-folder search» из TODO): порт SearchCriterias::fromString
     (internal/api/searchcriteria.go + юнит-тесты) — query-форма (from=/to=/subject=/text=/
     keyword=/attachment/unseen/flagged/since/before/date/on) и token-форма (from:"x" is:a,b
     has:attachment older_than:30D); free-text → OR FROM/TO/CC/SUBJECT (fast_simple_search
     default On); IN:subtree инертен без MULTISEARCH (maddy нет — фронт сам скрывает
     cross-folder UI по capability); older_than/newer_than → BEFORE/SINCE fallback (WITHIN нет).
     MessageList: UID SEARCH на сервере (imapx.FetchAllSearch, ESEARCH→plain fallback),
     клиентский under-subject-фильтр удалён. maddy принимает вложенные OR (...)(...) и
     CHARSET UTF-8 (cmd/searchprobe); BODY/TEXT по кириллице не находит — maddy не декодирует
     CTE при поиске (PHP на том же сервере так же).
   - Ловушки: PHP createFromFormat('Y-m-d') снисходителен (разделители -/. и «хвост») —
     репро-строгий time.Parse ломает on=2026.11.05; query-форма date=a/b из-за trailing-'/'
     в PHP схлопывается в один день (квирка воспроизведена); modified-UTF7 для KEYWORD =
     base64 UTF-16BE (не UTF-8!), &- для &.

Осталось: 6. фон пользователя (UploadBackground+ClearUserBackground), Mailto, Sso,
CspReport, Test, Raw/ViewThumbnail — низкий приоритет.

## СТАТУС ДОБОРА 3 (2026-11-17 night, smgo58) — ПУНКТ 6 ЗАКРЫТ, ДОБОР ЗАВЕРШЁН

✅ Raw/ViewThumbnail — 48x48 center-crop PNG (PHP cropThumbnailImage parity), прод
   show_attachment_thumbnail=On — фича активна; webp через golang.org/x/image.
✅ Фон пользователя — ?/UploadBackground (1MB, png/jpeg/webp без gif), storage
   config/background JSON {ContentType,Raw:b64}, Raw/UserBackground/<hash>,
   ClearUserBackground, appdata userBackgroundName/Hash (только при capa On).
   Прод-гейт allow_user_background=Off проверен (FalseResponse везде); полный
   round-trip проверен с временно включённым гейтом (test_background_on.py 11/11).
   ВНИМАНИЕ: локальный ini после теста должен быть возвращён в Off!
✅ Mailto — ?/mailto&to= → cookie smmailtoauth (свой шифр, не PHP-формат — значение
   не секрет) → 302; appdata mailToEmail one-shot.
✅ CspReport — ?/cspreport: тело в лог, 200.
✅ Test — ?/Test: admin-only (404 иначе), text/plain runtime-факты (PHP-овский
   Integrity::test с HEAD-эхо по Host специально не воспроизведён — SSRF-диагностика).
✅ Sso — ?/sso&hash=: кэш <DataDir>/cache/Sso/Data/<hash>/Login, cryptx.DecryptFromJSON
   (байт-совместим с PHP Crypt), Time<10с, удаление после чтения, DoLogin через
   синтетический Ctx, любой исход → redirect './'.
Харнессы: Z:\Temp\smetest\test_item6.py (18/18), test_background_on.py (11/11).
ИТОГО: все 6 пунктов порядка добора выполнены; из исходного списка роутов не
реализован только ErrorTemplates (рендер HTML-страниц ошибок — Go отдаёт коды).

## Рекомендуемый порядок добора

1. **Админ-панель** (25 экшенов + AdminAppData + Backup-роут) — без неё нет управления
   доменами/настройками на VPS.
2. **Мультиаккаунт** (4) — заявлен в цели паритета.
3. **MessageSetKeyword / MessageSetSeenToAll / MessageUploadAttachments / FolderAppend /
   SendReadReceiptMessage** — дёшево, закрывает мелкие дыры в основном UX.
4. **PGP** (7) — при включённом PGP; S/MIME (3) — по требованию.
5. **FolderSettings/FolderCheckable**, ACL/metadata — по факту поддержки maddy.
6. Фон пользователя, Mailto, Sso, CspReport, Test — низкий приоритет.
7. Контакты/Sieve — отложены (прод-конфиг выключен / сервер не поддерживает).
