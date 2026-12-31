package app

// COS 助手「引用聊天内容到输入框」（创始人 2026-12-30 确认「好的」实现）。
// 主聊天已有右键回复/文件选区引用，COS 助手抽屉没有——本文件只动 COS 自己的
// 代码，主聊天/团队频道零改动。
//
// 功能口径：
//   1) 每条消息（用户/助手）旁加「引用」「复制」两个小按钮（消息行旁紧凑可见）；
//      「复制」= c.WriteClipboard 复制全文，图标短暂变对勾（ux21Copy 轻提示）。
//   2) 输入框上方引用卡：谁说的（你 / COS 助手）· 分区名 + 单行/两行摘要截断
//      + ✕ 移除；引用卡在表单顶部，不遮输入框，长文只显示摘要不撑爆。
//   3) 发送时把引用以清晰引用块注入消息：『引用你：…』/『引用 COS 助手：…』
//      + 原文（超长截断）+ 用户输入；有引用时输入为空也允许发送，自动带
//      「请解释/处理以上引用内容。」；发送成功才清空引用列表（失败保留可重发）；
//      取消/关抽屉清空该分区引用。
//   4) 最多 3 条、同一条去重（流式消息到齐后重引会更新快照），超出替换最旧
//      并中文提示。
//
// 样式件复用不改主聊天：n3aAccentBar（引用竖条）、tkQuoteIcon、ghostIcon 是
// 纯展示件，n3a/首页行为零改动。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosAskQuoteMax     = 3    // 最多同时引用条数（超出替换最旧）
	cosAskQuoteShowMax = 160  // 引用卡摘要字符上限
	cosAskQuoteSendMax = 2000 // 注入消息的原文上限（过长截断，防病态长文）
)

// cosAskQuote 一条待引用消息的快照（谁说的 + 引用时刻的原文）。
type cosAskQuote struct {
	ID   string // 原消息 id（去重键；空 id 无资格）
	Role string // user / assistant（决定『引用你』/『引用 COS 助手』）
	Text string // 原文快照
}

// cosAskQuoteLabel 谁说的（引用卡标签）。纯函数，测试靶。
func cosAskQuoteLabel(role string) string {
	if role == "user" {
		return "你"
	}
	return "COS 助手"
}

// cosAskQuoteHead 引用头：『引用你：』/『引用 COS 助手：』（拉丁名前面留空格）。
// 纯函数，测试靶。
func cosAskQuoteHead(role string) string {
	if role == "user" {
		return "『引用你："
	}
	return "『引用 COS 助手："
}

// cosAskQuoteExcerpt 引用卡摘要：空白压成单空格、按字符数截断加 …。
// 纯函数，测试靶（clipChars 按字素截，中文不截半字）。
func cosAskQuoteExcerpt(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if cut, more := clipChars(text, max); more {
		return strings.TrimRight(cut, " \t") + "…"
	}
	return text
}

// cosAskQuoteHas 这条消息是否已在引用列表。纯函数，测试靶。
func cosAskQuoteHas(list []cosAskQuote, id string) bool {
	for _, q := range list {
		if q.ID == id {
			return true
		}
	}
	return false
}

// cosAskQuoteAdd 加入一条引用，返回新列表与中文提示（""=正常加入）：
//   - 空 id 无资格，原样返回；
//   - 同一条去重：快照没变提示「已在引用中」；文本变了（流式到齐后重引）
//     更新快照并提示「已更新这条引用」；
//   - 超过 cosAskQuoteMax 替换最旧一条并提示。
//
// 纯函数，测试靶。
func cosAskQuoteAdd(list []cosAskQuote, q cosAskQuote) ([]cosAskQuote, string) {
	if q.ID == "" {
		return list, ""
	}
	for i := range list {
		if list[i].ID == q.ID {
			if list[i].Text == q.Text {
				return list, "这条消息已在引用中"
			}
			list[i].Text = q.Text
			return list, "已更新这条引用"
		}
	}
	if len(list) >= cosAskQuoteMax {
		next := append(append([]cosAskQuote{}, list[1:]...), q)
		return next, "引用最多 " + itoa(cosAskQuoteMax) + " 条，已替换最早的一条"
	}
	return append(list, q), ""
}

// cosAskQuoteRemove 移除一条引用。纯函数，测试靶。
func cosAskQuoteRemove(list []cosAskQuote, id string) []cosAskQuote {
	kept := make([]cosAskQuote, 0, len(list))
	for _, q := range list {
		if q.ID != id {
			kept = append(kept, q)
		}
	}
	return kept
}

// cosAskQuoteDrop 移除 quotes 里全部条目的 id（发送成功后只清本次消费的引用，
// 发送完成前新加的引用保留）。纯函数，测试靶。
func cosAskQuoteDrop(list, quotes []cosAskQuote) []cosAskQuote {
	if len(list) == 0 || len(quotes) == 0 {
		return list
	}
	gone := make(map[string]bool, len(quotes))
	for _, q := range quotes {
		gone[q.ID] = true
	}
	kept := list[:0]
	for _, q := range list {
		if !gone[q.ID] {
			kept = append(kept, q)
		}
	}
	return kept
}

// cosAskQuoteBlock 『引用你：…』/『引用 COS 助手：…』引用块；原文过长截断并
// 留中文标记。无引用返回空串。纯函数，测试靶。
func cosAskQuoteBlock(quotes []cosAskQuote) string {
	if len(quotes) == 0 {
		return ""
	}
	var b strings.Builder
	for _, q := range quotes {
		body := q.Text
		if cut, more := clipChars(body, cosAskQuoteSendMax); more {
			body = strings.TrimRight(cut, " \t\n") + "\n……（原文过长，已截断）"
		}
		b.WriteString(cosAskQuoteHead(q.Role))
		b.WriteString("\n")
		b.WriteString(body)
		b.WriteString("\n』\n\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// cosAskQuotePrompt 发送文本组装：引用块在前、用户输入在后；输入为空自动带
// 「请解释/处理以上引用内容。」；无引用时原样返回用户输入。纯函数，测试靶。
func cosAskQuotePrompt(quotes []cosAskQuote, userText string) string {
	block := cosAskQuoteBlock(quotes)
	if block == "" {
		return userText
	}
	if strings.TrimSpace(userText) == "" {
		return block + "\n\n请解释/处理以上引用内容。"
	}
	return block + "\n\n" + userText
}

// cosAskQuotePick 点消息旁的「引用」：把该消息收进当前分区引用列表
// （去重/上限规则见 cosAskQuoteAdd；提示进 st.quoteNote，渲染在引用卡下方）。
func (a *App) cosAskQuotePick(s *cosPanel, section string, m api.Message, text string) {
	st := cosAskGet()
	list, note := cosAskQuoteAdd(st.quotes[section], cosAskQuote{ID: m.ID, Role: m.Message.Role, Text: text})
	st.quotes[section] = list
	st.quoteNote = note
}

// cosAskQuoteCards 输入框上方的引用卡：谁说的 · 分区名 + 摘要（单行/两行截断）
// + ✕ 移除。在表单顶部渲染，不遮输入框；长文只显示摘要不撑爆。无引用不占位。
func (a *App) cosAskQuoteCards(c *ui.Context, p *theme.Palette, s *cosPanel) {
	st := cosAskGet()
	section := st.section
	quotes := st.quotes[section]
	if len(quotes) == 0 {
		if st.quoteNote != "" {
			st.quoteNote = "" // 卡都空了，提示不残留
		}
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Margin(8, 9.8, 0, 0).Gap(4.875).Children(func() {
		for _, q := range quotes {
			ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6.5).Radius(radiusMd).
				Background(p.Muted.Alpha(.4)).Padding(4, 3.25, 4, 4).
				Children(func() {
					n3aAccentBar(c, p) // n3a_reply.go 的引用竖条（只取样式件，不改主聊天）
					ui.Icon(c, tkQuoteIcon).Size(11.375, 11.375).Shrink(0).TextColor(p.Primary)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, cosAskQuoteLabel(q.Role)+" · "+cosAskSectionLabel(section)).
							FontSize(11).LineHeight(1.5).FontWeight(500).TextColor(p.Primary).
							MaxLines(1).TextAlign(ui.Start)
						ui.Text(c, cosAskQuoteExcerpt(q.Text, cosAskQuoteShowMax)).
							FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
							MaxLines(2).TextAlign(ui.Start)
					})
					btn := ghostIcon{w: 19.5, radius: radiusMd, icon: 11.375, fg: p.MutedForeground,
						hoverFg: p.Foreground, hoverBg: p.Muted.Alpha(.5)}
					if btn.build(c, p, luX, "移除引用").Clicked() {
						st.quotes[section] = cosAskQuoteRemove(st.quotes[section], q.ID)
						st.quoteNote = ""
					}
				})
		}
		if st.quoteNote != "" {
			ui.Text(c, st.quoteNote).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
		}
	})
}
