package app

// 新建数据源向导 + 应用↔数据源双向入口守卫测试（2026-12-30 feat/data-align-wizard-20261230）：
//   · 基础信息校验与后端同尺（slug/长度/凭据白名单）
//   · 步骤状态机：前进/后退/往返不丢已填内容；非法输入挡在当前步不发请求
//   · 映射组包与注册体：数值字段必填单位、access_mode=read_only、凭据只写不读
//   · mock HTTP 断言调用顺序与路径：discover-fields → app-plugins → preview-align → sync
//   · 失败/冲突/取消：注册 422 中文主文案不露英文、未注册不允许预览/同步、取消确认
//   · 渲染守卫：viewer 不渲染写入口、控制台 drill-in 只读、owner 可见
//   · 应用↔插件双向入口：应用卡已关联/未关联两态与跳转、数据源卡来源应用与入口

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

func cosWizardResetForTest(t *testing.T, src *cossourcesState) {
	t.Helper()
	oldSrc, oldEdit, oldWiz, oldDrill := cossourceSt, cosSourcesPluginEditSt, cosWizardSt, cosConsoleDrillSt
	cosTechOpenSt = map[string]bool{}
	cossourceSt = src
	cosSourcesPluginEditSt = &cosSourcesPluginEdit{pluginID: "other-plugin"}
	cosWizardSt = nil
	cosConsoleDrillSt = nil
	t.Cleanup(func() {
		cossourceSt, cosSourcesPluginEditSt, cosWizardSt, cosConsoleDrillSt = oldSrc, oldEdit, oldWiz, oldDrill
	})
}

// cosWizardSeedIdlePagesForTest 预置相邻分区的已加载状态，让导航点击触发的 Ensure 不真发请求
// （这些测试的面板 client 没有 hc；真发会 nil panic，也不属于本测试范围）。
func cosWizardSeedIdlePagesForTest(t *testing.T, src *cossourcesState) {
	t.Helper()
	oldSrc, oldApps, oldCfg := cossourceSt, cosAppsSt, cosConfigCenterSt
	if src == nil {
		src = &cossourcesState{tenant: "TEN-X", data: &cosSourceData{
			Plugins: []cosDataPlugin{}, Per: map[string]*cosDataPluginState{}, Health: &cosDataHealth{},
			Apps: map[string]cosSourceAppLink{},
		}}
	}
	cossourceSt = src
	cosAppsSt = &cosAppsState{tenant: "TEN-X", apps: &cosAppsResp{Count: 0}, pluginIDs: map[string]bool{}}
	cosConfigCenterSt = &cosConfigCenterState{tenant: "TEN-X", plugins: []cosConfigPlugin{}, selected: ""}
	t.Cleanup(func() { cossourceSt, cosAppsSt, cosConfigCenterSt = oldSrc, oldApps, oldCfg })
}

// ---- 纯函数：基础信息校验（与后端 PluginIn 同尺）----

func TestCosWizardValidateBasics(t *testing.T) {
	if err := cosWizardValidateBasics("my-source", "我的数据源", "🧩", "", "https://d.example.com/list", "", "bearer_token", "s"); err != nil {
		t.Fatalf("valid = %v", err)
	}
	// 凭据留空合法（匿名访问）；auth_type 空默认令牌。
	if err := cosWizardValidateBasics("ok-id", "名称", "", "", "", "", "", ""); err != nil {
		t.Fatalf("empty credential = %v", err)
	}
	cases := []struct {
		name               string
		id, nm, icon, desc string
		du, au, secret     string
		want               string
	}{
		{"id too short", "a", "x", "", "", "", "bearer_token", "", "2-31"},
		{"id too long", strings.Repeat("a", 32), "x", "", "", "", "bearer_token", "", "2-31"},
		{"id uppercase", "Upper", "x", "", "", "", "bearer_token", "", "小写"},
		{"id leading dash", "-abc", "x", "", "", "", "bearer_token", "", "首字符"},
		{"name required", "ok-id", "", "", "", "", "bearer_token", "", "名称必填"},
		{"name too long", "ok-id", strings.Repeat("长", 61), "", "", "", "bearer_token", "", "60 字"},
		{"secret too long", "ok-id", "x", "", "", "", "bearer_token", strings.Repeat("s", 501), "500 字"},
		{"bad auth type with secret", "ok-id", "x", "", "", "", "weird", "s", "凭据类型"},
	}
	for _, c := range cases {
		if err := cosWizardValidateBasics(c.id, c.nm, c.icon, c.desc, c.du, "", c.au, c.secret); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err=%v want contains %q", c.name, err, c.want)
		}
	}
}

// ---- 纯函数：步骤状态机 + 往返不丢数据 ----

func TestCosWizardStateMachineKeepsDataOnBackAndForward(t *testing.T) {
	st := &cosSourceWizardState{open: true, step: cosWizStepBasics, authType: "bearer_token", objType: "customer",
		pluginID: "my-source", name: "我的数据源", dataURL: "https://d.example.com/list",
		secret: "token-1", sourcePath: "data.rows", idField: "id"}
	// 基础信息 → 连接测试：直接通过（校验只发生在换步时）。
	if got, err := cosWizardAdvance(st); got != cosWizStepProbe || err != nil {
		t.Fatalf("advance to probe: step=%d err=%v", got, err)
	}
	// 连接测试 → 字段映射：data_url 非空且没测试过 → 挡住。
	if got, err := cosWizardAdvance(st); got != cosWizStepProbe || err == nil || !strings.Contains(err.Error(), "连接测试") {
		t.Fatalf("probe gate: step=%d err=%v", got, err)
	}
	// 完成连接测试（模拟发现结果）→ 通过，进入映射并预填建议。
	st.probeRes = &cosDiscoverFieldsResp{
		Rows: 2, SuggestedMap: map[string]string{"phone": "phone", "name": "customer_name"},
		SuggestedIDField: cosWizStrPtr("id"), Fields: []cosDiscoverField{{Name: "phone"}},
	}
	if got, err := cosWizardAdvance(st); got != cosWizStepMapping || err != nil {
		t.Fatalf("advance to mapping: step=%d err=%v", got, err)
	}
	if st.idField != "id" || len(st.mapRows) != 2 {
		t.Fatalf("prefill: idField=%q rows=%d", st.idField, len(st.mapRows))
	}
	// 回基础信息再回来：所有输入保留（不丢数据）。
	cosWizardBack(st)
	cosWizardBack(st)
	if st.step != cosWizStepBasics || st.pluginID != "my-source" || st.secret != "token-1" || st.dataURL != "https://d.example.com/list" {
		t.Fatalf("back lost data: %+v", st)
	}
	cosWizardAdvance(st) // → probe
	cosWizardAdvance(st) // → mapping（已有 mapRows，不覆盖）
	if len(st.mapRows) != 2 || st.mapRows[0].Source != "name" {
		t.Fatalf("rows lost or clobbered: %+v", st.mapRows)
	}
	// 映射 → 注册：行合法（phone/customer_name 非数值）→ 通过。
	if got, err := cosWizardAdvance(st); got != cosWizStepRegister || err != nil {
		t.Fatalf("advance to register: step=%d err=%v", got, err)
	}
	// 没保存注册 → 挡住预览。
	if got, err := cosWizardAdvance(st); got != cosWizStepRegister || err == nil || !strings.Contains(err.Error(), "保存注册") {
		t.Fatalf("register gate: step=%d err=%v", got, err)
	}
	st.registeredID = "my-source"
	cosWizardAdvance(st) // → preview
	cosWizardAdvance(st) // → sync
	if st.step != cosWizStepSync {
		t.Fatalf("final step = %d", st.step)
	}
}

func cosWizStrPtr(s string) *string { return &s }

// ---- 纯函数：映射组包 / 注册体 ----

func TestCosWizardMappingConfigAndRegisterBody(t *testing.T) {
	// 数值标准字段缺单位 → 拦（与「映射与权限」页同尺）。
	_, err := cosWizardMappingConfig("customer", "", "id", []cosMappingRow{{Source: "amount", Target: "balance_cents"}})
	if err == nil || !strings.Contains(err.Error(), "必须填写单位") {
		t.Fatalf("numeric unit gate: %v", err)
	}
	// 空行跳过、合法行通过。
	cfg, err := cosWizardMappingConfig("customer", "data.rows", "id", []cosMappingRow{
		{Source: "amount", Target: "balance_cents", Unit: "分"},
		{Source: "phone", Target: "phone", Meaning: "联系电话"},
	})
	if err != nil {
		t.Fatal(err)
	}
	objs, _ := cfg["objects"].([]any)
	m, _ := objs[0].(map[string]any)
	if m["type"] != "customer" || m["id_field"] != "id" || m["source_path"] != "data.rows" {
		t.Fatalf("object = %+v", m)
	}
	cfgNoPath, err := cosWizardMappingConfig("customer", "  ", "id", []cosMappingRow{
		{Source: "phone", Target: "phone"},
	})
	if err != nil {
		t.Fatal(err)
	}
	objsNoPath, _ := cfgNoPath["objects"].([]any)
	mNoPath, _ := objsNoPath[0].(map[string]any)
	if _, has := mNoPath["source_path"]; has {
		t.Fatalf("empty source_path must be omitted: %+v", mNoPath)
	}
	fm, _ := m["field_map"].(map[string]any)
	if len(fm) != 2 {
		t.Fatalf("field_map = %+v", fm)
	}
	// 注册体：plugin_type/access_mode 固定；凭据只在填了 secret 时带。
	body := cosWizardRegisterBody("my-source", "名", "🧩", "", "https://d.example.com/x", "", "basic", "u:p", cfg)
	if body["plugin_type"] != "custom" || body["access_mode"] != "read_only" {
		t.Fatalf("body = %+v", body)
	}
	cred, _ := body["credential"].(map[string]any)
	if cred["auth_type"] != "basic" || cred["secret"] != "u:p" {
		t.Fatalf("credential = %+v", cred)
	}
	body2 := cosWizardRegisterBody("my-source", "名", "🧩", "", "https://d.example.com/x", "", "bearer_token", "", cfg)
	if _, has := body2["credential"]; has {
		t.Fatalf("empty secret must omit credential: %+v", body2)
	}
}

func TestCosWizardRowsFromSuggestAndSummaries(t *testing.T) {
	res := &cosDiscoverFieldsResp{SuggestedMap: map[string]string{"z_name": "customer_name", "a_phone": "phone"}}
	rows := cosWizardRowsFromSuggest(res)
	if len(rows) != 2 || rows[0].Source != "a_phone" || rows[0].Target != "phone" || rows[0].Meaning != "联系电话" {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[1].Source != "z_name" || rows[1].Meaning != "客户名称" {
		t.Fatalf("rows[1] = %+v", rows[1])
	}
	if got := cosWizardProbeSummary(&cosDiscoverFieldsResp{Rows: 3, Fields: make([]cosDiscoverField, 4), SuggestedMap: map[string]string{"a": "b"}, Unmapped: []string{"x"}}); !strings.Contains(got, "3 行") || !strings.Contains(got, "4 个字段") {
		t.Errorf("probe summary = %q", got)
	}
	if got := cosWizardIDCheckText(map[string]any{"id_field": "id", "unique": true, "dup_count": float64(0), "checked_rows": float64(50)}); !strings.Contains(got, "未发现重复") {
		t.Errorf("id check unique = %q", got)
	}
	if got := cosWizardIDCheckText(map[string]any{"id_field": "id", "unique": false, "dup_count": float64(2), "checked_rows": float64(50)}); !strings.Contains(got, "2 处重复") || !strings.Contains(got, "覆盖丢行") {
		t.Errorf("id check dup = %q", got)
	}
	if got := cosWizardPreviewSummary(&cosPreviewAlignResp{WillSync: false, Note: "数据接口为空：本次只注册、不同步（不会去读任何接口）。"}); !strings.Contains(got, "只注册、不同步") {
		t.Errorf("preview empty = %q", got)
	}
	if got := cosWizardPreviewSummary(&cosPreviewAlignResp{WillSync: true, Rows: 2, AccessMode: "read_only", SampleRows: []any{map[string]any{}}}); !strings.Contains(got, "试对齐 2 行") || !strings.Contains(got, "只读接入") {
		t.Errorf("preview ok = %q", got)
	}
	if got := cosWizardRegisterNote(&cosPluginRegisterResp{OK: true, ID: "my-source", Action: "created"}, "my-source"); !strings.Contains(got, "已注册数据源 my-source") || !strings.Contains(got, "写审计") {
		t.Errorf("register note = %q", got)
	}
	if got := cosWizardRegisterNote(&cosPluginRegisterResp{OK: true, ID: "my-source", Action: "updated"}, "my-source"); !strings.Contains(got, "已更新数据源") {
		t.Errorf("register updated note = %q", got)
	}
	// 取消确认：有内容才问。
	if cosWizardHasContent(&cosSourceWizardState{}) {
		t.Errorf("empty wizard should not need confirm")
	}
	if !cosWizardHasContent(&cosSourceWizardState{pluginID: "x"}) || !cosWizardHasContent(&cosSourceWizardState{mapRows: []cosMappingRow{{}}}) {
		t.Errorf("filled wizard must need confirm")
	}
}

// ---- mock HTTP：调用顺序与路径 ----

func TestCosWizardHTTPFlowOrder(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/app-plugins/discover-fields":
			fmt.Fprint(w, `{"rows":2,"fields":[{"name":"phone"}],"suggested_map":{"phone":"phone"},"unmapped":[],"suggested_id_field":"id","id_check":{"id_field":"id","unique":true}}`)
		case "/v1/tenants/TEN-X/app-plugins":
			fmt.Fprint(w, `{"ok":true,"id":"my-source","action":"created"}`)
		case "/v1/tenants/TEN-X/app-plugins/my-source/preview-align":
			fmt.Fprint(w, `{"ok":true,"plugin_id":"my-source","access_mode":"read_only","will_sync":true,"rows":2,"sample_rows":[],"id_check":{},"alignment_report":{"aligned":2},"mapping_preview":[],"read_only":true}`)
		case "/v1/tenants/TEN-X/app-plugins/my-source/sync":
			fmt.Fprint(w, `{"ok":true,"id":"my-source","total":2,"complete":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	if _, err := c.cosPluginDiscoverFieldsFor("TEN-X", map[string]any{"data_url": "https://d.example.com/x", "token": "t"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosPluginRegisterFor("TEN-X", map[string]any{"id": "my-source"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosPluginPreviewAlignFor("TEN-X", "my-source", map[string]any{"data_url": "https://d.example.com/x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.cosPluginSyncFor("TEN-X", "my-source"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"POST /v1/tenants/TEN-X/app-plugins/discover-fields",
		"POST /v1/tenants/TEN-X/app-plugins",
		"POST /v1/tenants/TEN-X/app-plugins/my-source/preview-align",
		"POST /v1/tenants/TEN-X/app-plugins/my-source/sync",
	}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v", calls)
	}
	for i, w := range want {
		if calls[i] != w {
			t.Fatalf("calls[%d] = %q, want %q (all: %v)", i, calls[i], w, calls)
		}
	}
	if bodies[0]["data_url"] != "https://d.example.com/x" || bodies[0]["token"] != "t" {
		t.Fatalf("discover body = %v", bodies[0])
	}
	if bodies[1]["id"] != "my-source" {
		t.Fatalf("register body = %v", bodies[1])
	}
	if bodies[3]["source_url"] == "" {
		t.Fatalf("sync body missing source_url: %v", bodies[3])
	}
}

// ---- 失败/冲突/取消：注册 422 中文主文案、未注册不允许预览/同步 ----

func TestCosWizardRegisterErrorChineseAndNoPreviewOrSyncBeforeRegister(t *testing.T) {
	var mu sync.Mutex
	var posts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		posts = append(posts, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"code":"INVALID_OBJECT_MAPPING","title":"Invalid object mapping","detail":"config.objects[0]: objects[].type=bogus 不是已知类型（支持：...）"}`)
	}))
	defer srv.Close()
	s := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	old := cosWizardSt
	cosWizardSt = &cosSourceWizardState{
		open: true, step: cosWizStepRegister, authType: "bearer_token", objType: "customer",
		pluginID: "my-source", name: "我的数据源", dataURL: "https://d.example.com/x",
		mapRows: []cosMappingRow{{Source: "phone", Target: "phone"}},
	}
	t.Cleanup(func() { cosWizardSt = old })
	a.cosWizardRegister(s)
	cosWaitFor(t, "register error", func() bool {
		st := cosWizardGetState()
		return st != nil && st.regBusy == "" && st.regErr != ""
	})
	st := cosWizardGetState()
	if !strings.Contains(st.regErr, "字段映射声明有误") {
		t.Fatalf("regErr = %q", st.regErr)
	}
	for _, bad := range []string{"INVALID_OBJECT_MAPPING", "bogus", "Invalid object mapping"} {
		// 主文案不露英文；原始错误进技术详情（cosHumanErrorBlock 折叠）。
		main := cosHumanErrorText(st.regErr)
		if strings.Contains(main, bad) {
			t.Errorf("regErr leaks %q: %q", bad, main)
		}
	}
	// 注册失败后未保存：预览/同步被客户端拦，不发请求。
	a.cosWizardPreview(s)
	if st.prevErr != "请先保存注册再预览对齐" {
		t.Fatalf("prevErr = %q", st.prevErr)
	}
	a.cosWizardSync(s)
	if st.syncErr != "请先保存注册再同步" {
		t.Fatalf("syncErr = %q", st.syncErr)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(posts) != 1 || posts[0] != "POST /v1/tenants/TEN-X/app-plugins" {
		t.Fatalf("posts = %v", posts)
	}
}

// ---- 渲染守卫：viewer 不渲染写入口、控制台 drill-in 只读、owner 可见 ----

func TestCosSourcesWizardEntryGatedByRole(t *testing.T) {
	src := &cossourcesState{tenant: "TEN-X", data: &cosSourceData{
		Plugins: []cosDataPlugin{},
		Per:     map[string]*cosDataPluginState{},
		Health:  &cosDataHealth{},
		Apps:    map[string]cosSourceAppLink{},
	}}
	a := &App{}
	render := func(panel *cosPanel, label string) string {
		cosWizardResetForTest(t, src)
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(800).Children(func() {
				a.cossourcesContent(c, panel, themeLightForTest())
			})
		}, 1020, 820)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	owner := render(&cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}, "owner")
	if !strings.Contains(owner, "＋添加数据源") {
		t.Errorf("owner must see wizard entry; texts=%q", owner)
	}
	viewer := render(&cosPanel{client: &cosClient{role: "viewer", tenant: "TEN-X"}, prefix: "cosm-"}, "viewer")
	if strings.Contains(viewer, "＋添加数据源") {
		t.Errorf("viewer must not see wizard entry; texts=%q", viewer)
	}
	// 控制台 drill-in（平台管理员选了目标租户）：只读，不渲染写入口。
	defer withConsoleURL("platform-admin", true)()
	cosWizardResetForTest(t, src)
	consolePanel := &cosPanel{client: &cosClient{platform: true, role: "owner", tenant: ""}, section: cosSecSources, prefix: "cosm-"}
	cosConsoleDrillGetState().tenantID = "TEN-X"
	ttConsole := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(800).Children(func() {
			a.cossourcesContent(c, consolePanel, themeLightForTest())
		})
	}, 1020, 820)
	ttConsole.Frame()
	console := strings.Join(ttConsole.Texts(), "\n")
	if strings.Contains(console, "＋添加数据源") {
		t.Errorf("console drill-in must stay read-only; texts=%q", console)
	}
	cosConsoleDrillGetState().tenantID = ""
}

// ---- 渲染+交互：六步全流程（mock 后端断言调用顺序与请求体）----

func TestCosWizardFullFlowUI(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var regBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins":
			fmt.Fprint(w, `{"plugins":[],"count":0}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/ops/health":
			fmt.Fprint(w, `{"window_hours":24,"generated_at":"","jobs":[],"notes":[]}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/slack/apps":
			fmt.Fprint(w, `{"items":[],"count":0,"workspace_url":""}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/discover-fields":
			fmt.Fprint(w, `{"rows":2,"fields":[{"name":"phone","sample":"13800000000","suggested":"phone","confidence":"high"},{"name":"name","sample":"张三","suggested":"customer_name","confidence":"high"}],"suggested_map":{"phone":"phone","name":"customer_name"},"unmapped":[],"suggested_id_field":"id","suggested_confidence":{},"id_check":{"id_field":"id","unique":true,"dup_count":0,"checked_rows":2},"note":"ok"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &regBody)
			fmt.Fprint(w, `{"ok":true,"id":"my-source","action":"created"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/my-source/preview-align":
			fmt.Fprint(w, `{"ok":true,"plugin_id":"my-source","access_mode":"read_only","will_sync":true,"note":"会去读接口并同步（注册后点同步即真读）。","rows":2,"sample_rows":[{"phone":"13800000000"}],"id_check":{"id_field":"id","unique":true,"dup_count":0,"checked_rows":2},"alignment_report":{"aligned":2,"coverage_pct":100.0},"mapping_preview":[{"source":"phone","target":"phone","meaning":"联系电话","unit":""}],"read_only":true}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/my-source/sync":
			fmt.Fprint(w, `{"ok":true,"id":"my-source","total":2,"complete":true}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/my-source/batches":
			fmt.Fprint(w, `{"count":1,"batches":[{"id":"SBAT-1","object_type":"customer","status":"success","total_rows":2,"aligned_rows":2,"incomplete_reason":"","created_at":"2026-12-30T01:00:00Z","report":{"total_rows":2,"aligned_rows":2,"coverage_pct":100.0}}]}`)
		case r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/app-plugins/my-source/sync-state":
			fmt.Fprint(w, `{"last_sync_at":"2026-12-30T01:00:00Z","last_complete_scan_at":"2026-12-30T01:00:00Z","complete_watermark_frozen":false,"last_incomplete_reason":"","objects":[{"object_type":"customer","last_sync_at":"2026-12-30T01:00:00Z","last_complete_scan_at":"2026-12-30T01:00:00Z","incomplete_reason":""}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := &cossourcesState{tenant: "TEN-X", data: &cosSourceData{
		Plugins: []cosDataPlugin{},
		Per:     map[string]*cosDataPluginState{},
		Health:  &cosDataHealth{},
		Apps:    map[string]cosSourceAppLink{},
	}}
	cosWizardResetForTest(t, src)
	s := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(3200).Children(func() {
			a.cossourcesContent(c, s, themeLightForTest())
		})
	}, 1220, 3220)
	tt.Frame()
	if err := tt.Click("＋添加数据源"); err != nil {
		t.Fatalf("click new: %v", err)
	}
	tt.Frame()
	wiz := cosWizardGetState()
	if wiz == nil || !wiz.open {
		t.Fatal("wizard not open")
	}
	// ① 基础信息
	wiz.pluginID, wiz.name, wiz.dataURL = "my-source", "我的数据源", "https://d.example.com/list"
	tt.Frame()
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("basics → probe: %v", err)
	}
	tt.Frame()
	if wiz.step != cosWizStepProbe {
		t.Fatalf("step = %d", wiz.step)
	}
	// ② 连接测试
	if err := tt.Click("开始连接测试"); err != nil {
		t.Fatalf("click probe: %v", err)
	}
	cosWaitFor(t, "probe done", func() bool { return wiz.probeRes != nil && wiz.probeBusy == "" })
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "连接成功：拉到 2 行") || !strings.Contains(texts, "主键检查：主键 编号 · 抽查 2 行 · 未发现重复") {
		t.Errorf("probe summary missing; texts=%q", texts)
	}
	// ③ 字段映射（预填建议行）
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("probe → mapping: %v", err)
	}
	tt.Frame()
	if len(wiz.mapRows) != 2 || wiz.idField != "id" {
		t.Fatalf("prefill: rows=%d idField=%q", len(wiz.mapRows), wiz.idField)
	}
	// ④ 保存注册（二次确认 + 写审计提示）
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("mapping → register: %v", err)
	}
	tt.Frame()
	if wiz.step != cosWizStepRegister {
		t.Fatalf("step = %d", wiz.step)
	}
	if err := tt.Click("保存注册"); err != nil {
		t.Fatalf("click register: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认保存注册并写审计？") {
		t.Errorf("register confirm missing; texts=%q", texts)
	}
	mu.Lock()
	nBefore := len(calls)
	mu.Unlock()
	if nBefore != 1 { // 只发过 discover-fields；注册前不发多余请求
		t.Fatalf("calls before confirm = %v", calls)
	}
	if err := tt.Click("确认保存"); err != nil {
		t.Fatalf("click confirm register: %v", err)
	}
	cosWaitFor(t, "registered", func() bool { return wiz.regBusy == "" && strings.Contains(wiz.regNote, "已注册数据源 my-source") })
	tt.Frame()
	if regBody == nil || regBody["id"] != "my-source" || regBody["plugin_type"] != "custom" || regBody["access_mode"] != "read_only" {
		t.Fatalf("regBody = %v", regBody)
	}
	cfg, _ := regBody["config"].(map[string]any)
	objs, _ := cfg["objects"].([]any)
	obj, _ := objs[0].(map[string]any)
	fm, _ := obj["field_map"].(map[string]any)
	if obj["type"] != "customer" || obj["id_field"] != "id" || len(fm) != 2 {
		t.Fatalf("register config = %+v", cfg)
	}
	// ⑤ 预览对齐
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("register → preview: %v", err)
	}
	tt.Frame()
	if err := tt.Click("运行预览对齐"); err != nil {
		t.Fatalf("click preview: %v", err)
	}
	cosWaitFor(t, "preview done", func() bool { return wiz.prevRes != nil && wiz.prevBusy == "" })
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "试对齐 2 行 · 接入方式 只读接入") {
		t.Errorf("preview summary missing; texts=%q", texts)
	}
	// ⑥ 同步与批次（确认 + 不写源端 + 批次回读）
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("preview → sync: %v", err)
	}
	tt.Frame()
	if err := tt.Click("手动同步"); err != nil {
		t.Fatalf("click sync: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认手动同步？会拉取源端并更新本地快照/批次（不写源端）。") {
		t.Errorf("sync confirm missing; texts=%q", texts)
	}
	if err := tt.Click("确认同步"); err != nil {
		t.Fatalf("click confirm sync: %v", err)
	}
	cosWaitFor(t, "sync done", func() bool { return wiz.syncBusy == "" && wiz.syncNote != "" })
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"同步完成：拉取 2 条 · 完整扫描", "SBAT-1 · 客户", "成功 · 2/2 行 · 100.0%"} {
		if !strings.Contains(texts, want) {
			t.Errorf("sync result missing %q; texts=%q", want, texts)
		}
	}
	mu.Lock()
	got := append([]string(nil), calls...)
	mu.Unlock()
	wantOrder := []string{
		"POST /v1/tenants/TEN-X/app-plugins/discover-fields",
		"POST /v1/tenants/TEN-X/app-plugins",
		"POST /v1/tenants/TEN-X/app-plugins/my-source/preview-align",
		"POST /v1/tenants/TEN-X/app-plugins/my-source/sync",
		"GET /v1/tenants/TEN-X/app-plugins/my-source/batches",
		"GET /v1/tenants/TEN-X/app-plugins/my-source/sync-state",
	}
	var gotPosts []string
	for _, c := range got {
		if strings.HasPrefix(c, "POST ") {
			gotPosts = append(gotPosts, c)
		}
	}
	if len(gotPosts) != 4 {
		t.Fatalf("posts = %v", gotPosts)
	}
	for i, w := range wantOrder[:4] {
		if gotPosts[i] != w {
			t.Fatalf("posts[%d] = %q, want %q (all: %v)", i, gotPosts[i], w, gotPosts)
		}
	}
	// 主文案不露英文契约字段。
	for _, bad := range []string{"data_url", "bearer_token", "read_only", "access_mode", "plugin_type", "field_map"} {
		if strings.Contains(texts, bad) {
			t.Errorf("wizard leaks %q; texts=%q", bad, texts)
		}
	}
	// 取消确认：有内容 → 先问再重置；确认取消清空状态不提交。
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click cancel: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认取消？已填内容不会保存") {
		t.Errorf("cancel confirm missing; texts=%q", texts)
	}
	if err := tt.Click("确认取消"); err != nil {
		t.Fatalf("click confirm cancel: %v", err)
	}
	tt.Frame()
	if wiz.open || wiz.pluginID != "" {
		t.Fatalf("cancel must reset wizard: %+v", wiz)
	}
}

// ---- 渲染：数据源卡显示来源应用与入口（应用↔插件双向）----

func TestCosSourcesPluginCardShowsSourceAppAndEntries(t *testing.T) {
	src := &cossourcesState{tenant: "TEN-X", data: &cosSourceData{
		Plugins: []cosDataPlugin{{
			ID: "my-app", Name: "我的应用数据", Icon: "🧩", Description: "", PluginType: "custom",
			AccessMode: "read_only", Status: "active", DataURL: "", UpdatedAt: "2026-12-30T01:00:00Z",
		}},
		Per:    map[string]*cosDataPluginState{"my-app": {}},
		Health: &cosDataHealth{},
		Apps:   map[string]cosSourceAppLink{"my-app": {AppID: "my-app", Name: "我的应用", Kind: "custom", PluginOwned: "my-app"}},
	}}
	cosWizardResetForTest(t, src)
	cosWizardSeedIdlePagesForTest(t, src)
	s := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1600).Children(func() {
			a.cossourcesContent(c, s, themeLightForTest())
		})
	}, 1020, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"来源应用 我的应用", "数据对齐入口", "映射与权限", "去应用市场", "＋添加数据源"} {
		if !strings.Contains(texts, want) {
			t.Errorf("plugin card missing %q; texts=%q", want, texts)
		}
	}
	// 点「映射与权限」跳分区并预选插件。
	if err := tt.Click("映射与权限"); err != nil {
		t.Fatalf("click 映射与权限: %v", err)
	}
	if s.section != cosSecConfigCenter {
		t.Fatalf("section = %q, want config-center", s.section)
	}
	if st := cosConfigCenterGetState(); st.pendingSelect != "my-app" {
		t.Fatalf("pendingSelect = %q", st.pendingSelect)
	}
	cosConfigCenterGetState().pendingSelect = ""
	// 点「去应用市场」跳分区。
	if err := tt.Click("去应用市场"); err != nil {
		t.Fatalf("click 去应用市场: %v", err)
	}
	if s.section != cosSecApps {
		t.Fatalf("section = %q, want apps", s.section)
	}
}

// ---- 渲染：应用卡关联数据源两态与入口 ----

func TestCosAppsDataSourceLinkTwoStates(t *testing.T) {
	oldApps := cosAppsSt
	oldFold := cosTechOpenSt
	oldWiz := cosWizardSt
	cosAppsSt = nil
	cosTechOpenSt = map[string]bool{}
	cosWizardSt = nil
	cosWizardSeedIdlePagesForTest(t, nil)
	t.Cleanup(func() { cosAppsSt, cosTechOpenSt, cosWizardSt = oldApps, oldFold, oldWiz })

	render := func(panel *cosPanel, st *cosAppsState, label string) string {
		cosAppsSt = st
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1400).Children(func() {
				(&App{}).cosAppsContent(c, panel, themeLightForTest())
			})
		}, 1020, 1420)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	// 已关联（认领标记）：去数据源/映射与权限。
	owner := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	linked := render(owner, &cosAppsState{
		tenant: "TEN-X",
		apps: &cosAppsResp{Count: 1, Items: []cosAppItem{{
			AppID: "my-app", Name: "我的应用", Icon: "🧩", Kind: "custom", PluginOwned: "my-app",
			AvailableScopes: []string{"workspace:read"}, Installed: false,
		}}},
		pluginIDs: map[string]bool{},
	}, "linked")
	for _, want := range []string{"已关联数据源 my-app", "去数据源", "映射与权限"} {
		if !strings.Contains(linked, want) {
			t.Errorf("linked state missing %q; texts=%q", want, linked)
		}
	}
	// 同名插件存在（无认领标记）同样视为已关联。
	linkedByName := render(owner, &cosAppsState{
		tenant: "TEN-X",
		apps: &cosAppsResp{Count: 1, Items: []cosAppItem{{
			AppID: "my-app", Name: "我的应用", Icon: "🧩", Kind: "custom",
			AvailableScopes: []string{"workspace:read"}, Installed: false,
		}}},
		pluginIDs: map[string]bool{"my-app": true},
	}, "linked-by-name")
	if !strings.Contains(linkedByName, "已关联数据源 my-app") {
		t.Errorf("same-name plugin must count as linked; texts=%q", linkedByName)
	}
	// 未关联 + owner：给「创建/关联数据源」入口；点它打开向导并预填 app 信息、跳数据源页。
	cosWizardSt = nil
	unlinkedSt := &cosAppsState{
		tenant: "TEN-X",
		apps: &cosAppsResp{Count: 1, Items: []cosAppItem{{
			AppID: "my-app", Name: "我的应用", Icon: "🧩", Kind: "custom",
			AvailableScopes: []string{"workspace:read"}, DataURL: "https://d.example.com/x", Installed: false,
		}}},
		pluginIDs: map[string]bool{},
	}
	cosAppsSt = unlinkedSt
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1400).Children(func() {
			(&App{}).cosAppsContent(c, owner, themeLightForTest())
		})
	}, 1020, 1420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"尚未关联数据源", "创建/关联数据源"} {
		if !strings.Contains(texts, want) {
			t.Errorf("unlinked state missing %q; texts=%q", want, texts)
		}
	}
	if err := tt.Click("创建/关联数据源"); err != nil {
		t.Fatalf("click 创建/关联数据源: %v", err)
	}
	wiz := cosWizardGetState()
	if wiz == nil || !wiz.open || wiz.fromAppID != "my-app" || wiz.pluginID != "my-app" || wiz.name != "我的应用" || wiz.dataURL != "https://d.example.com/x" {
		t.Fatalf("wizard prefill = %+v", wiz)
	}
	if owner.section != cosSecSources {
		t.Fatalf("section = %q, want sources", owner.section)
	}
	// viewer：不渲染「创建/关联数据源」写入口。
	viewerPanel := &cosPanel{client: &cosClient{role: "viewer", tenant: "TEN-X"}, prefix: "cosm-"}
	viewer := render(viewerPanel, unlinkedSt, "viewer")
	if strings.Contains(viewer, "创建/关联数据源") {
		t.Errorf("viewer must not see create-datasource entry; texts=%q", viewer)
	}
	// 控制台 drill-in：只读，不渲染写入口。
	defer withConsoleURL("platform-admin", true)()
	consolePanel := &cosPanel{client: &cosClient{platform: true, role: "owner", tenant: ""}, section: cosSecApps, prefix: "cosm-"}
	cosConsoleDrillGetState().tenantID = "TEN-X"
	console := render(consolePanel, unlinkedSt, "console")
	if strings.Contains(console, "创建/关联数据源") {
		t.Errorf("console drill-in must stay read-only; texts=%q", console)
	}
	cosConsoleDrillGetState().tenantID = ""
}
