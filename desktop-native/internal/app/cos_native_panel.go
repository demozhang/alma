package app

// COS 原生审批面板（2026-12-27，Alma 客户端改造：去套壳，真原生 mygo UI）。
//
// 为什么有：之前的驾驶舱是「Alma 原生窗 + WebView 套网页」（套壳）。本文件把
// 审批这件事做成 Alma 原生界面——待批列表、风险/金额/理由、批准/驳回按钮全是
// mygo 原生组件，数据走 COS API、原生会话（手动管 cookie，照网关的 cookie 串透传法）。
//
// 边界：只读列表 + 批准/驳回（走 COS 现有审批端点，decided_by=登录人本人）；
// 不新造审批类型、不写老平台。完整功能仍在 WebView 控制台（Cmd+Shift+K）兜底。
//
// API 真值（2026-12-27 实探，别猜）：
//   登录  POST /auth/login {email|phone, password} → Set-Cookie（可能多个，全收）
//   验身  GET  /auth/me → {authenticated, user:{tenant_id, email}}
//   列表  GET  /v1/tenants/{tenant}/approvals?status=pending → [ApprovalOut] 或 {approvals:[...]}
//   决定  POST /v1/tenants/{tenant}/approvals/{id}/approve|reject {reviewer, reason}（reviewer 必填，缺了 422）
//   ApprovalOut: id/action/status/payload/reason/requested_at/expires_at

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- COS API 客户端（原生；手动管会话 cookie，便于持久化到磁盘）----

type cosApproval struct {
	ID          string         `json:"id"`
	Action      string         `json:"action"`
	Status      string         `json:"status"`
	Reason      string         `json:"reason"`
	RequestedAt string         `json:"requested_at"`
	ExpiresAt   string         `json:"expires_at"`
	DecidedAt   string         `json:"decided_at"` // 已处理才有（实测 rejected/approved 行都有）
	DecidedBy   string         `json:"decided_by"` // 决定人（实测如「盛包」）
	AgentID     string         `json:"agent_id"`   // 申请人/Agent id（payload 缺 requested_by 时兜底）
	Payload     map[string]any `json:"payload"`
}

// risk 取 payload.summary.risk（换车/补漏分层策略落的那一格）。
// 2026-12-27 实测 platform.group_swap 的 summary.risk 是对象 {level, reasons}，
// 旧实现只认字符串导致风险徽标一直不显示；这里两种形态都兼容。
func (a cosApproval) risk() string {
	s, ok := a.Payload["summary"].(map[string]any)
	if !ok {
		return ""
	}
	switch r := s["risk"].(type) {
	case string:
		return strings.TrimSpace(r)
	case map[string]any:
		return cosApprovalStr(r, "level")
	}
	return cosApprovalStr(a.Payload, "risk")
}

// amountCents 取 payload.summary.total_cents（JSON 数字解成 float64）。
func (a cosApproval) amountCents() int64 {
	if s, ok := a.Payload["summary"].(map[string]any); ok {
		switch v := s["total_cents"].(type) {
		case float64:
			return int64(v)
		case int:
			return int64(v)
		case json.Number:
			n, _ := v.Int64()
			return n
		}
	}
	return 0
}

// describe 给一句话摘要：先用 reason，再用自动巡检触发原因（payload.autopilot_alert），
// 都没有才按 action 给白话；具体车辆/任务/风险见 cos_approval_format.go 的 title/facts。
func (a cosApproval) describe() string {
	if strings.TrimSpace(a.Reason) != "" {
		return a.Reason
	}
	if s := cosApprovalStr(a.Payload, "autopilot_alert"); s != "" {
		return s
	}
	switch {
	case a.Action == "shengbao.purge_objects":
		// 2026-12-28 创始人「显示待审批的详细内容」：原标题掉进「待批审批」兜底，
		// 这里给出「清理待删除快照 · N 条 · 批次 x/y」；完整原因/清单见 facts/detail。
		return cosPurgeTitles(a)
	case strings.Contains(a.Action, "swap"):
		if t := a.title(); t != "" && t != a.Action && t != "待批审批" {
			return t
		}
		return "换车接替，待确认"
	case strings.Contains(a.Action, "backfill") || strings.Contains(a.Action, "reconcile"):
		if t := a.title(); t != "" && t != a.Action && t != "待批审批" {
			return t
		}
		return "对账补漏，待确认"
	case strings.Contains(a.Action, "schedule") || strings.Contains(a.Action, "dispatch"):
		return "派车安排，待确认"
	default:
		return ""
	}
}

type cosClient struct {
	base       string
	hc         *http.Client
	mu         sync.Mutex
	cookie     string // 原始 cookie 串（"name=value; name2=value2"），照网关透传法
	tenant     string
	tenantName string
	email      string
	// tenantSaved/tenantFallbk（切片 2'4 任务 A 租户持久化）：启动时从会话文件
	// 读到的上次租户，whoami 复核后仍在可访问列表里就用它（不再回第一个）；
	// 不在就如实回落第一个并由调用方提示一次，不静默。
	tenantSaved   string
	tenantFallbk  bool
	userID        string               // /auth/me user.id（「我的任务」按 owner_account 对账号）
	userName      string               // display_name
	role          string               // owner / ops / viewer
	roleLabel     string               // 角色中文名（自定义系统角色优先：财务经理/运营经理…；后端 /auth/me role_label）
	platform      bool                 // tenant_id 为空 = 平台管理员（上帝视角）
	apprCfg       *cosApprovalSettings // 审批设置缓存（按租户；见 cos_approval_policy.go）
	apprCfgTenant string
}

func cosBaseURL() string {
	if u := strings.TrimSpace(os.Getenv("COS_BASE_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	return cosDefaultBaseURL()
}

// cosHTTPError 拉取失败带 HTTP 状态码（阶段三：重试/自愈的判定依据——
// 401 自愈回登录页、其余 4xx 不重试、网络错与 5xx 退避重试 2 次）。
// 文案与旧 fmt.Errorf 完全一致，只加类型不改用户可见文案。
type cosHTTPError struct {
	Status int
	Msg    string
}

func (e *cosHTTPError) Error() string { return e.Msg }

// cosErrf 构造带状态码的错误（各拉取路径统一走它，判定不靠字符串匹配）。
func cosErrf(status int, format string, a ...any) error {
	return &cosHTTPError{Status: status, Msg: fmt.Sprintf(format, a...)}
}

// 重试退避（测试可换成 0 值提速；生产 1s/2s）。
var cosFetchRetryDelays = [2]time.Duration{time.Second, 2 * time.Second}

// cosFetchRetry2 拉取自动重试（阶段三：分区拉取失败带退避重试 2 次，仍失败
// 才显示错误+重试按钮）：网络错与 5xx 重试；4xx（401/403/404 等）不重试——
// 重试无意义，如实快失败（401 另有 cosAuthGone 自愈）。
func cosFetchRetry2[T any](op func() (T, error)) (T, error) {
	var zero T
	for i := 0; ; i++ {
		v, err := op()
		if err == nil {
			return v, nil
		}
		var he *cosHTTPError
		if errors.As(err, &he) && he.Status < 500 {
			return zero, err
		}
		if i >= len(cosFetchRetryDelays) {
			return zero, err
		}
		time.Sleep(cosFetchRetryDelays[i])
	}
}

func newCosClient() *cosClient {
	return &cosClient{base: cosBaseURL(), hc: &http.Client{Timeout: 20 * time.Second}}
}

// do 发一个带会话 cookie 的请求。
func (c *cosClient) do(method, path string, body []byte) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.hc.Do(req)
}

// doLong 同 do，但使用更长的超时：COS 数据助手 /chat 要查台账、调工具，
// 正常 10~20 秒，复杂问题可能更久；普通 COS API 的 20 秒超时不够用。
func (c *cosClient) doLong(method, path string, body []byte, timeout time.Duration) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := &http.Client{Timeout: timeout}
	if c.hc != nil && c.hc.Transport != nil {
		hc.Transport = c.hc.Transport
	}
	return hc.Do(req)
}

// cookiePairs 从多个 Set-Cookie 头里抠出 "name=value" 拼回一个串（COS 登录会发多个，一个都不能丢）。
func cookiePairs(setCookie []string) string {
	var parts []string
	for _, h := range setCookie {
		if i := strings.Index(h, ";"); i >= 0 {
			h = h[:i]
		}
		if strings.TrimSpace(h) != "" {
			parts = append(parts, h)
		}
	}
	return strings.Join(parts, "; ")
}

type cosMe struct {
	Authenticated bool `json:"authenticated"`
	User          struct {
		ID          string `json:"id"`
		TenantID    string `json:"tenant_id"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`       // owner / ops / viewer
		RoleLabel   string `json:"role_label"` // 自定义角色中文名（后端 /auth/me 返回）
	} `json:"user"`
}

// whoami 验身并记下租户/邮箱。平台管理员（tenant_id 为空）回退到可访问租户列表第一个，
// 与控制台 slack.html loadTenant 的回退一致（2026-12-27 实探：admin@cos.local tenant_id=null）。
func (c *cosClient) whoami() error {
	resp, err := c.do(http.MethodGet, "/auth/me", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var me cosMe
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		return err
	}
	if !me.Authenticated {
		return fmt.Errorf("会话无效或未登录")
	}
	tenantID, tenantName := me.User.TenantID, ""
	if tenantID != "" {
		// 租户账号也补租户名（顶栏显示「租户 · 用户 [角色]」；取不到不阻塞登录）。
		if tenants, err := c.listTenants(); err == nil {
			for _, t := range tenants {
				if t.ID == tenantID {
					tenantName = t.Name
					break
				}
			}
		}
	}
	if tenantID == "" {
		tenants, err := c.listTenants()
		if err != nil {
			return err
		}
		if len(tenants) == 0 {
			return fmt.Errorf("没有可用租户")
		}
		// Web 平台管理员：优先读网关契约 cookie cos_alma_tenant（在可访问列表内才用），
		// 否则走原有 tenantSaved → 第一个租户 回退（桌面端 cookie 读为空，不受影响）。
		if ct := strings.TrimSpace(cosWebReadCookie(cosAlmaTenantCookie)); ct != "" {
			for _, t := range tenants {
				if t.ID == ct {
					tenantID, tenantName = t.ID, t.Name
					break
				}
			}
		}
		// 任务 A.2/A.3：优先上次持久化的租户（仍在列表就用）；不可访问就如实
		// 回落第一个并置标记，调用方提示一次，不静默。
		if tenantID == "" {
			c.mu.Lock()
			pref := c.tenantSaved
			c.tenantSaved, c.tenantFallbk = "", false
			c.mu.Unlock()
			if pref != "" {
				for _, t := range tenants {
					if t.ID == pref {
						tenantID, tenantName = t.ID, t.Name
						break
					}
				}
				if tenantID == "" {
					c.mu.Lock()
					c.tenantFallbk = true
					c.mu.Unlock()
				}
			}
		}
		if tenantID == "" {
			tenantID, tenantName = tenants[0].ID, tenants[0].Name
		}
	}
	c.mu.Lock()
	c.tenant, c.tenantName, c.email = tenantID, tenantName, me.User.Email
	c.userID, c.userName, c.role, c.platform = me.User.ID, me.User.DisplayName, me.User.Role, me.User.TenantID == ""
	c.roleLabel = me.User.RoleLabel
	c.mu.Unlock()
	return nil
}

// ---- 用户身份 / 角色闸（创始人 2026-12-28：web 与客户端用户信息+角色对齐）----
//
// 账号同源：/auth/me 的 console_users 用户（id/email/display_name/role/tenant_id）。
// 权限角色三档：owner / ops / viewer（后端 require_card_writer = owner|ops 才能写；
// 改规则 = owner；审批 = owner/ops，具体到哪类审批由租户「审批设置 → 审批分工表」按动作点名，
// 后端 assert_can_decide 再校验）。平台管理员 tenant_id=null、role=owner → 上帝视角。
// 没读到角色（空）时按「不拦」处理，别把老路径拦死（me 未到前）。

// cosCanApprove 当前登录人能否改规则 / 提交规则提案（owner）。
func (c *cosClient) cosCanApprove() bool {
	c.mu.Lock()
	r := c.role
	c.mu.Unlock()
	return r == "" || r == "owner"
}

// cosCanDecide 当前登录人能否点审批（owner / ops；细分由后端审批分工表判定）。
func (c *cosClient) cosCanDecide() bool {
	return c.cosCanOperate()
}

// cosCanOperate 当前登录人能否做运营写动作（推进 / 催办 / 待办动作）：owner / ops。
func (c *cosClient) cosCanOperate() bool {
	c.mu.Lock()
	r := c.role
	c.mu.Unlock()
	return r == "" || r == "owner" || r == "ops"
}

// cosWhoAmI 顶栏显示用：display_name（无则 email）+ 角色 + 是否平台管理员。
func (c *cosClient) cosWhoAmI() (who, role string, platform bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	who = c.userName
	if who == "" {
		who = c.email
	}
	return who, c.role, c.platform
}

// cosRoleDisplay 顶栏显示用角色名：自定义角色中文名优先（如「财务经理」），
// 没拿到（旧服务端/平台管理员）回落基础角色标签。
func (c *cosClient) cosRoleDisplay() string {
	c.mu.Lock()
	label, role, platform := c.roleLabel, c.role, c.platform
	c.mu.Unlock()
	if platform {
		return cosRoleLabel(role, true)
	}
	if label != "" {
		return label
	}
	return cosRoleLabel(role, false)
}

// cosRoleLabel 角色中文：owner 所有者 / ops 运营 / viewer 只读 / guest 访客。
func cosRoleLabel(role string, platform bool) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "owner":
		if platform {
			return "平台管理员（所有者）"
		}
		return "所有者"
	case "ops":
		return "运营"
	case "viewer":
		return "只读"
	case "guest":
		return "访客"
	}
	return cosHumanRole(role)
}

type cosTenant struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// listTenants 列可访问租户（GET /v1/tenants → list[TenantOut]）。
func (c *cosClient) listTenants() ([]cosTenant, error) {
	resp, err := c.do(http.MethodGet, "/v1/tenants", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, cosErrf(resp.StatusCode, "列租户失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var raw any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	var list []byte
	if m, ok := raw.(map[string]any); ok {
		if arr, ok := m["items"]; ok {
			list, _ = json.Marshal(arr)
		} else if arr, ok := m["tenants"]; ok {
			list, _ = json.Marshal(arr)
		} else {
			list, _ = json.Marshal(raw)
		}
	} else {
		list, _ = json.Marshal(raw)
	}
	var out []cosTenant
	if err := json.Unmarshal(list, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// tenantInfo 返回（租户 id，租户名），供顶栏显示当前看的是哪个租户。
func (c *cosClient) tenantInfo() (string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tenant, c.tenantName
}

// login 登录：收下所有 Set-Cookie，再验身拿租户。
func (c *cosClient) login(email, password string) error {
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	resp, err := c.do(http.MethodPost, "/auth/login", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return cosErrf(resp.StatusCode, "登录失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if ck := cookiePairs(resp.Header["Set-Cookie"]); ck != "" {
		c.mu.Lock()
		c.cookie = ck
		c.mu.Unlock()
	}
	return c.whoami()
}

// pending 拉本租户待批审批（与 approvalsByStatus 同一条路，角标/分区同源）。
func (c *cosClient) pending() ([]cosApproval, error) { return c.approvalsByStatus("pending") }

// pendingFor 按显式租户拉待批审批（换租户切换时用：不依赖异步更新后的 c.tenant，
// 避免旧租户数据写进新租户视图——2026-12-28 真机事故：切到盛包仍挂无人车对账补漏审批）。
func (c *cosClient) pendingFor(tenant string) ([]cosApproval, error) {
	return c.approvalsByStatusFor(tenant, "pending")
}

// approvalsByStatus 按状态拉一页审批（只读；既有端点 approvals?status=，
// pending/approved/rejected 实测都在）。
func (c *cosClient) approvalsByStatus(status string) ([]cosApproval, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	return c.approvalsByStatusFor(tenant, status)
}

// approvalsByStatusFor 按显式租户 + 状态拉一页审批。
func (c *cosClient) approvalsByStatusFor(tenant, status string) ([]cosApproval, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do(http.MethodGet, "/v1/tenants/"+tenant+"/approvals?status="+status, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return nil, cosErrf(resp.StatusCode, "拉取失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var raw any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	// 兼容 {approvals:[...]} 与裸 [...]
	var list []byte
	if m, ok := raw.(map[string]any); ok {
		list, _ = json.Marshal(m["approvals"])
	} else {
		list, _ = json.Marshal(raw)
	}
	var out []cosApproval
	if err := json.Unmarshal(list, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// doAction 通用写口：服务端提供的 actions[]（inbox/通知）在客户端渲染成按钮后
// 由这里执行（两步确认在调用方）。错误口径同 decide（HTTP 码+body 摘要如实）。
// cosHTTPErrText 5xx 统一人话（创始人 2026-12-28）：服务端内部错误时别只甩
// Internal Server Error —— 常见原因是当前登录账号没有写权限（平台管理员在
// RLS 下对租户业务表只读，写会 500 permission denied）。提示换租户账号登录。
// 非 5xx 原样返回 fallback。
func cosHTTPErrText(status int, fallback string) string {
	if status >= 500 {
		return fmt.Sprintf("服务端内部错误（HTTP %d）——常见：当前账号无写权限（平台管理员只读，请换租户账号登录）", status)
	}
	return fallback
}

func (c *cosClient) doAction(method, endpoint string, body map[string]any) error {
	b, _ := json.Marshal(body)
	resp, err := c.do(method, endpoint, b)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return fmt.Errorf("%s", cosHTTPErrText(resp.StatusCode,
			fmt.Sprintf("%s 失败（HTTP %d）：%s", method, resp.StatusCode, strings.TrimSpace(string(raw)))))
	}
	return nil
}

// decide 批准/驳回一张审批。
func (c *cosClient) decide(id string, approve bool, reason string) error {
	verb := "approve"
	if !approve {
		verb = "reject"
	}
	c.mu.Lock()
	tenant, email := c.tenant, c.email
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	// reviewer 是必填（ApprovalDecisionIn min_length=1，2026-12-27 实测：
	// 只送 reason 会 422）；登录门开启时服务端用它以外的登录身份记账，
	// 这里送登录邮箱作自报兜底。
	reviewer := email
	if reviewer == "" {
		reviewer = "alma-client"
	}
	body, _ := json.Marshal(map[string]string{"reviewer": reviewer, "reason": reason})
	resp, err := c.do(http.MethodPost, fmt.Sprintf("/v1/tenants/%s/approvals/%s/%s", tenant, id, verb), body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return cosErrf(resp.StatusCode, "%s", cosHTTPErrText(resp.StatusCode,
			fmt.Sprintf("%s 失败（HTTP %d）：%s", map[bool]string{true: "批准", false: "驳回"}[approve], resp.StatusCode, strings.TrimSpace(string(b)))))
	}
	return nil
}

// ---- 会话持久化（cookie 串 + 邮箱存盘，登录一次重启还在）----

func cosSessionFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".alma-cos-session.json")
}

func (c *cosClient) saveSession() {
	f := cosSessionFile()
	if f == "" {
		return
	}
	c.mu.Lock()
	// tenant 一并持久化（切片 2'4 任务 A.2）：重启后恢复上次租户；文件 600、不新增密钥。
	data, _ := json.Marshal(map[string]string{"cookie": c.cookie, "email": c.email, "tenant": c.tenant})
	c.mu.Unlock()
	_ = os.WriteFile(f, data, 0o600)
}

// loadSession 读回会话；返回是否读到了（不保证仍有效，调用方需 whoami 复核）。
func (c *cosClient) loadSession() bool {
	f := cosSessionFile()
	if f == "" {
		return false
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return false
	}
	var s struct{ Cookie, Email, Tenant string }
	if json.Unmarshal(b, &s) != nil || s.Cookie == "" {
		return false
	}
	c.mu.Lock()
	c.cookie, c.email, c.tenantSaved = s.Cookie, s.Email, s.Tenant
	c.mu.Unlock()
	return true
}

// consumeTenantFallback 读一次「上次租户不可访问已回落第一个」（读后清，提示一次就够）。
func (c *cosClient) consumeTenantFallback() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.tenantFallbk
	c.tenantFallbk = false
	return f
}

// ---- 原生面板状态 + 视图 ----

type cosPanel struct {
	win       *mygo.Window // 独立窗（Cmd+Shift+O）时有值；主栏视图（cos_page.go）为 nil
	client    *cosClient
	prefix    string // 控件 Key 前缀：独立窗 "cos-"、主栏视图 "cosm-"，同窗内不撞 Key
	origin    string // 审批理由里署名来源（decide 用）
	authed    bool
	emailIn   string
	passIn    string
	approvals []cosApproval
	loading   bool
	err       string
	note      string // 最近一次操作的结果提示
	// 交看板动作的常驻行内反馈（报警卡里紧贴操作区，不只靠屏幕底部 4 秒 toast）：
	// boardBusy 按关联 key 防重复点击；boardErrs 保存每个失败项供行内「重试」；
	// boardNoteTone 取 pending / ok / err。
	boardNote     string
	boardNoteTone string
	boardBusy     map[string]bool
	boardErrs     map[string]string

	// —— 主栏功能区的分区状态（cos_sections.go；独立窗不用这些）——
	section string // "approvals"（默认）| "todo" | "brief"
	// settingsFrom 进入设置中心前的 COS 分区：设置页走旧壳时按返回，回这里而不是退到旧 Alma 页面。
	settingsFrom string
	// settingsQuery 设置中心/无人车设置首页的设置项搜索词（仅当前面板；点击设置项后清空）。
	settingsQuery string
	inbox         *cosInbox
	inboxErr      string
	// 无人车「通知」独立页（旧控制台同款：/inbox?limit=200 过滤 待回复/接力闸/待复核）。
	notify        *cosInbox
	notifyErr     string
	notifyTenant  string
	notifyLoading bool
	brief         *cosBrief
	briefErr      string
	tenants       []cosTenant // 可切换租户（平台管理员多个时顶栏循环切）
	tenantIdx     int
}

var cosPanelSt *cosPanel

// key 拼本面板的控件 Key（mygo 规矩：有状态控件的 Key 必须构造前经 Context.Key 设）。
func (s *cosPanel) key(name string) string { return s.prefix + name }

func (a *App) cosPanelView(c *ui.Context) {
	a.cosView(c, cosPanelSt, a.palette(c))
}

// cosView 是登录/列表两态的公共视图，独立窗与主栏视图共用。
func (a *App) cosView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil {
		return
	}
	if !s.authed {
		if s.loading {
			ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, "正在检查登录状态…").FontSize(textSm).TextColor(p.MutedForeground)
			})
			return
		}
		a.cosLoginView(c, s, p)
		return
	}
	a.cosListView(c, s, p)
}

func (a *App) cosLoginView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	ui.Column(c).Fill().Padding(28).Children(func() {
		ui.Text(c, "登录承诺 OS").FontSize(20).TextColor(p.Foreground)
		ui.Text(c, "用你的 COS 账号登录，批准/驳回以你本人名义记账").FontSize(textSm).TextColor(p.MutedForeground).Margin(0, 0, 16, 0)
		ui.Text(c, "账号（邮箱）").FontSize(textSm).TextColor(p.MutedForeground)
		// TextInput 绑了状态（*string），Key 必须在构造前用 Context.Key 设，
		// 不能构造后 .Key()——mygo 会 panic（2026-12-27 真机踩坑）。
		ui.TextInput(c.Key(s.key("email")), &s.emailIn).FillWidth()
		ui.Text(c, "密码").FontSize(textSm).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
		ui.TextInput(c.Key(s.key("pass")), &s.passIn).FillWidth()
		if s.err != "" {
			ui.Text(c, cosHumanErrorText(s.err)).FontSize(textSm).TextColor(p.Foreground).Margin(8, 0, 0, 0)
		}
		ui.PrimaryButton(c, "登录").Key(s.key("login")).Margin(14, 0, 0, 0).OnClick(func() { a.cosDoLogin(s) })
	})
}

func (a *App) cosListView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	ui.Column(c).Fill().Children(func() {
		// 顶栏：谁登录 + 刷新 + 退出
		ui.Row(c).FillWidth().Padding(10, 12, 10, 12).Children(func() {
			_, tname := s.client.tenantInfo()
			hdr := s.client.email
			if tname != "" {
				hdr = tname + " · " + s.client.email
			}
			ui.Text(c, hdr).FontSize(textSm).TextColor(p.MutedForeground).Grow(1)
			if s.note != "" {
				ui.Text(c, s.note).FontSize(textSm).TextColor(p.MutedForeground).Margin(0, 8, 0, 8)
			}
			ui.Button(c, "刷新").Key(s.key("refresh")).OnClick(func() { a.cosRefresh(s) })
			ui.Button(c, "退出").Key(s.key("logout")).Margin(6, 0, 0, 0).OnClick(func() { a.cosLogout(s) })
		})
		if s.err != "" {
			ui.Text(c, cosHumanErrorText(s.err)).FontSize(textSm).TextColor(p.Foreground).Padding(12).Key(s.key("err"))
		}
		if s.loading {
			cosLoadingLine(c, p)
			return
		}
		if len(s.approvals) == 0 {
			cosEmptyLine(c, p, "没有待批审批 ✓")
			return
		}
		ui.Text(c, fmt.Sprintf("待批 %d 张", len(s.approvals))).FontSize(textSm).TextColor(p.MutedForeground).Padding(12, 12, 4, 12)
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			for _, ap := range s.approvals {
				a.cosApprovalCard(c, s, ap, p)
			}
		})
	})
}

func (a *App) cosApprovalCard(c *ui.Context, s *cosPanel, ap cosApproval, p *theme.Palette) {
	st := cosapprUI()
	expired := cosApprExpired(ap, time.Now())
	ui.Column(c.Key("ap-"+ap.ID)).FillWidth().Padding(12).Margin(0, 12, 8, 12).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		// 标题用可读摘要（车辆/日期/趟数），不再是 8 张一样的原始 action 名。
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, cosApprovalDisplayTitle(ap)).FontSize(textBody).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			if r := ap.risk(); r != "" {
				// 风险级语义色（单 Y）：高红/中橙/低绿。
				g2Badge(c, "风险 "+riskLabel(r), cosRiskColor(p, r), ui.Color{}, p.Border)
			}
			if expired {
				ui.Badge(c, "已过期")
			}
		})
		if cents := ap.amountCents(); cents > 0 && ap.Action != "reconcile.backfill_missing" {
			ui.Text(c, fmt.Sprintf("金额 ¥%.2f", float64(cents)/100)).FontSize(textSm).TextColor(p.Foreground).Margin(4, 0, 0, 0)
		}
		if why := ap.describe(); why != "" {
			ui.Text(c, why).FontSize(textSm).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		}
		for _, line := range ap.facts() {
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		}
		if meta := ap.metaLine(); meta != "" {
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		if ts := strings.TrimSpace(ap.ExpiresAt); ts != "" {
			suffix := ""
			if expired {
				suffix = "（已过期，只读）"
			}
			ui.Text(c, "过期 "+cosApprTime(ts)+suffix).FontSize(textXs).LineHeight(lhXs).
				TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		}
		// 详情下钻：展开/收起（payload 已带详情，零二次请求）。
		open := st.expanded[ap.ID]
		detailLabel := "详情"
		if open {
			detailLabel = "收起"
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).Children(func() {
			ui.Button(c.Key(s.key("appr-detail-"+ap.ID)), detailLabel).Shrink(0).OnClick(func() {
				if st.expanded[ap.ID] {
					delete(st.expanded, ap.ID)
				} else {
					st.expanded[ap.ID] = true
				}
			})
		})
		if open {
			a.cosApprDetail(c, s, p, ap)
		}
		if s.client != nil && !s.client.cosCanDecide() {
			ui.Text(c, "只读账号 · 仅查看").FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
			return
		}
		if s.client != nil && !s.client.cosCanDecideApproval(ap) {
			ui.Text(c, "不在你的审批分工 · 仅查看").FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
			return
		}
		// 理由可编辑：默认回落 s.origin+批准/驳回，空=默认；Key 构造前设。
		if !expired {
			ui.TextInput(c.Key(s.key("appr-reason-"+ap.ID)), cosApprReason(s, ap)).FillWidth().
				Margin(6, 0, 0, 0).Placeholder("理由（默认：" + s.origin + "批准/驳回）")
		}
		ui.Row(c).FillWidth().Margin(8, 0, 0, 0).Children(func() {
			if expired {
				// 已过期：只读——点按钮如实提示，不发请求（过期判定见 cosApprExpired）。
				expNote := "该审批已过期（" + cosApprTime(ap.ExpiresAt) + "），请求未发出"
				ui.Button(c.Key(s.key("ap-ok-"+ap.ID)), "批准").Shrink(0).OnClick(func() { s.note = expNote })
				ui.Button(c.Key(s.key("ap-no-"+ap.ID)), "驳回").Margin(8, 0, 0, 0).Shrink(0).OnClick(func() { s.note = expNote })
				return
			}
			ui.PrimaryButton(c, "批准").Key("ap-ok-" + ap.ID).OnClick(func() { a.cosDecide(s, ap.ID, true) })
			ui.Button(c, "驳回").Key("ap-no-"+ap.ID).Margin(8, 0, 0, 0).OnClick(func() { a.cosDecide(s, ap.ID, false) })
		})
	})
}

func riskLabel(r string) string {
	switch r {
	case "low":
		return "低"
	case "high":
		return "高"
	case "medium":
		return "中"
	default:
		return r
	}
}

// cosMutateState 在主线程改状态并重渲染（异步回调统一走这里）：独立窗走
// 自己的窗口，主栏视图（win == nil）走 App.update（主窗口重画）。
// postMain 异步入队，嵌套调用安全（mygo/content.go Update 实证）。
func (a *App) cosMutateState(s *cosPanel, fn func()) {
	if s == nil {
		return
	}
	if s.win != nil {
		s.win.Update(func() {
			fn()
			s.win.Invalidate()
		})
		return
	}
	a.update(fn)
}

func (a *App) cosDoLogin(s *cosPanel) {
	// 去掉复制/输入法带入的首尾空白（2026-12-28 Web 登录 401 排查：尾随空格/换行会造成密码不匹配）。
	email, pass := strings.TrimSpace(s.emailIn), strings.TrimSpace(s.passIn)
	a.cosMutateState(s, func() { s.loading, s.err = true, "" })
	go func() {
		err := s.client.login(email, pass)
		if err != nil {
			a.cosMutateState(s, func() { s.loading, s.err, s.authed = false, err.Error(), false })
			return
		}
		a.cosMutateState(s, func() {
			s.loading = false
			s.err, s.authed = "", true
			a.cosApplyLoginOpenSection(s)
			s.client.saveSession()
		})
		// 网络请求放到后台 goroutine，避免在 UI 主线程同步 RoundTrip 卡住 Web 渲染。
		go func() {
			if s.win == nil {
				a.cosAfterLoginMain(s) // 主栏功能区：角标数据与租户列表
			}
			a.cosFetchInto(s)
		}()
	}()
}

func (a *App) cosRefresh(s *cosPanel) {
	a.cosMutateState(s, func() { s.loading, s.err = true, "" })
	go func() { a.cosFetchInto(s) }()
}

// cosFetchInto 拉待批列表写进状态（调用方已置 loading，在主线程回调里清）。
func (a *App) cosFetchInto(s *cosPanel) {
	if cosConsoleMode(s) {
		// 控制台模式不拉租户待批/审批设置：平台管理员没有租户上下文，读租户接口会被
		// 后端按 TENANT_FORBIDDEN 拒绝（页面上也不展示租户审批）。
		a.cosMutateState(s, func() { s.loading = false })
		return
	}
	want, _ := s.client.tenantInfo() // 租户守卫：切走后旧结果不回写
	s.client.fetchApprovalSettings()
	list, err := s.client.pending()
	a.cosMutateState(s, func() {
		if cur, _ := s.client.tenantInfo(); cur != want {
			s.loading = false
			return
		}
		s.loading = false
		if err != nil {
			s.err = err.Error()
			return
		}
		s.err, s.approvals = "", list
	})
}

func (a *App) cosDecide(s *cosPanel, id string, approve bool) {
	if s.client != nil && !s.client.cosCanDecide() {
		a.cosMutateState(s, func() {
			s.note = "当前账号角色（" + cosRoleLabel(s.client.role, false) + "）不能审批——审批需 owner 或被审批分工点名的运营账号"
		})
		return
	}
	// 2026-12-28 方案 C 落地（创始人书面拍板，本地 8010 + staging/prod）：平台管理员对
	// /v1/tenants/{tid}/... 的写请求后端改用租户角色（cos_app + app.tenant_id=tid，受
	// tenant_isolation RLS 约束只能写路径租户）——所以这里不再拦截平台管理员，直接发。
	verb := map[bool]string{true: "批准", false: "驳回"}[approve]
	// 理由可编辑（切片 2'2）：卡上输入框有值用它的；空回落默认文案。
	// 用户填的非空理由记下来（取经 P2 理由快捷 chip「上次：…」）。
	reason := cosApprReasonText(id)
	if reason == "" {
		reason = s.origin + verb
	} else {
		cosapprUI().lastReason = reason
	}
	a.cosMutateState(s, func() { s.note = verb + "中…" })
	go func() {
		err := s.client.decide(id, approve, reason)
		// 2'6 处理闭环：从待办「去审批」跳来的，处理完自动回待办。
		ret := false
		if err == nil {
			if pr := cosapprUI(); pr.pendingReturn == cosSecApprovals {
				pr.pendingReturn = ""
				ret = true
			}
		}
		if err != nil {
			// 失败时不要马上 cosFetchInto（成功会把 s.err 清空 → 用户看不到错误、「没反应」）：
			// 错误同时进 toast（s.note，4 秒）和常驻错误行（s.err，工作台顶部显示）。
			a.cosMutateState(s, func() {
				s.note = err.Error()
				s.err = err.Error()
			})
		} else {
			a.cosMutateState(s, func() {
				s.note = "已" + verb
				if ret {
					// 回跳时强制重拉待办：清 inbox 让 cosEnterSection 的 ensure 重 fetch。
					s.inbox, s.inboxErr = nil, ""
				}
				a.cosFetchInto(s)
			})
		}
		if ret {
			a.cosEnterSection(s, cosSecTodo)
		}
	}()
}

// Web 构建专属登录跳转：顶层 Web 登录守卫由网关处理；Web 下退出/401 必须整页回独立登录页，
// 不能停在 Alma 壳内登录视图（桌面端保持 in-app 登录视图）。cosWebModeOverride/cosWebGoLoginHook
// 供桌面 go test 模拟 Web 分支。
var cosWebModeOverride bool
var cosWebGoLoginHook func()

// 平台管理员进 Alma 的租户 cookie（网关契约，2026-12-29）：cos_alma_tenant=<tenant_id>。
// 普通租户账号不使用该 cookie（路由按 session.tenant_id）；Web 下写 cookie 后整页回 / 让网关换 Alma 实例。
var cosWebReadCookieHook func(string) string
var cosWebWriteCookieHook func(string, string, int)
var cosWebNavigateHook func(string)
var cosWebQueryHook func(string) string

// cosWebHashHook / cosWebReplaceHashHook 统一 Runtime 深链（#/work-item/:id 等）测试钩子：
// 读地址栏 hash / 只 replaceState 不导航；桌面端默认空/no-op。
var cosWebHashHook func() string
var cosWebReplaceHashHook func(string)

const cosAlmaTenantCookie = "cos_alma_tenant"

func cosWebMode() bool { return webBuild || cosWebModeOverride }

func (a *App) cosLogout(s *cosPanel) {
	cosCoachReset()
	cosAskReset() // 退出清空 COS 助手对话（跨账号隔离）
	cosAIReset()
	if cosWebMode() {
		// Web：先本地清 cookie/租户/session 文件（不改 s.authed，避免壳内登录视图闪一帧），
		// 后台同源 POST /auth/logout 清 HttpOnly 会话 cookie，完成后整页跳独立登录页。
		cosAvailReset()
		cosTenantCapReset()
		if s != nil && s.client != nil {
			s.client.mu.Lock()
			s.client.cookie, s.client.tenant = "", ""
			s.client.mu.Unlock()
		}
		_ = os.Remove(cosSessionFile())
		cosWebWriteCookie(cosAlmaTenantCookie, "", 0)
		client := s.client
		if client == nil {
			client = newCosClient()
		}
		go func() {
			if resp, err := client.do(http.MethodPost, "/auth/logout", nil); err == nil && resp != nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
			cosWebGoLogin()
		}()
		return
	}
	a.cosMutateState(s, func() {
		s.authed, s.approvals, s.err, s.note = false, nil, "", ""
		cosAvailReset() // 退出清可用性缓存（换账号重新探；换租户不真清——按租户键控）
		cosTenantCapReset()
		if s.win == nil {
			cosClearSections(s)
		}
		s.client.mu.Lock()
		s.client.cookie, s.client.tenant = "", ""
		s.client.mu.Unlock()
		_ = os.Remove(cosSessionFile())
	})
}

// cosAuthGone 会话过期自愈（阶段三）：拉取路径见 401 → 回登录页 + 一条说明
// （此前部分分区静默）。清 cookie/失效会话文件/清分区态，同 cosLogout 的路数；
// 在拉取 goroutine 里调（其内部 cosMutateState 排队主线程），返回是否已处理。
func (a *App) cosAuthGone(s *cosPanel, err error) bool {
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 401 {
		return false
	}
	if cosWebMode() {
		// Web 401：不留壳内登录视图；清本地态并整页回独立登录页（由网关负责后续登录）。
		cosAvailReset()
		cosTenantCapReset()
		if s != nil && s.client != nil {
			s.client.mu.Lock()
			s.client.cookie, s.client.tenant = "", ""
			s.client.mu.Unlock()
		}
		_ = os.Remove(cosSessionFile())
		cosWebGoLogin()
		return true
	}
	a.cosMutateState(s, func() {
		s.authed = false
		s.err = "会话已过期，请重新登录"
		s.client.mu.Lock()
		s.client.cookie, s.client.tenant = "", ""
		s.client.mu.Unlock()
		_ = os.Remove(cosSessionFile()) // 失效会话不留着再撞
		if s.win == nil {
			cosClearSections(s)
		}
	})
	return true
}

// OpenCosApprovalsWindow 打开（或前置）原生 COS 审批面板。
func (a *App) OpenCosApprovalsWindow() {
	if cosPanelSt != nil && cosPanelSt.win != nil {
		cosPanelSt.win.Show()
		cosPanelSt.win.Focus()
		return
	}
	s := &cosPanel{client: newCosClient(), prefix: "cos-", origin: "经 Orvia 原生审批面板"}
	// 先试持久化会话：读回 cookie → whoami 复核；有效则直接已登录。
	hadSession := s.client.loadSession()
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "COS 审批",
		Width:           720,
		Height:          760,
		MinWidth:        420,
		MinHeight:       420,
		BackgroundColor: "#0f1420",
		Content:         ui.View(a.cosPanelView),
	})
	s.win = win
	cosPanelSt = s
	win.OnClosed(func() { cosPanelSt = nil })
	win.Show()
	if !hadSession {
		return // 显示登录表单
	}
	a.cosMutateState(s, func() { s.loading = true })
	go func() {
		err := s.client.whoami()
		a.cosMutateState(s, func() {
			s.loading = false
			if err != nil {
				s.authed, s.err = false, "" // 会话过期，安静回登录页
				return
			}
			s.authed = true
			a.cosFetchInto(s)
		})
	}()
}
