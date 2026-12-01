//go:build hub && !webhook && !agent

package app

import (
	"html/template"
	"net/http"
)

var hubAdminPage = template.Must(template.New("hub").Parse(`<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><title>Webhook Hub 管理</title>
<body data-base="{{.}}"><h1>Hub 管理</h1>
<form id="login"><label>登录验证码 <input id="code" inputmode="numeric" autocomplete="one-time-code" required></label><button>登录</button></form>
<p><button data-api="status">服务状态</button> <button data-api="network/nodes">节点清单</button> <button data-api="update/status">更新状态</button> <button id="check">检查更新</button> <button id="logout">退出登录</button></p>
<pre id="result" role="status"></pre>
<script>
const base=document.body.dataset.base, result=document.getElementById('result');
async function request(path,method='GET',data){try{const r=await fetch(base+'/api/'+path,{method,headers:{'Content-Type':'application/json'},body:data?JSON.stringify(data):undefined});const text=await r.text();result.textContent=r.status+' '+text;}catch(e){result.textContent=String(e);}}
document.getElementById('login').onsubmit=e=>{e.preventDefault();request('auth/login','POST',{code:document.getElementById('code').value});};
document.querySelectorAll('[data-api]').forEach(b=>b.onclick=()=>request(b.dataset.api));
document.getElementById('check').onclick=()=>request('update/check','POST',{});
document.getElementById('logout').onclick=()=>request('auth/logout','POST',{});
</script></body></html>`))

func adminUIHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := hubAdminPage.Execute(w, currentAdminAuth.basePath); err != nil {
		http.Error(w, "admin UI render failed", 500)
	}
}
func adminStaticHandler() http.Handler { return http.NotFoundHandler() }
