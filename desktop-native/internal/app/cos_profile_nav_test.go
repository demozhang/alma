package app

// 岗位导航守卫（cos_sections.go / cos_palette.go 消费 cos_profile.go 契约）：
// 非 owner 岗位按 ProfileNav/ProfileMore 出导航与 ⌘K，换租户只放平台管理员，
// 登录默认落 ProfileHome；但 ProfileAllows 只收口导航/面板可见性，不拦详情路由。

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosProfileNavOpsSidebar(t *testing.T) {
	oldOpen, oldCollapsed := cosNavGroupOpen, cosNavGroupCollapsed
	t.Cleanup(func() { cosNavGroupOpen, cosNavGroupCollapsed = oldOpen, oldCollapsed })
	cosNavGroupOpen = map[string]bool{}
	cosNavGroupCollapsed = map[string]bool{}

	ops := &cosPanel{client: &cosClient{
		role: "ops", roleLabel: "运营经理", tenant: "TEN-SB", tenantName: "盛包",
		base: "http://127.0.0.1:1", hc: &http.Client{Timeout: 200 * time.Millisecond},
	}}
	if got := cosRoleProfileOf(ops); got != cosProfileOps {
		t.Fatalf("ops profile = %q, want ops", got)
	}
	entries := cosNavList(ops)
	// 2026-12-30 原型 v1 新导航：工作 4 项 + 分析 1 项 + 资料 3 项（AI 助手在资料组）。
	want := []cosNavEntry{
		{sec: cosSecWorkbench, label: "我的工作", group: cosIANavGroupWork},
		{sec: cosSecInbox, label: "工作台", group: cosIANavGroupWork},
		{sec: cosSecBoard, label: "全部任务", group: cosIANavGroupWork},
		{sec: cosSecOrders, label: "订单", group: cosIANavGroupWork},
		{sec: cosSecCustomers, label: "客户", group: cosIANavGroupWork},
		{sec: cosSecInventory, label: "库存", group: cosIANavGroupWork},
		{sec: cosSecBrief, label: "总览", group: cosIANavGroupWork},
		{sec: cosSecAnalysis, label: "分析", group: cosIANavGroupAnalysis},
		{sec: cosSecWorkspaceFiles, label: "资料与规则", group: cosIANavGroupDocs},
		{sec: cosSecMentions, label: "通知归档", group: cosIANavGroupDocs},
		{sec: cosSecAI, label: "AI 助手", group: cosIANavGroupDocs},
	}
	if len(entries) != len(want) {
		t.Fatalf("ops nav = %+v, want %+v", entries, want)
	}
	for i := range want {
		if entries[i].sec != want[i].sec || entries[i].label != want[i].label || entries[i].group != want[i].group {
			t.Errorf("ops nav[%d] = %+v, want %+v", i, entries[i], want[i])
		}
	}
	// 旧分散入口不再单列导航（功能归位到 tabs；section 路由仍可达）。
	for _, hidden := range []string{cosSecWork, cosSecAlerts, cosSecFollow, cosSecOrderMonitor, cosSecKPI, cosSecWorkLedger,
		cosSecLearning, cosSecLedger, cosSecProprietary, cosSecApprovals, cosSecTodo, cosSecVehicles,
		cosSecPlan, cosSecReconcile, cosSecBilling, cosSecVehicleOps, cosSecPlatformAdmin} {
		for _, e := range entries {
			if e.sec == hidden {
				t.Errorf("ops nav must hide %s, got %+v", hidden, e)
			}
		}
	}

	// 渲染：分组标题 工作/分析/资料 + 8 个新入口；旧入口完全不出现。
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Children(func() { a.cosNavListRows(c, ops, themeLightForTest()) })
	}, 320, 900)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"工作", "分析", "资料", "我的工作", "工作台", "全部任务", "订单", "客户", "库存", "总览", "分析", "资料与规则", "通知归档", "AI 助手"} {
		if !strings.Contains(texts, want) {
			t.Errorf("ops sidebar missing %q: %s", want, texts)
		}
	}
	for _, hidden := range []string{"岗位收件箱", "今日工作", "今日运营", "异常", "流程看板", "跟单", "订单监控", "运营 KPI", "工作账本", "学习闭环", "决策账", "专有智能账", "工作区文件", "审批", "待办", "提及我", "车辆", "对账", "排布", "计费", "线路车效", "系统管理", "更多"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("ops sidebar must not show old entry %q: %s", hidden, texts)
		}
	}

	// 点「全部任务」→ 进入全部任务（原流程看板 section=board，页面内再切 按规则/跟单 tabs）。
	if err := tt.Click("全部任务"); err != nil {
		t.Fatalf("click 全部任务: %v", err)
	}
	if ops.section != cosSecBoard {
		t.Fatalf("section after click 全部任务 = %q, want %q", ops.section, cosSecBoard)
	}
}

func TestCosProfileOwnerNavNewStructure(t *testing.T) {
	// 2026-12-30：owner/platform 不再裁剪但同样按新结构（非无人车租户）。
	owner := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-SB", tenantName: "盛包"}}
	nav := cosNavList(owner)
	if len(nav) != 11 {
		t.Fatalf("owner nav count = %d, want 11 (新结构全量)", len(nav))
	}
	if nav[0].sec != cosSecWorkbench || nav[0].label != "我的工作" {
		t.Fatalf("owner first nav = %+v, want 我的工作", nav[0])
	}
	wantOrder := []string{cosSecWorkbench, cosSecInbox, cosSecBoard, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecBrief, cosSecAnalysis, cosSecWorkspaceFiles, cosSecMentions, cosSecAI}
	var got []string
	for _, e := range nav {
		got = append(got, e.sec)
	}
	if strings.Join(got, ",") != strings.Join(wantOrder, ",") {
		t.Errorf("owner nav order = %v, want %v", got, wantOrder)
	}
	wantGroups := []string{cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupWork, cosIANavGroupAnalysis, cosIANavGroupDocs, cosIANavGroupDocs, cosIANavGroupDocs}
	for i, e := range nav {
		if e.group != wantGroups[i] {
			t.Errorf("owner nav[%d] group = %q, want %q", i, e.group, wantGroups[i])
		}
	}

	plat := &cosPanel{client: &cosClient{role: "owner", platform: true}}
	platNav := cosNavList(plat)
	if len(platNav) != 12 {
		t.Fatalf("platform nav count = %d, want 12", len(platNav))
	}
	foundAdmin := false
	for _, e := range platNav {
		if e.sec == cosSecPlatformAdmin {
			foundAdmin = true
			if e.label != "系统管理" || e.group != "" {
				t.Errorf("platform admin entry = %+v", e)
			}
		}
	}
	if !foundAdmin {
		t.Fatal("platform nav missing 系统管理")
	}
}

func TestCosProfileTenantSwitchOnlyPlatform(t *testing.T) {
	a := &App{}
	cases := []struct {
		name    string
		client  *cosClient
		canShow bool
	}{
		{"ops", &cosClient{role: "ops", roleLabel: "运营经理", tenant: "T1"}, false},
		{"owner", &cosClient{role: "owner", tenant: "T1"}, false},
		{"platform", &cosClient{role: "owner", platform: true, tenant: "T1"}, true},
	}
	for _, tc := range cases {
		panel := &cosPanel{
			client:  tc.client,
			tenants: []cosTenant{{ID: "T1", Name: "盛包"}, {ID: "T2", Name: "无人车"}},
			prefix:  "cosm-",
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(500).Height(800).Children(func() { a.cosTopbarTenantMenu(c, panel) })
		}, 520, 820)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		has := strings.Contains(texts, "换租户")
		if has != tc.canShow {
			t.Errorf("%s 换租户 visible=%v, want %v (texts=%q)", tc.name, has, tc.canShow, texts)
		}
		if !tc.canShow && (strings.Contains(texts, "盛包") || strings.Contains(texts, "无人车")) {
			t.Errorf("%s 换租户菜单不应渲染租户项: %s", tc.name, texts)
		}
	}
	// 顶栏调用点也要用 ProfileCanSwitchTenant 收口（不是旧 len(tenants)>1 || platform）。
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if !strings.Contains(src, "ProfileCanSwitchTenant(cosRoleProfileOf(s))") {
		t.Error("cos_sections.go 顶栏换租户未按 ProfileCanSwitchTenant 收口")
	}
	if strings.Contains(src, "len(s.tenants) > 1 || (s.client != nil && s.client.platform)") {
		t.Error("cos_sections.go 仍保留旧换租户条件")
	}
}

func TestCosProfileLanding(t *testing.T) {
	// 空分区落点：盛包/非无人车（Orca 对齐）默认统一工作台；已选分区不被重置（刷新/重渲不强制回默认）。
	ops := &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理"}}
	if !cosApplyProfileLanding(ops) || ops.section != cosSecInbox {
		t.Fatalf("ops landing = %q, want 统一工作台 %q", ops.section, cosSecInbox)
	}
	// 无人车仍落 ProfileHome（旧我的工作/今日运营），不落盛包专属的岗位 Agent 工作台。
	uvd := &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理", tenantName: "无人车运营台账"}}
	if !cosApplyProfileLanding(uvd) || uvd.section != ProfileHome(cosProfileOps) || uvd.section != cosSecWorkbench {
		t.Fatalf("uvd ops landing = %q, want ProfileHome(ops)=%q", uvd.section, ProfileHome(cosProfileOps))
	}
	ops.section = cosSecOrders
	if cosApplyProfileLanding(ops) {
		t.Error("已有分区不应被重置回默认落点")
	}
	if ops.section != cosSecOrders {
		t.Fatalf("user section reset to %q, want orders", ops.section)
	}
	owner := &cosPanel{client: &cosClient{role: "owner"}}
	if !cosApplyProfileLanding(owner) || owner.section != cosSecInbox {
		t.Fatalf("owner landing = %q, want 统一工作台 %q", owner.section, cosSecInbox)
	}
	plat := &cosPanel{client: &cosClient{role: "owner", platform: true}}
	if !cosApplyProfileLanding(plat) || plat.section != ProfileHome(cosProfilePlatform) || plat.section != cosSecPlatformAdmin {
		t.Fatalf("platform landing = %q, want %q", plat.section, ProfileHome(cosProfilePlatform))
	}
	if cosApplyProfileLanding(nil) {
		t.Error("nil panel landing should be no-op")
	}

	// 登录入口（cosAfterLoginMain）与主壳（cosMainShell）都必须调用该落点钩子。
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if !strings.Contains(src, "func cosApplyProfileLanding(") {
		t.Error("cos_sections.go missing cosApplyProfileLanding")
	}
	if strings.Count(src, "cosApplyProfileLanding(s)") < 2 {
		t.Error("登录后与主壳渲染都应走 cosApplyProfileLanding(s)")
	}
}

func TestCosProfileOpsPaletteFiltered(t *testing.T) {
	a := &App{}
	ops := &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理", tenant: "TEN-SB", tenantName: "盛包"}}
	keys := map[string]bool{}
	labels := map[string]string{}
	for _, it := range a.cosPaletteItems(ops) {
		keys[it.key] = true
		labels[it.key] = it.label
	}
	if !keys["wb"] || labels["wb"] != "我的工作" {
		t.Errorf("ops palette wb = %q (present=%v), want 我的工作", labels["wb"], keys["wb"])
	}
	// 新 IA 入口 + 本地白名单动作（wb/ask/refresh/focus/logout）保留。
	for _, keep := range []string{"wb", "all-tasks", "orders", "brief", "analysis", "workspace-files", "mentions", "ai", "settings", "ask", "refresh", "focus", "logout"} {
		if !keys[keep] {
			t.Errorf("ops palette missing allowed entry %q", keep)
		}
	}
	// 旧分区与绕过岗位导航的 Alma/协作动作全部隐藏。
	for _, gone := range []string{"mywork", "follow", "alerts", "work-ledger", "kpi", "learning", "ledger", "proprietary", "order-monitor",
		"approvals", "todo", "vehicles", "vehicle-ops", "reconcile", "plan", "billing", "members", "sources", "platform-admin", "rules",
		"approval-center", "system-security", "my-2fa", "uvd-alerts", "notifications",
		"digest", "alma", "ask-alma", "duty", "board", "legion"} {
		if keys[gone] {
			t.Errorf("ops palette must hide %q (ProfileAllows=false / 受限动作)", gone)
		}
	}

	// 无人车租户：⌘K 按租户裁剪——只留真实功能（今日运营/报警/通知/对账/车辆/排布/计费/线路车效/
	// 工作账本/工作区文件）+ 共享设置类 + 本地动作；盛包专属分区（订单/分析/全部任务/流程看板/
	// 客户/库存/规则/异常/跟单/订单监控/学习/决策账/专有智能账/岗位收件箱/待办/审批双栏/今日工作）隐藏。
	uvdOps := &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理", tenant: "TEN-UV", tenantName: "无人车运营台账"}}
	ukeys := map[string]bool{}
	ulabels := map[string]string{}
	for _, it := range a.cosPaletteItems(uvdOps) {
		ukeys[it.key] = true
		ulabels[it.key] = it.label
	}
	if ulabels["wb"] != "工作台" {
		t.Errorf("unmanned ops palette wb = %q, want 工作台", ulabels["wb"])
	}
	for _, keep := range []string{"wb", "brief", "work-ledger", "uvd-alerts", "notifications", "reconcile",
		"vehicles", "plan", "billing", "vehicle-ops", "workspace-files", "settings", "mentions", "ai",
		"refresh", "digest", "ask-alma", "duty", "alma", "board", "legion", "ask", "logout"} {
		if !ukeys[keep] {
			t.Errorf("unmanned ops palette should keep %q", keep)
		}
	}
	for _, gone := range []string{"mywork", "follow", "alerts", "kpi", "learning", "ledger", "proprietary",
		"order-monitor", "orders", "all-tasks", "analysis", "rules", "approvals", "todo", "work-inbox", "focus"} {
		if ukeys[gone] {
			t.Errorf("unmanned ops palette must hide shengbao-only %q", gone)
		}
	}

	// owner / platform：命令面板保持全量（新 IA 下 wb 标签=我的工作）。
	owner := &cosPanel{client: &cosClient{role: "owner"}}
	okeys := map[string]bool{}
	olabels := map[string]string{}
	for _, it := range a.cosPaletteItems(owner) {
		okeys[it.key] = true
		olabels[it.key] = it.label
	}
	if olabels["wb"] != "我的工作" {
		t.Errorf("owner palette wb label = %q, want 我的工作", olabels["wb"])
	}
	for _, want := range []string{"approvals", "todo", "mentions", "vehicles", "members", "system-security", "digest", "alma", "board", "legion", "analysis", "all-tasks"} {
		if !okeys[want] {
			t.Errorf("owner palette missing full-nav entry %q", want)
		}
	}
	plat := &cosPanel{client: &cosClient{role: "owner", platform: true}}
	pkeys := map[string]bool{}
	for _, it := range a.cosPaletteItems(plat) {
		pkeys[it.key] = true
	}
	if !pkeys["platform-admin"] || !pkeys["approvals"] || !pkeys["vehicles"] {
		t.Errorf("platform palette must stay full + platform-admin: %v", pkeys)
	}
}

func TestCosProfileOpsDetailRoutesReachable(t *testing.T) {
	a := &App{}
	// 给一个必然拒绝连接的本地 hc：某些分区的 ensure 会起后台拉取，测试不依赖网络。
	ops := &cosPanel{client: &cosClient{
		role: "ops", roleLabel: "运营经理", tenant: "TEN-OPS-DETAIL",
		base: "http://127.0.0.1:1", hc: &http.Client{Timeout: 200 * time.Millisecond},
	}, prefix: "cosm-"}
	// 这些旧分区被 ProfileHides/ProfileAllows 藏出导航与 ⌘K（新 IA 归位到 tabs），
	// 但页内跳转/深链必须仍能切进去（ProfileAllows 只收口导航/⌘K，不拦 cosEnterSection）。
	for _, sec := range []string{cosSecApprovals, cosSecTodo, cosSecVehicles, cosSecPlatformAdmin,
		cosSecWork, cosSecAlerts, cosSecFollow, cosSecOrderMonitor, cosSecKPI, cosSecWorkLedger, cosSecLearning, cosSecLedger, cosSecProprietary} {
		if ProfileAllows(cosProfileOps, sec) {
			t.Fatalf("precondition: ops should not allow %s in nav/palette", sec)
		}
		a.cosEnterSection(ops, sec)
		if ops.section != sec {
			t.Fatalf("cosEnterSection(%s) blocked: section = %q", sec, ops.section)
		}
	}
	// 新 IA 入口本身在 ProfileAllows 放行范围内。
	for _, sec := range []string{cosSecWorkbench, cosSecBoard, cosSecOrders, cosSecBrief, cosSecAnalysis, cosSecWorkspaceFiles, cosSecMentions, cosSecAI, cosSecSettings} {
		if !ProfileAllows(cosProfileOps, sec) {
			t.Errorf("ops should allow %s", sec)
		}
	}
}
