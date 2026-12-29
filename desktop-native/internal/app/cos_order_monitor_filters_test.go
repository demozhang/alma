package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestCosOrderProgressDateFromToParams 后端 date_from/date_to/q 真的透传（真值钉死）。
func TestCosOrderProgressDateFromToParams(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		got = r.URL.Query()
		fmt.Fprint(w, `{"total_orders":0,"filtered_total":0,"limit":20,"offset":0,"business_day":"2026-12-29","orders":[]}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-S"}
	if _, err := c.orderProgressFiltered(20, 0, "", "门店甲", "2026-12-01", "2026-12-29", false); err != nil {
		t.Fatalf("orderProgressFiltered: %v", err)
	}
	if got.Get("q") != "门店甲" || got.Get("date_from") != "2026-12-01" || got.Get("date_to") != "2026-12-29" {
		t.Fatalf("params not passed: %v", got)
	}
	// 不带日期时不传参数
	if _, err := c.orderProgress(20, 0, "", "", false); err != nil {
		t.Fatalf("orderProgress: %v", err)
	}
	if got.Get("date_from") != "" || got.Get("date_to") != "" || got.Get("q") != "" {
		t.Fatalf("empty params should not be sent: %v", got)
	}
}

func TestCosOMFilterSigInactiveEmpty(t *testing.T) {
	st := &cosOrderMonitorState{}
	if sig := cosOMFilterSig(st); sig != "" {
		t.Fatalf("inactive sig should be empty, got %q", sig)
	}
	st.filters.Search = "订单"
	if sig := cosOMFilterSig(st); sig != "订单||" {
		t.Fatalf("active sig wrong: %q", sig)
	}
}

// TestCosOrderMonitorFilterBarRender 订单监控筛选条渲染守卫：
// 日期预设 + 搜索 + 清空 + 生效范围说明；主文案无英文残留；筛选激活不触发网络（fetchedSig 对齐）。
// TestCosOrderMonitorFilterBarRender 订单监控筛选条渲染守卫：
// 日期预设 + 搜索 + 清空 + 生效范围说明；主文案无英文残留。清空后触发按后端参数重拉
// （httptest 接住三个端点，不真网络）。
func TestCosOrderMonitorFilterBarRender(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"orders":[],"total_orders":0,"filtered_total":0,"limit":100,"offset":0,"business_day":"2026-12-29"}`)
	}))
	defer srv.Close()
	old := cosOrderMonitorSt
	st := &cosOrderMonitorState{
		tenant:    "TEN-X",
		brief:     &cosOMBrief{},
		workflows: &cosOMWorkflows{Counts: map[string]int{"in_progress": 1}},
		progress:  &cosOrderProgress{TotalOrders: 1, FilteredTotal: 1, BusinessDay: "2026-12-29"},
		filters:   cosListFilterState{Search: "门店甲", DatePreset: cosDatePresetLast7, DateFrom: "2026-12-23", DateTo: "2026-12-29"},
	}
	st.fetchedSig = cosOMFilterSig(st)
	cosOrderMonitorSt = st
	t.Cleanup(func() { cosOrderMonitorSt = old })
	cosListTextPrev = map[*string]string{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(1600).Children(func() {
			(&App{}).cosOrderMonitorContent(c, panel, themeLightForTest())
		})
	}, 1220, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "om filters", texts, []string{
		"日期", "今天", "昨天", "近 7 天", "近 30 天", "自定义",
		"搜索", "清空筛选",
		"筛选对「全链路看板 / 流程 / 订单列表」生效（走后端参数）；今日结论、报警与动态没有筛选参数，仍按今天全量。",
		"全链路看板只有单日参数，日期范围时看板仍按今天口径。",
	})
	cosBatch2NoLeak(t, "om filters", texts, []string{
		"date_from", "date_to", "order-lifecycle", "only_blocked", "{", "}", "fetchedSig",
	})
	// 清空筛选按钮点击后 filters 归零
	if err := tt.Click("清空筛选"); err != nil {
		t.Fatalf("click 清空筛选: %v", err)
	}
	tt.Frame()
	if cosOrderMonitorSt.filters.cosListActive() {
		t.Fatalf("filters not cleared: %+v", cosOrderMonitorSt.filters)
	}
}

// TestCosOrderListFilterRender 订单进度列表筛选行渲染守卫：状态 + 搜索 + 业务日起止 + 清空。
func TestCosOrderListFilterRender(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"total_orders":0,"filtered_total":0,"limit":20,"offset":0,"business_day":"2026-12-29","orders":[]}`)
	}))
	defer srv.Close()
	cosListTextPrev = map[*string]string{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	st := &cosOrderListState{limit: 20, status: "PENDING", q: "单号", dateFrom: "2026-12-01", dateTo: "2026-12-29"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(600).Children(func() {
			a.cosOrderListFilter(c, panel, themeLightForTest(), st, "orders-tab")
		})
	}, 1120, 620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "order list filter", texts, []string{
		"待处理", "搜索", "清空筛选", "业务日筛选走后端日期参数，不是本地过滤",
	})
	cosBatch2NoLeak(t, "order list filter", texts, []string{
		"date_from", "date_to", "fulfillment_status", "PENDING", "{", "}",
	})
	if err := tt.Click("清空筛选"); err != nil {
		t.Fatalf("click clear: %v", err)
	}
	tt.Frame()
	if st.q != "" || st.status != "" || st.dateFrom != "" || st.dateTo != "" {
		t.Fatalf("order list filters not cleared: %+v", st)
	}
}
