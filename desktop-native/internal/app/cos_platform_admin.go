package app

// 平台控制面原生页（2026-12-29，平台管理员专属）：
//   租户管理：GET /v1/tenants；POST /v1/tenants {name}（平台管理员专属；后端无改名/归档接口）
//   平台治理（按租户）：
//     GET    /v1/tenants/{t}/slack/apps
//     POST   /v1/tenants/{t}/slack/apps/{app_id}/install {scopes:[...]} | revoke {}
//     GET/PATCH /v1/tenants/{t}/slack/app-governance/policy {install_approval_required, require_reason}
//     GET    /v1/tenants/{t}/slack/app-governance/requests?status=pending
//     POST   /v1/tenants/{t}/slack/app-governance/requests/{id}/approve|reject {}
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
}

var cosPlatformAdminSt *cosPlatformAdminState

func cosPlatformAdminGetState() *cosPlatformAdminState {
	if cosPlatformAdminSt == nil {
		cosPlatformAdminSt = &cosPlatformAdminState{tab: "tenants"}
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
	s := strings.TrimSpace(scope)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "workspace:read":
		return "读取工作区"
	case "workspace:write":
		return "管理工作区"
	case "chat:read":
		return "读取消息"
	case "chat:write":
		return "发送消息"
	case "files:read":
		return "读取文件"
	case "files:write":
		return "写入文件"
	case "channels:read":
		return "读取频道"
	case "channels:write":
		return "管理频道"
	case "apps:manage":
		return "管理应用"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	return "其他权限"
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
	if install {
		scopes := append([]string(nil), app.AvailableScopes...)
		a.cosPlatformAdminRun(s, "install:"+app.AppID, tid, func() error {
			return s.client.cosPlatformInstallAppFor(tid, app.AppID, scopes)
		}, "安装内置应用 "+app.AppID)
		return
	}
	a.cosPlatformAdminRun(s, "revoke:"+app.AppID, tid, func() error {
		return s.client.cosPlatformRevokeAppFor(tid, app.AppID)
	}, "撤销内置应用 "+app.AppID)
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

// ---- 视图 ----

func (a *App) cosPlatformAdminContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil || !s.client.platform {
		ui.Column(c).Padding(12).Children(func() {
			cosEmptyLine(c, p, "无权限：平台管理仅平台管理员可用。当前账号不是平台管理员，租户管理与平台治理不可见、不可操作。")
		})
		return
	}
	st := cosPlatformAdminGetState()
	if st.tab == "" {
		st.tab = "tenants"
	}
	a.cosPlatformAdminEnsure(s)
	ui.Column(c.Key("cos-platform-admin")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "平台管理 · 租户管理 / 平台治理（仅平台管理员）").
				FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("plat-refresh")).Shrink(0).OnClick(func() {
				a.cosPlatformAdminRefresh(s)
			})
		})
		ui.Row(c).FillWidth().Shrink(0).Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{{"tenants", "租户管理"}, {"governance", "平台治理（应用）"}} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("plat-tab-"+tb.id))).Shrink(0).Radius(999).Padding(3.25, 9.75).
					AlignItems(ui.Center).Label(tb.label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, tb.label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					st.tab = tb.id
					st.confirm, st.actErr, st.note = "", "", ""
				}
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
				if st.tab == "governance" {
					a.cosPlatformGovTab(c, s, p, st)
				} else {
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
				ui.Button(c, "取消").Key(s.key("plat-create-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认创建").Key(s.key("plat-create-ok")).Shrink(0).OnClick(func() {
					a.cosPlatformAdminCreateTenant(s)
				})
			default:
				ui.Button(c, "新建租户").Key(s.key("plat-create-save")).Shrink(0).OnClick(func() {
					name := strings.TrimSpace(st.newName)
					if err := cosPlatformValidateTenantName(name); err != nil {
						st.actErr, st.note, st.confirm = "创建租户失败："+err.Error(), "", ""
						return
					}
					st.newName = name
					st.actErr, st.note, st.confirm = "", "", "create"
				})
			}
		})
	})
	for _, t := range st.tenants {
		t := t
		ui.Column(c.Key("plat-tenant-"+t.ID)).FillWidth().Padding(9).Margin(0, 0, 6, 0).Radius(radiusMd).
			Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, t.Name).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if t.Status != "" {
					g2Badge(c, cosPlatformTenantStatusLabel(t.Status), p.MutedForeground, ui.Color{}, p.Border)
				}
				ui.Button(c, "进入该租户").Key(s.key("plat-enter-" + t.ID)).Shrink(0).OnClick(func() {
					if cosWebMode() {
						cosWebWriteCookie(cosAlmaTenantCookie, t.ID, 28800)
						cosWebNavigate("/")
						return
					}
					a.cosSetTenant(s, cosTenant{ID: t.ID, Name: t.Name})
				})
			})
			meta := "ID：" + t.ID
			if t.CreatedAt != "" {
				meta += " · 创建于 " + cosalertsTime(t.CreatedAt)
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		})
	}
	if len(st.tenants) == 0 && st.loaded {
		ui.Text(c, "暂无租户。").FontSize(textXs).TextColor(p.MutedForeground)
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
			ui.Button(c, "刷新治理数据").Key(s.key("plat-gov-refresh")).Shrink(0).OnClick(func() {
				st.confirm, st.actErr = "", ""
				a.cosPlatformAdminLoadGov(s, st.govTenant)
			})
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
					ui.Button(c, "取消").Key(s.key("plat-policy-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认保存").Key(s.key("plat-policy-ok")).Shrink(0).OnClick(func() {
						a.cosPlatformAdminSavePolicy(s)
					})
				default:
					ui.Button(c, "保存策略").Key(s.key("plat-policy-save")).Shrink(0).OnClick(func() {
						st.confirm = "policy"
						st.actErr, st.note = "", ""
					})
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
		ui.Column(c.Key("plat-app-"+app.AppID)).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			act := "install:" + app.AppID
			label := "安装"
			if app.Installed {
				act, label = "revoke:"+app.AppID, "撤销"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, app.Icon+" "+app.Name+" ("+app.AppID+")").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				g2Badge(c, cosAppKindLabel(app.Kind), p.MutedForeground, ui.Color{}, p.Border)
				if app.Installed {
					g2Badge(c, "已安装", cosIndGreen(p), ui.Color{}, p.Border)
				} else {
					g2Badge(c, "未安装", p.MutedForeground, ui.Color{}, p.Border)
				}
				if st.busy == act {
					ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				} else if st.confirm != act {
					ui.Button(c, label).Key(s.key("plat-app-btn-" + app.AppID)).Shrink(0).OnClick(func() {
						st.confirm = act
						st.actErr, st.note = "", ""
					})
				}
			})
			if app.Description != "" {
				ui.Text(c, app.Description).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			scopesLine := "可授权权限：" + cosPlatformScopesText(app.AvailableScopes)
			if app.Installed && len(app.Scopes) > 0 {
				scopesLine += " · 已授权：" + cosPlatformScopesText(app.Scopes)
			}
			ui.Text(c, scopesLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if st.confirm == "install:"+app.AppID {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认安装「"+app.Name+"」？将授予权限："+cosPlatformScopesText(app.AvailableScopes)+"（写审计）").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "取消").Key(s.key("plat-app-cancel-" + app.AppID)).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认安装").Key(s.key("plat-app-ok-" + app.AppID)).Shrink(0).OnClick(func() {
						a.cosPlatformAdminAppAction(s, app, true)
					})
				})
			} else if st.confirm == "revoke:"+app.AppID {
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认撤销「"+app.Name+"」安装？已授权权限将被收回（写审计）").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "取消").Key(s.key("plat-app-cancel-" + app.AppID)).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认撤销").Key(s.key("plat-app-ok-" + app.AppID)).Shrink(0).OnClick(func() {
						a.cosPlatformAdminAppAction(s, app, false)
					})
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
	}
	for _, rq := range st.requests {
		rq := rq
		ui.Column(c.Key("plat-rq-"+rq.ID)).FillWidth().Padding(8).Margin(0, 0, 5, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				line := rq.ID + " · " + rq.AppID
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
					ui.Text(c, "确认批准申请 "+rq.ID+"（"+rq.AppID+"）？将执行安装并写审计。").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "取消").Key(s.key("plat-rq-cancel-" + rq.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认批准").Key(s.key("plat-rq-ok-" + rq.ID)).Shrink(0).OnClick(func() {
						a.cosPlatformAdminRequestAction(s, rq, true)
					})
				})
			case st.confirm == actReject:
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "确认驳回申请 "+rq.ID+"（"+rq.AppID+"）？（写审计）").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "取消").Key(s.key("plat-rq-cancel-" + rq.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认驳回").Key(s.key("plat-rq-ok-" + rq.ID)).Shrink(0).OnClick(func() {
						a.cosPlatformAdminRequestAction(s, rq, false)
					})
				})
			default:
				ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Box(c).Grow(1)
					ui.Button(c, "批准").Key(s.key("plat-rq-btn-" + rq.ID)).Shrink(0).OnClick(func() {
						st.confirm = actApprove
						st.actErr, st.note = "", ""
					})
					ui.Button(c, "驳回").Key(s.key("plat-rq-rej-" + rq.ID)).Shrink(0).OnClick(func() {
						st.confirm = actReject
						st.actErr, st.note = "", ""
					})
				})
			}
		})
	}
}
