package app

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 右栏最大宽按实际左侧占用算（左 rail 已删）：1440 窗口、侧栏 256 → 1440-320-266 = 854；
// 侧栏收起时 1440-320=1120 但封顶 900。
func TestCosWBRightMaxUsesActualSidebarOccupancy(t *testing.T) {
	a := &App{}
	a.sb.inited = true
	a.sidebarShown = true
	a.sb.width = 256
	var got float32
	tt := ui.NewTester(func(c *ui.Context) {
		got = a.cosWBRightMaxForWindow(c)
	}, 1440, 900)
	tt.Frame()
	if want := float32(854); got != want {
		t.Fatalf("1440/侧栏 256 右栏最大宽 = %v，want %v", got, want)
	}
	a.sidebarShown = false
	tt.Frame()
	if got != 900 {
		t.Fatalf("侧栏收起右栏最大宽 = %v，want 900（cap）", got)
	}
}

func contrastRatio(a, b ui.Color) float64 {
	lum := func(c ui.Color) float64 {
		f := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= 0.04045 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*f(c.R) + 0.7152*f(c.G) + 0.0722*f(c.B)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Orca 审计：浅色下 MutedForeground、橙色徽标、amber/neutral pill 文字对比度 ≥4.5。
func TestCosBatch1LightContrast(t *testing.T) {
	p := theme.Light()
	cases := []struct {
		name   string
		fg, bg ui.Color
	}{
		{"muted-on-background", p.MutedForeground, p.Background},
		{"orange-badge", cosWBOrangeInk(p), cosWBOrangeBg(p)},
	}
	for _, tc := range cases {
		if r := contrastRatio(tc.fg, tc.bg); r < 4.5 {
			t.Errorf("%s 对比度 %.2f < 4.5", tc.name, r)
		}
	}
	for _, tone := range []string{"amber", "default"} {
		fg, bg := cosOrcaTone(p, tone)
		if r := contrastRatio(fg, bg); r < 4.5 {
			t.Errorf("cosOrcaTone(%s) 对比度 %.2f < 4.5", tone, r)
		}
	}
}

// 右栏嵌入模块时不再重复画模块标题；直接渲染（非嵌入）仍保留标题。
func TestCosOrcaHeaderEmbeddedHidesTitle(t *testing.T) {
	p := themeLightForTest()
	s := &cosPanel{}
	old := cosWBEmbeddedModule
	t.Cleanup(func() { cosWBEmbeddedModule = old })
	cosWBEmbeddedModule = true
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(700).Height(100).Children(func() {
			cosOrcaHeader(c, s, p, "wbo", "订单", "", "", nil, nil, "", nil, nil)
		})
	}, 700, 100)
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "订单") {
		t.Fatalf("嵌入态不应重复画标题：%q", tt.Texts())
	}
	cosWBEmbeddedModule = false
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "订单") {
		t.Fatalf("非嵌入态应保留标题：%q", tt.Texts())
	}
}

// ⌘K 面板键盘：↓ 选择第二项、Enter 执行；输入变化后选择回到第一项。
func TestCosPaletteKeyboardSelectAndEnter(t *testing.T) {
	old := cosPalSt
	t.Cleanup(func() { cosPalSt = old })
	cosPalSt = &cosPalState{open: true}
	s := &cosPanel{section: cosSecInbox, client: &cosClient{tenant: "TEN-KB"}}
	s.client.role = "owner"
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(700).Children(func() {
			a.cosPaletteOverlay(c, s, themeLightForTest())
		})
	}, 1000, 700)
	tt.Frame()
	if !cosPalGet().open {
		t.Fatal("面板应打开")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cosPalGet().open {
		t.Fatal("Enter 后应关闭面板")
	}
	if s.section != cosSecWork {
		t.Fatalf("↓+Enter 应执行第二项 mywork，section=%q want %q", s.section, cosSecWork)
	}
}
