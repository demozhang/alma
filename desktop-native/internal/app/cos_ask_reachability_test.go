package app

// PR #4「引用聊天内容到输入框」入口可达性回归（2026-12-31）。
// 真机问题：盛包 ops 进统一工作台壳后，底部旧 COS 助手 dock 被整块隐藏；
// 「全部任务 → 按规则 → R10 → 按 SOP 问助手」会调用 cosAskOpenFor 真的建出
// Alma 线程，但 cos_sections.go 的 showAskDock 判断在统一壳下把整个 dock
// （包括显式打开的 Alma 抽屉）都藏掉，引用/复制按钮和引用卡因此看不到。
//
// 本文件钉死：
//  1. 统一工作台壳（盛包收件箱/全部任务、无人车今日运营）下，显式打开的
//     Alma 抽屉必须渲染：标题、消息、引用/复制按钮、引用卡、发送按钮；
//  2. 未显式打开时统一壳仍不挂底部单行输入条；数据助手（mode=data）在统一
//     壳下保持原行为不额外显示；
//  3. 非统一壳分区（如按规则深链）原行为不回归：单行条照常显示，数据抽屉
//     照常显示，Alma 抽屉照常带引用/复制；
//  4. 关抽屉清引用、切分区关闭抽屉、重开清旧引用、切租户 reset 清空状态。

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// cosAskReachSetup 重置本组包级单例（测试隔离；t.Cleanup 还原）。
func cosAskReachSetup(t *testing.T, section, tenantName string) (*cosAskState, *cosPanel) {
	t.Helper()
	oldAsk, oldMain, oldCoach, oldAI := cosAskSt, cosMainSt, cosCoachSt, cosAISt
	t.Cleanup(func() { cosAskSt, cosMainSt, cosCoachSt, cosAISt = oldAsk, oldMain, oldCoach, oldAI })
	st := &cosAskState{
		thr: map[string]string{}, pages: map[string]*cosAskPage{}, atts: map[string][]string{},
		rebuilt: map[string]bool{}, quotes: map[string][]cosAskQuote{},
		dataMsgs: map[string][]cosDataAskMsg{}, dataScroll: map[string]*ui.ScrollState{},
		modelSel: map[string]string{}, modelOrig: map[string]string{}, modelSeq: map[string]int{},
	}
	cosAskSt = st
	cosCoachSt = &cosCoachState{progress: map[string]cosCoachTaskProgress{}}
	cosAISt = &cosAIState{msgs: map[string][]cosAIMsg{}}
	panel := &cosPanel{
		client: &cosClient{
			tenant: "TEN-SB", tenantName: tenantName,
			role: "ops", roleLabel: "运营经理", userID: "USR-OPS",
		},
		prefix:  "cosr-",
		section: section,
	}
	cosMainSt = panel
	return st, panel
}

// cosAskReachSeedAlmaDrawer 按「按 SOP 问助手」的真实状态铺一份 Alma 抽屉：
// st.section=alerts（按钮固定传 cosSecAlerts），已有一条用户/一条助手消息。
func cosAskReachSeedAlmaDrawer(st *cosAskState) {
	st.open = true
	st.mode = "alma"
	st.section = cosSecAlerts
	st.busy, st.generating, st.err = false, false, ""
	st.thr[cosSecAlerts] = "t1"
	total := 2
	st.pages[cosSecAlerts] = &cosAskPage{total: &total, msgs: []api.Message{
		msgWithText("u1", "user", "今天的订单有多少？"),
		msgWithText("a1", "assistant", "今天新单 42 单，金额 ¥1,234.00。"),
	}}
}

func cosAskReachFrames(tt *ui.Tester) {
	for range 6 {
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
	}
}

// cosAskReachRender 只渲染底部对话区（cosAskDockView），不铺整张主壳：
// 显示门控本身就是被测对象，内容区状态用 cosMainSt 的 section/租户表达。
func cosAskReachRender(a *App, panel *cosPanel) *ui.Tester {
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(1200).Children(func() {
			a.cosAskDockView(c, panel, themeLightForTest())
		})
	}, 920, 1220)
	cosAskReachFrames(tt)
	return tt
}

// TestCosAskDockUnifiedWorkbenchExplicitAlmaDrawer 统一工作台壳下显式打开的
// Alma 抽屉必须渲染，引用/复制按钮与引用卡可达（修复前稳定失败）。
func TestCosAskDockUnifiedWorkbenchExplicitAlmaDrawer(t *testing.T) {
	cases := []struct {
		name       string
		section    string
		tenantName string
	}{
		{"盛包收件箱（右栏按规则触发）", cosSecInbox, "盛包"},
		{"盛包全部任务", cosSecBoard, "盛包"},
		{"无人车今日运营", cosSecBrief, "无人车运营台账"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, panel := cosAskReachSetup(t, tc.section, tc.tenantName)
			if !cosWorkbenchSidebarActive() {
				t.Fatalf("前置错误：section=%q 应在统一工作台壳内", tc.section)
			}
			cosAskReachSeedAlmaDrawer(st)
			a := &App{}
			tt := cosAskReachRender(a, panel)
			texts := strings.Join(tt.Texts(), "\n")
			if !tt.HasText("COS 助手 · 全部任务 · 按规则") || !tt.HasText("今天的订单有多少？") {
				t.Fatalf("统一壳下显式打开的 Alma 抽屉未渲染：\n%s", texts)
			}
			if rects := tt.FindAll("引用"); len(rects) != 2 {
				t.Fatalf("两条消息都该有引用按钮，实际 %d：\n%s", len(rects), texts)
			}
			if rects := tt.FindAll("复制"); len(rects) != 2 {
				t.Fatalf("两条消息都该有复制按钮，实际 %d：\n%s", len(rects), texts)
			}
			if _, ok := tt.Find("发送消息"); !ok {
				t.Fatalf("Alma 抽屉发送按钮缺失（像是仍被门控藏掉）：\n%s", texts)
			}
			// 点「引用」→ 引用卡出现（谁说的 · 分区名 + 摘要）。
			if err := tt.Click("引用"); err != nil {
				t.Fatalf("点引用失败：%v", err)
			}
			cosAskReachFrames(tt)
			if len(st.quotes[cosSecAlerts]) != 1 || st.quotes[cosSecAlerts][0].ID != "u1" {
				t.Fatalf("点引用后应入引用列表：%v", st.quotes[cosSecAlerts])
			}
			if !tt.HasText("你 · 全部任务 · 按规则") || !tt.HasText("今天的订单有多少？") {
				t.Fatalf("引用卡未渲染（谁说的 · 分区名 + 摘要）：\n%s", strings.Join(tt.Texts(), "\n"))
			}
			// 点「收起」→ 关抽屉并清引用（跨开关不存活）。
			if err := tt.Click("收起"); err != nil {
				t.Fatalf("点收起失败：%v", err)
			}
			cosAskReachFrames(tt)
			if st.open {
				t.Fatal("点收起后抽屉仍为 open")
			}
			if len(st.quotes[cosSecAlerts]) != 0 || st.quoteNote != "" {
				t.Fatalf("关抽屉应清空引用与提示：%v %q", st.quotes[cosSecAlerts], st.quoteNote)
			}
			if got := cosAskReachRender(a, panel).Texts(); len(got) != 0 {
				t.Fatalf("统一壳关抽屉后不应残留任何底部条/抽屉：%v", got)
			}
		})
	}
}

// TestCosAskDockUnifiedWorkbenchNoBarAndNoDataDrawer 统一壳未显式打开时仍不
// 额外挂底部条；数据助手模式在统一壳下保持原行为（不新增显示）。
func TestCosAskDockUnifiedWorkbenchNoBarAndNoDataDrawer(t *testing.T) {
	a := &App{}
	t.Run("未打开不挂底部条", func(t *testing.T) {
		for _, sec := range []string{cosSecInbox, cosSecBoard} {
			st, panel := cosAskReachSetup(t, sec, "盛包")
			st.open = false
			if !cosWorkbenchSidebarActive() {
				t.Fatalf("前置错误：section=%q 应在统一工作台壳内", sec)
			}
			if got := cosAskReachRender(a, panel).Texts(); len(got) != 0 {
				t.Fatalf("section=%q 未打开对话时不应渲染底部条：%v", sec, got)
			}
		}
	})
	t.Run("数据助手模式不额外显示", func(t *testing.T) {
		for _, sec := range []string{cosSecInbox, cosSecBoard} {
			st, panel := cosAskReachSetup(t, sec, "盛包")
			st.open, st.mode, st.section = true, "data", sec
			st.dataMsgs[sec] = []cosDataAskMsg{
				{Role: "user", Text: "查订单"},
				{Role: "assistant", Text: "台账回答"},
			}
			tt := cosAskReachRender(a, panel)
			texts := strings.Join(tt.Texts(), "\n")
			if tt.HasText("查 COS 台账") || tt.HasText("台账回答") || tt.HasText("发送") {
				t.Fatalf("section=%q 数据助手在统一壳下不应凭空显示：\n%s", sec, texts)
			}
			if len(tt.FindAll("引用")) != 0 || len(tt.FindAll("复制")) != 0 {
				t.Fatalf("数据助手抽屉本就没有引用/复制按钮：\n%s", texts)
			}
		}
	})
}

// TestCosAskDockNonWorkbenchKeepsBarAndDataDrawer 非统一壳分区（按规则深链）
// 原行为不回归：底部单行条、数据抽屉、Alma 抽屉照旧。
func TestCosAskDockNonWorkbenchKeepsBarAndDataDrawer(t *testing.T) {
	a := &App{}
	// 1) 未打开：底部单行输入条照常渲染（按钮「发送」）。
	st, panel := cosAskReachSetup(t, cosSecAlerts, "盛包")
	st.open = false
	if cosWorkbenchSidebarActive() {
		t.Fatal("前置错误：按规则分区不应在统一工作台壳内")
	}
	tt := cosAskReachRender(a, panel)
	if _, ok := tt.Find("发送"); !ok {
		t.Fatalf("非统一壳未打开时应显示底部单行输入条：\n%s", strings.Join(tt.Texts(), "\n"))
	}
	if _, ok := tt.Find("发送消息"); ok {
		t.Fatal("未打开时不应渲染 Alma 抽屉")
	}
	// 2) 数据助手模式：数据抽屉照常渲染，且不会有 Alma 专属引用/复制按钮。
	st.open, st.mode, st.section = true, "data", cosSecAlerts
	st.dataMsgs[cosSecAlerts] = []cosDataAskMsg{
		{Role: "user", Text: "查订单"},
		{Role: "assistant", Text: "台账回答"},
	}
	tt = cosAskReachRender(a, panel)
	for _, want := range []string{"COS 助手 · 全部任务 · 按规则", "查 COS 台账", "台账回答"} {
		if !tt.HasText(want) {
			t.Fatalf("非统一壳数据抽屉缺 %q：\n%s", want, strings.Join(tt.Texts(), "\n"))
		}
	}
	for _, bad := range []string{"引用", "复制"} {
		if got := tt.FindAll(bad); len(got) != 0 {
			t.Fatalf("数据抽屉不应出现 %q 按钮：%d", bad, len(got))
		}
	}
	// 3) Alma 抽屉在非统一壳原有路径继续显示（含引用/复制）。
	st2, panel2 := cosAskReachSetup(t, cosSecAlerts, "盛包")
	cosAskReachSeedAlmaDrawer(st2)
	tt = cosAskReachRender(a, panel2)
	if len(tt.FindAll("引用")) != 2 || len(tt.FindAll("复制")) != 2 {
		t.Fatalf("非统一壳 Alma 抽屉应保留引用/复制按钮：\n%s", strings.Join(tt.Texts(), "\n"))
	}
}

// TestCosAskDockCleanupOnCloseSwitchAndTenantReset 关闭/切分区/重开/切租户的
// 清理不回归。
func TestCosAskDockCleanupOnCloseSwitchAndTenantReset(t *testing.T) {
	a := &App{}
	// 1) 关抽屉清引用。
	st, panel := cosAskReachSetup(t, cosSecInbox, "盛包")
	cosAskReachSeedAlmaDrawer(st)
	st.quotes[cosSecAlerts] = []cosAskQuote{cosAskQ("u1", "user", "x")}
	st.quoteNote = "这条消息已在引用中"
	a.cosAskClose()
	if st.open || len(st.quotes[cosSecAlerts]) != 0 || st.quoteNote != "" {
		t.Fatalf("关抽屉应清空 open/引用/提示：open=%v quotes=%v note=%q", st.open, st.quotes[cosSecAlerts], st.quoteNote)
	}
	// 2) 切分区：抽屉关闭、gen 推进停旧轮询；切到设置后只显示原单行条，不残留抽屉。
	st, panel = cosAskReachSetup(t, cosSecInbox, "盛包")
	cosAskReachSeedAlmaDrawer(st)
	gen := st.gen
	a.cosEnterSection(panel, cosSecSettings)
	if st.open {
		t.Fatal("切分区后 Alma 抽屉应关闭")
	}
	if st.gen == gen {
		t.Fatal("切分区后应推进 gen 以停掉旧分区轮询")
	}
	tt := cosAskReachRender(a, panel)
	if _, ok := tt.Find("发送消息"); ok {
		t.Fatalf("切分区后不应残留 Alma 抽屉：\n%s", strings.Join(tt.Texts(), "\n"))
	}
	if _, ok := tt.Find("发送"); !ok {
		t.Fatalf("切到非统一壳设置页后应显示原单行条：\n%s", strings.Join(tt.Texts(), "\n"))
	}
	// 3) 重开同一分区：旧引用不跨开关存活（cosAskOpenFor 清空该分区引用）。
	st.thr = map[string]string{}
	st.quotes[cosSecAlerts] = []cosAskQuote{cosAskQ("u1", "user", "旧引用")}
	a.cosAskOpenFor(panel, cosSecAlerts, "")
	if !st.open || st.mode != "alma" || st.section != cosSecAlerts {
		t.Fatalf("重开抽屉状态不对：open=%v mode=%q section=%q", st.open, st.mode, st.section)
	}
	if len(st.quotes[cosSecAlerts]) != 0 {
		t.Fatalf("重开抽屉应清掉旧引用：%v", st.quotes[cosSecAlerts])
	}
	cosAskWaitFor(t, 3*time.Second, func() bool { return !st.busy })
	// 4) 切租户/退出 reset：清空对话、线程、引用与模式。
	st.quotes[cosSecAlerts] = []cosAskQuote{cosAskQ("u1", "user", "x")}
	st.quoteNote = "x"
	cosAskReset()
	cur := cosAskGet()
	if cur.open || cur.mode != "" || len(cur.thr) != 0 || len(cur.quotes) != 0 || cur.quoteNote != "" {
		t.Fatalf("reset 后仍残留状态：open=%v mode=%q thr=%v quotes=%v note=%q",
			cur.open, cur.mode, cur.thr, cur.quotes, cur.quoteNote)
	}
}
