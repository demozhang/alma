package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 统一 COS 工作台：主区固定当前岗位会话、功能模块都在右栏，侧栏顶部不再需要
// 后退/前进历史箭头（只会退回旧页面）。其它界面保持原样。

func setCOSWorkbenchForChromeTest(t *testing.T, panel *cosPanel) {
	t.Helper()
	old := cosMainSt
	t.Cleanup(func() { cosMainSt = old })
	cosMainSt = panel
}

func TestCosWorkbenchHidesHistoryNav(t *testing.T) {
	defer func(g string) { gwmGOOS = g }(gwmGOOS)
	setCOSWorkbenchForChromeTest(t, &cosPanel{
		section: cosSecInbox,
		client:  &cosClient{tenant: "TEN-SB2"},
	})
	if !cosHideWorkbenchHistoryNav() {
		t.Fatal("统一 COS 工作台应隐藏后退/前进")
	}
	if sbClusterNavVisible() {
		t.Fatal("统一 COS 工作台的侧栏按钮组不应画后退/前进")
	}
	wantW := float32(3*iconBtn + 2*sbClusterGap)
	if got := sbClusterShownW(); got != wantW {
		t.Fatalf("隐藏后退/前进后的按钮组宽 = %v，want %v（开关 + 搜索 + 新建）", got, wantW)
	}

	a := &App{}
	a.sb.width = 300
	for _, goos := range []string{"windows", "linux"} {
		gwmGOOS = goos
		a.sb.fv.clusterX, a.sb.fv.layerW = a.sbClusterRest(true), 300
		split := a.sbClusterSplit()
		end := a.sb.fv.clusterX + wantW + split
		wantEnd := float32(300 - sbClusterEndPad)
		if split <= 0 || end < wantEnd-0.01 || end > wantEnd+0.01 {
			t.Fatalf("%s: split %v，搜索/新建组右端在 %v，want %v", goos, split, end, wantEnd)
		}
	}
	gwmGOOS = "darwin"
	x := a.sbClusterRest(true)
	wantEnd := float32(300 - sbClusterEndPad)
	if end := x + wantW; end < wantEnd-0.01 || end > wantEnd+0.01 {
		t.Fatalf("darwin: 隐藏箭头后的按钮组右端在 %v，want %v", end, wantEnd)
	}
}

func TestNonCosShellsKeepHistoryNav(t *testing.T) {
	oldW3 := w3Cur
	w3Cur = w3State{}
	t.Cleanup(func() { w3Cur = oldW3 })

	for _, tc := range []struct {
		name  string
		panel *cosPanel
	}{
		{"普通 Alma", nil},
		{"COS 设置页（旧壳）", &cosPanel{section: cosSecSettings, client: &cosClient{tenant: "TEN-SB2"}}},
	} {
		setCOSWorkbenchForChromeTest(t, tc.panel)
		if cosHideWorkbenchHistoryNav() {
			t.Errorf("%s: 不应隐藏后退/前进", tc.name)
		}
		if !sbClusterNavVisible() {
			t.Errorf("%s: 侧栏按钮组仍应画后退/前进", tc.name)
		}
		if got := sbClusterShownW(); got != sbClusterW {
			t.Errorf("%s: 按钮组宽 = %v，want %v", tc.name, got, sbClusterW)
		}
	}
}

func TestCosWorkbenchChromeOmitsHistoryButtons(t *testing.T) {
	oldW3 := w3Cur
	w3Cur = w3State{}
	t.Cleanup(func() { w3Cur = oldW3 })
	setCOSWorkbenchForChromeTest(t, &cosPanel{
		section: cosSecInbox,
		client:  &cosClient{tenant: "TEN-SB2"},
	})

	a := &App{}
	a.sb.inited = true
	a.sb.width = 300
	a.sb.fv.clusterX, a.sb.fv.layerW = 16, 300
	a.sidebarShown = true
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(320).Height(60).Children(func() {
			a.sbChrome(c, themeLightForTest())
		})
	}, 320, 60)
	tt.Frame()

	for _, gone := range []string{a.cvNavLabel(true), a.cvNavLabel(false)} {
		if r, ok := tt.Find(gone); ok {
			t.Errorf("统一 COS 工作台仍画了历史按钮 %q @ %+v", gone, r)
		}
	}
	var xs []float32
	// 统一工作台隐藏 New Chat（新建会话走中间对话区，不再从侧栏跳离 /cos）。
	for _, key := range []string{"Toggle sidebar", "Search"} {
		aria, _ := a.a1SbTip(key)
		r, ok := tt.Find(aria)
		if !ok {
			t.Fatalf("统一 COS 工作台缺按钮 %q（aria %q）；texts=%q", key, aria, tt.Texts())
		}
		if len(xs) > 0 && r.X <= xs[len(xs)-1] {
			t.Fatalf("按钮 %q 的 x=%v 没有排在前一个按钮之后（%v）", key, r.X, xs)
		}
		xs = append(xs, r.X)
	}
	if aria, _ := a.a1SbTip("New Chat"); aria != "" {
		if r, ok := tt.Find(aria); ok {
			t.Errorf("统一 COS 工作台不应再画 New Chat（%q @ %+v）", aria, r)
		}
	}
	// 搜索入口打开 COS 工作台面板，不打开 Alma 的线程/设置面板。
	oldPal := cosPalSt
	t.Cleanup(func() { cosPalSt = oldPal })
	cosPalSt = &cosPalState{}
	a.pal.open = false
	if aria, _ := a.a1SbTip("Search"); aria != "" {
		if err := tt.Click(aria); err != nil {
			t.Fatalf("点搜索失败: %v", err)
		}
		if !cosPalGet().open {
			t.Errorf("搜索点击后 COS 面板应打开")
		}
		if a.pal.open {
			t.Errorf("搜索点击不应打开 Alma 面板")
		}
	}
}
