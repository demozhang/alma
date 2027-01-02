package app

// 平台管理员「系统管理 → LLM 网关」tab（2026-12-31，仅平台管理员）。
//   概览     GET /v1/platform/llm/overview
//   模型目录  GET/POST /v1/platform/llm/models + PATCH /v1/platform/llm/models/{id}
//   路由别名  GET/POST /v1/platform/llm/routes + PATCH /v1/platform/llm/routes/{id}
//   上游密钥  GET/POST /v1/platform/llm/upstream-keys + PATCH /v1/platform/llm/upstream-keys/{id}
//   租户概览  GET /v1/platform/llm/tenants（只读：钱包/用量/key 摘要）
// 红线：仅平台管理员（s.client.platform）可读可写，非平台绝不发请求；写操作二次确认 + 审计；
// 上游供应商密钥明文仅入站请求（api_key），响应只回 configured 布尔，绝不回明文/密文；
// 成本价（cost_*_cents_per_1m）仅平台管理员可见，租户页不下发。
// 契约基线：core/app/services/llm_gateway/api_platform.py（后端 feat/llm-gateway-admin-api-20261231）。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 数据模型（平台 API，字段与 api_platform.py 一致） ----

type cosPlatformLlmOverview struct {
	GatewayEnabled bool                         `json:"gateway_enabled"`
	UpstreamKeys   cosPlatformLlmKeyCounts      `json:"upstream_keys"`
	Models         cosPlatformLlmModelSummary   `json:"models"`
	Routes         cosPlatformLlmRouteSummary   `json:"routes"`
	Tenants        cosPlatformLlmTenantOverview `json:"tenants"`
}

type cosPlatformLlmKeyCounts struct {
	Total    int `json:"total"`
	Active   int `json:"active"`
	Disabled int `json:"disabled"`
}

type cosPlatformLlmModelSummary struct {
	Total     int      `json:"total"`
	Active    int      `json:"active"`
	Providers []string `json:"providers"`
}

type cosPlatformLlmRouteSummary struct {
	Total   int      `json:"total"`
	Aliases []string `json:"aliases"`
}

type cosPlatformLlmTenantOverview struct {
	Total                       int `json:"total"`
	WithWallet                  int `json:"with_wallet"`
	BillingEnabled              int `json:"billing_enabled"`
	VirtualKeysTotal            int `json:"virtual_keys_total"`
	ActiveVirtualKeys           int `json:"active_virtual_keys"`
	PendingReconciliationLeases int `json:"pending_reconciliation_leases"`
	BalanceCentsTotal           int `json:"balance_cents_total"`
	ReservedCentsTotal          int `json:"reserved_cents_total"`
}

type cosPlatformLlmModel struct {
	ID                       string         `json:"id"`
	Provider                 string         `json:"provider"`
	ModelID                  string         `json:"model_id"`
	Alias                    string         `json:"alias"`
	CostInputCentsPer1m      int64          `json:"cost_input_cents_per_1m"`
	CostOutputCentsPer1m     int64          `json:"cost_output_cents_per_1m"`
	CostCacheReadCentsPer1m  int64          `json:"cost_cache_read_cents_per_1m"`
	CostCacheWriteCentsPer1m int64          `json:"cost_cache_write_cents_per_1m"`
	ContextWindow            int            `json:"context_window"`
	Reasoning                bool           `json:"reasoning"`
	Capabilities             map[string]any `json:"capabilities"`
	Region                   string         `json:"region"`
	Status                   string         `json:"status"`
	Revision                 int            `json:"revision"`
	PriceVersion             string         `json:"price_version"`
	CreatedAt                string         `json:"created_at"`
}

type cosPlatformLlmRoute struct {
	ID          string         `json:"id"`
	Alias       string         `json:"alias"`
	Purpose     string         `json:"purpose"`
	Candidates  []string       `json:"candidates"`
	Weights     map[string]any `json:"weights"`
	FailoverMax int            `json:"failover_max"`
	Revision    int            `json:"revision"`
	CreatedAt   string         `json:"created_at"`
}

type cosPlatformLlmUpstreamKey struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"`
	BaseURL    string `json:"base_url"`
	Region     string `json:"region"`
	Status     string `json:"status"`
	Configured bool   `json:"configured"`
	UpdatedAt  string `json:"updated_at"`
}

type cosPlatformLlmTenantWallet struct {
	BalanceCents     int    `json:"balance_cents"`
	CreditCents      int    `json:"credit_cents"`
	CreditLimitCents int    `json:"credit_limit_cents"`
	ReservedCents    int    `json:"reserved_cents"`
	AvailableCents   int    `json:"available_cents"`
	BillingEnabled   bool   `json:"billing_enabled"`
	BillingMode      string `json:"billing_mode"`
}

type cosPlatformLlmTenantKeys struct {
	Total   int `json:"total"`
	Active  int `json:"active"`
	Revoked int `json:"revoked"`
}

type cosPlatformLlmTenantUsage struct {
	Calls               int `json:"calls"`
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	ProviderCostCents   int `json:"provider_cost_cents"`
	PlatformChargeCents int `json:"platform_charge_cents"`
}

// cosPlatformLlmBootstrapResp 一键初始化摘要（真实契约）：上游密钥 + created/updated/skipped_existing
// 分组 + cost_unset（成本价一律 0 未定价，不自动填）。
type cosPlatformLlmBootstrapResp struct {
	Upstream struct {
		ID         string `json:"id"`
		Provider   string `json:"provider"`
		BaseURL    string `json:"base_url"`
		Region     string `json:"region"`
		Status     string `json:"status"`
		Configured bool   `json:"configured"`
		UpdatedAt  string `json:"updated_at"`
	} `json:"upstream"`
	Created struct {
		Models []cosPlatformLlmModel `json:"models"`
		Routes []cosPlatformLlmRoute `json:"routes"`
	} `json:"created"`
	Updated struct {
		Models []cosPlatformLlmModel `json:"models"`
		Routes []cosPlatformLlmRoute `json:"routes"`
	} `json:"updated"`
	SkippedExisting struct {
		Models []cosPlatformLlmModel `json:"models"`
		Routes []cosPlatformLlmRoute `json:"routes"`
	} `json:"skipped_existing"`
	CostUnset bool   `json:"cost_unset"`
	Note      string `json:"note"`
}

type cosPlatformLlmTenant struct {
	ID                          string                      `json:"id"`
	Name                        string                      `json:"name"`
	Status                      string                      `json:"status"`
	CreatedAt                   string                      `json:"created_at"`
	Wallet                      *cosPlatformLlmTenantWallet `json:"wallet"`
	VirtualKeys                 cosPlatformLlmTenantKeys    `json:"virtual_keys"`
	Usage30d                    cosPlatformLlmTenantUsage   `json:"usage_30d"`
	PendingReconciliationLeases int                         `json:"pending_reconciliation_leases"`
}

// ---- 客户端 ----

// cosPlatformLlmRequest 平台根路径 LLM 请求（/v1/platform/llm/...），错误走 cosLlmGatewayErr。
func (c *cosClient) cosPlatformLlmRequest(method, path string, body any) ([]byte, error) {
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
	ck := c.cookie
	c.mu.Unlock()
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, cosLlmGatewayErr(resp.StatusCode, data)
	}
	return data, nil
}

func cosPlatformLlmDecodeList[T any](b []byte, keys ...string) ([]T, error) {
	var arr []T
	if err := json.Unmarshal(b, &arr); err == nil {
		return arr, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			var list []T
			if err := json.Unmarshal(raw, &list); err == nil {
				return list, nil
			}
		}
	}
	return []T{}, nil
}

func (c *cosClient) cosPlatformLlmOverview() (*cosPlatformLlmOverview, error) {
	b, err := c.cosPlatformLlmRequest("GET", "/v1/platform/llm/overview", nil)
	if err != nil {
		return nil, err
	}
	var out cosPlatformLlmOverview
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPlatformLlmModels() ([]cosPlatformLlmModel, error) {
	b, err := c.cosPlatformLlmRequest("GET", "/v1/platform/llm/models", nil)
	if err != nil {
		return nil, err
	}
	return cosPlatformLlmDecodeList[cosPlatformLlmModel](b, "models", "items")
}

func (c *cosClient) cosPlatformLlmSaveModel(method, id string, body map[string]any) error {
	id = strings.TrimSpace(id)
	path := "/v1/platform/llm/models"
	if id != "" {
		path += "/" + url.PathEscape(id)
	}
	_, err := c.cosPlatformLlmRequest(method, path, body)
	return err
}

func (c *cosClient) cosPlatformLlmRoutes() ([]cosPlatformLlmRoute, error) {
	b, err := c.cosPlatformLlmRequest("GET", "/v1/platform/llm/routes", nil)
	if err != nil {
		return nil, err
	}
	return cosPlatformLlmDecodeList[cosPlatformLlmRoute](b, "routes", "items")
}

func (c *cosClient) cosPlatformLlmSaveRoute(method, id string, body map[string]any) error {
	id = strings.TrimSpace(id)
	path := "/v1/platform/llm/routes"
	if id != "" {
		path += "/" + url.PathEscape(id)
	}
	_, err := c.cosPlatformLlmRequest(method, path, body)
	return err
}

func (c *cosClient) cosPlatformLlmUpstreamKeys() ([]cosPlatformLlmUpstreamKey, error) {
	b, err := c.cosPlatformLlmRequest("GET", "/v1/platform/llm/upstream-keys", nil)
	if err != nil {
		return nil, err
	}
	return cosPlatformLlmDecodeList[cosPlatformLlmUpstreamKey](b, "upstream_keys", "keys", "items")
}

func (c *cosClient) cosPlatformLlmCreateUpstream(body map[string]any) error {
	_, err := c.cosPlatformLlmRequest("POST", "/v1/platform/llm/upstream-keys", body)
	return err
}

// cosPlatformLlmBootstrap 一键初始化：创建/更新上游密钥 + 默认模型 + 默认路由。
func (c *cosClient) cosPlatformLlmBootstrap(body map[string]any) (*cosPlatformLlmBootstrapResp, error) {
	b, err := c.cosPlatformLlmRequest("POST", "/v1/platform/llm/bootstrap", body)
	if err != nil {
		return nil, err
	}
	var out cosPlatformLlmBootstrapResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPlatformLlmPatchUpstream(id string, body map[string]any) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("缺少上游密钥 id")
	}
	_, err := c.cosPlatformLlmRequest("PATCH", "/v1/platform/llm/upstream-keys/"+url.PathEscape(id), body)
	return err
}

func (c *cosClient) cosPlatformLlmTenants() ([]cosPlatformLlmTenant, error) {
	b, err := c.cosPlatformLlmRequest("GET", "/v1/platform/llm/tenants", nil)
	if err != nil {
		return nil, err
	}
	return cosPlatformLlmDecodeList[cosPlatformLlmTenant](b, "tenants", "items")
}

// ---- 状态 ----

type cosPlatformLlmState struct {
	tab string // overview | models | routes | upstream | tenants

	overview  *cosPlatformLlmOverview
	ovLoaded  bool
	ovLoading bool
	ovErr     string
	// tabPicked 用户手动切过子页签后为 true；首次加载完成若网关尚未启用且无上游密钥，
	// 默认落到「上游密钥」（首次配置主 CTA）而不是概览。
	tabPicked bool

	models        []cosPlatformLlmModel
	modelsLoaded  bool
	modelsLoading bool
	modelsErr     string

	routes        []cosPlatformLlmRoute
	routesLoaded  bool
	routesLoading bool
	routesErr     string

	upstream        []cosPlatformLlmUpstreamKey
	upstreamLoaded  bool
	upstreamLoading bool
	upstreamErr     string

	tenants        []cosPlatformLlmTenant
	tenantsLoaded  bool
	tenantsLoading bool
	tenantsErr     string

	// 租户成本视图下钻（2026-12-31 PR #166：平台专用 usage/ledger + billing 开关）
	detailTenantID       string
	detailTenantName     string
	detailUsage          *cosPlatformLlmTenantCostUsage
	detailUsageLoaded    bool
	detailUsageLoading   bool
	detailUsageErr       string
	detailLedger         []cosPlatformLlmCostLedgerRow
	detailLedgerLoaded   bool
	detailLedgerLoading  bool
	detailLedgerErr      string
	detailBillingKnown   bool
	detailBillingEnabled bool
	detailBillingMode    string
	detailBillingEditing bool
	detailBillingReason  string
	detailBillingErr     string
	detailBillingBusy    bool
	detailNote           string

	// 写操作共用
	busy    string
	confirm string
	note    string
	actErr  string

	// 模型表单
	mEditing                                string
	mProvider, mModelID, mAlias, mStatus    string
	mCostInput, mCostOutput, mContextWindow string
	mCostCacheRead, mCostCacheWrite         string

	// 路由表单
	rEditing                                    string
	rAlias, rPurpose, rCandidates, rFailoverMax string

	// 上游密钥表单（一键初始化 + 高级手动新增）
	uProvider, uBaseURL, uRegion, uKey string
	uManualKey                         string
	upstreamAdvanced                   bool // 高级选项折叠（默认收起）

	// 一键初始化摘要（bootstrap 响应）
	bootstrapSummary string
}

var cosPlatformLlmSt *cosPlatformLlmState

func cosPlatformLlmGetState() *cosPlatformLlmState {
	if cosPlatformLlmSt == nil {
		cosPlatformLlmSt = &cosPlatformLlmState{tab: "overview"}
	}
	return cosPlatformLlmSt
}

// ---- 纯函数 ----

func cosPlatformLlmAliasOptions() []string {
	return []string{"chat-fast", "chat-smart", "chat-private"}
}

func cosPlatformLlmBoolLabel(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

// cosPlatformLlmCostField 成本价表单回填：未填（0）回空串，避免预填 0 误导。
func cosPlatformLlmCostField(v int64) string {
	if v <= 0 {
		return ""
	}
	return strconv.FormatInt(v, 10)
}

func cosPlatformLlmStatusLabel(st string) string {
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

// cosPlatformLlmParseCandidates "provider/model_id, provider/model_id" → 有序候选列表。
func cosPlatformLlmParseCandidates(s string) ([]string, error) {
	out := []string{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == '\n' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		out = append(out, part)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少填一个候选模型（provider/model_id）")
	}
	return out, nil
}

func cosPlatformLlmValidateModel(st *cosPlatformLlmState, creating bool) (map[string]any, error) {
	provider := strings.TrimSpace(st.mProvider)
	modelID := strings.TrimSpace(st.mModelID)
	alias := strings.TrimSpace(st.mAlias)
	if provider == "" || modelID == "" {
		return nil, fmt.Errorf("供应商与模型 ID 必填")
	}
	body := map[string]any{
		"provider": provider,
		"model_id": modelID,
	}
	if alias != "" {
		body["alias"] = alias
	}
	if v := strings.TrimSpace(st.mCostInput); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("输入成本需为非负整数（分/百万 token）")
		}
		body["cost_input_cents_per_1m"] = n
	}
	if v := strings.TrimSpace(st.mCostOutput); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("输出成本需为非负整数（分/百万 token）")
		}
		body["cost_output_cents_per_1m"] = n
	}
	if v := strings.TrimSpace(st.mCostCacheRead); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("缓存读取成本需为非负整数（分/百万 token）")
		}
		body["cost_cache_read_cents_per_1m"] = n
	}
	if v := strings.TrimSpace(st.mCostCacheWrite); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("缓存写入成本需为非负整数（分/百万 token）")
		}
		body["cost_cache_write_cents_per_1m"] = n
	}
	if v := strings.TrimSpace(st.mContextWindow); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("上下文窗口需为非负整数")
		}
		body["context_window"] = n
	}
	if st.mStatus != "" {
		body["status"] = st.mStatus
	}
	return body, nil
}

func cosPlatformLlmValidateRoute(st *cosPlatformLlmState, creating bool) (map[string]any, error) {
	alias := strings.TrimSpace(st.rAlias)
	if alias == "" {
		return nil, fmt.Errorf("别名必填")
	}
	cands, err := cosPlatformLlmParseCandidates(st.rCandidates)
	if err != nil {
		return nil, err
	}
	body := map[string]any{
		"alias":      alias,
		"candidates": cands,
	}
	if p := strings.TrimSpace(st.rPurpose); p != "" {
		body["purpose"] = p
	}
	if v := strings.TrimSpace(st.rFailoverMax); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("最大故障切换次数需为非负整数")
		}
		body["failover_max"] = n
	}
	return body, nil
}

func cosPlatformLlmValidateUpstream(st *cosPlatformLlmState, creating bool) (map[string]any, error) {
	provider := strings.TrimSpace(st.uProvider)
	if provider == "" {
		return nil, fmt.Errorf("供应商必填")
	}
	key := strings.TrimSpace(st.uManualKey)
	if creating && key == "" {
		return nil, fmt.Errorf("密钥必填")
	}
	body := map[string]any{"provider": provider}
	if base := strings.TrimSpace(st.uBaseURL); base != "" {
		body["base_url"] = base
	}
	if region := strings.TrimSpace(st.uRegion); region != "" {
		body["region"] = region
	}
	if key != "" {
		body["api_key"] = key
	}
	return body, nil
}

// cosPlatformLlmValidateBootstrap 一键初始化：provider 固定 deepseek，只需 api_key，
// base_url 为高级可选项；绝不自动填成本价。
func cosPlatformLlmValidateBootstrap(st *cosPlatformLlmState) (map[string]any, error) {
	key := strings.TrimSpace(st.uKey)
	if key == "" {
		return nil, fmt.Errorf("请填写 DeepSeek API Key")
	}
	body := map[string]any{
		"provider": "deepseek",
		"api_key":  key,
	}
	if base := strings.TrimSpace(st.uBaseURL); base != "" {
		body["base_url"] = base
	}
	return body, nil
}

// cosPlatformLlmModelCostFilled 成本价是否已人工填写（四字段任一 > 0 视为已填）。
func cosPlatformLlmModelCostFilled(m cosPlatformLlmModel) bool {
	return m.CostInputCentsPer1m > 0 || m.CostOutputCentsPer1m > 0 ||
		m.CostCacheReadCentsPer1m > 0 || m.CostCacheWriteCentsPer1m > 0
}

// cosPlatformLlmBootstrapSummaryText 一键初始化响应摘要（中文，不露密钥）。
func cosPlatformLlmBootstrapSummaryText(resp *cosPlatformLlmBootstrapResp) string {
	if resp == nil {
		return ""
	}
	parts := make([]string, 0, 4)
	if resp.Upstream.Configured || strings.TrimSpace(resp.Upstream.Provider) != "" {
		p := strings.TrimSpace(resp.Upstream.Provider)
		if p == "" {
			p = "deepseek"
		}
		parts = append(parts, "上游密钥（"+p+"）已配置")
	}
	if n := len(resp.Created.Models) + len(resp.Created.Routes); n > 0 {
		parts = append(parts, fmt.Sprintf("新建 %d 项", n))
	}
	if n := len(resp.Updated.Models) + len(resp.Updated.Routes); n > 0 {
		parts = append(parts, fmt.Sprintf("更新 %d 项", n))
	}
	if n := len(resp.SkippedExisting.Models) + len(resp.SkippedExisting.Routes); n > 0 {
		parts = append(parts, fmt.Sprintf("跳过已存在 %d 项", n))
	}
	if resp.CostUnset {
		parts = append(parts, "成本价未自动填写，待人工填写")
	}
	return strings.Join(parts, "，")
}

// ---- 拉取/刷新 ----

func (a *App) cosPlatformLlmLoadTab(s *cosPanel, tab string) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformLlmGetState()
	switch tab {
	case "overview":
		if st.ovLoaded || st.ovLoading {
			return
		}
		st.ovLoading = true
		go func() {
			ov, err := s.client.cosPlatformLlmOverview()
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.ovLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				st.ovLoading = false
				st.ovLoaded = true
				if err != nil {
					st.ovErr = "网关概览拉取失败：" + err.Error()
					return
				}
				st.ovErr = ""
				st.overview = ov
			})
		}()
	case "models":
		if st.modelsLoaded || st.modelsLoading {
			return
		}
		st.modelsLoading = true
		go func() {
			list, err := s.client.cosPlatformLlmModels()
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.modelsLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				st.modelsLoading = false
				st.modelsLoaded = true
				if err != nil {
					st.modelsErr = "模型目录拉取失败：" + err.Error()
					return
				}
				st.modelsErr = ""
				st.models = list
			})
		}()
	case "routes":
		if st.routesLoaded || st.routesLoading {
			return
		}
		st.routesLoading = true
		go func() {
			list, err := s.client.cosPlatformLlmRoutes()
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.routesLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				st.routesLoading = false
				st.routesLoaded = true
				if err != nil {
					st.routesErr = "路由拉取失败：" + err.Error()
					return
				}
				st.routesErr = ""
				st.routes = list
			})
		}()
	case "upstream":
		if st.upstreamLoaded || st.upstreamLoading {
			return
		}
		st.upstreamLoading = true
		go func() {
			list, err := s.client.cosPlatformLlmUpstreamKeys()
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.upstreamLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				st.upstreamLoading = false
				st.upstreamLoaded = true
				if err != nil {
					st.upstreamErr = "上游密钥拉取失败：" + err.Error()
					return
				}
				st.upstreamErr = ""
				st.upstream = list
			})
		}()
	case "tenants":
		if st.tenantsLoaded || st.tenantsLoading {
			return
		}
		st.tenantsLoading = true
		go func() {
			list, err := s.client.cosPlatformLlmTenants()
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.tenantsLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				st.tenantsLoading = false
				st.tenantsLoaded = true
				if err != nil {
					st.tenantsErr = "租户概览拉取失败：" + err.Error()
					return
				}
				st.tenantsErr = ""
				st.tenants = list
			})
		}()
	}
}

func (a *App) cosPlatformLlmEnsure(s *cosPanel) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	a.cosPlatformLlmLoadTab(s, cosPlatformLlmGetState().tab)
}

func (a *App) cosPlatformLlmRefresh(s *cosPanel) {
	st := cosPlatformLlmGetState()
	st.confirm, st.actErr, st.note = "", "", ""
	switch st.tab {
	case "overview":
		st.ovLoaded, st.ovLoading = false, false
	case "models":
		st.modelsLoaded, st.modelsLoading = false, false
	case "routes":
		st.routesLoaded, st.routesLoading = false, false
	case "upstream":
		st.upstreamLoaded, st.upstreamLoading = false, false
	case "tenants":
		st.tenantsLoaded, st.tenantsLoading = false, false
		if strings.TrimSpace(st.detailTenantID) != "" {
			cosPlatformLlmDetailResetLoads(st)
			st.detailBillingErr, st.detailNote = "", ""
		}
	}
	a.cosPlatformLlmLoadTab(s, st.tab)
}

func (a *App) cosPlatformLlmRun(s *cosPanel, key string, action string, successNote string, fn func() error) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformLlmGetState()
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
			if successNote != "" {
				st.note = successNote
			} else {
				st.note = action + " 成功（写审计）"
			}
			switch st.tab {
			case "models":
				st.modelsLoaded, st.modelsLoading = false, false
				a.cosPlatformLlmLoadTab(s, "models")
			case "routes":
				st.routesLoaded, st.routesLoading = false, false
				a.cosPlatformLlmLoadTab(s, "routes")
			case "upstream":
				st.upstreamLoaded, st.upstreamLoading = false, false
				a.cosPlatformLlmLoadTab(s, "upstream")
			}
		})
	}()
}

func (a *App) cosPlatformLlmSaveModel(s *cosPanel) {
	st := cosPlatformLlmGetState()
	creating := st.mEditing == ""
	body, err := cosPlatformLlmValidateModel(st, creating)
	if err != nil {
		st.actErr, st.note, st.confirm = "保存模型失败："+err.Error(), "", ""
		return
	}
	method, id := "POST", ""
	action := "新增模型"
	if !creating {
		method, id, action = "PATCH", st.mEditing, "更新模型"
	}
	successNote := action + " 成功（写审计）"
	if cosPlatformLlmValidateHasCost(body) {
		successNote = "模型已保存，成本已生效（写审计）"
	}
	a.cosPlatformLlmRun(s, "model:"+st.mEditing, action, successNote, func() error {
		return s.client.cosPlatformLlmSaveModel(method, id, body)
	})
}

// cosPlatformLlmValidateHasCost 表单 body 是否带成本价字段（用于「已生效」提示）。
func cosPlatformLlmValidateHasCost(body map[string]any) bool {
	for _, k := range []string{"cost_input_cents_per_1m", "cost_output_cents_per_1m",
		"cost_cache_read_cents_per_1m", "cost_cache_write_cents_per_1m"} {
		if v, ok := body[k]; ok {
			if n, ok := v.(int64); ok && n >= 0 {
				return true
			}
		}
	}
	return false
}

func (a *App) cosPlatformLlmSaveRoute(s *cosPanel) {
	st := cosPlatformLlmGetState()
	creating := st.rEditing == ""
	body, err := cosPlatformLlmValidateRoute(st, creating)
	if err != nil {
		st.actErr, st.note, st.confirm = "保存路由失败："+err.Error(), "", ""
		return
	}
	method, id := "POST", ""
	action := "新增路由"
	if !creating {
		method, id, action = "PATCH", st.rEditing, "更新路由"
	}
	a.cosPlatformLlmRun(s, "route:"+st.rEditing, action, "", func() error {
		return s.client.cosPlatformLlmSaveRoute(method, id, body)
	})
}

func (a *App) cosPlatformLlmSaveUpstream(s *cosPanel) {
	st := cosPlatformLlmGetState()
	body, err := cosPlatformLlmValidateUpstream(st, true)
	if err != nil {
		st.actErr, st.note, st.confirm = "新增上游密钥失败："+err.Error(), "", ""
		return
	}
	a.cosPlatformLlmRun(s, "upstream-new", "新增上游密钥", "", func() error {
		return s.client.cosPlatformLlmCreateUpstream(body)
	})
	st.uManualKey = "" // 明文只在提交前短暂存在，提交后立刻清空（不打印/不存日志）
}

func (a *App) cosPlatformLlmSaveBootstrap(s *cosPanel) {
	st := cosPlatformLlmGetState()
	body, err := cosPlatformLlmValidateBootstrap(st)
	if err != nil {
		st.actErr, st.note, st.confirm = "自动初始化失败："+err.Error(), "", ""
		return
	}
	a.cosPlatformLlmRun(s, "bootstrap", "自动初始化", "已自动配置：上游密钥、2 个模型、2 条路由（chat-fast/chat-smart）", func() error {
		resp, err := s.client.cosPlatformLlmBootstrap(body)
		if err != nil {
			return err
		}
		a.cosMutateState(s, func() {
			st.bootstrapSummary = cosPlatformLlmBootstrapSummaryText(resp)
			// 刷新概览/模型/路由（上游 tab 由 cosPlatformLlmRun 回调按 tab 刷新）
			st.ovLoaded, st.ovLoading = false, false
			st.modelsLoaded, st.modelsLoading = false, false
			st.routesLoaded, st.routesLoading = false, false
		})
		a.cosPlatformLlmLoadTab(s, "overview")
		a.cosPlatformLlmLoadTab(s, "models")
		a.cosPlatformLlmLoadTab(s, "routes")
		return nil
	})
	st.uKey = "" // 明文只在提交前短暂存在，提交后立刻清空
}

func (a *App) cosPlatformLlmPatchUpstream(s *cosPanel, k cosPlatformLlmUpstreamKey, enable bool) {
	status := "disabled"
	action := "停用上游密钥"
	if enable {
		status = "active"
		action = "启用上游密钥"
	}
	id := k.ID
	a.cosPlatformLlmRun(s, "upstream-patch:"+id, action, "", func() error {
		return s.client.cosPlatformLlmPatchUpstream(id, map[string]any{"status": status})
	})
}

// ---- 视图 ----

func (a *App) cosPlatformLlmTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil || !s.client.platform {
		ui.Text(c, "无权限：LLM 网关平台管理仅平台管理员可用。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		return
	}
	st := cosPlatformLlmGetState()
	a.cosPlatformLlmEnsure(s)
	if st.tab == "" {
		st.tab = "overview"
	}
	// 首次配置：网关尚未启用且没有任何上游密钥时，默认落到「上游密钥」（加第一把密钥是唯一主 CTA）。
	if !st.tabPicked && st.tab == "overview" && st.ovLoaded && st.overview != nil &&
		!st.overview.GatewayEnabled && st.overview.UpstreamKeys.Total == 0 {
		st.tab = "upstream"
	}
	ui.Text(c, "LLM 网关（仅平台管理员）· 成本价仅平台可见 · 写操作二次确认并写审计 · 详解见顶部「查看使用指南」").
		FontSize(cosTextMeta).TextColor(p.MutedForeground).Wrap()
	ui.Column(c).FillWidth().Shrink(0).Margin(4, 0, 4, 6).Children(func() {
		cosOrcaSegTabs(c, s, p, "pllm", []cosIATab{
			{"overview", "概览"}, {"models", "模型目录"}, {"routes", "路由别名"}, {"upstream", "上游密钥"}, {"tenants", "租户概览"},
		}, st.tab, func(id string) {
			st.tabPicked = true
			if st.tab != id {
				st.detailTenantID, st.detailTenantName = "", ""
				cosPlatformLlmDetailReset(st)
			}
			st.tab = id
			st.confirm, st.actErr, st.note = "", "", ""
		})
	})
	if st.actErr != "" {
		cosHumanErrorBlock(c, p, "pllm-act-err", st.actErr)
	}
	if st.note != "" && st.actErr == "" {
		ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
	}
	switch st.tab {
	case "models":
		a.cosPlatformLlmModelsTab(c, s, p, st)
	case "routes":
		a.cosPlatformLlmRoutesTab(c, s, p, st)
	case "upstream":
		a.cosPlatformLlmUpstreamTab(c, s, p, st)
	case "tenants":
		a.cosPlatformLlmTenantsTab(c, s, p, st)
	default:
		a.cosPlatformLlmOverviewTab(c, s, p, st)
	}
}

func (a *App) cosPlatformLlmOverviewTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState) {
	if st.ovErr != "" {
		cosErrLine(c, p, st.ovErr)
	}
	if st.ovLoading && !st.ovLoaded {
		cosLoadingLine(c, p)
		return
	}
	if st.overview == nil {
		if st.ovLoaded {
			cosEmptyLine(c, p, "暂无网关概览；首次配置可对照「使用指南」第④章与顶部「查看使用指南」入口。")
		}
		return
	}
	ov := st.overview
	if !ov.GatewayEnabled {
		ui.Text(c, "LLM 网关未启用：模型调用仍走旧路径（直连供应商）。本页仅展示配置。").
			FontSize(cosTextMeta).TextColor(cvIndAmber(p)).Margin(4, 0, 4, 0).Wrap()
	}
	gatewayValue := "已启用"
	if !ov.GatewayEnabled {
		gatewayValue = "未启用"
	}
	// 没有任何租户开通钱包时不要画 ¥0.00（没数据不等于 0 元）。
	walletValue, walletDelta := "暂无钱包", "0 个租户开通钱包"
	if ov.Tenants.WithWallet > 0 {
		walletValue = cosMoneyCentsText(ov.Tenants.BalanceCentsTotal)
		walletDelta = "预留 " + cosMoneyCentsText(ov.Tenants.ReservedCentsTotal)
	}
	a.cosMetricStrip(c, p, []cosMetric{
		{Label: "网关状态", Value: gatewayValue, Delta: "只读概览"},
		{Label: "上游密钥", Value: fmt.Sprintf("%d / %d", ov.UpstreamKeys.Active, ov.UpstreamKeys.Total), Delta: fmt.Sprintf("启用 %d · 停用 %d", ov.UpstreamKeys.Active, ov.UpstreamKeys.Disabled)},
		{Label: "模型", Value: fmt.Sprintf("%d / %d", ov.Models.Active, ov.Models.Total), Delta: "已启用 / 全部"},
		{Label: "路由别名", Value: itoa(ov.Routes.Total), Delta: strings.Join(ov.Routes.Aliases, "、")},
		{Label: "租户", Value: itoa(ov.Tenants.Total), Delta: fmt.Sprintf("有钱包 %d · 计费开启 %d", ov.Tenants.WithWallet, ov.Tenants.BillingEnabled)},
		{Label: "钱包余额合计", Value: walletValue, Delta: walletDelta},
	})
	ui.Column(c.Key(s.key("pllm-overview"))).FillWidth().Padding(10, 12).Margin(4, 12, 8, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Text(c, "配置明细（只读）").FontSize(cosTextMeta).FontWeight(600).TextColor(p.Foreground).Wrap()
		rows := []struct{ k, v string }{
			{"供应商", cosPlatformOrDefault(strings.Join(ov.Models.Providers, "、"), "未配置")},
			{"路由别名", cosPlatformOrDefault(strings.Join(ov.Routes.Aliases, "、"), "未配置")},
			{"虚拟密钥", fmt.Sprintf("共 %d 个 · 启用 %d", ov.Tenants.VirtualKeysTotal, ov.Tenants.ActiveVirtualKeys)},
			{"待对账租约", itoa(ov.Tenants.PendingReconciliationLeases)},
		}
		for i, r := range rows {
			top := float32(8)
			if i == 0 {
				top = 6
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(top, 0, 0, 0).Children(func() {
				ui.Text(c, r.k).FontSize(cosTextMeta).TextColor(p.MutedForeground).Shrink(0).Width(96)
				ui.Text(c, r.v).FontSize(cosTextMeta).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			})
		}
	})
	cosHumanTechFold(c, p, "pllm-overview-raw", cosHumanJSON(st.overview))
}

func (a *App) cosPlatformLlmModelsTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState) {
	if st.modelsErr != "" {
		cosErrLine(c, p, st.modelsErr)
	}
	creating := st.mEditing == ""
	title := "新增模型"
	if !creating {
		title = "编辑模型"
	}
	ui.Column(c.Key(s.key("pllm-model-form"))).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, title+"（成本价仅平台可见，写操作二次确认并写审计）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("pllm-m-provider")), &st.mProvider).Shrink(0).Width(110).Placeholder("供应商（必填）")
			ui.TextInput(c.Key(s.key("pllm-m-modelid")), &st.mModelID).Shrink(0).Width(150).Placeholder("模型 ID（必填）")
			ui.TextInput(c.Key(s.key("pllm-m-alias")), &st.mAlias).Shrink(0).Width(110).Placeholder("别名（可空）")
			ui.TextInput(c.Key(s.key("pllm-m-ctx")), &st.mContextWindow).Shrink(0).Width(100).Placeholder("上下文窗口")
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.Text(c, "成本（分/百万 token，需人工填写，系统不自动填价）").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("pllm-m-costin")), &st.mCostInput).Shrink(0).Width(110).Placeholder("输入成本")
			ui.TextInput(c.Key(s.key("pllm-m-costout")), &st.mCostOutput).Shrink(0).Width(110).Placeholder("输出成本")
			ui.TextInput(c.Key(s.key("pllm-m-costcr")), &st.mCostCacheRead).Shrink(0).Width(120).Placeholder("缓存读取成本")
			ui.TextInput(c.Key(s.key("pllm-m-costcw")), &st.mCostCacheWrite).Shrink(0).Width(120).Placeholder("缓存写入成本")
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			stLabel := "状态：启用"
			if st.mStatus == "disabled" {
				stLabel = "状态：停用"
			}
			ui.PopoverMenuButton(c, stLabel, func(m *ui.Menu) {
				if m.Item("启用").Checked(st.mStatus == "active").Chosen() {
					st.mStatus = "active"
					st.confirm = ""
				}
				if m.Item("停用").Checked(st.mStatus == "disabled").Chosen() {
					st.mStatus = "disabled"
					st.confirm = ""
				}
			})
			if !creating {
				if mgBtn(c.Key(s.key("pllm-m-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消编辑"}).Shrink(0).Clicked() {
					st.mEditing, st.confirm = "", ""
					st.mProvider, st.mModelID, st.mAlias, st.mStatus = "", "", "", ""
					st.mCostInput, st.mCostOutput, st.mContextWindow = "", "", ""
					st.mCostCacheRead, st.mCostCacheWrite = "", ""
				}
			}
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			switch {
			case st.busy == "model:"+st.mEditing:
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			case st.confirm == "model:"+st.mEditing:
				ui.Text(c, "确认"+title+"？成本价将写入平台模型目录（写审计）。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				if mgBtn(c.Key(s.key("pllm-m-confirm-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
					st.confirm = ""
				}
				if mgBtn(c.Key(s.key("pllm-m-confirm-ok")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认保存"}).Shrink(0).Clicked() {
					a.cosPlatformLlmSaveModel(s)
				}
			default:
				if mgBtn(c.Key(s.key("pllm-m-save")), p, btnOpt{V: btnPrimary, Sm: true, Label: title}).Shrink(0).Clicked() {
					if _, err := cosPlatformLlmValidateModel(st, creating); err != nil {
						st.actErr, st.note, st.confirm = "保存模型失败："+err.Error(), "", ""
						return
					}
					st.confirm, st.actErr, st.note = "model:"+st.mEditing, "", ""
				}
			}
		})
	})
	if st.modelsLoading && !st.modelsLoaded {
		cosLoadingLine(c, p)
		return
	}
	if len(st.models) > 0 {
		cosLlmTableShell(c, s, p, "pllm-models-table", "现有模型", fmt.Sprintf("%d 个", len(st.models)), func() {
			cosUsageTableHead(c, p, func() {
				cosUsageTableH(c, p, "模型").Grow(1).MinWidth(0)
				cosUsageTableH(c, p, "供应商").Shrink(0).Width(72)
				cosUsageTableH(c, p, "上下文").Shrink(0).Width(72).TextAlign(ui.End)
				cosUsageTableH(c, p, "成本（分/百万 token）").Grow(1).MinWidth(0)
				cosUsageTableH(c, p, "版本").Shrink(0).Width(48).TextAlign(ui.End)
				cosUsageTableH(c, p, "状态").Shrink(0).Width(56)
				cosUsageTableH(c, p, "操作").Shrink(0).Width(52).TextAlign(ui.End)
			})
			for i, m := range st.models {
				m := m
				cosLlmTableRow(c, p, i == len(st.models)-1, func() {
					line := strings.TrimSpace(m.Alias)
					if line == "" {
						line = m.ModelID
					}
					if line == "" {
						line = "未命名模型"
					}
					sub := ""
					if strings.TrimSpace(m.Alias) != "" && strings.TrimSpace(m.ModelID) != "" {
						sub = "模型 " + m.ModelID
					}
					cosLlmModelCell(c, p, line, sub)
					ui.Text(c, cosLlmEmptyOrDash(m.Provider)).FontSize(textSm).TextColor(p.Foreground).
						Shrink(0).Width(72).MaxLines(1).Ellipsis("…")
					ctxText := "—"
					if m.ContextWindow > 0 {
						ctxText = cosLlmGatewayCountText(m.ContextWindow)
					}
					ui.Text(c, ctxText).FontSize(textSm).TextColor(p.Foreground).
						Shrink(0).Width(72).TextAlign(ui.End).MaxLines(1)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						if cosPlatformLlmModelCostFilled(m) {
							money := func(v int64) string { return cosMoneyCentsText(int(v)) }
							ui.Text(c, fmt.Sprintf("输入 %s · 输出 %s", money(m.CostInputCentsPer1m), money(m.CostOutputCentsPer1m))).
								FontSize(textSm).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
							ui.Text(c, fmt.Sprintf("缓存读 %s · 缓存写 %s", money(m.CostCacheReadCentsPer1m), money(m.CostCacheWriteCentsPer1m))).
								FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
						} else {
							ui.Text(c, "未填（请人工填写）").FontSize(textSm).TextColor(cvIndAmber(p)).MaxLines(1)
						}
					})
					rev := "—"
					if m.Revision > 0 {
						rev = "r" + strconv.Itoa(m.Revision)
					}
					ui.Text(c, rev).FontSize(textSm).TextColor(p.MutedForeground).
						Shrink(0).Width(48).TextAlign(ui.End).MaxLines(1)
					ui.Row(c).Shrink(0).Width(56).AlignItems(ui.Center).Children(func() {
						tone := "default"
						if strings.EqualFold(strings.TrimSpace(m.Status), "active") {
							tone = "green"
						}
						cosOrcaPill(c, p, cosPlatformLlmStatusLabel(m.Status), tone)
					})
					ui.Row(c).Shrink(0).Width(52).Justify(ui.End).AlignItems(ui.Center).Children(func() {
						if mgBtn(c.Key(s.key("pllm-model-edit-"+m.ID)), p, btnOpt{V: btnOutline, Sm: true, Label: "编辑"}).Shrink(0).Clicked() {
							st.mEditing = m.ID
							st.mProvider, st.mModelID, st.mAlias, st.mStatus = m.Provider, m.ModelID, m.Alias, m.Status
							st.mCostInput = cosPlatformLlmCostField(m.CostInputCentsPer1m)
							st.mCostOutput = cosPlatformLlmCostField(m.CostOutputCentsPer1m)
							st.mCostCacheRead = cosPlatformLlmCostField(m.CostCacheReadCentsPer1m)
							st.mCostCacheWrite = cosPlatformLlmCostField(m.CostCacheWriteCentsPer1m)
							st.mContextWindow = strconv.Itoa(m.ContextWindow)
							st.confirm, st.actErr, st.note = "", "", ""
						}
					})
				})
			}
		})
	} else if st.modelsLoaded {
		cosEmptyLine(c, p, "暂无模型。")
	}
	if len(st.models) > 0 {
		cosHumanTechFold(c, p, "pllm-models", cosHumanJSON(st.models))
	}
}

func (a *App) cosPlatformLlmRoutesTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState) {
	if st.routesErr != "" {
		cosErrLine(c, p, st.routesErr)
	}
	creating := st.rEditing == ""
	title := "新增路由"
	if !creating {
		title = "编辑路由"
	}
	ui.Column(c.Key(s.key("pllm-route-form"))).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, title+"（候选按顺序为主备，格式 provider/model_id；写操作二次确认并写审计）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.PopoverMenuButton(c, "别名："+cosPlatformLlmAliasOr(st.rAlias), func(m *ui.Menu) {
				for _, a := range cosPlatformLlmAliasOptions() {
					if m.Item(a).Checked(st.rAlias == a).Chosen() {
						st.rAlias = a
						st.confirm = ""
					}
				}
			})
			ui.TextInput(c.Key(s.key("pllm-r-purpose")), &st.rPurpose).Shrink(0).Width(120).Placeholder("用途（可空）")
			ui.TextInput(c.Key(s.key("pllm-r-cands")), &st.rCandidates).Grow(1).MinWidth(0).Placeholder("候选（provider/model_id，逗号分隔）")
			ui.TextInput(c.Key(s.key("pllm-r-failover")), &st.rFailoverMax).Shrink(0).Width(100).Placeholder("最大切换次数")
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			switch {
			case st.busy == "route:"+st.rEditing:
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			case st.confirm == "route:"+st.rEditing:
				ui.Text(c, "确认"+title+"？路由变更立即影响模型分流（写审计）。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				if mgBtn(c.Key(s.key("pllm-r-confirm-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
					st.confirm = ""
				}
				if mgBtn(c.Key(s.key("pllm-r-confirm-ok")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认保存"}).Shrink(0).Clicked() {
					a.cosPlatformLlmSaveRoute(s)
				}
			default:
				if mgBtn(c.Key(s.key("pllm-r-save")), p, btnOpt{V: btnPrimary, Sm: true, Label: title}).Shrink(0).Clicked() {
					if _, err := cosPlatformLlmValidateRoute(st, creating); err != nil {
						st.actErr, st.note, st.confirm = "保存路由失败："+err.Error(), "", ""
						return
					}
					st.confirm, st.actErr, st.note = "route:"+st.rEditing, "", ""
				}
				if !creating {
					if mgBtn(c.Key(s.key("pllm-r-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消编辑"}).Shrink(0).Clicked() {
						st.rEditing, st.confirm = "", ""
						st.rAlias, st.rPurpose, st.rCandidates, st.rFailoverMax = "", "", "", ""
					}
				}
			}
		})
	})
	if st.routesLoading && !st.routesLoaded {
		cosLoadingLine(c, p)
		return
	}
	if len(st.routes) > 0 {
		cosLlmTableShell(c, s, p, "pllm-routes-table", "现有路由", fmt.Sprintf("%d 条", len(st.routes)), func() {
			cosUsageTableHead(c, p, func() {
				cosUsageTableH(c, p, "别名").Shrink(0).Width(110)
				cosUsageTableH(c, p, "用途").Shrink(0).Width(84)
				cosUsageTableH(c, p, "候选（主备顺序）").Grow(1).MinWidth(0)
				cosUsageTableH(c, p, "最大切换").Shrink(0).Width(64).TextAlign(ui.End)
				cosUsageTableH(c, p, "版本").Shrink(0).Width(48).TextAlign(ui.End)
				cosUsageTableH(c, p, "操作").Shrink(0).Width(52).TextAlign(ui.End)
			})
			for i, r := range st.routes {
				r := r
				cosLlmTableRow(c, p, i == len(st.routes)-1, func() {
					ui.Text(c, cosLlmEmptyOrDash(r.Alias)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
						Shrink(0).Width(110).MaxLines(1).Ellipsis("…")
					ui.Text(c, cosLlmEmptyOrDash(r.Purpose)).FontSize(textSm).TextColor(p.Foreground).
						Shrink(0).Width(84).MaxLines(1).Ellipsis("…")
					cands := strings.Join(r.Candidates, " → ")
					ui.Text(c, cosLlmEmptyOrDash(cands)).FontSize(textSm).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					failover := "—"
					if r.FailoverMax > 0 {
						failover = strconv.Itoa(r.FailoverMax)
					}
					ui.Text(c, failover).FontSize(textSm).TextColor(p.MutedForeground).
						Shrink(0).Width(64).TextAlign(ui.End).MaxLines(1)
					rev := "—"
					if r.Revision > 0 {
						rev = "r" + strconv.Itoa(r.Revision)
					}
					ui.Text(c, rev).FontSize(textSm).TextColor(p.MutedForeground).
						Shrink(0).Width(48).TextAlign(ui.End).MaxLines(1)
					ui.Row(c).Shrink(0).Width(52).Justify(ui.End).AlignItems(ui.Center).Children(func() {
						if mgBtn(c.Key(s.key("pllm-route-edit-"+r.ID)), p, btnOpt{V: btnOutline, Sm: true, Label: "编辑"}).Shrink(0).Clicked() {
							st.rEditing = r.ID
							st.rAlias, st.rPurpose = r.Alias, r.Purpose
							st.rCandidates = strings.Join(r.Candidates, ", ")
							st.rFailoverMax = strconv.Itoa(r.FailoverMax)
							st.confirm, st.actErr, st.note = "", "", ""
						}
					})
				})
			}
		})
	} else if st.routesLoaded {
		cosEmptyLine(c, p, "暂无路由别名。")
	}
	if len(st.routes) > 0 {
		cosHumanTechFold(c, p, "pllm-routes", cosHumanJSON(st.routes))
	}
}

func (a *App) cosPlatformLlmUpstreamTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState) {
	if st.upstreamErr != "" {
		cosErrLine(c, p, st.upstreamErr)
	}
	// 极简表单：只填 DeepSeek API Key，保存并自动初始化。
	ui.Column(c.Key(s.key("pllm-upstream-form"))).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "DeepSeek 上游密钥（保存并自动初始化：上游密钥、2 个模型、2 条路由；成本价需随后人工填写）").
			FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.Text(c, "供应商：deepseek（自动）").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.TextInput(c.Key(s.key("pllm-u-key")), &st.uKey).Password().Grow(1).MinWidth(0).Placeholder("DeepSeek API Key（必填，不显示明文）")
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			switch {
			case st.busy == "bootstrap":
				ui.Text(c, "初始化中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			case st.confirm == "bootstrap":
				ui.Text(c, "确认自动初始化？将创建/更新上游密钥、2 个默认模型与 2 条路由（写审计），成本价需随后人工填写。").
					FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				if mgBtn(c.Key(s.key("pllm-b-confirm-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
					st.confirm = ""
				}
				if mgBtn(c.Key(s.key("pllm-b-confirm-ok")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认初始化"}).Shrink(0).Clicked() {
					a.cosPlatformLlmSaveBootstrap(s)
				}
			default:
				if mgBtn(c.Key(s.key("pllm-b-save")), p, btnOpt{V: btnPrimary, Sm: true, Label: "保存并自动初始化"}).Shrink(0).Clicked() {
					if _, err := cosPlatformLlmValidateBootstrap(st); err != nil {
						st.actErr, st.note, st.confirm = "自动初始化失败："+err.Error(), "", ""
						return
					}
					st.confirm, st.actErr, st.note = "bootstrap", "", ""
				}
			}
		})
		if st.bootstrapSummary != "" {
			ui.Text(c, "上次初始化："+st.bootstrapSummary).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
	})

	// 高级选项（默认收起）：base_url/区域 + 手动新增上游密钥。
	advLbl := "高级选项（base_url / 区域 / 手动新增上游密钥）"
	if st.upstreamAdvanced {
		advLbl = "收起高级选项"
	}
	if mgBtn(c.Key(s.key("pllm-upstream-advanced")), p, btnOpt{V: btnGhost, Sm: true, Label: advLbl}).Shrink(0).Clicked() {
		st.upstreamAdvanced = !st.upstreamAdvanced
	}
	if st.upstreamAdvanced {
		ui.Column(c.Key(s.key("pllm-upstream-advanced-form"))).FillWidth().Padding(9).Margin(4, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, "高级：base_url（自动初始化会带上）/ 区域 + 手动新增上游密钥（其他供应商或轮换）").
				FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("pllm-u-base")), &st.uBaseURL).Grow(1).MinWidth(0).Placeholder("base_url（可空，自动初始化会带上）")
				ui.TextInput(c.Key(s.key("pllm-u-region")), &st.uRegion).Shrink(0).Width(90).Placeholder("区域（可空）")
			})
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("pllm-u-provider")), &st.uProvider).Shrink(0).Width(110).Placeholder("供应商（手动新增）")
				ui.TextInput(c.Key(s.key("pllm-u-mkey")), &st.uManualKey).Password().Shrink(0).Width(180).Placeholder("api_key（手动新增，不显示）")
			})
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
				switch {
				case st.busy == "upstream-new":
					ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				case st.confirm == "upstream-new":
					ui.Text(c, "确认手动新增上游密钥？明文仅服务端加密保存，创建后不可再查看（写审计）。").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					if mgBtn(c.Key(s.key("pllm-u-confirm-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
						st.confirm = ""
					}
					if mgBtn(c.Key(s.key("pllm-u-confirm-ok")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认新增"}).Shrink(0).Clicked() {
						a.cosPlatformLlmSaveUpstream(s)
					}
				default:
					if mgBtn(c.Key(s.key("pllm-u-save")), p, btnOpt{V: btnPrimary, Sm: true, Label: "手动新增上游密钥"}).Shrink(0).Clicked() {
						if _, err := cosPlatformLlmValidateUpstream(st, true); err != nil {
							st.actErr, st.note, st.confirm = "新增上游密钥失败："+err.Error(), "", ""
							return
						}
						st.confirm, st.actErr, st.note = "upstream-new", "", ""
					}
				}
			})
		})
	}
	if st.upstreamLoading && !st.upstreamLoaded {
		cosLoadingLine(c, p)
		return
	}
	if len(st.upstream) > 0 {
		cosLlmTableShell(c, s, p, "pllm-upstream-table", "上游密钥", fmt.Sprintf("%d 个", len(st.upstream)), func() {
			cosUsageTableHead(c, p, func() {
				cosUsageTableH(c, p, "供应商").Shrink(0).Width(110)
				cosUsageTableH(c, p, "状态").Shrink(0).Width(160)
				cosUsageTableH(c, p, "地址 / 区域").Grow(1).MinWidth(0)
				cosUsageTableH(c, p, "更新时间").Shrink(0).Width(96).TextAlign(ui.End)
				cosUsageTableH(c, p, "操作").Shrink(0).Width(56).TextAlign(ui.End)
			})
			for i, k := range st.upstream {
				k := k
				enable := strings.EqualFold(strings.TrimSpace(k.Status), "active") || strings.TrimSpace(k.Status) == ""
				act := "upstream-patch:" + k.ID
				cosLlmTableRow(c, p, i == len(st.upstream)-1 && st.confirm != act, func() {
					ui.Text(c, cosLlmEmptyOrDash(k.Provider)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
						Shrink(0).Width(110).MaxLines(1).Ellipsis("…")
					ui.Row(c).Shrink(0).Width(160).AlignItems(ui.Center).Gap(4).Children(func() {
						tone := "default"
						if enable {
							tone = "green"
						}
						cosOrcaPill(c, p, cosPlatformLlmStatusLabel(k.Status), tone)
						if k.Configured {
							cosOrcaPill(c, p, "已配置", "green")
						} else {
							cosOrcaPill(c, p, "未配置", "default")
						}
					})
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						if strings.TrimSpace(k.BaseURL) != "" {
							ui.Text(c, "base_url "+k.BaseURL).FontSize(textXs).TextColor(p.Foreground).
								MaxLines(1).Ellipsis("…")
						} else if strings.TrimSpace(k.Region) == "" {
							ui.Text(c, "—").FontSize(textSm).TextColor(p.MutedForeground).MaxLines(1)
						}
						if strings.TrimSpace(k.Region) != "" {
							ui.Text(c, "区域 "+k.Region).FontSize(textXs).TextColor(p.MutedForeground).
								MaxLines(1).Ellipsis("…")
						}
					})
					updated := "—"
					if strings.TrimSpace(k.UpdatedAt) != "" {
						updated = cosalertsTime(k.UpdatedAt)
					}
					ui.Text(c, updated).FontSize(textXs).TextColor(p.MutedForeground).
						Shrink(0).Width(96).TextAlign(ui.End).MaxLines(1).Ellipsis("…")
					ui.Row(c).Shrink(0).Width(56).Justify(ui.End).AlignItems(ui.Center).Children(func() {
						if st.busy == act {
							ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
						} else if enable {
							if mgBtn(c.Key(s.key("pllm-u-dis-"+k.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "停用"}).Shrink(0).Clicked() {
								st.confirm, st.actErr, st.note = act, "", ""
							}
						} else {
							if mgBtn(c.Key(s.key("pllm-u-en-"+k.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "启用"}).Shrink(0).Clicked() {
								st.confirm, st.actErr, st.note = act, "", ""
							}
						}
					})
				})
				if st.confirm == act && st.busy != act {
					verb := "停用"
					if !enable {
						verb = "启用"
					}
					ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Padding(8, 12).
						Background(cvIndAmber(p).Alpha(0.06)).Children(func() {
						ui.Text(c, "确认"+verb+"上游密钥 "+k.ID+"（"+k.Provider+"）？（写审计）").
							FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
						if mgBtn(c.Key(s.key("pllm-u-cancel-"+k.ID)), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
							st.confirm = ""
						}
						if mgBtn(c.Key(s.key("pllm-u-ok-"+k.ID)), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认" + verb}).Shrink(0).Clicked() {
							a.cosPlatformLlmPatchUpstream(s, k, !enable)
						}
					})
				}
			}
		})
	} else if st.upstreamLoaded {
		cosEmptyLine(c, p, "暂无上游密钥。")
	}
	if len(st.upstream) > 0 {
		cosHumanTechFold(c, p, "pllm-upstream", cosHumanJSON(st.upstream))
	}
}

func (a *App) cosPlatformLlmTenantsTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState) {
	if strings.TrimSpace(st.detailTenantID) != "" {
		a.cosPlatformLlmTenantDetailView(c, s, p, st)
		return
	}
	if st.tenantsErr != "" {
		cosErrLine(c, p, st.tenantsErr)
	}
	ui.Text(c, "租户概览（只读）：钱包余额/信用/预留、虚拟密钥数、近 30 天用量、待对账租约；不展示任何密钥明文。").
		FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	if st.tenantsLoading && !st.tenantsLoaded {
		cosLoadingLine(c, p)
		return
	}
	if len(st.tenants) > 0 {
		cosLlmTableShell(c, s, p, "pllm-tenants-table", "租户列表", fmt.Sprintf("共 %d 个", len(st.tenants)), func() {
			cosUsageTableHead(c, p, func() {
				cosUsageTableH(c, p, "租户").Grow(1).MinWidth(0)
				cosUsageTableH(c, p, "钱包").Grow(1).MinWidth(0)
				cosUsageTableH(c, p, "密钥").Shrink(0).Width(84)
				cosUsageTableH(c, p, "近30天").Shrink(0).Width(120)
				cosUsageTableH(c, p, "操作").Shrink(0).Width(120).TextAlign(ui.End)
			})
			for i, tn := range st.tenants {
				tn := tn
				cosLlmTableRow(c, p, i == len(st.tenants)-1, func() {
					name := strings.TrimSpace(tn.Name)
					if name == "" {
						name = tn.ID
					}
					sub := ""
					if tn.ID != name {
						sub = tn.ID
					}
					cosLlmModelCell(c, p, name, sub)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						if tn.Wallet != nil {
							ui.Text(c, "余额 "+cosMoneyCentsText(tn.Wallet.BalanceCents)+" · 可用 "+cosMoneyCentsText(tn.Wallet.AvailableCents)+" · 预留 "+cosMoneyCentsText(tn.Wallet.ReservedCents)).
								FontSize(textXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
							if !tn.Wallet.BillingEnabled {
								ui.Text(c, cosLlmGatewayBillingNote()).FontSize(textXs).TextColor(cvIndAmber(p)).MaxLines(1).Ellipsis("…")
							} else {
								ui.Text(c, cosPlatformLlmBillingStatusText(true, tn.Wallet.BillingMode)).FontSize(textXs).TextColor(cosIndGreen(p)).MaxLines(1).Ellipsis("…")
							}
						} else {
							ui.Text(c, "尚未创建钱包。").FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
						}
					})
					ui.Column(c).Shrink(0).Width(84).Children(func() {
						ui.Text(c, fmt.Sprintf("%d 个", tn.VirtualKeys.Total)).FontSize(textSm).TextColor(p.Foreground).MaxLines(1)
						ui.Text(c, fmt.Sprintf("启用 %d", tn.VirtualKeys.Active)).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
					})
					ui.Column(c).Shrink(0).Width(120).Children(func() {
						ui.Text(c, "调用 "+cosLlmGatewayCountText(tn.Usage30d.Calls)).FontSize(textSm).TextColor(p.Foreground).MaxLines(1)
						ui.Text(c, "成本 "+cosMoneyCentsText(tn.Usage30d.ProviderCostCents)).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
						if tn.PendingReconciliationLeases > 0 {
							ui.Text(c, "待对账 "+strconv.Itoa(tn.PendingReconciliationLeases)).FontSize(textXs).TextColor(cvIndAmber(p)).MaxLines(1)
						}
					})
					ui.Row(c).Shrink(0).Width(120).Justify(ui.End).AlignItems(ui.Center).Children(func() {
						if mgBtn(c.Key(s.key("pllm-tenant-drill-"+tn.ID)), p, btnOpt{V: btnOutline, Sm: true, Label: "查看成本与账单"}).Shrink(0).Clicked() {
							st.detailTenantID, st.detailTenantName = tn.ID, tn.Name
							cosPlatformLlmDetailReset(st)
							st.confirm, st.actErr, st.note = "", "", ""
						}
					})
				})
			}
		})
	} else if st.tenantsLoaded {
		cosEmptyLine(c, p, "暂无租户。")
	}
	if len(st.tenants) > 0 {
		cosHumanTechFold(c, p, "pllm-tenants", cosHumanJSON(st.tenants))
	}
}

func cosPlatformLlmAliasOr(v string) string {
	if strings.TrimSpace(v) == "" {
		return "请选择"
	}
	return strings.TrimSpace(v)
}
