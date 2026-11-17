import os
import os, json, urllib.request, http.cookiejar, subprocess
BASE="http://127.0.0.1:18100"
cj=http.cookiejar.CookieJar(); op=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
def post(a,pl):
    b=dict(pl); b["Action"]=a
    req=urllib.request.Request(BASE+"/?/Json/&q[]=/0/"+a,data=json.dumps(b).encode(),headers={"Content-Type":"application/json","X-SM-Token":TOKEN})
    return json.loads(op.open(req).read())
ad=json.loads(op.open(BASE+"/?/AppData/").read()); TOKEN=ad["System"]["token"]
post("Login",{"Email":"test1@example.com","Password":os.environ.get("SM_TEST_PASS1",""),"XToken":TOKEN,"Language":"en","SignMe":"DefaultOff"})
ad=json.loads(op.open(BASE+"/?/AppData/").read()); TOKEN=ad["System"]["token"]
ml = post("MessageList", {"folder":"INBOX","offset":0,"limit":30,"search":""})["Result"]["@Collection"]
hit = [m for m in ml if str(m.get("subject","")).startswith("HDRINJTEST")]
assert hit, [m.get("subject") for m in ml]
uid = hit[0]["uid"]
print("latest Sent uid:", uid, "subject:", ml[0].get("subject"))
raw = subprocess.run(["Z:/imapdump.exe","-user","test1@example.com","-pass",os.environ.get("SM_TEST_PASS1",""),"-folder","INBOX","-uid",str(uid)],
                     capture_output=True, text=True).stdout
head = raw.split("\n\n")[0]
print("=== header block ===")
print(head)
print("=== injection check ===")
for h in ["X-Injected","X-Injected3"]:
    standalone = any(l.startswith(h) for l in head.splitlines())
    print(h, "as standalone header:", standalone)
