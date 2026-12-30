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

// cosWBWorkStatus 对应 Orca NativeChatWorkingStatus 的文案优先级：
// pendingLabel（realtime 活动）> 实时耗时「已工作 X」>「工作了 X」> 失败「X 后失败」。
// 第二个返回值表示是否需要逐秒重绘。
func cosWBWorkStatus(wb *cosWBState, m cosWorkChatMsg, now time.Time) (string, bool) {
	if m.WorkedSeconds > 0 {
		if m.Failed {
			return cosWBDurationText(m.WorkedSeconds) + " 后失败", false
		}
		return "工作了 " + cosWBDurationText(m.WorkedSeconds), false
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
	label, icon, fg := "复制消息", luCopy, p.MutedForeground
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

// cosWBScrollTopAction 对应 Orca NativeChatAgentControls「将此消息滚动到顶部」。
// 目标取上一帧量得的消息内容坐标；用户上滚后不再自动跟随。
func (a *App) cosWBScrollTopAction(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, msgKey string) {
	if wb == nil || wb.scroll == nil || s == nil {
		return
	}
	btn := ghostIcon{w: 24, radius: 6, icon: 14, fg: p.MutedForeground, hoverFg: p.Foreground,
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
