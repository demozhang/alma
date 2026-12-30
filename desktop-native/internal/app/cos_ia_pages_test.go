package app

// 订单任务闭环台原型 v1 导航与归位页守卫（2026-12-30）：
//   - 新顶层导航（盛包/各岗位/owner/platform）与无人车旧导航不变；
//   - 隐藏旧入口不可见，但原 section 路由/深链仍可进入；
//   - wrapper tabs 切换（全部任务：任务/按规则；资料与规则：工作区文件/规则口径只读）。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosIANavPerProfileAndOwnerPlatform(t *testing.T) {
	newLabels := []string{"我的工作", "工作台", "全部任务", "订单", "客户", "库存", "总览", "分析", "资料与规则", "通知归档", "AI 助手"}
	newSecs := []string{cosSecWorkbench, cosSecInbox, cosSecBoard, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecBrief, cosSecAnalysis, cosSecWorkspaceFiles, cosSecMentions, cosSecAI}
	newGroups := []string{cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupAnalysis, cosIANavGroupDocs, cosIANavGroupDocs, cosIANavGroupDocs}

	profiles := []struct {
		name        string
		role, label string
		want        cosRoleProfile
	}{
		{"ops", "ops", "运营经理", cosProfileOps},
		{"finance", "ops", "财务经理", cosProfileFinance},
		{"supply", "ops", "供应经理", cosProfileSupply},
		{"warehouse", "ops", "仓管", cosProfileWarehouse},
		{"sales", "viewer", "销售经理", cosProfileSales},
	}
	for _, tc := range profiles {
		panel := &cosPanel{client: &cosClient{role: tc.role, roleLabel: tc.label, tenant: "TEN-SB", tenantName: "盛包"}}
		if got := cosRoleProfileOf(panel); got != tc.want {
			t.Fatalf("%s profile = %q, want %q", tc.name, got, tc.want)
		}
		nav := cosNavList(panel)
		if len(nav) != len(newLabels) {
			t.Fatalf("%s nav count = %d, want %d", tc.name, len(nav), len(newLabels))
		}
		for i, e := range nav {
			if e.sec != newSecs[i] || e.label != newLabels[i] || e.group != newGroups[i] {
				t.Errorf("%s nav[%d] = %+v, want sec=%s label=%s group=%s", tc.name, i, e, newSecs[i], newLabels[i], newGroups[i])
			}
		}
		// 岗位可见性：新入口 + 设置放行；旧分散分区隐藏（只在 tabs/深链复用，不占 nav/⌘K）。
		for _, sec := range append(append([]string{}, newSecs...), cosSecSettings) {
			if !ProfileAllows(tc.want, sec) {
				t.Errorf("%s should allow %s", tc.name, sec)
			}
		}
		for _, sec := range []string{cosSecWork, cosSecAlerts, cosSecFollow, cosSecOrderMonitor, cosSecKPI, cosSecWorkLedger,
			cosSecLearning, cosSecLedger, cosSecProprietary, cosSecApprovals, cosSecTodo, cosSecVehicles, cosSecPlan,
			cosSecReconcile, cosSecBilling, cosSecVehicleOps, cosSecOpsAlerts, cosSecNotify, cosSecPlatformAdmin} {
			if ProfileAllows(tc.want, sec) {
				t.Errorf("%s should hide old section %s from nav/⌘K", tc.name, sec)
			}
		}
	}

	// owner：不裁剪但按新结构全量（同样 11 项）；platform：+ 系统管理（无分组）。
	owner := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-SB", tenantName: "盛包"}}
	onav := cosNavList(owner)
	if len(onav) != 11 {
		t.Fatalf("owner nav = %d, want 11", len(onav))
	}
	for i, e := range onav {
		if e.sec != newSecs[i] || e.label != newLabels[i] {
			t.Errorf("owner nav[%d] = %+v", i, e)
		}
	}
	plat := &cosPanel{client: &cosClient{role: "owner", platform: true, tenant: "TEN-SB", tenantName: "盛包"}}
	pnav := cosNavList(plat)
	if len(pnav) != 12 {
		t.Fatalf("platform nav = %d, want 12 (11 + 系统管理)", len(pnav))
	}
	last := pnav[len(pnav)-1]
	if last.sec != cosSecPlatformAdmin || last.label != "系统管理" || last.group != "" {
		t.Errorf("platform last nav = %+v, want 系统管理/无分组", last)
	}
	for _, sec := range append(append([]string{}, newSecs...), cosSecPlatformAdmin, cosSecVehicles, cosSecWorkLedger, cosSecKPI) {
		if !ProfileAllows(cosProfileOwner, sec) || !ProfileAllows(cosProfilePlatform, sec) {
			t.Errorf("owner/platform should allow %s", sec)
		}
	}
}

func TestCosIANavUnmannedUsesRealFunctions(t *testing.T) {
	// 无人车租户（owner 与 ops 岗位）：导航走真实功能列表（cosUVDNavItems），不再走旧全量 22 项；
	// 无折叠组、不含盛包专属分区（订单/客户/库存/分析/流程看板/规则等）。
	for _, tc := range []struct {
		name        string
		role, label string
	}{
		{"owner", "owner", ""},
		{"ops", "ops", "运营经理"},
	} {
		uvd := &cosPanel{client: &cosClient{role: tc.role, roleLabel: tc.label, tenant: "TEN-UV", tenantName: "无人车运营台账"}}
		nav := cosNavList(uvd)
		if len(nav) != len(cosUVDNavItems) {
			t.Fatalf("%s unmanned nav count = %d, want %d (无人车真实功能)", tc.name, len(nav), len(cosUVDNavItems))
		}
		labels := map[string]string{}
		groups := 0
		for _, e := range nav {
			labels[e.sec] = e.label
			if e.group != "" {
				groups++
			}
		}
		if groups != 0 {
			t.Errorf("%s unmanned nav should have no fold groups, got %d", tc.name, groups)
		}
		if labels[cosSecWorkbench] != "工作台" || labels[cosSecBrief] != "今日运营 · 任务与车辆" {
			t.Errorf("%s unmanned workbench/brief labels = %q/%q", tc.name, labels[cosSecWorkbench], labels[cosSecBrief])
		}
		if labels[cosSecOpsAlerts] != "报警 / 待卸确认" || labels[cosSecNotify] != "通知" {
			t.Errorf("%s unmanned labels = 报警:%q 通知:%q, want 报警 / 待卸确认 / 通知", tc.name, labels[cosSecOpsAlerts], labels[cosSecNotify])
		}
		for _, sec := range []string{cosSecVehicles, cosSecPlan, cosSecReconcile, cosSecBilling, cosSecVehicleOps, cosSecOpsAlerts, cosSecNotify, cosSecWorkLedger, cosSecWorkspaceFiles} {
			if labels[sec] == "" {
				t.Errorf("%s unmanned nav lost %s", tc.name, sec)
			}
		}
		// 盛包专属分区不得出现在无人车导航。
		for _, sec := range []string{cosSecOrders, cosSecCustomers, cosSecInventory, cosSecAnalysis, cosSecBoard, cosSecKPI, cosSecAlerts, cosSecFollow, cosSecOrderMonitor, cosSecRules} {
			if labels[sec] != "" {
				t.Errorf("%s unmanned nav must not contain shengbao-only %s", tc.name, sec)
			}
		}
	}
}

func TestCosIATasksTabsSwitch(t *testing.T) {
	oldBoard, oldAlerts, oldIA, oldTasks := cosboardSt, cosalertsSt, cosIASt, cosTasksSt
	t.Cleanup(func() { cosboardSt, cosalertsSt, cosIASt, cosTasksSt = oldBoard, oldAlerts, oldIA, oldTasks })
	cosIASt = nil
	cosboardSt = &cosboardState{tenant: "T-IA", err: "流程看板错误"}
	cosboardSt.fetchedSig = cosBoardFilterSig(cosboardSt) // 防止内容首帧按筛选签名变化重拉（测试无网络）
	cosalertsSt = &cosalertsState{tenant: "T-IA", err: "按规则错误"}
	// 任务中心页签（新）：预置一条实例 + 对齐筛选签名，防止测试触发网络拉取。
	cosTasksSt = cosTasksTestState("T-IA", "", "owner", false, []cosBoardInstance{{
		ID: "W-IA-1", RuleID: "R10", WorkflowName: "R10 部分发货未发齐闭环", Status: "in_progress",
		CanAdvance: true, AdvanceLabel: "确认剩余发出时间", StatusLabel: "进行中",
		Order:        &cosBoardOrderBrief{OrderNo: "SO-IA-1", Customer: "客户甲"},
		OwnerAccount: &cosBoardOwnerAcct{ID: "U-IA", DisplayName: "盛包运营"},
	}}, 1)

	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "T-IA", tenantName: "盛包"}, section: cosSecBoard, prefix: "ia-tasks-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(800).Children(func() {
			a.cosIATasksContent(c, panel, themeLightForTest())
		})
	}, 1020, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"全部任务", "任务", "流程看板", "按规则", "Agent 改进", "跟单", "SO-IA-1", "部分发货未发齐闭环"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("全部任务 page missing %q: %s", want, texts)
		}
	}
	if strings.Contains(texts, "流程看板错误") {
		t.Fatalf("任务页签应渲染任务中心，不应直接渲染旧看板：%s", texts)
	}
	// 旧流程看板仍可通过「流程看板」页签到达（错误态照旧显示其内容）。
	if err := tt.Click("流程看板"); err != nil {
		t.Fatalf("click 流程看板: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "流程看板错误") || strings.Contains(texts, "部分发货未发齐闭环") {
		t.Fatalf("流程看板 tab should render legacy board content: %s", texts)
	}
	if err := tt.Click("按规则"); err != nil {
		t.Fatalf("click 按规则: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "按规则错误") || strings.Contains(texts, "流程看板错误") {
		t.Fatalf("按规则 tab should switch to alerts content: %s", texts)
	}
	if err := tt.Click("任务"); err != nil {
		t.Fatalf("click 任务: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "SO-IA-1") || strings.Contains(texts, "按规则错误") || strings.Contains(texts, "流程看板错误") {
		t.Fatalf("任务 tab should switch back to task center content: %s", texts)
	}
}

func TestCosIADocsTabsSwitchAndRulesReadOnly(t *testing.T) {
	oldWS, oldRules, oldIA := cosWorkspaceFilesSt, cosrulesSt, cosIASt
	t.Cleanup(func() { cosWorkspaceFilesSt, cosrulesSt, cosIASt = oldWS, oldRules, oldIA })
	cosIASt = nil
	cosWorkspaceFilesSt = &cosWorkspaceFilesState{
		tenant: "T-IA",
		docs: []cosWorkspaceDoc{{
			ID: "doc-1", TaskType: "slack.file", Title: "履约SOP", Status: "active",
			Payload:   map[string]any{"name": "履约SOP.md", "content": "拆批与补发口径"},
			CreatedAt: "2026-12-30T01:00:00Z",
		}},
	}
	cosrulesSt = &cosrulesState{
		tenant: "T-IA",
		data: &cosBusinessRules{Rules: []cosBusinessRule{{
			ID: "R2", Title: "已签收但应收为 0", Owner: "财务经理",
			StatusCondition: "已签收且应收金额为 0", Action: "核对签收单并补应收（走审批）",
		}}},
	}

	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "T-IA", tenantName: "盛包"}, section: cosSecWorkspaceFiles, prefix: "ia-docs-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(800).Children(func() {
			a.cosIADocsContent(c, panel, themeLightForTest())
		})
	}, 1020, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"资料与规则", "工作区文件", "规则口径", "工作区文件与画布", "履约SOP.md", "拆批与补发口径"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("资料与规则 page missing %q: %s", want, texts)
		}
	}
	if err := tt.Click("规则口径"); err != nil {
		t.Fatalf("click 规则口径: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "R2") || !strings.Contains(texts, "已签收但应收为 0") {
		t.Fatalf("规则口径 tab missing rule card: %s", texts)
	}
	if strings.Contains(texts, "工作区文件与画布") {
		t.Fatalf("规则口径 tab should replace 工作区文件 content: %s", texts)
	}
	// 只读：不出现规则管理写表单/写动作。
	for _, forbidden := range []string{"提交修改审批", "保存修改", "启用规则", "停用规则", "新建规则"} {
		if strings.Contains(texts, forbidden) {
			t.Errorf("规则口径 tab leaked admin write control %q: %s", forbidden, texts)
		}
	}
	// 展开规则卡：显示真实字段（状态条件/动作），仍是只读。
	if err := tt.Click("R2 已签收但应收为 0"); err != nil {
		t.Fatalf("click rule card: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"状态条件", "已签收且应收金额为 0", "动作", "怎么处理"} {
		if !strings.Contains(texts, want) {
			t.Errorf("expanded rule card missing %q: %s", want, texts)
		}
	}
	// 切回工作区文件 tab。
	if err := tt.Click("工作区文件"); err != nil {
		t.Fatalf("click 工作区文件: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "工作区文件与画布") || !strings.Contains(texts, "履约SOP.md") {
		t.Fatalf("工作区文件 tab should switch back to files content: %s", texts)
	}
}
