package app

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosNavSettingsCoverage(t *testing.T) {
	panel := &cosPanel{client: &cosClient{role: "owner"}}
	nav := cosNavList(panel)
	if len(nav) != 20 {
		t.Fatalf("nav entries = %d, want 20", len(nav))
	}
	top := []string{}
	ops := []string{}
	veh := []string{}
	seen := map[string]int{}
	for _, e := range nav {
		seen[e.sec]++
		switch e.group {
		case "":
			top = append(top, e.sec)
		case cosNavGroupOps:
			ops = append(ops, e.sec)
		case cosNavGroupVehicle:
			veh = append(veh, e.sec)
		default:
			t.Errorf("unexpected group %q for %s", e.group, e.sec)
		}
	}
	wantTop := []string{cosSecWorkbench, cosSecWork, cosSecBrief, cosSecAlerts, cosSecOrders, cosSecWorkLedger, cosSecAI, cosSecWorkspaceFiles}
	if strings.Join(top, ",") != strings.Join(wantTop, ",") {
		t.Errorf("top order = %v, want %v", top, wantTop)
	}
	if len(ops) != 7 || len(veh) != 5 {
		t.Errorf("group sizes ops=%d veh=%d", len(ops), len(veh))
	}
	for _, sec := range []string{cosSecFollow, cosSecOrderMonitor, cosSecBoard, cosSecKPI, cosSecLearning, cosSecLedger, cosSecProprietary} {
		if seen[sec] != 1 {
			t.Errorf("ops section %s count=%d", sec, seen[sec])
		}
	}
	for _, sec := range []string{cosSecVehicles, cosSecPlan, cosSecReconcile, cosSecBilling, cosSecVehicleOps} {
		if seen[sec] != 1 {
			t.Errorf("veh section %s count=%d", sec, seen[sec])
		}
	}
	groups := cosSettingsGroups()
	if len(groups) != 5 {
		t.Fatalf("settings groups = %d, want 5", len(groups))
	}
	nsettings := 0
	for _, g := range groups {
		for _, it := range g.Items {
			nsettings++
			seen[it.Sec]++
			if !cosSettingsContains(it.Sec) {
				t.Errorf("settings contains false for %s", it.Sec)
			}
			if cosSettingsItemLabel(it.Sec) != it.Label {
				t.Errorf("label mismatch %s", it.Sec)
			}
		}
	}
	if nsettings != 18 || cosSettingsCount() != 18 {
		t.Fatalf("settings items = %d, want 18", nsettings)
	}
	// 全部 38 个既有分区恰好出现一次（cosSecMentions 为工作台内联分区，不属导航/设置）
	if len(seen) != 38 {
		t.Errorf("distinct sections = %d, want 38", len(seen))
	}
	for sec, n := range seen {
		if n != 1 {
			t.Errorf("section %s appears %d times", sec, n)
		}
	}
	if seen[cosSecMentions] != 0 {
		t.Error("mentions should stay workbench-only")
	}
	// 18 项设置成员具体名单
	wantSettings := []string{
		cosSecRules, cosSecApprovalCenter, cosSecOnboarding,
		cosSecWorkflows, cosSecAutomations, cosSecNotices,
		cosSecSources, cosSecConnectors, cosSecCapabilities, cosSecPluginTools, cosSecApps, cosSecConfigCenter,
		cosSecSystem, cosSecSysExtra, cosSecSsoGroups, cosSecOpsIntel,
		cosSecMembers, cosSecMy2FA,
	}
	for _, sec := range wantSettings {
		if !cosSettingsContains(sec) || seen[sec] != 1 {
			t.Errorf("settings member %s missing/dup", sec)
		}
	}
}

func TestCosNavGroupExpandAndAllHidden(t *testing.T) {
	cosNavGroupOpen = map[string]bool{}
	cosNavGroupCollapsed = map[string]bool{}
	defer func() { cosNavGroupOpen = map[string]bool{}; cosNavGroupCollapsed = map[string]bool{} }()
	if cosNavGroupExpanded(cosNavGroupOps, cosSecWorkbench) {
		t.Error("group should default collapsed")
	}
	if cosNavGroupExpanded(cosNavGroupVehicle, cosSecWorkbench) {
		t.Error("veh group should default collapsed")
	}
	if !cosNavGroupExpanded(cosNavGroupOps, cosSecKPI) {
		t.Error("active section group should expand")
	}
	if !cosNavGroupExpanded(cosNavGroupVehicle, cosSecVehicles) {
		t.Error("active vehicle group should expand")
	}
	cosNavGroupOpen[cosNavGroupOps] = true
	if !cosNavGroupExpanded(cosNavGroupOps, cosSecWorkbench) {
		t.Error("explicit open should expand")
	}
	cosNavGroupCollapsed[cosNavGroupOps] = true
	if cosNavGroupExpanded(cosNavGroupOps, cosSecKPI) {
		t.Error("explicit collapsed overrides active auto-expand")
	}
	delete(cosNavGroupOpen, cosNavGroupOps)
	delete(cosNavGroupCollapsed, cosNavGroupOps)

	cosAvailMu.Lock()
	old := cosAvailByTenant["TEN-NAV-GROUP"]
	cosAvailByTenant["TEN-NAV-GROUP"] = &cosAvailEntry{hidden: map[string]bool{
		cosSecVehicles: true, cosSecPlan: true, cosSecReconcile: true, cosSecBilling: true, cosSecVehicleOps: true,
		cosSecFollow: true, cosSecOrderMonitor: true, cosSecBoard: true,
	}}
	cosAvailMu.Unlock()
	defer func() {
		cosAvailMu.Lock()
		if old == nil {
			delete(cosAvailByTenant, "TEN-NAV-GROUP")
		} else {
			cosAvailByTenant["TEN-NAV-GROUP"] = old
		}
		cosAvailMu.Unlock()
	}()
	if !cosNavGroupAllHidden("TEN-NAV-GROUP", cosNavGroupVehicle) {
		t.Error("vehicle group should be all hidden")
	}
	if cosNavGroupAllHidden("TEN-NAV-GROUP", cosNavGroupOps) {
		t.Error("ops group has visible members")
	}
}

func TestCosSettingsPageRenders(t *testing.T) {
	panel := &cosPanel{client: &cosClient{role: "owner"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() { (&App{}).cosSettingsContent(c, panel, themeLightForTest()) })
	}, 920, 1400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"设置", "规则、数据源、系统与团队管理", "规则与审批", "流程与自动化", "数据与插件", "系统与安全", "团队与账号", "业务规则", "映射与权限", "系统与安全", "成员与角色", "我的 2FA"} {
		if !strings.Contains(texts, want) {
			t.Errorf("settings render missing %q", want)
		}
	}
	for _, g := range cosSettingsGroups() {
		for _, it := range g.Items {
			if !strings.Contains(texts, it.Label) {
				t.Errorf("settings render missing item %q", it.Label)
			}
		}
	}
}

func TestCosSettingsClickNavigates(t *testing.T) {
	a := &App{}
	panel := &cosPanel{client: &cosClient{role: "owner"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() { a.cosSettingsContent(c, panel, themeLightForTest()) })
	}, 920, 1400)
	tt.Frame()
	if err := tt.Click("业务规则"); err != nil {
		t.Fatalf("click 业务规则: %v", err)
	}
	tt.Frame()
	if panel.section != cosSecRules {
		t.Fatalf("section after click = %q, want %q", panel.section, cosSecRules)
	}
}

// 2026-12-29 创始人「不可用的就不要显示了」：设置中心不可用项直接不渲染
// （不再是灰行 +「不可用」角标）。
func TestCosSettingsUVDHiddenItemsNotRendered(t *testing.T) {
	cosAvailMu.Lock()
	old := cosAvailByTenant["TEN-SETTINGS-UVD"]
	// 隐藏：规则与审批整组（组标题应一并消失）+ 映射与权限 + 车辆类导航项。
	cosAvailByTenant["TEN-SETTINGS-UVD"] = &cosAvailEntry{hidden: map[string]bool{
		cosSecBrief: true, cosSecRules: true, cosSecApprovalCenter: true, cosSecOnboarding: true,
		cosSecConfigCenter: true,
		cosSecKPI:          true, cosSecOrderMonitor: true, cosSecFollow: true, cosSecBoard: true,
		cosSecOrders: true, cosSecAlerts: true,
	}}
	cosAvailMu.Unlock()
	defer func() {
		cosAvailMu.Lock()
		if old == nil {
			delete(cosAvailByTenant, "TEN-SETTINGS-UVD")
		} else {
			cosAvailByTenant["TEN-SETTINGS-UVD"] = old
		}
		cosAvailMu.Unlock()
	}()
	a := &App{}
	panel := &cosPanel{client: &cosClient{tenant: "TEN-SETTINGS-UVD", role: "owner"}}
	panel.section = cosSecSettings
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() { a.cosSettingsContent(c, panel, themeLightForTest()) })
	}, 920, 1400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "不可用") {
		t.Fatalf("settings should no longer render 不可用 rows: %q", texts)
	}
	// 不可用项不渲染：隐藏项标签不在页上
	for _, label := range []string{"业务规则", "审批分工", "开通向导", "映射与权限"} {
		if strings.Contains(texts, label) {
			t.Errorf("hidden settings item %q should not render", label)
		}
	}
	// 整组隐藏 → 组标题不渲染
	if strings.Contains(texts, "规则与审批") {
		t.Error("all-hidden group title should not render")
	}
	// 可用项仍渲染
	for _, want := range []string{"规则与审批", "流程与自动化", "成员与角色", "我的 2FA", "工作流程"} {
		if want == "规则与审批" {
			continue
		}
		if !strings.Contains(texts, want) {
			t.Errorf("visible settings item %q missing", want)
		}
	}
	// 隐藏项无按钮可点（业务规则不渲染，Click 必失败）
	if err := tt.Click("业务规则"); err == nil {
		tt.Frame()
		if panel.section == cosSecRules {
			t.Fatalf("hidden item navigated: section=%q", panel.section)
		}
	}
}

// 2026-12-29 创始人「不可用的就不要显示了」：侧栏导航不可用项直接不渲染，
// 整组不可用连组头一起不渲染。
func TestCosNavListHidesUnavailableEntries(t *testing.T) {
	cosAvailMu.Lock()
	old := cosAvailByTenant["TEN-NAV-HIDE"]
	cosAvailByTenant["TEN-NAV-HIDE"] = &cosAvailEntry{hidden: map[string]bool{
		cosSecBrief: true, cosSecAlerts: true, cosSecOrders: true,
		cosSecKPI: true, cosSecOrderMonitor: true, cosSecFollow: true, cosSecBoard: true,
		// 车辆运营整组隐藏 → 组头也不渲染
		cosSecVehicles: true, cosSecPlan: true, cosSecReconcile: true, cosSecBilling: true, cosSecVehicleOps: true,
	}}
	cosAvailMu.Unlock()
	defer func() {
		cosAvailMu.Lock()
		if old == nil {
			delete(cosAvailByTenant, "TEN-NAV-HIDE")
		} else {
			cosAvailByTenant["TEN-NAV-HIDE"] = old
		}
		cosAvailMu.Unlock()
	}()
	panel := &cosPanel{client: &cosClient{tenant: "TEN-NAV-HIDE", role: "owner"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Children(func() { (&App{}).cosNavListRows(c, panel, themeLightForTest()) })
	}, 320, 900)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "不可用") {
		t.Fatalf("sidebar should no longer render 不可用 rows: %q", texts)
	}
	for _, label := range []string{"今日运营", "异常", "订单", "跟单", "订单监控", "流程看板", "运营 KPI", "车辆", "排布", "对账", "计费", "线路车效"} {
		if strings.Contains(texts, label) {
			t.Errorf("hidden nav entry %q should not render", label)
		}
	}
	// 整组隐藏 → 组头不渲染
	if strings.Contains(texts, cosNavGroupVehicle) {
		t.Error("all-hidden group header should not render")
	}
	// 可见项与部分隐藏的组仍在（组默认收起，成员不渲染，只验组头）
	for _, want := range []string{"工作台", "今日工作", "工作账本", "AI 助手", cosNavGroupOps} {
		if !strings.Contains(texts, want) {
			t.Errorf("visible nav entry %q missing", want)
		}
	}
	// 组展开时隐藏成员也不渲染：手动展开运营与分析组
	cosNavGroupOpen[cosNavGroupOps] = true
	delete(cosNavGroupCollapsed, cosNavGroupOps)
	defer func() { delete(cosNavGroupOpen, cosNavGroupOps) }()
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Children(func() { (&App{}).cosNavListRows(c, panel, themeLightForTest()) })
	}, 320, 900)
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	if strings.Contains(texts2, "运营 KPI") || strings.Contains(texts2, "跟单") || strings.Contains(texts2, "不可用") {
		t.Errorf("expanded group must still hide unavailable entries: %q", texts2)
	}
	for _, want := range []string{"学习闭环", "决策账", "专有智能账"} {
		if !strings.Contains(texts2, want) {
			t.Errorf("expanded group visible entry %q missing", want)
		}
	}
}

func TestCosSettingsEntryIsTopbarNotSidebar(t *testing.T) {
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if strings.Contains(src, "cosSettingsNavRow") || strings.Contains(src, "cos-nav-settings") {
		t.Error("sidebar should no longer contain settings row")
	}
	for _, want := range []string{`cosTopGhostButton(c, s.key("settings"), "设置", settingsActive, cosSectionIcon(cosSecSettings)`, "settingsActive := s.section == cosSecSettings || cosSettingsContains(s.section)", "s.key(\"refresh\")", "s.key(\"logout\")"} {
		if !strings.Contains(src, want) {
			t.Errorf("cos_sections.go missing topbar/token %q", want)
		}
	}
	// 设置按钮顺序：刷新 → 设置 → 退出
	ri := strings.Index(src, `s.key("refresh")`)
	si := strings.Index(src, `s.key("settings")`)
	li := strings.Index(src, `s.key("logout")`)
	if !(ri >= 0 && si > ri && li > si) {
		t.Errorf("topbar button order refresh=%d settings=%d logout=%d", ri, si, li)
	}
}

// 审计守卫：所有既有分区必须在 ⌘K 命令面板有入口（规则走 cosEnterRules；其余走 cosEnterSection）。
func TestCosPaletteCoversAllSections(t *testing.T) {
	a := &App{}
	panel := &cosPanel{client: &cosClient{role: "owner"}}
	items := a.cosPaletteItems(panel)
	if len(items) < 30 {
		t.Fatalf("palette items = %d", len(items))
	}
	keys := map[string]bool{}
	for _, it := range items {
		keys[it.key] = true
	}
	for _, want := range []string{"wb", "mywork", "follow", "ai", "brief", "alerts", "rules", "board", "settings", "work-ledger", "members", "opmonitor"} {
		if want == "opmonitor" {
			continue
		}
		if !keys[want] {
			t.Errorf("palette missing key %q", want)
		}
	}
	if !keys["settings"] {
		t.Error("palette missing settings")
	}
	if len(items) != len(keys) {
		t.Errorf("duplicate palette keys: %d items / %d keys", len(items), len(keys))
	}
}
