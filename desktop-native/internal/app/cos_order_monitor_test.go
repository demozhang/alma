package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosOrderMonitorClients(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/operations-brief"):
			fmt.Fprint(w, `{"generated_at":"2026-12-29T03:00:00Z","business_day":"2026-12-29","overall":{"state":"ok","headline":"整体正常","summary":"摘要","verdict":"normal","verdict_label":"正常"},"priorities":[{"title":"关注订单 123","severity":"high"}],"caveats":["口径"]}`)
		case strings.HasSuffix(r.URL.Path, "/workflows"):
			if r.URL.Query().Get("limit") != "50" {
				t.Errorf("workflows limit=%q", r.URL.Query().Get("limit"))
			}
			fmt.Fprint(w, `{"counts":{"in_progress":2,"closed":1},"instances":[{"id":"WF-1","order_no":"123","status":"in_progress","current_step":"ops"}]}`)
		case r.URL.Path == "/v1/tenants/TEN-X/events":
			if r.URL.Query().Get("entity") == "approval" {
				fmt.Fprint(w, `[{"id":"EV-2","entity":"approval","entity_id":"APV-1","op":"approved","actor":"老板","created_at":"2026-12-29T01:00:00Z"}]`)
				return
			}
			fmt.Fprint(w, `[{"id":"EV-1","entity":"shengbao_workflow_instance","entity_id":"WF-1","op":"advanced","actor":"bot","created_at":"2026-12-29T02:00:00Z"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	b, err := c.cosOMBriefFor("TEN-X")
	if err != nil || b.Overall.Headline != "整体正常" || len(b.Priorities) != 1 || len(b.Caveats) != 1 {
		t.Fatalf("brief = %+v err=%v", b, err)
	}
	wf, err := c.cosOMWorkflowsFor("TEN-X")
	if err != nil || wf.Counts["in_progress"] != 2 || len(wf.Instances) != 1 || wf.Instances[0]["id"] != "WF-1" {
		t.Fatalf("wf = %+v err=%v", wf, err)
	}
	ev, err := c.cosOMEventsFor("TEN-X", "", 150)
	if err != nil || len(ev) != 1 || ev[0].EntityID != "WF-1" {
		t.Fatalf("events = %+v err=%v", ev, err)
	}
	ev2, err := c.cosOMEventsFor("TEN-X", "approval", 10)
	if err != nil || len(ev2) != 1 || ev2[0].Op != "approved" {
		t.Fatalf("appr events = %+v err=%v", ev2, err)
	}
	if len(paths) != 4 {
		t.Fatalf("paths = %v", paths)
	}
}

func TestCosOrderMonitorHelpers(t *testing.T) {
	if got := cosOMPriorityLine(map[string]any{"title": "关注订单", "severity": "high", "ignore": "x"}); !strings.Contains(got, "关注订单") || !strings.Contains(got, "高") || strings.Contains(got, "high") || strings.Contains(got, "ignore") {
		t.Errorf("priority = %q", got)
	}
	if got := cosOMInstanceLine(map[string]any{"id": "WF-1", "order_no": "123", "status": "new"}); !strings.Contains(got, "编号：WF-1") || !strings.Contains(got, "订单号：123") || strings.Contains(got, "id=") || strings.Contains(got, "new") {
		t.Errorf("instance = %q", got)
	}
	if got := cosOMEventLine(cosOMEvent{Entity: "approval", EntityID: "APV-1", Op: "approved", Actor: "老板"}); !strings.Contains(got, "审批 APV-1") || !strings.Contains(got, "已通过") || strings.Contains(got, "approval") || strings.Contains(got, "approved") {
		t.Errorf("event = %q", got)
	}
	if got := ruleHitsOfAlerts(nil); len(got) != 0 {
		t.Errorf("nil alerts = %v", got)
	}
}
