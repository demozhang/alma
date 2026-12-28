package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCosOpsIntelClients(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tenants/TEN-X/observability/overview":
			fmt.Fprint(w, `{"open_cases":2,"by_status":{"triaged":1}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/observability/review-queue":
			fmt.Fprint(w, `{"items":[{"id":"QC-1","title":"字段值错误","status":"new","severity":"high"}]}`)
		case r.URL.Path == "/v1/tenants/TEN-X/observability/cases":
			w.WriteHeader(201)
			fmt.Fprint(w, `{"ok":true,"case":{"id":"QC-2"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/observability/cases/QC-1/triage":
			fmt.Fprint(w, `{"ok":true}`)
		case r.URL.Path == "/v1/tenants/TEN-X/observability/cases/QC-1/independent-review":
			fmt.Fprint(w, `{"ok":false,"status":"reviewer_not_configured","message":"需要不同模型"}`)
		case r.URL.Path == "/v1/tenants/TEN-X/agent/proactive/runs" && r.Method == "GET":
			fmt.Fprint(w, `{"items":[{"id":"RUN-1","status":"failed","trigger":"manual","day":"2026-12-29","steps":[{"seq":1}]}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/agent/proactive/runs" && r.Method == "POST":
			fmt.Fprint(w, `{"ok":true,"run":{"id":"RUN-2","status":"ok"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/agent/proactive/plans":
			fmt.Fprint(w, `{"items":[{"id":"PLN-1","status":"ok"}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/ops/health":
			fmt.Fprint(w, `{"window_hours":24,"generated_at":"2026-12-29T03:00:00Z","jobs":[{"job":"sync","label":"同步","last_status":"ok","runs_24h":3,"ok_24h":3,"failed_24h":0}],"notes":["只读"]}`)
		case r.URL.Path == "/v1/tenants/TEN-X/model/usage":
			fmt.Fprint(w, `{"days":7,"today":{"cost_cents":10},"total_tokens":100}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	var ov map[string]any
	if err := c.cosSysGetJSON("TEN-X", "/observability/overview", &ov); err != nil || cosSysStr(ov, "open_cases") != "2" {
		t.Fatalf("ov=%v err=%v", ov, err)
	}
	var rq struct {
		Items []map[string]any `json:"items"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/observability/review-queue?days=30&limit=50", &rq); err != nil || len(rq.Items) != 1 {
		t.Fatalf("rq=%+v err=%v", rq, err)
	}
	var out map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/observability/cases", map[string]any{"title": "t"}, &out, 0); err != nil || out["ok"] != true {
		t.Fatalf("create=%v err=%v", out, err)
	}
	if err := c.cosPluginPostJSONFor("TEN-X", "/observability/cases/QC-1/triage", map[string]any{"verdict": "bug"}, &out, 0); err != nil {
		t.Fatal(err)
	}
	var rev map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/observability/cases/QC-1/independent-review", map[string]any{}, &rev, 0); err != nil || cosSysStr(rev, "status") != "reviewer_not_configured" {
		t.Fatalf("rev=%v err=%v", rev, err)
	}
	var runs struct {
		Items []map[string]any `json:"items"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/agent/proactive/runs?limit=10", &runs); err != nil || len(runs.Items) != 1 || len(anySlice(runs.Items[0]["steps"])) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err := c.cosPluginPostJSONFor("TEN-X", "/agent/proactive/runs", map[string]any{"goal": "g"}, &out, 0); err != nil {
		t.Fatal(err)
	}
	var hr cosOpsHealthResp
	if err := c.cosSysGetJSON("TEN-X", "/ops/health", &hr); err != nil || hr.WindowHours != 24 || len(hr.Jobs) != 1 || hr.Jobs[0].Runs24h != 3 {
		t.Fatalf("health=%+v err=%v", hr, err)
	}
	var us map[string]any
	if err := c.cosSysGetJSON("TEN-X", "/model/usage?days=7", &us); err != nil || cosSysStr(us, "total_tokens") != "100" {
		t.Fatalf("usage=%v err=%v", us, err)
	}
	if len(paths) != 9 {
		t.Fatalf("paths=%v", paths)
	}
}
