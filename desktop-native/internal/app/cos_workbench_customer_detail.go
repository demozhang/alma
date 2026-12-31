package app

// 客户 360 详情（统一工作台内嵌版）：外层已有 Orca 标题带（返回/客户名/刷新），
// 这里只画内容。旧 cosCustomerDetail 保留给无人车旧页；两者用同一批真实字段与状态，
// 不新增写口、不编字段；缺失/未接入继续如实显示。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosCustFlatCell(c *ui.Context, p *theme.Palette, label, value, note string, danger bool) {
	valInk := p.Foreground
	if danger {
		valInk = p.Destructive
	}
	ui.Column(c).Grow(1).Basis(0).MinWidth(116).Padding(5, 8, 7, 8).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		ui.Text(c, orDash(value)).FontSize(textSm).FontWeight(600).TextColor(valInk).Margin(1, 0, 0, 0).
			MaxLines(1).Ellipsis("…")
		if strings.TrimSpace(note) != "" {
			ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
	})
}

func cosCustFlatGroup(c *ui.Context, p *theme.Palette, cells func()) {
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Start).Children(cells).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.5))
}

// cosCustomerDetailOrca 客户详情内容（无内层页头/卡片墙；真实字段 + 通栏列表）。
func (a *App) cosCustomerDetailOrca(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosCustomersGet()
	if st.detailErr != "" {
		ui.Column(c).FillWidth().Shrink(0).Padding(0, 0, 4, 0).Children(func() { cosErrLine(c, p, st.detailErr) })
	}
	if st.detailLoading && st.orders == nil && st.recv == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.cur == nil {
		cosLoadingLine(c, p)
		return
	}
	f := st.cur.Fields
	orders, recv := []cosObjectRow{}, []cosObjectRow{}
	ototal, rtotal := 0, 0
	if st.orders != nil {
		orders, ototal = st.orders.Objects, st.orders.Total
	}
	if st.recv != nil {
		recv, rtotal = st.recv.Objects, st.recv.Total
	}
	now := time.Now()
	outstanding, overdue, billed, collected, overdueN := cosCustRecvStats(recv, now)
	openN, signedN := cosCustOrderStats(orders)
	credit := cosDataCents(f, "credit_limit_cents")
	occupied := cosDataCents(f, "credit_occupied_cents")
	sales := cosStrField(f, "sales_rep")
	if sales == "" {
		sales = "未维护"
	}
	region := cosStrField(f, "region")
	if region == "" {
		region = "未维护"
	}
	days := cosStrField(f, "delivery_days")
	if days == "" {
		days = "未维护"
	}
	ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(2, 0, 16, 0).Children(func() {
			ui.Text(c, "身份与结算").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(2, 0, 3, 0)
			cosCustFlatGroup(c, p, func() {
				cosCustFlatCell(c, p, "客户状态", cosCustStatusLabel(cosStrField(f, "status")),
					"源端字段只有状态码；暂停/流失未接入", false)
				cosCustFlatCell(c, p, "类型", cosCustNodeLabel(cosStrField(f, "node_type"))+" / "+cosCustTypeLabel(cosStrField(f, "customer_type")),
					"上级客户 "+orDash(cosStrField(f, "parent_customer_code")), false)
				cosCustFlatCell(c, p, "销售 / 区域", sales, "区域："+region, false)
				cosCustFlatCell(c, p, "结算方式与账期", cosCustSettlement(f),
					fmt.Sprintf("月结日 %s · 货到账期 %s 天", orDash(strings.TrimSpace(cosDataQty(cosDataNum(f, "monthly_billing_settlement_day")))), orDash(strings.TrimSpace(cosDataQty(cosDataNum(f, "cash_on_delivery_due_days"))))), false)
				cosCustFlatCell(c, p, "信用额度", cosMoneyCentsText(credit),
					"已占用 "+cosMoneyCentsText(occupied)+" · 剩余 "+cosMoneyCentsText(credit-occupied), credit-occupied < 0)
				cosCustFlatCell(c, p, "配送日", days, "到货时间窗/特殊要求（如已维护）", false)
				if v := cosStrField(f, "phone"); v != "" {
					cosCustFlatCell(c, p, "电话", v, "客户档案字段", false)
				}
				if v := cosStrField(f, "address"); v != "" {
					cosCustFlatCell(c, p, "地址", v, "客户档案字段", false)
				}
			})

			ui.Text(c, "钱 · 应收").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(10, 0, 3, 0)
			cosCustFlatGroup(c, p, func() {
				cosCustFlatCell(c, p, "应收未回款", cosMoneyCentsText(outstanding),
					fmt.Sprintf("应收 %d 笔（已加载 %d）", rtotal, len(recv)), outstanding > 0)
				cosCustFlatCell(c, p, "逾期未回款", cosMoneyCentsText(overdue),
					fmt.Sprintf("%d 笔逾期（按到期日 < 今天）", overdueN), overdue > 0)
				cosCustFlatCell(c, p, "账单金额", cosMoneyCentsText(billed), "来源：应收对象 receivable_amount_cents", false)
				cosCustFlatCell(c, p, "已回款", cosMoneyCentsText(collected), "来源：应收对象 collected_amount_cents", false)
				cosCustFlatCell(c, p, "已开票", "未接入", "发票数据未接入（不显示 0）", false)
			})
			ui.Text(c, "账龄 30/60/90+、本期账单/已开票/已回款三数对账、发票记录 → 未接入（缺账单与发票数据源）").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 8, 0).Wrap()
			if len(recv) > 0 {
				ui.Row(c).FillWidth().Padding(4, 10).AlignItems(ui.Center).Gap(8).Children(func() {
					for _, col := range []struct {
						w     float32
						label string
					}{{70, "账单"}, {72, "账期"}, {84, "到期"}, {92, "未回款"}, {92, "应收"}, {70, "状态"}} {
						ui.Text(c, col.label).Width(col.w).Shrink(0).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					}
				})
				for i, r := range recv {
					if i >= 6 {
						break
					}
					rf := r.Fields
					ui.Row(c).FillWidth().Padding(5, 10).AlignItems(ui.Center).Gap(8).
						BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.35)).Children(func() {
						ui.Text(c, orDash(cosStrField(rf, "receivable_no"))).Width(70).Shrink(0).FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
						ui.Text(c, orDash(cosStrField(rf, "billing_period"))).Width(72).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
						ui.Text(c, orDash(cosStrField(rf, "due_date"))).Width(84).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
						ui.Text(c, cosMoneyCentsText(cosDataCents(rf, "outstanding_amount_cents"))).Width(92).Shrink(0).FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
						ui.Text(c, cosMoneyCentsText(cosDataCents(rf, "receivable_amount_cents"))).Width(92).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
						ui.Text(c, orDash(cosStrField(rf, "status"))).Width(70).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					})
				}
				if len(recv) > 6 {
					ui.Text(c, fmt.Sprintf("…其余 %d 笔应收未展示", len(recv)-6)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 10, 0, 0)
				}
			}

			ui.Text(c, "货 · 订单").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(10, 0, 3, 0)
			cosCustFlatGroup(c, p, func() {
				cosCustFlatCell(c, p, "订单行数", itoa(ototal)+" 行",
					fmt.Sprintf("按客户名匹配 · 已载入 %d 条", len(orders)), false)
				cosCustFlatCell(c, p, "未签收/未取消", itoa(openN)+" 行",
					fmt.Sprintf("按已载入 %d 条统计（非全量）", len(orders)), false)
				cosCustFlatCell(c, p, "已签收", itoa(signedN)+" 行", "履约状态 fulfillment_status=SIGNED", false)
				cosCustFlatCell(c, p, "在库 / 可售 / 预占", "未接入", "订单无 SKU 编码，未可靠关联库存余额", false)
			})
			sorted := cosCustOrdersSorted(orders)
			if len(sorted) > 0 {
				ui.Text(c, "最近订单").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(8, 0, 2, 0)
				ui.Row(c).FillWidth().Padding(6, 10, 4, 10).AlignItems(ui.Center).Gap(8).Children(func() {
					for _, col := range []struct {
						w     float32
						label string
					}{{124, "单号"}, {58, "行号"}, {150, "商品"}, {84, "计划发货"}, {76, "状态"}, {88, "金额"}} {
						ui.Text(c, col.label).Width(col.w).Shrink(0).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					}
				})
				for i, r := range sorted {
					if i >= 8 {
						break
					}
					of := r.Fields
					no := cosStrField(of, "order_no")
					if no == "" {
						no = r.ExternalID
					}
					row := cosOrcaRow(c, s.key("cust-order-"+r.ExternalID), p, false, no, func() {
						a.cosOpenOrderByNo(s, no)
					})
					row.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.35)).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, no).Width(124).Shrink(0).FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
							ui.Text(c, orDash(cosStrField(of, "detail_id"))).Width(58).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
							ui.Text(c, orDash(cosStrField(of, "goods_name"))).Width(150).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
							ui.Text(c, orDash(cosStrField(of, "planned_ship_date"))).Width(84).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
							ui.Text(c, orDash(cosFSLabel(cosStrField(of, "fulfillment_status")))).Width(76).Shrink(0).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
							ui.Text(c, cosMoneyCentsText(cosDataCents(of, "amount_cents"))).Width(88).Shrink(0).FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
						})
					})
				}
				if len(sorted) > 8 {
					ui.Text(c, fmt.Sprintf("…其余 %d 行未展示（点单号去「订单」按客户/单号查全部）", len(sorted)-8)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 10, 0, 0)
				}
			} else if st.orders != nil {
				ui.Text(c, "按客户名没有匹配到订单（客户名可能是简称/别名，别名映射待接入）").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}

			// 未接入清单：保留全部真实边界，但弱化到页面底部（不占首屏）。
			ui.Text(c, "未接入（不显示 0）").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(12, 0, 2, 0)
			for _, line := range []string{
				"待处理事项（按客户的待办/告警聚合）· 最紧急一件/SLA · 超期未处理 → 待接入（中控台待办/告警需按客户归集）",
				"在库/可售/预占（该客户常用 SKU）→ 未接入（订单无 SKU 编码，库存余额按 goods_name 匹配不可靠）",
				"合同状态与到期、合同版本与最近批复 → 未接入（无合同档案）",
				"默认开票抬头 + 税号 + 票种、历史抬头、最近一张发票 → 未接入（无票务主数据/发票记录）",
				"投诉 / 赔付历史（近 6 个月）→ 未接入（无售后工单）",
				"价格规则（协议价/报价单号/有效期）与近 3 月毛利 → 未接入（无报价/成本核算；毛利仅财务/管理层）",
			} {
				ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
			ui.Text(c, "数据来源：WayLink 客户/订单/应收对象只读快照；订单/应收按客户名匹配，最多载入 200 条；截至时间以对象 update_time 为准。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		})
	})
}
