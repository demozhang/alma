package app

// 工作台聊天的本地队列 + 失败重试（2026-12-31 第 2 批，Orca queue / retry 模式）：
//   - 忙碌时输入排入本岗位会话队列（仅文本，不含图片/附件）；本轮真实成功（非失败/非空）后自动发下一条。
//   - 后端没有并发 / Steer / Stop 协议：不显示「立即发送」「停止」，只做本轮结束后的串行队列。
//   - 失败消息 / 空回答提供「重试」：仅最后一轮且纯文本（无图片）可重试，重发同一问题；
//     重试不是平台续写，图片请求需重新选图。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosWBQueueMax = 5
const cosWBQueueTextMax = cosWBQuestionMaxRunes // 与后端 ChatIn.question max_length 一致

// cosWBQueueEnqueue 把一条文本加入当前岗位队列；满/超长时如实写入 attachErr 并返回 false。
func (a *App) cosWBQueueEnqueue(s *cosPanel, roleKey, text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	wb := cosWBGet()
	if wb == nil {
		return false
	}
	if len([]rune(text)) > cosWBQueueTextMax {
		wb.attachErr = fmt.Sprintf("排队消息最多 %d 字，请拆短再排队", cosWBQueueTextMax)
		return false
	}
	if wb.queue == nil {
		wb.queue = map[string][]string{}
	}
	q := wb.queue[roleKey]
	if len(q) >= cosWBQueueMax {
		wb.attachErr = fmt.Sprintf("排队已满（最多 %d 条），等本轮结束或先移除一条", cosWBQueueMax)
		return false
	}
	wb.queue[roleKey] = append(q, text)
	wb.attachErr = ""
	return true
}

// cosWBQueueRemove 移除当前岗位队列里的一条（按下标；越界安全忽略）。
func (a *App) cosWBQueueRemove(roleKey string, idx int) {
	wb := cosWBGet()
	if wb == nil {
		return
	}
	q := wb.queue[roleKey]
	if idx < 0 || idx >= len(q) {
		return
	}
	next := make([]string, 0, len(q)-1)
	next = append(next, q[:idx]...)
	next = append(next, q[idx+1:]...)
	if len(next) == 0 {
		delete(wb.queue, roleKey)
		return
	}
	wb.queue[roleKey] = next
}

// cosWBQueueSendNext 发送当前岗位队列的第一条（仅非忙碌时；岗位必须仍是当前岗位）。
func (a *App) cosWBQueueSendNext(s *cosPanel, roleKey string) {
	wb := cosWBGet()
	if wb == nil || wb.busy || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	if cur, _ := s.client.tenantInfo(); cur == "" {
		return
	}
	if cosWBChatRoleKey(s) != roleKey {
		return
	}
	q := wb.queue[roleKey]
	if len(q) == 0 {
		return
	}
	text := q[0]
	// 与发送同一口径预检：含引用/系统补充后超限时不要先把队首移出再失败，避免丢排队消息。
	if msg := cosWBSendLimitError(s, wb, text); msg != "" {
		wb.attachErr = msg
		return
	}
	if len(q) == 1 {
		delete(wb.queue, roleKey)
	} else {
		wb.queue[roleKey] = append([]string(nil), q[1:]...)
	}
	a.cosWBSend(s, text)
}

// cosWBQueueList 输入区上方的队列条：仅文本；忙碌时只可移除，非忙碌时可发送下一条。
func (a *App) cosWBQueueList(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, roleKey string) {
	if wb == nil {
		return
	}
	q := wb.queue[roleKey]
	if len(q) == 0 {
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Margin(0, 0, 8, 0).Padding(6, 8).Radius(8).
		Border(1, p.Border).Background(p.Muted.Alpha(0.28)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			hint := fmt.Sprintf("排队中 %d 条 · 本轮结束后自动发送（仅文本，不含图片/附件）", len(q))
			ui.Text(c, hint).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			if !wb.busy {
				if mgBtn(c.Key(s.key("wb-queue-send")), p, btnOpt{
					V: btnGhost, Sm: true, Label: "发送下一条",
				}).Shrink(0).Clicked() {
					a.cosWBQueueSendNext(s, roleKey)
				}
			}
		})
		for i, item := range q {
			i, item := i, item
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("%d.", i+1)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, item).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
				if mgBtn(c.Key(s.key(fmt.Sprintf("wb-queue-del-%d", i))), p, btnOpt{
					V: btnGhost, Sm: true, Label: "移除",
				}).Shrink(0).Clicked() {
					a.cosWBQueueRemove(roleKey, i)
				}
			})
		}
	})
}

// cosWBRetryTarget 判断当前会话最后一轮是否可纯文本重试，返回要重发的原问题文本。
// 只支持：最后一轮是 user（空回答占位被移除）或 failed assistant + 前一条 user；
// 带图请求、非失败消息、非最后一轮都不提供重试（避免把图丢了或重复副作用）。
func cosWBRetryTarget(wb *cosWBState, roleKey string) (string, bool) {
	if wb == nil {
		return "", false
	}
	msgs := wb.chat[roleKey]
	if len(msgs) == 0 {
		return "", false
	}
	last := msgs[len(msgs)-1]
	switch {
	case last.Role == "user":
		if strings.TrimSpace(last.Text) != "" && len(last.Images) == 0 {
			return last.Text, true
		}
	case last.Role == "assistant" && (last.Failed || last.Cancelled) && len(msgs) >= 2 && msgs[len(msgs)-2].Role == "user":
		u := msgs[len(msgs)-2]
		if strings.TrimSpace(u.Text) != "" && len(u.Images) == 0 {
			return u.Text, true
		}
	}
	return "", false
}

// cosWBRetryLast 重试最后一轮：移除失败交换（或只剩的空回答 user 消息）后用同一问题重新发送。
// 只恢复文本与原来的通知引用（如有）；原图不落盘，因此带图请求不提供重试。
func (a *App) cosWBRetryLast(s *cosPanel) {
	wb := cosWBGet()
	if wb == nil || wb.busy || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	roleKey := cosWBChatRoleKey(s)
	text, ok := cosWBRetryTarget(wb, roleKey)
	if !ok {
		return
	}
	msgs := wb.chat[roleKey]
	if len(msgs) == 0 {
		return
	}
	last := msgs[len(msgs)-1]
	var quote *cosWBChatQuote
	newMsgs := msgs
	if last.Role == "user" {
		if last.Quote != nil {
			q := *last.Quote
			quote = &q
		}
		newMsgs = msgs[:len(msgs)-1]
	} else {
		if len(msgs) < 2 {
			return
		}
		u := msgs[len(msgs)-2]
		if u.Quote != nil {
			q := *u.Quote
			quote = &q
		}
		newMsgs = msgs[:len(msgs)-2]
	}
	// 和 cosWBSend 同一口径预检；超限时不删旧失败交换，保留重试和原问题。
	previewQuote := quote
	if previewQuote == nil {
		previewQuote = wb.notice
	}
	if msg := cosWBQuestionLimitError(s, text, previewQuote); msg != "" {
		wb.attachErr = msg
		return
	}
	wb.chat[roleKey] = newMsgs
	wb.chatErr = ""
	if quote != nil {
		wb.notice = quote
	}
	a.cosWBSend(s, text)
}
