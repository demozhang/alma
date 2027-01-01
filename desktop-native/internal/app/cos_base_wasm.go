//go:build js

package app

import (
	"net/url"
	"strings"
	"syscall/js"
)

// cosDefaultBaseURL 在 Web 构建里默认走同源：浏览器打开 https://<host>/（或本地统一入口
// http://127.0.0.1:8011）时，COS API 就在同一个 origin（/v1 /auth），不再硬编码 8010
// 导致跨源 fetch 失败（2026-12-28 Mac Web 试点：内嵌 Orvia 打开承诺 OS 登录报 Failed to fetch）。
func cosDefaultBaseURL() string {
	if loc := js.Global().Get("location"); loc.Truthy() {
		if origin := strings.TrimSpace(loc.Get("origin").String()); origin != "" && origin != "null" {
			return strings.TrimRight(origin, "/")
		}
	}
	return "http://127.0.0.1:8010"
}

// cosWebGoLogin Web 构建：整页回独立登录页（不在 Alma 壳内渲染登录视图）。
func cosWebGoLogin() {
	if cosWebGoLoginHook != nil {
		cosWebGoLoginHook()
		return
	}
	if loc := js.Global().Get("location"); loc.Truthy() {
		loc.Call("replace", "/console/login.html")
	}
}

// cosWebURLQuery Web 构建：读地址栏 query 参数（如 /alma-tenant-select?open=platform-admin）。
func cosWebURLQuery(name string) string {
	if cosWebQueryHook != nil {
		return cosWebQueryHook(name)
	}
	loc := js.Global().Get("location")
	if !loc.Truthy() {
		return ""
	}
	raw := strings.TrimSpace(loc.Get("search").String())
	if raw == "" {
		return ""
	}
	q, err := url.ParseQuery(strings.TrimPrefix(raw, "?"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(q.Get(name))
}

// 平台管理员租户 cookie（Web 构建）：读 document.cookie（contract 不加 HttpOnly，WASM 可读）。
func cosWebReadCookie(name string) string {
	if cosWebReadCookieHook != nil {
		return cosWebReadCookieHook(name)
	}
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		return ""
	}
	raw := doc.Get("cookie").String()
	prefix := name + "="
	for _, part := range strings.Split(raw, ";") {
		kv := strings.TrimSpace(part)
		if strings.HasPrefix(kv, prefix) {
			v, err := url.QueryUnescape(strings.TrimPrefix(kv, prefix))
			if err == nil {
				return v
			}
			return strings.TrimPrefix(kv, prefix)
		}
	}
	return ""
}

func cosWebWriteCookie(name, value string, maxAge int) {
	if cosWebWriteCookieHook != nil {
		cosWebWriteCookieHook(name, value, maxAge)
		return
	}
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		return
	}
	doc.Set("cookie", name+"="+value+"; Path=/; SameSite=Lax; Max-Age="+itoa(maxAge))
}

func cosWebNavigate(path string) {
	if cosWebNavigateHook != nil {
		cosWebNavigateHook(path)
		return
	}
	if loc := js.Global().Get("location"); loc.Truthy() {
		loc.Call("assign", path)
	}
}

// cosWebURLHash Web 构建：读地址栏 hash（如 #/work-item/<id>）。
func cosWebURLHash() string {
	if cosWebHashHook != nil {
		return cosWebHashHook()
	}
	loc := js.Global().Get("location")
	if !loc.Truthy() {
		return ""
	}
	return strings.TrimSpace(loc.Get("hash").String())
}

// cosWebReplaceHash Web 构建：只 replaceState hash（不整页导航、不刷新、不清空页面）。
func cosWebReplaceHash(hash string) {
	if cosWebReplaceHashHook != nil {
		cosWebReplaceHashHook(hash)
		return
	}
	loc := js.Global().Get("location")
	if !loc.Truthy() {
		return
	}
	search := cosRTStripDeepLinkQuery(loc.Get("search").String())
	target := strings.TrimSpace(hash)
	if target == "" {
		target = loc.Get("pathname").String() + search
	} else if !strings.HasPrefix(target, "#") {
		target = loc.Get("pathname").String() + search + "#" + target
	} else {
		target = loc.Get("pathname").String() + search + target
	}
	hist := js.Global().Get("history")
	if hist.Truthy() {
		hist.Call("replaceState", nil, "", target)
	}
}
