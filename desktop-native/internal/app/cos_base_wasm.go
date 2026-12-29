//go:build js

package app

import (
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
