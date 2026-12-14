# -*- coding: utf-8 -*-
"""Add a "Filters" entry to the user Settings menu (after Folders) in the
shipped bundle (3.0.1 or 3.3.1 — minified patterns per version, auto-detected),
embedding the Go-side delivery-filter editor
(?/Filters/) as an iframe pane. Idempotent; mirrors patch_ghsa_331.py.

Mechanism:
  - new view class UserSettingsDeliveryFilters (name -> route
    "deliveryfilters"); label reuses existing i18n key
    SETTINGS_LABELS/FILTERS (present in all languages from the Sieve UI);
  - views.push(...) right after UserSettingsFolders;
  - label special-case in the settingsAddViewModel forEach call;
  - KO template file app/templates/Views/User/SettingsDeliveryFilters.html
    (compiled into the SPA HTML by the Go server, no JS needed for it).

Patches static/js/app.js and static/js/min/app.min.js, regenerates .gz/.br,
refreshes static/sri.json. Usage: python patch_filters_settings.py [release_root]
"""
import gzip, json, re, sys
from pathlib import Path

import brotli

ROOT = Path(sys.argv[1] if len(sys.argv) > 1 else r"U:\AISess\snappymail")

# Per-version minified contexts (SettingsCapa alias and label expression
# differ between releases; readable app.js patterns are stable).
MIN_PATTERNS = {
    "3.0.1": {
        "push": ('push(UserSettingsFolders),I("Themes")',
                 'push(UserSettingsFolders),e.push(UserSettingsDeliveryFilters),I("Themes")'),
        "label": ('e!==UserSettingsAccounts||I("AdditionalAccounts")?0:"SETTINGS_ACCOUNTS/LEGEND_IDENTITIES"',
                  'e===UserSettingsDeliveryFilters?"SETTINGS_LABELS/FILTERS":e!==UserSettingsAccounts||I("AdditionalAccounts")?0:"SETTINGS_ACCOUNTS/LEGEND_IDENTITIES"'),
    },
    "3.3.1": {
        "push": ('push(UserSettingsFolders),L("Themes")',
                 'push(UserSettingsFolders),e.push(UserSettingsDeliveryFilters),L("Themes")'),
        "label": ('e!==UserSettingsAccounts||L("AdditionalAccounts")?0:"SETTINGS_ACCOUNTS/LEGEND_IDENTITIES"',
                  'e===UserSettingsDeliveryFilters?"SETTINGS_LABELS/FILTERS":e!==UserSettingsAccounts||L("AdditionalAccounts")?0:"SETTINGS_ACCOUNTS/LEGEND_IDENTITIES"'),
    },
}

def detect_version() -> str:
    vroot = ROOT / "snappymail" / "v"
    vers = sorted((d.name for d in vroot.iterdir() if d.is_dir()),
                  key=lambda s: [int(x) for x in s.split(".") if x.isdigit()])
    if not vers:
        sys.exit("FATAL: no version dirs under " + str(vroot))
    return vers[-1]

VER = detect_version()
if VER not in MIN_PATTERNS:
    sys.exit(f"FATAL: min patterns for {VER} unknown — add to MIN_PATTERNS")
JS_DIR = ROOT / "snappymail" / "v" / VER / "static" / "js"
TPL = ROOT / "snappymail" / "v" / VER / "app" / "templates" / "Views" / "User" / "SettingsDeliveryFilters.html"

MARK = "UserSettingsDeliveryFilters"

APP_CLASS_OLD = "\tclass UserSettingsFolders /*extends AbstractViewSettings*/ {"
APP_CLASS_NEW = (
    "\tclass UserSettingsDeliveryFilters {\n"
    "\t\tconstructor() {\n"
    "\t\t\tthis.filtersUrl = window.location.pathname + '?/Filters/';\n"
    "\t\t}\n"
    "\t}\n\n"
) + APP_CLASS_OLD

APP_PUSH_OLD = "views.push(UserSettingsFolders);"
APP_PUSH_NEW = "views.push(UserSettingsFolders);\n\n\t\t\tviews.push(UserSettingsDeliveryFilters);"

APP_LABEL_OLD = "(item === UserSettingsAccounts && !SettingsCapa('AdditionalAccounts'))"
APP_LABEL_NEW = "(item === UserSettingsDeliveryFilters ? 'SETTINGS_LABELS/FILTERS' : (item === UserSettingsAccounts && !SettingsCapa('AdditionalAccounts')))"

MIN_CLASS_OLD = "class UserSettingsFolders{"
MIN_CLASS_NEW = 'class UserSettingsDeliveryFilters{constructor(){this.filtersUrl=window.location.pathname+"?/Filters/"}}' + MIN_CLASS_OLD

TPL_BODY = (
    '<iframe data-bind="attr: { src: filtersUrl }" title="Filters" loading="lazy" '
    'style="width: 100%; height: calc(100vh - 160px); min-height: 420px; '
    'border: 1px solid rgba(128, 128, 128, 0.4); border-radius: 6px; background: transparent"></iframe>\n'
)


def patch_once(src: str, old: str, new: str, label: str, already: str) -> str:
    if already in src:
        print(f"  {label}: уже пропатчен")
        return src
    n = src.count(old)
    if n != 1:
        sys.exit(f"FATAL: {label}: шаблон встречается {n} раз (ожидался 1) — бандл изменился, правка вручную")
    print(f"  {label}: ok")
    return src.replace(old, new)


def recompress(path: Path) -> None:
    data = path.read_bytes()
    (path.with_name(path.name + ".gz")).write_bytes(gzip.compress(data, 9, mtime=0))
    (path.with_name(path.name + ".br")).write_bytes(brotli.compress(data, quality=11))


def main() -> None:
    import base64, hashlib

    app_js = JS_DIR / "app.js"
    min_js = JS_DIR / "min" / "app.min.js"
    sri_path = JS_DIR.parent / "sri.json"

    src = app_js.read_text("utf-8")
    src = patch_once(src, APP_CLASS_OLD, APP_CLASS_NEW, "app.js class", MARK)
    src = patch_once(src, APP_PUSH_OLD, APP_PUSH_NEW, "app.js push", "views.push(UserSettingsDeliveryFilters)")
    src = patch_once(src, APP_LABEL_OLD, APP_LABEL_NEW, "app.js label", "'SETTINGS_LABELS/FILTERS' :")
    app_js.write_text(src, "utf-8")

    src = min_js.read_text("utf-8")
    mp = MIN_PATTERNS[VER]
    src = patch_once(src, MIN_CLASS_OLD, MIN_CLASS_NEW, "app.min.js class", MARK)
    src = patch_once(src, mp["push"][0], mp["push"][1], "app.min.js push", "e.push(UserSettingsDeliveryFilters)")
    src = patch_once(src, mp["label"][0], mp["label"][1], "app.min.js label", 'e===UserSettingsDeliveryFilters?"SETTINGS_LABELS/FILTERS"')
    min_js.write_text(src, "utf-8")

    if not TPL.exists() or TPL.read_text("utf-8") != TPL_BODY:
        TPL.write_text(TPL_BODY, "utf-8")
        print(f"  template: {'создан' if TPL else ''}{TPL.name}")

    recompress(app_js)
    recompress(min_js)

    sri = json.loads(sri_path.read_text("utf-8"))
    digest = base64.b64encode(hashlib.sha384(min_js.read_bytes()).digest()).decode()
    if sri.get("app.min.js") != "sha384-" + digest:
        sri["app.min.js"] = "sha384-" + digest
        sri_path.write_text(json.dumps(sri, indent="\t", ensure_ascii=False), "utf-8")
        print(f"  sri.json: app.min.js -> sha384-{digest[:16]}…")
    else:
        print("  sri.json: уже актуален")
    print("DONE")


if __name__ == "__main__":
    main()
