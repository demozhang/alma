package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCosReconcileFixClients(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tenants/TEN-X/reconcile/fix-preview":
			fmt.Fprint(w, `{"day":"2026-12-28","kind":"reconcile_fix","read_only":true,"eligible_count":2,"total_cents":12345,"eligible":[{"task_no":"T1","amount_cents":10000,"status":"completed","billing":1,"vehicle_code":"V1","plate_no":"冀A1","origin_site_name":"固安","dest_site_name":"大湖","completed_at":"2026-12-28T10:00:00Z"},{"task_no":"T2","amount_cents":2345,"status":"completed","billing":1}],"skipped":[{"task_no":"T3","reason":"不计费"}],"note":"只读清单"}`)
		case r.URL.Path == "/v1/tenants/TEN-X/reconcile/fix-submit":
			if b["day"] == "2026-12-27" {
				fmt.Fprint(w, `{"approval_id":null,"status":"no_changes","day":"2026-12-27","summary":{"eligible_count":0,"total_cents":0},"message":"没有可补的漏单"}`)
				return
			}
			fmt.Fprint(w, `{"approval_id":"APV-9","status":"pending","day":"2026-12-28","idempotency_key":"k1","idempotent_replay":true,"summary":{"eligible_count":1,"total_cents":10000},"message":"已生成补漏待审批","human_modified":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	pv, err := c.cosReconcileFixPreviewFor("TEN-X", " 2026-12-28 ")
	if err != nil || !pv.ReadOnly || pv.EligibleCount != 2 || pv.TotalCents != 12345 || len(pv.Eligible) != 2 || pv.Eligible[0].TaskNo != "T1" || len(pv.Skipped) != 1 {
		t.Fatalf("preview = %+v err=%v", pv, err)
	}
	r1, err := c.cosReconcileFixSubmitFor("TEN-X", "2026-12-28", []string{"T1"}, " k1 ")
	if err != nil || r1.approvalText() != "APV-9" || r1.Status != "pending" || !r1.IdempotentReplay || !r1.HumanModified {
		t.Fatalf("submit = %+v err=%v", r1, err)
	}
	r2, err := c.cosReconcileFixSubmitFor("TEN-X", "2026-12-27", nil, "")
	if err != nil || r2.Status != "no_changes" || r2.approvalText() != "—" {
		t.Fatalf("no_changes = %+v err=%v", r2, err)
	}
	if len(paths) != 3 || paths[0] != "POST /v1/tenants/TEN-X/reconcile/fix-preview" || paths[1] != "POST /v1/tenants/TEN-X/reconcile/fix-submit" {
		t.Fatalf("paths = %v", paths)
	}
	if bodies[0]["day"] != "2026-12-28" || bodies[1]["idempotency_key"] != "k1" {
		t.Fatalf("bodies = %v", bodies)
	}
	tns, _ := bodies[1]["task_nos"].([]any)
	if len(tns) != 1 || tns[0] != "T1" {
		t.Fatalf("task_nos = %v", bodies[1]["task_nos"])
	}
	if _, has := bodies[2]["task_nos"]; has {
		t.Fatalf("empty task_nos must be omitted: %v", bodies[2])
	}
	if cosFixStatusLabel("pending") != "待审批" || cosFixStatusLabel("no_changes") != "无可补漏单" {
		t.Error("status labels mismatch")
	}
}

func TestCosKpiSnapshotClient(t *testing.T) {
	var method, path, query string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, query = r.Method, r.URL.Path, r.URL.RawQuery
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"captured":[{"granularity":"daily","period_key":"2026-12-29"}],"skipped":[],"business_day":"2026-12-29"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X"}
	resp, err := c.kpiSnapshot()
	if err != nil || !resp.OK || resp.BusinessDay != "2026-12-29" || len(resp.Captured) != 1 || len(resp.Skipped) != 0 {
		t.Fatalf("snapshot = %+v err=%v", resp, err)
	}
	if method != "POST" || path != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/operations-kpi/snapshot" || query != "days=30&force=true" {
		t.Fatalf("request = %s %s?%s", method, path, query)
	}
	if len(body) != 0 {
		t.Fatalf("body = %v", body)
	}
	if cosKpiSnapshotTestTenantEmpty() {
		t.Fatal("dummy")
	}
}

func cosKpiSnapshotTestTenantEmpty() bool { return false }
