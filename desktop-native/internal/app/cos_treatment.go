package app

// 统一处理窗口（2026-12-30）：
// 用户反馈「处理问题方式和方法不清晰，跳来跳去看消息，没有直接的处理的窗口和方法」。
// 这里把「一件事」收成一张处理单：为什么找你 → 该怎么处理 → 依据/上下文 → 执行 → 结果与下一件。
// 入口：工作台意见卡/右栏「处理」、右侧通知消息「处理」。
// 原则：详情只读既有 GET；动作只走既有写口（cosWIDo / cosWBCardDecide）；不新增写口，不编造。

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosTreatmentState struct {
	open    bool
	origin  string // workbench / right / mention
	item    cosWorkInboxItem
	hasItem bool
	mention *cosMention
	related []cosWorkInboxItem
	// 通知原文默认只显示摘要，避免长日报铺满窗口把可执行待办压到下面。
	mentionOpen bool

	loadID        string
	detailLoading bool
	detailErr     string
	delegation    *cosDelegationDetailResp
	flow          *cosBoardInstance
	card          *cosConfirmationCard
	// 订单详情（只读；2026-12-31 创始人：右栏点条目弹出订单详情+处理，不用再去订单模块逐个看）。
	orderRef     string
	orderLoading bool
	orderErr     string
	orderRow     *cosOrderRow
	orderLc      *cosOrderLifecycle
	orderObj     map[string]any
}

var cosTreatSt *cosTreatmentState

func cosTreatGet() *cosTreatmentState {
	if cosTreatSt == nil {
		cosTreatSt = &cosTreatmentState{}
	}
	return cosTreatSt
}

func (st *cosTreatmentState) clearDetail() {
	st.loadID = ""
	st.detailLoading = false
	st.detailErr = ""
	st.delegation = nil
	st.flow = nil
	st.card = nil
	st.orderRef = ""
	st.orderLoading = false
	st.orderErr = ""
	st.orderRow = nil
	st.orderLc = nil
	st.orderObj = nil
}

// cosTreatClose 关闭窗口（不丢收件箱状态；下次打开重新按事项取详情）。
func cosTreatClose() {
	if cosTreatSt != nil {
		cosTreatSt.open = false
		cosTreatSt.mention = nil
		cosTreatSt.related = nil
		cosTreatSt.mentionOpen = false
	}
}

// cosTreatOpen 打开某件岗位待办的处理窗口。
func (a *App) cosTreatOpen(s *cosPanel, it cosWorkInboxItem, origin string) {
	if it.ID == "" {
		return
	}
	st := cosTreatGet()
	st.open = true
	st.origin = origin
	st.item, st.hasItem = it, true
	st.mention, st.related = nil, nil
	st.mentionOpen = false
	st.clearDetail()
	a.cosTreatLoadDetail(s, it)
}

// cosTreatOpenMention 从一条通知消息打开处理窗口：
// 用消息里「单号 X」匹配当前岗位真实收件箱；匹配不到就只展示消息与可查线索，不造动作。
func (a *App) cosTreatOpenMention(s *cosPanel, m cosMention) {
	st := cosTreatGet()
	st.open = true
	st.origin = "mention"
	mm := m
	st.mention = &mm
	st.item, st.hasItem = cosWorkInboxItem{}, false
	st.related = nil
	st.mentionOpen = false
	st.clearDetail()
	a.cosWIEnsure(s)
	a.cosTreatSyncMention(s)
}

func (a *App) cosTreatSelect(s *cosPanel, it cosWorkInboxItem) {
	st := cosTreatGet()
	if it.ID == "" {
		return
	}
	st.item, st.hasItem = it, true
	st.clearDetail()
	a.cosTreatLoadDetail(s, it)
}

func cosTreatItemMatchesOrder(it cosWorkInboxItem, nos map[string]bool) bool {
	for _, v := range []string{it.OrderNo, it.Subject, it.ObjectID, it.Title} {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		for no := range nos {
			if v == no || strings.Contains(v, no) {
				return true
			}
		}
	}
	return false
}

// cosTreatSyncMention 把通知里的单号与当前 work-inbox 对上（每次渲染可调用，幂等）。
func (a *App) cosTreatSyncMention(s *cosPanel) {
	st := cosTreatGet()
	if !st.open || st.origin != "mention" || st.mention == nil {
		return
	}
	wi := cosWIGet()
	if wi == nil || wi.data == nil {
		return
	}
	nos := cosMentionOrderNumbers(st.mention.Text)
	set := make(map[string]bool, len(nos))
	for _, no := range nos {
		set[no] = true
	}
	var matches []cosWorkInboxItem
	if len(set) > 0 {
		for _, it := range wi.data.Items {
			if cosTreatItemMatchesOrder(it, set) {
				matches = append(matches, it)
			}
		}
		// 同一单可能既有待办又有等待项：优先把 todo 排前面，窗口默认选可执行的那件。
		sort.SliceStable(matches, func(i, j int) bool {
			return strings.TrimSpace(matches[i].State) == "todo" && strings.TrimSpace(matches[j].State) != "todo"
		})
	}
	st.related = matches
	chosen := cosWorkInboxItem{}
	ok := false
	if st.hasItem {
		for _, it := range matches {
			if it.ID == st.item.ID {
				chosen, ok = it, true
				break
			}
		}
	}
	if !ok && len(matches) > 0 {
		chosen, ok = matches[0], true
	}
	if ok {
		if !st.hasItem || st.item.ID != chosen.ID {
			st.item, st.hasItem = chosen, true
			st.clearDetail()
			a.cosTreatLoadDetail(s, chosen)
		} else {
			st.item = chosen
		}
		return
	}
	if st.hasItem {
		st.item, st.hasItem = cosWorkInboxItem{}, false
		st.clearDetail()
	}
}

func (a *App) cosTreatLoadDetail(s *cosPanel, it cosWorkInboxItem) {
	st := cosTreatGet()
	key := it.ID + "|" + it.Kind + "|" + it.RefID
	if it.ID == "" || st.loadID == key {
		return
	}
	st.loadID = key
	st.detailLoading = true
	st.detailErr = ""
	st.delegation, st.flow, st.card = nil, nil, nil
	st.orderRef = cosTreatOrderRefOf(it)
	st.orderRow, st.orderLc, st.orderObj = nil, nil, nil
	st.orderErr = ""
	st.orderLoading = st.orderRef != ""
	if s == nil || s.client == nil || s.client.hc == nil {
		st.detailLoading = false
		st.orderLoading = false
		return
	}
	client := s.client
	cur, _ := client.tenantInfo()
	if st.orderRef != "" {
		// 订单详情与流程/委托/卡详情并行取；失败只影响本小节，不连累处理动作。
		go a.cosTreatLoadOrder(s, client, key, st.orderRef)
	}
	go func() {
		var err error
		var dg *cosDelegationDetailResp
		var fl *cosBoardInstance
		var cd *cosConfirmationCard
		switch it.Kind {
		case "delegation":
			if strings.TrimSpace(it.RefID) == "" {
				err = fmt.Errorf("缺少委托编号")
			} else {
				dg, err = client.cosDelegationDetail(it.RefID)
			}
		case "flow":
			if strings.TrimSpace(it.RefID) == "" {
				err = fmt.Errorf("缺少流程实例编号")
				break
			}
			q := strings.TrimSpace(it.OrderNo)
			if q == "" {
				q = strings.TrimSpace(it.Subject)
			}
			resp, e := client.cosBoardPageFiltered(50, 0, "", it.RuleID, cosBoardQFilters{Q: q})
			if e != nil {
				err = e
				break
			}
			for i := range resp.Instances {
				if resp.Instances[i].ID == it.RefID {
					fl = &resp.Instances[i]
					break
				}
			}
			if fl == nil && q != "" {
				// q 是服务端搜索词；个别实例的 order_no 与搜索口径不一致时再按规则兜一页（仍只读）。
				if resp2, e2 := client.cosBoardPageFiltered(100, 0, "", it.RuleID, cosBoardQFilters{}); e2 == nil {
					for i := range resp2.Instances {
						if resp2.Instances[i].ID == it.RefID {
							fl = &resp2.Instances[i]
							break
						}
					}
				}
			}
			if fl == nil {
				err = fmt.Errorf("未在流程看板找到该实例（可能已关闭或当前账号不可见）")
			}
		case "card":
			// 已关闭卡不在待处理列表里；不从 /confirmation-cards?status=pending 编造它，
			// 直接用收件箱 done_items 的真实 title/summary 展示。
			if strings.TrimSpace(it.State) == "done" {
				break
			}
			if strings.TrimSpace(it.RefID) == "" {
				err = fmt.Errorf("缺少确认卡编号")
			} else {
				cards, e := client.cosPendingCards()
				if e != nil {
					err = e
					break
				}
				for i := range cards {
					if cards[i].ID == it.RefID {
						c := cards[i]
						cd = &c
						break
					}
				}
				if cd == nil {
					err = fmt.Errorf("这件事已经不在待处理列表了")
				}
			}
		}
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			curSt := cosTreatGet()
			if curSt.loadID != key {
				return
			}
			curSt.detailLoading = false
			if err != nil {
				curSt.detailErr = err.Error()
				return
			}
			curSt.delegation, curSt.flow, curSt.card = dg, fl, cd
		})
	}()
}

func cosTreatHasAction(acts []string, want string) bool {
	for _, a := range acts {
		if strings.TrimSpace(a) == want {
			return true
		}
	}
	return false
}

func cosTreatKindLabel(kind string) string {
	switch strings.TrimSpace(kind) {
	case "card":
		return "等你确认"
	case "flow":
		return "流程步骤"
	case "delegation":
		return "委托跟进"
	case "agent_improvement":
		return "问题整理"
	}
	return "待办"
}

func cosTreatCardFromInbox(it cosWorkInboxItem) cosWorkStructuredCard {
	id := strings.TrimSpace(it.RefID)
	if id == "" {
		id = strings.TrimPrefix(it.ID, "card:")
	}
	return cosWorkStructuredCard{
		ID: id, WorkItemID: it.ID, Title: it.Title, State: it.State, RoleKey: it.RoleKey,
		RuleID: it.RuleID, Actions: append([]string(nil), it.Actions...),
		Object: cosWorkStructuredObject{
			Type: it.ObjectType, ID: it.ObjectID, OrderNo: it.OrderNo, Customer: it.Customer,
		},
		WaitedMinutes: it.WaitedMinutes,
	}
}

// cosTreatDo 执行动作：确认卡批准/驳回复用会话确认卡的写口（带驳回备注与学习记录），
// 其它（流程推进/委托催办）复用 cosWIDo，不新增写口。
func (a *App) cosTreatDo(s *cosPanel, it cosWorkInboxItem, act string) {
	if it.ID == "" {
		return
	}
	if it.Kind == "card" && (act == "approve" || act == "reject") {
		a.cosWBCardDecide(s, cosTreatCardFromInbox(it), act)
		return
	}
	// Agent 改进聚合入口只做页面跳转，不调用任何写接口；真正处理在 Agent 改进队列里逐条看。
	if it.Kind == "agent_improvement" && act == "open_agent" {
		cosTreatClose()
		a.cosAgentImproveOpenQueue(s, it.AgentKind)
		return
	}
	a.cosWIDo(s, it, act)
}

func cosTreatItemStatus(wi *cosWorkInboxState, it cosWorkInboxItem) cosWBCardState {
	if wi != nil && wi.data != nil {
		if cur, ok := cosWBFindInboxItem(wi.data, it.ID); ok {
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

// cosTreatNextItem 当前事项之后可继续处理的一件（优先同岗位，排除当前件与等待/已处理）。
func cosTreatNextItem() (cosWorkInboxItem, bool) {
	wi := cosWIGet()
	st := cosTreatGet()
	if wi == nil || wi.data == nil {
		return cosWorkInboxItem{}, false
	}
	role := strings.TrimSpace(st.item.RoleKey)
	var fallback cosWorkInboxItem
	haveFallback := false
	for _, it := range wi.data.Items {
		if it.ID == st.item.ID || strings.TrimSpace(it.State) != "todo" {
			continue
		}
		if role == "" || it.RoleKey == role {
			return it, true
		}
		if !haveFallback {
			fallback, haveFallback = it, true
		}
	}
	if role == "" {
		return cosWorkInboxItem{}, false
	}
	return fallback, haveFallback
}

func cosTreatGuide(it cosWorkInboxItem, st cosWBCardState, canOperate bool) string {
	if st.Resolved {
		return "这件事已经处理完（以平台核对结果为准）。可以继续处理下一件。"
	}
	if !canOperate {
		return "当前账号仅可查看，不能直接处理。请把这件事转给负责人或审批人；下面的依据可以用来说明情况。"
	}
	switch it.Kind {
	case "card":
		return "先核对下面的摘要和依据：同意就点「批准」，系统会按现有流程办理并核对结果；不同意就点「驳回」并填写原因，驳回会记录原因并用于后续改进。"
	case "flow":
		return "先确认这一步已经完成，再点「标记本步完成」。系统会推进到下一步并核对平台数据；是否完成以核对结果为准。"
	case "delegation":
		return "这是跟进任务。点「催一下」提醒负责人尽快处理；催办不能代替实际处理，多次没有回音会按现有规则提醒上级。"
	case "agent_improvement":
		return "这是系统自动巡检后整理出的改进事项（库存核账 / 源单补录）。点「查看建议」逐条查看原因、证据和下一步；在平台核对或补录后，系统会重新检查，符合条件时自动完成。助手不会直接改库存或来源单号。"
	}
	if len(it.Actions) == 0 {
		return "这条事项当前没有可执行动作。先核对下面的依据；如需继续处理，可以看订单或去全部任务。"
	}
	return "按下面的动作处理；每个动作都会按现有权限办理，并以平台核对结果为准。"
}

func cosTreatSteps(it cosWorkInboxItem, st cosWBCardState, canOperate bool) []string {
	if st.Resolved {
		return []string{"本件已经处理完，无需再操作。", "点「处理下一件」继续。"}
	}
	if !canOperate {
		return []string{"核对下面的依据与上下文。", "把情况转给负责人或审批人处理。"}
	}
	switch it.Kind {
	case "card":
		return []string{"核对摘要与依据；不同意时可填写驳回原因。", "点「批准」或「驳回」。", "看处理结果，再处理下一件。"}
	case "flow":
		return []string{"核对当前步骤、负责人和最近动态。", "确认本步已完成，点「标记本步完成」。", "看核对结果，再处理下一件。"}
	case "delegation":
		return []string{"看目标、成功条件和当前卡点。", "点「催一下」提醒负责人。", "看催办反馈；多次没有回音会按现有规则提醒上级。"}
	case "agent_improvement":
		return []string{"点「查看建议」进入问题整理，逐条查看原因、证据和下一步。", "按建议到 WayLink 平台核对或补录；助手不会直接改库存或来源单号。", "等下次巡检（或手动运行巡检）核对；平台上问题消失后会自动完成。"}
	}
	return []string{"核对依据与上下文。", "按可用动作处理。", "以平台核对结果为准。"}
}

// ---- 渲染 ----

func (a *App) cosTreatOverlay(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosTreatGet()
	if !st.open {
		return
	}
	if s == nil {
		return
	}
	a.cosTreatSyncMention(s)
	curW, curH := c.Size()
	width := float32(820)
	if curW < 900 {
		width = curW - 48
	}
	if width < 360 {
		width = 360
	}
	scrollH := curH - 220
	if scrollH < 280 {
		scrollH = 280
	}
	if scrollH > 660 {
		scrollH = 660
	}
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c.Key("cos-treat-back")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Label("Close").Background(p.Foreground.Alpha(0.18)).Modal()
		if back.Clicked() || back.OverlayShortcut(0, ui.KeyEscape) {
			cosTreatClose()
			return
		}
		back.Center()
		back.Children(func() {
			a.cosTreatPanel(c, s, p, st, width, scrollH)
		})
	})
}

// cosTreatPanel 面板本体单独一个函数：按钮守卫只看 ButtonBase 所在函数（back 只负责遮罩/关闭），
// 面板内全部动作按钮走 mgBtn；同时让处理单的渲染保持一个可复用的整体。
func (a *App) cosTreatPanel(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTreatmentState, width, scrollH float32) {
	wi := cosWIGet()
	wb := cosWBGet()
	panel := ui.Column(c.Key("cos-treat-panel")).Width(width).Radius(12).
		Border(1, p.Border).Background(p.Popover)
	panel.Children(func() {
		ui.Row(c).FillWidth().Padding(10, 14, 8, 14).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "处理窗口").FontSize(textSm).FontWeight(600).TextColor(cosWBOrangeInk(p)).Shrink(0)
			if st.origin == "mention" {
				ui.Text(c, "来自通知").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).
					Padding(1, 6).Radius(4).Border(1, p.Border).Background(p.Muted.Alpha(0.35))
			}
			if st.hasItem {
				kind := cosTreatKindLabelOf(st.item)
				ui.Text(c, kind).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).
					Padding(1, 6).Radius(4).Border(1, p.Border).Background(p.Muted.Alpha(0.35))
			}
			ui.Box(c).Grow(1)
			ui.Text(c, "Esc 关闭").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			if mgBtn(c.Key(s.key("treat-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0).Clicked() {
				cosTreatClose()
			}
		})
		ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
		ui.Scroll(c).FillWidth().MaxHeight(scrollH).Children(func() {
			ui.Column(c).FillWidth().Padding(12, 14, 18, 14).Children(func() {
				if st.origin == "mention" && st.mention != nil {
					a.cosTreatSourceMessage(c, s, p, *st.mention, st.mentionOpen)
				}
				if st.hasItem {
					a.cosTreatBody(c, s, p, wb, wi, st)
				} else {
					a.cosTreatNoItem(c, s, p, st, wi)
				}
				if st.origin == "mention" && st.mention != nil {
					a.cosTreatRelated(c, s, p, st)
				}
				a.cosTreatNext(c, s, p, wi, st)
			})
		})
	})
}

func cosTreatKindLabelOf(it cosWorkInboxItem) string {
	return cosTreatKindLabel(it.Kind)
}

func (a *App) cosTreatSourceMessage(c *ui.Context, s *cosPanel, p *theme.Palette, m cosMention, expanded bool) {
	ui.Column(c).FillWidth().Padding(8, 10).Margin(0, 0, 8, 0).Radius(8).
		Border(1, p.Border).Background(p.Muted.Alpha(0.35)).Children(func() {
		ui.Text(c, "来源消息").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
			ui.Text(c, orDash(m.Sender)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, orDash(m.Channel)+" · "+cosalertsTime(m.CreatedAt)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		txt := strings.TrimSpace(m.Text)
		if txt == "" {
			return
		}
		runes := []rune(txt)
		long := len(runes) > 240
		show := txt
		if long && !expanded {
			show = string(runes[:240]) + "…"
		}
		ui.Text(c, show).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).
			Margin(4, 0, 0, 0).Wrap()
		if long {
			label := "展开全文"
			if expanded {
				label = "收起"
			}
			if mgBtn(c.Key(s.key("treat-msg-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: label}).
				Shrink(0).Margin(2, 0, 0, 0).Clicked() {
				st := cosTreatGet()
				st.mentionOpen = !st.mentionOpen
			}
		}
	})
}

func (a *App) cosTreatBody(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, wi *cosWorkInboxState, st *cosTreatmentState) {
	it := st.item
	cur, curOK := cosWBFindInboxItem(wi.data, it.ID)
	if curOK {
		it = cur
	}
	status := cosTreatItemStatus(wi, it)
	canOperate := s.client != nil && s.client.cosCanOperate()
	busy := wi != nil && wi.busy[it.ID]
	ui.Text(c, cosPlainText(it.Title)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
	ctxParts := make([]string, 0, 4)
	if v := strings.TrimSpace(it.Customer); v != "" {
		ctxParts = append(ctxParts, "客户 "+v)
	}
	switch {
	case strings.TrimSpace(it.OrderNo) != "":
		ctxParts = append(ctxParts, "订单 "+strings.TrimSpace(it.OrderNo))
	case strings.TrimSpace(it.Subject) != "":
		ctxParts = append(ctxParts, "对象 "+strings.TrimSpace(it.Subject))
	}
	if v := strings.TrimSpace(it.ObjectID); v != "" && v != strings.TrimSpace(it.OrderNo) &&
		v != strings.TrimSpace(it.Subject) && v != strings.TrimSpace(it.Customer) {
		ctxParts = append(ctxParts, "对象号 "+v)
	}
	if len(ctxParts) > 0 {
		ui.Text(c, strings.Join(ctxParts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(2, 0, 0, 0).Wrap()
	}
	// 状态徽标
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ink := p.MutedForeground
		if status.Pending {
			ink = cosWBOrangeInk(p)
		} else if status.Resolved {
			ink = cosIndGreen(p)
		}
		ui.Text(c, status.Label).FontSize(textXs).FontWeight(600).TextColor(ink).Shrink(0).
			Padding(1, 6).Radius(4).Border(1, p.Border).Background(p.Card)
		if strings.TrimSpace(it.RuleID) != "" {
			ui.Text(c, it.RuleID).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
		if strings.TrimSpace(it.RoleKey) != "" {
			ui.Text(c, "负责岗位 "+it.RoleKey).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
		if w := cosWIWaitedText(it.WaitedMinutes); w != "" {
			ui.Text(c, w).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
	})
	// 订单详情：同一个弹窗里直接看这单（只读），下面接着「怎么处理」与真实动作。
	a.cosTreatOrderSection(c, s, p, st, it)
	// 怎么处理（先给方法，再给按钮）
	ui.Column(c).FillWidth().Padding(8, 10).Margin(8, 0, 0, 0).Radius(8).
		Border(1, cosWBOrangeInk(p).Alpha(0.35)).Background(cosWBOrangeBg(p).Alpha(0.35)).Children(func() {
		ui.Text(c, "怎么处理").FontSize(textXs).FontWeight(600).TextColor(cosWBOrangeInk(p))
		ui.Text(c, cosTreatGuide(it, status, canOperate)).FontSize(textXs).LineHeight(lhXs).
			TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		for i, step := range cosTreatSteps(it, status, canOperate) {
			ui.Text(c, fmt.Sprintf("%d. %s", i+1, step)).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		}
		if status.Pending && canOperate {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Wrap().Margin(6, 0, 0, 0).Children(func() {
				acts := it.Actions
				if !curOK && wi != nil && wi.data != nil {
					acts = nil
				}
				known := 0
				for _, act := range acts {
					label := cosWIActionLabel(act)
					if label == "" {
						continue
					}
					known++
					btn := mgBtn(c.Key(s.key("treat-act-"+it.ID+"-"+act)), p,
						btnOpt{V: btnPrimary, Sm: true, Label: label, Disabled: busy})
					if btn.Clicked() && !busy {
						a.cosTreatDo(s, it, act)
					}
				}
				if known == 0 {
					ui.Text(c, "当前没有可执行动作").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
				if busy {
					ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
			})
			if curOK && cosTreatHasAction(it.Actions, "reject") && it.Kind == "card" {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 2, 0).Children(func() {
					ui.Text(c, "驳回原因（可选）").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					ti := ui.TextInput(c.Key(s.key("treat-note-"+it.ID)), cosWBCardNote(wb, it.ID))
					ti.Grow(1).MinWidth(0).Placeholder("随驳回提交")
				})
			}
		} else if !status.Resolved && !canOperate {
			// 只读提示由上面的 guide 文案说明，不画写按钮。
		}
		// 快捷入口：不跳走，能在这里直接看完；要去其它页也先关窗口再进。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Wrap().Margin(6, 0, 0, 0).Children(func() {
			orderRef := strings.TrimSpace(it.OrderNo)
			if orderRef == "" {
				orderRef = strings.TrimSpace(it.ObjectID)
			}
			if orderRef != "" {
				if mgBtn(c.Key(s.key("treat-order-"+it.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "看订单"}).Shrink(0).Clicked() {
					cosTreatClose()
					a.cosOpenOrderByNo(s, orderRef)
				}
			}
			if it.Kind == "flow" {
				if mgBtn(c.Key(s.key("treat-board-"+it.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "去流程看板"}).Shrink(0).Clicked() {
					cosTreatClose()
					a.cosboardOpenRule(s, it.RuleID)
				}
			}
			if curOK {
				if mgBtn(c.Key(s.key("treat-right-"+it.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "在右栏查看"}).Shrink(0).Clicked() {
					cosWBGet().selectedID = it.ID
					cosTreatClose()
				}
			}
		})
	})
	if e := wi.actErr[it.ID]; e != "" {
		ui.Text(c, "失败："+e).FontSize(textXs).TextColor(p.Destructive).Margin(6, 0, 0, 0).Wrap()
	}
	if !status.Resolved && wi.busy[it.ID] {
		ui.Text(c, "正在处理中，结果以平台核对为准…").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
	}
	if n := wi.notes[it.ID]; n != "" {
		ui.Text(c, "✓ "+n).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(6, 0, 0, 0).Wrap()
	}
	if status.Resolved {
		ui.Text(c, "这件事已完成；平台核对后会自动更新状态。").FontSize(textXs).TextColor(cosIndGreen(p)).Margin(6, 0, 0, 0).Wrap()
	}
	// 依据与上下文（只读详情，帮用户核对后再决定）
	a.cosTreatDetails(c, s, p, st, it)
}

func (a *App) cosTreatDetails(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTreatmentState, it cosWorkInboxItem) {
	ui.Text(c, "依据与上下文").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(12, 0, 0, 0)
	if st.detailErr != "" {
		ui.Text(c, "详情加载失败："+st.detailErr).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		if st.detailLoading {
			ui.Text(c, "详情加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		return
	}
	if st.detailLoading {
		ui.Text(c, "详情加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		return
	}
	switch it.Kind {
	case "card":
		a.cosTreatCardDetail(c, p, it, st.card)
	case "flow":
		a.cosTreatFlowDetail(c, p, it, st.flow)
	case "delegation":
		a.cosTreatDelegationDetail(c, p, it, st.delegation)
	default:
		if txt := strings.TrimSpace(it.Summary); txt != "" {
			ui.Text(c, txt).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		} else {
			ui.Text(c, "该事项没有额外详情。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
	}
}

func cosTreatDetailLine(c *ui.Context, p *theme.Palette, label, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(74)
		ui.Text(c, value).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
	})
}

func (a *App) cosTreatCardDetail(c *ui.Context, p *theme.Palette, it cosWorkInboxItem, cd *cosConfirmationCard) {
	if cd == nil {
		cosTreatDetailLine(c, p, "摘要", it.Summary)
		if strings.TrimSpace(it.Summary) == "" {
			ui.Text(c, "未取到确认卡详情；上面的状态与摘要仍来自真实收件箱。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		return
	}
	cosTreatDetailLine(c, p, "摘要", cd.Summary)
	cosTreatDetailLine(c, p, "为什么找你", cd.Reason)
	if strings.TrimSpace(cd.EffectiveAt) != "" {
		cosTreatDetailLine(c, p, "生效时间", cd.EffectiveAt)
	}
	if strings.TrimSpace(cd.RemindAt) != "" {
		cosTreatDetailLine(c, p, "提醒时间", cd.RemindAt)
	}
	if strings.TrimSpace(cd.EscalateAt) != "" {
		cosTreatDetailLine(c, p, "升级时间", cd.EscalateAt)
	}
	if cd.EscalationLevel > 0 || strings.TrimSpace(cd.EscalateTo) != "" {
		txt := fmt.Sprintf("第 %d 级", cd.EscalationLevel)
		if s := strings.TrimSpace(cd.EscalateTo); s != "" {
			txt += " → " + s
		}
		cosTreatDetailLine(c, p, "已升级到", txt)
	}
}

func (a *App) cosTreatFlowDetail(c *ui.Context, p *theme.Palette, it cosWorkInboxItem, in *cosBoardInstance) {
	if in == nil {
		if strings.TrimSpace(it.Summary) != "" {
			cosTreatDetailLine(c, p, "摘要", it.Summary)
		} else {
			ui.Text(c, "未取到流程实例详情；上面的状态与动作仍来自真实收件箱。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		return
	}
	if od := in.Order; od != nil {
		parts := []string{}
		no := strings.TrimSpace(od.OrderNo)
		if no == "" {
			no = strings.TrimSpace(it.OrderNo)
		}
		if no != "" {
			parts = append(parts, "订单 "+no)
		}
		if c := strings.TrimSpace(od.Customer); c != "" {
			parts = append(parts, "客户 "+c)
		}
		if g := strings.TrimSpace(od.Goods); g != "" {
			parts = append(parts, g)
		}
		if d := strings.TrimSpace(od.BusinessDate); d != "" {
			parts = append(parts, "业务日 "+d)
		}
		if fs := strings.TrimSpace(od.FulfillmentStatus); fs != "" {
			parts = append(parts, "履约 "+fs)
		}
		if len(parts) > 0 {
			ui.Text(c, strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		}
	}
	if step := strings.TrimSpace(cosHumanWorkbenchText(in.CurrentStepName)); step != "" {
		cosTreatDetailLine(c, p, "当前步骤", step)
	}
	owner := strings.TrimSpace(cosHumanWorkbenchText(in.Owner))
	if in.OwnerAccount != nil {
		if dn := strings.TrimSpace(in.OwnerAccount.DisplayName); dn != "" {
			owner = dn
		} else if em := strings.TrimSpace(in.OwnerAccount.Email); em != "" {
			owner = em
		}
	}
	if owner != "" {
		cosTreatDetailLine(c, p, "负责人", owner)
	}
	if lbl := strings.TrimSpace(cosHumanWorkbenchText(in.StatusLabel)); lbl != "" {
		cosTreatDetailLine(c, p, "流程状态", lbl)
	}
	if len(in.Steps) > 0 {
		ui.Text(c, "流程步骤").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
		for _, step := range in.Steps {
			mark := "·"
			if step.Key == in.CurrentStep {
				mark = "▶"
			}
			line := fmt.Sprintf("%s %s", mark, orDash(cosHumanWorkbenchText(step.Name)))
			if o := strings.TrimSpace(cosHumanWorkbenchText(step.Owner)); o != "" {
				line += "（" + o + "）"
			}
			if h := strings.TrimSpace(cosHumanWorkbenchText(step.Hint)); h != "" {
				line += " — " + h
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
	}
	if br := in.BreakInfo; br != nil {
		reason := orDash(cosHumanWorkbenchText(br.Reason))
		if strings.TrimSpace(br.Rule) != "" {
			reason = br.Rule + "：" + reason
		}
		cosTreatDetailLine(c, p, "卡点", reason)
	}
	if n := len(in.History); n > 0 {
		from := 0
		if n > 3 {
			from = n - 3
		}
		ui.Text(c, "最近动态").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
		for _, h := range in.History[from:] {
			ui.Text(c, fmt.Sprintf("%s %s", cosalertsTime(h.At), orDash(cosHumanWorkbenchText(h.Note)))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
	}
}

func (a *App) cosTreatDelegationDetail(c *ui.Context, p *theme.Palette, it cosWorkInboxItem, d *cosDelegationDetailResp) {
	if d == nil {
		ui.Text(c, "暂时没取到这件事的跟进详情；上面的状态与按钮仍来自真实待办。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		return
	}
	det := d.Delegation
	if goal := strings.TrimSpace(det.Goal); goal != "" && goal != strings.TrimSpace(it.Title) {
		cosTreatDetailLine(c, p, "目标", cosPlainText(det.Goal))
	}
	if strings.TrimSpace(det.SuccessCriteria) != "" {
		cosTreatDetailLine(c, p, "完成标准", cosPlainText(det.SuccessCriteria))
	}
	if strings.TrimSpace(det.WaitingReason) != "" {
		cosTreatDetailLine(c, p, "当前卡点", cosPlainText(det.WaitingReason))
	}
	if det.NudgeCount > 0 || det.MaxNudge > 0 {
		cosTreatDetailLine(c, p, "催办记录", fmt.Sprintf("已催 %d 次 / 上限 %d 次", det.NudgeCount, det.MaxNudge))
	}
	if det.EscalationLevel > 0 || strings.TrimSpace(det.EscalateTo) != "" {
		txt := fmt.Sprintf("第 %d 级", det.EscalationLevel)
		if s := strings.TrimSpace(det.EscalateTo); s != "" {
			txt += " → " + s
		}
		cosTreatDetailLine(c, p, "已升级到", txt)
	}
	if d.Receipt == nil {
		cosTreatDetailLine(c, p, "处理结果", "还没有交回处理结果（催办不代替结果）")
		if strings.TrimSpace(det.ReadbackNote) != "" {
			cosTreatDetailLine(c, p, "平台核对说明", cosPlainText(det.ReadbackNote))
		}
		return
	}
	rc := d.Receipt.Receipt
	if strings.TrimSpace(rc.FinalState) != "" {
		cosTreatDetailLine(c, p, "处理结果状态", cosPlainText(rc.FinalState))
	}
	if v, ok := rc.Result["conclusion"].(string); ok {
		cosTreatDetailLine(c, p, "处理结论", cosPlainText(v))
	}
	if sa := cosDelegationStrings(rc.Result["suggested_actions"]); sa != "" && sa != "—" {
		cosTreatDetailLine(c, p, "建议", cosPlainText(sa))
	}
	if strings.TrimSpace(det.ReadbackNote) != "" {
		cosTreatDetailLine(c, p, "平台核对说明", cosPlainText(det.ReadbackNote))
	}
}

func (a *App) cosTreatNoItem(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTreatmentState, wi *cosWorkInboxState) {
	if st.mention == nil {
		ui.Text(c, "处理对象缺失").FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
		return
	}
	if wi != nil && wi.fetching && wi.data == nil {
		ui.Text(c, "正在读取当前岗位待办，匹配这条消息…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		return
	}
	if wi != nil && wi.err != "" && wi.data == nil {
		ui.Text(c, "岗位待办读取失败："+wi.err).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
	}
	ui.Text(c, "这条消息没有匹配到当前岗位的可执行待办").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(2, 0, 0, 0)
	ui.Text(c, "不编造处理动作。可以按消息里的单号查订单，或去「全部任务」查看相关流程。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	nos := cosMentionOrderNumbers(st.mention.Text)
	if len(nos) > 12 {
		nos = nos[:12]
	}
	if len(nos) > 0 {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			for i, no := range nos {
				no := no
				if mgBtn(c.Key(s.key("treat-msg-order-"+itoa(i))), p, btnOpt{V: btnGhost, Sm: true, Label: "查订单 " + no}).Shrink(0).Clicked() {
					cosTreatClose()
					a.cosOpenOrderByNo(s, no)
				}
			}
		})
	}
	if mgBtn(c.Key(s.key("treat-msg-tasks")), p, btnOpt{V: btnGhost, Sm: true, Label: "去全部任务"}).Shrink(0).Margin(6, 0, 0, 0).Clicked() {
		cosTreatClose()
		a.cosEnterSection(s, cosSecBoard)
	}
}

func (a *App) cosTreatRelated(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTreatmentState) {
	if len(st.related) <= 1 {
		return
	}
	ui.Text(c, fmt.Sprintf("这条消息匹配到 %d 件待办，可切换：", len(st.related))).
		FontSize(textXs).TextColor(p.MutedForeground).Margin(10, 0, 0, 0)
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(5).Margin(4, 0, 0, 0).Children(func() {
		for _, it := range st.related {
			it := it
			label := cosTreatChipLabel(it)
			v := btnGhost
			if st.hasItem && it.ID == st.item.ID {
				v = btnOutline
			}
			if mgBtn(c.Key(s.key("treat-related-"+it.ID)), p, btnOpt{V: v, Sm: true, Label: label}).Shrink(0).Clicked() {
				a.cosTreatSelect(s, it)
			}
		}
	})
}

func cosTreatChipLabel(it cosWorkInboxItem) string {
	primary, _ := cosWIRowDisplay(it)
	label := strings.TrimSpace(primary)
	if label == "" {
		label = it.Title
	}
	if it.RuleID != "" && !strings.Contains(label, it.RuleID) {
		label = it.RuleID + " · " + label
	}
	if it.Kind == "delegation" && it.ObjectID != "" && !strings.Contains(label, it.ObjectID) {
		label += " #" + it.ObjectID
	}
	return label
}

func (a *App) cosTreatNext(c *ui.Context, s *cosPanel, p *theme.Palette, wi *cosWorkInboxState, st *cosTreatmentState) {
	if !st.hasItem {
		return
	}
	next, ok := cosTreatNextItem()
	if !ok {
		ui.Text(c, "当前没有下一件待办").FontSize(textXs).TextColor(p.MutedForeground).Margin(12, 0, 0, 0)
		return
	}
	primary, secondary := cosWIRowDisplay(next)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(12, 0, 0, 0).Children(func() {
		ui.Text(c, "下一件："+primary).FontSize(textXs).TextColor(p.MutedForeground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if mgBtn(c.Key(s.key("treat-next")), p, btnOpt{V: btnGhost, Sm: true, Label: "处理下一件"}).Shrink(0).Clicked() {
			a.cosTreatSelect(s, next)
		}
	})
	if secondary != "" {
		ui.Text(c, secondary).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
	}
}
