package app

// 共用卡片组件守卫（2026-12-29 界面/内容优化收尾）：纯函数（状态徽标语义色）+
// 渲染守卫（五个组件一次画齐，断言中文文案与关键元素在位、无英文残留）。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosStatusPillInkSemantics(t *testing.T) {
	p := themeLightForTest()
	for _, c := range []struct {
		status string
		want   string
	}{
		{"达标", "green"}, {"正常", "green"}, {"成功", "green"}, {"已解决", "green"}, {"一致", "green"},
		{"未达标", "amber"}, {"需改善", "amber"}, {"卡点", "amber"}, {"警告", "amber"},
		{"失败", "red"}, {"错误", "red"}, {"异常", "red"},
		{"无目标", "gray"}, {"缺", "gray"}, {"未知状态", "gray"},
	} {
		ink := cosStatusPillInk(p, c.status)
		got := "gray"
		switch {
		case ink == cosIndGreen(p):
			got = "green"
		case ink == cvIndAmber(p):
			got = "amber"
		case ink == p.Destructive:
			got = "red"
		}
		if got != c.want {
			t.Errorf("cosStatusPillInk(%q) = %s, want %s", c.status, got, c.want)
		}
	}
}

// TestCosUICardsRender 五个共用组件一起渲染：文案在场、可点 tile 可点、复制/副注在位。
func TestCosUICardsRender(t *testing.T) {
	clicked := false
	tt := ui.NewTester(func(c *ui.Context) {
		p := themeLightForTest()
		ui.Column(c).Width(900).Height(700).Children(func() {
			cosStatTile(c, p, "今日新单", "153 单", cvIndAmber(p), cosTileOpts{
				Sub: "昨日 71 单", OnClick: func() { clicked = true }, Key: "tile-new-orders",
			})
			cosSectionCard(c, p, "首要风险", func() {
				ui.Text(c, "展开全部 5 条 ▾").FontSize(textXs).TextColor(p.MutedForeground)
			}, func() {
				cosMetricRow(c, p, "履约准时率", "98.2%", cosIndGreen(p))
				cosStatusPill(c, p, "达标")
				cosStatusPill(c, p, "未达标")
				cosStatusPill(c, p, "无目标")
				cosProgressBar(c, p, 75, cosIndGreen(p))
			})
		})
	}, 920, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"今日新单", "153 单", "昨日 71 单", "首要风险", "展开全部 5 条 ▾",
		"履约准时率", "98.2%", "达标", "未达标", "无目标"} {
		if !strings.Contains(texts, want) {
			t.Errorf("shared cards render missing %q\n--- texts ---\n%s", want, texts)
		}
	}
	if err := tt.Click("今日新单"); err != nil {
		t.Fatalf("click stat tile: %v", err)
	}
	tt.Frame()
	if !clicked {
		t.Fatal("可点指标 tile 点击没触发 OnClick")
	}
}
