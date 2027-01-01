package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosWorkLedgerClients(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/work-ledger/items":
			if r.URL.Query().Get("view") != "blocked" || r.URL.Query().Get("status") != "active" || r.URL.Query().Get("q") != "订单" {
				t.Errorf("query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"items":[{"id":"WL-1","title":"补发","display_title":"补发 · 订单 O1","status":"blocked","object_type":"order","object_id":"O1","owner_role":"客服","rule_id":"R3","rule_title":"补发","stage_name":"处理中","blocker_reason":"缺货","remaining_obligations":[{"done":false}]}],"view":"blocked","limit":100,"offset":0,"count":1,"total":1}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/work-ledger/summary":
			fmt.Fprint(w, `{"generated_at":"2026-12-29T03:00:00Z","counts":{"active":5,"mine":2,"delegated":1,"waiting":1,"blocked":1,"overdue":0,"pending_obligations":2},"by_rule":[{"rule_id":"R3","count":2}],"by_owner":[{"owner":"客服","count":3}],"handoff_text":"摘要"}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/work-ledger/items/WL-1":
			fmt.Fprint(w, `{"id":"WL-1","title":"补发","status":"blocked","object_type":"order","object_id":"O1","results":[{"id":"RES-1","summary":"已补发","status":"submitted"}],"acceptances":[{"id":"ACC-1","result_id":"RES-1","verdict":"rejected","notes":"没照片"}],"deliveries":[{"id":"DEL-1","channel":"wecom","status":"delivered"}],"wait_conditions":[{"id":"W-1","kind":"object_state","object_type":"order_item","object_id":"OI-1","status":"active"}],"close_gate":{"ok":false,"blockers":["缺少有效验收"]},"contract":{"required":true}}`)
		case r.Method == "POST":
			bodies = append(bodies, b)
			switch {
			case strings.HasSuffix(r.URL.Path, "/items"):
				fmt.Fprint(w, `{"ok":true,"item":{"id":"WL-2","title":"新事项"}}`)
			case strings.HasSuffix(r.URL.Path, "/results"):
				fmt.Fprint(w, `{"ok":true,"result_id":"RES-2","status":"submitted"}`)
			case strings.HasSuffix(r.URL.Path, "/acceptances"):
				fmt.Fprint(w, `{"ok":true,"acceptance":{"id":"ACC-2","verdict":"accepted"}}`)
			case strings.HasSuffix(r.URL.Path, "/deliveries"):
				fmt.Fprint(w, `{"ok":true,"delivery":{"id":"DEL-2","status":"delivered"}}`)
			case strings.HasSuffix(r.URL.Path, "/wait-conditions"):
				fmt.Fprint(w, `{"ok":true,"wait":{"id":"W-2","status":"active"}}`)
			case strings.Contains(r.URL.Path, "/wait-conditions/W-1/cancel"):
				fmt.Fprint(w, `{"ok":true,"wait":{"id":"W-1","status":"cancelled"}}`)
			case strings.HasSuffix(r.URL.Path, "/handoff"):
				fmt.Fprint(w, `{"ok":true,"item":{"id":"WL-1"}}`)
			case strings.HasSuffix(r.URL.Path, "/waive-obligations"):
				fmt.Fprint(w, `{"ok":true,"item":{"id":"WL-1"}}`)
			case strings.HasSuffix(r.URL.Path, "/close"):
				fmt.Fprint(w, `{"ok":true,"status":"closed"}`)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	l, err := c.cosWLListFor("TEN-X", "blocked", "active", "订单")
	if err != nil || l.Total != 1 || len(l.Items) != 1 || l.Items[0].title() != "补发 · 订单 O1" {
		t.Fatalf("list = %+v err=%v", l, err)
	}
	sm, err := c.cosWLSummaryFor("TEN-X")
	if err != nil || sm.Counts.Active != 5 || sm.Counts.PendingObligations != 2 {
		t.Fatalf("summary = %+v err=%v", sm, err)
	}
	d, err := c.cosWLDetailFor("TEN-X", "WL-1")
	if err != nil || d.ID != "WL-1" || d.WorkflowID != "" || len(d.Results) != 1 || len(d.Acceptances) != 1 || len(d.WaitConditions) != 1 || d.CloseGate.OK || len(d.CloseGate.Blockers) != 1 {
		t.Fatalf("detail = %+v err=%v", d, err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items", map[string]any{"title": "新事项", "object_type": "order"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items/WL-1/results", map[string]any{"summary": "已补发"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items/WL-1/acceptances", map[string]any{"verdict": "accepted", "result_id": "RES-1", "notes": "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items/WL-1/deliveries", map[string]any{"channel": "wecom"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items/WL-1/wait-conditions", map[string]any{"kind": "object_state", "object_type": "order_item", "object_id": "OI-2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items/WL-1/wait-conditions/W-1/cancel", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items/WL-1/handoff", map[string]any{"owner_user_id": "u1", "reason": "换班"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items/WL-1/waive-obligations", map[string]any{"reason": "客户取消"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosWLPostFor("TEN-X", "/items/WL-1/close", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 12 || bodies[0]["title"] != "新事项" || bodies[1]["summary"] != "已补发" || bodies[2]["verdict"] != "accepted" || bodies[3]["channel"] != "wecom" || bodies[7]["reason"] != "客户取消" {
		t.Fatalf("paths=%v bodies=%v", paths, bodies)
	}
}

func TestCosWorkLedgerHelpers(t *testing.T) {
	if got := cosWLStatusLabel("blocked"); got != "待解决" {
		t.Errorf("blocked=%q", got)
	}
	if got := cosWLVerdictLabel("rejected"); !strings.Contains(got, "驳回") {
		t.Errorf("rejected=%q", got)
	}
	if got := cosWLGateText(cosWLCloseGate{OK: true}); !strings.Contains(got, "可以结束") {
		t.Errorf("gate ok=%q", got)
	}
	if got := cosWLGateText(cosWLCloseGate{OK: false, Blockers: []any{"缺少有效验收"}}); !strings.Contains(got, "缺少有效确认") {
		t.Errorf("gate block=%q", got)
	}
	it := cosWLItem{ID: "WL-1", Title: "标题", OwnerAccount: map[string]any{"display_name": "张三"}}
	if it.title() != "标题" || it.ownerLabel() != "张三" {
		t.Errorf("title/owner = %q/%q", it.title(), it.ownerLabel())
	}
	it.DisplayTitle, it.OwnerRole = "显示标题", "客服"
	if it.title() != "显示标题" || it.ownerLabel() != "客服" {
		t.Errorf("override = %q/%q", it.title(), it.ownerLabel())
	}
	if len(cosWLCompact(map[string]any{"a": 1})) == 0 {
		t.Error("compact empty")
	}
	if arr, err := cosWLParseContractList("", "c01"); err != nil || len(arr) != 0 {
		t.Errorf("parse empty=%v err=%v", arr, err)
	}
	if arr, err := cosWLParseContractList(`[{"title":"照片"}]`, "c01"); err != nil || len(arr) != 1 {
		t.Errorf("parse valid=%v err=%v", arr, err)
	}
	if _, err := cosWLParseContractList(`{bad`, "c01"); err == nil {
		t.Error("parse bad should fail")
	}
	c01, c02, c03, c04, req := cosWLContractPrefill(map[string]any{
		"c01_expected_artifacts": []any{map[string]any{"title": "照片"}}, "required": false,
	})
	if !strings.Contains(c01, "照片") || c02 != "[]" || c03 != "[]" || c04 != "[]" || req {
		t.Errorf("prefill = %s %s %s %s %v", c01, c02, c03, c04, req)
	}
}
