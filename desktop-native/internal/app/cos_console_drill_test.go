package app

// 平台控制台「目标租户」drill-in 守卫（2026-12-29 方案 B 补充）：
//   1. 控制台模式 + 平台身份 + 选中租户 → 6 个租户级 section 的请求走选中租户上下文，页面渲染数据；
//   2. 未选租户 → 不发租户请求、显示「请先选择目标租户」而不是错误；
//   3. 选租户/切租户不写 cos_alma_tenant cookie、不导航离开控制台、cosPollSkip 仍跳过租户轮询；
//   4. 平台级 3 页（租户管理/平台治理/账号与角色）不被选择器干扰；非控制台模式行为不变；
//   5. 选择器加载 /v1/tenants 失败时中文错误块（不露原始 err/URL）。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosResetConsoleDrillState(t *testing.T) {
	t.Helper()
	old := cosConsoleDrillSt
	cosConsoleDrillSt = nil
	t.Cleanup(func() { cosConsoleDrillSt = old })
}

func TestCosConsoleDrillTenantSections(t *testing.T) {
	for _, sec := range []string{cosSecCapabilities, cosSecApps, cosSecSources, cosSecConfigCenter, cosSecOpsIntel, cosSecReconcile, cosSecLlmGateway} {
		if !cosConsoleTenantSection(sec) {
			t.Errorf("section %q must be tenant-level in console", sec)
		}
	}
	// 平台级三页（同一分区）与其它分区不受影响。
	for _, sec := range []string{cosSecPlatformAdmin, cosSecWorkbench, cosSecSettings, cosSecSystem, "", "unknown"} {
		if cosConsoleTenantSection(sec) {
			t.Errorf("section %q must not be tenant-level in console", sec)
		}
	}
}

func TestCosConsoleDrillTenantOverride(t *testing.T) {
	cosResetConsoleDrillState(t)
	defer withConsoleURL("platform-admin", true)()
	drillPanel := &cosPanel{client: &cosClient{platform: true, tenant: "TEN-REAL", tenantName: "真实租户"}, section: cosSecApps}

	// 未选 → 空（不发请求的判定基础）。
	if id, name := cosConsoleDrillTenant(drillPanel); id != "" || name != "" {
		t.Fatalf("unselected drill must be empty, got %q %q", id, name)
	}
	if !cosConsoleDrillNoTenant(drillPanel) {
		t.Error("unselected drill must be NoTenant")
	}
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-A", Name: "盛包"})
	if id, name := cosConsoleDrillTenant(drillPanel); id != "TEN-A" || name != "盛包" {
		t.Fatalf("drill tenant = %q %q, want TEN-A 盛包", id, name)
	}
	if cosConsoleDrillNoTenant(drillPanel) {
		t.Error("selected drill must not be NoTenant")
	}
	// 切租户：内存态直接换，不碰 client.tenant。
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-B", Name: "无人车"})
	if id, _ := cosConsoleDrillTenant(drillPanel); id != "TEN-B" {
		t.Fatalf("after switch drill tenant = %q, want TEN-B", id)
	}
	if drillPanel.client.tenant != "TEN-REAL" {
		t.Fatalf("drill must not touch client.tenant, got %q", drillPanel.client.tenant)
	}
	// 清除 → 空。
	cosConsoleDrillClear()
	if cosConsoleDrillGetState().tenantID != "" {
		t.Fatal("clear must empty drill state")
	}
	if !cosConsoleDrillNoTenant(drillPanel) {
		t.Error("cleared drill must be NoTenant")
	}

	// 平台级分区不受选择器影响：选中后仍回落 client.tenantInfo。
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-A", Name: "盛包"})
	platPanel := &cosPanel{client: &cosClient{platform: true, tenant: "TEN-REAL", tenantName: "真实租户"}, section: cosSecPlatformAdmin}
	if id, name := cosConsoleDrillTenant(platPanel); id != "TEN-REAL" || name != "真实租户" {
		t.Fatalf("platform-admin section must ignore drill, got %q %q", id, name)
	}
	if cosConsoleDrillNoTenant(platPanel) {
		t.Error("platform-admin section must not be NoTenant even with drill state")
	}
	// 非平台身份（即使选中了）→ 回落。
	normalPanel := &cosPanel{client: &cosClient{platform: false, tenant: "TEN-REAL"}, section: cosSecApps}
	if id, _ := cosConsoleDrillTenant(normalPanel); id != "TEN-REAL" {
		t.Fatalf("non-platform must ignore drill, got %q", id)
	}
	// nil 安全。
	if id, _ := cosConsoleDrillTenant(nil); id != "" {
		t.Error("nil panel must be empty")
	}
	if cosConsoleDrillNoTenant(nil) {
		t.Error("nil panel must not be NoTenant")
	}
}

func TestCosConsoleDrillModeOffFallback(t *testing.T) {
	cosResetConsoleDrillState(t)
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-A", Name: "盛包"})
	// 非控制台模式（无 ?open=platform-admin）→ 回落 client.tenantInfo，选择器不可见。
	s := &cosPanel{client: &cosClient{platform: true, tenant: "TEN-X", tenantName: "租户X"}, section: cosSecApps}
	if id, _ := cosConsoleDrillTenant(s); id != "TEN-X" {
		t.Fatalf("non-console mode must fall back, got %q", id)
	}
	if cosConsoleDrillNoTenant(s) {
		t.Error("non-console mode must not be NoTenant")
	}
	if tag := cosConsoleDrillConfirmTag(s); tag != "" {
		t.Errorf("non-console confirm tag must be empty, got %q", tag)
	}
	// 非 Web 构建 → 同样回落。
	cosWebModeOverride = false
	if id, _ := cosConsoleDrillTenant(s); id != "TEN-X" {
		t.Fatalf("native build must fall back, got %q", id)
	}
}

func TestCosConsoleDrillTenantLabel(t *testing.T) {
	if got := cosConsoleDrillTenantLabel("TEN-1234", "盛包"); got != "盛包 · TEN-1234" {
		t.Errorf("short id label = %q", got)
	}
	if got := cosConsoleDrillTenantLabel("TEN-1234567890", "无人车"); got != "无人车 · …7890" {
		t.Errorf("long id label = %q", got)
	}
	if got := cosConsoleDrillTenantLabel("TEN-1", ""); got != "TEN-1" {
		t.Errorf("no name label = %q", got)
	}
	if got := cosConsoleDrillTenantLabel("", "盛包"); got != "盛包" {
		t.Errorf("no id label = %q", got)
	}
	if got := cosConsoleDrillTenantLabel("", ""); got != "（未命名租户）" {
		t.Errorf("empty label = %q", got)
	}
}

func TestCosConsoleDrillSelectNoCookieNoNavigatePollSkipped(t *testing.T) {
	cosResetConsoleDrillState(t)
	defer withConsoleURL("platform-admin", true)()
	var cookieWrites []string
	oldCookieHook := cosWebWriteCookieHook
	cosWebWriteCookieHook = func(name, value string, maxAge int) {
		cookieWrites = append(cookieWrites, name)
	}
	defer func() { cosWebWriteCookieHook = oldCookieHook }()
	var navigations []string
	oldNavHook := cosWebNavigateHook
	cosWebNavigateHook = func(path string) { navigations = append(navigations, path) }
	defer func() { cosWebNavigateHook = oldNavHook }()

	s := &cosPanel{client: &cosClient{platform: true, tenant: "TEN-REAL"}, section: cosSecCapabilities, authed: true}
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-A", Name: "盛包"})
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-B", Name: "无人车"}) // 切租户
	cosConsoleDrillClear()
	if len(cookieWrites) != 0 {
		t.Fatalf("drill must not write cookies, wrote %v", cookieWrites)
	}
	if len(navigations) != 0 {
		t.Fatalf("drill must not navigate, navigated %v", navigations)
	}
	if s.section != cosSecCapabilities {
		t.Fatalf("drill must not change section, got %q", s.section)
	}
	if !cosPollSkip(s) {
		t.Error("console mode must keep skipping tenant business polling after drill")
	}
}

func TestCosConsoleDrillListErrTextNoLeak(t *testing.T) {
	msg := cosConsoleDrillListErrText()
	if !strings.Contains(msg, "拉取失败") {
		t.Fatalf("err text = %q", msg)
	}
	for _, leak := range []string{"http", "://", "/v1/tenants", "Get ", "dial", "502", "TEN-", "secret"} {
		if strings.Contains(msg, leak) {
			t.Errorf("err text leaks raw %q: %q", leak, msg)
		}
	}
}

func TestCosConsoleDrillConfirmTag(t *testing.T) {
	cosResetConsoleDrillState(t)
	// 控制台 + 选中 → 带目标租户。
	defer withConsoleURL("platform-admin", true)()
	s := &cosPanel{client: &cosClient{platform: true}, section: cosSecConfigCenter}
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-12345678", Name: "盛包"})
	if tag := cosConsoleDrillConfirmTag(s); !strings.Contains(tag, "目标租户") || !strings.Contains(tag, "盛包") || !strings.Contains(tag, "5678") {
		t.Errorf("console confirm tag = %q", tag)
	}
	// 未选 → 空。
	cosConsoleDrillClear()
	if tag := cosConsoleDrillConfirmTag(s); tag != "" {
		t.Errorf("unselected confirm tag must be empty, got %q", tag)
	}
	// 平台级分区 → 空。
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-1", Name: "盛包"})
	s2 := &cosPanel{client: &cosClient{platform: true}, section: cosSecPlatformAdmin}
	if tag := cosConsoleDrillConfirmTag(s2); tag != "" {
		t.Errorf("platform page confirm tag must be empty, got %q", tag)
	}
}

// cosDrillMockServer 6 个租户级分区按租户路径返回最小数据 + 记录请求。
type cosDrillMockServer struct {
	mu    sync.Mutex
	calls []string
}

func (m *cosDrillMockServer) hit(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.calls = append(m.calls, r.Method+" "+r.URL.RequestURI())
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
		fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-12-29T01:00:00Z"},{"id":"TEN-2","name":"无人车","status":"active","created_at":"2026-12-28T01:00:00Z"}]`)
	case strings.Contains(r.URL.Path, "/capability-versions"):
		fmt.Fprint(w, `{"plugin_id":"p1","count":0,"versions":[]}`)
	case strings.Contains(r.URL.Path, "/app-plugins"):
		fmt.Fprint(w, `{"plugins":[{"id":"p1","name":"数据源一","status":"active"}],"per":{}}`)
	case strings.Contains(r.URL.Path, "/slack/apps") && !strings.Contains(r.URL.Path, "governance"):
		fmt.Fprint(w, `{"items":[],"count":0}`)
	case strings.Contains(r.URL.Path, "/slack/app-governance/policy"):
		fmt.Fprint(w, `{"policy":{"install_approval_required":true,"require_reason":false}}`)
	case strings.Contains(r.URL.Path, "/slack/app-governance/requests"):
		fmt.Fprint(w, `{"items":[],"count":0}`)
	case strings.Contains(r.URL.Path, "/reconcile"):
		fmt.Fprint(w, `{"platform":{"compare":{}},"ops":{"days":[]}}`)
	case strings.Contains(r.URL.Path, "/observability/overview"):
		fmt.Fprint(w, `{}`)
	case strings.Contains(r.URL.Path, "/observability/review-queue"):
		fmt.Fprint(w, `{"items":[]}`)
	case strings.Contains(r.URL.Path, "/agent/proactive/runs"):
		fmt.Fprint(w, `{"items":[]}`)
	case strings.Contains(r.URL.Path, "/agent/proactive/plans"):
		fmt.Fprint(w, `{"items":[]}`)
	case strings.Contains(r.URL.Path, "/ops/health"):
		fmt.Fprint(w, `{"ok":true}`)
	case strings.Contains(r.URL.Path, "/model/usage"):
		fmt.Fprint(w, `{}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"detail":"not found"}`)
	}
}

func (m *cosDrillMockServer) snapshot() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.calls...)
}

// cosDrillConsolePanel 控制台模式 + 平台身份 + 指定 section 的测试面板。
func cosDrillConsolePanel(sec, base string, hc *http.Client) *cosPanel {
	return &cosPanel{client: &cosClient{platform: true, role: "owner", base: base, hc: hc, tenant: "", tenantName: ""}, section: sec, prefix: "cosm-"}
}

func cosCallsHas(calls []string, want string) bool {
	for _, c := range calls {
		if strings.HasPrefix(c, want) {
			return true
		}
	}
	return false
}

func TestCosConsoleDrillPagesUseSelectedTenant(t *testing.T) {
	mock := &cosDrillMockServer{}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	cosResetPlatformAdminState(t)
	defer withConsoleURL("platform-admin", true)()
	old := coscapabilitiesSt
	coscapabilitiesSt = nil
	t.Cleanup(func() { coscapabilitiesSt = old })

	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-1", Name: "盛包"})
	s := cosDrillConsolePanel(cosSecCapabilities, srv.URL, srv.Client())
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(900).Children(func() {
			a.cosConsoleDrillBar(c, s, themeLightForTest())
			a.coscapabilitiesContent(c, s, themeLightForTest())
		})
	}, 1020, 920)
	tt.Frame()
	cosWaitFor(t, "capabilities loaded for drill tenant", func() bool {
		st := coscapabilitiesSt
		return st != nil && !st.loading && st.data != nil
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"目标租户", "盛包 · TEN-1", "清除", "能力版本 · 插件 1 个", "数据源一"} {
		if !strings.Contains(texts, want) {
			t.Errorf("drill capabilities render missing %q; texts=%q", want, texts)
		}
	}
	if strings.Contains(texts, "未登录或没有可用租户") || strings.Contains(texts, "请先选择目标租户") {
		t.Errorf("selected drill page must not show empty/error states; texts=%q", texts)
	}
	calls := mock.snapshot()
	if !cosCallsHas(calls, "GET /v1/tenants/TEN-1/app-plugins") {
		t.Errorf("capabilities requests = %v, want /v1/tenants/TEN-1/app-plugins", calls)
	}
	for _, c := range calls {
		if strings.Contains(c, "/v1/tenants/") && !strings.Contains(c, "/v1/tenants/TEN-1/") {
			t.Errorf("capabilities request must use selected tenant, got %q", c)
		}
	}

	// 切租户 → 清旧状态重拉，请求走新租户。
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-2", Name: "无人车"})
	tt.Frame()
	cosWaitFor(t, "capabilities reloaded for switched tenant", func() bool {
		st := coscapabilitiesSt
		return st != nil && !st.loading && st.tenant == "TEN-2" && st.data != nil
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "无人车 · TEN-2") {
		t.Errorf("after switch bar must show new tenant; texts=%q", texts)
	}
	calls = mock.snapshot()
	if !cosCallsHas(calls, "GET /v1/tenants/TEN-2/app-plugins") {
		t.Errorf("after switch requests = %v, want /v1/tenants/TEN-2/app-plugins", calls)
	}
}

func TestCosConsoleDrillNoTenantRequestsGuard(t *testing.T) {
	var tenantHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tenants" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-12-29T01:00:00Z"}]`)
			return
		}
		atomic.AddInt32(&tenantHits, 1) // 除租户列表外的任何请求在未选租户时都不该发生
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"detail":"not found"}`)
	}))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	cosResetPlatformAdminState(t)
	defer withConsoleURL("platform-admin", true)()

	secCases := map[string]func(*App, *ui.Context, *cosPanel, *theme.Palette){
		cosSecCapabilities: func(a *App, c *ui.Context, s *cosPanel, p *theme.Palette) { a.coscapabilitiesContent(c, s, p) },
		cosSecApps:         func(a *App, c *ui.Context, s *cosPanel, p *theme.Palette) { a.cosAppsContent(c, s, p) },
		cosSecSources:      func(a *App, c *ui.Context, s *cosPanel, p *theme.Palette) { a.cossourcesContent(c, s, p) },
		cosSecConfigCenter: func(a *App, c *ui.Context, s *cosPanel, p *theme.Palette) { a.cosConfigCenterContent(c, s, p) },
		cosSecOpsIntel:     func(a *App, c *ui.Context, s *cosPanel, p *theme.Palette) { a.cosOpsIntelContent(c, s, p) },
		cosSecReconcile:    func(a *App, c *ui.Context, s *cosPanel, p *theme.Palette) { a.cosreconcileContent(c, s, p) },
	}
	for sec, render := range secCases {
		s := cosDrillConsolePanel(sec, srv.URL, srv.Client())
		a := &App{}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(900).Children(func() {
				a.cosConsoleDrillBar(c, s, themeLightForTest())
				render(a, c, s, themeLightForTest())
			})
		}, 1020, 920)
		// 直接调 Ensure 的入口（cosEnterSection 会调它）：未选租户必须不发请求。
		switch sec {
		case cosSecCapabilities:
			a.coscapabilitiesEnsure(s)
		case cosSecApps:
			a.cosAppsEnsure(s)
		case cosSecSources:
			a.cossourcesEnsure(s)
		case cosSecConfigCenter:
			a.cosConfigCenterEnsure(s)
		case cosSecReconcile:
			a.cosreconcileEnsure(s)
		}
		for i := 0; i < 5; i++ {
			tt.Frame()
			time.Sleep(10 * time.Millisecond)
		}
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "请先选择目标租户") {
			t.Errorf("section %s unselected must show 请先选择目标租户; texts=%q", sec, texts)
		}
		for _, bad := range []string{"未登录或没有可用租户", "拉取失败"} {
			if strings.Contains(texts, bad) {
				t.Errorf("section %s unselected must not show %q; texts=%q", sec, bad, texts)
			}
		}
	}
	if got := atomic.LoadInt32(&tenantHits); got != 0 {
		t.Fatalf("unselected sections must not send tenant requests, got %d", got)
	}
}

func TestCosConsoleDrillBarTenantsLoadFailureChineseError(t *testing.T) {
	cosResetConsoleDrillState(t)
	cosResetPlatformAdminState(t)
	defer withConsoleURL("platform-admin", true)()
	rawLeak := "secret-token-7788 /v1/tenants https://10.0.0.1:8010"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, `{"detail":"`+rawLeak+`"}`)
	}))
	defer srv.Close()
	s := cosDrillConsolePanel(cosSecApps, srv.URL, srv.Client())
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(600).Children(func() {
			a.cosConsoleDrillBar(c, s, themeLightForTest())
			a.cosAppsContent(c, s, themeLightForTest())
		})
	}, 1020, 620)
	tt.Frame()
	cosWaitFor(t, "tenants fetch failed", func() bool {
		st := cosPlatformAdminSt
		return st != nil && !st.loading && st.err != ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"目标租户列表拉取失败", "重试"} {
		if !strings.Contains(texts, want) {
			t.Errorf("drill bar failure must show %q; texts=%q", want, texts)
		}
	}
	for _, leak := range []string{rawLeak, "10.0.0.1", "secret-token", "bad gateway", "502"} {
		if strings.Contains(texts, leak) {
			t.Errorf("drill bar failure leaks %q; texts=%q", leak, texts)
		}
	}
	// 页面本体仍显示中性提示（不因列表失败而报错）。
	if !strings.Contains(texts, "请先选择目标租户") {
		t.Errorf("unselected page must show 请先选择目标租户; texts=%q", texts)
	}
}

func TestCosConsoleDrillBarClearAndReload(t *testing.T) {
	mock := &cosDrillMockServer{}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	cosResetPlatformAdminState(t)
	defer withConsoleURL("platform-admin", true)()
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-1", Name: "盛包"})
	s := cosDrillConsolePanel(cosSecApps, srv.URL, srv.Client())
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(600).Children(func() {
			a.cosConsoleDrillBar(c, s, themeLightForTest())
		})
	}, 1020, 620)
	tt.Frame()
	cosWaitFor(t, "tenants loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.loaded && !st.loading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "盛包 · TEN-1") || !strings.Contains(texts, "清除") {
		t.Fatalf("bar must show selection + clear; texts=%q", texts)
	}
	// 清除按钮：清内存态，label 回空态提示。
	if err := tt.Click("清除"); err != nil {
		t.Fatalf("click 清除: %v", err)
	}
	tt.Frame()
	if cosConsoleDrillGetState().tenantID != "" {
		t.Fatal("clear click must empty drill state")
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "请选择目标租户") {
		t.Errorf("after clear bar must show 请选择目标租户; texts=%q", texts)
	}
	// 刷新租户列表按钮存在并可点（幂等重拉）。
	if err := tt.Click("刷新租户列表"); err != nil {
		t.Fatalf("click 刷新租户列表: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "tenants reloaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.loaded && !st.loading && len(st.tenants) == 2
	})
}

func TestCosConsoleDrillBarNotOnPlatformPages(t *testing.T) {
	cosResetConsoleDrillState(t)
	defer withConsoleURL("platform-admin", true)()
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-1", Name: "盛包"})
	s := &cosPanel{client: &cosClient{platform: true, role: "owner"}, section: cosSecPlatformAdmin, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(600).Children(func() {
			a.cosPlatformAdminContent(c, s, themeLightForTest())
		})
	}, 1020, 620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "目标租户") {
		t.Errorf("platform-admin page must not render drill bar; texts=%q", texts)
	}
}

func TestCosConsoleDrillWiringInMainShell(t *testing.T) {
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if !strings.Contains(src, "cosConsoleMode(s) && cosConsoleTenantSection(s.section)") ||
		!strings.Contains(src, "a.cosConsoleDrillBar(c, s, p)") {
		t.Error("main shell must render drill bar on console tenant sections")
	}
	if !strings.Contains(src, "cosConsoleDrillClear()") {
		t.Error("main shell must clear drill selection when console mode exits")
	}
	if !strings.Contains(src, "cosConsoleDrillSt = nil") {
		t.Error("cosClearSections must clear drill state on logout")
	}
	bd, err := os.ReadFile("cos_console_drill.go")
	if err != nil {
		t.Fatal(err)
	}
	drillSrc := string(bd)
	for _, bad := range []string{"cosWebWriteCookie", "cosWebNavigate", "cosAlmaTenantCookie", "cosSetTenant", `cosWebURLQuery("tenant")`} {
		if strings.Contains(drillSrc, bad) {
			t.Errorf("cos_console_drill.go must not touch %q", bad)
		}
	}
}

// TestCosConsoleDrillSwitchClearsPageState：切租户后旧租户数据不渲染。
func TestCosConsoleDrillSwitchClearsPageState(t *testing.T) {
	mock := &cosDrillMockServer{}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	cosResetPlatformAdminState(t)
	defer withConsoleURL("platform-admin", true)()
	old := cosConfigCenterSt
	cosConfigCenterSt = &cosConfigCenterState{
		tenant:   "TEN-1",
		plugins:  []cosConfigPlugin{{ID: "p-old", Name: "旧租户插件"}},
		selected: "p-old",
		tab:      "mapping",
	}
	t.Cleanup(func() { cosConfigCenterSt = old })

	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-2", Name: "无人车"})
	s := cosDrillConsolePanel(cosSecConfigCenter, srv.URL, srv.Client())
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(900).Children(func() {
			a.cosConsoleDrillBar(c, s, themeLightForTest())
			a.cosConfigCenterContent(c, s, themeLightForTest())
		})
	}, 1020, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 旧租户插件不得渲染（st.tenant != cur → 加载中，然后新数据）。
	if strings.Contains(texts, "旧租户插件") {
		t.Errorf("switched page must not render previous tenant data; texts=%q", texts)
	}
	cosWaitFor(t, "config center loaded for new tenant", func() bool {
		st := cosConfigCenterSt
		return st != nil && !st.loading && st.tenant == "TEN-2" && st.plugins != nil
	})
	tt.Frame()
	calls := mock.snapshot()
	if !cosCallsHas(calls, "GET /v1/tenants/TEN-2/") {
		t.Errorf("config center requests = %v, want TEN-2 path", calls)
	}
}
