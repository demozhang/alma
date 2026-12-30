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

func TestCosWorkspaceDocsClients(t *testing.T) {
	var posted map[string]any
	var getPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/agent-tasks":
			getPath = r.URL.RequestURI()
			fmt.Fprint(w, `[{"id":"AT-1","task_type":"slack.file","title":"📄 旧文件.md","status":"done","payload":{"name":"旧文件.md","content":"# 旧","kind":"file"},"created_at":"2026-12-29T01:00:00Z"},{"id":"AT-2","task_type":"workflow.custom","title":"不是文档"},{"id":"AT-3","task_type":"slack.canvas","title":"🖼 频道画布","status":"done","payload":{"name":"频道画布","content":"画布内容","kind":"canvas"}}]`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X2/agent-tasks":
			fmt.Fprint(w, `{"items":[{"id":"AT-9","task_type":"slack.file","title":"📄 包装","status":"new","payload":{"name":"包装","content":"c","kind":"file"}}]}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/agent-tasks":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &posted)
			fmt.Fprint(w, `{"id":"AT-4","task_type":"slack.file"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	all, err := c.cosWorkspaceDocsFor("TEN-X")
	if err != nil || len(all) != 3 || getPath != "/v1/tenants/TEN-X/agent-tasks?limit=500" {
		t.Fatalf("all = %+v err=%v path=%s", all, err, getPath)
	}
	docs := cosWorkspaceDocsFilterReverse(all)
	if len(docs) != 2 || docs[0].ID != "AT-3" || docs[1].ID != "AT-1" || docs[0].kind() != "canvas" || docs[1].name() != "旧文件.md" || docs[1].content() != "# 旧" {
		t.Fatalf("filtered = %+v", docs)
	}
	wrapped, err := c.cosWorkspaceDocsFor("TEN-X2")
	if err != nil || len(wrapped) != 1 || wrapped[0].ID != "AT-9" {
		t.Fatalf("wrapped = %+v err=%v", wrapped, err)
	}
	body, err := cosWorkspaceDocCreateBody("file", " 新文件.md ", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.cosWorkspaceDocCreateFor("TEN-X", body); err != nil {
		t.Fatal(err)
	}
	if posted["task_type"] != "slack.file" || posted["title"] != "📄 新文件.md" || posted["goal"] != "Slack 工作区文件：新文件.md" || posted["role"] != "operations" {
		t.Fatalf("posted = %v", posted)
	}
	ctx, _ := posted["context"].(map[string]any)
	pl, _ := posted["payload"].(map[string]any)
	if ctx["source"] != "slack_workspace_doc" || ctx["kind"] != "file" || ctx["name"] != "新文件.md" || pl["content"] != "hello" || pl["kind"] != "file" {
		t.Fatalf("context=%v payload=%v", ctx, pl)
	}
	ac, _ := posted["acceptance_criteria"].([]any)
	if len(ac) != 1 || ac[0] != "存储" {
		t.Fatalf("acceptance = %v", posted["acceptance_criteria"])
	}
}

func TestCosWorkspaceDocHelpers(t *testing.T) {
	body, err := cosWorkspaceDocCreateBody("canvas", "频道画布", "画")
	if err != nil || body["task_type"] != "slack.canvas" || body["title"] != "🖼 频道画布" || body["goal"] != "Slack 工作区画布：频道画布" {
		t.Fatalf("canvas body = %v err=%v", body, err)
	}
	if _, err := cosWorkspaceDocCreateBody("bad", "x", ""); err == nil {
		t.Error("bad kind should fail")
	}
	if _, err := cosWorkspaceDocCreateBody("file", "  ", ""); err == nil {
		t.Error("empty name should fail")
	}
	if _, err := cosWorkspaceDocCreateBody("file", strings.Repeat("长", 201), ""); err == nil {
		t.Error("long name should fail")
	}
	d := cosWorkspaceDoc{Title: "📄 标题名"}
	if d.name() != "标题名" || d.kind() != "file" || cosWorkspaceDocLabel(d) != "文件" {
		t.Fatalf("doc = %q %q", d.name(), cosWorkspaceDocLabel(d))
	}
	d2 := cosWorkspaceDoc{TaskType: "slack.canvas", Title: "🖼 c"}
	if d2.name() != "c" || d2.kind() != "canvas" || cosWorkspaceDocLabel(d2) != "画布" {
		t.Fatalf("canvas label = %q", cosWorkspaceDocLabel(d2))
	}
}

func TestCosWorkspaceAskContext(t *testing.T) {
	old := cosWorkspaceFilesSt
	t.Cleanup(func() { cosWorkspaceFilesSt = old })
	cosWorkspaceFilesSt = &cosWorkspaceFilesState{
		tenant: "TEN-X", selected: "AT-1",
		docs: []cosWorkspaceDoc{{
			ID: "AT-1", TaskType: "slack.file",
			Payload: map[string]any{"name": "盛包运营梳理规则1.0.md", "content": "正文"},
		}},
	}
	ctx := cosWorkspaceAskContext(cosSecWorkspaceFiles, "TEN-X")
	if ctx == nil || ctx["entity_type"] != "workspace_file" || ctx["entity_id"] != "AT-1" ||
		ctx["title"] != "盛包运营梳理规则1.0.md" {
		t.Fatalf("ctx = %v", ctx)
	}
	if got := cosWorkspaceAskContext("other", "TEN-X"); got != nil {
		t.Errorf("other section should have no file context: %v", got)
	}
	if got := cosWorkspaceAskContext(cosSecWorkspaceFiles, "TEN-Y"); got != nil {
		t.Errorf("other tenant should have no file context: %v", got)
	}
	cosWorkspaceFilesSt.selected = ""
	if got := cosWorkspaceAskContext(cosSecWorkspaceFiles, "TEN-X"); got != nil {
		t.Errorf("no selected doc should have no file context: %v", got)
	}
}
