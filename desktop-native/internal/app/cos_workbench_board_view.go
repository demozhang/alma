package app

// 统一工作台 · 看板（P1 新 View 模板，2026-12-30 对照 Orca 原型重排）
//
// 原型基准：commitment-os/docs/plans/ops-redesign-20261230/prototypes/cos-view-system-overview.png
// 看板=标题带 → 一句话 → 建议 ≤3 → 11 环横向条列表（真实在单/超时/信号 + 状态条）→ 右侧当前环详情。
// 视觉基准：细边、轻底、少大卡片；不放四列卡片墙（创始人 12-30 截图验收「差得比较远」后按原型重排）。
//
// 数据仍来自既有真实来源（workbench-snapshot include=value_stream，后端算环/样本/建议口径）；
// 本文件只做 View 模板渲染：不新增写口、不造数、缺数据如实显示「未接入 / —」。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWBBoardSel 看板视图的界面状态：按租户隔离；点环选中；可展开该环完整问题单。
type cosWBBoardSelState struct {
	tenant    string
	ring      string
	allIssues bool
	detail    bool
	filter    string // "" 全部 / 红 / 黄 / 绿 / 未接入
}

var cosWBBoardSel cosWBBoardSelState

func cosValueRingTone(status string) (fg ui.Color, bg ui.Color) {
	switch status {
	case "红":
		return ui.Hex("#b42318"), ui.Hex("#fde8e6")
	case "黄":
		return ui.Hex("#9a6700"), ui.Hex("#fff4d6")
	case "绿":
		return ui.Hex("#1c7c4a"), ui.Hex("#e7f6ed")
	default:
		return ui.Hex("#777771"), ui.Hex("#efeee9")
	}
}

func cosValueRingConnectedText(r cosValueStreamRing) string {
	if !r.Connected {
		if m := strings.TrimSpace(r.Missing); m != "" {
			if strings.HasPrefix(m, "未接入") {
				return m
			}
			return "未接入 · " + m
		}
		return "未接入"
	}
	if r.Signal != nil {
		val := strings.TrimSpace(r.Signal.Display)
		if val == "" && r.Signal.Value != nil {
			val = fmt.Sprintf("%d", *r.Signal.Value)
		}
		if val == "" {
			val = "—"
		}
		return fmt.Sprintf("%s %s%s", orDash(r.Signal.Label), val, orDash(r.Signal.Unit))
	}
	inProg, overdue := 0, 0
	if r.Cells.InProgress != nil {
		inProg = *r.Cells.InProgress
	}
	if r.Cells.Overdue != nil {
		overdue = *r.Cells.Overdue
	}
	return fmt.Sprintf("在单 %d · 超时 %d", inProg, overdue)
}

func cosValueRingSLAText(r cosValueStreamRing) string {
	if r.SLA != nil && strings.TrimSpace(r.SLA.Label) != "" {
		return "SLA " + r.SLA.Label
	}
	return ""
}

func cosValueRingSampleText(r cosValueStreamRing) string {
	if len(r.Samples) == 0 {
		return ""
	}
	s := r.Samples[0]
	order := strings.TrimSpace(s.OrderNo)
	if order == "" {
		order = strings.TrimSpace(s.ExternalID)
	}
	if order == "" {
		return ""
	}
	if strings.TrimSpace(s.Customer) != "" {
		return order + " · " + s.Customer
	}
	return order
}

// cosWBRingMetric 环的条度量：优先非订单信号，其次在单数；未接入没有度量（none）。
// 条宽只做「环间相对量级」示意（width = value / 全环最大值），真实数字始终写在旁边；
// 缺数一律 none，不补 0 条。
func cosWBRingMetric(r cosValueStreamRing) (text string, value float64, has bool) {
	if !r.Connected {
		return cosValueRingConnectedText(r), 0, false
	}
	if r.Signal != nil {
		if r.Signal.Value != nil {
			return cosValueRingConnectedText(r), float64(*r.Signal.Value), true
		}
		return cosValueRingConnectedText(r), 0, false
	}
	if r.Cells.InProgress != nil {
		return cosValueRingConnectedText(r), float64(*r.Cells.InProgress), true
	}
	return "—", 0, false
}

func cosWBRingMaxMetric(rings []cosValueStreamRing) float64 {
	maxV := 0.0
	for i := range rings {
		_, v, has := cosWBRingMetric(rings[i])
		if has && v > maxV {
			maxV = v
		}
	}
	return maxV
}

// cosWorkbenchBoardView 看板（Orca RailPage 格式：标题带 + 下划线视图筛选 + 通栏列表；点环进入详情页）。
func (a *App) cosWorkbenchBoardView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	a.cosWorkbenchEnsureStream(s)
	st := cosWorkbenchGet()
	cur, _ := s.client.tenantInfo()
	if cosWBBoardSel.tenant != cur {
		cosWBBoardSel = cosWBBoardSelState{tenant: cur}
	}
	if st.err != "" && st.data == nil {
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
			cosOrcaHeader(c, s, p, "wbb", "看板", "", "", nil, nil, "", nil, func() {
				if !cosWBEmbeddedModule {
					if mgBtn(c.Key(s.key("wbb-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
						a.cosRefreshMain(s)
					}
				}
			})
			ui.Column(c).Padding(12, 24, 12, 24).Children(func() { cosErrLine(c, p, "看板读取失败："+st.err) })
		})
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	vs := st.data.ValueStream
	if vs == nil {
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
			cosOrcaHeader(c, s, p, "wbb", "看板", "数据截至 "+orDash(cosWBAsOfLabel(st)), "", nil, nil, "", nil, nil)
			ui.Text(c, "价值流看板加载中…").FontSize(textXs).TextColor(p.MutedForeground).Padding(6, 24, 6, 24)
		})
		return
	}
	if !vs.Available {
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
			cosOrcaHeader(c, s, p, "wbb", "看板", "数据截至 "+orDash(cosWBAsOfLabel(st)), "", nil, nil, "", nil, func() {
				if !cosWBEmbeddedModule {
					if mgBtn(c.Key(s.key("wbb-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
						a.cosRefreshMain(s)
					}
				}
			})
			cosOrcaNotice(c, p, "当前租户没有盛包 waylink 插件：11 环全部未接入（不造假数）。")
		})
		return
	}
	// 详情页：点环进入（同区域带返回）；不再列表+右侧详情并排。
	if cosWBBoardSel.detail {
		for i := range vs.Rings {
			if vs.Rings[i].Ring != cosWBBoardSel.ring {
				continue
			}
			a.cosWorkbenchBoardDetailPage(c, s, p, vs, vs.Rings[i], st)
			return
		}
		cosWBBoardSel.detail = false
	}
	// 列表页
	counts := map[string]int{"红": 0, "黄": 0, "绿": 0, "未接入": 0}
	for i := range vs.Rings {
		status := vs.Rings[i].Status
		if !vs.Rings[i].Connected {
			status = "未接入"
		}
		if _, ok := counts[status]; ok {
			counts[status]++
		}
	}
	meta := fmt.Sprintf("数据截至 %s · 红 %d · 黄 %d · 绿 %d · 未接入 %d",
		orDash(cosWBAsOfLabel(st)), counts["红"], counts["黄"], counts["绿"], counts["未接入"])
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
		cosOrcaHeader(c, s, p, "wbb", "看板", meta, "", nil, nil, "", nil, func() {
			if !cosWBEmbeddedModule {
				if mgBtn(c.Key(s.key("wbb-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					a.cosRefreshMain(s)
				}
			}
		})
		cosOrcaToolbar(c, p, func() {
			filters := []struct{ code, label string }{{"", "全部"}, {"红", "红"}, {"黄", "黄"}, {"绿", "绿"}, {"未接入", "未接入"}}
			for _, f := range filters {
				f := f
				label := fmt.Sprintf("%s %d", f.label, 0)
				if f.code == "" {
					label = fmt.Sprintf("全部 %d", len(vs.Rings))
				} else {
					label = fmt.Sprintf("%s %d", f.label, counts[f.code])
				}
				cosOrcaViewTab(c, s, p, "wbb-filter-"+f.code, label, cosWBBoardSel.filter == f.code, func() {
					cosWBBoardSel.filter = f.code
				})
			}
		}, nil)
		cosOrcaNotice(c, p, cosValueStreamHeadline(vs))
		cosOrcaListHead(c, p, func() {
			ui.Text(c, "环").Width(48).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
			ui.Text(c, "名称").Width(130).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
			ui.Text(c, "状态").Width(56).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
			ui.Text(c, "在单 / 信号").Grow(1).MinWidth(120).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
			ui.Text(c, "SLA").Width(100).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
			ui.Text(c, "样本单").Width(120).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
		})
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				shown := 0
				for i := range vs.Rings {
					r := vs.Rings[i]
					status := r.Status
					if !r.Connected {
						status = "未接入"
					}
					if cosWBBoardSel.filter != "" && status != cosWBBoardSel.filter {
						continue
					}
					shown++
					a.cosWorkbenchBoardRingRow(c, s, p, r)
				}
				if shown == 0 {
					ui.Column(c).Padding(16, 24, 16, 24).Children(func() {
						cosEmptyLine(c, p, "当前筛选下没有环")
					})
				}
			})
		})
	})
}

// cosWorkbenchBoardDetailPage 环详情页（Orca 详情页：标题带返回 + 通栏正文）。
func (a *App) cosWorkbenchBoardDetailPage(c *ui.Context, s *cosPanel, p *theme.Palette, vs *cosValueStream, sel cosValueStreamRing, st *cosWorkbenchState) {
	meta := sel.Status + " · " + cosValueRingConnectedText(sel)
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Background(p.Background).Children(func() {
		cosOrcaHeader(c, s, p, "wbb", sel.Ring+" "+sel.Name, meta, "← 看板", func() {
			cosWBBoardSel.detail = false
		}, nil, "", nil, func() {
			if !cosWBEmbeddedModule {
				if mgBtn(c.Key(s.key("wbb-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					a.cosRefreshMain(s)
				}
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12, 24, 24, 24).Children(func() {
				a.cosWorkbenchBoardDetailBody(c, s, p, sel, st)
			})
		})
	})
}

// cosWorkbenchBoardDetailBody 环详情内容（真实指标/规则/SLA/样本单/完整问题单；不含右侧栏宽度）。
func (a *App) cosWorkbenchBoardDetailBody(c *ui.Context, s *cosPanel, p *theme.Palette, sel cosValueStreamRing, st *cosWorkbenchState) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		cosOrcaPill(c, p, sel.Status, cosValueRingStatusTone(sel.Status))
		ui.Text(c, cosValueRingConnectedText(sel)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
	})
	meta := make([]string, 0, 2)
	if sl := cosValueRingSLAText(sel); sl != "" {
		meta = append(meta, sl)
	}
	if len(sel.Rules) > 0 {
		meta = append(meta, "规则 "+strings.Join(sel.Rules, " · "))
	}
	if len(meta) > 0 {
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
	}
	if sel.Connected && sel.Missing != "" {
		ui.Text(c, sel.Missing).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	}
	if len(sel.Rules) > 0 {
		rule := sel.Rules[0]
		if mgBtn(c.Key(s.key("wbb-ring-board-"+sel.Ring)), p, btnOpt{V: btnGhost, Sm: true, Label: "去流程看板"}).Shrink(0).Clicked() {
			a.cosboardOpenRule(s, rule)
		}
	}
	ui.Box(c).Height(1).FillWidth().Background(p.Border.Alpha(0.6)).Margin(10, 0, 8, 0)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "样本单").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		if sel.Connected {
			label := "看全部问题单"
			if cosWBBoardSel.allIssues {
				label = "收起 · 只看样本"
			}
			if mgBtn(c.Key(s.key("wbb-issues-toggle-"+sel.Ring)), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Clicked() {
				cosWBBoardSel.allIssues = !cosWBBoardSel.allIssues
				if cosWBBoardSel.allIssues && st.issues[sel.Ring] == nil && !st.issuesLoading[sel.Ring] && st.issuesErr[sel.Ring] == "" {
					a.cosValueStreamLoadIssues(s, sel.Ring)
				}
			}
		}
		ui.Row(c).Grow(1)
		if sel.Connected && !cosWBBoardSel.allIssues && len(sel.Samples) > 0 {
			ui.Text(c, fmt.Sprintf("%d 条样本", len(sel.Samples))).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
	})
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
		if sel.Connected && cosWBBoardSel.allIssues {
			is := st.issues[sel.Ring]
			if st.issuesErr[sel.Ring] != "" {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "问题单读取失败："+st.issuesErr[sel.Ring]).FontSize(textXs).
						TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(2).Ellipsis("…")
					if mgBtn(c.Key(s.key("wbb-issues-retry-"+sel.Ring)), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
						a.cosValueStreamLoadIssues(s, sel.Ring)
					}
				})
			} else if is == nil {
				ui.Text(c, "正在读取该环完整问题单…").FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 0, 6, 0)
			} else {
				ui.Text(c, fmt.Sprintf("共 %d 单 · 已显示 %d 单", is.Total, len(is.Items))).FontSize(textXs).
					TextColor(p.MutedForeground).Margin(0, 0, 5, 0)
				for ii := range is.Items {
					a.cosWBBoardSampleRow(c, s, p, is.Items[ii], "iss", ii)
				}
				if remain := is.Total - len(is.Items); remain > 0 {
					step := remain
					if step > 50 {
						step = 50
					}
					label := fmt.Sprintf("再看 %d 单", step)
					if st.issuesLoading[sel.Ring] {
						label = "加载中…"
					}
					if mgBtn(c.Key(s.key("wbb-issues-more-"+sel.Ring)), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Clicked() {
						a.cosValueStreamLoadIssues(s, sel.Ring)
					}
				}
			}
		} else if len(sel.Samples) == 0 {
			ui.Text(c, "这个环当前没有样本单（不编数据）").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		} else {
			for si := range sel.Samples {
				a.cosWBBoardSampleRow(c, s, p, sel.Samples[si], "smp", si)
			}
		}
		ui.Text(c, "只读汇总 · 处置回工作台卡片或订单详情。").FontSize(textXs).TextColor(p.MutedForeground).
			Margin(6, 0, 6, 0).Wrap()
	})
}

func cosWBRingExists(rings []cosValueStreamRing, ring string) bool {
	for i := range rings {
		if rings[i].Ring == ring {
			return true
		}
	}
	return false
}

// cosWBBoardDefaultRing 默认选中：第一个红/黄环；没有就第一个已接入环；再没有就第一环。
func cosWBBoardDefaultRing(rings []cosValueStreamRing) string {
	firstConnected := ""
	for i := range rings {
		if !rings[i].Connected {
			continue
		}
		if firstConnected == "" {
			firstConnected = rings[i].Ring
		}
		if rings[i].Status == "红" || rings[i].Status == "黄" {
			return rings[i].Ring
		}
	}
	if firstConnected != "" {
		return firstConnected
	}
	if len(rings) > 0 {
		return rings[0].Ring
	}
	return ""
}

// cosWorkbenchBoardRingRow 一条环行（Orca 通栏列表行）：整行可点进入环详情页。
func (a *App) cosWorkbenchBoardRingRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosValueStreamRing) {
	status := r.Status
	if !r.Connected {
		status = "未接入"
	}
	label := r.Ring + " " + r.Name
	b := cosOrcaRow(c, s.key("wbb-ring-"+r.Ring), p, false, label, func() {
		cur, _ := s.client.tenantInfo()
		cosWBBoardSel.tenant = cur
		cosWBBoardSel.ring = r.Ring
		cosWBBoardSel.detail = true
		cosWBBoardSel.allIssues = false
	})
	b.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, r.Ring).Width(48).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1)
			ui.Text(c, r.Name).Width(130).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
				MaxLines(1).Ellipsis("…")
			ui.Column(c).Width(56).AlignItems(ui.Start).Children(func() {
				cosOrcaPill(c, p, status, cosValueRingStatusTone(status))
			})
			ui.Text(c, cosValueRingConnectedText(r)).Grow(1).MinWidth(120).FontSize(cosTextTable).TextColor(p.Foreground).
				MaxLines(1).Ellipsis("…")
			sla := cosValueRingSLAText(r)
			if sla == "" {
				sla = "—"
			}
			ui.Text(c, sla).Width(100).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			sample := cosValueRingSampleText(r)
			if sample == "" {
				sample = "—"
			}
			ui.Text(c, sample).Width(120).FontSize(cosTextMeta).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
			ui.Text(c, "›").FontSize(textBody).TextColor(p.MutedForeground.Alpha(0.7)).Shrink(0)
		})
	})
}

// cosValueRingStatusTone 环状态 → 主题状态色（深色可读）。
func cosValueRingStatusTone(status string) string {
	switch status {
	case "红":
		return "red"
	case "黄":
		return "amber"
	case "绿":
		return "green"
	}
	return ""
}

// cosWBBoardSampleRow 右侧样本单行：单号/客户 + 最严规则/标题 + 看单/去处理。
func (a *App) cosWBBoardSampleRow(c *ui.Context, s *cosPanel, p *theme.Palette, sample cosValueStreamSample, kind string, idx int) {
	order := strings.TrimSpace(sample.OrderNo)
	if order == "" {
		order = strings.TrimSpace(sample.ExternalID)
	}
	rule, title, sev := "", "", ""
	for _, rr := range sample.Rules {
		if rule == "" || cosSevRank(rr.Severity) < cosSevRank(sev) {
			rule, title, sev = rr.Rule, rr.Title, rr.Severity
		}
	}
	_ = sev
	key := kind + "-" + strings.TrimSpace(sample.ExternalID) + "-" + itoa(idx)
	ui.Column(c).FillWidth().Padding(6, 7).Radius(7).Border(1, p.Border.Alpha(0.7)).
		Background(p.Card).Margin(0, 0, 6, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Text(c, orDash(order)).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if strings.TrimSpace(sample.Customer) != "" {
				ui.Text(c, sample.Customer).FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0).
					MaxLines(1).Ellipsis("…")
			}
		})
		if title != "" || rule != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(3, 0, 0, 0).Children(func() {
				if rule != "" {
					ui.Text(c, rule).FontSize(cosTextMeta).FontWeight(600).TextColor(p.MutedForeground).Shrink(0)
				}
				ui.Text(c, orDash(title)).FontSize(cosTextMeta).TextColor(p.Foreground).Grow(1).MinWidth(0).
					MaxLines(1).Ellipsis("…")
			})
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Margin(4, 0, 0, 0).Children(func() {
			ui.Row(c).Grow(1)
			if strings.TrimSpace(sample.ExternalID) != "" {
				if mgBtn(c.Key(s.key("wbb-"+key+"-order")), p, btnOpt{V: btnGhost, Sm: true, Label: "看单"}).Shrink(0).Clicked() {
					a.cosOpenOrderByNo(s, sample.ExternalID)
				}
			}
			if rule != "" {
				if mgBtn(c.Key(s.key("wbb-"+key+"-rule")), p, btnOpt{V: btnGhost, Sm: true, Label: "去处理"}).Shrink(0).Clicked() {
					a.cosboardOpenRule(s, rule)
				}
			}
		})
	})
}

func cosWBAsOfLabel(st *cosWorkbenchState) string {
	if st != nil && st.data != nil {
		if strings.TrimSpace(st.data.AsOfLabel) != "" {
			return st.data.AsOfLabel
		}
		if st.data.ValueStream != nil {
			return st.data.ValueStream.AsOfLabel
		}
	}
	return ""
}
