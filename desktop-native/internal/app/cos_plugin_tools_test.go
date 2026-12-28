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

func TestCosPluginToolsClients(t *testing.T) {
	var gotPaths []string
	var discoverBody, previewBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins":
			fmt.Fprint(w, `{"plugins":[{"id":"shengbao-waylink","name":"WayLink","icon":"🔗"}]}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/discover-fields":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &discoverBody)
			fmt.Fprint(w, `{"rows":2,"fields":[{"name":"cust_code","sample":"C001","suggested":"code","confidence":"high","inferred":{"type":"string","reason":"同名"}}],"suggested_map":{"cust_code":"code"},"unmapped":["x"],"suggested_id_field":"cust_code","id_check":{"id_field":"cust_code","unique":true,"dup_count":0}}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/preview-align":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &previewBody)
			fmt.Fprint(w, `{"ok":true,"plugin_id":"shengbao-waylink","access_mode":"read_only","will_sync":true,"note":"ok","rows":2,"sample_rows":[{"a":1}],"id_check":{"unique":true},"alignment_report":{"summary":{"aligned":2}},"mapping_preview":[{"source":"cust_code","target":"code","meaning":"客户编码","unit":""}],"read_only":true}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/skill-doc":
			fmt.Fprint(w, `{"plugin_id":"shengbao-waylink","object_counts":{"customer":2,"order":0},"markdown":"# Skill\n..."}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	list, err := c.cosPluginToolsListFor("TEN-X")
	if err != nil || len(list) != 1 || list[0].ID != "shengbao-waylink" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	d, err := c.cosPluginDiscoverFieldsFor("TEN-X", map[string]any{"data_url": "/v1/x", "token": "", "source_path": "", "object_type": "customer", "base_url": "http://127.0.0.1:23301", "id_field": "cust_code"})
	if err != nil || d.Rows != 2 || len(d.Fields) != 1 || d.Fields[0].Suggested != "code" || !strings.Contains(cosInferredLine(d.Fields[0].Inferred), "type=string") {
		t.Fatalf("discover = %+v err=%v", d, err)
	}
	if discoverBody["base_url"] != "http://127.0.0.1:23301" || discoverBody["object_type"] != "customer" {
		t.Fatalf("discover body = %v", discoverBody)
	}
	p, err := c.cosPluginPreviewAlignFor("TEN-X", "shengbao-waylink", map[string]any{"source_url": "http://127.0.0.1:23301", "source_path": ""})
	if err != nil || !p.ReadOnly || p.Rows != 2 || len(p.MappingPreview) != 1 || p.MappingPreview[0].Target != "code" {
		t.Fatalf("preview = %+v err=%v", p, err)
	}
	if previewBody["source_url"] != "http://127.0.0.1:23301" {
		t.Fatalf("preview body = %v", previewBody)
	}
	sd, err := c.cosPluginSkillDocFor("TEN-X", "shengbao-waylink")
	if err != nil || sd.ObjectCounts["customer"] != 2 || !strings.Contains(sd.Markdown, "Skill") {
		t.Fatalf("skill = %+v err=%v", sd, err)
	}
	if len(gotPaths) != 4 || gotPaths[3] != "GET /v1/tenants/TEN-X/app-plugins/shengbao-waylink/skill-doc" {
		t.Fatalf("paths = %v", gotPaths)
	}
}

func TestCosPluginToolsHelpers(t *testing.T) {
	if !isPlaceholderDataURL("https://example.com/aichat-placeholder") {
		t.Error("example placeholder should be flagged")
	}
	if !isPlaceholderDataURL("  ") {
		t.Error("empty data_url should be flagged")
	}
	if isPlaceholderDataURL("https://waylink.internal/api/customers") {
		t.Error("real url should not be flagged")
	}
	if got := cosInferredLine(nil); got != "" {
		t.Errorf("nil inferred = %q", got)
	}
	if got := cosCompactJSON(map[string]any{"a": 1}); got != `{"a":1}` {
		t.Errorf("compact = %q", got)
	}
}
