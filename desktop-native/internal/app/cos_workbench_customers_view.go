package app

// 统一工作台 · 客户（master-detail 新 View 模板：左列表 + 客户 360 + 右上下文）
//
// 数据/行为全部复用既有 cos_customers.go 的 state/loader（cosCustomersSt）：
//   - GET /app-plugins/shengbao-waylink/objects/customer
//   - GET .../objects/order?customer=<客户名>
//   - GET .../objects/receivable?customer=<客户名>
// 本文件只做 View 模板渲染：旧 cosCustomersContent / cosCustomerDetail 保留给无人车等调用；
// 不新增写口、不造数，未接入字段继续由旧详情如实显示「未接入」，viewer 只读。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWBCSug 一条「建议」：只从真实 state 直接算出；没有就不凑。
type cosWBCSug struct {
	Text   string
	Danger bool
}

// cosWBCViewState 新模板自己的界面状态（默认选中只自动做一次；换租户/换搜索词重置）。
type cosWBCViewState struct {
	tenant     string
	lastQuery  string
	autoPicked bool
}

var cosWBCSt *cosWBCViewState

func cosWBCGetState() *cosWBCViewState {
	if cosWBCSt == nil {
		cosWBCSt = &cosWBCViewState{}
	}
	return cosWBCSt
}

// ---- 统一骨架的暖白视觉 token（对照原型总览：暖白底/白卡/细边/轻提示）----
// 浅色用原型的暖白系；深色回落到当前主题 token，不写死亮色。

func cosWBCWarmBG(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Background
	}
	return ui.Hex("#f3f2ee")
}

func cosWBCWarmLine(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Border
	}
	return ui.Hex("#e7e5df")
}

func cosWBCWarmLine2(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Border.Alpha(0.6)
	}
	return ui.Hex("#efeee9")
}

func cosWBCWarmPanel(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Card
	}
	return ui.Hex("#fbfbf9")
}

func cosWBCWarmMuted(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.MutedForeground
	}
	return ui.Hex("#74746e")
}

func cosWBCWarmFaint(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.MutedForeground.Alpha(0.75)
	}
	return ui.Hex("#a6a69f")
}

func cosWBCWarmSel(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return p.Accent
	}
	return ui.Hex("#fff7ed")
}

func cosWBCWarmOrangeInk(p *theme.Palette) ui.Color {
	if p != nil && p.Dark {
		return cosWBOrangeInk(p)
	}
	return ui.Hex("#9a3412")
}

// cosWBCHeadBand 三视图共用的「标题带 → 一句话 → 建议≤3」轻量骨架：
// 不放大色块/大卡片，只用一行标题带和两行轻提示（原型 vhead + bubble）。
func cosWBCHeadBand(c *ui.Context, p *theme.Palette, title, meta, oneLiner string, sugs []cosWBCSug) {
	if len(sugs) > 3 {
		sugs = sugs[:3]
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(12, 14, 0, 14).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, title).FontSize(15).FontWeight(700).TextColor(p.Foreground).Shrink(0)
			if strings.TrimSpace(meta) != "" {
				ui.Text(c, meta).FontSize(textXs).TextColor(cosWBCWarmFaint(p)).Grow(1).MinWidth(0).
					MaxLines(1).Ellipsis("…")
			}
		})
		if strings.TrimSpace(oneLiner) != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(7, 0, 0, 0).Children(func() {
				ui.Text(c, "一句话").FontSize(10.5).FontWeight(600).TextColor(cosWBCWarmFaint(p)).
					Margin(1, 0, 0, 0).Shrink(0)
				ui.Text(c, oneLiner).FontSize(textSm).FontWeight(500).TextColor(p.Foreground).
					Grow(1).MinWidth(0).Wrap()
			})
		}
		ui.Column(c).FillWidth().Margin(5, 0, 0, 0).Children(func() {
			if len(sugs) == 0 {
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
					ui.Text(c, "建议").FontSize(10.5).FontWeight(600).TextColor(cosWBCWarmFaint(p)).
						Margin(1, 0, 0, 0).Shrink(0)
					ui.Text(c, "当前没有可直接给的建议（不编）").FontSize(textXs).
						TextColor(cosWBCWarmMuted(p)).Grow(1).MinWidth(0).Wrap()
				})
				return
			}
			for i, g := range sugs {
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(1, 0, 0, 0).Children(func() {
					if i == 0 {
						ui.Text(c, "建议").FontSize(10.5).FontWeight(600).TextColor(cosWBCWarmFaint(p)).
							Margin(1, 0, 0, 0).Shrink(0)
					} else {
						ui.Box(c).Width(27).Shrink(0)
					}
					ink := cosWBCWarmOrangeInk(p)
					if g.Danger {
						ink = p.Destructive
					}
					ui.Text(c, "•").FontSize(textXs).TextColor(ink).Shrink(0)
					ui.Text(c, g.Text).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				})
			}
		})
	})
}

// ---- 客户：真实数据派生的一句话 / 建议（纯函数，测试靶）----

func cosWBCTitleMeta(st *cosCustomersState) string {
	if st == nil {
		return ""
	}
	if st.listErr != "" {
		return "列表读取失败"
	}
	if st.list == nil {
		return "加载中"
	}
	meta := fmt.Sprintf("共 %d 个客户/门店 · 显示前 %d 个", st.list.Total, len(st.list.Objects))
	if q := strings.TrimSpace(st.query); q != "" {
		meta += " · 搜索「" + q + "」"
	}
	return meta
}

func cosWBCCustomerName(st *cosCustomersState) string {
	if st == nil || st.cur == nil {
		return ""
	}
	if n := strings.TrimSpace(cosStrField(st.cur.Fields, "customer_name")); n != "" {
		return n
	}
	return st.selected
}

func cosWBCOneLiner(st *cosCustomersState) string {
	if st == nil {
		return "客户"
	}
	if st.listErr != "" {
		return "客户列表读取失败，见下方错误。"
	}
	if st.list == nil {
		return "客户列表加载中…"
	}
	if len(st.list.Objects) == 0 {
		if q := strings.TrimSpace(st.query); q != "" {
			return "没有匹配「" + q + "」的客户/门店（换个名称/编号再搜）。"
		}
		return "当前没有客户/门店数据。"
	}
	name := cosWBCCustomerName(st)
	if st.selected == "" || name == "" {
		return fmt.Sprintf("当前列表共 %d 个客户/门店；从左侧选一个查看 360。", st.list.Total)
	}
	parts := make([]string, 0, 2)
	if st.recv != nil {
		out, overdue, _, _, overdueN := cosCustRecvStats(st.recv.Objects, time.Now())
		switch {
		case overdue > 0:
			parts = append(parts, fmt.Sprintf("应收未回款 %s（%d 笔逾期）", cosMoneyCentsText(out), overdueN))
		case out > 0:
			parts = append(parts, fmt.Sprintf("应收未回款 %s", cosMoneyCentsText(out)))
		case len(st.recv.Objects) > 0:
			parts = append(parts, "已加载应收无未回款")
		}
	}
	if st.orders != nil {
		open, _ := cosCustOrderStats(st.orders.Objects)
		parts = append(parts, fmt.Sprintf("未签收/未取消 %d 行（按已载入 %d 条）", open, len(st.orders.Objects)))
	}
	if len(parts) == 0 {
		if st.detailErr != "" {
			return "「" + name + "」详情读取失败，见下方错误。"
		}
		if st.detailLoading {
			return "正在查看「" + name + "」的 360 详情…"
		}
		return fmt.Sprintf("已选「%s」，从右侧查看 360 详情。", name)
	}
	return fmt.Sprintf("「%s」：%s。", name, strings.Join(parts, "，"))
}

func cosWBCSuggestions(st *cosCustomersState) []cosWBCSug {
	if st == nil || st.selected == "" || st.cur == nil {
		return nil
	}
	name := cosWBCCustomerName(st)
	out := make([]cosWBCSug, 0, 3)
	now := time.Now()
	if st.recv != nil {
		outAmt, overdue, _, _, overdueN := cosCustRecvStats(st.recv.Objects, now)
		switch {
		case overdue > 0:
			out = append(out, cosWBCSug{
				Text:   fmt.Sprintf("「%s」有 %d 笔逾期未回款，合计 %s", name, overdueN, cosMoneyCentsText(overdue)),
				Danger: true,
			})
		case outAmt > 0:
			out = append(out, cosWBCSug{
				Text: fmt.Sprintf("「%s」应收未回款 %s", name, cosMoneyCentsText(outAmt)),
			})
		}
	}
	if st.orders != nil {
		open, _ := cosCustOrderStats(st.orders.Objects)
		if open > 0 {
			out = append(out, cosWBCSug{
				Text: fmt.Sprintf("「%s」未签收/未取消 %d 行（按已载入 %d 条）", name, open, len(st.orders.Objects)),
			})
		}
	}
	credit := cosDataCents(st.cur.Fields, "credit_limit_cents")
	occupied := cosDataCents(st.cur.Fields, "credit_occupied_cents")
	if credit > 0 && occupied > credit {
		out = append(out, cosWBCSug{
			Text:   fmt.Sprintf("「%s」信用额度已超额占用 %s", name, cosMoneyCentsText(occupied-credit)),
			Danger: true,
		})
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// cosWorkbenchCustomersView 客户（Orca 统一格式：通栏列表；点行 → 客户 360 详情页，返回回列表）。
func (a *App) cosWorkbenchCustomersView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	a.cosCustomersEnsure(s)
	st := cosCustomersGet()
	cur, _ := s.client.tenantInfo()
	display := st
	if st.listErr == "" && st.tenant != cur {
		display = &cosCustomersState{tenant: cur, input: st.input, query: st.query, listLoading: true}
	}
	// 详情页：选中客户后替换列表页（同区域，带返回）；不再三栏并排。
	if display.selected != "" {
		name := cosWBCCustomerName(display)
		if strings.TrimSpace(name) == "" {
			name = display.selected
		}
		code := ""
		if display.cur != nil {
			code = cosStrField(display.cur.Fields, "customer_code")
		}
		meta := code
		if note := cosCustNodeLabel(cosStrField(display.cur.Fields, "node_type")); display.cur != nil && note != "" {
			if meta != "" {
				meta += " · "
			}
			meta += note
		}
		if meta == "" {
			meta = "客户 360"
		}
		ui.Column(c.Key("cos-wb-customers")).Grow(1).MinHeight(0).FillWidth().
			Background(p.Background).Children(func() {
			cosOrcaHeader(c, s, p, "wbc", name, meta, "← 客户", func() { a.cosCustomersBack(s) }, nil, "", nil, func() {
				if !cosWBEmbeddedModule {
					if mgBtn(c.Key(s.key("wbc-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
						a.cosCustomersRefresh(s)
					}
				}
			})
			ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(8, 24, 24, 24).Children(func() {
					a.cosCustomerDetailOrca(c, s, p)
				})
			})
		})
		return
	}
	// 列表页
	meta := ""
	if display.list != nil {
		meta = fmt.Sprintf("共 %d 个客户/门店", display.list.Total)
		if n := len(display.list.Objects); n > 0 && display.list.Total > n {
			meta += fmt.Sprintf(" · 显示前 %d 个", n)
		}
	}
	ui.Column(c.Key("cos-wb-customers")).Grow(1).MinHeight(0).FillWidth().
		Background(p.Background).Children(func() {
		cosOrcaHeader(c, s, p, "wbc", "客户", meta, "", nil, nil, "", nil, func() {
			if !cosWBEmbeddedModule {
				if mgBtn(c.Key(s.key("wbc-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					a.cosCustomersRefresh(s)
				}
			}
		})
		cosOrcaToolbar(c, p, nil, func() {
			in := ui.TextInput(c.Key(s.key("wbc-q")), &st.input).Width(220).Height(28).Radius(6).
				Border(1, p.Input).Background(p.Background).Padding(0, 8).
				Placeholder("搜客户名称 / 编号")
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Composing() {
					return false
				}
				if kbSFormat(k.Mods, k.Key) != "Enter" {
					return false
				}
				if text := strings.TrimSpace(k.Text()); text != "" {
					st.input = text
				}
				a.cosCustomersSearch(s)
				return true
			})
			if mgBtn(c.Key(s.key("wbc-search")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "搜索"}).Shrink(0).Clicked() {
				a.cosCustomersSearch(s)
			}
			if strings.TrimSpace(display.query) != "" {
				if mgBtn(c.Key(s.key("wbc-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清除"}).Shrink(0).Clicked() {
					st.input = ""
					a.cosCustomersSearch(s)
				}
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				switch {
				case display.listErr != "":
					ui.Column(c).Padding(12, 24, 12, 24).Children(func() {
						cosErrLine(c, p, display.listErr)
						if mgBtn(c.Key(s.key("wbc-list-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).
							Shrink(0).AlignSelf(ui.Start).Clicked() {
							a.cosCustomersLoadList(s)
						}
					})
				case display.list == nil:
					cosLoadingLine(c, p)
				case len(display.list.Objects) == 0:
					ui.Column(c).Padding(16, 24, 16, 24).Children(func() {
						msg := "当前没有客户/门店数据"
						if strings.TrimSpace(display.query) != "" {
							msg = "没有匹配的客户（换个名称/编号再搜）"
						}
						cosEmptyLine(c, p, msg)
					})
				default:
					for i := range display.list.Objects {
						r := display.list.Objects[i]
						f := r.Fields
						name := orDash(cosStrField(f, "customer_name"))
						code := orDash(cosStrField(f, "customer_code"))
						rowMeta := cosCustNodeLabel(cosStrField(f, "node_type")) + " · " + cosCustTypeLabel(cosStrField(f, "customer_type"))
						if sr := cosStrField(f, "sales_rep"); sr != "" {
							rowMeta += " · 销售 " + sr
						}
						if rg := cosStrField(f, "region"); rg != "" {
							rowMeta += " · " + rg
						}
						row := cosOrcaRow(c, s.key("wbc-row-"+r.ExternalID), p, false, name, func() {
							a.cosCustomersSelect(s, r.ExternalID)
						})
						row.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Children(func() {
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
									ui.Text(c, name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
										Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
									ui.Text(c, code).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
								})
								ui.Text(c, rowMeta).FontSize(textXs).TextColor(p.MutedForeground).
									Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
							})
							ui.Text(c, "›").FontSize(textBody).TextColor(p.MutedForeground.Alpha(0.7)).Shrink(0)
						})
					}
				}
			})
		})
	})
}

func (a *App) cosWBCListPane(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosCustomersState) {
	ui.Column(c.Key(s.key("wbc-list-pane"))).Width(250).Shrink(0).FillHeight().MinHeight(0).
		Background(p.Card).Border(1, cosWBCWarmLine(p)).Radius(8).Clip().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Padding(7, 10, 5, 10).Children(func() {
			ui.Text(c, "客户列表").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
			if st.list != nil {
				ui.Text(c, fmt.Sprintf("%d / %d", len(st.list.Objects), st.list.Total)).
					FontSize(textXs).TextColor(cosWBCWarmFaint(p))
			}
		})
		if st.listErr != "" {
			ui.Column(c).FillWidth().Padding(6, 10, 6, 10).Gap(4).Children(func() {
				cosErrLine(c, p, st.listErr)
				if mgBtn(c.Key(s.key("wbc-list-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
					a.cosCustomersLoadList(s)
				}
			})
			return
		}
		if st.list == nil {
			cosLoadingLine(c, p)
			return
		}
		if len(st.list.Objects) == 0 {
			ui.Column(c).FillWidth().Padding(8, 10, 8, 10).Children(func() {
				msg := "当前没有客户/门店数据"
				if strings.TrimSpace(st.query) != "" {
					msg = "没有匹配的客户（换个名称/编号再搜）"
				}
				cosEmptyLine(c, p, msg)
			})
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(4, 6, 6, 6).Gap(2).Children(func() {
				for i := range st.list.Objects {
					r := st.list.Objects[i]
					f := r.Fields
					name := orDash(cosStrField(f, "customer_name"))
					code := orDash(cosStrField(f, "customer_code"))
					meta := cosCustNodeLabel(cosStrField(f, "node_type")) + " · " + cosCustTypeLabel(cosStrField(f, "customer_type"))
					if sr := cosStrField(f, "sales_rep"); sr != "" {
						meta += " · 销售 " + sr
					}
					if rg := cosStrField(f, "region"); rg != "" {
						meta += " · " + rg
					}
					row := ui.ButtonBase(c.Key(s.key("wbc-row-"+r.ExternalID))).Column().FillWidth().Shrink(0).
						AlignItems(ui.Start).Padding(5, 7).Radius(6).Label(name)
					if r.ExternalID == st.selected {
						row.Background(cosWBCWarmSel(p))
					}
					row.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, name).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
								Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
							ui.Text(c, code).FontSize(cosTextMeta).TextColor(cosWBCWarmFaint(p)).Shrink(0).MaxLines(1)
						})
						ui.Text(c, meta).FontSize(cosTextMeta).TextColor(cosWBCWarmMuted(p)).
							Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
					})
					if row.Clicked() && r.ExternalID != st.selected {
						a.cosCustomersSelect(s, r.ExternalID)
					}
				}
			})
		})
	})
}

func (a *App) cosWBCDetailPane(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosCustomersState) {
	ui.Column(c.Key(s.key("wbc-detail-pane"))).Grow(1).MinWidth(0).FillHeight().MinHeight(0).
		Background(p.Card).Border(1, cosWBCWarmLine(p)).Radius(8).Clip().Children(func() {
		if st.selected == "" {
			ui.Column(c).FillWidth().Padding(12, 12, 12, 12).Gap(4).Children(func() {
				ui.Text(c, "客户 360").FontSize(textSm).FontWeight(600).TextColor(p.Foreground)
				ui.Text(c, "从左侧选择一个客户查看 360 详情（不编数据）").
					FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Wrap()
			})
			return
		}
		// 复用既有真实详情区块（含其返回/刷新按钮与全部只读字段/「未接入」清单）。
		a.cosCustomerDetail(c, s, p)
	})
}

// cosWBCContextPane 右侧当前对象上下文：只读展示选中客户的真实档案字段与来源口径。
func (a *App) cosWBCContextPane(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosCustomersState) {
	ui.Column(c.Key(s.key("wbc-context-pane"))).Width(264).Shrink(0).FillHeight().MinHeight(0).
		Background(cosWBCWarmPanel(p)).Border(1, cosWBCWarmLine(p)).Radius(8).Clip().Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(10, 12, 10, 12).Gap(3).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "关系 / 对接人").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
					ui.Text(c, "事实").FontSize(10.5).TextColor(cosWBCWarmFaint(p))
				})
				if st == nil || st.selected == "" || st.cur == nil {
					ui.Text(c, "未选中客户").FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(4, 0, 0, 0)
					ui.Text(c, "从左侧列表选择客户后，这里显示关系、来源与截至。").
						FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(2, 0, 0, 0).Wrap()
					return
				}
				f := st.cur.Fields
				name := cosWBCCustomerName(st)
				if name == "" {
					name = st.selected
				}
				ui.Text(c, name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Margin(3, 0, 0, 0).MaxLines(1).Ellipsis("…")
				if code := strings.TrimSpace(cosStrField(f, "customer_code")); code != "" {
					ui.Text(c, "编号 "+code).FontSize(textXs).TextColor(cosWBCWarmMuted(p)).MaxLines(1)
				}
				line := func(label, val string) {
					ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(2, 0, 0, 0).Children(func() {
						ui.Text(c, label).FontSize(textXs).TextColor(cosWBCWarmFaint(p)).Shrink(0).Width(64)
						ui.Text(c, orDash(val)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
					})
				}
				sales := cosStrField(f, "sales_rep")
				if sales == "" {
					sales = "未维护"
				}
				region := cosStrField(f, "region")
				if region == "" {
					region = "未维护"
				}
				parent := cosStrField(f, "parent_customer_code")
				if parent == "" {
					parent = "未维护"
				}
				days := strings.TrimSpace(cosStrField(f, "delivery_days"))
				if days == "" {
					days = "未维护"
				}
				line("销售 / 区域", sales+" · "+region)
				line("上级客户", parent)
				line("配送日", days)
				line("客户状态", cosCustStatusLabel(cosStrField(f, "status")))
				line("结算方式", cosCustSettlement(f))
				ui.Box(c).FillWidth().Height(1).Shrink(0).Background(cosWBCWarmLine2(p)).Margin(6, 0, 4, 0)
				ui.Text(c, "来源与截至").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
				ui.Text(c, "WayLink 客户/订单/应收只读快照；订单/应收按客户名匹配，最多载入 200 条；截至时间以对象 update_time 为准。").
					FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Margin(2, 0, 0, 0).Wrap()
				ui.Box(c).FillWidth().Height(1).Shrink(0).Background(cosWBCWarmLine2(p)).Margin(6, 0, 4, 0)
				ui.Text(c, "对外承诺 / 改价 / 催款 / 发消息 → 走卡片或审批；本页只读，不直接外发。").
					FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Wrap()
				ui.Text(c, "客户名匹配缺口如实展示，不替客户主档乱补。").
					FontSize(textXs).TextColor(cosWBCWarmMuted(p)).Wrap()
			})
		})
	})
}
