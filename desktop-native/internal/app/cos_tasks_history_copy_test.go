package app

import (
	"strings"
	"testing"
)

// 「智能体团队 · 会话」文案回归：后端 History 里的原始 action 码、agent: 账号和工程文案
// 不能直接显示给用户；连续 4 次每日催办合并成一行。
func TestCosTasksSessionCopyPlainLanguage(t *testing.T) {
	in := cosBoardInstance{
		ID: "W-RAW", RuleID: "R10", Status: "in_progress", CanAdvance: true,
		History: []cosBoardHistoryItem{
			{At: "2026-12-27T10:23:50Z", Actor: "agent:shengbao-fulfillment", Action: "created", ToStep: "ops_confirm_remaining", Note: "命中 R10，按 R10 部分发货未发齐闭环 建实例"},
			{At: "2026-12-27T10:24:30Z", Actor: "agent:shengbao-fulfillment", Action: "agent_chased", Note: "履约值班 Agent 在 #订单·履约 平台内催办（累计第 1 次）"},
			{At: "2026-12-27T16:01:00Z", Actor: "agent:shengbao-fulfillment", Action: "agent_chased", Note: "履约值班 Agent 在 #订单·履约 平台内催办（累计第 2 次）"},
			{At: "2026-12-28T16:07:55Z", Actor: "agent:shengbao-fulfillment", Action: "agent_chased", Note: "履约值班 Agent 在 #订单·履约 平台内催办（累计第 3 次）"},
			{At: "2026-12-29T16:06:54Z", Actor: "agent:shengbao-fulfillment", Action: "agent_chased", Note: "履约值班 Agent 在 #订单·履约 平台内催办（累计第 4 次）"},
		},
	}
	got := cosTasksSessionOf(in)
	if len(got) != 2 {
		t.Fatalf("会话条数 = %d，want 2（创建 1 条 + 4 次催办合并 1 条）：%+v", len(got), got)
	}
	if got[0].Who != "履约值班 Agent" {
		t.Errorf("创建记录 Who = %q，want 履约值班 Agent", got[0].Who)
	}
	if got[0].Text != "命中规则 R10（部分发货未发齐闭环），已创建跟进任务。" {
		t.Errorf("创建记录 = %q", got[0].Text)
	}
	if got[1].Who != "履约值班 Agent" {
		t.Errorf("催办记录 Who = %q，want 履约值班 Agent", got[1].Who)
	}
	if got[1].Text != "在 #订单·履约 催办（累计第 4 次）。" {
		t.Errorf("催办记录 = %q", got[1].Text)
	}
	joined := got[0].Text + "\n" + got[1].Text
	for _, bad := range []string{"agent:", "created", "agent_chased", "建实例", "平台内催办", "ops_confirm_remaining"} {
		if strings.Contains(joined, bad) {
			t.Errorf("会话时间线仍暴露原始值 %q：\n%s", bad, joined)
		}
	}
}

// 其余常见 History 备注的人话改写：不丢事实，不暴露字段名/动作码；中文动作保留动作名。
func TestCosTasksHistoryEntryText(t *testing.T) {
	in := cosBoardInstance{ID: "W-2", RuleID: "R4", Status: "in_progress"}
	cases := []struct {
		name   string
		action string
		note   string
		want   string
	}{
		{"签收回读关单", "closed", "订单 fulfillment_status=SIGNED，回读自动关单", "订单在源端已签收，系统回读后自动关单。"},
		{"发货事实自动推进", "advanced", "waylink 源侧发货事实 shipped_qty=20.0，物流确认自动推进（替代人点击）", "源端回读已发货 20，物流确认自动推进（系统自动处理，无需人工点击）。"},
		{"暂结", "superseded", "规则口径已调整（不算解决）", "规则口径已调整（不算解决）。"},
		{"中文动作加备注", "催办", "已通知盛包仓管", "催办：已通知盛包仓管。"},
		{"规则负责人同步", "owner_synced", "规则管理更新负责人/账号，同步到进行中实例", "规则管理里更新了负责人/账号，已同步到进行中的任务。"},
		{"未登记内部码不暴露", "some_new_code", "", "任务动态。"},
		{"中文动作无备注", "回读闭单", "", "回读闭单。"},
	}
	for _, tc := range cases {
		h := cosBoardHistoryItem{At: "2026-12-30T00:00:00Z", Actor: "agent:shengbao-fulfillment", Action: tc.action, Note: tc.note}
		if got := cosTasksHistoryEntryText(h, in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCosTasksHistoryActorName(t *testing.T) {
	cases := map[string]string{
		"agent:shengbao-fulfillment":    "履约值班 Agent",
		"approval:APV-D44036884FFE4DC0": "审批",
		"USR-F50641BBED65":              "系统",
		"":                              "系统",
		"user":                          "你",
		"scheduler":                     "定时调度",
		"盛包财务":                          "盛包财务",
	}
	for in, want := range cases {
		if got := cosTasksHistoryActorName(in); got != want {
			t.Errorf("actor %q → %q, want %q", in, got, want)
		}
	}
}

// 我的工作（role-home）内嵌的智能体团队会话使用同一套文案层，不重复暴露原始码。
func TestCosRoleHomeSessionCopyPlainLanguage(t *testing.T) {
	in := cosBoardInstance{
		ID: "W-RH", RuleID: "R10", Status: "in_progress", CanAdvance: true,
		History: []cosBoardHistoryItem{
			{At: "2026-12-27T10:23:50Z", Actor: "agent:shengbao-fulfillment", Action: "created", Note: "命中 R10，按 R10 部分发货未发齐闭环 建实例"},
			{At: "2026-12-27T10:24:30Z", Actor: "agent:shengbao-fulfillment", Action: "agent_chased", Note: "履约值班 Agent 在 #订单·履约 平台内催办（累计第 1 次）"},
			{At: "2026-12-28T16:07:55Z", Actor: "agent:shengbao-fulfillment", Action: "agent_chased", Note: "履约值班 Agent 在 #订单·履约 平台内催办（累计第 2 次）"},
		},
	}
	got := cosRoleHomeSessionOf(in, cosAlertRule{Rule: "R10", Title: "部分发货未发齐", Count: 5})
	joined := ""
	for _, e := range got {
		joined += e.Who + "：" + e.Text + "\n"
	}
	for _, bad := range []string{"agent:", "created", "agent_chased", "建实例", "平台内催办"} {
		if strings.Contains(joined, bad) {
			t.Errorf("我的工作会话仍暴露原始值 %q：\n%s", bad, joined)
		}
	}
	if !strings.Contains(joined, "命中规则 R10（部分发货未发齐闭环），已创建跟进任务。") {
		t.Errorf("我的工作会话缺人话创建记录：\n%s", joined)
	}
	if !strings.Contains(joined, "在 #订单·履约 催办（累计第 2 次）。") {
		t.Errorf("我的工作会话缺合并后的催办记录：\n%s", joined)
	}
}
