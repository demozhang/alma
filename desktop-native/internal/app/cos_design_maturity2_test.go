package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 第二批设计基座（Fluent 语义字阶/4px 间距、Carbon 两档数据表密度、Linear 安静导航、Raycast 键帽）。
func TestCosDesignMaturity2TokensAndDensity(t *testing.T) {
	if !(cosTypeCaption < cosTypeLabel && cosTypeLabel < cosTypeBody && cosTypeBody < cosTypeTitle && cosTypeTitle < cosTypeDisplay) {
		t.Fatalf("语义字阶应递增：%v %v %v %v %v", cosTypeCaption, cosTypeLabel, cosTypeBody, cosTypeTitle, cosTypeDisplay)
	}
	if cosTypeBody != 13 || cosTypeTitle != 15 {
		t.Fatalf("语义字阶映射异常：body=%v title=%v", cosTypeBody, cosTypeTitle)
	}
	for _, sp := range []float32{cosSpace1, cosSpace2, cosSpace3, cosSpace4, cosSpace6} {
		if sp <= 0 || int(sp)%4 != 0 {
			t.Fatalf("间距未落在 4px 阶梯：%v", sp)
		}
	}

	old, _ := polDensity.Load().(string)
	t.Cleanup(func() { polDensity.Store(old) })
	polDensity.Store("compact")
	if !cosTableCompact() || cosTableRowH() != 32 || cosTableHeadH() != 32 || cosTablePadY() != 4 || cosCardPadY() != 8 || cosCardGap() != 4 {
		t.Fatalf("compact 密度错误：compact=%v row=%v head=%v pad=%v cardPad=%v gap=%v",
			cosTableCompact(), cosTableRowH(), cosTableHeadH(), cosTablePadY(), cosCardPadY(), cosCardGap())
	}
	for _, d := range []string{"comfortable", "spacious", ""} {
		polDensity.Store(d)
		if cosTableCompact() || cosTableRowH() != 40 || cosTableHeadH() != 40 || cosTablePadY() != 6 || cosCardPadY() != 12 || cosCardGap() != 8 {
			t.Fatalf("%q 密度应回落标准 40：row=%v head=%v pad=%v cardPad=%v gap=%v", d, cosTableRowH(), cosTableHeadH(), cosTablePadY(), cosCardPadY(), cosCardGap())
		}
	}
}

// 订单/任务/库存表共用的 cosOrcaListHead + cosOrcaRow 必须真的随密度变高：紧凑 32、标准 40，
// 表头与行同高；不是只改常量没有接入布局。
func TestCosDesignMaturity2TableDensityLayout(t *testing.T) {
	old, _ := polDensity.Load().(string)
	t.Cleanup(func() { polDensity.Store(old) })
	pitch := func(density string) (float32, float32) {
		polDensity.Store(density)
		tt := ui.NewTester(func(c *ui.Context) {
			p := themeLightForTest()
			ui.Column(c).Width(700).Children(func() {
				cosOrcaListHead(c, p, func() {
					ui.Text(c, "列名").FontSize(cosTextTable).TextColor(p.MutedForeground)
				})
				r1 := cosOrcaRow(c, "r1", p, false, "行一", nil)
				r1.Children(func() { ui.Text(c, "行一").FontSize(cosTextTable).TextColor(p.Foreground) })
				r2 := cosOrcaRow(c, "r2", p, false, "行二", nil)
				r2.Children(func() { ui.Text(c, "行二").FontSize(cosTextTable).TextColor(p.Foreground) })
			})
		}, 760, 300)
		tt.Frame()
		h, ok := tt.Find("列名")
		if !ok {
			t.Fatal("找不到表头文字")
		}
		a, ok := tt.Find("行一")
		if !ok {
			t.Fatal("找不到行一")
		}
		b, ok := tt.Find("行二")
		if !ok {
			t.Fatal("找不到行二")
		}
		return b.Y - a.Y, h.Y
	}
	compactPitch, compactHeadY := pitch("compact")
	standardPitch, standardHeadY := pitch("comfortable")
	if compactPitch < 31 || compactPitch > 33 {
		t.Fatalf("紧凑档行距应约 32，实际 %.1f", compactPitch)
	}
	if standardPitch < 39 || standardPitch > 41 {
		t.Fatalf("标准档行距应约 40，实际 %.1f", standardPitch)
	}
	if standardPitch-compactPitch < 7 {
		t.Fatalf("两档行距差过小：compact=%.1f standard=%.1f", compactPitch, standardPitch)
	}
	if compactHeadY >= standardHeadY {
		t.Fatalf("表头应随档位变高：compact=%.1f standard=%.1f", compactHeadY, standardHeadY)
	}
}

// Raycast：命令面板/报警分类旁的键帽与数字键切换；可点按钮逻辑不变，数量为 0 的分类不能被快捷键切过去。
func TestCosDesignMaturity2AlertShortcutsAndKeycaps(t *testing.T) {
	exec := cosOpsLow("鲁B-E1", "E1", 10, true, true, "T-E1")
	idle := cosOpsLow("鲁B-I1", "I1", 14, true, false)
	d := cosOpsTestData("2027-01-01")
	d.LowBattery = []cosOpsLowBattery{exec, idle}
	d.Counts.LowBattery, d.Counts.LowBatteryOnline, d.Counts.LowBatteryExecuting, d.Counts.Total = 2, 2, 1, 2
	tt, _, texts := cosOpsBannerRender(t, "ops", d, 480, 1500)
	if !strings.Contains(texts, "执行中低电（1 台）") {
		t.Fatalf("默认应展开执行中低电详情：%s", texts)
	}
	tt.Key(0, ui.Key2)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "在线空闲低电（1 台）") {
		t.Fatalf("按 2 应切到在线空闲低电详情：%s", texts)
	}
	tt.Key(0, ui.Key3)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "在线空闲低电（1 台）") {
		t.Fatalf("任务延误数量为 0 时按 3 不应切走：%s", texts)
	}

	// 键帽本身必须可渲染出符号。
	var keyTT *ui.Tester
	keyTT = ui.NewTester(func(c *ui.Context) {
		cosKeycap(c, themeLightForTest(), "⌘K")
	}, 120, 40)
	keyTT.Frame()
	if !strings.Contains(strings.Join(keyTT.Texts(), "\n"), "⌘K") {
		t.Fatalf("键帽未渲染：%v", keyTT.Texts())
	}
	if got := cosOpsAlertShortcutHint(cosOpsAlertTabUnload, 0); got != "" {
		t.Fatalf("数量为 0 的分类不应显示键帽：%q", got)
	}
	if got := cosOpsAlertShortcutHint(cosOpsAlertTabDelay, 2); got != "3" {
		t.Fatalf("任务延误键位应为 3，实际 %q", got)
	}
}

// Linear 安静 chrome：未选中标题降权 500，选中 600；未选中不再常驻图标底块。
func TestCosDesignMaturity2QuietNav(t *testing.T) {
	p := themeLightForTest()
	inkOn, wOn := cosNavTitleStyle(p, true)
	inkOff, wOff := cosNavTitleStyle(p, false)
	if wOn != 600 || wOff != 500 {
		t.Fatalf("导航标题字重异常：active=%d inactive=%d", wOn, wOff)
	}
	if inkOn != p.Foreground {
		t.Fatalf("选中标题应保持前景色，实际 %v", inkOn)
	}
	if inkOff == inkOn {
		t.Fatal("未选中标题应降权，不应与选中前景完全一致")
	}
	if cosNavActiveBorder(p) == p.Border {
		t.Fatal("选中行边框应比常规描边更柔和")
	}
}
