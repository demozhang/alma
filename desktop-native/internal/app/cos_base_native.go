//go:build !js

package app

// cosDefaultBaseURL 桌面端（Orvia 原生 / Mac/Win）：默认连本机承诺 OS 8010；可用 COS_BASE_URL 覆盖。
func cosDefaultBaseURL() string {
	return "http://127.0.0.1:8010"
}

// cosWebGoLogin 桌面端 no-op；测试可通过 cosWebModeOverride + cosWebGoLoginHook 模拟 Web 跳转。
func cosWebGoLogin() {
	if cosWebGoLoginHook != nil {
		cosWebGoLoginHook()
	}
}

// cosWebURLQuery 桌面端无地址栏 query，直接空（测试可用 hook 模拟 Web 深链）。
func cosWebURLQuery(name string) string {
	if cosWebQueryHook != nil {
		return cosWebQueryHook(name)
	}
	return ""
}

// 平台管理员租户 cookie：桌面端无浏览器 cookie，直接空/no-op（测试可用 hook）。
func cosWebReadCookie(name string) string {
	if cosWebReadCookieHook != nil {
		return cosWebReadCookieHook(name)
	}
	return ""
}

func cosWebWriteCookie(name, value string, maxAge int) {
	if cosWebWriteCookieHook != nil {
		cosWebWriteCookieHook(name, value, maxAge)
	}
}

func cosWebNavigate(path string) {
	if cosWebNavigateHook != nil {
		cosWebNavigateHook(path)
	}
}

// cosWebURLHash 桌面端无地址栏 hash，直接空（测试可用 hook 模拟 Web 深链）。
func cosWebURLHash() string {
	if cosWebHashHook != nil {
		return cosWebHashHook()
	}
	return ""
}

// cosWebReplaceHash 桌面端 no-op（测试可用 hook 断言深链只 replaceState 不导航）。
func cosWebReplaceHash(hash string) {
	if cosWebReplaceHashHook != nil {
		cosWebReplaceHashHook(hash)
	}
}
