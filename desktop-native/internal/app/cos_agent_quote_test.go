package app

// COS 助手「引用聊天内容到输入框」守卫（创始人 2026-12-30 确认「好的」）。
// 本文件钉死：
//  1. 纯函数：摘要截断（空白压单行、按字素截、中文不截半字）；引用列表
//     去重/快照更新/最多 3 条替换最旧/移除；发送成功只清本次消费的引用；
//     引用块『引用你：』/『引用 COS 助手：』+ 原文截断标记 + 空输入自动
//     「请解释/处理以上引用内容。」；
//  2. 渲染级：每条消息（用户/助手）都有「引用」「复制」按钮；点「引用」
//     → 输入框上方引用卡出现（谁说的 · 分区名 + 摘要）；同一条去重给中文
//     提示；点 ✕ 移除；「复制」写剪贴板全文；
//  3. 发送级：有引用时空输入可发送、帧体包含引用块、发送成功引用清空、
//     发送失败引用保留可重发；无引用时空输入仍不发（不回归）。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosAskQuoteTestState 重置包级单例（测试隔离；t.Cleanup 还原）。与
// cosAskModelTestState 同款，但带上 quotes 映射。
func cosAskQuoteTestState(t *testing.T) *cosAskState {
	t.Helper()
	st := &cosAskState{thr: map[string]string{}, pages: map[string]*cosAskPage{}, atts: map[string][]string{}, rebuilt: map[string]bool{},
		modelSel: map[string]string{}, modelOrig: map[string]string{}, modelSeq: map[string]int{},
		quotes: map[string][]cosAskQuote{}}
	cosAskSt = st
	t.Cleanup(func() { cosAskSt = nil })
	return st
}

func cosAskQ(id, role, text string) cosAskQuote {
	return cosAskQuote{ID: id, Role: role, Text: text}
}

// TestCosAskQuoteExcerpt 摘要：换行/多空格压成单空格；超过上限按字素截断加 …；
// 中文不截半字（clipChars 按字素截）。
func TestCosAskQuoteExcerpt(t *testing.T) {
	cases := []struct {
		name string
		text string
		max  int
		want string
	}{
		{"短文本原样", "今天订单多少", 160, "今天订单多少"},
		{"换行多空格压成单空格", "第一行\n第二行   第三行", 160, "第一行 第二行 第三行"},
		{"长文本截断加省略号", strings.Repeat("订单", 100), 10, "订单订单订单订单订单…"},
		{"全空白成空串", "  \n\t ", 160, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosAskQuoteExcerpt(tc.text, tc.max)
			if got != tc.want {
				t.Fatalf("cosAskQuoteExcerpt(%q, %d) = %q, want %q", tc.text, tc.max, got, tc.want)
			}
		})
	}
	// 截断结果按字素不超过 max + 省略号；中文不出现半字（不会以「订」的半个字节结束）。
	if got := cosAskQuoteExcerpt(strings.Repeat("你好", 100), 30); len([]rune(got)) != 31 {
		t.Fatalf("截断长度错：%q（%d 个字符）", got, len([]rune(got)))
	}
}

// TestCosAskQuoteAdd 引用列表纯函数：加入/去重/快照更新/上限替换最旧/空 id。
func TestCosAskQuoteAdd(t *testing.T) {
	// 正常加入：无提示，顺序保留。
	list, note := cosAskQuoteAdd(nil, cosAskQ("m1", "user", "问题一"))
	if note != "" || len(list) != 1 || list[0].ID != "m1" {
		t.Fatalf("首次加入错：%v %q", list, note)
	}
	// 同一条同文本：去重，中文提示。
	list2, note := cosAskQuoteAdd(list, cosAskQ("m1", "user", "问题一"))
	if note != "这条消息已在引用中" || len(list2) != 1 {
		t.Fatalf("去重错：%v %q", list2, note)
	}
	// 同一条文本变了（流式到齐后重引）：快照更新，中文提示。
	list3, note := cosAskQuoteAdd(list, cosAskQ("m1", "user", "问题一（补充）"))
	if note != "已更新这条引用" || len(list3) != 1 || list3[0].Text != "问题一（补充）" {
		t.Fatalf("快照更新错：%v %q", list3, note)
	}
	// 加到上限后再加：替换最旧一条，中文提示说清替换。
	var full []cosAskQuote
	for _, id := range []string{"a", "b", "c"} {
		full, note = cosAskQuoteAdd(full, cosAskQ(id, "user", id))
		if note != "" {
			t.Fatalf("未到上限不该有提示：%q", note)
		}
	}
	next, note := cosAskQuoteAdd(full, cosAskQ("d", "user", "d"))
	if note != "引用最多 3 条，已替换最早的一条" {
		t.Fatalf("超上限提示错：%q", note)
	}
	if len(next) != 3 || next[0].ID != "b" || next[2].ID != "d" {
		t.Fatalf("替换最旧错：%v", next)
	}
	// 空 id 无资格：原样返回。
	if got, note := cosAskQuoteAdd(next, cosAskQ("", "user", "x")); len(got) != 3 || note != "" {
		t.Fatalf("空 id 不应加入：%v %q", got, note)
	}
}

// TestCosAskQuoteRemoveHasDrop 移除/查找/按消费清单清除。
func TestCosAskQuoteRemoveHasDrop(t *testing.T) {
	list := []cosAskQuote{cosAskQ("a", "user", "1"), cosAskQ("b", "assistant", "2"), cosAskQ("c", "user", "3")}
	if !cosAskQuoteHas(list, "b") || cosAskQuoteHas(list, "z") {
		t.Fatal("cosAskQuoteHas 判断错")
	}
	got := cosAskQuoteRemove(list, "b")
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "c" {
		t.Fatalf("移除错：%v", got)
	}
	if cosAskQuoteRemove(list, "z"); len(got) != 2 {
		t.Fatal("移除不存在的 id 不应改变长度")
	}
	// drop：只清消费的 id；发送完成前新加的保留。
	kept := cosAskQuoteDrop(list, []cosAskQuote{cosAskQ("a", "user", "1"), cosAskQ("b", "assistant", "2")})
	if len(kept) != 1 || kept[0].ID != "c" {
		t.Fatalf("按消费清单清除错：%v", kept)
	}
	if cosAskQuoteDrop(nil, list) != nil || cosAskQuoteDrop(list, nil) == nil {
		t.Fatal("空列表/空消费清单应原样")
	}
}

// TestCosAskQuotePrompt 发送文本组装：引用块在前、标签正确、原文进块、
// 空输入自动处理提示、无引用原样返回、超长原文截断留中文标记。
func TestCosAskQuotePrompt(t *testing.T) {
	quotes := []cosAskQuote{
		cosAskQ("u1", "user", "今天的订单有多少？"),
		cosAskQ("a1", "assistant", "今天新单 42 单。"),
	}
	got := cosAskQuotePrompt(quotes, "再确认下金额")
	for _, want := range []string{
		"『引用你：\n今天的订单有多少？\n』",
		"『引用 COS 助手：\n今天新单 42 单。\n』",
		"再确认下金额",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("发送文本缺 %q：\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, "再确认下金额") {
		t.Fatalf("用户输入应在引用块之后：\n%s", got)
	}
	// 空输入：自动带处理提示。
	empty := cosAskQuotePrompt(quotes, "")
	if !strings.Contains(empty, "『引用你：") || !strings.HasSuffix(empty, "请解释/处理以上引用内容。") {
		t.Fatalf("空输入应自动带处理提示：\n%s", empty)
	}
	// 无引用：原样返回（空也空）。
	if got := cosAskQuotePrompt(nil, "hi"); got != "hi" {
		t.Fatalf("无引用应原样：%q", got)
	}
	if got := cosAskQuotePrompt(nil, ""); got != "" {
		t.Fatalf("无引用空输入应为空：%q", got)
	}
	// 超长原文：截断 + 中文标记。
	long := cosAskQ("u2", "user", strings.Repeat("长", cosAskQuoteSendMax+10))
	trunc := cosAskQuotePrompt([]cosAskQuote{long}, "")
	if !strings.Contains(trunc, "……（原文过长，已截断）") {
		t.Fatalf("超长原文应截断留标记：\n%s", trunc)
	}
	if strings.Contains(trunc, strings.Repeat("长", cosAskQuoteSendMax+10)) {
		t.Fatal("超长原文不应全文进消息")
	}
}

// quoteSendSrv 收 generate_response 帧的 websocket 服务（同 send_no_dup_test.go
// 的 sendServer 路数）：连接保持开着让 Send 成功。
type quoteSendSrv struct {
	frames atomic.Int32
	mu     sync.Mutex
	conn   *websocket.Conn
}

func (s *quoteSendSrv) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.conn = c
	s.mu.Unlock()
	for {
		_, data, err := c.Read(context.Background())
		if err != nil {
			return
		}
		if strings.Contains(string(data), `"generate_response"`) {
			s.frames.Add(1)
		}
	}
}

// quoteSendSetup 起 websocket 服务并连好 App 的 socket（同 sendNoDupSetup）。
// Gb1OnSend 捕获帧体供断言。
func quoteSendSetup(t *testing.T) (*App, *quoteSendSrv, func() map[string]any) {
	t.Helper()
	srv := &quoteSendSrv{}
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	a := New()
	var mu sync.Mutex
	a.post = func(f func()) { mu.Lock(); defer mu.Unlock(); f() }
	sock := &api.Socket{URL: "ws" + strings.TrimPrefix(hs.URL, "http")}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go sock.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for sock.Session() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("socket 没连上")
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.socket = sock
	a.client = api.NewClient("http://127.0.0.1:1") // cosAskSend 只查 nil，不发 HTTP
	var got atomic.Value
	api.Gb1OnSend = func(_ *api.Socket, typ string, data any) {
		if typ == "generate_response" {
			got.Store(data)
		}
	}
	t.Cleanup(func() { api.Gb1OnSend = nil })
	return a, srv, func() map[string]any {
		if v := got.Load(); v != nil {
			return v.(map[string]any)
		}
		return nil
	}
}

// TestCosAskSubmitQuoteEmptyInput 有引用时空输入可发送：帧体带引用块与自动处理
// 提示；发送成功引用清空；乐观气泡含注入后的完整文本。
func TestCosAskSubmitQuoteEmptyInput(t *testing.T) {
	a, srv, last := quoteSendSetup(t)
	st := cosAskQuoteTestState(t)
	st.section = "今日运营"
	st.thr["今日运营"] = "t1"
	st.quotes["今日运营"] = []cosAskQuote{
		cosAskQ("u1", "user", "今天的订单有多少？"),
		cosAskQ("a1", "assistant", "今天新单 42 单。"),
	}
	s := &cosPanel{}
	if !a.cosAskSubmit(s, "") {
		t.Fatal("有引用时空输入应允许发送")
	}
	if !strings.Contains(st.pending, "『引用你：\n今天的订单有多少？\n』") ||
		!strings.Contains(st.pending, "『引用 COS 助手：\n今天新单 42 单。\n』") ||
		!strings.HasSuffix(st.pending, "请解释/处理以上引用内容。") {
		t.Fatalf("乐观气泡应含引用块与处理提示：\n%s", st.pending)
	}
	cosAskWaitFor(t, 3*time.Second, func() bool { return srv.frames.Load() == 1 })
	if p := last(); p == nil {
		t.Fatal("没抓到 generate_response 帧")
	}
	um, _ := last()["userMessage"].(map[string]any)
	parts, _ := um["parts"].([]api.Part)
	if len(parts) == 0 {
		t.Fatal("帧体没有 parts")
	}
	pt0 := parts[0].Text
	if !strings.Contains(pt0, "『引用你：") ||
		!strings.HasSuffix(pt0, "请解释/处理以上引用内容。") {
		t.Fatalf("帧体应含引用块+处理提示：%v", pt0)
	}
	cosAskWaitFor(t, 3*time.Second, func() bool { return len(st.quotes["今日运营"]) == 0 })
	if len(st.quotes["今日运营"]) != 0 || st.quoteNote != "" {
		t.Fatalf("发送成功后引用应清空：%v note=%q", st.quotes["今日运营"], st.quoteNote)
	}
}

// TestCosAskSubmitQuoteWithText 有引用+有输入：引用块在前、用户输入在后，
// 帧体完整不丢用户文字。
func TestCosAskSubmitQuoteWithText(t *testing.T) {
	a, srv, last := quoteSendSetup(t)
	st := cosAskQuoteTestState(t)
	st.section = "今日运营"
	st.thr["今日运营"] = "t1"
	st.quotes["今日运营"] = []cosAskQuote{cosAskQ("u1", "user", "今天的订单有多少？")}
	s := &cosPanel{}
	if !a.cosAskSubmit(s, "再确认下金额") {
		t.Fatal("有引用有输入应发送")
	}
	if !strings.Contains(st.pending, "『引用你：\n今天的订单有多少？\n』") ||
		!strings.HasSuffix(st.pending, "再确认下金额") {
		t.Fatalf("乐观气泡应引用块在前、用户文字在后：\n%s", st.pending)
	}
	cosAskWaitFor(t, 3*time.Second, func() bool { return srv.frames.Load() == 1 })
	um, _ := last()["userMessage"].(map[string]any)
	parts, _ := um["parts"].([]api.Part)
	if len(parts) == 0 {
		t.Fatal("帧体没有 parts")
	}
	pt0 := parts[0].Text
	if !strings.Contains(pt0, "今天的订单有多少？") ||
		!strings.HasSuffix(pt0, "再确认下金额") {
		t.Fatalf("帧体丢文字：%v", pt0)
	}
}

// TestCosAskSubmitQuoteFailureKeeps 发送失败（socket 没连）：中文报错、引用保留
// 可原样重发、乐观气泡保留注入文本（first=false 不清 pending）。
func TestCosAskSubmitQuoteFailureKeeps(t *testing.T) {
	a := New()
	st := cosAskQuoteTestState(t)
	st.section = "今日运营"
	st.thr["今日运营"] = "t1"
	st.quotes["今日运营"] = []cosAskQuote{cosAskQ("u1", "user", "今天的订单有多少？")}
	a.socket = &api.Socket{} // 没连：Send 报 ErrNotConnected
	a.client = api.NewClient("http://127.0.0.1:1")
	s := &cosPanel{}
	if !a.cosAskSubmit(s, "") {
		t.Fatal("有引用时空输入应发送")
	}
	cosAskWaitFor(t, 3*time.Second, func() bool { return st.err != "" })
	if !strings.HasPrefix(st.err, "发送失败：") {
		t.Fatalf("失败应中文前缀报错：%q", st.err)
	}
	if len(st.quotes["今日运营"]) != 1 {
		t.Fatalf("发送失败应保留引用可重发：%v", st.quotes["今日运营"])
	}
	if !strings.Contains(st.pending, "请解释/处理以上引用内容。") {
		t.Fatalf("失败后乐观气泡应保留注入文本：%q", st.pending)
	}
}

// TestCosAskSubmitNoQuoteEmptyStillBlocked 无引用时空输入仍不发（不回归）。
func TestCosAskSubmitNoQuoteEmptyStillBlocked(t *testing.T) {
	a := New()
	st := cosAskQuoteTestState(t)
	st.section = "今日运营"
	st.thr["今日运营"] = "t1"
	a.socket = &api.Socket{}
	a.client = api.NewClient("http://127.0.0.1:1")
	s := &cosPanel{}
	if a.cosAskSubmit(s, "") {
		t.Fatal("无引用空输入不应发送")
	}
}

// TestCosAskQuoteDrawerButtonsAndCards 渲染级：两条消息（用户/助手）都有
// 「引用」「复制」按钮；点引用→引用卡出现（谁说的 · 分区名 + 摘要）；同一条
// 去重给中文提示；「复制」写剪贴板全文；点 ✕ 移除对应引用卡。
func TestCosAskQuoteDrawerButtonsAndCards(t *testing.T) {
	a := New()
	st := cosAskQuoteTestState(t)
	st.open = true
	st.section = "今日运营"
	st.thr["今日运营"] = "t1"
	total := 2
	st.pages["今日运营"] = &cosAskPage{total: &total, msgs: []api.Message{
		msgWithText("u1", "user", "今天的订单有多少？"),
		msgWithText("a1", "assistant", "今天新单 42 单，金额 ¥1,234.00，存量 98 单。"),
	}}
	s := &cosPanel{}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().FillHeight().Background(p.Background).Children(func() {
			a.cosAskDrawerView(c, s, p)
		})
	}, 900, 1200)
	frames := func() {
		for range 6 {
			tt.Frame()
			tt.Advance(16 * time.Millisecond)
		}
	}
	frames()
	// 两条消息都有「引用」「复制」按钮。
	if rects := tt.FindAll("引用"); len(rects) != 2 {
		t.Fatalf("两条消息都该有引用按钮：%d", len(rects))
	}
	if rects := tt.FindAll("复制"); len(rects) != 2 {
		t.Fatalf("两条消息都该有复制按钮：%d", len(rects))
	}
	// 点第一条的「引用」→ 引用卡出现（谁说的 + 摘要）。
	if err := tt.Click("引用"); err != nil {
		t.Fatal(err)
	}
	frames()
	if len(st.quotes["今日运营"]) != 1 || st.quotes["今日运营"][0].ID != "u1" {
		t.Fatalf("点引用后应入列表：%v", st.quotes["今日运营"])
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "你 · 今日运营") || !strings.Contains(texts, "今天的订单有多少？") {
		t.Fatalf("引用卡缺「谁说的 · 分区名」或摘要：\n%s", texts)
	}
	// 同一条去重：列表不变 + 中文提示。
	if err := tt.Click("引用"); err != nil {
		t.Fatal(err)
	}
	frames()
	if len(st.quotes["今日运营"]) != 1 {
		t.Fatalf("同一条去重后列表应不变：%v", st.quotes["今日运营"])
	}
	if !tt.HasText("这条消息已在引用中") {
		t.Fatalf("去重应给中文提示：\n%s", strings.Join(tt.Texts(), "\n"))
	}
	// 引用第二条（第二个「引用」按钮）→ 两条卡，助手卡标签正确。
	rects := tt.FindAll("引用")
	if len(rects) != 2 {
		t.Fatalf("引用按钮数错：%d", len(rects))
	}
	tt.ClickAt(rects[1].X+rects[1].W/2, rects[1].Y+rects[1].H/2)
	frames()
	if len(st.quotes["今日运营"]) != 2 || st.quotes["今日运营"][1].ID != "a1" {
		t.Fatalf("第二条引用应入列表：%v", st.quotes["今日运营"])
	}
	if !tt.HasText("COS 助手 · 今日运营") {
		t.Fatalf("助手引用卡缺标签：\n%s", strings.Join(tt.Texts(), "\n"))
	}
	// 「复制」写剪贴板全文。
	if err := tt.Click("复制"); err != nil {
		t.Fatal(err)
	}
	frames()
	if got := tt.Clipboard(); got != "今天的订单有多少？" {
		t.Fatalf("剪贴板应为第一条消息全文：%q", got)
	}
	// 点第一条卡的 ✕ → 只剩助手那条引用。
	if err := tt.Click("移除引用"); err != nil {
		t.Fatal(err)
	}
	frames()
	if len(st.quotes["今日运营"]) != 1 || st.quotes["今日运营"][0].ID != "a1" {
		t.Fatalf("移除后应只剩助手引用：%v", st.quotes["今日运营"])
	}
	if tt.HasText("你 · 今日运营") {
		t.Fatalf("移除后用户引用卡应消失：\n%s", strings.Join(tt.Texts(), "\n"))
	}
}

// TestCosAskQuoteCloseClears 关抽屉清空该分区引用（跨开关不存活）。
func TestCosAskQuoteCloseClears(t *testing.T) {
	a := New()
	st := cosAskQuoteTestState(t)
	st.section = "今日运营"
	st.quotes["今日运营"] = []cosAskQuote{cosAskQ("u1", "user", "x")}
	st.quoteNote = "这条消息已在引用中"
	a.cosAskClose()
	if len(st.quotes["今日运营"]) != 0 || st.quoteNote != "" {
		t.Fatalf("关抽屉应清空引用与提示：%v %q", st.quotes["今日运营"], st.quoteNote)
	}
}
