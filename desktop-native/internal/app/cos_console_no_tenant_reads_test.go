package app

// 平台控制台模式（2026-12-29 方案 B）：登录后引导与刷新不得再读租户业务接口。
// 背景：prod 验收发现控制台会话仍在发 /inbox、/approvals、/slack/mentions、
// /capability-registry 等租户读请求（平台管理员没有租户上下文，被后端按
// TENANT_FORBIDDEN 拒绝并写 action.rejected 审计；无谓的拒绝日志 + 读失败）。
// 本测试锁住：控制台模式下 cosAfterLoginMain / cosFetchInto / cosRefreshMain /
// cosMainShell 都不产生 /v1/tenants/<当前租户>/... 请求；普通租户模式照旧。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type cosConsoleReadMock struct {
	mu    sync.Mutex
	calls []string
}

func (m *cosConsoleReadMock) hit(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/auth/login" {
		m.mu.Lock()
		m.calls = append(m.calls, r.Method+" "+r.URL.Path)
		m.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/v1/tenants":
		fmt.Fprint(w, `[{"id":"TEN-2304A003CD164EDC","name":"无人车"}]`)
	case strings.Contains(r.URL.Path, "/approvals"):
		fmt.Fprint(w, `[]`)
	case strings.Contains(r.URL.Path, "/inbox"):
		fmt.Fprint(w, `{"total":0,"levels":{},"items":[]}`)
	default:
		fmt.Fprint(w, `{}`)
	}
}

func (m *cosConsoleReadMock) snapshot() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.calls...)
}

func (m *cosConsoleReadMock) tenantBusinessCalls() []string {
	var out []string
	for _, c := range m.snapshot() {
		if strings.Contains(c, "/v1/tenants/TEN-2304A003CD164EDC/") {
			out = append(out, c)
		}
	}
	return out
}

func cosConsoleTestPanel(base string, hc *http.Client, platform bool) *cosPanel {
	return &cosPanel{
		client: &cosClient{
			base: base, hc: hc, platform: platform, role: "ops",
			tenant: "TEN-2304A003CD164EDC", tenantName: "无人车",
		},
		authed: true, section: cosSecPlatformAdmin, prefix: "cosm-",
	}
}

func TestCosConsoleModeBootSkipsTenantBusinessReads(t *testing.T) {
	mock := &cosConsoleReadMock{}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosTenantCapReset()
	t.Cleanup(cosTenantCapReset)
	cosAvailReset()
	t.Cleanup(cosAvailReset)
	cosResetPlatformAdminState(t)
	defer withConsoleURL("platform-admin", true)()

	s := cosConsoleTestPanel(srv.URL, srv.Client(), true)
	a := &App{}
	a.cosAfterLoginMain(s)
	a.cosFetchInto(s)
	a.cosRefreshMain(s)

	// 渲染一帧主壳：控制台模式下也不能触发租户能力表读取。
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosMainShell(c, s, themeLightForTest())
		})
	}, 1220, 820)
	tt.Frame()

	cosWaitFor(t, "tenant list fetched", func() bool {
		return cosCallsHas(mock.snapshot(), "GET /v1/tenants")
	})
	// 给可能漏出去的异步 goroutine 一点时间（若存在会在这里现形）。
	time.Sleep(120 * time.Millisecond)

	if bad := mock.tenantBusinessCalls(); len(bad) > 0 {
		t.Fatalf("console mode must not read tenant business APIs, got %v", bad)
	}
	for _, c := range mock.snapshot() {
		for _, banned := range []string{"/inbox", "/approvals", "/approval-settings", "/capability-registry", "/slack/mentions"} {
			if strings.Contains(c, banned) {
				t.Errorf("console mode boot made tenant-only request %q (banned %q)", c, banned)
			}
		}
	}
	if s.loading {
		t.Error("console mode refresh must clear s.loading")
	}
}

func TestCosTenantModeBootStillFetchesTenantData(t *testing.T) {
	mock := &cosConsoleReadMock{}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosTenantCapReset()
	t.Cleanup(cosTenantCapReset)
	cosAvailReset()
	t.Cleanup(cosAvailReset)
	cosResetPlatformAdminState(t)
	defer withConsoleURL("", false)()

	s := cosConsoleTestPanel(srv.URL, srv.Client(), false)
	s.section = cosSecBrief
	a := &App{}
	a.cosAfterLoginMain(s)
	a.cosFetchInto(s)

	cosWaitFor(t, "tenant boot reads", func() bool {
		calls := mock.snapshot()
		return cosCallsHas(calls, "GET /v1/tenants/TEN-2304A003CD164EDC/inbox") &&
			cosCallsHas(calls, "GET /v1/tenants/TEN-2304A003CD164EDC/approvals") &&
			cosCallsHas(calls, "GET /v1/tenants/TEN-2304A003CD164EDC/capability-registry")
	})
}
