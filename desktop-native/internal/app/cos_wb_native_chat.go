package app

// Orca NativeChat 行为对齐（2026-12-31）：
//   - NativeChatWorkingStatus / useNativeChatElapsedSeconds：活动文案优先，否则按整秒显示
//     「已工作 X」；结束后「工作了 X」，失败保留半截正文时「X 后失败」。
//   - NativeChatToolRun：工具运行头按类别首用顺序说人话（已查询/已搜索/…），完成后显示成功勾。
//   - NativeChatAgentControls / NativeChatUserMessageRow：复制消息、把这条消息滚到顶部、时刻。
//   - NativeChatComposerWorkspace：输入区下方显示当前真实租户与岗位上下文。
//
// 不伪造协议没有的能力：Reply/Fork/Rewind、Stop、后台任务运行中胶囊和 BotUpdateFold
// 需要会话/任务/流式工具事件支撑，当前后端都拿不到这些真值。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosWBScrollMessageRoom = 13
const cosWBQuoteMaxRunes = 1000
const cosWBQuestionMaxRunes = 2000

// cosWBThreadSubject 当前会话的真实首条用户消息（Orca 代理消息头里的 Re: 主题）。
// 没有用户文字（如仅图片/空会话）返回空串，不编造主题。
func cosWBThreadSubject(wb *cosWBState, chatRole string, idx int) string {
	if wb == nil {
		return ""
	}
	msgs := wb.chat[chatRole]
	for i := 0; i < len(msgs) && i <= idx; i++ {
		if msgs[i].Role != "user" {
			continue
		}
		s := strings.Join(strings.Fields(msgs[i].Text), " ")
		if s != "" {
			return cosChatStreamClip(s, 120)
		}
	}
	return ""
}

// Orca NativeChatReplyAction / NativeChatForkAction 使用 Reply、GitFork 线条图标。
// 本项目图标表里没有这两枚，按 lucide 原始路径补上，消息操作行统一为 24px 图标钮，
// 不再把「分叉」画成文字按钮（与 Orca NativeChatAgentControls 对齐）。
var (
	luWBReply   = lucide(`<polyline points="9 17 4 12 9 7"></polyline><path d="M20 18v-2a4 4 0 0 0-4-4H4"></path>`)
	luWBFork    = lucide(`<circle cx="12" cy="18" r="3"></circle><circle cx="6" cy="6" r="3"></circle><circle cx="18" cy="6" r="3"></circle><path d="M18 9v2c0 .6-.4 1-1 1H7c-.6 0-1-.4-1-1V9"></path><path d="M12 12v3"></path>`)
	luWBHistory = lucide(`<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"></path><path d="M3 3v5h5"></path><path d="M12 7v5l4 2"></path>`)
)

// cosWBHintColor 对齐 Orca --chat-hint：把 faint（MutedForeground）按 72% 叠到画布上，
// 比正文弱一档，只用于消息操作行图标和次要时间戳；hover 时再回到 Foreground。
func cosWBHintColor(p *theme.Palette) ui.Color {
	if p == nil {
		return ui.Color{}
	}
	return p.MutedForeground.Alpha(0.72)
}

// cosWBWorkStatus 对应 Orca NativeChatWorkingStatus 的文案优先级：
// pendingLabel（realtime 活动）> 实时耗时「已工作 X」>「工作了 X」> 失败「X 后失败」。
// 第二个返回值表示是否需要逐秒重绘。
func cosWBWorkStatus(wb *cosWBState, m cosWorkChatMsg, now time.Time) (string, bool) {
	if m.WorkedSeconds > 0 {
		status := "工作了 " + cosWBDurationText(m.WorkedSeconds)
		if m.Cancelled {
			status = "已停止生成 · 工作了 " + cosWBDurationText(m.WorkedSeconds)
		} else if m.Failed {
			status = cosWBDurationText(m.WorkedSeconds) + " 后失败"
		}
		if m.Retried {
			status += " · 已重试"
		}
		return status, false
	}
	if m.StartedAt > 0 {
		if wb != nil && wb.busy && strings.TrimSpace(wb.status) != "" {
			// Orca 的 pendingLabel 是当前真实活动（如读取上下文/生成回答），有它就替掉时钟。
			return wb.status, false
		}
		sec := int(now.Sub(time.UnixMilli(m.StartedAt)).Seconds())
		if sec < 0 {
			sec = 0
		}
		return "已工作 " + cosWBDurationText(sec), wb != nil && wb.busy
	}
	return "已回答", false
}

// cosWBNextSecondTick 到下一个整秒的时长：活时钟每整秒换一次字，避免每帧都重绘。
func cosWBNextSecondTick(startedAt int64, now time.Time) time.Duration {
	elapsed := now.Sub(time.UnixMilli(startedAt))
	if elapsed < 0 {
		elapsed = 0
	}
	next := time.Second - time.Duration(elapsed%time.Second)
	if next <= 0 {
		next = time.Second
	}
	return next
}

// cosWBMessageTopTarget 把「这条消息在滚动内容里的顶部」换算成目标滚动偏移。
// 与 Alma 的 hdcTurnTarget 同口径：消息顶到视口上方留 13px。
func cosWBMessageTopTarget(contentY, maxY float32) float32 {
	if maxY < 0 {
		maxY = 0
	}
	to := contentY - cosWBScrollMessageRoom
	if to < 0 {
		to = 0
	}
	if to > maxY {
		to = maxY
	}
	return to
}

// cosWBToolRunCategory 只决定工具运行头的人话动词/计数；图标仍沿用既有工具类别。
// COS 的 query_work_inbox / query_pending_approvals / query_open_tasks 是「查」不是
// 「改计划」，所以这里按 read 计入，避免把只读查询说成已更新计划。
func cosWBToolRunCategory(tool string) string {
	t := strings.ToLower(strings.TrimSpace(tool))
	switch t {
	case "query_work_inbox", "query_pending_approvals", "query_open_tasks":
		return "read"
	}
	return cosWBToolCategory(tool)
}

func cosWBToolRunClause(category string, count int) string {
	switch category {
	case "read":
		return fmt.Sprintf("已查询 %d 项数据", count)
	case "search":
		return fmt.Sprintf("已搜索 %d 次", count)
	case "list":
		return fmt.Sprintf("已列出 %d 项数据", count)
	case "write":
		return fmt.Sprintf("已处理 %d 项", count)
	case "command":
		return fmt.Sprintf("已运行 %d 条命令", count)
	case "web":
		return fmt.Sprintf("已搜索网页 %d 次", count)
	case "todo":
		return fmt.Sprintf("已更新计划 %d 次", count)
	default:
		return fmt.Sprintf("已使用 %d 个工具", count)
	}
}

// cosWBToolRunSentence 对齐 Orca nativeChatToolRunSentence：类别按首次出现顺序计数，
// 两段用「和」、三段以上用顿号连接。未知类别落到「已使用 N 个工具」。
func cosWBToolRunSentence(entries []cosWBToolEntry) string {
	order := make([]string, 0, 4)
	counts := map[string]int{}
	for _, e := range entries {
		cat := cosWBToolRunCategory(e.Tool)
		if counts[cat] == 0 {
			order = append(order, cat)
		}
		counts[cat]++
	}
	clauses := make([]string, 0, len(order))
	for _, cat := range order {
		clauses = append(clauses, cosWBToolRunClause(cat, counts[cat]))
	}
	switch len(clauses) {
	case 0:
		return ""
	case 1:
		return clauses[0]
	case 2:
		return clauses[0] + " 和 " + clauses[1]
	default:
		return strings.Join(clauses[:len(clauses)-1], "、") + "、" + clauses[len(clauses)-1]
	}
}

// cosWBToolCallWords 最新一条工具的人话摘要（动词 + 真实目标；目标来自参数，不补造）。
func cosWBToolCallWords(e cosWBToolEntry) string {
	verb := cosWBToolLabel(e.Tool)
	target := cosWBToolTarget(e.Args)
	if target != "" {
		return verb + " " + target
	}
	return verb
}

// cosWBToolProgressStatus tool 事件到达时显示在 WorkingStatus 前的活动文案。
// 只把真实工具转成人话，不把 query_work_inbox 这种内部名甩到工作状态行。
func cosWBToolProgressStatus(tool string) string {
	label := strings.TrimSpace(cosWBToolLabel(tool))
	label = strings.TrimPrefix(label, "查")
	if label == "" {
		return "已核对数据"
	}
	return "已核对：" + label
}

// cosWBCopyAction 对应 Orca NativeChatCopyButton：24px 热区、14px 图标，
// 复制成功就地变勾并写「已复制」，不弹 toast。
func (a *App) cosWBCopyAction(c *ui.Context, p *theme.Palette, controlKey, stateKey, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	label, icon, fg := "复制消息", luCopy, cosWBHintColor(p)
	if a.ux21Copied(c, stateKey) {
		label, icon, fg = "已复制", luCheck, cosIndGreen(p)
	}
	btn := ghostIcon{w: 24, radius: 6, icon: 14, fg: fg, hoverFg: p.Foreground,
		hoverBg: p.Muted.Alpha(0.5), dur: 200 * time.Millisecond}
	if btn.build(c.Key(controlKey), p, icon, label).Clicked() {
		if a.copiedAt == nil {
			a.copiedAt = map[string]time.Time{}
		}
		a.ux21Copy(c, stateKey, text)
	}
}

// cosWBQuoteMessageAction 引用一条会话消息（Orca NativeChatReplyAction）：把“谁说了什么”的
// 节选挂到输入区，发送时作为引用上下文带给后端；不提示“通知”、不改审批/工具范围。
func (a *App) cosWBQuoteMessageAction(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState,
	msgKey, chatRole, sender string, atMS int64, text string) {
	if wb == nil || s == nil || strings.TrimSpace(text) == "" {
		return
	}
	btn := ghostIcon{w: 24, radius: 6, icon: 14, fg: cosWBHintColor(p), hoverFg: p.Foreground,
		hoverBg: p.Muted.Alpha(0.5), dur: 200 * time.Millisecond}
	if btn.build(c.Key(s.key("wb-quote-"+msgKey)), p, luWBReply, "引用这条消息").Clicked() {
		at := ""
		if atMS > 0 {
			at = time.UnixMilli(atMS).Format("2006-01-02 15:04")
		}
		wb.notice = &cosWBChatQuote{
			Kind: "message", ID: msgKey, Sender: strings.TrimSpace(sender), At: at,
			Text: cosChatStreamClip(strings.TrimSpace(text), cosWBQuoteMaxRunes), RoleKey: chatRole,
		}
		wb.focusComposer = true
	}
}

// cosWBScrollTopAction 对应 Orca NativeChatAgentControls「将此消息滚动到顶部」。
// 目标取上一帧量得的消息内容坐标；用户上滚后不再自动跟随。
func (a *App) cosWBScrollTopAction(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, msgKey string) {
	if wb == nil || wb.scroll == nil || s == nil {
		return
	}
	btn := ghostIcon{w: 24, radius: 6, icon: 14, fg: cosWBHintColor(p), hoverFg: p.Foreground,
		hoverBg: p.Muted.Alpha(0.5), dur: 200 * time.Millisecond}
	if !btn.build(c.Key(s.key("wb-msg-top-"+msgKey)), p, cosICArrowUp, "将此消息滚动到顶部").Clicked() {
		return
	}
	contentY, ok := wb.msgY[msgKey]
	if !ok {
		return
	}
	wb.followEnd, wb.scrollToEnd = false, false
	wb.scroll.ScrollTo(0, cosWBMessageTopTarget(contentY, wb.scroll.MaxY),
		ui.Animation{Duration: 240 * time.Millisecond, Ease: hdcEaseInOut})
}

// cosWBComposerContext 对应 Orca NativeChatComposerWorkspace：输入区下方展示当前
// 真实租户（工作区）与岗位（本会话 Agent）。没有机器/分支就如实不显示，不拿假值凑。
func (a *App) cosWBComposerContext(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, roleLabel string) {
	if c == nil || s == nil {
		return
	}
	tenantName := ""
	if s.client != nil {
		_, tenantName = s.client.tenantInfo()
	}
	tenantName, roleLabel = strings.TrimSpace(tenantName), strings.TrimSpace(roleLabel)
	if tenantName == "" && roleLabel == "" {
		return
	}
	meta := cosWBChatMetaSize(wb)
	ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Margin(4, 12, 0, 0).Children(func() {
		if tenantName != "" {
			ui.Icon(c, luGlobe).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, tenantName).FontSize(meta).TextColor(p.MutedForeground).Shrink(0).
				MaxWidth(240).MaxLines(1).Ellipsis("…").Tooltip(tenantName)
		}
		if roleLabel != "" {
			ui.Icon(c, luFolder).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, roleLabel).FontSize(meta).TextColor(p.MutedForeground).Shrink(0).
				MaxWidth(200).MaxLines(1).Ellipsis("…").Tooltip("当前岗位：" + roleLabel)
		}
	})
}

// ---- 通知 → 对话（Orca BotItemChatLink + NativeChatReplyStrip 的最小落地）----

func cosWBClipRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

func cosWBQuoteFirstLine(text string) string {
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// cosWBQuoteExcerpt 引用条/气泡来源行用的摘要：跳过值班机器人的 emoji 标题行
// （「🤖 履约值班 Agent · 待办催办 · 日期」），避免「通知 · 发送人 · 发送人」重复。
func cosWBQuoteExcerpt(q *cosWBChatQuote) string {
	if q == nil {
		return ""
	}
	for _, line := range strings.Split(strings.TrimSpace(q.Text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "🤖") || strings.HasPrefix(line, "📌") {
			continue
		}
		return line
	}
	return cosWBQuoteFirstLine(q.Text)
}

// cosWBChatQuoteFromMention 把一条真实通知压成可带进聊天的最小上下文。
// 只存节选（1000 字），不把整篇催办复制进线程文件；完整原文仍在通知列表。
func cosWBChatQuoteFromMention(it cosMention) *cosWBChatQuote {
	text := strings.TrimSpace(it.Text)
	if text == "" {
		return nil
	}
	return &cosWBChatQuote{
		Kind: "notice", ID: strings.TrimSpace(it.ID),
		Sender: strings.TrimSpace(it.Sender), Channel: strings.TrimSpace(it.Channel),
		At: strings.TrimSpace(it.CreatedAt), Text: cosChatStreamClip(text, cosWBQuoteMaxRunes),
		SessionID: strings.TrimSpace(it.SessionID),
	}
}

// cosWBQuestionWithQuote 把「通知上下文」放在用户问题前，满足 ChatIn.question ≤2000 字。
// 通知正文预算优先让位于用户的真实问题，截断时用省略号明示。
func cosWBQuestionWithQuote(text string, q *cosWBChatQuote) string {
	text = strings.TrimSpace(text)
	if q == nil {
		return text
	}
	text = cosWBClipRunes(text, 1500)
	var head strings.Builder
	if q.Kind == "message" {
		head.WriteString("【引用消息】")
	} else {
		head.WriteString("【通知上下文】")
	}
	if q.Sender != "" {
		if q.Kind == "message" {
			head.WriteString("引用：" + q.Sender + "；")
		} else {
			head.WriteString("发送人：" + q.Sender + "；")
		}
	}
	if q.Channel != "" {
		head.WriteString("频道：" + q.Channel + "；")
	}
	if q.At != "" {
		head.WriteString("时间：" + q.At + "；")
	}
	head.WriteString("\n")
	tail := "\n\n【我的问题】\n" + text
	budget := cosWBQuestionMaxRunes - len([]rune(head.String())) - len([]rune(tail))
	body := strings.TrimSpace(q.Text)
	if budget <= 0 {
		body = ""
	} else {
		body = cosWBClipRunes(body, budget)
	}
	return cosWBClipRunes(head.String()+body+tail, cosWBQuestionMaxRunes)
}

// cosWBNotifyOpenChat 从通知点「对话」（对齐 Orca BotItemChatLink）：
//   - 通知带来源 session_id 时，打开该来源会话（本地按 session 线程持久化/恢复）；
//     同一 Slack 线程/同一个 COS 会话的通知共享同一会话，不再占用当前岗位主会话；
//   - 没有 session_id 时回退既有行为：在岗位主会话引用这条真实通知；
//   - 收起右栏回到主对话，并把通知挂到输入区；来源会话顶部有「返回主会话」。
//   - 正在回答时不切会话：流式回调仍写当前 wb.chat，切走会把回答串进别的会话。
func (a *App) cosWBNotifyOpenChat(s *cosPanel, it cosMention) {
	if s == nil {
		return
	}
	q := cosWBChatQuoteFromMention(it)
	if q == nil {
		return
	}
	wb := cosWBGet()
	if wb == nil || wb.busy {
		return
	}
	oldRoleKey := cosWBChatRoleKey(s)
	oldSession := strings.TrimSpace(wb.sessionID)
	newSession := strings.TrimSpace(it.SessionID)
	if wi := cosWIGet(); wi != nil {
		q.RoleKey = roleKeyForChat(cosWBRoleKey(wi))
	}
	if newSession != oldSession {
		// 进出来源会话时也把待发草稿归到旧会话，避免把旧草稿/图片带进通知来源会话。
		a.cosWBDraftStorePersist(s, wb, oldRoleKey, oldSession)
	}
	wb.sessionID = newSession
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
	wb.sessionTitle = ""
	if wb.sessionID != "" {
		parts := make([]string, 0, 2)
		if v := strings.TrimSpace(it.Sender); v != "" {
			parts = append(parts, v)
		}
		if v := strings.TrimSpace(it.Channel); v != "" {
			parts = append(parts, v)
		}
		wb.sessionTitle = strings.Join(parts, " · ")
	}
	if s.section != cosSecInbox {
		a.cosEnterSection(s, cosSecInbox)
	}
	wb.rightCollapsed = true
	// 立刻存旧会话 / 载入目标来源会话，避免第一帧还把旧会话消息画在新会话标题下。
	cosWBThreadsEnsure(s, wb)
	if newSession != oldSession {
		cosWBDraftRestore(wb, cosWBChatRoleKey(s), strings.TrimSpace(wb.sessionID))
	}
	// 本次入口明确要就这条通知提问：引用条盖在目标会话草稿之上。
	wb.notice = q
}

// cosWBSessionGoHome 从来源会话返回当前岗位主会话（先存来源会话，再载入主会话）。
// 正在回答时不允许切走，避免流式回答写错会话。
func (a *App) cosWBSessionGoHome(s *cosPanel) {
	wb := cosWBGet()
	if wb == nil || wb.busy {
		return
	}
	roleKey := cosWBChatRoleKey(s)
	oldSession := strings.TrimSpace(wb.sessionID)
	if oldSession != "" {
		a.cosWBDraftStorePersist(s, wb, roleKey, oldSession)
	}
	wb.sessionID, wb.sessionTitle, wb.notice = "", "", nil
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
	cosWBThreadsEnsure(s, wb)
	cosWBDraftRestore(wb, roleKey, wb.sessionID)
}

// cosWBComposerQuoteStrip 输入区上方的通知引用条（Orca NativeChatReplyStrip）：
// 说清这条提问从哪条通知来，可一键取消；发送后它会变成用户气泡里的来源行。
func (a *App) cosWBComposerQuoteStrip(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if c == nil || s == nil || wb == nil || wb.notice == nil {
		return
	}
	q := wb.notice
	label := "就通知提问"
	if q.Kind == "message" {
		label = "引用消息"
	}
	if q.Sender != "" {
		label += " · " + q.Sender
	}
	ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Margin(0, 0, 6, 0).
		Padding(5, 7).Radius(8).Background(p.Muted.Alpha(0.7)).Children(func() {
		ui.Icon(c, luMessageSquare).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
		ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
		if first := cosWBQuoteExcerpt(q); first != "" {
			ui.Text(c, "· "+cosChatStreamClip(first, 48)).FontSize(textXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…").Tooltip(q.Text)
		} else {
			ui.Box(c).Grow(1)
		}
		btn := ghostIcon{w: 22, radius: 6, icon: 12, fg: p.MutedForeground, hoverFg: p.Foreground,
			hoverBg: p.Muted.Alpha(0.6), dur: 180 * time.Millisecond}
		clearTip := "取消引用通知"
		if q.Kind == "message" {
			clearTip = "取消引用"
		}
		if btn.build(c.Key(s.key("wb-notice-clear")), p, luX, clearTip).Clicked() {
			wb.notice = nil
			// 清掉引用同步回草稿槽与落盘文件，否则重启/重新载入草稿会把取消掉的引用又带回来。
			a.cosWBDraftStorePersist(s, wb, cosWBChatRoleKey(s), strings.TrimSpace(wb.sessionID))
		}
	})
}

// cosWBUserQuoteChip 已发送用户气泡里的来源行（Orca NativeChatReplyQuoteChip）：
// 只占一行，不把整篇通知重新铺进对话；完整节选放 tooltip。
func (a *App) cosWBUserQuoteChip(c *ui.Context, p *theme.Palette, q *cosWBChatQuote, meta float32) {
	if q == nil {
		return
	}
	label := "通知"
	if q.Kind == "message" {
		label = "引用"
	}
	if q.Sender != "" {
		label += " · " + q.Sender
	}
	if first := cosWBQuoteExcerpt(q); first != "" {
		label += " · " + cosChatStreamClip(first, 48)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Margin(0, 0, 4, 0).Children(func() {
		ui.Icon(c, luMessageSquare).Size(12, 12).TextColor(p.ChatUserFg.Alpha(0.7)).Shrink(0)
		ui.Text(c, label).FontSize(meta).TextColor(p.ChatUserFg.Alpha(0.78)).
			MaxLines(1).Ellipsis("…").Tooltip(q.Text)
	})
}
