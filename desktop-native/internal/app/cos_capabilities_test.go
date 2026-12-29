package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosCapabilitiesClients(t *testing.T) {
	var calls []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins":
			fmt.Fprint(w, `{"plugins":[{"id":"p1","name":"插件1","icon":"🔗","status":"active"},{"id":"p2","name":"插件2","icon":"🧩","status":"active"}]}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/capability-versions":
			fmt.Fprint(w, `{"plugin_id":"p1","count":1,"versions":[{"id":"CVER-1","plugin_id":"p1","capability_id":"order.read","version":"1.0","status":"draft","change_note":"初始","created_by":"老板","created_at":"2026-12-29T01:00:00Z","capability_snapshot":{"a":1}}]}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p2/capability-versions":
			fmt.Fprint(w, `{"plugin_id":"p2","count":0,"versions":[]}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/capabilities":
			fmt.Fprint(w, `{"ok":true,"id":"CVER-2","status":"draft"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/capability-versions/CVER-1/acceptance":
			fmt.Fprint(w, `{"ok":true,"gate_required":true,"acceptance":{"id":"ACC-1","status":"pass","fingerprint":"fp1","checks":[],"summary":{"source_rows":3},"created_at":"2026-12-29T02:00:00Z"}}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/capability-versions/CVER-1/transition":
			fmt.Fprint(w, `{"ok":true,"id":"CVER-1","status":"validated"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/p1/capability-versions/CVER-1/rollback":
			fmt.Fprint(w, `{"ok":true,"restored":"order.read@1.0"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosCapabilitiesFor("TEN-X")
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	if len(d.Plugins) != 2 || d.Per["p1"] == nil || d.Per["p1"].Versions == nil || d.Per["p1"].Versions.Count != 1 ||
		d.Per["p1"].Versions.Versions[0].Status != "draft" || d.Per["p2"].Versions.Count != 0 {
		t.Fatalf("decode = %+v", d)
	}
	reg, err := c.cosCapabilityRegisterFor("TEN-X", "p1", " order.read ", "1.1", " 改说明 ")
	if err != nil || reg.ID != "CVER-2" || reg.Status != "draft" {
		t.Fatalf("register = %+v err=%v", reg, err)
	}
	acc, err := c.cosCapabilityAcceptanceFor("TEN-X", "p1", "CVER-1")
	if err != nil || !acc.OK || !acc.GateRequired || acc.Acceptance == nil || acc.Acceptance.Status != "pass" {
		t.Fatalf("acceptance = %+v err=%v", acc, err)
	}
	if err := c.cosCapabilityTransitionFor("TEN-X", "p1", "CVER-1", " validated "); err != nil {
		t.Fatal(err)
	}
	if err := c.cosCapabilityRollbackFor("TEN-X", "p1", "CVER-1"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 7 {
		t.Fatalf("calls = %v", calls)
	}
	if bodies[3]["capability_id"] != "order.read" || bodies[3]["version"] != "1.1" || bodies[3]["change_note"] != "改说明" {
		t.Fatalf("register body = %v", bodies[3])
	}
	if strings.TrimSpace(fmt.Sprint(bodies[4]["base_url"])) == "" {
		t.Fatalf("acceptance base_url missing: %v", bodies[4])
	}
	if bodies[5]["status"] != "validated" {
		t.Fatalf("transition body = %v", bodies[5])
	}

	// 验收闸拒绝 / 跳级 400 透传
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		fmt.Fprint(w, `{"detail":"状态只能逐级推进（draft 的下一步是 validated），不能跳到 published","code":"BAD_TRANSITION"}`)
	}))
	defer srvErr.Close()
	cErr := &cosClient{base: srvErr.URL, hc: srvErr.Client()}
	err = cErr.cosCapabilityTransitionFor("TEN-X", "p1", "CVER-1", "published")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 400 || !strings.Contains(he.Msg, "状态只能逐级推进") {
		t.Fatalf("transition err = %#v", err)
	}
}

func TestCosCapabilityFormatters(t *testing.T) {
	for in, want := range map[string]string{"draft": "草稿", "validated": "已验证", "approved": "已批准", "published": "已发布", "deprecated": "已淘汰", "quarantined": "已隔离", "x": "其他状态"} {
		if got := cosCapabilityStatusLabel(in); got != want {
			t.Errorf("label %s = %q", in, got)
		}
	}
	if got := cosCapabilityNextStatus("draft"); got != "validated" {
		t.Errorf("next draft = %q", got)
	}
	if got := cosCapabilityNextStatus("published"); got != "" {
		t.Errorf("next published = %q", got)
	}
	acc := &cosCapabilityAcceptanceResp{GateRequired: true, Acceptance: &cosCapabilityAcceptanceView{Status: "pass", CreatedAt: "2026-12-29T02:00:00Z"}}
	if got := cosCapabilityAcceptanceSummary(acc); !strings.Contains(got, "验收通过") || !strings.Contains(got, "验收闸开启") {
		t.Errorf("acceptance summary = %q", got)
	}
	if got := cosCapabilityAcceptanceSummary(nil); !strings.Contains(got, "无结果明细") {
		t.Errorf("nil accept = %q", got)
	}
}
