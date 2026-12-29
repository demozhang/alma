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

func TestCosSystemSecurityClients(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tenants/TEN-X/slack/security/policy" && r.Method == "GET":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","policy":{"session_ttl_minutes":720,"two_factor_required":true,"sso_required":false,"allowed_login_methods":["password","sso"]}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/security/policy" && r.Method == "PATCH":
			fmt.Fprint(w, `{"ok":true,"tenant_id":"TEN-X","policy":{"session_ttl_minutes":720}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/security/audit-log":
			fmt.Fprint(w, `{"items":[{"id":"EV-1","created_at":"2026-12-29T01:00:00Z","actor":"owner","source":"console","entity":"app_plugin","entity_id":"p1","op":"plugin.updated"}],"count":1,"next_cursor":null}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/security/devices" && r.Method == "GET":
			fmt.Fprint(w, `{"items":[{"id":"SESS-1","email":"owner@x.com","role":"owner","status":"active","ip":"1.2.3.4","method":"password"}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/security/devices/SESS-1/revoke":
			fmt.Fprint(w, `{"ok":true}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/data/retention" && r.Method == "GET":
			fmt.Fprint(w, `{"policy":{"mode":"90d","days":90,"channel_overrides":{"wecom":10}}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/data/retention" && r.Method == "PATCH":
			fmt.Fprint(w, `{"ok":true,"tenant_id":"TEN-X","policy":{"mode":"90d"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/data/retention/preview":
			fmt.Fprint(w, `{"eligible_count":3,"eligible_files":1,"by_channel":{"wecom":2,"wechat":1},"read_only":true}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/data/retention/purge":
			fmt.Fprint(w, `{"ok":true,"deleted":3,"by_channel":{"wecom":2}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/data/exports" && r.Method == "GET":
			fmt.Fprint(w, `{"items":[{"id":"EXP-1","status":"done","from_date":"2026-12-01","to_date":"2026-12-29","format":"zip","summary":{"messages":5}}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/data/exports" && r.Method == "POST":
			fmt.Fprint(w, `{"ok":true,"export":{"id":"EXP-2","status":"done"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/dlp/policy" && r.Method == "GET":
			fmt.Fprint(w, `{"policy":{"enabled":true,"patterns":["cn_id","phone"],"keywords":["机密"]},"allowed_patterns":[["cn_id","身份证号"]]}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/dlp/events":
			fmt.Fprint(w, `{"items":[{"channel":"wecom","labels":["cn_id"],"sender":"u1","created_at":"2026-12-29T01:00:00Z"}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/slack/dlp/scan":
			fmt.Fprint(w, `{"dry_run":true,"enabled":true,"labels":["cn_id"],"would_block":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	var pr struct {
		Policy map[string]any `json:"policy"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/slack/security/policy", &pr); err != nil || cosSysStr(pr.Policy, "session_ttl_minutes") != "720" || !cosSysBool(pr.Policy, "two_factor_required") || cosSysPolicyMethods(pr.Policy) != "password, sso" {
		t.Fatalf("policy=%v err=%v", pr.Policy, err)
	}
	var ar struct {
		Items []cosSysAuditItem `json:"items"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/slack/security/audit-log?limit=50", &ar); err != nil || len(ar.Items) != 1 || ar.Items[0].Op != "plugin.updated" {
		t.Fatalf("audit=%+v err=%v", ar, err)
	}
	var dr struct {
		Items []cosSysDevice `json:"items"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/slack/security/devices", &dr); err != nil || len(dr.Items) != 1 || dr.Items[0].ID != "SESS-1" {
		t.Fatalf("devices=%+v err=%v", dr, err)
	}
	if err := c.cosSysSend("TEN-X", "POST", "/slack/security/devices/SESS-1/revoke", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosSysSend("TEN-X", "PATCH", "/slack/security/policy", map[string]any{"session_ttl_minutes": 720, "two_factor_required": false, "sso_required": false, "allowed_login_methods": []string{"password"}}); err != nil {
		t.Fatal(err)
	}
	var mr struct {
		Policy map[string]any `json:"policy"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/slack/data/retention", &mr); err != nil || cosSysStr(mr.Policy, "mode") != "90d" {
		t.Fatalf("retention=%v err=%v", mr.Policy, err)
	}
	if err := c.cosSysSend("TEN-X", "PATCH", "/slack/data/retention", map[string]any{"mode": "90d"}); err != nil {
		t.Fatal(err)
	}
	var prev map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/slack/data/retention/preview", map[string]any{}, &prev, 0); err != nil || cosSysStr(prev, "eligible_count") != "3" {
		t.Fatalf("preview=%v err=%v", prev, err)
	}
	var purged map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/slack/data/retention/purge", map[string]any{"confirm": "PURGE"}, &purged, 0); err != nil || cosSysStr(purged, "deleted") != "3" {
		t.Fatalf("purge=%v err=%v", purged, err)
	}
	var ex struct {
		Items []cosSysExportJob `json:"items"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/slack/data/exports", &ex); err != nil || len(ex.Items) != 1 || ex.Items[0].ID != "EXP-1" {
		t.Fatalf("exports=%+v err=%v", ex, err)
	}
	var expOut map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/slack/data/exports", map[string]any{"from_date": "2026-12-01", "to_date": "2026-12-29", "format": "zip"}, &expOut, 0); err != nil {
		t.Fatal(err)
	}
	var dp struct {
		Policy  map[string]any `json:"policy"`
		Allowed []any          `json:"allowed_patterns"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/slack/dlp/policy", &dp); err != nil || !cosSysBool(dp.Policy, "enabled") {
		t.Fatalf("dlp=%v err=%v", dp, err)
	}
	var de struct {
		Items []cosSysDlpEvent `json:"items"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/slack/dlp/events?limit=20", &de); err != nil || len(de.Items) != 1 || de.Items[0].Channel != "wecom" {
		t.Fatalf("dlp events=%+v err=%v", de, err)
	}
	var scan map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/slack/dlp/scan", map[string]any{"text": "身份证"}, &scan, 0); err != nil || cosSysStr(scan, "would_block") != "true" {
		t.Fatalf("scan=%v err=%v", scan, err)
	}
	if len(paths) < 12 {
		t.Fatalf("paths=%v", paths)
	}
	found := false
	for _, p := range paths {
		if strings.HasPrefix(p, "PATCH /v1/tenants/TEN-X/slack/security/policy") {
			found = true
		}
	}
	if !found {
		t.Errorf("missing policy patch: %v", paths)
	}
	for _, b := range bodies {
		if b["confirm"] != nil && b["confirm"] != "PURGE" {
			t.Errorf("bad purge confirm: %v", b)
		}
	}
}

func TestCosSystemHelpers(t *testing.T) {
	if got := cosSysCSV(" a, b，a\nc "); len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Errorf("csv=%v", got)
	}
	if cosSysStr(map[string]any{"x": true}, "x") != "true" || cosSysStr(map[string]any{"x": float64(3)}, "x") != "3" || cosSysStr(nil, "x") != "" {
		t.Error("cosSysStr")
	}
	if !cosSysBool(map[string]any{"x": true}, "x") || cosSysBool(map[string]any{}, "x") {
		t.Error("cosSysBool")
	}
	if cosSysPolicyMethods(map[string]any{"allowed_login_methods": []any{"password", "sso"}}) != "password, sso" {
		t.Error("methods")
	}
}

func TestCosExportDownloadURL(t *testing.T) {
	got := cosExportDownloadURL("http://127.0.0.1:8011/", "TEN-X", "EXP-1")
	if got != "http://127.0.0.1:8011/v1/tenants/TEN-X/slack/data/exports/EXP-1/download" {
		t.Fatalf("download url = %q", got)
	}
}
