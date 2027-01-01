package app

// 2026-12-31 第 2 批测试：忙碌时本地队列（仅文本）与本轮成功后的串行自动发送；
// 失败消息只重试最后一轮纯文本、重发同一问题；带图不提供假重试。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCosWBQueueCapacityAndRemove(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbq-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := "运营经理"
	for i := 0; i < cosWBQueueMax; i++ {
		if !a.cosWBQueueEnqueue(panel, roleKey, fmt.Sprintf("排队%d", i+1)) {
			t.Fatalf("第 %d 条应入队", i+1)
		}
	}
	if a.cosWBQueueEnqueue(panel, roleKey, "第六条") {
		t.Fatal("超过上限不应入队")
	}
	if !strings.Contains(wb.attachErr, "排队已满") {
		t.Fatalf("满队列应提示真实原因: %q", wb.attachErr)
	}
	a.cosWBQueueRemove(roleKey, 1)
	q := wb.queue[roleKey]
	if len(q) != cosWBQueueMax-1 || q[0] != "排队1" || q[1] != "排队3" {
		t.Fatalf("移除后队列不对: %v", q)
	}
	a.cosWBQueueRemove(roleKey, 99) // 越界安全忽略
	if len(wb.queue[roleKey]) != cosWBQueueMax-1 {
		t.Fatal("越界移除不应动队列")
	}
	if a.cosWBQueueEnqueue(panel, roleKey, strings.Repeat("字", cosWBQueueTextMax+1)) {
		t.Fatal("超过 2000 字的排队消息不应入队")
	}
	if !strings.Contains(wb.attachErr, "2000") {
		t.Fatalf("超长应如实提示: %q", wb.attachErr)
	}
}

func TestCosWBRetryTargetRules(t *testing.T) {
	if _, ok := cosWBRetryTarget(nil, "运营经理"); ok {
		t.Fatal("nil 不应可重试")
	}
	wb := &cosWBState{chat: map[string][]cosWorkChatMsg{}}
	role := "运营经理"
	if _, ok := cosWBRetryTarget(wb, role); ok {
		t.Fatal("空线程不可重试")
	}
	// 最后一条是普通 user（空回答占位被移除后的形态）：纯文本可重试。
	wb.chat[role] = []cosWorkChatMsg{{Role: "user", Text: "空回答的问题"}}
	if txt, ok := cosWBRetryTarget(wb, role); !ok || txt != "空回答的问题" {
		t.Fatalf("user 纯文本应可重试: %q %v", txt, ok)
	}
	// 带图的 user 不提供重试（原图不落盘，不能假装带图重发）。
	wb.chat[role] = []cosWorkChatMsg{{Role: "user", Text: "带图问题", Images: []cosWBChatImage{{Preview: "data:x"}}}}
	if _, ok := cosWBRetryTarget(wb, role); ok {
		t.Fatal("带图 user 不应可重试")
	}
	// failed assistant + 纯文本 user 可重试。
	wb.chat[role] = []cosWorkChatMsg{
		{Role: "user", Text: "失败的问题"},
		{Role: "assistant", Text: "半截", Failed: true, StartedAt: 1, WorkedSeconds: 1},
	}
	if txt, ok := cosWBRetryTarget(wb, role); !ok || txt != "失败的问题" {
		t.Fatalf("失败轮应可重试: %q %v", txt, ok)
	}
	// 非失败 assistant 的最后一轮不提供重试。
	wb.chat[role] = []cosWorkChatMsg{
		{Role: "user", Text: "正常的问题"},
		{Role: "assistant", Text: "正常回答", StartedAt: 1, WorkedSeconds: 1},
	}
	if _, ok := cosWBRetryTarget(wb, role); ok {
		t.Fatal("正常完成轮不应出现重试")
	}
	// 连续重试失败（user + 多条失败/停止 assistant）：仍能找到同一个原用户问题。
	wb.chat[role] = []cosWorkChatMsg{
		{Role: "user", Text: "连续失败的问题", Quote: &cosWBChatQuote{Kind: "notice", Text: "原引用"}},
		{Role: "assistant", Text: "半截一", Failed: true, StartedAt: 1, WorkedSeconds: 1},
		{Role: "assistant", Text: "半截二", Failed: true, StartedAt: 2, WorkedSeconds: 1, Retried: true},
	}
	if txt, ok := cosWBRetryTarget(wb, role); !ok || txt != "连续失败的问题" {
		t.Fatalf("连续失败重试仍应命中同一条原问题: %q %v", txt, ok)
	}
	if text, uidx, quote, ok := cosWBRetryPlan(wb, role); !ok || text != "连续失败的问题" || uidx != 0 ||
		quote == nil || quote.Text != "原引用" {
		t.Fatalf("重试计划应保留原问题下标与引用: text=%q idx=%d quote=%+v ok=%v", text, uidx, quote, ok)
	}
}

// TestCosWBChatQueueDrainsInOrder 覆盖：第一轮未完成时把两条输入排队；第一轮成功后按序自动发下一条，
// 三条都成功且队列清空。只用真实 HTTP 桩，不依赖浏览器/网络。
func TestCosWBChatQueueDrainsInOrder(t *testing.T) {
	var mu sync.Mutex
	var questions []string
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/stream") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["question"].(string)
		mu.Lock()
		questions = append(questions, q)
		n := len(questions)
		mu.Unlock()
		if n == 1 {
			once.Do(func() { close(firstStarted) })
			<-releaseFirst
		}
		w.Header().Set("Content-Type", "text/event-stream")
		done, _ := json.Marshal(map[string]any{
			"type": "done", "response": map[string]any{"answer": fmt.Sprintf("答复%d", n), "model": "test-model"},
		})
		_, _ = io.WriteString(w, "data: "+string(done)+"\n\n")
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbq-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := roleKeyForChat(wi.role)
	a.cosWBSend(panel, "第一问")
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("第一轮请求未开始")
	}
	if !wb.busy {
		t.Fatal("第一轮进行中应 busy")
	}
	if !a.cosWBQueueEnqueue(panel, roleKey, "排队一") || !a.cosWBQueueEnqueue(panel, roleKey, "排队二") {
		t.Fatal("忙碌时两条应入队")
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"排队中 2 条", "仅文本，不含图片", "排队一", "排队二", "排队", "移除"} {
		if !strings.Contains(texts, want) {
			t.Errorf("队列 UI 缺 %q\n%s", want, texts)
		}
	}
	if !strings.Contains(texts, "停止并发送下一条") || !strings.Contains(texts, "编辑") {
		t.Errorf("忙碌且队列非空时应提供「停止并发送下一条」与每项「编辑」\n%s", texts)
	}
	for _, line := range strings.Split(texts, "\n") {
		if strings.TrimSpace(line) == "发送下一条" {
			t.Errorf("忙碌时不应出现普通「发送下一条」（只能停止并发送下一条，不能假称立即发送）\n%s", texts)
		}
	}
	close(releaseFirst)
	cosWBChatWait(t, "三轮按序完成", func() bool {
		mu.Lock()
		n := len(questions)
		mu.Unlock()
		return n == 3 && !wb.busy && len(wb.chat[roleKey]) == 6
	})
	mu.Lock()
	got := append([]string(nil), questions...)
	mu.Unlock()
	if got[0] != "第一问" || got[1] != "排队一" || got[2] != "排队二" {
		t.Fatalf("队列发送顺序不对: %v", got)
	}
	if len(wb.queue[roleKey]) != 0 {
		t.Fatalf("成功后队列应清空: %v", wb.queue[roleKey])
	}
	msgs := wb.chat[roleKey]
	for i := 0; i < 3; i++ {
		if msgs[i*2].Role != "user" || msgs[i*2+1].Role != "assistant" {
			t.Fatalf("消息角色顺序不对: %+v", msgs)
		}
		if msgs[i*2+1].Text != fmt.Sprintf("答复%d", i+1) || msgs[i*2+1].Failed {
			t.Fatalf("第 %d 轮回答不对: %+v", i+1, msgs[i*2+1])
		}
	}
}

// TestCosWBChatRetryFailedTextTurn 覆盖：第一轮流式半截后报错，最后一条是 Failed assistant；
// 点「重试」保留旧半截并标「已重试」，复用原问题追加新的助手尝试（不重复 user 气泡、不动输入区草稿）；
// 第二次成功，页面不再有可点的「重试」按钮。
func TestCosWBChatRetryFailedTextTurn(t *testing.T) {
	var mu sync.Mutex
	var questions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/stream") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["question"].(string)
		mu.Lock()
		questions = append(questions, q)
		n := len(questions)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, "data: {\"type\":\"status\",\"text\":\"正在分析…\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"半截回答\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"error\",\"code\":\"CHAT_X\",\"title\":\"模拟失败\",\"detail\":\"上游中断\"}\n\n")
			return
		}
		if n == 2 {
			_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"第二次半截\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"error\",\"code\":\"CHAT_X\",\"title\":\"模拟失败\",\"detail\":\"上游又中断\"}\n\n")
			return
		}
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"完整答案\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"完整答案\",\"model\":\"test-model\",\"trace_id\":\"TR-RETRY\"}}\n\n")
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbrt-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := roleKeyForChat(wi.role)
	a.cosWBSend(panel, "同一个问题")
	cosWBChatWait(t, "第一轮失败并保留半截", func() bool {
		return !wb.busy && wb.chatErr != "" && len(wb.chat[roleKey]) == 2 && wb.chat[roleKey][1].Failed
	})
	msgs := wb.chat[roleKey]
	if !strings.Contains(msgs[1].Text, "半截回答") || !msgs[1].Failed {
		t.Fatalf("失败半截应保留并标失败: %+v", msgs[1])
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "重试") || !strings.Contains(texts, "半截回答") {
		t.Fatalf("失败消息应显示重试按钮与半截内容\n%s", texts)
	}
	// 重试前输入区有草稿：重试只重发原问题，不消费也不清空草稿。
	wb.input = "还没写完的草稿"
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("点击重试失败: %v", err)
	}
	cosWBChatWait(t, "第一次重试仍失败且保留上一条半截", func() bool {
		mu.Lock()
		n := len(questions)
		mu.Unlock()
		after := wb.chat[roleKey]
		return n >= 2 && !wb.busy && len(after) == 3 && after[1].Retried && after[2].Failed
	})
	if wb.input != "还没写完的草稿" {
		t.Fatalf("重试不应清掉输入区草稿: %q", wb.input)
	}
	mid := wb.chat[roleKey]
	if mid[0].Role != "user" || mid[0].Text != "同一个问题" || !mid[1].Retried ||
		!strings.Contains(mid[1].Text, "半截回答") || !strings.Contains(mid[2].Text, "第二次半截") {
		t.Fatalf("重试应保留旧半截并追加新的失败尝试: %+v", mid)
	}
	tt.Frame()
	errTexts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(errTexts, "半截回答") || !strings.Contains(errTexts, "已重试") {
		t.Fatalf("旧失败半截应保留并标注已重试\n%s", errTexts)
	}
	// 第二次重试仍能找回同一个原问题（连续失败链），最终成功。
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("第二次点击重试失败: %v", err)
	}
	cosWBChatWait(t, "重试成功", func() bool {
		mu.Lock()
		n := len(questions)
		mu.Unlock()
		after := wb.chat[roleKey]
		return n >= 3 && !wb.busy && len(after) == 4 && after[3].Text == "完整答案" && !after[3].Failed
	})
	after := wb.chat[roleKey]
	if after[0].Role != "user" || after[0].Text != "同一个问题" {
		t.Fatalf("重试应复用原用户问题（不重复 user 气泡）: %+v", after)
	}
	if !after[1].Retried || !strings.Contains(after[1].Text, "半截回答") ||
		!after[2].Retried || !strings.Contains(after[2].Text, "第二次半截") {
		t.Fatalf("旧失败半截应全部保留并标已重试: %+v", after)
	}
	if after[3].Role != "assistant" || after[3].Failed {
		t.Fatalf("最终尝试应为成功助手消息: %+v", after[3])
	}
	if wb.input != "还没写完的草稿" {
		t.Fatalf("重试成功后也不应清掉输入区草稿: %q", wb.input)
	}
	mu.Lock()
	got := append([]string(nil), questions...)
	mu.Unlock()
	if len(got) != 3 || got[0] != "同一个问题" || got[1] != "同一个问题" || got[2] != "同一个问题" {
		t.Fatalf("每次重试都应发同一问题: %v", got)
	}
	// 终态正文若曾在流式帧里进入 markdown.Stream 的 reveal，Tester 时钟默认冻结，
	// 只 Frame 不会推进淡入；有界 Advance+Frame 让 reveal 走完（真机时钟自然推进），
	// 避免「完整答案」停在半截「完整」的竞态 flake。
	finalTexts := ""
	for i := 0; i < 80; i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		finalTexts = strings.Join(tt.Texts(), "\n")
		if strings.Contains(finalTexts, "完整答案") {
			break
		}
	}
	if !strings.Contains(finalTexts, "半截回答") || !strings.Contains(finalTexts, "第二次半截") ||
		!strings.Contains(finalTexts, "已重试") {
		t.Errorf("重试成功后应保留旧失败半截并标注已重试\n%s", finalTexts)
	}
	if !strings.Contains(finalTexts, "完整答案") {
		t.Errorf("重试成功后应显示完整答案\n%s", finalTexts)
	}
	for _, line := range strings.Split(finalTexts, "\n") {
		if strings.TrimSpace(line) == "重试" {
			t.Errorf("成功轮不应再显示重试按钮\n%s", finalTexts)
		}
	}
}

// 队列入队：空文本 / 同文重复（含首尾空白）/ 带图片 / 带附件都拒绝并给出中文提示，队列不变；
// 正常纯文本仍可入队。
func TestCosWBQueueEnqueueRejectsEmptyDuplicateAndAttachments(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbqe-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := "运营经理"

	if a.cosWBQueueEnqueue(panel, roleKey, "   ") {
		t.Fatal("空文本不应入队")
	}
	if len(wb.queue[roleKey]) != 0 || wb.attachErr == "" {
		t.Fatalf("空文本拒绝后队列应不变且给出提示: queue=%v err=%q", wb.queue[roleKey], wb.attachErr)
	}

	if !a.cosWBQueueEnqueue(panel, roleKey, "重复提问") {
		t.Fatalf("正常纯文本应入队: %q", wb.attachErr)
	}
	if a.cosWBQueueEnqueue(panel, roleKey, "  重复提问  ") {
		t.Fatal("同文（trim 后）重复不应再次入队")
	}
	if q := wb.queue[roleKey]; len(q) != 1 || q[0] != "重复提问" {
		t.Fatalf("重复拒绝后队列应保持 1 条: %v", q)
	}
	if !strings.Contains(wb.attachErr, "已在队列") {
		t.Fatalf("同文重复应提示已在队列: %q", wb.attachErr)
	}

	wb.images = []string{"data:image/png;base64,AAA"}
	if a.cosWBQueueEnqueue(panel, roleKey, "带图排队") {
		t.Fatal("带待发图片不应入队")
	}
	if q := wb.queue[roleKey]; len(q) != 1 {
		t.Fatalf("带图拒绝后队列应不变: %v", q)
	}
	if !strings.Contains(wb.attachErr, "纯文本") && !strings.Contains(wb.attachErr, "图片") {
		t.Fatalf("带图应提示队列仅纯文本: %q", wb.attachErr)
	}
	wb.images = nil

	wb.attachments = []cosWBPendingAttachment{{Name: "a.pdf", Bytes: 3, Base64: "eA=="}}
	if a.cosWBQueueEnqueue(panel, roleKey, "带附件排队") {
		t.Fatal("带待发附件不应入队")
	}
	if q := wb.queue[roleKey]; len(q) != 1 {
		t.Fatalf("带附件拒绝后队列应不变: %v", q)
	}
	if !strings.Contains(wb.attachErr, "纯文本") && !strings.Contains(wb.attachErr, "附件") {
		t.Fatalf("带附件应提示队列仅纯文本: %q", wb.attachErr)
	}
	wb.attachments = nil

	if !a.cosWBQueueEnqueue(panel, roleKey, "第二条") {
		t.Fatalf("移除图片/附件后正常纯文本应可入队: %q", wb.attachErr)
	}
	if q := wb.queue[roleKey]; len(q) != 2 || q[0] != "重复提问" || q[1] != "第二条" {
		t.Fatalf("队列顺序不对: %v", q)
	}
}

// 队列编辑同文去重：输入框草稿与排队项同一句时，编辑只把队列项移除，输入框保持原样，不产生重复。
func TestCosWBQueueEditSameTextDedup(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbqd-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := "运营经理"
	if !a.cosWBQueueEnqueue(panel, roleKey, "同一句") || !a.cosWBQueueEnqueue(panel, roleKey, "另一句") {
		t.Fatal("预置队列入队失败")
	}
	wb.input = "  同一句  "
	wb.attachErr = "旧提示"
	if !a.cosWBQueueEdit(panel, roleKey, 0) {
		t.Fatal("输入框与队列项同文时应只移除队列项")
	}
	if wb.input != "  同一句  " {
		t.Fatalf("同文编辑应保持输入框原样: %q", wb.input)
	}
	if q := wb.queue[roleKey]; len(q) != 1 || q[0] != "另一句" {
		t.Fatalf("同文编辑后只应移除该队列项、不产生重复: %v", q)
	}
	if wb.attachErr != "" || !wb.focusComposer {
		t.Fatalf("同文编辑成功应清提示并聚焦输入框: err=%q focus=%v", wb.attachErr, wb.focusComposer)
	}
}

// 忙碌时带待发图片/附件：输入框有字也不排队（按钮禁用且队列/输入不变），
// 只有附件没字时发送键仍是「停止」不变成「排队」。
func TestCosWBQueueBusyComposerRejectsAttachments(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbqa-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	roleKey := wi.role
	wb.busy = true
	wb.input = "带图的问题"
	wb.images = []string{"data:image/png;base64,AAA"}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if !tt.HasText("排队") {
		t.Fatalf("忙碌且有文字时按钮文案应为排队: %v", tt.Texts())
	}
	_ = tt.Click("排队") // 禁用态点击不应产生副作用
	for range 2 {
		tt.Frame()
	}
	if q := wb.queue[roleKey]; len(q) != 0 {
		t.Fatalf("带图时不应入队: %v", q)
	}
	if wb.input != "带图的问题" || len(wb.images) != 1 {
		t.Fatalf("禁用排队后输入/图片应保持不变: input=%q images=%d", wb.input, len(wb.images))
	}

	wb.images = nil
	wb.input = ""
	wb.attachments = []cosWBPendingAttachment{{Name: "a.pdf", Bytes: 3, Base64: "eA=="}}
	tt2 := cosWBRenderTester(t, a, panel)
	if tt2.HasText("排队") {
		t.Fatalf("只有附件没有文字时不应出现排队按钮（应保持停止）: %v", tt2.Texts())
	}
	if q := wb.queue[roleKey]; len(q) != 0 {
		t.Fatalf("附件-only 不应入队: %v", q)
	}
}
