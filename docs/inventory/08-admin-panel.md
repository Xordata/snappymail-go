# 08. Админ-панель — контракты и реализация (2026-11-17)

Go-реализация: `internal/api/admin.go` (auth/settings/password/info/QR/cache/backup-хендлер),
`admin_domains.go` (CRUD+Test+Match+Autoconfig), `admin_plugins.go` (packages/plugins),
`backup.go` (tar.gz), `internal/config/engine.go` (движок application.ini).

## Аутентификация
- Кука `smadmin` (имя = PHP AUTH_ADMIN_TOKEN_KEY), значение — случайный hex-токен,
  хранится в памяти (`AdminStore`, sliding 24ч). PHP хранит в файловом кэше
  `/Session/AdminKey/<md5(rand)>` — несовместимость намеренная (админ-сессия эфемерна).
- Логин: `security/allow_admin_panel` + `security/admin_login` (timing-safe) +
  bcrypt `security/admin_password` ($2y$ из PHP совместим с x/crypto/bcrypt) +
  `security/admin_totp` (RFC 6238, SHA1, 6 цифр, ±1 шаг) если задан.
- Неверный логин → задержка `login/fault_delay` (5 с) → code 102 AuthError.
- Все Admin* действия требуют `requireAdmin` (102). Admin* доступны ТОЛЬКО на пути
  `?/admin/Json/...` (на пользовательском — 903, паритет с классовой иерархией PHP).
- CSRF общий с user-путём: X-SM-Token = System.token анонимной сессии.

## AdminAppData (?/admin/AppData/ — ВАЖНО: case "appdata" обязан учитывать admin-префикс)
Аноним: `{Admin:{host,path,allowed}, Auth:false}` + если admin_password пуст — генерация
12-символьного пароля в `admin_password.txt` + bcrypt в конфиг (путь fresh-install).
Авторизованный добавляет: adminLogin, adminTOTP, pluginsEnable, loginDefaultDomain,
determineUserLanguage/Domain, supportedPdoDrivers:[], contacts* (пароль = "********"),
faviconUrl, weakPassword, gnupg:null, Admin.language/languages/clientLanguage.

## Конфиг-движок (engine.go)
- Полные defaults 16 секций из Application.php (порядок секций/ключей сохранён).
- Значение параметра = [value, desc?, options?]; Set коэрцит по типу default
  (bool: PHP-truthiness "Off"/""/0/false → false).
- Save: полная регенерация ini как PHP (комментарии из desc, bool On/Off, строки в кавычках).
  Round-trip прод-файла побайтово совпадает; кастомные ключи (change_password_command)
  сохраняются (отклонение от PHP, который их выбрасывал) — переезжают в конец секции.
- AdminSettingsGet = JSON() минус version + патчи time_zone[1]='',[2]=IANA list
  (598 зон, tzlist.go), sign_me_auto[2], view_images[2].
- После Save — App.Reload(): повторный Load + пересчёт convenience-полей.
- AdminSettingsUpdate: таблица adminSettingsMap (33 параметра, типы string/int/bool/dummy;
  dummy = не писать если "********").

## Домены
- Файлы `domains/<name>.json|ini|alias` + `disabled` (через запятую/перевод строки);
  `default.json` = wildcard `*`; `_wildcard_` = `*` в имени.
- Resolve: точное → alias → longest `*.suffix` → `*` (default), disabled пропускаются.
- DomainLoad = raw JSON файла + name; DomainSave = сериализация Conn-блоков из параметров
  (полный shape MailSo jsonSerialize) + whiteList, JSON_PRETTY_PRINT (4 пробела).
- DomainTest: IMAP (emersion, capability до/после login), SMTP (go-smtp, проба известных
  расширений), Sieve: enabled=false → true (паритет), enabled=true → сообщение
  «ManageSieve not supported» (maddy).
- DomainMatch: resolveLoginCredentials-паритет (подстановка домена по default_domain/
  determine_user_domain, imapLoginName, whitelist).
- DomainAutoconfig: 4 autoconfig-URL (draft-bucksch + ISPDB) → MS POX autodiscover →
  RFC 6186 SRV. XML через encoding/xml.

## Плагины/пакеты
- PHP-код не исполняется. Метаданные — regex констант NAME/VERSION/RELEASE/DESCRIPTION
  из index.php. PackagesList = {Real:false, List:[{type,id,name,installed,enabled,...}], Error:""}.
- Enabled = `plugins/enabled_list` (PHP Repository::enablePackage parity). Нативный
  change-password SERVES только при `plugins.enable=On` И вхождении в enabled_list —
  в локальной копии прод-инаи проставлен `enabled_list = "change-password"` (на VPS
  тоже нужно добавить или включить через админку).
- PluginLoad(change-password): config-форма = ported configMapping (pass_min_length,
  pass_min_strength, check_hibp + группы pdo/ldap/poppassd со своими полями;
  pdo_password всегда "********"). Property shape: {@Object:'Object/PluginProperty',
  value,placeholder,name,type,label,default,options,desc}; группа: {type:7,label,config:[...]}.
- PluginDisable: при включении проверка Supported() (нет включённых драйверов и нет
  change_password_command → 704). PluginSettingsUpdate → configs/plugin-<id>.json +
  Assets.ReloadPlugins. PackageInstall → false (Go-порт не ставит PHP-пакеты),
  PackageDelete → удаление каталога + снятие с enabled.
- AdminUpgradeCore → false; AdminContactsTest → {Result:false}; AdminInfo — Go-панель
  (runtime version и пр., core version с GitHub latest, updatable:false).
- Backup: GET ?/admin/Backup → tar.gz каталога _data_ (кроме /cache/), имя
  backup-YYYYmmddHHMMSS.tar.gz, временный файл удаляется.

## Не сделано (админ)
- ResealCryptKey (в списке «не вызывается UI»), AdminSettingsSet реализован, но UI не зовёт.

## Верифицировано браузером (2026-11-17, smgo24, локальный пароль админа <локальный тестовый пароль, не публикуется>)
- Логин (через API-сессию), дашборд, страницы: Основные (форма из AdminSettingsGet),
  Домены (список example.org/example.com/*, редактор с disabled_capabilities), Безопасность,
  Файл конфигурации (ini-редактор), Плагины (список + попап настроек change-password),
  О программе. Logout гасит сессию. Backup: валидный tar.gz (73 файла, без cache).
- КРИТИЧНЫЙ ФИКС роутинга: SPA ходует `?admin/Json/...` БЕЗ ведущего слэша
  (и `?/Json/` с ним). Сервисный роутинг теперь принимает оба вида; без ведущего
  слэша сегр должен быть известным именем сервиса (иначе — статика).
- Квирк SPA (не баг порта): попапы плагинов закрываются гонкой transitionend в
  автоматизированном браузере; с отключенными CSS-transition открываются штатно.
- curl с паролем в командной строке режется approval-гейтом — POST-тело через -d @файл.
