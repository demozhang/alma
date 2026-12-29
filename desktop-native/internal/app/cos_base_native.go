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
