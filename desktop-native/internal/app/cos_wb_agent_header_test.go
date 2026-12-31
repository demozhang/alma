package app

// Orca 代理消息头 / Re: 主题对齐：截图里的「智能开发·commitment-os Re: …」在
// 我们的数据里只能落到真实的代理名 + 真实首条用户消息，不编造 bot-mail 主题。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosWBAgentMessageHeaderUsesRealThreadSubject(t *testing.T) {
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
	for _, want := range []string{roleLabel + " Agent", "Re: 请查今天订单 和异常"} {
		if !strings.Contains(texts, want) {
			t.Errorf("助手消息头缺 %q：%s", want, texts)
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
}
