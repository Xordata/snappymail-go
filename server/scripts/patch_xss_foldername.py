# -*- coding="utf-8" -*-
"""Patch GHSA-q76m-wrw4-pc7q (Stored XSS via IMAP folder name) into the
shipped 3.0.1 static bundle, mirroring upstream commit ab2dad6cc8 (v3.2.0).

LEGACY (с 14.12.2026): не требуется для бандла 3.3.1 — исправлено upstream.

Upstream fix: encodeHtml() the folder localName before i18n substitution in
View/Popup/FolderClear (dangerDescHtml). We ship the built bundle, so we patch
both static/js/app.js (readable) and static/js/min/app.min.js (served),
regenerate their .gz/.br siblings, and refresh static/sri.json (sha384).

Idempotent: re-running detects the patch and exits 0.
Usage: python patch_xss_foldername.py [release_root]   (default U:\\AISess\\snappymail)
"""
import base64, gzip, hashlib, json, re, sys
from pathlib import Path

import brotli

ROOT = Path(sys.argv[1] if len(sys.argv) > 1 else r"U:\AISess\snappymail")
VER = "3.0.1"  # the only tree we ship
JS_DIR = ROOT / "snappymail" / "v" / VER / "static" / "js"

VULN_MIN = '{FOLDER:this.folder()?.localName()}'
VULN_APP = "i18n('POPUPS_CLEAR_FOLDER/DANGER_DESC_HTML_1', { FOLDER: this.folder()?.localName() });"


def encode_html_name(min_src: str) -> str:
    """Find the minified name of encodeHtml: `<name>=e=>(e?.toString?.()||""+e).replace(...)`."""
    m = re.search(r'([A-Za-z_$][\w$]*)=e=>\(e\?\.toString\?\.\(\)\|\|""\+e\)\.replace\(', min_src)
    if not m:
        sys.exit("FATAL: minified encodeHtml not found — bundle changed, patch manually")
    return m.group(1)


def patch_file(path: Path, old: str, new: str) -> bool:
    src = path.read_bytes().decode("utf-8")
    if new in src and old not in src:
        print(f"  {path.name}: уже пропатчен")
        return False
    if src.count(old) != 1:
        sys.exit(f"FATAL: {path.name}: ожидаемое уязвимое вхождение найдено {src.count(old)} раз(а)")
    path.write_bytes(src.replace(old, new).encode("utf-8"))
    print(f"  {path.name}: пропатчен")
    return True


def recompress(path: Path) -> None:
    data = path.read_bytes()
    (path.with_name(path.name + ".gz")).write_bytes(gzip.compress(data, 9, mtime=0))
    (path.with_name(path.name + ".br")).write_bytes(brotli.compress(data, quality=11))
    print(f"  {path.name}: .gz/.br перегенерированы")


def update_sri(path: Path, files: dict[str, Path]) -> None:
    """Пересчитываем sha384 для всех ключей sri.json, что есть в словаре."""
    sri = json.loads(path.read_text("utf-8"))
    for name, fpath in files.items():
        if name in sri:
            digest = base64.b64encode(hashlib.sha384(fpath.read_bytes()).digest()).decode()
            if sri[name] != "sha384-" + digest:
                sri[name] = "sha384-" + digest
                print(f"  sri.json: {name} -> sha384-{digest[:16]}…")
            else:
                print(f"  sri.json: {name} уже актуален")
    path.write_text(json.dumps(sri, indent="\t", ensure_ascii=False), "utf-8")


def main() -> None:
    min_js = JS_DIR / "min" / "app.min.js"
    app_js = JS_DIR / "app.js"
    sri_path = JS_DIR.parent / "sri.json"

    min_src = min_js.read_text("utf-8")
    if VULN_MIN not in min_src and "Zt(this.folder()" not in min_src:
        # уже пропатчен под другим именем — ищем паттерн с обёрткой
        if re.search(r'\{FOLDER:[\w$]+\(this\.folder\(\)\?\.localName\(\)\)\}', min_src):
            print("app.min.js: уже пропатчен")
            return

    changed: list[str] = []
    name = encode_html_name(min_src)
    print(f"minified encodeHtml = {name}")
    if patch_file(min_js, VULN_MIN, '{FOLDER:' + name + '(this.folder()?.localName())}'):
        recompress(min_js)
        changed.append("app.min.js")
    if patch_file(app_js, VULN_APP,
                  "i18n('POPUPS_CLEAR_FOLDER/DANGER_DESC_HTML_1', { FOLDER: encodeHtml(this.folder()?.localName()) });"):
        recompress(app_js)
    update_sri(sri_path, {"app.min.js": min_js})
    print("OK")


if __name__ == "__main__":
    main()
