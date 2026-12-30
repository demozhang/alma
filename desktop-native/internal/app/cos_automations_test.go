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

func TestCosAutomationClients(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/automation-rules":
			fmt.Fprint(w, `{"items":[{"id":"ARL-1","name":"关键词转任务","source_type":"channel","source_id":"C1","trigger_type":"keyword","keyword":"加急","task_type":"workflow.custom","role":"operations","condition":{"a":1},"rate_limit":{"max_per_hour":10},"approval_required":true,"output":{},"skill_id":"","enabled":true}],"count":1}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/automation-rules":
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"id":"ARL-2","name":"新规则","source_type":"channel","trigger_type":"keyword","keyword":"催","enabled":true,"warnings":["技能卡频道不匹配"]}`)
		case r.Method == "PATCH" && r.URL.Path == "/v1/tenants/TEN-X/slack/automation-rules/ARL-1":
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"id":"ARL-1","name":"改后","enabled":false}`)
		case r.Method == "DELETE" && r.URL.Path == "/v1/tenants/TEN-X/slack/automation-rules/ARL-2":
			fmt.Fprint(w, `{"ok":true,"id":"ARL-2"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	rules, err := c.cosAutomationRulesFor("TEN-X")
	if err != nil || len(rules) != 1 || rules[0].Keyword != "加急" || !rules[0].ApprovalRequired || rules[0].RateLimit["max_per_hour"] != float64(10) {
		t.Fatalf("list = %+v err=%v", rules, err)
	}
	r2, err := c.cosAutomationCreateFor("TEN-X", map[string]any{"name": "新规则", "trigger_type": "keyword", "keyword": "催"})
	if err != nil || r2.ID != "ARL-2" || len(r2.Warnings) != 1 {
		t.Fatalf("create = %+v err=%v", r2, err)
	}
	r3, err := c.cosAutomationPatchFor("TEN-X", "ARL-1", map[string]any{"name": "改后", "enabled": false})
	if err != nil || r3.Name != "改后" || r3.Enabled {
		t.Fatalf("patch = %+v err=%v", r3, err)
	}
	if err := c.cosAutomationDeleteFor("TEN-X", "ARL-2"); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 4 || paths[1] != "POST /v1/tenants/TEN-X/slack/automation-rules" || paths[2] != "PATCH /v1/tenants/TEN-X/slack/automation-rules/ARL-1" || paths[3] != "DELETE /v1/tenants/TEN-X/slack/automation-rules/ARL-2" {
		t.Fatalf("paths = %v", paths)
	}
	if bodies[0]["keyword"] != "催" || bodies[1]["enabled"] != false {
		t.Fatalf("bodies = %v", bodies)
	}
}

func TestCosAutomationValidationAndLabels(t *testing.T) {
	if got := cosAutomationTriggers("app"); len(got) != 2 || got[0] != "app.action" {
		t.Errorf("app triggers=%v", got)
	}
	if got := cosAutomationTriggers("channel"); len(got) != 2 {
		t.Errorf("channel triggers=%v", got)
	}
	if got := cosAutomationTriggerLabel("schedule.cron"); !strings.Contains(got, "定时") {
		t.Errorf("label=%q", got)
	}
	if _, err := cosAutomationJSONObject("{bad", "condition"); err == nil {
		t.Error("bad json should fail")
	}
	if m, err := cosAutomationJSONObject("", "condition"); err != nil || len(m) != 0 {
		t.Errorf("empty json = %v err=%v", m, err)
	}
	base := cosAutomationForm{Name: "规则", SourceType: "channel", TriggerType: "keyword", Keyword: "加急", ConditionJSON: "{}", RateLimitJSON: "{}", OutputJSON: "{}", Enabled: true}
	if f, _, err := cosAutomationValidate(base); err != nil || f.SourceID != "*" || f.TaskType != "workflow.custom" || f.Role != "operations" {
		t.Fatalf("valid defaults = %+v err=%v", f, err)
	}
	bad := base
	bad.Keyword = ""
	if _, _, err := cosAutomationValidate(bad); err == nil {
		t.Error("keyword trigger without keyword should fail")
	}
	bad = base
	bad.TriggerType = "app.action"
	if _, _, err := cosAutomationValidate(bad); err == nil {
		t.Error("channel + app.action should fail")
	}
	bad = base
	bad.RateLimitJSON = `{"max_per_hour":0}`
	if _, _, err := cosAutomationValidate(bad); err == nil {
		t.Error("max_per_hour 0 should fail")
	}
	bad = base
	bad.Name = strings.Repeat("长", 121)
	if _, _, err := cosAutomationValidate(bad); err == nil {
		t.Error("long name should fail")
	}
	f := cosAutomationFormFromRule(cosAutomationRule{ID: "ARL-1", Name: "n", SourceType: "channel", TriggerType: "keyword", Keyword: "k", Condition: map[string]any{"a": 1}, Enabled: true})
	if f.editingID != "ARL-1" || !strings.Contains(f.ConditionJSON, `"a":1`) || !f.Enabled {
		t.Fatalf("form = %+v", f)
	}
}
