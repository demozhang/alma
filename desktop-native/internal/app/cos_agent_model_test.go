package app

// COS 助手底部模型选择器守卫（2026-12-29 创始人截图：底部模型串
// deepseek-harness-acp:["deepseek-official","deepseek-v4-flash"] 裸摆、
// 「对话框下面不能换模型」）。本文件钉死：
//  1. 友好名解析：Models 列表命中用官方名；未命中 JSON 数组按「首个元素=厂商、
//     末个元素=模型」解析；任何分支不裸露 JSON 数组/引号；
//  2. 显示优先级：用户所选 modelSel 优先于轮询 st.model——旧轮询回来不覆盖新选择；
//  3. 切换契约：PUT /api/threads/:id {"model": key}（httptest 断言请求体），
//     失败回滚 modelSel 并中文报错（cosErrLine 已有中文映射）；
//  4. 发送帧：用户选了模型，generate_response 帧内带 model（纯函数断言）；
//  5. 菜单渲染：默认行+分组列表+当前打勾、加载失败中文+重试、点选后关菜单。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosAskModelTestState 重置包级单例（测试隔离；t.Cleanup 还原）。
func cosAskModelTestState(t *testing.T) *cosAskState {
	t.Helper()
	st := &cosAskState{thr: map[string]string{}, pages: map[string]*cosAskPage{}, atts: map[string][]string{}, rebuilt: map[string]bool{},
		modelSel: map[string]string{}, modelOrig: map[string]string{}, modelSeq: map[string]int{}}
	cosAskSt = st
	t.Cleanup(func() { cosAskSt = nil })
	return st
}

// cosAskHarnessModel 与真实 23301 /api/models 同结构的两行模型（含 JSON 数组 id 行）。
func cosAskHarnessModel() api.Model {
	return api.Model{
		ProviderID:   "deepseek-harness-acp",
		ProviderName: "DeepSeek Harness (ACP)",
		ID:           `["deepseek-official","deepseek-v4-flash"]`,
		Name:         "deepseek-v4-flash (DeepSeek API)",
	}
}

func TestCosAskModelLabel(t *testing.T) {
	models := []api.Model{
		cosAskHarnessModel(),
		{ProviderID: "pi-acp", ProviderName: "Pi (ACP)", ID: "deepseek/deepseek-v4-pro", Name: "deepseek/DeepSeek V4 Pro"},
	}
	cases := []struct {
		name    string
		raw     string
		list    []api.Model
		want    string
		noBare  bool // 断言输出不含 JSON 引号/方括号
		contain []string
	}{
		{"列表命中：JSON 数组 id 用官方名（创始人截图串）",
			`deepseek-harness-acp:["deepseek-official","deepseek-v4-flash"]`, models,
			"DeepSeek Harness · DeepSeek V4 Flash (DeepSeek API)", true, nil},
		{"列表命中：provider/ 前缀去掉（pi-acp）",
			"pi-acp:deepseek/deepseek-v4-pro", models,
			"Pi · DeepSeek V4 Pro", true, nil},
		{"未命中：JSON 数组首个元素当厂商、末个当模型",
			`deepseek-harness-acp:["deepseek-official","deepseek-v4-flash"]`, nil,
			"DeepSeek 官方 · DeepSeek V4 Flash", true, nil},
		{"未命中：普通路径 id 去路径美化",
			"omlx:Qwen4-35B-A3B-oQ6e-mtp", nil,
			"oMLX · Qwen4 35B A3B oQ6e Mtp", true, []string{"oMLX"}},
		{"未命中：无冒号整体美化", "router/auto", nil, "Router Auto", true, nil},
		{"空串", "", nil, "", true, nil},
		{"列表里 name 含 JSON 引号视为不可用→美化 id 兜底",
			`p:["a","b"]`, []api.Model{{ProviderID: "p", ProviderName: "P", ID: `["a","b"]`, Name: `["a","b"]`}},
			"P · B", true, []string{"B"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosAskModelLabel(tc.raw, tc.list)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.noBare && strings.ContainsAny(got, "[]\"") {
				t.Fatalf("主文案裸露 JSON 数组/引号：%q", got)
			}
			for _, c := range tc.contain {
				if !strings.Contains(got, c) {
					t.Fatalf("缺 %q：%q", c, got)
				}
			}
		})
	}
}

func TestCosAskJSONElems(t *testing.T) {
	if elems, ok := cosAskJSONElems(`["deepseek-official","deepseek-v4-flash"]`); !ok || len(elems) != 2 || elems[1] != "deepseek-v4-flash" {
		t.Fatalf("数组解析失败：%v %v", elems, ok)
	}
	if _, ok := cosAskJSONElems("deepseek/deepseek-flash"); ok {
		t.Fatal("非数组不应报 ok")
	}
	if _, ok := cosAskJSONElems("[not json]"); ok {
		t.Fatal("坏 JSON 不应报 ok")
	}
	if last, ok := cosAskJSONLast(`["a","b"]`); !ok || last != "b" {
		t.Fatalf("取末个元素失败：%q %v", last, ok)
	}
}

func TestCosAskPrettyProvider(t *testing.T) {
	cases := map[string]string{
		"deepseek-harness-acp": "DeepSeek Harness",
		"pi-acp":               "Pi",
		"":                     "",
		"openai":               "Openai",
	}
	for in, want := range cases {
		if got := cosAskPrettyProvider(in); got != want {
			t.Fatalf("cosAskPrettyProvider(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCosAskPrettyTokensChinese 中文/箭头名不拆坏（router 自动切换名原样过）。
func TestCosAskPrettyTokensChinese(t *testing.T) {
	got := cosAskPrettyTokens("自动切换（DeepSeek → 本地 Qwen4）")
	if got != "自动切换（DeepSeek → 本地 Qwen4）" {
		t.Fatalf("中文名被拆坏：%q", got)
	}
}

// TestCosAskModelShownPrecedence 显示优先级：用户选了模型后，轮询把旧值写回
// st.model 也不覆盖新选择（创始人场景：PATCH 在途时旧轮询回来）。
func TestCosAskModelShownPrecedence(t *testing.T) {
	st := &cosAskState{modelSel: map[string]string{}, model: "old:model"}
	st.modelSel["s"] = "new:model"
	if got := cosAskModelShown(st, "s"); got != "new:model" {
		t.Fatalf("选择后应显示所选，got %q", got)
	}
	st.model = "old:model:again" // 旧轮询又写回旧值
	if got := cosAskModelShown(st, "s"); got != "new:model" {
		t.Fatalf("旧轮询不得覆盖新选择，got %q", got)
	}
	st.modelSel["s"] = "" // 选「默认」后跟随轮询真值
	if got := cosAskModelShown(st, "s"); got != "old:model:again" {
		t.Fatalf("默认后应跟随轮询真值，got %q", got)
	}
}

// TestCosAskPickModelState 点选纯状态转换：记偏好/计数/关菜单；线程未建
// （tid==""）只记偏好不 PATCH；同值重复点选不计数。
func TestCosAskPickModelState(t *testing.T) {
	st := cosAskModelTestState(t)
	a := &App{}
	s := &cosPanel{}
	st.modelMenuOpen = true
	a.cosAskPickModel(s, "s", "k1")
	if st.modelSel["s"] != "k1" || st.modelSeq["s"] != 1 || st.modelMenuOpen {
		t.Fatalf("点选状态错：sel=%q seq=%d open=%v", st.modelSel["s"], st.modelSeq["s"], st.modelMenuOpen)
	}
	st.modelMenuOpen = true
	a.cosAskPickModel(s, "s", "k1") // 同值：只关菜单
	if st.modelSeq["s"] != 1 {
		t.Fatalf("同值重复点选不应计数：seq=%d", st.modelSeq["s"])
	}
	st.modelMenuOpen = true
	a.cosAskPickModel(s, "s", "") // 默认：清偏好
	if st.modelSel["s"] != "" || st.modelSeq["s"] != 2 {
		t.Fatalf("默认点选状态错：sel=%q seq=%d", st.modelSel["s"], st.modelSeq["s"])
	}
}

// TestCosAskApplyModelPatch 线程级切换契约：PUT /api/threads/:id 请求体
// {"model": key}；失败回滚 modelSel 且中文前缀报错，不静默。
func TestCosAskApplyModelPatch(t *testing.T) {
	var gotModel atomic.Value
	fail := &atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/threads/t1" {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotModel.Store(body["model"])
		if fail.Load() {
			w.WriteHeader(500)
			w.Write([]byte(`{"error":"boom"}`))
			return
		}
		w.Write([]byte(`{"id":"t1","model":"` + body["model"].(string) + `"}`))
	}))
	defer srv.Close()
	a := &App{ctx: context.Background(), client: api.NewClient(srv.URL)}
	s := &cosPanel{}

	// 成功：PATCH 带所选模型。
	st := cosAskModelTestState(t)
	st.thr["s"], st.modelSel["s"], st.modelSeq["s"] = "t1", "k1", 1
	a.cosAskApplyModel(s, "s")
	cosAskWaitFor(t, 3*time.Second, func() bool { return gotModel.Load() == "k1" })
	if gotModel.Load() != "k1" {
		t.Fatalf("PATCH 请求体 model 应为 k1，got %v", gotModel.Load())
	}
	cosAskWaitFor(t, 3*time.Second, func() bool { return st.err == "" })

	// 失败：回滚选择 + 中文前缀报错（cosErrLine 会把 alma api 状态映射成中文）。
	fail.Store(true)
	gotModel.Store("")
	st.modelSel["s"], st.modelSeq["s"], st.err = "k2", 2, ""
	a.cosAskApplyModel(s, "s")
	cosAskWaitFor(t, 3*time.Second, func() bool { return gotModel.Load() == "k2" })
	cosAskWaitFor(t, 3*time.Second, func() bool { return st.modelSel["s"] == "" && st.err != "" })
	if st.modelSel["s"] != "" {
		t.Fatalf("失败应回滚选择：sel=%q", st.modelSel["s"])
	}
	if !strings.HasPrefix(st.err, "切换模型失败：") {
		t.Fatalf("失败应中文前缀报错：%q", st.err)
	}
}

// TestCosAskApplyModelLatestWins 选择连续变化时只落最新（旧 PATCH 回调按
// modelSeq 丢弃，不把旧值写回状态）。
func TestCosAskApplyModelLatestWins(t *testing.T) {
	var gotModel atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotModel.Store(body["model"])
		w.Write([]byte(`{"id":"t1"}`))
	}))
	defer srv.Close()
	a := &App{ctx: context.Background(), client: api.NewClient(srv.URL)}
	s := &cosPanel{}
	st := cosAskModelTestState(t)
	st.thr["s"] = "t1"
	st.modelSel["s"], st.modelSeq["s"] = "k1", 1
	a.cosAskApplyModel(s, "s") // 旧选择在途
	st.modelSel["s"], st.modelSeq["s"] = "k2", 2
	a.cosAskApplyModel(s, "s") // 新选择：链式循环取最新
	cosAskWaitFor(t, 3*time.Second, func() bool { return gotModel.Load() == "k2" })
	// 稳定后最终状态还是 k2（旧 PATCH 结果没把状态改回去）。
	cosAskWaitFor(t, 3*time.Second, func() bool { return st.modelSel["s"] == "k2" })
	if st.modelSel["s"] != "k2" {
		t.Fatalf("最终选择应为 k2：%q", st.modelSel["s"])
	}
}

// TestCosAskSendPayloadModel 发送帧：选了模型帧内带 model；默认不带。
func TestCosAskSendPayloadModel(t *testing.T) {
	parts := []api.Part{{Type: "text", Text: "hi"}}
	withModel := cosAskSendPayload("t1", parts, "pi-acp:deepseek/deepseek-v4-pro")
	if withModel["model"] != "pi-acp:deepseek/deepseek-v4-pro" {
		t.Fatalf("选模型后帧内应带 model：%v", withModel)
	}
	if _, ok := cosAskSendPayload("t1", parts, "")["model"]; ok {
		t.Fatal("默认（跟随机器人）帧内不应带 model")
	}
	if withModel["threadId"] != "t1" {
		t.Fatalf("threadId 错：%v", withModel["threadId"])
	}
}

// TestCosAskModelPickerRender 菜单渲染与点选：底部按钮显示友好名（不裸 JSON）、
// 点开菜单有「默认（跟随机器人）」+分组列表、点选后关菜单且记偏好。
func TestCosAskModelPickerRender(t *testing.T) {
	a := &App{ctx: context.Background()}
	st := cosAskModelTestState(t)
	st.section = "今日运营"
	st.model = `deepseek-harness-acp:["deepseek-official","deepseek-v4-flash"]`
	st.models = []api.Model{
		cosAskHarnessModel(),
		{ProviderID: "pi-acp", ProviderName: "Pi (ACP)", ID: "deepseek/deepseek-v4-pro", Name: "deepseek/DeepSeek V4 Pro"},
	}
	s := &cosPanel{}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().FillHeight().Background(p.Background).Padding(20).Children(func() {
			a.cosAskModelPicker(c, s, p)
		})
	}, 560, 480)
	frames := func() {
		for range 12 {
			tt.Frame()
			tt.Advance(16 * time.Millisecond)
		}
	}
	frames()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.ContainsAny(texts, "[]\"") {
		t.Fatalf("按钮主文案裸露 JSON 数组/引号：\n%s", texts)
	}
	if !strings.Contains(texts, "DeepSeek Harness · DeepSeek V4 Flash (DeepSeek API)") {
		t.Fatalf("按钮缺友好模型名：\n%s", texts)
	}
	// 点开菜单。
	if err := tt.Click("DeepSeek Harness · DeepSeek V4 Flash (DeepSeek API)"); err != nil {
		t.Fatal(err)
	}
	frames()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"默认（跟随机器人）", "DeepSeek Harness", "Pi", "DeepSeek V4 Pro", "DeepSeek V4 Flash (DeepSeek API)"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("菜单缺 %q：\n%s", want, texts)
		}
	}
	// 点选 pi-acp 模型：记偏好 + 关菜单。
	if err := tt.Click("DeepSeek V4 Pro"); err != nil {
		t.Fatal(err)
	}
	frames()
	if st.modelSel["今日运营"] != "pi-acp:deepseek/deepseek-v4-pro" {
		t.Fatalf("点选后应记偏好：%q", st.modelSel["今日运营"])
	}
	if st.modelMenuOpen {
		t.Fatal("点选后菜单应关闭")
	}
}

// TestCosAskModelMenuLoadRetry 菜单加载失败中文报错+重试：首次 /api/models 500
// → 菜单显示「模型列表加载失败：…」+重试；点重试再拉成功出列表（且只重试一次
// 请求，不每帧重拉）。
func TestCosAskModelMenuLoadRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/models" {
			w.WriteHeader(404)
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(500)
			w.Write([]byte(`{"error":"boom"}`))
			return
		}
		w.Write([]byte(`{"data":[{"providerId":"pi-acp","providerName":"Pi (ACP)","id":"deepseek/deepseek-v4-pro","name":"deepseek/DeepSeek V4 Pro"}]}`))
	}))
	defer srv.Close()
	a := &App{ctx: context.Background(), client: api.NewClient(srv.URL)}
	st := cosAskModelTestState(t)
	st.section = "今日运营"
	s := &cosPanel{}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().FillHeight().Background(p.Background).Padding(20).Children(func() {
			a.cosAskModelPicker(c, s, p)
		})
	}, 560, 480)
	frames := func() {
		for range 12 {
			tt.Frame()
			tt.Advance(16 * time.Millisecond)
		}
	}
	frames()
	if err := tt.Click("默认模型"); err != nil { // 无轮询真值时按钮是中性文案
		t.Fatal(err)
	}
	frames()
	cosAskWaitFor(t, 3*time.Second, func() bool { return st.modelsErr != "" })
	if calls.Load() != 1 {
		t.Fatalf("首次失败不应重拉：calls=%d", calls.Load())
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "模型列表加载失败：") || !strings.Contains(texts, "重试") {
		t.Fatalf("失败态缺中文报错/重试：\n%s", texts)
	}
	if err := tt.Click("重试"); err != nil {
		t.Fatal(err)
	}
	frames()
	cosAskWaitFor(t, 3*time.Second, func() bool { return len(st.models) == 1 })
	if len(st.models) != 1 || st.models[0].Key() != "pi-acp:deepseek/deepseek-v4-pro" {
		t.Fatalf("重试后应加载出列表：%v", st.models)
	}
	frames()
	if calls.Load() != 2 {
		t.Fatalf("重试只应再发一次请求：calls=%d", calls.Load())
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "DeepSeek V4 Pro") {
		t.Fatalf("重试后菜单应出模型：\n%s", texts)
	}
}

// waitFor 轮询等待条件成立（异步 PATCH/加载回调落状态）。
func cosAskWaitFor(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("cosAskWaitFor 超时")
}
