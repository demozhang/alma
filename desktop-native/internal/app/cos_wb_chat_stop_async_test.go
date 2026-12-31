package app

// 「停止并发送下一条」在真实 wasm/窗口调度下的顺序守卫（2026-12-31 prod canvas 点测发现）：
// mygo 的 Window.Update 只把 fn 投递到主线程后立即返回；本轮终态闭包里 busy=false
// 尚未执行时，如果流 goroutine 直接调用 cosWBQueueAfterTurn，会读到 busy=true 而提前
// 返回——表现就是当前回答已停止、队列却一直不自动发送，只能手动点「发送下一条」。
// 这里用手动 drain 的 post 模拟异步主循环，按 FIFO 执行投递，锁死「先落终态、再发队首」
// 的顺序；旧实现（在 cosMutateState 外面直接调 queueAfterTurn）在此必然失败。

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

func TestCosWBStopAndSendNextWaitsForAsyncUiState(t *testing.T) {
	var mu sync.Mutex
	var questions []string
	var active, maxActive, cancelCalls int
	firstStarted := make(chan struct{})
	cancelReached := make(chan struct{})
	releaseCancel := make(chan struct{})
	secondStarted := make(chan struct{})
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
		if n == 1 {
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
		}
		if n == 2 {
			secondOnce.Do(func() { close(secondStarted) })
		}
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"答复\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"答复\",\"model\":\"test-model\"}}\n\n")
	}))
	defer srv.Close()
	defer close(shutdown)

	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbasync-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	// 手动主循环：post 只入队；测试用 drain 按 FIFO 依次执行（等价于异步 Window.Update）。
	var qmu sync.Mutex
	var jobs []func()
	a.post = func(fn func()) {
		qmu.Lock()
		jobs = append(jobs, fn)
		qmu.Unlock()
	}
	drain := func() {
		for {
			qmu.Lock()
			if len(jobs) == 0 {
				qmu.Unlock()
				return
			}
			batch := jobs
			jobs = nil
			qmu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}
	drainUntil := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("超时：%s", what)
	}

	roleKey := roleKeyForChat(wi.role)
	if !a.cosWBSend(panel, "第一问") {
		t.Fatal("第一问应发出")
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("第一轮未开始")
	}
	drainUntil("第一轮 turn 事件已上屏", func() bool { return wb.turnID == "TURN-1" && wb.busy })
	if !a.cosWBQueueEnqueue(panel, roleKey, "排队一") || !a.cosWBQueueEnqueue(panel, roleKey, "排队二") {
		t.Fatal("两条应入队")
	}
	drain()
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
	if nBefore != 1 || !wb.busy {
		t.Fatalf("停止确认前不应发下一条或提前结束本轮: questions=%d busy=%v", nBefore, wb.busy)
	}
	close(releaseCancel)
	// 不预先手动把 busy 置 false：终态必须由被投递的 UI 回调落下来，且队首发送要排在它之后。
	drainUntil("停止后终态落屏并发送队首", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(questions) >= 2
	})
	select {
	case <-secondStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("停止后未发送队首")
	}
	drainUntil("三轮按序完成且队列清空", func() bool {
		mu.Lock()
		n := len(questions)
		mu.Unlock()
		return n == 3 && !wb.busy && len(wb.queue[roleKey]) == 0
	})
	mu.Lock()
	got := append([]string(nil), questions...)
	max := maxActive
	cancels := cancelCalls
	mu.Unlock()
	if len(got) != 3 || got[0] != "第一问" || got[1] != "排队一" || got[2] != "排队二" {
		t.Fatalf("队列顺序或双发异常: %v", got)
	}
	if max != 1 {
		t.Fatalf("始终应串行，不得并发发送: maxActive=%d", max)
	}
	if cancels != 1 {
		t.Fatalf("应只调用一次取消接口: %d", cancels)
	}
	first := wb.chat[roleKey][1]
	if !first.Cancelled || first.Failed || !strings.Contains(first.Text, "半截回答") {
		t.Fatalf("第一轮应保留半截并标已停止: %+v", first)
	}
}
