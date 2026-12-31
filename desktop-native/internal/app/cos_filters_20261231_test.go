package app

// 2026-12-31 订单/库存筛选扩展的前端守卫：
//   - order-progress：customer/goods/rule 真参数由列表发往后端；金额（整数分）与下单数量
//     在列表行展示，缺失/掩码照实区分。
//   - inventory/reconcile：warehouse/missing_source 真参数 + 仓库/缺来源筛选 UI。

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosOrderProgressFiltersSendQueryAndParseColumns(t *testing.T) {
	var gotPath string
	var gotQ map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		q := r.URL.Query()
		gotQ = map[string]string{
			"customer": q.Get("customer"), "goods": q.Get("goods"), "rule": q.Get("rule"),
			"only_blocked": q.Get("only_blocked"), "fulfillment_status": q.Get("fulfillment_status"),
			"limit": q.Get("limit"),
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total_orders":4,"filtered_total":1,"orders":[{
			"external_id":"SH-1","order_no":"SH-1","customer":"客户甲","goods":"汤勺",
			"amount_cents":10050,"quantity":12,
			"rule_hits":[{"rule":"R4","title":"卡点","severity":"warn"}]},
			{"external_id":"SH-2","amount_hidden":true,"quantity_hidden":true}]}`))
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	d, err := c.orderProgressFilteredMore(20, 0, "PICKED", "", "", "", true, "客户甲", "汤勺", "r4")
	if err != nil {
		t.Fatalf("orderProgressFilteredMore err: %v", err)
	}
	if gotPath != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/alerts/order-progress" {
		t.Errorf("path = %q", gotPath)
	}
	for k, want := range map[string]string{
		"customer": "客户甲", "goods": "汤勺", "rule": "R4", "only_blocked": "true",
		"fulfillment_status": "PICKED", "limit": "20",
	} {
		if gotQ[k] != want {
			t.Errorf("query %s = %q, want %q (all=%v)", k, gotQ[k], want, gotQ)
		}
	}
	if d == nil || len(d.Orders) != 2 {
		t.Fatalf("resp = %+v", d)
	}
	o := d.Orders[0]
	if o.AmountCents == nil || *o.AmountCents != 10050 || o.Quantity == nil || *o.Quantity != 12 {
		t.Fatalf("amount/quantity not decoded: %+v", o)
	}
	if got := cosOrderAmountText(o); got != "¥100.50" {
		t.Errorf("amount text = %q", got)
	}
	if got := cosOrderQuantityText(o); got != "12" {
		t.Errorf("quantity text = %q", got)
	}
	hidden := d.Orders[1]
	if !hidden.AmountHidden || !hidden.QuantityHidden || hidden.AmountCents != nil || hidden.Quantity != nil {
		t.Fatalf("hidden flags = %+v", hidden)
	}
	if got := cosOrderAmountText(hidden); got != "已隐藏" {
		t.Errorf("hidden amount text = %q", got)
	}
	if got := cosOrderQuantityText(hidden); got != "已隐藏" {
		t.Errorf("hidden quantity text = %q", got)
	}
	if got := cosOrderAmountText(cosOrderRow{}); got != "未提供" {
		t.Errorf("missing amount text = %q", got)
	}
	if got := cosOrderQuantityText(cosOrderRow{}); got != "未提供" {
		t.Errorf("missing quantity text = %q", got)
	}
}

func TestCosWorkbenchOrdersNewFiltersAndAmountRows(t *testing.T) {
	rows := cosWBOOrdersFixture()
	amount := int64(10050)
	qty := 12.0
	rows[0].AmountCents, rows[0].Quantity = &amount, &qty
	rows[1].AmountHidden, rows[1].QuantityHidden = true, true
	env := cosWBOSetup(t, "owner", rows)
	tt := cosWBORender(t, env)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"金额 ¥100.50 · 数量 12", "金额 已隐藏 · 数量 已隐藏",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("订单列表缺 %q\n%s", want, texts)
		}
	}

	// 设置三个新筛选后点搜索：真实 query 带 customer/goods/rule（rule 大写），只留命中单。
	st := cosOCSt
	st.list.customer, st.list.goods, st.list.ruleFilter = "石器", "热敏", "r5"
	cosListSyncPrev(&st.list.customer)
	cosListSyncPrev(&st.list.goods)
	cosListSyncPrev(&st.list.ruleFilter)
	tt.Frame()
	if rs := tt.FindAll("搜索"); len(rs) > 0 {
		sort.Slice(rs, func(i, j int) bool { return rs[i].Y < rs[j].Y })
		rr := rs[0]
		tt.ClickAt(rr.X+rr.W/2, rr.Y+rr.H/2)
	} else {
		t.Fatalf("找不到搜索按钮")
	}
	tt.Frame()
	cosWaitFor(t, "三项筛选返回第一单", func() bool {
		s2 := cosOCSt
		return s2 != nil && s2.list != nil && !s2.list.busy &&
			len(s2.list.rows) == 1 && s2.list.rows[0].ExternalID == "2187949303009118-01"
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "2187949303009118-01") || strings.Contains(texts, "2207431441499136-03") {
		t.Errorf("客户/商品/规则筛选结果不对\n%s", texts)
	}
	customers, goods, rules := env.rt.filterSnapshot()
	if !cosContainsString(customers, "石器") || !cosContainsString(goods, "热敏") || !cosContainsString(rules, "R5") {
		t.Errorf("新筛选应走真实参数，实际 customer=%v goods=%v rule=%v", customers, goods, rules)
	}

	// 清除：新筛选一并清空并回到全部订单。
	if err := tt.Click("清除"); err != nil {
		t.Fatalf("click 清除: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "清除新筛选恢复全部", func() bool {
		s2 := cosOCSt
		return s2 != nil && s2.list != nil && !s2.list.busy && len(s2.list.rows) == 2 &&
			s2.list.customer == "" && s2.list.goods == "" && s2.list.ruleFilter == ""
	})
}

func TestCosInventoryReconcileMoreClientAndUI(t *testing.T) {
	old := cosInventorySt
	t.Cleanup(func() { cosInventorySt = old })

	// 客户端：warehouse / missing_source 是真 query 参数，warehouses 来自真实响应。
	var gotQ map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		gotQ = map[string]string{
			"category": q.Get("category"), "q": q.Get("q"), "warehouse": q.Get("warehouse"),
			"missing_source": q.Get("missing_source"), "limit": q.Get("limit"), "offset": q.Get("offset"),
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total":1,"limit":50,"offset":0,"summary":{"negative":2,"warehouses":["北仓","南仓"],"categories":[]},"rows":[]}`))
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	d, err := c.cosInventoryReconcileMore("inbound_still_negative", "烤五行", "北仓", true, 50, 0)
	if err != nil {
		t.Fatalf("cosInventoryReconcileMore err: %v", err)
	}
	for k, want := range map[string]string{
		"category": "inbound_still_negative", "q": "烤五行", "warehouse": "北仓",
		"missing_source": "true", "limit": "50", "offset": "0",
	} {
		if gotQ[k] != want {
			t.Errorf("query %s = %q, want %q (all=%v)", k, gotQ[k], want, gotQ)
		}
	}
	if d == nil || len(d.Summary.Warehouses) != 2 || d.Summary.Warehouses[1] != "南仓" {
		t.Fatalf("warehouses not decoded: %+v", d)
	}

	// 页面：仓库 chips + 只看缺来源单号 + 已加载筛选说明；点击写回 state 并触发重拉。
	rec := &cosInvRecResp{
		Summary: cosInvRecSummary{
			Negative: 2, Warehouses: []string{"北仓", "南仓"},
			NegativeQtyByUnit: map[string]float64{"件": -2}, SnapshotMax: "2026-12-30 10:00:00",
		},
		Total: 1,
		Rows:  []cosInvRecRow{{BalanceID: "B-1", GoodsName: "烤五行", Quantity: -2, WarehouseName: "平谷-亚冷仓"}},
	}
	cosInventorySt = &cosInventoryState{
		tenant: "TEN-X", view: "reconcile", recData: rec, recRows: rec.Rows,
		recWarehouse: "北仓", recMissingSource: true,
	}
	panel := cosDataTestPanel("TEN-X")
	a := &App{}
	render := func() *ui.Tester {
		tt := ui.NewTester(func(ctx *ui.Context) {
			ui.Column(ctx).Width(1500).Height(2400).Children(func() {
				a.cosInventoryContent(ctx, panel, themeLightForTest())
			})
		}, 1520, 2420)
		tt.Frame()
		return tt
	}
	tt := render()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"全部仓库", "北仓", "南仓", "只看缺来源单号",
		"已加载 1 / 共 1 条（快照 2026-12-30 10:00:00） · 仓库：北仓 · 只看缺来源单号",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("核账页缺 %q\n%s", want, texts)
		}
	}

	// 点「只看缺来源单号」翻转并重拉。
	if err := tt.Click("只看缺来源单号"); err != nil {
		t.Fatalf("click 只看缺来源单号: %v", err)
	}
	tt.Frame()
	if st := cosInventoryGet(); st.recMissingSource {
		t.Errorf("missing_source chip 应翻转成 false")
	}
	// 重新种入一页，点仓库 chip → 写回 recWarehouse，并清掉旧页（等待重拉）。
	cosInventorySt = &cosInventoryState{
		tenant: "TEN-X", view: "reconcile", recData: rec, recRows: rec.Rows, recWarehouse: "北仓",
	}
	tt = render()
	if err := tt.Click("南仓"); err != nil {
		t.Fatalf("click 南仓: %v", err)
	}
	tt.Frame()
	if st := cosInventoryGet(); st.recWarehouse != "南仓" {
		t.Errorf("warehouse chip 应写回 recWarehouse=南仓，实际 %q", st.recWarehouse)
	}
	// 切换视图清空核账筛选。
	cosInventorySt.recWarehouse, cosInventorySt.recMissingSource = "南仓", true
	a.cosInventorySetView(panel, "balance")
	if st := cosInventoryGet(); st.recWarehouse != "" || st.recMissingSource {
		t.Errorf("切视图未清核账筛选: warehouse=%q missing=%v", st.recWarehouse, st.recMissingSource)
	}
}
