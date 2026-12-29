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

func TestCosWorkflowsClients(t *testing.T) {
	var paths []string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/workflows":
			fmt.Fprint(w, `{"items":[{"id":"wf-1","name":"催发货","steps":[{"key":"notify"}],"description":"说明"}],"count":1,"updated_at":"2026-12-29T03:00:00Z"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/workflows/change-requests":
			fmt.Fprint(w, `{"ok":true,"approval_id":"APV-1","status":"pending","action":"slack.workflows.update","title":"工作流程变更（1 条：催发货）","summary":"1 条工作流程：催发货","baseline_seq":3,"message":"已提交工作流程变更审批；批准前不生效，批准后写入并回读。"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosWorkflowsFor("TEN-X")
	if err != nil || d.Count != 1 || len(d.Items) != 1 || d.Items[0]["name"] != "催发货" || d.UpdatedAt != "2026-12-29T03:00:00Z" {
		t.Fatalf("workflows = %+v err=%v", d, err)
	}
	resp, err := c.cosWorkflowChangeRequestFor("TEN-X", d.Items)
	if err != nil || !resp.OK || resp.ApprovalID != "APV-1" || resp.Status != "pending" || resp.BaselineSeq != 3 {
		t.Fatalf("change = %+v err=%v", resp, err)
	}
	if len(paths) != 2 || paths[1] != "POST /v1/tenants/TEN-X/slack/workflows/change-requests" {
		t.Fatalf("paths = %v", paths)
	}
	arr, _ := body["workflows"].([]any)
	if len(arr) != 1 {
		t.Fatalf("body = %v", body)
	}
}

func TestCosWorkflowsHelpers(t *testing.T) {
	items := []map[string]any{{"id": "wf-1", "name": "催发货", "steps": []any{map[string]any{"key": "n"}}}}
	pretty := cosWorkflowsPretty(items)
	if !strings.Contains(pretty, `"催发货"`) || !strings.Contains(pretty, "\n") {
		t.Fatalf("pretty = %s", pretty)
	}
	parsed, err := cosWorkflowsParseDraft(pretty)
	if err != nil || len(parsed) != 1 || parsed[0]["name"] != "催发货" {
		t.Fatalf("parse = %v err=%v", parsed, err)
	}
	if _, err := cosWorkflowsParseDraft(""); err == nil {
		t.Error("empty should fail")
	}
	if _, err := cosWorkflowsParseDraft("{bad"); err == nil {
		t.Error("bad json should fail")
	}
	if _, err := cosWorkflowsParseDraft(`[1,2]`); err == nil {
		t.Error("non-object should fail")
	}
	if _, err := cosWorkflowsParseDraft(`[{}]`); err != nil {
		t.Errorf("empty object ok err=%v", err)
	}
	many := make([]map[string]any, 101)
	for i := range many {
		many[i] = map[string]any{"id": i}
	}
	if _, err := cosWorkflowsParseDraft(cosWorkflowsPretty(many)); err == nil {
		t.Error(">100 should fail")
	}
	if got := cosWorkflowLabel(map[string]any{"id": "wf-9"}, 0); got != "wf-9" {
		t.Errorf("label id=%q", got)
	}
	if got := cosWorkflowLabel(map[string]any{}, 2); !strings.Contains(got, "#3") {
		t.Errorf("label idx=%q", got)
	}
	if line := cosWorkflowSummaryLine(items[0]); !strings.Contains(line, "步骤 1 个") || strings.Contains(line, "steps=") {
		t.Errorf("summary=%q", line)
	}
	if tmpl := cosWorkflowBlankTemplate(); tmpl["id"] != "wf-new" {
		t.Errorf("template=%v", tmpl)
	}
	metas := cosWorkflowMetaLines(map[string]any{"description": "说明", "trigger": "daily", "enabled": true, "validation": map[string]any{"ok": true}, "nodes": []any{1, 2}})
	joined := strings.Join(metas, "|")
	if !strings.Contains(joined, "描述：说明") || !strings.Contains(joined, "触发方式：每日") || !strings.Contains(joined, "是否启用：是") || !strings.Contains(joined, "节点数量：2") || strings.Contains(joined, "trigger=") || strings.Contains(joined, "enabled=") {
		t.Errorf("metas=%q", joined)
	}
	if len(cosWorkflowMetaLines(map[string]any{"id": "wf"})) != 0 {
		t.Error("no meta should stay empty")
	}
}
