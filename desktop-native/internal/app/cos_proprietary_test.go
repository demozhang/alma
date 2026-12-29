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

func TestCosProprietaryClients(t *testing.T) {
	var paths []string
	var posted map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &posted)
		}
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/proprietary-intelligence/decisions":
			if r.URL.Query().Get("days") != "30" || r.URL.Query().Get("limit") != "100" || r.URL.Query().Get("source") != "approval" {
				t.Errorf("query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"window_days":30,"source":"approval","total":1,"by_source":{"approval":1},"limit":100,"offset":0,"items":[{"decision_id":"APV-1","case_id":"approval:APV-1","source":"approval","title":"补单 · bot","action":"reconcile.backfill_missing","agent_id":"bot","at":"2026-12-29T01:00:00Z","outcome_status":"approved","has_outcome_writeback":true,"outcome_writeback":{"cost_cents":12345,"duration_seconds":600,"quality":{"passed":true,"score":90},"writeback_count":2}}]}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/proprietary-intelligence/decisions/APV-1":
			fmt.Fprint(w, `{"decision_id":"APV-1","source":"approval","title":"补单详情","action":"reconcile.backfill_missing","outcome":{"has_any":true}}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/proprietary-intelligence/decisions/APV-1/outcomes":
			w.WriteHeader(201)
			fmt.Fprint(w, `{"ok":true,"event_id":"EV-1","decision_id":"APV-1","case_id":"approval:APV-1","source_kind":"approval","outcome":{"cost_cents":10000,"has_any":true},"recorded_at":"2026-12-29T03:00:00Z"}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/proprietary-intelligence/object-dictionary":
			fmt.Fprint(w, `{"schema_version":"object-dictionary.v0","version":"2026-12-26.v0","generated_at":"2026-12-29T03:00:00Z","note":"口径单源","objects":[{"key":"shengbao_order","label":"盛包订单","domain":"盛包","source_system":"waylink","storage":"plugin_objects","primary_key":"external_id","business_key":"order_no","decision_link":"approval.payload.object_id","available_fields":["order_no"],"missing_fields":["真实签收时刻"],"tenant_count":10,"note":"n"}],"decision_id_rules":[{"source":"approval"}],"dedupe_rules":[{"id":"x"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	dec, err := c.cosPropDecisionsFor("TEN-X", 30, "approval")
	if err != nil || dec.Total != 1 || len(dec.Items) != 1 || dec.Items[0].DecisionID != "APV-1" || !dec.Items[0].HasOutcomeWriteback {
		t.Fatalf("decisions = %+v err=%v", dec, err)
	}
	if sum := cosPropOutcomeSummary(dec.Items[0].OutcomeWriteback); !strings.Contains(sum, "¥123.45") || !strings.Contains(sum, "600 秒") || !strings.Contains(sum, "通过") || !strings.Contains(sum, "回写次数：2") {
		t.Fatalf("summary = %q", sum)
	}
	detail, err := c.cosPropDecisionDetailFor("TEN-X", "APV-1")
	if err != nil || detail["title"] != "补单详情" {
		t.Fatalf("detail = %v err=%v", detail, err)
	}
	out, err := c.cosPropRecordOutcomeFor("TEN-X", "APV-1", map[string]any{"source": "manual", "cost_cents": 10000})
	if err != nil || !out.OK || out.EventID != "EV-1" || out.DecisionID != "APV-1" {
		t.Fatalf("outcome = %+v err=%v", out, err)
	}
	if posted["cost_cents"] != float64(10000) || posted["source"] != "manual" {
		t.Fatalf("posted = %v", posted)
	}
	dict, err := c.cosPropDictionaryFor("TEN-X")
	if err != nil || len(dict.Objects) != 1 || dict.Objects[0].Key != "shengbao_order" || dict.Objects[0].TenantCount == nil || *dict.Objects[0].TenantCount != 10 {
		t.Fatalf("dict = %+v err=%v", dict, err)
	}
	if len(paths) != 4 || !strings.Contains(paths[0], "source=approval") || paths[2] != "POST /v1/tenants/TEN-X/proprietary-intelligence/decisions/APV-1/outcomes" {
		t.Fatalf("paths = %v", paths)
	}
}

func TestCosPropOutcomeValidation(t *testing.T) {
	body, err := cosPropOutcomeBody(cosPropOutcomeForm{CostCents: "100", DurationSeconds: "30", QualityPassed: "true", QualityScore: "88", QualityDetail: " ok ", EvidenceRef: "ev", Note: "n"})
	if err != nil || body["cost_cents"] != 100 || body["duration_seconds"] != 30 || body["evidence_ref"] != "ev" {
		t.Fatalf("body = %v err=%v", body, err)
	}
	q, _ := body["quality"].(map[string]any)
	if q == nil || q["passed"] != true || q["score"] != float64(88) || q["detail"] != "ok" {
		t.Fatalf("quality = %v", q)
	}
	if _, err := cosPropOutcomeBody(cosPropOutcomeForm{}); err == nil {
		t.Error("empty metric should fail")
	}
	if _, err := cosPropOutcomeBody(cosPropOutcomeForm{CostCents: "-1"}); err == nil {
		t.Error("negative cost should fail")
	}
	if _, err := cosPropOutcomeBody(cosPropOutcomeForm{DurationSeconds: "x"}); err == nil {
		t.Error("bad duration should fail")
	}
	if _, err := cosPropOutcomeBody(cosPropOutcomeForm{QualityDetail: "only detail"}); err == nil {
		t.Error("quality without passed/score should fail")
	}
	if _, err := cosPropOutcomeBody(cosPropOutcomeForm{QualityScore: "101"}); err == nil {
		t.Error("score>100 should fail")
	}
	if _, err := cosPropOutcomeBody(cosPropOutcomeForm{QualityPassed: "bad"}); err == nil {
		t.Error("bad passed should fail")
	}
	if _, err := cosPropOutcomeBody(cosPropOutcomeForm{CostCents: "1", CompletedAt: "2026-12-29"}); err == nil {
		t.Error("bad completed_at should fail")
	}
	if body, err := cosPropOutcomeBody(cosPropOutcomeForm{CostCents: "1", CompletedAt: "2026-12-29T10:00:00+08:00"}); err != nil || body["completed_at"] != "2026-12-29T10:00:00+08:00" {
		t.Errorf("valid completed_at = %v err=%v", body, err)
	}
	if cosPropSourceLabel("approval") != "审批决策" || cosPropSourceLabel("auto_dispatch") != "非例行自动派车" {
		t.Error("source labels")
	}
	if got := cosPropJSONText(map[string]any{"a": 1}, 100); got != `{"a":1}` {
		t.Errorf("json = %q", got)
	}
	if got := cosPropOutcomeSummary(nil); got != "" {
		t.Errorf("nil summary = %q", got)
	}
}
