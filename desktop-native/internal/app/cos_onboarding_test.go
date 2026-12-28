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

func TestCosOnboardingClients(t *testing.T) {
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
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/onboarding/overview":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","stages":["observe","propose","execute","autonomous"],"stage_distribution":{"observe":1,"propose":0,"execute":0,"autonomous":0},"jobs":[{"id":"AJ-1","title":"对账岗","stage":"observe","stage_index":0}],"counts":{"agent_jobs":1},"checklist":[{"key":"agent_jobs","label":"Agent 编制","ok":true}],"ready":false,"connectors":null}`)
		case r.Method == "GET" && r.URL.Path == "/v1/job-templates":
			fmt.Fprint(w, `[{"job_key":"reconciliation","title":"对账岗","role":"reconciliation","reports_to":"owner","human_owner":"老板","scope":"日清","systems":["bank"],"skill_names":["s1"],"onboarding_stages":["observe","propose","execute","autonomous"]}]`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/agents":
			fmt.Fprint(w, `[{"id":"AG-1","agent_id":"bot-reconciliation","name":"对账值班 Agent","role":"reconciliation","status":"active","owner":"老板"}]`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/agents":
			bodies = append(bodies, b)
			w.WriteHeader(201)
			fmt.Fprint(w, `{"agent_id":"bot-reconciliation","api_key":"secret-key"}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/agent-jobs":
			fmt.Fprint(w, `[{"id":"AJ-1","job_key":"reconciliation","title":"对账岗","agent_id":"bot-reconciliation","human_owner":"老板","onboarding_stage":"observe","onboarding_evidence":{},"status":"active"}]`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/agent-jobs":
			bodies = append(bodies, b)
			w.WriteHeader(201)
			fmt.Fprint(w, `{"id":"AJ-2","job_key":"reconciliation"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/agent-jobs/AJ-1/onboarding/advance":
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"id":"AJ-1","onboarding_stage":"propose"}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/connectors":
			fmt.Fprint(w, `{"connectors":[{"id":"c1","status":"connected"}],"connected":1,"available":2}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	ov, err := c.cosOnboardingOverviewFor("TEN-X")
	if err != nil || ov.TenantID != "TEN-X" || len(ov.Checklist) != 1 || !ov.Checklist[0].OK || ov.StageDistribution["observe"] != 1 || ov.Ready {
		t.Fatalf("overview = %+v err=%v", ov, err)
	}
	tmpl, err := c.cosJobTemplatesFor()
	if err != nil || len(tmpl) != 1 || tmpl[0].JobKey != "reconciliation" || tmpl[0].Role != "reconciliation" {
		t.Fatalf("templates = %+v err=%v", tmpl, err)
	}
	ags, err := c.cosAgentsFor("TEN-X")
	if err != nil || len(ags) != 1 || ags[0].AgentID != "bot-reconciliation" {
		t.Fatalf("agents = %+v err=%v", ags, err)
	}
	// 创建 Agent 响应中的 api_key 不落入模型字段
	if strings.Contains(fmt.Sprintf("%+v", ags), "secret-key") {
		t.Fatal("api_key leaked")
	}
	if err := c.cosCreateAgentFor("TEN-X", "bot-reconciliation", "对账值班 Agent", "reconciliation", "老板"); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.cosAgentJobsFor("TEN-X")
	if err != nil || len(jobs) != 1 || jobs[0].ID != "AJ-1" || jobs[0].OnboardingStage != "observe" {
		t.Fatalf("jobs = %+v err=%v", jobs, err)
	}
	if err := c.cosCreateAgentJobFor("TEN-X", "reconciliation", "bot-reconciliation"); err != nil {
		t.Fatal(err)
	}
	if err := c.cosAdvanceOnboardingFor("TEN-X", "AJ-1", "propose", map[string]any{"source": "console", "shadow_match_rate": 0.95}, "owner@x.com"); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 7 || paths[1] != "GET /v1/job-templates" || paths[5] != "POST /v1/tenants/TEN-X/agent-jobs" {
		t.Fatalf("paths = %v", paths)
	}
	if bodies[0]["agent_id"] != "bot-reconciliation" || bodies[1]["template"] != "reconciliation" || bodies[2]["stage"] != "propose" {
		t.Fatalf("bodies = %v", bodies)
	}
	ev, _ := bodies[2]["evidence"].(map[string]any)
	if ev["shadow_match_rate"] != 0.95 || ev["source"] != "console" {
		t.Fatalf("evidence = %v", ev)
	}
}

func TestCosOnboardingHelpers(t *testing.T) {
	if cosOnboardingNextStage("observe") != "propose" || cosOnboardingNextStage("propose") != "execute" || cosOnboardingNextStage("execute") != "autonomous" || cosOnboardingNextStage("autonomous") != "" {
		t.Error("next stage chain mismatch")
	}
	if cosOnboardingStageLabel("propose") != "建议（propose）" {
		t.Error("label mismatch")
	}
	k, th, op, ok := cosOnboardingGate("autonomous")
	if !ok || k != "exception_rate" || th != 0.05 || op != "<=" {
		t.Fatalf("gate = %s %v %s %v", k, th, op, ok)
	}
	if _, _, _, ok := cosOnboardingGate("observe"); ok {
		t.Error("observe has no gate")
	}
	if ev, err := cosOnboardingEvidence("propose", "0.9", "a@b.com"); err != nil || ev["shadow_match_rate"] != float64(0.9) || ev["actor"] != "a@b.com" {
		t.Fatalf("evidence = %v err=%v", ev, err)
	}
	if _, err := cosOnboardingEvidence("propose", "0.89", "a"); err == nil {
		t.Error("0.89 < 0.90 should fail")
	}
	if _, err := cosOnboardingEvidence("execute", "0.8", ""); err != nil {
		t.Errorf("0.8 execute err=%v", err)
	}
	if _, err := cosOnboardingEvidence("execute", "0.79", ""); err == nil {
		t.Error("0.79 < 0.80 should fail")
	}
	if _, err := cosOnboardingEvidence("autonomous", "0.05", ""); err != nil {
		t.Errorf("0.05 autonomous err=%v", err)
	}
	if _, err := cosOnboardingEvidence("autonomous", "0.06", ""); err == nil {
		t.Error("0.06 > 0.05 should fail")
	}
	if _, err := cosOnboardingEvidence("propose", "", ""); err == nil {
		t.Error("non-number should fail")
	}
	if !cosOnboardingIsAlreadyExists(cosErrf(409, "SLACK_APP_EXISTS")) {
		t.Error("409 should be already exists")
	}
	if cosOnboardingIsAlreadyExists(cosErrf(422, "bad")) {
		t.Error("422 not exists")
	}
}
