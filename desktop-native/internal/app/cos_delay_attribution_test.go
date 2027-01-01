package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosDelayIP(v int) *int         { return &v }
func cosDelayFP(v float64) *float64 { return &v }

func cosDelayAttributionFixture() *cosDelayAttribution {
	d := &cosDelayAttribution{
		SchemaVersion: "shengbao.delay-attribution.v1",
		GeneratedAt:   "2027-01-01T02:50:54Z",
		BusinessDay:   "2027-01-01",
		TenantID:      "TEN-72328E3AA47C47E9",
		PluginID:      "shengbao-waylink",
	}
	d.Summary.ActiveOrders = 10399
	d.Summary.SignedOrders = 9823
	d.Summary.SignedRate = cosDelayFP(94.5)
	d.Summary.OpenOrders = 267
	d.Summary.DelayedOrders = 152
	d.Summary.DelayedRatio = cosDelayFP(56.9)
	d.Summary.MainCause = &cosDelayMainCause{Key: "ship_wait", Label: "已备货待发运（部分发货未发齐）", Count: 100, Share: cosDelayFP(65.8)}
	d.Summary.MultiRuleOrders = 4
	d.Summary.UnclassifiedOrders = 10
	d.Summary.OpenRuleCounts = map[string]int{"R3": 3, "R4": 4, "R7": 18, "R9": 0, "R10": 161, "R11": 1}
	d.Summary.R10NotOverdue = 2
	d.Summary.R9NotOverdue = 0
	d.Summary.R11Open = 1
	d.Summary.Headline = "未闭环 267 单中 152 单已延迟（56.9%）；可观测主因是「已备货待发运（部分发货未发齐）」100 单（占延迟订单 65.8%）。"
	d.Summary.KeyFindings = []string{
		"主因：已备货待发运（部分发货未发齐）100 单（占延迟订单 65.8%）；其他可观测卡点：备货未完成（未拣配）20 单、工厂直配超期 18 单、运输/签收超期 4 单、待核实 10 单。",
		"整体签收率 94.5%（已签收 9823/10399），但未闭环仍有 267 单；其中 152 单已延迟——只看整体签收率会漏掉卡在末端/计划日已过的订单。",
		"缺货/库存不足不可判定：负库存 249 行（4.5%）、阈值覆盖 5.5%、无订单↔库存占用勾稽，不参与归因占比。",
		"订单变更观测（2026-12-30→2026-12-31）：共 157 单变化，其中 12 单属于本页延迟订单；仅作叠加证据，不证明因果。",
		"源端无真实发货/签收时刻与逐单因果记录，不能计算逐环节延误小时、累计延误小时或 OTIF。",
	}
	d.Causes = []cosDelayCause{
		{Key: "ship_wait", Label: "已备货待发运（部分发货未发齐）", Stage: "发运", Count: cosDelayIP(100), Share: cosDelayFP(65.8),
			Evidence: "已拣货待发货（PICKED）且计划发货日已过仍停在已备货待发货；其中 100 单命中 R10 部分发货未发齐、0 单命中 R9。",
			Action:   "运营履约核对拆批/剩余数量与发货计划，跟仓管/供应确认剩余货发出并回读。", Owner: "运营履约", Status: "measured"},
		{Key: "prepare_wait", Label: "备货未完成（未拣配）", Stage: "备货", Count: cosDelayIP(20), Share: cosDelayFP(13.2),
			Evidence: "待备货/备货中且计划拣货日已过未完成拣货；其中 3 单命中 R3 自仓未拣配超期。",
			Action:   "仓管核实未拣配原因并完成拣配；运营履约跟进。", Owner: "仓管/运营", Status: "measured"},
		{Key: "factory_direct", Label: "工厂直配超期", Stage: "发运/供应", Count: cosDelayIP(18), Share: cosDelayFP(11.8),
			Evidence: "命中 R7：工厂直配（02）订单业务日龄超 15 天仍未完结（源端无承诺交期，按 business_date 近似）。",
			Action:   "供应经理跟进工厂/供应商确认交期与发货；运营履约同步客户。", Owner: "供应经理", Status: "measured"},
		{Key: "transit_sign", Label: "运输/签收超期", Stage: "运输/签收", Count: cosDelayIP(4), Share: cosDelayFP(2.6),
			Evidence: "命中 R4：business_date 已超 30 天仍停在 SHIPPED；源端无真实发货/签收时刻，按 business_date 近似。",
			Action:   "运营/司机催签收、查物流。", Owner: "运营+司机", Status: "measured"},
		{Key: "unclassified", Label: "待核实（证据不足以判定卡点）", Stage: "待核实", Count: cosDelayIP(10), Share: cosDelayFP(6.6),
			Evidence: "计划日已过或命中规则，但缺少可判定卡点的证据（待核实）。",
			Action:   "运营履约逐单核实计划日/状态，补齐证据后再归类。", Owner: "运营履约", Status: "measured"},
		{Key: "inventory_shortage", Label: "缺货 / 库存不足", Stage: "库存", Count: nil, Share: nil,
			Evidence: "缺货不可判定：库存余额 5478 行中负库存 249 行（4.5%）、零库存 4948 行（零库存≠缺货）；设阈值仅 302/5478 行（覆盖 5.5%）。",
			Action:   "先补 SKU 预警阈值与订单↔库存占用/分配数据；不计入延迟归因占比。", Owner: "库存接口人 / 供应 / 运营", Status: "unavailable"},
	}
	d.Scenarios = []cosDelayScenario{
		{Key: "ship_wait:R10", Scene: "已备货待发货 · 部分发货未发齐", PrimaryReason: "R10 部分发货未发齐（已发数量 < 计划数量）；且计划发货日已过仍未发运", StageLabel: "发运", Count: 100, Share: cosDelayFP(65.8), Owner: "运营履约", Evidence: "样本单号：2636079248120976-01"},
		{Key: "prepare_wait:R3", Scene: "自仓/组货到自仓 · 未拣配超期", PrimaryReason: "R3 自仓在途积压：下单超 3 天仍未拣配完成（business_date 近似）", StageLabel: "备货", Count: 3, Share: cosDelayFP(2.0), Owner: "仓管/运营"},
		{Key: "prepare_wait:plan", Scene: "待备货/备货中 · 计划拣货日已过", PrimaryReason: "计划拣货日已过仍未完成拣货（未命中 R3，或仓模式不在自仓 01/03 范围）", StageLabel: "备货", Count: 17, Share: cosDelayFP(11.2), Owner: "仓管/运营"},
		{Key: "factory_direct:R7", Scene: "工厂直配 · 业务日龄超阈值未完结", PrimaryReason: "R7 工厂直配超期（下单超 15 天仍未完结；源端无承诺交期，按 business_date 近似）", StageLabel: "发运/供应", Count: 18, Share: cosDelayFP(11.8), Owner: "供应经理"},
		{Key: "transit_sign:R4", Scene: "已发货待验收 · 发货后长期未签收", PrimaryReason: "R4 发货后长期未签收：business_date 超 30 天仍停在 SHIPPED（源端无真实发货时刻，按 business_date 近似）", StageLabel: "运输/签收", Count: 4, Share: cosDelayFP(2.6), Owner: "运营+司机"},
		{Key: "unclassified:plan", Scene: "其他 · 卡点待核实", PrimaryReason: "计划日已过或命中规则，但证据不足以判定卡点", StageLabel: "待核实", Count: 10, Share: cosDelayFP(6.6), Owner: "运营履约"},
	}
	d.Propagation = cosDelayPropagation{
		Nodes: []cosDelayNode{
			{Key: "prepare", Label: "备货（待备货 / 备货中）", Open: 53, DelayedInStage: 20, RuleHits: map[string]int{"R3": 3, "R7": 17}},
			{Key: "ship", Label: "发运（已备货待发货）", Open: 161, DelayedInStage: 100, RuleHits: map[string]int{"R10": 161}},
			{Key: "accept", Label: "运输/签收（已发货待验收 / 部分验收）", Open: 53, DelayedInStage: 4, RuleHits: map[string]int{"R4": 4, "R7": 1}},
			{Key: "delay", Label: "整体履约延期（本页口径延迟订单）", Open: 267, DelayedInStage: 152, RuleHits: map[string]int{"R3": 3, "R4": 4, "R7": 18, "R10": 161}},
		},
		Durations: []cosDelayDuration{
			{Key: "order_to_start", Label: "下单→开始拣货", AvgHours: cosDelayFP(6.8), MedianHours: cosDelayFP(2.6), Sample: 218},
			{Key: "start_to_complete", Label: "开始→完成拣货", AvgHours: cosDelayFP(1.9), MedianHours: cosDelayFP(0.0), Sample: 218},
			{Key: "order_to_complete", Label: "下单→完成拣货", AvgHours: cosDelayFP(19.2), MedianHours: cosDelayFP(9.0), Sample: 244},
			{Key: "order_to_receipt", Label: "下单→验收回单上传", AvgHours: cosDelayFP(43.7), MedianHours: cosDelayFP(39.6), Sample: 156},
		},
		DurationWindowDays:  7,
		DurationWindowStart: "2026-12-26",
		Note:                "以上为真实环节未闭环单量与规则卡点，不是逐单因果证明；源端没有真实发货/签收时刻与逐单因果记录，无法计算某环节造成多少小时延误或累计延误小时。",
	}
	d.ImpactMatrix = cosDelayImpactMatrix{
		Columns: []string{"备货", "发运", "运输/签收", "验收/核对", "关单·财务"},
		Rows: []cosDelayMatrixRow{
			{Rule: "R3", Title: "自仓在途积压（未拣配超期）", Owner: "仓管", Count: 3, Cells: map[string]int{"备货": 3}, Level: "中", Scope: "open_orders"},
			{Rule: "R7", Title: "工厂直配超期", Owner: "供应经理", Count: 18, Cells: map[string]int{"发运": 18}, Level: "中", Scope: "open_orders"},
			{Rule: "R10", Title: "部分发货未发齐", Owner: "运营履约", Count: 161, Cells: map[string]int{"发运": 161}, Level: "高", Scope: "open_orders"},
			{Rule: "R4", Title: "发货后长期未签收", Owner: "运营+司机", Count: 4, Cells: map[string]int{"运输/签收": 4}, Level: "低", Scope: "open_orders"},
			{Rule: "R11", Title: "签收/验收异常待处理", Owner: "运营+司机", Count: 1, Cells: map[string]int{"验收/核对": 1}, Level: "低", Scope: "open_orders"},
			{Rule: "R9", Title: "已拣货待发/少拣差异", Owner: "仓管/运营履约", Count: 0, Cells: map[string]int{}, Level: "", Scope: "open_orders"},
		},
		OtherRules: []cosDelayOtherRule{
			{Rule: "R1", Title: "同步状态异常（源端已无/过期）", HitCount: 1936, Owner: "数据运维", Summary: "1936 条订单在源端已不存在或过期"},
			{Rule: "R5", Title: "订单缺客户名", HitCount: 3360, Owner: "运营履约", DataQualityOnly: true},
			{Rule: "R8", Title: "父单下明细状态不一致", HitCount: 34, Owner: "运营履约"},
		},
		IntensityRule: "强度按命中单量占未闭环订单比例派生：高 ≥20%、中 ≥5%、低 >0%；— = 0 / 无命中。仅表示观测到的卡点单量，不代表因果强度。",
		Note:          "矩阵只列履约类规则（R3/R7/R10/R4/R11/R9），单量为当前未闭环订单中命中该规则的数量；其他规则（R1/R2/R5/R8 等）单列，不混进延迟归因占比。",
	}
	d.Inventory = cosDelayInventory{
		Total: 5478, Negative: 249, NegativeRate: cosDelayFP(4.5), ThresholdSet: 302, ThresholdCoverage: cosDelayFP(5.5),
		ThresholdBreach: 106, ZeroQuantity: 4948, LowNonnegative: 95, Linkable: false, StockoutRate: nil,
		Verdict: "不可判定（不参与归因占比）",
		Evidence: []string{
			"库存余额 5478 行：负库存 249 行（4.5%）、达到预警阈值 106 行、零库存 4948 行（零库存≠缺货）。",
			"设置预警阈值仅 302/5478 行（覆盖 5.5%），缺货率不可算。",
			"库存没有与订单行/仓库的占用或分配勾稽；负库存/阈值命中只是核对线索，不能直接判为某张延迟订单的缺货原因。",
		},
	}
	d.Changes = cosDelayChanges{
		DayFrom: "2026-12-30", DayTo: "2026-12-31", AvailableDays: []string{"2026-12-31", "2026-12-30", "2026-12-29", "2026-12-28"},
		Baseline: false, TotalChanged: 157, DelayedChanged: 12, JoinedComplete: true,
		Summary:      map[string]int{"total_prev": 12213, "total_cur": 12281, "changed": 157, "new": 68, "status": 83, "qty": 69, "money": 0, "field": 13, "removed": 0, "unchanged": 12124},
		DelayedItems: []cosDelayChangeItem{{ExternalID: "11094", OrderNo: "2636079248120976-01", Customer: "痴饭不疆就", Changes: []string{"status", "qty"}, ChangeType: "status"}},
	}
	d.Workflow = cosDelayWorkflow{TotalOpen: 5798, ManualPending: 5632, ByRule: []cosDelayWorkflowRule{
		{Rule: "R1", Title: "同步状态异常（源端已无/过期）", OpenInstances: 1936, ManualPending: 1936},
		{Rule: "R10", Title: "部分发货未发齐", OpenInstances: 49, ManualPending: 49},
	}}
	d.Orders = []cosDelayOrder{
		{
			ExternalID: "11094", OrderNo: "2636079248120976-01", Customer: "痴饭不疆就", Goods: "【痴饭不疆就】专属链接【WLZT】",
			FulfillmentStatus: "PICKED", Stage: "to_ship", StageLabel: "已备货待发货", WarehouseMode: "01", WarehouseModeLabel: "自仓配送",
			BusinessDate: "2026-12-27", AgeDays: cosDelayIP(5), PlannedPickingDate: "2026-12-27", PlannedShipDate: "2026-12-27",
			OverdueDays: 5, OverdueBasis: "计划发货日 2026-12-27 已过 5 天，仍停在已备货待发货",
			PrimaryCause: "ship_wait", PrimaryCauseLabel: "已备货待发运（部分发货未发齐）",
			RuleHits:       []cosDelayRuleHit{{Rule: "R10", Title: "部分发货未发齐", Severity: "warn"}},
			SnapshotChange: &cosDelaySnapshotChange{Changes: []string{"qty"}, ChangeType: "qty", DayFrom: "2026-12-30", DayTo: "2026-12-31"},
			Evidence: []string{
				"业务日 2026-12-27（已 5 天；business_date 近似，不是真实发货/签收时刻）",
				"当前阶段：已备货待发货（PICKED） · 自仓配送（01）",
				"延迟依据：计划发货日 2026-12-27 已过 5 天，仍停在已备货待发货（超期 5 天）",
				"命中 R10 部分发货未发齐；订单变更观测：2026-12-30→2026-12-31 变化 qty（仅观测到变化，不能证明是延迟原因）",
			},
			Owner: "运营履约",
		},
		{
			ExternalID: "6948", OrderNo: "2218394238258832-01", Customer: "王嘉卤", Goods: "【王嘉卤】餐盒专属链接【WL】",
			FulfillmentStatus: "SHIPPED", Stage: "shipped", StageLabel: "已发货待验收", WarehouseMode: "03", WarehouseModeLabel: "组货到自仓",
			BusinessDate: "2026-12-01", AgeDays: cosDelayIP(31), PlannedPickingDate: "2026-12-01", PlannedShipDate: "2026-12-01",
			OverdueDays: 1, OverdueBasis: "命中 R4：business_date 已超 30 天仍停在 SHIPPED（源端无真实发货时刻，按 business_date 近似）",
			PrimaryCause: "transit_sign", PrimaryCauseLabel: "运输/签收超期",
			RuleHits: []cosDelayRuleHit{{Rule: "R4", Title: "发货后长期未签收", Severity: "warn", ThresholdDays: cosDelayIP(30), OverdueDays: cosDelayIP(1)}},
			Evidence: []string{"命中 R4 发货后长期未签收（阈值 30 天，按 business_date 已超 1 天）"},
			Owner:    "运营+司机",
		},
	}
	d.OrdersTotal = 152
	d.OrdersLimit = 12
	d.Definitions = []string{
		"延迟订单 = 未闭环订单中，当前环节的下一计划里程碑已过，或命中 R3/R4/R7 超期规则。",
		"缺货/库存不足不参与占比：系统没有订单↔库存占用勾稽，预警阈值覆盖不足，缺货率不可算。",
	}
	d.Caveats = []string{
		"R3/R4/R7 的超期天数按 business_date 近似（源端无真实阶段进入/离开时刻）。",
		"源端无真实发货/签收时刻与逐单因果记录，不能计算逐环节延误小时、累计延误小时或 OTIF。",
	}
	return d
}

func TestCosDelayAttributionRender(t *testing.T) {
	oldSt := cosDelaySt
	t.Cleanup(func() { cosDelaySt = oldSt })
	const tenant = "TEN-DELAY-RENDER"
	cosDelaySt = &cosDelayAttributionState{tenant: tenant, data: cosDelayAttributionFixture()}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-", section: cosSecAnalysis}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1300).Height(9000).Children(func() {
			(&App{}).cosDelayAttributionContent(c, panel, themeLightForTest())
		})
	}, 1320, 9020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "delay render", texts, []string{
		"延迟归因与异常传导", "只读", "业务日 2027-01-01",
		"延迟不是结果，先找到真正卡点",
		"未闭环 267 单中 152 单已延迟（56.9%）", "已备货待发运（部分发货未发齐）",
		"未闭环订单", "267 单", "在用 10399 单", "已签收 9823 单（94.5%）", "延迟订单", "152 单", "占未闭环 56.9%",
		"多因叠加", "4 单", "缺货归因", "不可判定",
		"延迟原因分布（按卡点环节 / 规则）", "主因", "100 单", "占延迟订单 65.8%",
		"缺货 / 库存不足", "不参与归因占比", "5.5%", "249", "4.5%", "302", "4948",
		"典型场景拆解", "已备货待发货 · 部分发货未发齐", "部分发货未发齐（已发数量 < 计划数量）", "影响环节", "占比", "65.8%",
		"异常传导链（真实环节分布）", "未闭环 53 单", "其中延迟 20 单", "卡点：R3×3 · R7×17",
		"实测环节耗时", "下单→开始拣货", "6.8 小时", "样本 218 条", "无法计算",
		"异常影响矩阵", "异常类型", "R10 部分发货未发齐", "161", "高", "R9 已拣货待发/少拣差异", "—",
		"其他异常（不直接构成延迟，单列不混入占比）", "R5 订单缺客户名：3360 单", "数据质量",
		"未超计划日但命中履约异常（不计入延迟占比）", "R10 部分发货未发齐 2 单", "R11 签收/验收异常 1 单",
		"叠加证据：订单变更与流程卡点", "最近一对快照 2026-12-30→2026-12-31", "157 单变化", "12 单属于本页延迟订单",
		"2636079248120976-01 · 变化：status/qty", "流程在办 5798 条，其中人工待处理 5632 条", "不等于延迟原因",
		"可复核证据订单（2 / 152", "首要原因：已备货待发运（部分发货未发齐）", "超期 5 天",
		"阶段：已备货待发货", "自仓配送", "业务日：2026-12-27（已 5 天）", "订单变更观测", "建议责任：运营履约",
		"口径与数据边界", "缺货率不可算", "不能计算逐环节延误小时",
	})
	cosBatch2NoLeak(t, "delay render", texts, []string{"ship_wait", "factory_direct", "transit_sign", "measured", "unavailable", "null", "<nil>"})
}

func TestCosDelayAttributionEmptyAndError(t *testing.T) {
	oldSt := cosDelaySt
	t.Cleanup(func() { cosDelaySt = oldSt })
	const tenant = "TEN-DELAY-EMPTY"
	empty := &cosDelayAttribution{BusinessDay: "2027-01-01"}
	empty.Summary.Headline = "当前没有未闭环订单。"
	empty.Causes = []cosDelayCause{{Key: "inventory_shortage", Label: "缺货 / 库存不足", Stage: "库存", Status: "unavailable",
		Evidence: "缺货不可判定：库存余额 0 行，阈值覆盖 —，无订单↔库存勾稽。", Action: "先补数据；不计入占比。", Owner: "库存接口人"}}
	empty.Changes.Baseline = true
	empty.Inventory.Verdict = "不可判定（不参与归因占比）"
	cosDelaySt = &cosDelayAttributionState{tenant: tenant, data: empty}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-", section: cosSecAnalysis}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(3000).Children(func() { (&App{}).cosDelayAttributionContent(c, panel, themeLightForTest()) })
	}, 1220, 3020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "delay empty", texts, []string{
		"当前没有未闭环订单。", "当前没有可拆解的延迟场景。", "当前没有可列出的延迟订单。",
		"订单快照暂无可比基线", "不展示变化结论", "不可判定", "不参与归因占比",
	})
	cosBatch2NoLeak(t, "delay empty", texts, []string{"100 单", "65.8%", "157 单变化"})

	// 错误态：真实错误 + 重试按钮；不伪造数据。
	cosDelaySt = &cosDelayAttributionState{tenant: tenant, err: "这个页面暂时没有可用的订单数据。延迟归因目前只支持盛包（WayLink）的订单；如果已经开通，可能是服务还没恢复，可以稍后点「重试」。"}
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(600).Children(func() { (&App{}).cosDelayAttributionContent(c, panel, themeLightForTest()) })
	}, 1220, 620)
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	cosBatch2Want(t, "delay error", texts2, []string{"这个页面暂时没有可用的订单数据", "延迟归因目前只支持盛包（WayLink）的订单", "重试"})
	cosBatch2NoLeak(t, "delay error", texts2, []string{"未闭环 267 单", "157 单变化", "当前租户", "数据源", "订单专属"})
}

func TestCosDelayAttributionTabsWired(t *testing.T) {
	for _, path := range []string{"cos_ia_pages.go", "cos_workbench_analysis_view.go"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, want := range []string{`{"delay", "延迟归因"}`, `a.cosDelayAttributionContent(c, s, p)`} {
			if !strings.Contains(src, want) {
				t.Errorf("%s 缺 %q", path, want)
			}
		}
	}
	b, _ := os.ReadFile("cos_workbench_analysis_view.go")
	for _, want := range []string{`case "delay":`, `"延迟归因"`, `cosDelayGet()`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("cos_workbench_analysis_view.go 缺 %q", want)
		}
	}
	b, _ = os.ReadFile("cos_sections.go")
	if !strings.Contains(string(b), "a.cosDelayAttributionEnsure(s)") {
		t.Error("cos_sections.go 刷新分发未接入延迟归因")
	}

	// 真实「工作台 · 分析」外壳：tab=delay 时渲染我们的内容，标题带真实业务日。
	oldSt, oldIA := cosDelaySt, cosIASt
	t.Cleanup(func() { cosDelaySt, cosIASt = oldSt, oldIA })
	const tenant = "TEN-DELAY-WBA"
	cosDelaySt = &cosDelayAttributionState{tenant: tenant, data: cosDelayAttributionFixture()}
	cosIASt = &cosIAState{tenant: tenant, analysisTab: "delay"}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "wba-", section: cosSecAnalysis}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1300).Height(9000).Children(func() { (&App{}).cosWorkbenchAnalysisView(c, panel, themeLightForTest()) })
	}, 1320, 9020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "delay wba", texts, []string{
		"分析", "当前页签：延迟归因 · 业务日 2027-01-01", "页签：延迟归因",
		"延迟归因与异常传导", "未闭环 267 单中 152 单已延迟",
	})
	// 子页签下拉里仍能切回运营 KPI（7 个页签收进下拉，不丢页）。
	if err := tt.Click("页签：延迟归因"); err != nil {
		t.Fatalf("open 页签 dropdown: %v", err)
	}
	tt.Frame()
	if menu := strings.Join(tt.Texts(), "\n"); !strings.Contains(menu, "运营 KPI") || !strings.Contains(menu, "延迟归因") {
		t.Errorf("页签下拉应含运营 KPI 与延迟归因\n%s", menu)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
}

func TestCosDelayAttributionClient(t *testing.T) {
	fx := cosDelayAttributionFixture()
	body, err := json.Marshal(fx)
	if err != nil {
		t.Fatal(err)
	}
	var gotReq string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReq = r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "TEN-NO") {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"code":"PLUGIN_NOT_FOUND","detail":"plugin not found"}`)
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "owner"}
	d, err := c.delayAttribution()
	if err != nil {
		t.Fatalf("delayAttribution err: %v", err)
	}
	if gotReq != "GET /v1/tenants/TEN-X/app-plugins/shengbao-waylink/delay-attribution?limit=12" {
		t.Errorf("请求不匹配：%s", gotReq)
	}
	if d.SchemaVersion != "shengbao.delay-attribution.v1" || d.Summary.DelayedOrders != 152 ||
		d.Summary.MainCause == nil || d.Summary.MainCause.Key != "ship_wait" {
		t.Errorf("解析异常：%+v", d.Summary)
	}
	if len(d.Causes) != 6 || d.Causes[5].Count != nil || d.Causes[5].Status != "unavailable" {
		t.Errorf("不可判定字段解析异常：%+v", d.Causes)
	}
	if len(d.Orders) != 2 || d.Orders[0].SnapshotChange == nil || len(d.Orders[0].RuleHits) != 1 {
		t.Errorf("证据订单解析异常：%+v", d.Orders)
	}
	if d.Propagation.Durations[0].AvgHours == nil || *d.Propagation.Durations[0].AvgHours != 6.8 || d.Propagation.Durations[0].Sample != 218 {
		t.Errorf("实测耗时解析异常：%+v", d.Propagation.Durations[0])
	}
	c.tenant = "TEN-NO"
	_, err = c.delayAttribution()
	if err == nil || !strings.Contains(err.Error(), "暂时没有可用的订单数据") {
		t.Errorf("404 应说明暂时没有可用的订单数据，得到：%v", err)
	}
}
