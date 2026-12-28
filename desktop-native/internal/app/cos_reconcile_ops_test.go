package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCosReconOpsClients(t *testing.T) {
	var calls []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/reconcile/dispositions":
			if r.URL.Query().Get("day") != "2026-12-29" {
				t.Errorf("disposition query=%s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"items":[{"day":"2026-12-29","kind":"unmanned_missing_in_os","order_id":"O1","disposition":"waive","disposition_label":"放弃（无需补录）","resolved":true,"reason":"r","reviewer":"owner","at":"2026-12-29T01:00:00Z"}]}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/reconcile/dispositions":
			fmt.Fprint(w, `{"ok":true,"day":"2026-12-29","order_id":"O1","review":{"disposition":"waive"}}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/reconcile/fare-claims":
			fmt.Fprint(w, `{"items":[{"id":"FC-1","task_no":"T1","duty":"carrier_unmetered","owner_side":"carrier","aging_bucket":"recent","status":"open","km":12.5,"estimated_cents":1234}],"summary":{"open_total":1,"open_by_duty_aging":{"carrier_unmetered":{"recent":1}},"open_stale_count":0}}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/reconcile/fare-claims":
			w.WriteHeader(201)
			fmt.Fprint(w, `{"id":"FC-2","task_no":"T2"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/reconcile/fare-claims/FC-1/receipt":
			fmt.Fprint(w, `{"id":"FC-1","status":"closed"}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/reconcile/appeals/draft":
			if r.URL.Query().Get("format") != "json" || r.URL.Query().Get("min_delta") != "100" {
				t.Errorf("appeals query=%s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"summary":{"count":1,"total_delta_cents":1234},"rows":[{"order_id":"O1","delta_cents":1234}]}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/reconcile/monthly-statement":
			if r.URL.Query().Get("month") != "2026-12" || r.URL.Query().Get("include_test") != "true" || r.URL.Query().Get("page") != "2" || r.URL.Query().Get("page_size") != "50" {
				t.Errorf("monthly query=%s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"month":"2026-12","customers":[{"customer_id":"C1","count":1,"amount_cents":10000,"rows":[{"id":"CMT-1","order_id":"O1","external_task_no":"T1","title":"运单","amount_cents":10000,"status":"fulfilled"}]}],"total_count":1,"page":2,"page_size":50,"total_cents":10000,"excluded_test_count":1,"excluded_zero_count":2,"note":"系统算的账"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	ds, err := c.cosReconDispositionsFor("TEN-X", "2026-12-29")
	if err != nil || len(ds) != 1 || ds[0].Disposition != "waive" || !ds[0].Resolved {
		t.Fatalf("disp=%+v err=%v", ds, err)
	}
	if err := c.cosReconDispositionPostFor("TEN-X", map[string]any{"day": "2026-12-29", "order_id": "O1", "disposition": "waive"}); err != nil {
		t.Fatal(err)
	}
	cl, err := c.cosReconFareClaimsFor("TEN-X")
	if err != nil || len(cl.Items) != 1 || cl.Items[0].ID != "FC-1" || cl.Summary.OpenTotal != 1 {
		t.Fatalf("claims=%+v err=%v", cl, err)
	}
	if err := c.cosReconFareClaimCreateFor("TEN-X", "T2", "owner"); err != nil {
		t.Fatal(err)
	}
	if err := c.cosReconFareClaimReceiptFor("TEN-X", "FC-1", "other", "说明", "owner"); err != nil {
		t.Fatal(err)
	}
	ap, err := c.cosReconAppealsFor("TEN-X", "100")
	if err != nil || len(ap.Rows) != 1 || ap.Summary["count"] != float64(1) {
		t.Fatalf("appeals=%+v err=%v", ap, err)
	}
	ms, err := c.cosReconMonthlyFor("TEN-X", "2026-12", true, 2)
	if err != nil || len(ms.Customers) != 1 || ms.TotalCents != 10000 || ms.Page != 2 || ms.ExcludedTestCount != 1 || len(ms.Customers[0].Rows) != 1 {
		t.Fatalf("monthly=%+v err=%v", ms, err)
	}
	if len(calls) != 7 || calls[1] != "POST /v1/tenants/TEN-X/reconcile/dispositions" || calls[4] != "POST /v1/tenants/TEN-X/reconcile/fare-claims/FC-1/receipt" {
		t.Fatalf("calls=%v", calls)
	}
	if bodies[1]["reviewer"] == nil && bodies[1]["order_id"] != "O1" {
		t.Fatalf("disp body=%v", bodies[1])
	}
	if bodies[4]["result"] != "other" || bodies[4]["note"] != "说明" {
		t.Fatalf("receipt body=%v", bodies[4])
	}
}

func TestCosReconDispositionBody(t *testing.T) {
	body, err := cosReconDispositionBody("2026-12-29", " O1 ", "unmanned_missing_in_os", "waive", " 客户已结 ", "n", " owner ")
	if err != nil || body["day"] != "2026-12-29" || body["order_id"] != "O1" || body["disposition"] != "waive" || body["reason"] != "客户已结" || body["reviewer"] != "owner" {
		t.Fatalf("body=%v err=%v", body, err)
	}
	if _, err := cosReconDispositionBody("", "O1", "missing_in_os", "waive", "r", "", "rv"); err == nil {
		t.Error("empty day should fail")
	}
	if _, err := cosReconDispositionBody("2026-12-29", "O1", "bad_kind", "waive", "r", "", "rv"); err == nil {
		t.Error("bad kind should fail")
	}
	if _, err := cosReconDispositionBody("2026-12-29", "O1", "missing_in_os", "bad", "r", "", "rv"); err == nil {
		t.Error("bad disp should fail")
	}
	if _, err := cosReconDispositionBody("2026-12-29", "O1", "missing_in_os", "waive", "r", "", ""); err == nil {
		t.Error("empty reviewer should fail")
	}
	if _, err := cosReconDispositionBody("2026-12-29", "O1", "missing_in_os", "supplement", "", "", "rv"); err == nil {
		t.Error("supplement without reason should fail")
	}
	if _, err := cosReconDispositionBody("2026-12-29", "O1", "missing_in_os", "reopen", "", "", "rv"); err != nil {
		t.Errorf("reopen without reason should pass: %v", err)
	}
	if _, err := cosReconDispositionBody("2026-12-29", "O1", "missing_in_os", "waive", strings.Repeat("长", 501), "", "rv"); err == nil {
		t.Error("long reason should fail")
	}
	if cosDispositionLabel("needs_info") != "待核实（暂缓）" || cosFareClaimResultLabel("written_no_charge") != "核销不计费" {
		t.Error("labels mismatch")
	}
}

func TestCosReconcilePageHasNoConsoleJump(t *testing.T) {
	for _, fn := range []string{"cos_reconcile.go", "cos_reconcile_fix.go", "cos_reconcile_ops.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if strings.Contains(s, "OpenCosConsole") || strings.Contains(s, "控制台管理") {
			t.Errorf("%s still contains console jump", fn)
		}
	}
}
