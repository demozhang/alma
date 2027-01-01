package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 2027-01-02 创始人反馈「右边的栏不能往左拉伸」：无人车右栏默认 480px，
// 左缘把手必须能向左拖宽到 720px（窗口够宽时），再向右拖窄；键盘方向键同理。
// 回归点：拖拽上限曾被误写成「当前生效宽度」，导致刚变宽就被钳回原宽。
func cosUVDRightResizeTestTester(t *testing.T, rs *cosUVDRightState) (*ui.Tester, *App) {
	t.Helper()
	oldRight, oldUnmanned, oldOps, oldMain := cosUVDRightSt, cosUnmannedSt, cosOpsAlertsSt, cosMainSt
	t.Cleanup(func() {
		cosUVDRightSt, cosUnmannedSt, cosOpsAlertsSt, cosMainSt = oldRight, oldUnmanned, oldOps, oldMain
	})
	cosUVDRightSt = rs
	cosUnmannedSt = &cosUnmannedState{tenant: "TEN-UVD", loading: true}
	cosOpsAlertsSt = nil
	client := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}
	panel := &cosPanel{client: client, prefix: "uvdrz-", section: cosSecBrief}
	cosMainSt = panel
	a := &App{}
	const winW, winH = float32(1320), float32(700)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(winW).Height(winH).Children(func() {
			ui.Box(c).Grow(1).Basis(0).MinWidth(0)
			a.cosUVDRightPanel(c, panel, themeLightForTest(), rs)
		})
	}, int(winW)+20, int(winH)+20)
	tt.Frame()
	return tt, a
}

func TestCosUVDRightResizeDragWidensFromDefault(t *testing.T) {
	rs := &cosUVDRightState{width: cosUVDRightDefaultW}
	tt, a := cosUVDRightResizeTestTester(t, rs)
	const winW float32 = 1320
	left := func() float32 { return winW - a.cosUVDRightEffectiveWidth(nil, rs) }
	if got := a.cosUVDRightEffectiveWidth(nil, rs); got != 480 {
		t.Fatalf("默认宽度=%v，期望 480", got)
	}

	// 往左拖 140px：右栏应从 480 变宽到 620（旧实现会钳回 480）。
	start := left()
	tt.Press(start, 300)
	tt.Frame()
	tt.Move(start-40, 300)
	tt.Frame()
	tt.Move(start-140, 300)
	tt.Frame()
	tt.Release(start-140, 300)
	tt.Frame()
	if got := a.cosUVDRightEffectiveWidth(nil, rs); got != 620 {
		t.Fatalf("向左拖 140px 后右栏宽=%v，期望 620（必须能超过默认宽度）", got)
	}

	// 继续往左拖超过上限：封顶 720。
	start = left()
	tt.Press(start, 300)
	tt.Frame()
	tt.Move(start-160, 300)
	tt.Frame()
	tt.Release(start-160, 300)
	tt.Frame()
	if got := a.cosUVDRightEffectiveWidth(nil, rs); got != 720 {
		t.Fatalf("向左拖超上限后右栏宽=%v，期望封顶 720", got)
	}

	// 再往右拖 100px：能变窄到 620。
	start = left()
	tt.Press(start, 300)
	tt.Frame()
	tt.Move(start+100, 300)
	tt.Frame()
	tt.Release(start+100, 300)
	tt.Frame()
	if got := a.cosUVDRightEffectiveWidth(nil, rs); got != 620 {
		t.Fatalf("向右拖 100px 后右栏宽=%v，期望 620", got)
	}
}

func TestCosUVDRightResizeKeyboardWidensPastCurrentWidth(t *testing.T) {
	rs := &cosUVDRightState{width: cosUVDRightDefaultW}
	tt, a := cosUVDRightResizeTestTester(t, rs)
	const winW float32 = 1320
	left := winW - a.cosUVDRightEffectiveWidth(nil, rs)
	tt.ClickAt(left+3, 300)
	tt.Frame()

	// ← 每次加宽 16px：480 → 496。旧实现上限=当前宽，按 ← 反而被钳回 480。
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if got := a.cosUVDRightEffectiveWidth(nil, rs); got != 496 {
		t.Fatalf("按 ← 后右栏宽=%v，期望 496", got)
	}

	// End 直接拉到上限 720。
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	if got := a.cosUVDRightEffectiveWidth(nil, rs); got != 720 {
		t.Fatalf("按 End 后右栏宽=%v，期望 720", got)
	}

	// Home 回到最小宽 360。
	tt.Key(0, ui.KeyHome)
	tt.Frame()
	if got := a.cosUVDRightEffectiveWidth(nil, rs); got != 360 {
		t.Fatalf("按 Home 后右栏宽=%v，期望 360", got)
	}
}
