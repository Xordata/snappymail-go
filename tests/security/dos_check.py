import os
import base64, hashlib, json, struct, zlib, urllib.request, http.cookiejar, subprocess, time
BASE="http://127.0.0.1:18100"; EMAIL="test1@example.com"; PASS=os.environ.get("SM_TEST_PASS1","")
salt_raw=open(r"U:\AISess\snappymail-port\prod-data\SALT.php","rb").read().decode("utf-8","replace").strip()
APP_SALT=hashlib.md5((salt_raw+"_default_"+salt_raw).encode()).hexdigest()
account_hash=hashlib.sha1((EMAIL+APP_SALT+EMAIL).encode()).hexdigest()

# --- 1. PNG bomb fixture: IHDR 60000x60000 (DecodeConfig reads header only) ---
def chunk(typ, data):
    c = typ + data
    return struct.pack(">I", len(data)) + c + struct.pack(">I", zlib.crc32(c) & 0xffffffff)
png = (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", 60000, 60000, 8, 2, 0, 0, 0))
       + chunk(b"IDAT", zlib.compress(b"\x00\x00\x00")) + chunk(b"IEND", b""))
b = "SMGODOSEMAIL"
lines = ["From: a@example.com","To: test1@example.com","Subject: DOS-FIXTURE","MIME-Version: 1.0",
 'Content-Type: multipart/mixed; boundary="'+b+'"',"",
 "--"+b,'Content-Type: image/png','Content-Transfer-Encoding: base64','Content-Disposition: attachment; filename="bomb.png"',
 "", base64.b64encode(png).decode().replace("\n",""), "--"+b+"--",""]
open(r"Z:\dos_fixture.eml","w",newline="").write("\r\n".join(lines))
print(subprocess.run(["Z:/imapappend2.exe","-user",EMAIL,"-pass",PASS,"-file","Z:/dos_fixture.eml"],capture_output=True,text=True).stdout.strip())

cj=http.cookiejar.CookieJar(); op=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
def getcode(p):
    try:
        r=op.open(BASE+p); return r.status, r.read()[:80]
    except urllib.error.HTTPError as e: return e.code, e.read()[:120]
def post(a,pl):
    bb=dict(pl); bb["Action"]=a
    req=urllib.request.Request(BASE+"/?/Json/&q[]=/0/"+a,data=json.dumps(bb).encode(),headers={"Content-Type":"application/json","X-SM-Token":TOKEN})
    return json.loads(op.open(req).read())
ad=json.loads(op.open(BASE+"/?/AppData/").read()); TOKEN=ad["System"]["token"]
lr=post("Login",{"Email":EMAIL,"Password":PASS,"XToken":TOKEN,"Language":"en","SignMe":"DefaultOff"})
print("login:", str(lr)[:100])
ad=json.loads(op.open(BASE+"/?/AppData/").read()); TOKEN=ad["System"]["token"]
ml=post("MessageList",{"folder":"INBOX","offset":0,"limit":30,"search":""})["Result"]["@Collection"]
uids=[m["uid"] for m in ml if m.get("subject")=="DOS-FIXTURE"]
uid=uids[0]
key={"folder":"INBOX","uid":uid,"mimeIndex":"1","mimeType":"image/png","fileName":"bomb.png","accountHash":account_hash}
rk=base64.urlsafe_b64encode(json.dumps(key).encode()).decode().rstrip("=")
t0=time.time()
st,body=getcode("/?/Raw/&q[]=/0/ViewThumbnail/&q[]="+rk)
print(f"1. thumbnail bomb -> {st} ({time.time()-t0:.1f}s) {body[:70]!r}")

# --- 2. 60MB upload (limit 50MB) ---
big=b"0"*1024; bigchunk=big*51200  # 50MB
import io
boundary="SMGODOSUP"
pre=(f"--{boundary}\r\nContent-Disposition: form-data; name=\"uploader\"; filename=\"big.bin\"\r\nContent-Type: application/octet-stream\r\n\r\n").encode()
post_=pre+bigchunk+b"\r\n--"+boundary.encode()+b"--\r\n"
print("upload size MB:", len(post_)//1048576)
req=urllib.request.Request(BASE+"/?/upload",data=post_,headers={"Content-Type":f"multipart/form-data; boundary={boundary}"})
try:
    r=op.open(req); print("2. 50MB+ upload ->", r.read()[:120])
except urllib.error.HTTPError as e: print("2. upload ->", e.code, e.read()[:120])

# --- 3. rawKey uid negative ---
key2={"folder":"INBOX","uid":-1000000000.0,"mimeIndex":"1","accountHash":account_hash}
rk2=base64.urlsafe_b64encode(json.dumps(key2).encode()).decode().rstrip("=")
st,_=getcode("/?/Raw/&q[]=/0/View/&q[]="+rk2)
print("3. negative uid ->", st)

# cleanup fixture
post("MessageDelete",{"folder":"INBOX","uids":uids})
print("fixture deleted")
