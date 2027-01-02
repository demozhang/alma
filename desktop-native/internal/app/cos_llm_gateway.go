package app

// 租户「LLM 网关」设置页（2026-12-31）：
//   虚拟密钥  GET/POST /v1/tenants/{t}/llm/keys、POST .../keys/{id}/revoke
//   钱包/用量  GET .../llm/wallet、POST .../llm/wallet/topup、GET .../llm/usage
//   账本/租约  GET .../llm/ledger、GET .../llm/leases
// 权限：owner/ops 写、viewer 只读；平台管理员经控制台 drill-in 只读（不显示任何写按钮、不写）。
// 红线：虚拟密钥明文只在签发响应出现一次（前端就地显示 + 复制 + 「关闭后不再显示」），
// 列表/后续只显示掩码；任何 key 明文不打印、不写日志。金额整数分，时间 UTC。
//
// 契约对齐 docs/plans/2026-12-30-Orvia-LLM-Gateway-三平面设计.md §8 与
// cos-wt/llm-gateway-p0 的 api.py（租户侧已存在）；平台侧契约见 cos_llm_gateway_platform.go。
// 成本口径（COS main df29faed / PR #163）：租户 usage/ledger 不返回 provider_cost_cents，
// 成本价仅平台管理员可见；租户只看 tokens / calls / platform_charge_cents。
// topup 只加余额+写流水，不改 billing_enabled / billing_mode（不静默开启收费）。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecLlmGateway = "llm-gateway"

// ---- 数据模型（租户 API，对齐 api.py 字段） ----

type cosLlmKey struct {
	ID               string   `json:"id"`
	TenantID         string   `json:"tenant_id"`
	ProjectID        string   `json:"project_id"`
	Name             string   `json:"name"`
	Key              string   `json:"key"` // 掩码（前 8 … 后 4）；列表永远不是明文
	Status           string   `json:"status"`
	AllowModels      []string `json:"allow_models"`
	RPMLimit         int      `json:"rpm_limit"`
	TPMLimit         int      `json:"tpm_limit"`
	ConcurrencyLimit int      `json:"concurrency_limit"`
	SpendCapCents    int      `json:"spend_cap_cents"`
	DataResidency    string   `json:"data_residency"`
	BillingMode      string   `json:"billing_mode"`
	CreatedAt        string   `json:"created_at"`
	RevokedAt        string   `json:"revoked_at"`
}

// cosLlmKeyCreated 签发响应：raw_key 明文只此一次；key 是带后 4 位的展示掩码。
type cosLlmKeyCreated struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	RawKey      string   `json:"raw_key"`
	Key         string   `json:"key"`
	Status      string   `json:"status"`
	AllowModels []string `json:"allow_models"`
}

// cosLlmDefaultKeyCreated 一键默认密钥响应：raw_key 只此一次，带默认参数与自动确保的钱包。
type cosLlmDefaultKeyCreated struct {
	ID               string        `json:"id"`
	TenantID         string        `json:"tenant_id"`
	Name             string        `json:"name"`
	RawKey           string        `json:"raw_key"`
	Key              string        `json:"key"`
	Status           string        `json:"status"`
	AllowModels      []string      `json:"allow_models"`
	RPMLimit         int           `json:"rpm_limit"`
	TPMLimit         int           `json:"tpm_limit"`
	ConcurrencyLimit int           `json:"concurrency_limit"`
	SpendCapCents    int           `json:"spend_cap_cents"`
	DataResidency    string        `json:"data_residency"`
	BillingMode      string        `json:"billing_mode"`
	Wallet           *cosLlmWallet `json:"wallet"`
}

// cosLlmDefaultKeyExistsErr 409 LLM_DEFAULT_KEY_EXISTS：已有同名 active 默认密钥，
// MaskedKey 为后端 extra.key 给的已有掩码（不回 raw_key）。
type cosLlmDefaultKeyExistsErr struct {
	MaskedKey string
}

func (e *cosLlmDefaultKeyExistsErr) Error() string {
	return "该租户已有默认密钥"
}

type cosLlmWallet struct {
	ID               string `json:"id"`
	TenantID         string `json:"tenant_id"`
	Kind             string `json:"kind"`
	BalanceCents     int    `json:"balance_cents"`
	CreditCents      int    `json:"credit_cents"`
	CreditLimitCents int    `json:"credit_limit_cents"`
	ReservedCents    int    `json:"reserved_cents"`
	AvailableCents   int    `json:"available_cents"`
	BillingEnabled   bool   `json:"billing_enabled"`
	BillingMode      string `json:"billing_mode"`
}

type cosLlmUsageTotals struct {
	Calls               int `json:"calls"`
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	PlatformChargeCents int `json:"platform_charge_cents"`
}

type cosLlmUsageBy struct {
	VirtualKeyID        string `json:"virtual_key_id"`
	Model               string `json:"model"`
	Provider            string `json:"provider"`
	Status              string `json:"status"`
	Calls               int    `json:"calls"`
	InputTokens         int    `json:"input_tokens"`
	OutputTokens        int    `json:"output_tokens"`
	PlatformChargeCents int    `json:"platform_charge_cents"`
}

type cosLlmUsageResp struct {
	Days   int               `json:"days"`
	Totals cosLlmUsageTotals `json:"totals"`
	By     []cosLlmUsageBy   `json:"by"`
	Wallet *cosLlmWallet     `json:"wallet"`
}

type cosLlmLedgerRow struct {
	AttemptID           string `json:"attempt_id"`
	VirtualKeyID        string `json:"virtual_key_id"`
	Alias               string `json:"alias"`
	Model               string `json:"model"`
	Provider            string `json:"provider"`
	Status              string `json:"status"`
	InputTokens         int    `json:"input_tokens"`
	OutputTokens        int    `json:"output_tokens"`
	PlatformChargeCents int    `json:"platform_charge_cents"`
	BillingEnabled      bool   `json:"billing_enabled"`
	LatencyMs           int    `json:"latency_ms"`
	CreatedAt           string `json:"created_at"`
}

type cosLlmLease struct {
	ID                string `json:"id"`
	AttemptID         string `json:"attempt_id"`
	Alias             string `json:"alias"`
	Model             string `json:"model"`
	Provider          string `json:"provider"`
	Status            string `json:"status"`
	ReservedCostCents int    `json:"reserved_cost_cents"`
	CreatedAt         string `json:"created_at"`
}

// ---- 客户端（租户前缀 /v1/tenants/{t}/llm；错误集中中文化） ----

// cosLlmGatewayErr 解析 RFC7807：code/title/detail 原样保留（含 HTTP 状态标记），
// detail 为 Pydantic 数组时合并 msg 并轻量映射，避免英文 code/detail 直接漏到主文案。
func cosLlmGatewayErr(status int, raw []byte) error {
	code, detail := cosLlmGatewayRFC7807(raw)
	if code != "" {
		if detail != "" {
			return cosErrf(status, "HTTP %d %s：%s", status, code, detail)
		}
		return cosErrf(status, "HTTP %d %s", status, code)
	}
	// 无 code 的中文 detail（如 422 Pydantic 映射后的中文）：不带 HTTP 前缀，让中文原样透出；
	// 状态码仍在 cosHTTPError 里，供重试/自愈判定，不丢。
	if detail != "" && cosHumanReadableChinese(detail) {
		return cosErrf(status, "%s", detail)
	}
	if detail != "" {
		return cosErrf(status, "HTTP %d：%s", status, detail)
	}
	body := strings.TrimSpace(string(raw))
	if r := []rune(body); len(r) > 200 {
		body = string(r[:200]) + "…"
	}
	if body == "" {
		return cosErrf(status, "HTTP %d", status)
	}
	return cosErrf(status, "HTTP %d：%s", status, body)
}

func cosLlmGatewayRFC7807(raw []byte) (code, detail string) {
	var e struct {
		Code   string          `json:"code"`
		Title  string          `json:"title"`
		Detail json.RawMessage `json:"detail"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return "", ""
	}
	code = strings.TrimSpace(e.Code)
	detail = cosLlmGatewayDetailText(e.Detail, strings.TrimSpace(e.Title))
	return code, detail
}

func cosLlmGatewayDetailText(d json.RawMessage, title string) string {
	if len(bytes.TrimSpace(d)) == 0 {
		return title
	}
	var s string
	if json.Unmarshal(d, &s) == nil {
		return strings.TrimSpace(s)
	}
	var arr []json.RawMessage
	if json.Unmarshal(d, &arr) != nil {
		return title
	}
	parts := make([]string, 0, len(arr))
	for _, it := range arr {
		var m map[string]any
		if json.Unmarshal(it, &m) != nil {
			continue
		}
		msg, _ := m["msg"].(string)
		if mm := cosLlmGatewayPydanticMsg(strings.TrimSpace(msg)); mm != "" {
			parts = append(parts, mm)
		}
	}
	if len(parts) == 0 {
		if strings.TrimSpace(title) != "" && cosHumanReadableChinese(strings.TrimSpace(title)) {
			return strings.TrimSpace(title)
		}
		return "填写内容有误，请检查后重试"
	}
	return strings.Join(parts, "；")
}

// cosLlmGatewayPydanticMsg 常见 Pydantic 校验 msg → 中文；未知回空（调用方回落 title）。
func cosLlmGatewayPydanticMsg(msg string) string {
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "greater than 0") || strings.Contains(low, "greater than or equal to 0"):
		return "金额/限额必须大于 0"
	case strings.Contains(low, "valid integer") || strings.Contains(low, "int"):
		return "请输入整数"
	case strings.Contains(low, "valid list"):
		return "请填写有效的列表"
	case strings.Contains(low, "valid string") || strings.Contains(low, "string"):
		return "请填写文本"
	case strings.Contains(low, "field required"):
		return "缺少必填字段"
	case strings.Contains(low, "at least"):
		return "内容长度不足"
	case strings.Contains(low, "at most"):
		return "内容长度超出限制"
	}
	return ""
}

// cosLlmGatewayCall 租户 LLM 网关通用请求（GET/POST；路径不含 /llm 前缀）。
// cosLlmGatewayDo 租户 LLM 网关通用请求，返回原始响应体与状态码（不解析错误）。
func (c *cosClient) cosLlmGatewayDo(tenant, method, path string, body any) ([]byte, int, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, 0, fmt.Errorf("未登录")
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+"/v1/tenants/"+url.PathEscape(tenant)+"/llm"+path, rd)
	if err != nil {
		return nil, 0, err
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
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return data, resp.StatusCode, nil
}

func (c *cosClient) cosLlmGatewayCall(tenant, method, path string, body any, out any) error {
	data, status, err := c.cosLlmGatewayDo(tenant, method, path, body)
	if err != nil {
		return err
	}
	if status >= 400 {
		return cosLlmGatewayErr(status, data)
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (c *cosClient) cosLlmGatewayKeys(tenant string) ([]cosLlmKey, error) {
	var r struct {
		Keys []cosLlmKey `json:"keys"`
	}
	if err := c.cosLlmGatewayCall(tenant, "GET", "/keys", nil, &r); err != nil {
		return nil, err
	}
	return r.Keys, nil
}

func (c *cosClient) cosLlmGatewayCreateKey(tenant string, body map[string]any) (*cosLlmKeyCreated, error) {
	var out cosLlmKeyCreated
	if err := c.cosLlmGatewayCall(tenant, "POST", "/keys", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosLlmGatewayCreateDefaultKey 一键生成默认密钥：自动确保钱包 + 默认虚拟 key。
func (c *cosClient) cosLlmGatewayCreateDefaultKey(tenant string, name string) (*cosLlmDefaultKeyCreated, error) {
	body := map[string]any{}
	if strings.TrimSpace(name) != "" {
		body["name"] = strings.TrimSpace(name)
	}
	data, status, err := c.cosLlmGatewayDo(tenant, "POST", "/keys/default", body)
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		if status == http.StatusConflict {
			if masked := cosLlmDefaultKeyExistsMask(data); masked != "" {
				return nil, &cosLlmDefaultKeyExistsErr{MaskedKey: masked}
			}
		}
		return nil, cosLlmGatewayErr(status, data)
	}
	var out cosLlmDefaultKeyCreated
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosLlmDefaultKeyExistsMask 从 409 LLM_DEFAULT_KEY_EXISTS 响应读已有掩码。
// 后端 ProblemError.to_dict() 把 extra 顶层展开
// （{"code":"LLM_DEFAULT_KEY_EXISTS","key":{..._key_view...},"wallet":{...}}），
// 其中 key.key 是掩码字符串（不回 raw_key）；也兼容 extra.key 与纯字符串掩码。
func cosLlmDefaultKeyExistsMask(raw []byte) string {
	var e struct {
		Code  string          `json:"code"`
		Key   json.RawMessage `json:"key"`
		Extra struct {
			Key json.RawMessage `json:"key"`
		} `json:"extra"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	if strings.ToUpper(strings.TrimSpace(e.Code)) != "LLM_DEFAULT_KEY_EXISTS" {
		return ""
	}
	if m := cosLlmMaskedKeyFromRaw(e.Key); m != "" {
		return m
	}
	return cosLlmMaskedKeyFromRaw(e.Extra.Key)
}

// cosLlmMaskedKeyFromRaw 取已有密钥掩码：真实响应是 _key_view 对象（读其中 key），
// 同时容忍纯字符串掩码。
func cosLlmMaskedKeyFromRaw(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return strings.TrimSpace(str)
	}
	var view struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(raw, &view) == nil {
		return strings.TrimSpace(view.Key)
	}
	return ""
}

func (c *cosClient) cosLlmGatewayRevokeKey(tenant, keyID string) error {
	keyID = strings.TrimSpace(keyID)
	if keyID == "" {
		return fmt.Errorf("缺少密钥 id")
	}
	return c.cosLlmGatewayCall(tenant, "POST", "/keys/"+url.PathEscape(keyID)+"/revoke", map[string]any{}, nil)
}

func (c *cosClient) cosLlmGatewayWallet(tenant string) (*cosLlmWallet, error) {
	var r struct {
		Wallet *cosLlmWallet `json:"wallet"`
	}
	if err := c.cosLlmGatewayCall(tenant, "GET", "/wallet", nil, &r); err != nil {
		return nil, err
	}
	return r.Wallet, nil
}

func (c *cosClient) cosLlmGatewayTopup(tenant string, amountCents int, reason string) (*cosLlmWallet, error) {
	var r struct {
		Wallet *cosLlmWallet `json:"wallet"`
	}
	if err := c.cosLlmGatewayCall(tenant, "POST", "/wallet/topup", map[string]any{
		"amount_cents": amountCents,
		"reason":       strings.TrimSpace(reason),
	}, &r); err != nil {
		return nil, err
	}
	return r.Wallet, nil
}

func (c *cosClient) cosLlmGatewayUsage(tenant string, days int) (*cosLlmUsageResp, error) {
	var out cosLlmUsageResp
	if err := c.cosLlmGatewayCall(tenant, "GET", fmt.Sprintf("/usage?days=%d", days), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosLlmGatewayLedger(tenant string, limit int) ([]cosLlmLedgerRow, error) {
	var r struct {
		Ledger []cosLlmLedgerRow `json:"ledger"`
	}
	if err := c.cosLlmGatewayCall(tenant, "GET", fmt.Sprintf("/ledger?limit=%d", limit), nil, &r); err != nil {
		return nil, err
	}
	return r.Ledger, nil
}

func (c *cosClient) cosLlmGatewayLeases(tenant string, limit int) ([]cosLlmLease, error) {
	var r struct {
		Leases []cosLlmLease `json:"leases"`
	}
	if err := c.cosLlmGatewayCall(tenant, "GET", fmt.Sprintf("/leases?limit=%d", limit), nil, &r); err != nil {
		return nil, err
	}
	return r.Leases, nil
}

// ---- 状态 ----

type cosLlmGatewayState struct {
	tenant string
	tab    string // keys | wallet | ledger | leases

	keysLoaded  bool
	keysLoading bool
	keysErr     string
	keys        []cosLlmKey

	walletLoaded  bool
	walletLoading bool
	walletErr     string
	wallet        *cosLlmWallet
	usage         *cosLlmUsageResp

	ledgerLoaded  bool
	ledgerLoading bool
	ledgerErr     string
	ledger        []cosLlmLedgerRow

	leasesLoaded  bool
	leasesLoading bool
	leasesErr     string
	leases        []cosLlmLease

	// 平台管理员控制台 drill-in 只读（2026-12-31 PR #166）：usage/ledger 走平台专用端点
	// （含 provider_cost_cents）；租户自己的页面不填这两个字段、不调平台端点。
	platformUsage  *cosPlatformLlmTenantCostUsage
	platformLedger []cosPlatformLlmCostLedgerRow

	// 签发密钥表单（高级自定义签发 + 一键默认密钥）
	newName        string
	newAllowModels string
	newSpendCap    string
	newRPM         string
	newTPM         string
	newConcurrency string
	newProjectID   string
	keysAdvanced   bool // 高级选项折叠（默认收起）
	// 明文只显示一次（签发成功后存这里；「关闭」清空，之后只能看到掩码）
	showRaw           string
	showRawName       string
	showDefault       bool   // 是否为「生成默认密钥」产出的默认 key（展示默认参数）
	defaultExistsMask string // 409 LLM_DEFAULT_KEY_EXISTS 时展示已有掩码（不弹错）
	copied            string
	copiedSeq         int

	// 钱包充值表单
	topupAmount string
	topupReason string

	// 写操作共用
	busy    string
	confirm string
	note    string
	actErr  string
}

var cosLlmGatewaySt *cosLlmGatewayState

func cosLlmGatewayGetState() *cosLlmGatewayState {
	if cosLlmGatewaySt == nil {
		cosLlmGatewaySt = &cosLlmGatewayState{tab: "keys"}
	}
	return cosLlmGatewaySt
}

// ---- 纯函数（校验/文案，测试靶） ----

func cosLlmGatewayCanWrite(s *cosPanel) bool {
	if s == nil || s.client == nil || s.client.platform {
		return false // 平台管理员经控制台 drill-in 只读
	}
	role := strings.ToLower(strings.TrimSpace(s.client.role))
	return role == "owner" || role == "ops"
}

// cosLlmGatewayPlatformRead 是否平台管理员控制台只读上下文（tenant 级 LLM 页）：
// 只读锁写；成本/用量/账本改调平台专用端点（可显示供应商成本）。
func cosLlmGatewayPlatformRead(s *cosPanel) bool {
	return s != nil && s.client != nil && s.client.platform
}

func cosLlmGatewayCountText(n int) string {
	neg := n < 0
	v := n
	if neg {
		v = -v
	}
	s := strconv.Itoa(v)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// cosLlmGatewayValidateKey 校验并组装自定义签发 body（名称/模型白名单/限额/并发/项目，均可选）。
func cosLlmGatewayValidateKey(name, allowModels, spendCap, rpm, tpm, concurrency, projectID string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 120 {
		return nil, fmt.Errorf("名称不超过 120 字")
	}
	models := cosAppCSV(allowModels) // 复用逗号/顿号分隔清洗
	body := map[string]any{"name": name}
	if len(models) > 0 {
		body["allow_models"] = models
	}
	if strings.TrimSpace(spendCap) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(spendCap))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("单键限额需为非负整数（分）")
		}
		if n > 0 {
			body["spend_cap_cents"] = n
		}
	}
	for _, f := range []struct{ key, val, label string }{
		{"rpm_limit", rpm, "每分钟请求数（RPM）"},
		{"tpm_limit", tpm, "每分钟 token 数（TPM）"},
		{"concurrency_limit", concurrency, "并发数"},
	} {
		if strings.TrimSpace(f.val) != "" {
			n, err := strconv.Atoi(strings.TrimSpace(f.val))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%s需为非负整数", f.label)
			}
			body[f.key] = n
		}
	}
	if p := strings.TrimSpace(projectID); p != "" {
		body["project_id"] = p
	}
	return body, nil
}

func cosLlmGatewayValidateTopup(amount string) (int, error) {
	amount = strings.TrimSpace(amount)
	if amount == "" {
		return 0, fmt.Errorf("充值金额必填")
	}
	n, err := strconv.Atoi(amount)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("充值金额需为正整数（分）")
	}
	return n, nil
}

func cosLlmKeyStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch strings.ToLower(s) {
	case "active", "enabled":
		return "启用"
	case "revoked", "disabled":
		return "已吊销"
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

func cosLlmBillingModeLabel(m string) string {
	s := strings.TrimSpace(m)
	switch strings.ToLower(s) {
	case "prepaid":
		return "预付费"
	case "postpaid":
		return "后付费"
	case "none", "":
		return "未计费"
	}
	if cosHumanHasHan(s) {
		return s
	}
	return s
}

// cosLlmGatewayBillingNote billing_enabled=false 时的统一文案（测试靶，对齐接口契约文档）。
func cosLlmGatewayBillingNote() string {
	return "仅记账，不向租户收费"
}

// cosLlmGatewayResetData 换租户/刷新前清空所有 tab 数据（不串租户）。
func cosLlmGatewayResetData(st *cosLlmGatewayState) {
	st.keysLoaded, st.keysLoading, st.keysErr, st.keys = false, false, "", nil
	st.walletLoaded, st.walletLoading, st.walletErr = false, false, ""
	st.wallet, st.usage = nil, nil
	st.ledgerLoaded, st.ledgerLoading, st.ledgerErr, st.ledger = false, false, "", nil
	st.leasesLoaded, st.leasesLoading, st.leasesErr, st.leases = false, false, "", nil
	st.platformUsage, st.platformLedger = nil, nil
	st.confirm, st.actErr, st.note, st.busy = "", "", "", ""
	st.showRaw, st.showRawName, st.showDefault = "", "", false
	st.defaultExistsMask = ""
	st.keysAdvanced = false
}

// ---- 拉取 ----

func (a *App) cosLlmGatewayLoadTab(s *cosPanel, tab, tenant string) {
	st := cosLlmGatewayGetState()
	switch tab {
	case "keys":
		if st.keysLoaded || st.keysLoading {
			return
		}
		st.keysLoading = true
		go func() {
			keys, err := s.client.cosLlmGatewayKeys(tenant)
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.keysLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				if st.tenant != tenant {
					return
				}
				st.keysLoading = false
				st.keysLoaded = true
				if err != nil {
					st.keysErr = "虚拟密钥列表拉取失败：" + err.Error()
					return
				}
				st.keysErr = ""
				st.keys = keys
			})
		}()
	case "wallet":
		if st.walletLoaded || st.walletLoading {
			return
		}
		st.walletLoading = true
		platformRead := cosLlmGatewayPlatformRead(s)
		go func() {
			var wallet *cosLlmWallet
			var usage *cosLlmUsageResp
			var pusage *cosPlatformLlmTenantCostUsage
			var err error
			if platformRead {
				// 平台管理员只读：成本/用量走平台专用端点（含 provider_cost_cents，wallet 同响应）。
				pusage, err = s.client.cosPlatformLlmCostUsage(tenant, 7)
				if pusage != nil {
					wallet = pusage.Wallet
				}
			} else {
				var uerr error
				wallet, err = s.client.cosLlmGatewayWallet(tenant)
				usage, uerr = s.client.cosLlmGatewayUsage(tenant, 7)
				if err == nil {
					err = uerr
				}
			}
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.walletLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				if st.tenant != tenant {
					return
				}
				st.walletLoading = false
				st.walletLoaded = true
				if err != nil {
					st.walletErr = "钱包与用量拉取失败：" + err.Error()
					return
				}
				st.walletErr = ""
				st.wallet = wallet
				st.usage = usage
				st.platformUsage = pusage
			})
		}()
	case "ledger":
		if st.ledgerLoaded || st.ledgerLoading {
			return
		}
		st.ledgerLoading = true
		platformRead := cosLlmGatewayPlatformRead(s)
		go func() {
			var rows []cosLlmLedgerRow
			var prows []cosPlatformLlmCostLedgerRow
			var err error
			if platformRead {
				var resp *cosPlatformLlmTenantCostLedger
				resp, err = s.client.cosPlatformLlmCostLedger(tenant, 50, "")
				if resp != nil {
					prows = resp.Ledger
				}
			} else {
				rows, err = s.client.cosLlmGatewayLedger(tenant, 50)
			}
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.ledgerLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				if st.tenant != tenant {
					return
				}
				st.ledgerLoading = false
				st.ledgerLoaded = true
				if err != nil {
					st.ledgerErr = "账本拉取失败：" + err.Error()
					return
				}
				st.ledgerErr = ""
				st.ledger = rows
				st.platformLedger = prows
			})
		}()
	case "leases":
		if st.leasesLoaded || st.leasesLoading {
			return
		}
		st.leasesLoading = true
		go func() {
			rows, err := s.client.cosLlmGatewayLeases(tenant, 50)
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.leasesLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				if st.tenant != tenant {
					return
				}
				st.leasesLoading = false
				st.leasesLoaded = true
				if err != nil {
					st.leasesErr = "租约拉取失败：" + err.Error()
					return
				}
				st.leasesErr = ""
				st.leases = rows
			})
		}()
	}
}

func (a *App) cosLlmGatewayRefresh(s *cosPanel) {
	st := cosLlmGatewayGetState()
	st.confirm, st.actErr, st.note = "", "", ""
	switch st.tab {
	case "keys":
		st.keysLoaded, st.keysLoading = false, false
	case "wallet":
		st.walletLoaded, st.walletLoading = false, false
	case "ledger":
		st.ledgerLoaded, st.ledgerLoading = false, false
	case "leases":
		st.leasesLoaded, st.leasesLoading = false, false
	}
	cur, _ := cosConsoleDrillTenant(s)
	a.cosLlmGatewayLoadTab(s, st.tab, cur)
}

// ---- 写操作 ----

func (a *App) cosLlmGatewayCreateKey(s *cosPanel, tenant string) {
	st := cosLlmGatewayGetState()
	if st.busy != "" {
		return
	}
	body, err := cosLlmGatewayValidateKey(st.newName, st.newAllowModels, st.newSpendCap,
		st.newRPM, st.newTPM, st.newConcurrency, st.newProjectID)
	if err != nil {
		st.actErr, st.note, st.confirm = "签发密钥失败："+err.Error(), "", ""
		return
	}
	st.busy, st.confirm, st.actErr, st.note = "create-key", "", "", ""
	go func() {
		created, err := s.client.cosLlmGatewayCreateKey(tenant, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = "签发密钥失败：" + err.Error()
				return
			}
			st.note = "已签发虚拟密钥（写审计）"
			st.newName, st.newAllowModels, st.newSpendCap = "", "", ""
			st.newRPM, st.newTPM, st.newConcurrency, st.newProjectID = "", "", "", ""
			if created != nil && strings.TrimSpace(created.RawKey) != "" {
				st.showRaw = created.RawKey
				st.showRawName = strings.TrimSpace(created.Name)
				st.showDefault = false
			}
			st.keysLoaded = false
			a.cosLlmGatewayLoadTab(s, "keys", tenant)
		})
	}()
}

// cosLlmGatewayCreateDefaultKey 一键生成默认密钥：自动确保钱包 + 默认虚拟 key（默认参数）。
func (a *App) cosLlmGatewayCreateDefaultKey(s *cosPanel, tenant string) {
	st := cosLlmGatewayGetState()
	if st.busy != "" {
		return
	}
	st.busy, st.confirm, st.actErr, st.note = "create-default", "", "", ""
	st.defaultExistsMask = ""
	go func() {
		created, err := s.client.cosLlmGatewayCreateDefaultKey(tenant, "")
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				if existsErr, ok := err.(*cosLlmDefaultKeyExistsErr); ok && existsErr.MaskedKey != "" {
					// 已有同名 active 默认密钥：展示已有掩码，不弹错。
					st.note = ""
					st.defaultExistsMask = existsErr.MaskedKey
					return
				}
				st.actErr = "生成默认密钥失败：" + err.Error()
				return
			}
			st.note = "已生成默认密钥（写审计）"
			st.defaultExistsMask = ""
			if created != nil && strings.TrimSpace(created.RawKey) != "" {
				st.showRaw = created.RawKey
				st.showRawName = strings.TrimSpace(created.Name)
				st.showDefault = true
			}
			st.keysLoaded = false
			st.walletLoaded, st.wallet = false, nil // 钱包为空时自动刷新显示默认钱包
			a.cosLlmGatewayLoadTab(s, "keys", tenant)
		})
	}()
}

func (a *App) cosLlmGatewayRevokeKey(s *cosPanel, tenant string, k cosLlmKey) {
	st := cosLlmGatewayGetState()
	if st.busy != "" {
		return
	}
	keyID := k.ID
	st.busy, st.confirm, st.actErr, st.note = "revoke:"+keyID, "", "", ""
	go func() {
		err := s.client.cosLlmGatewayRevokeKey(tenant, keyID)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = "吊销密钥失败：" + err.Error()
				return
			}
			st.note = "已吊销虚拟密钥 " + keyID + "（写审计）"
			st.keysLoaded = false
			a.cosLlmGatewayLoadTab(s, "keys", tenant)
		})
	}()
}

func (a *App) cosLlmGatewayTopup(s *cosPanel, tenant string) {
	st := cosLlmGatewayGetState()
	if st.busy != "" {
		return
	}
	amount, err := cosLlmGatewayValidateTopup(st.topupAmount)
	if err != nil {
		st.actErr, st.note, st.confirm = "充值失败："+err.Error(), "", ""
		return
	}
	reason := strings.TrimSpace(st.topupReason)
	st.busy, st.confirm, st.actErr, st.note = "topup", "", "", ""
	go func() {
		w, err := s.client.cosLlmGatewayTopup(tenant, amount, reason)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.actErr = "充值失败：" + err.Error()
				return
			}
			st.note = "已充值（写审计）"
			st.topupAmount, st.topupReason = "", ""
			if w != nil {
				st.wallet = w
			}
			st.walletLoaded = false
			a.cosLlmGatewayLoadTab(s, "wallet", tenant)
		})
	}()
}

// ---- 视图 ----

func (a *App) cosLlmGatewayContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosLlmGatewayGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if cosConsoleDrillNoTenant(s) {
		if st.tenant != "" {
			st.tenant = ""
		}
		cosConsoleDrillEmptyView(c, p)
		return
	}
	if strings.TrimSpace(cur) == "" {
		if st.tenant != "" {
			st.tenant = ""
		}
		cosEmptyLine(c, p, "请先选择要查看的租户。")
		return
	}
	if st.tenant != cur {
		cosLlmGatewayResetData(st)
		st.tenant = cur
	}
	if st.tab == "" {
		st.tab = "keys"
	}
	canWrite := cosLlmGatewayCanWrite(s)
	a.cosLlmGatewayLoadTab(s, st.tab, cur)
	ui.Column(c.Key("cos-llm-gateway")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "LLM 网关 · 虚拟密钥 / 钱包与用量 / 账本 / 租约").
				FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			a.cosAdminGuideLinkButton(c, s, p, "llm-guide")
			ui.Button(c, "刷新").Key(s.key("llm-refresh")).Shrink(0).OnClick(func() {
				a.cosLlmGatewayRefresh(s)
			})
		})
		if !canWrite {
			hint := "当前为只读视图：仅可查看，不可执行任何写操作。"
			if cosLlmGatewayPlatformRead(s) {
				hint = "平台管理员只读视图：仅可查看，不可执行任何写操作；成本/用量/账本来自平台专用端点（含供应商成本）。"
			}
			ui.Text(c, hint).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{
				{"keys", "虚拟密钥"}, {"wallet", "钱包与用量"}, {"ledger", "账本"}, {"leases", "租约"},
			} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("llm-tab-"+tb.id))).Shrink(0).Radius(999).Padding(3.25, 9.75).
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
			cosHumanErrorBlock(c, p, "llm-act-err", st.actErr)
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				switch st.tab {
				case "wallet":
					a.cosLlmGatewayWalletTab(c, s, p, st, canWrite)
				case "ledger":
					a.cosLlmGatewayLedgerTab(c, s, p, st)
				case "leases":
					a.cosLlmGatewayLeasesTab(c, s, p, st)
				default:
					a.cosLlmGatewayKeysTab(c, s, p, st, canWrite)
				}
			})
		})
	})
}

func (a *App) cosLlmGatewayRawKeyBanner(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosLlmGatewayState) {
	if strings.TrimSpace(st.showRaw) == "" {
		return
	}
	ui.Column(c.Key(s.key("llm-raw-key"))).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusMd).
		Border(1, cvIndAmber(p)).Background(p.Card).Children(func() {
		ui.Text(c, "密钥明文（只显示这一次）").FontSize(textXs).FontWeight(600).TextColor(cvIndAmber(p)).Wrap()
		if st.showRawName != "" {
			ui.Text(c, "名称："+st.showRawName).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
		}
		if st.showDefault {
			ui.Text(c, "默认参数：模型 chat-fast、chat-smart · 不限配额 · 仅记账，不向租户收费").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
		}
		ui.Text(c, st.showRaw).FontSize(textSm).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
		ui.Text(c, "关闭后将无法再次查看明文，请立即复制保存。").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.Button(c, "复制明文").Key(s.key("llm-raw-copy")).Shrink(0).OnClick(func() {
				c.WriteClipboard(st.showRaw)
				st.copied = st.showRaw
				st.copiedSeq++
				seq := st.copiedSeq
				go func() {
					time.Sleep(2 * time.Second)
					a.cosMutateState(s, func() {
						if st.copiedSeq == seq {
							st.copied = ""
						}
					})
				}()
			})
			if st.copied == st.showRaw {
				ui.Text(c, "已复制").FontSize(textXs).TextColor(cosIndGreen(p)).Shrink(0)
			}
			ui.Button(c, "关闭（不再显示）").Key(s.key("llm-raw-close")).Shrink(0).OnClick(func() {
				st.showRaw, st.showRawName, st.showDefault = "", "", false
			})
		})
	})
}

func (a *App) cosLlmGatewayKeysTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosLlmGatewayState, canWrite bool) {
	if st.keysErr != "" {
		cosErrLine(c, p, st.keysErr)
	}
	a.cosLlmGatewayRawKeyBanner(c, s, p, st)
	if st.defaultExistsMask != "" {
		ui.Column(c.Key(s.key("llm-default-exists"))).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusMd).
			Border(1, cvIndAmber(p)).Background(p.Card).Children(func() {
			ui.Text(c, "该租户已有默认密钥（无需重复生成）").FontSize(textXs).FontWeight(600).TextColor(cvIndAmber(p)).Wrap()
			ui.Text(c, "密钥："+st.defaultExistsMask).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
		})
	}
	if canWrite {
		// 主按钮：一键生成默认密钥（默认参数系统自动设好）。
		ui.Column(c.Key(s.key("llm-default"))).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, "生成默认密钥（系统自动配置：模型 chat-fast、chat-smart；不限配额；仅记账，不向租户收费）").
				FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
				switch {
				case st.busy == "create-default":
					ui.Text(c, "生成中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				case st.confirm == "create-default":
					ui.Text(c, "确认生成默认密钥？将自动确保钱包并创建默认虚拟密钥（写审计）。").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "取消").Key(s.key("llm-default-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认生成").Key(s.key("llm-default-ok")).Shrink(0).OnClick(func() {
						cur, _ := cosConsoleDrillTenant(s)
						a.cosLlmGatewayCreateDefaultKey(s, cur)
					})
				default:
					ui.Button(c, "生成默认密钥").Key(s.key("llm-default-save")).Shrink(0).OnClick(func() {
						st.confirm, st.actErr, st.note = "create-default", "", ""
					})
				}
			})
		})

		// 高级选项（默认收起）：自定义签发。
		advLbl := "高级选项（自定义签发）"
		if st.keysAdvanced {
			advLbl = "收起高级选项"
		}
		advBtn := ui.ButtonBase(c.Key(s.key("llm-keys-advanced"))).Shrink(0).Margin(0, 0, 0, 0).Label(advLbl)
		advBtn.Children(func() {
			ui.Text(c, advLbl).FontSize(textXs).TextColor(p.MutedForeground)
		})
		if advBtn.Clicked() {
			st.keysAdvanced = !st.keysAdvanced
		}
		if st.keysAdvanced {
			ui.Column(c.Key(s.key("llm-issue"))).FillWidth().Padding(9).Margin(4, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Text(c, "自定义签发（明文只在创建成功时显示一次；写操作会写入审计）").
					FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
					ui.TextInput(c.Key(s.key("llm-new-name")), &st.newName).Grow(1).MinWidth(0).Placeholder("名称（可空，≤120 字）")
					ui.TextInput(c.Key(s.key("llm-new-models")), &st.newAllowModels).Shrink(0).Width(150).Placeholder("模型白名单（逗号分隔）")
					ui.TextInput(c.Key(s.key("llm-new-cap")), &st.newSpendCap).Shrink(0).Width(110).Placeholder("单键限额（分，可空）")
				})
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
					ui.TextInput(c.Key(s.key("llm-new-rpm")), &st.newRPM).Shrink(0).Width(110).Placeholder("RPM（可空，0=不限）")
					ui.TextInput(c.Key(s.key("llm-new-tpm")), &st.newTPM).Shrink(0).Width(110).Placeholder("TPM（可空，0=不限）")
					ui.TextInput(c.Key(s.key("llm-new-conc")), &st.newConcurrency).Shrink(0).Width(110).Placeholder("并发（可空，0=不限）")
					ui.TextInput(c.Key(s.key("llm-new-project")), &st.newProjectID).Shrink(0).Width(120).Placeholder("项目 ID（可空）")
				})
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
					switch {
					case st.busy == "create-key":
						ui.Text(c, "签发中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					case st.confirm == "create-key":
						ui.Text(c, "确认自定义签发虚拟密钥？（写审计）").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
						ui.Button(c, "取消").Key(s.key("llm-new-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
						ui.Button(c, "确认签发").Key(s.key("llm-new-ok")).Shrink(0).OnClick(func() {
							cur, _ := cosConsoleDrillTenant(s)
							a.cosLlmGatewayCreateKey(s, cur)
						})
					default:
						ui.Button(c, "签发密钥").Key(s.key("llm-new-save")).Shrink(0).OnClick(func() {
							if _, err := cosLlmGatewayValidateKey(st.newName, st.newAllowModels, st.newSpendCap, st.newRPM, st.newTPM, st.newConcurrency, st.newProjectID); err != nil {
								st.actErr, st.note, st.confirm = "签发密钥失败："+err.Error(), "", ""
								return
							}
							st.confirm, st.actErr, st.note = "create-key", "", ""
						})
					}
				})
			})
		}
	}
	if st.keysLoading && !st.keysLoaded {
		cosLoadingLine(c, p)
		return
	}
	for _, k := range st.keys {
		k := k
		revAct := "revoke:" + k.ID
		ui.Column(c.Key(s.key("llm-key-"+k.ID))).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
				name := strings.TrimSpace(k.Name)
				if name == "" {
					name = "未命名密钥"
				}
				ui.Text(c, name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				g2Badge(c, cosLlmKeyStatusLabel(k.Status), p.MutedForeground, ui.Color{}, p.Border)
			})
			ui.Text(c, "密钥："+strings.TrimSpace(k.Key)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			meta := "ID：" + k.ID
			if len(k.AllowModels) > 0 {
				meta += " · 模型：" + strings.Join(k.AllowModels, "、")
			}
			if k.SpendCapCents > 0 {
				meta += " · 限额：" + cosMoneyCentsText(k.SpendCapCents)
			}
			if k.BillingMode != "" {
				meta += " · " + cosLlmBillingModeLabel(k.BillingMode)
			}
			if k.CreatedAt != "" {
				meta += " · 创建于 " + cosalertsTime(k.CreatedAt)
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if canWrite && k.Status != "revoked" {
				switch {
				case st.busy == revAct:
					ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
				case st.confirm == revAct:
					confirmRow(c, s, p, "确认吊销密钥 "+k.ID+"？吊销后立即失效且不可恢复（写审计）",
						s.key("llm-key-cancel-"+k.ID), s.key("llm-key-ok-"+k.ID), "取消", "确认吊销", func() {
							st.confirm = ""
						}, func() {
							cur, _ := cosConsoleDrillTenant(s)
							a.cosLlmGatewayRevokeKey(s, cur, k)
						})
				default:
					ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
						ui.Box(c).Grow(1)
						ui.Button(c, "吊销").Key(s.key("llm-key-rev-" + k.ID)).Shrink(0).OnClick(func() {
							st.confirm, st.actErr, st.note = revAct, "", ""
						})
					})
				}
			}
		})
	}
	if len(st.keys) == 0 && st.keysLoaded {
		cosEmptyLine(c, p, "暂无虚拟密钥。")
	}
	if len(st.keys) > 0 {
		cosHumanTechFold(c, p, "llm-keys", cosHumanJSON(st.keys))
	}
}

func (a *App) cosLlmGatewayWalletTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosLlmGatewayState, canWrite bool) {
	if st.walletErr != "" {
		cosErrLine(c, p, st.walletErr)
	}
	if canWrite {
		ui.Column(c.Key(s.key("llm-topup"))).FillWidth().Padding(9).Margin(6, 0, 8, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, "内部充值（不接真实支付；只增加余额并写钱包流水，不改变计费开关；写操作会写入审计）").
				FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("llm-topup-amt")), &st.topupAmount).Shrink(0).Width(120).Placeholder("金额（分，必填）")
				ui.TextInput(c.Key(s.key("llm-topup-reason")), &st.topupReason).Grow(1).MinWidth(0).Placeholder("原因（可空，≤300 字）")
			})
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
				switch {
				case st.busy == "topup":
					ui.Text(c, "充值中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				case st.confirm == "topup":
					ui.Text(c, "确认充值 "+cosMoneyCentsText(mustAtoiOrZero(st.topupAmount))+"？（写审计）").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "取消").Key(s.key("llm-topup-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认充值").Key(s.key("llm-topup-ok")).Shrink(0).OnClick(func() {
						cur, _ := cosConsoleDrillTenant(s)
						a.cosLlmGatewayTopup(s, cur)
					})
				default:
					ui.Button(c, "充值").Key(s.key("llm-topup-save")).Shrink(0).OnClick(func() {
						if _, err := cosLlmGatewayValidateTopup(st.topupAmount); err != nil {
							st.actErr, st.note, st.confirm = "充值失败："+err.Error(), "", ""
							return
						}
						st.confirm, st.actErr, st.note = "topup", "", ""
					})
				}
			})
		})
	}
	if st.walletLoading && !st.walletLoaded {
		cosLoadingLine(c, p)
		return
	}

	// 钱包余额卡
	if st.wallet != nil {
		w := st.wallet
		ui.Column(c.Key(s.key("llm-wallet"))).FillWidth().Padding(9).Margin(0, 0, 8, 0).Radius(radiusMd).
			Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
			ui.Text(c, "钱包（"+cosLlmBillingModeLabel(w.BillingMode)+"）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				ui.Text(c, "余额 "+cosMoneyCentsText(w.BalanceCents)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
				ui.Text(c, "可用 "+cosMoneyCentsText(w.AvailableCents)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
				if w.ReservedCents != 0 {
					ui.Text(c, "预留 "+cosMoneyCentsText(w.ReservedCents)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
				if w.CreditCents != 0 {
					ui.Text(c, "赠送 "+cosMoneyCentsText(w.CreditCents)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
				if w.CreditLimitCents != 0 {
					ui.Text(c, "信用额度 "+cosMoneyCentsText(w.CreditLimitCents)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
			})
			if !w.BillingEnabled {
				ui.Text(c, cosLlmGatewayBillingNote()).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, cosPlatformLlmBillingStatusText(true, w.BillingMode)).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
			}
		})
	} else if st.walletLoaded {
		cosEmptyLine(c, p, "尚未创建钱包。")
	}

	// 用量汇总
	if cosLlmGatewayPlatformRead(s) && st.platformUsage != nil {
		a.cosLlmGatewayPlatformUsageCard(c, p, st.platformUsage)
	} else if st.usage != nil {
		t := st.usage.Totals
		ui.Column(c.Key(s.key("llm-usage"))).FillWidth().Padding(9).Margin(0, 0, 8, 0).Radius(radiusMd).
			Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
			ui.Text(c, fmt.Sprintf("近 %d 天用量汇总", st.usage.Days)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				ui.Text(c, "调用 "+cosLlmGatewayCountText(t.Calls)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
				ui.Text(c, "输入 "+cosLlmGatewayCountText(t.InputTokens)+" tokens").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, "输出 "+cosLlmGatewayCountText(t.OutputTokens)+" tokens").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			})
			billing := st.wallet != nil && st.wallet.BillingEnabled
			ui.Text(c, "平台费 "+cosMoneyCentsText(t.PlatformChargeCents)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			if !billing {
				ui.Text(c, cosLlmGatewayBillingNote()).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
			}
			if len(st.usage.By) > 0 {
				for _, row := range st.usage.By {
					ui.Text(c, fmt.Sprintf("%s · %s/%s · 调用 %d · 平台费 %s",
						cosLlmEmptyOrDash(row.Model), cosLlmEmptyOrDash(row.Provider), cosLlmEmptyOrDash(row.Status),
						row.Calls, cosMoneyCentsText(row.PlatformChargeCents))).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
			}
			if len(st.usage.By) > 0 {
				cosHumanTechFold(c, p, "llm-usage", cosHumanJSON(st.usage))
			}
		})
	}
}

// cosLlmGatewayPlatformUsageCard 平台管理员只读下钻的用量/成本卡（平台专用 usage 响应，含供应商成本）。
func (a *App) cosLlmGatewayPlatformUsageCard(c *ui.Context, p *theme.Palette, u *cosPlatformLlmTenantCostUsage) {
	if u == nil {
		return
	}
	days := u.Days
	if days <= 0 {
		days = 7
	}
	t := u.Totals
	ui.Column(c.Key("llm-platform-usage")).FillWidth().Padding(9).Margin(0, 0, 8, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Text(c, fmt.Sprintf("近 %d 天成本与用量（平台视图）", days)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		if strings.TrimSpace(u.Since) != "" && strings.TrimSpace(u.Until) != "" {
			ui.Text(c, fmt.Sprintf("统计周期：%s 至 %s", cosalertsTime(u.Since), cosalertsTime(u.Until))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.Text(c, "调用 "+cosLlmGatewayCountText(t.Calls)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "输入 "+cosLlmGatewayCountText(t.InputTokens)+" tokens").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, "输出 "+cosLlmGatewayCountText(t.OutputTokens)+" tokens").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, "缓存读 "+cosLlmGatewayCountText(t.CacheReadTokens)+" / 缓存写 "+cosLlmGatewayCountText(t.CacheWriteTokens)+" tokens").
				FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		})
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(10).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "供应商成本 "+cosMoneyCentsText(t.ProviderCostCents)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "平台收费 "+cosMoneyCentsText(t.PlatformChargeCents)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		})
		if len(u.By) == 0 {
			cosEmptyLine(c, p, "该时段暂无用量分项数据。")
		} else {
			for _, row := range u.By {
				line := fmt.Sprintf("%s · %s/%s · 调用 %d · 输入 %d · 输出 %d · 缓存读 %d/缓存写 %d · 供应商成本 %s · 平台收费 %s",
					cosLlmEmptyOrDash(row.Model), cosLlmEmptyOrDash(row.Provider), cosLlmEmptyOrDash(row.Status),
					row.Calls, row.InputTokens, row.OutputTokens, row.CacheReadTokens, row.CacheWriteTokens,
					cosMoneyCentsText(row.ProviderCostCents), cosMoneyCentsText(row.PlatformChargeCents))
				ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			cosHumanTechFold(c, p, "llm-platform-usage-raw", cosHumanJSON(u))
		}
	})
}

func (a *App) cosLlmGatewayLedgerTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosLlmGatewayState) {
	if st.ledgerErr != "" {
		cosErrLine(c, p, st.ledgerErr)
	}
	if st.ledgerLoading && !st.ledgerLoaded {
		cosLoadingLine(c, p)
		return
	}
	if cosLlmGatewayPlatformRead(s) {
		for i, r := range st.platformLedger {
			keyID := strings.TrimSpace(r.AttemptID)
			if keyID == "" {
				keyID = "row-" + strconv.Itoa(i)
			}
			ui.Column(c.Key(s.key("llm-ledger-"+keyID))).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).
				Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
					line := cosLlmEmptyOrDash(r.Model) + " / " + cosLlmEmptyOrDash(r.Provider)
					ui.Text(c, line).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					g2Badge(c, cosLlmLedgerStatusLabel(r.Status), p.MutedForeground, ui.Color{}, p.Border)
				})
				costLine := "供应商成本 " + cosMoneyCentsText(r.ProviderCostCents) + " · 平台收费 " + cosMoneyCentsText(r.PlatformChargeCents)
				costLine += " · 输入 " + cosLlmGatewayCountText(r.InputTokens) + " / 输出 " + cosLlmGatewayCountText(r.OutputTokens)
				costLine += " · 缓存读 " + cosLlmGatewayCountText(r.CacheReadTokens) + " / 缓存写 " + cosLlmGatewayCountText(r.CacheWriteTokens)
				ui.Text(c, costLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				metaParts := make([]string, 0, 5)
				if r.Alias != "" {
					metaParts = append(metaParts, "别名 "+r.Alias)
				}
				if r.BillingEnabled {
					metaParts = append(metaParts, "计费 开启")
				} else {
					metaParts = append(metaParts, "计费 仅记账")
				}
				if r.TraceID != "" {
					metaParts = append(metaParts, "追踪号 "+r.TraceID)
				}
				if r.CreatedAt != "" {
					metaParts = append(metaParts, cosalertsTime(r.CreatedAt))
				}
				if len(metaParts) > 0 {
					ui.Text(c, strings.Join(metaParts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
			})
		}
		if len(st.platformLedger) == 0 && st.ledgerLoaded {
			cosEmptyLine(c, p, "暂无账本记录。")
		}
		if len(st.platformLedger) > 0 {
			cosHumanTechFold(c, p, "llm-platform-ledger", cosHumanJSON(st.platformLedger))
		}
		return
	}
	for _, r := range st.ledger {
		ui.Column(c.Key(s.key("llm-ledger-"+r.AttemptID))).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
				line := cosLlmEmptyOrDash(r.Model) + " / " + cosLlmEmptyOrDash(r.Provider)
				ui.Text(c, line).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				g2Badge(c, cosLlmLedgerStatusLabel(r.Status), p.MutedForeground, ui.Color{}, p.Border)
			})
			meta := "输入 " + cosLlmGatewayCountText(r.InputTokens) + " · 输出 " + cosLlmGatewayCountText(r.OutputTokens)
			meta += " · 平台费 " + cosMoneyCentsText(r.PlatformChargeCents)
			if r.Alias != "" {
				meta += " · 别名 " + r.Alias
			}
			if r.CreatedAt != "" {
				meta += " · " + cosalertsTime(r.CreatedAt)
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		})
	}
	if len(st.ledger) == 0 && st.ledgerLoaded {
		cosEmptyLine(c, p, "暂无账本记录。")
	}
	if len(st.ledger) > 0 {
		cosHumanTechFold(c, p, "llm-ledger", cosHumanJSON(st.ledger))
	}
}

func (a *App) cosLlmGatewayLeasesTab(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosLlmGatewayState) {
	if st.leasesErr != "" {
		cosErrLine(c, p, st.leasesErr)
	}
	if st.leasesLoading && !st.leasesLoaded {
		cosLoadingLine(c, p)
		return
	}
	for _, r := range st.leases {
		ui.Column(c.Key(s.key("llm-lease-"+r.ID))).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
				line := cosLlmEmptyOrDash(r.Model) + " / " + cosLlmEmptyOrDash(r.Provider)
				ui.Text(c, line).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				g2Badge(c, cosLlmLeaseStatusLabel(r.Status), p.MutedForeground, ui.Color{}, p.Border)
			})
			meta := "预留成本 " + cosMoneyCentsText(r.ReservedCostCents)
			if r.Alias != "" {
				meta += " · 别名 " + r.Alias
			}
			if r.AttemptID != "" {
				meta += " · 尝试 " + r.AttemptID
			}
			if r.CreatedAt != "" {
				meta += " · " + cosalertsTime(r.CreatedAt)
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		})
	}
	if len(st.leases) == 0 && st.leasesLoaded {
		cosEmptyLine(c, p, "暂无租约。")
	}
	if len(st.leases) > 0 {
		cosHumanTechFold(c, p, "llm-leases", cosHumanJSON(st.leases))
	}
}

func cosLlmLedgerStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch strings.ToLower(s) {
	case "estimated":
		return "估算"
	case "confirmed":
		return "已确认"
	case "pending_reconciliation":
		return "待对账"
	case "ledger_adjustment":
		return "冲正"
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

func cosLlmLeaseStatusLabel(st string) string {
	s := strings.TrimSpace(st)
	switch strings.ToLower(s) {
	case "reserved":
		return "已预留"
	case "executing":
		return "执行中"
	case "settled":
		return "已结算"
	case "pending_reconciliation":
		return "待对账"
	case "released":
		return "已释放"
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

func cosLlmEmptyOrDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "—"
	}
	return strings.TrimSpace(v)
}

func mustAtoiOrZero(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}
