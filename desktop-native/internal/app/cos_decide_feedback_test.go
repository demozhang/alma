package app

// 审批失败反馈守卫（2026-12-28 「批准点击没反应」事故）：
// 平台管理员在 RLS 下只读（cos_platform 只有 SELECT）→ 必须明说而不是发必 500 的请求；
// 非平台管理员可写；错误文案要指路用租户账号登录。

import (
	"strings"
	"testing"
)

func TestCosWriteBlockedHint(t *testing.T) {
	if got := cosWriteBlockedHint(false); got != "" {
		t.Fatalf("非平台管理员不该拦：%q", got)
	}
	got := cosWriteBlockedHint(true)
	for _, want := range []string{"平台管理员", "只读", "租户账号", "shengbao@cos.local", "未发请求"} {
		if !strings.Contains(got, want) {
			t.Fatalf("提示缺 %q：%q", want, got)
		}
	}
}

func TestCosHTTPErrTextMentionsTenantAccount(t *testing.T) {
	got := cosHTTPErrText(500, "fallback")
	if !strings.Contains(got, "当前账号无写权限") || !strings.Contains(got, "换租户账号登录") {
		t.Fatalf("500 文案应指路换租户账号：%q", got)
	}
	if got := cosHTTPErrText(409, "冲突"); got != "冲突" {
		t.Fatalf("非 5xx 应原样：%q", got)
	}
}
