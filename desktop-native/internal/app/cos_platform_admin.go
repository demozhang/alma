package app

// 平台控制面原生页（2026-12-29，平台管理员专属）：
//   租户管理：GET /v1/tenants；POST /v1/tenants {name}（平台管理员专属；后端无改名/归档接口）
//   平台治理（按租户）：
//     GET    /v1/tenants/{t}/slack/apps
//     POST   /v1/tenants/{t}/slack/apps/{app_id}/install {scopes:[...]} | revoke {}
//     GET/PATCH /v1/tenants/{t}/slack/app-governance/policy {install_approval_required, require_reason}
//     GET    /v1/tenants/{t}/slack/app-governance/requests?status=pending
//     POST   /v1/tenants/{t}/slack/app-governance/requests/{id}/approve|reject {}
//   账号与角色（全系统 /auth/users，唯一新增面）：
//     GET  /auth/users                       → 全系统账号列表（平台管理员看全部）
//     POST /auth/users                       → 新建（手机号/邮箱 + 初始密码 + 角色 + 归属租户）
//     PATCH /auth/users/{id}                 → 改角色/状态（后端：仅 owner）
//     POST /auth/users/{id}/password         → 重置密码（密码 ≥10 位；后端：仅 owner）
// 仅 s.client.platform 显示/可用；非平台管理员只给无权限文案、不发任何请求。
// 写操作全部二次确认（第一次点击只展开确认，不发送）；错误透传后端 detail/code；写审计提示。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecPlatformAdmin = "platform-admin"

type cosPlatformTenant struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

type cosPlatformAdminState struct {
	tab     string // tenants | governance
	loaded  bool
	loading bool
	err     string
	tenants []cosPlatformTenant

	// 新建租户
	newName string
	busy    string // 正在写操作 key（同一时刻只允许一个写请求）
	confirm string // 待二次确认的写操作 key（第一次点击只设置它）
	note    string
	actErr  string

	// 平台治理（按租户）
	govTenant   string
	govLoaded   bool
	govLoading  bool
	govErr      string
	apps        []cosAppItem
	policy      *cosAppPolicy
	polApproval bool // 策略草稿（保存前不影响已加载 policy）
	polReason   bool
	requests    []cosAppRequest

	// 账号与角色（全系统 /auth/users；owner 写操作二次确认 + 审计）
	users        []cosMember
	usersLoaded  bool
	usersLoading bool
	usersErr     string
	// 新建账号表单
	nuIdentifier string // 手机号/邮箱（二选一，含 @ 走 email）
	nuName       string
	nuPassword   string
	nuRole       string // owner/ops/viewer（默认 ops）
	nuTenant     string // 归属租户 id（空 = 平台账号，不绑租户）
	// 逐用户改角色草稿（userID → 角色 id：内置 owner/ops/viewer 或租户自定义 role_id；只发变更）
	roleDraft map[string]string
	// 租户自定义角色清单（GET /v1/tenants/{tid}/console-roles，按租户 id 懒加载）
	rolesByTenant    map[string][]cosConsoleRole
	rolesLoadedFor   map[string]bool
	rolesLoadingFor  map[string]bool
	rolesErrByTenant map[string]string
	// 重置密码：passFor=正在填新密码的用户 id
	passFor   string
	passValue string
	// 编辑资料（改名/改归属租户）：editFor=正在编辑的用户 id
	editFor    string
	editName   string
	editTenant string
}

var cosPlatformAdminSt *cosPlatformAdminState

func cosPlatformAdminGetState() *cosPlatformAdminState {
	if cosPlatformAdminSt == nil {
		cosPlatformAdminSt = &cosPlatformAdminState{tab: "tenants"}
	}
	if cosPlatformAdminSt.roleDraft == nil {
		cosPlatformAdminSt.roleDraft = map[string]string{}
	}
	if cosPlatformAdminSt.rolesByTenant == nil {
		cosPlatformAdminSt.rolesByTenant = map[string][]cosConsoleRole{}
	}
	if cosPlatformAdminSt.rolesLoadedFor == nil {
		cosPlatformAdminSt.rolesLoadedFor = map[string]bool{}
	}
	if cosPlatformAdminSt.rolesLoadingFor == nil {
		cosPlatformAdminSt.rolesLoadingFor = map[string]bool{}
	}
	if cosPlatformAdminSt.rolesErrByTenant == nil {
		cosPlatformAdminSt.rolesErrByTenant = map[string]string{}
	}
	return cosPlatformAdminSt
}

// ---- 客户端（平台根路径 /v1/tenants 不能走租户前缀；路径/错误口径集中在这里） ----

// cosPlatformErr 解析后端 RFC7807：detail/title 原样透传，并保留 code（如 TENANT_ADMIN_ONLY）。
func cosPlatformErr(status int, body []byte) error {
	var e struct {
		Code   string `json:"code"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &e)
	code, detail := strings.TrimSpace(e.Code), strings.TrimSpace(e.Detail)
	if detail == "" {
		detail = strings.TrimSpace(e.Title)
	}
	switch {
	case detail != "" && code != "":
		return cosErrf(status, "HTTP %d %s：%s", status, code, detail)
	case detail != "":
		return cosErrf(status, "HTTP %d：%s", status, detail)
	case code != "":
		return cosErrf(status, "HTTP %d %s", status, code)
	default:
		raw := strings.TrimSpace(string(body))
		if r := []rune(raw); len(r) > 200 {
			raw = string(r[:200]) + "…"
		}
		if raw == "" {
			return cosErrf(status, "HTTP %d", status)
		}
		return cosErrf(status, "HTTP %d：%s", status, raw)
	}
}

// cosPlatformRequest 带会话 cookie 发一个平台 API 请求（path 已是完整 /v1/... 路径）。
func (c *cosClient) cosPlatformRequest(method, path string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+path, rd)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	ck, hc := c.cookie, c.hc
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, cosPlatformErr(resp.StatusCode, data)
	}
	return data, nil
}

func cosPlatformTenantPath(tenant, suffix string) string {
	return "/v1/tenants/" + url.PathEscape(strings.TrimSpace(tenant)) + suffix
}

func cosPlatformDecodeTenants(b []byte) ([]cosPlatformTenant, error) {
	var list []cosPlatformTenant
	if err := json.Unmarshal(b, &list); err == nil {
		return list, nil
	}
	var wrap struct {
		Items   []cosPlatformTenant `json:"items"`
		Tenants []cosPlatformTenant `json:"tenants"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return nil, err
	}
	if wrap.Items != nil {
		return wrap.Items, nil
	}
	if wrap.Tenants != nil {
		return wrap.Tenants, nil
	}
	return []cosPlatformTenant{}, nil
}

func (c *cosClient) cosPlatformTenants() ([]cosPlatformTenant, error) {
	b, err := c.cosPlatformRequest("GET", "/v1/tenants", nil)
	if err != nil {
		return nil, err
	}
	return cosPlatformDecodeTenants(b)
}

func (c *cosClient) cosPlatformCreateTenant(name string) (*cosPlatformTenant, error) {
	b, err := c.cosPlatformRequest("POST", "/v1/tenants", map[string]any{"name": name})
	if err != nil {
		return nil, err
	}
	var t cosPlatformTenant
	if len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, err
		}
	}
	return &t, nil
}

func (c *cosClient) cosPlatformAppsFor(tenant string) ([]cosAppItem, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未选择租户")
	}
	b, err := c.cosPlatformRequest("GET", cosPlatformTenantPath(tenant, "/slack/apps"), nil)
	if err != nil {
		return nil, err
	}
	var r struct {
		Items []cosAppItem `json:"items"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.Items, nil
}

func cosPlatformDecodePolicy(b []byte) (cosAppPolicy, error) {
	// 后端真值：{"tenant_id":...,"policy":{...}}；同时兼容直接平铺 {install_approval_required, require_reason}。
	var wrap struct {
		Policy                  *cosAppPolicy `json:"policy"`
		InstallApprovalRequired *bool         `json:"install_approval_required"`
		RequireReason           *bool         `json:"require_reason"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return cosAppPolicy{}, err
	}
	if wrap.Policy != nil {
		return *wrap.Policy, nil
	}
	var p cosAppPolicy
	if wrap.InstallApprovalRequired != nil {
		p.InstallApprovalRequired = *wrap.InstallApprovalRequired
	}
	if wrap.RequireReason != nil {
		p.RequireReason = *wrap.RequireReason
	}
	return p, nil
}

func (c *cosClient) cosPlatformGovPolicyFor(tenant string) (*cosAppPolicy, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未选择租户")
	}
	b, err := c.cosPlatformRequest("GET", cosPlatformTenantPath(tenant, "/slack/app-governance/policy"), nil)
	if err != nil {
		return nil, err
	}
	p, err := cosPlatformDecodePolicy(b)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (c *cosClient) cosPlatformSetPolicyFor(tenant string, p cosAppPolicy) error {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return fmt.Errorf("未选择租户")
	}
	_, err := c.cosPlatformRequest("PATCH", cosPlatformTenantPath(tenant, "/slack/app-governance/policy"), map[string]any{
		"install_approval_required": p.InstallApprovalRequired,
		"require_reason":            p.RequireReason,
	})
	return err
}

func (c *cosClient) cosPlatformPendingRequestsFor(tenant string) ([]cosAppRequest, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未选择租户")
	}
	b, err := c.cosPlatformRequest("GET", cosPlatformTenantPath(tenant, "/slack/app-governance/requests?status=pending"), nil)
	if err != nil {
		return nil, err
	}
	var r struct {
		Items []cosAppRequest `json:"items"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.Items, nil
}

func (c *cosClient) cosPlatformInstallAppFor(tenant, appID string, scopes []string) error {
	tenant, appID = strings.TrimSpace(tenant), strings.TrimSpace(appID)
	if tenant == "" {
		return fmt.Errorf("未选择租户")
	}
	if appID == "" {
		return fmt.Errorf("缺少 app_id")
	}
	if scopes == nil {
		scopes = []string{}
	}
	_, err := c.cosPlatformRequest("POST", cosPlatformTenantPath(tenant, "/slack/apps/"+url.PathEscape(appID)+"/install"), map[string]any{"scopes": scopes})
	return err
}

func (c *cosClient) cosPlatformRevokeAppFor(tenant, appID string) error {
	tenant, appID = strings.TrimSpace(tenant), strings.TrimSpace(appID)
	if tenant == "" {
		return fmt.Errorf("未选择租户")
	}
	if appID == "" {
		return fmt.Errorf("缺少 app_id")
	}
	_, err := c.cosPlatformRequest("POST", cosPlatformTenantPath(tenant, "/slack/apps/"+url.PathEscape(appID)+"/revoke"), map[string]any{})
	return err
}

func (c *cosClient) cosPlatformDecideRequestFor(tenant, reqID string, approve bool) error {
	tenant, reqID = strings.TrimSpace(tenant), strings.TrimSpace(reqID)
	if tenant == "" {
		return fmt.Errorf("未选择租户")
	}
	if reqID == "" {
		return fmt.Errorf("缺少申请 id")
	}
	verb := "reject"
	if approve {
		verb = "approve"
	}
	_, err := c.cosPlatformRequest("POST", cosPlatformTenantPath(tenant, "/slack/app-governance/requests/"+url.PathEscape(reqID)+"/"+verb), map[string]any{})
	return err
}

// ---- 账号与角色（全系统 /auth/users；与租户页成员清单同一套模型 cosMember） ----

func (c *cosClient) cosPlatformUsers() ([]cosMember, error) {
	b, err := c.cosPlatformRequest("GET", "/auth/users", nil)
	if err != nil {
		return nil, err
	}
	var r struct {
		Users []cosMember `json:"users"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.Users, nil
}

// cosPlatformTenantConsoleRoles 拉某租户可分配角色（内置四类 + 该租户自定义角色）。
func (c *cosClient) cosPlatformTenantConsoleRoles(tenant string) ([]cosConsoleRole, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未选择租户")
	}
	b, err := c.cosPlatformRequest("GET", cosPlatformTenantPath(tenant, "/console-roles"), nil)
	if err != nil {
		return nil, err
	}
	var r cosConsoleRolesResp
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.Roles, nil
}

func (c *cosClient) cosPlatformCreateUser(body map[string]any) (*cosMember, error) {
	var out struct {
		User cosMember `json:"user"`
	}
	if err := c.cosPlatformJSONCall("POST", "/auth/users", body, &out); err != nil {
		return nil, err
	}
	return &out.User, nil
}

func (c *cosClient) cosPlatformUpdateUser(userID string, body map[string]any) (*cosMember, error) {
	var out struct {
		User cosMember `json:"user"`
	}
	if err := c.cosPlatformJSONCall("PATCH", "/auth/users/"+url.PathEscape(strings.TrimSpace(userID)), body, &out); err != nil {
		return nil, err
	}
	return &out.User, nil
}

func (c *cosClient) cosPlatformResetUserPassword(userID, password string) error {
	if len([]rune(strings.TrimSpace(password))) < 10 {
		return fmt.Errorf("新密码至少 10 位")
	}
	return c.cosPlatformJSONCall("POST", "/auth/users/"+url.PathEscape(strings.TrimSpace(userID))+"/password", map[string]any{"password": password}, nil)
}

// cosPlatformJSONCall 平台根路径 JSON 调用（/auth/users 不带租户前缀）。
func (c *cosClient) cosPlatformJSONCall(method, path string, body, out any) error {
	b, err := c.cosPlatformRequest(method, path, body)
	if err != nil {
		return err
	}
	if out != nil && len(bytes.TrimSpace(b)) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

// ---- 纯函数（校验/文案） ----

func cosPlatformValidateTenantName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("名称必填")
	}
	if len([]rune(name)) > 120 {
		return fmt.Errorf("名称不超过 120 字")
	}
	return nil
}

func cosPlatformBoolLabel(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

func cosPlatformTenantStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch strings.ToLower(s) {
	case "active", "enabled":
		return "启用"
	case "disabled", "inactive":
		return "停用"
	case "archived":
		return "已归档"
	case "suspended":
		return "已暂停"
	case "pending":
		return "待处理"
	case "trial":
		return "试用中"
	}
	if s == "" {
		return "未知状态"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他状态"
}

func cosPlatformRequestKindLabel(k string) string {
	s := strings.TrimSpace(k)
	switch strings.ToLower(s) {
	case "install":
		return "安装申请"
	case "reauthorize":
		return "重新授权申请"
	case "uninstall":
		return "卸载申请"
	case "revoke":
		return "撤销申请"
	case "access":
		return "访问申请"
	}
	if s == "" {
		return "申请"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他申请"
}

func cosPlatformScopeLabel(scope string) string {
	// 复用全界面共用的 scope 中文映射（一处维护，避免两套口径）。
	return cosHumanScopeLabel(scope)
}

func cosPlatformScopesText(scopes []string) string {
	if len(scopes) == 0 {
		return "—"
	}
	parts := make([]string, 0, len(scopes))
	seen := map[string]bool{}
	for _, sc := range scopes {
		lbl := cosPlatformScopeLabel(sc)
		if lbl == "" || seen[lbl] {
			continue
		}
		seen[lbl] = true
		parts = append(parts, lbl)
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, "、")
}

// ---- 账号与角色：纯函数（校验/文案，测试靶） ----

// cosPlatformUserRoles 可分配的基础角色（后端 CreateUserIn/PATCH 只收 owner/ops/viewer）。
var cosPlatformUserRoles = []string{"owner", "ops", "viewer"}

// cosPlatformUserRoleOptions 角色选项（中文标签 + 英文值）。
func cosPlatformUserRoleOptions() []struct{ Value, Label string } {
	out := make([]struct{ Value, Label string }, 0, len(cosPlatformUserRoles))
	for _, r := range cosPlatformUserRoles {
		out = append(out, struct{ Value, Label string }{r, cosHumanRole(r)})
	}
	return out
}

// cosPlatformValidateNewUser 新建账号校验：登录账号必填、密码 ≥10 位（后端 min_length=10）、
// 角色 ∈ owner/ops/viewer（空=默认运营）。
func cosPlatformValidateNewUser(identifier, password, role string) error {
	if _, err := cosMemberIdentifierPayload(identifier); err != nil {
		return err
	}
	if len([]rune(strings.TrimSpace(password))) < 10 {
		return fmt.Errorf("初始密码至少 10 位")
	}
	r := strings.TrimSpace(role)
	if r == "" {
		r = "ops"
	}
	for _, ok := range cosPlatformUserRoles {
		if r == ok {
			return nil
		}
	}
	return fmt.Errorf("角色只能是所有者/运营/只读")
}

// cosPlatformRoleOptions 某归属下可分配角色：平台账号只有内置 owner/ops/viewer；
// 租户账号 = 内置三项 + 该租户 console-roles 里的自定义角色（排除 guest 基础角色，与成员页同口径）。
func cosPlatformRoleOptions(tenantID string, tenantRoles []cosConsoleRole) []cosConsoleRole {
	out := make([]cosConsoleRole, 0, len(cosPlatformUserRoles)+len(tenantRoles))
	for _, r := range cosPlatformUserRoles {
		out = append(out, cosConsoleRole{ID: r, Label: cosHumanRole(r), BaseRole: r, BaseLabel: cosHumanRole(r), Builtin: true})
	}
	if strings.TrimSpace(tenantID) == "" {
		return out
	}
	for _, r := range tenantRoles {
		if r.Builtin {
			continue // 内置已按固定三项列出，避免重复
		}
		switch strings.TrimSpace(r.BaseRole) {
		case "owner", "ops", "viewer":
		default:
			continue
		}
		if _, dup := cosFindConsoleRole(out, r.ID); dup {
			continue
		}
		out = append(out, r)
	}
	return out
}

// cosPlatformRoleOptionLabel 角色选项中文：自定义角色带基础权限（「调度主管（基础：运营）」），内置只显示名称。
func cosPlatformRoleOptionLabel(r cosConsoleRole) string {
	label := strings.TrimSpace(r.Label)
	if label == "" {
		label = strings.TrimSpace(r.ID)
	}
	base := strings.TrimSpace(r.BaseLabel)
	if base == "" {
		base = cosHumanRole(r.BaseRole)
	}
	if base != "" && base != label {
		return label + "（基础：" + base + "）"
	}
	return label
}

// cosPlatformRoleLabel role id → 中文标签；未知 id 不裸露。
func cosPlatformRoleLabel(roleID string, opts []cosConsoleRole) string {
	rid := strings.TrimSpace(roleID)
	if rid == "" {
		rid = "ops"
	}
	if r, ok := cosFindConsoleRole(opts, rid); ok {
		return cosPlatformRoleOptionLabel(r)
	}
	for _, base := range cosPlatformUserRoles {
		if rid == base {
			return cosHumanRole(base)
		}
	}
	return "未知角色"
}

// cosPlatformUserRoleID 账号当前角色 id：自定义 role_id 优先，否则基础角色。
func cosPlatformUserRoleID(u cosMember) string {
	if rid := strings.TrimSpace(u.RoleID); rid != "" {
		return rid
	}
	return strings.TrimSpace(u.Role)
}

// cosPlatformUserRoleLabel 账号角色短标签（徽章用）：自定义角色名；角色清单未到/缺失时回退基础权限中文。
func cosPlatformUserRoleLabel(u cosMember, roles []cosConsoleRole) string {
	if rid := strings.TrimSpace(u.RoleID); rid != "" {
		if r, ok := cosFindConsoleRole(cosMemberRolesForAssign(roles), rid); ok && strings.TrimSpace(r.Label) != "" {
			return strings.TrimSpace(r.Label)
		}
		if base := strings.TrimSpace(u.Role); base != "" {
			return cosHumanRole(base)
		}
		return "自定义角色"
	}
	if base := strings.TrimSpace(u.Role); base != "" {
		return cosHumanRole(base)
	}
	return "未设置"
}

// cosPlatformUserRoleMenuLabel 角色选择/草稿/确认条用的完整标签（自定义带基础权限说明）。
func cosPlatformUserRoleMenuLabel(u cosMember, roleID string, opts []cosConsoleRole) string {
	if r, ok := cosFindConsoleRole(opts, roleID); ok {
		return cosPlatformRoleOptionLabel(r)
	}
	if strings.TrimSpace(roleID) == cosPlatformUserRoleID(u) && strings.TrimSpace(u.Role) != "" {
		return cosHumanRole(strings.TrimSpace(u.Role))
	}
	return "未知角色"
}

// cosPlatformValidateNewUserRole 带租户自定义角色的新建校验（角色必须在该归属的可分配清单里）。
func cosPlatformValidateNewUserRole(identifier, password, roleID, tenantID string, tenantRoles []cosConsoleRole) error {
	if err := cosPlatformValidateNewUser(identifier, password, "ops"); err != nil {
		return err
	}
	rid := strings.TrimSpace(roleID)
	if rid == "" {
		rid = "ops"
	}
	if _, ok := cosFindConsoleRole(cosPlatformRoleOptions(tenantID, tenantRoles), rid); !ok {
		if strings.TrimSpace(tenantID) == "" {
			return fmt.Errorf("平台账号的角色只能是所有者/运营/只读")
		}
		return fmt.Errorf("角色不存在：%s", rid)
	}
	return nil
}

// cosPlatformUserStatusLabel 账号状态（active/disabled）→ 中文；未知值中文兕底。
func cosPlatformUserStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch strings.ToLower(s) {
	case "active", "enabled":
		return "启用"
	case "disabled", "inactive":
		return "停用"
	}
	if s == "" {
		return "未知状态"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他状态"
}

// cosPlatformUserDisplay 账号展示名：显示名优先，回退登录账号；都为空给占位。
func cosPlatformUserDisplay(u cosMember) string {
	if n := strings.TrimSpace(u.DisplayName); n != "" {
		return n
	}
	if id := strings.TrimSpace(u.Email); id != "" {
		return id
	}
	return "未命名账号"
}

// cosPlatformUserTenantLabel 归属租户中文：空=平台账号；列表里有名用名，没名用 id。
func cosPlatformUserTenantLabel(st *cosPlatformAdminState, tenantID string) string {
	t := strings.TrimSpace(tenantID)
	if t == "" {
		return "平台账号"
	}
	if st != nil {
		for _, ct := range st.tenants {
			if ct.ID == t && strings.TrimSpace(ct.Name) != "" {
				return ct.Name
			}
		}
	}
	return t
}

// cosPlatformUserProfileBody 编辑账号资料请求体（PATCH /auth/users/{id}）：
// display_name 必填（1–80 字）；tenant_id 空串表示解绑为平台账号。
func cosPlatformUserProfileBody(name, tenantID string) (map[string]any, error) {
	n := strings.TrimSpace(name)
	if n == "" {
		return nil, fmt.Errorf("姓名必填")
	}
	if len([]rune(n)) > 80 {
		return nil, fmt.Errorf("姓名最多 80 字")
	}
	return map[string]any{
		"display_name": n,
		"tenant_id":    strings.TrimSpace(tenantID),
	}, nil
}

// cosPlatformUserRoleDraft 该用户待保存的角色草稿（无草稿回当前角色 id）。
func cosPlatformUserRoleDraft(st *cosPlatformAdminState, u cosMember) string {
	if st != nil {
		if r := strings.TrimSpace(st.roleDraft[u.ID]); r != "" {
			return r
		}
	}
	return cosPlatformUserRoleID(u)
}

// cosPlatformUserNewBody 新建账号请求体（identifier 含 @ 走 email 否则 phone，
// 复用租户成员同一口径；归属租户空=平台账号不传 tenant_id）。
// roleID 为所选角色（内置或该租户自定义）：租户账号发 role=基础权限 + role_id；
// 平台账号只发 role（后端不接受平台账号的 role_id）。
func cosPlatformUserNewBody(identifier, name, password, roleID, tenantID string, tenantRoles []cosConsoleRole) (map[string]any, error) {
	idPayload, err := cosMemberIdentifierPayload(identifier)
	if err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(tenantID)
	rid := strings.TrimSpace(roleID)
	if rid == "" {
		rid = "ops"
	}
	r, ok := cosFindConsoleRole(cosPlatformRoleOptions(tid, tenantRoles), rid)
	if !ok {
		if tid == "" {
			return nil, fmt.Errorf("平台账号的角色只能是所有者/运营/只读")
		}
		return nil, fmt.Errorf("角色不存在：%s", rid)
	}
	base := strings.TrimSpace(r.BaseRole)
	if base == "" {
		base = rid
	}
	body := map[string]any{
		"password": strings.TrimSpace(password),
		"role":     base,
	}
	if tid != "" {
		body["role_id"] = r.ID
	}
	for k, v := range idPayload {
		body[k] = v
	}
	if n := strings.TrimSpace(name); n != "" {
		body["display_name"] = n
	}
	if tid != "" {
		body["tenant_id"] = tid
	}
	return body, nil
}

// ---- 状态/动作 ----

func (a *App) cosPlatformAdminEnsure(s *cosPanel) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformAdminGetState()
	if st.loaded || st.loading {
		return
	}
	a.cosPlatformAdminFetch(s)
}

func (a *App) cosPlatformAdminFetch(s *cosPanel) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformAdminGetState()
	if st.loading {
		return
	}
	st.loading, st.err = true, ""
	go func() {
		tenants, err := s.client.cosPlatformTenants()
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.loading = false })
			return
		}
		a.cosMutateState(s, func() {
			st.loading = false
			st.loaded = true
			if err != nil {
				st.err = "租户列表拉取失败：" + err.Error()
				return
			}
			st.err = ""
			st.tenants = tenants
		})
	}()
}

func (a *App) cosPlatformAdminRefresh(s *cosPanel) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformAdminGetState()
	st.confirm, st.actErr = "", ""
	if st.tab == "guide" {
		return // 使用指南是静态结构化内容，没有可刷新的远端数据
	}
	if st.tab == "users" {
		st.usersLoaded = false
		a.cosPlatformUsersFetch(s)
		if tid := strings.TrimSpace(st.nuTenant); tid != "" {
			a.cosPlatformTenantRolesFetch(s, tid)
		}
		return
	}
	if st.tab == "llm" {
		a.cosPlatformLlmRefresh(s)
		return
	}
	if st.tab == "governance" && st.govTenant != "" {
		a.cosPlatformAdminLoadGov(s, st.govTenant)
		return
	}
	st.loaded = false
	a.cosPlatformAdminFetch(s)
}

func (a *App) cosPlatformAdminCreateTenant(s *cosPanel) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformAdminGetState()
	if st.busy != "" {
		return
	}
	name := strings.TrimSpace(st.newName)
	if err := cosPlatformValidateTenantName(name); err != nil {
		st.actErr, st.note, st.confirm = "创建租户失败："+err.Error(), "", ""
		return
	}
	st.busy, st.confirm, st.actErr, st.note = "create", "", "", ""
	go func() {
		t, err := s.client.cosPlatformCreateTenant(name)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = "创建租户失败：" + err.Error()
				return
			}
			label := name
			if t != nil && strings.TrimSpace(t.Name) != "" {
				label = t.Name
			}
			st.note = fmt.Sprintf("创建租户「%s」成功（写审计）", label)
			st.newName = ""
			st.loaded = false
			a.cosPlatformAdminFetch(s)
		})
	}()
}

// cosPlatformAdminLoadGov 按租户加载 apps / policy / pending requests。
// 不走额外清空：调用方（选租户/刷新/写后重载）决定是否清操作提示，成功后保留「成功（写审计）」。
func (a *App) cosPlatformAdminLoadGov(s *cosPanel, tenantID string) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformAdminGetState()
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		st.govErr = "请先选择租户"
		return
	}
	if st.govLoading && st.govTenant == tenantID {
		return
	}
	if st.govTenant != tenantID {
		st.govTenant = tenantID
		st.apps, st.policy, st.requests = nil, nil, nil
		st.govLoaded = false
	}
	st.govLoading, st.govErr = true, ""
	go func() {
		apps, err := s.client.cosPlatformAppsFor(tenantID)
		var pol *cosAppPolicy
		var reqs []cosAppRequest
		if err == nil {
			pol, err = s.client.cosPlatformGovPolicyFor(tenantID)
		}
		if err == nil {
			reqs, err = s.client.cosPlatformPendingRequestsFor(tenantID)
		}
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() {
				if st.govTenant == tenantID {
					st.govLoading = false
				}
			})
			return
		}
		a.cosMutateState(s, func() {
			if st.govTenant != tenantID {
				return // 切走后的旧结果不回写
			}
			st.govLoading = false
			st.govLoaded = true
			if err != nil {
				st.govErr = "治理数据拉取失败：" + err.Error()
				return
			}
			st.govErr = ""
			st.apps = apps
			st.policy = pol
			if pol != nil {
				st.polApproval = pol.InstallApprovalRequired
				st.polReason = pol.RequireReason
			} else {
				st.polApproval, st.polReason = false, false
			}
			st.requests = reqs
		})
	}()
}

// cosPlatformAdminRun 统一写操作执行器：busy 互斥、401 自愈、错误透传、成功后按租户重载。
func (a *App) cosPlatformAdminRun(s *cosPanel, key, tenantID string, fn func() error, action string) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformAdminGetState()
	if st.busy != "" {
		return
	}
	st.busy, st.confirm, st.actErr, st.note = key, "", "", ""
	go func() {
		err := fn()
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = action + " 失败：" + err.Error()
				return
			}
			st.note = action + " 成功（写审计）"
			// 账号与角色写操作：重载账号列表（不拖租户列表）。
			if strings.HasPrefix(key, "user") {
				st.usersLoaded = false
				a.cosPlatformUsersFetch(s)
				return
			}
			if tenantID != "" {
				if st.govTenant == tenantID {
					a.cosPlatformAdminLoadGov(s, tenantID)
				}
			} else {
				st.loaded = false
				a.cosPlatformAdminFetch(s)
			}
		})
	}()
}

func (a *App) cosPlatformAdminSavePolicy(s *cosPanel) {
	st := cosPlatformAdminGetState()
	if s == nil || s.client == nil || !s.client.platform || st.busy != "" || st.govTenant == "" {
		return
	}
	tid := st.govTenant
	draft := cosAppPolicy{InstallApprovalRequired: st.polApproval, RequireReason: st.polReason}
	a.cosPlatformAdminRun(s, "policy", tid, func() error {
		return s.client.cosPlatformSetPolicyFor(tid, draft)
	}, "保存应用治理策略")
}

func (a *App) cosPlatformAdminAppAction(s *cosPanel, app cosAppItem, install bool) {
	st := cosPlatformAdminGetState()
	if s == nil || s.client == nil || !s.client.platform || st.govTenant == "" {
		return
	}
	tid := st.govTenant
	appName := cosHumanAppName(app.AppID, app.Name)
	if install {
		scopes := append([]string(nil), app.AvailableScopes...)
		a.cosPlatformAdminRun(s, "install:"+app.AppID, tid, func() error {
			return s.client.cosPlatformInstallAppFor(tid, app.AppID, scopes)
		}, "安装内置应用 "+appName)
		return
	}
	a.cosPlatformAdminRun(s, "revoke:"+app.AppID, tid, func() error {
		return s.client.cosPlatformRevokeAppFor(tid, app.AppID)
	}, "撤销内置应用 "+appName)
}

func (a *App) cosPlatformAdminRequestAction(s *cosPanel, req cosAppRequest, approve bool) {
	st := cosPlatformAdminGetState()
	if s == nil || s.client == nil || !s.client.platform || st.govTenant == "" {
		return
	}
	tid := st.govTenant
	verb, action := "reject", "驳回治理申请 "+req.ID
	if approve {
		verb, action = "approve", "批准治理申请 "+req.ID
	}
	a.cosPlatformAdminRun(s, "req-"+verb+":"+req.ID, tid, func() error {
		return s.client.cosPlatformDecideRequestFor(tid, req.ID, approve)
	}, action)
}

// ---- 账号与角色：拉取与写动作 ----

// cosPlatformUsersFetch 拉全系统账号列表（幂等：loading 中不重入）。
func (a *App) cosPlatformUsersFetch(s *cosPanel) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformAdminGetState()
	if st.usersLoading {
		return
	}
	st.usersLoading = true
	go func() {
		users, err := s.client.cosPlatformUsers()
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.usersLoading = false })
			return
		}
		a.cosMutateState(s, func() {
			st.usersLoading = false
			st.usersLoaded = true
			if err != nil {
				st.usersErr = "账号列表拉取失败：" + err.Error()
				return
			}
			st.usersErr = ""
			st.users = users
		})
		if err != nil {
			return
		}
		// 账号归属的各租户：拉自定义角色清单（改角色/新建下拉才有自定义项）。
		seen := map[string]bool{}
		for _, u := range users {
			tid := strings.TrimSpace(u.TenantID)
			if tid == "" || seen[tid] {
				continue
			}
			seen[tid] = true
			a.cosPlatformTenantRolesFetch(s, tid)
		}
	}()
}

// cosPlatformTenantRolesFetch 拉某租户自定义角色清单（幂等：同租户 loading 中不重入；
// 成功后覆盖缓存，失败保留旧缓存并记错误供 UI 重试）。
func (a *App) cosPlatformTenantRolesFetch(s *cosPanel, tenant string) {
	tenant = strings.TrimSpace(tenant)
	if s == nil || s.client == nil || !s.client.platform || tenant == "" {
		return
	}
	st := cosPlatformAdminGetState()
	if st.rolesLoadingFor[tenant] {
		return
	}
	st.rolesLoadingFor[tenant] = true
	go func() {
		roles, err := s.client.cosPlatformTenantConsoleRoles(tenant)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.rolesLoadingFor[tenant] = false })
			return
		}
		a.cosMutateState(s, func() {
			st.rolesLoadingFor[tenant] = false
			if err != nil {
				st.rolesErrByTenant[tenant] = err.Error()
				return
			}
			st.rolesErrByTenant[tenant] = ""
			st.rolesLoadedFor[tenant] = true
			st.rolesByTenant[tenant] = roles
		})
	}()
}

// cosPlatformUsersEnsure 账号 tab 首次进入拉一次（幂等；只看账号自己的标志，
// 不被租户列表的 loaded 挡住）。
func (a *App) cosPlatformUsersEnsure(s *cosPanel) {
	st := cosPlatformAdminGetState()
	if st.usersLoaded || st.usersLoading {
		return
	}
	a.cosPlatformUsersFetch(s)
}

func (a *App) cosPlatformUsersCreate(s *cosPanel) {
	st := cosPlatformAdminGetState()
	if s == nil || s.client == nil || !s.client.platform || st.busy != "" {
		return
	}
	tid := strings.TrimSpace(st.nuTenant)
	roles := st.rolesByTenant[tid]
	role := strings.TrimSpace(st.nuRole)
	if role == "" {
		role = "ops"
	}
	if _, ok := cosFindConsoleRole(cosPlatformRoleOptions(tid, roles), role); !ok {
		role = "ops"
	}
	if err := cosPlatformValidateNewUserRole(st.nuIdentifier, st.nuPassword, role, tid, roles); err != nil {
		st.actErr, st.note = "新建账号失败："+err.Error(), ""
		return
	}
	body, err := cosPlatformUserNewBody(st.nuIdentifier, st.nuName, st.nuPassword, role, tid, roles)
	if err != nil {
		st.actErr, st.note = "新建账号失败："+err.Error(), ""
		return
	}
	a.cosPlatformAdminRun(s, "user-create", "", func() error {
		_, err := s.client.cosPlatformCreateUser(body)
		return err
	}, "新建账号")
	st.nuIdentifier, st.nuName, st.nuPassword, st.nuRole, st.nuTenant = "", "", "", "", ""
}

func (a *App) cosPlatformUsersSetRole(s *cosPanel, u cosMember) {
	st := cosPlatformAdminGetState()
	if s == nil || s.client == nil || !s.client.platform || st.busy != "" {
		return
	}
	draft := strings.TrimSpace(st.roleDraft[u.ID])
	curID := cosPlatformUserRoleID(u)
	if draft == "" || draft == curID {
		return
	}
	tid := strings.TrimSpace(u.TenantID)
	opts := cosPlatformRoleOptions(tid, st.rolesByTenant[tid])
	r, ok := cosFindConsoleRole(opts, draft)
	if !ok {
		delete(st.roleDraft, u.ID)
		st.actErr, st.note = "修改账号角色失败：角色不存在或不属于该账号租户", ""
		return
	}
	uid := u.ID
	body := map[string]any{}
	if tid == "" {
		body["role"] = r.ID
	} else {
		base := strings.TrimSpace(r.BaseRole)
		if base == "" {
			base = r.ID
		}
		// 后端 role_id 优先并按角色表取基础权限；同时带 role 兼容旧版本并保留审计含义。
		body["role"] = base
		body["role_id"] = r.ID
	}
	label := cosPlatformUserRoleMenuLabel(u, draft, opts)
	a.cosPlatformAdminRun(s, "user-role:"+uid, "", func() error {
		_, err := s.client.cosPlatformUpdateUser(uid, body)
		return err
	}, "修改账号角色（"+cosPlatformUserDisplay(u)+" → "+label+"）")
	delete(st.roleDraft, uid)
}

func (a *App) cosPlatformUsersSetProfile(s *cosPanel, u cosMember) {
	st := cosPlatformAdminGetState()
	if s == nil || s.client == nil || !s.client.platform || st.busy != "" {
		return
	}
	body, err := cosPlatformUserProfileBody(st.editName, st.editTenant)
	if err != nil {
		st.actErr, st.note = "修改账号资料失败："+err.Error(), ""
		return
	}
	uid := u.ID
	oldName := cosPlatformUserDisplay(u)
	newName := strings.TrimSpace(st.editName)
	newTenant := cosPlatformUserTenantLabel(st, st.editTenant)
	if newTenant != cosPlatformUserTenantLabel(st, u.TenantID) {
		newName += " → 归属 " + newTenant
	}
	st.editFor, st.editName, st.editTenant = "", "", ""
	a.cosPlatformAdminRun(s, "user-profile:"+uid, "", func() error {
		_, err := s.client.cosPlatformUpdateUser(uid, body)
		return err
	}, "修改账号资料（"+oldName+" → "+newName+"）")
}

func (a *App) cosPlatformUsersSetStatus(s *cosPanel, u cosMember, enable bool) {
	st := cosPlatformAdminGetState()
	if s == nil || s.client == nil || !s.client.platform || st.busy != "" {
		return
	}
	status := "disabled"
	if enable {
		status = "active"
	}
	uid := u.ID
	a.cosPlatformAdminRun(s, "user-status:"+uid, "", func() error {
		_, err := s.client.cosPlatformUpdateUser(uid, map[string]any{"status": status})
		return err
	}, "启用账号 "+cosPlatformUserDisplay(u))
}

func (a *App) cosPlatformUsersResetPass(s *cosPanel, u cosMember) {
	st := cosPlatformAdminGetState()
	if s == nil || s.client == nil || !s.client.platform || st.busy != "" {
		return
	}
	uid := u.ID
	pass := st.passValue
	st.passFor, st.passValue = "", ""
	a.cosPlatformAdminRun(s, "user-pass:"+uid, "", func() error {
		return s.client.cosPlatformResetUserPassword(uid, pass)
	}, "重置账号密码（"+cosPlatformUserDisplay(u)+"）")
}

// ---- 视图 ----

func (a *App) cosPlatformAdminContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil || !s.client.platform {
		ui.Column(c).Padding(12).Children(func() {
			cosEmptyLine(c, p, "无权限：系统管理仅平台管理员可用。当前账号不是平台管理员，租户管理与平台治理不可见、不可操作。")
		})
		return
	}
	st := cosPlatformAdminGetState()
	if st.tab == "" {
		st.tab = "tenants"
	}
	a.cosPlatformAdminEnsure(s)
	if st.tab == "users" {
		a.cosPlatformUsersEnsure(s) // 账号与角色 tab 首次进入拉全系统账号
	}
	platTabs := []cosIATab{
		{"tenants", "租户管理"},
		{"governance", "平台治理（应用）"},
		{"users", "账号与角色"},
		{"llm", "LLM 网关"},
		{"guide", "使用指南"},
	}
	ui.Column(c.Key("cos-platform-admin")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		cosOrcaHeader(c, s, p, "plat", "系统管理", "仅平台管理员 · 写操作均二次确认并写审计", "", nil,
			platTabs, st.tab, func(id string) {
				st.tab = id
				st.confirm, st.actErr, st.note = "", "", ""
			}, func() {
				if st.tab != "guide" {
					a.cosAdminGuideLinkButton(c, s, p, "plat-guide")
				}
				if mgBtn(c.Key(s.key("plat-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					a.cosPlatformAdminRefresh(s)
				}
			})
		if st.actErr != "" {
			cosHumanErrorBlock(c, p, "plat-act-err", st.actErr)
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				switch st.tab {
				case "governance":
					a.cosPlatformGovTab(c, s, p, st)
				case "users":
					a.cosPlatformUsersTab(c, s, p, st)
				case "llm":
					a.cosPlatformLlmTab(c, s, p)
				case "guide":
					a.cosPlatformAdminGuideTab(c, s, p, st)
				default:
					a.cosPlatformTenantsTab(c, s, p, st)
				}
			})
		})
	})
}

func (a *App) cosPlatformTenantsTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformAdminState) {
	if st.err != "" {
		cosErrLine(c, p, st.err)
	}
	ui.Text(c, fmt.Sprintf("租户管理 · 共 %d 个（当前仅支持查看列表与新建租户；后端暂未提供改名/归档接口）", len(st.tenants))).
		FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if st.loading && !st.loaded {
		cosLoadingLine(c, p)
		return
	}
	ui.Column(c.Key("plat-create-tenant")).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "新建租户（平台管理员专属；名称 1–120 字；创建会写入审计）").
			FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("plat-new-name")), &st.newName).Grow(1).MinWidth(0).
				Placeholder("租户名称（必填，≤120 字）")
			switch {
			case st.busy == "create":
				ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			case st.confirm == "create":
				ui.Text(c, "确认创建「"+strings.TrimSpace(st.newName)+"」？（写审计）").
					FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0).MaxLines(1)
				if mgBtn(c.Key(s.key("plat-create-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
					st.confirm = ""
				}
				if mgBtn(c.Key(s.key("plat-create-ok")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认创建"}).Shrink(0).Clicked() {
					a.cosPlatformAdminCreateTenant(s)
				}
			default:
				if mgBtn(c.Key(s.key("plat-create-save")), p, btnOpt{V: btnPrimary, Sm: true, Label: "新建租户"}).Shrink(0).Clicked() {
					name := strings.TrimSpace(st.newName)
					if err := cosPlatformValidateTenantName(name); err != nil {
						st.actErr, st.note, st.confirm = "创建租户失败："+err.Error(), "", ""
						return
					}
					st.newName = name
					st.actErr, st.note, st.confirm = "", "", "create"
				}
			}
		})
	})
	for _, t := range st.tenants {
		t := t
		ui.Column(c.Key("plat-tenant-"+t.ID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusMd).
			Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, t.Name).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if t.Status != "" {
					tone := "default"
					switch strings.ToLower(strings.TrimSpace(t.Status)) {
					case "active", "enabled":
						tone = "green"
					case "pending", "trial":
						tone = "amber"
					}
					cosOrcaPill(c, p, cosPlatformTenantStatusLabel(t.Status), tone)
				}
				if mgBtn(c.Key(s.key("plat-enter-"+t.ID)), p, btnOpt{V: btnOutline, Sm: true, Label: "进入该租户"}).Shrink(0).Clicked() {
					if cosWebMode() {
						cosWebWriteCookie(cosAlmaTenantCookie, t.ID, 28800)
						cosWebNavigate("/?tenant=" + t.ID)
						return
					}
					a.cosSetTenant(s, cosTenant{ID: t.ID, Name: t.Name})
				}
			})
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).
				BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.35)).Padding(6, 0, 0, 0).
				Children(func() {
					ui.Text(c, "租户 ID").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					ui.Text(c, t.ID).FontSize(textSm).TextColor(p.Foreground).Shrink(0).MaxLines(1).Ellipsis("…")
					if t.CreatedAt != "" {
						ui.Text(c, "创建时间").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Margin(8, 0, 0, 0)
						ui.Text(c, cosalertsTime(t.CreatedAt)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
					}
				})
		})
	}
	if len(st.tenants) == 0 && st.loaded {
		ui.Text(c, "暂无租户。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	if len(st.tenants) > 0 {
		cosHumanTechFold(c, p, "plat-tenants", cosHumanJSON(st.tenants))
	}
}

func (a *App) cosPlatformGovTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformAdminState) {
	ui.Text(c, "平台治理（按租户）：内置应用安装/撤销、应用治理策略、待审批安装申请（仅平台管理员；写操作均二次确认并写审计）").
		FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 4, 0).Children(func() {
		label := "选择租户"
		if st.govTenant != "" {
			label = "租户：" + st.govTenant
		}
		ui.PopoverMenuButton(c, label, func(m *ui.Menu) {
			if len(st.tenants) == 0 {
				m.Item("（暂无租户）").Disabled(true)
				return
			}
			for _, t := range st.tenants {
				if m.Item(t.Name + " · " + t.ID).Checked(st.govTenant == t.ID).Chosen() {
					st.confirm, st.actErr, st.note = "", "", ""
					a.cosPlatformAdminLoadGov(s, t.ID)
				}
			}
		})
		if st.govLoading {
			ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		}
		if st.govTenant != "" {
			if mgBtn(c.Key(s.key("plat-gov-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新治理数据"}).Shrink(0).Clicked() {
				st.confirm, st.actErr = "", ""
				a.cosPlatformAdminLoadGov(s, st.govTenant)
			}
		}
	})
	if st.govErr != "" {
		cosErrLine(c, p, st.govErr)
		if len(st.apps) == 0 && st.policy == nil && len(st.requests) == 0 {
			return
		}
	}
	if st.govTenant == "" {
		if st.loading && !st.loaded {
			cosLoadingLine(c, p)
		} else {
			ui.Text(c, "请选择租户查看内置应用、治理策略与待审批申请。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
		return
	}
	if st.govLoading && !st.govLoaded {
		cosLoadingLine(c, p)
		return
	}
	if !st.govLoaded {
		cosLoadingLine(c, p)
		return
	}

	// 治理策略
	if st.policy != nil {
		ui.Column(c.Key("plat-gov-policy")).FillWidth().Padding(9).Margin(5, 0, 0, 0).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
			ui.Text(c, "应用治理策略（保存后写入审计）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.PopoverMenuButton(c, "安装需审批："+cosPlatformBoolLabel(st.polApproval), func(m *ui.Menu) {
					if m.Item("是（安装前需审批）").Checked(st.polApproval).Chosen() {
						st.polApproval = true
						st.confirm = ""
					}
					if m.Item("否（直接安装）").Checked(!st.polApproval).Chosen() {
						st.polApproval = false
						st.confirm = ""
					}
				})
				ui.PopoverMenuButton(c, "申请需原因："+cosPlatformBoolLabel(st.polReason), func(m *ui.Menu) {
					if m.Item("是（必须填写原因）").Checked(st.polReason).Chosen() {
						st.polReason = true
						st.confirm = ""
					}
					if m.Item("否（原因可空）").Checked(!st.polReason).Chosen() {
						st.polReason = false
						st.confirm = ""
					}
				})
				ui.Box(c).Grow(1)
				switch {
				case st.busy == "policy":
					ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				case st.confirm == "policy":
					ui.Text(c, "确认保存治理策略？（写审计）").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
					if mgBtn(c.Key(s.key("plat-policy-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
						st.confirm = ""
					}
					if mgBtn(c.Key(s.key("plat-policy-ok")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认保存"}).Shrink(0).Clicked() {
						a.cosPlatformAdminSavePolicy(s)
					}
				default:
					if mgBtn(c.Key(s.key("plat-policy-save")), p, btnOpt{V: btnPrimary, Sm: true, Label: "保存策略"}).Shrink(0).Clicked() {
						st.confirm = "policy"
						st.actErr, st.note = "", ""
					}
				}
			})
		})
	}

	// 内置应用
	ui.Text(c, "内置应用（安装/撤销仅平台管理员；自定义应用由租户在「应用市场」管理）").
		FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 4, 0)
	shown := 0
	for _, app := range st.apps {
		if !cosBuiltinAppIDs[app.AppID] {
			continue
		}
		shown++
		app := app
		appName := cosHumanAppName(app.AppID, app.Name)
		ui.Column(c.Key("plat-app-"+app.AppID)).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			act := "install:" + app.AppID
			label := "安装"
			if app.Installed {
				act, label = "revoke:"+app.AppID, "撤销"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, app.Icon+" "+appName).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				g2Badge(c, cosAppKindLabel(app.Kind), p.MutedForeground, ui.Color{}, p.Border)
				if app.Installed {
					g2Badge(c, "已安装", cosIndGreen(p), ui.Color{}, p.Border)
				} else {
					g2Badge(c, "未安装", p.MutedForeground, ui.Color{}, p.Border)
				}
				if st.busy == act {
					ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				} else if st.confirm != act {
					variant := btnOutline
					if !app.Installed {
						variant = btnPrimary
					}
					if mgBtn(c.Key(s.key("plat-app-btn-"+app.AppID)), p, btnOpt{V: variant, Sm: true, Label: label}).Shrink(0).Clicked() {
						st.confirm = act
						st.actErr, st.note = "", ""
					}
				}
			})
			if desc := cosHumanWorkbenchText(app.Description); desc != "" {
				ui.Text(c, desc).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			scopesLine := "可授权权限：" + cosPlatformScopesText(app.AvailableScopes)
			if app.Installed && len(app.Scopes) > 0 {
				scopesLine += " · 已授权：" + cosPlatformScopesText(app.Scopes)
			}
			ui.Text(c, scopesLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if st.confirm == "install:"+app.AppID {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认安装「"+appName+"」？将授予权限："+cosPlatformScopesText(app.AvailableScopes)+"（写审计）").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					if mgBtn(c.Key(s.key("plat-app-cancel-"+app.AppID)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
						st.confirm = ""
					}
					if mgBtn(c.Key(s.key("plat-app-ok-"+app.AppID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认安装"}).Shrink(0).Clicked() {
						a.cosPlatformAdminAppAction(s, app, true)
					}
				})
			} else if st.confirm == "revoke:"+app.AppID {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认撤销「"+appName+"」安装？已授权权限将被收回（写审计）").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					if mgBtn(c.Key(s.key("plat-app-cancel-"+app.AppID)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
						st.confirm = ""
					}
					if mgBtn(c.Key(s.key("plat-app-ok-"+app.AppID)), p, btnOpt{V: btnDanger, Sm: true, Label: "确认撤销"}).Shrink(0).Clicked() {
						a.cosPlatformAdminAppAction(s, app, false)
					}
				})
			}
		})
	}
	if shown == 0 {
		ui.Text(c, "没有可治理的内置应用。").FontSize(textXs).TextColor(p.MutedForeground)
	} else {
		cosHumanTechFold(c, p, "plat-apps", cosHumanJSON(st.apps))
	}

	// 待审批申请
	ui.Text(c, fmt.Sprintf("待审批治理申请（%d）", len(st.requests))).
		FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 4, 0)
	if len(st.requests) == 0 {
		ui.Text(c, "暂无待审批治理申请。").FontSize(textXs).TextColor(p.MutedForeground)
	} else {
		cosHumanTechFold(c, p, "plat-requests", cosHumanJSON(st.requests))
	}
	for _, rq := range st.requests {
		rq := rq
		ui.Column(c.Key("plat-rq-"+rq.ID)).FillWidth().Padding(8).Margin(0, 0, 5, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			rqAppName := cosHumanAppName(rq.AppID, "")
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				line := rq.ID + " · " + rqAppName
				if rq.Kind != "" {
					line += " · " + cosPlatformRequestKindLabel(rq.Kind)
				}
				ui.Text(c, line).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				g2Badge(c, cosAppRequestStatusLabel(rq.Status), p.MutedForeground, ui.Color{}, p.Border)
			})
			meta := "授权范围：" + cosPlatformScopesText(rq.Scopes)
			if rq.Reason != "" {
				meta += " · 原因：" + rq.Reason
			}
			if rq.CreatedBy != "" {
				meta += " · 申请人：" + rq.CreatedBy
			}
			if rq.CreatedAt != "" {
				meta += " · " + cosalertsTime(rq.CreatedAt)
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if rq.Status != "pending" {
				return
			}
			actApprove, actReject := "req-approve:"+rq.ID, "req-reject:"+rq.ID
			switch {
			case st.busy == actApprove || st.busy == actReject:
				ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
			case st.confirm == actApprove:
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认批准申请 "+rq.ID+"（"+rqAppName+"）？将安装并授予权限："+cosPlatformScopesText(rq.Scopes)+"（写审计）").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					if mgBtn(c.Key(s.key("plat-rq-cancel-"+rq.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
						st.confirm = ""
					}
					if mgBtn(c.Key(s.key("plat-rq-ok-"+rq.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认批准"}).Shrink(0).Clicked() {
						a.cosPlatformAdminRequestAction(s, rq, true)
					}
				})
			case st.confirm == actReject:
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认驳回申请 "+rq.ID+"（"+rqAppName+"）？（写审计）").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					if mgBtn(c.Key(s.key("plat-rq-cancel-"+rq.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
						st.confirm = ""
					}
					if mgBtn(c.Key(s.key("plat-rq-ok-"+rq.ID)), p, btnOpt{V: btnDanger, Sm: true, Label: "确认驳回"}).Shrink(0).Clicked() {
						a.cosPlatformAdminRequestAction(s, rq, false)
					}
				})
			default:
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Box(c).Grow(1)
					if mgBtn(c.Key(s.key("plat-rq-btn-"+rq.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "批准"}).Shrink(0).Clicked() {
						st.confirm = actApprove
						st.actErr, st.note = "", ""
					}
					if mgBtn(c.Key(s.key("plat-rq-rej-"+rq.ID)), p, btnOpt{V: btnOutline, Sm: true, Label: "驳回"}).Shrink(0).Clicked() {
						st.confirm = actReject
						st.actErr, st.note = "", ""
					}
				})
			}
		})
	}
}

// ---- 账号与角色 tab（全系统 /auth/users；唯一新增面，2026-12-29 方案 B） ----

func (a *App) cosPlatformUsersTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformAdminState) {
	ui.Text(c, "账号与角色（全系统）· 写操作限所有者账号，二次确认并写审计 · 支持改角色（含租户自定义角色）/ 启停用 / 重置密码 / 编辑资料").
		FontSize(cosTextMeta).TextColor(p.MutedForeground).Wrap()
	if st.usersErr != "" {
		cosHumanErrorBlock(c, p, "plat-users-err", st.usersErr)
		cosHumanTechFold(c, p, "plat-users-err-raw", st.usersErr)
	}
	if st.usersLoading && !st.usersLoaded {
		cosLoadingLine(c, p)
		return
	}
	// 租户自定义角色拉取失败：逐租户如实报错 + 重试（内置角色仍可选，不阻塞）。
	for _, t := range st.tenants {
		tid := t.ID
		if errText := strings.TrimSpace(st.rolesErrByTenant[tid]); errText != "" {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "「"+t.Name+"」自定义角色拉取失败："+cosHumanErrorText(errText)).
					FontSize(textXs).TextColor(p.Destructive).Grow(1).MinWidth(0).Wrap()
				if mgBtn(c.Key(s.key("plat-roles-retry-"+tid)), p, btnOpt{V: btnGhost, Sm: true, Label: "重试拉取角色"}).Shrink(0).Clicked() {
					a.cosPlatformTenantRolesFetch(s, tid)
				}
			})
		}
	}

	// 新建账号（写操作：二次确认 + 审计提示）
	createTID := strings.TrimSpace(st.nuTenant)
	createOpts := cosPlatformRoleOptions(createTID, st.rolesByTenant[createTID])
	role := strings.TrimSpace(st.nuRole)
	if role == "" {
		role = "ops"
	}
	if _, ok := cosFindConsoleRole(createOpts, role); !ok {
		role = "ops" // 切换归属后旧角色不在新清单里：显示与提交都回默认运营，避免发出无效角色
	}
	ui.Column(c.Key("plat-user-create")).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "新建账号（登录账号手机号/邮箱二选一；初始密码至少 10 位；归属租户留空 = 平台账号；创建会写入审计）").
			FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("plat-user-ident")), &st.nuIdentifier).Grow(1).MinWidth(0).Placeholder("手机号或邮箱（二选一）")
			ui.TextInput(c.Key(s.key("plat-user-name")), &st.nuName).Shrink(0).Width(110).Placeholder("姓名（可空）")
			ui.TextInput(c.Key(s.key("plat-user-pwd")), &st.nuPassword).Shrink(0).Width(140).Placeholder("初始密码（≥10 位）")
			ui.PopoverMenuButton(c, "角色："+cosPlatformRoleLabel(role, createOpts), func(m *ui.Menu) {
				if createTID != "" && !st.rolesLoadedFor[createTID] {
					hint := "自定义角色加载中…"
					if strings.TrimSpace(st.rolesErrByTenant[createTID]) != "" {
						hint = "自定义角色拉取失败（见上方重试）"
					}
					m.Item(hint).Disabled(true)
				}
				for _, r := range createOpts {
					if m.Item(cosPlatformRoleOptionLabel(r)).Checked(r.ID == role).Chosen() {
						st.nuRole = r.ID
						st.confirm = ""
					}
				}
			})
			tLabel := "平台账号"
			if t := strings.TrimSpace(st.nuTenant); t != "" {
				tLabel = cosPlatformUserTenantLabel(st, t)
			}
			ui.PopoverMenuButton(c, "归属："+tLabel, func(m *ui.Menu) {
				if m.Item("平台账号（不绑租户）").Checked(strings.TrimSpace(st.nuTenant) == "").Chosen() {
					st.nuTenant = ""
					if _, ok := cosFindConsoleRole(cosPlatformRoleOptions("", nil), cosPlatformOrDefault(strings.TrimSpace(st.nuRole), "ops")); !ok {
						st.nuRole = "ops"
					}
					st.confirm = ""
				}
				for _, t := range st.tenants {
					if m.Item(t.Name).Checked(st.nuTenant == t.ID).Chosen() {
						st.nuTenant = t.ID
						if _, ok := cosFindConsoleRole(cosPlatformRoleOptions(t.ID, st.rolesByTenant[t.ID]), cosPlatformOrDefault(strings.TrimSpace(st.nuRole), "ops")); !ok {
							st.nuRole = "ops"
						}
						a.cosPlatformTenantRolesFetch(s, t.ID)
						st.confirm = ""
					}
				}
			})
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			switch {
			case st.busy == "user-create":
				ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			case st.confirm == "user-create":
				ui.Text(c, "确认新建账号「"+strings.TrimSpace(st.nuIdentifier)+"」（"+cosPlatformRoleLabel(role, createOpts)+"）？创建会写入审计。").
					FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				if mgBtn(c.Key(s.key("plat-user-create-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
					st.confirm = ""
				}
				if mgBtn(c.Key(s.key("plat-user-create-ok")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认新建"}).Shrink(0).Clicked() {
					a.cosPlatformUsersCreate(s)
				}
			default:
				if mgBtn(c.Key(s.key("plat-user-create-save")), p, btnOpt{V: btnPrimary, Sm: true, Label: "新建账号"}).Shrink(0).Clicked() {
					if err := cosPlatformValidateNewUserRole(st.nuIdentifier, st.nuPassword, role, createTID, st.rolesByTenant[createTID]); err != nil {
						st.actErr, st.note, st.confirm = "新建账号失败："+err.Error(), "", ""
						return
					}
					st.confirm, st.actErr, st.note = "user-create", "", ""
				}
			}
		})
	})

	if len(st.users) == 0 && st.usersLoaded {
		ui.Text(c, "暂无账号。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	for _, u := range st.users {
		u := u
		ui.Column(c.Key("plat-user-"+u.ID)).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			tenantID := strings.TrimSpace(u.TenantID)
			roles := st.rolesByTenant[tenantID]
			opts := cosPlatformRoleOptions(tenantID, roles)
			roleNow := cosPlatformUserRoleID(u)
			draft := cosPlatformUserRoleDraft(st, u)
			statusOn := strings.EqualFold(strings.TrimSpace(u.Status), "active") || strings.TrimSpace(u.Status) == ""
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, cosPlatformUserDisplay(u)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if id := strings.TrimSpace(u.Email); id != "" && id != cosPlatformUserDisplay(u) {
					ui.Text(c, id).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
				}
				g2Badge(c, cosPlatformUserRoleLabel(u, roles), p.MutedForeground, ui.Color{}, p.Border)
				g2Badge(c, cosPlatformUserStatusLabel(u.Status), statusOnMute(statusOn, p), ui.Color{}, p.Border)
				g2Badge(c, cosPlatformUserTenantLabel(st, u.TenantID), p.MutedForeground, ui.Color{}, p.Border)
			})
			// 操作行：改角色（草稿）/ 启停用 / 重置密码 / 编辑资料——全部二次确认
			roleAct := "user-role:" + u.ID
			statusAct := "user-status:" + u.ID
			passAct := "user-pass:" + u.ID
			profileAct := "user-profile:" + u.ID
			roleChanged := draft != roleNow
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				ui.PopoverMenuButton(c, "角色："+cosPlatformUserRoleMenuLabel(u, draft, opts), func(m *ui.Menu) {
					if tenantID != "" && !st.rolesLoadedFor[tenantID] {
						hint := "自定义角色加载中…"
						if strings.TrimSpace(st.rolesErrByTenant[tenantID]) != "" {
							hint = "自定义角色拉取失败（见上方重试）"
						}
						m.Item(hint).Disabled(true)
					}
					for _, r := range opts {
						if m.Item(cosPlatformRoleOptionLabel(r)).Checked(r.ID == draft).Chosen() {
							if r.ID == roleNow {
								delete(st.roleDraft, u.ID)
							} else {
								st.roleDraft[u.ID] = r.ID
							}
							st.confirm, st.actErr = "", ""
						}
					}
				})
				if mgBtn(c.Key(s.key("plat-user-edit-"+u.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "编辑资料"}).Shrink(0).Clicked() {
					st.editFor = u.ID
					name := strings.TrimSpace(u.DisplayName)
					if name == "" {
						name = strings.TrimSpace(u.Email)
					}
					st.editName, st.editTenant = name, strings.TrimSpace(u.TenantID)
					st.confirm, st.actErr, st.note = "", "", ""
					st.passFor = ""
				}
				// 按钮文案带「账号」二字：与状态徽章（启用/停用）区分，避免同词误点。
				if statusOn {
					if mgBtn(c.Key(s.key("plat-user-dis-"+u.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "停用账号"}).Shrink(0).Clicked() {
						st.confirm, st.actErr, st.note = statusAct, "", ""
					}
				} else {
					if mgBtn(c.Key(s.key("plat-user-en-"+u.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "启用账号"}).Shrink(0).Clicked() {
						st.confirm, st.actErr, st.note = statusAct, "", ""
					}
				}
				if st.passFor != u.ID {
					if mgBtn(c.Key(s.key("plat-user-pass-"+u.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "重置密码"}).Shrink(0).Clicked() {
						st.passFor, st.passValue = u.ID, ""
						st.confirm, st.actErr = "", ""
					}
				}
				if st.busy == roleAct || st.busy == statusAct || st.busy == passAct || st.busy == profileAct {
					ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
			})
			// 编辑资料：改名 + 改归属租户（空=平台账号）；第一击只展开表单，保存资料才进确认条。
			if st.editFor == u.ID {
				ui.Column(c.Key("plat-user-editform-"+u.ID)).FillWidth().Padding(8, 10).Margin(5, 0, 0, 0).
					Radius(radiusSm).Border(1, p.Border).Background(p.Muted.Alpha(0.35)).Children(func() {
					ui.Text(c, "编辑资料（姓名 1–80 字；归属租户可改为其他租户或平台账号；保存写入审计）").
						FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
						ui.TextInput(c.Key(s.key("plat-user-editname-"+u.ID)), &st.editName).Grow(1).MinWidth(120).Placeholder("姓名（必填）")
						tLabel := cosPlatformUserTenantLabel(st, st.editTenant)
						ui.PopoverMenuButton(c, "归属租户："+tLabel, func(m *ui.Menu) {
							if m.Item("平台账号（不绑租户）").Checked(strings.TrimSpace(st.editTenant) == "").Chosen() {
								st.editTenant = ""
								st.confirm = ""
							}
							for _, ct := range st.tenants {
								if m.Item(ct.Name).Checked(st.editTenant == ct.ID).Chosen() {
									st.editTenant = ct.ID
									st.confirm = ""
								}
							}
						})
						if mgBtn(c.Key(s.key("plat-user-editsave-"+u.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "保存资料"}).Shrink(0).Clicked() {
							if _, err := cosPlatformUserProfileBody(st.editName, st.editTenant); err != nil {
								st.actErr, st.note = "修改账号资料失败："+err.Error(), ""
							} else {
								st.confirm, st.actErr = profileAct, ""
							}
						}
						if mgBtn(c.Key(s.key("plat-user-editcancel-"+u.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消编辑"}).Shrink(0).Clicked() {
							st.editFor, st.editName, st.editTenant, st.confirm = "", "", "", ""
						}
					})
				})
			}
			// 密码输入（点「重置密码」展开；这里的第一击＝展开输入，确认条才是第二击）
			if st.passFor == u.ID {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.TextInput(c.Key(s.key("plat-user-passin-"+u.ID)), &st.passValue).Grow(1).MinWidth(0).Placeholder("新密码（至少 10 位；重置会写入审计）")
					if mgBtn(c.Key(s.key("plat-user-passarm-"+u.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认重置"}).Shrink(0).Clicked() {
						if len([]rune(strings.TrimSpace(st.passValue))) < 10 {
							st.actErr, st.confirm = "重置账号密码失败：新密码至少 10 位", ""
							return
						}
						st.confirm, st.actErr = passAct, ""
					}
					if mgBtn(c.Key(s.key("plat-user-passhide-"+u.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "收起"}).Shrink(0).Clicked() {
						st.passFor, st.passValue, st.confirm = "", "", ""
					}
				})
			}
			// 二次确认条（角色/状态/密码共用一槽：st.confirm）
			switch {
			case st.confirm == roleAct:
				confirmRow(c, s, p, "确认把「"+cosPlatformUserDisplay(u)+"」的角色改为「"+cosPlatformUserRoleMenuLabel(u, draft, opts)+"」？（写审计）",
					s.key("plat-user-role-cancel-"+u.ID), s.key("plat-user-role-ok-"+u.ID), "取消", "确认修改", func() {
						st.confirm = ""
					}, func() { a.cosPlatformUsersSetRole(s, u) })
			case st.confirm == statusAct && st.busy != statusAct:
				verb := "停用"
				if statusOn {
					verb = "停用"
				} else {
					verb = "启用"
				}
				confirmRow(c, s, p, "确认"+verb+"账号「"+cosPlatformUserDisplay(u)+"」？（写审计；停用后该账号立即无法登录）",
					s.key("plat-user-status-cancel-"+u.ID), s.key("plat-user-status-ok-"+u.ID), "取消", "确认"+verb, func() {
						st.confirm = ""
					}, func() { a.cosPlatformUsersSetStatus(s, u, !statusOn) })
			case st.confirm == passAct:
				confirmRow(c, s, p, "确认为「"+cosPlatformUserDisplay(u)+"」重置密码？原密码立即失效（写审计）",
					s.key("plat-user-pass-cancel-"+u.ID), s.key("plat-user-pass-ok-"+u.ID), "取消", "确认重置密码", func() {
						st.confirm = ""
					}, func() { a.cosPlatformUsersResetPass(s, u) })
			case st.confirm == profileAct:
				change := "姓名改为「" + strings.TrimSpace(st.editName) + "」"
				if strings.TrimSpace(st.editTenant) != strings.TrimSpace(u.TenantID) {
					change += "，归属改为「" + cosPlatformUserTenantLabel(st, st.editTenant) + "」"
				}
				confirmRow(c, s, p, "确认修改「"+cosPlatformUserDisplay(u)+"」资料："+change+"？（写审计）",
					s.key("plat-user-profile-cancel-"+u.ID), s.key("plat-user-profile-ok-"+u.ID), "取消", "确认保存资料", func() {
						st.confirm = ""
					}, func() { a.cosPlatformUsersSetProfile(s, u) })
			case roleChanged:
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, "角色待保存："+cosPlatformUserRoleMenuLabel(u, roleNow, opts)+" → "+cosPlatformUserRoleMenuLabel(u, draft, opts)).
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					if mgBtn(c.Key(s.key("plat-user-roledrop-"+u.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "放弃"}).Shrink(0).Clicked() {
						delete(st.roleDraft, u.ID)
					}
					if mgBtn(c.Key(s.key("plat-user-rolesave-"+u.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "保存角色"}).Shrink(0).Clicked() {
						st.confirm, st.actErr, st.note = roleAct, "", ""
					}
				})
			}
		})
	}
	if len(st.users) > 0 {
		cosHumanTechFold(c, p, "plat-users", cosHumanJSON(st.users))
	}
}

// confirmRow 二次确认条（标签 + 取消/确认；与其它 tab 的确认样式一致）。
func confirmRow(c *ui.Context, s *cosPanel, p *theme.Palette, text, cancelKey, okKey, cancelLabel, okLabel string, onCancel, onOK func()) {
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, text).FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
		if mgBtn(c.Key(cancelKey), p, btnOpt{V: btnGhost, Sm: true, Label: cancelLabel}).Shrink(0).Clicked() {
			onCancel()
		}
		if mgBtn(c.Key(okKey), p, btnOpt{V: btnPrimary, Sm: true, Label: okLabel}).Shrink(0).Clicked() {
			onOK()
		}
	})
}

func cosPlatformOrDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func statusOnMute(on bool, p *theme.Palette) ui.Color {
	if on {
		return cosIndGreen(p)
	}
	return p.MutedForeground
}
