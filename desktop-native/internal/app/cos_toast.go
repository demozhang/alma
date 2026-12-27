package app

// COS 操作反馈 toast（大厂取经 P2·「操作反馈 toast 挪右下」）：s.note 的反馈从
// 顶栏挪到内容区右下角，4 秒自动消失（c.After 到点重画），不抢顶栏标题带；
// 新的反馈进来即覆盖旧的。不改 s.note 的既有写入点（cosDecide/cosSetTenant/…）。

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosToastLife = 4 * time.Second

var cosToastSeen struct {
	text string
	at   time.Time
}

// cosToastView 右下角反馈条（在内容区底部、常驻对话条上方）。
func (a *App) cosToastView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s.note == "" {
		return
	}
	now := c.Now()
	if cosToastSeen.text != s.note {
		cosToastSeen.text, cosToastSeen.at = s.note, now
	}
	age := now.Sub(cosToastSeen.at)
	if age > cosToastLife {
		return
	}
	c.After(cosToastLife - age) // 到点重画把它收起
	ui.Row(c).FillWidth().Shrink(0).Justify(ui.End).Padding(0, 12, 4, 12).Children(func() {
		ui.Column(c).Shrink(0).Padding(6, 10).Radius(radiusMd).Background(p.Muted).Border(1, p.Border).Children(func() {
			ui.Text(c, s.note).FontSize(textSm).TextColor(p.Foreground).MaxLines(2).Wrap()
		})
	})
}
