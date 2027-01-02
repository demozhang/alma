package app

// Orca NativeChat 源码对齐测试（2026-12-31）：
// 工作状态/逐秒时钟、工具运行分类句、复制/置顶/时刻、用户消息操作、输入区真实上下文。

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosWBWorkStatusNativeChatSemantics(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	startedAt := now.Add(-3500 * time.Millisecond).UnixMilli()
	msg := cosWorkChatMsg{Role: "assistant", StartedAt: startedAt}
	wb := &cosWBState{busy: true, status: "正在读取当前页面上下文…"}
	if got, live := cosWBWorkStatus(wb, msg, now); got != "正在读取当前页面上下文…" || live {
		t.Fatalf("pendingLabel = %q live=%v，want 活动文案且不另起时钟", got, live)
	}
	// 没有真实活动时，按 Orca useNativeChatElapsedSeconds 显示整秒时钟。
	wb.status = ""
	if got, live := cosWBWorkStatus(wb, msg, now); got != "已工作 3 秒" || !live {
		t.Fatalf("活时钟 = %q live=%v，want 已工作 3 秒 且 live=true", got, live)
	}
	if got := cosWBNextSecondTick(startedAt, now); got != 500*time.Millisecond {
		t.Errorf("next tick = %v，want 500ms", got)
	}
	wb.busy = false
	if got, live := cosWBWorkStatus(wb, msg, now); got != "已工作 3 秒" || live {
		t.Fatalf("非忙碌不再申请逐秒重绘：%q live=%v", got, live)
	}
	msg.WorkedSeconds = 5
	if got, _ := cosWBWorkStatus(wb, msg, now); got != "工作了 5 秒" {
		t.Fatalf("完成文案 = %q，want 工作了 5 秒", got)
	}
	msg.Failed = true
	if got, _ := cosWBWorkStatus(wb, msg, now); got != "5 秒 后失败" {
		t.Fatalf("失败文案 = %q，want 5 秒 后失败", got)
	}
	// Orca formatNativeChatDuration：0 秒不硬抬成 1 秒；满小时另起单位。
	for _, tc := range []struct {
		sec  int
		want string
	}{
		{0, "0 秒"}, {59, "59 秒"}, {60, "1 分 0 秒"}, {3665, "1 小时 1 分 5 秒"},
	} {
		if got := cosWBDurationText(tc.sec); got != tc.want {
			t.Errorf("cosWBDurationText(%d) = %q，want %q", tc.sec, got, tc.want)
		}
	}
}

func TestCosWBToolRunSentenceNativeChat(t *testing.T) {
	cases := []struct {
		name string
		es   []cosWBToolEntry
		want string
	}{
		{"空", nil, ""},
		{"同类别合并", []cosWBToolEntry{{Tool: "query_work_inbox"}, {Tool: "query_shengbao_orders"}}, "已查询 2 项数据"},
		{"跨类别两段", []cosWBToolEntry{{Tool: "query_work_inbox"}, {Tool: "search_orders"}}, "已查询 1 项数据 和 已搜索 1 次"},
		{"三段顿号", []cosWBToolEntry{{Tool: "query_work_inbox"}, {Tool: "search_orders"}, {Tool: "exec_shell"}}, "已查询 1 项数据、已搜索 1 次、已运行 1 条命令"},
		{"写与计划", []cosWBToolEntry{{Tool: "propose_shengbao_rule_change"}, {Tool: "update_plan"}}, "已处理 1 项 和 已更新计划 1 次"},
		{"未知工具", []cosWBToolEntry{{Tool: "unknown_tool"}}, "已使用 1 个工具"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cosWBToolRunSentence(tc.es); got != tc.want {
				t.Fatalf("cosWBToolRunSentence = %q，want %q", got, tc.want)
			}
		})
	}
	// 只读查询不让「已更新计划」误报：运行句把 query_work_inbox 计为 read，图标类别保持既有映射。
	if got := cosWBToolRunCategory("query_work_inbox"); got != "read" {
		t.Errorf("query_work_inbox runcategory = %q，want read", got)
	}
	if got := cosWBToolCategory("query_work_inbox"); got != "todo" {
		t.Errorf("既有图标类别不应回归，got %q", got)
	}
	if got := cosWBToolProgressStatus("query_work_inbox"); got != "已核对：岗位待办" {
		t.Errorf("进行中状态应说人话，got %q", got)
	}
}

func TestCosWBMessageActionsOrcaNativeChat(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "nc-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	wb.scroll = &ui.ScrollState{MaxY: 2000, Y: 500}
	at := time.Now().Add(-2 * time.Minute)
	msgKey := wi.role + "#0"
	wb.msgY = map[string]float32{msgKey: 1000}
	msg := cosWorkChatMsg{
		RoleKey: wi.role, Role: "assistant", Text: "结论：还有两条待办。",
		StartedAt: at.UnixMilli(), WorkedSeconds: 3,
	}
	wb.chat[wi.role] = []cosWorkChatMsg{msg}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Children(func() {
			a.cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
		})
	}, 900, 500)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"复制消息", "将此消息滚动到顶部"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("助手操作行缺 %q\n%s", want, texts)
		}
	}
	if !strings.Contains(texts, cosWBChatTimeLabel(at, time.Now())) {
		t.Fatalf("助手操作行缺真实时刻\n%s", texts)
	}
	// 复制成功就地反馈，对应 Orca NativeChatCopyButton 的 Copied 状态。
	if err := tt.Click("复制消息"); err != nil {
		t.Fatalf("点击复制失败：%v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已复制") {
		t.Fatal("复制后应显示已复制")
	}
	// 「将此消息滚动到顶部」是真实滚动：目标 = 内容坐标减 13px 留白，并停止跟随末尾。
	if got := cosWBMessageTopTarget(1000, 2000); got != 987 {
		t.Fatalf("置顶目标 = %v，want 987", got)
	}
	if err := tt.Click("将此消息滚动到顶部"); err != nil {
		t.Fatalf("点击置顶失败：%v", err)
	}
	tt.Frame()
	if !wb.scroll.Scrolling() || wb.followEnd {
		t.Fatalf("置顶应启动滚动并停止跟随：scrolling=%v followEnd=%v", wb.scroll.Scrolling(), wb.followEnd)
	}
}

func TestCosWBUserMessageActionsAndTime(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "ncu-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	at := time.Now().Add(-30 * time.Second)
	msg := cosWorkChatMsg{RoleKey: wi.role, Role: "user", Text: "今天最急的几单？", SentAt: at.UnixMilli()}
	wb.chat[wi.role] = []cosWorkChatMsg{msg}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Children(func() {
			a.cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
		})
	}, 900, 400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "复制消息") || !strings.Contains(texts, cosWBChatTimeLabel(at, time.Now())) {
		t.Fatalf("用户消息下应有复制与真实发送时刻\n%s", texts)
	}
	// Orca USER_META_REVEAL：操作/时刻行 hover 才显现；悬停后按钮真实可点。
	bubble, ok := tt.Find("今天最急的几单？")
	if !ok {
		t.Fatalf("未找到用户消息气泡\n%s", texts)
	}
	tt.Move(bubble.X+bubble.W/2, bubble.Y+bubble.H/2)
	tt.Frame()
	if err := tt.Click("复制消息"); err != nil {
		t.Fatalf("悬停后应能点复制：%v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已复制") {
		t.Fatalf("用户消息复制成功就地显示已复制\n%s", strings.Join(tt.Texts(), "\n"))
	}
}

func TestCosWBComposerContextShowsRealTenantAndRole(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", tenantName: "盛包", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "nctx-", section: cosSecInbox}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(800).Children(func() {
			(&App{}).cosWBComposerContext(ctx, panel, themeLightForTest(), wb, "运营经理")
		})
	}, 800, 100)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "盛包") || !strings.Contains(texts, "运营经理") {
		t.Fatalf("输入区底部应显示真实租户与岗位\n%s", texts)
	}
}

func TestCosWBWorkingClockTicksEachSecond(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "nclk-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	wb.busy, wb.status = true, ""
	msg := cosWorkChatMsg{RoleKey: wi.role, Role: "assistant", StartedAt: time.Now().Add(-1500 * time.Millisecond).UnixMilli()}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Children(func() {
			(&App{}).cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
		})
	}, 900, 250)
	findClock := func() string {
		for _, s := range tt.Texts() {
			if strings.HasPrefix(s, "已工作 ") {
				return s
			}
		}
		return ""
	}
	tt.Frame()
	first := findClock()
	if first == "" {
		t.Fatalf("无活动文案时应显示逐秒时钟：\n%s", strings.Join(tt.Texts(), "\n"))
	}
	tt.Advance(2*time.Second + 100*time.Millisecond)
	tt.Frame()
	second := findClock()
	if second == "" || second == first {
		t.Fatalf("活时钟应随时间前进：first=%q second=%q", first, second)
	}
}

func TestCosWBFailedFlagPersistsWithPartialAnswer(t *testing.T) {
	m := cosWorkChatMsg{
		RoleKey: "运营经理", Role: "assistant", Text: "半截正文",
		StartedAt: 1, WorkedSeconds: 3, Failed: true,
	}
	sm, ok := cosWBMsgToStored(m)
	if !ok || !sm.Failed {
		t.Fatalf("失败终态应随半截正文落盘：ok=%v stored=%+v", ok, sm)
	}
	rt := cosWBStoredToRuntime([]cosWBStoredMsg{sm})
	if len(rt) != 1 || !rt[0].Failed {
		t.Fatalf("失败终态恢复后应保留：%+v", rt)
	}
}

func TestCosWBSendPartialStreamMarksFailedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"半截回答\"}\n\n")
		// 不发 done 直接结束：客户端保留半截正文，但整轮必须标失败。
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "ncfail-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	a.cosWBSend(panel, "问一个会中断的问题")
	cosWBChatWait(t, "半截流结束", func() bool {
		return !wb.busy && len(wb.chat[roleKeyForChat(wi.role)]) >= 2
	})
	msgs := wb.chat[roleKeyForChat(wi.role)]
	if len(msgs) != 2 || msgs[1].Text != "半截回答" || !msgs[1].Failed || msgs[1].WorkedSeconds <= 0 {
		t.Fatalf("半截流应保留正文并标失败：%+v", msgs)
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, fmt.Sprintf("%s 后失败", cosWBDurationText(msgs[1].WorkedSeconds))) {
		t.Fatalf("失败状态行应显示「X 后失败」\n%s", texts)
	}
}

// 用户气泡 hover-only 的操作行也要键盘可达：Tab 聚焦「复制消息」后 Enter 能复制；
// 新回退图标（luWBHistory）在悬停后可见且点击进入回退确认态。
func TestCosWBUserMessageMetaKeyboardFocusAndRewindIcon(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "nck-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	at := time.Now().Add(-30 * time.Second)
	msg := cosWorkChatMsg{RoleKey: wi.role, Role: "user", Text: "键盘可达吗？", SentAt: at.UnixMilli()}
	wb.chat[wi.role] = []cosWorkChatMsg{msg}
	a := &App{}
	render := func() *ui.Tester {
		tt := ui.NewTester(func(ctx *ui.Context) {
			ui.Column(ctx).Width(900).Children(func() {
				a.cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
			})
		}, 900, 400)
		tt.Frame()
		return tt
	}
	tt := render()
	focused := false
	for range 12 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused("复制消息") {
			focused = true
			break
		}
	}
	if !focused {
		t.Fatalf("Tab 应能聚焦用户气泡的「复制消息」按钮: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := tt.Clipboard(); got != msg.Text {
		t.Fatalf("键盘 Enter 应复制用户消息: got %q want %q", got, msg.Text)
	}

	// 新回退图标：悬停后找到并按标签点击，进入本地回退确认态（不删消息、不发请求）。
	tt2 := render()
	bubble, ok := tt2.Find(msg.Text)
	if !ok {
		t.Fatalf("未找到用户消息气泡: %v", tt2.Texts())
	}
	tt2.Move(bubble.X+bubble.W/2, bubble.Y+bubble.H/2)
	tt2.Frame()
	rw, ok := tt2.Find("回退到这条消息（仅本地对话；不回滚审批/委托/订单）")
	if !ok {
		t.Fatalf("悬停后应出现新回退图标按钮: %v", tt2.Texts())
	}
	tt2.ClickAt(rw.X+rw.W/2, rw.Y+rw.H/2)
	tt2.Frame()
	if !wb.rewindPending || wb.rewindAt != 0 {
		t.Fatalf("点回退应进入确认态且不直接删消息: pending=%v at=%d", wb.rewindPending, wb.rewindAt)
	}
	if len(wb.chat[wi.role]) != 1 {
		t.Fatalf("回退确认前不应删消息: %d", len(wb.chat[wi.role]))
	}
}

// 非最新助手回复的操作行 hover/focus 才显；键盘 Tab 聚焦后 Enter 能复制；
// 工具头不再画 chevron/整行底色，点击状态行可展开本轮真实工具明细。
func TestCosWBAssistantNonLatestControlsAndToolHeader(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "ncl-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	root := "运营经理"
	msg0 := cosWorkChatMsg{
		RoleKey: root, Role: "assistant", Text: "第一次回答", StartedAt: 1000, WorkedSeconds: 2,
		Tools: []cosAIToolTrace{{Tool: "query_work_inbox", ResultChars: 128}},
	}
	msg1 := cosWorkChatMsg{RoleKey: root, Role: "assistant", Text: "第二次回答", StartedAt: 2000, WorkedSeconds: 2}
	wb.chat[root] = []cosWorkChatMsg{msg0, msg1}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(600).Children(func() {
			a.cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg0, root, 0, "")
		})
	}, 900, 620)
	for range 4 {
		tt.Frame()
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"查看本轮明细", "已查询 1 项数据"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("工具/状态行缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "›") || strings.Contains(texts, "⌄") {
		t.Errorf("工具运行头不应再画右端箭头字符\n%s", texts)
	}
	if strings.Contains(texts, "128 字符") {
		t.Errorf("未展开时不应显示工具成员明细\n%s", texts)
	}
	if err := tt.Click("查看本轮明细"); err != nil {
		t.Fatalf("点状态行展开工具明细失败: %v", err)
	}
	for range 3 {
		tt.Frame()
	}
	if !wb.toolOpen[root+"#0"] {
		t.Fatal("点状态行应展开本轮工具明细")
	}
	expanded := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(expanded, "查岗位待办") || !strings.Contains(expanded, "128 字符") {
		t.Fatalf("展开后应显示真实工具成员与字符数\n%s", expanded)
	}

	// 源码守卫：工具运行头去 chevron、去整行底色（hover 只提文字色）。
	raw, err := os.ReadFile("cos_workbench_chat_cards.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	i := strings.Index(src, "func (a *App) cosWBToolTraceBlock")
	if i < 0 {
		t.Fatal("找不到 cosWBToolTraceBlock")
	}
	j := strings.Index(src[i:], "if row.Clicked()")
	if j < 0 {
		t.Fatal("找不到工具头 row.Clicked 段")
	}
	// 工具运行头（row 到点击处理之前）不应再有 chevron 或整行 hover 底色；
	// 展开后的成员行仍保留自己的详情箭头。
	headBody := src[i : i+j]
	for _, bad := range []string{"›", "⌄", "row.Background("} {
		if strings.Contains(headBody, bad) {
			t.Errorf("cosWBToolTraceBlock 工具头不应再含旧样式 %q", bad)
		}
	}

	// 非最新回复操作行：Tab 聚焦到复制按钮后 Enter 能复制（FocusWithin 让操作行显形并可操作）。
	tt2 := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(600).Children(func() {
			a.cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg0, root, 0, "")
		})
	}, 900, 620)
	tt2.Frame()
	focused := false
	for range 12 {
		tt2.Key(0, ui.KeyTab)
		tt2.Frame()
		if tt2.Focused("复制消息") {
			focused = true
			break
		}
	}
	if !focused {
		t.Fatalf("Tab 应能聚焦非最新回复的「复制消息」按钮: %v", tt2.Texts())
	}
	tt2.Key(0, ui.KeyEnter)
	tt2.Frame()
	if got := tt2.Clipboard(); got != msg0.Text {
		t.Fatalf("键盘 Enter 应复制非最新回复: got %q want %q", got, msg0.Text)
	}
}
