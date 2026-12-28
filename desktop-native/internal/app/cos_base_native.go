//go:build !js

package app

// cosDefaultBaseURL 桌面端（Orvia 原生 / Mac/Win）：默认连本机承诺 OS 8010；可用 COS_BASE_URL 覆盖。
func cosDefaultBaseURL() string {
	return "http://127.0.0.1:8010"
}

// cosWebConsoleBaseURL / cosOpenSameTabURL 只在 Web 构建（webBuild）使用；桌面端不会走这里。
func cosWebConsoleBaseURL() string { return cosConsoleURL() }
func cosOpenSameTabURL(string)     {}
