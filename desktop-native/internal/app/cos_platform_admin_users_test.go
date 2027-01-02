package app

// 账号与角色 tab 守卫（2026-12-29 方案 B 唯一新增面）：
// 纯函数（校验/中文映射/请求体）+ 端点解码 + 渲染与二次确认流程（httptest 真收请求）。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

// ---- 纯函数 ----

func TestCosPlatformUserPureHelpers(t *testing.T) {
	// 校验：登录账号必填、密码 ≥10 位、角色限三种（空=默认运营）
	if err := cosPlatformValidateNewUser("", "password123", "ops"); err == nil {
		t.Error("empty identifier must fail")
	}
	if err := cosPlatformValidateNewUser("13800000000", "short", "ops"); err == nil {
		t.Error("short password must fail")
	}
	if err := cosPlatformValidateNewUser("13800000000", "password123", "admin"); err == nil {
		t.Error("invalid role must fail")
	}
	if err := cosPlatformValidateNewUser("a@b.com", "password123", ""); err != nil {
		t.Errorf("empty role should default ops: %v", err)
	}
	if err := cosPlatformValidateNewUser("13800000000", "password123", "owner"); err != nil {
		t.Errorf("valid must pass: %v", err)
	}

	// 状态中文：active/disabled → 启用/停用；未知值中文兜底不露英文 code
	if got := cosPlatformUserStatusLabel("active"); got != "启用" {
		t.Errorf("active = %q", got)
	}
	if got := cosPlatformUserStatusLabel("disabled"); got != "停用" {
		t.Errorf("disabled = %q", got)
	}
	if got := cosPlatformUserStatusLabel("weird_status"); strings.Contains(got, "weird") || !containsHan(got) {
		t.Errorf("unknown status must be Chinese fallback, got %q", got)
	}
	if got := cosPlatformUserStatusLabel(""); got != "未知状态" {
		t.Errorf("empty status = %q", got)
	}

	// 展示名：显示名优先，回退登录账号
	if got := cosPlatformUserDisplay(cosMember{DisplayName: "张雷", Email: "13800000000"}); got != "张雷" {
		t.Errorf("display = %q", got)
	}
	if got := cosPlatformUserDisplay(cosMember{Email: "a@b.com"}); got != "a@b.com" {
		t.Errorf("display fallback = %q", got)
	}
	if got := cosPlatformUserDisplay(cosMember{}); got != "未命名账号" {
		t.Errorf("display empty = %q", got)
	}

	// 归属租户中文：空=平台账号；有名用名；无名回 id
	st := &cosPlatformAdminState{tenants: []cosPlatformTenant{{ID: "TEN-1", Name: "盛包"}}}
	if got := cosPlatformUserTenantLabel(st, ""); got != "平台账号" {
		t.Errorf("tenant empty = %q", got)
	}
	if got := cosPlatformUserTenantLabel(st, "TEN-1"); got != "盛包" {
		t.Errorf("tenant named = %q", got)
	}
	if got := cosPlatformUserTenantLabel(st, "TEN-9"); got != "TEN-9" {
		t.Errorf("tenant unknown = %q", got)
	}

	// 角色草稿：无草稿回当前；有草稿用草稿
	u := cosMember{ID: "USR-1", Role: "ops"}
	if got := cosPlatformUserRoleDraft(st, u); got != "ops" {
		t.Errorf("draft default = %q", got)
	}
	st.roleDraft = map[string]string{"USR-1": "viewer"}
	if got := cosPlatformUserRoleDraft(st, u); got != "viewer" {
		t.Errorf("draft = %q", got)
	}

	// 请求体：含 @ 走 email，否则 phone；tenant 空不传；姓名可空
	body, err := cosPlatformUserNewBody("a@b.com", "张三", "password123", "owner", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if body["email"] != "a@b.com" || body["phone"] != nil {
		t.Errorf("email payload = %v", body)
	}
	if _, ok := body["tenant_id"]; ok {
		t.Error("empty tenant must be omitted")
	}
	if _, ok := body["role_id"]; ok {
		t.Errorf("platform account must not send role_id: %v", body)
	}
	if body["display_name"] != "张三" || body["role"] != "owner" || body["password"] != "password123" {
		t.Errorf("body = %v", body)
	}
	body2, err := cosPlatformUserNewBody("13800000000", "", "password123", "ops", "TEN-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if body2["phone"] != "13800000000" || body2["tenant_id"] != "TEN-1" {
		t.Errorf("phone payload = %v", body2)
	}
	if body2["role_id"] != "ops" || body2["role"] != "ops" {
		t.Errorf("tenant builtin role must send role+role_id: %v", body2)
	}
	if _, ok := body2["display_name"]; ok {
		t.Error("empty name must be omitted")
	}

	// 自定义角色：租户账号发 role=基础权限 + role_id；平台账号不能绑自定义角色
	custom := []cosConsoleRole{{ID: "ROLE-DISP", Label: "调度主管", BaseRole: "ops", BaseLabel: "运营", Builtin: false}}
	if err := cosPlatformValidateNewUserRole("a@b.com", "password123", "ROLE-DISP", "", custom); err == nil {
		t.Error("platform account must reject custom role")
	}
	if err := cosPlatformValidateNewUserRole("a@b.com", "password123", "ROLE-DISP", "TEN-1", custom); err != nil {
		t.Errorf("tenant custom role must pass: %v", err)
	}
	if err := cosPlatformValidateNewUserRole("a@b.com", "password123", "ROLE-NOPE", "TEN-1", custom); err == nil {
		t.Error("unknown role must fail")
	}
	body3, err := cosPlatformUserNewBody("a@b.com", "", "password123", "ROLE-DISP", "TEN-1", custom)
	if err != nil {
		t.Fatal(err)
	}
	if body3["role"] != "ops" || body3["role_id"] != "ROLE-DISP" || body3["tenant_id"] != "TEN-1" {
		t.Errorf("custom role payload = %v", body3)
	}
	// 标签：自定义带基础权限；徽章短标签；角色清单未到时回退基础权限中文
	if got := cosPlatformRoleOptionLabel(custom[0]); got != "调度主管（基础：运营）" {
		t.Errorf("custom option label = %q", got)
	}
	if got := cosPlatformUserRoleLabel(cosMember{Role: "ops", RoleID: "ROLE-DISP"}, custom); got != "调度主管" {
		t.Errorf("custom badge label = %q", got)
	}
	if got := cosPlatformUserRoleLabel(cosMember{Role: "ops", RoleID: "ROLE-DISP"}, nil); got != "运营" {
		t.Errorf("fallback badge label = %q", got)
	}
	if got := cosPlatformRoleLabel("ROLE-DISP", cosPlatformRoleOptions("TEN-1", custom)); got != "调度主管（基础：运营）" {
		t.Errorf("role label = %q", got)
	}
	if got := cosPlatformRoleLabel("viewer", cosPlatformRoleOptions("", nil)); got != "只读" {
		t.Errorf("builtin role label = %q", got)
	}

	// 角色选项中文（主文案不露 owner/ops/viewer 裸 code）
	opts := cosPlatformUserRoleOptions()
	if len(opts) != 3 {
		t.Fatalf("role options = %d", len(opts))
	}
	for _, r := range opts {
		if !containsHan(r.Label) {
			t.Errorf("role label %q not Chinese", r.Label)
		}
	}
	if got := cosPlatformRoleOptions("", nil); len(got) != 3 {
		t.Errorf("platform account options = %d", len(got))
	}
	if got := cosPlatformRoleOptions("TEN-1", custom); len(got) != 4 {
		t.Errorf("tenant options = %d", len(got))
	}
}

func containsHan(s string) bool {
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

// ---- 端点解码与错误 ----

func TestCosPlatformUsersClients(t *testing.T) {
	var mu sync.Mutex
	var calls []cosPlatformCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := readBody(r)
		mu.Lock()
		calls = append(calls, cosPlatformCall{r.Method, r.URL.RequestURI(), string(raw), ""})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"users":[{"id":"USR-1","email":"13800000000","display_name":"张雷","role":"owner","role_id":null,"tenant_id":null,"status":"active","last_login_at":null,"created_at":"2026-12-29T01:00:00Z"},{"id":"USR-2","email":"a@b.com","display_name":"","role":"viewer","tenant_id":"TEN-1","status":"disabled"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"user":{"id":"USR-3","email":"c@d.com","display_name":"新","role":"ops","tenant_id":"TEN-1","status":"active"}}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/auth/users/USR-2":
			fmt.Fprint(w, `{"user":{"id":"USR-2","email":"a@b.com","role":"viewer","tenant_id":"TEN-1","status":"active"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/auth/users/USR-2/password":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"detail":"not found"}`)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}

	users, err := c.cosPlatformUsers()
	if err != nil || len(users) != 2 || users[0].ID != "USR-1" || users[1].Status != "disabled" {
		t.Fatalf("users = %+v err=%v", users, err)
	}
	if _, err := c.cosPlatformCreateUser(map[string]any{"phone": "c@d.com", "password": "password123", "role": "ops"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosPlatformUpdateUser("USR-2", map[string]any{"status": "active"}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosPlatformResetUserPassword("USR-2", "password123"); err != nil {
		t.Fatal(err)
	}
	// 短密码在客户端就挡住（不发请求，后端 min_length=10）
	if err := c.cosPlatformResetUserPassword("USR-2", "short"); err == nil {
		t.Fatal("short password must fail client-side")
	}
	mu.Lock()
	defer mu.Unlock()
	paths := map[string]bool{}
	for _, call := range calls {
		paths[call.method+" "+call.uri] = true
	}
	for _, want := range []string{
		"GET /auth/users",
		"POST /auth/users",
		"PATCH /auth/users/USR-2",
		"POST /auth/users/USR-2/password",
	} {
		if !paths[want] {
			t.Errorf("missing call %q in %v", want, paths)
		}
	}
}

func TestCosPlatformUsersErrorPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"code":"ROLE_REQUIRED","title":"Not allowed","detail":"只有 owner 能改人。"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	_, err := c.cosPlatformUpdateUser("USR-1", map[string]any{"role": "viewer"})
	if err == nil || !strings.Contains(err.Error(), "只有 owner 能改人") {
		t.Fatalf("error must passthrough backend detail: %v", err)
	}
}

// ---- 渲染 + 二次确认写流程（账号与角色 tab） ----

func TestCosPlatformUsersTabRenderAndConfirmFlow(t *testing.T) {
	cosResetPlatformAdminState(t)
	var mu sync.Mutex
	var calls []cosPlatformCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := readBody(r)
		mu.Lock()
		calls = append(calls, cosPlatformCall{r.Method, r.URL.RequestURI(), string(raw), ""})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"users":[{"id":"USR-1","email":"13800000000","display_name":"张雷","role":"owner","tenant_id":null,"status":"active"},{"id":"USR-2","email":"a@b.com","display_name":"李四","role":"viewer","tenant_id":"TEN-1","status":"disabled"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/console-roles":
			fmt.Fprint(w, `{"roles":[{"id":"owner","label":"所有者","base_role":"owner","base_label":"所有者","builtin":true,"member_count":0},{"id":"ops","label":"运营","base_role":"ops","base_label":"运营","builtin":true,"member_count":0},{"id":"viewer","label":"只读","base_role":"viewer","base_label":"只读","builtin":true,"member_count":1}]}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/auth/users/USR-2":
			fmt.Fprint(w, `{"user":{"id":"USR-2","email":"a@b.com","display_name":"李四","role":"viewer","tenant_id":"TEN-1","status":"active"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/auth/users/USR-2/password":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"detail":"not found"}`)
		}
	}))
	defer srv.Close()

	a := &App{}
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1020, 1400)
	tt.Frame()
	cosWaitFor(t, "tenants loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.loaded && !st.loading
	})
	// 切到账号与角色 tab
	if err := tt.Click("账号与角色"); err != nil {
		t.Fatalf("click users tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "users loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.usersLoaded && !st.usersLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 中文化：角色/状态/归属都不露裸 code
	for _, want := range []string{"账号与角色（全系统", "新建账号", "张雷", "13800000000", "李四", "所有者", "只读", "启用", "停用", "平台账号", "盛包"} {
		if !strings.Contains(texts, want) {
			t.Errorf("users tab missing %q", want)
		}
	}
	for _, bad := range []string{" owner", "viewer", "active\"", "disabled\""} {
		if strings.Contains(texts, bad) {
			t.Errorf("users tab leaks raw code %q", bad)
		}
	}

	// 启用 USR-2（李四，当前停用）：第一击展开确认条（不发送），第二击才发 PATCH
	if err := tt.Click("启用账号"); err != nil {
		t.Fatalf("click 启用账号: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认启用账号「李四」") || !strings.Contains(texts, "写审计") {
		t.Fatalf("missing confirm bar: %q", texts)
	}
	mu.Lock()
	writes := 0
	for _, call := range calls {
		if call.method != http.MethodGet {
			writes++
		}
	}
	mu.Unlock()
	if writes != 0 {
		t.Fatal("first click must not send writes")
	}
	if err := tt.Click("确认启用"); err != nil {
		t.Fatalf("click 确认启用: %v", err)
	}
	cosWaitFor(t, "PATCH /auth/users/USR-2", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, call := range calls {
			if call.method == "PATCH" && call.uri == "/auth/users/USR-2" {
				var body map[string]any
				_ = json.Unmarshal([]byte(call.body), &body)
				return body["status"] == "active"
			}
		}
		return false
	})
	cosWaitFor(t, "users reloaded", func() bool {
		stt := cosPlatformAdminSt
		// 写操作后列表会异步重载（usersLoaded=false → 拉取 → true）：必须等重载完成，
		// 否则下一帧仍画加载态，直接点「确认重置」会找不到按钮（既有偶发竞态）。
		return stt != nil && stt.note != "" && stt.busy == "" && stt.usersLoaded && !stt.usersLoading
	})
	if !strings.Contains(cosPlatformAdminSt.note, "写审计") {
		t.Errorf("note must mention audit: %q", cosPlatformAdminSt.note)
	}

	// 重置密码 USR-2：展开输入（passFor）→ 填新密码 → 第一击确认重置（进确认条）→ 第二击发送
	cosPlatformAdminSt.passFor = "USR-2"
	cosPlatformAdminSt.passValue = "newpassword123"
	tt.Frame()
	if err := tt.Click("确认重置"); err != nil {
		t.Fatalf("click 确认重置 (arm): %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认重置密码") || !strings.Contains(texts, "原密码立即失效") {
		t.Fatalf("missing password confirm bar: %q", texts)
	}
	if err := tt.Click("确认重置密码"); err != nil {
		t.Fatalf("click 确认重置密码: %v", err)
	}
	cosWaitFor(t, "POST password", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, call := range calls {
			if call.method == "POST" && call.uri == "/auth/users/USR-2/password" && strings.Contains(call.body, "newpassword123") {
				return true
			}
		}
		return false
	})

	// 角色草稿：改 viewer→owner 需两击（保存角色 → 确认修改）；先等密码写后的列表重载完成
	cosWaitFor(t, "users reloaded after password reset", func() bool {
		stt := cosPlatformAdminSt
		return stt != nil && stt.usersLoaded && !stt.usersLoading && len(stt.users) == 2
	})
	cosPlatformAdminSt.roleDraft["USR-2"] = "owner"
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "角色待保存：只读 → 所有者") {
		t.Fatalf("missing role draft bar: %q", texts)
	}
	if err := tt.Click("保存角色"); err != nil {
		t.Fatalf("click 保存角色: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认修改"); err != nil {
		t.Fatalf("click 确认修改: %v", err)
	}
	cosWaitFor(t, "PATCH role", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, call := range calls {
			if call.method == "PATCH" && call.uri == "/auth/users/USR-2" && strings.Contains(call.body, `"role":"owner"`) {
				return true
			}
		}
		return false
	})
}

func readBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	var buf strings.Builder
	tmp := make([]byte, 4096)
	for {
		n, err := r.Body.Read(tmp)
		buf.Write(tmp[:n])
		if err != nil {
			break
		}
	}
	return []byte(buf.String()), nil
}

// ---- 编辑资料（改名 + 改归属租户；PATCH /auth/users/{id}） ----

func TestCosPlatformUserProfileBody(t *testing.T) {
	if _, err := cosPlatformUserProfileBody("", "TEN-1"); err == nil {
		t.Error("empty name must fail")
	}
	if _, err := cosPlatformUserProfileBody(strings.Repeat("名", 81), ""); err == nil {
		t.Error("name over 80 runes must fail")
	}
	body, err := cosPlatformUserProfileBody(" 李四 ", "")
	if err != nil {
		t.Fatal(err)
	}
	if body["display_name"] != "李四" {
		t.Errorf("display_name = %v", body["display_name"])
	}
	if v, ok := body["tenant_id"]; !ok || v != "" {
		t.Errorf("empty tenant must send empty string to unbind: %v", body)
	}
	body2, err := cosPlatformUserProfileBody("李四", "TEN-1")
	if err != nil {
		t.Fatal(err)
	}
	if body2["tenant_id"] != "TEN-1" {
		t.Errorf("tenant_id = %v", body2["tenant_id"])
	}
}

func TestCosPlatformUserProfileEditFlow(t *testing.T) {
	cosResetPlatformAdminState(t)
	var mu sync.Mutex
	var calls []cosPlatformCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := readBody(r)
		mu.Lock()
		calls = append(calls, cosPlatformCall{r.Method, r.URL.RequestURI(), string(raw), ""})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active"},{"id":"TEN-2","name":"无人车试点","status":"active"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"users":[{"id":"USR-2","email":"a@b.com","display_name":"李四","role":"viewer","tenant_id":"TEN-1","status":"active"}]}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/auth/users/USR-2":
			fmt.Fprint(w, `{"user":{"id":"USR-2","email":"a@b.com","display_name":"李四改","role":"viewer","tenant_id":"TEN-2","status":"active"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"detail":"not found"}`)
		}
	}))
	defer srv.Close()

	a := &App{}
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1020, 1300)
	tt.Frame()
	cosWaitFor(t, "tenants loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.loaded && !st.loading
	})
	if err := tt.Click("账号与角色"); err != nil {
		t.Fatalf("click users tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "users loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.usersLoaded && !st.usersLoading
	})
	tt.Frame()

	// 打开编辑资料表单：第一击只展开，不发请求。
	if err := tt.Click("编辑资料"); err != nil {
		t.Fatalf("click 编辑资料: %v", err)
	}
	tt.Frame()
	if cosPlatformAdminSt.editFor != "USR-2" || cosPlatformAdminSt.editName != "李四" || cosPlatformAdminSt.editTenant != "TEN-1" {
		t.Fatalf("edit draft = %q %q %q", cosPlatformAdminSt.editFor, cosPlatformAdminSt.editName, cosPlatformAdminSt.editTenant)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "编辑资料（姓名 1–80 字") || !strings.Contains(texts, "保存资料") {
		t.Fatalf("edit form missing: %q", texts)
	}
	mu.Lock()
	for _, call := range calls {
		if call.method != http.MethodGet {
			t.Fatalf("opening edit form must not write: %+v", call)
		}
	}
	mu.Unlock()

	// 改成新姓名 + 换租户 → 保存资料（只进确认条）→ 确认保存资料才发 PATCH。
	cosPlatformAdminSt.editName = "李四改"
	cosPlatformAdminSt.editTenant = "TEN-2"
	tt.Frame()
	if err := tt.Click("保存资料"); err != nil {
		t.Fatalf("click 保存资料: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认修改「李四」资料") || !strings.Contains(texts, "李四改") || !strings.Contains(texts, "无人车试点") || !strings.Contains(texts, "写审计") {
		t.Fatalf("profile confirm bar missing: %q", texts)
	}
	mu.Lock()
	writes := 0
	for _, call := range calls {
		if call.method != http.MethodGet {
			writes++
		}
	}
	mu.Unlock()
	if writes != 0 {
		t.Fatal("first click on 保存资料 must not send writes")
	}
	if err := tt.Click("确认保存资料"); err != nil {
		t.Fatalf("click 确认保存资料: %v", err)
	}
	cosWaitFor(t, "PATCH profile", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, call := range calls {
			if call.method == http.MethodPatch && call.uri == "/auth/users/USR-2" {
				var body map[string]any
				_ = json.Unmarshal([]byte(call.body), &body)
				return body["display_name"] == "李四改" && body["tenant_id"] == "TEN-2"
			}
		}
		return false
	})
}

// ---- 自定义角色 role_id 接线（B11）：租户角色清单 → 新建/改角色发 role_id ----

const cosTestConsoleRolesJSON = `{"roles":[
	{"id":"owner","label":"所有者","base_role":"owner","base_label":"所有者","builtin":true,"member_count":0},
	{"id":"ops","label":"运营","base_role":"ops","base_label":"运营","builtin":true,"member_count":1},
	{"id":"viewer","label":"只读","base_role":"viewer","base_label":"只读","builtin":true,"member_count":1},
	{"id":"ROLE-DISP","label":"调度主管","base_role":"ops","base_label":"运营","builtin":false,"member_count":1}
]}`

func TestCosPlatformUsersCustomRoleCreateAndPatch(t *testing.T) {
	cosResetPlatformAdminState(t)
	var mu sync.Mutex
	var calls []cosPlatformCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := readBody(r)
		mu.Lock()
		calls = append(calls, cosPlatformCall{r.Method, r.URL.RequestURI(), string(raw), ""})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"users":[
				{"id":"USR-1","email":"boss@a.com","display_name":"老板","role":"owner","role_id":null,"tenant_id":null,"status":"active"},
				{"id":"USR-2","email":"a@b.com","display_name":"李四","role":"viewer","role_id":null,"tenant_id":"TEN-1","status":"active"},
				{"id":"USR-3","email":"c@d.com","display_name":"王五","role":"ops","role_id":"ROLE-DISP","tenant_id":"TEN-1","status":"active"}
			]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/console-roles":
			fmt.Fprint(w, cosTestConsoleRolesJSON)
		case r.Method == http.MethodPost && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"user":{"id":"USR-4","email":"new@a.com","display_name":"","role":"ops","role_id":"ROLE-DISP","tenant_id":"TEN-1","status":"active"}}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/auth/users/USR-2":
			fmt.Fprint(w, `{"user":{"id":"USR-2","email":"a@b.com","display_name":"李四","role":"ops","role_id":"ROLE-DISP","tenant_id":"TEN-1","status":"active"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"detail":"not found"}`)
		}
	}))
	defer srv.Close()

	a := &App{}
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1020, 1500)
	tt.Frame()
	cosWaitFor(t, "tenants loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.loaded && !st.loading
	})
	if err := tt.Click("账号与角色"); err != nil {
		t.Fatalf("click users tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "users loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.usersLoaded && !st.usersLoading
	})
	cosWaitFor(t, "tenant roles loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.rolesLoadedFor["TEN-1"] && len(st.rolesByTenant["TEN-1"]) >= 4 && !st.rolesLoadingFor["TEN-1"]
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"调度主管", "调度主管（基础：运营）", "含租户自定义角色"} {
		if !strings.Contains(texts, want) {
			t.Errorf("users tab missing %q\n%s", want, texts)
		}
	}
	// 平台账号（USR-1）仍只有内置角色：不得出现自定义角色菜单标签。
	if strings.Contains(texts, "平台账号（不绑租户）") {
		t.Errorf("unexpected raw menu label in texts")
	}

	// 新建租户账号 + 自定义角色：第一击只进确认条，确认条显示自定义角色标签，第二击 POST 带 role_id + 基础 role。
	cosPlatformAdminSt.nuIdentifier = "new@a.com"
	cosPlatformAdminSt.nuPassword = "password123"
	cosPlatformAdminSt.nuTenant = "TEN-1"
	cosPlatformAdminSt.nuRole = "ROLE-DISP"
	tt.Frame()
	if err := tt.Click("新建账号"); err != nil {
		t.Fatalf("click 新建账号: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认新建账号「new@a.com」（调度主管（基础：运营））") {
		t.Fatalf("create confirm bar missing custom role label: %s", texts)
	}
	mu.Lock()
	writes := 0
	for _, call := range calls {
		if call.method != http.MethodGet {
			writes++
		}
	}
	mu.Unlock()
	if writes != 0 {
		t.Fatal("first click on 新建账号 must not send writes")
	}
	if err := tt.Click("确认新建"); err != nil {
		t.Fatalf("click 确认新建: %v", err)
	}
	cosWaitFor(t, "POST custom role user", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, call := range calls {
			if call.method == http.MethodPost && call.uri == "/auth/users" {
				var body map[string]any
				_ = json.Unmarshal([]byte(call.body), &body)
				return body["role"] == "ops" && body["role_id"] == "ROLE-DISP" && body["tenant_id"] == "TEN-1"
			}
		}
		return false
	})
	cosWaitFor(t, "users reloaded after create", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.note != "" && st.busy == "" && st.usersLoaded && !st.usersLoading
	})

	// 改角色为自定义角色：草稿条/确认条用自定义标签；PATCH 发 role_id + 基础 role。
	cosPlatformAdminSt.roleDraft["USR-2"] = "ROLE-DISP"
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "角色待保存：只读 → 调度主管（基础：运营）") {
		t.Fatalf("role draft bar missing custom label: %s", texts)
	}
	if err := tt.Click("保存角色"); err != nil {
		t.Fatalf("click 保存角色: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认把「李四」的角色改为「调度主管（基础：运营）」") {
		t.Fatalf("role confirm bar missing custom label: %s", texts)
	}
	if err := tt.Click("确认修改"); err != nil {
		t.Fatalf("click 确认修改: %v", err)
	}
	cosWaitFor(t, "PATCH custom role", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, call := range calls {
			if call.method == http.MethodPatch && call.uri == "/auth/users/USR-2" {
				var body map[string]any
				_ = json.Unmarshal([]byte(call.body), &body)
				return body["role_id"] == "ROLE-DISP" && body["role"] == "ops"
			}
		}
		return false
	})
}

func TestCosPlatformTenantRolesFetchErrorAndRetry(t *testing.T) {
	cosResetPlatformAdminState(t)
	var mu sync.Mutex
	roleCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"users":[{"id":"USR-3","email":"c@d.com","display_name":"王五","role":"ops","role_id":"ROLE-DISP","tenant_id":"TEN-1","status":"active"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/console-roles":
			mu.Lock()
			roleCalls++
			n := roleCalls
			mu.Unlock()
			if n == 1 {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"code":"ROLE_REQUIRED","title":"Not allowed","detail":"只有 owner 能改人。"}`)
				return
			}
			fmt.Fprint(w, cosTestConsoleRolesJSON)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"detail":"not found"}`)
		}
	}))
	defer srv.Close()

	a := &App{}
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), platform: true, role: "owner"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, panel, themeLightForTest()) })
	}, 1020, 1400)
	tt.Frame()
	cosWaitFor(t, "tenants loaded", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.loaded && !st.loading
	})
	if err := tt.Click("账号与角色"); err != nil {
		t.Fatalf("click users tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "roles fetch failed", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.usersLoaded && !st.usersLoading &&
			strings.TrimSpace(st.rolesErrByTenant["TEN-1"]) != "" && !st.rolesLoadingFor["TEN-1"]
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "「盛包」自定义角色拉取失败") || !strings.Contains(texts, "重试拉取角色") {
		t.Fatalf("roles error block missing: %s", texts)
	}
	if strings.Contains(texts, "ROLE-DISP") {
		t.Errorf("raw custom role id must not leak before roles load: %s", texts)
	}
	if err := tt.Click("重试拉取角色"); err != nil {
		t.Fatalf("click 重试拉取角色: %v", err)
	}
	cosWaitFor(t, "roles fetched after retry", func() bool {
		st := cosPlatformAdminSt
		return st != nil && st.rolesLoadedFor["TEN-1"] && st.rolesErrByTenant["TEN-1"] == "" && !st.rolesLoadingFor["TEN-1"]
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "自定义角色拉取失败") {
		t.Errorf("roles error must clear after retry: %s", texts)
	}
	if !strings.Contains(texts, "调度主管（基础：运营）") {
		t.Errorf("custom role label missing after retry: %s", texts)
	}
	if _, ok := cosFindConsoleRole(cosPlatformAdminSt.rolesByTenant["TEN-1"], "ROLE-DISP"); !ok {
		t.Errorf("roles cache missing ROLE-DISP: %+v", cosPlatformAdminSt.rolesByTenant["TEN-1"])
	}
	mu.Lock()
	defer mu.Unlock()
	if roleCalls < 2 {
		t.Errorf("console-roles must be requested again after retry, calls=%d", roleCalls)
	}
}
