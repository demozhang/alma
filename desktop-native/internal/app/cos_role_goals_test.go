package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCosRoleGoalsClient(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/tenants/TEN-RG/app-plugins/shengbao-waylink/role-goals" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"schema":"shengbao.role-goals.v1","business_day":"2026-12-30",`+
			`"source":"《运营梳理1.0》· 岗位日目标（10 项原表）","note":"目标全待定",`+
			`"summary":{"total":10,"computed":4,"unavailable":6,"target_pending":10},`+
			`"roles":[{"role":"生产商经理","items":[`+
			`{"id":"G1","role":"生产商经理","title":"当日发货完成率","definition":"应按计划","period":"每日",`+
			`"source":"waylink 发货记录","verify_method":"日终逐单比对","verifier":"运营经理","note":"",`+
			`"target":null,"target_status":"pending","target_display":"待定",`+
			`"current":{"value":50.0,"display":"50%","unit":"%","status":"measured","status_label":"已计算",`+
			`"numerator":2,"denominator":4,"formula":"已发÷应发","caveat":"计划日口径"}},`+
			`{"id":"G2","role":"生产商经理","title":"准时发车率","definition":"排线","period":"每日",`+
			`"source":"排班表","verify_method":"系统比对","verifier":"运营经理","note":"",`+
			`"target":null,"target_status":"pending","target_display":"待定",`+
			`"current":{"value":null,"display":"—","unit":"","status":"unavailable","status_label":"未接入",`+
			`"numerator":null,"denominator":null,"formula":"","caveat":"缺排班表"}}]}]}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-RG"
	d, err := c.cosRoleGoals()
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if gotPath != "/v1/tenants/TEN-RG/app-plugins/shengbao-waylink/role-goals" {
		t.Fatalf("path = %s", gotPath)
	}
	if d.Schema != "shengbao.role-goals.v1" || d.Summary.Total != 10 || d.Summary.TargetPending != 10 {
		t.Fatalf("summary = %+v", d.Summary)
	}
	if len(d.Roles) != 1 || len(d.Roles[0].Items) != 2 {
		t.Fatalf("roles = %+v", d.Roles)
	}
	g1, g2 := d.Roles[0].Items[0], d.Roles[0].Items[1]
	if g1.Target != nil || g1.Current.Value == nil || *g1.Current.Value != 50.0 {
		t.Fatalf("g1 = %+v", g1)
	}
	if g2.Current.Value != nil || g2.Current.Status != "unavailable" || g2.Current.Display != "—" {
		t.Fatalf("g2 = %+v", g2.Current)
	}
}

func TestCosRoleGoalsClientNotFound(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	c.tenant = "TEN-NOPE"
	if _, err := c.cosRoleGoals(); err == nil {
		t.Fatal("expected 404 error")
	}
}
