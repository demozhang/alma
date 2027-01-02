package app

// 系统管理/平台控制台审计第二轮（2027-01-02）：
// 平台 ops 账号页只读、平台审计页签（拉取/分页/搜索/错误重试/中文映射）、
// 治理安装 scopes 勾选与空选择拦截、工作区设置/角色权限未接鉴权开关下线说明、
// 自定义角色新增/编辑二次确认、租户审计 detail 中文摘要、排布页风险处置
// （证据/口径说明/预览只读→提交待审批的请求体与状态）。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosR2ResetMembers(t *testing.T) {
	t.Helper()
	oldMembers, oldTech := cosmembersSt, cosTechOpenSt
	cosmembersSt = &cosmembersState{ws: &cosmembersWriteState{tab: "settings", invHours: "168"}}
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosmembersSt, cosTechOpenSt = oldMembers, oldTech })
}

func cosR2ResetPlanRisk(t *testing.T) {
	t.Helper()
	oldRisk, oldTech := cosPlanRiskSt, cosTechOpenSt
	cosPlanRiskSt = nil
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosPlanRiskSt, cosTechOpenSt = oldRisk, oldTech })
}

func TestCosPlatformTabsIncludeAudit(t *testing.T) {
	tabs := cosPlatformTabs()
	want := []struct{ id, label string }{
		{"tenants", "租户管理"}, {"governance", "平台治理"}, {"users", "账号与角色"},
		{"llm", "LLM 网关"}, {"audit", "平台审计"}, {"guide", "使用指南"},
	}
	if len(tabs) != len(want) {
		t.Fatalf("platform tabs = %+v", tabs)
	}
	for i, w := range want {
		if tabs[i].id != w.id || tabs[i].label != w.label {
			t.Errorf("tab[%d] = %+v, want %+v", i, tabs[i], w)
		}
	}
}

func TestCosPlatformUsersReadOnlyForOps(t *testing.T) {
	cosResetPlatformAdminState(t)
	cosPlatformAdminSt = cosAuditUsersLoadedState()
	a := &App{}
	render := func(role string) string {
		panel := &cosPanel{client: &cosClient{platform: true, role: role, base: "http://127.0.0.1:1"}, prefix: "audit-"}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
		}, 1020, 1600)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}

	ops := render("ops")
	for _, want := range []string{
		"当前平台账号不是所有者：账号新增、改角色、启停用、重置密码、编辑资料仅所有者可写；此处只读展示。",
		"账号共 2 个 · 筛选后 2 个",
		"boss@a.com",
	} {
		if !strings.Contains(ops, want) {
			t.Errorf("ops users tab missing %q", want)
		}
	}
	if strings.Contains(ops, "新建账号（登录账号") || strings.Contains(ops, "新建账号") {
		t.Errorf("ops users tab must hide create form:\n%s", ops)
	}

	owner := render("owner")
	for _, want := range []string{"新建账号（登录账号", "新建账号", "账号共 2 个 · 筛选后 2 个"} {
		if !strings.Contains(owner, want) {
			t.Errorf("owner users tab missing %q", want)
		}
	}
	if strings.Contains(owner, "当前平台账号不是所有者") {
		t.Errorf("owner users tab must not show read-only notice")
	}
}

func TestCosPlatformAuditTabFetchRenderFilterAndRetry(t *testing.T) {
	cosResetPlatformAdminState(t)
	var mu sync.Mutex
	var queries []string
	failNext := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/platform/audit-log" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		fail := failNext
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"detail":"temporary failure"}`)
			return
		}
		switch r.URL.Query().Get("offset") {
		case "0":
			fmt.Fprint(w, `{"items":[
				{"id":"PA-1","actor_id":"USR-1","actor_role":"ops","target_tenant_id":"TEN-123456","method":"POST","path":"/v1/tenants/TEN-123456/auth/users","action":"platform.user.create","created_at":"2026-12-29T01:02:00Z"},
				{"id":"PA-2","actor_id":"USR-1","actor_role":"owner","target_tenant_id":"","method":"POST","path":"/v1/tenants","action":"platform.tenant.create","created_at":"2026-12-29T01:00:00Z"}
			],"count":2,"total":3,"limit":50,"offset":0}`)
		default:
			fmt.Fprint(w, `{"items":[{"id":"PA-3","actor_id":"USR-2","actor_role":"ops","target_tenant_id":"TEN-123456","method":"POST","path":"/v1/tenants/TEN-123456/slack/apps/github/install","action":"platform.app.install","created_at":"2026-12-28T09:00:00Z"}],"count":1,"total":3,"limit":50,"offset":2}`)
		}
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}, prefix: "audit-"}
	a := &App{}
	cosPlatformAdminSt = &cosPlatformAdminState{
		tab: "audit", loaded: true,
		tenants: []cosPlatformTenant{{ID: "TEN-123456", Name: "盛包", Status: "active"}},
	}
	render := func() string {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
		}, 1020, 1600)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}

	a.cosPlatformAuditFetch(panel, true)
	cosWaitFor(t, "audit page1", func() bool {
		s := cosPlatformAdminSt
		return s != nil && s.auditLoaded && !s.auditLoading
	})
	st := cosPlatformAdminSt
	if len(st.auditItems) != 2 || st.auditTotal != 3 || !st.auditMore {
		t.Fatalf("page1 state = items=%d total=%d more=%v", len(st.auditItems), st.auditTotal, st.auditMore)
	}
	texts := render()
	for _, want := range []string{
		"平台审计（只读）",
		"平台审计共 3 条 · 已加载 2 条 · 筛选后 2 条",
		"platform.user.create",
		"操作人 USR-1（运营）",
		"目标租户 盛包 · …3456",
		"请求 POST /v1/tenants/TEN-123456/auth/users",
		"编号 PA-1",
		"加载更多",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("audit tab missing %q", want)
		}
	}
	if strings.Contains(texts, `{"id":"PA-1"`) {
		t.Errorf("audit tab leaked raw JSON in main text")
	}

	// 加载更多：offset 从已加载条数续拉并追加。
	a.cosPlatformAuditFetch(panel, false)
	cosWaitFor(t, "audit page2", func() bool {
		s := cosPlatformAdminSt
		return s != nil && s.auditLoaded && !s.auditLoading && len(s.auditItems) == 3
	})
	st = cosPlatformAdminSt
	if st.auditMore {
		t.Errorf("auditMore should be false after loading all 3 records")
	}
	if st.auditItems[2].ID != "PA-3" || st.auditTotal != 3 {
		t.Fatalf("page2 items = %+v total=%d", st.auditItems, st.auditTotal)
	}
	mu.Lock()
	qs := append([]string(nil), queries...)
	mu.Unlock()
	if len(qs) != 2 || !strings.Contains(qs[0], "offset=0") || !strings.Contains(qs[1], "offset=2") {
		t.Fatalf("audit queries = %v", qs)
	}
	texts = render()
	for _, want := range []string{"平台审计共 3 条 · 已加载 3 条 · 筛选后 3 条", "已加载全部平台审计记录", "platform.app.install"} {
		if !strings.Contains(texts, want) {
			t.Errorf("audit tab after page2 missing %q", want)
		}
	}

	// 搜索只筛已加载记录。
	filtered := cosPlatformFilterAudit(st.auditItems, "github")
	if len(filtered) != 1 || filtered[0].ID != "PA-3" {
		t.Fatalf("filter github = %+v", filtered)
	}
	if len(cosPlatformFilterAudit(st.auditItems, "  ")) != 3 {
		t.Errorf("blank filter must return all items")
	}
	st.auditQ = "github"
	texts = render()
	if !strings.Contains(texts, "平台审计共 3 条 · 已加载 3 条 · 筛选后 1 条") || !strings.Contains(texts, "platform.app.install") {
		t.Errorf("filtered audit render wrong:\n%s", texts)
	}
	if strings.Contains(texts, "platform.tenant.create") {
		t.Errorf("filtered audit render still shows unmatched record")
	}
	st.auditQ = ""

	// 拉取失败：保留错误与重试入口，不清掉已加载数据。
	mu.Lock()
	failNext = true
	mu.Unlock()
	a.cosPlatformAuditFetch(panel, true)
	cosWaitFor(t, "audit fetch error", func() bool {
		s := cosPlatformAdminSt
		return s != nil && s.auditErr != "" && !s.auditLoading
	})
	if len(cosPlatformAdminSt.auditItems) != 3 {
		t.Errorf("failed reload must keep loaded items, got %d", len(cosPlatformAdminSt.auditItems))
	}
	texts = render()
	for _, want := range []string{"重试拉取平台审计", "平台审计共 3 条"} {
		if !strings.Contains(texts, want) {
			t.Errorf("audit error render missing %q", want)
		}
	}
}

func TestCosPlatformInstallScopesSelection(t *testing.T) {
	cosResetPlatformAdminState(t)
	var mu sync.Mutex
	var gotBody map[string]any
	installCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/slack/apps/github/install":
			raw, _ := io.ReadAll(r.Body)
			var b map[string]any
			_ = json.Unmarshal(raw, &b)
			mu.Lock()
			gotBody = b
			installCalls++
			mu.Unlock()
			fmt.Fprint(w, `{"ok":true}`)
		case strings.Contains(r.URL.Path, "/slack/apps"):
			fmt.Fprint(w, `{"apps":[]}`)
		case strings.Contains(r.URL.Path, "/app-governance/requests"):
			fmt.Fprint(w, `{"items":[]}`)
		case strings.Contains(r.URL.Path, "/app-governance/policy"):
			fmt.Fprint(w, `{"policy":{"install_approval_required":true,"require_reason":true}}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}, prefix: "audit-"}
	a := &App{}
	cosPlatformAdminSt = &cosPlatformAdminState{
		tab: "governance", loaded: true, govTenant: "TEN-1", govLoaded: true,
		tenants: []cosPlatformTenant{{ID: "TEN-1", Name: "盛包", Status: "active"}},
		apps: []cosAppItem{{
			AppID: "github", Name: "代码协作", Kind: "builtin",
			AvailableScopes: []string{"repo:read", "repo:write", "issue:write"},
		}},
		confirm: "install:github", installApp: "github",
		installScopes: []string{"repo:read", "repo:write"},
	}
	st := cosPlatformAdminSt
	app := st.apps[0]

	// 确认条渲染：勾选说明 + 已选权限中文 + 至少 1 项 + 写审计。
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1020, 1600)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"勾选授予权限（默认全选，至少保留 1 项）：",
		"确认安装「", "将授予权限：读取代码仓库、管理代码仓库（写审计）", "确认安装", "取消",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("governance install confirm missing %q", want)
		}
	}
	if strings.Contains(texts, "写入工单") && strings.Contains(texts, "将授予权限：读取代码仓库、管理代码仓库、写入工单") {
		t.Errorf("confirm text must only list selected scopes:\n%s", texts)
	}

	// 空权限：发请求前拦截。
	st.confirm, st.installApp, st.installScopes = "", "", nil
	st.actErr = ""
	a.cosPlatformAdminAppAction(panel, app, true, nil)
	if !strings.Contains(st.actErr, "至少保留 1 项权限") {
		t.Fatalf("empty scopes must be rejected, actErr=%q", st.actErr)
	}
	mu.Lock()
	calls := installCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("empty scopes must not send request, calls=%d", calls)
	}

	// 选定权限：请求体只带所选 scopes，成功后清掉选择状态。
	st.actErr = ""
	a.cosPlatformAdminAppAction(panel, app, true, []string{"repo:read", "issue:write"})
	cosWaitFor(t, "install request", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return installCalls == 1
	})
	mu.Lock()
	body := gotBody
	mu.Unlock()
	scopes, _ := body["scopes"].([]any)
	if len(scopes) != 2 || scopes[0] != "repo:read" || scopes[1] != "issue:write" {
		t.Fatalf("install body = %v", body)
	}
	if st.installApp != "" || st.installScopes != nil || st.confirm != "" {
		t.Fatalf("install selection must clear after action: app=%q scopes=%v confirm=%q", st.installApp, st.installScopes, st.confirm)
	}
}

func TestCosWorkspaceSettingsAndRolesUIUnwiredOfflined(t *testing.T) {
	cosR2ResetMembers(t)
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "ws-"}
	d := &cosMembersData{
		Settings: &cosWorkspaceSettingsResp{TenantID: "TEN-X", Settings: cosWorkspaceSettings{
			Name: "盛包", AllowedEmailDomains: []string{"a.com"}, AIEnabled: true,
		}},
		Matrix: &cosWorkspaceRolesResp{Roles: []cosWorkspaceRole{
			{Role: "owner", Label: "所有者", Actions: []string{"view", "edit_workspace", "manage_channels", "manage_members", "manage_apps", "manage_workflows", "export_data", "manage_security"}},
			{Role: "ops", Label: "运营", Actions: []string{"view", "manage_channels", "manage_members", "manage_apps"}},
		}},
		Console: &cosConsoleRolesResp{Roles: []cosConsoleRole{
			{ID: "owner", Label: "所有者", BaseRole: "owner", BaseLabel: "所有者", Builtin: true, MemberCount: 1},
			{ID: "ROLE-FIN", Label: "财务经理", BaseRole: "ops", BaseLabel: "运营", Builtin: false, MemberCount: 3},
		}},
	}
	a := &App{}
	renderSettings := func() string {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Children(func() { a.cosWorkspaceSettingsTab(c, panel, themeLightForTest(), d, true) })
		}, 1020, 1400)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	renderRoles := func() string {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Children(func() { a.cosRolesPermissionTab(c, panel, themeLightForTest(), d, true) })
		}, 1020, 1600)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}

	// 设置页：未接鉴权的模板授权/公开文件入口已下线；只保留真正生效的设置项。
	texts := renderSettings()
	for _, want := range []string{
		"工作区设置（所有者/运营可保存；写审计）",
		"允许邮箱域名",
		"启用 AI 聊天/工具入口",
		"「模板授权」「允许成员共享公开文件」「自定义权限矩阵」尚未接入鉴权，配置不会生效，已暂时下线入口。",
		"保存工作区设置",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("workspace settings missing %q", want)
		}
	}
	for _, bad := range []string{"所有成员可使用模板", "仅所有者/运营可使用模板", "允许成员共享公开文件"} {
		if bad == "允许成员共享公开文件" {
			// 说明文案里以「允许成员共享公开文件」引用下线项，因此只禁止旧的勾选控件文案。
			if strings.Contains(texts, "允许成员共享公开文件（") || strings.Contains(texts, "ws-public-files") {
				t.Errorf("workspace settings must not render public-files switch")
			}
			continue
		}
		if strings.Contains(texts, bad) {
			t.Errorf("workspace settings must not render template authorization control %q", bad)
		}
	}

	// 角色权限页：矩阵只读，说明已下线；自定义角色新增/编辑走二次确认。
	texts = renderRoles()
	for _, want := range []string{
		"系统角色 · 2 个",
		"财务经理",
		"继承权限：",
		"工作区权限矩阵（当前生效的内置角色权限；自定义权限覆盖尚未接入鉴权，编辑已暂时下线）",
		"权限：",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("roles tab missing %q", want)
		}
	}
	for _, bad := range []string{"保存权限矩阵", "重置权限"} {
		if strings.Contains(texts, bad) {
			t.Errorf("roles tab must not render matrix editor control %q", bad)
		}
	}

	ws := cosmembersWriteGet()
	ws.roleLabel, ws.roleBase, ws.roleAddConfirm = "财务经理", "ops", true
	texts = renderRoles()
	for _, want := range []string{
		"确认新增角色「财务经理」（基础权限：运营；写审计）？", "确认新增", "确认新增",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("role add confirm missing %q", want)
		}
	}

	ws.roleAddConfirm = false
	ws.roleEditID, ws.roleEditLabel, ws.roleEditBase, ws.roleEditConfirm = "ROLE-FIN", "财务总监", "ops", "ROLE-FIN"
	texts = renderRoles()
	for _, want := range []string{
		"确认保存角色「财务经理」为「财务总监」",
		"基础权限：运营",
		"3 位成员权限",
		"若会导致租户没有所有者后端会拒绝",
		"写审计",
		"确认保存角色",
		"取消保存",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("role edit confirm missing %q", want)
		}
	}
}

func TestCosSystemAuditDetailHumanized(t *testing.T) {
	oldSys, oldTech := cosSystemSt, cosTechOpenSt
	cosSystemSt = &cosSystemState{
		ttl: "720", methods: "密码登录",
		secAudit: []cosSysAuditItem{{
			ID: "EV-1", CreatedAt: "2026-12-29T01:00:00Z", Actor: "owner", Source: "console",
			Entity: "app_plugin", EntityID: "p1", Op: "plugin.updated",
			Detail: map[string]any{"status": "disabled", "reason": "离职"},
		}},
	}
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosSystemSt, cosTechOpenSt = oldSys, oldTech })
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "sys-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() {
			(&App{}).cosSystemSecurityTab(c, panel, themeLightForTest(), cosSystemSt)
		})
	}, 1020, 1400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "变更：") {
		t.Errorf("audit detail summary missing:\n%s", texts)
	}
	if strings.Contains(texts, `{"status"`) || strings.Contains(texts, `{"reason"`) {
		t.Errorf("audit detail leaked raw JSON into main text")
	}
	if !strings.Contains(texts, "查看技术详情") {
		t.Errorf("audit detail should expose collapsed technical details")
	}
}

func TestCosPlanRiskHelpersAndParams(t *testing.T) {
	if got := cosPlanRiskIntentType("assign"); got != "platform.task.assign_day" {
		t.Errorf("assign intent = %q", got)
	}
	if got := cosPlanRiskIntentType(" set "); got != "platform.task.set_vehicle" {
		t.Errorf("set intent = %q", got)
	}
	if got := cosPlanRiskIntentType("cancel"); got != "platform.task.cancel" {
		t.Errorf("cancel intent = %q", got)
	}
	if got := cosPlanRiskIntentType(""); got != "" {
		t.Errorf("empty intent = %q", got)
	}
	if cosPlanRiskDay(nil) != "" {
		t.Errorf("nil day must be empty")
	}
	if got := cosPlanRiskDay(&cosPlanTasksResp{Day: "2026-12-29", Date: "2026-12-30"}); got != "2026-12-30" {
		t.Errorf("day must prefer date: %q", got)
	}
	if got := cosPlanRiskDay(&cosPlanTasksResp{Day: "2026-12-29"}); got != "2026-12-29" {
		t.Errorf("day fallback = %q", got)
	}
	if cosPlanCancelReasonLabel("vehicle_swap") != "换车/接替" || cosPlanCancelReasonLabel("unknown") != "unknown" {
		t.Errorf("cancel reason labels wrong")
	}
	if len(cosPlanCancelReasons) != 10 {
		t.Errorf("cancel reasons = %d, want 10", len(cosPlanCancelReasons))
	}

	// 排布风险判定
	clean := cosPlanTaskRow{TaskNo: "DP-1", VehicleCode: "V1", VehiclePlate: "鲁B1", Matched: true, VehicleOK: true, CoordsOK: true}
	if cosPlanRiskHasAny(clean) {
		t.Errorf("clean row should not show risk action")
	}
	for name, r := range map[string]cosPlanTaskRow{
		"unmatched":  {TaskNo: "T", VehicleCode: "V1", VehiclePlate: "鲁B1", Matched: false, VehicleOK: true, CoordsOK: true},
		"vehicle_ok": {TaskNo: "T", VehicleCode: "V1", VehiclePlate: "鲁B1", Matched: true, VehicleOK: false, CoordsOK: true},
		"conflict":   {TaskNo: "T", VehicleCode: "V1", VehiclePlate: "鲁B1", Matched: true, VehicleOK: true, CoordsOK: true, ConflictWith: 278329},
		"billing":    {TaskNo: "T", VehicleCode: "V1", VehiclePlate: "鲁B1", Matched: true, VehicleOK: true, CoordsOK: true, BillingWarn: true},
		"no_coords":  {TaskNo: "T", VehicleCode: "V1", VehiclePlate: "鲁B1", Matched: true, VehicleOK: true, CoordsOK: false},
		"no_vehicle": {TaskNo: "T", VehicleCode: "", VehiclePlate: "鲁B1", Matched: true, VehicleOK: true, CoordsOK: true},
		"no_plate":   {TaskNo: "T", VehicleCode: "V1", VehiclePlate: "", Matched: true, VehicleOK: true, CoordsOK: true},
	} {
		if !cosPlanRiskHasAny(r) {
			t.Errorf("risk row %s should show risk action", name)
		}
	}

	// 参数校验
	if _, err := cosPlanRiskParams(&cosPlanRiskState{action: "assign"}, ""); err == nil || !strings.Contains(err.Error(), "排布日期缺失") {
		t.Errorf("empty day err = %v", err)
	}
	if _, err := cosPlanRiskParams(&cosPlanRiskState{action: "assign"}, "2026-12-3"); err == nil {
		t.Errorf("short day must be rejected")
	}
	if _, err := cosPlanRiskParams(&cosPlanRiskState{}, "2026-12-30"); err == nil || !strings.Contains(err.Error(), "请选择处置动作") {
		t.Errorf("empty action err = %v", err)
	}
	p, err := cosPlanRiskParams(&cosPlanRiskState{action: "assign"}, "2026-12-30")
	if err != nil || p["day"] != "2026-12-30" || p["fix_conflicts"] != false || p["fix_conflicts_scope"] != "both" || p["source"] != "ui" {
		t.Fatalf("assign params = %v err=%v", p, err)
	}
	if _, err := cosPlanRiskParams(&cosPlanRiskState{action: "set", openTask: "DP-1"}, "2026-12-30"); err == nil || !strings.Contains(err.Error(), "目标车辆") {
		t.Errorf("set without vehicle err = %v", err)
	}
	if _, err := cosPlanRiskParams(&cosPlanRiskState{action: "set", newVehicle: "X6"}, "2026-12-30"); err == nil || !strings.Contains(err.Error(), "任务号") {
		t.Errorf("set without task err = %v", err)
	}
	p, err = cosPlanRiskParams(&cosPlanRiskState{action: "set", openTask: " DP-1 ", newVehicle: " X6T9001 ", allowConf: true}, "2026-12-30")
	if err != nil || p["task_no"] != "DP-1" || p["new_vehicle"] != "X6T9001" || p["allow_conflict"] != true || p["day"] != "2026-12-30" {
		t.Fatalf("set params = %v err=%v", p, err)
	}
	if _, err := cosPlanRiskParams(&cosPlanRiskState{action: "cancel", openTask: "DP-1"}, "2026-12-30"); err == nil || !strings.Contains(err.Error(), "取消原因") {
		t.Errorf("cancel without reason err = %v", err)
	}
	if _, err := cosPlanRiskParams(&cosPlanRiskState{action: "cancel", openTask: "DP-1", reasonCode: "other"}, "2026-12-30"); err == nil || !strings.Contains(err.Error(), "必须填写备注") {
		t.Errorf("cancel other without note err = %v", err)
	}
	p, err = cosPlanRiskParams(&cosPlanRiskState{action: "cancel", openTask: "DP-1", reasonCode: "other", reasonNote: " 客户改地址 "}, "2026-12-30")
	if err != nil || p["reason_code"] != "other" || p["reason_detail"] != "客户改地址" || p["source"] != "ui" {
		t.Fatalf("cancel other params = %v err=%v", p, err)
	}
	p, err = cosPlanRiskParams(&cosPlanRiskState{action: "cancel", openTask: "DP-1", reasonCode: "vehicle_swap"}, "2026-12-30")
	if err != nil || p["reason_code"] != "vehicle_swap" || p["reason_detail"] != "" {
		t.Fatalf("cancel swap params = %v err=%v", p, err)
	}
}

func TestCosPlanRowCardRiskPanelRenders(t *testing.T) {
	cosR2ResetPlanRisk(t)
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "risktest-"}
	st := &cosplanState{data: &cosPlanTasksResp{Day: "2026-12-30", Date: "2026-12-30"}}
	row := cosPlanTaskRow{
		TaskNo: "DP-261230-001", OriginName: "小橘充电站", DestName: "台湾花园营业店",
		VehicleCode: "", VehiclePlate: "", Matched: false, VehicleOK: false,
		BillingWarn: true, CoordsOK: false, PlannedDepartAt: "2026-12-30T05:00:00",
		Status: "planned", ConflictWith: 278329,
	}
	cosPlanRiskSt = &cosPlanRiskState{
		openTask: row.TaskNo, action: "set", newVehicle: "X6T9001",
		preview: &cosPlanRiskPreview{
			IntentType: "platform.task.set_vehicle", DryRun: true, Eligible: true,
			Warnings: []string{"存在时段冲突，已允许"}, Note: "预览只读，未写平台",
		},
		confirm: true,
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(760).Children(func() {
			(&App{}).cosPlanRowCard(c, panel, themeLightForTest(), row, st)
		})
	}, 780, 1600)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起处置",
		"风险详情与处置 · DP-261230-001",
		"证据：",
		"未匹配", "车辆校验未通过", "计费告警", "起点/终点无坐标", "冲突对象",
		"计费告警：计费与成本口径绑定 per_km 尚未接入在线写口",
		"无坐标：站点经纬度维护尚未接入在线写口",
		"超时未匹配：可先「改车/补派」；确实不发的走「取消计划单」（必带原因）。",
		"一键配车（当日）", "改车 / 补派", "取消计划单", "允许时段冲突",
		"预览通过：可提交待审批。",
		"提示：存在时段冲突，已允许",
		"预览只读，未写平台",
		"确认提交待审批？提交后需另一名 owner/ops 批准，批准前不写平台。",
		"确认提交审批", "关闭处置",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("risk panel missing %q", want)
		}
	}
	if strings.Contains(texts, `{"intent_type"`) {
		t.Errorf("risk panel leaked raw preview JSON into main text")
	}
}

// 768 窄屏 + 深色主题 + 长列表（50 条平台审计）渲染不崩、关键文案在。
func TestCosSysadminRound2Narrow768DarkAndLongList(t *testing.T) {
	cosResetPlatformAdminState(t)
	items := make([]cosPlatformAuditItem, 0, 50)
	for i := 0; i < 50; i++ {
		items = append(items, cosPlatformAuditItem{
			ID: fmt.Sprintf("PA-%03d", i), ActorID: "USR-1", ActorRole: "ops",
			TargetTenantID: "TEN-123456", Method: "POST", Path: "/v1/tenants/TEN-123456/auth/users",
			Action: "platform.user.create", CreatedAt: "2026-12-29T01:02:00Z",
		})
	}
	st := cosAuditUsersLoadedState()
	st.tab = "audit"
	st.auditLoaded = true
	st.auditItems = items
	st.auditTotal = 120
	st.auditMore = true
	cosPlatformAdminSt = st
	a := &App{}
	panel := &cosPanel{client: &cosClient{platform: true, role: "owner", tenant: "TEN-X", base: "http://127.0.0.1:1"}, prefix: "audit-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(768).Children(func() { a.cosPlatformAdminContent(c, panel, theme.Dark()) })
	}, 768, 1600)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"平台审计共 120 条 · 已加载 50 条 · 筛选后 50 条",
		"platform.user.create",
		"编号 PA-000",
		"加载更多",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("768 dark audit long list missing %q", want)
		}
	}

	cosR2ResetPlanRisk(t)
	row := cosPlanTaskRow{
		TaskNo: "DP-261230-001", OriginName: "小橘充电站", DestName: "台湾花园营业店",
		VehicleCode: "", VehiclePlate: "", Matched: false, VehicleOK: false, CoordsOK: false,
		PlannedDepartAt: "2026-12-30T05:00:00", Status: "planned",
	}
	cosPlanRiskSt = &cosPlanRiskState{openTask: row.TaskNo, action: "cancel", reasonCode: "other"}
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(768).Children(func() {
			a.cosPlanRowCard(c, panel, theme.Dark(), row, &cosplanState{data: &cosPlanTasksResp{Date: "2026-12-30"}})
		})
	}, 768, 1600)
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	for _, want := range []string{
		"风险详情与处置 · DP-261230-001",
		"取消原因：其他（必填备注）",
		"取消只允许 planned 待发车计划单",
		"预览（只读）",
		"关闭处置",
	} {
		if !strings.Contains(texts2, want) {
			t.Errorf("768 dark risk panel missing %q", want)
		}
	}
}

func TestCosPlanRiskPreviewAndSubmitFlow(t *testing.T) {
	cosR2ResetPlanRisk(t)
	var mu sync.Mutex
	var previewBody, submitBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-X/agent-intents/preview":
			mu.Lock()
			previewBody = b
			mu.Unlock()
			fmt.Fprint(w, `{"intent_type":"platform.task.set_vehicle","dry_run":true,"eligible":true,"summary":{"moved":1},"warnings":["存在时段冲突，已允许"],"note":"预览只读，未写平台"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-X/agent-intents":
			mu.Lock()
			submitBody = b
			mu.Unlock()
			fmt.Fprint(w, `{"ok":true,"approval_id":"APR-123"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), role: "owner", tenant: "TEN-X"}, prefix: "risktest-"}
	a := &App{}
	st := &cosPlanRiskState{openTask: "DP-261230-001", action: "set", newVehicle: " X6T9001 ", allowConf: true}
	cosPlanRiskSt = st

	a.cosPlanRiskPreviewAction(panel, "2026-12-30")
	cosWaitFor(t, "preview settles", func() bool {
		s := cosPlanRiskSt
		return s != nil && !s.previewBusy && s.preview != nil
	})
	if st.previewErr != "" || !st.preview.Eligible || !st.preview.DryRun {
		t.Fatalf("preview state = err=%q preview=%+v", st.previewErr, st.preview)
	}
	mu.Lock()
	pv := previewBody
	mu.Unlock()
	if pv["type"] != "platform.task.set_vehicle" {
		t.Fatalf("preview body type = %v", pv["type"])
	}
	params, _ := pv["params"].(map[string]any)
	if params["day"] != "2026-12-30" || params["task_no"] != "DP-261230-001" || params["new_vehicle"] != "X6T9001" ||
		params["allow_conflict"] != true || params["source"] != "ui" {
		t.Fatalf("preview params = %v", params)
	}

	a.cosPlanRiskSubmit(panel, "2026-12-30")
	cosWaitFor(t, "submit settles", func() bool {
		s := cosPlanRiskSt
		return s != nil && !s.submitBusy && s.approvalID != ""
	})
	if st.submitErr != "" || st.approvalID != "APR-123" {
		t.Fatalf("submit state = err=%q approval=%q", st.submitErr, st.approvalID)
	}
	if !strings.Contains(st.note, "已生成待审批 APR-123") || !strings.Contains(st.note, "批准前不写平台") {
		t.Errorf("submit note = %q", st.note)
	}
	mu.Lock()
	sb := submitBody
	mu.Unlock()
	if sb["type"] != "platform.task.set_vehicle" || sb["requested_by"] != "console" {
		t.Fatalf("submit body = %v", sb)
	}
	if _, has := sb["approval_id"]; has {
		t.Errorf("console submit must not send approval_id")
	}
	sp, _ := sb["params"].(map[string]any)
	if sp["task_no"] != "DP-261230-001" || sp["new_vehicle"] != "X6T9001" || sp["source"] != "ui" {
		t.Fatalf("submit params = %v", sp)
	}
}

// 视觉走查截图（设计复核用）：设置 ALMA_SYSADMIN_SHOTS=<目录> 时写出 PNG；默认只画不落盘。
func TestCosSysadminRound2Shots(t *testing.T) {
	dir := os.Getenv("ALMA_SYSADMIN_SHOTS")
	write := func(name string, tt *ui.Tester) {
		if dir == "" {
			return
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	panelFor := func(role string) *cosPanel {
		return &cosPanel{client: &cosClient{platform: true, role: role, tenant: "TEN-X", base: "http://127.0.0.1:1"}, prefix: "audit-"}
	}
	a := &App{}
	renderAdmin := func(role string, dark bool, w, h int) *ui.Tester {
		p := theme.Light()
		if dark {
			p = theme.Dark()
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(float32(w)).Height(float32(h)).Background(p.Background).Children(func() {
				a.cosPlatformAdminContent(c, panelFor(role), p)
			})
		}, w, h)
		tt.SetScale(2)
		if dark {
			tt.SetDark(true)
		}
		tt.Frame()
		return tt
	}

	// 平台账号页：owner（可写）与 ops（只读）浅色 1024 / 768。
	cosResetPlatformAdminState(t)
	cosPlatformAdminSt = cosAuditUsersLoadedState()
	write("platform-users-owner-1024-light", renderAdmin("owner", false, 1024, 1500))
	write("platform-users-owner-768-light", renderAdmin("owner", false, 768, 1500))
	cosResetPlatformAdminState(t)
	cosPlatformAdminSt = cosAuditUsersLoadedState()
	write("platform-users-ops-1024-light", renderAdmin("ops", false, 1024, 1200))

	// 平台审计：50 条长列表，768 深色。
	cosResetPlatformAdminState(t)
	st := cosAuditUsersLoadedState()
	st.tab = "audit"
	st.auditLoaded = true
	st.auditTotal = 120
	st.auditMore = true
	for i := 0; i < 50; i++ {
		st.auditItems = append(st.auditItems, cosPlatformAuditItem{
			ID: fmt.Sprintf("PA-%03d", i), ActorID: "USR-1", ActorRole: "ops",
			TargetTenantID: "TEN-123456", Method: "POST", Path: "/v1/tenants/TEN-123456/auth/users",
			Action: "platform.user.create", CreatedAt: "2026-12-29T01:02:00Z",
		})
	}
	cosPlatformAdminSt = st
	write("platform-audit-768-dark", renderAdmin("owner", true, 768, 1500))

	// 治理安装 scopes 确认：1024 浅色。
	cosResetPlatformAdminState(t)
	cosPlatformAdminSt = &cosPlatformAdminState{
		tab: "governance", loaded: true, govTenant: "TEN-1", govLoaded: true,
		tenants: []cosPlatformTenant{{ID: "TEN-1", Name: "盛包", Status: "active"}},
		apps: []cosAppItem{{
			AppID: "github", Name: "代码协作", Kind: "builtin",
			AvailableScopes: []string{"repo:read", "repo:write", "issue:write"},
		}},
		confirm: "install:github", installApp: "github",
		installScopes: []string{"repo:read", "repo:write"},
	}
	write("platform-governance-install-scopes-1024-light", renderAdmin("owner", false, 1024, 1200))

	// 工作区设置与角色权限：1024 浅色。
	cosR2ResetMembers(t)
	members := &cosMembersData{
		Settings: &cosWorkspaceSettingsResp{TenantID: "TEN-X", Settings: cosWorkspaceSettings{Name: "盛包", AllowedEmailDomains: []string{"a.com"}, AIEnabled: true}},
		Matrix: &cosWorkspaceRolesResp{Roles: []cosWorkspaceRole{
			{Role: "owner", Label: "所有者", Actions: []string{"view", "edit_workspace", "manage_channels", "manage_members", "manage_apps", "manage_workflows", "export_data", "manage_security"}},
			{Role: "ops", Label: "运营", Actions: []string{"view", "manage_channels", "manage_members", "manage_apps"}},
		}},
		Console: &cosConsoleRolesResp{Roles: []cosConsoleRole{
			{ID: "owner", Label: "所有者", BaseRole: "owner", BaseLabel: "所有者", Builtin: true, MemberCount: 1},
			{ID: "ROLE-FIN", Label: "财务经理", BaseRole: "ops", BaseLabel: "运营", Builtin: false, MemberCount: 3},
		}},
	}
	wsPanel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "ws-"}
	ttSettings := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1024).Height(1200).Children(func() {
			a.cosWorkspaceSettingsTab(c, wsPanel, theme.Light(), members, true)
		})
	}, 1024, 1200)
	ttSettings.Frame()
	write("workspace-settings-1024-light", ttSettings)
	ttRoles := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1024).Height(1400).Children(func() {
			a.cosRolesPermissionTab(c, wsPanel, theme.Light(), members, true)
		})
	}, 1024, 1400)
	ttRoles.Frame()
	write("workspace-roles-1024-light", ttRoles)

	// 排布页风险处置：768 深色。
	cosR2ResetPlanRisk(t)
	row := cosPlanTaskRow{
		TaskNo: "DP-261230-001", OriginName: "小橘充电站", DestName: "台湾花园营业店",
		VehicleCode: "", VehiclePlate: "", Matched: false, VehicleOK: false,
		BillingWarn: true, CoordsOK: false, PlannedDepartAt: "2026-12-30T05:00:00",
		Status: "planned", ConflictWith: 278329,
	}
	cosPlanRiskSt = &cosPlanRiskState{openTask: row.TaskNo, action: "set", newVehicle: "X6T9001", confirm: true,
		preview: &cosPlanRiskPreview{IntentType: "platform.task.set_vehicle", DryRun: true, Eligible: true, Warnings: []string{"存在时段冲突，已允许"}, Note: "预览只读，未写平台"}}
	ttPlan := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(768).Height(1400).Background(theme.Dark().Background).Children(func() {
			a.cosPlanRowCard(c, wsPanel, theme.Dark(), row, &cosplanState{data: &cosPlanTasksResp{Date: "2026-12-30"}})
		})
	}, 768, 1400)
	ttPlan.SetScale(2)
	ttPlan.SetDark(true)
	ttPlan.Frame()
	write("plan-risk-768-dark", ttPlan)
}
