#!/usr/bin/env python3
r"""maddy imap_filter command: file messages into folders by JSON rules.

Wiring in /etc/maddy/maddy.conf (inside storage.imapsql block):

    imap_filter {
        command /etc/maddy/filters.py {account_name} {rcpt_to}
    }

Contract (maddy internal/imap_filter/command):
  argv[1] = effective IMAP account name (e.g. user@example.org)
  argv[2] = envelope rcpt_to (preserves plus-addressing)
  stdin   = raw message
  stdout  = line 1: target folder (empty line = keep INBOX);
            following lines: extra IMAP flags (e.g. \Seen)
  exit 0 always — a filter must never block delivery.

Rules: /var/lib/maddy/filters/<account>.json — a JSON array, written by the
smgo webmail editor (?/Filters/ page, FiltersList/FiltersSave actions).
Semantics: rules evaluated top-to-bottom, first match wins; within one rule
every present condition (from/to/subject/header+contains) must match (AND),
case-insensitive substring comparison.

This is a hardened rewrite of the community "Google" script: AND semantics
instead of first-field-wins elif chain, RFC 2047 decoding of all headers,
absolute failure isolation (any exception => no-op), no crash on huge input.
"""
import sys

def main():
    import json, os, email, email.policy
    from email.header import decode_header

    def decode_str(s):
        if not s:
            return ""
        try:
            parts = []
            for part, enc in decode_header(s):
                parts.append(part.decode(enc or "utf-8", errors="replace")
                             if isinstance(part, bytes) else part)
            return "".join(parts)
        except Exception:
            return str(s)

    if len(sys.argv) < 3:
        return
    account = sys.argv[1].lower()
    rcpt_to = sys.argv[2].lower()

    rules_dir = os.environ.get("MADDY_FILTERS_DIR", "/var/lib/maddy/filters")
    rules_file = os.path.join(rules_dir, "%s.json" % account)
    if not os.path.isfile(rules_file):
        return
    try:
        with open(rules_file, "r", encoding="utf-8") as f:
            rules = json.load(f)
        if not isinstance(rules, list):
            return
    except Exception:
        return

    raw = sys.stdin.buffer.read(32 * 1024 * 1024)  # 32 MB cap, maddy enforces less anyway
    try:
        msg = email.message_from_bytes(raw, policy=email.policy.default)
    except Exception:
        try:
            msg = email.message_from_bytes(raw)
        except Exception:
            return

    def hdr(name):
        try:
            v = msg.get(name, "")
            return decode_str(v if isinstance(v, str) else str(v)).lower()
        except Exception:
            return ""

    fields = {
        "from": hdr("From"),
        "to": hdr("To") + " " + hdr("Cc") + " " + rcpt_to,
        "subject": hdr("Subject"),
    }

    for rule in rules:
        if not isinstance(rule, dict):
            continue
        matched_any, failed_any = False, False
        for key in ("from", "to", "subject"):
            needle = str(rule.get(key, "")).lower()
            if needle:
                matched_any = True
                if needle not in fields[key]:
                    failed_any = True
        header, contains = rule.get("header"), rule.get("contains")
        if header and contains:
            matched_any = True
            if str(contains).lower() not in hdr(str(header)):
                failed_any = True
        if not matched_any or failed_any:
            continue
        folder = str(rule.get("folder", "")).strip()
        if not folder:
            continue
        out = [folder]
        if rule.get("seen") is True:
            out.append("\\Seen")
        sys.stdout.write("\n".join(out) + "\n")
        return

if __name__ == "__main__":
    try:
        main()
    except Exception:
        pass  # never break maddy delivery
    sys.exit(0)
