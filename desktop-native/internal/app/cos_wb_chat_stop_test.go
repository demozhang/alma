package app

// 真流式 / 真停止生成（2026-12-31）前端守卫：
// - 客户端解析 turn/cancelled，取消后返回 errCosChatCancelled，不当报错；
// - SOS：忙碌时发送键变「停止」，有排队文本时另给「停止」；停止调真实取消接口并取消本地流；
// - 取消消息保留半截正文、显示「已停止生成」、可重试、不自动发队列下一条。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCosChatStreamTurnAndCancelledEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"turn\",\"turn_id\":\"TURN-X\"}\n\n"+
			"data: {\"type\":\"delta\",\"text\":\"半截\"}\n\n"+
			"data: {\"type\":\"cancelled\",\"turn_id\":\"TURN-X\"}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops"}
	var events []cosChatStreamEvent
	resp, err := c.aiChatStreamContextImagesWithContext(context.Background(), "", "", "你好", nil,
		map[string]any{"screen": "work_inbox"}, nil, "", "", false, func(ev cosChatStreamEvent) {
			events = append(events, ev)
		})
	if err != errCosChatCancelled {
		t.Fatalf("cancelled 应返回 errCosChatCancelled，got resp=%+v err=%v", resp, err)
	}
	if len(events) != 3 || events[0].Type != "turn" || events[0].TurnID != "TURN-X" ||
		events[1].Type != "delta" || events[1].Text != "半截" || events[2].Type != "cancelled" {
		t.Fatalf("events = %+v", events)
	}
}

func TestCosWBStopCallsCancelAPIAndLocalCancel(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"turn_id":"TURN-1","status":"cancelling","cancel_requested":true}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbs-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	wb.busy, wb.turnID, wb.status = true, "TURN-1", "正在生成回答…"
	cancelled := make(chan struct{})
	wb.streamCancel = func() {
		select {
		case <-cancelled:
		default:
			close(cancelled)
		}
	}
	a := &App{}
	a.cosWBStop(panel)
	if !wb.cancelRequested || wb.status != "正在停止…" {
		t.Fatalf("stop state: cancelRequested=%v status=%q", wb.cancelRequested, wb.status)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("停止应在取消接口返回后取消本地流")
	}
	mu.Lock()
	got := append([]string(nil), paths...)
	mu.Unlock()
	if len(got) == 0 || got[0] != "POST /v1/tenants/TEN-WI/chat/stream/TURN-1/cancel" {
		t.Fatalf("cancel paths = %v", got)
	}
	// 重复点停止幂等：不重复发取消请求。
	a.cosWBStop(panel)
	mu.Lock()
	got2 := len(paths)
	mu.Unlock()
	if got2 != len(got) {
		t.Fatalf("重复停止不应重复调用接口: before=%d after=%d", len(got), got2)
	}
}

func TestCosWBStopUIAndCancelledMessage(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbu-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	wb.busy, wb.status, wb.turnID = true, "正在生成回答…", "TURN-UI"
	wb.chat[wi.role] = []cosWorkChatMsg{
		{RoleKey: wi.role, Role: "user", Text: "问题"},
		{RoleKey: wi.role, Role: "assistant", Text: "已生成的半截", StartedAt: time.Now().UnixMilli()},
	}
	wb.input = ""
	tt := cosWBRenderTester(t, &App{}, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "停止") {
		t.Fatalf("忙碌时应显示真停止键\n%s", texts)
	}
	if strings.Contains(texts, "正在回答") {
		t.Fatalf("有取消协议后不应再显示「正在回答」\n%s", texts)
	}
	// 有排队文本时：保留「排队」并且仍可停止。
	wb.input = "下一问"
	tt = cosWBRenderTester(t, &App{}, panel)
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "排队") || !strings.Contains(texts, "停止") {
		t.Fatalf("有文本时应同时有排队与停止\n%s", texts)
	}
	// 已取消消息：状态行明确「已停止生成」，可重试，不当作失败。
	cancelled := cosWorkChatMsg{Role: "assistant", Text: "半截", StartedAt: 1, WorkedSeconds: 2, Cancelled: true}
	status, live := cosWBWorkStatus(wb, cancelled, time.Now())
	if live || !strings.Contains(status, "已停止生成") {
		t.Fatalf("status=%q live=%v", status, live)
	}
	wb.busy = false
	wb.chat[wi.role] = []cosWorkChatMsg{
		{RoleKey: wi.role, Role: "user", Text: "原问题"},
		{RoleKey: wi.role, Role: "assistant", Text: "半截", StartedAt: 1, WorkedSeconds: 2, Cancelled: true},
	}
	if q, ok := cosWBRetryTarget(wb, wi.role); !ok || q != "原问题" {
		t.Fatalf("已停止消息应可重试，got %q %v", q, ok)
	}
	if !cosWBMsgRenderable(cancelled) {
		t.Fatal("已取消消息必须可渲染（保留半截/停止状态）")
	}
}

func TestCosWBCancelledStatePersistsInThreadStore(t *testing.T) {
	// 刷新/重载线程后仍应是「已停止生成」，不能退化成普通完成；无正文的停止占位也要保留。
	m := cosWorkChatMsg{Role: "assistant", Text: "半截", StartedAt: 1, WorkedSeconds: 2, Cancelled: true}
	sm, ok := cosWBMsgToStored(m)
	if !ok || !sm.Cancelled {
		t.Fatalf("stored cancelled = %+v ok=%v", sm, ok)
	}
	back := cosWBStoredToRuntime([]cosWBStoredMsg{sm})
	if len(back) != 1 || !back[0].Cancelled || back[0].Text != "半截" {
		t.Fatalf("runtime roundtrip = %+v", back)
	}
	// 重试标记也必须落盘恢复：重载后旧失败半截仍应标「已重试」，不退化成刚失败。
	retried := cosWorkChatMsg{Role: "assistant", Text: "半截", StartedAt: 1, WorkedSeconds: 2, Failed: true, Retried: true}
	smR, okR := cosWBMsgToStored(retried)
	if !okR || !smR.Retried {
		t.Fatalf("stored retried = %+v ok=%v", smR, okR)
	}
	backR := cosWBStoredToRuntime([]cosWBStoredMsg{smR})
	if len(backR) != 1 || !backR[0].Retried || !backR[0].Failed {
		t.Fatalf("runtime retried roundtrip = %+v", backR)
	}
	empty := cosWorkChatMsg{Role: "assistant", StartedAt: 1, WorkedSeconds: 2, Cancelled: true}
	sm2, ok2 := cosWBMsgToStored(empty)
	if !ok2 || !sm2.Cancelled {
		t.Fatalf("empty cancelled placeholder must persist: %+v ok=%v", sm2, ok2)
	}
}

// 队列编辑：输入框为空时把该项放回输入框并从队列移除；输入框已有纯文本草稿时与草稿交换
// （原草稿留在队列原位，两段文字都不丢）；输入框有待发图片/附件、队列项为空/超限/越界时拒绝并提示，
// 输入与队列都不变，不自动发送。队列项支持上移/下移调整顺序。
func TestCosWBQueueEditMovesToInputAndProtects(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbe-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := "运营经理"
	for _, q := range []string{"排队一", "排队二", "排队三"} {
		if !a.cosWBQueueEnqueue(panel, roleKey, q) {
			t.Fatalf("%s 应入队", q)
		}
	}
	// 输入框有纯文本草稿：与队列项交换，两段文字都不丢，不自动发送。
	wb.input = "正在写的草稿"
	wb.attachErr = "旧提示"
	if !a.cosWBQueueEdit(panel, roleKey, 0) {
		t.Fatal("输入框有纯文本草稿时应与队列项交换")
	}
	if wb.input != "排队一" {
		t.Fatalf("交换后输入框应为队列项文本: %q", wb.input)
	}
	if q := wb.queue[roleKey]; len(q) != 3 || q[0] != "正在写的草稿" || q[1] != "排队二" || q[2] != "排队三" {
		t.Fatalf("交换后原草稿应留在队列原位、其他项不动: %v", q)
	}
	if wb.attachErr != "" || !wb.focusComposer {
		t.Fatalf("交换后应清提示并聚焦输入框: attachErr=%q focus=%v", wb.attachErr, wb.focusComposer)
	}
	if wb.busy || len(wb.chat[roleKey]) != 0 {
		t.Fatalf("交换不应触发发送: busy=%v msgs=%d", wb.busy, len(wb.chat[roleKey]))
	}
	// 输入框有图片/附件：拒绝编辑，避免把图/附件配到另一段文字上；输入与队列都不变。
	wb.input = "带图的草稿"
	wb.images = []string{"data:image/png;base64,AAA"}
	if a.cosWBQueueEdit(panel, roleKey, 1) {
		t.Fatal("输入框有待发图片时不应交换队列项")
	}
	if wb.input != "带图的草稿" || len(wb.queue[roleKey]) != 3 || wb.queue[roleKey][1] != "排队二" {
		t.Fatalf("拒绝编辑后输入/队列不应变化: input=%q queue=%v", wb.input, wb.queue[roleKey])
	}
	if !strings.Contains(wb.attachErr, "图片") && !strings.Contains(wb.attachErr, "附件") {
		t.Fatalf("应提示待发图片/附件原因: %q", wb.attachErr)
	}
	wb.images, wb.imageThumbs, wb.imageNames = nil, nil, nil
	// 输入框为空（或全空白）：编辑中间项放回输入框并从队列移除，其他项顺序不变，不自动发送。
	wb.input = "   "
	if !a.cosWBQueueEdit(panel, roleKey, 1) {
		t.Fatal("输入框为空时编辑应成功")
	}
	if wb.input != "排队二" {
		t.Fatalf("编辑后输入框应为队列项文本: %q", wb.input)
	}
	if q := wb.queue[roleKey]; len(q) != 2 || q[0] != "正在写的草稿" || q[1] != "排队三" {
		t.Fatalf("编辑后其他队列项应保持不变: %v", q)
	}
	if wb.attachErr != "" {
		t.Fatalf("成功编辑后应清除旧提示: %q", wb.attachErr)
	}
	if !wb.focusComposer {
		t.Fatal("编辑成功后应把焦点交给输入框")
	}
	if wb.busy || len(wb.chat[roleKey]) != 0 {
		t.Fatalf("编辑不应触发发送: busy=%v msgs=%d", wb.busy, len(wb.chat[roleKey]))
	}
	// 上下移动调整顺序；越界安全忽略。
	if !a.cosWBQueueMove(roleKey, 1, -1) {
		t.Fatal("第二条应能上移")
	}
	if q := wb.queue[roleKey]; q[0] != "排队三" || q[1] != "正在写的草稿" {
		t.Fatalf("上移后顺序不对: %v", q)
	}
	if a.cosWBQueueMove(roleKey, 0, -1) || a.cosWBQueueMove(roleKey, 1, 1) {
		t.Fatal("越界移动应安全忽略")
	}
	if !a.cosWBQueueMove(roleKey, 0, 1) {
		t.Fatal("第一条应能下移")
	}
	if q := wb.queue[roleKey]; q[0] != "正在写的草稿" || q[1] != "排队三" {
		t.Fatalf("下移后顺序不对: %v", q)
	}
	// 队列项超限（防御：历史/异常数据）拒绝放回，队列与输入不变。
	wb.input = ""
	wb.queue[roleKey] = []string{strings.Repeat("字", cosWBQueueTextMax+1), "排队三"}
	if a.cosWBQueueEdit(panel, roleKey, 0) {
		t.Fatal("超过 2000 字的队列项不应放回输入框")
	}
	if wb.input != "" || len(wb.queue[roleKey]) != 2 {
		t.Fatalf("超限拒绝后输入/队列不应变化: input=%q queue=%d", wb.input, len(wb.queue[roleKey]))
	}
	if !strings.Contains(wb.attachErr, "2000") {
		t.Fatalf("超限应提示 2000 字上限: %q", wb.attachErr)
	}
	// 输入框草稿超限时也拒绝交换（否则队列里会出现永远发不出的项）。
	wb.input = strings.Repeat("字", cosWBQueueTextMax+1)
	wb.queue[roleKey] = []string{"排队三"}
	if a.cosWBQueueEdit(panel, roleKey, 0) {
		t.Fatal("超长草稿不应交换进队列")
	}
	if wb.input != strings.Repeat("字", cosWBQueueTextMax+1) || len(wb.queue[roleKey]) != 1 || wb.queue[roleKey][0] != "排队三" {
		t.Fatalf("超长草稿拒绝后输入/队列不应变化: inputLen=%d queue=%v", len([]rune(wb.input)), wb.queue[roleKey])
	}
	if !strings.Contains(wb.attachErr, "2000") {
		t.Fatalf("超长草稿应提示 2000 字上限: %q", wb.attachErr)
	}
	// 越界与未入队岗位键安全忽略。
	wb.attachErr = ""
	if a.cosWBQueueEdit(panel, roleKey, 99) || a.cosWBQueueEdit(panel, "财务经理", 0) {
		t.Fatal("越界/非当前岗位不应编辑成功")
	}
}

// 队列编辑交换时清掉通知引用：引用只属于原草稿文本，不能错带到排队项上。
func TestCosWBQueueEditSwapClearsNoticeQuote(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wben-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := "运营经理"
	if !a.cosWBQueueEnqueue(panel, roleKey, "排队项") {
		t.Fatal("应入队")
	}
	wb.input = "正在写的草稿"
	wb.notice = &cosWBChatQuote{Kind: "notice", Sender: "系统", Text: "待办提醒", RoleKey: roleKey}
	if !a.cosWBQueueEdit(panel, roleKey, 0) {
		t.Fatal("应交换")
	}
	if wb.input != "排队项" || wb.queue[roleKey][0] != "正在写的草稿" {
		t.Fatalf("交换结果不对: input=%q queue=%v", wb.input, wb.queue[roleKey])
	}
	if wb.notice != nil {
		t.Fatalf("交换后不应把原草稿的通知引用带到排队项上: %+v", wb.notice)
	}
}

// 「停止并发送下一条」：走真 cosWBStop（取消接口 + 取消本地流），等当前 turn 真正结束
// （busy=false）后只发队首一条，不提前出队、不双发、不并发；普通成功后其余队列按原规则继续。
func TestCosWBStopAndSendNextSendsHeadOnlyAfterStop(t *testing.T) {
	var mu sync.Mutex
	var questions []string
	var active, maxActive int
	var cancelCalls int
	firstStarted := make(chan struct{})
	cancelReached := make(chan struct{})
	releaseCancel := make(chan struct{})
	secondStarted := make(chan struct{})
	releaseSecond := make(chan struct{})
	shutdown := make(chan struct{})
	var firstOnce, secondOnce, cancelOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			mu.Lock()
			cancelCalls++
			mu.Unlock()
			cancelOnce.Do(func() { close(cancelReached) })
			select {
			case <-releaseCancel:
			case <-shutdown:
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"turn_id":"TURN-1","status":"cancelling","cancel_requested":true}`)
			return
		}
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
		active++
		if active > maxActive {
			maxActive = active
		}
		mu.Unlock()
		defer func() {
			mu.Lock()
			active--
			mu.Unlock()
		}()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		switch n {
		case 1:
			_, _ = io.WriteString(w, "data: {\"type\":\"turn\",\"turn_id\":\"TURN-1\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"半截回答\"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			firstOnce.Do(func() { close(firstStarted) })
			select {
			case <-r.Context().Done():
			case <-shutdown:
			}
			return
		case 2:
			_, _ = io.WriteString(w, "data: {\"type\":\"status\",\"text\":\"正在分析…\"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			secondOnce.Do(func() { close(secondStarted) })
			select {
			case <-releaseSecond:
			case <-r.Context().Done():
				return
			case <-shutdown:
				return
			}
			_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"答复二\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"答复二\",\"model\":\"test-model\"}}\n\n")
		default:
			_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"答复三\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"答复三\",\"model\":\"test-model\"}}\n\n")
		}
	}))
	defer srv.Close()
	defer close(shutdown)

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbss-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := roleKeyForChat(wi.role)
	if !a.cosWBSend(panel, "第一问") {
		t.Fatal("第一问应发出")
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("第一轮未开始")
	}
	cosWBChatWait(t, "第一轮 turn 事件已到", func() bool { return wb.turnID == "TURN-1" && wb.busy })
	if !a.cosWBQueueEnqueue(panel, roleKey, "排队一") || !a.cosWBQueueEnqueue(panel, roleKey, "排队二") {
		t.Fatal("两条应入队")
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"停止并发送下一条", "编辑", "移除", "排队中 2 条"} {
		if !strings.Contains(texts, want) {
			t.Errorf("队列 UI 缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("停止并发送下一条"); err != nil {
		t.Fatalf("点击停止并发送下一条失败: %v", err)
	}
	select {
	case <-cancelReached:
	case <-time.After(2 * time.Second):
		t.Fatal("点击后未调用取消接口")
	}
	if !wb.cancelRequested || !wb.stopThenSend || wb.stopThenSendRole != roleKey {
		t.Fatalf("点击后应有真停止与待发标志: cancelRequested=%v stopThenSend=%v role=%q",
			wb.cancelRequested, wb.stopThenSend, wb.stopThenSendRole)
	}
	if q := wb.queue[roleKey]; len(q) != 2 || q[0] != "排队一" {
		t.Fatalf("停止确认前队列不应提前出队: %v", q)
	}
	mu.Lock()
	nBefore := len(questions)
	mu.Unlock()
	if nBefore != 1 || wb.chat[roleKey][1].Cancelled || !wb.busy {
		t.Fatalf("停止确认前不应发下一条或提前结束本轮: questions=%d busy=%v cancelled=%v",
			nBefore, wb.busy, wb.chat[roleKey][1].Cancelled)
	}
	close(releaseCancel)
	select {
	case <-secondStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("停止后未发送队首")
	}
	cosWBChatWait(t, "第一轮标为已停止且第二轮 busy", func() bool {
		msgs := wb.chat[roleKey]
		return !wb.cancelRequested && wb.busy && len(msgs) >= 3 &&
			msgs[1].Cancelled && strings.Contains(msgs[1].Text, "半截回答")
	})
	mu.Lock()
	got := append([]string(nil), questions...)
	cancels := cancelCalls
	mu.Unlock()
	if len(got) != 2 || got[0] != "第一问" || got[1] != "排队一" {
		t.Fatalf("停止后应只发队首: questions=%v", got)
	}
	if cancels != 1 {
		t.Fatalf("应只调用一次取消接口: %d", cancels)
	}
	if q := wb.queue[roleKey]; len(q) != 1 || q[0] != "排队二" {
		t.Fatalf("发送队首后队列应只剩第二条: %v", q)
	}
	close(releaseSecond)
	cosWBChatWait(t, "三轮按序完成", func() bool {
		mu.Lock()
		n := len(questions)
		mu.Unlock()
		return n == 3 && !wb.busy && len(wb.queue[roleKey]) == 0
	})
	mu.Lock()
	got = append([]string(nil), questions...)
	max := maxActive
	mu.Unlock()
	if len(got) != 3 || got[0] != "第一问" || got[1] != "排队一" || got[2] != "排队二" {
		t.Fatalf("队列顺序或双发异常: %v", got)
	}
	if max != 1 {
		t.Fatalf("始终应串行，不得并发发送: maxActive=%d", max)
	}
	first := wb.chat[roleKey][1]
	if !first.Cancelled || first.Failed || !strings.Contains(first.Text, "半截回答") {
		t.Fatalf("第一轮应保留半截并标已停止: %+v", first)
	}
}

// 普通「停止」保持原行为：只停止当前 turn，不自动发送队列中的消息。
func TestCosWBStopDoesNotAutoSendQueue(t *testing.T) {
	var mu sync.Mutex
	var questions []string
	firstStarted := make(chan struct{})
	shutdown := make(chan struct{})
	var firstOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"turn_id":"TURN-1","status":"cancelling","cancel_requested":true}`)
			return
		}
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
			_, _ = io.WriteString(w, "data: {\"type\":\"turn\",\"turn_id\":\"TURN-1\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"半截\"}\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			firstOnce.Do(func() { close(firstStarted) })
			select {
			case <-r.Context().Done():
			case <-shutdown:
			}
			return
		}
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"不应自动发\",\"model\":\"test-model\"}}\n\n")
	}))
	defer srv.Close()
	defer close(shutdown)
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbn-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := roleKeyForChat(wi.role)
	if !a.cosWBSend(panel, "第一问") {
		t.Fatal("第一问应发出")
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("第一轮未开始")
	}
	cosWBChatWait(t, "第一轮 turn 事件已到", func() bool { return wb.turnID == "TURN-1" && wb.busy })
	if !a.cosWBQueueEnqueue(panel, roleKey, "排队一") {
		t.Fatal("应入队")
	}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("点击普通停止失败: %v", err)
	}
	if wb.stopThenSend {
		t.Fatal("普通停止不应置位停止并发送下一条")
	}
	cosWBChatWait(t, "普通停止完成且保留半截", func() bool {
		msgs := wb.chat[roleKey]
		return !wb.busy && len(msgs) >= 2 && msgs[1].Cancelled && strings.Contains(msgs[1].Text, "半截")
	})
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	got := append([]string(nil), questions...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "第一问" {
		t.Fatalf("普通停止不应自动发送队列: questions=%v", got)
	}
	if q := wb.queue[roleKey]; len(q) != 1 || q[0] != "排队一" {
		t.Fatalf("普通停止后队列应保留: %v", q)
	}
}

// 停止未真正启动（无流取消器）时撤销待发标志：不置位、不自动发、队列保留并提示。
func TestCosWBStopAndSendNextAbortsWhenStopNotStarted(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wba-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	roleKey := "运营经理"
	wb.busy = true
	if !a.cosWBQueueEnqueue(panel, roleKey, "排队一") {
		t.Fatal("应入队")
	}
	a.cosWBStopAndSendNext(panel)
	if wb.stopThenSend || wb.cancelRequested {
		t.Fatalf("停止未启动时不应保留待发/取消标志: stopThenSend=%v cancelRequested=%v", wb.stopThenSend, wb.cancelRequested)
	}
	if q := wb.queue[roleKey]; len(q) != 1 || q[0] != "排队一" {
		t.Fatalf("停止未生效时队列应保留: %v", q)
	}
	if !strings.Contains(wb.attachErr, "停止未生效") {
		t.Fatalf("应提示停止未生效: %q", wb.attachErr)
	}
}

// 切岗位/会话/租户沿现有重置点清理「停止并发送下一条」标志，避免串岗位或串会话自动发送。
func TestCosWBStopThenSendFlagClearsOnScopeSwitch(t *testing.T) {
	a, panel, _, wb, roleA := cosWBThreadLocalSeed(t)
	cosWBThreadsEnsure(panel, wb)
	cosWBThreadsSavePanel(panel, wb)
	wb.stopThenSend, wb.stopThenSendRole = true, roleA
	cosWBSelectRole(panel, "财务经理")
	if wb.stopThenSend || wb.stopThenSendRole != "" {
		t.Fatalf("切岗位应清理停止并发送标志: %v %q", wb.stopThenSend, wb.stopThenSendRole)
	}
	wb.stopThenSend, wb.stopThenSendRole = true, cosWBChatRoleKey(panel)
	a.cosWBThreadSwitchLocal(panel, "local:flag-reset")
	if wb.stopThenSend || wb.stopThenSendRole != "" {
		t.Fatalf("切会话应清理停止并发送标志: %v %q", wb.stopThenSend, wb.stopThenSendRole)
	}
	wb.stopThenSend, wb.stopThenSendRole = true, cosWBChatRoleKey(panel)
	panel.client.tenant = "TEN-NEW"
	a.cosWBSyncTenant(panel)
	if wb.stopThenSend || wb.stopThenSendRole != "" {
		t.Fatalf("切租户应清理停止并发送标志: %v %q", wb.stopThenSend, wb.stopThenSendRole)
	}
}
