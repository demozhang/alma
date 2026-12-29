package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosWhoAmITenantAccountFillsTenantName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/me":
			fmt.Fprint(w, `{"authenticated":true,"user":{"id":"U1","tenant_id":"T-UVD","email":"u@x.com","display_name":"测试用户","role":"owner","role_label":"所有者"}}`)
		case "/v1/tenants", "/v1/tenants/":
			fmt.Fprint(w, `[{"id":"T-UVD","name":"无人车运营台账"},{"id":"T-SB","name":"盛包"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	if err := c.whoami(); err != nil {
		t.Fatal(err)
	}
	if c.tenantName != "无人车运营台账" {
		t.Fatalf("tenantName = %q, want 无人车运营台账", c.tenantName)
	}
	if c.userName != "测试用户" || c.roleLabel != "所有者" {
		t.Fatalf("user = %q / %q", c.userName, c.roleLabel)
	}
}

func TestCosMetricStripCardRender(t *testing.T) {
	p := themeLightForTest()
	a := &App{}
	clicked := 0
	metrics := []cosMetric{
		{Label: "今日新单", Value: "108", Delta: "存量 1000 · 昨日 90", Hint: "订单 ›", OnClick: func() { clicked++ }},
		{Label: "待批审批", Value: "0", Delta: "无待批"},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosMetricStrip(c, p, metrics) })
	}, 1020, 300)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"今日新单", "108", "存量 1000 · 昨日 90", "待批审批", "0", "无待批"} {
		if !strings.Contains(texts, want) {
			t.Errorf("metric strip missing %q", want)
		}
	}
	if strings.Contains(texts, "订单 ›") {
		t.Errorf("hint breadcrumb should not mix into stat card: %q", texts)
	}
	if err := tt.Click("今日新单"); err == nil {
		tt.Frame()
		if clicked != 1 {
			t.Errorf("clickable card click count = %d, want 1", clicked)
		}
	}
}
