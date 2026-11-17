import os
import base64, hashlib, json, re, urllib.request, http.cookiejar

BASE = "http://127.0.0.1:18100"
EMAIL = "test1@example.com"
PASS = os.environ.get("SM_TEST_PASS1","")

salt_raw = open(r"U:\AISess\snappymail-port\prod-data\SALT.php", "rb").read().decode("utf-8", "replace").strip()
APP_SALT = hashlib.md5((salt_raw + "_default_" + salt_raw).encode()).hexdigest()
account_hash = hashlib.sha1((EMAIL + APP_SALT + EMAIL).encode()).hexdigest()

cj = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))

def get(path):
    return op.open(BASE + path)

def post(action, payload):
    body = dict(payload); body["Action"] = action
    data = json.dumps(body).encode()
    req = urllib.request.Request(BASE + "/?/Json/&q[]=/0/" + action, data=data,
                                 headers={"Content-Type": "application/json", "X-SM-Token": TOKEN})
    return json.loads(op.open(req).read())

ad = json.loads(get("/?/AppData/").read())
TOKEN = ad["System"]["token"]
r = post("Login", {"Email": EMAIL, "Password": PASS, "XToken": TOKEN, "Language": "en", "SignMe": "DefaultOff"})
assert r.get("Result", {}).get("action") in (None, "Login") or "Result" in r, r
ad = json.loads(get("/?/AppData/").read())
TOKEN = ad["System"]["token"]

ml = post("MessageList", {"folder": "INBOX", "folderInformation": True, "from": 1, "limit": 200, "search": ""})
items = ml["Result"]["@Collection"]
uid = None
for it in items:
    if it.get("subject") == "XSS-FIXTURE-1":
        uid = it["uid"]
print("uid =", uid)

msg = post("Message", {"folder": "INBOX", "uid": uid})["Result"]
print("msg keys:", sorted(msg.keys()))
print("att sample:", json.dumps(msg.get("attachments"), ensure_ascii=False)[:300])
for a in msg["attachments"]["@Collection"]:
    key = {"folder": "INBOX", "uid": uid, "mimeIndex": a["mimeIndex"],
           "mimeType": a["mimeType"], "fileName": a["fileName"], "accountHash": account_hash}
    rk = base64.urlsafe_b64encode(json.dumps(key).encode()).decode().rstrip("=")
    resp = get("/?/Raw/&q[]=/0/View/&q[]=" + rk)
    ct = resp.headers.get("Content-Type"); cd = resp.headers.get("Content-Disposition")
    body = resp.read()
    print("---", repr(a["fileName"]), "| declared:", a["mimeType"])
    print("    CT:", ct, "| CD:", cd)
    print("    body[:80]:", body[:80])
    # also Download
    resp2 = get("/?/Raw/&q[]=/0/Download/&q[]=" + rk)
    print("    DL CD:", resp2.headers.get("Content-Disposition"))
