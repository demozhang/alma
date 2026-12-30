package app

// 库存中心 & 客户 360 页面守卫（2026-12-30，按运营梳理 5.12/8.6）：
//   - 渲染：余额/流水摘要与筛选、负库存/阈值分开、缺来源单号照实标；客户 360 身份/应收/订单 + 未接入清单；
//   - 客户端：inventory 查询参数（view/risk/movement_type/limit/offset）、objects 列表按客户过滤。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosDataTestPanel(tenant string) *cosPanel {
	return &cosPanel{
		client: &cosClient{tenant: tenant, role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "data-",
	}
}

func TestCosInventoryBalanceRender(t *testing.T) {
	old := cosInventorySt
	t.Cleanup(func() { cosInventorySt = old })
	cosInventorySt = &cosInventoryState{
		tenant: "TEN-X", view: "balance",
		rows: []cosInvRow{{
			ExternalID: "6983", State: "negative", StateLabel: "负库存",
			Fields: map[string]any{
				"goods_name": "测试商品", "spec_summary": "规格甲", "sku_code": "SKU1",
				"quantity": -256.0, "inventory_unit": "件", "warehouse_name": "平谷-亚冷仓",
				"location_name": "默认仓位", "update_time": "2026-12-30 10:00:00",
			},
		}},
		data: &cosInvResp{
			View: "balance",
			Summary: cosInvSummaryWrap{Balance: cosInvBalanceSummary{
				Total: 5477, SkuCount: 5477, WarehouseCount: 1, UnitCount: 11,
				ThresholdSet: 302, ThresholdCoverage: 5.5, ThresholdBreach: 103, LowNonnegative: 95,
				Negative: 239, NegativeRate: 4.4, ZeroQuantityRows: 4950,
				RiskCounts:  map[string]int{"negative": 239, "low": 95, "zero": 4927, "no_threshold": 17, "normal": 199},
				SnapshotMax: "2026-12-30 10:37:43",
			}},
			Rows: []cosInvRow{{
				ExternalID: "6983", State: "negative", StateLabel: "负库存",
				Fields: map[string]any{
					"goods_name": "测试商品", "spec_summary": "规格甲", "sku_code": "SKU1",
					"quantity": -256.0, "inventory_unit": "件", "warehouse_name": "平谷-亚冷仓",
					"location_name": "默认仓位", "update_time": "2026-12-30 10:00:00",
				},
			}},
			Total: 1, Caveats: []string{"只读快照；本页不改库存、不改预警阈值、不自动补货。"},
		},
	}
	panel := cosDataTestPanel("TEN-X")
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2200).Children(func() {
			a.cosInventoryContent(c, panel, themeLightForTest())
		})
	}, 1520, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"库存", "库存余额", "库存流水", "5477 行", "239 行", "103 行", "302 / 5477",
		"负库存 239", "阈值触发 103", "低库存（非负） 95", "零库存 4927", "正常 199",
		"测试商品", "规格甲", "SKU SKU1", "数量 -256 件", "未设阈值", "余额 #6983", "已加载 1 / 共 1 条",
		"只读快照", "不自动补货",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("库存余额渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}

func TestCosInventoryMovementRender(t *testing.T) {
	old := cosInventorySt
	t.Cleanup(func() { cosInventorySt = old })
	cosInventorySt = &cosInventoryState{
		tenant: "TEN-X", view: "movement", mtype: "INBOUND",
		rows: []cosInvRow{{
			ExternalID: "2305", MovementTypeLabel: "入库", ReasonLabel: "采购入库",
			Fields: map[string]any{
				"goods_name": "【石器时代】餐盒", "spec_summary": "伟盛750长方盒", "inventory_unit": "件",
				"quantity_before": 14.0, "quantity_change": 60.0, "quantity_after": 74.0,
				"source_no": "", "remark": "2026/12/23 伟盛750长方盒 60", "operator_name": "刘晨红",
				"warehouse_name": "平谷-亚冷仓", "create_time": "2026-12-23 10:02:53",
			},
		}},
		data: &cosInvResp{
			View: "movement",
			Summary: cosInvSummaryWrap{
				Balance: cosInvBalanceSummary{Total: 5477, SnapshotMax: "2026-12-30 10:37:43"},
				Movement: &cosInvMovementSummary{
					Total: 2865, DateMin: "2026-12-09 06:39:26", DateMax: "2026-12-30 10:37:43",
					ByType: []cosInvCodeCount{
						{Code: "PICKING_OUT", Label: "拣货出库", Count: 2493},
						{Code: "ADJUSTMENT", Label: "库存调整", Count: 291},
						{Code: "INBOUND", Label: "入库", Count: 64},
						{Code: "OUTBOUND", Label: "出库", Count: 17},
					},
					ByReason:        []cosInvCodeCount{{Code: "PURCHASE_RECEIPT", Label: "采购入库", Count: 63}, {Code: "RETURN_RECEIPT", Label: "退货入库", Count: 1}},
					MissingSourceNo: 81, MissingRemark: 2494,
				},
			},
			Rows: []cosInvRow{{
				ExternalID: "2305", MovementTypeLabel: "入库", ReasonLabel: "采购入库",
				Fields: map[string]any{
					"goods_name": "【石器时代】餐盒", "spec_summary": "伟盛750长方盒", "inventory_unit": "件",
					"quantity_before": 14.0, "quantity_change": 60.0, "quantity_after": 74.0,
					"source_no": "", "remark": "2026/12/23 伟盛750长方盒 60", "operator_name": "刘晨红",
					"warehouse_name": "平谷-亚冷仓", "create_time": "2026-12-23 10:02:53",
				},
			}},
			Total: 64, Caveats: []string{"库存流水 2865 条中缺来源单号 81 条"},
		},
	}
	panel := cosDataTestPanel("TEN-X")
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2200).Children(func() {
			a.cosInventoryContent(c, panel, themeLightForTest())
		})
	}, 1520, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"库存流水", "2865 条", "入库 INBOUND", "64 条", "其他出库 OUTBOUND", "17 条", "拣货出库", "库存调整",
		"缺来源单号", "入库 +60 件", "14 → 74 件", "刘晨红", "来源单号", "缺来源单号（不能自动追溯上游单据", "备注：", "已加载 1 / 共 64 条",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("库存流水渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}

func TestCosInventoryReconcileRender(t *testing.T) {
	old := cosInventorySt
	t.Cleanup(func() { cosInventorySt = old })
	cats := []cosInvRecCategory{
		{Code: "inbound_still_negative", Label: "有入库仍为负", Count: 3,
			Recommendation: "核对入库数量、出库及后续耗用，确认是入库少记还是实际超卖；先对账，不自动改库存。"},
		{Code: "opening_negative", Label: "期初导入即为负", Count: 2,
			Recommendation: "核对期初盘点/导入数据是否录错；确认后更正期初，再判断是否为实际超卖。"},
		{Code: "opening_insufficient", Label: "期初有记录仍为负", Count: 6,
			Recommendation: "期初有记录但仍被耗成负数：核对期初数量是否偏低、期间是否漏记入库或存在超卖；先对账再决定补录或盘亏。"},
		{Code: "missing_opening", Label: "缺期初/缺入库", Count: 228,
			Recommendation: "先查首条出库前是否有期初或采购入库未导入；确认无历史库存后，再按盘亏/超卖处理。"},
	}
	row := cosInvRecRow{
		BalanceID: "6209", ExternalID: "6209", GoodsName: "【烤五行】专属链接【TJF】",
		SpecSummary: "规格甲", SkuCode: "SKU-6209", InventoryUnit: "件", Quantity: -8,
		WarehouseName: "平谷-亚冷仓", LocationName: "默认仓位", UpdateTime: "2026-12-30 10:37:43",
		Category: "inbound_still_negative", CategoryLabel: "有入库仍为负",
		Recommendation: "核对入库数量、出库及后续耗用，确认是入库少记还是实际超卖；先对账，不自动改库存。",
		MovementCount:  4, InboundCount: 1, PickingCount: 3, InboundQuantity: 10,
		MissingSourceCount: 1,
		FirstMovement: &cosInvRecMovementEvidence{
			ExternalID: "M-PICK", MovementType: "PICKING_OUT", MovementLabel: "拣货出库",
			CreateTime: "2026-12-20 09:00:00", QuantityBefore: 0, QuantityChange: -5, QuantityAfter: -5,
			SourceNo: "PK-5", OperatorName: "张三",
		},
		LastMovement: &cosInvRecMovementEvidence{
			ExternalID: "M-IN", MovementType: "INBOUND", MovementLabel: "入库",
			CreateTime: "2026-12-23 10:02:53", QuantityBefore: -18, QuantityChange: 10, QuantityAfter: -8,
			SourceNo: "", SourceNoMiss: true, OperatorName: "刘晨红", Remark: "手工入库",
		},
	}
	rec := &cosInvRecResp{
		LedgerScope: "inventory_balance+inventory_movement",
		Summary: cosInvRecSummary{
			Negative: 239, ThresholdNegative: 8, Categories: cats,
			CategoryCounts: map[string]int{
				"inbound_still_negative": 3, "opening_negative": 2,
				"opening_insufficient": 6, "missing_opening": 228,
			},
			NegativeQtyByUnit: map[string]float64{"件": -2989, "包": -2, "箱": -1},
			SnapshotMax:       "2026-12-30 10:37:43",
			Movements: cosInvRecMovementSummary{
				Total: 2865, LinkedToActiveBalance: 2865, InboundCount: 64, InboundMissingSourceNo: 64,
				OutboundCount: 17, OutboundMissingSourceNo: 17,
			},
		},
		Categories: cats,
		Rows:       []cosInvRecRow{row},
		Total:      239, Limit: 50, Offset: 0,
		Caveats: []string{
			"本清单只核对 A 库存流水（inventory_balance + inventory_movement）；订单履约侧的发货/收货明细（shipment / shipment_item / receipt_item）不混入库存账。",
			"64 条入库和 17 条其他出库全部缺来源单号；WayLink 未提供采购单号/其他出库单号/批次/单价，本清单照实标缺，由仓管核账时补录，不自动编造。",
		},
	}
	cosInventorySt = &cosInventoryState{
		tenant: "TEN-X", view: "reconcile", recData: rec, recRows: rec.Rows,
	}
	panel := cosDataTestPanel("TEN-X")
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosInventoryContent(c, panel, themeLightForTest())
		})
	}, 1520, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"负库存核账", "只认 A 库存流水", "不改库存、不补期初/入库；Agent 自动建单研判、不改源端",
		"库存余额", "库存流水",
		"239 行", "阈值负库存 8 行", "3 个单位", "件 -2989 · 包 -2 · 箱 -1",
		"有入库仍为负", "期初导入即为负", "期初有记录仍为负", "缺期初/缺入库",
		"3 行", "2 行", "6 行", "228 行", "核对入库数量、出库/耗用", "核对期初导入是否录错",
		"源头单据缺口", "81 条缺来源单号", "入库 64 条（缺 64）· 其他出库 17 条（缺 17）",
		"全部 239", "有入库仍为负 3", "缺期初/缺入库 228",
		"【烤五行】专属链接【TJF】", "SKU SKU-6209", "数量 -8 件", "未设阈值", "余额 #6209",
		"核账建议：核对入库数量", "流水 4 笔：入库 1 · 其他出库 0 · 调整 0 · 拣货 3",
		"其中缺来源单号 1 笔", "首条流水：拣货出库 -5 件（0 → -5 件）",
		"最后流水：入库 +10 件（-18 → -8 件）", "缺来源单号", "备注：手工入库",
		"已加载 1 / 共 239 条（快照 2026-12-30 10:37:43）",
		"不混入库存账", "由仓管核账时补录，不自动编造",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("负库存核账渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}

func TestCosInventoryReconcileClient(t *testing.T) {
	var gotPath, gotCategory, gotQ, gotLimit, gotOffset string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		q := r.URL.Query()
		gotCategory, gotQ, gotLimit, gotOffset = q.Get("category"), q.Get("q"), q.Get("limit"), q.Get("offset")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"total":239,"limit":50,"offset":100,"summary":{"negative":239,"threshold_negative":8,"categories":[{"code":"inbound_still_negative","label":"有入库仍为负","count":3}],"movements":{"total":2865,"inbound_count":64,"inbound_missing_source_no":64,"outbound_count":17,"outbound_missing_source_no":17}},"rows":[{"balance_id":"6209","quantity":-8,"inventory_unit":"件","category":"inbound_still_negative","first_movement":{"external_id":"M1","movement_type":"INBOUND","movement_label":"入库","source_no_missing":true},"last_movement":null}]}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	d, err := c.cosInventoryReconcile("inbound_still_negative", "烤五行", 50, 100)
	if err != nil {
		t.Fatalf("cosInventoryReconcile err: %v", err)
	}
	if gotPath != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/inventory/reconcile" {
		t.Errorf("path = %q", gotPath)
	}
	if gotCategory != "inbound_still_negative" || gotQ != "烤五行" || gotLimit != "50" || gotOffset != "100" {
		t.Errorf("query = category%q q%q limit%q offset%q", gotCategory, gotQ, gotLimit, gotOffset)
	}
	if d == nil || d.Total != 239 || len(d.Rows) != 1 || d.Rows[0].BalanceID != "6209" {
		t.Fatalf("resp = %+v", d)
	}
	if d.Rows[0].FirstMovement == nil || !d.Rows[0].FirstMovement.SourceNoMiss || d.Rows[0].LastMovement != nil {
		t.Fatalf("movement evidence = %+v / %+v", d.Rows[0].FirstMovement, d.Rows[0].LastMovement)
	}
	if d.Summary.Negative != 239 || d.Summary.Movements.InboundMissingSourceNo != 64 {
		t.Fatalf("summary = %+v", d.Summary)
	}
}

func TestCosInvRecHelpers(t *testing.T) {
	if got := cosInvRecQtyByUnitText(map[string]float64{"箱": -1, "包": -2, "件": -2989}); got != "件 -2989 · 包 -2 · 箱 -1" {
		t.Errorf("qty by unit = %q", got)
	}
	if got := cosInvRecQtyByUnitText(nil); got != "无负库存" {
		t.Errorf("empty qty by unit = %q", got)
	}
	m := &cosInvRecMovementEvidence{
		MovementLabel: "入库", QuantityBefore: -18, QuantityChange: 10, QuantityAfter: -8,
		SourceNo: "", OperatorName: "刘晨红", CreateTime: "2026-12-23 10:02:53",
	}
	got := cosInvRecEvidenceText("件", m)
	for _, want := range []string{"入库 +10 件", "-18 → -8 件", "2026-12-23 10:02:53", "操作人 刘晨红", "缺来源单号"} {
		if !strings.Contains(got, want) {
			t.Errorf("evidence %q 缺 %q", got, want)
		}
	}
	if !cosInvRecSameMovement(&cosInvRecMovementEvidence{ExternalID: "M1"}, &cosInvRecMovementEvidence{ExternalID: "M1"}) {
		t.Error("same movement should be true")
	}
	if cosInvRecSameMovement(&cosInvRecMovementEvidence{ExternalID: "M1"}, &cosInvRecMovementEvidence{ExternalID: "M2"}) {
		t.Error("different movement should be false")
	}
	if cosInvRecSameMovement(nil, &cosInvRecMovementEvidence{ExternalID: "M1"}) {
		t.Error("nil movement should be false")
	}
}

func TestCosInventoryClientQueryParams(t *testing.T) {
	var gotView, gotRisk, gotType, gotLimit, gotOffset string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/inventory" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		gotView, gotRisk, gotType, gotLimit, gotOffset = q.Get("view"), q.Get("risk"), q.Get("movement_type"), q.Get("limit"), q.Get("offset")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"view":"movement","total":1,"limit":50,"offset":0,"summary":{"balance":{"total":1},"movement":{"total":1}},"rows":[{"external_id":"M1","movement_type_label":"入库","fields":{"movement_type":"INBOUND","quantity_change":5}}]}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	d, err := c.cosInventoryList("movement", "negative", "INBOUND", 50, 100)
	if err != nil {
		t.Fatalf("inventory list err: %v", err)
	}
	if gotView != "movement" || gotType != "INBOUND" || gotLimit != "50" || gotOffset != "100" {
		t.Errorf("query = view%q type%q limit%q offset%q", gotView, gotType, gotLimit, gotOffset)
	}
	if gotRisk != "" {
		t.Errorf("movement 查询不应带 risk，got %q", gotRisk)
	}
	if d == nil || d.Total != 1 || len(d.Rows) != 1 || d.Rows[0].ExternalID != "M1" {
		t.Fatalf("resp = %+v", d)
	}
	// balance 查询带 risk，且不带 movement_type
	if _, err := c.cosInventoryList("balance", "negative", "INBOUND", 50, 0); err != nil {
		t.Fatalf("balance list err: %v", err)
	}
	if gotRisk != "negative" || gotType != "" || gotView != "balance" {
		t.Errorf("balance query = view%q risk%q type%q，want view=balance risk=negative type 空", gotView, gotRisk, gotType)
	}
}

func TestCosCustomerPureHelpers(t *testing.T) {
	f := map[string]any{
		"status": "1", "node_type": "CUSTOMER", "customer_type": "ENTERPRISE",
		"allow_monthly_billing": "1", "monthly_billing_settlement_day": float64(15),
		"allow_cash_on_delivery": "1", "cash_on_delivery_due_days": float64(7),
		"allow_wechat_pay": "1", "credit_limit_cents": float64(15000000), "credit_occupied_cents": float64(5529700),
	}
	if got := cosCustStatusLabel("1"); !strings.Contains(got, "启用") {
		t.Errorf("status label = %q", got)
	}
	if got := cosCustNodeLabel("STORE"); got != "门店" {
		t.Errorf("node label = %q", got)
	}
	if got := cosCustTypeLabel("ENTERPRISE"); got != "企业客户" {
		t.Errorf("type label = %q", got)
	}
	st := cosCustSettlement(f)
	for _, want := range []string{"月结（每月 15 日结算）", "货到付款（账期 7 天）", "微信支付"} {
		if !strings.Contains(st, want) {
			t.Errorf("settlement = %q，缺 %q", st, want)
		}
	}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local)
	if !cosCustOverdue("2026-12-29", now) || cosCustOverdue("2026-12-30", now) || cosCustOverdue("", now) {
		t.Errorf("overdue 判定错")
	}
	recv := []cosObjectRow{
		{Fields: map[string]any{"outstanding_amount_cents": float64(50000), "receivable_amount_cents": float64(100000), "collected_amount_cents": float64(50000), "due_date": "2026-12-01"}},
		{Fields: map[string]any{"outstanding_amount_cents": float64(30000), "receivable_amount_cents": float64(30000), "collected_amount_cents": float64(0), "due_date": "2027-01-20"}},
	}
	out, overdue, billed, collected, overdueN := cosCustRecvStats(recv, now)
	if out != 80000 || overdue != 50000 || billed != 130000 || collected != 50000 || overdueN != 1 {
		t.Errorf("recv stats = out%d overdue%d billed%d collected%d n%d", out, overdue, billed, collected, overdueN)
	}
	orders := []cosObjectRow{
		{Fields: map[string]any{"fulfillment_status": "SHIPPED", "order_time": "2026-12-29 10:00:00"}},
		{Fields: map[string]any{"fulfillment_status": "SIGNED", "order_time": "2026-12-30 10:00:00"}},
		{Fields: map[string]any{"fulfillment_status": "CANCELLED", "order_time": "2026-12-28 10:00:00"}},
	}
	open, signed := cosCustOrderStats(orders)
	if open != 1 || signed != 1 {
		t.Errorf("order stats = open%d signed%d，want 1/1", open, signed)
	}
	sorted := cosCustOrdersSorted(orders)
	if cosStrField(sorted[0].Fields, "order_time") != "2026-12-30 10:00:00" {
		t.Errorf("sorted first = %v", sorted[0].Fields)
	}
}

func TestCosCustomersRenderDetailAndList(t *testing.T) {
	old := cosCustomersSt
	t.Cleanup(func() { cosCustomersSt = old })
	cust := cosObjectRow{ExternalID: "W0036", Fields: map[string]any{
		"customer_name": "二胖家", "customer_code": "W0036", "status": "1", "node_type": "CUSTOMER",
		"customer_type": "ENTERPRISE", "allow_monthly_billing": "1", "monthly_billing_settlement_day": float64(15),
		"credit_limit_cents": float64(15000000), "credit_occupied_cents": float64(5529700),
		"sales_rep": "", "region": "", "delivery_days": "周一,周二",
	}}
	list := &cosObjectListResp{Total: 1, Objects: []cosObjectRow{cust}}
	panel := cosDataTestPanel("TEN-X")
	a := &App{}

	// 详情
	cosCustomersSt = &cosCustomersState{
		tenant: "TEN-X", list: list, selected: "W0036", cur: &cust,
		orders: &cosObjectListResp{Total: 23, Objects: []cosObjectRow{
			{ExternalID: "10885", Fields: map[string]any{
				"order_no": "2614206537589134-01", "detail_id": "10885", "goods_name": "测试餐巾纸",
				"planned_ship_date": "2026-12-31", "fulfillment_status": "PICKED", "amount_cents": float64(12345),
				"order_time": "2026-12-30 08:15:14",
			}},
		}},
		recv: &cosObjectListResp{Total: 1, Objects: []cosObjectRow{
			{ExternalID: "R1", Fields: map[string]any{
				"receivable_no": "7226123061710982", "billing_period": "2026-12-01", "due_date": "2020-01-01",
				"status": "PENDING_COLLECTION", "receivable_amount_cents": float64(100000),
				"outstanding_amount_cents": float64(50000), "collected_amount_cents": float64(50000),
			}},
		}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2200).Children(func() {
			a.cosCustomersContent(c, panel, themeLightForTest())
		})
	}, 1520, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"客户 360", "二胖家 · W0036", "身份与结算", "启用（源端 status=1）", "月结（每月 15 日结算）",
		"信用额度", "¥150,000.00", "应收未回款", "¥500.00", "逾期未回款", "1 笔逾期", "¥1,000.00", "已开票", "未接入",
		"未签收/未取消", "单号 2614206537589134-01（行号 10885）", "测试餐巾纸", "已拣货", "¥123.45",
		"在库 / 可售 / 预占", "投诉 / 赔付历史", "最近订单",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("客户 360 详情缺 %q\n--- texts ---\n%s", want, texts)
		}
	}

	// 列表（未选中）
	cosCustomersSt = &cosCustomersState{tenant: "TEN-X", list: list}
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(900).Children(func() {
			a.cosCustomersContent(c, panel, themeLightForTest())
		})
	}, 1220, 920)
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	for _, want := range []string{"客户 360", "共 1 个客户/门店", "二胖家", "W0036", "查看 360"} {
		if !strings.Contains(texts2, want) {
			t.Errorf("客户列表缺 %q\n--- texts ---\n%s", want, texts2)
		}
	}
}

func TestCosObjectListClient(t *testing.T) {
	var gotPath, gotLimit, gotQ, gotCustomer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		q := r.URL.Query()
		gotLimit, gotQ, gotCustomer = q.Get("limit"), q.Get("q"), q.Get("customer")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"total":1,"objects":[{"external_id":"W0036","fields":{"customer_name":"二胖家","customer_code":"W0036"}}]}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	d, err := c.cosObjectList("order", "SO-1", "二胖家", 200)
	if err != nil {
		t.Fatalf("cosObjectList err: %v", err)
	}
	if gotPath != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/objects/order" {
		t.Errorf("path = %q", gotPath)
	}
	if gotLimit != "200" || gotQ != "SO-1" || gotCustomer != "二胖家" {
		t.Errorf("query = limit%q q%q customer%q", gotLimit, gotQ, gotCustomer)
	}
	if d == nil || d.Total != 1 || len(d.Objects) != 1 || cosStrField(d.Objects[0].Fields, "customer_name") != "二胖家" {
		t.Fatalf("resp = %+v", d)
	}
}
