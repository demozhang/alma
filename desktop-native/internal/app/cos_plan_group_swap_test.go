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

func TestCosGroupSwapClients(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		paths = append(paths, r.Method+" "+r.URL.Path)
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/agent-intents/preview":
			fmt.Fprint(w, `{"intent_type":"platform.group_swap","dry_run":true,"eligible":true,"params":{"day":"2026-12-29"},"summary":{"old_vehicle":"V1","new_vehicle":"V2","old_vehicle_plate":"冀A1","new_vehicle_plate":"冀A2","new_vehicle_status":"online","battery_pct":88,"conflict_count":1,"conflict_task_nos":["T1"],"assign_gate":"ok","billing_warn":false},"preview":{"task_count":3},"warnings":["注意冲突"],"note":"只读预览"}`)
		case "/v1/tenants/TEN-X/agent-intents":
			fmt.Fprint(w, `{"intent_type":"platform.group_swap","approval_id":"APV-9","status":"pending","idempotency_key":"k1","idempotent_replay":true,"summary":{"old_vehicle":"V1"},"message":"已生成待审批","human_modified":true,"revised_from":"APV-1"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	params, err := cosGroupSwapParams(" 2026-12-29 ", "V1", "V2", true)
	if err != nil {
		t.Fatal(err)
	}
	pv, err := c.cosGroupSwapPreviewFor("TEN-X", params)
	if err != nil || !pv.Eligible || !pv.DryRun || pv.Summary["new_vehicle"] != "V2" || len(pv.Warnings) != 1 {
		t.Fatalf("preview=%+v err=%v", pv, err)
	}
	res, err := c.cosGroupSwapSubmitFor("TEN-X", params, " k1 ")
	if err != nil || res.ApprovalID != "APV-9" || res.Status != "pending" || !res.IdempotentReplay || !res.HumanModified {
		t.Fatalf("submit=%+v err=%v", res, err)
	}
	if len(paths) != 2 || paths[0] != "POST /v1/tenants/TEN-X/agent-intents/preview" || paths[1] != "POST /v1/tenants/TEN-X/agent-intents" {
		t.Fatalf("paths=%v", paths)
	}
	if bodies[0]["type"] != "platform.group_swap" {
		t.Fatalf("preview body=%v", bodies[0])
	}
	pp, _ := bodies[0]["params"].(map[string]any)
	if pp["day"] != "2026-12-29" || pp["old_vehicle"] != "V1" || pp["new_vehicle"] != "V2" || pp["allow_conflict"] != true || pp["source"] != "ui" {
		t.Fatalf("params=%v", pp)
	}
	if bodies[1]["idempotency_key"] != "k1" || bodies[1]["requested_by"] != "console" {
		t.Fatalf("submit body=%v", bodies[1])
	}
}

func TestCosGroupSwapHelpers(t *testing.T) {
	if _, err := cosGroupSwapParams("2026-12-29", "V1", "V1", false); err == nil {
		t.Error("same vehicle should fail")
	}
	if _, err := cosGroupSwapParams("bad", "V1", "V2", false); err == nil {
		t.Error("bad day should fail")
	}
	if _, err := cosGroupSwapParams("2026-12-29", "", "V2", false); err == nil {
		t.Error("empty old should fail")
	}
	pv := &cosGroupSwapPreview{Summary: map[string]any{"old_vehicle": "V1", "new_vehicle": "V2", "battery_pct": float64(88), "conflict_count": float64(1), "conflict_task_nos": []any{"T1", "T2"}, "assign_gate": "ok", "billing_warn": false}}
	line := cosGroupSwapSummaryLine(pv)
	if !strings.Contains(line, "旧车=V1") || !strings.Contains(line, "电量=88") || !strings.Contains(line, "冲突任务=T1,T2") || !strings.Contains(line, "计费告警=false") {
		t.Errorf("summary=%q", line)
	}
	if got := cosGroupSwapSummaryLine(nil); got != "" {
		t.Errorf("nil=%q", got)
	}
}
