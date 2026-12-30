package app

// 「全部任务」按 Orca BotItemsList/Row 重排的守卫（2026-12-31 创始人截图：「排版按照 orca 源代码修改」）。
// 列表不再画六列表格：按 Orca 状态分组（待你处理/Agent 跟进中/已回读闭单/已关闭/已替代），
// 组内行保持原顺序；组头 28px/12px semibold muted + 计数。UI 渲染在 cos_tasks_center_test.go 里守。

import (
	"strings"
	"testing"
)

func TestCosTasksGroupRowsOrcaOrder(t *testing.T) {
	insts := []cosBoardInstance{
		{ID: "S", Status: "superseded"},
		{ID: "C2", Status: "closed"},
		{ID: "A2", Status: "in_progress"}, // Agent 跟进中
		{ID: "T2", Status: "in_progress", CanAdvance: true},
		{ID: "R", Status: "closed", CloseReasonLabel: "源端回读关单"},
		{ID: "T1", Status: "in_progress", CanAdvance: true},
		{ID: "C1", Status: "closed"},
		{ID: "X", Status: "mystery"}, // 未收录状态 → 最后
	}
	groups := cosTasksGroupRows(insts)
	want := []struct {
		label string
		ids   []string
	}{
		{"待你处理", []string{"T2", "T1"}},
		{"Agent 跟进中", []string{"A2"}},
		{"已回读闭单", []string{"R"}},
		{"已关闭", []string{"C2", "C1"}},
		{"已替代", []string{"S"}},
		{"其他", []string{"X"}},
	}
	if len(groups) != len(want) {
		t.Fatalf("分组数 = %d，希望 %d：%+v", len(groups), len(want), groups)
	}
	for i, w := range want {
		g := groups[i]
		if g.Label != w.label {
			t.Errorf("分组[%d] 标签 = %q，希望 %q（Orca 顺序：待你处理 → 跟进中 → 已回读闭单 → 已关闭 → 已替代）", i, g.Label, w.label)
		}
		ids := make([]string, 0, len(g.Items))
		for _, it := range g.Items {
			ids = append(ids, it.ID)
		}
		if strings.Join(ids, ",") != strings.Join(w.ids, ",") {
			t.Errorf("分组 %q 组内顺序 = %v，希望 %v（不重排不丢行）", g.Label, ids, w.ids)
		}
	}
	if cosTasksGroupRows(nil) == nil {
		// nil 输入返回空切片即可（nil 也安全）；这里只确认不 panic。
		_ = t
	}
}

func TestCosTasksRowTitleStripsOnlyOwnRulePrefix(t *testing.T) {
	cases := []struct {
		rule, title, want string
	}{
		{"R10", "R10 部分发货未发齐闭环", "部分发货未发齐闭环"},
		{"R10", "R10：部分发货未发齐闭环", "部分发货未发齐闭环"},
		{"R1", "R10 部分发货未发齐闭环", "R10 部分发货未发齐闭环"}, // R1 不能误剥离 R10
		{"R4", "发货后长期未签收跟进", "发货后长期未签收跟进"},
		{"R10", "R10", "R10"}, // 只有规则号时保留，不显示空标题
		{"", "部分发货未发齐闭环", "部分发货未发齐闭环"},
	}
	for _, tc := range cases {
		in := cosBoardInstance{RuleID: tc.rule, WorkflowName: tc.title}
		if got := cosTasksRowTitle(tc.rule, in); got != tc.want {
			t.Errorf("rule=%q title=%q -> %q，希望 %q（左侧已显示规则号，只去掉重复前缀）",
				tc.rule, tc.title, got, tc.want)
		}
	}
}
