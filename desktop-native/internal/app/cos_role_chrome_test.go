package app

// 守卫：非 owner 租户岗位隐藏 Alma 通用外壳（机器人列表、终端/产物图标、
// 个人 | 工作区切换、Alma 侧栏页脚），owner 与平台管理员保持现状；
// COS 工作区仍可用、顶栏（刷新/设置/退出）不被隐藏。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func withCosMainForChromeTest(t *testing.T, p *cosPanel) {
	t.Helper()
	old := cosMainSt
	cosMainSt = p
	t.Cleanup(func() { cosMainSt = old })
}

func seedCosNavForChromeTest(t *testing.T) {
	t.Helper()
	oldOpen, oldCollapsed := cosNavGroupOpen, cosNavGroupCollapsed
	cosNavGroupOpen, cosNavGroupCollapsed = map[string]bool{}, map[string]bool{}
	t.Cleanup(func() { cosNavGroupOpen, cosNavGroupCollapsed = oldOpen, oldCollapsed })
}

// renderRoleChromeApp 以给定岗位 panel 渲染一帧完整主界面（/cos 工作区），
// 并预置租户可用性缓存，避免首帧探针起网络 goroutine。
func renderRoleChromeApp(t *testing.T, p *cosPanel) *ui.Tester {
	t.Helper()
	withCosMainForChromeTest(t, p)
	seedCosNavForChromeTest(t)
	cosAvailMu.Lock()
	oldAvail := cosAvailByTenant
	cosAvailByTenant = map[string]*cosAvailEntry{}
	if p != nil && p.client != nil {
		if id, _ := p.client.tenantInfo(); id != "" {
			cosAvailByTenant[id] = &cosAvailEntry{hidden: map[string]bool{}}
		}
	}
	cosAvailMu.Unlock()
	t.Cleanup(func() {
		cosAvailMu.Lock()
		cosAvailByTenant = oldAvail
		cosAvailMu.Unlock()
	})
	a, _ := liveApp()
	t.Cleanup(a.Close)
	a.current = ""
	a.settingsTree = map[string]any{}
	a.cv.page = cosRoute
	tt := ui.NewTester(a.View, 1280, 820)
	tt.Frame()
	return tt
}

func TestCosAlmaChromeGatingByProfile(t *testing.T) {
	cases := []struct {
		name string
		p    *cosPanel
		want bool
	}{
		{"nil panel（旧全量行为）", nil, true},
		{"owner", &cosPanel{client: &cosClient{role: "owner"}}, true},
		{"platform（保持现状）", &cosPanel{client: &cosClient{role: "owner", platform: true}}, true},
		{"ops", &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理"}}, false},
		{"finance", &cosPanel{client: &cosClient{role: "ops", roleLabel: "财务经理"}}, false},
		{"supply", &cosPanel{client: &cosClient{role: "ops", roleLabel: "供应经理"}}, false},
		{"warehouse", &cosPanel{client: &cosClient{role: "ops", roleLabel: "仓管"}}, false},
		{"sales", &cosPanel{client: &cosClient{role: "viewer", roleLabel: "销售经理"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withCosMainForChromeTest(t, tc.p)
			if got := cosAlmaChromeOn(); got != tc.want {
				t.Fatalf("cosAlmaChromeOn() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCosScopeSwitchHidesPersonalForNonOwner(t *testing.T) {
	render := func(p *cosPanel) string {
		withCosMainForChromeTest(t, p)
		app := &App{}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(300).Height(220).Children(func() {
				app.cosScopeSwitch(c, themeLightForTest())
				app.cosScopePill(c, themeLightForTest(), true)
				app.cosScopePill(c, themeLightForTest(), false)
			})
		}, 320, 240)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}

	ops := render(&cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理"}})
	if strings.Contains(ops, "个人") {
		t.Errorf("非 owner 租户岗位仍显示个人切换/个人胶囊:\n%s", ops)
	}
	if !strings.Contains(ops, "工作区") {
		t.Errorf("非 owner 租户岗位缺少工作区入口:\n%s", ops)
	}

	owner := render(&cosPanel{client: &cosClient{role: "owner"}})
	if !strings.Contains(owner, "个人") || !strings.Contains(owner, "工作区") {
		t.Errorf("owner 应保持个人 | 工作区切换:\n%s", owner)
	}

	platform := render(&cosPanel{client: &cosClient{role: "owner", platform: true}})
	if !strings.Contains(platform, "个人") || !strings.Contains(platform, "工作区") {
		t.Errorf("平台管理员应保持现状:\n%s", platform)
	}
}

func TestCosScopeNonOwnerCannotSwitchToPersonal(t *testing.T) {
	withCosMainForChromeTest(t, &cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理"}})
	app := &App{}
	app.cv.page = cosRoute
	app.cosScopeSwitchTo(true)
	if got := app.cvRoute(); got != cosRoute {
		t.Fatalf("非 owner 不允许切回个人区，route = %q, want %q", got, cosRoute)
	}
	// 工作区入口仍可用：个人路由点工作区回 /cos。
	app.cv.page = ""
	app.cosScopeSwitchTo(false)
	if got := app.cvRoute(); got != cosRoute {
		t.Fatalf("工作区入口应回 %q，got %q", cosRoute, got)
	}
}

func TestCosWorkspaceHidesAlmaChromeForNonOwner(t *testing.T) {
	p := &cosPanel{
		client: &cosClient{
			tenant: "T-ROLE", tenantName: "测试租户",
			role: "ops", roleLabel: "运营经理", userName: "运营张三",
		},
		authed: true, prefix: "cosm-", section: cosSecSettings,
	}
	tt := renderRoleChromeApp(t, p)

	// 通用 Alma 外壳：个人切换、机器人列表、页脚「More」、产物/终端图标。
	for _, hidden := range []string{"个人", "Bots", "More", "Terminal", "Changes", "Files", "Herdr"} {
		if _, ok := tt.Find(hidden); ok {
			t.Errorf("非 owner 租户岗位仍显示 Alma 外壳元素 %q", hidden)
		}
	}
	// COS 工作区与顶栏（刷新/设置/退出）保持可用，不空白。
	for _, want := range []string{"工作区", "分区导航", "测试租户", "工作台", "刷新", "设置", "退出"} {
		if !tt.HasText(want) {
			t.Errorf("非 owner 租户岗位 COS 工作区缺少 %q", want)
		}
	}
}

func TestCosWorkspaceKeepsOwnerAndPlatformChrome(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    *cosPanel
	}{
		{"owner", &cosPanel{
			client: &cosClient{
				tenant: "T-ROLE", tenantName: "测试租户",
				role: "owner", roleLabel: "所有者", userName: "所有者",
			},
			authed: true, prefix: "cosm-", section: cosSecSettings,
		}},
		{"platform", &cosPanel{
			client: &cosClient{
				role: "owner", platform: true, userName: "平台管理员",
			},
			authed: true, prefix: "cosm-", section: cosSecSettings,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := renderRoleChromeApp(t, tc.p)
			for _, want := range []string{"个人", "工作区", "分区导航"} {
				if !tt.HasText(want) {
					t.Errorf("%s 应保持现状，缺少 %q", tc.name, want)
				}
			}
			if _, ok := tt.Find("More"); !ok {
				t.Errorf("%s 应保持 Alma 侧栏页脚（More）", tc.name)
			}
		})
	}
}

func TestHdsSidebarNonOwnerFallsBackToWorkspace(t *testing.T) {
	p := &cosPanel{
		client: &cosClient{
			tenant: "T-ROLE", tenantName: "测试租户",
			role: "ops", roleLabel: "运营经理", userName: "运营张三",
		},
		authed: true, prefix: "cosm-", section: cosSecSettings,
	}
	withCosMainForChromeTest(t, p)
	seedCosNavForChromeTest(t)
	a, _ := liveApp()
	t.Cleanup(a.Close)
	a.settingsTree = map[string]any{}
	a.sb.width = 260
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(380).Height(760).Children(func() {
			a.hdsSidebar(c, themeLightForTest(), 1)
		})
	}, 400, 780)
	tt.Frame()
	if !tt.HasText("分区导航") || !tt.HasText("测试租户") {
		t.Fatalf("herdr 侧栏入口对非 owner 应回退工作区侧栏，texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("个人"); ok {
		t.Error("herdr 侧栏兜底仍显示个人切换")
	}
}

func TestArtRailHiddenForNonOwner(t *testing.T) {
	renderRail := func(p *cosPanel) *ui.Tester {
		withCosMainForChromeTest(t, p)
		a, _ := liveApp()
		t.Cleanup(a.Close)
		a.current = ""
		a.settingsTree = map[string]any{}
		a.sidebarShown = false
		s := a.artS()
		s.railPinned = true
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Children(func() {
				a.artRail(c, themeLightForTest())
			})
		}, 900, 600)
		tt.Frame()
		return tt
	}

	non := renderRail(&cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理"}})
	for _, hidden := range []string{"Terminal", "Changes", "Files"} {
		if _, ok := non.Find(hidden); ok {
			t.Errorf("非 owner 租户岗位仍显示产物/终端 rail 图标 %q", hidden)
		}
	}

	owner := renderRail(&cosPanel{client: &cosClient{role: "owner"}})
	if _, ok := owner.Find("Terminal"); !ok {
		t.Errorf("owner 应保持产物/终端 rail 图标，texts=%v", owner.Texts())
	}
}

func TestTitleStripToolsHiddenForNonOwner(t *testing.T) {
	renderTools := func(p *cosPanel) *ui.Tester {
		withCosMainForChromeTest(t, p)
		a, _ := liveApp()
		t.Cleanup(a.Close)
		a.current = ""
		a.settingsTree = map[string]any{}
		a.sidebarShown = false
		s := a.artS()
		s.railPinned = true
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(700).Height(60).Children(func() {
				a.tbTools(c, themeLightForTest(), 600)
			})
		}, 720, 80)
		tt.Frame()
		return tt
	}

	non := renderTools(&cosPanel{client: &cosClient{role: "ops", roleLabel: "运营经理"}})
	if _, ok := non.Find("Terminal"); ok {
		t.Errorf("非 owner 租户岗位标题条仍显示终端图标，texts=%v", non.Texts())
	}
	if _, ok := non.Find("More tabs"); ok {
		t.Errorf("非 owner 租户岗位标题条仍显示产物工具「…」入口")
	}

	owner := renderTools(&cosPanel{client: &cosClient{role: "owner"}})
	if _, ok := owner.Find("Terminal"); !ok {
		t.Errorf("owner 应保持标题条终端图标，texts=%v", owner.Texts())
	}
}
