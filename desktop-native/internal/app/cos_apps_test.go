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

func TestCosAppsClients(t *testing.T) {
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
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/apps":
			fmt.Fprint(w, `{"items":[{"app_id":"ai","name":"主 Agent","icon":"✦","kind":"internal","description":"d","scopes":["workspace:read"],"available_scopes":["workspace:read","chat:write"],"actions":["chat"],"action_scopes":{"chat":"chat:write"},"tasks":[],"installed":false},{"app_id":"my-app","name":"我的应用","icon":"🧩","kind":"custom","description":"c","url":"https://x","data_url":"","webhook_url":"","scopes":["workspace:read"],"available_scopes":["workspace:read","data:read"],"actions":["do"],"action_scopes":{"do":"data:read"},"tasks":["t1"],"config":{"objects":[]},"installed":true}],"count":2,"workspace_url":"https://waylink"}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/policy":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","policy":{"install_approval_required":true,"require_reason":false}}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests":
			fmt.Fprint(w, `{"items":[{"id":"APRQ-1","app_id":"my-app","kind":"install","scopes":["workspace:read"],"reason":"需要","status":"pending","created_by":"老板","created_at":"2026-12-29T01:00:00Z"}],"count":1}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/apps":
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"app_id":"my-app","name":"我的应用","enabled":true}`)
		case r.Method == "PATCH" && r.URL.Path == "/v1/tenants/TEN-X/slack/apps/my-app":
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"app_id":"my-app","name":"改","enabled":true}`)
		case r.Method == "DELETE" && r.URL.Path == "/v1/tenants/TEN-X/slack/apps/my-app":
			fmt.Fprint(w, `{"ok":true,"app_id":"my-app","enabled":false}`)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/install"):
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"app_id":"my-app","installed":true}`)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/revoke"):
			fmt.Fprint(w, `{"app_id":"my-app","installed":false}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests":
			bodies = append(bodies, b)
			fmt.Fprint(w, `{"ok":true,"request":{"id":"APRQ-2","status":"pending"}}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests/APRQ-2/approve":
			fmt.Fprint(w, `{"ok":true,"installed":true}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests/APRQ-2/reject":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	apps, err := c.cosAppsFor("TEN-X")
	if err != nil || apps.Count != 2 || apps.Items[1].AppID != "my-app" || !apps.Items[1].Installed || apps.WorkspaceURL != "https://waylink" || apps.Items[1].AvailableScopes[1] != "data:read" {
		t.Fatalf("apps = %+v err=%v", apps, err)
	}
	pol, reqs, polErr, err := c.cosAppsGovernanceFor("TEN-X")
	if err != nil || polErr != nil || pol == nil || !pol.InstallApprovalRequired || len(reqs) != 1 || reqs[0].Status != "pending" {
		t.Fatalf("gov = %+v %+v err=%v polErr=%v", pol, reqs, err, polErr)
	}
	post := map[string]any{"app_id": "my-app", "name": "我的应用", "scopes": []string{"workspace:read"}, "config": map[string]any{}}
	if err := c.cosAppJSONFor("TEN-X", "POST", "/slack/apps", post); err != nil {
		t.Fatal(err)
	}
	if err := c.cosAppJSONFor("TEN-X", "PATCH", "/slack/apps/my-app", post); err != nil {
		t.Fatal(err)
	}
	if err := c.cosAppJSONFor("TEN-X", "DELETE", "/slack/apps/my-app", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.cosAppJSONFor("TEN-X", "POST", "/slack/apps/my-app/install", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosAppJSONFor("TEN-X", "POST", "/slack/apps/my-app/revoke", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosAppJSONFor("TEN-X", "POST", "/slack/app-governance/requests", map[string]any{"app_id": "my-app", "reason": "需要"}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosAppJSONFor("TEN-X", "POST", "/slack/app-governance/requests/APRQ-2/approve", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosAppJSONFor("TEN-X", "POST", "/slack/app-governance/requests/APRQ-2/reject", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 11 || paths[1] != "GET /v1/tenants/TEN-X/slack/app-governance/policy" || paths[2] != "GET /v1/tenants/TEN-X/slack/app-governance/requests" {
		t.Fatalf("paths = %v", paths)
	}
	if bodies[0]["app_id"] != "my-app" || bodies[0]["name"] != "我的应用" {
		t.Fatalf("bodies = %v", bodies)
	}
}

func TestCosAppsHelpers(t *testing.T) {
	if got := cosAppCSV(" workspace:read, data:read，workspace:read\n"); len(got) != 2 || got[0] != "workspace:read" || got[1] != "data:read" {
		t.Fatalf("csv = %v", got)
	}
	good := cosAppForm{AppID: "my-app", Name: "我的应用", Scopes: "workspace:read, data:read", Actions: "do", ActionScopesJSON: `{"do":"data:read"}`, ConfigJSON: `{"objects":[]}`, Secret: " s ", AuthType: "basic"}
	f, body, err := cosAppValidateForm(good, true)
	if err != nil || f.Icon != "🧩" || body["name"] != "我的应用" || body["credential"].(map[string]any)["secret"] != "s" {
		t.Fatalf("valid = %+v %+v err=%v", f, body, err)
	}
	cases := []cosAppForm{
		{AppID: "ai", Name: "x", Scopes: "workspace:read"},
		{AppID: "UPPER", Name: "x", Scopes: "workspace:read"},
		{AppID: "ok-app", Name: "", Scopes: "workspace:read"},
		{AppID: "ok-app", Name: "x", Scopes: ""},
		{AppID: "ok-app", Name: "x", Scopes: "bogus:scope"},
		{AppID: "ok-app", Name: "x", Scopes: "workspace:read", Actions: "a", ActionScopesJSON: `{"a":"data:read"}`},
		{AppID: "ok-app", Name: "x", Scopes: "workspace:read", WebhookURL: "ftp://x"},
		{AppID: "ok-app", Name: "x", Scopes: "workspace:read", ConfigJSON: "{"},
		{AppID: "ok-app", Name: "x", Scopes: "workspace:read", Secret: "s", AuthType: "weird"},
	}
	for i, bad := range cases {
		if _, _, err := cosAppValidateForm(bad, true); err == nil {
			t.Errorf("case %d should fail: %+v", i, bad)
		}
	}
	if got := cosAppKindLabel("custom"); got != "自定义" {
		t.Errorf("kind=%q", got)
	}
	if got := cosAppRequestStatusLabel("pending"); got != "待审核" {
		t.Errorf("req=%q", got)
	}
	it := cosAppItem{AppID: "my-app", Name: "n", AvailableScopes: []string{"workspace:read"}, Actions: []string{"a"}, ActionScopes: map[string]string{"a": "workspace:read"}, Config: map[string]any{"objects": []any{}}, Installed: true}
	form := cosAppFormFromItem(it)
	if form.editing != "my-app" || form.Scopes != "workspace:read" || !strings.Contains(form.ActionScopesJSON, `"a"`) || !strings.Contains(form.ConfigJSON, "objects") {
		t.Fatalf("form=%+v", form)
	}
}
