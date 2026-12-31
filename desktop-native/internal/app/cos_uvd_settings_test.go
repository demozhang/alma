package app

import (
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosUVDSettingsTestCleanupAvail(t *testing.T, tenant string) {
	t.Helper()
	cosAvailMu.Lock()
	old, had := cosAvailByTenant[tenant]
	delete(cosAvailByTenant, tenant)
	cosAvailMu.Unlock()
	t.Cleanup(func() {
		cosAvailMu.Lock()
		if had {
			cosAvailByTenant[tenant] = old
		} else {
			delete(cosAvailByTenant, tenant)
		}
		cosAvailMu.Unlock()
	})
}

func cosRenderUVDSettingsPage(t *testing.T, panel *cosPanel, width, height int) (*ui.Tester, string) {
	t.Helper()
	oldEmbedded := cosWBEmbeddedModule
	cosWBEmbeddedModule = false // 设置首页在主区渲染，标题需要显示
	t.Cleanup(func() { cosWBEmbeddedModule = oldEmbedded })
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(float32(width)).Height(float32(height)).Children(func() {
			a.cosUVDSettingsContent(ctx, panel, themeLightForTest())
		})
	}, width+20, height+20)
	tt.Frame()
	return tt, strings.Join(tt.Texts(), "\n")
}

// ① UVD 新设置首页：cosOrcaHeader 标题/说明/返回 + 5 组卡片 + 全部可见项；两列布局。
func TestCosUVDSettingsContentRendersGroupsAndCards(t *testing.T) {
	tenant := "TEN-UVD-SET-RENDER"
	cosUVDSettingsTestCleanupAvail(t, tenant)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	panel := &cosPanel{
		client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: tenant, tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"},
		prefix: "uvd-",
	}
	tt, texts := cosRenderUVDSettingsPage(t, panel, 1120, 2000)
	if n := hits.Load(); n != 0 {
		t.Errorf("UVD 设置首页是纯前端页，不应发网络请求：实际 %d 次", n)
	}
	for _, want := range []string{
		"设置", "无人车工作台 · 规则、数据源、系统与团队管理", "← 返回",
		"规则与审批", "流程与自动化", "数据与插件", "系统与安全", "团队与账号",
		"3 项", "6 项", "4 项", "2 项",
		"以下为当前无人车租户可用的设置项",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("UVD 设置首页缺 %q\n%s", want, texts)
		}
	}
	for _, g := range cosSettingsGroups() {
		for _, it := range g.Items {
			if !strings.Contains(texts, it.Label) {
				t.Errorf("UVD 设置首页缺设置项 %q\n%s", it.Label, texts)
			}
		}
	}
	// 卡片式两列：同一组前两张卡应在同一行不同列（旧列表是单列上下堆叠）。
	r1, ok1 := tt.Find("业务规则")
	r2, ok2 := tt.Find("审批分工")
	if !ok1 || !ok2 {
		t.Fatalf("找不到前两张设置卡：业务规则=%v 审批分工=%v", ok1, ok2)
	}
	if math.Abs(float64(r1.Y-r2.Y)) > 8 {
		t.Errorf("前两张设置卡不在同一行：业务规则 y=%v 审批分工 y=%v", r1.Y, r2.Y)
	}
	if r1.X >= r2.X {
		t.Errorf("两列卡片 x 未分列：业务规则 x=%v 审批分工 x=%v", r1.X, r2.X)
	}
	if r3, ok := tt.Find("开通向导"); ok && r3.Y <= r1.Y {
		t.Errorf("第二行卡片未换行：开通向导 y=%v 业务规则 y=%v", r3.Y, r1.Y)
	}
	// 左栏/旧导航文案不属于设置首页内容。
	for _, bad := range []string{"分区导航", "小诺助理", "不可用"} {
		if strings.Contains(texts, bad) {
			t.Errorf("UVD 设置首页不应出现 %q\n%s", bad, texts)
		}
	}
}

// ② 不可用项过滤：单项隐藏不渲染；整组不可用连组标题一起不渲染；无「不可用」灰行。
func TestCosUVDSettingsContentFiltersHiddenItems(t *testing.T) {
	tenant := "TEN-UVD-SET-HIDDEN"
	cosUVDSettingsTestCleanupAvail(t, tenant)
	cosAvailMu.Lock()
	cosAvailByTenant[tenant] = &cosAvailEntry{hidden: map[string]bool{
		// 规则与审批整组隐藏
		cosSecRules: true, cosSecApprovalCenter: true, cosSecOnboarding: true,
		// 数据与插件里隐藏一项
		cosSecConfigCenter: true,
		// 团队与账号整组隐藏
		cosSecMembers: true, cosSecMy2FA: true,
	}}
	cosAvailMu.Unlock()
	panel := &cosPanel{
		client: &cosClient{tenant: tenant, tenantName: "无人车运营台账", role: "ops", userID: "USR-OPS"},
		prefix: "uvd-",
	}
	_, texts := cosRenderUVDSettingsPage(t, panel, 1120, 1800)
	for _, bad := range []string{
		"规则与审批", "业务规则", "审批分工", "开通向导",
		"映射与权限", "团队与账号", "成员与角色", "我的 2FA", "不可用",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("隐藏的设置组/项不应渲染 %q\n%s", bad, texts)
		}
	}
	for _, want := range []string{
		"流程与自动化", "工作流程", "自动化规则", "自定义通知",
		"数据与插件", "数据源", "连接器", "能力版本", "插件工具", "应用市场",
		"系统与安全", "系统扩展", "SSO 与用户组", "运维与智能",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("可见设置项缺 %q\n%s", want, texts)
		}
	}
}

// ③ 点击设置项进入既有 section（不新增路由/权限）；设置成员页不改写进入设置前的来源。
func TestCosUVDSettingsClickItemEntersExistingSection(t *testing.T) {
	tenant := "TEN-UVD-SET-CLICK"
	cosUVDSettingsTestCleanupAvail(t, tenant)
	panel := &cosPanel{
		client: &cosClient{tenant: tenant, tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"},
		prefix: "uvd-", section: cosSecSettings, settingsFrom: cosSecPatrol,
	}
	tt, _ := cosRenderUVDSettingsPage(t, panel, 1120, 2000)
	if err := tt.Click("我的 2FA"); err != nil {
		t.Fatalf("点击设置项失败：%v", err)
	}
	tt.Frame()
	if panel.section != cosSecMy2FA {
		t.Fatalf("点击设置项后 section = %q，want %q", panel.section, cosSecMy2FA)
	}
	if panel.settingsFrom != cosSecPatrol {
		t.Fatalf("进入设置成员页不应覆盖来源分区：%q", panel.settingsFrom)
	}
}

// ④ 返回：回进入设置前的非设置 UVD 分区；无效来源回 UVD 工作台，不回旧 Alma/旧导航。
func TestCosUVDSettingsBackNavigation(t *testing.T) {
	for _, tc := range []struct{ from, want string }{
		{cosSecPatrol, cosSecPatrol},
		{cosSecPlan, cosSecPlan},
		{cosSecWorkspaceFiles, cosSecWorkspaceFiles},
		{"", cosSecWorkbench},
		{cosSecSettings, cosSecWorkbench},
		{cosSecRules, cosSecWorkbench},   // 设置成员页不是合法来源
		{cosSecMembers, cosSecWorkbench}, // 设置成员页不是合法来源
		{cosSecOrders, cosSecWorkbench},  // 盛包专属分区不属于 UVD 真实功能
	} {
		panel := &cosPanel{settingsFrom: tc.from}
		if got := cosUVDSettingsBackTarget(panel); got != tc.want {
			t.Errorf("cosUVDSettingsBackTarget(from=%q) = %q, want %q", tc.from, got, tc.want)
		}
	}
	if got := cosUVDSettingsBackTarget(nil); got != cosSecWorkbench {
		t.Errorf("cosUVDSettingsBackTarget(nil) = %q, want %q", got, cosSecWorkbench)
	}

	// 真实点击返回按钮：来源分区 cosSecPatrol → 回巡检；再用 mock 后端避免空 base 的慢错误。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[],"count":0}`))
	}))
	defer srv.Close()
	tenant := "TEN-UVD-SET-BACK"
	cosUVDSettingsTestCleanupAvail(t, tenant)
	panel := &cosPanel{
		client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: tenant, tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"},
		prefix: "uvd-", section: cosSecSettings, settingsFrom: cosSecPatrol,
	}
	tt, _ := cosRenderUVDSettingsPage(t, panel, 1120, 2000)
	if err := tt.Click("← 返回"); err != nil {
		t.Fatalf("点击返回失败：%v", err)
	}
	tt.Frame()
	if panel.section != cosSecPatrol {
		t.Fatalf("返回后 section = %q，want %q", panel.section, cosSecPatrol)
	}
	if panel.settingsFrom != "" {
		t.Fatalf("离开设置域后应清空 settingsFrom：%q", panel.settingsFrom)
	}

	// 无有效来源（深链/直接进设置）：返回回 UVD 工作台，不回旧 Alma/旧导航。
	panel.section, panel.settingsFrom = cosSecSettings, ""
	tt.Frame()
	if err := tt.Click("← 返回"); err != nil {
		t.Fatalf("点击返回（无来源）失败：%v", err)
	}
	tt.Frame()
	if panel.section != cosSecWorkbench {
		t.Fatalf("无来源返回后 section = %q，want %q", panel.section, cosSecWorkbench)
	}
}

// ⑤ 统一侧栏判定：UVD 设置域 true 且左栏渲染 UVD 真实功能列；非 UVD 设置页行为不变。
func TestCosWorkbenchSidebarActiveUVDSettingsDomain(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	tenant := "TEN-UVD-SET-NAV"
	cosUVDSettingsTestCleanupAvail(t, tenant)
	uvd := &cosPanel{
		client: &cosClient{tenant: tenant, tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"},
		prefix: "uvd-", section: cosSecSettings,
	}
	cosMainSt = uvd
	for _, sec := range []string{cosSecSettings, cosSecMembers, cosSecRules, cosSecSystem, cosSecOpsIntel, cosSecMy2FA} {
		uvd.section = sec
		if !cosWorkbenchSidebarActive() {
			t.Errorf("UVD 设置域 section=%q 应保持统一侧栏", sec)
		}
		if !cosHideWorkbenchHistoryNav() {
			t.Errorf("UVD 设置域 section=%q 应隐藏旧历史后退/前进", sec)
		}
	}
	uvd.section = cosSecOrders
	if cosWorkbenchSidebarActive() {
		t.Error("UVD 盛包专属订单中心仍不应由统一侧栏接管")
	}

	// 非 UVD：设置页仍走原壳侧栏；收件箱工作台保持统一侧栏（既有行为不变）。
	nonUVD := &cosPanel{client: &cosClient{tenant: "TEN-SB-SET-NAV", tenantName: "盛包", role: "owner"}, section: cosSecSettings}
	cosMainSt = nonUVD
	if cosWorkbenchSidebarActive() {
		t.Error("非无人车设置页不应由统一侧栏接管")
	}
	nonUVD.section = cosSecInbox
	if !cosWorkbenchSidebarActive() {
		t.Error("非无人车收件箱工作台应保持统一侧栏")
	}

	// UVD 设置页左栏 = 「真实功能」列，不是旧「分区导航/小诺助理」。
	cosMainSt = uvd
	uvd.section = cosSecSettings
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(320).Height(1000).Children(func() {
			a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
			a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
		})
	}, 340, 1020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"无人车运营", "真实功能", "12 项", "工作台", "巡检", "排布", "工作区文件"} {
		if !strings.Contains(texts, want) {
			t.Errorf("UVD 设置页左栏缺真实功能内容 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"分区导航", "小诺助理", "岗位 Agent", "自动调度"} {
		if strings.Contains(texts, bad) {
			t.Errorf("UVD 设置页左栏不应出现旧侧栏 %q\n%s", bad, texts)
		}
	}
}

// ⑥ 设置首页分发：UVD 走新页（含返回/说明），非 UVD 继续旧设置页；cosMainShell 走分发函数。
func TestCosSettingsHomeContentDispatch(t *testing.T) {
	render := func(panel *cosPanel) (*ui.Tester, string) {
		oldEmbedded := cosWBEmbeddedModule
		cosWBEmbeddedModule = false
		t.Cleanup(func() { cosWBEmbeddedModule = oldEmbedded })
		a := &App{}
		tt := ui.NewTester(func(ctx *ui.Context) {
			ui.Column(ctx).Width(1000).Height(1600).Children(func() {
				a.cosSettingsHomeContent(ctx, panel, themeLightForTest())
			})
		}, 1020, 1620)
		tt.Frame()
		return tt, strings.Join(tt.Texts(), "\n")
	}

	uvdTenant := "TEN-UVD-SET-DISPATCH"
	cosUVDSettingsTestCleanupAvail(t, uvdTenant)
	uvdPanel := &cosPanel{
		client: &cosClient{tenant: uvdTenant, tenantName: "无人车运营台账", role: "viewer", userID: "USR-V"},
		prefix: "uvd-", section: cosSecSettings,
	}
	ttU, textsU := render(uvdPanel)
	if _, ok := ttU.Find("← 返回"); !ok {
		t.Errorf("UVD 设置首页应有返回按钮\n%s", textsU)
	}
	for _, want := range []string{"设置", "无人车工作台 · 规则、数据源、系统与团队管理", "规则与审批", "成员与角色"} {
		if !strings.Contains(textsU, want) {
			t.Errorf("UVD 分发新设置首页缺 %q\n%s", want, textsU)
		}
	}

	sbTenant := "TEN-SB-SET-DISPATCH"
	cosUVDSettingsTestCleanupAvail(t, sbTenant)
	sbPanel := &cosPanel{
		client: &cosClient{tenant: sbTenant, tenantName: "盛包", role: "owner"},
		prefix: "sb-", section: cosSecSettings,
	}
	ttS, textsS := render(sbPanel)
	if _, ok := ttS.Find("← 返回"); ok {
		t.Errorf("非 UVD 旧设置页不应渲染新统一壳返回按钮\n%s", textsS)
	}
	if strings.Contains(textsS, "无人车工作台") {
		t.Errorf("非 UVD 旧设置页不应出现无人车工作台文案\n%s", textsS)
	}
	for _, want := range []string{"设置", "规则、数据源、系统与团队管理", "规则与审批", "业务规则", "成员与角色"} {
		if !strings.Contains(textsS, want) {
			t.Errorf("非 UVD 旧设置页缺 %q\n%s", want, textsS)
		}
	}

	src, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatalf("read cos_sections.go: %v", err)
	}
	if !strings.Contains(string(src), "a.cosSettingsHomeContent(c, s, p)") {
		t.Error("cosMainShell 的 cosSecSettings 分支应走 cosSettingsHomeContent 分发")
	}
}

// 设置成员页图标不能全部落到默认盾牌（真实浏览器验收发现所有设置卡图标相同）。
func TestCosUVDSettingsItemsUseSpecificIcons(t *testing.T) {
	for _, g := range cosSettingsGroups() {
		for _, it := range g.Items {
			got := cosSectionIcon(it.Sec)
			if got == nil {
				t.Errorf("%s（%s）缺图标", it.Label, it.Sec)
			} else if got == cosIShield {
				t.Errorf("%s（%s）仍用默认盾牌图标", it.Label, it.Sec)
			}
		}
	}
}
