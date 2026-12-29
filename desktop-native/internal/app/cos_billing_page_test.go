package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosBillingDataForDecodesFareAndSources(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-U/reconcile/fare-accountability":
			fmt.Fprint(w, `{
				"as_of":"2026-12-29",
				"rule":{"pending_days":7,"stale_days":30,"per_km_cents":137,"note":"估算=里程×中位数，只作参考"},
				"no_fare_total":2,"km_total":104.2,"estimated_cents":14256,
				"groups":[
					{"duty":"carrier_unmetered","owner_side":"carrier","action":"催车企补计费","basis":"fare 为空、里程>0、有时长",
					 "count":1,"km":75.0,"aging":{"pending":0,"recent":0,"stale":1,"unknown":0},"estimated_cents":60994,
					 "samples":[{"task_no":"DP-1","task_date":"2026-12-04","status":"unloaded","plate_no":"鲁B1","dest_site_name":"小橘","km":16.9}]},
					{"duty":"no_distance","owner_side":"ops","action":"判空驶或未跑","basis":"fare 为空、里程≤0",
					 "count":1,"km":0.0,"aging":{"pending":0,"recent":1,"stale":0,"unknown":0},"estimated_cents":null,"samples":[]}
				]}`)
		case "/v1/tenants/TEN-U/reconcile/billing-rules/sources":
			fmt.Fprint(w, `{"read_only":true,"generated_at":"2026-12-28T18:01:41Z",
				"sources":[{"id":"edip-pricing-rules","kind":"edip-pricing-rules","label":"EDIP · 定价规则","count":3}],
				"errors":[{"source":"prod 旧平台规则","error":"prod read credential missing"}],"total":3}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	d, err := c.cosBillingDataFor("TEN-U")
	if err != nil {
		t.Fatalf("cosBillingDataFor: %v", err)
	}
	if d.Fare == nil || d.Sources == nil {
		t.Fatalf("nil sections: %+v", d)
	}
	f := d.Fare
	if f.AsOf != "2026-12-29" || f.Rule.PerKmCents != 137 || f.NoFareTotal != 2 || f.EstimatedCents == nil || *f.EstimatedCents != 14256 || len(f.Groups) != 2 {
		t.Fatalf("fare decode: %+v", f)
	}
	g0, g1 := f.Groups[0], f.Groups[1]
	if g0.Duty != "carrier_unmetered" || g0.OwnerSide != "carrier" || g0.EstimatedCents == nil || *g0.EstimatedCents != 60994 {
		t.Fatalf("group0 decode: %+v", g0)
	}
	if g1.EstimatedCents != nil || len(g1.Samples) != 0 {
		t.Fatalf("group1 null estimate decode: %+v", g1)
	}
	if len(g0.Samples) != 1 || g0.Samples[0].TaskNo != "DP-1" || g0.Samples[0].Km == nil || *g0.Samples[0].Km != 16.9 {
		t.Fatalf("sample decode: %+v", g0.Samples)
	}
	bs := d.Sources
	if bs.Total != 3 || len(bs.Sources) != 1 || bs.Sources[0].Label != "EDIP · 定价规则" || len(bs.Errors) != 1 || bs.Errors[0].Source != "prod 旧平台规则" {
		t.Fatalf("sources decode: %+v", bs)
	}
}

func TestCosBillingFormatters(t *testing.T) {
	if got := cosFareDutyLabel("carrier_unmetered"); got != "车企未计费（无价、有里程、有时长）" {
		t.Errorf("duty = %q", got)
	}
	if got := cosFareDutyLabel("custom"); got != "custom" {
		t.Errorf("duty fallback = %q", got)
	}
	if got := cosFareOwnerLabel("carrier"); got != "车企" {
		t.Errorf("owner = %q", got)
	}
	if got := cosFareOwnerLabel("business"); got != "商务" {
		t.Errorf("owner business = %q", got)
	}
	if got := cosFareOwnerLabel("x"); got != "x" {
		t.Errorf("owner fallback = %q", got)
	}
	if got := cosFareKmText(104.25); got != "104.2 km" {
		t.Errorf("km = %q", got)
	}
	if got := cosFareEstimateText(nil); got != "—" {
		t.Errorf("estimate nil = %q", got)
	}
	v := 60994
	if got := cosFareEstimateText(&v); got != "¥609.94" {
		t.Errorf("estimate = %q", got)
	}
	if got := cosFareAgingText(cosFareAging{Pending: 1, Recent: 2, Stale: 3, Unknown: 4}); got != "待处理 1 · 近期 2 · 超期 3 · 未知 4" {
		t.Errorf("aging = %q", got)
	}
	km := 16.9
	line := cosFareSampleLine(cosFareSample{TaskNo: "DP-1", TaskDate: "2026-12-04", PlateNo: "鲁B1", DestSiteName: "小橘", Km: &km})
	if line != "DP-1 · 2026-12-04 · 鲁B1 · → 小橘 · 16.9 km" {
		t.Errorf("sample line = %q", line)
	}
	if got := cosBillingSourceSummary(cosBillingSource{Label: "EDIP · 定价规则", Count: 3}); got != "EDIP · 定价规则 · 3 条" {
		t.Errorf("source summary = %q", got)
	}
	if got := cosBillingSourceSummary(cosBillingSource{ID: "prod", Error: "missing"}); !strings.Contains(got, "prod · 读取失败：missing") {
		t.Errorf("source error summary = %q", got)
	}
}
