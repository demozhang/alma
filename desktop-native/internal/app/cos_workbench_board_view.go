package app

// 统一工作台 · 看板（P1 新 View 模板：真实价值流 + 建议条≤3 + 11环 + 环问题单）
//
// 替换旧「总览」长文：不再复用 cosIAPageHead/cosIAOverviewContent 的旧排版。
// 数据仍来自既有真实来源（workbench-snapshot include=value_stream，后端算环/样本/建议口径），
// 本文件只做 View 模板渲染：不新增写口、不造数、缺数据如实显示「未接入/—」。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

var cosWBBoardSel struct {
	tenant string
	ring   string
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

// cosWorkbenchBoardView 看板新模板。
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
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(12, 14, 10, 14).Children(func() {
		// 标题带：一条，不叠旧「总览」大段说明。
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "看板").FontSize(textBody).FontWeight(700).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "数据截至 "+orDash(cosWBAsOfLabel(st))).FontSize(textXs).TextColor(p.MutedForeground)
			if vs != nil && vs.Available {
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
		// 一句话：真实 headline（缺源/口径在后端已标注）。
		ui.Text(c, cosValueStreamHeadline(vs)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
			Margin(8, 0, 0, 0).Wrap()
		// 建议 ≤3：只用后端真实建议（红/黄环样本，同单最严）。
		sugs := cosValueStreamSuggestions(vs)
		ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Padding(8, 10).Radius(8).
			Border(1, p.Border).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "建议先看").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
				ui.Text(c, fmt.Sprintf("最多 3 条 · 当前 %d 条", len(sugs))).FontSize(textXs).TextColor(p.MutedForeground)
			})
			if len(sugs) == 0 {
				ui.Text(c, "当前没有红/黄环可给建议（不编）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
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
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, "●").FontSize(9).TextColor(fg).Shrink(0)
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
		// 11 环：四列卡片（顺序=价值流顺序），点「看问题单」选环，下方看该环样本与动作。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Margin(10, 0, 0, 0).Children(func() {
			ui.Text(c, "价值流 · 11 环").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1)
			ui.Text(c, "点环看样本单；不改源端").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		if cosWBBoardSel.tenant != cur {
			cosWBBoardSel.tenant, cosWBBoardSel.ring = cur, ""
		}
		selRing := cosWBBoardSel.ring
		if selRing == "" {
			for _, r := range vs.Rings {
				if r.Connected && (r.Status == "红" || r.Status == "黄") {
					selRing = r.Ring
					break
				}
			}
			if selRing == "" && len(vs.Rings) > 0 {
				selRing = vs.Rings[0].Ring
			}
		}
		ui.Scroll(c).Grow(1).FillWidth().Margin(4, 0, 0, 0).Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				for i := 0; i < len(vs.Rings); i += 4 {
					end := i + 4
					if end > len(vs.Rings) {
						end = len(vs.Rings)
					}
					ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(0, 0, 8, 0).Children(func() {
						for j := i; j < end; j++ {
							a.cosWorkbenchBoardRingCard(c, s, p, vs.Rings[j], selRing, j-i)
						}
						// 最后一行不足 4 张时补空位，保持四列对齐（不让余下卡片拉宽）。
						for j := end - i; j < 4; j++ {
							ui.Box(c).Grow(1).Basis(0).MinWidth(0)
						}
					})
				}
				// 选中环的样本/动作。
				var sel *cosValueStreamRing
				for i := range vs.Rings {
					if vs.Rings[i].Ring == selRing {
						sel = &vs.Rings[i]
						break
					}
				}
				if sel == nil {
					return
				}
				ui.Column(c).FillWidth().Padding(8, 10).Radius(8).Border(1, p.Border).
					Background(p.Card).Margin(0, 0, 8, 0).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, sel.Ring+" "+sel.Name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
						fg, _ := cosValueRingTone(sel.Status)
						ui.Text(c, sel.Status).FontSize(textXs).FontWeight(600).TextColor(fg).Shrink(0)
						ui.Text(c, cosValueRingConnectedText(*sel)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).
							MaxLines(1).Ellipsis("…")
						if len(sel.Rules) > 0 {
							rule := sel.Rules[0]
							if mgBtn(c.Key(s.key("wbb-ring-board-"+sel.Ring)), p, btnOpt{V: btnGhost, Sm: true, Label: "去流程看板"}).Shrink(0).Clicked() {
								a.cosboardOpenRule(s, rule)
							}
						}
					})
					if sel.Connected && sel.Missing != "" {
						ui.Text(c, sel.Missing).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
					}
					if len(sel.Samples) == 0 {
						ui.Text(c, "这个环当前没有样本单（不编数据）").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
						return
					}
					for _, smp := range sel.Samples {
						sample := smp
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
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
							ui.Text(c, orDash(order)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
							ui.Text(c, orDash(sample.Customer)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
							ui.Text(c, orDash(title)).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).
								MaxLines(1).Ellipsis("…")
							if sample.ExternalID != "" {
								if mgBtn(c.Key(s.key("wbb-smp-order-"+sample.ExternalID)), p, btnOpt{V: btnGhost, Sm: true, Label: "看单"}).Shrink(0).Clicked() {
									a.cosOpenOrderByNo(s, sample.ExternalID)
								}
							}
							if rule != "" {
								if mgBtn(c.Key(s.key("wbb-smp-rule-"+sample.ExternalID+"-"+rule)), p, btnOpt{V: btnGhost, Sm: true, Label: "去处理"}).Shrink(0).Clicked() {
									a.cosboardOpenRule(s, rule)
								}
							}
						})
					}
				})
			})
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

func (a *App) cosWorkbenchBoardRingCard(c *ui.Context, s *cosPanel, p *theme.Palette, r cosValueStreamRing, selected string, slot int) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Padding(8, 9).Radius(8).Border(1, p.Border).
		Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Text(c, r.Ring).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, r.Name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).
				MaxLines(1).Ellipsis("…")
			fg, bg := cosValueRingTone(r.Status)
			ui.Text(c, r.Status).FontSize(textXs).FontWeight(600).TextColor(fg).Padding(1, 5).Radius(4).
				Background(bg).Shrink(0)
		})
		line := cosValueRingConnectedText(r)
		ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(5, 0, 0, 0).MaxLines(1).Ellipsis("…")
		sub := make([]string, 0, 2)
		if sl := cosValueRingSLAText(r); sl != "" {
			sub = append(sub, sl)
		}
		if sm := cosValueRingSampleText(r); sm != "" {
			sub = append(sub, sm)
		}
		if len(sub) == 0 {
			sub = append(sub, "暂无样本")
		}
		ui.Text(c, strings.Join(sub, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).
			MaxLines(1).Ellipsis("…")
		if r.Connected && (len(r.Samples) > 0 || r.Signal != nil) {
			label := "看问题单"
			if selected == r.Ring {
				label = "已选 · 看问题单"
			}
			if mgBtn(c.Key(s.key("wbb-ring-"+r.Ring)), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Clicked() {
				cosWBBoardSel.tenant, _ = s.client.tenantInfo()
				cosWBBoardSel.ring = r.Ring
			}
		}
	})
}
