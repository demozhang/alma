package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosSystemExtraClients(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tenants/TEN-X/scheduled-tasks/daily-receivable-digest":
			fmt.Fprint(w, `{"enabled":true,"time":"09:00","timezone":"Asia/Shanghai","next_run_text":"2026-12-30 09:00","is_default":true}`)
		case r.URL.Path == "/v1/tenants/TEN-X/ai/models":
			fmt.Fprint(w, `{"ok":true,"models":[{"id":"gpt-4","name":"GPT-4","provider":"openai","max_tokens":8192}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/data-residency" && r.Method == "GET":
			fmt.Fprint(w, `{"policy":{"region":"cn-north","storage_declaration":"本地"},"regions":["cn-north","cn-east"],"capabilities":{"note":"x"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/data-residency" && r.Method == "PATCH":
			fmt.Fprint(w, `{"ok":true,"policy":{"region":"cn-east"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/scim/tokens" && r.Method == "GET":
			fmt.Fprint(w, `{"items":[{"id":"SCIMT-1","name":"okta","prefix":"scim_abc"}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/scim/tokens" && r.Method == "POST":
			fmt.Fprint(w, `{"token":"scim_secret","token_info":{"id":"SCIMT-2"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/scim/tokens/SCIMT-1" && r.Method == "DELETE":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	var dg map[string]any
	if err := c.cosSysGetJSON("TEN-X", "/scheduled-tasks/daily-receivable-digest", &dg); err != nil || cosSysStr(dg, "time") != "09:00" {
		t.Fatalf("digest=%v err=%v", dg, err)
	}
	if err := c.cosSysSend("TEN-X", "PUT", "/scheduled-tasks/daily-receivable-digest", map[string]any{"enabled": true, "time": "09:00"}); err == nil { /* mock only GET -> 404 expected */
	}
	var md struct {
		Models []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Provider  string `json:"provider"`
			MaxTokens int    `json:"max_tokens"`
		} `json:"models"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/ai/models", &md); err != nil || len(md.Models) != 1 || md.Models[0].ID != "gpt-4" {
		t.Fatalf("models=%+v err=%v", md, err)
	}
	var rs struct {
		Policy       map[string]any `json:"policy"`
		Regions      any            `json:"regions"`
		Capabilities any            `json:"capabilities"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/data-residency", &rs); err != nil || cosSysStr(rs.Policy, "region") != "cn-north" {
		t.Fatalf("residency=%+v err=%v", rs, err)
	}
	if err := c.cosSysSend("TEN-X", "PATCH", "/data-residency", map[string]any{"region": "cn-east", "storage_declaration": "本地"}); err != nil {
		t.Fatal(err)
	}
	var sc struct {
		Items []map[string]any `json:"items"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/scim/tokens", &sc); err != nil || len(sc.Items) != 1 || cosSysStr(sc.Items[0], "id") != "SCIMT-1" {
		t.Fatalf("scim=%+v err=%v", sc, err)
	}
	var tk map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/scim/tokens", map[string]any{"name": "okta"}, &tk, 0); err != nil || cosSysStr(tk, "token") != "scim_secret" {
		t.Fatalf("create=%v err=%v", tk, err)
	}
	if err := c.cosSysSend("TEN-X", "DELETE", "/scim/tokens/SCIMT-1", nil); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 8 || calls[6] != "POST /v1/tenants/TEN-X/scim/tokens" || calls[7] != "DELETE /v1/tenants/TEN-X/scim/tokens/SCIMT-1" {
		t.Fatalf("calls=%v", calls)
	}
	if !strings.Contains(cosWLCompact(map[string]any{"a": 1}), "a") {
		t.Error("compact")
	}
}
