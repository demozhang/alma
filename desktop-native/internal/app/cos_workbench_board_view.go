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
var cosWBBoardSel struct {
	tenant    string
	ring      string
	allIssues bool
}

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

// cosWorkbenchBoardView 看板新模板：轻量标题带 + 一句话 + 建议 ≤3 + 11 环条列表 + 右侧当前环详情。
func (a *App) cosWorkbenchBoardView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	a.cosWorkbenchEnsureStream(s)
	st := cosWorkbenchGet()
	if st.err != "" && st.data == nil {
		ui.Column(c).Padding(12).Children(func() {
			cosErrLine(c, p, "看板读取失败："+st.err)
		})
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	vs := st.data.ValueStream
	cur, _ := s.client.tenantInfo()
	if cosWBBoardSel.tenant != cur {
		cosWBBoardSel.tenant, cosWBBoardSel.ring, cosWBBoardSel.allIssues = cur, "", false
	}
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(10, 14, 8, 14).Children(func() {
		// 标题带：一条，轻量；不叠旧「总览」大段说明。
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "看板").FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "数据截至 "+orDash(cosWBAsOfLabel(st))).FontSize(textXs).TextColor(p.MutedForeground)
			if vs != nil && vs.Available {
				ui.Row(c).Grow(1).MinWidth(0)
				ui.Text(c, fmt.Sprintf("红 %d · 黄 %d · 绿 %d · 未接入 %d",
					vs.Summary.Red, vs.Summary.Yellow, vs.Summary.Green, vs.Summary.Unavailable)).
					FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
		})
		if vs == nil {
			ui.Text(c, "价值流看板加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(10, 0, 0, 0)
			return
		}
		if !vs.Available {
			ui.Text(c, "当前租户没有盛包 waylink 插件：11 环全部未接入（不造假数）。").
				FontSize(textSm).TextColor(p.MutedForeground).Margin(10, 0, 0, 0).Wrap()
			return
		}
		// 一句话：真实 headline（缺源/口径在后端已标注）；轻底气泡，不抢列表。
		ui.Column(c).FillWidth().Shrink(0).Margin(7, 0, 0, 0).Padding(7, 9).Radius(8).
			Background(p.Muted.Alpha(0.32)).Children(func() {
			ui.Text(c, "一句话："+cosValueStreamHeadline(vs)).FontSize(textSm).LineHeight(lhSm).
				TextColor(p.Foreground).Wrap()
		})
		// 建议 ≤3：只用后端真实建议（红/黄环样本，同单最严）。
		sugs := cosValueStreamSuggestions(vs)
		ui.Column(c).FillWidth().Shrink(0).Margin(6, 0, 0, 0).Padding(6, 9).Radius(8).
			Border(1, p.Border.Alpha(0.75)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "建议先看").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
				ui.Text(c, fmt.Sprintf("最多 3 条 · 当前 %d 条", len(sugs))).FontSize(textXs).TextColor(p.MutedForeground)
			})
			if len(sugs) == 0 {
				ui.Text(c, "当前没有红/黄环可给建议（不编）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
				return
			}
			for i := range sugs {
				g := sugs[i]
				order := strings.TrimSpace(g.OrderNo)
				if order == "" {
					order = strings.TrimSpace(g.ExternalID)
				}
				sevTone := "黄"
				if cosSevRank(g.Severity) == 0 {
					sevTone = "红"
				}
				fg, _ := cosValueRingTone(sevTone)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
					ui.Text(c, "●").FontSize(8).TextColor(fg).Shrink(0)
					ui.Text(c, g.Rule).FontSize(textXs).TextColor(fg).FontWeight(600).Shrink(0)
					ui.Text(c, fmt.Sprintf("%s · %s", orDash(order), orDash(g.Customer))).FontSize(textXs).
						TextColor(p.MutedForeground).Shrink(0)
					ui.Text(c, orDash(g.Title)).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).
						MaxLines(1).Ellipsis("…")
					if g.ExternalID != "" {
						if mgBtn(c.Key(s.key("wbb-sug-order-"+itoa(i))), p, btnOpt{V: btnGhost, Sm: true, Label: "看单"}).Shrink(0).Clicked() {
							a.cosOpenOrderByNo(s, g.ExternalID)
						}
					}
					if g.Rule != "" {
						if mgBtn(c.Key(s.key("wbb-sug-go-"+itoa(i))), p, btnOpt{V: btnGhost, Sm: true, Label: "去流程看板"}).Shrink(0).Clicked() {
							a.cosboardOpenRule(s, g.Rule)
						}
					}
				})
			}
		})
		// 11 环 + 右侧当前环详情：同一行，左列表可滚动。
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Margin(9, 0, 4, 0).Children(func() {
			ui.Text(c, "价值流 · 11 环").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1)
			ui.Text(c, "按价值流顺序 · 点环看样本单").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		selRing := cosWBBoardSel.ring
		if selRing == "" || !cosWBRingExists(vs.Rings, selRing) {
			// 默认选中最值得看的环：优先第一条真实建议所在的环（红环优先），否则第一个红/黄环。
			selRing = ""
			if len(sugs) > 0 && cosWBRingExists(vs.Rings, sugs[0].Ring) {
				selRing = sugs[0].Ring
			}
			if selRing == "" {
				selRing = cosWBBoardDefaultRing(vs.Rings)
			}
		}
		var sel *cosValueStreamRing
		for i := range vs.Rings {
			if vs.Rings[i].Ring == selRing {
				sel = &vs.Rings[i]
				break
			}
		}
		maxMetric := cosWBRingMaxMetric(vs.Rings)
		ui.Row(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Scroll(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
				ui.Column(c).FillWidth().Padding(0, 0, 6, 0).Children(func() {
					for i := range vs.Rings {
						a.cosWorkbenchBoardRingRow(c, s, p, vs.Rings[i], selRing, maxMetric)
					}
				})
			})
			if sel != nil {
				a.cosWorkbenchBoardContext(c, s, p, vs, *sel, st)
			}
		})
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

// cosWorkbenchBoardRingRow 一条环行：环号+名 / 状态灯 / 在单·超时或信号 / 细条 / 样本单。
func (a *App) cosWorkbenchBoardRingRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosValueStreamRing, selected string, maxMetric float64) {
	isSel := r.Ring == selected
	b := ui.ButtonBase(c.Key(s.key("wbb-ring-"+r.Ring))).FillWidth().Shrink(0).Height(46).Radius(8).
		Padding(5, 9).AlignItems(ui.Center).Label(r.Ring+" "+r.Name).Margin(0, 0, 2, 0)
	if isSel {
		b.Background(p.Muted.Alpha(0.55)).Border(1, p.Border.Alpha(0.8))
	} else {
		b.Border(1, p.Border.Alpha(0))
		if b.Hovered() {
			b.Background(rowHover(p))
		}
	}
	fg, bg := cosValueRingTone(r.Status)
	b.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, r.Ring).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, r.Name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).
					MaxLines(1).Ellipsis("…")
				ui.Text(c, r.Status).FontSize(textXs).FontWeight(600).TextColor(fg).Padding(1, 5).Radius(4).
					Background(bg).Shrink(0)
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(2, 0, 0, 0).Children(func() {
				metric, val, has := cosWBRingMetric(r)
				text := metric
				if sm := cosValueRingSampleText(r); has && sm != "" {
					text = metric + " · " + sm
				}
				ui.Text(c, text).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).
					MaxLines(1).Ellipsis("…")
				if has {
					barW := 96.0
					fillW := 0.0
					if maxMetric > 0 && val > 0 {
						fillW = barW * val / maxMetric
						if fillW < 3 {
							fillW = 3
						}
					}
					ui.Row(c).Width(float32(barW)).Height(4).Radius(2).Shrink(0).
						Background(p.Muted.Alpha(0.45)).Children(func() {
						if fillW > 0 {
							ui.Box(c).Width(float32(fillW)).Height(4).Radius(2).Background(fg.Alpha(0.75))
						}
					})
				}
			})
		})
		ui.Text(c, "›").FontSize(textBody).TextColor(p.MutedForeground.Alpha(0.7)).Shrink(0).Margin(0, 0, 0, 4)
	})
	if b.Clicked() {
		cur, _ := s.client.tenantInfo()
		cosWBBoardSel.tenant = cur
		if cosWBBoardSel.ring != r.Ring {
			cosWBBoardSel.allIssues = false
		}
		cosWBBoardSel.ring = r.Ring
	}
}

// cosWorkbenchBoardContext 右侧当前环上下文：环摘要 + 规则 + 样本/完整问题单 + 动作。
func (a *App) cosWorkbenchBoardContext(c *ui.Context, s *cosPanel, p *theme.Palette, vs *cosValueStream, sel cosValueStreamRing, st *cosWorkbenchState) {
	fg, bg := cosValueRingTone(sel.Status)
	ui.Column(c).Width(300).Shrink(0).FillHeight().Padding(0, 0, 0, 10).Margin(0, 0, 0, 0).
		BorderWidth(0, 0, 0, 1).BorderColor(p.Border.Alpha(0.7)).Children(func() {
		ui.Column(c).FillWidth().Shrink(0).Padding(0, 0, 0, 12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, sel.Ring+" "+sel.Name).FontSize(textSm).FontWeight(700).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Text(c, "环详情").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				ui.Text(c, sel.Status).FontSize(textXs).FontWeight(600).TextColor(fg).Padding(1, 6).Radius(4).
					Background(bg).Shrink(0)
				ui.Text(c, cosValueRingConnectedText(sel)).FontSize(textXs).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			meta := make([]string, 0, 2)
			if sl := cosValueRingSLAText(sel); sl != "" {
				meta = append(meta, sl)
			}
			if len(sel.Rules) > 0 {
				meta = append(meta, "规则 "+strings.Join(sel.Rules, " · "))
			}
			if len(meta) > 0 {
				ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(5, 0, 0, 0).Wrap()
			}
			if sel.Connected && sel.Missing != "" {
				ui.Text(c, sel.Missing).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
			if sel.Rules != nil && len(sel.Rules) > 0 {
				rule := sel.Rules[0]
				if mgBtn(c.Key(s.key("wbb-ring-board-"+sel.Ring)), p, btnOpt{V: btnGhost, Sm: true, Label: "去流程看板"}).Shrink(0).Clicked() {
					a.cosboardOpenRule(s, rule)
				}
			}
			ui.Box(c).Height(1).FillWidth().Background(p.Border.Alpha(0.65)).Margin(9, 0, 0, 0)
		})
		// 样本单 / 完整问题单
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Padding(0, 0, 6, 0).Children(func() {
			ui.Text(c, "样本单").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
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
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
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
		})
	})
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
			ui.Text(c, orDash(order)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if strings.TrimSpace(sample.Customer) != "" {
				ui.Text(c, sample.Customer).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).
					MaxLines(1).Ellipsis("…")
			}
		})
		if title != "" || rule != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(3, 0, 0, 0).Children(func() {
				if rule != "" {
					ui.Text(c, rule).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Shrink(0)
				}
				ui.Text(c, orDash(title)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).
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
