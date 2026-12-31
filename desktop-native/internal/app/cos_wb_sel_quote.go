package app

// 选中回答片段→引用到聊天（Orca 第二轮「选中回答片段引用」）：
//   - 助手正文各自包一层 Selectable 容器（mygo 默认全窗可选文本共享根选区；独立容器才能按消息定位选区）；
//   - 松开鼠标后，在选区附近浮出「引用到聊天」；点击把所选片段写进输入区引用条
//     （复用既有 cosWBChatQuote{Kind:"message"} / 发送组装 / 上限裁剪），不发送请求、不改审批/工具范围；
//   - 仅助手回答正文可触发；其它区域（摘要/右栏/弹窗）的选区不出现这个按钮。

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosWBSelQuoteMinRunes = 1     // 非空选区即可（中文一词可只有 1~2 字）
	cosWBSelQuoteMaxRunes = 20000 // 选区读取上限（与 Alma 选择引用同量级）；入引用条时按 cosWBQuoteMaxRunes 裁剪
	cosWBSelQuoteEdge     = float32(8)
	cosWBSelQuoteGap      = float32(6)
)

// cosWBQuoteScope 一条助手消息正文的 Selectable 容器信息（按元素 ID 查）。
type cosWBQuoteScope struct {
	msgKey   string
	chatRole string
	sender   string
	atMS     int64
}

// cosWBSelQuoteState 当前打开的划词引用浮层：记住选区签名、文本、锚定消息与位置。
type cosWBSelQuoteState struct {
	open     bool
	sig      string
	msgKey   string
	chatRole string
	sender   string
	atMS     int64
	text     string
	rect     ui.Rect
	w, h     float32
}

// cosWBSelSig 选区签名（scope + 各段 rune 区间）；变化/消失即关闭旧浮层。
func cosWBSelSig(sel ui.TextSelection) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d", sel.Scope)
	for _, p := range sel.Parts {
		fmt.Fprintf(&b, "|%d:%d-%d", p.ID, p.Start, p.End)
	}
	return b.String()
}

// cosWBSelPartText 选区的一段文本（Start/End 为 rune 偏移，与 mygo SelectedText 一致）。
func cosWBSelPartText(p ui.SelectedText) string {
	rs := []rune(p.Text)
	a, b := min(max(p.Start, 0), len(rs)), min(max(p.End, 0), len(rs))
	if a >= b {
		return ""
	}
	return string(rs[a:b])
}

// cosWBSelQuoteText 把选区各段按段落换行拼成引用文本并去首尾空白；太短/超长/空返回 false。
func cosWBSelQuoteText(parts []ui.SelectedText) (string, bool) {
	lines := make([]string, 0, len(parts))
	for _, p := range parts {
		lines = append(lines, cosWBSelPartText(p))
	}
	text := strings.TrimSpace(strings.Join(lines, "\n"))
	n := utf8.RuneCountInString(text)
	if n < cosWBSelQuoteMinRunes || n > cosWBSelQuoteMaxRunes {
		return "", false
	}
	return text, true
}

// cosWBSelPillPos 浮层位置：默认贴选区右下角（右对齐选区右缘），下方空间不够就放到选区上方；
// 左右/顶部都夹在窗口内，避免按钮被裁掉（纯函数，测试靶）。
func cosWBSelPillPos(rect ui.Rect, w, h, ww, wh float32) (left, top float32) {
	if w <= 0 {
		w = 96
	}
	if h <= 0 {
		h = 26
	}
	left = rect.X + rect.W - w
	if left < cosWBSelQuoteEdge {
		left = cosWBSelQuoteEdge
	}
	if maxLeft := ww - cosWBSelQuoteEdge - w; left > maxLeft {
		left = maxLeft
	}
	if left < cosWBSelQuoteEdge {
		left = cosWBSelQuoteEdge
	}
	top = rect.Y + rect.H + cosWBSelQuoteGap
	if top+h+cosWBSelQuoteEdge > wh {
		top = rect.Y - h - cosWBSelQuoteGap
	}
	if top < cosWBSelQuoteEdge {
		top = cosWBSelQuoteEdge
	}
	return left, top
}

// cosWBSelQuoteToolbar 在会话线程末尾画划词引用浮层（每帧读 mygo 选区；不需要逐消息订阅指针）。
func (a *App) cosWBSelQuoteToolbar(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if c == nil || s == nil || wb == nil {
		return
	}
	st := &wb.selQuote
	sel, has := c.TextSelection()
	sig := ""
	if has {
		sig = cosWBSelSig(sel)
	}
	if st.open && (!has || sig != st.sig || sel.Dragging || !sel.Visible) {
		st.open = false
	}
	if !has {
		return
	}
	if !st.open {
		if !sel.Visible || sel.Dragging {
			return
		}
		anchor, ok := wb.selScopes[sel.Scope]
		if !ok {
			return // 选区不在任何助手回答正文里（摘要/右栏/弹窗等）：不弹这个按钮
		}
		text, ok := cosWBSelQuoteText(sel.Parts)
		if !ok {
			return
		}
		st.open, st.sig = true, sig
		st.msgKey, st.chatRole, st.sender, st.atMS = anchor.msgKey, anchor.chatRole, anchor.sender, anchor.atMS
		st.text, st.rect = text, sel.Rect
	} else if sel.Rect.W > 0 || sel.Rect.H > 0 {
		st.rect = sel.Rect // 页面滚动/布局变化时跟着选区
	}
	ww, wh := c.Size()
	left, top := cosWBSelPillPos(st.rect, st.w, st.h, ww, wh)
	ui.Overlay(c, func() {
		// KeepFocus：点按钮时不让选区因失焦先消失（与 Alma 选择引用 pill 同法）。
		bar := tipShadow(ui.Row(c.Key(s.key("wb-sel-bar"))).Absolute().Left(left).Top(top).
			AlignItems(ui.Stretch).Radius(radiusMd).Border(1, p.Border).Background(p.Popover).
			Role(ui.RoleToolbar).KeepFocus(), p)
		if b := bar.LayoutBounds(); b.W > 0 && (b.W != st.w || b.H != st.h) {
			st.w, st.h = b.W, b.H
			c.Invalidate()
		}
		bar.Children(func() {
			btn := ui.ButtonBase(c.Key(s.key("wb-sel-quote"))).Padding(3.25, 6.5).Gap(4.875).
				AlignItems(ui.Center).Label("引用到聊天")
			if btn.Hovered() {
				btn.Background(p.Muted)
			}
			btn.Children(func() {
				ui.Icon(c, luMessageSquare).Size(12, 12).Shrink(0).TextColor(p.PopoverForeground)
				ui.Text(c, "引用到聊天").FontSize(textXs).LineHeight(lhXs).FontWeight(500).
					TextColor(p.PopoverForeground).MaxLines(1)
			})
			if btn.Clicked() {
				msgKey, chatRole, sender, atMS, text := st.msgKey, st.chatRole, st.sender, st.atMS, st.text
				st.open = false
				c.ClearTextSelection()
				at := ""
				if atMS > 0 {
					at = time.UnixMilli(atMS).Format("2006-01-02 15:04")
				}
				wb.notice = &cosWBChatQuote{
					Kind: "message", ID: msgKey, Sender: strings.TrimSpace(sender), At: at,
					Text: cosChatStreamClip(text, cosWBQuoteMaxRunes), RoleKey: chatRole,
				}
				wb.focusComposer = true
				c.Invalidate()
			}
		})
	})
}
