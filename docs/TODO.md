# TODO — SmGo port

## Отложено по решению владельца
- [ ] **CardDAV-синхронизация контактов** (`TestContactsSyncData`, `ContactsSync`, клиент Sabre DAV → Go).
      Сейчас — заглушка с ошибкой 140. UI панели настроек «Синхронизация (CardDAV)» уже рендерится
      (allow_sync=On в проде). Делать, только когда появится живой CardDAV-сервер (на maddy его нет).

## Дорожная карта (порядок из 07-port-audit.md)
- [ ] Мульти-аккаунт: `AccountSetup`, `AccountSwitch`, `AccountDelete`, `AccountUnread`
- [ ] Мелкие действия: `MessageSetKeyword`, `MessageSetSeenToAll`, `MessageUploadAttachments`,
      `FolderAppend`, `SendReadReceiptMessage`, `ClearUserBackground`, `UploadBackground`
- [ ] PGP: 7 действий (хранилище ключей серверной части)
- [ ] S/MIME: 3 действия
- [ ] Прочие роуты: `Mailto`, `Sso`, `CspReport`, `Test`, `ErrorTemplates`, `Raw/ViewThumbnail`
- [ ] GC временных файлов (zip-архивы вложений старше 24ч)

## Выполнено
- [x] Контакты (порт 2026-11-17, smgo30) — см. skill references/contacts-port.md
