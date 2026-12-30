package app

// 库存中心（只读原生页，2026-12-30 按《运营梳理1.0》5.12 + 库存入库/出库数据察看落地）：
//
// 数据源（既有接口，只读）：
//   GET /v1/tenants/{t}/app-plugins/shengbao-waylink/inventory?view=balance|movement
//       &risk=&movement_type=&limit=&offset=
//   → 余额：summary.balance{total/sku_count/threshold_set/threshold_breach/negative/...}
//     流水：summary.movement{by_type/by_reason/date_min/date_max/missing_source_no/...}
// 口径（2026-12-30 实测 prod/local 一致）：
//   - 余额 5,477 行、1 仓（平谷-亚冷仓）、11 单位；不能跨单位合计数量。
//   - 负库存 239 与阈值触发 103（95 非负低库存 + 8 负库存）是两份独立清单，不混。
//   - 流水：入库 64、其他出库 17、拣货出库 2,493、库存调整 291（期初导入）。
//   - 入库/其他出库全部缺来源单号（81 条）——界面照实标「缺来源单号」，不编采购单号。
// 红线：只读；不改库存/不改阈值/不自动补货/不导出。

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecInventory = "inventory"

var cosINavInventoryIcon = lucide(`<path d="m7.5 4.27 9 5.15"/><path d="M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z"/><path d="m3.3 7 8.7 5 8.7-5"/><path d="M12 22V12"/>`)

type cosInvBalanceSummary struct {
	Total             int            `json:"total"`
	SkuCount          int            `json:"sku_count"`
	SpecCount         int            `json:"spec_count"`
	WarehouseCount    int            `json:"warehouse_count"`
	Warehouses        []string       `json:"warehouses"`
	UnitCount         int            `json:"unit_count"`
	ThresholdSet      int            `json:"threshold_set"`
	ThresholdCoverage float64        `json:"threshold_coverage"`
	ThresholdBreach   int            `json:"threshold_breach"`
	LowNonnegative    int            `json:"low_nonnegative"`
	Negative          int            `json:"negative"`
	NegativeRate      float64        `json:"negative_rate"`
	ZeroQuantityRows  int            `json:"zero_quantity_rows"`
	PositiveRows      int            `json:"positive_quantity_rows"`
	RiskCounts        map[string]int `json:"risk_counts"`
	SnapshotMin       string         `json:"snapshot_min"`
	SnapshotMax       string         `json:"snapshot_max"`
}

type cosInvCodeCount struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type cosInvMovementSummary struct {
	Total           int               `json:"total"`
	ByType          []cosInvCodeCount `json:"by_type"`
	ByReason        []cosInvCodeCount `json:"by_reason"`
	Warehouses      []string          `json:"warehouses"`
	DateMin         string            `json:"date_min"`
	DateMax         string            `json:"date_max"`
	MissingSourceNo int               `json:"missing_source_no"`
	MissingRemark   int               `json:"missing_remark"`
	MissingOperator int               `json:"missing_operator"`
}

type cosInvSummaryWrap struct {
	Balance  cosInvBalanceSummary   `json:"balance"`
	Movement *cosInvMovementSummary `json:"movement"`
}

type cosInvRow struct {
	ExternalID        string         `json:"external_id"`
	Status            string         `json:"status"`
	State             string         `json:"state"`
	StateLabel        string         `json:"state_label"`
	MovementTypeLabel string         `json:"movement_type_label"`
	ReasonLabel       string         `json:"reason_label"`
	Fields            map[string]any `json:"fields"`
}

type cosInvResp struct {
	View        string            `json:"view"`
	GeneratedAt string            `json:"generated_at"`
	Summary     cosInvSummaryWrap `json:"summary"`
	Rows        []cosInvRow       `json:"rows"`
	Total       int               `json:"total"`
	Limit       int               `json:"limit"`
	Offset      int               `json:"offset"`
	Caveats     []string          `json:"caveats"`
}

type cosInventoryState struct {
	tenant      string
	view        string // balance | movement
	risk        string // ""=全部 / negative / threshold_breach / low / zero / no_threshold / normal
	mtype       string // ""=全部 / INBOUND / OUTBOUND / PICKING_OUT / ADJUSTMENT
	data        *cosInvResp
	rows        []cosInvRow
	loading     bool
	moreLoading bool
	err         string
	moreErr     string
	gen         int
}

var cosInventorySt *cosInventoryState

func cosInventoryGet() *cosInventoryState {
	if cosInventorySt == nil {
		cosInventorySt = &cosInventoryState{view: "balance"}
	}
	if cosInventorySt.view == "" {
		cosInventorySt.view = "balance"
	}
	return cosInventorySt
}

// cosInventoryList 拉一页库存余额/流水（只读）。
func (c *cosClient) cosInventoryList(view, risk, mtype string, limit, offset int) (*cosInvResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if view != "balance" && view != "movement" {
		view = "balance"
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	vals := url.Values{}
	vals.Set("view", view)
	vals.Set("limit", strconv.Itoa(limit))
	vals.Set("offset", strconv.Itoa(offset))
	if view == "balance" && strings.TrimSpace(risk) != "" {
		vals.Set("risk", strings.TrimSpace(risk))
	}
	if view == "movement" && strings.TrimSpace(mtype) != "" {
		vals.Set("movement_type", strings.TrimSpace(mtype))
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin + "/inventory?" + vals.Encode()
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有库存数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "库存数据拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosInvResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) cosInventoryEnsure(s *cosPanel) {
	st := cosInventoryGet()
	if s == nil || s.client == nil || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.tenant == cur && st.data != nil {
		return
	}
	a.cosInventoryLoad(s, true)
}

// cosInventoryLoad 拉第一页（reset）或追加下一页（!reset）。租户/代号守卫旧响应不回写。
func (a *App) cosInventoryLoad(s *cosPanel, reset bool) {
	st := cosInventoryGet()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if !reset {
		if st.moreLoading || st.data == nil || len(st.rows) >= st.data.Total {
			return
		}
	}
	offset := 0
	if !reset {
		offset = len(st.rows)
	}
	st.gen++
	gen := st.gen
	view, risk, mtype := st.view, st.risk, st.mtype
	if reset {
		st.loading, st.err, st.moreErr = true, "", ""
		st.tenant, st.data, st.rows = cur, nil, nil
	} else {
		st.moreLoading, st.moreErr = true, ""
	}
	client := s.client
	go func() {
		d, err := client.cosInventoryList(view, risk, mtype, 50, offset)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			if reset {
				st.loading = false
				if err != nil {
					st.err, st.data, st.rows = err.Error(), nil, nil
					return
				}
				st.data, st.rows, st.err = d, append([]cosInvRow(nil), d.Rows...), ""
				return
			}
			st.moreLoading = false
			if err != nil {
				st.moreErr = err.Error()
				return
			}
			if d != nil {
				st.rows = append(st.rows, d.Rows...)
			}
		})
	}()
}

func (a *App) cosInventorySetView(s *cosPanel, view string) {
	st := cosInventoryGet()
	if view == st.view {
		return
	}
	st.view, st.risk, st.mtype = view, "", ""
	st.tenant, st.data, st.rows, st.err = "", nil, nil, ""
	a.cosInventoryLoad(s, true)
}

func (a *App) cosInventorySetRisk(s *cosPanel, risk string) {
	st := cosInventoryGet()
	if st.risk == risk {
		return
	}
	st.risk = risk
	st.tenant, st.data, st.rows, st.err = "", nil, nil, ""
	a.cosInventoryLoad(s, true)
}

func (a *App) cosInventorySetType(s *cosPanel, mt string) {
	st := cosInventoryGet()
	if st.mtype == mt {
		return
	}
	st.mtype = mt
	st.tenant, st.data, st.rows, st.err = "", nil, nil, ""
	a.cosInventoryLoad(s, true)
}

func (a *App) cosInventoryRefresh(s *cosPanel) {
	st := cosInventoryGet()
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosInventoryLoad(s, true)
}

// ---- 纯函数/小工具（测试靶）----

// cosDataNum map 里取数值（JSON number/int/字符串数字都吃；缺/坏返回 0）。
func cosDataNum(m map[string]any, k string) float64 {
	if m == nil {
		return 0
	}
	switch v := m[k].(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f
	}
	return 0
}

// cosDataCents 分（整数）→ int；四舍五入避免浮点误差。
func cosDataCents(m map[string]any, k string) int {
	return int(math.Round(cosDataNum(m, k)))
}

// cosDataQty 数量文本：去掉无意义小数（-256 / 91.833 / 3676.85）。
func cosDataQty(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func cosInvTypeCount(list []cosInvCodeCount, code string) int {
	for _, x := range list {
		if x.Code == code {
			return x.Count
		}
	}
	return 0
}

// cosInvBalanceStateLabel 余额状态中文（优先服务端 state_label；缺则按 state 兜底）。
func cosInvBalanceStateLabel(r cosInvRow) string {
	if s := strings.TrimSpace(r.StateLabel); s != "" {
		return s
	}
	switch strings.TrimSpace(r.State) {
	case "negative":
		return "负库存"
	case "low":
		return "达到预警阈值"
	case "zero":
		return "零库存（未设阈值）"
	case "no_threshold":
		return "未设阈值"
	case "normal":
		return "正常"
	}
	return "—"
}

// cosInvMovementTypeLabel 流水类型中文（优先服务端 label）。
func cosInvMovementTypeLabel(r cosInvRow) string {
	if s := strings.TrimSpace(r.MovementTypeLabel); s != "" {
		return s
	}
	switch strings.TrimSpace(cosStrField(r.Fields, "movement_type")) {
	case "INBOUND":
		return "入库"
	case "OUTBOUND":
		return "出库"
	case "PICKING_OUT":
		return "拣货出库"
	case "ADJUSTMENT":
		return "库存调整"
	}
	return "—"
}

func (a *App) cosInvCard(c *ui.Context, s *cosPanel, p *theme.Palette, key, label, value, sub string, danger bool) {
	ui.Column(c.Key(s.key("inv-card-"+key))).Shrink(0).MinWidth(150).Padding(8, 10).Gap(2).
		Radius(radiusSm).Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
		ink := p.Foreground
		if danger {
			ink = p.Destructive
		}
		ui.Text(c, value).FontSize(textBody).FontWeight(600).TextColor(ink).MaxLines(1)
		if sub != "" {
			ui.Text(c, sub).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
		}
	})
}

func (a *App) cosInvChip(c *ui.Context, s *cosPanel, p *theme.Palette, key, label string, active bool, onPick func()) {
	v := btnGhost
	if active {
		v = btnPrimary
	}
	if mgBtn(c.Key(s.key("inv-chip-"+key)), p, btnOpt{V: v, Sm: true, Label: label}).Shrink(0).Clicked() {
		onPick()
	}
}

func (a *App) cosInventoryContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosInventoryEnsure(s)
	st := cosInventoryGet()
	ui.Column(c.Key("cos-inventory")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		cosIAPageHead(c, p, "库存",
			"平谷-亚冷仓 · 库存余额与流水（只读；不改库存、不改阈值、不自动补货；不同单位不合计数量）")
		cosIATabBar(c, s, p, "inv-view", st.view, []cosIATab{
			{"balance", "库存余额"}, {"movement", "库存流水"},
		}, func(id string) { a.cosInventorySetView(s, id) })
		if st.err != "" && st.data == nil {
			ui.Column(c).Padding(12).Children(func() {
				cosErrLine(c, p, st.err)
				ui.Button(c.Key(s.key("inv-retry")), "重试").Shrink(0).OnClick(func() { a.cosInventoryRefresh(s) })
			})
			return
		}
		if st.data == nil || st.loading {
			cosLoadingLine(c, p)
			return
		}
		sum := st.data.Summary
		bal := sum.Balance
		if st.view == "balance" {
			ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(8).Padding(4, 12, 4, 12).Children(func() {
				a.cosInvCard(c, s, p, "total", "库存余额", itoa(bal.Total)+" 行",
					fmt.Sprintf("%d 个 SKU · %d 仓 · %d 单位", bal.SkuCount, bal.WarehouseCount, bal.UnitCount), false)
				a.cosInvCard(c, s, p, "neg", "负库存", itoa(bal.Negative)+" 行",
					fmt.Sprintf("占 %.1f%% · 先核账不自动补货", bal.NegativeRate), bal.Negative > 0)
				a.cosInvCard(c, s, p, "breach", "阈值触发", itoa(bal.ThresholdBreach)+" 行",
					fmt.Sprintf("非负低库存 %d + 负库存中已设阈值 %d", bal.LowNonnegative, bal.ThresholdBreach-bal.LowNonnegative), bal.ThresholdBreach > 0)
				a.cosInvCard(c, s, p, "cover", "阈值覆盖", fmt.Sprintf("%.1f%%", bal.ThresholdCoverage),
					fmt.Sprintf("%d / %d 行已设阈值", bal.ThresholdSet, bal.Total), false)
				a.cosInvCard(c, s, p, "zero", "零库存", itoa(bal.ZeroQuantityRows)+" 行",
					fmt.Sprintf("未设阈值 %d · 有货未设阈值 %d", bal.RiskCounts["zero"], bal.RiskCounts["no_threshold"]), false)
				a.cosInvCard(c, s, p, "normal", "正常", itoa(bal.RiskCounts["normal"])+" 行",
					"快照 "+bal.SnapshotMax, false)
			})
			ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(4, 12, 4, 12).Children(func() {
				chips := []struct {
					code, label string
					count       int
				}{
					{"", "全部", bal.Total},
					{"negative", "负库存", bal.Negative},
					{"threshold_breach", "阈值触发", bal.ThresholdBreach},
					{"low", "低库存（非负）", bal.LowNonnegative},
					{"zero", "零库存", bal.RiskCounts["zero"]},
					{"no_threshold", "有货未设阈值", bal.RiskCounts["no_threshold"]},
					{"normal", "正常", bal.RiskCounts["normal"]},
				}
				for _, ch := range chips {
					ch := ch
					a.cosInvChip(c, s, p, "risk-"+ch.code, ch.label+" "+itoa(ch.count), st.risk == ch.code, func() {
						a.cosInventorySetRisk(s, ch.code)
					})
				}
			})
		} else {
			mv := cosInvMovementSummary{}
			if sum.Movement != nil {
				mv = *sum.Movement
			}
			ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(8).Padding(4, 12, 4, 12).Children(func() {
				a.cosInvCard(c, s, p, "mtotal", "库存流水", itoa(mv.Total)+" 条",
					mv.DateMin+" ~ "+mv.DateMax, false)
				a.cosInvCard(c, s, p, "in", "入库 INBOUND", itoa(cosInvTypeCount(mv.ByType, "INBOUND"))+" 条",
					"采购入库 "+itoa(cosInvTypeCount(mv.ByReason, "PURCHASE_RECEIPT"))+" · 退货 "+itoa(cosInvTypeCount(mv.ByReason, "RETURN_RECEIPT")), false)
				a.cosInvCard(c, s, p, "out", "其他出库 OUTBOUND", itoa(cosInvTypeCount(mv.ByType, "OUTBOUND"))+" 条",
					"其他出库 "+itoa(cosInvTypeCount(mv.ByReason, "OTHER_ISSUE")), false)
				a.cosInvCard(c, s, p, "pick", "拣货出库", itoa(cosInvTypeCount(mv.ByType, "PICKING_OUT"))+" 条",
					"日常主出库 · 来源单号对应拣货单", false)
				a.cosInvCard(c, s, p, "adj", "库存调整", itoa(cosInvTypeCount(mv.ByType, "ADJUSTMENT"))+" 条",
					"期初导入（2026-12-09）", false)
				a.cosInvCard(c, s, p, "miss", "缺失", itoa(mv.MissingSourceNo)+" 条缺来源",
					fmt.Sprintf("缺备注 %d · 缺操作人 %d", mv.MissingRemark, mv.MissingOperator), mv.MissingSourceNo > 0)
			})
			ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(4, 12, 4, 12).Children(func() {
				chips := []struct {
					code, label string
					count       int
				}{
					{"", "全部", mv.Total},
					{"INBOUND", "入库", cosInvTypeCount(mv.ByType, "INBOUND")},
					{"OUTBOUND", "其他出库", cosInvTypeCount(mv.ByType, "OUTBOUND")},
					{"PICKING_OUT", "拣货出库", cosInvTypeCount(mv.ByType, "PICKING_OUT")},
					{"ADJUSTMENT", "库存调整", cosInvTypeCount(mv.ByType, "ADJUSTMENT")},
				}
				for _, ch := range chips {
					ch := ch
					a.cosInvChip(c, s, p, "type-"+ch.code, ch.label+" "+itoa(ch.count), st.mtype == ch.code, func() {
						a.cosInventorySetType(s, ch.code)
					})
				}
			})
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(4, 12, 10, 12).Children(func() {
				ui.Text(c, fmt.Sprintf("已加载 %d / 共 %d 条（快照 %s）", len(st.rows), st.data.Total, bal.SnapshotMax)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
				if len(st.rows) == 0 {
					cosEmptyLine(c, p, "当前筛选下没有数据")
				}
				for i := range st.rows {
					r := st.rows[i]
					if st.view == "balance" {
						a.cosInvBalanceRow(c, s, p, r)
					} else {
						a.cosInvMovementRow(c, s, p, r)
					}
				}
				if st.moreErr != "" {
					cosErrLine(c, p, st.moreErr)
				}
				if len(st.rows) < st.data.Total {
					if st.moreLoading {
						ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0)
					} else {
						ui.Button(c.Key(s.key("inv-more")), fmt.Sprintf("加载更多（%d / %d）", len(st.rows), st.data.Total)).
							Shrink(0).OnClick(func() { a.cosInventoryLoad(s, false) })
					}
				}
				if len(st.data.Caveats) > 0 {
					ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Gap(2).Children(func() {
						for i, cv := range st.data.Caveats {
							if i >= 3 {
								break
							}
							ui.Text(c, "· "+cv).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
						}
					})
				}
			})
		})
	})
}

func (a *App) cosInvBalanceRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosInvRow) {
	f := r.Fields
	qty := cosDataNum(f, "quantity")
	unit := cosStrField(f, "inventory_unit")
	th := cosDataNum(f, "warning_threshold")
	thText := "未设阈值"
	if th > 0 {
		thText = cosDataQty(th)
	}
	state := cosInvBalanceStateLabel(r)
	ink := p.MutedForeground
	if state == "负库存" {
		ink = p.Destructive
	}
	ui.Column(c).Key(s.key("inv-b-"+r.ExternalID)).FillWidth().Padding(8, 10).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(cosStrField(f, "goods_name"))).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, state).FontSize(textXs).FontWeight(600).TextColor(ink).Shrink(0).MaxLines(1)
		})
		ui.Text(c, orDash(cosStrField(f, "spec_summary"))+" · SKU "+orDash(cosStrField(f, "sku_code"))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		qtyInk := p.Foreground
		if qty < 0 {
			qtyInk = p.Destructive
		}
		ui.Text(c, fmt.Sprintf("数量 %s %s · 预警阈值 %s · %s·%s", cosDataQty(qty), unit, thText,
			orDash(cosStrField(f, "warehouse_name")), orDash(cosStrField(f, "location_name")))).
			FontSize(textXs).TextColor(qtyInk).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		ui.Text(c, "更新 "+orDash(cosStrField(f, "update_time"))+" · 余额 #"+r.ExternalID).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
	})
}

func (a *App) cosInvMovementRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosInvRow) {
	f := r.Fields
	before, after := cosDataNum(f, "quantity_before"), cosDataNum(f, "quantity_after")
	chg := cosDataNum(f, "quantity_change")
	unit := cosStrField(f, "inventory_unit")
	typ := cosInvMovementTypeLabel(r)
	src := cosStrField(f, "source_no")
	reason := strings.TrimSpace(r.ReasonLabel)
	if reason == "" {
		reason = strings.TrimSpace(cosStrField(f, "reason"))
	}
	if reason == "" {
		reason = "原因未填"
	}
	remark := cosStrField(f, "remark")
	chgText := "+" + cosDataQty(chg)
	if chg < 0 {
		chgText = cosDataQty(chg)
	}
	ui.Column(c).Key(s.key("inv-m-"+r.ExternalID)).FillWidth().Padding(8, 10).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, typ+" "+chgText+" "+unit).FontSize(textSm).FontWeight(600).
				TextColor(map[bool]ui.Color{true: p.Destructive, false: p.Foreground}[chg < 0]).
				Shrink(0).MaxLines(1)
			ui.Text(c, orDash(cosStrField(f, "create_time"))).FontSize(textXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).TextAlign(ui.End).MaxLines(1)
		})
		ui.Text(c, orDash(cosStrField(f, "goods_name"))+" · "+orDash(cosStrField(f, "spec_summary"))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		ui.Text(c, fmt.Sprintf("%s → %s %s · 操作人 %s · %s", cosDataQty(before), cosDataQty(after), unit,
			orDash(cosStrField(f, "operator_name")), orDash(cosStrField(f, "warehouse_name")))).
			FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		srcText := "来源单号 " + src
		srcInk := p.MutedForeground
		if src == "" {
			srcText = "缺来源单号（不能自动追溯上游单据；备注仅供参考）"
			srcInk = p.Destructive
		}
		ui.Text(c, srcText+" · "+reason).FontSize(textXs).TextColor(srcInk).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		if remark != "" {
			ui.Text(c, "备注："+remark).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
	})
}
