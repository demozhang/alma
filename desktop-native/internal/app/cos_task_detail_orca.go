package app

// Orca 式任务详情（2026-12-31 创始人：「每个任务详情界面 这个你还是要认真去看 orca 的源代码」）。
//
// 对照本机 Orca v1.4.328 源码（stablyai/orca，src/renderer/src/components/bots/items）：
//   - BotItemPane.tsx：返回行在滚动外；任务正文滚动；底部常驻输入区（当前项的拖格）。
//   - BotItemView.tsx / BotItemHeader.tsx：头部=编号+标题（15px/600，编号弱化）、状态行
//     （状态 glyph + 名称 + 时间）、关联/等待 chips（两行内，+N 省略）；正文=描述、字段
//     dl（左 84px 弱化标签）、Activity。
//   - BotItemActivityCard.tsx / BotItemCommentCard.tsx：活动条目=头像/名称/时间头 + 正文卡片；
//     状态变更/评论都是真实事件，不编。
//   - BotItemStepper.tsx：底部输入区右侧「当前 / 共 N」+ 上/下切换上一件/下一件。
//   - BotItemCommentBox.tsx：圆角 composer 包住输入 + 发送按钮；人点才发。
//
// COS 映射（只显示真实数据）：
//   - 详情来自「我的工作」现有 flow / ap / r5 数据与 History；活动=巡检命中、History、
//     本页真实动作记录；底部输入=现有「发到 #订单·履约」通道消息（@负责人），不是假评论。
//   - 状态名沿用 COS 既有口径（待你处理 / Agent 跟进中 / 已回读闭单 / 待你拍板），
//     图标语义对齐 Orca（needs_you 橙点、working 黄半环、waiting 灰半环、done 绿勾）。
//   - 不新增写接口；不伪造评论、PR、Agent 团队；没有真实动作的控件一律不画。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Orca BotItemStatus 的状态语义（只用于图标/颜色的映射，不代表 COS 新增状态）。
const (
	cosODNeedsYou = "needs_you"
	cosODWorking  = "working"
	cosODWaiting  = "waiting"
	cosODPlanned  = "planned"
	cosODDone     = "done"
	cosODCanceled = "canceled"
)

var (
	cosODIcLeft = lucide(`<path d="m12 19-7-7 7-7"/><path d="M19 12H5"/>`)
	// Orca BotItemStatusIcon：needs_you 实心橙点；working 右半填黄环；waiting 下半填灰环；
	// planned 虚线环；done 绿勾；canceled 灰斜杠。
	cosODIcNeeds = svgLit(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10.2" fill="currentColor"/></svg>`)
	cosODIcWork  = svgLit(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="4.8"><circle cx="12" cy="12" r="10"/><path d="M12 4.4a7.6 7.6 0 0 1 0 15.2z" fill="currentColor" stroke="none"/></svg>`)
	cosODIcWait  = svgLit(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="4.8"><circle cx="12" cy="12" r="10"/><path d="M4.4 12a7.6 7.6 0 0 0 15.2 0z" fill="currentColor" stroke="none"/></svg>`)
	cosODIcPlan  = svgLit(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="12" r="10" stroke-dasharray="5.4 5.07"/></svg>`)
	cosODIcDone  = lucide(`<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/>`)
	cosODIcSlash = lucide(`<circle cx="12" cy="12" r="10"/><path d="m4.9 4.9 14.2 14.2"/>`)
	cosODIcAt    = lucide(`<circle cx="12" cy="12" r="4"/><path d="M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8"/>`)
	cosODIcClock = lucide(`<circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/>`)
)

func cosODStatusIcon(kind string) *ui.SVG {
	switch kind {
	case cosODNeedsYou:
		return cosODIcNeeds
	case cosODWorking:
		return cosODIcWork
	case cosODWaiting:
		return cosODIcWait
	case cosODPlanned:
		return cosODIcPlan
	case cosODDone:
		return cosODIcDone
	case cosODCanceled:
		return cosODIcSlash
	}
	return cosODIcWait
}

func cosODStatusInk(p *theme.Palette, kind string) ui.Color {
	switch kind {
	case cosODNeedsYou:
		if p != nil && p.Dark {
			return ui.Hex("#fb923c")
		}
		return ui.Hex("#ea580c")
	case cosODWorking:
		if p != nil && p.Dark {
			return ui.Hex("#fbbf24")
		}
		return ui.Hex("#c2870a")
	case cosODDone:
		return cosIndGreen(p)
	default:
		return p.MutedForeground
	}
}

// cosODFlowStatus 流程实例 → Orca 状态语义 + COS 既有状态短标。
func cosODFlowStatus(in cosBoardInstance) (kind, label string) {
	switch {
	case in.Status == "in_progress" && in.CanAdvance:
		return cosODNeedsYou, "待你处理"
	case in.Status == "in_progress":
		return cosODWaiting, "跟进中"
	default:
		return cosODDone, "已核对完成"
	}
}

// cosODChip 一个真实关联 chip：Click 为 nil 时仅展示（不画假的点击）。
type cosODChip struct {
	ID    string
	Label string
	Icon  *ui.SVG
	Click func()
}

// cosODHeaderSpec 详情头部：编号（弱化）+ 标题 + 状态 + 时间 + 关联 chips。
type cosODHeaderSpec struct {
	Number      string
	Title       string
	Status      string
	StatusLabel string
	At          string
	Chips       []cosODChip
}

// cosODHeaderView Orca BotItemHeader.tsx 复刻：标题 → 状态行 → chips，底部 hairline。
func cosODHeaderView(c *ui.Context, s *cosPanel, p *theme.Palette, key string, h cosODHeaderSpec) {
	ui.Column(c).FillWidth().Shrink(0).Padding(2, 24, 10, 24).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
			if strings.TrimSpace(h.Number) != "" {
				ui.Text(c, h.Number).FontSize(15).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
			ui.Text(c, h.Title).FontSize(15).FontWeight(600).LineHeight(1.4).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(2).Wrap()
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(5, 0, 0, 0).Children(func() {
			ink := cosODStatusInk(p, h.Status)
			ui.Icon(c, cosODStatusIcon(h.Status)).Size(11, 11).Shrink(0).TextColor(ink)
			ui.Text(c, h.StatusLabel).FontSize(textXs).FontWeight(500).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			if strings.TrimSpace(h.At) != "" {
				ui.Text(c, h.At).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			} else {
				ui.Box(c).Grow(1)
			}
		})
		if len(h.Chips) > 0 {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(4).Margin(7, 0, 0, 0).Children(func() {
				for i, ch := range h.Chips {
					ch := ch
					if ch.Click == nil {
						ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Padding(2, 8).Radius(6).
							Border(1, p.Border).Background(p.Background).Children(func() {
							if ch.Icon != nil {
								ui.Icon(c, ch.Icon).Size(11, 11).Shrink(0).TextColor(p.MutedForeground)
							}
							ui.Text(c, ch.Label).FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
						})
						continue
					}
					b := mgBtn(c.Key(s.key(key+"-chip-"+ch.ID+"-"+itoa(i))), p, btnOpt{
						V: btnGhost, Sm: true, Icon: ch.Icon, Label: ch.Label,
					})
					b.Background(p.Background).Border(1, p.Border).Radius(6).Shrink(0)
					if b.Clicked() {
						ch.Click()
					}
				}
			})
		}
	})
}

// cosODFields Orca BotItemView 的 dl 字段栅格（左 84px 弱化标签，右值）。
type cosODField struct {
	Label string
	Value string
}

func cosODFields(c *ui.Context, p *theme.Palette, fields []cosODField) {
	n := 0
	for _, f := range fields {
		if strings.TrimSpace(f.Value) == "" || strings.TrimSpace(f.Label) == "" {
			continue
		}
		n++
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(0, 0, 4, 0).Children(func() {
			ui.Text(c, f.Label).Width(84).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).LineHeight(1.5)
			ui.Text(c, f.Value).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		})
	}
	_ = n
}

// cosODSectionTitle Orca Activity 小标题。
func cosODSectionTitle(c *ui.Context, p *theme.Palette, title string) {
	ui.Text(c, title).FontSize(textXs).FontWeight(500).TextColor(p.MutedForeground).Margin(8, 0, 5, 0)
}

// cosODFold 左对齐的依据折叠（Orca 的 Show more 位置）；状态存 cosTechOpenSt，不另外造一套。
func cosODFold(c *ui.Context, s *cosPanel, p *theme.Palette, key, label, raw string) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	k := "od-" + key
	open := cosTechOpenSt[k]
	lbl := label
	if open {
		lbl = "收起" + label
	}
	clicked := false
	ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
		b := mgBtn(c.Key(s.key(k+"-btn")), p, btnOpt{V: btnGhost, Sm: true, Label: lbl})
		if b.Clicked() {
			clicked = true
		}
	})
	if clicked {
		cosTechOpenSt[k] = !open
		open = !open
	}
	if open {
		ui.Text(c, raw).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).Padding(8).Radius(radiusXs).
			Background(p.Muted.Alpha(0.35)).Wrap()
	}
}

// cosODAvatarTile 20px 圆角方头像（Orca 的 size-5 rounded）：Agent/人/系统一眼可辨，不放假头像。
func cosODAvatarTile(c *ui.Context, p *theme.Palette, who string) {
	letter := "A"
	bg, fg := p.Muted, cosWBOrangeInk(p)
	switch {
	case strings.Contains(who, "Agent") || strings.Contains(who, "agent") || strings.Contains(who, "值班"):
		letter = "A"
		bg, fg = p.Muted, cosWBOrangeInk(p)
	case who == "你" || strings.Contains(who, "你"):
		letter = "你"
		bg, fg = p.Primary.Alpha(0.12), p.Primary
	case strings.Contains(who, "系统"):
		letter = "系"
		bg, fg = p.Muted, p.MutedForeground
	default:
		if rs := []rune(strings.TrimSpace(who)); len(rs) > 0 {
			letter = string(rs[0])
		}
		bg, fg = p.Muted, p.Foreground
	}
	ui.Column(c).Width(20).Height(20).Radius(6).Background(bg).AlignItems(ui.Center).Justify(ui.Center).
		Shrink(0).Children(func() {
		ui.Text(c, letter).FontSize(10).FontWeight(600).TextColor(fg).MaxLines(1)
	})
}

// cosODActivity Orca BotItemActivityCard：头像 + 名称 + 时间头，正文在其下；条目间一条竖线串起。
// 数据是 COS 真实任务动态（cosRoleHomeSessionOf/History/本页人点记录），无数据如实空。
func cosODActivity(c *ui.Context, p *theme.Palette, entries []cosRoleHomeSessionEntry) {
	if len(entries) == 0 {
		ui.Text(c, "暂无处理记录").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 4)
		return
	}
	ui.Column(c).FillWidth().Children(func() {
		for i, e := range entries {
			i := i
			ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(8).Margin(0, 0, 8, 0).Children(func() {
				ui.Column(c).Width(20).Shrink(0).AlignItems(ui.Center).Children(func() {
					cosODAvatarTile(c, p, e.Who)
					if i < len(entries)-1 {
						ui.Box(c).Width(1).Grow(1).Background(p.Border.Alpha(0.9)).Margin(3, 0, 0, 0).Shrink(0)
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Padding(8, 12, 10, 12).Radius(10).
					Background(p.Muted.Alpha(0.65)).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, orDash(e.Who)).FontSize(textSm).FontWeight(500).TextColor(p.Foreground).
							Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						if strings.TrimSpace(e.At) != "" {
							ui.Text(c, e.At).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
						}
					})
					if strings.TrimSpace(e.Text) != "" {
						ui.Text(c, e.Text).FontSize(textSm).LineHeight(1.45).TextColor(p.Foreground).
							Margin(4, 0, 0, 0).Wrap()
					}
				})
			})
		}
	})
}

// cosODNav Orca BotItemStepper：底部输入区右侧「当前 / 共 N」+ 上/下箭头切换上一件/下一件。
// order 是当前页真实可打开的任务顺序；cur 不在其中时不画（不显示假序号）。
func cosODNav(c *ui.Context, s *cosPanel, p *theme.Palette, key string, order []string, cur string,
	onPick func(string)) {
	idx := -1
	for i, id := range order {
		if id == cur {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	ui.Row(c).AlignItems(ui.Center).Gap(1).Shrink(0).Children(func() {
		ui.Text(c, fmt.Sprintf("%d / %d", idx+1, len(order))).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(0, 0, 0, 4).Shrink(0).MaxLines(1)
		prev := mgBtn(c.Key(s.key(key+"-prev")), p, btnOpt{
			V: btnGhost, Sm: true, IconOnly: true, Icon: luChevronUp, Label: "上一件", Disabled: idx <= 0,
		}).Shrink(0)
		if prev.Clicked() && idx > 0 {
			onPick(order[idx-1])
		}
		next := mgBtn(c.Key(s.key(key+"-next")), p, btnOpt{
			V: btnGhost, Sm: true, IconOnly: true, Icon: luChevronDown, Label: "下一件", Disabled: idx >= len(order)-1,
		}).Shrink(0)
		if next.Clicked() && idx < len(order)-1 {
			onPick(order[idx+1])
		}
	})
}

// cosODComposerShell Orca BotItemCommentBox 的外框：圆角 12、hairline、底色 surface，固定在底部。
func cosODComposerShell(c *ui.Context, p *theme.Palette, body func()) {
	ui.Column(c).FillWidth().Shrink(0).Padding(8, 20, 10, 20).Children(func() {
		ui.Column(c).FillWidth().Radius(12).Border(1, p.Border).Background(p.Card).
			Padding(6, 8, 6, 8).Children(body)
	})
}

// cosODComposerLabel 小字说明（发到哪/提及谁），Orca 的「Replying to」位置。
func cosODComposerLabel(c *ui.Context, p *theme.Palette, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Text(c, text).FontSize(textXs).TextColor(p.MutedForeground).
		Margin(2, 2, 0, 2).MaxLines(1).Ellipsis("…")
}

// ---- 我的工作（role home）：流程 / 审批 / R5 详情 ----

// cosRoleHomeDetailOrder 当前页真实可打开详情的顺序（与三栏顺序一致：待拍板审批 → 待处理 R5 →
// 待你处理流程 → 跟进流程 → 等待 R5 → 已回读闭单流程），供「N / 共 M」上/下切换。
func cosRoleHomeDetailOrder(st *cosRoleHomeState, s *cosPanel, mine []cosApproval, view cosRoleHomeFlowView,
	r5 *cosAlertRule) []string {
	operate := s != nil && s.client != nil && s.client.cosCanOperate()
	var out []string
	for _, ap := range mine {
		out = append(out, "ap:"+ap.ID)
	}
	if r5 != nil && !st.r5Notified && operate {
		out = append(out, "r5")
	}
	for _, in := range view.Action {
		out = append(out, "flow:"+in.ID)
	}
	for _, in := range view.Waiting {
		out = append(out, "flow:"+in.ID)
	}
	if r5 != nil && st.r5Notified {
		out = append(out, "r5")
	}
	for _, in := range view.Closed {
		out = append(out, "flow:"+in.ID)
	}
	return out
}

// cosRoleHomeDetailOrcaDispatch 详情分派：每类都画「头部 → 滚动正文 → 底部栏」，返回行由外层画。
func (a *App) cosRoleHomeDetailOrcaDispatch(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	mine []cosApproval, view cosRoleHomeFlowView, alertRows []cosAlertRule, r5 *cosAlertRule, now time.Time) {
	cur := st.selected
	order := cosRoleHomeDetailOrder(st, s, mine, view, r5)
	pick := func(sel string) { st.selected = sel }
	switch {
	case strings.HasPrefix(st.selected, "ap:"):
		a.cosRoleHomeApprovalDetailOrca(c, s, p, st, mine, order, cur, pick)
	case st.selected == "r5" && r5 != nil:
		a.cosRoleHomeR5DetailOrca(c, s, p, st, *r5, order, cur, pick)
	case strings.HasPrefix(st.selected, "flow:"):
		a.cosRoleHomeFlowDetailOrca(c, s, p, st, view, alertRows, r5, now, order, cur, pick)
	default:
		ui.Text(c, "点一张任务卡查看详情").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	}
}

// cosRoleHomeFlowDetailOrca 「我的工作」流程任务详情（Orca 结构）。
func (a *App) cosRoleHomeFlowDetailOrca(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	view cosRoleHomeFlowView, alertRows []cosAlertRule, r5 *cosAlertRule, now time.Time,
	order []string, cur string, pick func(string)) {
	id := strings.TrimPrefix(st.selected, "flow:")
	in, ok := cosRoleHomeFindFlow(view, id)
	if !ok {
		ui.Text(c, "该任务已不在当前列表（刷新后消失）").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	t := cosRoleHomeTaskOf(in, alertRows, now)
	fc := t.Card
	canOperate := s.client != nil && s.client.cosCanOperate()
	kind, statusLabel := cosODFlowStatus(in)

	// 头部 chips：只放真实关联（规则 → 去流程看板；复制单号；当前步骤等待；负责人）。
	chips := make([]cosODChip, 0, 4)
	if t.Rule.Rule != "" {
		ruleTitle := strings.TrimSpace(t.Rule.Rule)
		if tt := strings.TrimSpace(t.Rule.Title); tt != "" {
			ruleTitle += " " + tt
		}
		chips = append(chips, cosODChip{
			ID: "rule", Label: ruleTitle, Icon: luLayers,
			Click: func() {
				st.dirty = true
				if t.Rule.Rule != "" {
					a.cosboardOpenRule(s, t.Rule.Rule)
				} else {
					a.cosEnterSection(s, cosSecBoard)
				}
			},
		})
	}
	if strings.TrimSpace(fc.OrderNo) != "" && fc.OrderNo != "未关联单号" {
		orderNo := fc.OrderNo
		chips = append(chips, cosODChip{
			ID: "copy", Label: "复制单号", Icon: luCopy,
			Click: func() {
				c.WriteClipboard(orderNo)
				s.note = "已复制单号 " + orderNo
			},
		})
	}
	if step := strings.TrimSpace(cosHumanWorkbenchText(in.CurrentStepName)); step != "" && in.Status == "in_progress" && !in.CanAdvance {
		chips = append(chips, cosODChip{ID: "wait", Label: "等平台核对 · " + cosPlainText(step), Icon: cosODIcClock})
	}
	if o := strings.TrimSpace(fc.Owner); o != "" {
		chips = append(chips, cosODChip{ID: "owner", Label: "负责人 " + o, Icon: luUsers})
	}

	at := ""
	if strings.TrimSpace(in.UpdatedAt) != "" {
		at = "更新 " + cosalertsTime(in.UpdatedAt)
	} else if strings.TrimSpace(in.CreatedAt) != "" {
		at = "创建 " + cosalertsTime(in.CreatedAt)
	}
	cosODHeaderView(c, s, p, "rh-od-flow", cosODHeaderSpec{
		Number: "单号 " + fc.OrderNo, Title: fc.Name, Status: kind, StatusLabel: statusLabel,
		At: at, Chips: chips,
	})

	// 正文滚动区：下一步 → 真实动作 → 参数 chips → 字段 → 依据折叠 → 处理记录。
	ui.Scroll(c.Key(s.key("rh-od-scroll-" + in.ID))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 24, 16, 24).Children(func() {
			nextText := ""
			switch {
			case in.Status == "in_progress" && in.CanAdvance:
				lbl := strings.TrimSpace(cosHumanWorkbenchText(in.AdvanceLabel))
				if lbl == "" {
					lbl = "本步已完成"
				}
				nextText = "你确认并推进（" + lbl + "）"
			case in.Status == "in_progress":
				nextText = "跟进中：当前步骤需要等平台或其他人核对，这一页没有需要你推进的动作。"
			default:
				nextText = "已核对完成（仅可查看）"
			}
			ui.Column(c).FillWidth().Children(func() {
				ui.Text(c, "下一步："+nextText).FontSize(15).FontWeight(500).LineHeight(1.4).
					TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(8, 0, 0, 0).Children(func() {
					if in.Status == "in_progress" && in.CanAdvance && canOperate {
						if st.advBusy[in.ID] {
							ui.Text(c, "推进中…").FontSize(textXs).TextColor(p.MutedForeground)
						} else if mgBtn(c.Key(s.key("rh-od-adv-"+in.ID)), p, btnOpt{
							V: btnPrimary, Sm: true, Label: "确认并推进",
						}).Shrink(0).Clicked() {
							a.cosRoleHomeAdvance(s, in)
						}
					}
					if mgBtn(c.Key(s.key("rh-od-board-"+in.ID)), p, btnOpt{
						V: btnGhost, Sm: true, Label: "去流程看板",
					}).Shrink(0).Clicked() {
						st.dirty = true
						if t.Rule.Rule != "" {
							a.cosboardOpenRule(s, t.Rule.Rule)
						} else {
							a.cosEnterSection(s, cosSecBoard)
						}
					}
				})
			})
			if len(t.Chips) > 0 {
				cosRoleHomeChips(c, p, t.Chips)
			}
			fields := []cosODField{
				{"负责人", orDash(fc.Owner)},
				{"规则动作", cosRoleHomeNextStep(t.Rule)},
				{"当前步骤", cosHumanWorkbenchText(in.CurrentStepName)},
			}
			if in.Order != nil {
				if v := strings.TrimSpace(in.Order.Customer); v != "" {
					fields = append(fields, cosODField{"客户", v})
				}
				if v := strings.TrimSpace(in.Order.Goods); v != "" {
					fields = append(fields, cosODField{"商品", v})
				}
				if v := strings.TrimSpace(in.Order.BusinessDate); v != "" {
					fields = append(fields, cosODField{"业务日", v})
				}
			}
			if strings.TrimSpace(fc.ClosedText) != "" {
				fields = append(fields, cosODField{"完成", fc.ClosedText})
			}
			cosODFields(c, p, fields)
			if e := st.advErr[in.ID]; e != "" {
				cosHumanErrorBlock(c, p, "rh-od-err-"+in.ID, e)
			}
			// 依据折叠：原因、处理方式和催办记录。
			if ev := cosRoleHomeEvidenceOf(in, t.Rule); strings.TrimSpace(ev) != "" {
				cosODFold(c, s, p, "rh-flow-ev-"+in.ID, "原因、处理方式和催办记录", ev)
			}
			// Activity：真实任务动态。
			entries := cosRoleHomeSessionOf(in, t.Rule)
			if st.sessionLog != nil {
				entries = append(entries, st.sessionLog["flow:"+in.ID]...)
			}
			cosODSectionTitle(c, p, "处理记录")
			cosODActivity(c, p, entries)
		})
	})

	// 底部常驻输入区：发到 #订单·履约 的真实留言（人点才发；只读/无对象不画输入）。
	composer := func() {
		target := cosBoardMentionTargetFor(in, cosAlertMentionSelfName(s))
		canSend := canOperate && target != ""
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if canSend {
				mt := cosboardGetState().mentionFor(in.ID)
				if !mt.inited {
					mt.text, mt.inited = cosBoardMentionDraftTo(in, target), true
				}
				mt.open = true
				placeholder := "添加评论…（发到 #订单·履约，@" + target + "）"
				ui.TextInput(c.Key(s.key("rh-od-msg-"+in.ID)), &mt.text).Grow(1).MinWidth(0).
					Placeholder(placeholder).Height(32)
				btnLbl := "发送"
				if mt.busy {
					btnLbl = "发送中…"
				}
				send := mgBtn(c.Key(s.key("rh-od-send-"+in.ID)), p, btnOpt{
					V: btnPrimary, Sm: true, Label: btnLbl, Disabled: mt.busy || strings.TrimSpace(mt.text) == "",
				}).Shrink(0)
				if send.Clicked() && !mt.busy {
					a.cosboardMentionSend(s, mt, target)
				}
			} else if canOperate {
				ui.Text(c, "本步由你负责，没有可催办对象；用「确认并推进」或去流程看板处理").
					FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
			} else {
				ui.Text(c, "当前角色只读：不能留言、催办或推进").FontSize(textXs).TextColor(p.MutedForeground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			}
			cosODNav(c, s, p, "rh-od-nav", order, cur, pick)
		})
		if canSend {
			mt := cosboardGetState().mentionFor(in.ID)
			if mt.err != "" {
				cosHumanErrorBlock(c, p, "rh-od-msg-err-"+in.ID, mt.err)
			} else {
				cosODComposerLabel(c, p, "发到 #订单·履约 · 提及："+cosBoardMentionTargetFor(in, cosAlertMentionSelfName(s))+" · 人点才发")
			}
		}
	}
	cosODComposerShell(c, p, composer)
}

// cosRoleHomeApprovalDetailOrca 「我的工作」审批（确认卡）详情（Orca 结构）。
func (a *App) cosRoleHomeApprovalDetailOrca(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	mine []cosApproval, order []string, cur string, pick func(string)) {
	id := strings.TrimPrefix(st.selected, "ap:")
	var ap *cosApproval
	for i := range mine {
		if mine[i].ID == id {
			ap = &mine[i]
			break
		}
	}
	if ap == nil {
		ui.Text(c, "该审批已不在待你确认列表（可能已处理/过期）").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	title := cosHumanWorkbenchText(cosApprovalDisplayTitle(*ap))
	chips := []cosODChip{{ID: "id", Label: "审批号 " + ap.ID, Icon: luSquareCheckBig}}
	for _, txt := range cosRoleHomeApprovalChips(*ap) {
		chips = append(chips, cosODChip{ID: "fact", Label: txt})
	}
	if subj := cosRoleHomeApprovalSubjectOrDash(*ap); subj != "" && subj != "未关联单号" {
		orderNo := subj
		chips = append(chips, cosODChip{ID: "copy", Label: "复制单号", Icon: luCopy, Click: func() {
			c.WriteClipboard(orderNo)
			s.note = "已复制"
		}})
	}
	at := ""
	if strings.TrimSpace(ap.RequestedAt) != "" {
		at = "提交 " + cosalertsTime(ap.RequestedAt)
	}
	cosODHeaderView(c, s, p, "rh-od-ap", cosODHeaderSpec{
		Number: "审批", Title: title, Status: cosODNeedsYou, StatusLabel: "待你决定",
		At: at, Chips: chips,
	})
	ui.Scroll(c.Key(s.key("rh-od-ap-scroll-" + ap.ID))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 24, 16, 24).Children(func() {
			ui.Text(c, "下一步：等你决定（批准后会写入平台并核对结果；驳回会退回补充依据）").FontSize(15).FontWeight(500).
				LineHeight(1.4).TextColor(p.Foreground).Wrap()
			fields := []cosODField{{"审批号", ap.ID}}
			if fact := strings.TrimSpace(cosApprovalFacts(*ap)); fact != "" {
				fields = append(fields, cosODField{"依据", fact})
			}
			if ap.ExpiresAt != "" {
				fields = append(fields, cosODField{"过期", cosalertsTime(ap.ExpiresAt)})
			}
			if exp := strings.TrimSpace(ap.describe()); exp != "" {
				fields = append(fields, cosODField{"原因", exp})
			}
			cosODFields(c, p, fields)
			if e := st.sessionLog; e != nil {
				_ = e
			}
			cosODFold(c, s, p, "rh-ap-ev-"+ap.ID, "原因与依据", strings.TrimSpace(ap.describe()))
			entries := []cosRoleHomeSessionEntry{{
				At: cosalertsTime(ap.RequestedAt), Who: orDash(ap.AgentID),
				Text: "提交「" + cosRoleHomeApprovalWhat(*ap) + "」等你决定。", Tone: "agent",
			}}
			if strings.TrimSpace(ap.DecidedBy) != "" {
				entries = append(entries, cosRoleHomeSessionEntry{
					At: cosalertsTime(ap.DecidedAt), Who: ap.DecidedBy, Text: "已决定。", Tone: "done"})
			}
			if st.sessionLog != nil {
				entries = append(entries, st.sessionLog["ap:"+ap.ID]...)
			}
			cosODSectionTitle(c, p, "处理记录")
			cosODActivity(c, p, entries)
		})
	})
	// 底部固定处理栏（真实按钮 + 上/下切换；无真实留言接口就不画输入框）。
	cosODComposerShell(c, p, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
			if s.client != nil && s.client.cosCanDecide() {
				if mgBtn(c.Key(s.key("rh-od-ap-ok-"+ap.ID)), p, btnOpt{
					V: btnPrimary, Sm: true, Label: "批准",
				}).Shrink(0).Clicked() {
					a.cosRoleHomeDecide(s, ap.ID, true)
				}
				if mgBtn(c.Key(s.key("rh-od-ap-no-"+ap.ID)), p, btnOpt{
					V: btnGhost, Sm: true, Label: "驳回",
				}).Shrink(0).Clicked() {
					a.cosRoleHomeDecide(s, ap.ID, false)
				}
			}
			if mgBtn(c.Key(s.key("rh-od-ap-go-"+ap.ID)), p, btnOpt{
				V: btnGhost, Sm: true, Label: "去处理",
			}).Shrink(0).Clicked() {
				st.dirty = true
				cosapprUI().selected = ap.ID
				a.cosEnterSection(s, cosSecApprovals)
			}
			ui.Box(c).Grow(1)
			cosODNav(c, s, p, "rh-od-ap-nav", order, cur, pick)
		})
	})
}

// cosRoleHomeR5DetailOrca 「我的工作」R5 巡检命中详情（Orca 结构，动作仍走现有真实接口）。
func (a *App) cosRoleHomeR5DetailOrca(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosRoleHomeState,
	r cosAlertRule, order []string, cur string, pick func(string)) {
	kind, label := cosODNeedsYou, "待你处理"
	if st.r5Notified {
		kind, label = cosODWaiting, "等平台核对"
	}
	chips := make([]cosODChip, 0, 6)
	for _, txt := range cosRoleHomeAlertChips(r) {
		// 这些是第一条命中样本的业务日/状态，不是规则级属性：前缀「样例」避免误读。
		chips = append(chips, cosODChip{ID: "sample", Label: "样例 " + txt})
	}
	chips = append(chips, cosODChip{ID: "alerts", Label: "去异常页", Icon: luList, Click: func() {
		st.dirty = true
		a.cosEnterSection(s, cosSecAlerts)
	}})
	cosODHeaderView(c, s, p, "rh-od-r5", cosODHeaderSpec{
		Number: "R5", Title: "订单缺客户名", Status: kind, StatusLabel: label, Chips: chips,
	})
	ui.Scroll(c.Key(s.key("rh-od-r5-scroll"))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 24, 16, 24).Children(func() {
			ui.Text(c, fmt.Sprintf("%d 条命中 · 承诺 OS 不能直接修改：请在 WayLink 补客户名，由盛包数据运维处理，平台核对后自动完成", r.Count)).
				FontSize(textSm).LineHeight(1.5).TextColor(p.Foreground).Wrap()
			ui.Text(c, "下一步："+cosRoleHomeNextStep(r)).FontSize(15).FontWeight(500).
				LineHeight(1.4).TextColor(p.Foreground).Margin(8, 0, 0, 0).Wrap()
			cosODFields(c, p, []cosODField{{"负责人", "盛包数据运维（WayLink 平台）"}})
			if st.r5Err != "" {
				cosHumanErrorBlock(c, p, "rh-od-r5-err", st.r5Err)
			}
			// 样例订单（真实命中样本，可点开单详情）。
			if len(r.Samples) > 0 {
				cosODSectionTitle(c, p, "样例订单")
			}
			shown := 0
			for _, sp := range r.Samples {
				if shown >= 5 {
					break
				}
				if line := cosRoleHomeSampleLine(sp); line != "" {
					if cosRoleHomeSampleClickable(sp) {
						sb := ui.ButtonBase(c.Key(s.key("rh-od-r5-order-" + itoa(shown)))).FillWidth().
							AlignItems(ui.Center).Justify(ui.Start).Label(line)
						sb.Children(func() {
							ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
						})
						if sb.Clicked() {
							st.dirty = true
							a.cosOrderMonitorSelect(s, sp.ExternalID)
							a.cosEnterSection(s, cosSecOrderMonitor)
						}
					} else {
						ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).
							MaxLines(1).Ellipsis("…")
					}
					shown++
				}
			}
			entries := []cosRoleHomeSessionEntry{{
				// 告警响应没有命中时间字段：不拿当前时间冒充发生时间（留空，Orca 也允许无时间的卡）。
				At: "", Who: "履约值班助手",
				Text: fmt.Sprintf("巡检发现 R5：%d 条订单缺客户名，承诺 OS 不能直接修改，需要通知盛包数据运维去 WayLink 补客户名。", r.Count),
				Tone: "agent",
			}}
			if st.sessionLog != nil {
				entries = append(entries, st.sessionLog["r5"]...)
			}
			cosODSectionTitle(c, p, "处理记录")
			cosODActivity(c, p, entries)
		})
	})
	cosODComposerShell(c, p, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if s.client != nil && s.client.cosCanOperate() {
				if st.r5Busy {
					ui.Text(c, "发送中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				} else if mgBtn(c.Key(s.key("rh-od-r5-notify")), p, btnOpt{
					V: btnPrimary, Sm: true, Label: "已核对并通知 IT",
				}).Shrink(0).Clicked() {
					a.cosRoleHomeR5Notify(s, r)
				}
				a.cosAlertMentionBtn(c, s, p, cosRoleHomeR5MentionRule(r))
			} else {
				ui.Text(c, "当前角色只读，不能处理 R5").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			ui.Box(c).Grow(1)
			cosODNav(c, s, p, "rh-od-r5-nav", order, cur, pick)
		})
		a.cosAlertMentionPanel(c, s, p, cosRoleHomeR5MentionRule(r))
	})
}
