package app

// 审批失败反馈守卫（2026-12-28 「批准点击没反应」事故）：
// 方案 C 后平台管理员在租户子路径可写（后端走 cos_app + tenant ctx）；若仍遇 500，
// 错误文案要指路（换租户账号/看服务端日志），且不被刷新吞掉（cosDecide 失败不再 cosFetchInto）。

import (
	"strings"
	"testing"
)

func TestCosHTTPErrTextMentionsTenantAccount(t *testing.T) {
	got := cosHTTPErrText(500, "fallback")
	if !strings.Contains(got, "当前账号无写权限") || !strings.Contains(got, "换租户账号登录") {
		t.Fatalf("500 文案应指路换租户账号：%q", got)
	}
	if got := cosHTTPErrText(409, "冲突"); got != "冲突" {
		t.Fatalf("非 5xx 应原样：%q", got)
	}
}

func TestCosCanDecideOwnerOrOps(t *testing.T) {
	cases := []struct {
		role string
		want bool
	}{{"owner", true}, {"ops", true}, {"viewer", false}, {"", true}, {"guest", false}}
	for _, tc := range cases {
		c := &cosClient{role: tc.role}
		if got := c.cosCanDecide(); got != tc.want {
			t.Fatalf("role %q cosCanDecide=%v want %v", tc.role, got, tc.want)
		}
	}
	// 规则提案仍只给 owner（ops 不能改规则参数）。
	if (&cosClient{role: "ops"}).cosCanApprove() {
		t.Fatalf("ops 不应拥有 cosCanApprove（规则提案/改规则仅 owner）")
	}
}

func TestCosRoleDisplayPrefersCustomRoleLabel(t *testing.T) {
	if got := (&cosClient{role: "ops", roleLabel: "财务经理"}).cosRoleDisplay(); got != "财务经理" {
		t.Fatalf("自定义角色名应优先显示：%q", got)
	}
	if got := (&cosClient{role: "ops"}).cosRoleDisplay(); got != "ops" {
		t.Fatalf("没有 role_label 时回落基础角色：%q", got)
	}
	if got := (&cosClient{role: "owner", roleLabel: "所有者", platform: true}).cosRoleDisplay(); got != "平台管理员·owner" {
		t.Fatalf("平台管理员保留平台标签：%q", got)
	}
}
