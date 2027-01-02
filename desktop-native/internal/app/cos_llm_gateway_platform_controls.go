package app

// 平台管理员租户成本视图 + billing 开关（2026-12-31，PR #166 / 契约页 §3.7 §3.8 §4）：
//   成本用量  GET /v1/platform/llm/tenants/{tid}/usage?days=7       （含 provider_cost_cents）
//   成本账本  GET /v1/platform/llm/tenants/{tid}/ledger?limit=50    （含 provider_cost_cents / trace_id）
//   计费开关  PUT /v1/platform/llm/tenants/{tid}/billing           （confirm=true + 非空 reason，写审计）
// 红线：仅平台管理员（s.client.platform）；非平台不渲染入口、零请求；不展示任何密钥/上游配置；
// 计费开关必须二次确认 + 必填原因，取消不发请求；不改余额、不触发 topup、不扣费；同值 changed=false。
// 租户页（cos_llm_gateway.go）仍只调 /v1/tenants/{tid}/llm/*，不展示 provider_cost_cents、不出现该开关。

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 数据模型（平台专用，字段与 api_platform.py PR #166 一致） ----

type cosPlatformLlmCostTotals struct {
	Calls               int `json:"calls"`
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	CacheReadTokens     int `json:"cache_read_tokens"`
	CacheWriteTokens    int `json:"cache_write_tokens"`
	ProviderCostCents   int `json:"provider_cost_cents"`
	PlatformChargeCents int `json:"platform_charge_cents"`
}

type cosPlatformLlmCostBy struct {
	VirtualKeyID        string `json:"virtual_key_id"`
	Model               string `json:"model"`
	Provider            string `json:"provider"`
	Status              string `json:"status"`
	Calls               int    `json:"calls"`
	InputTokens         int    `json:"input_tokens"`
	OutputTokens        int    `json:"output_tokens"`
	CacheReadTokens     int    `json:"cache_read_tokens"`
	CacheWriteTokens    int    `json:"cache_write_tokens"`
	ProviderCostCents   int    `json:"provider_cost_cents"`
	PlatformChargeCents int    `json:"platform_charge_cents"`
}

type cosPlatformLlmTenantCostUsage struct {
	TenantID   string                   `json:"tenant_id"`
	TenantName string                   `json:"tenant_name"`
	Days       int                      `json:"days"`
	Since      string                   `json:"since"`
	Until      string                   `json:"until"`
	Totals     cosPlatformLlmCostTotals `json:"totals"`
	By         []cosPlatformLlmCostBy   `json:"by"`
	Wallet     *cosLlmWallet            `json:"wallet"`
}

type cosPlatformLlmCostLedgerRow struct {
	AttemptID           string `json:"attempt_id"`
	VirtualKeyID        string `json:"virtual_key_id"`
	Alias               string `json:"alias"`
	Model               string `json:"model"`
	Provider            string `json:"provider"`
	Status              string `json:"status"`
	InputTokens         int    `json:"input_tokens"`
	OutputTokens        int    `json:"output_tokens"`
	CacheReadTokens     int    `json:"cache_read_tokens"`
	CacheWriteTokens    int    `json:"cache_write_tokens"`
	ProviderCostCents   int    `json:"provider_cost_cents"`
	PlatformChargeCents int    `json:"platform_charge_cents"`
	PriceVersion        string `json:"price_version"`
	BillingEnabled      bool   `json:"billing_enabled"`
	LatencyMs           int    `json:"latency_ms"`
	TTFTMs              int    `json:"ttft_ms"`
	TraceID             string `json:"trace_id"`
	CreatedAt           string `json:"created_at"`
}

type cosPlatformLlmTenantCostLedger struct {
	TenantID string                        `json:"tenant_id"`
	Ledger   []cosPlatformLlmCostLedgerRow `json:"ledger"`
}

type cosPlatformLlmBillingResult struct {
	TenantID       string        `json:"tenant_id"`
	BillingEnabled bool          `json:"billing_enabled"`
	BillingMode    string        `json:"billing_mode"`
	Changed        bool          `json:"changed"`
	Wallet         *cosLlmWallet `json:"wallet"`
	AuditEventID   string        `json:"audit_event_id"`
}

// ---- 客户端（平台根路径 /v1/platform/llm/tenants/{tid}/...；错误走 cosLlmGatewayErr） ----

func (c *cosClient) cosPlatformLlmCostUsage(tenant string, days int) (*cosPlatformLlmTenantCostUsage, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("缺少租户 ID")
	}
	if days <= 0 {
		days = 7
	}
	path := "/v1/platform/llm/tenants/" + url.PathEscape(tenant) + "/usage?days=" + strconv.Itoa(days)
	b, err := c.cosPlatformLlmRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var out cosPlatformLlmTenantCostUsage
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosPlatformLlmCostLedger(tenant string, limit int, virtualKeyID string) (*cosPlatformLlmTenantCostLedger, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("缺少租户 ID")
	}
	if limit <= 0 {
		limit = 50
	}
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	if vk := strings.TrimSpace(virtualKeyID); vk != "" {
		q.Set("virtual_key_id", vk)
	}
	path := "/v1/platform/llm/tenants/" + url.PathEscape(tenant) + "/ledger?" + q.Encode()
	b, err := c.cosPlatformLlmRequest("GET", path, nil)
	if err != nil {
		return nil, err
	}
	var out cosPlatformLlmTenantCostLedger
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosPlatformLlmSetBilling 切换租户计费开关：confirm 恒为 true（由二次确认 UI 保证），reason 必填。
func (c *cosClient) cosPlatformLlmSetBilling(tenant string, enabled bool, reason string) (*cosPlatformLlmBillingResult, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("缺少租户 ID")
	}
	body := map[string]any{
		"enabled": enabled,
		"confirm": true,
		"reason":  strings.TrimSpace(reason),
	}
	b, err := c.cosPlatformLlmRequest("PUT", "/v1/platform/llm/tenants/"+url.PathEscape(tenant)+"/billing", body)
	if err != nil {
		return nil, err
	}
	var out cosPlatformLlmBillingResult
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数（文案/校验，测试靶） ----

// cosPlatformLlmBillingStatusText billing 状态统一中文（对齐契约文案口径 ③）。
func cosPlatformLlmBillingStatusText(enabled bool, mode string) string {
	if !enabled {
		return cosLlmGatewayBillingNote()
	}
	m := strings.TrimSpace(mode)
	if m == "" || strings.EqualFold(m, "none") {
		return "已开启向租户收费"
	}
	return "已开启向租户收费（" + cosLlmBillingModeLabel(m) + "）"
}

// cosPlatformLlmBillingReceipt billing 开关成功后的中文回执（区分 changed true/false）。
func cosPlatformLlmBillingReceipt(res *cosPlatformLlmBillingResult) string {
	if res == nil {
		return "计费开关已更新（写审计）"
	}
	if !res.Changed {
		return "无需变更：该租户已是「" + cosPlatformLlmBillingStatusText(res.BillingEnabled, res.BillingMode) +
			"」（changed=false，未写审计，未改余额、未扣费）"
	}
	var head string
	if res.BillingEnabled {
		head = cosPlatformLlmBillingStatusText(true, res.BillingMode)
	} else {
		head = "已关闭向租户收费（" + cosLlmGatewayBillingNote() + "）"
	}
	audit := "已写审计"
	if strings.TrimSpace(res.AuditEventID) != "" {
		audit = "已写审计（" + strings.TrimSpace(res.AuditEventID) + "）"
	}
	return head + "；" + audit + "；未改余额、未扣费"
}

// cosPlatformLlmBillingErrText 把 billing 接口错误按 code 转中文：
// 422 二次确认/原因必填、404 租户不存在、403 无平台管理员权限优先按 code 给固定中文，
// 其余回落现有 cosHumanErrorText（不露英文 code/原始 URL）。
func cosPlatformLlmBillingErrText(raw string) string {
	up := strings.ToUpper(raw)
	for _, code := range []string{
		"LLM_BILLING_CONFIRM_REQUIRED",
		"LLM_BILLING_REASON_REQUIRED",
		"TENANT_NOT_FOUND",
		"PLATFORM_ADMIN_ONLY",
	} {
		if strings.Contains(up, code) {
			if s := cosHumanKnownCode(code); s != "" {
				return s
			}
		}
	}
	return cosHumanErrorText(raw)
}

func cosPlatformLlmBillingReasonErr(reason string) string {
	r := strings.TrimSpace(reason)
	if r == "" {
		return cosHumanKnownCode("LLM_BILLING_REASON_REQUIRED")
	}
	if len([]rune(r)) > 300 {
		return "原因不超过 300 字"
	}
	return ""
}

// ---- 状态重置/拉取 ----

func cosPlatformLlmDetailResetLoads(st *cosPlatformLlmState) {
	st.detailUsage, st.detailUsageLoaded, st.detailUsageLoading, st.detailUsageErr = nil, false, false, ""
	st.detailLedger, st.detailLedgerLoaded, st.detailLedgerLoading, st.detailLedgerErr = nil, false, false, ""
}

func cosPlatformLlmDetailReset(st *cosPlatformLlmState) {
	cosPlatformLlmDetailResetLoads(st)
	st.detailBillingKnown, st.detailBillingEnabled, st.detailBillingMode = false, false, ""
	st.detailBillingEditing, st.detailBillingReason, st.detailBillingErr, st.detailBillingBusy = false, "", "", false
	st.detailNote = ""
}

// cosPlatformLlmLoadDetail 拉取平台专用成本 usage（days=7）与 ledger（limit=50）。
// 仅在平台管理员 + 已选租户时发请求；失败后 loaded=true，等用户点「重试」再拉。
func (a *App) cosPlatformLlmLoadDetail(s *cosPanel) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformLlmGetState()
	tenant := strings.TrimSpace(st.detailTenantID)
	if tenant == "" {
		return
	}
	if !st.detailUsageLoaded && !st.detailUsageLoading {
		st.detailUsageLoading = true
		go func() {
			u, err := s.client.cosPlatformLlmCostUsage(tenant, 7)
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.detailUsageLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				if st.detailTenantID != tenant {
					return
				}
				st.detailUsageLoading = false
				st.detailUsageLoaded = true
				if err != nil {
					st.detailUsageErr = "成本用量拉取失败：" + err.Error()
					return
				}
				st.detailUsageErr = ""
				st.detailUsage = u
				if u != nil && u.Wallet != nil {
					st.detailBillingKnown = true
					st.detailBillingEnabled = u.Wallet.BillingEnabled
					st.detailBillingMode = u.Wallet.BillingMode
				} else if u != nil {
					st.detailBillingKnown = true
					st.detailBillingEnabled = false
					st.detailBillingMode = "none"
				}
			})
		}()
	}
	if !st.detailLedgerLoaded && !st.detailLedgerLoading {
		st.detailLedgerLoading = true
		go func() {
			resp, err := s.client.cosPlatformLlmCostLedger(tenant, 50, "")
			if err != nil && a.cosAuthGone(s, err) {
				a.cosMutateState(s, func() { st.detailLedgerLoading = false })
				return
			}
			a.cosMutateState(s, func() {
				if st.detailTenantID != tenant {
					return
				}
				st.detailLedgerLoading = false
				st.detailLedgerLoaded = true
				if err != nil {
					st.detailLedgerErr = "成本账本拉取失败：" + err.Error()
					return
				}
				st.detailLedgerErr = ""
				if resp != nil {
					st.detailLedger = resp.Ledger
				} else {
					st.detailLedger = nil
				}
			})
		}()
	}
}

// cosPlatformLlmBillingSubmit 二次确认后的 billing 写入：先校验必填原因（不满足零请求），
// 成功后回读 usage/ledger 并刷新租户列表；绝不调用 topup 或改余额接口。
func (a *App) cosPlatformLlmBillingSubmit(s *cosPanel, enabled bool) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	st := cosPlatformLlmGetState()
	tenant := strings.TrimSpace(st.detailTenantID)
	if tenant == "" || st.detailBillingBusy {
		return
	}
	if msg := cosPlatformLlmBillingReasonErr(st.detailBillingReason); msg != "" {
		st.detailBillingErr = "修改计费开关失败：" + msg
		return
	}
	reason := strings.TrimSpace(st.detailBillingReason)
	st.detailBillingBusy, st.detailBillingErr, st.detailNote = true, "", ""
	go func() {
		res, err := s.client.cosPlatformLlmSetBilling(tenant, enabled, reason)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.detailBillingBusy = false })
			return
		}
		ok := false
		a.cosMutateState(s, func() {
			st.detailBillingBusy = false
			if st.detailTenantID != tenant {
				return
			}
			if err != nil {
				st.detailBillingErr = "修改计费开关失败：" + cosPlatformLlmBillingErrText(err.Error())
				return
			}
			ok = true
			st.detailNote = cosPlatformLlmBillingReceipt(res)
			if res != nil {
				st.detailBillingKnown = true
				st.detailBillingEnabled = res.BillingEnabled
				st.detailBillingMode = res.BillingMode
				if st.detailUsage != nil && res.Wallet != nil {
					st.detailUsage.Wallet = res.Wallet
				}
			}
			st.detailBillingEditing = false
			st.detailBillingReason = ""
			st.detailBillingErr = ""
			cosPlatformLlmDetailResetLoads(st)
			st.tenantsLoaded, st.tenantsLoading = false, false
		})
		if ok {
			a.cosPlatformLlmLoadDetail(s)
			a.cosPlatformLlmLoadTab(s, "tenants")
		}
	}()
}

// ---- 视图 ----

func (a *App) cosPlatformLlmTenantDetailView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	a.cosPlatformLlmLoadDetail(s)
	tenantID := strings.TrimSpace(st.detailTenantID)
	if tenantID == "" {
		return
	}
	display := strings.TrimSpace(st.detailTenantName)
	if display == "" {
		display = tenantID
	}
	u := st.detailUsage
	ledger := st.detailLedger

	ui.Column(c.Key(s.key("pllm-detail"))).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "租户成本视图："+display).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if mgBtn(c.Key(s.key("pllm-detail-back")), p, btnOpt{V: btnGhost, Sm: true, Label: "返回租户概览"}).Shrink(0).Clicked() {
				st.detailTenantID, st.detailTenantName = "", ""
				cosPlatformLlmDetailReset(st)
			}
		})
		if tenantID != display {
			ui.Text(c, "租户 ID："+tenantID).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Text(c, "平台管理员成本视图 · 含供应商成本 · 不展示任何密钥 · 计费开关二次确认并写审计（不改余额、不扣费）").
			FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if st.detailNote != "" {
			ui.Text(c, st.detailNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
		}

		a.cosPlatformLlmBillingCard(c, s, p, st)
		a.cosPlatformLlmDetailUsageCard(c, s, p, st, u)
		a.cosPlatformLlmDetailLedgerCard(c, s, p, st, ledger)
	})
}

func (a *App) cosPlatformLlmBillingCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState) {
	if s == nil || s.client == nil || !s.client.platform {
		return
	}
	enabled := st.detailBillingEnabled
	mode := st.detailBillingMode
	targetEnabled := !enabled
	toggleLabel := "开启向租户收费"
	confirmLabel := "确认开启"
	confirmText := "确认开启向租户收费？将切换该租户默认钱包计费开关（写审计；不改余额、不扣费）。"
	if enabled {
		toggleLabel = "关闭向租户收费"
		confirmLabel = "确认关闭"
		confirmText = "确认关闭向租户收费？关闭后仅记账、不向租户收费（写审计；不改余额、不扣费）。"
	}
	ui.Column(c.Key(s.key("pllm-detail-billing"))).FillWidth().Padding(9).Margin(8, 0, 8, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Text(c, "租户计费开关（仅平台管理员）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		status := "计费状态加载中…"
		if st.detailBillingKnown {
			status = "当前状态：" + cosPlatformLlmBillingStatusText(enabled, mode)
		}
		ui.Text(c, status).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
		ui.Text(c, "只切换 billing_enabled/billing_mode：不改余额、不写钱包流水、不扣费；同一状态重复提交返回 changed=false 不重复写审计。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if st.detailBillingErr != "" {
			cosErrLine(c, p, st.detailBillingErr)
		}
		switch {
		case st.detailBillingBusy:
			ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
		case st.detailBillingEditing:
			ui.Text(c, confirmText).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "变更原因（必填，≤300 字）").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.TextInput(c.Key(s.key("pllm-bill-reason")), &st.detailBillingReason).Grow(1).MinWidth(0).Placeholder("变更原因（必填）")
			})
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				if mgBtn(c.Key(s.key("pllm-bill-cancel")), p, btnOpt{V: btnGhost, Sm: true, Label: "取消"}).Shrink(0).Clicked() {
					st.detailBillingEditing, st.detailBillingReason, st.detailBillingErr = false, "", ""
				}
				if mgBtn(c.Key(s.key("pllm-bill-confirm")), p, btnOpt{V: btnPrimary, Sm: true, Label: confirmLabel}).Shrink(0).Clicked() {
					a.cosPlatformLlmBillingSubmit(s, targetEnabled)
				}
			})
		default:
			if st.detailBillingKnown {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					if mgBtn(c.Key(s.key("pllm-bill-toggle")), p, btnOpt{V: btnOutline, Sm: true, Label: toggleLabel}).Shrink(0).Clicked() {
						st.detailBillingEditing = true
						st.detailBillingReason = ""
						st.detailBillingErr = ""
						st.detailNote = ""
					}
				})
			} else {
				ui.Text(c, "待成本用量加载成功后可切换计费开关。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
		}
	})
}

func (a *App) cosPlatformLlmDetailUsageCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState, u *cosPlatformLlmTenantCostUsage) {
	ui.Column(c.Key(s.key("pllm-detail-usage"))).FillWidth().Padding(9).Margin(0, 0, 8, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Text(c, "近 7 天成本与用量（平台视图）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		if st.detailUsageErr != "" {
			cosErrLine(c, p, st.detailUsageErr)
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
				if mgBtn(c.Key(s.key("pllm-detail-usage-retry")), p, btnOpt{V: btnOutline, Sm: true, Label: "重试成本用量"}).Shrink(0).Clicked() {
					st.detailUsage, st.detailUsageLoaded, st.detailUsageLoading, st.detailUsageErr = nil, false, false, ""
				}
			})
			return
		}
		if st.detailUsageLoading && !st.detailUsageLoaded {
			cosLoadingLine(c, p)
			return
		}
		if u == nil {
			if st.detailUsageLoaded {
				cosEmptyLine(c, p, "暂无成本用量数据。")
			}
			return
		}
		days := u.Days
		if days <= 0 {
			days = 7
		}
		if strings.TrimSpace(u.Since) != "" && strings.TrimSpace(u.Until) != "" {
			ui.Text(c, fmt.Sprintf("统计周期：%s 至 %s（近 %d 天）", cosalertsTime(u.Since), cosalertsTime(u.Until), days)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		t := u.Totals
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
		if u.Wallet != nil {
			w := u.Wallet
			ui.Text(c, "钱包 余额 "+cosMoneyCentsText(w.BalanceCents)+" · 可用 "+cosMoneyCentsText(w.AvailableCents)+" · 预留 "+cosMoneyCentsText(w.ReservedCents)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			if w.BillingEnabled {
				ui.Text(c, cosPlatformLlmBillingStatusText(true, w.BillingMode)).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, cosLlmGatewayBillingNote()).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
			}
		} else {
			ui.Text(c, "尚未创建钱包。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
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
			cosHumanTechFold(c, p, "pllm-detail-usage-raw", cosHumanJSON(u))
		}
	})
}

func (a *App) cosPlatformLlmDetailLedgerCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPlatformLlmState, ledger []cosPlatformLlmCostLedgerRow) {
	ui.Column(c.Key(s.key("pllm-detail-ledger"))).FillWidth().Padding(9).Margin(0, 0, 8, 0).Radius(radiusMd).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Children(func() {
		ui.Text(c, "最近账本（平台视图，最多 50 条）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		if st.detailLedgerErr != "" {
			cosErrLine(c, p, st.detailLedgerErr)
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
				if mgBtn(c.Key(s.key("pllm-detail-ledger-retry")), p, btnOpt{V: btnOutline, Sm: true, Label: "重试账本"}).Shrink(0).Clicked() {
					st.detailLedger, st.detailLedgerLoaded, st.detailLedgerLoading, st.detailLedgerErr = nil, false, false, ""
				}
			})
			return
		}
		if st.detailLedgerLoading && !st.detailLedgerLoaded {
			cosLoadingLine(c, p)
			return
		}
		if len(ledger) == 0 {
			if st.detailLedgerLoaded {
				cosEmptyLine(c, p, "暂无账本记录。")
			}
			return
		}
		for i, r := range ledger {
			keyID := strings.TrimSpace(r.AttemptID)
			if keyID == "" {
				keyID = "row-" + strconv.Itoa(i)
			}
			ui.Column(c.Key(s.key("pllm-detail-ledger-"+keyID))).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).Radius(radiusSm).
				Border(1, p.Border.Alpha(0.8)).Background(p.Background.Alpha(0.5)).Children(func() {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
					line := cosLlmEmptyOrDash(r.Model) + " / " + cosLlmEmptyOrDash(r.Provider)
					ui.Text(c, line).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					g2Badge(c, cosLlmLedgerStatusLabel(r.Status), p.MutedForeground, ui.Color{}, p.Border)
				})
				costLine := "供应商成本 " + cosMoneyCentsText(r.ProviderCostCents) + " · 平台收费 " + cosMoneyCentsText(r.PlatformChargeCents)
				costLine += " · 输入 " + cosLlmGatewayCountText(r.InputTokens) + " / 输出 " + cosLlmGatewayCountText(r.OutputTokens)
				costLine += " · 缓存读 " + cosLlmGatewayCountText(r.CacheReadTokens) + " / 缓存写 " + cosLlmGatewayCountText(r.CacheWriteTokens)
				ui.Text(c, costLine).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				metaParts := make([]string, 0, 6)
				if r.Alias != "" {
					metaParts = append(metaParts, "别名 "+r.Alias)
				}
				if r.PriceVersion != "" {
					metaParts = append(metaParts, "价格版本 "+r.PriceVersion)
				}
				if r.BillingEnabled {
					metaParts = append(metaParts, "计费 开启")
				} else {
					metaParts = append(metaParts, "计费 仅记账")
				}
				if r.LatencyMs > 0 {
					metaParts = append(metaParts, "耗时 "+strconv.Itoa(r.LatencyMs)+"ms")
				}
				if r.TTFTMs > 0 {
					metaParts = append(metaParts, "首字 "+strconv.Itoa(r.TTFTMs)+"ms")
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
		cosHumanTechFold(c, p, "pllm-detail-ledger-raw", cosHumanJSON(ledger))
	})
}
