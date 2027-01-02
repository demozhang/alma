package app

// 平台控制台模式守卫（2026-12-29 方案 B）：判定、系统导航表、渲染、轮询跳过。

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// withConsoleURL 临时置 Web 模式 + ?open=platform-admin，返回还原函数。
func withConsoleURL(open string, platform bool) func() {
	cosWebModeOverride = true
	cosWebQueryHook = func(name string) string {
		if name == "open" {
			return open
		}
		return ""
	}
	_ = platform
	return func() {
		cosWebModeOverride = false
		cosWebQueryHook = nil
	}
}

func TestCosConsoleMode(t *testing.T) {
	// 无参数 → 现状（租户业务视图）
	defer withConsoleURL("", false)()
	if cosConsoleMode(&cosPanel{client: &cosClient{platform: true}}) {
		t.Error("no open param must stay normal mode")
	}
	// 参数对但不是平台身份 → 现状
	if cosConsoleMode(&cosPanel{client: &cosClient{platform: false}}) {
		t.Error("non-platform must stay normal mode")
	}
	// nil 安全
	if cosConsoleMode(nil) {
		t.Error("nil panel must be normal mode")
	}
	if cosConsoleMode(&cosPanel{}) {
		t.Error("nil client must be normal mode")
	}
	// 非 Web 构建 → 现状（native 无 URL query）
	cosWebModeOverride = false
	if cosConsoleMode(&cosPanel{client: &cosClient{platform: true}}) {
		t.Error("native build must stay normal mode")
	}
	// Web + 平台 + ?open=platform-admin → 控制台模式
	defer withConsoleURL("platform-admin", true)()
	if !cosConsoleMode(&cosPanel{client: &cosClient{platform: true}}) {
		t.Error("web+platform+open=platform-admin must be console mode")
	}
	// 其它 open 值不算
	defer withConsoleURL("workbench", true)()
	if cosConsoleMode(&cosPanel{client: &cosClient{platform: true}}) {
		t.Error("other open value must stay normal mode")
	}
}

func TestCosConsoleNavTable(t *testing.T) {
	nav := cosConsoleNav()
	if len(nav) != 12 {
		t.Fatalf("console nav entries = %d, want 12 (系统管理 6 页签 + 6 个 drill 页)", len(nav))
	}
	seen := map[string]bool{}
	for _, e := range nav {
		if seen[e.Key] {
			t.Errorf("duplicate console nav key %q", e.Key)
		}
		seen[e.Key] = true
		if e.Sec == "" || e.Label == "" || e.Group == "" {
			t.Errorf("console nav entry incomplete: %+v", e)
		}
	}
	// 三个系统管理页内 tab
	tabs := map[string]bool{}
	for _, e := range nav {
		if e.Group == "系统管理" && e.Sec == cosSecPlatformAdmin {
			tabs[e.Tab] = true
		}
	}
	for _, want := range []string{"tenants", "governance", "users", "llm", "audit", "guide"} {
		if !tabs[want] {
			t.Errorf("console nav missing platform-admin tab %q", want)
		}
	}
	// 深链目标必须是既有 section（不新造业务页面）
	for _, e := range nav {
		if e.Sec == cosSecPlatformAdmin {
			continue
		}
		ok := e.Sec == cosSecCapabilities || e.Sec == cosSecApps || e.Sec == cosSecSources ||
			e.Sec == cosSecConfigCenter || e.Sec == cosSecOpsIntel || e.Sec == cosSecReconcile
		if !ok {
			t.Errorf("console nav deep link %q is not an existing section", e.Sec)
		}
	}
}

func TestCosConsoleNavActive(t *testing.T) {
	st := &cosPlatformAdminState{tab: "users"}
	s := &cosPanel{section: cosSecPlatformAdmin}
	for _, e := range cosConsoleNav() {
		want := (e.Sec == cosSecPlatformAdmin && e.Tab == "users")
		if got := cosConsoleNavActive(s, st, e); got != want {
			t.Errorf("active(%s) = %v, want %v", e.Key, got, want)
		}
	}
	// 不在系统管理页 → 全部不高亮
	s2 := &cosPanel{section: cosSecWorkbench}
	for _, e := range cosConsoleNav() {
		if cosConsoleNavActive(s2, st, e) {
			t.Errorf("active(%s) on workbench should be false", e.Key)
		}
	}
	// tab 未初始化按 tenants 算
	st2 := &cosPlatformAdminState{}
	s3 := &cosPanel{section: cosSecPlatformAdmin}
	if !cosConsoleNavActive(s3, st2, cosConsoleNavEntry{Sec: cosSecPlatformAdmin, Tab: "tenants"}) {
		t.Error("empty tab should count as tenants")
	}
}

func TestCosConsoleNavRendersAndClicks(t *testing.T) {
	a := &App{}
	old := cosPlatformAdminSt
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "tenants"}
	defer func() { cosPlatformAdminSt = old }()
	s := &cosPanel{client: &cosClient{platform: true}, section: cosSecPlatformAdmin}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Children(func() { a.cosConsoleNavRows(c, s, themeLightForTest()) })
	}, 320, 900)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"系统管理", "使用指南", "租户管理", "平台治理", "账号与角色", "LLM 网关", "应用上线", "能力版本", "应用市场", "数据对齐", "数据源", "映射与权限", "运维与智能", "对账"} {
		if !strings.Contains(texts, want) {
			t.Errorf("console nav missing %q", want)
		}
	}
	// 不渲染租户业务分区入口
	for _, bad := range []string{"工作台", "今日运营", "车辆", "计费"} {
		if strings.Contains(texts, bad) {
			t.Errorf("console nav must not render business entry %q", bad)
		}
	}
	// 点「账号与角色」→ 切 users tab 并进系统管理页
	if err := tt.Click("账号与角色"); err != nil {
		t.Fatalf("click 账号与角色: %v", err)
	}
	tt.Frame()
	if s.section != cosSecPlatformAdmin || cosPlatformAdminSt.tab != "users" {
		t.Fatalf("after click section=%q tab=%q", s.section, cosPlatformAdminSt.tab)
	}
}

func TestCosPollSkipConsoleMode(t *testing.T) {
	// 控制台模式 + 有租户 + 已登录 → 仍跳过（不启动租户业务轮询）
	defer withConsoleURL("platform-admin", true)()
	s := &cosPanel{client: &cosClient{platform: true}, authed: true}
	s.client.tenant = "T-UVD"
	s.client.tenantName = "无人车运营"
	if !cosPollSkip(s) {
		t.Error("console mode must skip tenant business polling")
	}
	// 普通租户账号 + 有租户 + 已登录 → 不跳过（现状不变）
	defer withConsoleURL("", false)()
	if cosPollSkip(s) {
		t.Error("normal tenant polling must stay")
	}
	s2 := &cosPanel{client: &cosClient{platform: false}, authed: true}
	s2.client.tenant = "T-SB"
	if cosPollSkip(s2) {
		t.Error("authed tenant must poll")
	}
	// 未登录/无租户 → 跳过（原口径）
	s3 := &cosPanel{client: &cosClient{}}
	if !cosPollSkip(s3) {
		t.Error("empty tenant must skip")
	}
	if !cosPollSkip(nil) {
		t.Error("nil must skip")
	}
}

func TestCosConsoleSidebarTitle(t *testing.T) {
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if !strings.Contains(src, "系统导航") || !strings.Contains(src, "cosConsoleMode(cosMainSt)") {
		t.Error("sidebar title should switch to 系统导航 in console mode")
	}
	if !strings.Contains(src, "a.cosConsoleNavRows(c, s, p)") {
		t.Error("cosNavListRows should render console nav in console mode")
	}
}
