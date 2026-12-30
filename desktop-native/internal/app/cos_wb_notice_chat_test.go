package app

// 通知 → 对话（参考 Orca BotItemChatLink / NativeChatReplyStrip）：
// 通知卡头下给「对话」与「处理」；点对话收起右栏回主会话，输入区挂通知上下文，
// 发送时带进 question/history，用户气泡显示单行来源；不把普通 @ 伪装成待办。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosMentionCardHasChatAndDirectHandle(t *testing.T) {
	panel := cosRoleHomeTestPanel(cosRoleHomeTestClient("ops", "运营经理", "USR-OPS"))
	panel.section = cosSecInbox
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	it := cosMention{
		ID: "M1", Sender: "履约值班 Agent", Channel: "orders", CreatedAt: "2026-12-31T00:01:00Z",
		Text: "🤖 履约值班 Agent · 待办催办 · 2026-12-31\n• 单号 SO-10001 · R5 缺客户名\n• 单号 SO-10002 · R3 积压",
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(600).Children(func() {
			a.cosMentionCard(c, panel, themeLightForTest(), it)
		})
	}, 920, 620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"处理", "对话", "去全部任务看单"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("机器人值班卡缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("对话"); err != nil {
		t.Fatalf("点通知「对话」失败：%v", err)
	}
	tt.Frame()
	if wb.notice == nil {
		t.Fatal("点对话后应挂上通知上下文")
	}
	if wb.notice.Sender != "履约值班 Agent" || wb.notice.ID != "M1" || !strings.Contains(wb.notice.Text, "SO-10001") {
		t.Fatalf("通知上下文不对：%+v", wb.notice)
	}
	if wb.notice.RoleKey != roleKeyForChat(cosWBRoleKey(wi)) {
		t.Fatalf("通知上下文应绑定当前岗位 %q，got %q", roleKeyForChat(cosWBRoleKey(wi)), wb.notice.RoleKey)
	}
	if !wb.rightCollapsed {
		t.Fatal("点对话应收回通知右栏，让主会话可见")
	}

	// 普通 @ 只有对话，不画「处理」（不把聊天消息伪装成可执行待办）。
	plain := it
	plain.ID, plain.Text = "M2", "张三：这单我看一下"
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(500).Children(func() {
			a.cosMentionCard(c, panel, themeLightForTest(), plain)
		})
	}, 920, 520)
	tt2.Frame()
	if _, ok := tt2.Find("处理"); ok {
		t.Fatalf("普通 @ 不应出现处理按钮\n%s", strings.Join(tt2.Texts(), "\n"))
	}
	if _, ok := tt2.Find("对话"); !ok {
		t.Fatal("普通 @ 也应能带着通知上下文去对话")
	}
}

func TestCosWBNotifyQuoteComposerAndQuestion(t *testing.T) {
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI"}, prefix: "nq-", section: cosSecInbox}
	wb := &cosWBState{chat: map[string][]cosWorkChatMsg{}}
	q := cosWBChatQuoteFromMention(cosMention{
		ID: "M9", Sender: "履约值班 Agent", Channel: "orders", CreatedAt: "2026-12-31T00:01:00Z",
		Text: "🤖 履约值班 Agent · 待办催办 · 2026-12-31\n需要你处理：\n• 单号 SO-10001 · R5 缺客户名",
	})
	if q == nil {
		t.Fatal("真实通知应能生成引用上下文")
	}
	if got := cosWBQuoteExcerpt(q); got != "需要你处理：" {
		t.Fatalf("引用摘要应跳过值班标题行，got %q", got)
	}
	wb.notice = q
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(720).Children(func() {
			a.cosWBComposerQuoteStrip(c, panel, themeLightForTest(), wb)
		})
	}, 740, 100)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"就通知提问", "履约值班 Agent", "取消引用通知"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("输入区引用条缺 %q\n%s", want, texts)
		}
	}
	question := cosWBQuestionWithQuote("这些单先处理哪几件？", q)
	for _, want := range []string{"【通知上下文】", "发送人：履约值班 Agent", "频道：orders", "【我的问题】", "这些单先处理哪几件？"} {
		if !strings.Contains(question, want) {
			t.Fatalf("带通知上下文的问题缺 %q：%s", want, question)
		}
	}
	if n := len([]rune(question)); n > cosWBQuestionMaxRunes {
		t.Fatalf("question 超 ChatIn 2000 字上限：%d", n)
	}
	// 取消引用：输入区引用条收起，不把上下文误发给下一条。
	if err := tt.Click("取消引用通知"); err != nil {
		t.Fatalf("取消引用失败：%v", err)
	}
	tt.Frame()
	if wb.notice != nil {
		t.Fatal("取消引用后不应再保留通知上下文")
	}
}

func TestCosWBNoticeQuotePersistsAndRendersInUserBubble(t *testing.T) {
	q := cosWBChatQuoteFromMention(cosMention{
		ID: "M10", Sender: "履约值班 Agent", Channel: "orders", CreatedAt: "2026-12-31T00:01:00Z",
		Text: "🤖 履约值班 Agent · 待办催办 · 2026-12-31\n• 单号 SO-10001",
	})
	msg := cosWorkChatMsg{RoleKey: "运营经理", Role: "user", Text: "先处理哪几件？", Quote: q, SentAt: 1}
	sm, ok := cosWBMsgToStored(msg)
	if !ok || sm.Quote == nil || sm.Quote.Sender != "履约值班 Agent" || sm.Quote.ID != "M10" {
		t.Fatalf("通知引用未落盘：ok=%v stored=%+v", ok, sm)
	}
	rt := cosWBStoredToRuntime([]cosWBStoredMsg{sm})
	if len(rt) != 1 || rt[0].Quote == nil || rt[0].Quote.Sender != "履约值班 Agent" {
		t.Fatalf("通知引用未恢复：%+v", rt)
	}
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "nqu-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	wb.chat[wi.role] = []cosWorkChatMsg{rt[0]}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Children(func() {
			a.cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, rt[0], wi.role, 0, "")
		})
	}, 900, 400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"通知 · 履约值班 Agent", "先处理哪几件？"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("用户气泡缺通知来源 %q\n%s", want, texts)
		}
	}
}

func TestCosWBSendCarriesNoticeQuoteInQuestion(t *testing.T) {
	bodies := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		select {
		case bodies <- body:
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"先处理 R5。\",\"model\":\"deepseek-flash\"}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "nqs-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	q := cosWBChatQuoteFromMention(cosMention{
		ID: "M11", Sender: "履约值班 Agent", Channel: "orders", CreatedAt: "2026-12-31T00:01:00Z",
		Text: "🤖 履约值班 Agent · 待办催办 · 2026-12-31\n• 单号 SO-10001 · R5 缺客户名",
	})
	q.RoleKey = roleKeyForChat(cosWBRoleKey(wi))
	wb.notice = q
	a := &App{}
	a.cosWBSend(panel, "先处理哪几件？")
	cosWBChatWait(t, "带通知引用的 SSE 完成", func() bool {
		return !wb.busy && len(wb.chat[roleKeyForChat(wi.role)]) >= 2
	})
	var body map[string]any
	select {
	case body = <-bodies:
	case <-time.After(2 * time.Second):
		t.Fatal("没有收到 /chat/stream 请求")
	}
	question, _ := body["question"].(string)
	for _, want := range []string{"【通知上下文】", "发送人：履约值班 Agent", "SO-10001", "【我的问题】", "先处理哪几件？"} {
		if !strings.Contains(question, want) {
			t.Fatalf("实际发送的 question 缺 %q：%s", want, question)
		}
	}
	msgs := wb.chat[roleKeyForChat(wi.role)]
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[0].Quote == nil || msgs[0].Quote.ID != "M11" {
		t.Fatalf("用户消息应记住通知来源：%+v", msgs)
	}
	if msgs[0].Text != "先处理哪几件？" {
		t.Fatalf("气泡仍只显示用户原话，got %q", msgs[0].Text)
	}
	if wb.notice != nil {
		t.Fatal("发送后待发通知上下文应清空")
	}
}
