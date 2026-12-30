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
