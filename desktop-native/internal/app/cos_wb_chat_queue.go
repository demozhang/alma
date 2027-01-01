package app

// 工作台聊天的本地队列 + 失败重试（2026-12-31 第 2 批 / 第 5 批，Orca queue / retry 模式）：
//   - 忙碌时输入排入本岗位会话队列（仅文本，不含图片/附件；空/超长/同文重复/带图附件都拒绝并提示）；
//     本轮真实成功（非失败/非空）后自动发下一条。
//   - 后端已有真 Stop（取消当前 turn、保留半截回答）：不新增并发/运行中插话；普通「停止」不自动发，
//     「停止并发送下一条」等当前 turn 真正结束（busy=false）后才发送队首，始终串行。
//   - 队列项可「编辑」：输入框为空时放回输入框并从队列移除；输入框已有纯文本草稿时与草稿交换
//     （原草稿留回该队列位置，两段文字都不丢）；输入框有待发图片/附件时拒绝并提示，避免把图配错文字。
//     队列项可上移/下移调整顺序；队列项与交换都受 2000 字上限校验。
//   - 失败消息 / 空回答提供「重试」：仅最后一轮且纯文本（无图片）可重试，重发同一问题；
//     重试保留旧失败/停止的半截（标注「已重试」），复用原用户问题只追加新的助手尝试，
//     不影响输入区正在写的草稿/附件；重试不是平台续写，图片请求需重新选图。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosWBQueueMax = 5
const cosWBQueueTextMax = cosWBQuestionMaxRunes // 与后端 ChatIn.question max_length 一致

// cosWBQueueEnqueue 把一条纯文本加入当前岗位队列；空/超长/同文重复/带图附件/满时
// 如实写入 attachErr 并返回 false（不改队列）。
func (a *App) cosWBQueueEnqueue(s *cosPanel, roleKey, text string) bool {
	text = strings.TrimSpace(text)
	wb := cosWBGet()
	if wb == nil {
		return false
	}
	if text == "" {
		wb.attachErr = "排队消息不能为空"
		return false
	}
	if len([]rune(text)) > cosWBQueueTextMax {
		wb.attachErr = fmt.Sprintf("排队消息最多 %d 字，请拆短再排队", cosWBQueueTextMax)
		return false
	}
	if len(wb.images) > 0 || len(wb.attachments) > 0 {
		wb.attachErr = "队列只收纯文本：请先移除图片/附件，或等本轮结束后再发送"
		return false
	}
	if wb.queue == nil {
		wb.queue = map[string][]string{}
	}
	q := wb.queue[roleKey]
	for _, item := range q {
		if strings.TrimSpace(item) == text {
			wb.attachErr = "这条消息已在队列中，未重复加入"
			return false
		}
	}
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

// cosWBQueueMove 把队列里的一条上移/下移一格（delta=-1 上移，+1 下移；越界安全忽略）。
func (a *App) cosWBQueueMove(roleKey string, idx, delta int) bool {
	wb := cosWBGet()
	if wb == nil {
		return false
	}
	q := wb.queue[roleKey]
	j := idx + delta
	if idx < 0 || idx >= len(q) || j < 0 || j >= len(q) {
		return false
	}
	q[idx], q[j] = q[j], q[idx]
	wb.queue[roleKey] = q
	return true
}

// cosWBQueueEdit 把队列里的一条放回输入框并从队列移除（不自动发送）。
// 交互约定：
//   - 输入框为空（或全空白）：搬运该项到输入框并从队列移除；
//   - 输入框已有纯文本草稿：与该项交换——输入框变成排队消息，原草稿留在队列原位置，两段文字都不丢；
//   - 输入框有待发图片/落盘附件：拒绝并提示，避免把图/附件配到另一段文字上（输入与队列均不变）；
//   - 队列项为空/超 2000 字：拒绝并提示，队列与输入不变。
func (a *App) cosWBQueueEdit(s *cosPanel, roleKey string, idx int) bool {
	wb := cosWBGet()
	if wb == nil || s == nil || cosWBChatRoleKey(s) != roleKey {
		return false
	}
	q := wb.queue[roleKey]
	if idx < 0 || idx >= len(q) {
		return false
	}
	item := q[idx]
	if strings.TrimSpace(item) == "" {
		wb.attachErr = "这条排队消息为空，无法放回输入框；请移除后重写"
		return false
	}
	if len([]rune(item)) > cosWBQueueTextMax {
		wb.attachErr = fmt.Sprintf("这条排队消息超过 %d 字上限，无法放回输入框；请先移除后重写", cosWBQueueTextMax)
		return false
	}
	curInput := wb.input
	if strings.TrimSpace(curInput) != "" {
		if len(wb.images) > 0 || len(wb.attachments) > 0 {
			wb.attachErr = "输入框里有待发图片或附件：请先发送或移除它们，再编辑排队消息（队列与输入均未改动）"
			return false
		}
		if len([]rune(curInput)) > cosWBQueueTextMax {
			wb.attachErr = fmt.Sprintf("输入框草稿超过 %d 字上限，放进队列会发不出去；请先缩短草稿再交换", cosWBQueueTextMax)
			return false
		}
		if strings.TrimSpace(curInput) == strings.TrimSpace(item) {
			// 草稿与排队项同文：只需把队列项移除，输入框保持原样，不产生重复。
			next := make([]string, 0, len(q)-1)
			next = append(next, q[:idx]...)
			next = append(next, q[idx+1:]...)
			if len(next) == 0 {
				delete(wb.queue, roleKey)
			} else {
				wb.queue[roleKey] = next
			}
			wb.attachErr = ""
			wb.focusComposer = true
			return true
		}
		// 交换：草稿进队列原位，排队项进输入框；@ 成员选择跟随当前草稿文本变化清空。
		// 通知引用只属于原草稿文本（队列不存引用），交换时清掉，避免把引用带到排队项上。
		q[idx] = curInput
		wb.input = item
		wb.pendingMentions = nil
		wb.notice = nil
		wb.attachErr = ""
		wb.focusComposer = true
		a.cosWBDraftPersistCurrent(s, wb, roleKey)
		return true
	}
	next := make([]string, 0, len(q)-1)
	next = append(next, q[:idx]...)
	next = append(next, q[idx+1:]...)
	if len(next) == 0 {
		delete(wb.queue, roleKey)
	} else {
		wb.queue[roleKey] = next
	}
	wb.input = item
	wb.attachErr = ""
	wb.focusComposer = true
	a.cosWBDraftPersistCurrent(s, wb, roleKey)
	return true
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
	if !a.cosWBSend(s, text) {
		// 同步发送失败（竞态忙/未登录/预检变化等）：把队首放回原处，不静默丢消息，并给出可重试提示。
		cur := wb.queue[roleKey]
		wb.queue[roleKey] = append([]string{text}, cur...)
		if strings.TrimSpace(wb.attachErr) == "" && strings.TrimSpace(wb.chatErr) == "" {
			wb.attachErr = "下一条发送失败，消息已保留在队首，可稍后重试"
		}
	}
}

// cosWBQueueAfterTurn 本轮真正结束（busy 已置 false、终态已落盘）后统一处理队列：
//   - 点过「停止并发送下一条」：清掉标志后只发当前岗位队首一条；预检超限/发送失败时保留消息并提示；
//   - 否则沿用旧行为：仅本轮真实成功（非失败/非取消/非空）才自动发下一条；普通停止不自动发。
//
// gen 守卫防止旧 turn 的迟到回调影响新会话/新 turn；roleKey 守卫防止串岗位。
func (a *App) cosWBQueueAfterTurn(s *cosPanel, roleKey string, gen int, err error) {
	wb := cosWBGet()
	if wb == nil || wb.gen != gen || wb.busy {
		return
	}
	armed, armedRole := wb.stopThenSend, wb.stopThenSendRole
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	if armed {
		if armedRole != roleKey || cosWBChatRoleKey(s) != roleKey {
			return
		}
		a.cosWBQueueSendNext(s, roleKey)
		return
	}
	if err != nil {
		return
	}
	msgs := wb.chat[roleKey]
	if len(msgs) == 0 {
		return
	}
	last := msgs[len(msgs)-1]
	if last.Role == "assistant" && last.WorkedSeconds > 0 && !last.Failed && !last.Cancelled &&
		strings.TrimSpace(last.Text) != "" {
		a.cosWBQueueSendNext(s, roleKey)
	}
}

// cosWBQueueList 输入区上方的队列条：仅文本；忙碌时只可移除/编辑/停止并发送下一条，
// 非忙碌时可发送下一条。普通「停止」不自动发；「停止并发送下一条」只在 busy 且队列非空时出现。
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
			if wb.busy && wb.stopThenSend && wb.stopThenSendRole == roleKey {
				hint = fmt.Sprintf("正在停止并发送下一条：当前回答真正结束后只发队首（排队 %d 条，仅文本，不含图片/附件）", len(q))
			}
			ui.Text(c, hint).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			if !wb.busy {
				if mgBtn(c.Key(s.key("wb-queue-send")), p, btnOpt{
					V: btnGhost, Sm: true, Label: "发送下一条",
				}).Shrink(0).Clicked() {
					a.cosWBQueueSendNext(s, roleKey)
				}
			} else {
				st := mgBtn(c.Key(s.key("wb-queue-stop-send")), p, btnOpt{
					V: btnGhost, Sm: true, Label: "停止并发送下一条", Disabled: wb.cancelRequested,
				})
				st.Shrink(0)
				st.Tooltip("先停止当前回答（保留已生成的部分），等本轮真正结束后只发送队首；队列其余保持不变")
				if st.Clicked() && !wb.cancelRequested {
					a.cosWBStopAndSendNext(s)
				}
			}
		})
		for i, item := range q {
			i, item := i, item
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("%d.", i+1)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				upIcon := ghostIcon{w: 22, radius: 6, icon: 12, fg: cosWBHintColor(p), hoverFg: p.Foreground,
					hoverBg: p.Muted.Alpha(0.5), dur: 200 * time.Millisecond, disabled: i == 0}
				if upIcon.build(c.Key(s.key(fmt.Sprintf("wb-queue-up-%d", i))), p, luChevronUp, "上移").Clicked() && i > 0 {
					a.cosWBQueueMove(roleKey, i, -1)
				}
				downIcon := ghostIcon{w: 22, radius: 6, icon: 12, fg: cosWBHintColor(p), hoverFg: p.Foreground,
					hoverBg: p.Muted.Alpha(0.5), dur: 200 * time.Millisecond, disabled: i == len(q)-1}
				if downIcon.build(c.Key(s.key(fmt.Sprintf("wb-queue-down-%d", i))), p, luChevronDown, "下移").Clicked() && i < len(q)-1 {
					a.cosWBQueueMove(roleKey, i, 1)
				}
				ui.Text(c, item).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
				ed := mgBtn(c.Key(s.key(fmt.Sprintf("wb-queue-edit-%d", i))), p, btnOpt{
					V: btnGhost, Sm: true, Label: "编辑",
				})
				ed.Shrink(0)
				ed.Tooltip("把这条放回输入框；输入框已有文字时会与草稿交换（两段都保留），不会自动发送")
				if ed.Clicked() {
					a.cosWBQueueEdit(s, roleKey, i)
				}
				if mgBtn(c.Key(s.key(fmt.Sprintf("wb-queue-del-%d", i))), p, btnOpt{
					V: btnGhost, Sm: true, Label: "移除",
				}).Shrink(0).Clicked() {
					a.cosWBQueueRemove(roleKey, i)
				}
			})
		}
	})
}

// cosWBRetryPlan 判断当前会话最后一轮是否可纯文本重试，返回原问题文本、其用户消息下标与引用。
// 只支持：最后一轮是 user（空回答占位被移除）或 failed/cancelled assistant + 它之前最近的 user；
// 连续多次重试失败时（user, 失败A, 失败B）仍能找到同一个原问题。
// 带图请求、非失败消息、非最后一轮都不提供重试（避免把图丢了或重复副作用）。
func cosWBRetryPlan(wb *cosWBState, roleKey string) (string, int, *cosWBChatQuote, bool) {
	if wb == nil {
		return "", -1, nil, false
	}
	msgs := wb.chat[roleKey]
	if len(msgs) == 0 {
		return "", -1, nil, false
	}
	last := msgs[len(msgs)-1]
	userIdx := -1
	switch {
	case last.Role == "user":
		userIdx = len(msgs) - 1
	case last.Role == "assistant" && (last.Failed || last.Cancelled):
		for j := len(msgs) - 2; j >= 0; j-- {
			if msgs[j].Role == "user" {
				userIdx = j
				break
			}
		}
	}
	if userIdx < 0 || userIdx >= len(msgs) {
		return "", -1, nil, false
	}
	u := msgs[userIdx]
	if strings.TrimSpace(u.Text) == "" || len(u.Images) > 0 {
		return "", -1, nil, false
	}
	var quote *cosWBChatQuote
	if u.Quote != nil {
		q := *u.Quote
		quote = &q
	}
	return u.Text, userIdx, quote, true
}

// cosWBRetryTarget 只要原问题文本的便捷包装（测试/调用方判可否重试）。
func cosWBRetryTarget(wb *cosWBState, roleKey string) (string, bool) {
	text, _, _, ok := cosWBRetryPlan(wb, roleKey)
	return text, ok
}

// cosWBRetryLast 重试最后一轮：保留旧失败/停止的半截（标注「已重试」），复用原用户问题只追加新的
// 助手尝试；输入区草稿/图片/附件/通知引用都保持不动。只恢复文本与原来的通知引用（如有）；
// 原图不落盘，因此带图请求不提供重试。
func (a *App) cosWBRetryLast(s *cosPanel) {
	wb := cosWBGet()
	if wb == nil || wb.busy || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	roleKey := cosWBChatRoleKey(s)
	text, userIdx, quote, ok := cosWBRetryPlan(wb, roleKey)
	if !ok {
		return
	}
	msgs := wb.chat[roleKey]
	oldAssistantIdx := -1
	if last := msgs[len(msgs)-1]; last.Role == "assistant" && (last.Failed || last.Cancelled) {
		oldAssistantIdx = len(msgs) - 1
	}
	// 和 cosWBSend 同一口径预检；超限时不动旧失败交换/重试能力。
	if msg := cosWBQuestionLimitError(s, text, quote); msg != "" {
		wb.attachErr = msg
		return
	}
	if oldAssistantIdx >= 0 {
		wb.chat[roleKey][oldAssistantIdx].Retried = true
	}
	if !a.cosWBSendWithOptions(s, text, cosWBSendOptions{retry: true, reuseUserIdx: userIdx, quote: quote}) {
		if oldAssistantIdx >= 0 && oldAssistantIdx < len(wb.chat[roleKey]) {
			wb.chat[roleKey][oldAssistantIdx].Retried = false
		}
	}
}
