package app

// 会话时间格式（Orca NativeChatMessageTimestamp）：
// 今天只显示 HH:MM；昨天「昨天 HH:MM」；同年「M月D日 HH:MM」；跨年带年份；悬停显示完整秒级时间。

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosWBChatTimeLabel(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	lt, nt := at.Local(), now.Local()
	ly, lm, ld := lt.Date()
	ny, nm, nd := nt.Date()
	if ly == ny && lm == nm && ld == nd {
		return lt.Format("15:04")
	}
	yy, ym, yd := nt.AddDate(0, 0, -1).Date()
	if ly == yy && lm == ym && ld == yd {
		return "昨天 " + lt.Format("15:04")
	}
	if ly == ny {
		return fmt.Sprintf("%d月%d日 %s", int(lm), ld, lt.Format("15:04"))
	}
	return fmt.Sprintf("%d年%d月%d日 %s", ly, int(lm), ld, lt.Format("15:04"))
}

func cosWBChatTimeFull(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.Local().Format("2006年1月2日 15:04:05")
}

// cosWBChatTime 画会话消息时间；字号走 Orca --text-xs（由调用方传入），opacity 用于
// 操作行 hover 才显现（Orca NativeChatAgentControls 的 timestamp 渐显）。
func cosWBChatTime(c *ui.Context, p *theme.Palette, at time.Time, fs float32, opacity float32) {
	if at.IsZero() {
		return
	}
	label := cosWBChatTimeLabel(at, time.Now())
	if label == "" {
		return
	}
	ui.Text(c, label).FontSize(fs).TextColor(p.MutedForeground).Shrink(0).
		Opacity(opacity).Tooltip(cosWBChatTimeFull(at))
}
