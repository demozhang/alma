package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCosSourcesPageHasNoConsoleJump(t *testing.T) {
	for _, fn := range []string{"cos_sources.go", "cos_sources_write.go", "cos_sources_wl.go", "cos_sources_config.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"OpenCosConsole", "控制台管理", "旧控制台"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s still contains old-console reference %q", fn, bad)
			}
		}
	}
}

func TestCosPluginPatchClient(t *testing.T) {
	var gotMethod, gotPath string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/tenants/TEN-X/app-plugins/deny" {
			w.WriteHeader(422)
			fmt.Fprint(w, `{"detail":"Extra inputs are not permitted","code":"extra_forbidden"}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"id":"aichat","action":"updated","changed":["description","credential"],"credential_updated":true}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	resp, err := c.cosPatchPluginFor("TEN-X", "aichat", map[string]any{
		"description": "新描述",
		"credential":  map[string]any{"auth_type": "bearer_token", "secret": "s3cret"},
	})
	if err != nil || !resp.OK || resp.ID != "aichat" || resp.Action != "updated" || !resp.CredentialUpdated || len(resp.Changed) != 2 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
	if gotMethod != "PATCH" || gotPath != "/v1/tenants/TEN-X/app-plugins/aichat" {
		t.Fatalf("path = %s %s", gotMethod, gotPath)
	}
	if _, hasConfig := body["config"]; hasConfig || body["description"] != "新描述" {
		t.Fatalf("body = %v", body)
	}
	cred, _ := body["credential"].(map[string]any)
	if cred == nil || cred["auth_type"] != "bearer_token" || cred["secret"] != "s3cret" {
		t.Fatalf("credential = %v", body["credential"])
	}
	// 422 detail 透传
	_, err = c.cosPatchPluginFor("TEN-X", "deny", map[string]any{"description": "x"})
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 422 || !strings.Contains(he.Msg, "Extra inputs") {
		t.Fatalf("err = %#v", err)
	}
}

func TestCosPluginPatchPayload(t *testing.T) {
	pl := cosDataPlugin{ID: "p1", Name: "旧名", Icon: "🔗", Description: "旧描述", DataURL: "/fetch", ActionsURL: "", PluginType: "custom", AccessMode: "read_only"}
	base := cosPluginEditState{Name: "旧名", Icon: "🔗", Description: "旧描述", DataURL: "/fetch", ActionsURL: "", AuthType: "bearer_token"}
	if _, _, err := cosPluginPatchPayload(pl, base); err == nil {
		t.Fatal("no-op should error")
	}
	f := base
	f.Name = " 新名 "
	f.Description = " 新描述 "
	f.Secret = " new-secret "
	f.AuthType = "basic"
	p, changed, err := cosPluginPatchPayload(pl, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 3 || p["name"] != "新名" || p["description"] != "新描述" {
		t.Fatalf("payload=%v changed=%v", p, changed)
	}
	if _, has := p["config"]; has || p["plugin_type"] != nil || p["access_mode"] != nil {
		t.Fatalf("must not send config/plugin_type/access_mode: %v", p)
	}
	if _, has := p["data_url"]; has {
		t.Fatalf("unchanged data_url must not be sent: %v", p)
	}
	cred, _ := p["credential"].(map[string]any)
	if cred == nil || cred["auth_type"] != "basic" || cred["secret"] != "new-secret" {
		t.Fatalf("credential = %v", p["credential"])
	}
	// 只有凭据变更
	f2 := base
	f2.Secret = "tok"
	p2, changed2, err := cosPluginPatchPayload(pl, f2)
	if err != nil || len(changed2) != 1 || p2["credential"] == nil || len(p2) != 1 {
		t.Fatalf("cred only payload=%v changed=%v err=%v", p2, changed2, err)
	}
	// 清空 data_url 是合法变化（PATCH 传空串）
	f3 := base
	f3.DataURL = ""
	p3, _, err := cosPluginPatchPayload(pl, f3)
	if err != nil || p3["data_url"] != "" {
		t.Fatalf("clear data_url payload=%v err=%v", p3, err)
	}
	// 校验
	if _, _, err := cosPluginPatchPayload(pl, cosPluginEditState{Name: ""}); err == nil {
		t.Error("empty name should fail")
	}
	bad := base
	bad.Secret = "s"
	bad.AuthType = "weird"
	if _, _, err := cosPluginPatchPayload(pl, bad); err == nil {
		t.Error("bad auth type should fail")
	}
	bad2 := base
	bad2.Description = strings.Repeat("长", 201)
	if _, _, err := cosPluginPatchPayload(pl, bad2); err == nil {
		t.Error("too long description should fail")
	}
}
