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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosResetPlatformAdminState(t *testing.T) {
	t.Helper()
	old := cosPlatformAdminSt
	cosPlatformAdminSt = nil
	t.Cleanup(func() { cosPlatformAdminSt = old })
}

func cosWaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

type cosPlatformCall struct {
	method string
	uri    string
	body   string
	cookie string
}

type cosPlatformMock struct {
	mu       sync.Mutex
	calls    []cosPlatformCall
	apps     []cosAppItem
	policy   cosAppPolicy
	requests []cosAppRequest
}

func (m *cosPlatformMock) record(r *http.Request) string {
	raw, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	m.calls = append(m.calls, cosPlatformCall{r.Method, r.URL.RequestURI(), string(raw), r.Header.Get("Cookie")})
	m.mu.Unlock()
	return string(raw)
}

func (m *cosPlatformMock) snapshot() []cosPlatformCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]cosPlatformCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func (m *cosPlatformMock) handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
		m.record(r)
		fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-12-29T01:00:00Z"},{"id":"TEN-2","name":"无人车","status":"archived","created_at":"2026-12-28T01:00:00Z"}]`)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants":
		m.record(r)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"id":"TEN-NEW","name":"新租户","status":"active","created_at":"2026-12-29T02:00:00Z"}`)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-X/slack/apps":
		m.record(r)
		m.mu.Lock()
		apps := append([]cosAppItem(nil), m.apps...)
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"items": apps, "count": len(apps)})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/policy":
		m.record(r)
		m.mu.Lock()
		pol := m.policy
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"tenant_id": "TEN-X", "policy": pol})
	case r.Method == http.MethodPatch && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/policy":
		raw := m.record(r)
		var body cosAppPolicy
		_ = json.Unmarshal([]byte(raw), &body)
		m.mu.Lock()
		m.policy = body
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "tenant_id": "TEN-X", "policy": body})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests":
		m.record(r)
		m.mu.Lock()
		items := []cosAppRequest{}
		for _, rq := range m.requests {
			if r.URL.Query().Get("status") == "" || rq.Status == r.URL.Query().Get("status") {
				items = append(items, rq)
			}
		}
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "count": len(items)})
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/tenants/TEN-X/slack/apps/") && strings.HasSuffix(r.URL.Path, "/install"):
		m.record(r)
		appID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tenants/TEN-X/slack/apps/"), "/install")
		m.mu.Lock()
		for i := range m.apps {
			if m.apps[i].AppID == appID {
				m.apps[i].Installed = true
			}
		}
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"app_id": appID, "installed": true})
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/tenants/TEN-X/slack/apps/") && strings.HasSuffix(r.URL.Path, "/revoke"):
		m.record(r)
		appID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tenants/TEN-X/slack/apps/"), "/revoke")
		m.mu.Lock()
		for i := range m.apps {
			if m.apps[i].AppID == appID {
				m.apps[i].Installed = false
			}
		}
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"app_id": appID, "installed": false})
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/tenants/TEN-X/slack/app-governance/requests/") && (strings.HasSuffix(r.URL.Path, "/approve") || strings.HasSuffix(r.URL.Path, "/reject")):
		m.record(r)
		rest := strings.TrimPrefix(r.URL.Path, "/v1/tenants/TEN-X/slack/app-governance/requests/")
		parts := strings.Split(rest, "/")
		if len(parts) == 2 {
			id := parts[0]
			m.mu.Lock()
			kept := []cosAppRequest{}
			for _, rq := range m.requests {
				if rq.ID != id {
					kept = append(kept, rq)
				}
			}
			m.requests = kept
			m.mu.Unlock()
		}
		fmt.Fprint(w, `{"ok":true}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"detail":"not found"}`)
	}
}

func TestCosPlatformAdminClients(t *testing.T) {
	var mu sync.Mutex
	var calls []cosPlatformCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, cosPlatformCall{r.Method, r.URL.RequestURI(), string(raw), r.Header.Get("Cookie")})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-12-29T01:00:00Z"},{"id":"TEN-2","name":"无人车","status":"archived","created_at":"2026-12-28T01:00:00Z"}]`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants":
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"id":"TEN-NEW","name":"新租户","status":"active","created_at":"2026-12-29T02:00:00Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-X/slack/apps":
			fmt.Fprint(w, `{"items":[{"app_id":"ai","name":"主 Agent","icon":"✦","kind":"internal","description":"对话","scopes":["chat:write"],"available_scopes":["workspace:read","chat:write"],"installed":false},{"app_id":"my-app","name":"自定义","kind":"custom","installed":false}],"count":2}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/policy":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","policy":{"install_approval_required":true,"require_reason":false}}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/policy":
			fmt.Fprint(w, `{"ok":true,"tenant_id":"TEN-X","policy":{"install_approval_required":false,"require_reason":true}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-X/slack/apps/ai/install":
			fmt.Fprint(w, `{"app_id":"ai","installed":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-X/slack/apps/ai/revoke":
			fmt.Fprint(w, `{"app_id":"ai","installed":false}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests":
			if r.URL.Query().Get("status") != "pending" {
				http.Error(w, `{"detail":"missing status=pending"}`, http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"items":[{"id":"APRQ-1","app_id":"ai","kind":"install","scopes":["workspace:read"],"reason":"需要","status":"pending","created_by":"老板","created_at":"2026-12-29T01:00:00Z"}],"count":1}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests/APRQ-1/approve":
			fmt.Fprint(w, `{"ok":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests/APRQ-1/reject":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"detail":"not found"}`)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), cookie: "cos_session=abc", tenant: "TEN-X"}

	tenants, err := c.cosPlatformTenants()
	if err != nil || len(tenants) != 2 || tenants[0].ID != "TEN-1" || tenants[0].Name != "盛包" || tenants[0].Status != "active" || tenants[0].CreatedAt != "2026-12-29T01:00:00Z" || tenants[1].Status != "archived" {
		t.Fatalf("tenants = %+v err=%v", tenants, err)
	}
	created, err := c.cosPlatformCreateTenant("新租户")
	if err != nil || created.ID != "TEN-NEW" || created.Name != "新租户" {
		t.Fatalf("created = %+v err=%v", created, err)
	}
	apps, err := c.cosPlatformAppsFor("TEN-X")
	if err != nil || len(apps) != 2 || apps[0].AppID != "ai" || apps[0].AvailableScopes[1] != "chat:write" || apps[1].Kind != "custom" {
		t.Fatalf("apps = %+v err=%v", apps, err)
	}
	pol, err := c.cosPlatformGovPolicyFor("TEN-X")
	if err != nil || pol == nil || !pol.InstallApprovalRequired || pol.RequireReason {
		t.Fatalf("policy = %+v err=%v", pol, err)
	}
	if err := c.cosPlatformSetPolicyFor("TEN-X", cosAppPolicy{InstallApprovalRequired: false, RequireReason: true}); err != nil {
		t.Fatalf("patch policy: %v", err)
	}
	reqs, err := c.cosPlatformPendingRequestsFor("TEN-X")
	if err != nil || len(reqs) != 1 || reqs[0].ID != "APRQ-1" || reqs[0].Status != "pending" || len(reqs[0].Scopes) != 1 {
		t.Fatalf("requests = %+v err=%v", reqs, err)
	}
	if err := c.cosPlatformInstallAppFor("TEN-X", "ai", []string{"workspace:read", "chat:write"}); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := c.cosPlatformRevokeAppFor("TEN-X", "ai"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := c.cosPlatformDecideRequestFor("TEN-X", "APRQ-1", true, ""); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := c.cosPlatformDecideRequestFor("TEN-X", "APRQ-1", false, "超出最小权限"); err != nil {
		t.Fatalf("reject: %v", err)
	}

	want := []string{
		"GET /v1/tenants",
		"POST /v1/tenants",
		"GET /v1/tenants/TEN-X/slack/apps",
		"GET /v1/tenants/TEN-X/slack/app-governance/policy",
		"PATCH /v1/tenants/TEN-X/slack/app-governance/policy",
		"GET /v1/tenants/TEN-X/slack/app-governance/requests?status=pending",
		"POST /v1/tenants/TEN-X/slack/apps/ai/install",
		"POST /v1/tenants/TEN-X/slack/apps/ai/revoke",
		"POST /v1/tenants/TEN-X/slack/app-governance/requests/APRQ-1/approve",
		"POST /v1/tenants/TEN-X/slack/app-governance/requests/APRQ-1/reject",
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != len(want) {
		t.Fatalf("calls = %+v", calls)
	}
	for i, w := range want {
		if calls[i].method+" "+calls[i].uri != w {
			t.Errorf("call[%d] = %s %s, want %s", i, calls[i].method, calls[i].uri, w)
		}
		if calls[i].cookie != "cos_session=abc" {
			t.Errorf("call[%d] missing cookie: %q", i, calls[i].cookie)
		}
	}
	var postTenant map[string]any
	_ = json.Unmarshal([]byte(calls[1].body), &postTenant)
	if postTenant["name"] != "新租户" || len(postTenant) != 1 {
		t.Errorf("POST /v1/tenants body = %v", postTenant)
	}
	var patchPolicy map[string]any
	_ = json.Unmarshal([]byte(calls[4].body), &patchPolicy)
	if patchPolicy["install_approval_required"] != false || patchPolicy["require_reason"] != true || len(patchPolicy) != 2 {
		t.Errorf("PATCH policy body = %v", patchPolicy)
	}
	var installBody map[string]any
	_ = json.Unmarshal([]byte(calls[6].body), &installBody)
	scopes, _ := installBody["scopes"].([]any)
	if len(scopes) != 2 || scopes[0] != "workspace:read" || scopes[1] != "chat:write" {
		t.Errorf("install body = %v", installBody)
	}
	if strings.TrimSpace(calls[7].body) != "{}" || strings.TrimSpace(calls[8].body) != "{}" {
		t.Errorf("revoke/approve body = %q %q", calls[7].body, calls[8].body)
	}
	var rejectBody map[string]any
	_ = json.Unmarshal([]byte(calls[9].body), &rejectBody)
	if rejectBody["reason"] != "超出最小权限" {
		t.Errorf("reject body = %v", rejectBody)
	}
}

func TestCosPlatformAdminPolicyFlatDecodeAndHelpers(t *testing.T) {
	p, err := cosPlatformDecodePolicy([]byte(`{"install_approval_required":true,"require_reason":true}`))
	if err != nil || !p.InstallApprovalRequired || !p.RequireReason {
		t.Fatalf("flat policy = %+v err=%v", p, err)
	}
	p2, err := cosPlatformDecodePolicy([]byte(`{"tenant_id":"T","policy":{"install_approval_required":false,"require_reason":true}}`))
	if err != nil || p2.InstallApprovalRequired || !p2.RequireReason {
		t.Fatalf("wrapped policy = %+v err=%v", p2, err)
	}
	if cosPlatformValidateTenantName("") == nil || cosPlatformValidateTenantName(strings.Repeat("长", 121)) == nil {
		t.Error("empty / >120 tenant name should fail")
	}
	if cosPlatformValidateTenantName(strings.Repeat("长", 120)) != nil || cosPlatformValidateTenantName(" 租户 ") != nil {
		t.Error("valid tenant name rejected")
	}
	if cosPlatformBoolLabel(true) != "是" || cosPlatformBoolLabel(false) != "否" {
		t.Error("bool label mismatch")
	}
}

func TestCosPlatformAdminErrorPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"code":"TENANT_ADMIN_ONLY","title":"Platform admin required","detail":"这个账号绑着某个台账，开新台账要平台管理员来做。"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	_, err := c.cosPlatformCreateTenant("新租户")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 {
		t.Fatalf("err = %#v, want typed 403", err)
	}
	if !strings.Contains(err.Error(), "TENANT_ADMIN_ONLY") || !strings.Contains(err.Error(), "这个账号绑着某个台账") {
		t.Fatalf("error detail/code not passed through: %q", err.Error())
	}
	if err := c.cosPlatformRevokeAppFor("TEN-X", "ai"); !errors.As(err, &he) || he.Status != 403 || !strings.Contains(err.Error(), "TENANT_ADMIN_ONLY") {
		t.Fatalf("governance error passthrough failed: %#v", err)
	}
}

func TestCosPlatformAdminGateAndNav(t *testing.T) {
	cosResetPlatformAdminState(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/v1/tenants" {
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-12-29T01:00:00Z"}]`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	// 非平台管理员：导航/命令面板都没有平台管理入口；进分区只显示无权限且零请求。
	nonPanel := &cosPanel{client: &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-CUR"}, prefix: "cosm-"}
	for _, e := range cosNavList(nonPanel) {
		if e.sec == cosSecPlatformAdmin {
			t.Fatalf("non-platform nav must not contain platform-admin: %+v", e)
		}
	}
	if len(cosNavList(nonPanel)) != 11 {
		t.Fatalf("non-platform nav count = %d, want 11 (新 IA 结构)", len(cosNavList(nonPanel)))
	}
	a := &App{}
	for _, it := range a.cosPaletteItems(nonPanel) {
		if it.key == "platform-admin" {
			t.Fatal("non-platform palette must not contain platform-admin")
		}
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, nonPanel, themeLightForTest()) })
	}, 1020, 900)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "无权限") || !strings.Contains(texts, "仅平台管理员") {
		t.Fatalf("non-platform render missing no-permission text: %q", texts)
	}
	for _, forbidden := range []string{"新建租户", "进入该租户", "确认创建", "保存策略", "批准", "安装"} {
		if strings.Contains(texts, forbidden) {
			t.Errorf("non-platform render leaked action label %q: %q", forbidden, texts)
		}
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("non-platform render made %d requests", hits)
	}
	a.cosEnterSection(nonPanel, cosSecPlatformAdmin)
	time.Sleep(20 * time.Millisecond)
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("non-platform enter section made %d requests", hits)
	}

	// 平台管理员：导航尾部/命令面板追加平台管理；页面拉 /v1/tenants 并渲染租户与治理 tab。
	platPanel := &cosPanel{client: &cosClient{role: "owner", platform: true, base: srv.URL, hc: srv.Client(), tenant: "TEN-CUR"}, prefix: "cosm-"}
	nav := cosNavList(platPanel)
	if len(nav) != 12 {
		t.Fatalf("platform nav count = %d, want 12 (新 IA 11 项 + 系统管理)", len(nav))
	}
	navFound := false
	for _, e := range nav {
		if e.sec == cosSecPlatformAdmin {
			navFound = true
			if e.label != "系统管理" || e.group != "" {
				t.Fatalf("platform nav entry = %+v", e)
			}
		}
	}
	if !navFound {
		t.Fatal("platform nav missing platform-admin entry")
	}
	palFound := false
	for _, it := range a.cosPaletteItems(platPanel) {
		if it.key == "platform-admin" {
			palFound = true
		}
	}
	if !palFound {
		t.Fatal("platform palette missing platform-admin entry")
	}

	plTT := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, platPanel, themeLightForTest()) })
	}, 1020, 1200)
	plTT.Frame()
	cosWaitFor(t, "tenants loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.loaded && !st.loading
	})
	plTT.Frame()
	texts = strings.Join(plTT.Texts(), "\n")
	for _, want := range []string{"系统管理", "租户管理", "平台治理", "新建租户", "盛包", "TEN-1", "租户 ID", "创建时间", "进入该租户", "改名/归档暂未开放"} {
		if !strings.Contains(texts, want) {
			t.Errorf("platform render missing %q; texts=%q", want, texts)
		}
	}
	if err := plTT.Click("平台治理"); err != nil {
		t.Fatalf("click governance tab: %v", err)
	}
	plTT.Frame()
	texts = strings.Join(plTT.Texts(), "\n")
	for _, want := range []string{"平台治理（按租户）", "选择租户", "内置应用"} {
		if !strings.Contains(texts, want) {
			t.Errorf("governance tab missing %q; texts=%q", want, texts)
		}
	}
	if got := atomic.LoadInt32(&hits); got < 1 {
		t.Fatalf("platform page should fetch /v1/tenants, hits=%d", got)
	}

	// 退出/换账号清分区状态会重置平台管理状态。
	cosClearSections(&cosPanel{})
	if cosPlatformAdminSt != nil {
		t.Fatal("cosClearSections must reset cosPlatformAdminSt")
	}
}

func TestCosPlatformAdminTenantDoubleConfirm(t *testing.T) {
	cosResetPlatformAdminState(t)
	var mu sync.Mutex
	var postCount int
	var postPath, postBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			postCount++
			postPath, postBody = r.URL.Path, string(raw)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"id":"TEN-NEW","name":"新租户","status":"active","created_at":"2026-12-29T02:00:00Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-12-29T01:00:00Z"},{"id":"TEN-NEW","name":"新租户","status":"active","created_at":"2026-12-29T02:00:00Z"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := &cosPanel{client: &cosClient{role: "owner", platform: true, base: srv.URL, hc: srv.Client(), tenant: "TEN-CUR"}, prefix: "cosm-"}
	cosPlatformAdminSt = &cosPlatformAdminState{
		tab:     "tenants",
		loaded:  true,
		tenants: []cosPlatformTenant{{ID: "TEN-1", Name: "盛包", Status: "active", CreatedAt: "2026-12-29T01:00:00Z"}},
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1020, 1000)
	tt.Frame()

	// 空名校验：不发请求、不进入确认态。
	if err := tt.Click("新建租户"); err != nil {
		t.Fatalf("click 新建租户 (empty): %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "名称必填") {
		t.Errorf("empty name validation missing: %q", texts)
	}
	mu.Lock()
	if postCount != 0 {
		t.Fatalf("empty name sent %d requests", postCount)
	}
	mu.Unlock()

	cosPlatformAdminSt.newName = "新租户"
	tt.Frame()
	if err := tt.Click("新建租户"); err != nil {
		t.Fatalf("click 新建租户: %v", err)
	}
	tt.Frame()
	mu.Lock()
	if postCount != 0 {
		t.Fatalf("first click must not send POST, count=%d", postCount)
	}
	mu.Unlock()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认创建") {
		t.Fatalf("first click should reveal confirm, texts=%q", texts)
	}
	if err := tt.Click("确认创建"); err != nil {
		t.Fatalf("click 确认创建: %v", err)
	}
	cosWaitFor(t, "POST /v1/tenants", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return postCount == 1
	})
	mu.Lock()
	gotPath, gotBody := postPath, postBody
	mu.Unlock()
	if gotPath != "/v1/tenants" {
		t.Fatalf("post path = %q", gotPath)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(gotBody), &body)
	if body["name"] != "新租户" || len(body) != 1 {
		t.Fatalf("post body = %v", body)
	}
	cosWaitFor(t, "create success note", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && strings.Contains(st.note, "成功（写审计）")
	})
}

func TestCosPlatformAdminGovernanceDoubleConfirm(t *testing.T) {
	cosResetPlatformAdminState(t)
	mock := &cosPlatformMock{
		apps: []cosAppItem{
			{AppID: "ai", Name: "主 Agent", Icon: "✦", Kind: "internal", Description: "对话", AvailableScopes: []string{"workspace:read", "chat:write"}, Installed: false},
			{AppID: "my-app", Name: "自定义", Kind: "custom", Installed: false},
		},
		policy: cosAppPolicy{InstallApprovalRequired: true, RequireReason: false},
		requests: []cosAppRequest{
			{ID: "APRQ-1", AppID: "ai", Kind: "install", Scopes: []string{"workspace:read"}, Reason: "需要", Status: "pending", CreatedBy: "老板"},
			{ID: "APRQ-2", AppID: "ai", Kind: "install", Scopes: []string{"chat:write"}, Reason: "再需要", Status: "pending", CreatedBy: "老板"},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(mock.handler))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{role: "owner", platform: true, base: srv.URL, hc: srv.Client(), tenant: "TEN-CUR"}, prefix: "cosm-"}
	cosPlatformAdminSt = &cosPlatformAdminState{
		tab:         "governance",
		loaded:      true,
		tenants:     []cosPlatformTenant{{ID: "TEN-X", Name: "盛包", Status: "active"}},
		govTenant:   "TEN-X",
		govLoaded:   true,
		apps:        append([]cosAppItem(nil), mock.apps...),
		policy:      &cosAppPolicy{InstallApprovalRequired: true, RequireReason: false},
		polApproval: true,
		polReason:   false,
		requests:    append([]cosAppRequest(nil), mock.requests...),
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1120, 2400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"平台治理（按租户）", "AI 助手", "待审批（2）", "APRQ-1", "APRQ-2", "安装需审批：是", "申请需原因：否"} {
		if !strings.Contains(texts, want) {
			t.Errorf("governance render missing %q; texts=%q", want, texts)
		}
	}
	if strings.Contains(texts, "my-app") {
		t.Errorf("governance page should only list builtin apps, got %q", texts)
	}
	callsNow := func() []cosPlatformCall { return mock.snapshot() }

	// 安装：第一次点击只确认，不发请求；确认后才发 POST /install。
	if err := tt.Click("安装"); err != nil {
		t.Fatalf("click 安装: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认安装") {
		t.Fatalf("install confirm not shown: %q", texts)
	}
	if len(callsNow()) != 0 {
		t.Fatalf("install first click sent requests: %+v", callsNow())
	}
	if err := tt.Click("确认安装"); err != nil {
		t.Fatalf("click 确认安装: %v", err)
	}
	cosWaitFor(t, "install request + reload", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && !st.govLoading && strings.Contains(st.note, "安装内置应用 AI 助手")
	})
	calls := callsNow()
	if len(calls) == 0 || calls[0].method != "POST" || calls[0].uri != "/v1/tenants/TEN-X/slack/apps/ai/install" {
		t.Fatalf("install calls = %+v", calls)
	}
	var inst map[string]any
	_ = json.Unmarshal([]byte(calls[0].body), &inst)
	scopes, _ := inst["scopes"].([]any)
	if len(scopes) != 2 || scopes[0] != "workspace:read" || scopes[1] != "chat:write" {
		t.Fatalf("install body = %v", inst)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已安装") {
		t.Fatalf("after install reload should show 已安装, texts=%q", strings.Join(tt.Texts(), "\n"))
	}

	// 撤销：同样二次确认。
	base := len(callsNow())
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("click 撤销: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "确认撤销") {
		t.Fatalf("revoke confirm not shown: %q", strings.Join(tt.Texts(), "\n"))
	}
	if len(callsNow()) != base {
		t.Fatalf("revoke first click sent requests: %+v", callsNow()[base:])
	}
	if err := tt.Click("确认撤销"); err != nil {
		t.Fatalf("click 确认撤销: %v", err)
	}
	cosWaitFor(t, "revoke request + reload", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && !st.govLoading && strings.Contains(st.note, "撤销内置应用 AI 助手")
	})
	calls = callsNow()
	if calls[base].method != "POST" || calls[base].uri != "/v1/tenants/TEN-X/slack/apps/ai/revoke" || strings.TrimSpace(calls[base].body) != "{}" {
		t.Fatalf("revoke call = %+v", calls[base])
	}
	tt.Frame()

	// 批准：第一次点击只确认，确认后 POST /approve。
	base = len(callsNow())
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("click 批准: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认批准申请 APRQ-1") {
		t.Fatalf("approve confirm missing: %q", texts)
	}
	if len(callsNow()) != base {
		t.Fatalf("approve first click sent requests: %+v", callsNow()[base:])
	}
	if err := tt.Click("确认批准"); err != nil {
		t.Fatalf("click 确认批准: %v", err)
	}
	cosWaitFor(t, "approve request + reload", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && !st.govLoading && strings.Contains(st.note, "批准治理申请 APRQ-1")
	})
	calls = callsNow()
	if calls[base].method != "POST" || calls[base].uri != "/v1/tenants/TEN-X/slack/app-governance/requests/APRQ-1/approve" || strings.TrimSpace(calls[base].body) != "{}" {
		t.Fatalf("approve call = %+v", calls[base])
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "APRQ-1 · AI 助手") || !strings.Contains(texts, "APRQ-2 · AI 助手") {
		t.Fatalf("after approve reload texts = %q", texts)
	}

	// 驳回：同样二次确认（旧草稿直接发送，已修）。
	base = len(callsNow())
	if err := tt.Click("驳回"); err != nil {
		t.Fatalf("click 驳回: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认驳回申请 APRQ-2") {
		t.Fatalf("reject confirm missing: %q", texts)
	}
	if len(callsNow()) != base {
		t.Fatalf("reject first click sent requests: %+v", callsNow()[base:])
	}
	// 驳回原因必填（后端同口径 422 APP_REJECT_REASON_REQUIRED）：空白原因不发送。
	if err := tt.Click("确认驳回"); err != nil {
		t.Fatalf("click 确认驳回: %v", err)
	}
	tt.Frame()
	if len(callsNow()) != base || !strings.Contains(strings.Join(tt.Texts(), "\n"), "请填写驳回原因") {
		t.Fatalf("empty reject reason must not send; calls=%+v texts=%q", callsNow()[base:], strings.Join(tt.Texts(), "\n"))
	}
	cosPlatformAdminSt.rejectReason = "超出最小权限"
	tt.Frame()
	if err := tt.Click("确认驳回"); err != nil {
		t.Fatalf("click 确认驳回 with reason: %v", err)
	}
	cosWaitFor(t, "reject request + reload", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && !st.govLoading && strings.Contains(st.note, "驳回治理申请 APRQ-2")
	})
	calls = callsNow()
	if calls[base].method != "POST" || calls[base].uri != "/v1/tenants/TEN-X/slack/app-governance/requests/APRQ-2/reject" {
		t.Fatalf("reject call = %+v", calls[base])
	}
	var rejectReq map[string]any
	_ = json.Unmarshal([]byte(calls[base].body), &rejectReq)
	if rejectReq["reason"] != "超出最小权限" {
		t.Fatalf("reject body = %v", rejectReq)
	}
	tt.Frame()

	// 策略保存：同样二次确认，PATCH body 带两个布尔字段。
	base = len(callsNow())
	if err := tt.Click("保存策略"); err != nil {
		t.Fatalf("click 保存策略: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "确认保存治理策略") {
		t.Fatalf("policy confirm missing: %q", strings.Join(tt.Texts(), "\n"))
	}
	if len(callsNow()) != base {
		t.Fatalf("policy first click sent requests: %+v", callsNow()[base:])
	}
	if err := tt.Click("确认保存"); err != nil {
		t.Fatalf("click 确认保存: %v", err)
	}
	cosWaitFor(t, "policy request + reload", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && !st.govLoading && strings.Contains(st.note, "保存应用治理策略")
	})
	calls = callsNow()
	if calls[base].method != "PATCH" || calls[base].uri != "/v1/tenants/TEN-X/slack/app-governance/policy" {
		t.Fatalf("policy call = %+v", calls[base])
	}
	var patched map[string]any
	_ = json.Unmarshal([]byte(calls[base].body), &patched)
	if patched["install_approval_required"] != true || patched["require_reason"] != false || len(patched) != 2 {
		t.Fatalf("policy patch body = %v", patched)
	}
}

func TestCosPlatformAdminNoLegacyConsoleJump(t *testing.T) {
	for _, fn := range []string{"cos_platform_admin.go", "cos_palette.go", "cos_sections.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"OpenCosConsole", "控制台管理", "去控制台"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s contains legacy console jump %q", fn, bad)
			}
		}
	}
}
