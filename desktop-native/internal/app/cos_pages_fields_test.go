package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 订单：业务日/only_blocked 真参数；详情对象用 external_id 精确取；金额/应收真实字段与掩码/缺失边界。
func TestCosOrderProgressFiltersAndRealMoneyFields(t *testing.T) {
	var gotQuery string
	var gotExternal string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/alerts/order-progress"):
			gotQuery = r.URL.RawQuery
			fmt.Fprint(w, `{"total_orders":2,"filtered_total":1,"generated_at":"2026-12-31T01:00:00Z","orders":[{"external_id":"X-1","order_no":"SO-1","blocker_count":2,"rule_hits":[{"rule":"R5","title":"缺客户名","severity":"warn"}]}]}`)
		case strings.HasSuffix(r.URL.Path, "/objects/order"):
			gotExternal = r.URL.Query().Get("external_id")
			fmt.Fprint(w, `{"objects":[{"external_id":"X-1","fields":{"amount_cents":123450,"receivable_amount_cents":50000,"unit_price_cents":50,"planned_ship_date":"2026-12-31"}}],"total":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X"}
	pv, err := c.orderProgressFiltered(20, 0, "", "", "2026-12-01", "2026-12-31", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"date_from=2026-12-01", "date_to=2026-12-31", "only_blocked=true"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("order-progress 查询缺 %q：%s", want, gotQuery)
		}
	}
	if pv.GeneratedAt == "" || len(pv.Orders) != 1 || pv.Orders[0].BlockerCount != 2 {
		t.Fatalf("order-progress 字段解析不对：%+v", pv)
	}
	obj, err := c.cosOrderObjectOf("X-1")
	if err != nil {
		t.Fatal(err)
	}
	if gotExternal != "X-1" {
		t.Errorf("对象详情应以 external_id 精确取，got %q", gotExternal)
	}
	if got := cosOCObjMoneyText(obj, "amount_cents"); !strings.Contains(got, "1,234.50") {
		t.Errorf("金额应取 amount_cents 真实值，got %q", got)
	}
	if got := cosOCObjMoneyText(obj, "receivable_amount_cents"); !strings.Contains(got, "500.00") {
		t.Errorf("应收应取真实值，got %q", got)
	}
	if got := cosOCObjMoneyText(obj, "missing"); got != "未提供" {
		t.Errorf("缺失字段应为未提供，got %q", got)
	}
	if got := cosOCObjMoneyText(map[string]any{"amount_cents": "***"}, "amount_cents"); got != "未显示（无权限）" {
		t.Errorf("掩码不应显示为金额，got %q", got)
	}
}

// 库存：搜索/原因/仓库/日期走真实 /inventory 参数；余额不带 reason/日期；日期格式纯函数。
func TestCosInventoryFilteredParams(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"view":"movement","rows":[],"total":0,"summary":{}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X"}
	if _, err := c.cosInventoryListFiltered("movement", "", "PICKING_OUT", "拣货", "PICKING_OUT", "平谷-亚冷仓", "2026-12-01", "2026-12-31", 50, 0); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"movement_type=PICKING_OUT", "q=", "reason=PICKING_OUT", "warehouse=", "date_from=2026-12-01", "date_to=2026-12-31"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("库存流水查询缺 %q：%s", want, gotQuery)
		}
	}
	if _, err := c.cosInventoryListFiltered("balance", "negative", "", "餐盒", "", "平谷-亚冷仓", "2026-12-01", "2026-12-31", 50, 0); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"reason=", "date_from=", "date_to=", "movement_type="} {
		if strings.Contains(gotQuery, bad) {
			t.Errorf("余额查询不应带 %q：%s", bad, gotQuery)
		}
	}
	for _, want := range []string{"risk=negative", "q=", "warehouse="} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("余额查询缺 %q：%s", want, gotQuery)
		}
	}
	st := &cosInventoryState{dateFrom: "2026-12-01", dateTo: "2026-12-31"}
	if !cosInventoryDatesOK(st) {
		t.Error("合法日期应通过")
	}
	st.dateTo = "12/31"
	if cosInventoryDatesOK(st) {
		t.Error("非法日期应拒绝")
	}
}
