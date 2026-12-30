package app

// 应用管理三块审核修复的守卫测试（2026-12-30，feat/app-mgmt-audit-20261230）：
//   · 治理申请提交前校验（空权限=全部权限不走校验拦，确认行才警示）
//   · 治理策略读取失败可见 + 可重试（旧 P2：策略失败静默）
//   · 内置/外部应用未安装时给出安装指引（旧 P2：无指引）
//   · 治理申请两步确认 + 空权限危险提示 + 确认后不发多余请求（旧 P2：无确认）
//   · Pydantic/后端英文校验错误全部转中文（旧 P2：422 英文）
//   · 请求 kind 中文标签（install/reauthorize，旧渲染成「其他类型」）
//   · 控制台模式面包屑「← 系统管理」不跳出控制台（旧 P2：← 设置 跳出）
import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosResetAppsStateForTest(t *testing.T) {
	t.Helper()
	old := cosAppsSt
	oldFold := cosTechOpenSt
	cosAppsSt = nil
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() {
		cosAppsSt = old
		cosTechOpenSt = oldFold
	})
}

func cosAuditAppsPanel() *cosPanel {
	return &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
}

// ---- 纯函数：治理申请提交前校验 ----

func TestCosAppGovValidate(t *testing.T) {
	apps := &cosAppsResp{Items: []cosAppItem{{AppID: "my-app", AvailableScopes: []string{"workspace:read", "data:read"}}}}
	cases := []struct {
		name string
		st   cosAppsState
		want string
	}{
		{"no app", cosAppsState{}, "请选择应用"},
		{"reason too long", cosAppsState{govApp: "my-app", govReason: strings.Repeat("长", 301)}, "原因不超过 300 字"},
		{"scope outside app", cosAppsState{govApp: "my-app", govScopes: "chat:write"}, "授权范围超出该应用可申请权限"},
		{"policy requires reason", cosAppsState{govApp: "my-app", policy: &cosAppPolicy{RequireReason: true}}, "当前治理策略要求填写申请原因"},
	}
	for _, c := range cases {
		c.st.apps = apps
		err := cosAppGovValidate(&c.st)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err=%v want contains %q", c.name, err, c.want)
		}
	}
	if err := cosAppGovValidate(&cosAppsState{govApp: "my-app", govScopes: "workspace:read,data:read", govReason: "需要", apps: apps}); err != nil {
		t.Errorf("valid should pass: %v", err)
	}
	// 空 scopes 合法（=申请全部权限），校验不拦——确认行才警示。
	if err := cosAppGovValidate(&cosAppsState{govApp: "my-app", govReason: "r", apps: apps}); err != nil {
		t.Errorf("empty scopes should pass: %v", err)
	}
}

// ---- 请求 kind 中文标签 ----

func TestCosAppRequestKindLabels(t *testing.T) {
	for k, want := range map[string]string{"install": "安装申请", "reauthorize": "重新授权申请", "uninstall": "卸载申请", "revoke": "撤销申请"} {
		if got := cosPlatformRequestKindLabel(k); got != want {
			t.Errorf("kind %s = %q want %q", k, got, want)
		}
	}
}

// ---- Pydantic/后端英文校验错误 → 中文（不露英文） ----

func TestCosAppErrorsChineseNoEnglish(t *testing.T) {
	cases := map[string]string{
		"Input should be a valid list":                                         "某项内容应为列表",
		"String should have at least 1 character":                              "长度不足（至少 1 字符）",
		"String should have at most 80 characters":                             "超出长度限制（最多 80 字符）",
		"Field required":                                                       "缺少必填内容",
		"Value error, 应用标识与内置应用冲突":                                             "应用标识与内置应用冲突",
		"Scopes must be a non-empty subset of ['workspace:read']; invalid=[].": "非空子集",
		"Unknown Slack app 'nonexistent'.":                                     "未找到该应用",
		"bad scopes: ['x']":                                                    "授权范围无效",
	}
	leaks := []string{"Input should be", "String should have", "Field required", "Value error", "non-empty subset", "Unknown Slack", "bad scopes"}
	for raw, want := range cases {
		got := cosHumanErrorText("操作失败：" + raw)
		if !strings.Contains(got, want) {
			t.Errorf("cosHumanErrorText(%q) = %q, want contains %q", raw, got, want)
		}
		for _, bad := range leaks {
			if strings.Contains(got, bad) {
				t.Errorf("cosHumanErrorText(%q) leaks %q: %q", raw, bad, got)
			}
		}
	}
	// 422 状态路径（cosAppRawErr 保留 HTTP 状态标记后）
	he := cosErrf(422, "%s", "Input should be a valid list")
	raw := cosAppRawErr("save", he)
	if !strings.HasPrefix(raw, "保存应用失败：HTTP 422：") {
		t.Fatalf("cosAppRawErr = %q", raw)
	}
	main := cosHumanErrorText(raw)
	if !strings.Contains(main, "某项内容应为列表") || strings.Contains(main, "Input should be") {
		t.Errorf("422 main = %q", main)
	}
	// 404 英文 detail → 通用中文主文案
	he404 := cosErrf(404, "%s", "Unknown Slack app 'nonexistent'.")
	main404 := cosHumanErrorText(cosAppRawErr("install:nonexistent", he404))
	if !strings.Contains(main404, "未找到请求的内容") || strings.Contains(main404, "Unknown Slack") {
		t.Errorf("404 main = %q", main404)
	}
	// 409 中文 detail 保留（APP_INSTALL_APPROVAL_REQUIRED 真值文案）
	he409 := cosErrf(409, "%s", "当前租户开启了应用安装审核；请先提交安装申请并等待批准。")
	main409 := cosHumanErrorText(cosAppRawErr("install:x", he409))
	if !strings.Contains(main409, "应用安装审核") {
		t.Errorf("409 main = %q", main409)
	}
}

// ---- 能力版本错误同样保留状态标记、中文主文案 ----

func TestCosCapabilityErrorChinese(t *testing.T) {
	he := cosErrf(422, "%s", "String should have at least 1 character；String should have at least 1 character")
	raw := cosCapabilityRawError("register", he)
	if !strings.HasPrefix(raw, "登记失败：HTTP 422：") {
		t.Fatalf("raw = %q", raw)
	}
	main := cosHumanErrorText(raw)
	if strings.Contains(main, "String should have") || !strings.Contains(main, "长度不足") {
		t.Errorf("main = %q", main)
	}
	he404 := cosErrf(404, "%s", "nonexistent")
	main404 := cosHumanErrorText(cosCapabilityRawError("transition", he404))
	if !strings.Contains(main404, "未找到请求的内容") {
		t.Errorf("404 main = %q", main404)
	}
}

// ---- 渲染：治理策略读取失败可见 + 重试后恢复 ----

func TestCosAppsPolicyFetchFailureVisibleAndRetry(t *testing.T) {
	cosResetAppsStateForTest(t)
	var mu sync.Mutex
	policyFail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/slack/apps":
			fmt.Fprint(w, `{"items":[{"app_id":"ai","name":"主 Agent","icon":"✦","kind":"internal","scopes":[],"available_scopes":["workspace:read"],"installed":false}],"count":1,"workspace_url":""}`)
		case "/v1/tenants/TEN-X/slack/app-governance/policy":
			mu.Lock()
			fail := policyFail
			mu.Unlock()
			if fail {
				w.WriteHeader(http.StatusBadGateway)
				fmt.Fprint(w, `{"detail":"upstream timeout"}`)
				return
			}
			fmt.Fprint(w, `{"tenant_id":"TEN-X","policy":{"install_approval_required":true,"require_reason":true}}`)
		case "/v1/tenants/TEN-X/slack/app-governance/requests":
			fmt.Fprint(w, `{"items":[],"count":0}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1200).Children(func() {
			a.cosAppsContent(c, s, themeLightForTest())
		})
	}, 1020, 1220)
	tt.Frame()
	cosWaitFor(t, "apps loaded with policy failure", func() bool {
		st := cosAppsSt
		return st != nil && !st.loading && st.apps != nil && st.polErr != ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"治理策略读取失败", "重试"} {
		if !strings.Contains(texts, want) {
			t.Errorf("policy failure must show %q; texts=%q", want, texts)
		}
	}
	for _, leak := range []string{"upstream timeout", "bad gateway", "502"} {
		if strings.Contains(texts, leak) {
			t.Errorf("policy failure leaks %q; texts=%q", leak, texts)
		}
	}
	// 修复后点重试 → 策略行出现、错误块消失
	mu.Lock()
	policyFail = false
	mu.Unlock()
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click retry: %v", err)
	}
	cosWaitFor(t, "policy reloaded", func() bool {
		st := cosAppsSt
		return st != nil && !st.loading && st.polErr == "" && st.policy != nil
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "治理策略：安装需审批：是 · 申请需原因：是") {
		t.Errorf("after retry policy line missing; texts=%q", texts)
	}
	if strings.Contains(texts, "治理策略读取失败") {
		t.Errorf("after retry error block should be gone; texts=%q", texts)
	}
}

// ---- 渲染：内置/外部应用未安装有指引，已安装保持只读说明 ----

func TestCosAppsBuiltinGuidanceRender(t *testing.T) {
	cosResetAppsStateForTest(t)
	cosAppsSt = &cosAppsState{
		tenant: "TEN-X",
		apps: &cosAppsResp{Count: 2, Items: []cosAppItem{
			{AppID: "ai", Name: "主 Agent", Icon: "✦", Kind: "internal", Installed: false, AvailableScopes: []string{"workspace:read"}},
			{AppID: "github", Name: "GitHub", Icon: "🐙", Kind: "external", Installed: true, Scopes: []string{"repo:read"}},
		}},
	}
	s := cosAuditAppsPanel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1000).Children(func() {
			a.cosAppsContent(c, s, themeLightForTest())
		})
	}, 1020, 1020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"该应用尚未安装", "系统管理 · 平台治理", "提交安装申请"} {
		if !strings.Contains(texts, want) {
			t.Errorf("uninstalled builtin guidance missing %q; texts=%q", want, texts)
		}
	}
	if !strings.Contains(texts, "此处只读展示") {
		t.Errorf("installed builtin must keep read-only note; texts=%q", texts)
	}
}

// ---- 渲染+交互：治理申请两步确认，空权限黄色警示，确认后只发一次请求 ----

func TestCosAppsGovSubmitConfirmFlow(t *testing.T) {
	cosResetAppsStateForTest(t)
	var mu sync.Mutex
	var posts []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/apps":
			fmt.Fprint(w, `{"items":[{"app_id":"ai","name":"主 Agent","icon":"✦","kind":"internal","scopes":[],"available_scopes":["workspace:read","chat:write"],"installed":false}],"count":1,"workspace_url":""}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/policy":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","policy":{"install_approval_required":false,"require_reason":false}}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests":
			fmt.Fprint(w, `{"items":[],"count":0}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests":
			raw, _ := io.ReadAll(r.Body)
			var b map[string]any
			_ = json.Unmarshal(raw, &b)
			mu.Lock()
			posts = append(posts, b)
			mu.Unlock()
			fmt.Fprint(w, `{"ok":true,"request":{"id":"APRQ-NEW","status":"pending"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1100).Children(func() {
			a.cosAppsContent(c, s, themeLightForTest())
		})
	}, 1020, 1120)
	tt.Frame()
	cosWaitFor(t, "apps loaded for gov flow", func() bool {
		st := cosAppsSt
		return st != nil && !st.loading && st.apps != nil
	})
	st := cosAppsGetState()
	st.govApp = "ai"
	tt.Frame()
	if err := tt.Click("提交申请"); err != nil {
		t.Fatalf("click 提交申请: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"确认提交安装申请？", "未填写＝申请全部权限", "读取工作区、发送消息", "确认提交"} {
		if !strings.Contains(texts, want) {
			t.Errorf("confirm row missing %q; texts=%q", want, texts)
		}
	}
	mu.Lock()
	nBefore := len(posts)
	mu.Unlock()
	if nBefore != 0 {
		t.Fatalf("confirm step must not POST yet, got %d", nBefore)
	}
	if err := tt.Click("确认提交"); err != nil {
		t.Fatalf("click 确认提交: %v", err)
	}
	cosWaitFor(t, "gov request posted", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(posts) == 1
	})
	mu.Lock()
	got := posts[0]
	mu.Unlock()
	if got["app_id"] != "ai" {
		t.Errorf("post body app_id = %v", got["app_id"])
	}
	if _, has := got["scopes"]; has {
		t.Errorf("empty scopes must be omitted (backend defaults to all); body=%v", got)
	}
	cosWaitFor(t, "gov submit note", func() bool {
		st := cosAppsSt
		return st != nil && strings.Contains(st.note, "已提交应用治理申请")
	})
	// 提交后的回读刷新完成再收尾，避免留下在途 goroutine 影响后续测试。
	cosWaitFor(t, "gov refresh settled", func() bool {
		st := cosAppsSt
		return st != nil && !st.fetching && !st.loading
	})
}

// ---- 渲染+交互：策略要求原因时空原因被客户端拦下，不发请求 ----

func TestCosAppsGovPolicyReasonRequiredClientSide(t *testing.T) {
	cosResetAppsStateForTest(t)
	var mu sync.Mutex
	posted := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/apps":
			fmt.Fprint(w, `{"items":[{"app_id":"ai","name":"主 Agent","icon":"✦","kind":"internal","scopes":[],"available_scopes":["workspace:read"],"installed":false}],"count":1,"workspace_url":""}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/policy":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","policy":{"install_approval_required":true,"require_reason":true}}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/app-governance/requests":
			fmt.Fprint(w, `{"items":[],"count":0}`)
		case r.Method == "POST":
			mu.Lock()
			posted = true
			mu.Unlock()
			fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1100).Children(func() {
			a.cosAppsContent(c, s, themeLightForTest())
		})
	}, 1020, 1120)
	tt.Frame()
	cosWaitFor(t, "apps loaded for reason-required flow", func() bool {
		st := cosAppsSt
		return st != nil && !st.loading && st.apps != nil && st.policy != nil
	})
	cosAppsGetState().govApp = "ai"
	tt.Frame()
	if err := tt.Click("提交申请"); err != nil {
		t.Fatalf("click 提交申请: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "提交治理申请失败：当前治理策略要求填写申请原因") {
		t.Errorf("reason-required error missing; texts=%q", texts)
	}
	mu.Lock()
	defer mu.Unlock()
	if posted {
		t.Fatalf("client-side validation must prevent POST")
	}
}

// ---- 渲染：待审批请求卡 kind 中文 + 批准确认列出将授予的权限 ----

func TestCosAppsRequestCardKindAndApproveScopes(t *testing.T) {
	cosResetAppsStateForTest(t)
	cosAppsSt = &cosAppsState{
		tenant: "TEN-X",
		apps:   &cosAppsResp{Count: 1, Items: []cosAppItem{{AppID: "my-app", Name: "我的应用", Icon: "🧩", Kind: "custom", Installed: false}}},
		requests: []cosAppRequest{{
			ID: "APRQ-1", AppID: "my-app", Kind: "reauthorize", Scopes: []string{"workspace:read"},
			Reason: "需要", Status: "pending", CreatedBy: "老板",
		}},
	}
	s := cosAuditAppsPanel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1200).Children(func() {
			a.cosAppsContent(c, s, themeLightForTest())
		})
	}, 1020, 1220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "APRQ-1 · my-app · 重新授权申请") {
		t.Errorf("reauthorize kind label missing; texts=%q", texts)
	}
	if strings.Contains(texts, "其他类型") || strings.Contains(texts, "其他申请") {
		t.Errorf("kind label fallback leaked; texts=%q", texts)
	}
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("click 批准: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "将安装并授予权限：读取工作区（写审计）") {
		t.Errorf("approve confirm must list scopes; texts=%q", texts)
	}
}

// ---- 渲染：控制台模式面包屑回系统管理，不跳出控制台 ----

func TestCosConsoleBreadcrumbStaysInConsole(t *testing.T) {
	defer withConsoleURL("platform-admin", true)()
	consolePanel := &cosPanel{client: &cosClient{platform: true, role: "owner", tenant: ""}, section: cosSecApps, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(800).Height(300).Children(func() {
			a.cosSettingsBreadcrumb(c, consolePanel, themeLightForTest())
		})
	}, 820, 320)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "← 系统管理") || !strings.Contains(texts, "应用市场") {
		t.Errorf("console breadcrumb missing; texts=%q", texts)
	}
	if strings.Contains(texts, "← 设置") {
		t.Errorf("console breadcrumb must not offer 设置 (jumps out of console); texts=%q", texts)
	}
	normalPanel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, section: cosSecApps, prefix: "cosm-"}
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(800).Height(300).Children(func() {
			a.cosSettingsBreadcrumb(c, normalPanel, themeLightForTest())
		})
	}, 820, 320)
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(texts2, "← 设置") {
		t.Errorf("normal mode breadcrumb must keep 设置; texts=%q", texts2)
	}
}
