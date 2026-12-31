package app

// 库存中心（只读原生页，2026-12-30 按《运营梳理1.0》5.12 + 库存入库/出库数据察看落地）：
//
// 数据源（既有接口，只读）：
//   GET /v1/tenants/{t}/app-plugins/shengbao-waylink/inventory?view=balance|movement
//       &risk=&movement_type=&limit=&offset=
//   GET .../inventory/reconcile?category=&q=&limit=&offset=  （负库存核账）
//   → 余额：summary.balance{total/sku_count/threshold_set/threshold_breach/negative/...}
//     流水：summary.movement{by_type/by_reason/date_min/date_max/missing_source_no/...}
//     核账：按 A 库存流水把负库存分成 4 类，逐条给首/末流水证据、核账建议与来源缺口。
// 口径（2026-12-30 实测 prod/local 一致）：
//   - 余额 5,477 行、1 仓（平谷-亚冷仓）、11 单位；不能跨单位合计数量。
//   - 负库存 239 与阈值触发 103（95 非负低库存 + 8 负库存）是两份独立清单，不混。
//   - 流水：入库 64、其他出库 17、拣货出库 2,493、库存调整 291（期初导入）。
//   - 入库/其他出库全部缺来源单号（81 条）——界面照实标「缺来源单号」，不编采购单号。
//   - 负库存核账 4 类：有入库仍为负 3、期初导入即为负 2、期初有记录仍为负 6、缺期初/缺入库 228。
//     订单履约侧 shipment/shipment_item/receipt_item 不混入库存账。
// 红线：只读；不改库存/不改阈值/不补期初或入库/不自动补货/不派单/不导出。

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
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

type cosInvRecCategory struct {
	Code           string `json:"code"`
	Label          string `json:"label"`
	Count          int    `json:"count"`
	Recommendation string `json:"recommendation"`
}

type cosInvRecMovementEvidence struct {
	ExternalID     string  `json:"external_id"`
	MovementType   string  `json:"movement_type"`
	MovementLabel  string  `json:"movement_label"`
	Reason         string  `json:"reason"`
	ReasonLabel    string  `json:"reason_label"`
	CreateTime     string  `json:"create_time"`
	QuantityBefore float64 `json:"quantity_before"`
	QuantityChange float64 `json:"quantity_change"`
	QuantityAfter  float64 `json:"quantity_after"`
	SourceNo       string  `json:"source_no"`
	SourceNoMiss   bool    `json:"source_no_missing"`
	OperatorName   string  `json:"operator_name"`
	Remark         string  `json:"remark"`
}

type cosInvRecMovementSummary struct {
	Total                   int               `json:"total"`
	LinkedToActiveBalance   int               `json:"linked_to_active_balance"`
	Unlinked                int               `json:"unlinked"`
	ByType                  []cosInvCodeCount `json:"by_type"`
	InboundCount            int               `json:"inbound_count"`
	InboundMissingSourceNo  int               `json:"inbound_missing_source_no"`
	OutboundCount           int               `json:"outbound_count"`
	OutboundMissingSourceNo int               `json:"outbound_missing_source_no"`
}

type cosInvRecSummary struct {
	Negative          int                      `json:"negative"`
	ThresholdNegative int                      `json:"threshold_negative"`
	Warehouses        []string                 `json:"warehouses"`
	Categories        []cosInvRecCategory      `json:"categories"`
	CategoryCounts    map[string]int           `json:"category_counts"`
	NegativeQtyByUnit map[string]float64       `json:"negative_qty_by_unit"`
	SnapshotMax       string                   `json:"snapshot_max"`
	Movements         cosInvRecMovementSummary `json:"movements"`
}

type cosInvRecRow struct {
	BalanceID          string                     `json:"balance_id"`
	ExternalID         string                     `json:"external_id"`
	SkuCode            string                     `json:"sku_code"`
	GoodsName          string                     `json:"goods_name"`
	SpecSummary        string                     `json:"spec_summary"`
	SpecDisplay        string                     `json:"spec_display"`
	InventoryUnit      string                     `json:"inventory_unit"`
	Quantity           float64                    `json:"quantity"`
	WarningThreshold   float64                    `json:"warning_threshold"`
	ThresholdSet       bool                       `json:"threshold_set"`
	WarehouseName      string                     `json:"warehouse_name"`
	LocationName       string                     `json:"location_name"`
	UpdateTime         string                     `json:"update_time"`
	Category           string                     `json:"category"`
	CategoryLabel      string                     `json:"category_label"`
	Recommendation     string                     `json:"recommendation"`
	MovementCount      int                        `json:"movement_count"`
	InboundCount       int                        `json:"inbound_count"`
	OutboundCount      int                        `json:"outbound_count"`
	AdjustmentCount    int                        `json:"adjustment_count"`
	PickingCount       int                        `json:"picking_count"`
	InboundQuantity    float64                    `json:"inbound_quantity"`
	OutboundQuantity   float64                    `json:"outbound_quantity"`
	AdjustmentQuantity float64                    `json:"adjustment_quantity"`
	PickingQuantity    float64                    `json:"picking_quantity"`
	MissingSourceCount int                        `json:"missing_source_count"`
	FirstMovement      *cosInvRecMovementEvidence `json:"first_movement"`
	LastMovement       *cosInvRecMovementEvidence `json:"last_movement"`
}

type cosInvRecResp struct {
	GeneratedAt string              `json:"generated_at"`
	LedgerScope string              `json:"ledger_scope"`
	Summary     cosInvRecSummary    `json:"summary"`
	Categories  []cosInvRecCategory `json:"categories"`
	Rows        []cosInvRecRow      `json:"rows"`
	Total       int                 `json:"total"`
	Limit       int                 `json:"limit"`
	Offset      int                 `json:"offset"`
	Caveats     []string            `json:"caveats"`
}

type cosInventoryState struct {
	tenant           string
	view             string // balance | movement | reconcile
	risk             string // ""=全部 / negative / threshold_breach / low / zero / no_threshold / normal
	mtype            string // ""=全部 / INBOUND / OUTBOUND / PICKING_OUT / ADJUSTMENT
	recCategory      string // ""=全部 / inbound_still_negative / opening_negative / opening_insufficient / missing_opening
	recQInput        string // 核账搜索输入框当前值
	recQ             string // 已提交的核账搜索词
	recWarehouse     string // 核账仓库精确筛选（后端 warehouse 真参数；""=全部）
	recMissingSource bool   // 核账只看有缺来源单号的负库存行（后端 missing_source 真参数）
	qInput           string // 余额/流水搜索输入框当前值
	q                string // 已提交的余额/流水搜索词
	reason           string // 流水原因筛选（真实 reason 参数；""=全部）
	warehouse        string // 仓库筛选（余额/流水真实 warehouse 参数；""=全部）
	dateFrom         string // 流水日期起（create_time[:10]）
	dateTo           string // 流水日期止
	data             *cosInvResp
	rows             []cosInvRow
	recData          *cosInvRecResp
	recRows          []cosInvRecRow
	loading          bool
	moreLoading      bool
	err              string
	moreErr          string
	gen              int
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

// cosInventoryList 拉一页库存余额/流水（只读；旧签名兼容，等价于不带 q/reason/仓库/日期筛选）。
func (c *cosClient) cosInventoryList(view, risk, mtype string, limit, offset int) (*cosInvResp, error) {
	return c.cosInventoryListFiltered(view, risk, mtype, "", "", "", "", "", limit, offset)
}

// cosInventoryListFiltered 拉一页库存余额/流水（只读；全部走既有 /inventory 真参数）。
func (c *cosClient) cosInventoryListFiltered(view, risk, mtype, q, reason, warehouse, dateFrom, dateTo string, limit, offset int) (*cosInvResp, error) {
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
	if s := strings.TrimSpace(q); s != "" {
		vals.Set("q", s)
	}
	if view == "movement" && strings.TrimSpace(reason) != "" {
		vals.Set("reason", strings.TrimSpace(reason))
	}
	if s := strings.TrimSpace(warehouse); s != "" {
		vals.Set("warehouse", s)
	}
	if view == "movement" {
		if s := strings.TrimSpace(dateFrom); s != "" {
			vals.Set("date_from", s)
		}
		if s := strings.TrimSpace(dateTo); s != "" {
			vals.Set("date_to", s)
		}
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

// cosInventoryReconcile 拉一页负库存核账清单（只读；A 库存流水口径）。
func (c *cosClient) cosInventoryReconcile(category, q string, limit, offset int) (*cosInvRecResp, error) {
	return c.cosInventoryReconcileMore(category, q, "", false, limit, offset)
}

// cosInventoryReconcileMore 在旧签名的 category/q 之外再带后端真参数 warehouse（仓库精确）
// 与 missing_source（只看有缺来源单号的负库存行）；空/false 不传，旧调用行为不变。
func (c *cosClient) cosInventoryReconcileMore(category, q, warehouse string, missingSource bool, limit, offset int) (*cosInvRecResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	vals := url.Values{}
	vals.Set("limit", strconv.Itoa(limit))
	vals.Set("offset", strconv.Itoa(offset))
	if strings.TrimSpace(category) != "" {
		vals.Set("category", strings.TrimSpace(category))
	}
	if strings.TrimSpace(q) != "" {
		vals.Set("q", strings.TrimSpace(q))
	}
	if strings.TrimSpace(warehouse) != "" {
		vals.Set("warehouse", strings.TrimSpace(warehouse))
	}
	if missingSource {
		vals.Set("missing_source", "true")
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/inventory/reconcile?" + vals.Encode()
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
		return nil, cosErrf(resp.StatusCode, "负库存核账拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosInvRecResp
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
	hasData := st.data != nil
	if st.view == "reconcile" {
		hasData = st.recData != nil
	}
	// 出错后保留错误态，等用户点「重试」；否则每帧都会自动重拉一次。
	if st.tenant == cur && (hasData || st.err != "") {
		return
	}
	a.cosInventoryLoad(s, true)
}

// cosInventoryLoad 拉第一页（reset）或追加下一页（!reset）。租户/代号守卫旧响应不回写。
func (a *App) cosInventoryLoad(s *cosPanel, reset bool) {
	a.cosInventoryLoadMode(s, reset, false)
}

// cosInventoryLoadMode 拉第一页（reset）或追加下一页（!reset）。keep=true 时保留旧数据
// 直到新响应回来整体替换（顶栏刷新用）；筛选切换仍按 reset 清空避免旧筛选串新标题。
func (a *App) cosInventoryLoadMode(s *cosPanel, reset, keep bool) {
	st := cosInventoryGet()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	if st.view == "reconcile" {
		a.cosInventoryLoadReconcileMode(s, reset, keep)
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
	q, reason, warehouse, dateFrom, dateTo := st.q, st.reason, st.warehouse, st.dateFrom, st.dateTo
	if reset {
		st.loading, st.err, st.moreErr = true, "", ""
		st.tenant = cur
		if !keep {
			st.data, st.rows = nil, nil
		}
	} else {
		st.moreLoading, st.moreErr = true, ""
	}
	client := s.client
	go func() {
		d, err := client.cosInventoryListFiltered(view, risk, mtype, q, reason, warehouse, dateFrom, dateTo, 50, offset)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			if reset {
				st.loading = false
				if err != nil {
					st.err = err.Error()
					if !keep {
						st.data, st.rows = nil, nil
					}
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

// cosInventoryLoadReconcile 拉一页负库存核账；与余额/流水共用代数守卫，旧响应不回写。
func (a *App) cosInventoryLoadReconcile(s *cosPanel, reset bool) {
	a.cosInventoryLoadReconcileMode(s, reset, false)
}

func (a *App) cosInventoryLoadReconcileMode(s *cosPanel, reset, keep bool) {
	st := cosInventoryGet()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if !reset {
		if st.moreLoading || st.recData == nil || len(st.recRows) >= st.recData.Total {
			return
		}
	}
	offset := 0
	if !reset {
		offset = len(st.recRows)
	}
	st.gen++
	gen := st.gen
	category, q := st.recCategory, st.recQ
	warehouse, missingSource := st.recWarehouse, st.recMissingSource
	if reset {
		st.loading, st.err, st.moreErr = true, "", ""
		st.moreLoading = false
		st.tenant = cur
		if !keep {
			st.recData, st.recRows = nil, nil
			st.data, st.rows = nil, nil
		}
	} else {
		st.moreLoading, st.moreErr = true, ""
	}
	client := s.client
	go func() {
		d, err := client.cosInventoryReconcileMore(category, q, warehouse, missingSource, 50, offset)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			if reset {
				st.loading = false
				if err != nil {
					st.err = err.Error()
					if !keep {
						st.recData, st.recRows = nil, nil
					}
					return
				}
				st.recData, st.recRows, st.err = d, append([]cosInvRecRow(nil), d.Rows...), ""
				return
			}
			st.moreLoading = false
			if err != nil {
				st.moreErr = err.Error()
				return
			}
			if d != nil {
				st.recRows = append(st.recRows, d.Rows...)
			}
		})
	}()
}

func (a *App) cosInventorySetView(s *cosPanel, view string) {
	st := cosInventoryGet()
	if view != "balance" && view != "movement" && view != "reconcile" {
		return
	}
	if view == st.view {
		return
	}
	st.view, st.risk, st.mtype = view, "", ""
	st.recCategory, st.recQ, st.recQInput = "", "", ""
	st.recWarehouse, st.recMissingSource = "", false
	st.qInput, st.q, st.reason, st.warehouse, st.dateFrom, st.dateTo = "", "", "", "", "", ""
	st.tenant, st.data, st.rows, st.recData, st.recRows, st.err, st.moreErr = "", nil, nil, nil, nil, "", ""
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

func (a *App) cosInventorySetRecCategory(s *cosPanel, category string) {
	st := cosInventoryGet()
	if st.recCategory == category {
		return
	}
	st.recCategory = category
	st.tenant, st.recData, st.recRows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosInventoryLoadReconcile(s, true)
}

func (a *App) cosInventorySetRecSearch(s *cosPanel) {
	st := cosInventoryGet()
	st.recQ = strings.TrimSpace(st.recQInput)
	st.tenant, st.recData, st.recRows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosInventoryLoadReconcile(s, true)
}

func (a *App) cosInventorySetRecWarehouse(s *cosPanel, warehouse string) {
	st := cosInventoryGet()
	if st.recWarehouse == warehouse {
		return
	}
	st.recWarehouse = warehouse
	st.tenant, st.recData, st.recRows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosInventoryLoadReconcile(s, true)
}

func (a *App) cosInventoryToggleRecMissingSource(s *cosPanel) {
	st := cosInventoryGet()
	st.recMissingSource = !st.recMissingSource
	st.tenant, st.recData, st.recRows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosInventoryLoadReconcile(s, true)
}

// cosInventoryDatesOK 流水日期筛选格式校验：空或 YYYY-MM-DD（与订单日筛选同口径）。
func cosInventoryDatesOK(st *cosInventoryState) bool {
	if st == nil {
		return true
	}
	df, dt := strings.TrimSpace(st.dateFrom), strings.TrimSpace(st.dateTo)
	return (df == "" || cosDateIsValid(df)) && (dt == "" || cosDateIsValid(dt))
}

// cosInventoryApplyFilters 应用余额/流水搜索 + 仓库 + 原因 + 日期筛选（全部是既有后端真参数）。
func (a *App) cosInventoryApplyFilters(s *cosPanel) {
	st := cosInventoryGet()
	st.q = strings.TrimSpace(st.qInput)
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	cosWBISel.id = ""
	a.cosInventoryLoad(s, true)
}

func (a *App) cosInventoryRefresh(s *cosPanel) {
	st := cosInventoryGet()
	// 顶栏刷新：保留当前表格内容，仅置 loading（顶栏刷新按钮显示 spinner），成功后整体替换。
	st.err, st.moreErr = "", ""
	if st.view == "reconcile" {
		a.cosInventoryLoadReconcileMode(s, true, true)
		return
	}
	a.cosInventoryLoadMode(s, true, true)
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
	card := ui.Column(c.Key(s.key("inv-card-"+key))).Shrink(0).MinWidth(150).Padding(8, 10).Gap(2)
	if !cosWBEmbeddedModule {
		card.Radius(radiusSm).Border(1, p.Border).Background(p.Card)
	} else {
		card.Padding(5, 6, 6, 2)
	}
	card.Children(func() {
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
		sub := "平谷-亚冷仓 · 库存余额与流水（只读；不改库存、不改阈值、不自动补货；不同单位不合计数量）"
		if st.view == "reconcile" {
			sub = "平谷-亚冷仓 · 负库存核账（只读；只认 A 库存流水；不改库存、不补期初/入库；Agent 自动建单研判、不改源端）"
		}
		cosIAPageHead(c, p, "库存", sub)
		cosIATabBar(c, s, p, "inv-view", st.view, []cosIATab{
			{"balance", "库存余额"}, {"movement", "库存流水"}, {"reconcile", "负库存核账"},
		}, func(id string) { a.cosInventorySetView(s, id) })
		if st.view == "reconcile" {
			a.cosInventoryReconcileContent(c, s, p)
			return
		}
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
		// 本帧快照：chip 的 mgBtn(...).Clicked() 在帧构建中途触发 onPick（如 cosInventorySetRisk
		// 清空 st.data/st.rows），后续渲染若再读 st.data 会空指针 panic（WASM 下整窗宕机）。
		// 2026-12-30 库存页点筛选 chip 整体卡死根因；此后本函数只认 data 快照。
		data := st.data
		sum := data.Summary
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
				ui.Text(c, fmt.Sprintf("已加载 %d / 共 %d 条（快照 %s）", len(st.rows), data.Total, bal.SnapshotMax)).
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
				if len(st.rows) < data.Total {
					if st.moreLoading {
						ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0)
					} else {
						ui.Button(c.Key(s.key("inv-more")), fmt.Sprintf("加载更多（%d / %d）", len(st.rows), data.Total)).
							Shrink(0).OnClick(func() { a.cosInventoryLoad(s, false) })
					}
				}
				if len(data.Caveats) > 0 {
					ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Gap(2).Children(func() {
						for i, cv := range data.Caveats {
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

// ---- 负库存核账（只读）----

func cosInvRecSignedQty(v float64) string {
	if v > 0 {
		return "+" + cosDataQty(v)
	}
	return cosDataQty(v)
}

func cosInvRecQtyByUnitText(byUnit map[string]float64) string {
	if len(byUnit) == 0 {
		return "无负库存"
	}
	units := make([]string, 0, len(byUnit))
	for unit := range byUnit {
		units = append(units, unit)
	}
	sort.Strings(units)
	parts := make([]string, 0, len(units))
	for _, unit := range units {
		parts = append(parts, strings.TrimSpace(unit)+" "+cosDataQty(byUnit[unit]))
	}
	return strings.Join(parts, " · ")
}

func cosInvRecCategoryHint(code string) string {
	switch strings.TrimSpace(code) {
	case "inbound_still_negative":
		return "核对入库数量、出库/耗用"
	case "opening_negative":
		return "核对期初导入是否录错"
	case "opening_insufficient":
		return "核对期初偏低/漏入库/超卖"
	case "missing_opening":
		return "先查漏导期初或采购入库"
	}
	return "按流水证据逐条核对"
}

func cosInvRecCountsText(r cosInvRecRow) string {
	return fmt.Sprintf("流水 %d 笔：入库 %d · 其他出库 %d · 调整 %d · 拣货 %d",
		r.MovementCount, r.InboundCount, r.OutboundCount, r.AdjustmentCount, r.PickingCount)
}

func cosInvRecEvidenceText(unit string, m *cosInvRecMovementEvidence) string {
	if m == nil {
		return "无流水记录"
	}
	label := strings.TrimSpace(m.MovementLabel)
	if label == "" {
		label = strings.TrimSpace(m.MovementType)
	}
	if label == "" {
		label = "未知流水"
	}
	unit = strings.TrimSpace(unit)
	unitSpace := ""
	if unit != "" {
		unitSpace = " " + unit
	}
	source := "缺来源单号"
	if !m.SourceNoMiss && strings.TrimSpace(m.SourceNo) != "" {
		source = "来源单号 " + strings.TrimSpace(m.SourceNo)
	}
	text := fmt.Sprintf("%s %s%s（%s → %s%s）· %s · 操作人 %s · %s",
		label, cosInvRecSignedQty(m.QuantityChange), unitSpace,
		cosDataQty(m.QuantityBefore), cosDataQty(m.QuantityAfter), unitSpace,
		orDash(m.CreateTime), orDash(m.OperatorName), source)
	if remark := strings.TrimSpace(m.Remark); remark != "" {
		text += " · 备注：" + remark
	}
	return text
}

func cosInvRecSameMovement(a, b *cosInvRecMovementEvidence) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.TrimSpace(a.ExternalID) != "" && a.ExternalID == b.ExternalID
}

func cosInvAgentKindTotal(sm cosAgentImproveTaskSummary, code string) int {
	for _, k := range sm.ByKind {
		if k.Code == code {
			return k.Count
		}
	}
	return 0
}

// cosInventoryAgentStrip 把 Agent 自动处理接进负库存核账页：展示真实巡检/AI 进度，
// 并让 owner/运营从问题页直接触发「巡检 + AI 研判」或跳去看逐条研判；只读账号只看进度与结果。
// 红线不变：Agent 只自动建单/研判/调本地优先级/回读闭单，不改库存/期初/来源单号。
func (a *App) cosInventoryAgentStrip(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosAgentImproveEnsure(s)
	ag := cosAgentImproveGet()
	canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
	ui.Column(c).FillWidth().Shrink(0).Margin(4, 12, 2, 12).Padding(8, 10).Radius(radiusSm).
		Border(1, p.Border).Background(p.Muted.Alpha(0.25)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "Agent 自动处理").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "库存核账 + 源单补录").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		switch {
		case ag.data != nil:
			sm := ag.data.Summary
			invN := cosInvAgentKindTotal(sm.Tasks, "inventory_reconcile")
			srcN := cosInvAgentKindTotal(sm.Tasks, "source_doc_missing")
			ui.Text(c, fmt.Sprintf("工作项 %d（待处理 %d · 已关闭 %d）· 库存核账 %d · 源单补录 %d",
				sm.Tasks.Total, sm.Tasks.Open, sm.Tasks.Closed, invN, srcN)).
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
			ai := sm.AI
			line := ""
			if ai.Available {
				line = fmt.Sprintf("AI 已研判 %d / %d", ai.Analyzed, ai.Open)
				if ai.Pending > 0 {
					line += fmt.Sprintf(" · 待研判 %d", ai.Pending)
				} else if ai.Open > 0 {
					line += " · 已全覆盖"
				}
				if ai.CandidateFound > 0 {
					line += fmt.Sprintf(" · 候选来源单号 %d 条待人工确认", ai.CandidateFound)
				}
				if h := ai.ByConfidence["high"]; h > 0 {
					line += fmt.Sprintf(" · 高置信 %d", h)
				}
			} else {
				line = "AI 暂不可用，巡检建单与回读闭单照常"
				if msg := strings.TrimSpace(ai.Message); msg != "" {
					line += "（" + msg + "）"
				}
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(1, 0, 0, 0)
			if lr := sm.LastRun; lr != nil {
				ui.Text(c, fmt.Sprintf("上次巡检 %s：新增 %d · 更新 %d · 自动闭单 %d",
					lr.AtLabel, lr.Opened, lr.Updated, lr.Closed)).
					FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(1, 0, 0, 0)
			}
		case strings.TrimSpace(ag.err) != "":
			ui.Text(c, "Agent 处理进度暂不可用，可先查看已有研判结果。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		default:
			ui.Text(c, "正在读取 Agent 处理进度…").FontSize(textXs).
				TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		}
		ui.Text(c, "自动查证据、建工作项、调优先级、回读闭单；改库存、补期初/入库、回写来源单号仍需人工确认并在 WayLink 源端处理。").
			FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Margin(6, 0, 0, 0).Children(func() {
			if canOperate {
				if ag.data != nil {
					if ag.data.Summary.AI.Available && ag.data.Summary.AI.Pending > 0 {
						lbl := fmt.Sprintf("补齐 AI 研判（待 %d）", ag.data.Summary.AI.Pending)
						if ag.analyzing {
							lbl = fmt.Sprintf("AI 研判中 %d/%d", ag.aiCovered, ag.aiOpen)
						}
						if mgBtn(c.Key(s.key("inv-agent-ai")), p, btnOpt{
							V: btnOutlineSm, Sm: true, Label: lbl, Disabled: ag.analyzing || ag.running,
						}).Shrink(0).Clicked() {
							a.cosAgentImproveAnalyzeAll(s)
						}
					}
				}
				lbl := "让 Agent 处理"
				if ag.running {
					lbl = "Agent 处理中…"
				}
				if mgBtn(c.Key(s.key("inv-agent-run")), p, btnOpt{
					V: btnPrimary, Sm: true, Label: lbl, Disabled: ag.running || ag.analyzing,
				}).Shrink(0).Tooltip("立即重读库存快照与流水：建/更新工作项，并对首批待处理项做 AI 证据研判").Clicked() {
					a.cosAgentImproveRunNow(s)
				}
			}
			if mgBtn(c.Key(s.key("inv-agent-open")), p, btnOpt{
				V: btnGhost, Sm: true, Label: "查看库存核账研判",
			}).Shrink(0).Tooltip("打开「全部任务 → Agent 改进」，只看库存核账工作项").Clicked() {
				a.cosInventoryOpenAgent(s)
			}
		})
		if canOperate {
			if msg := strings.TrimSpace(ag.runErr); msg != "" {
				ui.Text(c, "Agent 处理失败："+msg).FontSize(textXs).TextColor(p.Destructive).Wrap().Margin(3, 0, 0, 0)
			}
			if msg := strings.TrimSpace(ag.analyzeErr); msg != "" {
				ui.Text(c, "AI 研判失败："+msg).FontSize(textXs).TextColor(p.Destructive).Wrap().Margin(3, 0, 0, 0)
			}
		}
	})
}

// cosInventoryOpenAgent 从库存页直达「全部任务 → Agent 改进」的库存核账待处理视图。
func (a *App) cosInventoryOpenAgent(s *cosPanel) {
	a.cosAgentImproveOpenQueue(s, "inventory_reconcile")
}

func (a *App) cosInventoryReconcileContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosInventoryGet()
	if st.err != "" && st.recData == nil {
		ui.Column(c).Padding(12).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Button(c.Key(s.key("inv-rec-retry")), "重试").Shrink(0).OnClick(func() { a.cosInventoryRefresh(s) })
		})
		return
	}
	if st.recData == nil || st.loading {
		cosLoadingLine(c, p)
		return
	}
	a.cosInventoryAgentStrip(c, s, p)
	rec := st.recData
	sum := rec.Summary
	cats := sum.Categories
	if len(cats) == 0 {
		cats = rec.Categories
	}
	mv := sum.Movements
	sourceGap := mv.InboundMissingSourceNo + mv.OutboundMissingSourceNo
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(8).Padding(4, 12, 4, 12).Children(func() {
		a.cosInvCard(c, s, p, "rec-neg", "负库存", itoa(sum.Negative)+" 行",
			"阈值负库存 "+itoa(sum.ThresholdNegative)+" 行 · 先核账，不自动改库存", sum.Negative > 0)
		a.cosInvCard(c, s, p, "rec-qty", "负库存数量（分单位）", itoa(len(sum.NegativeQtyByUnit))+" 个单位",
			cosInvRecQtyByUnitText(sum.NegativeQtyByUnit)+" · 不跨单位合计", len(sum.NegativeQtyByUnit) > 0)
		for _, cat := range cats {
			a.cosInvCard(c, s, p, "rec-cat-card-"+cat.Code, cat.Label, itoa(cat.Count)+" 行",
				cosInvRecCategoryHint(cat.Code), cat.Count > 0)
		}
		a.cosInvCard(c, s, p, "rec-source", "源头单据缺口", itoa(sourceGap)+" 条缺来源单号",
			fmt.Sprintf("入库 %d 条（缺 %d）· 其他出库 %d 条（缺 %d）",
				mv.InboundCount, mv.InboundMissingSourceNo, mv.OutboundCount, mv.OutboundMissingSourceNo), sourceGap > 0)
	})
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(4, 12, 4, 12).Children(func() {
		chips := []cosInvRecCategory{{Code: "", Label: "全部", Count: sum.Negative}}
		chips = append(chips, cats...)
		for _, ch := range chips {
			ch := ch
			a.cosInvChip(c, s, p, "rec-"+ch.Code, ch.Label+" "+itoa(ch.Count), st.recCategory == ch.Code, func() {
				a.cosInventorySetRecCategory(s, ch.Code)
			})
		}
	})
	// 更多筛选：仓库精确 + 只看有缺来源单号（均为后端 reconcile 真参数；汇总口径保持全量）。
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Padding(4, 12, 4, 12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "仓库").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		a.cosInvChip(c, s, p, "rec-wh-all", "全部仓库", st.recWarehouse == "", func() {
			a.cosInventorySetRecWarehouse(s, "")
		})
		for _, wh := range sum.Warehouses {
			wh := wh
			a.cosInvChip(c, s, p, "rec-wh-"+wh, wh, st.recWarehouse == wh, func() {
				a.cosInventorySetRecWarehouse(s, wh)
			})
		}
		cosOrcaChip(c, s, p, "rec-missing-source", "只看缺来源单号", st.recMissingSource, func() {
			a.cosInventoryToggleRecMissingSource(s)
		})
	})
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 12, 4, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		in := ui.TextInput(c.Key(s.key("inv-rec-q")), &st.recQInput).Grow(1).MinWidth(0).
			Placeholder("搜商品名 / SKU / 余额 ID，如：6983、烤五行")
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Composing() {
				return false
			}
			if kbSFormat(k.Mods, k.Key) != "Enter" {
				return false
			}
			if text := strings.TrimSpace(k.Text()); text != "" {
				st.recQInput = text
			}
			a.cosInventorySetRecSearch(s)
			return true
		})
		if mgBtn(c.Key(s.key("inv-rec-search")), p, btnOpt{V: btnPrimary, Sm: true, Label: "搜索"}).Shrink(0).Clicked() {
			a.cosInventorySetRecSearch(s)
		}
		if strings.TrimSpace(st.recQ) != "" {
			if mgBtn(c.Key(s.key("inv-rec-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清除搜索"}).Shrink(0).Clicked() {
				st.recQInput = ""
				a.cosInventorySetRecSearch(s)
			}
		}
	})
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 12, 10, 12).Children(func() {
			loaded := fmt.Sprintf("已加载 %d / 共 %d 条（快照 %s）", len(st.recRows), rec.Total, sum.SnapshotMax)
			if strings.TrimSpace(st.recQ) != "" {
				loaded += " · 搜索：" + st.recQ
			}
			if strings.TrimSpace(st.recWarehouse) != "" {
				loaded += " · 仓库：" + st.recWarehouse
			}
			if st.recMissingSource {
				loaded += " · 只看缺来源单号"
			}
			ui.Text(c, loaded).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
			if len(st.recRows) == 0 {
				cosEmptyLine(c, p, "当前筛选下没有负库存")
			}
			for i := range st.recRows {
				a.cosInvRecRow(c, s, p, st.recRows[i])
			}
			if st.moreErr != "" {
				cosErrLine(c, p, st.moreErr)
			}
			if len(st.recRows) < rec.Total {
				if st.moreLoading {
					ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0)
				} else {
					ui.Button(c.Key(s.key("inv-rec-more")), fmt.Sprintf("加载更多（%d / %d）", len(st.recRows), rec.Total)).
						Shrink(0).OnClick(func() { a.cosInventoryLoadReconcile(s, false) })
				}
			}
			if len(rec.Caveats) > 0 {
				ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Gap(2).Children(func() {
					for _, cv := range rec.Caveats {
						ui.Text(c, "· "+cv).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
					}
				})
			}
		})
	})
}

func (a *App) cosInvRecRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosInvRecRow) {
	unit := strings.TrimSpace(r.InventoryUnit)
	thText := "未设阈值"
	if r.WarningThreshold > 0 {
		thText = "阈值 " + cosDataQty(r.WarningThreshold)
	}
	ui.Column(c).Key(s.key("inv-rec-"+orDash(r.BalanceID))).FillWidth().Padding(8, 10).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(r.GoodsName)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, orDash(r.CategoryLabel)).FontSize(textXs).FontWeight(600).TextColor(p.Destructive).
				Shrink(0).MaxLines(1)
		})
		ui.Text(c, orDash(r.SpecSummary)+" · SKU "+orDash(r.SkuCode)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		ui.Text(c, fmt.Sprintf("数量 %s %s · %s · %s·%s", cosDataQty(r.Quantity), unit, thText,
			orDash(r.WarehouseName), orDash(r.LocationName))).
			FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		ui.Text(c, "更新 "+orDash(r.UpdateTime)+" · 余额 #"+orDash(r.BalanceID)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
		if strings.TrimSpace(r.Recommendation) != "" {
			ui.Text(c, "核账建议："+r.Recommendation).FontSize(textXs).TextColor(p.Foreground).
				Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		}
		ui.Text(c, cosInvRecCountsText(r)).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		if r.MissingSourceCount > 0 {
			ui.Text(c, fmt.Sprintf("其中缺来源单号 %d 笔（入库/其他出库无法追上游单据）", r.MissingSourceCount)).
				FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
		ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(6, 8).Radius(radiusSm).
			Background(p.Muted.Alpha(0.25)).Gap(2).Children(func() {
			evidenceColor := p.MutedForeground
			if r.FirstMovement == nil && r.LastMovement == nil {
				ui.Text(c, "无库存流水记录：没有可核对的入库/出库证据，需仓管核查是否漏同步或补录。").
					FontSize(textXs).TextColor(p.Destructive).MaxLines(2).Wrap()
				return
			}
			if cosInvRecSameMovement(r.FirstMovement, r.LastMovement) {
				ui.Text(c, "唯一流水："+cosInvRecEvidenceText(unit, r.FirstMovement)).
					FontSize(textXs).TextColor(evidenceColor).MaxLines(2).Wrap()
				return
			}
			if r.FirstMovement != nil {
				ui.Text(c, "首条流水："+cosInvRecEvidenceText(unit, r.FirstMovement)).
					FontSize(textXs).TextColor(evidenceColor).MaxLines(2).Wrap()
			}
			if r.LastMovement != nil {
				ui.Text(c, "最后流水："+cosInvRecEvidenceText(unit, r.LastMovement)).
					FontSize(textXs).TextColor(evidenceColor).MaxLines(2).Wrap()
			}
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
