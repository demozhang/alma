package app

// 会话内查找（2026-12-31 第 2 批，Orca NativeChatFindBar 的本地版）：
// 只在当前岗位已加载的消息文本里查找（大小写不敏感，按消息计数）；不搜工具结果、
// 不搜服务端未加载历史。上一/下一个跳到目标消息（用上一帧量到的 msgY，同「滚动到顶部」）。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWBFindMatches 返回包含 query 的消息下标（只看 user/assistant 的正文）。
func cosWBFindMatches(msgs []cosWorkChatMsg, query string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	out := make([]int, 0, 4)
	for i, m := range msgs {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		if strings.TrimSpace(m.Text) == "" {
			continue
		}
		if strings.Contains(strings.ToLower(m.Text), q) {
			out = append(out, i)
		}
	}
	return out
}

func cosWBFindCountLabel(n, idx int, query string) string {
	if strings.TrimSpace(query) == "" {
		return "输入文字查找"
	}
	if n == 0 {
		return "已加载消息中没有匹配"
	}
	if idx < 0 || idx >= n {
		idx = 0
	}
	return fmt.Sprintf("%d / %d 条消息", idx+1, n)
}

// cosWBFindJump 跳到 findJumpKey 指向的消息（目标 key 属于当前岗位会话才跳）。
func cosWBFindJump(wb *cosWBState, roleKey string) {
	if wb == nil || wb.findJumpKey == "" {
		return
	}
	key := wb.findJumpKey
	wb.findJumpKey = ""
	if !strings.HasPrefix(key, roleKey+"#") || wb.scroll == nil {
		return
	}
	y, ok := wb.msgY[key]
	if !ok {
		return
	}
	wb.followEnd, wb.scrollToEnd = false, false
	wb.scroll.ScrollTo(0, cosWBMessageTopTarget(y, wb.scroll.MaxY),
		ui.Animation{Duration: 220 * time.Millisecond, Ease: hdcEaseInOut})
}

// cosWBFindBar 查找条：输入 + 第 x / y 条消息 + 上一个 / 下一个 / 关闭查找。
func (a *App) cosWBFindBar(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, roleKey string) {
	if wb == nil || !wb.findOpen {
		return
	}
	msgs := wb.chat[roleKey]
	matches := cosWBFindMatches(msgs, wb.findQuery)
	if wb.findQuery != wb.findLastQuery {
		wb.findLastQuery = wb.findQuery
		wb.findIdx = 0
		if len(matches) > 0 {
			wb.findJumpKey = fmt.Sprintf("%s#%d", roleKey, matches[0])
		} else {
			wb.findJumpKey = ""
		}
	}
	if len(matches) == 0 {
		wb.findIdx = 0
	} else if wb.findIdx < 0 || wb.findIdx >= len(matches) {
		wb.findIdx = 0
	}
	findDisabled := len(matches) == 0
	ui.Column(c).FillWidth().Shrink(0).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(0, 14, 2, 14).AlignItems(ui.Center).Gap(6).Children(func() {
			ti := ui.TextInput(c.Key(s.key("wb-find-input")), &wb.findQuery)
			ti.Grow(1).MinWidth(0).Placeholder("在当前会话已加载消息中查找…")
			ui.Text(c, cosWBFindCountLabel(len(matches), wb.findIdx, wb.findQuery)).
				FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			if mgBtn(c.Key(s.key("wb-find-prev")), p, btnOpt{
				V: btnGhost, Sm: true, Label: "上一个", Disabled: findDisabled,
			}).Shrink(0).Clicked() && !findDisabled {
				wb.findIdx = (wb.findIdx - 1 + len(matches)) % len(matches)
				wb.findJumpKey = fmt.Sprintf("%s#%d", roleKey, matches[wb.findIdx])
			}
			if mgBtn(c.Key(s.key("wb-find-next")), p, btnOpt{
				V: btnGhost, Sm: true, Label: "下一个", Disabled: findDisabled,
			}).Shrink(0).Clicked() && !findDisabled {
				wb.findIdx = (wb.findIdx + 1) % len(matches)
				wb.findJumpKey = fmt.Sprintf("%s#%d", roleKey, matches[wb.findIdx])
			}
			if mgBtn(c.Key(s.key("wb-find-close")), p, btnOpt{
				V: btnGhost, Sm: true, Label: "关闭查找",
			}).Shrink(0).Clicked() {
				wb.findOpen = false
				wb.findQuery, wb.findLastQuery, wb.findJumpKey, wb.findIdx = "", "", "", 0
			}
		})
		// 诚实范围：只查当前岗位会话已加载的消息正文；不搜未加载历史、工具结果、附件正文。
		ui.Text(c, "范围：仅当前会话已加载消息；不含未加载历史、工具结果、附件正文").
			FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 14, 6, 14)
	})
}
