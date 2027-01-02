package app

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

func cosResetLlmStates(t *testing.T) {
	t.Helper()
	oldG, oldP, oldA := cosLlmGatewaySt, cosPlatformLlmSt, cosPlatformAdminSt
	cosLlmGatewaySt, cosPlatformLlmSt, cosPlatformAdminSt = nil, nil, nil
	t.Cleanup(func() { cosLlmGatewaySt, cosPlatformLlmSt, cosPlatformAdminSt = oldG, oldP, oldA })
}

type llmCall struct {
	method string
	path   string
	body   string
}

type llmRecorder struct {
	mu    sync.Mutex
	calls []llmCall
}

func (m *llmRecorder) record(r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	m.calls = append(m.calls, llmCall{r.Method, r.URL.RequestURI(), string(raw)})
	m.mu.Unlock()
}

func (m *llmRecorder) snapshot() []llmCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]llmCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func (m *llmRecorder) onlyPaths() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.calls))
	for _, c := range m.calls {
		out = append(out, c.method+" "+c.path)
	}
	return out
}

func llmPanel(role string, platform bool, base string, hc *http.Client, tenant string) *cosPanel {
	return &cosPanel{
		client: &cosClient{role: role, platform: platform, base: base, hc: hc, tenant: tenant},
		prefix: "cosm-",
	}
}

// ---- 1. 租户客户端路径/body 钉死 ----

func TestCosLlmGatewayClientPathsAndBodies(t *testing.T) {
	rec := &llmRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"keys":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"id":"LMK-1","raw_key":"llmk_secret","key":"llmk_abcd…wxyz","status":"active"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/llm/keys/default":
			fmt.Fprint(w, `{"id":"LMK-DEF","tenant_id":"TEN-1","name":"默认密钥","raw_key":"llmk_def_secret","key":"llmk_defg…wxyz","status":"active","allow_models":["chat-fast","chat-smart"],"rpm_limit":0,"tpm_limit":0,"concurrency_limit":0,"spend_cap_cents":0,"data_residency":"","billing_mode":"prepaid","wallet":{"id":"LLW-1","balance_cents":0,"billing_enabled":false,"billing_mode":"none"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/llm/keys/LMK-1/revoke":
			fmt.Fprint(w, `{"id":"LMK-1","key":"llmk_abcd…wxyz","status":"revoked"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/wallet":
			fmt.Fprint(w, `{"wallet":null}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/llm/wallet/topup":
			fmt.Fprint(w, `{"wallet":{"id":"LLW-1","balance_cents":5000}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/usage":
			fmt.Fprint(w, `{"days":7,"totals":{"calls":0},"by":[],"wallet":null}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/ledger":
			fmt.Fprint(w, `{"ledger":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/leases":
			fmt.Fprint(w, `{"leases":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-1"}
	if _, err := c.cosLlmGatewayKeys("TEN-1"); err != nil {
		t.Fatalf("keys: %v", err)
	}
	if _, err := c.cosLlmGatewayCreateKey("TEN-1", map[string]any{"name": "k"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := c.cosLlmGatewayCreateDefaultKey("TEN-1", ""); err != nil {
		t.Fatalf("create default: %v", err)
	}
	if err := c.cosLlmGatewayRevokeKey("TEN-1", "LMK-1"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := c.cosLlmGatewayWallet("TEN-1"); err != nil {
		t.Fatalf("wallet: %v", err)
	}
	if _, err := c.cosLlmGatewayTopup("TEN-1", 5000, "测试"); err != nil {
		t.Fatalf("topup: %v", err)
	}
	if _, err := c.cosLlmGatewayUsage("TEN-1", 7); err != nil {
		t.Fatalf("usage: %v", err)
	}
	if _, err := c.cosLlmGatewayLedger("TEN-1", 50); err != nil {
		t.Fatalf("ledger: %v", err)
	}
	if _, err := c.cosLlmGatewayLeases("TEN-1", 50); err != nil {
		t.Fatalf("leases: %v", err)
	}

	got := rec.onlyPaths()
	want := []string{
		"GET /v1/tenants/TEN-1/llm/keys",
		"POST /v1/tenants/TEN-1/llm/keys",
		"POST /v1/tenants/TEN-1/llm/keys/default",
		"POST /v1/tenants/TEN-1/llm/keys/LMK-1/revoke",
		"GET /v1/tenants/TEN-1/llm/wallet",
		"POST /v1/tenants/TEN-1/llm/wallet/topup",
		"GET /v1/tenants/TEN-1/llm/usage?days=7",
		"GET /v1/tenants/TEN-1/llm/ledger?limit=50",
		"GET /v1/tenants/TEN-1/llm/leases?limit=50",
	}
	if len(got) != len(want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	// 充值 body：amount_cents 整数 + reason。
	all := rec.snapshot()
	for _, c := range all {
		if c.path == "/v1/tenants/TEN-1/llm/wallet/topup" {
			var b map[string]any
			_ = json.Unmarshal([]byte(c.body), &b)
			if b["amount_cents"] != float64(5000) || b["reason"] != "测试" {
				t.Errorf("topup body = %v", b)
			}
		}
		if c.path == "/v1/tenants/TEN-1/llm/keys/default" {
			var b map[string]any
			_ = json.Unmarshal([]byte(c.body), &b)
			if len(b) != 0 {
				t.Errorf("default key body = %v, want empty", b)
			}
		}
	}
}

// ---- 2. 写权限矩阵 ----

func TestCosLlmGatewayCanWriteMatrix(t *testing.T) {
	for _, c := range []struct {
		role     string
		platform bool
		want     bool
	}{
		{"owner", false, true},
		{"ops", false, true},
		{"viewer", false, false},
		{"owner", true, false}, // 平台管理员经控制台 drill-in 只读
		{"ops", true, false},
	} {
		p := llmPanel(c.role, c.platform, "http://x", http.DefaultClient, "TEN-1")
		if got := cosLlmGatewayCanWrite(p); got != c.want {
			t.Errorf("canWrite(%s, platform=%v) = %v, want %v", c.role, c.platform, got, c.want)
		}
	}
}

// ---- 3. viewer 只读：无写按钮、只发 GET ----

func TestCosLlmGatewayViewerReadOnly(t *testing.T) {
	cosResetLlmStates(t)
	var writes int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet {
			atomic.AddInt32(&writes, 1)
		}
		switch {
		case r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"keys":[{"id":"LMK-1","name":"k","key":"llmk_abcd…wxyz","status":"active"}]}`)
		case r.URL.Path == "/v1/tenants/TEN-1/llm/wallet":
			fmt.Fprint(w, `{"wallet":{"id":"LLW-1","balance_cents":100,"billing_enabled":false}}`)
		case r.URL.Path == "/v1/tenants/TEN-1/llm/usage":
			fmt.Fprint(w, `{"days":7,"totals":{"calls":1,"input_tokens":10,"output_tokens":5,"platform_charge_cents":0},"by":[],"wallet":null}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := llmPanel("viewer", false, srv.URL, srv.Client(), "TEN-1")
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "keys loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.keysLoaded && !st.keysLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, forbidden := range []string{"生成默认密钥", "确认生成", "签发密钥", "确认签发", "吊销", "充值", "高级选项"} {
		if strings.Contains(texts, forbidden) {
			t.Errorf("viewer render leaked write label %q: %q", forbidden, texts)
		}
	}
	if !strings.Contains(texts, "只读视图") {
		t.Errorf("viewer render missing read-only notice: %q", texts)
	}
	// 切到 wallet tab 确认充值按钮也不出现。
	if err := tt.Click("钱包与用量"); err != nil {
		t.Fatalf("click wallet tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "wallet loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.walletLoaded && !st.walletLoading
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "充值") {
		t.Errorf("viewer wallet tab leaked 充值: %q", texts)
	}
	if atomic.LoadInt32(&writes) != 0 {
		t.Errorf("viewer made %d non-GET requests", writes)
	}
}

// ---- 4. owner 写：二次确认后才发 POST ----

func TestCosLlmGatewayOwnerDoubleConfirm(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	var postCount int
	var postBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"keys":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			postCount++
			postBody = string(raw)
			mu.Unlock()
			fmt.Fprint(w, `{"id":"LMK-NEW","name":"测试密钥","raw_key":"llmk_raw_secret","key":"llmk_abcd…wxyz","status":"active"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "keys loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.keysLoaded && !st.keysLoading
	})
	cosLlmGatewaySt.newName = "测试密钥"
	tt.Frame()
	if err := tt.Click("高级选项（自定义签发）"); err != nil {
		t.Fatalf("click 高级选项: %v", err)
	}
	tt.Frame()
	if err := tt.Click("签发密钥"); err != nil {
		t.Fatalf("click 签发密钥: %v", err)
	}
	tt.Frame()
	mu.Lock()
	if postCount != 0 {
		t.Fatalf("first click must not POST, count=%d", postCount)
	}
	mu.Unlock()
	if err := tt.Click("确认签发"); err != nil {
		t.Fatalf("click 确认签发: %v", err)
	}
	cosWaitFor(t, "POST /keys", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return postCount == 1
	})
	mu.Lock()
	body := postBody
	mu.Unlock()
	var b map[string]any
	_ = json.Unmarshal([]byte(body), &b)
	if b["name"] != "测试密钥" {
		t.Errorf("create body = %v", b)
	}
	cosWaitFor(t, "raw key banner", func() bool {
		st := cosLlmGatewaySt
		return st != nil && strings.Contains(st.showRaw, "llmk_raw_secret")
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"llmk_raw_secret", "复制明文", "关闭（不再显示）", "关闭后将无法再次查看明文"} {
		if !strings.Contains(texts, want) {
			t.Errorf("raw key banner missing %q: %q", want, texts)
		}
	}
}

// ---- 5. 明文只在创建时出现一次；列表只掩码 ----

func TestCosLlmGatewayKeyRawKeyOnceAndListMasked(t *testing.T) {
	cosResetLlmStates(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			// 列表只返回掩码，绝不含明文。
			fmt.Fprint(w, `{"keys":[{"id":"LMK-1","name":"k","key":"llmk_abcd…wxyz","status":"active"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-1"}
	keys, err := c.cosLlmGatewayKeys("TEN-1")
	if err != nil {
		t.Fatalf("keys: %v", err)
	}
	if len(keys) != 1 || keys[0].Key != "llmk_abcd…wxyz" {
		t.Fatalf("keys = %+v", keys)
	}
	if strings.Contains(keys[0].Key, "secret") {
		t.Fatalf("list key leaked raw secret: %+v", keys[0])
	}
	// 关闭明文后不再显示。
	st := cosLlmGatewayGetState()
	st.tenant = "TEN-1"
	st.showRaw = "llmk_raw_secret"
	cosLlmGatewaySt = st
	a := &App{}
	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	if err := tt.Click("关闭（不再显示）"); err != nil {
		t.Fatalf("click close: %v", err)
	}
	if cosLlmGatewaySt.showRaw != "" {
		t.Fatalf("showRaw not cleared after close: %q", cosLlmGatewaySt.showRaw)
	}
}

// ---- 6. billing_enabled=false 文案 ----

func TestCosLlmGatewayBillingDisabledNote(t *testing.T) {
	cosResetLlmStates(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tenants/TEN-1/llm/wallet":
			fmt.Fprint(w, `{"wallet":{"id":"LLW-1","balance_cents":100,"billing_enabled":false,"billing_mode":"none"}}`)
		case r.URL.Path == "/v1/tenants/TEN-1/llm/usage":
			fmt.Fprint(w, `{"days":7,"totals":{"calls":3,"input_tokens":100,"output_tokens":50,"platform_charge_cents":0},"by":[],"wallet":{"id":"LLW-1","billing_enabled":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	cosLlmGatewaySt = &cosLlmGatewayState{tab: "wallet"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "wallet loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.walletLoaded && !st.walletLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, cosLlmGatewayBillingNote()) {
		t.Errorf("missing billing disabled note %q: %q", cosLlmGatewayBillingNote(), texts)
	}
	if got := cosLlmGatewayBillingNote(); got != "仅记账，不向租户收费" {
		t.Errorf("billing note = %q", got)
	}
}

// ---- 7. 错误中文（403/422/409），不露 raw/英文 code ----

func TestCosLlmGatewayErrorsChinese(t *testing.T) {
	cases := []struct {
		status  int
		body    string
		wantSub string
	}{
		{403, `{"code":"OPS_WRITE_ONLY","detail":"虚拟密钥/钱包写操作是运营或负责人动作"}`, "仅运营人员可操作"},
		{403, `{"code":"PLATFORM_ADMIN_ONLY","detail":"仅平台管理员"}`, "仅平台管理员可操作"},
		{409, `{"code":"LLM_KEY_NOT_FOUND","detail":"No virtual key"}`, "虚拟密钥不存在"},
		{409, `{"code":"LLM_MODEL_CONFLICT","detail":"provider/model_id 组合已存在"}`, "provider/model_id"},
		{409, `{"code":"LLM_ROUTE_CONFLICT","detail":"别名已存在"}`, "路由别名"},
		{422, `{"code":"LLM_VALIDATION","detail":"candidates 不能为空"}`, "填写内容有误"},
		{422, `{"detail":[{"type":"greater_than","loc":["body","amount_cents"],"msg":"Input should be greater than 0"}]}`, "金额"},
		{422, `{"detail":[{"type":"int_type","msg":"Input should be a valid integer"}]}`, "整数"},
	}
	for _, c := range cases {
		err := cosLlmGatewayErr(c.status, []byte(c.body))
		msg := cosHumanErrorText(err.Error())
		if !strings.Contains(msg, c.wantSub) {
			t.Errorf("status %d → %q, want contains %q (raw=%q)", c.status, msg, c.wantSub, err.Error())
		}
		for _, bad := range []string{"OPS_WRITE_ONLY", "PLATFORM_ADMIN_ONLY", "LLM_KEY_NOT_FOUND", "Input should be"} {
			if strings.Contains(msg, bad) {
				t.Errorf("status %d leaked raw/English %q in %q", c.status, bad, msg)
			}
		}
	}
}

// ---- 8. 切租户清状态不串数据 ----

func TestCosLlmGatewaySwitchTenantClearsState(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	var gotTenants []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/llm/keys") {
			mu.Lock()
			gotTenants = append(gotTenants, r.URL.Path)
			mu.Unlock()
			if strings.Contains(r.URL.Path, "TEN-1") {
				fmt.Fprint(w, `{"keys":[{"id":"LMK-1","name":"一","key":"llmk_1111…aaaa","status":"active"}]}`)
			} else {
				fmt.Fprint(w, `{"keys":[{"id":"LMK-2","name":"二","key":"llmk_2222…bbbb","status":"active"}]}`)
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	a := &App{}
	panel1 := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel1, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "TEN-1 keys", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.keysLoaded && st.tenant == "TEN-1" && len(st.keys) == 1 && st.keys[0].ID == "LMK-1"
	})
	// 换到 TEN-2 并重渲染：旧状态清空、只拉 TEN-2。
	panel2 := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-2")
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel2, themeLightForTest()) })
	}, 1020, 1200)
	tt2.Frame()
	cosWaitFor(t, "TEN-2 keys", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.keysLoaded && st.tenant == "TEN-2" && len(st.keys) == 1 && st.keys[0].ID == "LMK-2"
	})
	mu.Lock()
	tens := append([]string(nil), gotTenants...)
	mu.Unlock()
	if len(tens) != 2 {
		t.Fatalf("fetch count = %d, calls=%v", len(tens), tens)
	}
	if !strings.Contains(tens[1], "TEN-2") {
		t.Errorf("second fetch should be TEN-2, got %v", tens)
	}
}

// ---- 9. 平台客户端路径/body 钉死 ----

func TestCosPlatformLlmClientPathsAndBodies(t *testing.T) {
	rec := &llmRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/platform/llm/overview":
			fmt.Fprint(w, `{"gateway_enabled":true,"upstream_keys":{"total":1,"active":1,"disabled":0},"models":{"total":1,"active":1,"providers":["deepseek"]},"routes":{"total":1,"aliases":["chat-fast"]},"tenants":{"total":2,"with_wallet":1,"billing_enabled":0,"virtual_keys_total":0,"active_virtual_keys":0,"pending_reconciliation_leases":0,"balance_cents_total":0,"reserved_cents_total":0}}`)
		case "/v1/platform/llm/models":
			fmt.Fprint(w, `{"models":[]}`)
		case "/v1/platform/llm/routes":
			fmt.Fprint(w, `{"routes":[]}`)
		case "/v1/platform/llm/routes/R-1":
			fmt.Fprint(w, `{"id":"R-1","alias":"chat-fast","candidates":[],"weights":{}}`)
		case "/v1/platform/llm/upstream-keys":
			fmt.Fprint(w, `{"upstream_keys":[]}`)
		case "/v1/platform/llm/bootstrap":
			fmt.Fprint(w, `{"upstream":{"id":"LUK-1","provider":"deepseek","base_url":"https://api.deepseek.com/v1","region":"","status":"active","configured":true,"updated_at":"2026-12-31T00:00:00Z"},"created":{"models":[{"id":"M-1","provider":"deepseek","model_id":"deepseek-v4-pro"},{"id":"M-2","provider":"deepseek","model_id":"deepseek-flash"}],"routes":[{"id":"R-1","alias":"chat-fast"},{"id":"R-2","alias":"chat-smart"}]},"updated":{"models":[],"routes":[]},"skipped_existing":{"models":[],"routes":[]},"cost_unset":true,"note":"成本价未自动填写"}`)
		case "/v1/platform/llm/upstream-keys/UK-1":
			fmt.Fprint(w, `{"id":"UK-1","status":"disabled","configured":true}`)
		case "/v1/platform/llm/tenants":
			fmt.Fprint(w, `{"tenants":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &cosClient{role: "owner", platform: true, base: srv.URL, hc: srv.Client(), tenant: "TEN-1"}
	if _, err := c.cosPlatformLlmOverview(); err != nil {
		t.Fatalf("overview: %v", err)
	}
	if _, err := c.cosPlatformLlmModels(); err != nil {
		t.Fatalf("models: %v", err)
	}
	if err := c.cosPlatformLlmSaveModel("POST", "", map[string]any{"provider": "deepseek", "model_id": "m"}); err != nil {
		t.Fatalf("save model: %v", err)
	}
	if _, err := c.cosPlatformLlmRoutes(); err != nil {
		t.Fatalf("routes: %v", err)
	}
	if err := c.cosPlatformLlmSaveRoute("PATCH", "R-1", map[string]any{"alias": "chat-fast"}); err != nil {
		t.Fatalf("save route: %v", err)
	}
	if _, err := c.cosPlatformLlmUpstreamKeys(); err != nil {
		t.Fatalf("upstream: %v", err)
	}
	if err := c.cosPlatformLlmCreateUpstream(map[string]any{"provider": "deepseek", "api_key": "sk-x"}); err != nil {
		t.Fatalf("create upstream: %v", err)
	}
	if err := c.cosPlatformLlmPatchUpstream("UK-1", map[string]any{"status": "disabled"}); err != nil {
		t.Fatalf("patch upstream: %v", err)
	}
	if _, err := c.cosPlatformLlmTenants(); err != nil {
		t.Fatalf("tenants: %v", err)
	}
	if _, err := c.cosPlatformLlmBootstrap(map[string]any{"api_key": "sk-x", "provider": "deepseek"}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	got := rec.onlyPaths()
	want := []string{
		"GET /v1/platform/llm/overview",
		"GET /v1/platform/llm/models",
		"POST /v1/platform/llm/models",
		"GET /v1/platform/llm/routes",
		"PATCH /v1/platform/llm/routes/R-1",
		"GET /v1/platform/llm/upstream-keys",
		"POST /v1/platform/llm/upstream-keys",
		"PATCH /v1/platform/llm/upstream-keys/UK-1",
		"GET /v1/platform/llm/tenants",
		"POST /v1/platform/llm/bootstrap",
	}
	if len(got) != len(want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// ---- 10. 平台管理员可读写+确认；非平台零请求 ----

func TestCosPlatformLlmGateAndWriteConfirm(t *testing.T) {
	cosResetLlmStates(t)
	var hits int32
	var mu sync.Mutex
	var postCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/overview":
			fmt.Fprint(w, `{"gateway_enabled":true,"upstream_keys":{"total":0,"active":0,"disabled":0},"models":{"total":0,"active":0,"providers":[]},"routes":{"total":0,"aliases":[]},"tenants":{"total":0,"with_wallet":0,"billing_enabled":0,"virtual_keys_total":0,"active_virtual_keys":0,"pending_reconciliation_leases":0,"balance_cents_total":0,"reserved_cents_total":0}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/models":
			fmt.Fprint(w, `{"models":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/platform/llm/models":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			postCount++
			mu.Unlock()
			_ = raw
			fmt.Fprint(w, `{"id":"M-1","provider":"deepseek","model_id":"m"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 非平台：cosPlatformAdminContent 只给无权限且零请求。
	non := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	a := &App{}
	ttNon := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosPlatformAdminContent(c, non, themeLightForTest()) })
	}, 1020, 900)
	ttNon.Frame()
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("non-platform made %d requests", hits)
	}

	// 平台：切到 LLM 网关 tab 渲染模型目录，写操作二次确认。
	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1200)
	tt.Frame()
	cosWaitFor(t, "llm overview loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.ovLoaded && !st.ovLoading
	})
	if err := tt.Click("模型目录"); err != nil {
		t.Fatalf("click models tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "models loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.modelsLoaded && !st.modelsLoading
	})
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"LLM 网关", "模型目录", "新增模型", "成本价仅平台可见"} {
		if !strings.Contains(texts, want) {
			t.Errorf("platform llm tab missing %q: %q", want, texts)
		}
	}
	// 新增模型：填必填项 → 点保存只进确认态，不发 POST。
	cosPlatformLlmSt.mProvider = "deepseek"
	cosPlatformLlmSt.mModelID = "deepseek-flash"
	tt.Frame()
	if err := tt.Click("新增模型"); err != nil {
		t.Fatalf("click 新增模型: %v", err)
	}
	tt.Frame()
	mu.Lock()
	if postCount != 0 {
		t.Fatalf("first click must not POST, count=%d", postCount)
	}
	mu.Unlock()
	if err := tt.Click("确认保存"); err != nil {
		t.Fatalf("click 确认保存: %v", err)
	}
	cosWaitFor(t, "POST /models", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return postCount == 1
	})
}

// ---- 11. 平台成本价不下发到租户页 ----

func TestCosPlatformLlmCostNotExposedToTenant(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	var platformModelsHit int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/v1/platform/llm/models"):
			mu.Lock()
			platformModelsHit++
			mu.Unlock()
			fmt.Fprint(w, `{"models":[{"id":"M-1","provider":"deepseek","model_id":"m","cost_input_micro":99,"cost_output_micro":199}]}`)
		case r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"keys":[]}`)
		case r.URL.Path == "/v1/tenants/TEN-1/llm/wallet":
			fmt.Fprint(w, `{"wallet":null}`)
		case r.URL.Path == "/v1/tenants/TEN-1/llm/usage":
			fmt.Fprint(w, `{"days":7,"totals":{"calls":0,"platform_charge_cents":0},"by":[],"wallet":null}`)
		case r.URL.Path == "/v1/tenants/TEN-1/llm/ledger":
			fmt.Fprint(w, `{"ledger":[]}`)
		case r.URL.Path == "/v1/tenants/TEN-1/llm/leases":
			fmt.Fprint(w, `{"leases":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	cosLlmGatewaySt = &cosLlmGatewayState{tab: "wallet"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "wallet loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.walletLoaded && !st.walletLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "成本(输入/输出)") || strings.Contains(texts, "cost_input_micro") {
		t.Errorf("tenant page leaked platform model cost: %q", texts)
	}
	mu.Lock()
	hit := platformModelsHit
	mu.Unlock()
	if hit != 0 {
		t.Errorf("tenant page fetched platform models %d times", hit)
	}
}

// ---- 12. 租户一键生成默认密钥：请求路径/body、明文一次、默认参数、钱包刷新 ----

func TestCosLlmGatewayDefaultKeyFlow(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	var postPath string
	var postBody string
	var postCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"keys":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/llm/keys/default":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			postPath = r.URL.Path
			postBody = string(raw)
			postCount++
			mu.Unlock()
			fmt.Fprint(w, `{"id":"LMK-DEF","tenant_id":"TEN-1","name":"默认密钥","raw_key":"llmk_def_secret","key":"llmk_defg…wxyz","status":"active","allow_models":["chat-fast","chat-smart"],"rpm_limit":0,"tpm_limit":0,"concurrency_limit":0,"spend_cap_cents":0,"data_residency":"","billing_mode":"prepaid","wallet":{"id":"LLW-1","balance_cents":0,"billing_enabled":false,"billing_mode":"none"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "keys loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.keysLoaded && !st.keysLoading
	})
	tt.Frame()
	if err := tt.Click("生成默认密钥"); err != nil {
		t.Fatalf("click 生成默认密钥: %v", err)
	}
	tt.Frame()
	mu.Lock()
	if postCount != 0 {
		t.Fatalf("first click must not POST, count=%d", postCount)
	}
	mu.Unlock()
	if err := tt.Click("确认生成"); err != nil {
		t.Fatalf("click 确认生成: %v", err)
	}
	cosWaitFor(t, "POST /keys/default", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return postCount == 1
	})
	mu.Lock()
	path, body := postPath, postBody
	mu.Unlock()
	if path != "/v1/tenants/TEN-1/llm/keys/default" {
		t.Errorf("default key path = %q", path)
	}
	var b map[string]any
	_ = json.Unmarshal([]byte(body), &b)
	if len(b) != 0 {
		t.Errorf("default key body = %v, want empty (no name)", b)
	}
	cosWaitFor(t, "raw key", func() bool {
		st := cosLlmGatewaySt
		return st != nil && strings.Contains(st.showRaw, "llmk_def_secret")
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"llmk_def_secret", "复制明文", "默认参数", "chat-fast、chat-smart", "不限配额", "仅记账，不向租户收费"} {
		if !strings.Contains(texts, want) {
			t.Errorf("default key banner missing %q: %q", want, texts)
		}
	}
	// 钱包为空时自动刷新：walletLoaded 被重置，下次进钱包 tab 重新拉取默认钱包。
	if cosLlmGatewaySt.walletLoaded {
		t.Errorf("walletLoaded should be reset after default key creation")
	}
	// 明文只显示一次：关闭后不再显示。
	if err := tt.Click("关闭（不再显示）"); err != nil {
		t.Fatalf("click close: %v", err)
	}
	if cosLlmGatewaySt.showRaw != "" || cosLlmGatewaySt.showDefault {
		t.Errorf("showRaw/showDefault not cleared after close")
	}
}

// ---- 13. 租户高级折叠默认收起，展开后自定义签发仍可用 ----

func TestCosLlmGatewayAdvancedFoldCollapsed(t *testing.T) {
	cosResetLlmStates(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys" {
			fmt.Fprint(w, `{"keys":[]}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "keys loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.keysLoaded && !st.keysLoading
	})
	tt.Frame()
	// 默认收起：自定义签发按钮不在可见树中。
	if _, ok := tt.Find("签发密钥"); ok {
		t.Errorf("advanced fold should be collapsed by default (签发密钥 visible)")
	}
	if err := tt.Click("高级选项（自定义签发）"); err != nil {
		t.Fatalf("click advanced fold: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("签发密钥"); !ok {
		t.Errorf("advanced fold expanded but 签发密钥 not visible")
	}
	// 高级字段（RPM/TPM/并发/项目）存在：能填值并进入确认态。
	cosLlmGatewaySt.newRPM = "10"
	cosLlmGatewaySt.newTPM = "100"
	cosLlmGatewaySt.newConcurrency = "5"
	cosLlmGatewaySt.newProjectID = "proj-1"
	tt.Frame()
	if err := tt.Click("签发密钥"); err != nil {
		t.Fatalf("click 签发密钥: %v", err)
	}
	tt.Frame()
	if cosLlmGatewaySt.confirm != "create-key" {
		t.Errorf("advanced custom issue did not enter confirm state (confirm=%q)", cosLlmGatewaySt.confirm)
	}
}

// ---- 14. 平台 bootstrap 请求 body 只带 key+默认 provider/base_url ----

func TestCosPlatformLlmBootstrapFlow(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	var postBody string
	var postCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/overview":
			fmt.Fprint(w, `{"gateway_enabled":true,"upstream_keys":{"total":0,"active":0,"disabled":0},"models":{"total":0,"active":0,"providers":[]},"routes":{"total":0,"aliases":[]},"tenants":{"total":0,"with_wallet":0,"billing_enabled":0,"virtual_keys_total":0,"active_virtual_keys":0,"pending_reconciliation_leases":0,"balance_cents_total":0,"reserved_cents_total":0}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/models":
			fmt.Fprint(w, `{"models":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/routes":
			fmt.Fprint(w, `{"routes":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/upstream-keys":
			fmt.Fprint(w, `{"upstream_keys":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/platform/llm/bootstrap":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			postCount++
			postBody = string(raw)
			mu.Unlock()
			fmt.Fprint(w, `{"upstream":{"id":"LUK-1","provider":"deepseek","base_url":"https://api.deepseek.com/v1","region":"","status":"active","configured":true,"updated_at":"2026-12-31T00:00:00Z"},"created":{"models":[{"id":"M-1","provider":"deepseek","model_id":"deepseek-v4-pro"},{"id":"M-2","provider":"deepseek","model_id":"deepseek-flash"}],"routes":[{"id":"R-1","alias":"chat-fast"},{"id":"R-2","alias":"chat-smart"}]},"updated":{"models":[],"routes":[]},"skipped_existing":{"models":[],"routes":[]},"cost_unset":true,"note":"成本价未自动填写"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "upstream"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1200)
	tt.Frame()
	cosWaitFor(t, "upstream loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.upstreamLoaded && !st.upstreamLoading
	})
	cosPlatformLlmSt.uKey = "sk-test"
	tt.Frame()
	if err := tt.Click("保存并自动初始化"); err != nil {
		t.Fatalf("click 保存并自动初始化: %v", err)
	}
	tt.Frame()
	mu.Lock()
	if postCount != 0 {
		t.Fatalf("first click must not POST, count=%d", postCount)
	}
	mu.Unlock()
	if err := tt.Click("确认初始化"); err != nil {
		t.Fatalf("click 确认初始化: %v", err)
	}
	cosWaitFor(t, "POST /bootstrap", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return postCount == 1
	})
	mu.Lock()
	body := postBody
	mu.Unlock()
	var b map[string]any
	_ = json.Unmarshal([]byte(body), &b)
	if b["api_key"] != "sk-test" || b["provider"] != "deepseek" {
		t.Errorf("bootstrap body = %v", b)
	}
	if _, hasBase := b["base_url"]; hasBase {
		t.Errorf("bootstrap body must not include base_url by default: %v", b)
	}
	cosWaitFor(t, "bootstrap note", func() bool {
		st := cosPlatformLlmSt
		return st != nil && strings.Contains(st.note, "已自动配置")
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已自动配置：上游密钥、2 个模型、2 条路由（chat-fast/chat-smart）", "上游密钥（deepseek）已配置", "新建 4 项", "成本价未自动填写"} {
		if !strings.Contains(texts, want) {
			t.Errorf("bootstrap summary missing %q: %q", want, texts)
		}
	}
	if strings.Contains(texts, "sk-test") {
		t.Errorf("bootstrap leaked api key: %q", texts)
	}
}

// ---- 15. 平台上游高级折叠默认收起 ----

func TestCosPlatformLlmUpstreamAdvancedCollapsed(t *testing.T) {
	cosResetLlmStates(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/upstream-keys" {
			fmt.Fprint(w, `{"upstream_keys":[]}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "upstream"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1200)
	tt.Frame()
	cosWaitFor(t, "upstream loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.upstreamLoaded && !st.upstreamLoading
	})
	tt.Frame()
	if _, ok := tt.Find("手动新增上游密钥"); ok {
		t.Errorf("advanced fold should be collapsed by default (手动新增上游密钥 visible)")
	}
	if err := tt.Click("高级选项（base_url / 区域 / 手动新增上游密钥）"); err != nil {
		t.Fatalf("click advanced fold: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("手动新增上游密钥"); !ok {
		t.Errorf("advanced fold expanded but 手动新增上游密钥 not visible")
	}
}

// ---- 16. 模型成本未填显示「未填（请人工填写）」，人工填写后提示「已生效」 ----

func TestCosPlatformLlmModelCostUnfilledAndEffective(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	var patchBody string
	var patchCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/models":
			// 两个自动建的模型，成本价全 0（未填）。
			fmt.Fprint(w, `{"models":[{"id":"M-1","provider":"deepseek","model_id":"deepseek-v4-pro","cost_input_cents_per_1m":0,"cost_output_cents_per_1m":0,"cost_cache_read_cents_per_1m":0,"cost_cache_write_cents_per_1m":0}]}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/platform/llm/models/M-1":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			patchCount++
			patchBody = string(raw)
			mu.Unlock()
			fmt.Fprint(w, `{"id":"M-1","provider":"deepseek","model_id":"deepseek-v4-pro","cost_input_cents_per_1m":132,"cost_output_cents_per_1m":396}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "models"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1200)
	tt.Frame()
	cosWaitFor(t, "models loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.modelsLoaded && !st.modelsLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "未填（请人工填写）") {
		t.Errorf("unfilled model cost should show 未填（请人工填写）: %q", texts)
	}
	// 编辑该模型并人工填写成本（不自动预填 0）。
	if err := tt.Click("编辑"); err != nil {
		t.Fatalf("click 编辑: %v", err)
	}
	tt.Frame()
	if cosPlatformLlmSt.mCostInput != "" || cosPlatformLlmSt.mCostOutput != "" ||
		cosPlatformLlmSt.mCostCacheRead != "" || cosPlatformLlmSt.mCostCacheWrite != "" {
		t.Errorf("unfilled model edit should not prefill cost, got in=%q out=%q cr=%q cw=%q",
			cosPlatformLlmSt.mCostInput, cosPlatformLlmSt.mCostOutput, cosPlatformLlmSt.mCostCacheRead, cosPlatformLlmSt.mCostCacheWrite)
	}
	cosPlatformLlmSt.mCostInput = "132"
	cosPlatformLlmSt.mCostOutput = "396"
	cosPlatformLlmSt.mCostCacheRead = "66"
	cosPlatformLlmSt.mCostCacheWrite = "132"
	tt.Frame()
	if err := tt.Click("编辑模型"); err != nil {
		t.Fatalf("click 编辑模型: %v", err)
	}
	tt.Frame()
	mu.Lock()
	if patchCount != 0 {
		t.Fatalf("first click must not PATCH, count=%d", patchCount)
	}
	mu.Unlock()
	if err := tt.Click("确认保存"); err != nil {
		t.Fatalf("click 确认保存: %v", err)
	}
	cosWaitFor(t, "PATCH /models/M-1", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return patchCount == 1
	})
	mu.Lock()
	body := patchBody
	mu.Unlock()
	var b map[string]any
	_ = json.Unmarshal([]byte(body), &b)
	if b["cost_input_cents_per_1m"] != float64(132) || b["cost_output_cents_per_1m"] != float64(396) ||
		b["cost_cache_read_cents_per_1m"] != float64(66) || b["cost_cache_write_cents_per_1m"] != float64(132) {
		t.Errorf("model cost body = %v", b)
	}
	cosWaitFor(t, "cost effective note", func() bool {
		st := cosPlatformLlmSt
		return st != nil && strings.Contains(st.note, "已生效")
	})
}

// ---- 17. 新错误码中文（缺少 key / 主密钥未配 / 默认密钥已存在） ----

func TestCosLlmGatewayNewErrorCodesChinese(t *testing.T) {
	cases := []struct {
		status  int
		body    string
		wantSub string
		bad     string
	}{
		{422, `{"code":"API_KEY_REQUIRED","detail":"api key required"}`, "DeepSeek API Key", "API_KEY_REQUIRED"},
		{409, `{"code":"UPSTREAM_KEY_NOT_CONFIGURED","detail":"no upstream key"}`, "主密钥未配置", "UPSTREAM_KEY_NOT_CONFIGURED"},
		{409, `{"code":"LLM_DEFAULT_KEY_EXISTS","detail":"already exists"}`, "默认密钥", "LLM_DEFAULT_KEY_EXISTS"},
		{409, `{"code":"LLM_BOOTSTRAP_FAILED","detail":"bootstrap failed"}`, "自动初始化失败", "LLM_BOOTSTRAP_FAILED"},
	}
	for _, c := range cases {
		err := cosLlmGatewayErr(c.status, []byte(c.body))
		msg := cosHumanErrorText(err.Error())
		if !strings.Contains(msg, c.wantSub) {
			t.Errorf("status %d → %q, want contains %q", c.status, msg, c.wantSub)
		}
		if strings.Contains(msg, c.bad) {
			t.Errorf("status %d leaked raw code %q in %q", c.status, c.bad, msg)
		}
	}
}

// ---- 18. 409 已有默认密钥：读后端顶层 key.key 展示已有掩码，不弹错 ----

func TestCosLlmGatewayDefaultKeyExistsShowsMask(t *testing.T) {
	cosResetLlmStates(t)
	// 后端 ProblemError.to_dict() 顶层展开 extra：key 是 _key_view 对象，掩码在 key.key；
	// wallet 同层。先钉死解析（真实形状 + 旧嵌套形状兼容）。
	realShape := `{"type":"about:blank","title":"默认密钥已存在","status":409,"code":"LLM_DEFAULT_KEY_EXISTS","detail":"租户 TEN-1 已存在 active 默认密钥","key":{"id":"LMK-OLD","tenant_id":"TEN-1","name":"默认密钥","key":"llmk_aaaa…bbbb","status":"active","allow_models":["chat-fast","chat-smart"]},"wallet":{"balance_cents":0,"billing_enabled":false,"billing_mode":"none"},"request_id":"req-1"}`
	if got := cosLlmDefaultKeyExistsMask([]byte(realShape)); got != "llmk_aaaa…bbbb" {
		t.Fatalf("real 409 shape mask = %q, want llmk_aaaa…bbbb", got)
	}
	if got := cosLlmDefaultKeyExistsMask([]byte(`{"code":"LLM_DEFAULT_KEY_EXISTS","extra":{"key":"llmk_aaaa…bbbb"}}`)); got != "llmk_aaaa…bbbb" {
		t.Fatalf("nested extra shape mask = %q, want llmk_aaaa…bbbb", got)
	}
	if got := cosLlmDefaultKeyExistsMask([]byte(`{"code":"OTHER","key":{"key":"llmk_aaaa…bbbb"}}`)); got != "" {
		t.Fatalf("wrong code must not read mask: %q", got)
	}
	var mu sync.Mutex
	var postCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"keys":[{"id":"LMK-OLD","name":"默认密钥","key":"llmk_aaaa…bbbb","status":"active"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/llm/keys/default":
			mu.Lock()
			postCount++
			mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, realShape)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "keys loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.keysLoaded && !st.keysLoading
	})
	tt.Frame()
	if err := tt.Click("生成默认密钥"); err != nil {
		t.Fatalf("click 生成默认密钥: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认生成"); err != nil {
		t.Fatalf("click 确认生成: %v", err)
	}
	cosWaitFor(t, "POST /keys/default", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return postCount == 1
	})
	cosWaitFor(t, "default exists mask", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.defaultExistsMask != ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已有默认密钥", "llmk_aaaa…bbbb"} {
		if !strings.Contains(texts, want) {
			t.Errorf("default-exists banner missing %q: %q", want, texts)
		}
	}
	if cosLlmGatewaySt.actErr != "" {
		t.Errorf("default-exists should not set actErr: %q", cosLlmGatewaySt.actErr)
	}
	if cosLlmGatewaySt.showRaw != "" {
		t.Errorf("default-exists should not show raw key")
	}
}

// ---- 19. 自定义签发校验：高级字段组装 body ----

func TestCosLlmGatewayValidateKeyAdvancedBody(t *testing.T) {
	body, err := cosLlmGatewayValidateKey("运营默认", "chat-fast, chat-smart", "5000", "10", "100", "5", "proj-1")
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if body["name"] != "运营默认" {
		t.Errorf("name = %v", body["name"])
	}
	models, _ := body["allow_models"].([]string)
	if len(models) != 2 || models[0] != "chat-fast" || models[1] != "chat-smart" {
		t.Errorf("allow_models = %v", body["allow_models"])
	}
	if body["spend_cap_cents"] != 5000 || body["rpm_limit"] != 10 || body["tpm_limit"] != 100 || body["concurrency_limit"] != 5 || body["project_id"] != "proj-1" {
		t.Errorf("advanced body = %v", body)
	}
	// 空高级字段不写进 body。
	body2, err := cosLlmGatewayValidateKey("k", "", "", "", "", "", "")
	if err != nil {
		t.Fatalf("validate minimal: %v", err)
	}
	for _, k := range []string{"allow_models", "spend_cap_cents", "rpm_limit", "tpm_limit", "concurrency_limit", "project_id"} {
		if _, ok := body2[k]; ok {
			t.Errorf("minimal body should not include %q: %v", k, body2)
		}
	}
}

// ---- 20. 租户页不展示 provider_cost_cents（PR #163：租户 usage/ledger 已不返回） ----

func TestCosLlmGatewayTenantHidesProviderCost(t *testing.T) {
	cosResetLlmStates(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/keys":
			fmt.Fprint(w, `{"keys":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/wallet":
			fmt.Fprint(w, `{"wallet":{"id":"LLW-1","tenant_id":"TEN-1","kind":"prepaid","balance_cents":100,"available_cents":100,"billing_enabled":false,"billing_mode":"none"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/usage":
			// 真实契约（PR #163）：totals/by 不再有 provider_cost_cents。
			fmt.Fprint(w, `{"days":7,"totals":{"calls":3,"input_tokens":100,"output_tokens":50,"platform_charge_cents":0},"by":[{"virtual_key_id":"LMK-1","model":"deepseek-flash","provider":"deepseek","status":"confirmed","calls":3,"input_tokens":100,"output_tokens":50,"platform_charge_cents":0}],"wallet":{"id":"LLW-1","billing_enabled":false}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/ledger":
			fmt.Fprint(w, `{"ledger":[{"attempt_id":"ATT-1","virtual_key_id":"LMK-1","alias":"chat-fast","model":"deepseek-flash","provider":"deepseek","status":"confirmed","input_tokens":100,"output_tokens":50,"platform_charge_cents":0,"billing_enabled":false,"latency_ms":12,"created_at":"2026-12-31T00:00:00Z"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	cosLlmGatewaySt = &cosLlmGatewayState{tab: "wallet"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "wallet loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.walletLoaded && !st.walletLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"调用 3", "输入 100 tokens", "输出 50 tokens", "平台费 ¥0.00",
		"deepseek-flash", "已确认", "输入 100 · 输出 50",
		"仅记账，不向租户收费",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("tenant wallet usage missing %q: %q", want, texts)
		}
	}
	if strings.Contains(texts, "供应商成本") || strings.Contains(texts, "成本") {
		t.Errorf("tenant wallet usage must not expose provider cost: %q", texts)
	}

	// 即便旧响应带 provider_cost_cents，租户数据结构也不携带、不展示。
	var legacy cosLlmUsageResp
	if err := json.Unmarshal([]byte(`{"days":7,"totals":{"calls":1,"input_tokens":2,"output_tokens":3,"provider_cost_cents":9999,"platform_charge_cents":0},"by":[{"model":"deepseek-flash","provider":"deepseek","status":"confirmed","calls":1,"provider_cost_cents":9999,"platform_charge_cents":0}],"wallet":null}`), &legacy); err != nil {
		t.Fatalf("unmarshal legacy usage: %v", err)
	}
	if raw, _ := json.Marshal(legacy); strings.Contains(string(raw), "provider_cost") {
		t.Errorf("tenant usage struct must not carry provider_cost_cents: %s", raw)
	}
	cosLlmGatewaySt.usage = &legacy
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "供应商成本") || strings.Contains(texts, "¥99.99") {
		t.Errorf("tenant usage leaked provider cost from legacy payload: %q", texts)
	}

	// 账本 tab：只显示 tokens + 平台费，不显示成本。
	if err := tt.Click("账本"); err != nil {
		t.Fatalf("click 账本 tab: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "ledger loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.ledgerLoaded && !st.ledgerLoading
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "平台费") || !strings.Contains(texts, "¥0.00") ||
		!strings.Contains(texts, "输入 100 · 输出 50") || !strings.Contains(texts, "别名 chat-fast") {
		t.Errorf("tenant ledger missing platform fee / token table cells: %q", texts)
	}
	if strings.Contains(texts, "成本") {
		t.Errorf("tenant ledger must not expose provider cost: %q", texts)
	}
}

// ---- 21. 内部充值不改变计费开关：充值后仍显示「仅记账，不向租户收费」 ----

func TestCosLlmGatewayTopupKeepsBillingOff(t *testing.T) {
	cosResetLlmStates(t)
	var mu sync.Mutex
	var postCount int
	balance := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		bal := balance
		mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/wallet":
			fmt.Fprintf(w, `{"wallet":{"id":"LLW-1","tenant_id":"TEN-1","kind":"prepaid","balance_cents":%d,"available_cents":%d,"billing_enabled":false,"billing_mode":"none"}}`, bal, bal)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-1/llm/usage":
			fmt.Fprint(w, `{"days":7,"totals":{"calls":0,"platform_charge_cents":0},"by":[],"wallet":{"id":"LLW-1","billing_enabled":false}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-1/llm/wallet/topup":
			mu.Lock()
			postCount++
			balance += 5000
			mu.Unlock()
			// PR #163：topup 只加余额+写流水，billing_enabled/billing_mode 保持原值。
			fmt.Fprint(w, `{"wallet":{"id":"LLW-1","tenant_id":"TEN-1","kind":"prepaid","balance_cents":5000,"available_cents":5000,"billing_enabled":false,"billing_mode":"none"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	panel := llmPanel("owner", false, srv.URL, srv.Client(), "TEN-1")
	cosLlmGatewaySt = &cosLlmGatewayState{tab: "wallet"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Children(func() { a.cosLlmGatewayContent(c, panel, themeLightForTest()) })
	}, 1020, 1200)
	tt.Frame()
	cosWaitFor(t, "wallet loaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.walletLoaded && !st.walletLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "不改变计费开关") {
		t.Errorf("topup form should state it does not change billing flag: %q", texts)
	}
	cosLlmGatewaySt.topupAmount = "5000"
	tt.Frame()
	if err := tt.Click("充值"); err != nil {
		t.Fatalf("click 充值: %v", err)
	}
	tt.Frame()
	mu.Lock()
	if postCount != 0 {
		mu.Unlock()
		t.Fatalf("first click must not POST, count=%d", postCount)
	}
	mu.Unlock()
	if err := tt.Click("确认充值"); err != nil {
		t.Fatalf("click 确认充值: %v", err)
	}
	cosWaitFor(t, "topup POST", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return postCount == 1
	})
	cosWaitFor(t, "wallet reloaded", func() bool {
		st := cosLlmGatewaySt
		return st != nil && st.walletLoaded && !st.walletLoading && st.wallet != nil && st.wallet.BalanceCents == 5000
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"余额 ¥50.00", "仅记账，不向租户收费"} {
		if !strings.Contains(texts, want) {
			t.Errorf("after topup missing %q: %q", want, texts)
		}
	}
	if strings.Contains(texts, "已开启向租户收费") {
		t.Errorf("topup must not turn on billing: %q", texts)
	}
}

// ---- 22. 平台租户概览仍显示成本（平台专属端点 usage_30d 保留 provider_cost_cents） ----

func TestCosPlatformLlmTenantCostStillShown(t *testing.T) {
	cosResetLlmStates(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/v1/platform/llm/tenants" {
			fmt.Fprint(w, `{"tenants":[{"id":"TEN-1","name":"盛包","status":"active","created_at":"2026-01-01T00:00:00Z","wallet":{"balance_cents":100,"credit_cents":0,"credit_limit_cents":0,"reserved_cents":0,"available_cents":100,"billing_enabled":false,"billing_mode":"none"},"virtual_keys":{"total":1,"active":1,"revoked":0},"usage_30d":{"calls":2,"input_tokens":10,"output_tokens":5,"provider_cost_cents":1234,"platform_charge_cents":0},"pending_reconciliation_leases":0}],"total":1,"limit":50,"offset":0}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	plat := llmPanel("owner", true, srv.URL, srv.Client(), "TEN-1")
	cosPlatformAdminSt = &cosPlatformAdminState{tab: "llm", loaded: true}
	cosPlatformLlmSt = &cosPlatformLlmState{tab: "tenants"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Children(func() { a.cosPlatformAdminContent(c, plat, themeLightForTest()) })
	}, 1120, 1200)
	tt.Frame()
	cosWaitFor(t, "tenants loaded", func() bool {
		st := cosPlatformLlmSt
		return st != nil && st.tenantsLoaded && !st.tenantsLoading
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"近30天", "调用 2", "成本 ¥12.34", "仅记账，不向租户收费"} {
		if !strings.Contains(texts, want) {
			t.Errorf("platform tenants tab missing %q: %q", want, texts)
		}
	}
}
