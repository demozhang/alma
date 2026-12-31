package app

// 2026-12-31 第 1 增量测试：工作台消费后端已有的下一问 choices / deep / usage；
// 确认卡批准按真实 write_status 展示（不再假报源端已刷新）；自动调度侧栏行有真实入口。
// 全部本机 httptest / UI tester，不依赖真实网络、不写真实 home。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosAIChoicesFromRespFallbackAndDedupe(t *testing.T) {
	if got := cosAIChoicesFromResp(nil); len(got) != 0 {
		t.Fatalf("nil resp 不应造卡片: %+v", got)
	}
	resp := &cosAIChatResp{
		Choices: []cosAIChoice{
			{ID: "1", Label: "按商品拆分今日订单", Say: "按商品拆分今天订单", Kind: "follow_up"},
			{ID: "2", Label: "重复 say", Say: "按商品拆分今天订单"},
			{ID: "3", Say: "这句话没有 label"},
			{ID: "4", Label: "只有 label 没 say"},
			{ID: "5", Label: "第五张", Say: "第五张"},
		},
		Suggestions: []string{"suggest 不应压过 choices"},
	}
	got := cosAIChoicesFromResp(resp)
	if len(got) != 4 {
		t.Fatalf("最多 4 张，got %d: %+v", len(got), got)
	}
	if got[0].Label != "按商品拆分今日订单" || got[0].Say != "按商品拆分今天订单" {
		t.Fatalf("choice 0 应保留 label/say 差异: %+v", got[0])
	}
	if got[1].Label != "这句话没有 label" || got[1].Say != "这句话没有 label" {
		t.Fatalf("缺 label 应回退 say 展示: %+v", got[1])
	}
	if got[2].Label != "只有 label 没 say" || got[2].Say != "只有 label 没 say" {
		t.Fatalf("缺 say 应回退 label 发送: %+v", got[2])
	}
	if got[3].Label != "第五张" {
		t.Fatalf("第 4 张应保留: %+v", got[3])
	}

	// 旧后端只有 suggestions 时回退（兼容），仍去重、最多 4 张。
	old := cosAIChoicesFromResp(&cosAIChatResp{Suggestions: []string{"今天签收多少？", "今天签收多少？", "", "今天要我批什么？"}})
	if len(old) != 2 || old[0].Say != "今天签收多少？" || old[1].Say != "今天要我批什么？" {
		t.Fatalf("suggestions 回退失败: %+v", old)
	}
}

func TestCosWBUsageMetaTruth(t *testing.T) {
	m := cosWorkChatMsg{
		Model: "deepseek-flash", Deep: true,
		Usage: &cosAIUsage{PromptTokens: 10, CompletionTokens: 5, Estimated: true, LatencyMS: 250},
	}
	got := cosWBUsageMeta(m)
	for _, want := range []string{
		"deepseek-flash", "深度分析", "输入 10 tokens", "输出 5 tokens", "耗时 250 毫秒", "tokens 为估算",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("usage meta 缺 %q: %s", want, got)
		}
	}
	if s := cosWBUsageMeta(cosWorkChatMsg{Model: "old"}); s != "" {
		t.Errorf("没有 usage 且非 deep 的旧消息不应显示 meta: %q", s)
	}
	if s := cosWBUsageMeta(cosWorkChatMsg{Model: "deepseek-reasoner", Deep: true}); !strings.Contains(s, "深度分析") || strings.Contains(s, "tokens") {
		t.Errorf("无 usage 的 deep 消息只显示真实模型/深度分析，不补 0: %q", s)
	}
}

func TestCosCardApproveOutcomeNeverClaimsRefreshed(t *testing.T) {
	cases := []struct {
		status string
		want   string
	}{
		{"pending_approval", "已生成业务动作审批，待执行与源端回读"},
		{"replayed", "对应业务动作审批已存在（未重复创建）"},
		{"not_wired", "仅记录决定，该动作尚未接写口，未写源端"},
		{"", "已批准（未返回写状态"},
		{"mystery", "请以源端回读为准"},
	}
	for _, tc := range cases {
		got := cosCardApproveOutcome(&cosConfirmationCard{WriteStatus: tc.status})
		if !strings.Contains(got, tc.want) {
			t.Errorf("write_status=%q → %q，want 含 %q", tc.status, got, tc.want)
		}
		if strings.Contains(got, "已刷新") {
			t.Errorf("write_status=%q 不应宣称源端已刷新: %q", tc.status, got)
		}
	}
	if got := cosCardApproveOutcome(nil); !strings.Contains(got, "未返回写状态") {
		t.Errorf("nil card 应如实说未返回写状态: %q", got)
	}
}

// TestCosWBChatChoicesDeepUsage 覆盖 A1/A2：请求带 deep、done 带 choices/usage，
// 消息记录并渲染下一问卡与真实用量；点卡片发送的是 say 而不是 label。
func TestCosWBChatChoicesDeepUsage(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/stream") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			done := map[string]any{
				"type": "done",
				"response": map[string]any{
					"answer": "今天订单 12 单。", "model": "deepseek-reasoner", "trace_id": "TR-DEEP", "deep": true,
					"choices": []map[string]any{
						{"id": "choice-1", "label": "按商品拆分今日订单", "say": "按商品拆分今天订单", "kind": "follow_up"},
						{"id": "choice-2", "label": "今天签收多少？", "say": "今天签收多少？", "kind": "follow_up"},
						{"id": "choice-3", "label": "这个月应收多少？", "say": "这个月应收多少？", "kind": "follow_up"},
						{"id": "choice-4", "label": "今天要我批什么？", "say": "今天要我批什么？", "kind": "follow_up"},
						{"id": "choice-5", "label": "第五张不应显示", "say": "第五张不应显示", "kind": "follow_up"},
					},
					"suggestions": []string{"今天签收多少？", "按商品拆分今天订单"},
					"usage": map[string]any{
						"prompt_tokens": 321, "completion_tokens": 45, "estimated": false, "latency_ms": 1234,
					},
				},
			}
			b, _ := json.Marshal(done)
			_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
			return
		}
		b, _ := json.Marshal(map[string]any{
			"type": "done",
			"response": map[string]any{
				"answer": "好的。", "model": "deepseek-reasoner", "trace_id": "TR-2", "deep": true,
			},
		})
		_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wba-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	wb.deep = true
	a := &App{}
	a.cosWBSend(panel, "今天订单有多少？")
	cosWBChatWait(t, "第一轮对话完成", func() bool {
		return !wb.busy && len(wb.chat[wi.role]) >= 2
	})
	msgs := wb.chat[wi.role]
	if len(msgs) != 2 || msgs[1].Role != "assistant" {
		t.Fatalf("messages = %+v", msgs)
	}
	if len(msgs[1].Choices) != 4 || msgs[1].Choices[0].Say != "按商品拆分今天订单" {
		t.Fatalf("choices 未被记录或未截到 4 张: %+v", msgs[1].Choices)
	}
	if msgs[1].Usage == nil || msgs[1].Usage.PromptTokens != 321 || msgs[1].Usage.CompletionTokens != 45 ||
		msgs[1].Usage.LatencyMS != 1234 || msgs[1].Usage.Estimated {
		t.Fatalf("usage 未被记录: %+v", msgs[1].Usage)
	}
	if !msgs[1].Deep {
		t.Fatal("deep 标记未被记录")
	}
	mu.Lock()
	firstBody := bodies[0]
	mu.Unlock()
	if firstBody["deep"] != true {
		t.Errorf("开启深度分析时请求应带 deep=true: %+v", firstBody)
	}
	if firstBody["model"] != nil {
		t.Errorf("未选模型时不应发送 model: %+v", firstBody)
	}

	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"按商品拆分今日订单", "今天签收多少？", "这个月应收多少？", "今天要我批什么？",
		"deepseek-reasoner", "深度分析", "输入 321 tokens", "输出 45 tokens", "耗时 1.2 秒",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("工作台缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"第五张不应显示", "suggest 不应压过 choices", "tokens 为估算"} {
		if strings.Contains(texts, bad) {
			t.Errorf("不应显示 %q\n%s", bad, texts)
		}
	}
	if err := tt.Click("按商品拆分今日订单"); err != nil {
		t.Fatalf("点击下一问卡失败: %v", err)
	}
	cosWBChatWait(t, "点击下一问后发出第二轮", func() bool {
		mu.Lock()
		n := len(bodies)
		mu.Unlock()
		return n >= 2 && !wb.busy
	})
	mu.Lock()
	secondBody := bodies[1]
	mu.Unlock()
	if secondBody["question"] != "按商品拆分今天订单" {
		t.Fatalf("点击下一问应发送 say，而不是 label；question = %v", secondBody["question"])
	}
	if secondBody["deep"] != true {
		t.Errorf("深度分析开关应在下一轮保持: %+v", secondBody)
	}
}

// TestCosWBChatDeepToggle 确认输入区「深度分析」真能切换下一轮 ChatIn.deep（默认关）。
func TestCosWBChatDeepToggle(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbd-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if wb.deep {
		t.Fatal("深度分析默认应关闭")
	}
	if err := tt.Click("深度分析"); err != nil {
		t.Fatalf("找不到深度分析开关: %v", err)
	}
	tt.Frame()
	if !wb.deep {
		t.Fatal("点击后应开启深度分析")
	}
	if err := tt.Click("深度分析 · 开"); err != nil {
		t.Fatalf("找不到已开启的深度分析开关: %v", err)
	}
	tt.Frame()
	if wb.deep {
		t.Fatal("再点一次应关闭深度分析")
	}
}

// TestCosWBMarkdownMermaidInjected 确认终态会话正文注入现有 Mermaid 处理器（延迟到非流式渲染），
// 旧 options 构造不被修改（其它页面/测试不受影响）。
func TestCosWBMarkdownMermaidInjected(t *testing.T) {
	a := &App{}
	wb := &cosWBState{}
	if _, ok := a.cosWBMarkdownOptions(wb).Code["mermaid"]; ok {
		t.Fatal("cosWBMarkdownOptions 本身不应被注入 mermaid（调用方明确选择终态 palette 版）")
	}
	if _, ok := a.cosWBMarkdownOptionsPalette(wb, true, themeLightForTest()).Code["mermaid"]; !ok {
		t.Fatal("cosWBMarkdownOptionsPalette 应注入 mermaid 处理器")
	}
	if _, ok := a.cosWBMarkdownOptionsPalette(wb, true, nil).Code["mermaid"]; !ok {
		t.Fatal("无 palette 时也应有 mermaid 处理器（默认浅色）")
	}
}

// TestCosWBThreadsChoicesUsageDeepPersist 覆盖新字段随本地线程落盘/恢复；不改旧线程兼容。
func TestCosWBThreadsChoicesUsageDeepPersist(t *testing.T) {
	path := cosWBThreadTestReset(t)
	msgs := []cosWorkChatMsg{
		{RoleKey: "运营经理", Role: "user", Text: "今天订单有多少？", SentAt: time.Now().UnixMilli()},
		{
			RoleKey: "运营经理", Role: "assistant", Text: "今天订单 12 单。", Model: "deepseek-reasoner",
			TraceID: "TR-DEEP", StartedAt: time.Now().UnixMilli(), WorkedSeconds: 2, Deep: true,
			Choices: []cosAIChoice{{ID: "choice-1", Label: "按商品拆分今日订单", Say: "按商品拆分今天订单", Kind: "follow_up"}},
			Usage:   &cosAIUsage{PromptTokens: 321, CompletionTokens: 45, Estimated: true, LatencyMS: 1234},
		},
	}
	if err := cosWBThreadsStoreSaveMany("TEN-WI", "USR-OPS", map[string][]cosWorkChatMsg{"运营经理": msgs}); err != nil {
		t.Fatalf("保存线程失败: %v", err)
	}
	loaded := cosWBThreadsStoreLoad("TEN-WI", "USR-OPS", "运营经理", cosWBThreadsHomeThread)
	if len(loaded) != 2 {
		t.Fatalf("加载消息数 = %d，want 2", len(loaded))
	}
	m := loaded[1]
	if !m.Deep || len(m.Choices) != 1 || m.Choices[0].Say != "按商品拆分今天订单" ||
		m.Usage == nil || m.Usage.PromptTokens != 321 || !m.Usage.Estimated || m.Usage.LatencyMS != 1234 {
		t.Fatalf("choices/usage/deep 未恢复: %+v choices=%+v usage=%+v", m, m.Choices, m.Usage)
	}
	if _, err := os.ReadFile(path); err != nil {
		t.Fatalf("线程文件不存在: %v", err)
	}
}

// TestCosWBChatApproveShowsWriteStatus 覆盖 A4：批准后显示真实 write_status（not_wired 明示未写源端），
// 不再无条件出现「已批准，源端已刷新」。
func TestCosWBChatApproveShowsWriteStatus(t *testing.T) {
	f := newCosWBChatFixture(t, func() *cosWorkInboxResp { return cosWBTestData(3) })
	f.setApproveStatus("not_wired")
	f.setStream(cosWBChatStreamBody())
	panel := cosWBChatPanel(f)
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	wb.rightCollapsed = true // 本用例验会话内确认卡；右栏展开时同批卡会去重（既有用例已覆盖）
	// 初始数据里也有 card:CC-1；SSE stream 里的 card 用 CC-1，按既有去重逻辑走。
	a := &App{}
	a.cosWBSend(panel, "R10 还有多少没确认？")
	cosWBChatWait(t, "对话完成并出现确认卡", func() bool {
		return !wb.busy && len(wb.chat[wi.role]) >= 2
	})
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "协议确认卡：10720") {
		t.Fatalf("确认卡未渲染\n%s", texts)
	}
	if err := tt.Click("1 批准"); err != nil {
		t.Fatalf("点击批准失败: %v", err)
	}
	cosWBChatWait(t, "批准接口成功并刷新", func() bool {
		return f.count("/confirmation-cards/CC-1/approve") == 1 && !wi.fetching &&
			wb.cardDecisions["card:CC-1"] == "approve"
	})
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已批准", "仅记录决定", "该动作尚未接写口", "未写源端"} {
		if !strings.Contains(after, want) {
			t.Errorf("批准后缺真实写状态文案 %q\n%s", want, after)
		}
	}
	if strings.Contains(after, "源端已刷新") {
		t.Errorf("not_wired 不应宣称源端已刷新\n%s", after)
	}
}

// TestCosWorkbenchSidebarAutoOpensAutomation 覆盖 A9：侧栏「自动调度」不再只是静态展示，
// 点击打开工作台内自动化管理（真实状态 + 巡检报告入口 + 规则管理）。
func TestCosWorkbenchSidebarAutoOpensAutomation(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbsb-", section: cosSecInbox}
	cosMainSt = panel
	oldWI, oldWB := cosWISt, cosWBSt
	t.Cleanup(func() { cosWISt, cosWBSt = oldWI, oldWB })
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(300).Height(900).Children(func() {
			a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
			a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
		})
	}, 320, 920)
	tt.Frame()
	if err := tt.Click("自动调度"); err != nil {
		t.Fatalf("找不到侧栏自动调度行: %v", err)
	}
	tt.Frame()
	if !wb.autoManageOpen {
		t.Fatal("点击侧栏自动调度后应打开工作台内自动化管理")
	}
}
