package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCosGroupValidation(t *testing.T) {
	slug, body, err := cosGroupBody(" Team-A ", " 运营组 ", " 描述 ", "a@x.com, B@x.com，a@x.com", true)
	if err != nil || slug != "team-a" || body["name"] != "运营组" || body["description"] != "描述" {
		t.Fatalf("slug=%q body=%v err=%v", slug, body, err)
	}
	ms, _ := body["members"].([]string)
	if len(ms) != 2 || ms[0] != "a@x.com" || ms[1] != "b@x.com" {
		t.Fatalf("members=%v", ms)
	}
	if _, _, err := cosGroupBody("Bad Slug", "n", "", "", true); err == nil {
		t.Error("bad slug should fail")
	}
	if _, _, err := cosGroupBody("ok", "", "", "", true); err == nil {
		t.Error("empty name should fail")
	}
	if _, _, err := cosGroupBody("ok", "n", "", "", false); err != nil {
		t.Errorf("edit should not require slug pattern: %v", err)
	}
	if !cosGroupSlugRe.MatchString("a1_b-c") || cosGroupSlugRe.MatchString("-bad") {
		t.Error("slug regex")
	}
}

func TestCosSsoClients(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tenants/TEN-X/groups" && r.Method == "GET":
			fmt.Fprint(w, `{"items":[{"slug":"ops","name":"运营","description":"d","members":["a@x.com"],"member_count":1}],"count":1}`)
		case r.URL.Path == "/v1/tenants/TEN-X/groups" && r.Method == "POST":
			fmt.Fprint(w, `{"ok":true,"group":{"slug":"ops"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/groups/ops" && r.Method == "PATCH":
			fmt.Fprint(w, `{"ok":true,"group":{"slug":"ops"}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/groups/ops" && r.Method == "DELETE":
			fmt.Fprint(w, `{"ok":true,"deleted":true}`)
		case r.URL.Path == "/v1/tenants/TEN-X/sso/oidc/config" && r.Method == "GET":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","config":{"enabled":false,"display_name":"企业单点登录","issuer":"","client_id":"","client_secret_env":"COS_OIDC_CLIENT_SECRET","scopes":["openid","email"],"redirect_uri":"","email_domains":["x.com"],"token_auth_method":"client_secret_post","secret_configured":false}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/sso/oidc/config" && r.Method == "PATCH":
			fmt.Fprint(w, `{"ok":true,"config":{"enabled":true}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/sso/oidc/test":
			fmt.Fprint(w, `{"ok":true,"jwks_keys":2,"latency_ms":10,"secret_configured":false,"note":"ok"}`)
		case r.URL.Path == "/v1/tenants/TEN-X/sso/saml/config" && r.Method == "GET":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","config":{"enabled":false,"idp_entity_id":"","idp_sso_url":"","idp_x509_cert":"","sp_entity_id":"","email_attribute":"email"},"capabilities":{"login_flow":true}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/sso/saml/config" && r.Method == "PATCH":
			fmt.Fprint(w, `{"ok":true,"config":{"enabled":true}}`)
		case r.URL.Path == "/v1/tenants/TEN-X/sso/saml/import-metadata":
			fmt.Fprint(w, `{"ok":true,"fields":{"idp_entity_id":"E","idp_sso_url":"https://idp"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	var gr struct {
		Items []cosGroupRow `json:"items"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/groups", &gr); err != nil || len(gr.Items) != 1 || gr.Items[0].Slug != "ops" {
		t.Fatalf("groups=%+v err=%v", gr, err)
	}
	if err := c.cosSysSend("TEN-X", "POST", "/groups", map[string]any{"slug": "ops", "name": "运营"}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosSysSend("TEN-X", "PATCH", "/groups/ops", map[string]any{"name": "运营2"}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosSysSend("TEN-X", "DELETE", "/groups/ops", nil); err != nil {
		t.Fatal(err)
	}
	var or struct {
		Config map[string]any `json:"config"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/sso/oidc/config", &or); err != nil || cosSysStr(or.Config, "token_auth_method") != "client_secret_post" {
		t.Fatalf("oidc=%v err=%v", or, err)
	}
	if err := c.cosSysSend("TEN-X", "PATCH", "/sso/oidc/config", map[string]any{"enabled": true}); err != nil {
		t.Fatal(err)
	}
	var ot map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/sso/oidc/test", map[string]any{}, &ot, 0); err != nil || cosSysStr(ot, "jwks_keys") != "2" {
		t.Fatalf("test=%v err=%v", ot, err)
	}
	var sr struct {
		Config map[string]any `json:"config"`
	}
	if err := c.cosSysGetJSON("TEN-X", "/sso/saml/config", &sr); err != nil || cosSysStr(sr.Config, "email_attribute") != "email" {
		t.Fatalf("saml=%v err=%v", sr, err)
	}
	if err := c.cosSysSend("TEN-X", "PATCH", "/sso/saml/config", map[string]any{"enabled": true}); err != nil {
		t.Fatal(err)
	}
	var mi map[string]any
	if err := c.cosPluginPostJSONFor("TEN-X", "/sso/saml/import-metadata", map[string]any{"metadata_xml": "x"}, &mi, 0); err != nil || mi["fields"] == nil {
		t.Fatalf("import=%v err=%v", mi, err)
	}
	if len(paths) != 10 {
		t.Fatalf("paths=%v", paths)
	}
}
