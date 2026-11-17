import os
import os, json, urllib.request, http.cookiejar
BASE="http://127.0.0.1:18100"
cj=http.cookiejar.CookieJar(); op=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
def post(a,pl):
    b=dict(pl); b["Action"]=a
    req=urllib.request.Request(BASE+"/?/Json/&q[]=/0/"+a,data=json.dumps(b).encode(),headers={"Content-Type":"application/json","X-SM-Token":TOKEN})
    return json.loads(op.open(req).read())
ad=json.loads(op.open(BASE+"/?/AppData/").read()); TOKEN=ad["System"]["token"]
post("Login",{"Email":"test1@example.com","Password":os.environ.get("SM_TEST_PASS1",""),"XToken":TOKEN,"Language":"en","SignMe":"DefaultOff"})
ad=json.loads(op.open(BASE+"/?/AppData/").read()); TOKEN=ad["System"]["token"]
r = post("SendMessage", {
  "from": {"email":"test1@example.com","name":"Inj"},
  "to": "test1@example.com",
  "cc": "", "bcc": "",
  "subject": "HDRINJTEST\r\nX-Injected: YES",
  "replyTo": "",
  "inReplyTo": "<a@b>\r\nX-Injected3: YES",
  "message": "body", "plain": "body", "html": "",
  "attachments": {}, "sign": "", "requireTLS": False,
})
print("send:", str(r)[:200])
