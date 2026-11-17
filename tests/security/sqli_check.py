import os
import os, json, urllib.request, http.cookiejar
BASE="http://127.0.0.1:18100"; EMAIL="test1@example.com"; PASS=os.environ.get("SM_TEST_PASS1","")
cj=http.cookiejar.CookieJar(); op=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
def get(p): return op.open(BASE+p)
TOKEN=None
def post(a,pl):
    b=dict(pl); b["Action"]=a
    req=urllib.request.Request(BASE+"/?/Json/&q[]=/0/"+a,data=json.dumps(b).encode(),headers={"Content-Type":"application/json","X-SM-Token":TOKEN})
    return json.loads(op.open(req).read())
ad=json.loads(get("/?/AppData/").read()); TOKEN=ad["System"]["token"]
post("Login",{"Email":EMAIL,"Password":PASS,"XToken":TOKEN,"Language":"en","SignMe":"DefaultOff"})
ad=json.loads(get("/?/AppData/").read()); TOKEN=ad["System"]["token"]

evil1 = "'; DROP TABLE rainloop_ab_contacts;--"
evil2 = "1' OR '1'='1"
evil3 = "%' UNION SELECT prop_value FROM rainloop_ab_properties--"

r = post("Contacts", {"Offset":0,"Limit":20,"Search":evil1})
print("Contacts search evil:", str(r)[:120])
r = post("Suggestions", {"Query":evil2})
print("Suggestions evil:", str(r)[:120])
r = post("ContactsDelete", {"uids":"99999; DROP TABLE rainloop_users--"})
print("Delete evil uids:", str(r)[:120])
# save a contact with SQL in fields
jcard = json.dumps(["vcard",
  [["version",{},"text","4.0"],
   ["fn",{},"text",evil3],
   ["email",{},"text","inject'+OR+'1'='1@evil.example"],
   ["uid",{},"text","inject-test-uid"]]])
r = post("ContactSave", {"jCard":jcard})
print("ContactSave evil:", str(r)[:160])
# read it back
r = post("Contacts", {"Offset":0,"Limit":50,"Search":"inject"})
print("Contacts search 'inject':", str(r)[:300])
# table intact?
r = post("Contacts", {"Offset":0,"Limit":5,"Search":""})
print("Contacts normal: Count =", r["Result"].get("Count"))
# cleanup: find and delete the injected contact
lst = r["Result"].get("List") or []
for it in (post("Contacts", {"Offset":0,"Limit":50,"Search":"inject"})["Result"].get("List") or []):
    print("found evil contact id:", it.get("id"))
