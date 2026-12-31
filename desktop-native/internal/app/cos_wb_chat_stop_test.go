package app

// 真流式 / 真停止生成（2026-12-31）前端守卫：
// - 客户端解析 turn/cancelled，取消后返回 errCosChatCancelled，不当报错；
// - SOS：忙碌时发送键变「停止」，有排队文本时另给「停止」；停止调真实取消接口并取消本地流；
// - 取消消息保留半截正文、显示「已停止生成」、可重试、不自动发队列下一条。

import (
	"context"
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
	empty := cosWorkChatMsg{Role: "assistant", StartedAt: 1, WorkedSeconds: 2, Cancelled: true}
	sm2, ok2 := cosWBMsgToStored(empty)
	if !ok2 || !sm2.Cancelled {
		t.Fatalf("empty cancelled placeholder must persist: %+v ok=%v", sm2, ok2)
	}
}
