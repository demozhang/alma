package app

// 统一处理窗口内嵌「订单详情」（2026-12-31 创始人：右栏点订单直接弹订单详情+处理，
// 不用再去右上角订单模块逐个看再处理）。
//
// 只读复用既有接口：订单进度（按单号定位当前在单行）→ 订单生命周期 → 订单对象字段；
// 数据口径与订单中心详情同源（cosOCCustomerText / cosOCQuantity / cosFSLabel / cosIssueParamChips）。
// 非订单对象、拿不到单号或该单已不在在单列表时不造数据，如实说明。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosOrderNoLike 单号形态（盛包/测试为 2641291751579422-01、SO-10001 等）：有数字、有连字符、无空格。
func cosOrderNoLike(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || strings.ContainsAny(v, " ：:，。") {
		return false
	}
	hasDigit := false
	for _, r := range v {
		if r >= '0' && r <= '9' {
			hasDigit = true
			break
		}
	}
	return hasDigit && strings.Contains(v, "-")
}

// cosTreatOrderRefOf 从待办事项取订单号：优先 order_no；流程/委托从标题（与右栏主行同源）
// 取单号；确认卡等退到 subject/object_id 但必须像单号（避免把 8116 这类对象号当单号）。
func cosTreatOrderRefOf(it cosWorkInboxItem) string {
	if ot := strings.TrimSpace(it.ObjectType); ot != "" && ot != "order" {
		return ""
	}
	if v := strings.TrimSpace(it.OrderNo); v != "" {
		return v
	}
	if it.Kind == "flow" || it.Kind == "delegation" {
		if primary, _ := cosWIRowDisplay(it); cosOrderNoLike(primary) {
			return primary
		}
	}
	for _, v := range []string{it.Subject, it.ObjectID} {
		if cosOrderNoLike(v) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// cosTreatLoadOrder 并行取订单详情：进度行（拿 external_id）→ 生命周期 → 对象字段。
func (a *App) cosTreatLoadOrder(s *cosPanel, client *cosClient, key, ref string) {
	tenant, _ := client.tenantInfo()
	var row *cosOrderRow
	var lc *cosOrderLifecycle
	var obj map[string]any
	errText := ""
	prog, err := client.orderProgressFiltered(20, 0, "", ref, "", "", false)
	if err != nil {
		errText = err.Error()
	} else if prog != nil {
		for i := range prog.Orders {
			o := prog.Orders[i]
			if strings.TrimSpace(o.OrderNo) == ref || strings.TrimSpace(o.ExternalID) == ref {
				rr := o
				row = &rr
				break
			}
		}
	}
	if row == nil {
		if errText == "" {
			errText = "未在当前在单里找到该订单"
		}
	} else {
		got, e := client.orderLifecycleOf(row.ExternalID)
		if e != nil {
			errText = e.Error()
		} else {
			lc = got
		}
		if o, e2 := client.cosOrderObjectOf(row.ExternalID); e2 == nil {
			obj = o
		}
	}
	a.cosMutateState(s, func() {
		if cur2, _ := client.tenantInfo(); cur2 != tenant {
			return
		}
		curSt := cosTreatGet()
		if curSt.loadID != key {
			return
		}
		curSt.orderLoading = false
		curSt.orderRow, curSt.orderLc, curSt.orderObj = row, lc, obj
		curSt.orderErr = errText
	})
}

// cosTreatOrderSection 弹窗里的只读订单详情卡：标题/状态 → 客户/商品/业务日/数量 →
// 节点/账龄/路径/计划与实发/命中规则等。加载失败如实显示，不阻塞下面处理动作。
func (a *App) cosTreatOrderSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTreatmentState, it cosWorkInboxItem) {
	if st == nil || strings.TrimSpace(st.orderRef) == "" {
		return
	}
	ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Padding(8, 10).Radius(8).
		Border(1, p.Border.Alpha(0.75)).Background(p.Muted.Alpha(0.22)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "订单详情").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "只读").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Box(c).Grow(1)
		})
		if st.orderLoading {
			ui.Text(c, "正在读取订单详情…").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
			return
		}
		row, lc, obj := st.orderRow, st.orderLc, st.orderObj
		if row == nil && lc == nil {
			msg := "订单详情暂不可用"
			if strings.TrimSpace(st.orderErr) != "" {
				msg += "：" + strings.TrimSpace(st.orderErr)
			}
			ui.Text(c, msg).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			return
		}
		displayNo := strings.TrimSpace(it.OrderNo)
		if row != nil {
			if v := strings.TrimSpace(row.OrderNo); v != "" {
				displayNo = v
			} else if v := strings.TrimSpace(row.ExternalID); v != "" {
				displayNo = v
			}
		}
		if displayNo == "" && lc != nil {
			displayNo = strings.TrimSpace(lc.ExternalID)
		}
		cust := ""
		goods := ""
		status := ""
		bizDate := ""
		if row != nil {
			cust, goods = row.Customer, row.Goods
			status = row.FulfillmentStatus
			bizDate = row.BusinessDate
		}
		if lc != nil {
			if v := strings.TrimSpace(lc.Customer); v != "" {
				cust = v
			}
			if v := strings.TrimSpace(lc.Goods); v != "" {
				goods = v
			}
			if v := strings.TrimSpace(lc.CurrentStatus); v != "" {
				status = v
			}
			if v := strings.TrimSpace(lc.BusinessDate); v != "" {
				bizDate = v
			}
		}
		if cust == "" {
			if v := cosOCObjStr(obj, "customer_name"); v != "" {
				cust = v
			}
		}
		if goods == "" {
			if v := cosOCObjStr(obj, "goods_name"); v != "" {
				goods = v
			}
		}
		custText := cosOCCustomerText(cust, row, lc, nil)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
			ui.Text(c, "订单 "+orDash(displayNo)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if strings.TrimSpace(status) != "" {
				g2Badge(c, cosFSLabel(status), cosFSInk(p, status), ui.Color{}, p.Border)
			}
			if lc != nil && lc.SyncAbnormal {
				g2Badge(c, "同步异常", p.Destructive, ui.Color{}, p.Border)
			}
		})
		qty := cosOCQuantity(obj, "quantity")
		if qty == "" {
			qty = "未提供"
		}
		ui.Row(c).FillWidth().Gap(8).Margin(6, 0, 0, 0).Children(func() {
			cosOCMetaCell(c, p, "客户", custText)
			cosOCMetaCell(c, p, "商品", orDash(goods))
			cosOCMetaCell(c, p, "业务日", bizDate)
			cosOCMetaCell(c, p, "数量", qty)
		})
		var chips []cosIssueParam
		if lc != nil {
			if v := strings.TrimSpace(lc.CurrentNode); v != "" {
				chips = append(chips, cosIssueParam{Label: "当前节点", Value: v})
			}
			if v := strings.TrimSpace(lc.Path); v != "" {
				chips = append(chips, cosIssueParam{Label: "路径", Value: v})
			}
			if lc.AgeDays > 0 {
				chips = append(chips, cosIssueParam{Label: "账龄", Value: itoa(lc.AgeDays) + " 天", Tone: "warn"})
			}
			if v := strings.TrimSpace(lc.ParentOrderNo); v != "" {
				chips = append(chips, cosIssueParam{Label: "父单号", Value: v})
			}
		}
		for _, kv := range [][2]string{
			{"planned_ship_date", "计划发货"}, {"warehouse_mode", "仓模式"},
			{"planned_qty", "计划数量"}, {"picked_qty", "已拣数量"}, {"shipped_qty", "已发数量"},
		} {
			v := cosOCQuantity(obj, kv[0])
			if kv[0] == "planned_ship_date" || kv[0] == "warehouse_mode" {
				v = cosOCObjStr(obj, kv[0])
				if kv[0] == "warehouse_mode" {
					v = cosHumanOrderMonitorText(v)
				}
			}
			if strings.TrimSpace(v) != "" {
				chips = append(chips, cosIssueParam{Label: kv[1], Value: v})
			}
		}
		hits := []cosOrderHit{}
		if row != nil {
			hits = row.RuleHits
		}
		if len(hits) == 0 && lc != nil {
			for _, al := range lc.Alerts {
				hits = append(hits, cosOrderHit{Rule: al.Rule, Title: "", Severity: al.Verdict})
			}
		}
		for i, h := range hits {
			if i >= 4 || strings.TrimSpace(h.Rule) == "" {
				continue
			}
			tone := ""
			switch strings.ToLower(strings.TrimSpace(h.Severity)) {
			case "error":
				tone = "danger"
			case "warn":
				tone = "warn"
			}
			chips = append(chips, cosIssueParam{Label: "命中", Value: strings.TrimSpace(h.Rule + " " + h.Title), Tone: tone})
		}
		cosIssueParamChips(c, p, chips)
		if st.orderErr != "" {
			ui.Text(c, "部分订单详情未读到："+st.orderErr).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(3, 0, 0, 0).Wrap()
		}
	})
}
