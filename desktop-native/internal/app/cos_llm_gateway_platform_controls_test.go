package app

// 平台管理员 LLM 网关成本视图 + billing 开关守卫（2026-12-31 PR #166）：
//   1. 平台专用 usage/ledger 路径/query/方法/头/body 钉死（含 provider_cost_cents）；
//   2. 系统管理 → LLM 网关 → 租户概览下钻：展示平台成本明细，绝不调租户 usage/ledger；
//   3. billing 开关：二次确认 + 必填原因（缺原因零请求；取消零请求）；成功回读并显示中文回执
//      （changed true / changed false）；各错误 code 中文；绝不 topup/改余额；
//   4. 租户自己的页面看不到入口/开关/供应商成本；非平台管理员零请求；
//   5. 控制台 drill-in 只读上下文：走平台专用 usage/ledger 显示成本、锁写、无 billing 开关。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

type cosPlatCtlCall struct {
	method, uri, body, cookie, contentType string
}

type cosPlatCtlRecorder struct {
	mu    sync.Mutex
	calls []cosPlatCtlCall
}

func (m *cosPlatCtlRecorder) record(r *http.Request) string {
	raw, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	m.calls = append(m.calls, cosPlatCtlCall{
		method:      r.Method,
		uri:         r.URL.RequestURI(),
		body:        string(raw),
		cookie:      r.Header.Get("Cookie"),
		contentType: r.Header.Get("Content-Type"),
	})
	m.mu.Unlock()
	return string(raw)
}

func (m *cosPlatCtlRecorder) snapshot() []cosPlatCtlCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]cosPlatCtlCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func (m *cosPlatCtlRecorder) countMethodURI(method, uri string) int {
	n := 0
	for _, c := range m.snapshot() {
		if c.method == method && c.uri == uri {
			n++
		}
	}
	return n
}

const cosTestPlatformCostUsageJSON = `{
  "tenant_id":"TEN-1","tenant_name":"盛包","days":7,
  "since":"2026-12-31T00:00:00+00:00","until":"2027-01-07T00:00:00+00:00",
  "totals":{"calls":3,"input_tokens":100,"output_tokens":50,"cache_read_tokens":20,"cache_write_tokens":10,"provider_cost_cents":1234,"platform_charge_cents":500},
  "by":[{"virtual_key_id":"LMK-1","model":"deepseek-flash","provider":"deepseek","status":"confirmed","calls":3,"input_tokens":100,"output_tokens":50,"cache_read_tokens":20,"cache_write_tokens":10,"provider_cost_cents":1234,"platform_charge_cents":500}],
  "wallet":{"id":"LLW-1","tenant_id":"TEN-1","kind":"prepaid","balance_cents":1000,"credit_cents":0,"credit_limit_cents":0,"reserved_cents":0,"available_cents":1000,"billing_enabled":false,"billing_mode":"none"}
}`

const cosTestPlatformCostLedgerJSON = `{
  "tenant_id":"TEN-1",
  "ledger":[{"attempt_id":"ATT-1","virtual_key_id":"LMK-1","alias":"chat-fast","model":"deepseek-flash","provider":"deepseek","status":"confirmed","input_tokens":100,"output_tokens":50,"cache_read_tokens":20,"cache_write_tokens":10,"provider_cost_cents":1234,"platform_charge_cents":500,"price_version":"v1","billing_enabled":false,"latency_ms":120,"ttft_ms":40,"trace_id":"TRACE-1","created_at":"2026-12-31T01:00:00Z"}]
}`

const cosTestPlatformTenantsJSON = `{"tenants":[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-01-01T00:00:00Z","wallet":{"balance_cents":1000,"credit_cents":0,"credit_limit_cents":0,"reserved_cents":0,"available_cents":1000,"billing_enabled":false,"billing_mode":"none"},"virtual_keys":{"total":1,"active":1,"revoked":0},"usage_30d":{"calls":3,"input_tokens":100,"output_tokens":50,"provider_cost_cents":1234,"platform_charge_cents":500},"pending_reconciliation_leases":0}],"total":1,"limit":50,"offset":0}`

// ---- 1. 平台专用客户端：路径/query/方法/头/body 钉死 ----

func TestCosPlatformLlmCostUsageAndLedgerClient(t *testing.T) {
	rec := &cosPlatCtlRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/usage":
			if r.URL.Query().Get("days") != "7" {
				t.Errorf("usage days = %q, want 7", r.URL.Query().Get("days"))
			}
			fmt.Fprint(w, cosTestPlatformCostUsageJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/ledger":
			fmt.Fprint(w, cosTestPlatformCostLedgerJSON)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/billing":
			fmt.Fprint(w, `{"tenant_id":"TEN-1","billing_enabled":true,"billing_mode":"prepaid","changed":true,"wallet":{"id":"LLW-1","tenant_id":"TEN-1","kind":"prepaid","balance_cents":1000,"credit_cents":0,"credit_limit_cents":0,"reserved_cents":0,"available_cents":1000,"billing_enabled":true,"billing_mode":"prepaid"},"audit_event_id":"EVT-1"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &cosClient{role: "owner", platform: true, base: srv.URL, hc: srv.Client(), tenant: "TEN-1", cookie: "sid=test-cookie"}
	usage, err := c.cosPlatformLlmCostUsage("TEN-1", 7)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if usage.TenantID != "TEN-1" || usage.Days != 7 || usage.Totals.ProviderCostCents != 1234 ||
		usage.Totals.PlatformChargeCents != 500 || usage.Totals.CacheReadTokens != 20 || usage.Totals.CacheWriteTokens != 10 ||
		usage.Totals.Calls != 3 || len(usage.By) != 1 || usage.By[0].ProviderCostCents != 1234 {
		t.Fatalf("usage parsed = %+v", usage)
	}
	if usage.Wallet == nil || usage.Wallet.BillingEnabled || usage.Wallet.BalanceCents != 1000 {
		t.Fatalf("usage wallet = %+v", usage.Wallet)
	}

	ledger, err := c.cosPlatformLlmCostLedger("TEN-1", 50, "")
	if err != nil {
		t.Fatalf("ledger: %v", err)
	}
	if len(ledger.Ledger) != 1 || ledger.Ledger[0].ProviderCostCents != 1234 ||
		ledger.Ledger[0].PlatformChargeCents != 500 || ledger.Ledger[0].TraceID != "TRACE-1" ||
		ledger.Ledger[0].CacheReadTokens != 20 || ledger.Ledger[0].CacheWriteTokens != 10 {
		t.Fatalf("ledger parsed = %+v", ledger.Ledger)
	}
	// 可选 virtual_key_id 过滤参数（编码后原样进 query）。
	if _, err := c.cosPlatformLlmCostLedger("TEN-1", 50, "LMK-1"); err != nil {
		t.Fatalf("ledger filtered: %v", err)
	}

	res, err := c.cosPlatformLlmSetBilling("TEN-1", true, "试运行计费")
	if err != nil {
		t.Fatalf("billing: %v", err)
	}
	if !res.Changed || !res.BillingEnabled || res.BillingMode != "prepaid" || res.AuditEventID != "EVT-1" || res.Wallet == nil {
		t.Fatalf("billing parsed = %+v", res)
	}

	calls := rec.snapshot()
	want := []string{
		"GET /v1/platform/llm/tenants/TEN-1/usage?days=7",
		"GET /v1/platform/llm/tenants/TEN-1/ledger?limit=50",
		"GET /v1/platform/llm/tenants/TEN-1/ledger?limit=50&virtual_key_id=LMK-1",
		"PUT /v1/platform/llm/tenants/TEN-1/billing",
	}
	if len(calls) != len(want) {
		t.Fatalf("calls = %d, want %d: %+v", len(calls), len(want), calls)
	}
	for i, w := range want {
		got := calls[i].method + " " + calls[i].uri
		if got != w {
			t.Errorf("call[%d] = %q, want %q", i, got, w)
		}
		if calls[i].cookie != "sid=test-cookie" {
			t.Errorf("call[%d] cookie = %q, want sid=test-cookie", i, calls[i].cookie)
		}
	}
	put := calls[len(calls)-1]
	if put.contentType != "application/json" {
		t.Errorf("PUT Content-Type = %q, want application/json", put.contentType)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(put.body), &body); err != nil {
		t.Fatalf("PUT body json: %v (%q)", err, put.body)
	}
	if body["enabled"] != true || body["confirm"] != true || body["reason"] != "试运行计费" {
		t.Errorf("PUT body = %v, want enabled=true confirm=true reason=试运行计费", body)
	}
}

// ---- 2. 系统管理 → LLM 网关 → 租户概览下钻：平台成本明细 ----

func TestCosPlatformLlmTenantCostViewDrillIn(t *testing.T) {
	cosResetLlmStates(t)
	rec := &cosPlatCtlRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants":
			fmt.Fprint(w, cosTestPlatformTenantsJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/usage":
			fmt.Fprint(w, cosTestPlatformCostUsageJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/ledger":
			fmt.Fprint(w, cosTestPlatformCostLedgerJSON)
		case strings.HasPrefix(r.URL.Path, "/v1/tenants/"):
			// 平台成本视图不允许复用租户端口；若被调用直接返回无成本旧数据并记失败。
			t.Errorf("platform cost view must not call tenant endpoint: %s %s", r.Method, r.URL.RequestURI())
			fmt.Fprint(w, `{"ledger":[],"totals":{"calls":0,"platform_charge_cents":0},"by":[],"wallet":null}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	plat.client.cookie = "sid=ui-cookie"
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "tenants"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1500).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1600)
	tt.Frame()
	cosWaitFor(t, "platform tenants loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.tenantsLoaded && !st.tenantsLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "近30天") || !strings.Contains(texts, "调用 3") || !strings.Contains(texts, "成本 ¥12.34") {
		t.Fatalf("tenants tab missing summary: %q", texts)
	}
	if err := tt.Click("查看成本与账单"); err != nil {
		t.Fatalf("click 查看成本与账单: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "platform cost detail loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.detailUsageLoaded && !st.detailUsageLoading &&
			st.detailLedgerLoaded && !st.detailLedgerLoading &&
			st.detailUsage != nil && len(st.detailLedger) == 1
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"租户成本视图：盛包",
		"近 7 天成本与用量（平台视图）",
		"调用 3",
		"输入 100 tokens",
		"输出 50 tokens",
		"缓存读 20 / 缓存写 10 tokens",
		"供应商成本 ¥12.34",
		"平台收费 ¥5.00",
		"钱包 余额 ¥10.00",
		"仅记账，不向租户收费",
		"deepseek-flash",
		"已确认",
		"输入 100 · 输出 50",
		"缓存读 20 · 缓存写 10",
		"计费与追踪",
		"追踪号 TRACE-1",
		"返回租户概览",
		"租户计费开关（仅平台管理员）",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("platform cost detail missing %q; texts=%q", want, texts)
		}
	}
	for _, leak := range []string{"llmk_", "raw_key", "api_key", "sk-"} {
		if strings.Contains(texts, leak) {
			t.Errorf("platform cost detail leaked key material %q; texts=%q", leak, texts)
		}
	}
	// 只调平台专用 usage/ledger；绝不碰租户端点。
	if n := rec.countMethodURI("GET", "/v1/platform/llm/tenants/TEN-1/usage?days=7"); n != 1 {
		t.Errorf("platform usage calls = %d, want 1", n)
	}
	if n := rec.countMethodURI("GET", "/v1/platform/llm/tenants/TEN-1/ledger?limit=50"); n != 1 {
		t.Errorf("platform ledger calls = %d, want 1", n)
	}
	for _, c := range rec.snapshot() {
		if strings.Contains(c.uri, "/v1/tenants/") {
			t.Errorf("platform detail called tenant endpoint: %s %s", c.method, c.uri)
		}
		if strings.Contains(c.uri, "/v1/platform/llm/tenants/TEN-1/usage") || strings.Contains(c.uri, "/v1/platform/llm/tenants/TEN-1/ledger") {
			if c.cookie != "sid=ui-cookie" {
				t.Errorf("platform cost request missing cookie header: %+v", c)
			}
		}
	}
	// 返回租户概览：清下钻状态回到列表。
	if err := tt.Click("返回租户概览"); err != nil {
		t.Fatalf("click 返回租户概览: %v", err)
	}
	tt.Frame()
	if cosPlatformLlmSt.detailTenantID != "" || cosPlatformLlmSt.detailUsage != nil {
		t.Errorf("back must clear detail state: %+v", cosPlatformLlmSt)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "租户概览（只读）") || !strings.Contains(texts, "查看成本与账单") {
		t.Errorf("back must render tenants list again: %q", texts)
	}
}

// ---- 3. 平台成本视图空态 + 失败中文错误 + 重试 ----

func TestCosPlatformLlmTenantCostEmptyAndErrorRetry(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	usageHits, ledgerHits := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants":
			fmt.Fprint(w, cosTestPlatformTenantsJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/usage":
			usageHits++
			if usageHits == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, `{"detail":"secret-internal-token boom"}`)
				return
			}
			fmt.Fprint(w, `{"tenant_id":"TEN-1","tenant_name":"盛包","days":7,"totals":{"calls":0,"provider_cost_cents":0,"platform_charge_cents":0},"by":[],"wallet":null}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/ledger":
			ledgerHits++
			if ledgerHits == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, `{"detail":"secret-internal-token ledger"}`)
				return
			}
			fmt.Fprint(w, `{"tenant_id":"TEN-1","ledger":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "tenants", detailTenantID: "TEN-1", detailTenantName: "盛包"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1500).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1600)
	tt.Frame()
	cosWaitFor(t, "cost detail errored", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.detailUsageLoaded && !st.detailUsageLoading &&
			st.detailLedgerLoaded && !st.detailLedgerLoading &&
			st.detailUsageErr != "" && st.detailLedgerErr != ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"成本用量拉取失败", "重试成本用量", "成本账本拉取失败", "重试账本", "服务暂时不可用"} {
		if !strings.Contains(texts, want) {
			t.Errorf("error state missing %q; texts=%q", want, texts)
		}
	}
	for _, leak := range []string{"secret-internal-token", "http://", "HTTP 500", "500"} {
		if strings.Contains(texts, leak) {
			t.Errorf("error state leaked raw %q; texts=%q", leak, texts)
		}
	}
	// 重试成本用量。
	if err := tt.Click("重试成本用量"); err != nil {
		t.Fatalf("click 重试成本用量: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "usage retried ok", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.detailUsageLoaded && !st.detailUsageLoading && st.detailUsageErr == "" && st.detailUsage != nil
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"供应商成本 ¥0.00", "平台收费 ¥0.00", "该时段暂无用量分项数据。", "尚未创建钱包。"} {
		if !strings.Contains(texts, want) {
			t.Errorf("empty usage state missing %q; texts=%q", want, texts)
		}
	}
	// 重试账本。
	if err := tt.Click("重试账本"); err != nil {
		t.Fatalf("click 重试账本: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "ledger retried ok", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.detailLedgerLoaded && !st.detailLedgerLoading && st.detailLedgerErr == "" && len(st.detailLedger) == 0
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "暂无账本记录。") {
		t.Errorf("empty ledger state missing 暂无账本记录; texts=%q", texts)
	}
	mu.Lock()
	uh, lh := usageHits, ledgerHits
	mu.Unlock()
	if uh != 2 || lh != 2 {
		t.Errorf("retry requests: usage=%d ledger=%d, want 2/2", uh, lh)
	}
}

// ---- 4. billing 开关：二次确认 + 必填原因 + 回执 changed true/false + 零 topup ----

func TestCosPlatformLlmBillingToggleConfirmReasonFlow(t *testing.T) {
	cosResetLlmStates(t)
	rec := &cosPlatCtlRecorder{}
	var mu sync.Mutex
	billingEnabled, billingMode := false, "none"
	usageHits := 0
	putCount := 0
	putBodies := []string{}
	forbidden := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := rec.record(r)
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(r.URL.Path, "topup") || strings.HasPrefix(r.URL.Path, "/v1/tenants/") {
			forbidden = append(forbidden, r.Method+" "+r.URL.RequestURI())
		}
		curWallet := fmt.Sprintf(`{"id":"LLW-1","tenant_id":"TEN-1","kind":"prepaid","balance_cents":1000,"credit_cents":0,"credit_limit_cents":0,"reserved_cents":0,"available_cents":1000,"billing_enabled":%v,"billing_mode":%q}`, billingEnabled, billingMode)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants":
			fmt.Fprintf(w, `{"tenants":[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-01-01T00:00:00Z","wallet":%s,"virtual_keys":{"total":1,"active":1,"revoked":0},"usage_30d":{"calls":3,"input_tokens":100,"output_tokens":50,"provider_cost_cents":1234,"platform_charge_cents":500},"pending_reconciliation_leases":0}],"total":1,"limit":50,"offset":0}`, curWallet)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/usage":
			usageHits++
			fmt.Fprintf(w, `{"tenant_id":"TEN-1","tenant_name":"盛包","days":7,"since":"2026-12-31T00:00:00+00:00","until":"2027-01-07T00:00:00+00:00","totals":{"calls":3,"input_tokens":100,"output_tokens":50,"cache_read_tokens":20,"cache_write_tokens":10,"provider_cost_cents":1234,"platform_charge_cents":500},"by":[{"virtual_key_id":"LMK-1","model":"deepseek-flash","provider":"deepseek","status":"confirmed","calls":3,"input_tokens":100,"output_tokens":50,"cache_read_tokens":20,"cache_write_tokens":10,"provider_cost_cents":1234,"platform_charge_cents":500}],"wallet":%s}`, curWallet)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/ledger":
			fmt.Fprint(w, cosTestPlatformCostLedgerJSON)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/billing":
			var b map[string]any
			_ = json.Unmarshal([]byte(raw), &b)
			want, _ := b["enabled"].(bool)
			reason, _ := b["reason"].(string)
			confirm, _ := b["confirm"].(bool)
			changed := want != billingEnabled
			audit := ""
			if changed {
				billingEnabled = want
				if billingEnabled {
					billingMode = "prepaid"
				} else {
					billingMode = "none"
				}
				audit = "EVT-1"
			}
			putCount++
			putBodies = append(putBodies, raw)
			if !confirm || strings.TrimSpace(reason) == "" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				code := "LLM_BILLING_CONFIRM_REQUIRED"
				if strings.TrimSpace(reason) == "" {
					code = "LLM_BILLING_REASON_REQUIRED"
				}
				fmt.Fprintf(w, `{"code":%q,"detail":"invalid"}`, code)
				return
			}
			nw := fmt.Sprintf(`{"id":"LLW-1","tenant_id":"TEN-1","kind":"prepaid","balance_cents":1000,"credit_cents":0,"credit_limit_cents":0,"reserved_cents":0,"available_cents":1000,"billing_enabled":%v,"billing_mode":%q}`, billingEnabled, billingMode)
			fmt.Fprintf(w, `{"tenant_id":"TEN-1","billing_enabled":%v,"billing_mode":%q,"changed":%v,"wallet":%s,"audit_event_id":%q}`, billingEnabled, billingMode, changed, nw, audit)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	plat.client.cookie = "sid=bill-cookie"
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "tenants"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1500).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1600)
	tt.Frame()
	cosWaitFor(t, "tenants loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.tenantsLoaded && !st.tenantsLoading
	})
	tt.Frame()
	if err := tt.Click("查看成本与账单"); err != nil {
		t.Fatalf("click 查看成本与账单: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "detail loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.detailUsageLoaded && !st.detailUsageLoading &&
			st.detailLedgerLoaded && !st.detailLedgerLoading && st.detailBillingKnown
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "当前状态：仅记账，不向租户收费") {
		t.Fatalf("detail billing status = %q", texts)
	}
	if _, ok := tt.Find("开启向租户收费"); !ok {
		t.Fatalf("missing 开启向租户收费 toggle")
	}
	// 1) 点击切换只进确认态，不发 PUT。
	if err := tt.Click("开启向租户收费"); err != nil {
		t.Fatalf("click toggle: %v", err)
	}
	tt.Frame()
	if putCount != 0 {
		t.Fatalf("first click must not PUT, count=%d", putCount)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"确认开启向租户收费？", "变更原因（必填，≤300 字）", "确认开启", "取消"} {
		if !strings.Contains(texts, want) {
			t.Errorf("confirm state missing %q; texts=%q", want, texts)
		}
	}
	// 2) 取消：不发请求并回到按钮态。
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if putCount != 0 {
		t.Fatalf("cancel must not PUT, count=%d", putCount)
	}
	if cosPlatformLlmSt.detailBillingEditing || cosPlatformLlmSt.detailBillingReason != "" {
		t.Errorf("cancel must clear editing/reason: %+v", cosPlatformLlmSt)
	}
	if _, ok := tt.Find("确认开启"); ok {
		t.Errorf("cancel must leave confirm state")
	}
	// 3) 再次打开确认态，缺原因点确认 → 零请求 + 中文提示。
	if err := tt.Click("开启向租户收费"); err != nil {
		t.Fatalf("click toggle again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认开启"); err != nil {
		t.Fatalf("click 确认开启 without reason: %v", err)
	}
	tt.Frame()
	if putCount != 0 {
		t.Fatalf("missing reason must not PUT, count=%d", putCount)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "请填写修改租户计费开关的原因") {
		t.Errorf("missing reason error not shown: %q", texts)
	}
	// 4) 填写原因 → 确认 → PUT + 回读刷新 + changed=true 中文回执。
	mu.Lock()
	beforeHits := usageHits
	mu.Unlock()
	cosPlatformLlmSt.detailBillingReason = "试运行计费"
	tt.Frame()
	if err := tt.Click("确认开启"); err != nil {
		t.Fatalf("click 确认开启 with reason: %v", err)
	}
	cosWaitFor(t, "PUT billing", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return putCount == 1
	})
	cosWaitFor(t, "usage re-read after billing", func() bool {
		st := cosPlatformLlmSt
		mu.Lock()
		h := usageHits
		mu.Unlock()
		return h > beforeHits && st != nil && st.detailUsageLoaded && !st.detailUsageLoading &&
			st.detailUsage != nil && st.detailUsage.Wallet != nil && st.detailUsage.Wallet.BillingEnabled
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"已开启向租户收费（预付费）",
		"已写审计（EVT-1）",
		"未改余额、未扣费",
		"当前状态：已开启向租户收费（预付费）",
		"关闭向租户收费",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("changed=true receipt/state missing %q; texts=%q", want, texts)
		}
	}
	// 5) 同值幂等 changed=false：后端已被并发改成关闭，UI 还显示开启；点关闭提交 → changed=false 回执。
	mu.Lock()
	billingEnabled, billingMode = false, "none"
	mu.Unlock()
	tt.Frame()
	if err := tt.Click("关闭向租户收费"); err != nil {
		t.Fatalf("click 关闭向租户收费: %v", err)
	}
	tt.Frame()
	cosPlatformLlmSt.detailBillingReason = "关闭收费"
	tt.Frame()
	if err := tt.Click("确认关闭"); err != nil {
		t.Fatalf("click 确认关闭: %v", err)
	}
	cosWaitFor(t, "PUT billing same-value", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return putCount == 2
	})
	cosWaitFor(t, "usage re-read after changed=false", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.detailUsageLoaded && !st.detailUsageLoading &&
			st.detailUsage != nil && st.detailUsage.Wallet != nil && !st.detailUsage.Wallet.BillingEnabled
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"无需变更", "changed=false", "未写审计", "仅记账，不向租户收费"} {
		if !strings.Contains(texts, want) {
			t.Errorf("changed=false receipt missing %q; texts=%q", want, texts)
		}
	}
	// 请求核对：2 次 PUT，body 含 confirm=true 与原因；头带 cookie；无任何 topup/租户端点调用。
	mu.Lock()
	bodies := append([]string(nil), putBodies...)
	fb := append([]string(nil), forbidden...)
	mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("PUT bodies = %v", bodies)
	}
	for i, wantReason := range []string{"试运行计费", "关闭收费"} {
		var b map[string]any
		_ = json.Unmarshal([]byte(bodies[i]), &b)
		if b["confirm"] != true || b["reason"] != wantReason {
			t.Errorf("PUT[%d] body = %v, want confirm=true reason=%s", i, b, wantReason)
		}
	}
	if len(fb) != 0 {
		t.Errorf("billing flow must not call topup/tenant endpoints: %v", fb)
	}
	puts := 0
	for _, c := range rec.snapshot() {
		if c.method == http.MethodPut && c.uri == "/v1/platform/llm/tenants/TEN-1/billing" {
			puts++
			if c.contentType != "application/json" || c.cookie != "sid=bill-cookie" {
				t.Errorf("PUT headers wrong: %+v", c)
			}
		}
		if strings.Contains(c.uri, "/v1/tenants/") || strings.Contains(c.uri, "topup") {
			t.Errorf("must not call tenant/topup endpoint: %+v", c)
		}
	}
	if puts != 2 {
		t.Errorf("PUT requests = %d, want 2", puts)
	}
}

// ---- 5. billing 错误 code 中文映射 ----

func TestCosPlatformLlmBillingErrorCodesChinese(t *testing.T) {
	cases := []struct {
		status  int
		body    string
		wantSub string
		bad     string
	}{
		{422, `{"code":"LLM_BILLING_CONFIRM_REQUIRED","detail":"需要二次确认"}`, "二次确认", "LLM_BILLING_CONFIRM_REQUIRED"},
		{422, `{"code":"LLM_BILLING_REASON_REQUIRED","detail":"原因不能为空"}`, "请填写修改租户计费开关的原因", "LLM_BILLING_REASON_REQUIRED"},
		{404, `{"code":"TENANT_NOT_FOUND","title":"租户不存在","detail":"租户不存在"}`, "未找到对应租户", "TENANT_NOT_FOUND"},
		{403, `{"code":"PLATFORM_ADMIN_ONLY","detail":"仅平台管理员"}`, "仅平台管理员可操作", "PLATFORM_ADMIN_ONLY"},
		{422, `{"detail":[{"type":"string_type","msg":"Input should be a valid string"}]}`, "请填写文本", "Input should be"},
	}
	for _, c := range cases {
		err := cosLlmGatewayErr(c.status, []byte(c.body))
		msg := cosPlatformLlmBillingErrText(err.Error())
		if !strings.Contains(msg, c.wantSub) {
			t.Errorf("status %d body %s → %q, want contains %q", c.status, c.body, msg, c.wantSub)
		}
		if strings.Contains(msg, c.bad) {
			t.Errorf("status %d leaked raw %q in %q", c.status, c.bad, msg)
		}
		if strings.Contains(msg, "HTTP 4") {
			t.Errorf("status %d kept raw HTTP status in %q", c.status, msg)
		}
		// 全局 cosHumanErrorText 也按 code 中文（422 dict + 404 known code）。
		human := cosHumanErrorText(err.Error())
		for _, bad := range []string{"LLM_BILLING_", "TENANT_NOT_FOUND", "PLATFORM_ADMIN_ONLY", "Input should be"} {
			if strings.Contains(human, bad) {
				t.Errorf("cosHumanErrorText leaked %q in %q (input=%q)", bad, human, err.Error())
			}
		}
	}
	// 纯函数回执：changed=true 开/关 + changed=false。
	if got := cosPlatformLlmBillingReceipt(&cosPlatformLlmBillingResult{BillingEnabled: true, BillingMode: "prepaid", Changed: true, AuditEventID: "EVT-9"}); !strings.Contains(got, "已开启向租户收费（预付费）") || !strings.Contains(got, "EVT-9") {
		t.Errorf("receipt enabled = %q", got)
	}
	if got := cosPlatformLlmBillingReceipt(&cosPlatformLlmBillingResult{BillingEnabled: false, BillingMode: "none", Changed: true, AuditEventID: "EVT-10"}); !strings.Contains(got, "已关闭向租户收费") || !strings.Contains(got, "仅记账，不向租户收费") {
		t.Errorf("receipt disabled = %q", got)
	}
	if got := cosPlatformLlmBillingReceipt(&cosPlatformLlmBillingResult{BillingEnabled: false, BillingMode: "none", Changed: false}); !strings.Contains(got, "无需变更") || !strings.Contains(got, "changed=false") || !strings.Contains(got, "未写审计") {
		t.Errorf("receipt changed=false = %q", got)
	}
}

// ---- 5b. 平台成本端点 403 PLATFORM_ADMIN_ONLY → 中文错误（不露英文 code） ----

func TestCosPlatformLlmCostEndpoint403Chinese(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"code":"PLATFORM_ADMIN_ONLY","title":"仅平台管理员","detail":"仅平台管理员可访问"}`)
	}))
	defer srv.Close()

	c := &cosClient{role: "owner", platform: false, base: srv.URL, hc: srv.Client(), tenant: "TEN-1"}
	if _, err := c.cosPlatformLlmCostUsage("TEN-1", 7); err == nil {
		t.Fatal("usage 403 must error")
	}
	if _, err := c.cosPlatformLlmCostLedger("TEN-1", 50, ""); err == nil {
		t.Fatal("ledger 403 must error")
	}
	if _, err := c.cosPlatformLlmSetBilling("TEN-1", true, "x"); err == nil {
		t.Fatal("billing 403 must error")
	}
	// UI 错误行读法：cosHumanErrorText / billing 专用映射均给中文，不露 code。
	for _, call := range []func() error{
		func() error { _, err := c.cosPlatformLlmCostUsage("TEN-1", 7); return err },
		func() error { _, err := c.cosPlatformLlmCostLedger("TEN-1", 50, ""); return err },
		func() error { _, err := c.cosPlatformLlmSetBilling("TEN-1", true, "x"); return err },
	} {
		err := call()
		for _, got := range []string{cosHumanErrorText("成本用量拉取失败：" + err.Error()), "修改计费开关失败：" + cosPlatformLlmBillingErrText(err.Error())} {
			if !strings.Contains(got, "仅平台管理员可操作") {
				t.Errorf("403 mapped = %q, want 仅平台管理员可操作", got)
			}
			if strings.Contains(got, "PLATFORM_ADMIN_ONLY") || strings.Contains(got, "HTTP 403") {
				t.Errorf("403 leaked raw code/status: %q", got)
			}
		}
	}
}

// ---- 6. UI 错误 code 中文：PUT 返回 422 原因必填 / 404 租户不存在 / 403 无权 ----

func TestCosPlatformLlmBillingPutErrorChineseInUI(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	status, respBody := 0, ""
	putCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants":
			fmt.Fprint(w, cosTestPlatformTenantsJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/usage":
			fmt.Fprint(w, cosTestPlatformCostUsageJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/ledger":
			fmt.Fprint(w, cosTestPlatformCostLedgerJSON)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/billing":
			mu.Lock()
			putCount++
			st, rb := status, respBody
			mu.Unlock()
			w.WriteHeader(st)
			fmt.Fprint(w, rb)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "tenants", detailTenantID: "TEN-1", detailTenantName: "盛包"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1500).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1600)
	tt.Frame()
	cosWaitFor(t, "detail loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.detailUsageLoaded && !st.detailUsageLoading && st.detailBillingKnown
	})
	tt.Frame()

	cases := []struct {
		status  int
		body    string
		wantSub string
		bad     string
	}{
		{422, `{"code":"LLM_BILLING_REASON_REQUIRED","detail":"原因为空"}`, "请填写修改租户计费开关的原因", "LLM_BILLING_REASON_REQUIRED"},
		{422, `{"code":"LLM_BILLING_CONFIRM_REQUIRED","detail":"需要二次确认"}`, "二次确认", "LLM_BILLING_CONFIRM_REQUIRED"},
		{404, `{"code":"TENANT_NOT_FOUND","title":"租户不存在","detail":"租户不存在"}`, "未找到对应租户", "TENANT_NOT_FOUND"},
		{403, `{"code":"PLATFORM_ADMIN_ONLY","detail":"仅平台管理员"}`, "仅平台管理员可操作", "PLATFORM_ADMIN_ONLY"},
	}
	for i, c := range cases {
		mu.Lock()
		status, respBody = c.status, c.body
		mu.Unlock()
		// 每次重新进入确认态并填原因提交。
		tt.Frame()
		if _, ok := tt.Find("取消"); ok {
			_ = tt.Click("取消")
			tt.Frame()
		}
		if _, ok := tt.Find("开启向租户收费"); ok {
			if err := tt.Click("开启向租户收费"); err != nil {
				t.Fatalf("case %d click toggle: %v", i, err)
			}
			tt.Frame()
		}
		cosPlatformLlmSt.detailBillingReason = "测试原因"
		tt.Frame()
		before := putCount
		if err := tt.Click("确认开启"); err != nil {
			t.Fatalf("case %d click 确认开启: %v", i, err)
		}
		cosWaitFor(t, fmt.Sprintf("PUT error case %d", i), func() bool {
			mu.Lock()
			defer mu.Unlock()
			return putCount == before+1
		})
		cosWaitFor(t, fmt.Sprintf("billing error shown %d", i), func() bool {
			st := cosPlatformLlmSt
			return st != nil && !st.detailBillingBusy && st.detailBillingErr != ""
		})
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, c.wantSub) {
			t.Errorf("case %d missing %q; texts=%q", i, c.wantSub, texts)
		}
		for _, leak := range []string{c.bad, "LLM_BILLING_", "TENANT_NOT_FOUND", "PLATFORM_ADMIN_ONLY", "HTTP 4"} {
			if strings.Contains(texts, leak) {
				t.Errorf("case %d leaked %q; texts=%q", i, leak, texts)
			}
		}
	}
}

// ---- 7. 租户自己的页面：无平台入口/开关/成本；非平台零平台请求 ----

func TestCosLlmGatewayTenantPageNoPlatformCostOrBillingToggle(t *testing.T) {
	for _, role := range []string{"owner", "ops", "viewer"} {
		t.Run(role, func(t *testing.T) {
			cosResetLlmStates(t)
			var platformHits int32
			var mu sync.Mutex
			var paths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				mu.Lock()
				paths = append(paths, r.Method+" "+r.URL.RequestURI())
				mu.Unlock()
				if strings.HasPrefix(r.URL.Path, "/v1/platform/") {
					atomic.AddInt32(&platformHits, 1)
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprint(w, `{"code":"PLATFORM_ADMIN_ONLY","detail":"仅平台管理员"}`)
					return
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
					fmt.Fprint(w, `{"keys":[]}`)
				case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/wallet":
					fmt.Fprint(w, `{"wallet":{"id":"LLW-1","tenant_id":"TEN-1","kind":"prepaid","balance_cents":100,"available_cents":100,"billing_enabled":false,"billing_mode":"none"}}`)
				case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/usage":
					fmt.Fprint(w, `{"days":7,"totals":{"calls":1,"input_tokens":10,"output_tokens":5,"platform_charge_cents":0},"by":[],"wallet":{"id":"LLW-1","billing_enabled":false}}`)
				case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/ledger":
					fmt.Fprint(w, `{"ledger":[]}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			panel := llmPanel(role, false, srv.URL, srv.Client(), "TEN-1")
			cosLlmGatewaySt = &cosLlmGatewayState{tab: "wallet"}
			a := &App{}
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Width(1000).Height(900).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
			}, 1020, 1200)
			tt.Frame()
			cosWaitFor(t, "wallet loaded", func() bool {
				st := cosLlmGatewaySt
				return st != nil && st.walletLoaded && !st.walletLoading
			})
			tt.Frame()
			texts := strings.Join(tt.Texts(), "\n")
			for _, forbidden := range []string{"开启向租户收费", "关闭向租户收费", "确认开启", "确认关闭", "供应商成本", "平台视图", "租户计费开关"} {
				if strings.Contains(texts, forbidden) {
					t.Errorf("role %s tenant page leaked %q; texts=%q", role, forbidden, texts)
				}
			}
			if err := tt.Click("账本"); err != nil {
				t.Fatalf("click 账本: %v", err)
			}
			tt.Frame()
			cosWaitFor(t, "ledger loaded", func() bool {
				st := cosLlmGatewaySt
				return st != nil && st.ledgerLoaded && !st.ledgerLoading
			})
			tt.Frame()
			texts = strings.Join(tt.Texts(), "\n")
			for _, forbidden := range []string{"开启向租户收费", "关闭向租户收费", "供应商成本", "平台视图"} {
				if strings.Contains(texts, forbidden) {
					t.Errorf("role %s tenant ledger leaked %q; texts=%q", role, forbidden, texts)
				}
			}
			if got := atomic.LoadInt32(&platformHits); got != 0 {
				t.Errorf("role %s tenant page made %d platform requests", role, got)
			}
			mu.Lock()
			ps := append([]string(nil), paths...)
			mu.Unlock()
			for _, p := range ps {
				if strings.HasPrefix(p, "GET /v1/platform/") || strings.Contains(p, "/v1/platform/") {
					t.Errorf("role %s called platform endpoint: %s", role, p)
				}
			}
		})
	}
}

// non-platform 直接渲染平台 LLM tab：无权限提示 + 零请求 + 无 billing 开关。
func TestCosPlatformLlmTabNonPlatformDeniedNoRequest(t *testing.T) {
	cosResetLlmStates(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()

	non := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "tenants", detailTenantID: "TEN-1", detailTenantName: "盛包"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformLlmTab(c, non, themeLightForTest()) })
	}, 1020, 800)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "仅平台管理员") {
		t.Errorf("non-platform direct platform tab must show permission hint: %q", texts)
	}
	if strings.Contains(texts, "开启向租户收费") || strings.Contains(texts, "关闭向租户收费") || strings.Contains(texts, "供应商成本") {
		t.Errorf("non-platform leaked platform controls: %q", texts)
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("non-platform direct platform tab made %d requests", got)
	}
}

// ---- 8. 控制台 drill-in 只读上下文：平台专用 usage/ledger、只读锁写、无 billing 开关 ----

func TestCosConsoleDrillLlmGatewayReadOnlyUsesPlatformCostEndpoints(t *testing.T) {
	cosResetLlmStates(t)
	cosResetConsoleDrillState(t)
	cosResetPlatformAdminState(t)
	defer withConsoleURL("platform-admin", true)()
	rec := &cosPlatCtlRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-12-29T01:00:00Z"},{"id":"TEN-2","name":"无人车","status":"active","created_at":"2026-12-29T01:00:00Z"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/usage":
			fmt.Fprint(w, cosTestPlatformCostUsageJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-1/ledger":
			fmt.Fprint(w, cosTestPlatformCostLedgerJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-2/usage":
			fmt.Fprint(w, `{"tenant_id":"TEN-2","tenant_name":"无人车","days":7,"totals":{"calls":7,"input_tokens":700,"output_tokens":70,"cache_read_tokens":0,"cache_write_tokens":0,"provider_cost_cents":9900,"platform_charge_cents":100},"by":[],"wallet":{"id":"LLW-2","tenant_id":"TEN-2","kind":"prepaid","balance_cents":200,"available_cents":200,"billing_enabled":true,"billing_mode":"postpaid"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants/TEN-2/ledger":
			fmt.Fprint(w, `{"tenant_id":"TEN-2","ledger":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"keys":[{"id":"LMK-1","name":"默认密钥","key":"llmk_aaaa…bbbb","status":"active"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-2/llm/keys":
			fmt.Fprint(w, `{"keys":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/leases":
			fmt.Fprint(w, `{"leases":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-2/llm/leases":
			fmt.Fprint(w, `{"leases":[]}`)
		case strings.HasPrefix(r.URL.Path, "/v1/tenants/") && strings.Contains(r.URL.Path, "/llm/"):
			// 平台只读下钻不得复用租户 usage/ledger/wallet 端点。
			t.Errorf("platform drill-in must not call tenant LLM endpoint: %s %s", r.Method, r.URL.RequestURI())
			fmt.Fprint(w, `{"keys":[],"ledger":[],"leases":[],"wallet":null,"totals":{"calls":0},"by":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-1", Name: "盛包"})
	s := &cosPanel{client: &cosClient{platform: true, role: "owner", base: srv.URL, hc: srv.Client(), tenant: "", tenantName: "", cookie: "sid=drill-cookie"}, section: cosSecLlmGateway, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1100).Children(func() {
			a.cosConsoleDrillBar(c, s, themeLightForTest())
			a.cosLlmGatewayContent(c, s, themeLightForTest())
		})
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "drill llm keys loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.tenant == "TEN-1" && st.keysLoaded && !st.keysLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "平台管理员只读视图") {
		t.Errorf("drill-in read-only hint missing: %q", texts)
	}
	for _, forbidden := range []string{"生成默认密钥", "签发密钥", "吊销", "充值", "开启向租户收费", "关闭向租户收费", "确认开启"} {
		if strings.Contains(texts, forbidden) {
			t.Errorf("drill-in read-only leaked write control %q: %q", forbidden, texts)
		}
	}
	// 钱包与用量：平台专用 usage（含供应商成本）。
	if err := tt.Click("钱包与用量"); err != nil {
		t.Fatalf("click 钱包与用量: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "drill llm wallet loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.walletLoaded && !st.walletLoading && st.platformUsage != nil
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"近 7 天成本与用量（平台视图）",
		"供应商成本 ¥12.34",
		"平台收费 ¥5.00",
		"调用 3",
		"输入 100 tokens",
		"输出 50 tokens",
		"缓存读 20 / 缓存写 10 tokens",
		"余额 ¥10.00",
		"仅记账，不向租户收费",
		"平台管理员只读视图",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("drill wallet platform view missing %q; texts=%q", want, texts)
		}
	}
	// 账本：平台专用 ledger（含供应商成本/trace_id）。
	if err := tt.Click("账本"); err != nil {
		t.Fatalf("click 账本: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "drill llm ledger loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.ledgerLoaded && !st.ledgerLoading && len(st.platformLedger) == 1
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"供应商成本 ¥12.34", "平台收费 ¥5.00", "追踪号 TRACE-1", "计费 仅记账"} {
		if !strings.Contains(texts, want) {
			t.Errorf("drill ledger platform view missing %q; texts=%q", want, texts)
		}
	}
	// 请求路径核对：平台 usage/ledger 被调；租户 usage/ledger/wallet 从未被调；无任何写请求。
	for _, c := range rec.snapshot() {
		if c.method != http.MethodGet {
			t.Errorf("drill-in read-only made non-GET request: %s %s", c.method, c.uri)
		}
		if strings.Contains(c.uri, "/v1/tenants/TEN-1/llm/usage") || strings.Contains(c.uri, "/v1/tenants/TEN-1/llm/ledger") || strings.Contains(c.uri, "/v1/tenants/TEN-1/llm/wallet") {
			t.Errorf("drill-in reused tenant cost endpoint: %s %s", c.method, c.uri)
		}
	}
	if n := rec.countMethodURI("GET", "/v1/platform/llm/tenants/TEN-1/usage?days=7"); n != 1 {
		t.Errorf("drill platform usage hits = %d, want 1", n)
	}
	if n := rec.countMethodURI("GET", "/v1/platform/llm/tenants/TEN-1/ledger?limit=50"); n != 1 {
		t.Errorf("drill platform ledger hits = %d, want 1", n)
	}
	// 切目标租户：清旧数据、按新租户拉平台端点、状态刷新为新租户。
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-2", Name: "无人车"})
	tt.Frame()
	cosWaitFor(t, "drill switched to TEN-2 ledger", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.tenant == "TEN-2" && st.ledgerLoaded && !st.ledgerLoading &&
			rec.countMethodURI("GET", "/v1/platform/llm/tenants/TEN-2/ledger?limit=50") == 1
	})
	if err := tt.Click("钱包与用量"); err != nil {
		t.Fatalf("click 钱包与用量 after switch: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "drill switched to TEN-2 wallet", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.walletLoaded && !st.walletLoading && st.platformUsage != nil && st.platformUsage.TenantID == "TEN-2"
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"调用 7", "供应商成本 ¥99.00", "平台收费 ¥1.00", "已开启向租户收费（后付费）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("switched TEN-2 platform view missing %q; texts=%q", want, texts)
		}
	}
	if strings.Contains(texts, "供应商成本 ¥12.34") {
		t.Errorf("switched tenant must not keep TEN-1 cost: %q", texts)
	}
}

// ---- 9. 平台 LLM 模型/路由/上游/租户列表改表格（表头 + 数据行 + 不露原始状态码） ----

func TestCosPlatformLlmTablesForModelsRoutesUpstreamTenants(t *testing.T) {
	cosResetLlmStates(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/models":
			fmt.Fprint(w, `{"models":[{"id":"M-1","provider":"deepseek","model_id":"deepseek-v4-pro","alias":"chat-fast","cost_input_cents_per_1m":132,"cost_output_cents_per_1m":396,"cost_cache_read_cents_per_1m":66,"cost_cache_write_cents_per_1m":132,"context_window":128000,"status":"active","revision":2}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/routes":
			fmt.Fprint(w, `{"routes":[{"id":"R-1","alias":"chat-fast","purpose":"对话","candidates":["deepseek/deepseek-v4-pro","deepseek/deepseek-flash"],"failover_max":1,"revision":2}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/upstream-keys":
			fmt.Fprint(w, `{"upstream_keys":[{"id":"UK-1","provider":"deepseek","base_url":"https://api.deepseek.com/v1","region":"cn","status":"active","configured":true,"updated_at":"2026-12-31T00:00:00Z"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants":
			fmt.Fprint(w, cosTestPlatformTenantsJSON)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	a := &App{}
	cases := []struct {
		tab  string
		want []string
	}{
		{"models", []string{
			"现有模型", "1 个", "模型", "供应商", "上下文", "成本（分/百万 token）", "版本", "状态", "操作",
			"chat-fast", "模型 deepseek-v4-pro", "deepseek", "128,000", "输入 ¥1.32 · 输出 ¥3.96",
			"缓存读 ¥0.66 · 缓存写 ¥1.32", "r2", "启用", "编辑",
		}},
		{"routes", []string{
			"现有路由", "1 条", "别名", "用途", "候选（主备顺序）", "最大切换", "版本", "操作",
			"chat-fast", "对话", "deepseek/deepseek-v4-pro → deepseek/deepseek-flash", "r2", "编辑",
		}},
		{"upstream", []string{
			"上游密钥", "1 个", "供应商", "状态", "地址 / 区域", "更新时间", "操作",
			"deepseek", "启用", "已配置", "base_url https://api.deepseek.com/v1", "区域 cn", "停用",
		}},
		{"tenants", []string{
			"租户列表", "共 1 个", "租户", "钱包", "密钥", "近30天", "操作",
			"盛包", "余额 ¥10.00", "仅记账，不向租户收费", "1 个", "启用 1",
			"调用 3", "成本 ¥12.34", "查看成本与账单",
		}},
	}
	for _, tc := range cases {
		cosLlmGatewaySt = nil
		cosPlatformLlmSt = &cosPlatformLlmState{tab: tc.tab}
		cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1200).Children(func() {
				a.cosPlatformAdminContent(c, plat, themeLightForTest())
			})
		}, 1120, 1220)
		tt.Frame()
		cosWaitFor(t, "llm "+tc.tab+" loaded", func() bool {
			st := cosPlatformLlmSt
			if st == nil {
				return false
			}
			switch tc.tab {
			case "models":
				return st.modelsLoaded && !st.modelsLoading && len(st.models) == 1
			case "routes":
				return st.routesLoaded && !st.routesLoading && len(st.routes) == 1
			case "upstream":
				return st.upstreamLoaded && !st.upstreamLoading && len(st.upstream) == 1
			default:
				return st.tenantsLoaded && !st.tenantsLoading && len(st.tenants) == 1
			}
		})
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range tc.want {
			if !strings.Contains(texts, want) {
				t.Errorf("%s tab missing %q; texts=%q", tc.tab, want, texts)
			}
		}
	}
}
