package app

import (
	"encoding/json"
	"fmt"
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

func TestCosPluginRawConfigAndSavePayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins" {
			fmt.Fprint(w, `{"plugins":[{"id":"p1","config":{"objects":[{"type":"customer","id_field":"id","field_map":{"a":"b"}}],"capabilities":{"c1":{}}},"name":"P1"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	raw, err := c.cosPluginRawConfigFor("TEN-X", "p1")
	if err != nil || !strings.Contains(string(raw), "capabilities") {
		t.Fatalf("raw = %s err=%v", raw, err)
	}
	if cosConfigHasMaskedSecret(raw) {
		t.Fatal("clean config should not be masked")
	}
	pl := cosDataPlugin{ID: "p1", PluginType: "custom", AccessMode: "read_only"}
	f := cosPluginEditState{Name: " 新名称 ", Icon: " 🔗 ", Description: " 描述 ", DataURL: " /fetch ", AuthType: "bearer_token"}
	p, err := cosPluginSavePayload(pl, raw, f)
	if err != nil {
		t.Fatal(err)
	}
	if p["name"] != "新名称" || p["icon"] != "🔗" || p["data_url"] != "/fetch" {
		t.Fatalf("payload = %v", p)
	}
	if _, has := p["credential"]; has {
		t.Fatal("blank secret must not send credential")
	}
	cfg, _ := p["config"].(map[string]any)
	if cfg == nil || cfg["capabilities"] == nil || cfg["objects"] == nil {
		t.Fatalf("config not preserved: %v", p["config"])
	}
	f.Secret = " new-secret "
	f.AuthType = "basic"
	p2, err := cosPluginSavePayload(pl, raw, f)
	if err != nil {
		t.Fatal(err)
	}
	cred, _ := p2["credential"].(map[string]any)
	if cred == nil || cred["auth_type"] != "basic" || cred["secret"] != "new-secret" {
		t.Fatalf("credential = %v", p2["credential"])
	}
	// masked config 检测
	masked := json.RawMessage(`{"objects":[],"engine_token":"***"}`)
	if !cosConfigHasMaskedSecret(masked) {
		t.Fatal("masked config not detected")
	}
	// 校验
	const long = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
	if _, err := cosPluginEditValidate(cosPluginEditState{Name: ""}, pl); err == nil {
		t.Error("empty name should fail")
	}
	if _, err := cosPluginEditValidate(cosPluginEditState{Name: "ok", Secret: "s", AuthType: "weird"}, pl); err == nil {
		t.Error("bad auth type should fail")
	}
	if _, err := cosPluginEditValidate(cosPluginEditState{Name: "ok", Description: long + long}, pl); err == nil {
		t.Error("too long description should fail")
	}
}
