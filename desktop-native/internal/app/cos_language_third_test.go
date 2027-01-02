package app

import (
	"strings"
	"testing"
)

// 第三批通用基线：任务中心、角色首页、工作台右栏等共用同一套展示规则，
// 面向所有客户应用，不依赖租户、岗位名称或具体业务数据。
func TestCosPlainTextThirdBatchMappingsAreSharedAcrossApps(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"履约值班 Agent 在跟进", "履约值班助手 在跟进"},
		{"智能体团队", "处理团队"},
		{"已回读闭单", "已核对完成"},
		{"回读闭单", "核对后完成"},
		{"Agent 跟进中", "跟进中"},
		{"待回读", "等平台核对"},
		{"Agent 自动改进", "系统整理的问题"},
		{"Agent 改进", "问题整理"},
		{"订单巡检 Bot", "订单巡检助手"},
		{"查看研判", "查看建议"},
		{"AI 研判失败", "系统分析失败"},
		{"根因分析", "原因分析"},
		{"未闭环自动委托 3 件", "未完成的自动委托 3 件"},
		{"写入审计", "记录操作"},
	}
	for _, tc := range cases {
		got := cosPlainText(tc.raw)
		if got != tc.want {
			t.Errorf("cosPlainText(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if hits := cosPlainBannedIn(got); len(hits) > 0 {
			t.Errorf("cosPlainText(%q) 结果仍含内部说法 %v：%q", tc.raw, hits, got)
		}
		if again := cosPlainText(got); again != got {
			t.Errorf("cosPlainText 不幂等：%q -> %q -> %q", tc.raw, got, again)
		}
	}
}

func TestCosTasksPlainLabelsTeamAndEvidence(t *testing.T) {
	waiting := cosBoardInstance{
		ID: "WF-ALPHA", RuleID: "R10", WorkflowName: "R10 部分发货未发齐闭环",
		Status: "in_progress", Owner: "运营履约", CurrentStep: "confirm_rest",
		AgentStateLabel: "Agent 跟进中", CloseReasonLabel: "源端回读满足，自动闭单",
		Steps:     []cosBoardStep{{Key: "confirm_rest", Name: "确认剩余发货", Owner: "运营履约", Hint: "Agent 跟催后回读"}},
		BreakInfo: &cosBoardBreak{Rule: "R10", Reason: "源端回读显示尚未发齐"},
		History: []cosBoardHistoryItem{{
			At: "2026-12-30T03:00:00Z", Actor: "履约值班 Agent", Action: "回读闭单", Note: "",
		}},
	}
	if got := cosTasksStatusLabel(waiting); got != "跟进中" {
		t.Errorf("in_progress 缺少人工步骤时状态 = %q, want 跟进中", got)
	}
	if got := cosTasksStatusLabel(cosBoardInstance{Status: "in_progress", CanAdvance: true}); got != "待你处理" {
		t.Errorf("等待本人确认时状态 = %q, want 待你处理", got)
	}
	if got := cosTasksStatusLabel(cosBoardInstance{Status: "closed", CloseReasonLabel: "源端回读满足"}); got != "已核对完成" {
		t.Errorf("平台核对后完成时状态 = %q, want 已核对完成", got)
	}
	if got := cosTasksStatusLabel(cosBoardInstance{Status: "closed", CloseReasonLabel: "人工取消"}); got != "已关闭" {
		t.Errorf("非核对完成时状态 = %q, want 已关闭", got)
	}
	for _, m := range cosTasksTeamOf(waiting, "运营经理") {
		text := m.Name + " " + m.Role + " " + m.State
		if hits := cosPlainBannedIn(text); len(hits) > 0 {
			t.Errorf("处理团队仍含内部说法 %v：%q", hits, text)
		}
		if strings.Contains(text, "智能体团队") || strings.Contains(text, "待回读") {
			t.Errorf("处理团队文案未清理：%q", text)
		}
	}
	evidence := cosTasksEvidenceOf(waiting)
	for _, want := range []string{"处理建议：", "当前进度：跟进中", "结束原因：平台数据核对满足，自动结束", "进展记录：", "履约值班助手"} {
		if !strings.Contains(evidence, want) {
			t.Errorf("证据块缺日常文案 %q\n%s", want, evidence)
		}
	}
	for _, bad := range []string{"待回读", "源端", "回读", "闭单", "智能体", "Agent"} {
		if strings.Contains(evidence, bad) {
			t.Errorf("证据块仍含内部说法 %q\n%s", bad, evidence)
		}
	}
	entry := cosTasksHistoryEntryText(waiting.History[0], waiting)
	if hits := cosPlainBannedIn(entry); len(hits) > 0 {
		t.Errorf("历史动作仍含内部说法 %v：%q", hits, entry)
	}
	if strings.Contains(entry, "回读闭单") {
		t.Errorf("历史动作不应保留旧动作名：%q", entry)
	}
}

func TestCosWorkbenchStatusLabelsForEveryApp(t *testing.T) {
	cases := []struct {
		item cosWorkInboxItem
		want string
	}{
		{cosWorkInboxItem{Kind: "card", State: "todo"}, "需要你决定"},
		{cosWorkInboxItem{Kind: "flow", State: "waiting"}, "等结果"},
		{cosWorkInboxItem{Kind: "flow", State: "done"}, "已完成"},
		{cosWorkInboxItem{Kind: "agent_improvement", State: "todo"}, "处理中"},
	}
	for _, tc := range cases {
		got := cosWBItemStatusLabel(tc.item)
		if got != tc.want {
			t.Errorf("cosWBItemStatusLabel(%+v) = %q, want %q", tc.item, got, tc.want)
		}
		if hits := cosPlainBannedIn(got); len(hits) > 0 {
			t.Errorf("状态标签仍含内部说法 %v：%q", hits, got)
		}
	}
	for _, s := range []string{
		cosWBFocusLine(2, 3, 4, 5),
		cosWBFocusLine(0, 3, 4, 0),
		cosWBFocusLine(0, 0, 0, 0),
	} {
		if hits := cosPlainBannedIn(s); len(hits) > 0 {
			t.Errorf("首页摘要仍含内部说法 %v：%q", hits, s)
		}
	}
}
