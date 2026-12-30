package app

// 统一工作台右栏 4 tab（待办 / 看板 / 订单 / 规则）+ 可开合（2026-12-30）。
//
// 口径：
//   - 只有非无人车（!cosTenantIsUnmanned）工作台启用；无人车仍走原「待办」右栏，不套 tab/收起。
//   - 默认 tab = 待办：原右栏（审批永不折、当前事项置顶、5 条+显示其余、等待中、今日完成）
//     渲染仍留在 cos_unified_workbench.go 原函数里，本文件只补右栏头部 tab 条与其余三个 tab。
//   - 看板：复用 cosWorkbenchEnsureStream / cosValueStreamHeadline / cosValueStreamSuggestions，
//     数据来自 GET workbench-snapshot?include=value_stream（真实快照，不造数）。
//   - 订单：复用订单中心包级状态 + 既有 loader cosOrderListReload（order-progress 只读接口）；
//     惰性触发，沿用 st.listStarted / 租户同步判重，不每帧重复请求。
//   - 规则：复用 cosrulesGetState / a.cosrulesFetch（GET alerts?object_type=order）；
//     只读摘要，不渲染启停/修改按钮。
//   - 右栏收起只影响展示；状态（tab / 收起）挂在 cosWBState，换租户由 cosWBSyncTenant 重置。
//   - 全部只读：除 tab/收起/跳转/重试读取外不新增任何写动作；viewer 同样只读。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosWBRightTabTodo   = "todo"
	cosWBRightTabBoard  = "board"
	cosWBRightTabOrders = "orders"
	cosWBRightTabRules  = "rules"

	cosWBRightRingLimit  = 6 // 红/黄环最多列 6 条，其余提示打开看板
	cosWBRightOrderLimit = 8 // 订单摘要最多 8 行
	cosWBRightRuleLimit  = 8 // 规则摘要最多 8 条
)

var cosWBRightTabDefs = []struct{ id, label string }{
	{cosWBRightTabTodo, "待办"},
	{cosWBRightTabBoard, "看板"},
	{cosWBRightTabOrders, "订单"},
	{cosWBRightTabRules, "规则"},
}

// cosWBRightTabOf 当前右栏 tab；未知/空值一律回默认「待办」。
func cosWBRightTabOf(wb *cosWBState) string {
	if wb != nil {
		switch wb.rightTab {
		case cosWBRightTabBoard, cosWBRightTabOrders, cosWBRightTabRules:
			return wb.rightTab
		}
	}
	return cosWBRightTabTodo
}

// cosWBRightCollapsed 右栏是否收起（仅非无人车生效；无人车安全退化=永远展开）。
func cosWBRightCollapsed(s *cosPanel, wb *cosWBState) bool {
	if wb == nil || cosTenantIsUnmanned(s) {
		return false
	}
	return wb.rightCollapsed
}

// cosWBRightHeader 右栏头部：无人车保留原「待办」标题；非无人车=紧凑 tab 条 + 收起。
func (a *App) cosWBRightHeader(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if cosTenantIsUnmanned(s) {
		ui.Row(c).FillWidth().Padding(6, 6, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "待办").FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
		})
		return
	}
	tab := cosWBRightTabOf(wb)
	ui.Row(c).FillWidth().Padding(4, 6, 4, 6).AlignItems(ui.Center).Gap(2).Children(func() {
		for _, td := range cosWBRightTabDefs {
			td := td
			on := tab == td.id
			b := ui.ButtonBase(c.Key(s.key("wb-rtab-"+td.id))).Shrink(0).Radius(999).
				Padding(2.5, 7).AlignItems(ui.Center).Label(td.label)
			if on {
				b.Background(p.Primary.Alpha(0.12))
			} else if b.Hovered() {
				b.Background(rowHover(p))
			}
			b.Children(func() {
				ink := p.MutedForeground
				if on {
					ink = p.Primary
				}
				w := ui.Text(c, td.label).FontSize(textXs).TextColor(ink).MaxLines(1)
				if on {
					w.FontWeight(600)
				}
			})
			if b.Clicked() && !on {
				wb.rightTab = td.id
			}
		}
		ui.Box(c).Grow(1).Basis(0).MinWidth(0)
		if mgBtn(c.Key(s.key("wb-rtab-collapse")), p, btnOpt{V: btnGhost, Sm: true, Label: "收起"}).Shrink(0).Clicked() {
			wb.rightCollapsed = true
		}
	})
}

// cosWBRightWidth 右栏宽度（Orca right-sidebar：默认 342，可拖 260..640；窗口窄时给中间留 320）。
func cosWBRightWidth(c *ui.Context, wb *cosWBState) float32 {
	w := float32(342)
	if wb != nil && wb.rightWidth > 0 {
		w = wb.rightWidth
	}
	if w < 220 {
		w = 220
	}
	maxW := float32(640)
	if c != nil {
		if winW, _ := c.Size(); winW > 0 {
			// 窗口宽 - 非右栏最小保留（Orca 常量 320）- 左 rail+岗位侧栏占位。
			m := winW - 320 - 360
			if m < 220 {
				m = 220
			}
			if m < maxW {
				maxW = m
			}
		}
	}
	if w > maxW {
		w = maxW
	}
	return w
}

// cosWBRightResizeHandle 右栏左缘拖动调宽（同 Orca RightSidebarResizeHandle：min 220、左拖变宽、双击复位）。
// 松开时把宽度写回 settings.ui.cosWorkbenchRightWidth（同原生侧栏 sbSaveWidth 持久化）。
func (a *App) cosWBRightResizeHandle(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState) {
	if wb == nil {
		return
	}
	h := ui.Box(c.Key(s.key("wb-right-resize"))).Absolute().Left(0).Top(0).Bottom(0).Width(4).Cursor(ui.CursorResizeColumn)
	if wb.rightResizing {
		h.Background(p.Primary.Alpha(0.5))
	}
	if dx, _, ok := h.Dragged(); ok {
		if !wb.rightResizing {
			wb.rightResizing = true
			wb.rightDragFrom = cosWBRightWidth(c, wb)
			wb.rightDragMoved = 0
		}
		wb.rightDragMoved -= dx // 左拖（dx<0）变宽，同 Orca：Left widens。
		wb.rightWidth = wb.rightDragFrom + wb.rightDragMoved
		if wb.rightWidth < 220 {
			wb.rightWidth = 220
		}
		wb.rightWidth = cosWBRightWidth(c, wb)
	} else if wb.rightResizing {
		wb.rightResizing = false
		if wb.rightWidth != wb.rightDragFrom {
			cosWBSaveRightWidthUI(a, wb)
		}
	}
	if h.DoubleClicked() {
		wb.rightWidth = 342
		cosWBSaveRightWidthUI(a, wb)
	}
}

// cosWBSaveRightWidthUI 持久化右栏宽度到 settings.ui（应用级 UI 状态；不随会话/租户丢失）。
func cosWBSaveRightWidthUI(a *App, wb *cosWBState) {
	if a == nil || wb == nil {
		return
	}
	if a.settingsTree == nil && a.launchTree == nil {
		return // 单元测试/未加载设置时不写
	}
	w := wb.rightWidth
	if w < 220 {
		w = 220
	}
	if w > 640 {
		w = 640
	}
	a.sbSaveUI(map[string]any{"cosWorkbenchRightWidth": float64(w)})
}

// cosWBLoadRightWidthFromUI 应用设置加载/广播时恢复右栏宽度（Orca：面板宽度是窗口级持久状态）。
func cosWBLoadRightWidthFromUI(tree map[string]any) {
	u, _ := tree["ui"].(map[string]any)
	if u == nil {
		return
	}
	v, ok := u["cosWorkbenchRightWidth"].(float64)
	if !ok {
		return
	}
	w := float32(v)
	if w < 220 {
		w = 220
	}
	if w > 640 {
		w = 640
	}
	wb := cosWBGet()
	if !wb.rightResizing {
		wb.rightWidth = w
	}
}

// cosWBRightTabsPanel 非待办 tab 的右栏外框（与待办右栏同宽同分隔线）。
func (a *App) cosWBRightTabsPanel(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, tab string) {
	ui.Column(c).Width(cosWBRightWidth(c, wb)).Shrink(0).FillHeight().Padding(0, 10, 8, 10).
		BorderWidth(0, 0, 0, 1).BorderColor(p.Border.Alpha(0.7)).Children(func() {
		a.cosWBRightHeader(c, s, p, wb)
		switch tab {
		case cosWBRightTabBoard:
			a.cosWBRightBoardTab(c, s, p)
		case cosWBRightTabOrders:
			a.cosWBRightOrdersTab(c, s, p)
		case cosWBRightTabRules:
			a.cosWBRightRulesTab(c, s, p)
		}
		// 最后画：覆盖在右栏左缘之上，保证能抓到拖动（同原生侧栏 sbResizeHandle）。
		a.cosWBRightResizeHandle(c, s, p, wb)
	})
}

// cosWBRightBoardTab 看板 tab：真实 value stream 摘要（只读）。
func (a *App) cosWBRightBoardTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosWorkbenchEnsureStream(s)
	st := cosWorkbenchGet()
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 6, 2, 6).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "价值流看板").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if mgBtn(c.Key(s.key("wb-rt-board-open")), p, btnOpt{V: btnGhost, Sm: true, Label: "打开看板"}).Shrink(0).Clicked() {
			a.cosEnterSection(s, cosSecBrief)
		}
	})
	var vs *cosValueStream
	if st.data != nil {
		vs = st.data.ValueStream
	}
	if st.err != "" && (st.data == nil || vs == nil) {
		cosErrLine(c, p, "看板读取失败："+st.err)
		return
	}
	if st.loading && vs == nil {
		ui.Text(c, "看板加载中…").FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 6, 4, 6)
		return
	}
	if vs == nil {
		ui.Text(c, "价值流看板暂无数据（快照未返回 value_stream，不补 0）。").
			FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 6, 4, 6).Wrap()
		return
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, 6, 8, 6).Children(func() {
			asOf := strings.TrimSpace(vs.AsOfLabel)
			if asOf == "" && st.data != nil {
				asOf = strings.TrimSpace(st.data.AsOfLabel)
			}
			ui.Text(c, "数据截至 "+orDash(asOf)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			if !vs.Available {
				ui.Text(c, "当前租户没有盛包 waylink 插件：11 环全部未接入（不造假数）。").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
				return
			}
			counts := fmt.Sprintf("红 %d · 黄 %d · 绿 %d · 未接入 %d",
				vs.Summary.Red, vs.Summary.Yellow, vs.Summary.Green, vs.Summary.Unavailable)
			if vs.Summary.SignalOnly > 0 {
				counts += fmt.Sprintf(" · 仅信号 %d", vs.Summary.SignalOnly)
			}
			ui.Text(c, counts).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, cosValueStreamHeadline(vs)).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
			// 建议条 ≤3：只用后端口径（红/黄环样本、同单最严）；空就不编。
			sugs := cosValueStreamSuggestions(vs)
			ui.Text(c, fmt.Sprintf("建议先看（最多 3 条 · 当前 %d 条）", len(sugs))).
				FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 0, 0)
			if len(sugs) == 0 {
				ui.Text(c, "当前没有红/黄环可给建议（不编）。").FontSize(textXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			} else {
				for i := range sugs {
					g := sugs[i]
					order := strings.TrimSpace(g.OrderNo)
					if order == "" {
						order = strings.TrimSpace(g.ExternalID)
					}
					tone := "黄"
					if cosSevRank(g.Severity) == 0 {
						tone = "红"
					}
					fg, _ := cosOrcaTone(p, tone)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(4, 0, 0, 0).Children(func() {
						ui.Text(c, orDash(g.Rule)).FontSize(textXs).FontWeight(600).TextColor(fg).Shrink(0)
						ui.Text(c, fmt.Sprintf("%s · %s", orDash(order), orDash(g.Title))).FontSize(textXs).
							TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
						if strings.TrimSpace(g.ExternalID) != "" {
							if mgBtn(c.Key(s.key("wb-rt-board-order-"+itoa(i))), p, btnOpt{V: btnGhost, Sm: true, Label: "看单"}).Shrink(0).Clicked() {
								a.cosOpenOrderByNo(s, g.ExternalID)
							}
						}
					})
				}
			}
			// 红/黄环列表：环号+名+状态+样本单号；未接入/绿环不进此列表。
			rings := make([]cosValueStreamRing, 0, len(vs.Rings))
			for _, r := range vs.Rings {
				if r.Connected && (r.Status == "红" || r.Status == "黄") {
					rings = append(rings, r)
				}
			}
			ui.Text(c, fmt.Sprintf("红/黄环（%d）", len(rings))).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Margin(8, 0, 0, 0)
			if len(rings) == 0 {
				ui.Text(c, "当前没有红/黄环（未接入环不参与判断）。").FontSize(textXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				return
			}
			shownRings := rings
			if len(shownRings) > cosWBRightRingLimit {
				shownRings = shownRings[:cosWBRightRingLimit]
			}
			for i := range shownRings {
				r := shownRings[i]
				ui.Column(c).FillWidth().Shrink(0).Margin(3, 0, 0, 0).Padding(4, 6).Radius(6).
					Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						ui.Text(c, r.Ring+" "+r.Name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
							Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						fg, bg := cosOrcaTone(p, cosValueRingStatusTone(r.Status))
						ui.Text(c, r.Status).FontSize(textXs).FontWeight(600).TextColor(fg).
							Padding(1, 5).Radius(4).Background(bg).Shrink(0)
					})
					sampleLine := "样本单：暂无样本单（不编）"
					if len(r.Samples) > 0 {
						smp := r.Samples[0]
						no := strings.TrimSpace(smp.OrderNo)
						if no == "" {
							no = strings.TrimSpace(smp.ExternalID)
						}
						sampleLine = "样本单：" + orDash(no)
						if cst := strings.TrimSpace(smp.Customer); cst != "" {
							sampleLine += " · " + cst
						}
					}
					ui.Text(c, sampleLine).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
				})
			}
			if len(rings) > len(shownRings) {
				ui.Text(c, fmt.Sprintf("另有 %d 个红/黄环未展开，点「打开看板」查看全部。", len(rings)-len(shownRings))).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		})
	})
}

// cosWBRightOrdersTab 订单 tab：订单中心状态真实摘要（只读），惰性触发既有列表 loader。
func (a *App) cosWBRightOrdersTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOCGetState()
	cosOCSyncTenant(st, s)
	lst := st.list
	if lst == nil {
		lst = &cosOrderListState{limit: 20}
		st.list = lst
	}
	// 进入订单 tab 惰性触发既有 loader：listStarted 由订单中心共用，换租户重置；
	// 渲染每帧再次进来时不再重复请求（沿用 loading/tenant 判重）。
	if !st.listStarted {
		st.listStarted = true
		a.cosOrderListReload(s, lst)
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 6, 2, 6).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "订单摘要").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if mgBtn(c.Key(s.key("wb-rt-orders-open")), p, btnOpt{V: btnGhost, Sm: true, Label: "打开订单"}).Shrink(0).Clicked() {
			a.cosEnterSection(s, cosSecOrders)
		}
	})
	if lst.err != "" && len(lst.rows) == 0 {
		cosErrLine(c, p, "订单读取失败："+lst.err)
		if mgBtn(c.Key(s.key("wb-rt-orders-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
			a.cosOrderListReload(s, lst)
		}
		return
	}
	if (lst.loading || lst.busy) && len(lst.rows) == 0 {
		ui.Text(c, "订单加载中…").FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 6, 4, 6)
		return
	}
	if len(lst.rows) == 0 {
		ui.Text(c, "没有找到订单").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Padding(4, 6, 0, 6)
		ui.Text(c, "当前筛选下无结果；可点「打开订单」调整筛选（不补数）。").
			FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 6, 4, 6).Wrap()
		return
	}
	head := cosOCListCountText(lst)
	if lst.busy {
		head += " · 更新中…"
	}
	ui.Text(c, head).FontSize(textXs).TextColor(p.MutedForeground).Padding(2, 6, 3, 6).Wrap()
	shown := lst.rows
	if len(shown) > cosWBRightOrderLimit {
		shown = shown[:cosWBRightOrderLimit]
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, 6, 8, 6).Children(func() {
			for i := range shown {
				o := shown[i]
				title := strings.TrimSpace(o.OrderNo)
				if title == "" {
					title = orDash(o.ExternalID)
				}
				keyID := strings.TrimSpace(o.ExternalID)
				if keyID == "" {
					keyID = itoa(i)
				}
				b := ui.ButtonBase(c.Key(s.key("wb-rt-order-"+keyID))).FillWidth().Shrink(0).
					Radius(7).Padding(5, 6).AlignItems(ui.Start).Label(title)
				if st.selectedID == o.ExternalID && o.ExternalID != "" {
					b.Background(p.SidebarAccent)
				} else if b.Hovered() {
					b.Background(rowHover(p))
				}
				b.Children(func() {
					ui.Column(c).FillWidth().MinWidth(0).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
							ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
								Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
							g2Badge(c, cosFSLabel(o.FulfillmentStatus), cosFSInk(p, o.FulfillmentStatus), ui.Color{}, p.Border)
						})
						meta := "客户 " + orDash(o.Customer) + " · 业务日 " + orDash(o.BusinessDate)
						if o.AgeDays > 0 {
							meta += fmt.Sprintf(" · 账龄 %d 天", o.AgeDays)
						}
						if len(o.RuleHits) > 0 {
							meta += " · " + o.RuleHits[0].Rule
							if len(o.RuleHits) > 1 {
								meta += fmt.Sprintf(" +%d", len(o.RuleHits)-1)
							}
						}
						ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
					})
				})
				if b.Clicked() {
					if strings.TrimSpace(o.ExternalID) != "" {
						st.tab = cosOCTabCenter
						a.cosOrderCenterSelect(s, st, o.ExternalID)
					}
					a.cosEnterSection(s, cosSecOrders)
				}
			}
			if len(lst.rows) > len(shown) {
				ui.Text(c, fmt.Sprintf("其余 %d 单未显示（最多显示 %d 行），点「打开订单」查看全部。",
					len(lst.rows)-len(shown), cosWBRightOrderLimit)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		})
	})
}

// cosWBRightRulesTab 规则 tab：业务规则只读摘要（不渲染启停/修改按钮）。
func (a *App) cosWBRightRulesTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosrulesGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosrulesFetch(s)
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 6, 2, 6).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "业务规则").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if mgBtn(c.Key(s.key("wb-rt-rules-open")), p, btnOpt{V: btnGhost, Sm: true, Label: "打开规则"}).Shrink(0).Clicked() {
			// 统一壳内：进「资料 · 规则口径」只读页，不跳回旧业务规则页（旧壳）。
			a.cosEnterSection(s, cosSecWorkspaceFiles)
			cosIAGetState().docsTab = "rules" // enter 后再设（enter 会重置 docsTab=files）
		}
	})
	if st.tenant == cur && st.err != "" {
		if cosHumanTenantUnavailable(st.err) {
			ui.Text(c, cosHumanTenantUnavailableNotice("业务规则")).FontSize(textXs).
				TextColor(p.MutedForeground).Padding(4, 6, 4, 6).Wrap()
			return
		}
		cosErrLine(c, p, st.err)
		if mgBtn(c.Key(s.key("wb-rt-rules-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
			a.cosrulesFetch(s)
		}
		return
	}
	if st.data == nil || st.tenant != cur {
		if st.loading || st.fetching {
			ui.Text(c, "规则加载中…").FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 6, 4, 6)
		} else {
			ui.Text(c, "规则暂无数据（不补数）。").FontSize(textXs).TextColor(p.MutedForeground).
				Padding(4, 6, 4, 6).Wrap()
		}
		return
	}
	br := st.data
	meta := fmt.Sprintf("业务规则 %d 条", len(br.Rules))
	if bd := strings.TrimSpace(br.BusinessDay); bd != "" {
		meta += " · 业务日 " + bd
	}
	if v := strings.TrimSpace(br.Version); v != "" {
		meta += " · v" + v
	}
	ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Padding(2, 6, 3, 6).Wrap()
	if len(br.Rules) == 0 {
		ui.Text(c, "当前没有可展示的业务规则（接口未返回规则定义）。").FontSize(textXs).
			TextColor(p.MutedForeground).Padding(4, 6, 4, 6).Wrap()
		return
	}
	shown := br.Rules
	if len(shown) > cosWBRightRuleLimit {
		shown = shown[:cosWBRightRuleLimit]
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, 6, 8, 6).Children(func() {
			for i := range shown {
				r := shown[i]
				ui.Column(c).FillWidth().Shrink(0).Padding(5, 6).Radius(7).Margin(0, 0, 4, 0).
					Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						ui.Text(c, orDash(r.ID)).FontSize(textXs).FontWeight(600).TextColor(p.Primary).Shrink(0)
						ui.Text(c, orDash(r.Title)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
							Grow(1).MinWidth(0).MaxLines(2).Wrap()
					})
					parts := make([]string, 0, 2)
					if owner := cosRuleOwnerText(r); owner != "" {
						parts = append(parts, "负责人 "+owner)
					}
					if th := cosRuleThresholdText(r); th != "" {
						parts = append(parts, "阈值 "+th)
					}
					if len(parts) > 0 {
						ui.Text(c, strings.Join(parts, " · ")).FontSize(textXs).
							TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					}
				})
			}
			if len(br.Rules) > len(shown) {
				ui.Text(c, fmt.Sprintf("其余 %d 条未显示（最多显示 %d 条），点「打开规则」查看全部。",
					len(br.Rules)-len(shown), cosWBRightRuleLimit)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		})
	})
}
