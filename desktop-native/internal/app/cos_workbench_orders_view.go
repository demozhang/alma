package app

// 统一工作台 · 订单（table 模板，2026-12-30）：
// 标题带（订单 / 订单中心·阶段总览 / 数据截至 / 真实筛选摘要）
// → 一句话摘要（来自真实 list/board state）
// → 建议 ≤3（只从真实 RuleHits 问题单得出，可点「看这单」定位）
// → 工具栏（真实 q 搜索 + 真实状态筛选 chips + 权限内的既有入口）
// → 高密度表（单号/客户/状态/命中规则/业务日账龄）+ 右侧当前对象详情（复用订单中心详情体）。
//
// 复用既有只读状态：cosOCSt（订单中心 state）与 cosOrderListState（服务端分页/搜索/防抖），
// 详情复用 cosOrderCenterDetailBody（生命周期、这单的任务、复制、既有入口，viewer 只读沿用）。
// 不新增写口、不造假数字；无人车租户仍走旧 cosordersContent（cos_sections.go 分支）。

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 暖白视觉 token（对齐 2026-12-30 原型；深色沿用主题 token）----

func cosWBOBg(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Background
	}
	return ui.Hex("#f3f2ee")
}

func cosWBOCard(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Card
	}
	return ui.Hex("#ffffff")
}

func cosWBOLine(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Border
	}
	return ui.Hex("#e7e5df")
}

func cosWBOLineSoft(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Border
	}
	return ui.Hex("#efeee9")
}

func cosWBOInk(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Foreground
	}
	return ui.Hex("#1c1c1a")
}

func cosWBOMuted(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.MutedForeground
	}
	return ui.Hex("#74746e")
}

func cosWBOFaint(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.MutedForeground
	}
	return ui.Hex("#a6a69f")
}

func cosWBORowSel(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Primary.Alpha(0.18)
	}
	return ui.Hex("#fff7ed")
}

func cosWBORowHover(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Muted.Alpha(0.5)
	}
	return ui.Hex("#faf9f6")
}

func cosWBOPaneBg(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Card
	}
	return ui.Hex("#fbfbf9")
}

func cosWBOTone(tone string) (fg, bg ui.Color) {
	switch tone {
	case "red":
		return ui.Hex("#b42318"), ui.Hex("#fde8e6")
	case "amber":
		return ui.Hex("#9a6700"), ui.Hex("#fff4d6")
	case "green":
		return ui.Hex("#1c7c4a"), ui.Hex("#e7f6ed")
	case "blue":
		return ui.Hex("#355ba5"), ui.Hex("#eef3ff")
	default:
		return ui.Hex("#74746e"), ui.Hex("#f2f1ed")
	}
}

func cosWBOPill(c *ui.Context, text, tone string) ui.Element {
	fg, bg := cosWBOTone(tone)
	return ui.Text(c, text).FontSize(10.5).FontWeight(600).TextColor(fg).Padding(1, 5).Radius(4).
		Background(bg).Shrink(0).MaxLines(1)
}

func cosWBOStatusTone(status string) string {
	switch status {
	case "SIGNED", "CLOSED_MIXED":
		return "green"
	case "CANCELLED", "TRANSFERRED", "REASSIGNED":
		return ""
	case "PENDING", "PENDING_PICK":
		return "amber"
	default:
		return "blue"
	}
}

func cosWBOHitTone(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "error":
		return "red"
	case "warn":
		return "amber"
	default:
		return ""
	}
}

// ---- 真实数据摘要（纯函数，测试靶）----

func cosWBOAsOf(st *cosOrderCenterState) string {
	if st != nil && st.list != nil {
		if v := strings.TrimSpace(st.list.generatedAt); v != "" {
			return cosalertsTime(v)
		}
	}
	if st == nil || st.tenant == "" || cosordersSt == nil || cosordersSt.board == nil {
		return ""
	}
	bd := cosordersSt.board
	if bd.TenantID != st.tenant {
		return ""
	}
	if v := strings.TrimSpace(bd.GeneratedAt); v != "" {
		return cosalertsTime(v)
	}
	return strings.TrimSpace(bd.BusinessDay)
}

// cosWBOFiltersActive 次要筛选里生效了几项（显示在「筛选 · N」上，收起时也一眼看见）。
func cosWBOFiltersActive(lst *cosOrderListState) int {
	if lst == nil {
		return 0
	}
	n := 0
	if strings.TrimSpace(lst.dateFrom) != "" {
		n++
	}
	if strings.TrimSpace(lst.dateTo) != "" {
		n++
	}
	if strings.TrimSpace(lst.customer) != "" {
		n++
	}
	if strings.TrimSpace(lst.goods) != "" {
		n++
	}
	if strings.TrimSpace(lst.ruleFilter) != "" {
		n++
	}
	if lst.onlyBlocked {
		n++
	}
	return n
}

func cosWBOFilterSummary(lst *cosOrderListState) string {
	if lst == nil {
		return "筛选：全部"
	}
	var parts []string
	if s := strings.TrimSpace(lst.status); s != "" {
		parts = append(parts, "状态 "+cosFSStatusLabel(s))
	}
	if q := strings.TrimSpace(lst.q); q != "" {
		parts = append(parts, "搜索 "+q)
	}
	if df := strings.TrimSpace(lst.dateFrom); df != "" {
		parts = append(parts, "起 "+df)
	}
	if dt := strings.TrimSpace(lst.dateTo); dt != "" {
		parts = append(parts, "止 "+dt)
	}
	if lst.onlyBlocked {
		parts = append(parts, "只看有规则命中")
	}
	if len(parts) == 0 {
		return "筛选：全部"
	}
	return "筛选：" + strings.Join(parts, " · ")
}

func cosWBOSummary(lst *cosOrderListState) string {
	if lst == nil {
		return "暂无订单数据。"
	}
	if lst.err != "" && len(lst.rows) == 0 {
		return "订单读取失败，暂无摘要。"
	}
	if (lst.loading || lst.busy) && len(lst.rows) == 0 {
		return "订单加载中…"
	}
	if len(lst.rows) == 0 {
		if strings.TrimSpace(lst.q) != "" || strings.TrimSpace(lst.status) != "" {
			return "当前筛选下没有订单。"
		}
		return "暂无订单。"
	}
	var orders []string
	counts := map[string]int{}
	hits := 0
	for _, o := range lst.rows {
		st := strings.TrimSpace(o.FulfillmentStatus)
		if _, ok := counts[st]; !ok {
			orders = append(orders, st)
		}
		counts[st]++
		if len(o.RuleHits) > 0 {
			hits++
		}
	}
	total := lst.filteredTotal
	if total < len(lst.rows) {
		total = lst.total
	}
	if total < len(lst.rows) {
		total = len(lst.rows)
	}
	head := fmt.Sprintf("本页 %d 单", len(lst.rows))
	if total > len(lst.rows) {
		head += fmt.Sprintf("（筛选后共 %d 单）", total)
	}
	var parts []string
	for i, st := range orders {
		if i >= 3 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d", cosFSLabel(st), counts[st]))
	}
	if len(parts) > 0 {
		head += "：" + strings.Join(parts, " · ")
	}
	if hits > 0 {
		head += fmt.Sprintf("；命中规则 %d 单", hits)
	} else {
		head += "；当前页没有命中规则"
	}
	return head + "。"
}

type cosWBOSuggestion struct {
	row      cosOrderRow
	rule     string
	title    string
	severity string
}

func cosWBOSeverityRank(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "error":
		return 0
	case "warn":
		return 1
	}
	return 2
}

// cosWBOSuggestions 只从真实 RuleHits（问题单）取建议，最多 3 条，按最严规则优先；
// 没有命中规则的行不硬凑。
func cosWBOSuggestions(rows []cosOrderRow) []cosWBOSuggestion {
	out := make([]cosWBOSuggestion, 0, 3)
	for _, o := range rows {
		if len(o.RuleHits) == 0 {
			continue
		}
		best := o.RuleHits[0]
		for _, h := range o.RuleHits[1:] {
			if cosWBOSeverityRank(h.Severity) < cosWBOSeverityRank(best.Severity) {
				best = h
			}
		}
		out = append(out, cosWBOSuggestion{row: o, rule: best.Rule, title: best.Title, severity: best.Severity})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return cosWBOSeverityRank(out[i].severity) < cosWBOSeverityRank(out[j].severity)
	})
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// ---- 视图（Orca 统一格式：标题带 + 工具栏 + 通栏列表；点行进入详情页，返回回列表） ----

func cosWBOTabs() []cosIATab {
	return []cosIATab{{cosOCTabCenter, "订单中心"}, {cosOCTabStage, "阶段总览"}}
}

func (a *App) cosWBORefresh(s *cosPanel, st *cosOrderCenterState) {
	a.cosOrderCenterRefresh(s, st)
}

func (a *App) cosWorkbenchOrdersView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	st := cosOCGetState()
	cosOCSyncTenant(st, s)
	cosWBOrcaSyncTenant(s)
	a.cosordersEnsure(s)
	lst := st.list
	if lst == nil {
		lst = &cosOrderListState{limit: 20}
		st.list = lst
	}
	tab := st.tab
	if tab != cosOCTabStage {
		tab = cosOCTabCenter
	}
	// 阶段总览：保留既有真实内容，只换成统一标题带。
	if tab == cosOCTabStage {
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
			cosOrcaHeader(c, s, p, "wbo", "订单", "数据截至 "+orDash(cosWBOAsOf(st)), "", nil, cosWBOTabs(), cosOCTabStage, func(id string) {
				st.tab = id
			}, func() {
				if !cosWBEmbeddedModule {
					if mgBtn(c.Key(s.key("wbo-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
						a.cosWBORefresh(s, st)
					}
				}
			})
			a.cosordersStageContent(c, s, p)
		})
		return
	}
	if !st.listStarted {
		st.listStarted = true
		a.cosOrderListReload(s, lst)
	}
	rows := append([]cosOrderRow(nil), lst.rows...)
	busy, loading := lst.busy, lst.loading
	errText := lst.err

	// 详情页：本视图列表里点行后进入；返回清 selectedID 回列表（不由别处残留 selectedID 自动进入）。
	if cosWBOrcaSt.ordersDetail && strings.TrimSpace(st.selectedID) != "" {
		title := "订单详情"
		meta := ""
		for _, o := range rows {
			if o.ExternalID != st.selectedID {
				continue
			}
			if v := strings.TrimSpace(o.OrderNo); v != "" {
				title = v
			} else {
				title = orDash(o.ExternalID)
			}
			if v := strings.TrimSpace(o.Customer); v != "" {
				meta += v
			}
			if stt := strings.TrimSpace(cosFSLabel(o.FulfillmentStatus)); stt != "" {
				if meta != "" {
					meta += " · "
				}
				meta += stt
			}
			break
		}
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
			cosOrcaHeader(c, s, p, "wbo", title, meta, "← 订单", func() {
				cosWBOrcaSt.ordersDetail = false
				st.selectedID = ""
			}, nil, "", nil, func() {
				if !cosWBEmbeddedModule {
					if mgBtn(c.Key(s.key("wbo-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
						a.cosWBORefresh(s, st)
					}
				}
			})
			ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(14, 24, 24, 24).Selectable().Children(func() {
					a.cosOrderCenterDetailBody(c, s, p, st, lst)
				})
			})
		})
		return
	}

	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
		cosOrcaHeader(c, s, p, "wbo", "订单", "数据截至 "+orDash(cosWBOAsOf(st)), "", nil, cosWBOTabs(), cosOCTabCenter, func(id string) {
			st.tab = id
		}, func() {
			if !cosWBEmbeddedModule {
				if mgBtn(c.Key(s.key("wbo-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					a.cosWBORefresh(s, st)
				}
			}
			a.cosQuickOrderBtn(c, s, p)
			if s.client != nil && s.client.cosCanOperate() {
				a.cosUnloadEntryBtn(c, s, p, "wbo-unload-entry")
			}
		})
		// 工具栏（Orca RailPageToolbar：左=状态下拉，右=搜索/筛选开关/清除）。
		// 状态选项 8 个，横排 tab 在 720–900 右栏里会被搜索框挤出可视区（2027-01-02 整改），
		// 改成带当前值的下拉；次要筛选收进「筛选」按钮，默认不铺整行输入框。
		cosOrcaToolbar(c, p, func() {
			curStatus := "全部状态"
			for _, o := range cosFSStatusOptions {
				if lst.status == o[0] {
					curStatus = o[1]
					break
				}
			}
			cosWBOrcaSelect(c, p, "状态："+curStatus, func(m *ui.Menu) {
				for _, o := range cosFSStatusOptions {
					o := o
					if m.Item(o[1]).Radio(lst.status == o[0]).Chosen() {
						if lst.status != o[0] {
							lst.status = o[0]
							a.cosOrderListKickNow(s, lst)
						}
					}
				}
			})
		}, func() {
			qPrev, qSeen := cosListTextPrev[&lst.q]
			qIn := ui.TextInput(c.Key(s.key("wbo-q")), &lst.q).Width(200).Height(28).Radius(6).
				Border(1, p.Input).Background(p.Background).Padding(0, 8).
				Placeholder("搜索单号 / 行号 / 客户 / 商品")
			if qSeen && qPrev != lst.q {
				cosListTextPrev[&lst.q] = lst.q
				a.cosOrderListKickDebounced(s, lst)
			} else if !qSeen {
				cosListTextPrev[&lst.q] = lst.q
			}
			if qIn.Submitted() {
				a.cosOrderListKickNow(s, lst)
			}
			if mgBtn(c.Key(s.key("wbo-search")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "搜索"}).Shrink(0).Clicked() {
				a.cosOrderListKickNow(s, lst)
			}
			fltLabel := "筛选"
			if n := cosWBOFiltersActive(lst); n > 0 {
				fltLabel = fmt.Sprintf("筛选 · %d", n)
			}
			if mgBtn(c.Key(s.key("wbo-filters")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: fltLabel}).Shrink(0).Clicked() {
				cosWBOrcaSt.ordersFiltersOpen = !cosWBOrcaSt.ordersFiltersOpen
			}
			if strings.TrimSpace(lst.q) != "" || strings.TrimSpace(lst.status) != "" ||
				strings.TrimSpace(lst.dateFrom) != "" || strings.TrimSpace(lst.dateTo) != "" ||
				strings.TrimSpace(lst.customer) != "" || strings.TrimSpace(lst.goods) != "" ||
				strings.TrimSpace(lst.ruleFilter) != "" || lst.onlyBlocked {
				if mgBtn(c.Key(s.key("wbo-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清除"}).Shrink(0).Clicked() {
					lst.q, lst.status, lst.dateFrom, lst.dateTo = "", "", "", ""
					lst.customer, lst.goods, lst.ruleFilter, lst.onlyBlocked = "", "", "", false
					cosListSyncPrev(&lst.q)
					cosListSyncPrev(&lst.dateFrom)
					cosListSyncPrev(&lst.dateTo)
					cosListSyncPrev(&lst.customer)
					cosListSyncPrev(&lst.goods)
					cosListSyncPrev(&lst.ruleFilter)
					a.cosOrderListReload(s, lst)
				}
			}
			if h := cosOrderQMultiHint(lst.q); h != "" {
				_ = h
			}
		})
		// 业务日范围 + 客户/商品/单条规则 + 只看有规则命中：都是后端 order-progress
		// 已支持的真参数（customer/goods 子串、rule 精确命中 rule_hits，不造假筛选）。
		// 默认收起，点工具栏「筛选」展开；展开后窄栏自动换行。
		if cosWBOrcaSt.ordersFiltersOpen {
			ui.Row(c).FillWidth().Shrink(0).Padding(6, 24, 6, 24).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
				dfPrev, dfSeen := cosListTextPrev[&lst.dateFrom]
				ui.Box(c).Width(96).Shrink(0).Children(func() {
					ui.TextInput(c.Key(s.key("wbo-df")), &lst.dateFrom).Height(28).Radius(6).
						Border(1, p.Input).Background(p.Background).Padding(0, 8).Placeholder("业务日 起").
						Label("业务日起")
				})
				if dfSeen && dfPrev != lst.dateFrom {
					cosListTextPrev[&lst.dateFrom] = lst.dateFrom
					if cosOrderDatesOK(lst) {
						a.cosOrderListKickNow(s, lst)
					}
				} else if !dfSeen {
					cosListTextPrev[&lst.dateFrom] = lst.dateFrom
				}
				ui.Text(c, "至").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				dtPrev, dtSeen := cosListTextPrev[&lst.dateTo]
				ui.Box(c).Width(96).Shrink(0).Children(func() {
					ui.TextInput(c.Key(s.key("wbo-dt")), &lst.dateTo).Height(28).Radius(6).
						Border(1, p.Input).Background(p.Background).Padding(0, 8).Placeholder("业务日 止").
						Label("业务日止")
				})
				if dtSeen && dtPrev != lst.dateTo {
					cosListTextPrev[&lst.dateTo] = lst.dateTo
					if cosOrderDatesOK(lst) {
						a.cosOrderListKickNow(s, lst)
					}
				} else if !dtSeen {
					cosListTextPrev[&lst.dateTo] = lst.dateTo
				}
				custPrev, custSeen := cosListTextPrev[&lst.customer]
				ui.Box(c).Width(96).Shrink(0).Children(func() {
					ui.TextInput(c.Key(s.key("wbo-customer")), &lst.customer).Height(28).Radius(6).
						Border(1, p.Input).Background(p.Background).Padding(0, 8).Placeholder("客户筛选").
						Label("客户筛选")
				})
				if custSeen && custPrev != lst.customer {
					cosListTextPrev[&lst.customer] = lst.customer
					a.cosOrderListKickDebounced(s, lst)
				} else if !custSeen {
					cosListTextPrev[&lst.customer] = lst.customer
				}
				goodsPrev, goodsSeen := cosListTextPrev[&lst.goods]
				ui.Box(c).Width(96).Shrink(0).Children(func() {
					ui.TextInput(c.Key(s.key("wbo-goods")), &lst.goods).Height(28).Radius(6).
						Border(1, p.Input).Background(p.Background).Padding(0, 8).Placeholder("商品筛选").
						Label("商品筛选")
				})
				if goodsSeen && goodsPrev != lst.goods {
					cosListTextPrev[&lst.goods] = lst.goods
					a.cosOrderListKickDebounced(s, lst)
				} else if !goodsSeen {
					cosListTextPrev[&lst.goods] = lst.goods
				}
				rulePrev, ruleSeen := cosListTextPrev[&lst.ruleFilter]
				ui.Box(c).Width(80).Shrink(0).Children(func() {
					ui.TextInput(c.Key(s.key("wbo-rule")), &lst.ruleFilter).Height(28).Radius(6).
						Border(1, p.Input).Background(p.Background).Padding(0, 8).Placeholder("规则 R4").
						Label("规则筛选")
				})
				if ruleSeen && rulePrev != lst.ruleFilter {
					cosListTextPrev[&lst.ruleFilter] = lst.ruleFilter
					a.cosOrderListKickDebounced(s, lst)
				} else if !ruleSeen {
					cosListTextPrev[&lst.ruleFilter] = lst.ruleFilter
				}
				cosOrcaChip(c, s, p, "wbo-only-blocked", "只看有规则命中", lst.onlyBlocked, func() {
					lst.onlyBlocked = !lst.onlyBlocked
					a.cosOrderListKickNow(s, lst)
				})
				if !cosOrderDatesOK(lst) {
					ui.Text(c, "日期格式 YYYY-MM-DD").FontSize(textXs).TextColor(p.Destructive).Shrink(0)
				}
				if h := cosOrderQMultiHint(lst.q); h != "" {
					ui.Text(c, h).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				}
			})
		}
		// 提示带：真实计数/加载/错误（不是总结横幅）。
		snap := *lst
		snap.rows, snap.err, snap.busy, snap.loading = rows, errText, busy, loading
		notice := cosOCListCountText(&snap)
		if errText != "" {
			notice = "订单读取失败：" + errText
		}
		cosOrcaNotice(c, p, notice)
		a.cosQuickOrderPanel(c, s, p)
		a.cosUnloadPanel(c, s, p)
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				switch {
				case errText != "" && len(rows) == 0:
					ui.Column(c).Padding(12, 24, 12, 24).Children(func() {
						cosErrLine(c, p, errText)
						if mgBtn(c.Key(s.key("wbo-list-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).
							Shrink(0).AlignSelf(ui.Start).Clicked() {
							a.cosOrderListReload(s, lst)
						}
					})
				case (loading || busy) && len(rows) == 0:
					cosLoadingLine(c, p)
				case len(rows) == 0:
					ui.Column(c).Padding(16, 24, 16, 24).Children(func() {
						ui.Text(c, "没有找到订单").FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
						ui.Text(c, "换个单号 / 客户 / 商品 / 状态试试").FontSize(textXs).
							TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					})
				default:
					cosOrcaListHead(c, p, func() {
						ui.Text(c, "单号").Width(132).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "客户").Width(64).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "商品").Width(64).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "状态").Width(50).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "命中规则 / 异常").Grow(1).MinWidth(0).FontSize(cosTextMeta).FontWeight(600).
							TextColor(p.MutedForeground).MaxLines(1)
						ui.Text(c, "业务日 · 账龄").Width(136).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					})
					for i := range rows {
						a.cosWBOTableRow(c, s, p, st, rows[i])
					}
				}
			})
		})
		a.cosOrderCenterPager(c, s, p, st, lst)
	})
}

// cosWBOTablePane 左侧高密度表（真实列：单号/客户/状态/命中规则/业务日账龄）。
func (a *App) cosWBOTablePane(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState,
	lst *cosOrderListState, rows []cosOrderRow, errText string, busy, loading bool) {
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(7, 10, 5, 10).AlignItems(ui.Center).Gap(6).Children(func() {
			snap := *lst
			snap.rows, snap.err, snap.busy, snap.loading = rows, errText, busy, loading
			ui.Text(c, cosOCListCountText(&snap)).FontSize(textXs).TextColor(cosWBOMuted(p)).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if busy {
				ui.Spinner(c).FontSize(textXs)
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				switch {
				case errText != "" && len(rows) == 0:
					ui.Column(c).Padding(10).Children(func() {
						cosErrLine(c, p, errText)
						if mgBtn(c.Key(s.key("wbo-list-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).
							Shrink(0).AlignSelf(ui.Start).Clicked() {
							a.cosOrderListReload(s, lst)
						}
					})
				case (loading || busy) && len(rows) == 0:
					cosLoadingLine(c, p)
				case len(rows) == 0:
					ui.Column(c).Padding(10).Children(func() {
						ui.Text(c, "没有找到订单").FontSize(textSm).FontWeight(600).TextColor(cosWBOInk(p))
						ui.Text(c, "换个单号 / 客户 / 商品 / 状态试试").FontSize(textXs).
							TextColor(cosWBOMuted(p)).Margin(2, 0, 0, 0).Wrap()
					})
				default:
					if errText != "" {
						ui.Column(c).Padding(4, 10, 4, 10).Children(func() {
							cosErrLine(c, p, errText)
							if mgBtn(c.Key(s.key("wbo-list-retry2")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).
								Shrink(0).AlignSelf(ui.Start).Clicked() {
								a.cosOrderListReload(s, lst)
							}
						})
					}
					ui.Row(c).FillWidth().Shrink(0).Height(cosTableHeadH()).Padding(4, 10, 4, 10).AlignItems(ui.Center).Gap(6).
						BorderWidth(0, 0, 1, 0).BorderColor(cosWBOLineSoft(p)).Children(func() {
						ui.Text(c, "单号").Width(140).FontSize(cosTextMeta).FontWeight(600).TextColor(cosWBOFaint(p)).MaxLines(1)
						ui.Text(c, "客户").Width(110).FontSize(cosTextMeta).FontWeight(600).TextColor(cosWBOFaint(p)).MaxLines(1)
						ui.Text(c, "状态").Width(74).FontSize(cosTextMeta).FontWeight(600).TextColor(cosWBOFaint(p)).MaxLines(1)
						ui.Text(c, "命中规则 / 异常").Grow(1).MinWidth(0).FontSize(cosTextMeta).FontWeight(600).
							TextColor(cosWBOFaint(p)).MaxLines(1)
						ui.Text(c, "业务日 · 账龄").Width(140).FontSize(cosTextMeta).FontWeight(600).
							TextColor(cosWBOFaint(p)).MaxLines(1)
					})
					for i := range rows {
						a.cosWBOTableRow(c, s, p, st, rows[i])
					}
				}
			})
		})
		// 服务端分页条沿用既有组件（上一页/下一页/区间）。
		a.cosOrderCenterPager(c, s, p, st, lst)
	})
}

// cosWBOTableRow 一行订单（Orca 通栏列表行）：整行可点进入详情页。
func (a *App) cosWBOTableRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, o cosOrderRow) {
	orderNo := strings.TrimSpace(o.OrderNo)
	if orderNo == "" {
		orderNo = orDash(o.ExternalID)
	}
	b := cosOrcaRow(c, s.key("wbo-row-"+o.ExternalID), p, cosWBOrcaSt.ordersDetail && st != nil && st.selectedID == o.ExternalID, orderNo, func() {
		cosWBOrcaSt.ordersDetail = true
		a.cosOrderCenterSelect(s, st, o.ExternalID)
	})
	b.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Children(func() {
		ui.Column(c).FillWidth().Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, orderNo).Width(132).FontSize(cosTextTable).FontWeight(600).TextColor(p.Foreground).
					MaxLines(1).Ellipsis("…")
				ui.Text(c, orDash(o.Customer)).Width(64).FontSize(cosTextTable).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…")
				ui.Text(c, orDash(o.Goods)).Width(64).FontSize(cosTextTable).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…")
				ui.Column(c).Width(50).AlignItems(ui.Start).Children(func() {
					cosOrcaPill(c, p, cosFSLabel(o.FulfillmentStatus), cosWBOStatusTone(o.FulfillmentStatus))
				})
				ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
					if len(o.RuleHits) == 0 {
						ui.Text(c, "—").FontSize(cosTextTable).TextColor(p.MutedForeground).MaxLines(1)
						return
					}
					h := o.RuleHits[0]
					label := strings.TrimSpace(h.Rule + " " + h.Title)
					if label == "" {
						label = "—"
					}
					cosOrcaPill(c, p, label, cosWBOHitTone(h.Severity))
					if len(o.RuleHits) > 1 {
						ui.Text(c, fmt.Sprintf("+%d", len(o.RuleHits)-1)).FontSize(10.5).
							TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					}
					if o.BlockerCount > 0 {
						ui.Text(c, fmt.Sprintf("阻断 %d", o.BlockerCount)).FontSize(10.5).
							TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					}
				})
				meta := "—"
				if bd := strings.TrimSpace(o.BusinessDate); bd != "" {
					meta = bd
					if o.AgeDays > 0 {
						meta += fmt.Sprintf(" · 账龄 %d 天", o.AgeDays)
					}
				} else if o.AgeDays > 0 {
					meta = fmt.Sprintf("账龄 %d 天", o.AgeDays)
				}
				ui.Text(c, meta).Width(136).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			})
			// 金额/数量：后端 order-progress 新增真列；缺失显示「未提供」，敏感字段掩码显示「已隐藏」。
			ui.Text(c, "金额 "+cosOrderAmountText(o)+" · 数量 "+cosOrderQuantityText(o)).
				FontSize(10.5).TextColor(cosWBOMuted(p)).MaxLines(1).Ellipsis("…")
		})
	})
}

// cosOrderAmountText 订单列表金额展示：整数分格式化；null 不补 0，区分「已隐藏」与「未提供」。
func cosOrderAmountText(o cosOrderRow) string {
	if o.AmountCents != nil {
		return cosMoneyCentsText(int(*o.AmountCents))
	}
	if o.AmountHidden {
		return "已隐藏"
	}
	return "未提供"
}

// cosOrderQuantityText 订单列表下单数量展示：缺失/掩码照实说明，不拿拣货/发货数量冒充。
func cosOrderQuantityText(o cosOrderRow) string {
	if o.Quantity != nil {
		if s := strings.TrimSpace(cosQuantityText(*o.Quantity)); s != "" {
			return s
		}
	}
	if o.QuantityHidden {
		return "已隐藏"
	}
	return "未提供"
}

// cosWBODetailPane 右侧当前对象详情（宽 320）：复用订单中心详情体（生命周期/任务/复制/既有入口）。
func (a *App) cosWBODetailPane(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState,
	lst *cosOrderListState, selectedID string) {
	ui.Column(c).Width(320).Shrink(0).MinHeight(0).FillHeight().
		BorderWidth(0, 0, 0, 1).BorderColor(cosWBOLine(p)).Background(cosWBOPaneBg(p)).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(8, 10, 4, 10).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "订单详情").FontSize(textXs).FontWeight(600).TextColor(cosWBOMuted(p)).Shrink(0)
			ui.Box(c).Grow(1)
			tag := "未选"
			if selectedID != "" {
				tag = "已选"
			}
			ui.Text(c, tag).FontSize(textXs).TextColor(cosWBOFaint(p)).Shrink(0)
		})
		if selectedID == "" {
			ui.Column(c).Padding(12).Children(func() {
				ui.Text(c, "从左侧选择一笔订单，查看这单的任务与生命周期。").
					FontSize(textXs).TextColor(cosWBOMuted(p)).Margin(4, 0, 0, 0).Wrap()
			})
			return
		}
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(10).Selectable().Children(func() {
				a.cosOrderCenterDetailBody(c, s, p, st, lst)
			})
		})
	})
}
