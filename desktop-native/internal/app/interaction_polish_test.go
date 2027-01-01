package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 2027-01-01 创始人指定设计系统参考落地第一批：
// M3 状态层 + Fluent 2/Geist Material 角色预设（Apple 底座不变）。

func TestInteractionStateLayerTable(t *testing.T) {
	light, dark := theme.Light(), theme.Dark()
	if got := stateAlpha(light, mgStateHover); got != stateHoverAlphaLight {
		t.Fatalf("light hover alpha = %v, want %v", got, stateHoverAlphaLight)
	}
	if got := stateAlpha(dark, mgStateHover); got != stateHoverAlphaDark {
		t.Fatalf("dark hover alpha = %v, want %v", got, stateHoverAlphaDark)
	}
	if got := stateAlpha(light, mgStatePressed); got != statePressedAlphaLight {
		t.Fatalf("light pressed alpha = %v, want %v", got, statePressedAlphaLight)
	}
	if got := stateAlpha(dark, mgStatePressed); got != statePressedAlphaDark {
		t.Fatalf("dark pressed alpha = %v, want %v", got, statePressedAlphaDark)
	}
	if stateHoverAlphaLight >= statePressedAlphaLight || stateHoverAlphaDark >= statePressedAlphaDark {
		t.Fatal("pressed layer must be stronger than hover in both themes")
	}
	if got := stateAlpha(light, mgStateRest); got != 0 {
		t.Fatalf("rest alpha = %v, want 0", got)
	}
	if got := stateAlpha(light, mgStateDisabled); got != stateDisabledOpacity {
		t.Fatalf("disabled opacity = %v, want %v", got, stateDisabledOpacity)
	}
	// rowHover is the shared hover layer, not a separate hand-picked value.
	if rowHover(light) != stateLayer(light, mgStateHover) {
		t.Fatal("rowHover(light) must equal stateLayer(hover)")
	}
	if rowHover(dark) != stateLayer(dark, mgStateHover) {
		t.Fatal("rowHover(dark) must equal stateLayer(hover)")
	}
	if rowPressed(light) == rowHover(light) || rowPressed(dark) == rowHover(dark) {
		t.Fatal("rowPressed must be visually distinct from rowHover")
	}
}

func TestButtonStatesUseOneLayer(t *testing.T) {
	for _, p := range []*theme.Palette{theme.Light(), theme.Dark()} {
		for _, v := range []btnVariant{btnPrimary, btnDestructive, btnOutline, btnOutlineSm, btnGhost, btnDanger} {
			restBg, restFg := mgBtnSurface(p, v, false, false)
			hoverBg, hoverFg := mgBtnSurface(p, v, true, false)
			pressBg, pressFg := mgBtnSurface(p, v, false, true)
			pressOverHoverBg, pressOverHoverFg := mgBtnSurface(p, v, true, true)
			if hoverBg == restBg && hoverFg == restFg {
				t.Errorf("variant %v: hover must differ from rest", v)
			}
			if pressBg == restBg && pressFg == restFg {
				t.Errorf("variant %v: pressed must differ from rest", v)
			}
			if pressBg == hoverBg && pressFg == hoverFg {
				t.Errorf("variant %v: pressed must differ from hover", v)
			}
			// Pressed is one layer: holding the pointer down replaces hover
			// instead of stacking both washes.
			if pressBg != pressOverHoverBg || pressFg != pressOverHoverFg {
				t.Errorf("variant %v: pressed stacked hover (hover+pressed %v/%v vs pressed %v/%v)", v, pressOverHoverBg, pressOverHoverFg, pressBg, pressFg)
			}
		}
	}
}

func TestMaterialRoleTable(t *testing.T) {
	roles := []mgMaterialRole{mgMatTooltip, mgMatToast, mgMatPopover, mgMatModal}
	want := []float32{10, 12, 14, 16}
	for i, r := range roles {
		if got := mgMaterialRadius(r); got != want[i] {
			t.Errorf("role %d radius = %v, want %v", r, got, want[i])
		}
		if i > 0 && mgMaterialRadius(r) <= mgMaterialRadius(roles[i-1]) {
			t.Errorf("role radii must grow tooltip < toast < popover < modal")
		}
	}
	// Every role renders with its material without panicking (shadows are
	// role-specific; the tester paints both palettes).
	for _, p := range []*theme.Palette{theme.Light(), theme.Dark()} {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Padding(24).Gap(12).Children(func() {
				for _, r := range roles {
					mgMaterialPanel(ui.Column(c).Width(200).Padding(10), p, r).Children(func() {
						ui.Text(c, "浮层角色")
					})
				}
			})
		}, 300, 360)
		tt.Frame()
		if !tt.HasText("浮层角色") {
			t.Fatalf("dark=%v: material panels did not render", p.Dark)
		}
	}
}

func TestMgBtnKeyboardFocusRingVisible(t *testing.T) {
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(24).Children(func() {
			mgBtn(c, p, btnOpt{V: btnPrimary, Label: "保存配置"})
		})
	}, 320, 160)
	tt.SetScale(2)
	tt.Frame()
	tt.Move(1, 1)
	tt.Frame()
	before := cloneRGBA(tt.Image())
	focused := false
	for i := 0; i < 6; i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused("保存配置") {
			focused = true
			break
		}
	}
	if !focused {
		t.Fatal("Tab never reached mgBtn 保存配置")
	}
	r, ok := tt.Find("保存配置")
	if !ok {
		t.Fatal("保存配置 not found")
	}
	img := tt.Image()
	sc := float32(img.Bounds().Dx()) / 320
	cx := r.X + r.W/2
	px, py := int(cx*sc), int((r.Y-2)*sc)
	if !pixelDiffers(before, img, px, py) {
		t.Fatalf("mgBtn has no visible keyboard focus ring above %+v", r)
	}
}
