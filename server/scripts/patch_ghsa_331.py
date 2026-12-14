# -*- coding: utf-8 -*-
"""Backport two GHSA security fixes (upstream v3.3.1) into the shipped 3.0.1
static bundle, mirroring the mechanism of patch_xss_foldername.py.

LEGACY (с 14.12.2026): не требуется для бандла 3.3.1 — 3.3.1 и есть фикс-релиз.

1. GHSA-63mh-fhjg-6288 (XSS in mail addresses, upstream b13e9c319):
   EmailModel.toLine() ends with `return result || name;` — when the From
   header parses to an empty email (angle brackets escaped with backslashes),
   the raw display name flows unencoded into the `html:` viewFromShort
   binding of MailMessageView. Minimal fix: encode the fallback branch.
   (Upstream did a full toLine->toHTML/toString refactor; the fallback
   encoding is the exact security delta for the 3.0.1 call graph.)

2. GHSA-pj4h-72xq-c8wq (attribute injection in plainToHtml URL parser):
   the detected URL was interpolated into href="..." without escaping `"`,
   so a plain-text message could inject style="background-image:url(...)".
   Fix: encodeHtml(stripTracking(url)) — same as upstream efbb44ce0.

Patches static/js/app.js (readable) and static/js/min/app.min.js (served),
regenerates .gz/.br siblings, refreshes static/sri.json (sha384).
Idempotent. Usage: python patch_ghsa_331.py [release_root]
"""
import base64, gzip, hashlib, json, re, sys
from pathlib import Path

import brotli

ROOT = Path(sys.argv[1] if len(sys.argv) > 1 else r"U:\AISess\snappymail")
VER = "3.0.1"
JS_DIR = ROOT / "snappymail" / "v" / VER / "static" / "js"

# --- readable app.js patterns (unique, verified) ---
APP_TOLINE_OLD = "return result || name;"
APP_TOLINE_NEW = "return result || encodeHtml(name);"
APP_PLAIN_OLD = "m[0] = stripTracking(m[0]);"
APP_PLAIN_NEW = "m[0] = encodeHtml(stripTracking(m[0]));"


def find_min_name(min_src: str, label: str) -> str:
    """Minified encodeHtml: `<name>=e=>(e?.toString?.()||""+e).replace(...)`."""
    m = re.search(r'([A-Za-z_$][\w$]*)=e=>\(e\?\.toString\?\.\(\)\|\|""\+e\)\.replace\(', min_src)
    if not m:
        sys.exit(f"FATAL: minified {label} not found — bundle changed, patch manually")
    return m.group(1)


def find_min_stript(min_src: str):
    """Minified plainToHtml url branch: `(e[0]=NAME(e[0]),`<a href="${e[0]}"`.
    Returns None when the patched form `(e[0]=ENC(NAME(e[0])),` is present."""
    m = re.search(r'([\w$]+(?:\[\w+\])?)=([A-Za-z_$][\w$]*)\(\1\),`<a href="\$\{\1\}"', min_src)
    if m:
        return m.group(1), m.group(2)  # (var, fn)
    if re.search(r'=[A-Za-z_$][\w$]*\([A-Za-z_$][\w$]*\([\w$]+(?:\[\w+\])?\)\),`<a href=', min_src):
        return None  # already patched
    sys.exit("FATAL: minified plainToHtml stripTracking pattern not found")


def patch_file(path: Path, old: str, new: str) -> bool:
    src = path.read_bytes().decode("utf-8")
    if new in src and old not in src:
        print(f"  {path.name}: уже пропатчен ({old[:24]}…)")
        return False
    if src.count(old) != 1:
        sys.exit(f"FATAL: {path.name}: '{old}' найдено {src.count(old)} раз(а), ожидался 1")
    path.write_bytes(src.replace(old, new).encode("utf-8"))
    print(f"  {path.name}: пропатчен ({old[:24]}…)")
    return True


def recompress(path: Path) -> None:
    data = path.read_bytes()
    (path.with_name(path.name + ".gz")).write_bytes(gzip.compress(data, 9, mtime=0))
    (path.with_name(path.name + ".br")).write_bytes(brotli.compress(data, quality=11))
    print(f"  {path.name}: .gz/.br перегенерированы")


def update_sri(sri_path: Path, files: dict) -> None:
    sri = json.loads(sri_path.read_text("utf-8"))
    for name, fpath in files.items():
        if name in sri:
            digest = base64.b64encode(hashlib.sha384(fpath.read_bytes()).digest()).decode()
            if sri[name] != "sha384-" + digest:
                sri[name] = "sha384-" + digest
                print(f"  sri.json: {name} -> sha384-{digest[:16]}…")
            else:
                print(f"  sri.json: {name} уже актуален")
    sri_path.write_text(json.dumps(sri, indent="\t", ensure_ascii=False), "utf-8")


def main() -> None:
    min_js = JS_DIR / "min" / "app.min.js"
    app_js = JS_DIR / "app.js"
    sri_path = JS_DIR.parent / "sri.json"

    min_src = min_js.read_text("utf-8")
    enc = find_min_name(min_src, "encodeHtml")
    stript_info = find_min_stript(min_src)
    print(f"minified encodeHtml = {enc}, stripTracking = {stript_info}")

    changed = False
    # GHSA-63mh: toLine fallback `i||s}` -> `i||ENC(s)}` (context-anchored)
    MIN_TOLINE_OLD = "t&&(i=r())),i||s}"
    MIN_TOLINE_NEW = f"t&&(i=r())),i||{enc}(s)}}".replace("}}", "}")
    if patch_file(app_js, APP_TOLINE_OLD, APP_TOLINE_NEW):
        recompress(app_js); changed = True
    if patch_file(min_js, MIN_TOLINE_OLD, MIN_TOLINE_NEW):
        recompress(min_js); changed = True

    # GHSA-pj4h: `(e[0]=Jt(e[0]),` -> `(e[0]=ENC(Jt(e[0])),`
    if stript_info is not None:
        var, stript = stript_info
        MIN_PLAIN_OLD = f"({var}={stript}({var}),"
        MIN_PLAIN_NEW = f"({var}={enc}({stript}({var})),"
        if patch_file(app_js, APP_PLAIN_OLD, APP_PLAIN_NEW):
            recompress(app_js); changed = True
        if patch_file(min_js, MIN_PLAIN_OLD, MIN_PLAIN_NEW):
            recompress(min_js); changed = True
    else:
        print("  app.min.js: plainToHtml уже пропатчен")
        if patch_file(app_js, APP_PLAIN_OLD, APP_PLAIN_NEW):
            recompress(app_js); changed = True
    update_sri(sri_path, {"app.min.js": min_js})
    print("OK")


if __name__ == "__main__":
    main()
