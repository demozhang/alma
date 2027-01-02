package app

// 租户能力注册表客户端（2026-12-31 · 能力注册表一期 · 去租户硬分支）。
//
// 后端真源：GET /v1/tenants/{tid}/capability-registry（只读；keys/capabilities/sources/
// version/etag；见 commitment-os core/app/services/tenant_capabilities.py）。
// 前端只用能力值决定工作区形态与模块/导航入口显示：
//   · unmanned_workspace → 无人车工作区（主区=无人车运营 Agent 会话、左栏真实功能列、右栏无人车模块）；
//   · role_agents/workflows/orders/customers/inventory/analysis/alerts/ops_alerts/
//     daily_finance/finance_tabs/vehicles/... → 业务模块/导航入口可见性。
//
// 灰度与回退（绝不推倒现网 UI）：
//   · 环境开关 COS_CAPABILITY_GATE=off/0/false → 完全走旧判定（遗留口径）；
//   · 接口 404（旧后端）/403/5xx/网络错误 → 标记失败、回退旧判定（租户名含「无人车」），
//     不白屏、不消失模块；2 分钟后再试；
//   · 成功结果按「租户|账号|角色」缓存 6 小时（artPrefGet/Set，localStorage/本机 prefs）；
//   · 返回能力值缺失的 key → 不隐藏/回退旧判定（缺字段不猜）。
//
// 遗留收紧：旧判定只保留在本文件 cosTenantIsUnmannedLegacy（迁移期债务，登记在
// docs/全局与租户功能边界.md）；其它文件不得再按租户名/租户 ID 写分支（守卫测试
// TestCosTenantCapabilityGuard）。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// 能力 key 常量（与后端 services/tenant_capabilities.py 的 CAPABILITY_CATALOG 对齐）。
const (
	cosCapKeyWorkbench         = "workbench"
	cosCapKeyInbox             = "inbox"
	cosCapKeyNotifications     = "notifications"
	cosCapKeyApprovals         = "approvals"
	cosCapKeyApprovalCenter    = "approval_center"
	cosCapKeyMembers           = "members"
	cosCapKeySettings          = "settings"
	cosCapKeyWorkspaceFiles    = "workspace_files"
	cosCapKeyWorkLedger        = "work_ledger"
	cosCapKeyApps              = "apps"
	cosCapKeySources           = "sources"
	cosCapKeyConnectors        = "connectors"
	cosCapKeyCapabilities      = "capabilities"
	cosCapKeyPluginTools       = "plugin_tools"
	cosCapKeyConfigCenter      = "config_center"
	cosCapKeyAutomations       = "automations"
	cosCapKeyOnboarding        = "onboarding"
	cosCapKeyAIAssistant       = "ai_assistant"
	cosCapKeyProactive         = "proactive"
	cosCapKeyVoice             = "voice"
	cosCapKeyUnmannedWorkspace = "unmanned_workspace"
	cosCapKeyShengbaoWorkspace = "shengbao_workspace"
	cosCapKeyRoleAgents        = "role_agents"
	cosCapKeyWorkflows         = "workflows"
	cosCapKeyOrders            = "orders"
	cosCapKeyCustomers         = "customers"
	cosCapKeyInventory         = "inventory"
	cosCapKeyAnalysis          = "analysis"
	cosCapKeyAlerts            = "alerts"
	cosCapKeyRules             = "rules"
	cosCapKeyOpsAlerts         = "ops_alerts"
	cosCapKeyDailyFinance      = "daily_finance"
	cosCapKeyFinanceTabs       = "finance_tabs"
	cosCapKeyVehicles          = "vehicles"
	cosCapKeyLLMGateway        = "llm_gateway"
	cosCapKeyChatImport        = "chat_imports"
)

const (
	cosTenantCapPrefKey  = "cos.tenant-capabilities.v1"
	cosTenantCapPrefTTL  = 6 * time.Hour
	cosTenantCapFailTTL  = 2 * time.Minute
	cosTenantCapPathTmpl = "/v1/tenants/%s/capability-registry"
)

// cosTenantCapRegistry 后端只读能力表响应。
type cosTenantCapRegistry struct {
	TenantID      string            `json:"tenant_id"`
	SchemaVersion string            `json:"schema_version"`
	Version       string            `json:"version"`
	ETag          string            `json:"etag"`
	Domain        string            `json:"domain"`
	Keys          []string          `json:"keys"`
	Capabilities  map[string]bool   `json:"capabilities"`
	Sources       map[string]string `json:"sources"`
}

type cosTenantCapEntry struct {
	caps    map[string]bool
	version string
	domain  string
	ok      bool // true=后端能力表已加载；false=拉取失败（回退旧判定）
	at      time.Time
}

type cosTenantCapPrefEntry struct {
	Caps    map[string]bool `json:"caps"`
	Version string          `json:"version"`
	Domain  string          `json:"domain"`
	At      int64           `json:"at"`
}

var (
	cosTenantCapMu       sync.Mutex
	cosTenantCapByTenant = map[string]*cosTenantCapEntry{}
	cosTenantCapProbing  = map[string]bool{}
)

// 测试钩子：统计拉取次数（守卫/回退测试用；生产恒为 nil 时不计）。
var cosTenantCapFetchCount func(tenant string)

func cosTenantCapReset() {
	cosTenantCapMu.Lock()
	cosTenantCapByTenant = map[string]*cosTenantCapEntry{}
	cosTenantCapProbing = map[string]bool{}
	cosTenantCapMu.Unlock()
}

func cosTenantCapPrefID(id, uid, role string) string {
	return id + "|" + uid + "|" + role
}

func cosTenantCapLoadSaved(id, uid, role string) (*cosTenantCapEntry, bool) {
	var all map[string]cosTenantCapPrefEntry
	if !artPrefGet(cosTenantCapPrefKey, &all) {
		return nil, false
	}
	e, ok := all[cosTenantCapPrefID(id, uid, role)]
	if !ok || e.At == 0 || time.Since(time.Unix(e.At, 0)) > cosTenantCapPrefTTL || len(e.Caps) == 0 {
		return nil, false
	}
	caps := make(map[string]bool, len(e.Caps))
	for k, v := range e.Caps {
		caps[k] = v
	}
	return &cosTenantCapEntry{caps: caps, version: e.Version, domain: e.Domain, ok: true, at: time.Unix(e.At, 0)}, true
}

func cosTenantCapSave(id, uid, role string, entry *cosTenantCapEntry) {
	if entry == nil || !entry.ok || len(entry.caps) == 0 {
		return
	}
	all := map[string]cosTenantCapPrefEntry{}
	_ = artPrefGet(cosTenantCapPrefKey, &all)
	all[cosTenantCapPrefID(id, uid, role)] = cosTenantCapPrefEntry{
		Caps: entry.caps, Version: entry.version, Domain: entry.domain, At: entry.at.Unix(),
	}
	artPrefSet(cosTenantCapPrefKey, all)
}

// cosTenantCapGateEnabled 功能开关：默认开（兼容旧路径：拉取失败/旧后端自动回退）；
// COS_CAPABILITY_GATE=off/0/false/no 时完全关闭能力门控（全部走旧判定，可灰度回退）。
func cosTenantCapGateEnabled() bool {
	raw := strings.TrimSpace(os.Getenv("COS_CAPABILITY_GATE"))
	if raw == "" {
		return true
	}
	switch strings.ToLower(raw) {
	case "0", "false", "off", "no", "legacy", "disabled":
		return false
	}
	return true
}

// cosTenantCapEnabled 查当前面板租户的某能力：ok=false 表示未加载/失败/关闭/缺字段
// （调用方回退旧判定或「不隐藏」，不得据此把模块藏掉）。
func cosTenantCapEnabled(s *cosPanel, key string) (bool, bool) {
	if s == nil || s.client == nil || strings.TrimSpace(key) == "" {
		return false, false
	}
	id, _ := s.client.tenantInfo()
	return cosTenantCapForTenant(id, key)
}

func cosTenantCapForTenant(tenantID, key string) (bool, bool) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(key) == "" || !cosTenantCapGateEnabled() {
		return false, false
	}
	cosTenantCapMu.Lock()
	defer cosTenantCapMu.Unlock()
	entry := cosTenantCapByTenant[tenantID]
	if entry == nil || !entry.ok {
		return false, false
	}
	value, exists := entry.caps[key]
	if !exists {
		return false, false
	}
	return value, true
}

// cosTenantCapSectionKey 分区 → 能力 key（用于左栏/右栏/⌘K 入口显示）。
// 未登记的 section（工作台/今日运营/设置/成员/系统等全局或双租户共有）不按能力裁剪，
// 仍由既有可用性探针 cosNavEntryHidden 决定（保持现网 UVD/盛包外观一致）。
var cosTenantCapSectionKey = map[string]string{
	cosSecWorkbench:      cosCapKeyWorkbench,
	cosSecInbox:          cosCapKeyRoleAgents,
	cosSecMentions:       cosCapKeyNotifications,
	cosSecNotify:         cosCapKeyNotifications,
	cosSecOpsAlerts:      cosCapKeyOpsAlerts,
	cosSecReconcile:      cosCapKeyFinanceTabs,
	cosSecBilling:        cosCapKeyFinanceTabs,
	cosSecVehicleOps:     cosCapKeyFinanceTabs,
	cosSecVehicles:       cosCapKeyVehicles,
	cosSecPlan:           cosCapKeyVehicles,
	cosSecWorkLedger:     cosCapKeyWorkLedger,
	cosSecWorkspaceFiles: cosCapKeyWorkspaceFiles,
	cosSecOrders:         cosCapKeyOrders,
	cosSecCustomers:      cosCapKeyCustomers,
	cosSecInventory:      cosCapKeyInventory,
	cosSecAnalysis:       cosCapKeyAnalysis,
	cosSecKPI:            cosCapKeyAnalysis,
	cosSecLearning:       cosCapKeyAnalysis,
	cosSecLedger:         cosCapKeyAnalysis,
	cosSecProprietary:    cosCapKeyAnalysis,
	cosSecAlerts:         cosCapKeyAlerts,
	cosSecRules:          cosCapKeyRules,
	// 注意：cosSecBoard（全部任务/流程看板）→ workflows；cosSecWorkflows（工作流程管理页）
	// 不映射：旧 UVD ⌘K 白名单允许它（共享管理类），映射到盛包业务 workflows 会把 UVD
	// 现网入口藏掉（能力注册表一期评审修正）。
	cosSecBoard:          cosCapKeyWorkflows,
	cosSecFollow:         cosCapKeyOrders,
	cosSecOrderMonitor:   cosCapKeyOrders,
	cosSecAutomations:    cosCapKeyAutomations,
	cosSecOnboarding:     cosCapKeyOnboarding,
	cosSecConfigCenter:   cosCapKeyConfigCenter,
	cosSecSources:        cosCapKeySources,
	cosSecConnectors:     cosCapKeyConnectors,
	cosSecCapabilities:   cosCapKeyCapabilities,
	cosSecPluginTools:    cosCapKeyPluginTools,
	cosSecApps:           cosCapKeyApps,
	cosSecApprovalCenter: cosCapKeyApprovalCenter,
	cosSecApprovals:      cosCapKeyApprovals,
	cosSecSettings:       cosCapKeySettings,
	cosSecMembers:        cosCapKeyMembers,
	cosSecChatImport:     cosCapKeyChatImport,
}

// cosTenantCapSectionAllowed 分区是否允许显示：
//
//	· 能力表已加载且该 section 有对应 key → 用能力值；
//	· 未加载/失败/旧后端/无 key → true（不新增隐藏；旧路径可用性探针照常工作）。
func cosTenantCapSectionAllowed(s *cosPanel, sec string) bool {
	key := cosTenantCapSectionKey[sec]
	if key == "" {
		return true
	}
	v, ok := cosTenantCapEnabled(s, key)
	if !ok {
		return true
	}
	return v
}

// cosTenantCapEnsure 确保当前租户能力表已加载（幂等；主线程路径调用，缓存命中同步生效）。
// 拉取异步（不占 UI 主线程），结果回写后触发一次重绘；失败保留旧判定。
func (a *App) cosTenantCapEnsure(s *cosPanel) {
	if s == nil || s.client == nil || !cosTenantCapGateEnabled() {
		return
	}
	id, _ := s.client.tenantInfo()
	if strings.TrimSpace(id) == "" {
		return
	}
	uid, _, role, _, _ := s.client.myIdentity()
	cosTenantCapMu.Lock()
	entry := cosTenantCapByTenant[id]
	if entry != nil && (entry.ok || time.Since(entry.at) < cosTenantCapFailTTL) {
		cosTenantCapMu.Unlock()
		return
	}
	if cosTenantCapProbing[id] {
		cosTenantCapMu.Unlock()
		return
	}
	if saved, ok := cosTenantCapLoadSaved(id, uid, role); ok {
		cosTenantCapByTenant[id] = saved
		cosTenantCapMu.Unlock()
		return
	}
	if s.client.hc == nil {
		cosTenantCapMu.Unlock()
		return
	}
	cosTenantCapProbing[id] = true
	cosTenantCapMu.Unlock()
	go a.cosTenantCapFetch(s, id, uid, role)
}

func (a *App) cosTenantCapFetch(s *cosPanel, id, uid, role string) {
	if cosTenantCapFetchCount != nil {
		cosTenantCapFetchCount(id)
	}
	reg, err := s.client.cosTenantCapRegistryFor(id)
	entry := &cosTenantCapEntry{at: time.Now()}
	if err == nil && reg != nil && reg.TenantID == id && len(reg.Capabilities) > 0 {
		entry.ok = true
		entry.caps = reg.Capabilities
		entry.version = reg.Version
		entry.domain = reg.Domain
		cosTenantCapSave(id, uid, role, entry)
	}
	cosTenantCapMu.Lock()
	cur := cosTenantCapByTenant[id]
	if entry.ok || cur == nil || !cur.ok {
		cosTenantCapByTenant[id] = entry
	}
	delete(cosTenantCapProbing, id)
	cosTenantCapMu.Unlock()
	a.cosMutateState(s, func() {
		if cur, _ := s.client.tenantInfo(); cur != id {
			return // 租户守卫：切走后旧结果不触发当前视图（结果仍按租户缓存）
		}
		// 能力生效后下一帧按新能力决定左栏/右栏模块；不改 s.section，避免打断用户。
	})
}

// cosTenantCapRegistryFor 拉租户能力表（真实 HTTP 路径；404/403/5xx 返回 *cosHTTPError）。
func (c *cosClient) cosTenantCapRegistryFor(tenant string) (*cosTenantCapRegistry, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do(http.MethodGet, fmt.Sprintf(cosTenantCapPathTmpl, url.PathEscape(tenant)), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "能力注册表读取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosTenantCapRegistry
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosTenantIsUnmanned 当前面板是否无人车工作区：
// 优先读后端能力 unmanned_workspace；未加载/失败/旧后端 → 回退旧展示名判定
// （cosTenantIsUnmannedLegacy）。这是迁移期唯一允许的租户名判定入口。
func cosTenantIsUnmanned(s *cosPanel) bool {
	if v, ok := cosTenantCapEnabled(s, cosCapKeyUnmannedWorkspace); ok {
		return v
	}
	return cosTenantIsUnmannedLegacy(s)
}

// cosTenantIsUnmannedLegacy 旧口径（仅作能力表不可用时的回退；禁止新增调用）。
func cosTenantIsUnmannedLegacy(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return false
	}
	_, name := s.client.tenantInfo()
	return strings.Contains(name, "无人车")
}

// cosTenantCapByIDKnownUnmanned 供租户切换选择器使用：若已缓存该租户能力表按能力判；
// 未缓存返回 ok=false，调用方再走旧展示名兜底（不硬编码租户 ID）。
func cosTenantCapByIDKnownUnmanned(tenantID string) (bool, bool) {
	return cosTenantCapForTenant(tenantID, cosCapKeyUnmannedWorkspace)
}

// cosNavEntryHiddenFor 导航项是否隐藏：旧可用性探针 ∪ 租户能力（能力未加载时只看探针）。
func cosNavEntryHiddenFor(s *cosPanel, tenant, sec string) bool {
	if cosNavEntryHidden(tenant, sec) {
		return true
	}
	return !cosTenantCapSectionAllowed(s, sec)
}
