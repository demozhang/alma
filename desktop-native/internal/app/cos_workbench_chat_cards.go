package app

// 统一工作台会话内结构化行（2026-12-30 / gb-chat-ux）：
//   - item/card 行升级为一等行：待处理=橙点+「需要你处理」+↗，已决=灰勾+「已回答/已处理」；
//     是否已决只看真实依据（本会话动作成功，或最新收件箱里该 id 已不在 todo/waiting）。
//   - 决策卡选项只来自协议 actions（approve→批准、reject→驳回，其它已知动作按既有语义映射，未知不造）；
//     键盘 1..n 作用于当前目标卡（选中卡优先，否则最新一张待处理卡），未聚焦输入框时生效。
//   - 驳回备注走既有 cosCardReject(id, note)；批准走既有 cosCardApprove(id)（该函数不收 note，所以不给批准配输入框）。
//   - 协议没有推荐/多选字段：不显示 ★，不造复选框。成功/失败都走既有接口，不新增写口。

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 状态依据 ----

// cosWBCardKey 会话内卡片对应的收件箱工作项 id（与右栏 wb.selectedID 同口径）。
func cosWBCardKey(cd cosWorkStructuredCard) string {
	if k := strings.TrimSpace(cd.WorkItemID); k != "" {
		return k
	}
	if id := strings.TrimSpace(cd.ID); id != "" {
		return "card:" + id
	}
	return ""
}

// cosWBCardRefID 确认卡自身 id（approve/reject 接口路径用）。
func cosWBCardRefID(cd cosWorkStructuredCard) string {
	if id := strings.TrimSpace(cd.ID); id != "" {
		return id
	}
	return strings.TrimPrefix(cosWBCardKey(cd), "card:")
}

func cosWBFindInboxItem(d *cosWorkInboxResp, id string) (cosWorkInboxItem, bool) {
	if d == nil || id == "" {
		return cosWorkInboxItem{}, false
	}
	for _, it := range d.Items {
		if it.ID == id {
			return it, true
		}
	}
	return cosWorkInboxItem{}, false
}

func cosWBGetCardDecision(wb *cosWBState, key string) string {
	if wb == nil || key == "" {
		return ""
	}
	return wb.cardDecisions[key]
}

func cosWBSetCardDecision(wb *cosWBState, key, act string) {
	if wb == nil || key == "" {
		return
	}
	if wb.cardDecisions == nil {
		wb.cardDecisions = map[string]string{}
	}
	wb.cardDecisions[key] = act
}

func cosWBCardNote(wb *cosWBState, key string) *string {
	empty := ""
	if wb == nil || key == "" {
		return &empty
	}
	if wb.cardNotes == nil {
		wb.cardNotes = map[string]*string{}
	}
	if p, ok := wb.cardNotes[key]; ok && p != nil {
		return p
	}
	v := ""
	p := &v
	wb.cardNotes[key] = p
	return p
}

func cosWBSetToolOpen(wb *cosWBState, key string, open bool) {
	if wb == nil || key == "" {
		return
	}
	if wb.toolOpen == nil {
		wb.toolOpen = map[string]bool{}
	}
	if open {
		wb.toolOpen[key] = true
	} else {
		delete(wb.toolOpen, key)
	}
}

type cosWBCardState struct {
	Resolved bool
	Pending  bool
	Label    string
	Decision string
}

// cosWBCardStatus 卡片真实状态：本会话成功记录 > 最新收件箱是否存在/状态 > 协议 state。
// 收件箱已加载但该卡不在其中 → 已不在 todo（只能得出「已回答」，不能猜批准/驳回）。
func cosWBCardStatus(wb *cosWBState, d *cosWorkInboxResp, cd cosWorkStructuredCard) cosWBCardState {
	key := cosWBCardKey(cd)
	switch cosWBGetCardDecision(wb, key) {
	case "approve":
		return cosWBCardState{Resolved: true, Label: "已批准", Decision: "approve"}
	case "reject":
		return cosWBCardState{Resolved: true, Label: "已驳回", Decision: "reject"}
	}
	if d != nil {
		if it, ok := cosWBFindInboxItem(d, key); ok {
			switch strings.TrimSpace(it.State) {
			case "todo":
				return cosWBCardState{Pending: true, Label: "需要你处理"}
			case "waiting":
				return cosWBCardState{Label: "等待中"}
			default:
				return cosWBCardState{Resolved: true, Label: "已回答"}
			}
		}
		return cosWBCardState{Resolved: true, Label: "已回答"}
	}
	switch strings.TrimSpace(cd.State) {
	case "approved":
		return cosWBCardState{Resolved: true, Label: "已批准", Decision: "approve"}
	case "rejected":
		return cosWBCardState{Resolved: true, Label: "已驳回", Decision: "reject"}
	case "done", "resolved", "answered":
		return cosWBCardState{Resolved: true, Label: "已回答"}
	case "waiting":
		return cosWBCardState{Label: "等待中"}
	default:
		return cosWBCardState{Pending: true, Label: "需要你处理"}
	}
}

func cosWBItemStatus(d *cosWorkInboxResp, it cosWorkStructuredItem) cosWBCardState {
	if d != nil {
		if cur, ok := cosWBFindInboxItem(d, it.ID); ok {
			switch strings.TrimSpace(cur.State) {
			case "todo":
				return cosWBCardState{Pending: true, Label: "需要你处理"}
			case "waiting":
				return cosWBCardState{Label: "等待中"}
			default:
				return cosWBCardState{Resolved: true, Label: "已处理"}
			}
		}
		return cosWBCardState{Resolved: true, Label: "已处理"}
	}
	switch strings.TrimSpace(it.State) {
	case "waiting":
		return cosWBCardState{Label: "等待中"}
	case "todo", "":
		return cosWBCardState{Pending: true, Label: "需要你处理"}
	default:
		return cosWBCardState{Resolved: true, Label: "已处理"}
	}
}

// ---- 选项映射 ----

// cosWBCardOptions 只保留协议里真实出现且语义已知的动作，固定 approve→reject→其它已知 的顺序。
func cosWBCardOptions(cd cosWorkStructuredCard) []string {
	present := map[string]bool{}
	for _, a := range cd.Actions {
		if a = strings.TrimSpace(a); a != "" {
			present[a] = true
		}
	}
	out := make([]string, 0, len(present))
	for _, act := range []string{"approve", "reject", "advance", "nudge"} {
		if present[act] {
			out = append(out, act)
		}
	}
	return out
}

func cosWBCardHasAction(cd cosWorkStructuredCard, want string) bool {
	for _, a := range cd.Actions {
		if strings.TrimSpace(a) == want {
			return true
		}
	}
	return false
}

// cosWBThreadActiveCard 当前按键目标：选中的待处理卡优先，否则取会话里最新一张待处理卡。
func cosWBThreadActiveCard(wb *cosWBState, d *cosWorkInboxResp, msgs []cosWorkChatMsg) string {
	latest := ""
	for i := range msgs {
		m := msgs[i]
		if m.Role != "assistant" || strings.TrimSpace(m.Text) == "" {
			continue
		}
		for _, cd := range m.Cards {
			key := cosWBCardKey(cd)
			if key == "" {
				continue
			}
			st := cosWBCardStatus(wb, d, cd)
			if st.Resolved || !st.Pending {
				continue
			}
			if wb != nil && wb.selectedID == key {
				return key
			}
			latest = key
		}
	}
	return latest
}

// ---- 渲染：决策卡 ----

func (a *App) cosWBCardDecision(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, wi *cosWorkInboxState, d *cosWorkInboxResp, card cosWorkStructuredCard, active bool) {
	key := cosWBCardKey(card)
	st := cosWBCardStatus(wb, d, card)
	opts := cosWBCardOptions(card)
	busy := wi != nil && wi.busy[key]
	actErr := ""
	if wi != nil {
		actErr = wi.actErr[key]
	}
	canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
	selected := wb != nil && key != "" && wb.selectedID == key
	ui.Column(c).FillWidth().Shrink(0).Margin(0, 0, 6, 0).Children(func() {
		// 行头：可点，点后把对应工作项设为右栏当前事项（wb.selectedID）。
		b := ui.ButtonBase(c.Key(s.key("wb-chatcard-"+key))).FillWidth().Shrink(0).Padding(5, 8).Radius(8).
			AlignItems(ui.Center).Gap(7)
		if st.Resolved {
			b.Border(1, p.Border).Background(p.Muted.Alpha(0.35))
		} else if st.Pending {
			b.Border(1, cosWBOrangeInk(p).Alpha(0.35)).Background(cosWBOrangeBg(p).Alpha(0.55))
		} else {
			b.Border(1, p.Border).Background(p.Card)
		}
		if selected {
			b.Border(1, p.Border).Background(p.SidebarAccent)
		}
		b.Children(func() {
			if st.Resolved {
				ui.Text(c, "✓").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, st.Label).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Shrink(0)
			} else {
				dot := cosWBOrangeInk(p)
				stateColor := cosWBOrangeInk(p)
				if !st.Pending {
					dot = p.MutedForeground.Alpha(0.6)
					stateColor = p.MutedForeground
				}
				ui.Box(c).Width(6).Height(6).Radius(3).Background(dot).Shrink(0)
				ui.Text(c, "待拍板 · "+st.Label).FontSize(textXs).FontWeight(600).
					TextColor(stateColor).Shrink(0)
			}
			if strings.TrimSpace(card.RuleID) != "" {
				ui.Text(c, card.RuleID).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).
					Padding(1, 4).Radius(4).Border(1, p.Border).Background(p.Card)
			}
			titleColor := p.Foreground
			if st.Resolved {
				titleColor = p.MutedForeground
			}
			ui.Text(c, card.Title).FontSize(textXs).TextColor(titleColor).Grow(1).MinWidth(0).
				MaxLines(1).Ellipsis("…")
			if st.Pending {
				ui.Text(c, "↗").FontSize(textXs).TextColor(cosWBOrangeInk(p)).Shrink(0)
			}
		})
		if b.Clicked() && key != "" {
			wb.selectedID = key
		}
		if meta := cosWBCardMeta(card); meta != "" {
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 8, 0, 8).Margin(1, 0, 1, 0)
		}
		if len(opts) > 0 {
			ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(5).Wrap().Padding(0, 8, 0, 8).Margin(2, 0, 0, 0).Children(func() {
				for i, act := range opts {
					act := act
					label := cosWIActionLabel(act)
					if label == "" {
						continue
					}
					// 只有当前按键目标卡、待处理、可操作且未在忙时显示并接受 1..n 键位。
					keyed := st.Pending && active && canOperate && !busy && i < 9
					btnLabel := label
					if keyed {
						btnLabel = fmt.Sprintf("%d %s", i+1, label)
					}
					disabled := st.Resolved || busy || !canOperate
					mb := mgBtn(c.Key(s.key("wb-chatcard-"+key+"-"+act)), p, btnOpt{V: btnOutline, Sm: true, Label: btnLabel, Disabled: disabled})
					if mb.Clicked() && !disabled {
						wb.selectedID = key
						a.cosWBCardDecide(s, card, act)
					}
				}
				if busy {
					ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
				if !canOperate && st.Pending {
					ui.Text(c, "只读账号：等待审批人/负责人处理").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
			})
		}
		if st.Pending && canOperate && cosWBCardHasAction(card, "reject") {
			// 真实可用的自由输入：只随驳回提交（现有 cosCardReject 支持 note；批准函数不收 note，不配输入框）。
			ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Padding(0, 8, 0, 8).Margin(0, 0, 2, 0).Children(func() {
				ui.Text(c, "驳回备注").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ti := ui.TextInput(c.Key(s.key("wb-chatcard-note-"+key)), cosWBCardNote(wb, key))
				ti.Grow(1).MinWidth(0).Placeholder("可选，随驳回提交")
			})
		}
		if e := actErr; e != "" && !st.Resolved {
			ui.Text(c, "失败："+e).FontSize(textXs).TextColor(p.Destructive).Padding(0, 8, 0, 8).Wrap()
		}
	})
	// 快捷键 1..9：只在当前目标卡上注册，输入框聚焦时不抢数字键。
	if st.Pending && active && canOperate && !busy && c != nil && !c.TextFocused() {
		for i, act := range opts {
			if i >= 9 {
				break
			}
			if c.Shortcut(0, ui.Key1+ui.Key(i)) {
				if wb != nil {
					wb.selectedID = key
				}
				a.cosWBCardDecide(s, card, act)
				break
			}
		}
	}
}

func cosWBCardMeta(card cosWorkStructuredCard) string {
	parts := make([]string, 0, 4)
	if s := strings.TrimSpace(card.Object.OrderNo); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(card.Object.Customer); s != "" {
		parts = append(parts, "客户 "+s)
	}
	if w := cosWIWaitedText(card.WaitedMinutes); w != "" {
		parts = append(parts, w)
	}
	return strings.Join(parts, " · ")
}

// ---- 渲染：item 一等行 ----

// cosWIFromStructured 把 SSE 结构化待办转成收件箱同形（只做展示与动作字段对齐，不编造）。
func cosWIFromStructured(item cosWorkStructuredItem) cosWorkInboxItem {
	obj := item.Object
	return cosWorkInboxItem{
		ID:            item.ID,
		Kind:          item.Type,
		State:         item.State,
		RoleKey:       item.RoleKey,
		Title:         item.Title,
		RuleID:        item.RuleID,
		Actions:       append([]string(nil), item.Actions...),
		ObjectType:    obj.Type,
		ObjectID:      obj.ID,
		OrderNo:       obj.OrderNo,
		Customer:      obj.Customer,
		WaitedMinutes: item.WaitedMinutes,
	}
}

func (a *App) cosWBItemRow(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, d *cosWorkInboxResp, item cosWorkStructuredItem) {
	st := cosWBItemStatus(d, item)
	selected := wb != nil && wb.selectedID == item.ID
	// 已处理项保持紧凑一行（历史记录，点一下仍在右栏看详情）。
	if !st.Pending {
		b := ui.ButtonBase(c.Key(s.key("wb-chatitem-"+item.ID))).FillWidth().Shrink(0).Height(30).Radius(6).
			Padding(2, 6).AlignItems(ui.Center).Gap(7).Margin(0, 0, 2, 2)
		if selected {
			b.Background(p.Muted.Alpha(0.55))
		} else if b.Hovered() {
			b.Background(rowHover(p))
		}
		b.Children(func() {
			ui.Text(c, "✓").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, st.Label).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Shrink(0)
			if strings.TrimSpace(item.RuleID) != "" {
				ui.Text(c, item.RuleID).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			ui.Text(c, item.Title).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).
				MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
		})
		if b.Clicked() && wb != nil {
			wb.selectedID = item.ID
		}
		return
	}
	// 待办：渲染成「意见卡」——展示回答里指出的对象/规则/等待时间，并直接给出真实动作。
	// 展示标题以 SSE item 为准（回答指的是它）；动作/引用以当前收件箱为准（可执行的才画）。
	disp := cosWIFromStructured(item)
	cur, hasCur := cosWBFindInboxItem(d, item.ID)
	if hasCur {
		if disp.Kind == "" {
			disp.Kind = cur.Kind
		}
		if disp.Title == "" {
			disp.Title = cur.Title
		}
		if disp.RuleID == "" {
			disp.RuleID = cur.RuleID
		}
		if disp.Customer == "" {
			disp.Customer = cur.Customer
		}
		if disp.OrderNo == "" {
			disp.OrderNo = cur.OrderNo
		}
		if disp.ObjectID == "" {
			disp.ObjectID = cur.ObjectID
		}
		if disp.Subject == "" {
			disp.Subject = cur.Subject
		}
		if disp.WaitedMinutes == 0 {
			disp.WaitedMinutes = cur.WaitedMinutes
		}
		disp.Actions = append([]string(nil), cur.Actions...)
		disp.RefID = cur.RefID
	}
	primary, secondary := cosWIRowDisplay(disp)
	wi := cosWIGet()
	busy := wi.busy[item.ID]
	canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
	ui.Column(c).FillWidth().Shrink(0).Margin(0, 0, 6, 0).Padding(5, 8).Radius(8).
		Border(1, cosWBOrangeInk(p).Alpha(0.35)).Background(cosWBOrangeBg(p).Alpha(0.55)).Children(func() {
		head := ui.ButtonBase(c.Key(s.key("wb-chatitem-"+item.ID))).FillWidth().Shrink(0).Padding(2, 2).Radius(6).
			AlignItems(ui.Center).Gap(7).Label(primary).Tooltip("在右栏查看详情")
		if selected {
			head.Background(p.Muted.Alpha(0.5))
		} else if head.Hovered() {
			head.Background(rowHover(p))
		}
		head.Children(func() {
			ui.Box(c).Width(6).Height(6).Radius(3).Background(cosWBOrangeInk(p)).Shrink(0)
			ui.Text(c, st.Label).FontSize(textXs).FontWeight(600).TextColor(cosWBOrangeInk(p)).Shrink(0)
			if strings.TrimSpace(disp.RuleID) != "" {
				ui.Text(c, disp.RuleID).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).
					Padding(1, 4).Radius(4).Border(1, p.Border).Background(p.Card)
			}
			ui.Text(c, primary).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).
				MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
			// 同一订单可能挂着多条委托（对象号 8116/8117/8118）；对象号放主行才能分清是哪一条。
			if disp.Kind == "delegation" && strings.TrimSpace(disp.ObjectID) != "" &&
				!strings.Contains(primary, disp.ObjectID) {
				ui.Text(c, "#"+disp.ObjectID).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			if w := cosWIWaitedText(disp.WaitedMinutes); w != "" {
				ui.Text(c, w).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			ui.Text(c, "↗").FontSize(textXs).TextColor(cosWBOrangeInk(p)).Shrink(0)
		})
		if head.Clicked() && wb != nil {
			wb.selectedID = item.ID
		}
		if secondary != "" {
			ui.Text(c, secondary).FontSize(textXs).TextColor(p.MutedForeground).
				MaxLines(1).Ellipsis("…").Padding(2, 8, 2, 2)
		}
		// 动作行：只画当前收件箱里真实存在且已知的动作；提交走既有 cosWIDo，不新增写口。
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(5).Wrap().Padding(2, 2, 0, 2).
			Margin(2, 0, 0, 0).Children(func() {
			acts := disp.Actions
			if hasCur {
				acts = cur.Actions
			} else {
				// 收件箱里已找不到这条：只保留可查看，不显示可能无效的动作。
				acts = nil
			}
			// 「处理」打开统一处理窗口（为什么找你 / 怎么处理 / 依据 / 动作 / 下一件）。
			// 下面的快捷动作保留，熟手可一步完成；新手不用再猜该去哪儿。
			if hasCur {
				if mgBtn(c.Key(s.key("wb-chattreat-"+item.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "处理"}).
					Shrink(0).Clicked() {
					a.cosTreatOpen(s, cur, "workbench")
				}
			}
			if canOperate && len(acts) > 0 && busy {
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if canOperate && hasCur {
				for _, act := range acts {
					label := cosWIActionLabel(act)
					if label == "" {
						continue
					}
					if mgBtn(c.Key(s.key("wb-chatact-"+item.ID+"-"+act)), p, btnOpt{V: btnPrimary, Sm: true, Label: label}).
						Shrink(0).Clicked() {
						a.cosWIDo(s, cur, act)
					}
				}
			} else if !canOperate && len(disp.Actions) > 0 {
				ui.Text(c, "只读账号：等待审批人/负责人处理").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			if hasCur && cur.ObjectID != "" {
				if mgBtn(c.Key(s.key("wb-chatorder-"+item.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "看订单"}).
					Shrink(0).Clicked() {
					a.cosOpenOrderByNo(s, cur.ObjectID)
				}
			}
			if mgBtn(c.Key(s.key("wb-chatopen-"+item.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "在右栏查看 ↗"}).
				Shrink(0).Clicked() && wb != nil {
				wb.selectedID = item.ID
			}
		})
		if e := wi.actErr[item.ID]; e != "" {
			ui.Text(c, "失败："+e).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
		}
		if n := wi.notes[item.ID]; n != "" {
			ui.Text(c, "✓ "+n).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

// ---- 动作（只调既有接口） ----

// cosWBCardDecide 会话内确认卡动作：approve/reject 走既有 cosCardApprove/cosCardReject；
// 其它已知动作（advance/nudge）若能在当前收件箱找到对应事项则走既有 cosWIDo。
// 成功后记录本会话结果并重拉 work-inbox；失败写 wi.actErr，卡片保持可操作。
func (a *App) cosWBCardDecide(s *cosPanel, card cosWorkStructuredCard, act string) {
	if s == nil || s.client == nil || s.client.hc == nil || !s.client.cosCanOperate() {
		return
	}
	wb := cosWBGet()
	wi := cosWIGet()
	key := cosWBCardKey(card)
	refID := cosWBCardRefID(card)
	if key == "" || wi.busy[key] {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if act != "approve" && act != "reject" {
		if it, ok := cosWBFindInboxItem(wi.data, key); ok && it.Kind != "card" {
			a.cosWIDo(s, it, act)
		}
		return
	}
	if refID == "" {
		return
	}
	label := cosWIActionLabel(act)
	if label == "" {
		return
	}
	if wi.busy == nil {
		wi.busy = map[string]bool{}
	}
	if wi.actErr == nil {
		wi.actErr = map[string]string{}
	}
	wb.selectedID = key
	client := s.client
	note := ""
	if act == "reject" {
		note = strings.TrimSpace(*cosWBCardNote(wb, key))
		if note == "" {
			note = "在工作台会话驳回"
		}
	}
	wi.busy[key] = true
	delete(wi.actErr, key)
	go func() {
		var err error
		if act == "approve" {
			err = client.cosCardApprove(refID)
		} else {
			err = client.cosCardReject(refID, note)
		}
		a.cosMutateState(s, func() {
			delete(wi.busy, key)
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				wi.actErr[key] = err.Error()
				return
			}
			cosWBSetCardDecision(wb, key, act)
			if wi.notes == nil {
				wi.notes = map[string]string{}
			}
			if act == "approve" {
				wi.notes[key] = "已批准，源端已刷新"
			} else {
				wi.notes[key] = "已驳回，已记录原因"
			}
			if act == "reject" {
				*cosWBCardNote(wb, key) = ""
			}
			a.cosWIFetch(s)
		})
	}()
}

// ---- D1：工具轨迹折叠 ----

type cosWBToolEntry struct {
	Tool   string
	Args   map[string]any
	Chars  int
	Result string
}

func cosWBToolEntries(m cosWorkChatMsg) []cosWBToolEntry {
	n := len(m.ToolCalls)
	if len(m.Tools) > n {
		n = len(m.Tools)
	}
	out := make([]cosWBToolEntry, 0, n)
	for i := 0; i < n; i++ {
		e := cosWBToolEntry{}
		if i < len(m.ToolCalls) {
			e.Tool = strings.TrimSpace(m.ToolCalls[i].Tool)
			e.Args = m.ToolCalls[i].Args
			e.Chars = m.ToolCalls[i].Chars
			e.Result = m.ToolCalls[i].Result
		}
		if e.Tool == "" && i < len(m.Tools) {
			// done 的 tool_trace 没有 args：只补工具名与字符数，不补造参数。
			e.Tool = strings.TrimSpace(m.Tools[i].Tool)
			e.Chars = m.Tools[i].ResultChars
			if e.Result == "" {
				e.Result = m.Tools[i].Result
			}
		}
		if e.Tool == "" {
			continue
		}
		out = append(out, e)
	}
	return out
}

func (a *App) cosWBToolTraceBlock(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, msgKey string, entries []cosWBToolEntry) {
	open := wb != nil && wb.toolOpen[msgKey]
	label := fmt.Sprintf("已核对 %d 项数据", len(entries))
	meta := cosWBChatMetaSize(wb)
	bodySize := float32(cosWBChatFontSize(wb))
	// Orca NativeChatBotUpdateFold 的更新行：图标栈 + 中等字重计数 + 最新一行摘要 + 展开箭头；
	// 整个折叠头是一颗按钮（含 chevron 都可点）。展开后按 Orca NativeChatToolRunMembers：
	// 左侧竖线 + 紧凑单行工具行（人话动作 + 目标/字符数）；单行再展开才看原始工具名、
	// 格式化参数与真实工具返回（Orca ToolLineDetail；读/搜/写/命令按类别换图标）。
	last := strings.TrimSpace(entries[len(entries)-1].Tool)
	row := ui.ButtonBase(c.Key(s.key("wb-tools-"+msgKey))).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(5).
		Margin(3, 0, 0, 0).Padding(2, 0).Radius(6).Label(label).Tooltip("查看数据核对详情")
	if row.Hovered() {
		row.Background(rowHover(p))
	}
	row.Children(func() {
		ui.Icon(c, cosWBToolRunIcon(entries)).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
		ui.Text(c, label).FontSize(meta).TextColor(p.MutedForeground).Shrink(0)
		// 最新一条真实工具转成中文动作摘要（给运营看人话）；原始工具名只在展开后显示。
		if !open && last != "" {
			ui.Text(c, cosWBToolLabel(last)).FontSize(meta).TextColor(p.MutedForeground).Grow(1).MinWidth(0).
				MaxLines(1).Ellipsis("…")
		} else {
			ui.Box(c).Grow(1)
		}
		chev := "›"
		if open {
			chev = "⌄"
		}
		ui.Text(c, chev).FontSize(textSm).TextColor(p.MutedForeground).Shrink(0)
	})
	if row.Clicked() {
		cosWBSetToolOpen(wb, msgKey, !open)
	}
	if !open {
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Gap(1).Margin(2, 7, 0, 0).Padding(0, 0, 0, 13).
		BorderWidth(0, 0, 0, 1).BorderColor(p.CodeBlockEdge).Children(func() {
		for i, e := range entries {
			i, e := i, e
			itemKey := fmt.Sprintf("%s:%d", msgKey, i)
			itemOpen := wb != nil && wb.toolItemOpen[itemKey]
			verb := cosWBToolLabel(e.Tool)
			target := cosWBToolTarget(e.Args)
			resultText := cosWBToolPrettyResult(e.Result)
			hasDetail := len(e.Args) > 0 || strings.TrimSpace(e.Result) != ""
			aria := verb
			if target != "" {
				aria += " " + target
			}
			item := ui.ButtonBase(c.Key(s.key("wb-tool-"+itemKey))).FillWidth().Shrink(0).Height(26).
				Padding(2, 0).Radius(6).AlignItems(ui.Center).Gap(6).Label(aria).Tooltip("查看参数与返回")
			if item.Hovered() {
				item.Background(rowHover(p))
			}
			item.Children(func() {
				ui.Icon(c, cosWBToolIcon(e.Tool)).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, verb).FontSize(bodySize).TextColor(p.MutedForeground).Shrink(0)
				if target != "" {
					ui.Text(c, target).FontSize(bodySize).TextColor(p.Foreground).Grow(1).MinWidth(0).
						MaxLines(1).Ellipsis("…")
				} else {
					ui.Box(c).Grow(1)
				}
				if e.Chars > 0 {
					ui.Text(c, fmt.Sprintf("%d 字符", e.Chars)).FontSize(meta).TextColor(p.MutedForeground).Shrink(0)
				}
				if hasDetail {
					chev := "›"
					if itemOpen {
						chev = "⌄"
					}
					ui.Text(c, chev).FontSize(textSm).TextColor(p.MutedForeground).Shrink(0)
				}
			})
			if item.Clicked() && hasDetail && wb != nil {
				if wb.toolItemOpen == nil {
					wb.toolItemOpen = map[string]bool{}
				}
				if itemOpen {
					delete(wb.toolItemOpen, itemKey)
				} else {
					wb.toolItemOpen[itemKey] = true
				}
			}
			if !itemOpen || !hasDetail {
				continue
			}
			// 第二层详情：Orca ToolLineDetail（ml-5、max-h-64、圆角代码块、复制按钮）。
			ui.Column(c).FillWidth().Margin(2, 22, 6, 0).Gap(3).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Icon(c, cosWBToolIcon(e.Tool)).Size(12, 12).TextColor(p.MutedForeground).Shrink(0)
					ui.Text(c, e.Tool).Font(theme.FontMono).FontSize(meta).TextColor(p.MutedForeground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				})
				if len(e.Args) > 0 {
					argText := cosWBJSONPretty(e.Args, 2000)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
						ui.Text(c, "参数").FontSize(meta).TextColor(p.MutedForeground).Grow(1)
						a.ux58Copy(c, p, "wbtoolarg:"+itemKey, argText)
					})
					cosWBToolCodeCard(c, s, p, "wb-tool-args-"+itemKey, argText)
				}
				if resultText != "" {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
						ui.Text(c, "返回内容").FontSize(meta).TextColor(p.MutedForeground).Grow(1)
						a.ux58Copy(c, p, "wbtoolres:"+itemKey, resultText)
					})
					cosWBToolCodeCard(c, s, p, "wb-tool-res-"+itemKey, resultText)
				} else if e.Chars > 0 {
					ui.Text(c, "本次未记录返回内容（旧消息或后端未上报）").
						FontSize(meta).TextColor(p.MutedForeground).Wrap()
				}
			})
		}
	})
}

// cosWBToolCodeCard 第二层详情的圆角代码块：等宽 12px、行高 1.625、限高 256 内部滚动。
func cosWBToolCodeCard(c *ui.Context, s *cosPanel, p *theme.Palette, key, text string) {
	card := ui.Column(c).FillWidth().Radius(8).Border(1, p.CodeBlockEdge).Background(p.CodeBlockBg).Clip()
	card.Children(func() {
		ui.Scroll(c.Key(s.key(key))).FillWidth().MaxHeight(256).Children(func() {
			ui.Column(c).FillWidth().Padding(6, 8).Children(func() {
				ui.Text(c, text).Font(theme.FontMono).FontSize(12).LineHeight(1.625).
					TextColor(p.Foreground).Wrap()
			})
		})
	})
}

// cosWBToolPrettyResult 工具返回尽量格式化为可读文本：JSON 对象/数组缩进展示，
// 其它（markdown/纯文本/错误）原样展示，不编造、不丢内容。
func cosWBToolPrettyResult(result string) string {
	raw := strings.TrimSpace(result)
	if raw == "" {
		return ""
	}
	var v any
	if json.Unmarshal([]byte(raw), &v) == nil {
		switch v.(type) {
		case map[string]any, []any:
			if b, err := json.MarshalIndent(v, "", "  "); err == nil {
				return string(b)
			}
		}
	}
	return raw
}

// cosWBToolCategory 按 Orca native-chat-tool-icon 的分类给 COS 只读工具分图标类别。
func cosWBToolCategory(tool string) string {
	t := strings.ToLower(strings.TrimSpace(tool))
	switch {
	case t == "":
		return "other"
	case t == "query_work_inbox", t == "query_pending_approvals", t == "query_open_tasks",
		t == "todowrite", t == "update_plan":
		return "todo"
	case t == "query_team", t == "query_workspace_members", strings.HasPrefix(t, "list_"):
		return "list"
	case strings.HasPrefix(t, "propose_"), strings.HasPrefix(t, "create_"), strings.HasPrefix(t, "update_"),
		strings.HasPrefix(t, "delete_"), strings.HasPrefix(t, "set_"), strings.HasPrefix(t, "write_"):
		return "write"
	case strings.HasPrefix(t, "search"), strings.HasPrefix(t, "find"), strings.HasPrefix(t, "grep"),
		strings.HasPrefix(t, "match"):
		return "search"
	case strings.HasPrefix(t, "exec"), strings.HasPrefix(t, "shell"), strings.HasPrefix(t, "bash"),
		strings.HasPrefix(t, "run_"), strings.Contains(t, "command"):
		return "command"
	case strings.HasPrefix(t, "web"), strings.Contains(t, "browser"), strings.Contains(t, "url"):
		return "web"
	case strings.HasPrefix(t, "query_"), strings.HasPrefix(t, "read_"), strings.HasPrefix(t, "get_"):
		return "read"
	default:
		return "other"
	}
}

func cosWBToolIconForCategory(cat string) *ui.SVG {
	switch cat {
	case "read":
		return luEye
	case "search":
		return luSearch
	case "list":
		return luList
	case "write":
		return luPencil
	case "command":
		return luTerminal
	case "web":
		return luGlobe
	case "todo":
		return luSquareCheckBig
	default:
		return luWrench
	}
}

func cosWBToolIcon(tool string) *ui.SVG {
	return cosWBToolIconForCategory(cosWBToolCategory(tool))
}

// cosWBToolRunIcon 一次 run 内所有工具同类别才用该类别图标（Orca nativeChatToolRunCategory），
// 混合类别用通用扳手。
func cosWBToolRunIcon(entries []cosWBToolEntry) *ui.SVG {
	if len(entries) == 0 {
		return luWrench
	}
	cat := cosWBToolCategory(entries[0].Tool)
	for _, e := range entries[1:] {
		if cosWBToolCategory(e.Tool) != cat {
			return luWrench
		}
	}
	return cosWBToolIconForCategory(cat)
}

// cosWBToolTarget 把真实查询参数翻成运营能看懂的一小段目标（不编造）：
// role_label → 岗位；view → 超期/今日/全部；q/query → 关键词；days → 最近 N 天；等。
func cosWBToolTarget(args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	arg := func(keys ...string) (string, bool) {
		for _, k := range keys {
			v, ok := args[k]
			if !ok || v == nil {
				continue
			}
			switch x := v.(type) {
			case string:
				if s := strings.TrimSpace(x); s != "" {
					return s, true
				}
			case float64:
				return fmt.Sprintf("%g", x), true
			case int:
				return fmt.Sprintf("%d", x), true
			}
		}
		return "", false
	}
	if v, ok := arg("role_label"); ok {
		return v
	}
	if v, ok := arg("view"); ok {
		switch strings.ToLower(v) {
		case "overdue":
			return "超期"
		case "today":
			return "今日"
		case "all":
			return "全部"
		}
		return v
	}
	if v, ok := arg("q", "query", "keyword", "search"); ok {
		return "“" + cosChatStreamClip(v, 24) + "”"
	}
	if v, ok := arg("order_no", "order_id", "external_id"); ok {
		return "单号 " + v
	}
	if v, ok := arg("rule", "rule_id"); ok {
		return "规则 " + v
	}
	if v, ok := arg("days"); ok {
		return "最近 " + v + " 天"
	}
	if v, ok := arg("status"); ok {
		return v
	}
	return ""
}

// cosWBToolLabel 把只读工具名翻成运营听得懂的动作；未知工具不把内部名甩到主界面。
func cosWBToolLabel(tool string) string {
	switch strings.TrimSpace(tool) {
	case "query_work_inbox":
		return "查岗位待办"
	case "query_effect_feedback":
		return "查效果反馈"
	case "query_shengbao_orders", "query_order_status":
		return "查订单"
	case "query_shengbao_order_timeline":
		return "查订单轨迹"
	case "query_shengbao_order_changes":
		return "查订单变化"
	case "query_shengbao_delivery_plan":
		return "查交付计划"
	case "query_shengbao_receipts":
		return "查签收凭证"
	case "query_shengbao_alerts":
		return "查规则命中"
	case "query_shengbao_workflows":
		return "查流程"
	case "query_shengbao_rule_settings":
		return "查规则设置"
	case "query_shengbao_kpi":
		return "查经营指标"
	case "query_shengbao_followups":
		return "查跟单"
	case "query_money_compare":
		return "查应收对账"
	case "query_open_tasks":
		return "查在办"
	case "query_pending_approvals":
		return "查待审批"
	case "query_commitment_stats":
		return "查订单统计"
	case "query_workspace_docs":
		return "查资料"
	case "query_workspace_members", "query_team":
		return "查成员"
	case "query_capacity":
		return "查运力"
	case "query_fleet", "query_vehicle_status", "query_vehicle_live", "query_task_live":
		return "查车辆"
	}
	return "查数据"
}

// cosWBCompactJSON 工具参数的单行紧凑摘要（键排序由 encoding/json 保证；过长截断，不编造）。
func cosWBCompactJSON(v any, maxRunes int) string {
	b, err := json.Marshal(v)
	if err != nil {
		return cosChatStreamClip(fmt.Sprintf("%v", v), maxRunes)
	}
	return cosChatStreamClip(string(b), maxRunes)
}

func cosWBJSONPretty(v any, maxRunes int) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return cosChatStreamClip(fmt.Sprintf("%v", v), maxRunes)
	}
	return cosChatStreamClip(string(b), maxRunes)
}

// ---- D2：view 事件上下文标签 ----

func cosWBViewLabel(view map[string]any) string {
	if len(view) == 0 {
		return ""
	}
	label := strings.TrimSpace(cosChatStreamAnyString(view["label"]))
	if label == "" {
		label = strings.TrimSpace(cosChatStreamAnyString(view["key"]))
	}
	return label
}
