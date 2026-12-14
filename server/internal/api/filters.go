package api

// Delivery filters management — Go-only extension (no PHP equivalent).
//
// maddy has no Sieve engine; its only delivery-time filing mechanism is the
// imap_filter command module (internal/imap_filter/command): maddy runs an
// external script per message with {account_name} {rcpt_to} args and the raw
// message on stdin; first stdout line = target folder, following lines =
// extra flags. The companion script (scripts/maddy_filter.py) reads rules
// from <filters_dir>/<account>.json. This file provides the JSON contract,
// validation and a small standalone editor page (?/Filters/) so the rules
// file is no longer hand-edited. Feature is off unless [labs] filters_dir is
// configured.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// FilterRule mirrors the JSON schema consumed by scripts/maddy_filter.py.
// All present conditions in a rule must match (AND); rules are evaluated in
// order, first match wins.
type FilterRule struct {
	Name     string `json:"name,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Subject  string `json:"subject,omitempty"`
	Header   string `json:"header,omitempty"`
	Contains string `json:"contains,omitempty"`
	Folder   string `json:"folder"`
	Seen     bool   `json:"seen,omitempty"`
}

var filterHeaderRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)

func (s *Server) filtersDir() string { return s.Cfg.Labs["filters_dir"] }

func (s *Server) filtersPath(email string) string {
	return filepath.Join(s.filtersDir(), secureFileName(strings.ToLower(email))+".json")
}

// validateFilterRules enforces the shared contract (UI, script, storage).
func validateFilterRules(rules []FilterRule) error {
	if len(rules) > 200 {
		return fmt.Errorf("слишком много правил (максимум 200)")
	}
	for i, r := range rules {
		where := fmt.Sprintf("правило %d", i+1)
		if r.Name != "" && len(r.Name) > 100 {
			return fmt.Errorf("%s: название слишком длинное (максимум 100 символов)", where)
		}
		folder := strings.TrimSpace(r.Folder)
		if folder == "" || len(folder) > 200 {
			return fmt.Errorf("%s: не указана папка назначения (1..200 символов)", where)
		}
		if strings.ContainsAny(folder, "\r\n\t\x00") || strings.HasPrefix(folder, "/") {
			return fmt.Errorf("%s: недопустимое имя папки", where)
		}
		conditions := 0
		for _, v := range []string{r.From, r.To, r.Subject, r.Contains} {
			if len(v) > 500 {
				return fmt.Errorf("%s: значение условия слишком длинное (максимум 500 символов)", where)
			}
		}
		for _, v := range []string{r.From, r.To, r.Subject} {
			if v != "" {
				conditions++
			}
		}
		if r.Header != "" {
			if !filterHeaderRe.MatchString(r.Header) {
				return fmt.Errorf("%s: недопустимое имя заголовка", where)
			}
			if r.Contains == "" {
				return fmt.Errorf("%s: для правила по заголовку нужно значение в «Содержит»", where)
			}
			conditions++
		} else if r.Contains != "" {
			return fmt.Errorf("%s: «Содержит» без имени заголовка", where)
		}
		if conditions == 0 {
			return fmt.Errorf("%s: не заполнено ни одно условие — введите подстроку в «Содержит»", where)
		}
	}
	return nil
}

func (s *Server) DoFiltersList(c *Ctx) (any, error) {
	if s.filtersDir() == "" {
		return false, nil
	}
	if c.Acc == nil {
		return nil, &APIError{NotifInvalidToken, "authentication required"}
	}
	data, err := os.ReadFile(s.filtersPath(c.Acc.Email))
	if os.IsNotExist(err) {
		return []FilterRule{}, nil
	}
	if err != nil {
		return nil, err
	}
	rules := []FilterRule{}
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, fmt.Errorf("rules file corrupted: %w", err)
	}
	return rules, nil
}

func (s *Server) DoFiltersSave(c *Ctx) (any, error) {
	if s.filtersDir() == "" {
		return false, nil
	}
	if c.Acc == nil {
		return nil, &APIError{NotifInvalidToken, "authentication required"}
	}
	raw, ok := c.P["rules"]
	if !ok {
		return nil, &APIError{NotifInvalidInput, "rules param missing"}
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil, &APIError{NotifInvalidInput, "rules must be a JSON array"}
	}
	rules := []FilterRule{}
	if err := json.Unmarshal(buf, &rules); err != nil {
		return nil, &APIError{NotifInvalidInput, "invalid rules: " + err.Error()}
	}
	if err := validateFilterRules(rules); err != nil {
		return nil, &APIError{NotifInvalidInput, err.Error()}
	}
	out, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return nil, err
	}
	path := s.filtersPath(c.Acc.Email)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	return true, nil
}

// handleFiltersPage serves the standalone editor at ?/Filters/ (GET).
// The page itself is unauthenticated markup; all data flows through the
// regular JSON dispatcher (session cookie + X-SM-Token CSRF).
func (s *Server) handleFiltersPage(w http.ResponseWriter, r *http.Request) {
	if s.filtersDir() == "" || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// SAMEORIGIN: the page is embedded as an iframe in the SPA settings pane
	// (SettingsDeliveryFilters). Same-origin only — no external framing.
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'")
	w.Write([]byte(filtersPageHTML))
}

const filtersPageHTML = `<!DOCTYPE html>
<html lang="ru"><head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Фильтры доставки</title>
<style>
:root{color-scheme:light dark;--bg:#fff;--fg:#1a1a1a;--mut:#666;--bd:#d0d0d0;--ac:#2f6fdb;--row:#f6f8fa;--del:#c0392b}
@media(prefers-color-scheme:dark){:root{--bg:#1a1d21;--fg:#e6e6e6;--mut:#9aa4ae;--bd:#3a4048;--ac:#6ea8ff;--row:#22262b;--del:#e07b6f}}
*{box-sizing:border-box}
body{font:14px/1.45 system-ui,sans-serif;background:var(--bg);color:var(--fg);margin:0;padding:24px;max-width:1080px}
h1{font-size:19px;margin:0 0 4px}p.sub{color:var(--mut);margin:0 0 18px;font-size:13px}
table{width:100%;border-collapse:collapse}
th,td{padding:6px 7px;border-bottom:1px solid var(--bd);text-align:left;vertical-align:middle}
th{font-size:12px;text-transform:uppercase;color:var(--mut)}
tr.rule{background:var(--row)}
input,select{font:inherit;background:var(--bg);color:var(--fg);border:1px solid var(--bd);border-radius:5px;padding:5px 7px;width:100%}
td.name{width:16%}td.cond{width:11%}td.val{width:24%}td.fld{width:20%}td.ops{width:130px;white-space:nowrap;text-align:right}
button{font:inherit;border:1px solid var(--bd);border-radius:5px;background:var(--bg);color:var(--fg);padding:5px 10px;cursor:pointer}
button.pri{background:var(--ac);border-color:var(--ac);color:#fff}
button.del{color:var(--del)}
.bar{margin:16px 0;display:flex;gap:10px;align-items:center}
#status{font-size:13px;color:var(--mut)}
label.seen{display:flex;gap:5px;align-items:center;white-space:nowrap}
input[type=checkbox]{width:auto}
.hint{font-size:12px;color:var(--mut);margin-top:14px}
code{background:var(--row);padding:1px 4px;border-radius:4px}
</style></head><body>
<h1>Фильтры доставки</h1>
<p class="sub">Правила применяет maddy при доставке письма (imap_filter). Первое совпавшее правило решает папку; условия внутри правила объединяются И.</p>
<table><thead><tr>
<th>№</th><th class=name>Название</th><th class=cond>Поле</th><th class=val>Содержит</th><th>Заголовок</th><th class=fld>Папка</th><th>Прочитано</th><th class=ops></th>
</tr></thead><tbody id=rules></tbody></table>
<div class=bar>
<button id=add>+ Правило</button>
<button id=save class=pri>Сохранить</button>
<span id=status></span>
</div>
<p class=hint>Порядок важен: сообщения проверяются сверху вниз. Подпапки указываются через <code>/</code> (например <code>Finance/Receipts</code>) — папка-назначение должна существовать в ящике заранее: maddy не создаёт вложенные папки и молча кладёт письмо в INBOX. Плюс-адреса (<code>f+tag@</code>) в конверте получателя maddy урезает до аккаунта, поэтому правило по <code>Кому</code> матчится по заголовку To.</p>
<script>
var rules=[];
function tok(){return fetch('?/AppData/').then(function(r){return r.json()}).then(function(d){return (d.System&&d.System.token)||''})}
function act(name,body){return tok().then(function(t){
 return fetch('?/Json/&q[]=/0/',{method:'POST',credentials:'same-origin',
  headers:{'Content-Type':'application/json','X-SM-Token':t},
  body:JSON.stringify(Object.assign({Action:name},body))}).then(function(r){return r.json()})})}
var FIELDS=[['from','От'],['to','Кому'],['subject','Тема'],['header','Заголовок']];
function esc(s){return (s||'').replace(/[&<>"]/g,function(c){return{'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]})}
function render(){
 var tb=document.getElementById('rules');tb.innerHTML='';
 rules.forEach(function(r,i){
  var tr=document.createElement('tr');tr.className='rule';
  var field=('header' in r)?'header':(('from' in r)?'from':(('to' in r)?'to':'subject'));
  var val=field==='header'?(r.contains||''):(r[field]||'');
  tr.innerHTML='<td>'+(i+1)+'</td>'+
   '<td class=name><input data-k=name value="'+esc(r.name)+'" placeholder="название"></td>'+
   '<td class=cond><select data-k=field>'+FIELDS.map(function(f){
      return '<option value='+f[0]+(f[0]==field?' selected':'')+'>'+f[1]+'</option>'}).join('')+'</select></td>'+
   '<td class=val><input data-k=val value="'+esc(val)+'" placeholder="подстрока (регистронезависимо)"></td>'+
   '<td><input data-k=header value="'+esc(r.header||'')+'" placeholder="напр. X-Spam" '+(field==='header'?'':'disabled')+'></td>'+
   '<td class=fld><input data-k=folder value="'+esc(r.folder)+'" placeholder="Junk"></td>'+
   '<td><label class=seen><input type=checkbox data-k=seen '+(r.seen?'checked':'')+'>отм.</label></td>'+
   '<td class=ops><button data-a=up title="выше">&#8593;</button><button data-a=down title="ниже">&#8595;</button> '+
   '<button data-a=del class=del title="удалить">&#10005;</button></td>';
  tr.addEventListener('change',function(e){
   var k=e.target.dataset.k;if(!k)return;
   if(k==='field'){var v=e.target.value,cur=tr.querySelector('[data-k=val]').value;delete r.from;delete r.to;delete r.subject;delete r.header;delete r.contains;var hi=tr.querySelector('[data-k=header]');if(v==='header'){r.header='';r.contains=cur;hi.value='';hi.disabled=false}else{r[v]=cur;hi.value='';hi.disabled=true}}
   else if(k==='seen'){r.seen=e.target.checked}
   else if(k==='folder'){r.folder=e.target.value}
   else if(k==='name'){r.name=e.target.value}
   else if(k==='header'){r.header=e.target.value}
   else if(k==='val'){var f=e.target.closest('tr').querySelector('[data-k=field]').value;if(f==='header'){r.contains=e.target.value}else{delete r.from;delete r.to;delete r.subject;delete r.header;delete r.contains;r[f]=e.target.value}}
  });
  tr.querySelector('[data-a=up]').onclick=function(){if(i>0){rules.splice(i-1,0,rules.splice(i,1)[0]);render()}};
  tr.querySelector('[data-a=down]').onclick=function(){if(i<rules.length-1){rules.splice(i+1,0,rules.splice(i,1)[0]);render()}};
  tr.querySelector('[data-a=del]').onclick=function(){rules.splice(i,1);render()};
  tb.appendChild(tr)})}
function status(t){document.getElementById('status').textContent=t}
document.getElementById('add').onclick=function(){rules.push({name:'',subject:'',folder:''});render()};
document.getElementById('save').onclick=function(){
 status('Сохранение…');
 act('FiltersSave',{rules:rules}).then(function(d){
  status(d.Result===true?'Сохранено.':'Ошибка: '+(d.message||JSON.stringify(d)))}).catch(function(e){status('Сбой сети: '+e)})};
act('FiltersList',{}).then(function(d){
 if(d.Result===false){status(d.message?('Не удалось загрузить: '+d.message+' — войдите в вебмейл и обновите страницу'):'Фильтры отключены на сервере ([labs] filters_dir не задан); редактирование недоступно');return}
 rules=d.Result||[];render();status('Загружено правил: '+rules.length)}).catch(function(e){status('Сбой загрузки: '+e)});
</script></body></html>`
