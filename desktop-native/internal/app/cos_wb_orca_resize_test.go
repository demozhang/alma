package app

import (
	"testing"
)

// Orca 三栏可拖：右栏左缘把手用真实 PointerDown/Move/Up 拖动后宽度变化（测试窗口 1520 宽，
// 内容列 1500，右栏默认 342 → 左缘 x≈1158；把手 4px，取 x=1160）。
func TestCosWBRightResizeDrag(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "rz-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if got := (&App{}).cosWBRightWidth(nil, wb); got != 342 {
		t.Fatalf("default width = %v, want 342", got)
	}
	// 左拖（dx<0）→ 右栏变宽。
	tt.Press(1160, 500)
	tt.Frame()
	tt.Move(1140, 500)
	tt.Frame()
	tt.Move(1110, 500)
	tt.Frame()
	tt.Release(1110, 500)
	tt.Frame()
	if wb.rightWidth <= 342 {
		t.Fatalf("左拖后右栏应变宽，got %v", wb.rightWidth)
	}
	widened := wb.rightWidth
	// 再右拖（从新的左缘 x≈1108）→ 变窄。
	tt.Press(1110, 500)
	tt.Frame()
	tt.Move(1130, 500)
	tt.Frame()
	tt.Move(1160, 500)
	tt.Frame()
	tt.Release(1160, 500)
	tt.Frame()
	if wb.rightWidth >= widened {
		t.Fatalf("右拖后右栏应变窄：widened=%v now=%v", widened, wb.rightWidth)
	}
}
