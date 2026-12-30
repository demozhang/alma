package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// cosWBRailTestSetup 构造非无人车统一壳 + 不触发网络请求的最小全局状态。
// 提前塞好 brief/orders/workspace-files 状态，点 rail 走 cosEnterSection 时不会拉网络。
func cosWBRailTestSetup(t *testing.T) (*App, *cosPanel, *cosWBState) {
	t.Helper()
	oldMain := cosMainSt
	oldOrders := cosordersSt
	oldCustomers := cosCustomersSt
	oldInventory := cosInventorySt
	oldWF := cosWorkspaceFilesSt
	oldIA := cosIASt
	t.Cleanup(func() {
		cosMainSt = oldMain
		cosordersSt, cosCustomersSt, cosInventorySt = oldOrders, oldCustomers, oldInventory
		cosWorkspaceFilesSt, cosIASt = oldWF, oldIA
	})
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "rail-", section: cosSecInbox}
	cosMainSt = panel
	cosordersSt = &cosordersState{board: &cosOrdersBoard{TenantID: "TEN-WI"}}
	cosWorkspaceFilesSt = &cosWorkspaceFilesState{tenant: "TEN-WI", docs: []cosWorkspaceDoc{{}}}
	panel.brief = &cosBrief{}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	return &App{}, panel, wb
}

func TestCosWorkbenchRailShownOnlyOnNonUnmannedUnifiedShell(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	for _, sec := range []string{cosSecInbox, cosSecBrief, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecAnalysis, cosSecWorkspaceFiles} {
		cosMainSt = &cosPanel{section: sec, client: &cosClient{tenant: "TEN-WI"}}
		if !cosWorkbenchRailShown() {
			t.Errorf("非无人车统一壳 section %q 应显示 rail", sec)
		}
	}
	// 设置页仍走原壳侧栏；rail 上的「设置」入口只负责把主区切过去。
	cosMainSt = &cosPanel{section: cosSecSettings, client: &cosClient{tenant: "TEN-WI"}}
	if cosWorkbenchRailShown() {
		t.Fatal("设置页应走原壳，不显示统一工作台 rail")
	}
	// 无人车保持现状：不显示 rail。
	cosMainSt = &cosPanel{section: cosSecBrief, client: &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账"}}
	if !cosWorkbenchSidebarActive() {
		t.Fatal("无人车统一侧栏仍应激活")
	}
	if cosWorkbenchRailShown() {
		t.Fatal("无人车租户不应显示 rail")
	}
}

func TestCosWorkbenchRailRendersTwoEntriesLeftOfSidebar(t *testing.T) {
	a, _, _ := cosWBRailTestSetup(t)
	tt := ui.NewTester(func(ctx *ui.Context) {
		p := themeLightForTest()
		ui.Column(ctx).Width(340).Height(900).Children(func() {
			a.cosSidebarWithWorkbenchRail(ctx, p, cosWorkbenchSidebarActive(), false, func() {
				a.cosWorkbenchSidebarHeader(ctx, p)
				a.cosWorkbenchSidebarNav(ctx, p)
			})
		})
	}, 360, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")

	if len(cosWorkbenchRailEntries) != 2 {
		t.Fatalf("rail 入口数 = %d，want 2（功能模块已全移右栏）", len(cosWorkbenchRailEntries))
	}
	wantLabels := []string{"工作台", "设置"}
	for i, want := range wantLabels {
		if got := cosWorkbenchRailEntries[i].label; got != want {
			t.Errorf("rail 第 %d 项 = %q，want %q", i, got, want)
		}
		r, ok := tt.Find(want)
		if !ok {
			t.Errorf("rail 缺可点入口 %q\n%s", want, texts)
			continue
		}
		if r.X < 0 || r.X+r.W > cosWorkbenchRailW+0.5 {
			t.Errorf("rail 入口 %q 落在 (%.1f..%.1f)，应在最左 %dpx rail 内", want, r.X, r.X+r.W, cosWorkbenchRailW)
		}
	}
	// 侧栏仍在 rail 右侧，保留岗位 Agent / 自动调度 / 全部岗位；没有「全部功能」文字列表。
	for _, want := range []string{"运营经理", "自动调度", "全部岗位（3）"} {
		r, ok := tt.Find(want)
		if !ok {
			t.Errorf("rail 旁侧栏缺 %q\n%s", want, texts)
			continue
		}
		if r.X < cosWorkbenchRailW-0.5 {
			t.Errorf("侧栏内容 %q 落在 rail 内 (x=%.1f)", want, r.X)
		}
	}
	if strings.Contains(texts, "全部功能") {
		t.Errorf("侧栏不应再有「全部功能」文字列表\n%s", texts)
	}
}

func TestCosWorkbenchRailClickSwitchesSectionAndKeepsChat(t *testing.T) {
	a, panel, wb := cosWBRailTestSetup(t)
	wb.chat["运营经理"] = []cosWorkChatMsg{{RoleKey: "运营经理", Role: "user", Text: "保留这段会话"}}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Row(ctx).Width(80).Height(900).Children(func() {
			a.cosWorkbenchRail(ctx, themeLightForTest())
		})
	}, 100, 920)
	tt.Frame()
	for _, it := range cosWorkbenchRailEntries {
		it := it
		if err := tt.Click(it.label); err != nil {
			t.Fatalf("点击 rail %q 失败: %v", it.label, err)
		}
		tt.Frame()
		if panel.section != it.sec {
			t.Fatalf("点 rail %q 后 section = %q，want %q", it.label, panel.section, it.sec)
		}
		msgs := wb.chat["运营经理"]
		if len(msgs) != 1 || msgs[0].Text != "保留这段会话" {
			t.Fatalf("点 rail %q 后会话状态丢失: %+v", it.label, msgs)
		}
	}
}

func TestCosWorkbenchRailWrapperHidesForUnmannedAndSettings(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	a := &App{}
	render := func() string {
		tt := ui.NewTester(func(ctx *ui.Context) {
			p := themeLightForTest()
			ui.Column(ctx).Width(340).Height(400).Children(func() {
				a.cosSidebarWithWorkbenchRail(ctx, p, cosWorkbenchSidebarActive(), false, func() {
					ui.Text(ctx, "SIDEBAR-BODY")
				})
			})
		}, 360, 420)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	cosMainSt = &cosPanel{section: cosSecBrief, client: &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账"}}
	if got := render(); !strings.Contains(got, "SIDEBAR-BODY") || strings.Contains(got, "工作台") {
		t.Errorf("无人车不应渲染 rail，只渲染原侧栏主体\n%s", got)
	}
	cosMainSt = &cosPanel{section: cosSecSettings, client: &cosClient{tenant: "TEN-WI"}}
	if got := render(); !strings.Contains(got, "SIDEBAR-BODY") || strings.Contains(got, "工作台") {
		t.Errorf("设置页走原壳，不应渲染统一工作台 rail\n%s", got)
	}
	cosMainSt = &cosPanel{section: cosSecInbox, client: &cosClient{tenant: "TEN-WI"}}
	if got := render(); !strings.Contains(got, "工作台") || strings.Contains(got, "看板") {
		t.Errorf("非无人车统一壳应渲染 rail（只有工作台/设置，模块都在右栏）\n%s", got)
	}
}
