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

// ---- 视图 ----

// cosWorkbenchOrdersView 非无人车租户的订单新 View 模板（table + 右侧当前对象详情）。
func (a *App) cosWorkbenchOrdersView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	st := cosOCGetState()
	cosOCSyncTenant(st, s)
	// 阶段总览（旧订单监控）数据继续按原口径 ensure；失败不拦订单表。
	a.cosordersEnsure(s)
	lst := st.list
	if lst == nil {
		lst = &cosOrderListState{limit: 20}
		st.list = lst
	}
	tab := st.tab
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(cosWBOBg(p)).Children(func() {
		// 标题带：轻量一条，不叠旧大标题/旧 cosIAPageHead。
		ui.Row(c).FillWidth().Shrink(0).Padding(10, 14, 6, 14).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "订单").FontSize(textBody).FontWeight(700).TextColor(cosWBOInk(p)).Shrink(0)
			for _, tb := range []cosIATab{{cosOCTabCenter, "订单中心"}, {cosOCTabStage, "阶段总览"}} {
				tb := tb
				v := btnGhost
				if tab == tb.id {
					v = btnPrimary
				}
				if mgBtn(c.Key(s.key("wbo-tab-"+tb.id)), p, btnOpt{V: v, Sm: true, Label: tb.label}).Shrink(0).Clicked() {
					st.tab = tb.id
				}
			}
			ui.Text(c, "数据截至 "+orDash(cosWBOAsOf(st))).FontSize(textXs).TextColor(cosWBOMuted(p)).Shrink(0).MaxLines(1)
			ui.Text(c, cosWBOFilterSummary(lst)).FontSize(textXs).TextColor(cosWBOMuted(p)).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if mgBtn(c.Key(s.key("wbo-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
				a.cosOrderCenterRefresh(s, st)
			}
		})
		if tab == cosOCTabStage {
			// 旧「阶段总览」tab 原样保留（阶段分布/今日任务/数据边界/旧订单列表）。
			a.cosordersStageContent(c, s, p)
			return
		}
		if !st.listStarted {
			st.listStarted = true
			a.cosOrderListReload(s, lst)
		}
		a.cosOrderCenterAutoSelect(s, st)
		rows := append([]cosOrderRow(nil), lst.rows...)
		busy, loading := lst.busy, lst.loading
		errText := lst.err
		// 一句话摘要（真实 row/total）。
		ui.Text(c, cosWBOSummary(lst)).FontSize(textSm).FontWeight(600).TextColor(cosWBOInk(p)).
			Margin(2, 14, 0, 14).Wrap()
		// 建议 ≤3：轻量纯文本行，不做大色块/大卡片。
		sugs := cosWBOSuggestions(rows)
		ui.Column(c).FillWidth().Shrink(0).Padding(0, 14, 0, 14).Margin(4, 0, 0, 0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "建议先看").FontSize(textXs).FontWeight(600).TextColor(cosWBOMuted(p)).Shrink(0)
				ui.Text(c, fmt.Sprintf("最多 3 条 · 当前 %d 条", len(sugs))).FontSize(textXs).
					TextColor(cosWBOFaint(p)).Shrink(0)
			})
			if errText != "" && len(rows) == 0 {
				ui.Text(c, "数据读取失败，暂无建议（不编）。").FontSize(textXs).TextColor(cosWBOFaint(p)).Margin(2, 0, 0, 0)
				return
			}
			if len(sugs) == 0 {
				ui.Text(c, "当前没有命中规则的订单可给建议（不编）。").FontSize(textXs).
					TextColor(cosWBOFaint(p)).Margin(2, 0, 0, 0)
				return
			}
			for i := range sugs {
				sug := sugs[i]
				orderNo := strings.TrimSpace(sug.row.OrderNo)
				if orderNo == "" {
					orderNo = strings.TrimSpace(sug.row.ExternalID)
				}
				fg, _ := cosWBOTone(cosWBOHitTone(sug.severity))
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.Text(c, "●").FontSize(9).TextColor(fg).Shrink(0)
					ui.Text(c, strings.TrimSpace(sug.rule+" "+sug.title)).FontSize(textXs).FontWeight(600).
						TextColor(fg).Shrink(0).MaxLines(1).Ellipsis("…")
					ui.Text(c, orDash(orderNo)+" · "+orDash(sug.row.Customer)).FontSize(textXs).
						TextColor(cosWBOMuted(p)).Shrink(0).MaxLines(1).Ellipsis("…")
					ruleCount := sug.row.RuleCount
					if ruleCount < len(sug.row.RuleHits) {
						ruleCount = len(sug.row.RuleHits)
					}
					ui.Text(c, fmt.Sprintf("需处理 %d 项规则", ruleCount)).FontSize(textXs).
						TextColor(cosWBOFaint(p)).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					if strings.TrimSpace(sug.row.ExternalID) != "" {
						if mgBtn(c.Key(s.key("wbo-sug-"+itoa(i))), p, btnOpt{V: btnGhost, Sm: true, Label: "看这单"}).
							Shrink(0).Clicked() {
							a.cosOrderCenterSelect(s, st, sug.row.ExternalID)
						}
					}
				})
			}
		})
		// 工具栏：真实 q 搜索（沿用 500ms 防抖）+ 真实状态筛选 chips + 既有权限内入口。
		ui.Column(c).FillWidth().Shrink(0).Padding(4, 14, 0, 14).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				qPrev, qSeen := cosListTextPrev[&lst.q]
				qIn := ui.TextInput(c.Key(s.key("wbo-q")), &lst.q).Grow(1).MinWidth(180).
					Placeholder("搜索源单号 / 内部行号 / 客户 / 商品")
				if qSeen && qPrev != lst.q {
					cosListTextPrev[&lst.q] = lst.q
					a.cosOrderListKickDebounced(s, lst)
				} else if !qSeen {
					cosListTextPrev[&lst.q] = lst.q
				}
				if qIn.Submitted() {
					a.cosOrderListKickNow(s, lst)
				}
				if mgBtn(c.Key(s.key("wbo-search")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "搜索"}).
					Shrink(0).Clicked() {
					a.cosOrderListKickNow(s, lst)
				}
				if strings.TrimSpace(lst.q) != "" || strings.TrimSpace(lst.status) != "" ||
					strings.TrimSpace(lst.dateFrom) != "" || strings.TrimSpace(lst.dateTo) != "" {
					if mgBtn(c.Key(s.key("wbo-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清除"}).
						Shrink(0).Clicked() {
						lst.q, lst.status, lst.dateFrom, lst.dateTo = "", "", "", ""
						cosListSyncPrev(&lst.q)
						a.cosOrderListReload(s, lst)
					}
				}
				// 既有权限内入口：＋下单（自带 cosCanOperate 闸）/ 卸货确认（同样闸）。
				a.cosQuickOrderBtn(c, s, p)
				if s.client != nil && s.client.cosCanOperate() {
					a.cosUnloadEntryBtn(c, s, p, "wbo-unload-entry")
				}
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(4).Margin(4, 0, 0, 0).Children(func() {
				for idx, o := range cosFSStatusOptions {
					o := o
					v := btnOutlineSm
					if lst.status == o[0] {
						v = btnPrimary
					}
					if mgBtn(c.Key(s.key("wbo-status-"+itoa(idx))), p, btnOpt{V: v, Sm: true, Label: o[1]}).
						Shrink(0).Clicked() {
						if lst.status != o[0] {
							lst.status = o[0]
							a.cosOrderListKickNow(s, lst)
						}
					}
				}
			})
			if h := cosOrderQMultiHint(lst.q); h != "" {
				ui.Text(c, h).FontSize(textXs).TextColor(cosWBOFaint(p)).Margin(3, 0, 0, 0).Wrap()
			}
		})
		// 既有下单/卸货确认面板（open 才画，复用同一份状态）。
		a.cosQuickOrderPanel(c, s, p)
		a.cosUnloadPanel(c, s, p)
		// 内容：单张白底高密度表 + 右侧当前对象详情（320）。
		ui.Row(c).Grow(1).MinHeight(0).MinWidth(0).FillWidth().AlignItems(ui.Stretch).
			Padding(8, 14, 10, 14).Children(func() {
			ui.Row(c).Grow(1).MinHeight(0).MinWidth(0).FillWidth().AlignItems(ui.Stretch).Radius(10).
				Border(1, cosWBOLine(p)).Background(cosWBOCard(p)).Clip().Children(func() {
				a.cosWBOTablePane(c, s, p, st, lst, rows, errText, busy, loading)
				a.cosWBODetailPane(c, s, p, st, lst, st.selectedID)
			})
		})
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
					ui.Row(c).FillWidth().Shrink(0).Padding(4, 10, 4, 10).AlignItems(ui.Center).Gap(6).
						BorderWidth(0, 0, 1, 0).BorderColor(cosWBOLineSoft(p)).Children(func() {
						ui.Text(c, "单号").Width(140).FontSize(10.5).FontWeight(600).TextColor(cosWBOFaint(p)).MaxLines(1)
						ui.Text(c, "客户").Width(110).FontSize(10.5).FontWeight(600).TextColor(cosWBOFaint(p)).MaxLines(1)
						ui.Text(c, "状态").Width(74).FontSize(10.5).FontWeight(600).TextColor(cosWBOFaint(p)).MaxLines(1)
						ui.Text(c, "命中规则 / 异常").Grow(1).MinWidth(0).FontSize(10.5).FontWeight(600).
							TextColor(cosWBOFaint(p)).MaxLines(1)
						ui.Text(c, "业务日 · 账龄").Width(140).FontSize(10.5).FontWeight(600).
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

// cosWBOTableRow 一行订单：整行可点选中 -> 右侧详情。
func (a *App) cosWBOTableRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderCenterState, o cosOrderRow) {
	orderNo := strings.TrimSpace(o.OrderNo)
	if orderNo == "" {
		orderNo = orDash(o.ExternalID)
	}
	b := ui.ButtonBase(c.Key(s.key("wbo-row-"+o.ExternalID))).FillWidth().Shrink(0).
		Padding(5, 10).AlignItems(ui.Center).Label(orderNo)
	if st != nil && st.selectedID == o.ExternalID {
		b.Background(cosWBORowSel(p))
	} else if b.Hovered() {
		b.Background(cosWBORowHover(p))
	}
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orderNo).Width(140).FontSize(textXs).FontWeight(600).TextColor(cosWBOInk(p)).
				MaxLines(1).Ellipsis("…")
			ui.Text(c, orDash(o.Customer)).Width(110).FontSize(textXs).TextColor(cosWBOMuted(p)).
				MaxLines(1).Ellipsis("…")
			ui.Column(c).Width(74).AlignItems(ui.Start).Children(func() {
				cosWBOPill(c, cosFSLabel(o.FulfillmentStatus), cosWBOStatusTone(o.FulfillmentStatus))
			})
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
				if len(o.RuleHits) == 0 {
					ui.Text(c, "—").FontSize(textXs).TextColor(cosWBOFaint(p)).MaxLines(1)
					return
				}
				h := o.RuleHits[0]
				label := strings.TrimSpace(h.Rule + " " + h.Title)
				if label == "" {
					label = "—"
				}
				cosWBOPill(c, label, cosWBOHitTone(h.Severity))
				if len(o.RuleHits) > 1 {
					ui.Text(c, fmt.Sprintf("+%d", len(o.RuleHits)-1)).FontSize(10.5).
						TextColor(cosWBOFaint(p)).Shrink(0).MaxLines(1)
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
			ui.Text(c, meta).Width(140).FontSize(textXs).TextColor(cosWBOMuted(p)).MaxLines(1).Ellipsis("…")
		})
	})
	if b.Clicked() {
		a.cosOrderCenterSelect(s, st, o.ExternalID)
	}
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
