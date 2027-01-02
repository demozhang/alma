package app

// 系统管理/平台控制台审计（2027-01-02，C1–C15 / §8 回归守卫）。
// 覆盖：建号归属必选+确认条含归属、启停用文案、失败保留表单、密码遮蔽、
// 控制台 ⌘K 裁剪、导航单源、隐藏设置与小诺助理、钻取写门统一、租户错误全页签可见、
// 治理租户标签用名称、主文案无角色英文码、页头去刷新/指南隐藏刷新、URL 页签+目标租户恢复、
// 窄屏 560 页头不裁字。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosAuditUsersLoadedState() *cosPlatformAdminState {
	return &cosPlatformAdminState{
		tab:            "users",
		loaded:         true,
		tenants:        []cosPlatformTenant{{ID: "TEN-123456", Name: "盛包", Status: "active"}},
		usersLoaded:    true,
		rolesLoadedFor: map[string]bool{"TEN-123456": true},
		rolesByTenant: map[string][]cosConsoleRole{
			"TEN-123456": {
				{ID: "owner", Label: "所有者", BaseRole: "owner", BaseLabel: "所有者", Builtin: true},
				{ID: "ops", Label: "运营", BaseRole: "ops", BaseLabel: "运营", Builtin: true},
				{ID: "viewer", Label: "只读", BaseRole: "viewer", BaseLabel: "只读", Builtin: true},
				{ID: "ROLE-DISP", Label: "调度主管", BaseRole: "ops", BaseLabel: "运营"},
			},
		},
		users: []cosMember{
			{ID: "USR-1", Email: "boss@a.com", DisplayName: "老板", Role: "owner", Status: "active"},
			{ID: "USR-2", Email: "li@a.com", DisplayName: "李四", Role: "ops", RoleID: "ROLE-DISP", TenantID: "TEN-123456", Status: "active"},
		},
	}
}

func TestCosPlatformUserCreateRequiresTenantAndConfirmShowsTenant(t *testing.T) {
	for _, bad := range []string{"", "   "} {
		if err := cosPlatformValidateNewUserTarget(bad); err == nil {
			t.Errorf("empty tenant choice %q must be rejected", bad)
		}
	}
	if err := cosPlatformValidateNewUserTarget(cosPlatformAccountChoice); err != nil {
		t.Fatalf("explicit platform choice must pass: %v", err)
	}
	if tid, plat := cosPlatformCreateTarget(cosPlatformAccountChoice); tid != "" || !plat {
		t.Errorf("platform choice = (%q,%v)", tid, plat)
	}
	if tid, plat := cosPlatformCreateTarget(" TEN-123456 "); tid != "TEN-123456" || plat {
		t.Errorf("tenant choice = (%q,%v)", tid, plat)
	}

	st := &cosPlatformAdminState{tenants: []cosPlatformTenant{{ID: "TEN-123456", Name: "盛包"}}}
	got := cosPlatformUserCreateConfirmText("new@a.com", "运营", st, "TEN-123456", false)
	for _, want := range []string{"账号：new@a.com", "角色：运营", "归属：盛包 · …3456", "可登录该租户", "审计"} {
		if !strings.Contains(got, want) {
			t.Errorf("tenant confirm text missing %q: %q", want, got)
		}
	}
	plat := cosPlatformUserCreateConfirmText("new@a.com", "所有者", st, "", true)
	for _, want := range []string{"账号：new@a.com", "角色：所有者", "归属：平台账号（跨租户管理权限）", "全部租户", "审计"} {
		if !strings.Contains(plat, want) {
			t.Errorf("platform confirm text missing %q: %q", want, plat)
		}
	}

	// 空归属在发请求前拦截（不默认平台账号）。
	cosResetPlatformAdminState(t)
	panel := &cosPanel{client: &cosClient{platform: true, base: "http://127.0.0.1:1"}}
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "users", nuIdentifier: "new@a.com", nuPassword: "password123"}
	(&App{}).cosPlatformUsersCreate(panel)
	if cosPlatformAdminSt.busy != "" {
		t.Fatalf("empty tenant must not start request, busy=%q", cosPlatformAdminSt.busy)
	}
	if !strings.Contains(cosPlatformAdminSt.actErr, "请选择归属租户") {
		t.Errorf("empty tenant error = %q", cosPlatformAdminSt.actErr)
	}
}

func TestCosPlatformUserStatusNoteVerb(t *testing.T) {
	cosResetPlatformAdminState(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"users":[{"id":"USR-1","email":"a@b.com","display_name":"张三","role":"owner","tenant_id":null,"status":"active"}]}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/auth/users/USR-1":
			fmt.Fprint(w, `{"user":{"id":"USR-1","email":"a@b.com","display_name":"张三","role":"owner","tenant_id":null,"status":"disabled"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"detail":"not found"}`)
		}
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}}
	a := &App{}

	u := cosMember{ID: "USR-1", Email: "a@b.com", DisplayName: "张三", Role: "owner", Status: "active"}
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "users", usersLoaded: true, users: []cosMember{u}}
	a.cosPlatformUsersSetStatus(panel, u, false)
	cosWaitFor(t, "disable note verb", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && strings.Contains(st.note, "停用账号 张三 成功")
	})
	if st := cosPlatformAdminSt; st.busy != "" || strings.Contains(st.note, "启用账号") {
		t.Fatalf("disable note = %q busy=%q", st.note, st.busy)
	}

	u.Status = "disabled"
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "users", usersLoaded: true, users: []cosMember{u}}
	a.cosPlatformUsersSetStatus(panel, u, true)
	cosWaitFor(t, "enable note verb", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && strings.Contains(st.note, "启用账号 张三 成功")
	})
	if st := cosPlatformAdminSt; strings.Contains(st.note, "停用账号") {
		t.Fatalf("enable note = %q", st.note)
	}
}

func TestCosPlatformUserCreateKeepsFormOnError(t *testing.T) {
	cosResetPlatformAdminState(t)
	var mu sync.Mutex
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"users":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/auth/users":
			mu.Lock()
			f := fail
			mu.Unlock()
			if f {
				w.WriteHeader(http.StatusBadGateway)
				fmt.Fprint(w, `{"detail":"temporary unavailable"}`)
				return
			}
			fmt.Fprint(w, `{"user":{"id":"USR-9","email":"new@a.com","role":"ops","tenant_id":"TEN-1","status":"active"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"detail":"not found"}`)
		}
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}}
	a := &App{}
	cosPlatformAdminSt = &cosPlatformAdminState{
		tab: "users", loaded: true, usersLoaded: true,
		tenants:      []cosPlatformTenant{{ID: "TEN-1", Name: "盛包", Status: "active"}},
		nuIdentifier: "new@a.com", nuName: "新人", nuPassword: "password123", nuRole: "ops", nuTenant: "TEN-1",
	}
	a.cosPlatformUsersCreate(panel)
	cosWaitFor(t, "create failure settles", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.busy == "" && st.actErr != ""
	})
	st := cosPlatformAdminSt
	if st.nuIdentifier != "new@a.com" || st.nuName != "新人" || st.nuPassword != "password123" || st.nuRole != "ops" || st.nuTenant != "TEN-1" {
		t.Fatalf("failed create must keep form, got ident=%q name=%q pwd=%q role=%q tenant=%q",
			st.nuIdentifier, st.nuName, st.nuPassword, st.nuRole, st.nuTenant)
	}
	if st.oneTimePass != "" || st.oneTimePassFor != "" {
		t.Fatalf("failed create must not set one-time password: %q %q", st.oneTimePassFor, st.oneTimePass)
	}

	mu.Lock()
	fail = false
	mu.Unlock()
	st.actErr = ""
	a.cosPlatformUsersCreate(panel)
	cosWaitFor(t, "create success settles", func() bool {
		s := cosPlatformAdminSt
		return s != nil && s.busy == "" && strings.Contains(s.note, "新建账号 成功") && s.usersLoaded
	})
	if st.nuIdentifier != "" || st.nuName != "" || st.nuPassword != "" || st.nuRole != "" || st.nuTenant != "" {
		t.Fatalf("successful create must clear form: %+v", st)
	}
	if st.oneTimePass != "password123" || st.oneTimePassFor != "new@a.com" || st.oneTimePassCopied {
		t.Fatalf("successful create one-time pass = %q %q %v", st.oneTimePassFor, st.oneTimePass, st.oneTimePassCopied)
	}
}

func TestCosPlatformUsersPasswordMasked(t *testing.T) {
	const secret = "supersecret123"
	cosResetPlatformAdminState(t)
	st := cosAuditUsersLoadedState()
	st.passFor = "USR-2"
	st.passValue = secret
	cosPlatformAdminSt = st
	panel := &cosPanel{client: &cosClient{platform: true, role: "owner", base: "http://127.0.0.1:1"}, prefix: "audit-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { (&App{}).cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1020, 1600)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, secret) {
		t.Fatal("password plaintext must not be rendered in main text")
	}
	if !strings.Contains(texts, "确认重置密码") {
		t.Fatalf("reset password confirm bar missing: %q", texts)
	}
	// 生成密码/新密码输入必须走遮蔽输入框。
	for _, spec := range []struct{ file, want string }{
		{"cos_platform_admin.go", `s.key("plat-user-pwd")), &st.nuPassword).Password()`},
		{"cos_platform_admin.go", `s.key("plat-user-passin-"+u.ID)), &st.passValue).Password()`},
		{"cos_members_write.go", `s.key("member-pwd-"+u.ID)), &ws.userPwd).Password()`},
		{"cos_apps.go", `s.key("app-f-secret")), &f.Secret).Password()`},
	} {
		b, err := os.ReadFile(spec.file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), spec.want) {
			t.Errorf("%s: password input not masked: missing %q", spec.file, spec.want)
		}
	}
}

func TestPlatformPaletteConsoleScoped(t *testing.T) {
	defer withConsoleURL("platform-admin", true)()
	cosResetPlatformAdminState(t)
	st := cosAuditUsersLoadedState()
	cosPlatformAdminSt = st
	s := &cosPanel{client: &cosClient{platform: true, role: "owner"}, section: cosSecPlatformAdmin}
	a := &App{}
	items := a.cosPaletteItems(s)
	labels := make([]string, 0, len(items))
	for _, it := range items {
		labels = append(labels, it.label)
	}
	all := strings.Join(labels, "\n")
	for _, want := range []string{
		"系统管理 · 租户管理", "系统管理 · 平台治理", "系统管理 · 账号与角色", "系统管理 · LLM 网关", "系统管理 · 使用指南",
		"能力版本", "应用市场", "数据源", "映射与权限", "运维与智能", "对账",
		"新建租户", "新建账号（账号与角色）", "切换目标租户 · 盛包 · …3456", "刷新系统管理数据", "退出登录",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("console palette missing %q\n%s", want, all)
		}
	}
	for _, bad := range []string{"工作台", "订单", "客户", "库存", "看板", "小诺", "COS 助手", "设置（规则", "返回小诺"} {
		if strings.Contains(all, bad) {
			t.Errorf("console palette must not include business item %q\n%s", bad, all)
		}
	}
	if len(items) != len(a.cosConsolePaletteItems(s)) {
		t.Fatalf("palette in console mode must equal console set: %d vs %d", len(items), len(a.cosConsolePaletteItems(s)))
	}
}

func TestCosConsoleNavMatchesPlatformTabs(t *testing.T) {
	tabs := cosPlatformTabs()
	nav := cosConsoleNav()
	idx := 0
	for _, e := range nav {
		if e.Group != "系统管理" {
			continue
		}
		if idx >= len(tabs) {
			t.Fatalf("console nav has extra 系统管理 entry %+v", e)
		}
		if e.Tab != tabs[idx].id || e.Label != tabs[idx].label || e.Sec != cosSecPlatformAdmin {
			t.Errorf("nav[%d] = %+v, want tab %+v", idx, e, tabs[idx])
		}
		idx++
	}
	if idx != len(tabs) {
		t.Errorf("console nav 系统管理 entries = %d, want %d", idx, len(tabs))
	}
}

func TestCosConsoleHidesSettingsAndAlmaGroup(t *testing.T) {
	defer withConsoleURL("platform-admin", true)()
	a := &App{}
	s := &cosPanel{client: &cosClient{platform: true}, prefix: "audit-"}
	// 底部「小诺助理」分组在控制台模式直接不渲染。
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Children(func() { a.cosNavBottomRows(c, s, themeLightForTest()) })
	}, 320, 600)
	tt.Frame()
	if got := strings.Join(tt.Texts(), ""); strings.TrimSpace(got) != "" {
		t.Fatalf("console mode must hide alma group in sidebar bottom, got %q", got)
	}
	// 设置按钮只在非控制台模式渲染（源码顺序守卫：if !cosConsoleMode(s) { ... s.key("settings") }）。
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	i := strings.Index(src, `s.key("settings")`)
	if i < 0 {
		t.Fatal("cos_sections.go missing settings button")
	}
	window := src[max(0, i-400):i]
	if !strings.Contains(window, "!cosConsoleMode(s)") {
		t.Fatalf("settings button must be guarded by !cosConsoleMode(s):\n%s", window)
	}
	// 非控制台平台管理员：顶栏给「← 系统管理」返回入口。
	j := strings.Index(src, `s.key("back-system")`)
	if j < 0 || !strings.Contains(src[max(0, j-260):j], "!cosConsoleMode(s)") {
		t.Fatalf("back-system button missing or not guarded in cos_sections.go")
	}

	// 主壳在控制台模式渲染时：无「设置」「小诺助理」入口。
	mock := &cosConsoleReadMock{}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosTenantCapReset()
	t.Cleanup(cosTenantCapReset)
	cosAvailReset()
	t.Cleanup(cosAvailReset)
	cosResetPlatformAdminState(t)
	panel := cosConsoleTestPanel(srv.URL, srv.Client(), true)
	shell := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosMainShell(c, panel, themeLightForTest())
		})
	}, 1220, 820)
	shell.Frame()
	texts := shell.Texts()
	for _, txt := range texts {
		switch strings.TrimSpace(txt) {
		case "设置", "小诺助理", "COS 助手":
			t.Errorf("console shell must hide %q", txt)
		}
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "系统管理") || !strings.Contains(joined, "租户管理") {
		t.Errorf("console shell missing console nav:\n%s", joined)
	}
}

func TestPlatformAdminDrillWritesUniform(t *testing.T) {
	// 7 个租户级 drill 页面：写入口统一 gate 为 控制台只读（canWrite && !cosConsoleMode）。
	files := []string{
		"cos_capabilities.go",
		"cos_apps.go",
		"cos_ops_intel.go",
		"cos_sources_write.go",
		"cos_config_center.go",
		"cos_reconcile_daily_finance.go",
		"cos_reconcile_fix.go",
		"cos_reconcile_ops.go",
	}
	const gate = "cosRoleCanManageConsole(s) && !cosConsoleMode(s)"
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		if !strings.Contains(src, gate) {
			t.Errorf("%s: missing uniform drill write gate %q", f, gate)
		}
		if strings.Contains(src, "canWrite := cosRoleCanManageConsole(s)\n") {
			t.Errorf("%s: un-gated canWrite := cosRoleCanManageConsole(s) found", f)
		}
	}
	// LLM 网关（租户页）平台管理员恒只读。
	if cosLlmGatewayCanWrite(&cosPanel{client: &cosClient{platform: true, role: "owner"}}) {
		t.Error("platform admin must never write on tenant LLM gateway page")
	}
	// 控制台模式 + 平台身份：统一 gate 必为 false。
	s := &cosPanel{client: &cosClient{platform: true, role: "owner"}}
	if cosConsoleMode(s) {
		if cosRoleCanManageConsole(s) && !cosConsoleMode(s) {
			t.Error("console mode must be read-only")
		}
	}
}

func TestPlatformTenantsErrorVisibleInAllTabs(t *testing.T) {
	cosResetPlatformAdminState(t)
	oldLlm := cosPlatformLlmSt
	t.Cleanup(func() { cosPlatformLlmSt = oldLlm })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/auth/users") {
			fmt.Fprint(w, `{"users":[]}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/v1/tenants") {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}, prefix: "audit-"}
	a := &App{}
	for _, tab := range []string{"tenants", "governance", "users", "llm", "guide"} {
		cosPlatformLlmSt = &cosPlatformLlmState{tab: "overview"}
		cosPlatformAdminSt = &cosPlatformAdminState{
			tab: tab, loaded: true, usersLoaded: true,
			err: "租户列表拉取失败：HTTP 403 TENANT_ADMIN_ONLY：这个账号绑着某个台账，开新台账要平台管理员来做。",
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
		}, 1020, 1600)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "租户列表拉取失败：仅租户管理员可操作") {
			t.Errorf("tab %s missing global tenants error: %q", tab, texts)
		}
		if !strings.Contains(texts, "重试拉取租户") {
			t.Errorf("tab %s missing inline retry button", tab)
		}
	}
}

func TestPlatformGovernanceTenantLabelUsesName(t *testing.T) {
	cosResetPlatformAdminState(t)
	st := &cosPlatformAdminState{
		tab:       "governance",
		loaded:    true,
		tenants:   []cosPlatformTenant{{ID: "TEN-123456", Name: "盛包", Status: "active"}},
		govTenant: "TEN-123456", govLoaded: true,
		policy: &cosAppPolicy{InstallApprovalRequired: true, RequireReason: false},
	}
	cosPlatformAdminSt = st
	if got := cosPlatformTenantLabel(st, "TEN-123456"); got != "盛包 · …3456" {
		t.Fatalf("tenant label = %q", got)
	}
	if got := cosConsoleDrillTenantLabel("TEN-123456", "盛包"); got != "盛包 · …3456" {
		t.Fatalf("drill label = %q", got)
	}
	panel := &cosPanel{client: &cosClient{platform: true, base: "http://127.0.0.1:1"}, prefix: "audit-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { (&App{}).cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1020, 1600)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "租户：盛包 · …3456") {
		t.Errorf("governance tenant label must show name+tail, got: %q", texts)
	}
	if strings.Contains(texts, "租户：TEN-123456") {
		t.Errorf("governance tenant label must not be bare id")
	}
}

func TestPlatformCopyHasNoRoleCodesInMainText(t *testing.T) {
	cosResetPlatformAdminState(t)
	panel := &cosPanel{client: &cosClient{platform: true, base: "http://127.0.0.1:1"}, prefix: "audit-"}
	a := &App{}
	roleRe := regexp.MustCompile(`(?i)\b(owner|ops|viewer|guest)\b`)
	relaxedRe := regexp.MustCompile(`(?i)\b(owner|viewer|guest)\b`)
	badRe := regexp.MustCompile(`(?i)\(active\)|\(disabled\)|owner-only|docs/runbooks`)

	render := func(tab string, st *cosPlatformAdminState) string {
		cosPlatformAdminSt = st
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
		}, 1120, 2200)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	check := func(name, texts string, re *regexp.Regexp, alsoDocs bool) {
		if m := re.FindAllString(texts, -1); len(m) > 0 {
			t.Errorf("%s main text leaks role codes %v", name, m)
		}
		if alsoDocs {
			if m := badRe.FindAllString(texts, -1); len(m) > 0 {
				t.Errorf("%s main text leaks raw enums/paths %v", name, m)
			}
		} else if m := regexp.MustCompile(`(?i)\(active\)|\(disabled\)|owner-only`).FindAllString(texts, -1); len(m) > 0 {
			t.Errorf("%s main text leaks raw enums %v", name, m)
		}
	}

	tenants := &cosPlatformAdminState{tab: "tenants", loaded: true, tenants: []cosPlatformTenant{{ID: "TEN-123456", Name: "盛包", Status: "active"}}}
	check("tenants", render("tenants", tenants), roleRe, true)

	gov := &cosPlatformAdminState{
		tab: "governance", loaded: true,
		tenants:   []cosPlatformTenant{{ID: "TEN-123456", Name: "盛包", Status: "active"}},
		govTenant: "TEN-123456", govLoaded: true,
		policy: &cosAppPolicy{InstallApprovalRequired: true, RequireReason: false},
		apps:   []cosAppItem{{AppID: "ai", Name: "AI 助手", Kind: "internal", Installed: false, AvailableScopes: []string{"workspace:read"}}},
		requests: []cosAppRequest{
			{ID: "APRQ-1", AppID: "ai", Kind: "install", Scopes: []string{"workspace:read"}, Reason: "需要", Status: "pending", CreatedBy: "老板"},
			{ID: "APRQ-2", AppID: "ai", Kind: "install", Scopes: []string{"chat:write"}, Reason: "再需要", Status: "rejected", DecisionReason: "超出最小权限", CreatedBy: "老板"},
		},
	}
	check("governance", render("governance", gov), roleRe, true)

	users := cosAuditUsersLoadedState()
	users.nuIdentifier = "new@a.com"
	users.nuPassword = "password123"
	check("users", render("users", users), roleRe, true)

	guide := &cosPlatformAdminState{tab: "guide", loaded: true, tenants: tenants.tenants}
	guideTexts := render("guide", guide)
	check("guide", guideTexts, relaxedRe, false)
}

func TestPlatformAdminRefreshGuideHiddenOrExplained(t *testing.T) {
	cosResetPlatformAdminState(t)
	panel := &cosPanel{client: &cosClient{platform: true, base: "http://127.0.0.1:1"}, prefix: "audit-"}
	a := &App{}
	render := func(st *cosPlatformAdminState) []string {
		cosPlatformAdminSt = st
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
		}, 1120, 2000)
		tt.Frame()
		return tt.Texts()
	}
	tenants := &cosPlatformAdminState{tab: "tenants", loaded: true, tenants: []cosPlatformTenant{{ID: "TEN-1", Name: "盛包", Status: "active"}}}
	for _, tab := range []string{"tenants", "governance", "users"} {
		st := *tenants
		st.tab = tab
		st.usersLoaded = true
		if tab == "governance" {
			st.govTenant = "TEN-1"
			st.govLoaded = true
		}
		for _, txt := range render(&st) {
			if strings.TrimSpace(txt) == "刷新" {
				t.Errorf("tab %s must not render header refresh button", tab)
			}
		}
	}
	guide := &cosPlatformAdminState{tab: "guide", loaded: true, tenants: tenants.tenants}
	for _, txt := range render(guide) {
		if strings.TrimSpace(txt) == "查看使用指南" {
			t.Errorf("guide tab must hide the 查看使用指南 button itself")
		}
	}
	// 租户管理页仍保留「查看使用指南」入口。
	found := false
	for _, txt := range render(tenants) {
		if strings.TrimSpace(txt) == "查看使用指南" {
			found = true
		}
	}
	if !found {
		t.Error("non-guide platform tab must keep 查看使用指南 entry")
	}
}

func TestPlatformAdminTabTenantURLRestore(t *testing.T) {
	defer withConsoleURL("platform-admin", true)()
	oldHash, oldReplace := cosWebHashHook, cosWebReplaceHashHook
	t.Cleanup(func() {
		cosWebHashHook, cosWebReplaceHashHook = oldHash, oldReplace
		cosConsoleDrillClear()
		cosResetPlatformAdminState(t)
	})
	cur := "#/system/users?tenant=TEN-2"
	cosWebHashHook = func() string { return cur }
	cosWebReplaceHashHook = func(h string) { cur = h }
	cosResetPlatformAdminState(t)
	cosConsoleDrillClear()

	st := &cosPlatformAdminState{tab: "tenants"}
	panel := &cosPanel{client: &cosClient{platform: true}, section: cosSecPlatformAdmin, prefix: "audit-"}
	cosPlatformAdminSt = st
	cosPlatformConsoleRestoreURL(panel, st)
	if st.tab != "users" {
		t.Fatalf("restored tab = %q, want users", st.tab)
	}
	a := &App{}
	a.cosConsoleSyncHash(panel, st)
	if cur != "#/system/users" {
		t.Fatalf("synced hash = %q, want #/system/users", cur)
	}

	// governance 页签带租户：hash 里带 tenant。
	cur = "#/system/governance?tenant=TEN-9"
	cosResetPlatformAdminState(t)
	st = &cosPlatformAdminState{tab: "tenants"}
	cosPlatformAdminSt = st
	cosPlatformConsoleRestoreURL(panel, st)
	if st.tab != "governance" || st.govTenant != "TEN-9" {
		t.Fatalf("restored gov = tab %q tenant %q", st.tab, st.govTenant)
	}
	a.cosConsoleSyncHash(panel, st)
	if cur != "#/system/governance?tenant=TEN-9" {
		t.Fatalf("synced gov hash = %q", cur)
	}

	// drill 页（应用市场）恢复目标租户并回写同一 hash。
	cur = "#/system/apps?tenant=TEN-2"
	drill := &cosPanel{client: &cosClient{platform: true}, section: cosSecApps, prefix: "audit-"}
	st = &cosPlatformAdminState{tab: "tenants"}
	cosConsoleDrillClear()
	cosPlatformAdminSt = st
	cosPlatformConsoleRestoreURL(drill, st)
	if got := cosConsoleDrillGetState().tenantID; got != "TEN-2" {
		t.Fatalf("drill restored tenant = %q", got)
	}
	a.cosConsoleSyncHash(drill, st)
	if cur != "#/system/apps?tenant=TEN-2" {
		t.Fatalf("drill synced hash = %q", cur)
	}

	// 不覆盖 runtime 深链（非 #/system/）。
	cur = "#/work-item/W-1"
	a.cosConsoleSyncHash(panel, st)
	if cur != "#/work-item/W-1" {
		t.Fatalf("runtime deep link overwritten: %q", cur)
	}
}

func TestPlatformAdminHeaderNarrow560(t *testing.T) {
	oldMenus := cosOrcaHeaderMenuOpen
	t.Cleanup(func() { cosOrcaHeaderMenuOpen = oldMenus; cosOrcaHeaderFrameW = 0 })
	cosOrcaHeaderMenuOpen = map[string]bool{}
	tabs := cosPlatformTabs()
	p := themeLightForTest()
	s := &cosPanel{prefix: "audit-hdr-"}
	active := "tenants"
	switched := 0
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(560).Height(700).Children(func() {
			cosOrcaHeader(c, s, p, "plat", "系统管理", "仅平台管理员 · 写操作均二次确认并写审计", "", nil,
				tabs, active, func(id string) { active = id; switched++ }, func() {
					(&App{}).cosAdminGuideLinkButton(c, s, p, "plat-guide")
				})
		})
	}, 560, 700)
	tt.Frame()
	if over := cosUXOverflowTexts(tt, 560); len(over) > 0 {
		t.Fatalf("560 宽页头文本越界：%v", over)
	}
	for _, txt := range tt.Texts() {
		if strings.TrimSpace(txt) == "" {
			continue
		}
		for _, r := range tt.FindAll(txt) {
			if r.W <= 0 || r.H <= 0 {
				t.Errorf("560 宽：文本 %q 被裁成 w=%.1f h=%.1f", txt, r.W, r.H)
			}
			if r.X+r.W > 561 {
				t.Errorf("560 宽：文本 %q 越界 x=%.1f w=%.1f", txt, r.X, r.W)
			}
		}
	}
	if err := tt.Click("切换页签"); err != nil {
		t.Fatalf("560 宽缺「切换页签」下拉入口: %v", err)
	}
	tt.Frame()
	menu := strings.Join(tt.Texts(), "\n")
	for _, tb := range tabs {
		if !strings.Contains(menu, tb.label) {
			t.Errorf("560 宽页签菜单缺 %q\n%s", tb.label, menu)
		}
	}
	if err := tt.Click("账号与角色"); err != nil {
		t.Fatalf("560 宽点菜单页签失败: %v", err)
	}
	tt.Frame()
	if switched != 1 || active != "users" {
		t.Fatalf("560 宽菜单页签未切换 switched=%d active=%q", switched, active)
	}
}

func TestPlatformLlmDefaultsToUpstreamWhenEmpty(t *testing.T) {
	cosResetPlatformAdminState(t)
	old := cosPlatformLlmSt
	t.Cleanup(func() { cosPlatformLlmSt = old })
	cosPlatformLlmSt = &cosPlatformLlmState{
		tab: "overview", ovLoaded: true, upstreamLoaded: true,
		overview: &cosPlatformLlmOverview{
			GatewayEnabled: false,
			UpstreamKeys:   cosPlatformLlmKeyCounts{},
		},
	}
	panel := &cosPanel{client: &cosClient{platform: true, role: "owner", base: "http://127.0.0.1:1", hc: http.DefaultClient}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { (&App{}).cosPlatformLlmTab(c, panel, themeLightForTest()) })
	}, 1020, 900)
	tt.Frame()
	if got := cosPlatformLlmSt.tab; got != "upstream" {
		t.Fatalf("empty gateway should default to upstream tab, got %q", got)
	}
	// 手动切到概览后不再被自动拉回上游。
	cosPlatformLlmSt.tabPicked = true
	cosPlatformLlmSt.tab = "overview"
	tt.Frame()
	if got := cosPlatformLlmSt.tab; got != "overview" {
		t.Fatalf("user-picked overview must stay, got %q", got)
	}
}
