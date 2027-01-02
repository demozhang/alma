package app

// 会话格式对齐 Orca NativeChatAssistantMessageRow（2027-01-02 创始人反馈「对话的格式和风格跟
// Orca 比差很远」）：助手回复不再画「代理名 + Re: 主题」的重复标题行，只留一条 slim 工作状态行；
// 会话主题（首条真实用户消息）仍由 cosWBThreadSubject 供本地会话标题使用，不编造主题。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosWBAssistantRowIsSlimWithoutRepeatedHeader(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "agh-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	role := wi.role
	wb.chat[role] = []cosWorkChatMsg{
		{RoleKey: role, Role: "user", Text: "请查今天订单\n和异常"},
		{RoleKey: role, Role: "assistant", Text: "好的", StartedAt: 1000, WorkedSeconds: 2},
	}
	msg := wb.chat[role][1]
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(736).Children(func() {
			(&App{}).cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, role, 1, "")
		})
	}, 736, 300)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	roleLabel := strings.TrimSpace(cosWBChatRoleLabel(panel))
	if roleLabel == "" {
		t.Fatal("测试前提：应能取到当前代理名")
	}
	// 回复本体只有 slim 状态行 + 正文；不再重复代理名与 Re: 主题。
	for _, bad := range []string{"Re:", roleLabel} {
		if strings.Contains(texts, bad) {
			t.Errorf("助手回复不应再有重复标题行 %q：%s", bad, texts)
		}
	}
	for _, want := range []string{"工作了 2 秒", "好的"} {
		if !strings.Contains(texts, want) {
			t.Errorf("助手回复缺 %q：%s", want, texts)
		}
	}
	if got := cosWBThreadSubject(wb, role, 1); got != "请查今天订单 和异常" {
		t.Errorf("主题 = %q，want 首条真实用户消息", got)
	}
	noUser := &cosWBState{chat: map[string][]cosWorkChatMsg{
		role: {{RoleKey: role, Role: "assistant", Text: "没有用户问题"}},
	}}
	if got := cosWBThreadSubject(noUser, role, 0); got != "" {
		t.Errorf("没有用户消息时不应凭空产生主题，got %q", got)
	}
	// 本地会话标题仍复用同一份真实主题（截 32 字）。
	local := &cosWBState{
		sessionID: "local:one",
		chat: map[string][]cosWorkChatMsg{
			role: {{RoleKey: role, Role: "user", Text: "请查今天订单\n和异常"}},
		},
	}
	if got := cosWBThreadTitle(local, role); got != "请查今天订单 和异常" {
		t.Errorf("本地会话标题 = %q，want 真实首条用户消息", got)
	}
}
