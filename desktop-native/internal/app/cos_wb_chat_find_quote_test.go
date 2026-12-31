package app

// 2026-12-31 第 2 批测试：消息引用（Orca NativeChatReplyAction 本地版）与会话内查找。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCosWBQuoteMessageAndSendContext(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/stream") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		gotBody = body
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"已收到引用\",\"model\":\"test-model\"}}\n\n")
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbq2-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	wb.chat[wi.role] = []cosWorkChatMsg{{
		RoleKey: wi.role, Role: "assistant", Text: "订单 12 单，库存充足。",
		StartedAt: time.Now().UnixMilli(), WorkedSeconds: 1,
	}}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("引用这条消息"); err != nil {
		t.Fatalf("找不到引用消息按钮: %v", err)
	}
	tt.Frame()
	if wb.notice == nil || wb.notice.Kind != "message" || wb.notice.Text != "订单 12 单，库存充足。" {
		t.Fatalf("引用上下文未挂到输入区: %+v", wb.notice)
	}
	if wb.notice.Sender != "运营经理" || wb.notice.RoleKey != roleKeyForChat(wi.role) {
		t.Fatalf("引用来源/岗位不对: %+v", wb.notice)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"引用消息", "运营经理", "取消引用"} {
		if !strings.Contains(texts, want) {
			t.Errorf("引用条缺 %q\n%s", want, texts)
		}
	}
	wb.input = "帮我总结一下"
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("找不到发送按钮: %v", err)
	}
	cosWBChatWait(t, "带引用的问题发出并完成", func() bool {
		return !wb.busy && len(wb.chat[wi.role]) >= 3
	})
	mu.Lock()
	body := gotBody
	mu.Unlock()
	q, _ := body["question"].(string)
	for _, want := range []string{"【引用消息】", "引用：运营经理", "订单 12 单，库存充足。", "【我的问题】", "帮我总结一下"} {
		if !strings.Contains(q, want) {
			t.Errorf("发送给后端的引用上下文缺 %q: %s", want, q)
		}
	}
	if strings.Contains(q, "【通知上下文】") {
		t.Errorf("消息引用不应被写成通知上下文: %s", q)
	}
	if wb.notice != nil {
		t.Fatalf("发送后待发引用应清空: %+v", wb.notice)
	}
	msgs := wb.chat[wi.role]
	if len(msgs) < 3 || msgs[1].Role != "user" || msgs[1].Quote == nil || msgs[1].Quote.Kind != "message" {
		t.Fatalf("发送后的用户消息应保留引用来源: %+v", msgs)
	}
}

func TestCosWBFindBarLocalSearch(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbf-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	now := time.Now().UnixMilli()
	wb.chat[wi.role] = []cosWorkChatMsg{
		{RoleKey: wi.role, Role: "user", Text: "库存怎么样", SentAt: now},
		{RoleKey: wi.role, Role: "assistant", Text: "库存 12 件，其中 2 件待确认。", StartedAt: now, WorkedSeconds: 1},
		{RoleKey: wi.role, Role: "user", Text: "另一个问题", SentAt: now},
	}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("查找"); err != nil {
		t.Fatalf("找不到查找按钮: %v", err)
	}
	tt.Frame()
	if !wb.findOpen {
		t.Fatal("点查找后查找条应打开")
	}
	wb.findQuery = "库存"
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "1 / 2 条消息") {
		t.Fatalf("查询后应显示 1 / 2 条消息\n%s", texts)
	}
	if !strings.Contains(texts, "范围：仅当前会话已加载消息") {
		t.Fatalf("查找条应如实说明搜索范围\n%s", texts)
	}
	if wb.findJumpKey != "" {
		t.Fatalf("首条匹配应已跳转并清掉 pending key: %q", wb.findJumpKey)
	}
	if err := tt.Click("下一个"); err != nil {
		t.Fatalf("找不到下一个: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "2 / 2 条消息") {
		t.Fatalf("下一个后应显示 2 / 2 条消息\n%s", got)
	}
	if err := tt.Click("上一个"); err != nil {
		t.Fatalf("找不到上一个: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "1 / 2 条消息") {
		t.Fatalf("上一个后应回到 1 / 2 条消息\n%s", got)
	}
	wb.findQuery = "不存在的内容"
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "没有匹配") {
		t.Fatalf("无匹配时应如实显示\n%s", got)
	}
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "已加载消息中没有匹配") {
		t.Fatalf("无匹配文案应限定在已加载消息内\n%s", got)
	}
	if err := tt.Click("关闭查找"); err != nil {
		t.Fatalf("找不到关闭查找: %v", err)
	}
	tt.Frame()
	if wb.findOpen || wb.findQuery != "" {
		t.Fatalf("关闭查找应清空状态: open=%v query=%q", wb.findOpen, wb.findQuery)
	}
}

func TestCosWBFindMatchesUnit(t *testing.T) {
	msgs := []cosWorkChatMsg{
		{Role: "user", Text: "库存怎么样"},
		{Role: "assistant", Text: "库存 12 件"},
		{Role: "tool", Text: "库存工具结果不应被搜"},
		{Role: "assistant", Text: "其他"},
		{Role: "user", Text: "库存"},
	}
	got := cosWBFindMatches(msgs, " 库存 ")
	if len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 4 {
		t.Fatalf("匹配消息下标不对: %v", got)
	}
	if len(cosWBFindMatches(msgs, "")) != 0 {
		t.Fatal("空查询不应有匹配")
	}
	if cosWBFindCountLabel(0, 0, "库存") != "已加载消息中没有匹配" {
		t.Errorf("无匹配文案不对: %q", cosWBFindCountLabel(0, 0, "库存"))
	}
	if cosWBFindCountLabel(2, 1, "库存") != "2 / 2 条消息" {
		t.Errorf("计数文案不对: %q", cosWBFindCountLabel(2, 1, "库存"))
	}
}
