package app

// 盛包今日运营渲染守卫（2026-12-29 界面优化收尾）：首要风险置顶、结论分行、
// 阶段卡片、规则卡点与展开钮——全中文主文案、无英文残留。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosBriefPolishRender(t *testing.T) {
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })

	const tenant = "TEN-BRIEF-POLISH"
	oldOrders := cosordersSt
	cosordersSt = &cosordersState{board: &cosOrdersBoard{
		TenantID: tenant,
		Tasks: []cosOrdersTask{
			{Key: "pick", Label: "备货", Count: 8, DueToday: 2, Overdue: 1},
			{Key: "ship", Label: "发货", Count: 12, DueToday: 5},
			{Key: "accept", Label: "验收", Count: 4, DueToday: 1},
			{Key: "close", Label: "关单", Count: 3, DueToday: 0},
		},
	}}
	t.Cleanup(func() { cosordersSt = oldOrders })

	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-"}
	panel.brief = &cosBrief{}
	panel.brief.Overall.VerdictLabel = "总体良好"
	panel.brief.Overall.Summary = "今日新单 153 单、履约中 320 单，规则命中较昨日下降；" +
		"剩余问题集中在同步状态与对账补漏，按分工跟进即可。"
	panel.brief.TodayOrders.Count = 153
	panel.brief.Execution.ActiveOrders = 9796
	panel.brief.Execution.InProgress = 320
	panel.brief.Execution.SignedRate = 52.5
	panel.brief.Workflow.Total = 22010
	panel.brief.Workflow.InProgress = 540
	panel.brief.Workflow.ByRule = []cosBriefRule{
		{Rule: "R4", Title: "签收催办", InProgress: 96},
		{Rule: "R5", Title: "到货跟进", InProgress: 30},
	}
	panel.brief.Priorities = []cosBriefPriority{
		{Category: "同步", Title: "源端数据过期", Severity: "error",
			Action: "先核源端状态再决定清理或补录", Evidence: []string{"1919 条订单源端已无"}},
		{Category: "资金", Title: "对账补漏", Severity: "warn",
			Action: "按分工补录差额", Evidence: []string{"45 元差额 3 笔"}},
	}
	panel.brief.GeneratedAt = "2026-12-29T08:00:00Z"
	panel.brief.Sync.DataFresh = true

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2400).Children(func() {
			(&App{}).cosBriefContent(c, panel, themeLightForTest())
		})
	}, 1220, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "brief polish", texts, []string{
		"首要风险", "总体结论", "总体良好", "今日任务指标", "订单监控 ›",
		"备货", "8 单", "超期 1 · 今日到期 2", "发货", "12 单", "今日到期 5",
		"规则卡点（进行中）", "R4 签收催办", "96 条",
		"同步：源端数据过期", "怎么办：先核源端状态再决定清理或补录",
		"数据更新于", "新鲜度 正常",
	})
	// 首要风险置顶：在「总体结论」之前出现。
	if i, j := strings.Index(texts, "首要风险"), strings.Index(texts, "总体结论"); i < 0 || j < 0 || i > j {
		t.Errorf("首要风险应置顶（首要风险@%d 总体结论@%d）\n--- texts ---\n%s", i, j, texts)
	}
	// 结论分行：不再拼「总体：」前缀。
	cosBatch2NoLeak(t, "brief polish", texts, []string{"总体：", "severity", "evidence"})

	// 风险行点击展开：完整「怎么办」+证据出现。
	if err := tt.Click("同步：源端数据过期"); err != nil {
		t.Fatalf("click risk row: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "brief risk opened", opened, []string{"证据：1919 条订单源端已无", "问 COS 助手 ›"})
}
