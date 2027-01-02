package app

// 按规则页签 Orca 列表/详情守卫（2026-12-30）：
// 通栏列表 + 点行进详情、详情态标题带由「全部任务」外层统一壳绘制、
// 工具栏视图切换/真实计数、提示带真值（generated_at/隐藏例行数/最近巡检）、
// 最近通知失败在前、换租户清详情态。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosAlertsRuleDetailProvider(t *testing.T) {
	oldAlerts, oldIA := cosalertsSt, cosIASt
	t.Cleanup(func() { cosalertsSt, cosIASt = oldAlerts, oldIA })
	const tenant = "TEN-PROVIDER"
	cosIASt = &cosIAState{tenant: tenant, tasksTab: "rules", overviewTab: "brief", analysisTab: "kpi", docsTab: "files", rulesOpen: map[string]bool{}}
	cosalertsSt = &cosalertsState{
		tenant: tenant,
		data: &cosAlertsData{Alerts: &cosAlertsResp{Alerts: []cosAlertRule{{
			Rule: "R6", Severity: "error", Title: "同步健康", Count: 6, Owner: "数据运维",
		}}}},
	}
	if d, ok := cosAlertsRuleDetailProvider(); ok {
		t.Fatalf("列表态应返回 ok=false，实得 %+v", d)
	}
	cosalertsGetState().openRule = "R6"
	d, ok := cosAlertsRuleDetailProvider()
	if !ok {
		t.Fatalf("详情态应返回 ok=true")
	}
	if d.title != "R6 同步健康" {
		t.Fatalf("详情标题 = %q, want R6 同步健康", d.title)
	}
	for _, want := range []string{"6 条命中", "负责人 数据运维", "严重度 错误"} {
		if !strings.Contains(d.meta, want) {
			t.Fatalf("详情 meta 缺 %q：%q", want, d.meta)
		}
	}
	if d.back == nil {
		t.Fatalf("详情 back 不应为空")
	}
	d.back()
	if got := cosalertsGetState().openRule; got != "" {
		t.Fatalf("back 应清 openRule，实得 %q", got)
	}

	// 换租户：旧租户的规则详情不带进新租户。
	cosalertsGetState().openRule = "R6"
	cosIASt.tenant = "TEN-PROVIDER-2"
	if _, ok := cosAlertsRuleDetailProvider(); ok {
		t.Fatalf("换租户后应回列表态")
	}
	if got := cosalertsGetState().openRule; got != "" {
		t.Fatalf("换租户应清 openRule，实得 %q", got)
	}
}

func TestCosAlertsSyncTenantClearsDetail(t *testing.T) {
	st := &cosalertsState{tenant: "T1", openRule: "R6", subview: "notes", ownerFilter: "财务"}
	cosAlertsSyncTenant(st, "T2")
	if st.openRule != "" || st.subview != "rules" || st.ownerFilter != "" {
		t.Fatalf("换租户应清详情/子视图/筛选，实得 %+v", st)
	}
	st.tenant = "T2" // 新租户数据已拉回（st.tenant 由 fetch 成功回调更新）
	st.openRule, st.subview, st.ownerFilter = "R2", "notes", "仓管"
	cosAlertsSyncTenant(st, "T2")
	if st.openRule != "R2" || st.subview != "notes" || st.ownerFilter != "仓管" {
		t.Fatalf("同租户不应清界面状态，实得 %+v", st)
	}
}

func TestCosAlertsOrcaListToolbarAndNotes(t *testing.T) {
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })
	oldAlerts := cosalertsSt
	t.Cleanup(func() { cosalertsSt = oldAlerts })

	const tenant = "TEN-ORCA-LIST"
	longSummary := strings.Repeat("巡检异常原因", 12)
	wf := &cosWfOverview{
		Notifications: []cosWfNote{
			{ID: "N1", Title: "流程进展A", Status: "ok", At: "2026-12-30T01:00:00Z", Summary: "推进 2", Trigger: "schedule"},
			{ID: "N2", Title: "巡检失败X", Status: "error", At: "2026-12-30T02:00:00Z", Summary: longSummary, Trigger: "schedule"},
			{ID: "N3", Title: "流程进展B", Status: "ok", At: "2026-12-30T03:00:00Z", Summary: "关单 1", Trigger: "manual"},
		},
		HiddenNoop: 4, HiddenRoutine: 2,
		LastRun: &cosWfLastRun{
			At: "2026-12-30T03:00:00Z", Status: "ok", Created: 1, Superseded: 2,
			Closed: 3, Reopened: 4, Advanced: 5, Unchanged: 6,
		},
	}
	cosalertsSt = &cosalertsState{
		tenant:  tenant,
		subview: "rules",
		data: &cosAlertsData{
			Alerts: &cosAlertsResp{
				GeneratedAt: "2026-12-30T01:00:00Z",
				Alerts: []cosAlertRule{
					{Rule: "R10", Severity: "warn", Title: "部分发货未发齐", Count: 7, Owner: "运营履约", Summary: "7 条订单未发齐"},
					{Rule: "R2", Severity: "error", Title: "已签收但应收为 0", Count: 2, Owner: "财务", Summary: "2 条已签收订单应收为 0"},
				},
			},
			Wf: wf,
		},
	}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-orca-", section: cosSecBoard}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1600).Children(func() {
			(&App{}).cosalertsContent(c, panel, themeLightForTest())
		})
	}, 1120, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "alerts orca list", texts, []string{
		"按规则 2", "最近通知 3", "业务规则",
		"全部 2", "财务 1", "运营履约 1",
		"报警 2 类 · 通知 3 条 · 巡检助手未运行",
		"当前报警重算于",
		"已收起 6 条无变化或例行记录（无变化空跑 4、例行新建或替换 2），需要时可在运行记录里查看",
		"最近一次巡检",
		"完成 · 新建 1、替换 2、结束 3、重新打开 4、有新进展 5、无变化 6（例行记录，不通知）",
		"规则", "严重度", "命中", "负责人", "下一步",
		"R2 已签收但应收为 0", "R10 部分发货未发齐",
		"错误", "警告", "2 条", "7 条", "财务", "运营履约",
		"财务核对签收单并补应收（补应收/改账走审批）",
	})
	// 严重度排序：error 规则在前。
	if a, b := strings.Index(texts, "R2 已签收但应收为 0"), strings.Index(texts, "R10 部分发货未发齐"); a < 0 || b < 0 || a > b {
		t.Fatalf("规则列表应按严重度排序（R2 在 R10 前）:\n%s", texts)
	}
	// 列表不同屏显示详情内容。
	cosBatch2NoLeak(t, "alerts orca list", texts, []string{"查看规则说明", "复制全部", "按 SOP 问助手", "看订单 ▾"})

	// 角色 chips：真实计数筛选（只留财务负责的 R2）。
	if err := tt.Click("财务 1"); err != nil {
		t.Fatalf("click 财务 chip: %v", err)
	}
	tt.Frame()
	filtered := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(filtered, "R2 已签收但应收为 0") || strings.Contains(filtered, "R10 部分发货未发齐") {
		t.Fatalf("角色筛选应只留财务规则:\n%s", filtered)
	}

	// 切换到「最近通知」：失败在前；隐藏例行数/最近巡检仍在提示带；规则行消失。
	if err := tt.Click("最近通知 3"); err != nil {
		t.Fatalf("click notes view: %v", err)
	}
	tt.Frame()
	notes := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "alerts orca notes", notes, []string{
		"最近通知 3", "最近通知（只列有业务进展或失败）",
		"最近通知只列有业务进展或失败",
		"已收起 6 条无变化或例行记录", "最近一次巡检",
		"巡检失败X", "流程进展A", "流程进展B",
		"失败", "成功", "推进 2", "关单 1",
	})
	if strings.Contains(notes, "R2 已签收但应收为 0") {
		t.Fatalf("最近通知视图不应显示规则列表:\n%s", notes)
	}
	if a, b, c := strings.Index(notes, "巡检失败X"), strings.Index(notes, "流程进展A"), strings.Index(notes, "流程进展B"); a < 0 || b < 0 || c < 0 || !(a < b && b < c) {
		t.Fatalf("最近通知应失败在前、其余保持后端顺序:\n%s", notes)
	}
	// 摘要超 60 字可展开/收起（保留原通知折叠行为）。
	if !strings.Contains(notes, "展开") {
		t.Fatalf("长摘要应有展开按钮:\n%s", notes)
	}
	if err := tt.Click("展开"); err != nil {
		t.Fatalf("click 展开: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, "收起") || !strings.Contains(opened, longSummary) {
		t.Fatalf("展开后应显示收起与完整摘要:\n%s", opened)
	}
}

func TestCosAlertsUnifiedTasksDetailHeader(t *testing.T) {
	oldAlerts, oldIA := cosalertsSt, cosIASt
	t.Cleanup(func() { cosalertsSt, cosIASt = oldAlerts, oldIA })
	const tenant = "TEN-IAT-RULES"
	cosIASt = &cosIAState{tenant: tenant, tasksTab: "rules", overviewTab: "brief", analysisTab: "kpi", docsTab: "files", rulesOpen: map[string]bool{}}
	cosalertsSt = &cosalertsState{
		tenant:  tenant,
		subview: "rules",
		data: &cosAlertsData{
			Alerts: &cosAlertsResp{Alerts: []cosAlertRule{{
				Rule: "R2", Severity: "error", Title: "已签收但应收为 0", Count: 2, Owner: "财务",
				Summary: "2 条已签收订单应收金额为 0，需核对补应收。",
			}}},
			Wf: &cosWfOverview{},
		},
	}
	panel := &cosPanel{
		client:  &cosClient{role: "owner", tenant: tenant},
		section: cosSecBoard,
		prefix:  "cosm-iat-rules-",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(900).Children(func() {
			(&App{}).cosIATasksContent(c, panel, themeLightForTest())
		})
	}, 1120, 920)
	tt.Frame()
	list := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "iat rules list", list, []string{
		"全部任务", "按规则", "流程看板", "R2 已签收但应收为 0", "按规则 1", "最近通知 0",
	})
	if strings.Contains(list, "← 全部任务") {
		t.Fatalf("列表态不应出现详情返回带:\n%s", list)
	}

	// 点规则行 → 详情态：外层统一标题带（← 全部任务 + 标题 + meta），外层 tabs 不再画。
	if err := tt.Click("R2 已签收但应收为 0"); err != nil {
		t.Fatalf("click rule row: %v", err)
	}
	tt.Frame()
	detail := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "iat rules detail", detail, []string{
		"← 全部任务", "R2 已签收但应收为 0",
		"2 条命中 · 负责人 财务 · 严重度 错误",
		"下一步：财务核对签收单并补应收（补应收/改账走审批）",
		"看订单 ▾", "规则详情",
	})
	if strings.Contains(detail, "流程看板") || strings.Contains(detail, "Agent 改进") || strings.Contains(detail, "按规则 1") {
		t.Fatalf("详情态不应再画外层 tabs / 列表工具条:\n%s", detail)
	}
	if got := cosalertsSt.openRule; got != "R2" {
		t.Fatalf("点行应设置 openRule=R2，实得 %q", got)
	}

	// 返回：清详情态，回到列表（全部任务 + tabs + 通栏行）。
	if err := tt.Click("← 全部任务"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	back := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "iat rules back", back, []string{
		"全部任务", "按规则", "流程看板", "R2 已签收但应收为 0", "按规则 1", "最近通知 0",
	})
	if strings.Contains(back, "← 全部任务") {
		t.Fatalf("返回列表后不应残留详情返回带:\n%s", back)
	}
	if got := cosalertsSt.openRule; got != "" {
		t.Fatalf("返回应清 openRule，实得 %q", got)
	}
}
