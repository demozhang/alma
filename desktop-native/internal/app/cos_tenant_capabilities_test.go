package app

// 租户能力注册表（能力注册表一期）前端测试：
//   · 真实 HTTP 路径（httptest mock 服务端，不 mock 客户端方法）；
//   · UVD / 盛包能力开/关决定左栏/右栏/⌘K 入口，且与旧展示名无关；
//   · 能力接口 404/403/5xx/旧后端 → 回退旧判定，不白屏不消失模块；
//   · 环境开关 COS_CAPABILITY_GATE=off 完全走旧路径；缓存命中不再发请求；
//   · 守卫：不得新增租户 ID 硬编码 / 租户名分支。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosCapTestSetup(t *testing.T) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	t.Setenv("COS_CAPABILITY_GATE", "on")
	cosTenantCapReset()
	t.Cleanup(cosTenantCapReset)
}

func cosCapTestCaps(domain string, overrides map[string]bool) map[string]bool {
	caps := map[string]bool{
		cosCapKeyWorkbench: true, cosCapKeyInbox: true, cosCapKeyNotifications: true,
		cosCapKeyApprovals: true, cosCapKeyApprovalCenter: true, cosCapKeyMembers: true,
		cosCapKeySettings: true, cosCapKeyWorkspaceFiles: true, cosCapKeyWorkLedger: true,
		cosCapKeyApps: true, cosCapKeySources: true, cosCapKeyConnectors: true,
		cosCapKeyCapabilities: true, cosCapKeyPluginTools: true, cosCapKeyConfigCenter: true,
		cosCapKeyAutomations: true, cosCapKeyOnboarding: true, cosCapKeyAIAssistant: true,
		cosCapKeyProactive: true, cosCapKeyVoice: true,
		cosCapKeyUnmannedWorkspace: false, cosCapKeyShengbaoWorkspace: false,
		cosCapKeyRoleAgents: false, cosCapKeyWorkflows: false, cosCapKeyOrders: false,
		cosCapKeyCustomers: false, cosCapKeyInventory: false, cosCapKeyAnalysis: false,
		cosCapKeyAlerts: false, cosCapKeyRules: false, cosCapKeyOpsAlerts: false,
		cosCapKeyDailyFinance: false, cosCapKeyFinanceTabs: false, cosCapKeyVehicles: false,
		cosCapKeyLLMGateway: false,
	}
	if domain == "uvd" {
		caps[cosCapKeyUnmannedWorkspace] = true
		caps[cosCapKeyOpsAlerts] = true
		caps[cosCapKeyDailyFinance] = true
		caps[cosCapKeyFinanceTabs] = true
		caps[cosCapKeyVehicles] = true
	}
	if domain == "shengbao" {
		caps[cosCapKeyShengbaoWorkspace] = true
		for _, k := range []string{cosCapKeyRoleAgents, cosCapKeyWorkflows, cosCapKeyOrders, cosCapKeyCustomers, cosCapKeyInventory, cosCapKeyAnalysis, cosCapKeyAlerts, cosCapKeyRules} {
			caps[k] = true
		}
	}
	for k, v := range overrides {
		caps[k] = v
	}
	return caps
}

func cosCapTestServer(t *testing.T, responses map[string]map[string]bool, status map[string]int, hits *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}
		const prefix, suffix = "/v1/tenants/", "/capability-registry"
		if !strings.HasPrefix(r.URL.Path, prefix) || !strings.HasSuffix(r.URL.Path, suffix) {
			http.NotFound(w, r)
			return
		}
		tid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix), suffix)
		if code := status[tid]; code >= 400 {
			http.Error(w, http.StatusText(code), code)
			return
		}
		caps, ok := responses[tid]
		if !ok {
			http.NotFound(w, r)
			return
		}
		keys := make([]string, 0, len(caps))
		sources := map[string]string{}
		for k := range caps {
			keys = append(keys, k)
			sources[k] = "test"
		}
		body := map[string]any{
			"tenant_id": tid, "schema_version": "2026-12-31.1", "version": "test-v1",
			"etag": "\"tcap-test\"", "domain": "test", "keys": keys,
			"capabilities": caps, "sources": sources,
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func cosCapTestWait(t *testing.T, tenant string) *cosTenantCapEntry {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		cosTenantCapMu.Lock()
		e := cosTenantCapByTenant[tenant]
		probing := cosTenantCapProbing[tenant]
		cosTenantCapMu.Unlock()
		if e != nil && !probing {
			return e
		}
		if time.Now().After(deadline) {
			t.Fatalf("能力表未加载完成: %s", tenant)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func cosCapTestClient(srv *httptest.Server, tenant, name, role string) *cosClient {
	return &cosClient{
		base: srv.URL, hc: srv.Client(), tenant: tenant, tenantName: name,
		role: role, roleLabel: "所有者", userID: "USR-CAP-TEST",
	}
}

func TestCosTenantCapabilityUVDOverridesLegacyName(t *testing.T) {
	cosCapTestSetup(t)
	const tid = "TEN-CAP-UVD-1"
	srv := cosCapTestServer(t, map[string]map[string]bool{
		tid: cosCapTestCaps("uvd", nil),
	}, nil, nil)
	c := cosCapTestClient(srv, tid, "华北运营主体甲", "owner")
	s := &cosPanel{client: c, prefix: "cap-uvd-"}
	if cosTenantIsUnmanned(s) {
		t.Fatal("加载前：旧展示名不含无人车，应回退为非无人车")
	}
	a := &App{}
	a.cosTenantCapEnsure(s)
	e := cosCapTestWait(t, tid)
	if !e.ok {
		t.Fatal("UVD 能力表应加载成功")
	}
	if !cosTenantIsUnmanned(s) {
		t.Fatal("加载后：unmanned_workspace=true 应覆盖旧展示名")
	}
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	cosMainSt = s
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(340).Height(920).Children(func() {
			a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
			a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
		})
	}, 360, 940)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"无人车运营", "真实功能", "12 项", "巡检", "报警 / 待卸确认", "财务对账", "车辆", "工作账本"} {
		if !strings.Contains(texts, want) {
			t.Errorf("UVD 能力生效后侧栏缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"岗位 Agent", "自动调度", "运营经理"} {
		if strings.Contains(texts, bad) {
			t.Errorf("UVD 能力生效后不应出现 %q\n%s", bad, texts)
		}
	}
}

func TestCosTenantCapabilityShengbaoBeatsLegacyNameAndGatesSections(t *testing.T) {
	cosCapTestSetup(t)
	const onID, offID = "TEN-CAP-SB-ON", "TEN-CAP-SB-OFF"
	srv := cosCapTestServer(t, map[string]map[string]bool{
		onID:  cosCapTestCaps("shengbao", nil),
		offID: cosCapTestCaps("shengbao", map[string]bool{cosCapKeyOrders: false, cosCapKeyWorkflows: false}),
	}, nil, nil)
	a := &App{}

	// 名称故意含「无人车」：能力 unmanned_workspace=false 应覆盖旧名，落盛包工作台（我的工作=inbox）。
	sOn := &cosPanel{client: cosCapTestClient(srv, onID, "无人车运营台账（测试改名）", "owner"), prefix: "cap-sb-"}
	if !cosTenantIsUnmanned(sOn) {
		t.Fatal("加载前：旧展示名含无人车，回退判定应为 true")
	}
	a.cosTenantCapEnsure(sOn)
	if e := cosCapTestWait(t, onID); !e.ok || !e.caps[cosCapKeyShengbaoWorkspace] {
		t.Fatalf("盛包能力表加载失败: %+v", e)
	}
	if cosTenantIsUnmanned(sOn) {
		t.Fatal("加载后：unmanned_workspace=false 应覆盖旧名（不再按名称认无人车）")
	}
	cosApplyProfileLanding(sOn)
	if sOn.section != cosSecInbox {
		t.Fatalf("盛包能力租户默认落点 = %q，want %q", sOn.section, cosSecInbox)
	}
	// 盛包全能力：右栏模块与导航含订单/客户/库存/分析/全部任务。
	visible := cosWBRightVisibleTabDefs(sOn)
	got := map[string]bool{}
	for _, d := range visible {
		got[d.id] = true
	}
	for _, id := range []string{cosWBRightTabTodo, cosWBRightTabMessages, cosWBRightTabTasks, cosWBRightTabOrders, cosWBRightTabCustomers, cosWBRightTabInventory, cosWBRightTabAnalysis, cosWBRightTabDocs, cosWBRightTabRules} {
		if !got[id] {
			t.Errorf("盛包能力开启时右栏缺模块 %q: %+v", id, got)
		}
	}
	// 关掉 orders/workflows：订单与全部任务从右栏/导航消失；其它模块保留。
	sOff := &cosPanel{client: cosCapTestClient(srv, offID, "普通运营租户", "owner"), prefix: "cap-sb-off-"}
	a.cosTenantCapEnsure(sOff)
	if e := cosCapTestWait(t, offID); !e.ok {
		t.Fatal("关能力租户能力表加载失败")
	}
	gotOff := map[string]bool{}
	for _, d := range cosWBRightVisibleTabDefs(sOff) {
		gotOff[d.id] = true
	}
	for _, id := range []string{cosWBRightTabOrders, cosWBRightTabTasks} {
		if gotOff[id] {
			t.Errorf("能力关闭 (%s=false) 时右栏不应出现 %q", id, id)
		}
	}
	for _, id := range []string{cosWBRightTabCustomers, cosWBRightTabInventory, cosWBRightTabAnalysis, cosWBRightTabDocs} {
		if !gotOff[id] {
			t.Errorf("其它能力开启时右栏应保留 %q", id)
		}
	}
	// 导航行（真实渲染）：on 显示订单，off 不显示订单。
	renderNav := func(s *cosPanel, h int) string {
		tt := ui.NewTester(func(ctx *ui.Context) {
			ui.Column(ctx).Width(320).Height(float32(h)).Children(func() { a.cosNavListRows(ctx, s, themeLightForTest()) })
		}, 340, h+20)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	navOn := renderNav(sOn, 1000)
	if !strings.Contains(navOn, "订单") || !strings.Contains(navOn, "全部任务") {
		t.Errorf("盛包能力开启时左栏应显示订单与全部任务\n%s", navOn)
	}
	// sOff 需要非 owner? owner 也能渲染 IA 全量导航；订单应被能力裁掉。
	navOff := renderNav(sOff, 1000)
	if strings.Contains(navOff, "订单") {
		t.Errorf("orders 能力关闭时左栏不应显示订单\n%s", navOff)
	}
	if !strings.Contains(navOff, "客户") {
		t.Errorf("customers 能力开启时左栏应保留客户\n%s", navOff)
	}
}

func TestCosTenantCapabilityUVDNavGateOnOff(t *testing.T) {
	cosCapTestSetup(t)
	const onID, offID = "TEN-CAP-UVD-ON", "TEN-CAP-UVD-OFF"
	srv := cosCapTestServer(t, map[string]map[string]bool{
		onID:  cosCapTestCaps("uvd", nil),
		offID: cosCapTestCaps("uvd", map[string]bool{cosCapKeyOpsAlerts: false, cosCapKeyVehicles: false}),
	}, nil, nil)
	a := &App{}
	renderSidebar := func(s *cosPanel) string {
		oldMain := cosMainSt
		t.Cleanup(func() { cosMainSt = oldMain })
		cosMainSt = s
		tt := ui.NewTester(func(ctx *ui.Context) {
			ui.Column(ctx).Width(340).Height(920).Children(func() {
				a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
				a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
			})
		}, 360, 940)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	sOn := &cosPanel{client: cosCapTestClient(srv, onID, "无人车运营台账", "owner"), prefix: "cap-uon-"}
	a.cosTenantCapEnsure(sOn)
	cosCapTestWait(t, onID)
	textsOn := renderSidebar(sOn)
	if !strings.Contains(textsOn, "报警 / 待卸确认") || !strings.Contains(textsOn, "车辆") {
		t.Errorf("UVD 能力开启时侧栏应含报警与车辆\n%s", textsOn)
	}
	sOff := &cosPanel{client: cosCapTestClient(srv, offID, "无人车运营台账", "owner"), prefix: "cap-uoff-"}
	a.cosTenantCapEnsure(sOff)
	cosCapTestWait(t, offID)
	textsOff := renderSidebar(sOff)
	for _, hidden := range []string{"报警 / 待卸确认", "车辆状态与档案", "排布"} {
		if strings.Contains(textsOff, hidden) {
			t.Errorf("UVD 能力关闭时侧栏不应含 %q\n%s", hidden, textsOff)
		}
	}
	if !strings.Contains(textsOff, "今日运营 · 任务与车辆") {
		t.Errorf("UVD 基础模块应保留今日运营\n%s", textsOff)
	}
	// ⌘K 入口同样按能力裁剪。
	palOn := a.cosPaletteItems(sOn)
	palOff := a.cosPaletteItems(sOff)
	hasKey := func(items []cosPalItem, key string) bool {
		for _, it := range items {
			if it.key == key {
				return true
			}
		}
		return false
	}
	if !hasKey(palOn, "uvd-alerts") || hasKey(palOff, "uvd-alerts") {
		t.Errorf("⌘K 报警入口应随 ops_alerts 能力开/关")
	}
}

func TestCosTenantCapabilityFailureFallsBackToLegacy(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{"旧后端 404", 404},
		{"无权限 403", 403},
		{"服务端 500", 500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cosCapTestSetup(t)
			const tid = "TEN-CAP-FAIL"
			srv := cosCapTestServer(t, map[string]map[string]bool{}, map[string]int{tid: tc.status}, nil)
			c := cosCapTestClient(srv, tid, "无人车运营台账", "owner")
			s := &cosPanel{client: c, prefix: "cap-fail-"}
			a := &App{}
			a.cosTenantCapEnsure(s)
			e := cosCapTestWait(t, tid)
			if e.ok {
				t.Fatal("失败状态不应标记为已加载")
			}
			if !cosTenantIsUnmanned(s) {
				t.Fatal("失败回退：旧展示名含无人车应仍判为无人车（不白屏、不消失模块）")
			}
			oldMain := cosMainSt
			t.Cleanup(func() { cosMainSt = oldMain })
			cosMainSt = s
			tt := ui.NewTester(func(ctx *ui.Context) {
				ui.Column(ctx).Width(340).Height(920).Children(func() {
					a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
					a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
				})
			}, 360, 940)
			tt.Frame()
			texts := strings.Join(tt.Texts(), "\n")
			if !strings.Contains(texts, "无人车运营") || !strings.Contains(texts, "真实功能") {
				t.Errorf("回退后 UVD 侧栏应保持原样\n%s", texts)
			}
		})
	}
}

func TestCosTenantCapabilityGateOffUsesLegacyAndNoRequest(t *testing.T) {
	cosCapTestSetup(t)
	t.Setenv("COS_CAPABILITY_GATE", "off")
	const tid = "TEN-CAP-GATE-OFF"
	var hits int32
	srv := cosCapTestServer(t, map[string]map[string]bool{
		tid: cosCapTestCaps("uvd", nil),
	}, nil, &hits)
	c := cosCapTestClient(srv, tid, "华北运营主体乙", "owner")
	s := &cosPanel{client: c, prefix: "cap-off-"}
	a := &App{}
	a.cosTenantCapEnsure(s)
	time.Sleep(30 * time.Millisecond)
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("COS_CAPABILITY_GATE=off 不应发能力表请求，got %d", got)
	}
	if cosTenantIsUnmanned(s) {
		t.Fatal("关闭能力门控：旧名不含无人车应保持旧判定 false")
	}
	if v, ok := cosTenantCapEnabled(s, cosCapKeyUnmannedWorkspace); ok || v {
		t.Fatal("关闭能力门控：cosTenantCapEnabled 应返回未加载")
	}
}

func TestCosTenantCapabilityCacheHitSkipsRequest(t *testing.T) {
	cosCapTestSetup(t)
	const tid = "TEN-CAP-CACHE"
	var hits int32
	srv := cosCapTestServer(t, map[string]map[string]bool{
		tid: cosCapTestCaps("uvd", nil),
	}, nil, &hits)
	c := cosCapTestClient(srv, tid, "缓存租户", "owner")
	s := &cosPanel{client: c, prefix: "cap-cache-"}
	a := &App{}
	a.cosTenantCapEnsure(s)
	cosCapTestWait(t, tid)
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("首次拉取请求数 = %d，want 1", got)
	}
	if !cosTenantIsUnmanned(s) {
		t.Fatal("能力加载后应判为无人车")
	}
	// 清内存（模拟刷新/重开）→ 从 prefs 缓存命中，不再发请求。
	cosTenantCapReset()
	a.cosTenantCapEnsure(s)
	time.Sleep(30 * time.Millisecond)
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("缓存命中不应再发请求，got %d", got)
	}
	if !cosTenantIsUnmanned(s) {
		t.Fatal("缓存命中后能力仍应生效")
	}
	// 同租户重复 ensure 幂等，不再请求。
	a.cosTenantCapEnsure(s)
	time.Sleep(20 * time.Millisecond)
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("重复 ensure 不应再发请求，got %d", got)
	}
}

func TestCosTenantCapabilityViewerReadOnlyStillGated(t *testing.T) {
	cosCapTestSetup(t)
	const tid = "TEN-CAP-VIEWER"
	srv := cosCapTestServer(t, map[string]map[string]bool{
		tid: cosCapTestCaps("shengbao", nil),
	}, nil, nil)
	c := cosCapTestClient(srv, tid, "只读租户", "viewer")
	s := &cosPanel{client: c, prefix: "cap-ro-"}
	a := &App{}
	a.cosTenantCapEnsure(s)
	if e := cosCapTestWait(t, tid); !e.ok {
		t.Fatal("viewer 只读也应拿到能力表（只读接口）")
	}
	if cosTenantIsUnmanned(s) {
		t.Fatal("viewer 盛包租户不应判为无人车")
	}
	if c.cosCanOperate() || c.cosCanDecide() || c.cosCanApprove() {
		t.Fatal("viewer 角色仍应为只读（能力表不改变写权限）")
	}
	// 渲染导航不 panic、不出现写操作入口文案。
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(320).Height(800).Children(func() { a.cosNavListRows(ctx, s, themeLightForTest()) })
	}, 340, 820)
	tt.Frame()
	if len(tt.Texts()) == 0 {
		t.Fatal("只读账号导航渲染为空")
	}
}

// stripGoComments 去注释保留字符串字面量（守卫用；够用即可，不做完整词法分析）。
func stripGoComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	inStr, inRaw, inBlock := false, false, false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inBlock {
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				inBlock = false
				i++
			}
			continue
		}
		if inStr {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		if inRaw {
			b.WriteByte(c)
			if c == '`' {
				inRaw = false
			}
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) {
					b.WriteByte('\n')
				}
				continue
			}
			if src[i+1] == '*' {
				inBlock = true
				i++
				continue
			}
		}
		if c == '"' {
			inStr = true
		} else if c == '`' {
			inRaw = true
		}
		b.WriteByte(c)
	}
	return b.String()
}

func TestCosTenantCapabilityGuard(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	// 仅这些文件允许保留旧展示名口径（已登记债务）：
	//   cos_tenant_capabilities.go = 能力表不可用时的回退 cosTenantIsUnmannedLegacy；
	//   cos_sections.go = 租户切换选择器（无能力缓存的其它租户只能按展示名找，见边界文档）；
	//   cos_board_scope.go / cos_proprietary.go / cos_reconcile_ops.go = 纯显示标签；
	//   cos_unmanned_brief.go = 错误文案判断。
	allowName := map[string]bool{
		"cos_tenant_capabilities.go": true,
		"cos_sections.go":            true,
		"cos_board_scope.go":         true,
		"cos_proprietary.go":         true,
		"cos_reconcile_ops.go":       true,
		"cos_unmanned_brief.go":      true,
	}
	tenantIDRe := regexp.MustCompile(`TEN-[0-9A-F]{12,}|TEN-\d{8,}`)
	nameBranchRe := regexp.MustCompile(`(?:strings\.(?:Contains|HasPrefix|HasSuffix)\([^\n]*"(?:无人车|盛包)"|==\s*"(?:无人车|盛包)"|!=\s*"(?:无人车|盛包)")`)
	defRe := regexp.MustCompile(`func cosTenantIsUnmanned\(`)
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		code := stripGoComments(string(raw))
		if loc := tenantIDRe.FindString(code); loc != "" {
			t.Errorf("%s 出现硬编码租户 ID %q（禁止新增租户 ID 分支）", name, loc)
		}
		if defRe.MatchString(code) && name != "cos_tenant_capabilities.go" {
			t.Errorf("%s 重复定义 cosTenantIsUnmanned（唯一入口应在 cos_tenant_capabilities.go）", name)
		}
		if !allowName[name] {
			if m := nameBranchRe.FindString(code); m != "" {
				t.Errorf("%s 出现租户名分支 %q（改用 cosTenantCapEnabled/cosTenantIsUnmanned；如确需遗留请登记 allowlist 与边界文档）", name, m)
			}
		}
	}
	// 能力入口必须真的读能力表，而不是名字。
	capSrc, err := os.ReadFile("cos_tenant_capabilities.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(capSrc), "cosTenantCapEnabled(s, cosCapKeyUnmannedWorkspace)") {
		t.Error("cosTenantIsUnmanned 必须优先走能力表")
	}
	// 关键行为文件不得回退为直接读租户名。
	for _, f := range []string{"cos_ops_alerts.go", "cos_mywork.go", "cos_workbench_right_tabs.go", "cos_uvd_workbench.go"} {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stripGoComments(string(raw)), `"无人车"`) {
			t.Errorf("%s 不应再含裸租户名判定", f)
		}
	}
}

// TestCosTenantCapabilityParityWithLegacyForUVDAndShengbao 守卫「开启能力门控前后，UVD / 盛包
// 现网页面外观与功能入口一致」：以租户真实展示名（无人车运营台账 / 盛包运营）分别跑
// COS_CAPABILITY_GATE=off（旧判定）与 on（能力表已加载），比较侧栏文字、⌘K 键集合、
// 右栏 tab / UVD 侧栏与右栏模块集合、以及 cosTenantIsUnmanned 判定。
func TestCosTenantCapabilityParityWithLegacyForUVDAndShengbao(t *testing.T) {
	type snap struct {
		unmanned bool
		nav      string
		palKeys  string
		right    string
	}
	capture := func(t *testing.T, a *App, s *cosPanel, kind string) snap {
		t.Helper()
		var nav string
		oldMain := cosMainSt
		cosMainSt = s
		defer func() { cosMainSt = oldMain }()
		tt := ui.NewTester(func(ctx *ui.Context) {
			ui.Column(ctx).Width(340).Height(920).Children(func() {
				if kind == "uvd" {
					a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
					a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
				} else {
					a.cosNavListRows(ctx, s, themeLightForTest())
				}
			})
		}, 360, 940)
		tt.Frame()
		nav = strings.Join(tt.Texts(), "\n")
		pal := a.cosPaletteItems(s)
		keys := make([]string, 0, len(pal))
		for _, it := range pal {
			keys = append(keys, it.key)
		}
		var right []string
		if kind == "uvd" {
			for _, d := range cosUVDRightVisibleDefs(s) {
				right = append(right, d.sec)
			}
		} else {
			for _, d := range cosWBRightVisibleTabDefs(s) {
				right = append(right, d.id)
			}
		}
		return snap{unmanned: cosTenantIsUnmanned(s), nav: nav, palKeys: strings.Join(keys, ","), right: strings.Join(right, ",")}
	}

	for _, tc := range []struct {
		name, kind, tid, legacyName, domain string
	}{
		{"UVD", "uvd", "TEN-CAP-PARITY-UVD", "无人车运营台账", "uvd"},
		{"盛包", "shengbao", "TEN-CAP-PARITY-SB", "盛包运营", "shengbao"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cosCapTestSetup(t)
			srv := cosCapTestServer(t, map[string]map[string]bool{tc.tid: cosCapTestCaps(tc.domain, nil)}, nil, nil)
			c := cosCapTestClient(srv, tc.tid, tc.legacyName, "owner")
			s := &cosPanel{client: c, prefix: "cap-parity-"}
			a := &App{}
			// 旧口径（门控关闭）
			t.Setenv("COS_CAPABILITY_GATE", "off")
			cosTenantCapReset()
			legacy := capture(t, a, s, tc.kind)
			// 新口径（门控开启 + 能力表已加载）
			cosCapTestSetup(t)
			a.cosTenantCapEnsure(s)
			e := cosCapTestWait(t, tc.tid)
			if !e.ok {
				t.Fatal("能力表加载失败")
			}
			capGate := capture(t, a, s, tc.kind)
			if legacy.unmanned != capGate.unmanned {
				t.Errorf("cosTenantIsUnmanned 门控前后不一致: legacy=%v cap=%v", legacy.unmanned, capGate.unmanned)
			}
			if legacy.nav != capGate.nav {
				t.Errorf("侧栏外观门控前后不一致\n--- legacy ---\n%s\n--- capability ---\n%s", legacy.nav, capGate.nav)
			}
			if legacy.palKeys != capGate.palKeys {
				t.Errorf("⌘K 入口门控前后不一致\nlegacy=%s\ncap=%s", legacy.palKeys, capGate.palKeys)
			}
			if legacy.right != capGate.right {
				t.Errorf("右栏模块门控前后不一致: legacy=%s cap=%s", legacy.right, capGate.right)
			}
		})
	}
}
