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

// TestCosWLListFilteredParams 工作账本多维筛选参数全部透传（后端真值钉死）。
func TestCosWLListFilteredParams(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		got = r.URL.Query()
		fmt.Fprint(w, `{"items":[],"total":0,"count":0,"view":"all"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X"}
	_, err := c.cosWLListFilteredFor("TEN-X", "all", "active", "订单", "business_date",
		"2026-12-01", "2026-12-29", "小张", "R4", "manual", "SIGNED", 100)
	if err != nil {
		t.Fatalf("cosWLListFilteredFor: %v", err)
	}
	want := map[string]string{
		"view": "all", "status": "active", "q": "订单", "date_field": "business_date",
		"date_from": "2026-12-01", "date_to": "2026-12-29", "owner": "小张",
		"rule_id": "R4", "category": "manual", "order_status": "SIGNED", "offset": "100", "limit": "100",
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Fatalf("param %s = %q, want %q (all: %v)", k, got.Get(k), v, got)
		}
	}
	// 空筛选不传参数
	if _, err := c.cosWLListFor("TEN-X", "", "", ""); err != nil {
		t.Fatalf("cosWLListFor: %v", err)
	}
	for _, k := range []string{"date_field", "date_from", "date_to", "owner", "rule_id", "category", "order_status", "offset"} {
		if got.Get(k) != "" {
			t.Fatalf("param %s should be empty, got %q", k, got.Get(k))
		}
	}
}

func TestCosWLFilterSigAndLabels(t *testing.T) {
	st := &cosWLState{view: "all", status: "active"}
	base := cosWLFilterSig(st)
	st.dates.DateFrom = "2026-12-01"
	if cosWLFilterSig(st) == base {
		t.Fatalf("sig should change with date filter")
	}
	if got := cosWLDateFieldLabel("business_date"); got != "按业务日" {
		t.Fatalf("date field label = %q", got)
	}
	if got := cosWLCategoryLabel("manual"); got != "分类：人工" {
		t.Fatalf("category label = %q", got)
	}
	if got := cosWLOrderStatusLabel("SIGNED"); got != "订单状态：已签收" {
		t.Fatalf("order status label = %q", got)
	}
	if got := cosWLOrderStatusLabel("weird_unknown"); got != "订单状态：其他" {
		t.Fatalf("unknown order status label = %q", got)
	}
}

// TestCosWLFilterRowRender 工作账本多维筛选行渲染守卫：日期字段/日期条/负责人/规则/分类/订单状态/清空；
// 主文案无英文残留。
func TestCosWLFilterRowRender(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/work-ledger/summary") {
			fmt.Fprint(w, `{"counts":{"active":0,"mine":0,"delegated":0,"waiting":0,"blocked":0,"overdue":0,"pending_obligations":0}}`)
			return
		}
		fmt.Fprint(w, `{"items":[],"total":0,"count":0,"view":"all"}`)
	}))
	defer srv.Close()
	old := cosWLSt
	st := &cosWLState{
		tenant: "TEN-X", view: "all", status: "active",
		list: &cosWLListResp{Total: 1, Count: 1, Items: []cosWLItem{{
			ID: "WL-1", Title: "补发", Status: "active", ObjectType: "order", ObjectID: "O1",
		}}},
		dates:       cosListFilterState{DatePreset: cosDatePresetLast7, DateFrom: "2026-12-23", DateTo: "2026-12-29"},
		dateField:   "business_date",
		ownerIn:     "小张",
		ruleID:      "R4",
		category:    "manual",
		orderStatus: "SIGNED",
	}
	st.fetchedSig = cosWLFilterSig(st)
	cosWLSt = st
	t.Cleanup(func() { cosWLSt = old })
	cosListTextPrev = map[*string]string{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(1600).Children(func() {
			a.cosWLListView(c, panel, themeLightForTest(), st, false)
		})
	}, 1220, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "wl filters", texts, []string{
		"按业务日", "日期", "近 7 天", "分类：人工", "订单状态：已签收", "清空筛选", "应用", "搜索",
	})
	cosBatch2NoLeak(t, "wl filters", texts, []string{
		"business_date", "manual", "SIGNED", "date_from", "date_to", "rule_id", "order_status", "{", "}",
	})
	// 清空筛选
	if err := tt.Click("清空筛选"); err != nil {
		t.Fatalf("click 清空筛选: %v", err)
	}
	tt.Frame()
	if st.dateField != "" || st.ownerIn != "" || st.ruleID != "" || st.category != "" || st.orderStatus != "" || st.dates.cosListActive() {
		t.Fatalf("filters not cleared: %+v", st)
	}
}
