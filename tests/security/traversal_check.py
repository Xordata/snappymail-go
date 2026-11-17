import os
import base64, hashlib, json, urllib.request, urllib.parse, http.cookiejar
BASE="http://127.0.0.1:18100"; EMAIL="test1@example.com"; PASS=os.environ.get("SM_TEST_PASS1","")
salt_raw=open(r"U:\AISess\snappymail-port\prod-data\SALT.php","rb").read().decode("utf-8","replace").strip()
APP_SALT=hashlib.md5((salt_raw+"_default_"+salt_raw).encode()).hexdigest()
account_hash=hashlib.sha1((EMAIL+APP_SALT+EMAIL).encode()).hexdigest()
cj=http.cookiejar.CookieJar(); op=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
op.addheaders=[("User-Agent","probe")]
def get(p):
    try:
        r=op.open(BASE+p); return r.status, r.read()[:60]
    except urllib.error.HTTPError as e: return e.code, e.read()[:60]
def post(a,pl):
    b=dict(pl); b["Action"]=a
    req=urllib.request.Request(BASE+"/?/Json/&q[]=/0/"+a,data=json.dumps(b).encode(),headers={"Content-Type":"application/json","X-SM-Token":TOKEN})
    return json.loads(op.open(req).read())
ad=json.loads(op.open(BASE+"/?/AppData/").read()); TOKEN=ad["System"]["token"]
post("Login",{"Email":EMAIL,"Password":PASS,"XToken":TOKEN,"Language":"en","SignMe":"DefaultOff"})
ad=json.loads(op.open(BASE+"/?/AppData/").read()); TOKEN=ad["System"]["token"]

def rk(d): return base64.urlsafe_b64encode(json.dumps(d).encode()).decode().rstrip("=")

# 1. fileHash traversal variants (valid accountHash)
for fh in ["../../../../Windows/win.ini", "..\\..\\..\\Windows\\win.ini", "..", "....////x", "%2e%2e%2fetc"]:
    key = rk({"fileHash": fh, "accountHash": account_hash, "fileName":"x.txt"})
    print("fileHash", repr(fh), "->", get("/?/Raw/&q[]=/0/Download/&q[]="+key)[0])
# 2. SSO hash traversal
print("sso traversal ->", get("/?/sso&hash="+urllib.parse.quote("../../../x"))[0])
print("sso backslash ->", get("/?/sso&hash="+urllib.parse.quote("..\\x"))[0])
# 3. theme segment traversal (whitelist fallback expected: 200 + Default)
st, body = get("/?/Css/0/User/-/..%2f..%2f..%2fetc/1/Json/")
print("css traversal ->", st, body[:60])
# 4. login with traversal local-part (must fail at IMAP, no session)
cj2=http.cookiejar.CookieJar(); op2=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj2))
ad2=json.loads(op2.open(BASE+"/?/AppData/").read()); T2=ad2["System"]["token"]
b={"Email":"a/../../../evil@example.com","Password":"x","XToken":T2}
b["Action"]="Login"
try:
    r2=op2.open(urllib.request.Request(BASE+"/?/Json/&q[]=/0/Login",data=json.dumps(b).encode(),headers={"Content-Type":"application/json","X-SM-Token":T2}))
    print("evil login ->", r2.read()[:120])
except urllib.error.HTTPError as e:
    print("evil login ->", e.code, e.read()[:120])
