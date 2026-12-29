package app

// COS 助手抽屉「消息拉取失败」自愈守卫（2026-12-29 创始人两张截图：
// 「消息拉取失败：操作未完成，请稍后重试或联系管理员」+「会话创建失败：
// alma api 401: login_required」）。根因链两层：
//  1. 展示层：api.Client 错误 "alma api <status>: <message>" 不被中文映射
//     识别（状态正则只认 "HTTP <status>"），401 英文原文泄漏/其余落通用兜底
//     ——cosHumanErrorText 已修（见 cos_human_text_test.go 钉死文案）；
//  2. 恢复层：线程被删/换租户/路径被清（404/409）时轮询永远拉死线程。
//     现在轮询遇 404/409 自动重建一次 DM 线程并跟上新 id（cosAskThreadGone
//     是判定纯函数，本文件钉死判定口径：只有 404/409 才触发重建，
//     401/403/5xx/网络错不触发——401 登录失效重建无意义，5xx 轮询自带重试）。

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestCosAskThreadGone(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"404 线程被删/换租户", &api.Error{Status: 404, Message: "Thread not found"}, true},
		{"409 路径被清（window_anchor_gone）", &api.Error{Status: 409, Message: "Message is no longer on the thread path"}, true},
		{"401 登录失效不重建", &api.Error{Status: 401, Message: "login_required"}, false},
		{"403 无权限不重建", &api.Error{Status: 403, Message: "forbidden"}, false},
		{"502 上游不可用不重建（轮询重试）", &api.Error{Status: 502, Message: "Alma upstream unavailable"}, false},
		{"500 不重建", &api.Error{Status: 500, Message: "boom"}, false},
		{"非 api 错误不重建", errors.New("context deadline exceeded"), false},
		{"nil 不重建", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cosAskThreadGone(tc.err); got != tc.want {
				t.Fatalf("cosAskThreadGone(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestCosAskErrHumanLine 抽屉错误主文案走人话：401 是登录态失效给可操作提示，
// 其余 alma api 状态走 cosHumanErrorText 中文映射；英文原文只留在技术详情。
func TestCosAskErrHumanLine(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"创建线程 401（创始人第二张截图）", "会话创建失败：alma api 401: login_required", "会话创建失败：登录已过期，请重新登录"},
		{"轮询 401", "消息拉取失败：alma api 401: login_required", "消息拉取失败：登录已过期，请重新登录"},
		{"轮询 404", "消息拉取失败：alma api 404: Thread not found", "消息拉取失败：未找到请求的内容"},
		{"轮询 502", "消息拉取失败：alma api 502: Bad Gateway", "消息拉取失败：服务暂时不可用，请稍后重试"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosHumanErrorText(tc.raw)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if got == tc.raw {
				t.Fatalf("英文原文不应直接进主文案：%q", got)
			}
		})
	}
}

// TestCosAskErrLineRender 渲染级守卫：抽屉错误行主文案是人话中文，
// 英文原文默认收在「查看技术详情」折叠里（不展开不出现）。
func TestCosAskErrLineRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(400).Children(func() {
			cosErrLine(c, themeLightForTest(), "消息拉取失败：alma api 404: Thread not found")
			cosErrLine(c, themeLightForTest(), "会话创建失败：alma api 401: login_required")
		})
	}, 920, 420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"消息拉取失败：未找到请求的内容",
		"会话创建失败：登录已过期，请重新登录",
		"查看技术详情",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("渲染缺 %q：\n%s", want, texts)
		}
	}
	for _, bad := range []string{
		"alma api 404: Thread not found",
		"alma api 401: login_required",
		"操作未完成，请稍后重试或联系管理员",
	} {
		if strings.Contains(texts, bad) {
			t.Fatalf("折叠默认收起时不应渲染原文/兜底 %q：\n%s", bad, texts)
		}
	}
}
