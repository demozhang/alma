package app

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 底部「COS 助手」的数据回答（2026-12-30）：
// 原实现走 Alma 的 cos 机器人线程——它没有 COS 登录态/工具，只能给指路；
// 创始人实测「还是查不到」。现在默认改走 COS 的只读数据助手 POST /v1/tenants/{tid}/chat
// （主 Agent，可按单号查订单/回单/告警/待办等真值），前端把每分区对话留在 dataMsgs
// （/chat 无服务端线程）；教练模式仍保留原来的 Alma 线程（cosAskOpenFor/cosAskDrawerView）。

type cosDataAskMsg struct {
	Role    string
	Text    string
	Model   string
	TraceID string
}

var cosDataAskOrderNoRe = regexp.MustCompile(`\d{8,}`)

const cosDataAskOrderHint = "（系统补充：如问题涉及具体单号，请同时查该单号在订单快照/历史中的状态，以及关联的规则告警、待办、跟单，并说明下一步负责人；查不到就如实说明。）"

// cosDataAskAugment 纯单号/含单号的问题自动补上「同时查快照与关联告警」指令。
// 实测（prod）：只发 2223726526325834-02 时数据助手只搜活跃订单 → 查不到；
// 加上这句后它会查快照/告警/跟单，返回源端已无待清理 + R1 告警 + 数据运维下一步。
func cosDataAskAugment(text string) string {
	q := strings.TrimSpace(text)
	if q == "" || !cosDataAskOrderNoRe.MatchString(q) {
		return q
	}
	if strings.Contains(q, "系统补充：如问题涉及具体单号") {
		return q
	}
	return q + "\n" + cosDataAskOrderHint
}

var cosDataAskBoldRe = regexp.MustCompile(`\*\*(.+?)\*\*`)

// cosDataAskDisplayText 回答按纯文本渲染：去掉 Markdown 加粗星号与行内反引号，
// 避免界面出现一堆 ** 或 `。只影响展示，不改回答内容。
func cosDataAskDisplayText(text string) string {
	s := cosDataAskBoldRe.ReplaceAllString(text, "$1")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s)
}

// cosDataAskHistory 把最近 6 条非空对话转成 /chat 的 history（user/assistant）。
func cosDataAskHistory(msgs []cosDataAskMsg) []map[string]string {
	out := make([]map[string]string, 0, 6)
	for i := len(msgs) - 1; i >= 0 && len(out) < 6; i-- {
		m := msgs[i]
		if strings.TrimSpace(m.Text) == "" {
			continue
		}
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		out = append([]map[string]string{{"role": role, "content": m.Text}}, out...)
	}
	return out
}

// cosAskOpenData 展开底部抽屉并走 COS 数据助手（只读真值）。firstMessage 非空时自动发出。
func (a *App) cosAskOpenData(s *cosPanel, section, firstMessage string) {
	st := cosAskGet()
	if st.open && st.section == section && st.mode == "data" {
		if st.busy {
			return
		}
		if strings.TrimSpace(firstMessage) != "" {
			a.cosDataAskSubmit(s, section, firstMessage)
		}
		return
	}
	st.gen++
	gen := st.gen
	st.open, st.section, st.mode = true, section, "data"
	st.input, st.err, st.pending, st.generating, st.busy = "", "", "", false, false
	if st.dataMsgs == nil {
		st.dataMsgs = map[string][]cosDataAskMsg{}
	}
	if strings.TrimSpace(firstMessage) != "" {
		a.cosDataAskSend(s, section, firstMessage, gen)
	}
}

// cosDataAskSubmit 数据抽屉发送：追加问题并异步请求 /chat。
func (a *App) cosDataAskSubmit(s *cosPanel, section, text string) {
	st := cosAskGet()
	text = strings.TrimSpace(text)
	if text == "" || st.busy {
		return
	}
	st.input, st.err = "", ""
	st.gen++
	a.cosDataAskSend(s, section, text, st.gen)
}

func (a *App) cosDataAskSend(s *cosPanel, section, text string, gen int) {
	st := cosAskGet()
	if s == nil || s.client == nil {
		st.err = "COS 服务未就绪，稍后再试"
		return
	}
	if st.dataMsgs == nil {
		st.dataMsgs = map[string][]cosDataAskMsg{}
	}
	history := cosDataAskHistory(st.dataMsgs[section])
	st.dataMsgs[section] = append(st.dataMsgs[section], cosDataAskMsg{Role: "user", Text: text})
	st.busy, st.err = true, ""
	client := s.client
	question := cosDataAskAugment(text)
	ctxMap := map[string]any{
		"screen":      section,
		"screen_name": cosAskSectionLabel(section),
	}
	go func() {
		resp, err := client.aiChatContext("", "", question, history, ctxMap)
		a.cosMutateState(s, func() {
			st := cosAskGet()
			if st.gen != gen {
				return
			}
			st.busy = false
			if err != nil {
				st.err = "COS 助手查询失败：" + err.Error()
				return
			}
			if resp == nil || strings.TrimSpace(resp.Answer) == "" {
				st.err = "COS 助手没有返回正文，请重试。"
				return
			}
			st.dataMsgs[section] = append(st.dataMsgs[section], cosDataAskMsg{
				Role: "assistant", Text: cosDataAskDisplayText(resp.Answer),
				Model: resp.Model, TraceID: resp.TraceID,
			})
		})
	}()
}

// cosAskDataDrawerView 数据版底部抽屉：消息来自 /chat，标题/空态明确说明是只读查台账。
func (a *App) cosAskDataDrawerView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosAskGet()
	section := st.section
	msgs := st.dataMsgs[section]
	ui.Column(c.Key("cos-ask-drawer")).FillWidth().Shrink(0).HeightPercent(40).
		BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(8, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "COS 助手 · "+cosAskSectionLabel(section)).FontSize(textSm).LineHeight(lhSm).
				FontWeight(500).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Text(c, "只读查 COS 台账").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Button(c.Key(s.key("cos-ask-close")), "收起").Shrink(0).Margin(8, 4, 0, 0).OnClick(func() {
				a.cosAskClose()
			})
		})
		if st.err != "" {
			cosErrLine(c, p, st.err)
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).Padding(4, 12, 8, 12).Children(func() {
				if len(msgs) == 0 && !st.busy && st.err == "" {
					ui.Text(c, "问这个分区的数据：直接输入单号、客户或「今天有哪些待处理任务」。只读查询，不代你审批或推进。").
						FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
				}
				for _, m := range msgs {
					a.cosAskBubble(c, p, m.Role == "user", m.Text)
					if m.Role == "assistant" {
						meta := "只读查询"
						if m.Model != "" {
							meta += " · 模型 " + m.Model
						}
						if m.TraceID != "" {
							meta += " · 溯源 " + m.TraceID
						}
						ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 2).Wrap()
					}
				}
				if st.busy {
					ui.Text(c, "COS 助手正在查 COS 台账…").FontSize(textXs).LineHeight(lhXs).
						TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
				}
			})
		})
		submitKey := "Enter"
		if sk, _ := a.settingAt("keybindings.sendMessage").(string); sk != "" {
			submitKey = sk
		}
		ui.Row(c).FillWidth().Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).
			Padding(8, 12, 10, 12).AlignItems(ui.Center).Children(func() {
			ta := ui.TextInput(c.Key(s.key("cos-ask-data-in")), &st.input)
			ta.Grow(1).MinWidth(0).Placeholder("问这个分区的数据…（只读查真值）")
			ta.OnTextKey(func(k ui.TextKey) bool {
				if k.Composing() {
					return false
				}
				if kbSFormat(k.Mods, k.Key) != submitKey {
					return false
				}
				if text := strings.TrimSpace(k.Text()); text != "" && !st.busy {
					a.cosDataAskSubmit(s, section, text)
					k.SetText("")
					st.input = ""
				}
				return true
			})
			ui.Button(c.Key(s.key("cos-ask-data-send")), "发送").Shrink(0).Margin(6, 0, 0, 0).OnClick(func() {
				if text := strings.TrimSpace(st.input); text != "" && !st.busy {
					a.cosDataAskSubmit(s, section, text)
					st.input = ""
				}
			})
		})
	})
}
