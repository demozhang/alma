package app

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// ① 无人车统一工作台：主区=无人车运营 Agent 会话（值班摘要+统一 composer），右栏 activity bar
// 默认「今日运营」模块；不出现盛包岗位 Agent / 流程看板 / 需要你 0 / 订单中心 / 客户 / 库存 / 自动调度。
func TestCosUVDWorkbenchShellRendersUnifiedTemplate(t *testing.T) {
	oldUnmanned, oldOps, oldMain := cosUnmannedSt, cosOpsAlertsSt, cosMainSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt, cosMainSt = oldUnmanned, oldOps, oldMain })
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD",
		tasks: &cosPlatformTasks{
			Day: "2026-12-30", Total: 463,
			Counts: map[string]int{"enroute": 1, "completed": 227, "cancelled": 181, "planned": 6},
			Items:  []cosPlatformTask{{TaskNo: "T-1", Status: "enroute", Origin: "A", Dest: "B", PlateNo: "鲁B30054T", PlannedDepartAt: "2026-12-30T09:00:00"}},
			Source: "platform",
		},
		veh:    &cosVehicleSummary{Total: 98, Counts: map[string]int{"online": 1, "charging": 20, "offline": 29}, LowBattery: 13, Maintenance: 2},
		screen: &cosScreenBrief{Title: "值班解释", Lines: []cosScreenBriefLine{{Tone: "warn", Text: "待你拍板的审批 2 条、未结任务 3 条"}}},
	}
	alerts := &cosOpsAlerts{}
	alerts.Counts.LowBattery = 17
	alerts.Counts.LowBatteryExecuting = 5
	alerts.Counts.TaskDelay = 1
	alerts.Counts.PendingUnload = 6
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: alerts, at: time.Now()}
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}
	panel := &cosPanel{client: c, prefix: "uvd-", section: cosSecWorkbench}
	cosMainSt = panel
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1400).Height(1200).Children(func() {
			a.cosUVDWorkbenchContent(ctx, panel, themeLightForTest())
		})
	}, 1420, 1220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 主区 = 无人车运营助手会话（先做什么 + 真实概览 + 建议问题卡）。
	for _, want := range []string{
		"无人车运营助手", "任务 463 · 在途 1 · 待发车 6 · 车辆 98 · 低电 13",
		"今天先做什么", "今日任务 463 件", "车辆 98 台", "来自车辆平台",
		"先关注：17 台车电量偏低（其中 5 台正在执行任务）；1 单已过计划发车时间还没走；6 单已到站但还没确认卸货。处理入口在右栏「今日运营」。",
		"今天有哪些车还在路上？", "哪些车电量低，需要先处理？", "还有几单到了没确认卸货？",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("无人车统一壳主区缺 %q\n%s", want, texts)
		}
	}
	// 右栏默认模块「今日运营」真实内容（activity bar 胶囊 + 今日运营页）；嵌入态不再重复模块大标题。
	for _, want := range []string{"今日运营", "截至 2026-12-30 · 来自车辆平台", "待你拍板的审批 2 条、未结任务 3 条", "排车 / 派车 / 换车 / 装卸确认"} {
		if !strings.Contains(texts, want) {
			t.Errorf("无人车右栏默认今日运营模块缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "今日运营 · 任务与车辆（无人车）") {
		t.Errorf("右栏嵌入态不应重复模块大标题\n%s", texts)
	}
	// 不出现盛包专属/假零内容。
	for _, bad := range []string{"岗位 Agent", "需要你 0", "流程看板", "订单中心", "自动调度", "运营经理", "供应经理", "常见咨询"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无人车统一壳不应出现盛包专属 %q\n%s", bad, texts)
		}
	}
}

// ①b 顶部副文案与摘要报警计数只使用真实数据（与盛包模板一致的紧凑口径）。
func TestCosUVDThreadSubtitleAndAlertsSummary(t *testing.T) {
	oldUnmanned := cosUnmannedSt
	t.Cleanup(func() { cosUnmannedSt = oldUnmanned })
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD",
		tasks: &cosPlatformTasks{
			Total:  454,
			Counts: map[string]int{"enroute": 24, "planned": 100, "completed": 172, "cancelled": 153},
			Source: "platform live",
		},
		veh: &cosVehicleSummary{Total: 99, LowBattery: 17},
	}
	if got, want := cosUVDThreadSubtitle(), "任务 454 · 在途 24 · 待发车 100 · 车辆 99 · 低电 17"; got != want {
		t.Fatalf("header subtitle = %q, want %q", got, want)
	}
	d := &cosOpsAlerts{}
	d.Counts.LowBattery = 17
	d.Counts.LowBatteryExecuting = 5
	d.Counts.TaskDelay = 1
	d.Counts.PendingUnload = 6
	if got, want := cosUVDAlertsSummary(d),
		"先关注：17 台车电量偏低（其中 5 台正在执行任务）；1 单已过计划发车时间还没走；6 单已到站但还没确认卸货。处理入口在右栏「今日运营」。"; got != want {
		t.Fatalf("alerts summary = %q, want %q", got, want)
	}
	if got, want := cosUVDAlertsSummary(&cosOpsAlerts{}), "现在没有需要马上处理的报警；详细情况可在右栏「今日运营」查看。"; got != want {
		t.Fatalf("empty alerts summary = %q, want %q", got, want)
	}
	// 无数据时不编数字。
	cosUnmannedSt.tasks, cosUnmannedSt.veh, cosUnmannedSt.loading = nil, nil, false
	if got := cosUVDThreadSubtitle(); got != "" {
		t.Fatalf("no data subtitle = %q, want empty", got)
	}
}

// ①c 右栏嵌入态按盛包同款 Orca 标题带：不重复模块大标题；独立页仍保留标题。
func TestCosUVDEmbeddedBriefHeaderAndStandaloneTitle(t *testing.T) {
	oldUnmanned, oldOps := cosUnmannedSt, cosOpsAlertsSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt = oldUnmanned, oldOps })
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD",
		tasks: &cosPlatformTasks{
			Day: "2026-12-29", Total: 2, Counts: map[string]int{"enroute": 1, "planned": 1},
			Items:  []cosPlatformTask{{TaskNo: "T-1", Status: "enroute", Origin: "A", Dest: "B"}},
			Source: "platform",
		},
		veh: &cosVehicleSummary{Total: 1, Counts: map[string]int{"online": 1}},
	}
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: &cosOpsAlerts{}}
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}
	panel := &cosPanel{client: c, prefix: "uvd-brief-"}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(480).Height(800).Children(func() {
			a.cosUVDRightModuleContent(ctx, panel, themeLightForTest(), cosSecBrief)
		})
	}, 500, 820)
	tt.Frame()
	embedded := strings.Join(tt.Texts(), "\n")
	if strings.Contains(embedded, "今日运营 · 任务与车辆（无人车）") {
		t.Fatalf("嵌入态不应显示重复模块标题\n%s", embedded)
	}
	for _, want := range []string{"截至 2026-12-29 · 来自车辆平台", "进行中与待发任务", "排车 / 派车 / 换车 / 装卸确认"} {
		if !strings.Contains(embedded, want) {
			t.Errorf("嵌入态今日运营缺 %q\n%s", want, embedded)
		}
	}
	tt2 := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(480).Height(800).Children(func() {
			a.cosUnmannedBriefContent(ctx, panel, themeLightForTest())
		})
	}, 500, 820)
	tt2.Frame()
	standalone := strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(standalone, "今日运营 · 任务与车辆（无人车）") {
		t.Fatalf("独立页应保留模块标题\n%s", standalone)
	}
}

// ② 无人车右栏模块列表只含真实无人车功能，不含盛包专属分区。
func TestCosUVDRightTabDefsOnlyRealFunctions(t *testing.T) {
	shengbao := map[string]bool{
		cosSecOrders: true, cosSecCustomers: true, cosSecInventory: true,
		cosSecAnalysis: true, cosSecKPI: true, cosSecAlerts: true, cosSecBoard: true,
		cosSecRules: true, cosSecOrderMonitor: true, cosSecFollow: true,
	}
	seen := map[string]bool{}
	if len(cosUVDRightTabDefs) == 0 {
		t.Fatal("无人车右栏模块列表不应为空")
	}
	for _, td := range cosUVDRightTabDefs {
		if shengbao[td.sec] {
			t.Errorf("无人车右栏模块不应含盛包专属分区 %q", td.sec)
		}
		if td.label == "" {
			t.Errorf("无人车右栏模块 %q 缺显示名", td.sec)
		}
		if seen[td.sec] {
			t.Errorf("无人车右栏模块重复分区 %q", td.sec)
		}
		seen[td.sec] = true
	}
	for _, sec := range []string{cosSecBrief, cosSecPatrol, cosSecOpsAlerts, cosSecNotify, cosSecReconcile, cosSecVehicles, cosSecPlan, cosSecBilling, cosSecVehicleOps, cosSecWorkLedger, cosSecWorkspaceFiles} {
		if !seen[sec] {
			t.Errorf("无人车右栏缺真实模块 %q", sec)
		}
	}
}

// ③ 无人车右栏模块映射：工作台/今日运营默认报警，其余 section 映射到自身。
func TestCosUVDRightActiveTabMapping(t *testing.T) {
	for _, tc := range []struct {
		sec, want string
	}{
		{cosSecWorkbench, cosSecBrief},
		{cosSecBrief, cosSecBrief},
		{cosSecPatrol, cosSecPatrol},
		{cosSecOpsAlerts, cosSecOpsAlerts},
		{cosSecNotify, cosSecNotify},
		{cosSecReconcile, cosSecReconcile},
		{cosSecVehicles, cosSecVehicles},
		{cosSecPlan, cosSecPlan},
		{cosSecBilling, cosSecBilling},
		{cosSecVehicleOps, cosSecVehicleOps},
		{cosSecWorkLedger, cosSecWorkLedger},
		{cosSecWorkspaceFiles, cosSecWorkspaceFiles},
	} {
		panel := &cosPanel{section: tc.sec}
		if got := cosUVDRightActiveTab(panel); got != tc.want {
			t.Errorf("cosUVDRightActiveTab(%q) = %q, want %q", tc.sec, got, tc.want)
		}
	}
	if got := cosUVDRightActiveTab(nil); got != cosSecBrief {
		t.Errorf("cosUVDRightActiveTab(nil) = %q, want %q", got, cosSecBrief)
	}
}

// ⑥ 右栏模块点击/展示能到达真实 UVD 页面数据（mock 报警数据，渲染真实报警页内容）。
func TestCosUVDRightModuleContentReachesRealData(t *testing.T) {
	var d cosOpsAlerts
	raw := `{"day":"2026-12-29","thresholds":{"low_battery_pct":15,"task_delay_minutes":10},
		"counts":{"low_battery":1,"task_delay":1,"total":2},
		"low_battery":[{"kind":"low_battery","plate_no":"鲁B30054T","vehicle_code":"V1","battery_percent":12,"status":"在线","executing":true,"pending_task_count":2,"task_nos":["DP-1","DP-2"],"text":"鲁B30054T 电量 12%（执行任务）"}],
		"task_delay":[{"task_no":"DP-1","plate_no":"鲁B30054T","planned_depart_at":"2026-12-29T11:00:00+08:00","origin":"甲","dest":"乙","late_minutes":30,"text":"DP-1 已过计划发车 30 分钟仍未发车"}]}`
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	old := cosOpsAlertsSt
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UV", data: &d, at: time.Now()}
	t.Cleanup(func() { cosOpsAlertsSt = old })
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-UV", tenantName: "无人车运营台账"}}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(1000).Children(func() {
			a.cosUVDRightModuleContent(c, panel, themeLightForTest(), cosSecOpsAlerts)
		})
	}, 920, 1020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"截至 2026-12-29 · 来自车辆平台",
		"低电量车辆", "在线执行低电", "低电 <15% · 在线 1 · 离线/充电 0",
		"重点：在线且执行任务（1 台）", "任务延误（1 条）",
		"DP-1 已过计划发车 30 分钟仍未发车",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("右栏报警模块缺真实内容 %q\n%s", want, texts)
		}
	}
}

// ① 无 legacy 导航：无人车侧栏导航走真实功能列表，不再调用 cosLegacyNavList；
// 工作台壳不再叠旧「问 COS 助手」底部输入条。
func TestCosUVDNoLegacyNavAndNoOldAskBar(t *testing.T) {
	uvd := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-UV", tenantName: "无人车运营台账"}}
	nav := cosNavList(uvd)
	// 旧全量导航 22 项（含 流程看板/订单/客户/库存/分析/异常）不再返回。
	if len(nav) != len(cosUVDNavItems) {
		t.Fatalf("无人车导航项数 = %d, want %d（真实功能列表）", len(nav), len(cosUVDNavItems))
	}
	labels := map[string]string{}
	for _, e := range nav {
		labels[e.sec] = e.label
	}
	for _, sec := range []string{cosSecBoard, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecAnalysis, cosSecAlerts, cosSecKPI} {
		if labels[sec] != "" {
			t.Errorf("无人车导航不应含盛包专属分区 %s（label=%q）", sec, labels[sec])
		}
	}
}

// ②（二期）无人车右栏模块内页对齐盛包 Orca 标题带：9 个模块内容函数都改用 cosOrcaHeader
// （不再各写自己的 Padding(12,..)+18px 标题行）。
func TestCosUVDModuleTitlesUseOrcaHeader(t *testing.T) {
	files := map[string]string{
		"cos_uvd_alerts_notify.go": "cos_uvd_alerts_notify.go",
		"cos_unmanned_brief.go":    "cos_unmanned_brief.go",
		"cos_reconcile.go":         "cos_reconcile.go",
		"cos_vehicles.go":          "cos_vehicles.go",
		"cos_plan.go":              "cos_plan.go",
		"cos_billing.go":           "cos_billing.go",
		"cos_vehicle_ops.go":       "cos_vehicle_ops.go",
		"cos_work_ledger_ui.go":    "cos_work_ledger_ui.go",
		"cos_workspace_files.go":   "cos_workspace_files.go",
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if !strings.Contains(string(b), "cosOrcaHeader(c, s, p,") {
			t.Errorf("%s 的模块标题带未改用 cosOrcaHeader（仍用旧标题行）", f)
		}
	}
}

// ②（二期）无人车工作台底部统一 composer（复用盛包 Orca composer）：模型标签=无人车运营 Agent，
// 建议问法=无人车真实问题（不含盛包客户咨询），不叠旧「问 COS 助手」单行底栏。
func TestCosUVDComposerRendersUnifiedInput(t *testing.T) {
	oldUnmanned, oldOps, oldMain := cosUnmannedSt, cosOpsAlertsSt, cosMainSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt, cosMainSt = oldUnmanned, oldOps, oldMain })
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD",
		tasks: &cosPlatformTasks{
			Day: "2026-12-30", Total: 463,
			Counts: map[string]int{"enroute": 1, "completed": 227, "cancelled": 181, "planned": 6},
			Items:  []cosPlatformTask{{TaskNo: "T-1", Status: "enroute", Origin: "A", Dest: "B", PlateNo: "鲁B30054T", PlannedDepartAt: "2026-12-30T09:00:00"}},
			Source: "platform",
		},
		veh:    &cosVehicleSummary{Total: 98, Counts: map[string]int{"online": 1, "charging": 20, "offline": 29}, LowBattery: 13, Maintenance: 2},
		screen: &cosScreenBrief{Title: "值班解释", Lines: []cosScreenBriefLine{{Tone: "warn", Text: "待你拍板的审批 2 条、未结任务 3 条"}}},
	}
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: &cosOpsAlerts{}, at: time.Now()}
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}
	panel := &cosPanel{client: c, prefix: "uvd-", section: cosSecWorkbench}
	cosMainSt = panel
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1400).Height(1200).Children(func() {
			a.cosUVDWorkbenchContent(ctx, panel, themeLightForTest())
		})
	}, 1420, 1220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 统一 composer：无人车运营助手标签 + 开场建议问题卡。
	for _, want := range []string{"无人车运营助手", "今天有哪些车还在路上？", "哪些车电量低，需要先处理？", "还有几单到了没确认卸货？"} {
		if !strings.Contains(texts, want) {
			t.Errorf("无人车工作台底部应出现统一 composer 元素 %q\n%s", want, texts)
		}
	}
	// 不出现旧单行 COS 助手与盛包客户咨询问法。
	for _, bad := range []string{"COS 助手", "今天最急的几单？", "我的货到哪了？", "R10 为什么卡住？", "常见咨询"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无人车 composer 不应出现盛包专属/旧底栏 %q\n%s", bad, texts)
		}
	}
}

// ③（二期）⌘K 分区裁剪：无人车只留真实功能 + 共享设置类，盛包专属分区不显示。
func TestCosPalSectionAllowedForUVD(t *testing.T) {
	for _, sec := range []string{
		cosSecWorkbench, cosSecBrief, cosSecPatrol, cosSecOpsAlerts, cosSecNotify, cosSecReconcile,
		cosSecVehicles, cosSecPlan, cosSecBilling, cosSecVehicleOps, cosSecWorkLedger,
		cosSecWorkspaceFiles, cosSecSettings, cosSecMembers, cosSecSources, cosSecAI,
		cosSecApprovalCenter, cosSecMentions,
	} {
		if !cosPalSectionAllowedForUVD(sec) {
			t.Errorf("无人车 ⌘K 应保留 %s", sec)
		}
	}
	for _, sec := range []string{
		cosSecOrders, cosSecCustomers, cosSecInventory, cosSecAnalysis, cosSecKPI,
		cosSecBoard, cosSecRules, cosSecAlerts, cosSecFollow, cosSecOrderMonitor,
		cosSecLearning, cosSecLedger, cosSecProprietary, cosSecWork, cosSecInbox,
		cosSecTodo, cosSecApprovals,
	} {
		if cosPalSectionAllowedForUVD(sec) {
			t.Errorf("无人车 ⌘K 不应保留盛包专属/旧分区 %s", sec)
		}
	}
}

// ⑤（二期）viewer 只读：无人车工作账本列表对 viewer（canWrite=false）不显示「新建工作项」写入口。
func TestCosUVDViewerReadOnlyWorkLedger(t *testing.T) {
	st := &cosWLState{tenant: "TEN-UVD", view: "all", list: &cosWLListResp{Total: 1, Count: 1, Items: []cosWLItem{{
		ID: "WL-1", Title: "补发", Status: "active", ObjectType: "order", ObjectID: "O1",
	}}}}
	st.fetchedSig = cosWLFilterSig(st)
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "viewer", userID: "USR-V"}
	panel := &cosPanel{client: c, prefix: "uvd-"}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(900).Children(func() {
			a.cosWLListView(ctx, panel, themeLightForTest(), st, false)
		})
	}, 920, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "新建工作项") {
		t.Errorf("viewer 工作账本不应显示「新建工作项」写入口\n%s", texts)
	}
}
