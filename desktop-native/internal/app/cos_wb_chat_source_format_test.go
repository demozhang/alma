package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// Orca 源码 native-chat-appearance-settings.ts / native-chat-appearance.css /
// native-chat-markdown.css 的排版口径。
func TestCosWBChatMarkdownSourceTypography(t *testing.T) {
	p := themeLightForTest()
	a := &App{md: markdown.Options{Theme: markdown.DefaultTheme(p.UI())}}
	wb := &cosWBState{}
	opt := a.cosWBMarkdownOptions(wb)
	th := opt.Theme
	if th == nil {
		t.Fatal("会话 markdown Theme 为空")
	}
	fs := float32(13)
	if th.FontSize != fs {
		t.Fatalf("FontSize = %v，want 13", th.FontSize)
	}
	if math.Abs(float64(th.LineHeight-20.0/13.0)) > 1e-4 {
		t.Fatalf("LineHeight = %v，want 20/13（Orca 默认 13px→20px）", th.LineHeight)
	}
	if th.CodeSize != 0.9 || th.CodeLineHeight != 1.625 {
		t.Fatalf("代码排版 = %v/%v，want 0.9/1.625", th.CodeSize, th.CodeLineHeight)
	}
	if math.Abs(float64(th.TableFontSize-0.9285714)) > 1e-5 {
		t.Fatalf("TableFontSize = %v，want 0.9285714", th.TableFontSize)
	}
	if th.Headings[0].Size != 1.2857142857 || th.Headings[1].Size != 1.1428571429 || th.Headings[2].Size != 1.0714285714 {
		t.Fatalf("标题字号 = %v/%v/%v", th.Headings[0].Size, th.Headings[1].Size, th.Headings[2].Size)
	}
	if math.Abs(float64(th.Headings[0].Top-20.0/13.0)) > 1e-3 || math.Abs(float64(th.Headings[0].Bottom-10.0/13.0)) > 1e-3 {
		t.Fatalf("标题间距 = %v/%v，want 20/13、10/13", th.Headings[0].Top, th.Headings[0].Bottom)
	}
	if th.StrongWeight != 700 {
		t.Fatalf("助手回复 strong = %d，want 700", th.StrongWeight)
	}
	// Orca comment-markdown document / native-chat-markdown.css 的块间距与造型：
	// p my-2（8px）、table/code my-3（12px）、列表 space-y-1（4px）、
	// blockquote border-s-2 ps-3、表格 px-2 py-1.5、行内代码圆角 4 + padding 1px 4px。
	closeTo := func(name string, got, want float32) {
		t.Helper()
		if math.Abs(float64(got-want)) > 1e-3 {
			t.Fatalf("%s = %v，want %v", name, got, want)
		}
	}
	closeTo("BlockSpacing", th.BlockSpacing, 8.0/13.0)
	closeTo("FigureSpacing", th.FigureSpacing, 12.0/13.0)
	closeTo("ItemSpacing", th.ItemSpacing, 4.0/13.0)
	closeTo("ListItemPadding", th.ListItemPadding, 2.0/13.0)
	if th.QuoteBarWidth != 2 {
		t.Fatalf("QuoteBarWidth = %v，want 2（border-s-2）", th.QuoteBarWidth)
	}
	closeTo("QuotePadding", th.QuotePadding, 12.0/13.0)
	closeTo("TableCellPadding.X", th.TableCellPadding[0], 8.0/13.0)
	closeTo("TableCellPadding.Y", th.TableCellPadding[1], 6.0/13.0)
	if !th.TableFill || th.TableFit || th.TableNoFrame {
		t.Fatalf("表格应 min-w-full 铺满列宽并保留圆角边框：fill=%v fit=%v noFrame=%v",
			th.TableFill, th.TableFit, th.TableNoFrame)
	}
	if th.TableBorder.A == 0 || th.TableHeader.A == 0 || th.QuoteBar.A == 0 {
		t.Fatalf("表格/引用线颜色未设置：border=%+v header=%+v quoteBar=%+v",
			th.TableBorder, th.TableHeader, th.QuoteBar)
	}
	if th.CodeRadius != 4 {
		t.Fatalf("行内代码圆角 = %v，want 4", th.CodeRadius)
	}
	codeSize := float32(13) * 0.9
	closeTo("CodePadding.X", th.CodePadding[0], 4.0/codeSize)
	closeTo("CodePadding.Y", th.CodePadding[1], 1.0/codeSize)
	if th.CodeBackground.A == 0 {
		t.Fatal("行内代码底色未设置（Orca inline-code-fill 6%）")
	}
	if user := a.cosWBMarkdownOptionsFor(wb, false).Theme; user == nil || user.StrongWeight != 600 {
		t.Fatalf("用户气泡 strong 应为 600，got %+v", user)
	}
	wb.chatFontSize = 14
	th14 := a.cosWBMarkdownOptions(wb).Theme
	if math.Abs(float64(th14.LineHeight-22.0/14.0)) > 1e-4 {
		t.Fatalf("14px LineHeight = %v，want 22/14", th14.LineHeight)
	}
}

func TestCosWBChatTimeLabels(t *testing.T) {
	now := time.Date(2026, 12, 30, 22, 5, 0, 0, time.Local)
	cases := []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 12, 30, 21, 45, 0, 0, time.Local), "21:45"},
		{time.Date(2026, 12, 29, 20, 10, 0, 0, time.Local), "昨天 20:10"},
		{time.Date(2026, 12, 28, 20, 10, 0, 0, time.Local), "12月28日 20:10"},
		{time.Date(2025, 12, 28, 20, 10, 0, 0, time.Local), "2025年12月28日 20:10"},
	}
	for _, tc := range cases {
		if got := cosWBChatTimeLabel(tc.at, now); got != tc.want {
			t.Errorf("time label = %q，want %q", got, tc.want)
		}
	}
	if got := cosWBChatTimeFull(cases[0].at); got != "2026年12月30日 21:45:00" {
		t.Errorf("full time = %q", got)
	}
}

// 用户气泡内容也走 Markdown（Orca NativeChatUserMessageBody），不是纯文本。
func TestCosWBUserBubbleRendersMarkdown(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "ubmd-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	msg := cosWorkChatMsg{RoleKey: wi.role, Role: "user", Text: "请查 **加粗订单** 和 `R10`"}
	wb.chat[wi.role] = []cosWorkChatMsg{msg}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(736).Children(func() {
			(&App{}).cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
		})
	}, 736, 300)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "**加粗订单**") || strings.Contains(texts, "`R10`") {
		t.Fatalf("用户气泡仍是原始 Markdown：%s", texts)
	}
	if !tt.HasText("加粗订单") || !tt.HasText("R10") {
		t.Fatalf("用户气泡 Markdown 渲染缺失：%s", texts)
	}
}

// Orca NativeChatUserBubble：max-w-[80%] 且按内容收缩（不是固定 560px）。
func TestCosWBUserBubbleMaxWidthFollows80Percent(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "ubw-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	long := strings.Repeat("长", 120)
	for _, tc := range []struct {
		name       string
		text       string
		minW, maxW float32
	}{
		{"long", long, 600, 720}, // 900*80% - 左右 padding 28 = 692
		{"short", "短消息", 20, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := cosWorkChatMsg{RoleKey: wi.role, Role: "user", Text: tc.text}
			wb.chat[wi.role] = []cosWorkChatMsg{msg}
			tt := ui.NewTester(func(ctx *ui.Context) {
				ui.Column(ctx).Width(900).Children(func() {
					(&App{}).cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
				})
			}, 900, 300)
			tt.Frame()
			r, ok := tt.Find(tc.text)
			if !ok {
				t.Fatalf("未找到用户消息文本 %q", tc.text)
			}
			if r.W < tc.minW || r.W > tc.maxW {
				t.Fatalf("气泡文本宽 = %.1f，want %.0f..%.0f（900px 栏 80%% 内）", r.W, tc.minW, tc.maxW)
			}
		})
	}
}

// Orca NativeChatWorkingStatus 在转录列里左对齐（不是居中）；正文也从同一边开始。
func TestCosWBStatusLineLeftAligned(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "stleft-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	msg := cosWorkChatMsg{RoleKey: wi.role, Role: "assistant", Text: "回答正文", StartedAt: 1, WorkedSeconds: 3}
	wb.chat[wi.role] = []cosWorkChatMsg{msg}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Children(func() {
			(&App{}).cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
		})
	}, 900, 300)
	tt.Frame()
	status, ok := tt.Find("工作了 3 秒")
	if !ok {
		t.Fatal("缺工作状态行")
	}
	body, ok := tt.Find("回答正文")
	if !ok {
		t.Fatal("缺助手正文")
	}
	if status.X > body.X+80 {
		t.Fatalf("状态行被居中：status.X=%.1f body.X=%.1f", status.X, body.X)
	}
}

// 工具行目标摘要：只从真实参数取人话，不把原始 JSON 甩到第一层。
func TestCosWBToolTargetSummary(t *testing.T) {
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"limit": float64(10), "role_label": "数据运维"}, "数据运维"},
		{map[string]any{"limit": float64(10), "view": "overdue"}, "超期"},
		{map[string]any{"days": float64(7)}, "最近 7 天"},
		{map[string]any{"q": "10720"}, "“10720”"},
		{map[string]any{"order_id": "SO-1"}, "单号 SO-1"},
		{map[string]any{"limit": float64(5)}, ""},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := cosWBToolTarget(tc.args); got != tc.want {
			t.Errorf("cosWBToolTarget(%v) = %q，want %q", tc.args, got, tc.want)
		}
	}
}

// 右栏待办行：把后端长模板压成「单号/对象」+「规则名 · 客户」，与 Orca ActivityInboxRow 同层级。
func TestCosWIRowDisplay(t *testing.T) {
	cases := []struct {
		name          string
		it            cosWorkInboxItem
		wantPrimary   string
		wantSecondary string
	}{
		{
			"委托长模板",
			cosWorkInboxItem{
				Kind: "delegation", RuleID: "R3", Customer: "三十六味", ObjectID: "8116",
				Title: "核查 2222778807334045-01 的 R3「自仓在途积压（未拣配超期）」，给出处理建议",
			},
			"2222778807334045-01",
			"R3 自仓在途积压（未拣配超期） · 三十六味",
		},
		{
			"流程步骤",
			cosWorkInboxItem{
				Kind: "flow", RuleID: "R10", Customer: "石器时代", ObjectID: "10720",
				Title: "第2件待确认：SO-10001",
			},
			"SO-10001",
			"第2件待确认 · R10 · 石器时代",
		},
		{
			"确认卡保留标题",
			cosWorkInboxItem{
				Kind: "card", RuleID: "R10", Customer: "石器时代", ObjectID: "10720",
				Title: "10720 申请改期到 12-31",
			},
			"10720 申请改期到 12-31",
			"R10 · 石器时代",
		},
		{"空数据兜底", cosWorkInboxItem{ID: "delegation:X"}, "delegation:X", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotPrimary, gotSecondary := cosWIRowDisplay(tc.it)
			if gotPrimary != tc.wantPrimary || gotSecondary != tc.wantSecondary {
				t.Fatalf("display = %q / %q，want %q / %q",
					gotPrimary, gotSecondary, tc.wantPrimary, tc.wantSecondary)
			}
		})
	}
}

// 工具第二层详情带真实返回内容：第一层/参数层不提前泄露，点单条工具行后先看人话版
// 「查询条件 / 查询结果」（不铺 JSON），原始 JSON 只在「查看原始数据」折叠里。
func TestCosWBToolDetailShowsResult(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "toolres-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	result := `{"items":[{"order_no":"SO-10001","title":"协议待办"}],"total":1}`
	msg := cosWorkChatMsg{
		RoleKey: wi.role, Role: "assistant", Text: "结论：有一条待办。",
		StartedAt: time.Now().UnixMilli(), WorkedSeconds: 2,
		Tools:     []cosAIToolTrace{{Tool: "query_work_inbox", ResultChars: 77, Result: result}},
		ToolCalls: []cosWBToolCall{{Tool: "query_work_inbox", Args: map[string]any{"role_label": "运营经理", "limit": 5}, Chars: 77, Result: result}},
	}
	wb.chat[wi.role] = []cosWorkChatMsg{msg}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Children(func() {
			(&App{}).cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
		})
	}, 900, 700)
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "SO-10001") {
		t.Fatal("折叠态不应提前显示工具返回内容")
	}
	if err := tt.Click("已查询 1 项数据"); err != nil {
		t.Fatalf("展开工具 run 失败: %v", err)
	}
	tt.Frame()
	first := strings.Join(tt.Texts(), "\n")
	if strings.Contains(first, "返回内容") || strings.Contains(first, "SO-10001") || strings.Contains(first, "query_work_inbox") {
		t.Fatalf("第一层不应暴露返回内容/原始工具名：\n%s", first)
	}
	if err := tt.Click("查岗位待办"); err != nil {
		t.Fatalf("展开单条工具失败: %v", err)
	}
	tt.Frame()
	detail := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"查询条件", "岗位", "运营经理", "最多返回", "5 条",
		"查询结果", "查到", "1 条", "明细", "SO-10001", "协议待办",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("工具详情缺 %q\n%s", want, detail)
		}
	}
	// 人话版默认不出现字段名/花括号/原始工具名/代码字体内容。
	for _, bad := range []string{"query_work_inbox", `"order_no"`, `"title"`, `"total"`, `"role_label"`, `"limit"`} {
		if strings.Contains(detail, bad) {
			t.Errorf("工具详情默认不应出现原始 JSON/工具名 %q\n%s", bad, detail)
		}
	}
	// 原始数据折叠后才出现完整 JSON 与工具标识（排查用，不丢内容）。
	if err := tt.Click("查看原始数据"); err != nil {
		t.Fatalf("展开原始数据失败: %v", err)
	}
	tt.Frame()
	raw := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"工具标识：query_work_inbox", `"order_no": "SO-10001"`, `"title": "协议待办"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("原始数据缺 %q\n%s", want, raw)
		}
	}
	if !strings.Contains(raw, "收起原始数据") {
		t.Errorf("原始数据展开后应给出收起入口\n%s", raw)
	}
}

// 工具行/工具 run 图标按 Orca 类别：读/搜/写/命令/列表/待办/网页/未知。
func TestCosWBToolCategoryIcons(t *testing.T) {
	cases := map[string]string{
		"query_work_inbox":             "todo",
		"query_pending_approvals":      "todo",
		"query_team":                   "list",
		"query_shengbao_followups":     "read",
		"query_shengbao_delivery_plan": "read",
		"read_image_plate":             "read",
		"propose_shengbao_rule_change": "write",
		"create_workspace_channel":     "write",
		"search_orders":                "search",
		"exec_shell":                   "command",
		"web_fetch":                    "web",
		"unknown_tool":                 "other",
	}
	for tool, want := range cases {
		if got := cosWBToolCategory(tool); got != want {
			t.Errorf("cosWBToolCategory(%q) = %q，want %q", tool, got, want)
		}
	}
	if cosWBToolIcon("query_shengbao_followups") != luEye {
		t.Errorf("读类工具应使用 eye 图标")
	}
	if cosWBToolIcon("propose_shengbao_rule_change") != luPencil {
		t.Errorf("写类工具应使用 pencil 图标")
	}
	if cosWBToolRunIcon([]cosWBToolEntry{{Tool: "query_shengbao_orders"}, {Tool: "query_shengbao_followups"}}) != luEye {
		t.Errorf("同类别 run 应使用 eye 图标")
	}
	if cosWBToolRunIcon([]cosWBToolEntry{{Tool: "query_work_inbox"}, {Tool: "query_shengbao_orders"}}) != luWrench {
		t.Errorf("混合类别 run 应回退通用扳手")
	}
}
