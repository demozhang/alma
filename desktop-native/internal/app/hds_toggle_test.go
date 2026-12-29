package app

// hdsSegment 点击行为守卫：点 Orvia 段一律回首页（含已在该侧时再点，修复前无效）。

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdsSegmentOrviaClickAlwaysGoesHome(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.current = "t1" // Alma 侧一个会话路线
	if got := a.cvRoute(); got != "t1" {
		t.Fatalf("setup route = %q", got)
	}
	// cur == side == hdsSideAlma：Orvia 段是当前显示的段（on=true），修复前点击无效。
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		hdsBitmaps()
		ui.Column(c).Fill().Background(pl.Background).Padding(8, 8).Children(func() {
			row := ui.Row(c).FillWidth().Height(22.75)
			row.Children(func() {
				a.hdsSegment(c, pl, hdsSideAlma, hdsSideAlma, "Orvia", "Orvia", hdsAlmaIcon(), nil, 0, 200, false)
			})
		})
	}, 300, 60)
	tt.SetScale(2)
	tt.Frame()
	if err := tt.Click("Orvia"); err != nil {
		t.Fatalf("click Orvia: %v", err)
	}
	tt.Frame()
	if got := a.cvRoute(); got != "" {
		t.Fatalf("clicking the shown Orvia tab must go home, route = %q", got)
	}
}

// TestHdsSegmentOtherSideClickWhileOn 去掉 !on 后其它段在「已在该侧」时重走同一路径，
// 不应跳回首页（只 Orvia 段有回首页语义）。
func TestHdsSegmentOtherSideClickWhileOn(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	a := New()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	a.hds.lastAgents = "/agents"
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		hdsBitmaps()
		ui.Column(c).Fill().Background(pl.Background).Padding(8, 8).Children(func() {
			row := ui.Row(c).FillWidth().Height(22.75)
			row.Children(func() {
				a.hdsSegment(c, pl, hdsSideHerdr, hdsSideHerdr, "Herdr", "Herdr", hdsBitmapSource(hdsHerdrBM), nil, 0, 200, false)
			})
		})
	}, 300, 60)
	tt.SetScale(2)
	tt.Frame()
	if err := tt.Click("Herdr"); err != nil {
		t.Fatalf("click Herdr: %v", err)
	}
	tt.Frame()
	if got := a.cvRoute(); got != "/agents" {
		t.Fatalf("clicking the shown Herdr tab keeps its side's route, got %q", got)
	}
}
