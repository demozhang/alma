package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Orca NativeChat：首字前必须显示工作状态（助手占位无正文、无卡片也不能被跳过）。
func TestCosWBLiveTurnShownBeforeFirstToken(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "live-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	now := time.Now()
	wb.chat[wi.role] = []cosWorkChatMsg{
		{RoleKey: wi.role, Role: "user", Text: "今天最急的几单？", SentAt: now.Add(-2 * time.Second).UnixMilli()},
		{RoleKey: wi.role, Role: "assistant", StartedAt: now.UnixMilli()},
	}
	wb.busy = true
	wb.status = "正在连接 Agent…"
	tt := cosWBRenderTester(t, &App{}, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "正在连接 Agent…") {
		t.Fatalf("首字前未显示工作状态\n%s", texts)
	}
	if !strings.Contains(texts, "今天最急的几单？") {
		t.Fatalf("用户消息缺失\n%s", texts)
	}
}

// Orca NativeChat：正文为空但带 card/item/tool 的助手消息必须保留（不能因空 Text 被删）。
func TestCosWBCardOnlyAnswerSurvivesDone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"type":"card","card":{"id":"CC-9","work_item_id":"card:CC-9","title":"协议确认卡：10721","state":"todo","role_key":"运营经理","rule_id":"R10","actions":["approve","reject"],"object":{"id":"10721","order_no":"SO-10721","customer":"客户甲","type":"order"},"waited_minutes":5}}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"type":"done","response":{"answer":"","model":"m","trace_id":"T-CARD"}}`+"\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "cardonly-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	a.cosWBSend(panel, "确认卡")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (wb.busy || len(wb.chat[wi.role]) < 2) {
		time.Sleep(10 * time.Millisecond)
	}
	msgs := wb.chat[wi.role]
	if len(msgs) != 2 || msgs[1].Role != "assistant" {
		t.Fatalf("空正文+卡片的助手消息被删除：%+v", msgs)
	}
	if len(msgs[1].Cards) != 1 || msgs[1].Text != "" {
		t.Fatalf("卡片消息内容不对：%+v", msgs[1])
	}
	if msgs[0].SentAt <= 0 {
		t.Fatalf("用户消息缺发送时间：%+v", msgs[0])
	}
	if sm, ok := cosWBMsgToStored(msgs[1]); !ok || len(sm.Cards) != 1 {
		t.Fatalf("卡片-only 消息应可持久化：ok=%v %+v", ok, sm)
	}
	if sm, ok := cosWBMsgToStored(msgs[0]); !ok || sm.SentAt != msgs[0].SentAt {
		t.Fatalf("用户 SentAt 未持久化：ok=%v %+v", ok, sm)
	}
	tt := cosWBRenderTester(t, a, panel)
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "协议确认卡：10721") {
		t.Fatalf("卡片-only 回答未渲染\n%s", strings.Join(tt.Texts(), "\n"))
	}
}

// Orca NativeChatAgentControls：回答完成后有复制与时间；流式中不显示。
func TestCosWBMessageActionsCopyAndTime(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "acts-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	at := time.Date(2026, 12, 30, 21, 45, 0, 0, time.Local)
	wb.chat[wi.role] = []cosWorkChatMsg{{
		RoleKey: wi.role, Role: "assistant", Text: "结论：还有两条待办。",
		StartedAt: at.UnixMilli(), WorkedSeconds: 3,
	}}
	tt := cosWBRenderTester(t, &App{}, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if _, ok := tt.Find("Copy"); !ok {
		t.Fatalf("助手消息缺复制按钮\n%s", texts)
	}
	wantTime := clockTime(at.UTC().Format(time.RFC3339Nano))
	if wantTime == "" || !strings.Contains(texts, wantTime) {
		t.Fatalf("助手消息缺时间 %q\n%s", wantTime, texts)
	}
	// 流式 frontier 不显示操作行。
	wb.chat[wi.role] = []cosWorkChatMsg{{
		RoleKey: wi.role, Role: "assistant", Text: "正在生成…",
		StartedAt: at.UnixMilli(), WorkedSeconds: 0,
	}}
	tt2 := cosWBRenderTester(t, &App{}, panel)
	if _, ok := tt2.Find("Copy"); ok {
		t.Fatal("流式 frontier 不应显示复制按钮")
	}
}

func TestCosWBMsgRenderable(t *testing.T) {
	card := cosWorkStructuredCard{ID: "CC-1", Title: "卡"}
	tool := cosAIToolTrace{Tool: "query_work_inbox"}
	for name, m := range map[string]cosWorkChatMsg{
		"live 占位": {Role: "assistant", StartedAt: time.Now().UnixMilli()},
		"仅卡片":     {Role: "assistant", Cards: []cosWorkStructuredCard{card}, WorkedSeconds: 3},
		"仅工具":     {Role: "assistant", Tools: []cosAIToolTrace{tool}, WorkedSeconds: 3},
		"正常正文":    {Role: "assistant", Text: "答案", WorkedSeconds: 3},
		"空终态占位":   {Role: "assistant", StartedAt: time.Now().UnixMilli(), WorkedSeconds: 3},
	} {
		want := name != "空终态占位"
		if got := cosWBMsgRenderable(m); got != want {
			t.Errorf("%s: renderable=%v want %v", name, got, want)
		}
	}
}
