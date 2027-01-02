package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// UVD-OS-02：排布风险汇总从文字行改为 4 张指标卡 + 两行列表格，数字不漏。
func TestCosPlanSummaryCardsAndTable(t *testing.T) {
	d := &cosPlanTasksResp{
		Source: "prod-plan-tasks", Day: "2026-12-29",
		Counts: cosPlanCounts{
			Total: 42, Changed: 5, Conflict: 2, BillingWarn: 3, NoCoords: 1,
			ImportDupGroups: 0, DupMoveGroups: 1, DpAll: 38, DispatchAll: 4,
			UnassignedLive: 6, CancelledEmpty: 2, StaleDpCount: 3,
			LatestBatchID: 1649, LatestDpCount: 27, StaleBatchIDs: []int{1647, 1645},
			ChangedSrc: map[string]int{"plan_tune_rebalance": 4, "import": 1},
		},
		Rows: []cosPlanTaskRow{{TaskNo: "DP-261229-001", Matched: false}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(720).Children(func() {
			(&App{}).cosPlanSummaryCard(c, themeLightForTest(), d)
		})
	}, 740, 900)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"排布风险汇总", "数据源 prod-plan-tasks",
		"总任务", "42", "已变更", "5", "冲突", "2", "计费告警", "3",
		"无坐标", "未匹配（实时）", "1", "未派车", "6", "DP 任务", "38", "调度任务", "4",
		"导入重复组", "同车重复组", "取消空单",
		"1649（DP 27 单） · 旧批次 DP 3 单 · 旧批次 ID：1647、1645",
		"变更来源", "plan_tune_rebalance 4", "import 1",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("排布风险汇总缺 %q\n%s", want, texts)
		}
	}
	// 旧长文字行已移除（数字不再挤在两句灰字里）。
	if strings.Contains(texts, "总任务 42 · 已变更 5") || strings.Contains(texts, "DP 任务 38 · 调度任务 4") {
		t.Errorf("旧文字墙仍在：\n%s", texts)
	}
}
