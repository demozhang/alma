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

	ops := &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理"}}
	if got := cosRoleProfileOf(ops); got != cosProfileOps {
		t.Fatalf("ops profile = %q, want ops", got)
	}
	entries := cosNavList(ops)
	var top []cosNavEntry
	var more []cosNavEntry
	for _, e := range entries {
		switch e.group {
		case "":
			top = append(top, e)
		case cosNavGroupMore:
			more = append(more, e)
		default:
			t.Errorf("ops nav unexpected group %q for %s", e.group, e.sec)
		}
	}
	wantTop := []cosNavEntry{
		{sec: cosSecWorkbench, label: "我的工作"},
		{sec: cosSecBrief, label: "今日运营"},
		{sec: cosSecAlerts, label: "异常"},
		{sec: cosSecOrders, label: "订单"},
		{sec: cosSecBoard, label: "流程看板"},
	}
	if len(top) != len(wantTop) {
		t.Fatalf("ops top = %+v, want %+v", top, wantTop)
	}
	for i, want := range wantTop {
		if top[i].sec != want.sec || top[i].label != want.label {
			t.Errorf("ops top[%d] = %+v, want %+v", i, top[i], want)
		}
	}
	var moreSecs []string
	for _, e := range more {
		moreSecs = append(moreSecs, e.sec)
		if e.label == "" {
			t.Errorf("ops 更多 entry %s missing label", e.sec)
		}
	}
	wantMore := []string{
		cosSecFollow, cosSecOrderMonitor, cosSecKPI, cosSecWorkLedger, cosSecLearning,
		cosSecLedger, cosSecProprietary, cosSecWorkspaceFiles, cosSecAI, cosSecWork,
	}
	if strings.Join(moreSecs, ",") != strings.Join(wantMore, ",") {
		t.Errorf("ops 更多 = %v, want %v", moreSecs, wantMore)
	}
	// 岗位隐藏项（审批/待办/提及/车辆/平台管理）不在顶层也不在更多，绝不混进导航。
	for _, hidden := range []string{cosSecApprovals, cosSecTodo, cosSecMentions, cosSecVehicles, cosSecPlan, cosSecReconcile, cosSecBilling, cosSecVehicleOps, cosSecPlatformAdmin} {
		for _, e := range entries {
			if e.sec == hidden {
				t.Errorf("ops nav must hide %s, got %+v", hidden, e)
			}
		}
	}

	// 渲染：默认「更多」收起 → 顶层 + 更多组头；更多成员不渲染。
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Children(func() { a.cosNavListRows(c, ops, themeLightForTest()) })
	}, 320, 900)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"我的工作", "今日运营", "异常", "订单", "流程看板", "更多"} {
		if !strings.Contains(texts, want) {
			t.Errorf("ops sidebar missing %q: %s", want, texts)
		}
	}
	for _, hidden := range []string{"工作台", "审批", "待办", "提及我", "车辆", "对账", "排布", "计费", "线路车效", "系统管理", "运营 KPI", "工作账本"} {
		if strings.Contains(texts, hidden) {
			t.Errorf("ops sidebar must not show %q while 更多 collapsed: %s", hidden, texts)
		}
	}

	// 点开「更多」：ProfileMore 的低频入口出现；隐藏项仍不出现。
	if err := tt.Click("更多"); err != nil {
		t.Fatalf("open 更多: %v", err)
	}
	tt.Frame()
	texts2 := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"跟单", "订单监控", "运营 KPI", "工作账本", "学习闭环", "决策账", "专有智能账", "工作区文件", "AI 助手", "今日工作"} {
		if !strings.Contains(texts2, want) {
			t.Errorf("expanded 更多 missing %q: %s", want, texts2)
		}
	}
	for _, hidden := range []string{"审批", "待办", "提及我", "车辆", "对账", "排布", "计费", "线路车效", "系统管理"} {
		if strings.Contains(texts2, hidden) {
			t.Errorf("expanded 更多 leaked hidden %q: %s", hidden, texts2)
		}
	}
}

func TestCosProfileOwnerNavUnchanged(t *testing.T) {
	owner := &cosPanel{client: &cosClient{role: "owner"}}
	nav := cosNavList(owner)
	if len(nav) != 20 {
		t.Fatalf("owner nav count = %d, want 20 (旧全量)", len(nav))
	}
	if nav[0].sec != cosSecWorkbench || nav[0].label != "工作台" {
		t.Fatalf("owner first nav = %+v, want 工作台", nav[0])
	}
	wantTop := []string{cosSecWorkbench, cosSecWork, cosSecBrief, cosSecAlerts, cosSecOrders, cosSecWorkLedger, cosSecAI, cosSecWorkspaceFiles}
	var top []string
	for _, e := range nav {
		if e.group == "" {
			top = append(top, e.sec)
		}
	}
	if strings.Join(top, ",") != strings.Join(wantTop, ",") {
		t.Errorf("owner top = %v, want %v", top, wantTop)
	}

	plat := &cosPanel{client: &cosClient{role: "owner", platform: true}}
	platNav := cosNavList(plat)
	if len(platNav) != 21 {
		t.Fatalf("platform nav count = %d, want 21", len(platNav))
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
	// 空分区按 ProfileHome 落点；已选分区不被重置（刷新/重渲不强制回默认）。
	ops := &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理"}}
	if !cosApplyProfileLanding(ops) || ops.section != ProfileHome(cosProfileOps) || ops.section != cosSecWorkbench {
		t.Fatalf("ops landing = %q, want ProfileHome(ops)=%q", ops.section, ProfileHome(cosProfileOps))
	}
	ops.section = cosSecOrders
	if cosApplyProfileLanding(ops) {
		t.Error("已有分区不应被重置回默认落点")
	}
	if ops.section != cosSecOrders {
		t.Fatalf("user section reset to %q, want orders", ops.section)
	}
	owner := &cosPanel{client: &cosClient{role: "owner"}}
	if !cosApplyProfileLanding(owner) || owner.section != ProfileHome(cosProfileOwner) {
		t.Fatalf("owner landing = %q, want %q", owner.section, ProfileHome(cosProfileOwner))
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
	ops := &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理", tenant: "TEN-UV", tenantName: "无人车运营台账"}}
	keys := map[string]bool{}
	labels := map[string]string{}
	for _, it := range a.cosPaletteItems(ops) {
		keys[it.key] = true
		labels[it.key] = it.label
	}
	if !keys["wb"] || labels["wb"] != "我的工作" {
		t.Errorf("ops palette wb = %q (present=%v), want 我的工作", labels["wb"], keys["wb"])
	}
	for _, keep := range []string{"wb", "mywork", "follow", "ai", "brief", "alerts", "work-ledger", "orders", "kpi", "learning", "ledger", "settings", "refresh", "focus", "digest", "alma", "ask", "logout"} {
		if !keys[keep] {
			t.Errorf("ops palette missing allowed entry %q", keep)
		}
	}
	for _, gone := range []string{"approvals", "todo", "mentions", "vehicles", "vehicle-ops", "reconcile", "plan", "billing", "members", "sources", "platform-admin", "rules", "approval-center", "system-security", "my-2fa", "uvd-alerts", "notifications"} {
		if keys[gone] {
			t.Errorf("ops palette must hide %q (ProfileAllows=false)", gone)
		}
	}

	// owner / platform：命令面板保持全量（工作台标签仍是 工作台）。
	owner := &cosPanel{client: &cosClient{role: "owner"}}
	okeys := map[string]bool{}
	olabels := map[string]string{}
	for _, it := range a.cosPaletteItems(owner) {
		okeys[it.key] = true
		olabels[it.key] = it.label
	}
	if olabels["wb"] != "工作台" {
		t.Errorf("owner palette wb label = %q, want 工作台", olabels["wb"])
	}
	for _, want := range []string{"approvals", "todo", "mentions", "vehicles", "members", "system-security"} {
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
	// 这些详情分区被 ProfileHides/ProfileAllows 藏出导航与 ⌘K，
	// 但「我的工作」去处理/审批/待办/提及的页内跳转必须仍能切进去。
	for _, sec := range []string{cosSecApprovals, cosSecTodo, cosSecMentions, cosSecVehicles, cosSecPlatformAdmin} {
		if ProfileAllows(cosProfileOps, sec) {
			t.Fatalf("precondition: ops should not allow %s in nav/palette", sec)
		}
		a.cosEnterSection(ops, sec)
		if ops.section != sec {
			t.Fatalf("cosEnterSection(%s) blocked: section = %q", sec, ops.section)
		}
	}
	// 进入「更多」成员（KPI）也要能切并自动展开「更多」组（即使此前手动收起）。
	oldOpen, oldCollapsed := cosNavGroupOpen, cosNavGroupCollapsed
	t.Cleanup(func() { cosNavGroupOpen, cosNavGroupCollapsed = oldOpen, oldCollapsed })
	cosNavGroupOpen = map[string]bool{}
	cosNavGroupCollapsed = map[string]bool{cosNavGroupMore: true}
	a.cosEnterSection(ops, cosSecKPI)
	if ops.section != cosSecKPI {
		t.Fatalf("cosEnterSection(kpi) blocked: section = %q", ops.section)
	}
	if cosNavGroupCollapsed[cosNavGroupMore] {
		t.Error("entering a 更多 member should clear collapsed marker")
	}
	if !cosProfileMoreExpanded(ops, cosProfileOps) {
		t.Error("更多 group should expand for active More member")
	}
}
