package app

// 统一处理窗口测试：入口（意见卡/右栏/通知 tab）、真实只读详情、
// 动作（推进/催办/确认卡带备注驳回）、只读态、消息匹配与不匹配不造假。

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosTreatTestReset(t *testing.T) {
	t.Helper()
	old := cosTreatSt
	t.Cleanup(func() { cosTreatSt = old })
	cosTreatSt = &cosTreatmentState{}
}

func cosTreatWait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

func cosTreatRender(t *testing.T, a *App, panel *cosPanel) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(820).Children(func() {
			a.cosTreatOverlay(c, panel, themeLightForTest())
		})
	}, 1020, 840)
	tt.Frame()
	return tt
}

func TestCosTreatFlowShowsGuidanceDetailsAndAdvances(t *testing.T) {
	cosTreatTestReset(t)
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, wi, _ := cosWBAdviceSetup(t, f, "ops")
	it, ok := cosWBFindInboxItem(wi.data, "flow:SWF-2")
	if !ok {
		t.Fatal("fixture 缺 flow:SWF-2")
	}
	a.cosTreatOpen(panel, it, "workbench")
	cosTreatWait(t, "流程详情加载", func() bool {
		st := cosTreatGet()
		return !st.detailLoading && (st.flow != nil || st.detailErr != "")
	})
	if e := cosTreatGet().detailErr; e != "" {
		t.Fatalf("流程详情加载失败：%s", e)
	}
	tt := cosTreatRender(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"处理窗口", "流程步骤", "怎么处理",
		"先确认这一步已经完成", "标记本步完成",
		"1. 核对当前步骤", "2. 确认本步已完成", "3. 看核对结果",
		"依据与上下文", "订单 SO-10001", "当前步骤", "运营确认", "负责人", "最近动态", "已创建流程",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("处理窗口缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("标记本步完成"); err != nil {
		t.Fatalf("点击标记本步完成失败: %v", err)
	}
	cosWBChatWait(t, "处理窗口内推进接口被调用", func() bool {
		return f.count("/workflows/instances/SWF-2/advance") == 1 &&
			!wi.busy["flow:SWF-2"] && !wi.fetching && f.inboxCalls() >= 1
	})
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	// 第1增量：人工推进只把 manual 步骤推进到下一步「等源端回读」，关单仍由 runner 回读决定；
	// 不再假报「源端已刷新」。
	for _, want := range []string{"✓ 已推进本步，等平台核对", "处理下一件"} {
		if !strings.Contains(after, want) {
			t.Errorf("推进后缺 %q\n%s", want, after)
		}
	}
	// 「处理下一件」在同一窗口切换，不把用户丢回列表。
	if err := tt.Click("处理下一件"); err != nil {
		t.Fatalf("点击处理下一件失败: %v", err)
	}
	tt.Frame()
	if st := cosTreatGet(); !st.open || st.item.ID == "flow:SWF-2" {
		t.Fatalf("下一件应留在窗口并切换事项，got open=%v item=%q", st.open, st.item.ID)
	}
}

func TestCosTreatDelegationShowsContextAndNudge(t *testing.T) {
	cosTreatTestReset(t)
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, wi, _ := cosWBAdviceSetup(t, f, "ops")
	it, ok := cosWBFindInboxItem(wi.data, "delegation:D-1")
	if !ok {
		t.Fatal("fixture 缺 delegation:D-1")
	}
	a.cosTreatOpen(panel, it, "workbench")
	cosTreatWait(t, "委托详情加载", func() bool {
		st := cosTreatGet()
		return !st.detailLoading && (st.delegation != nil || st.detailErr != "")
	})
	if e := cosTreatGet().detailErr; e != "" {
		t.Fatalf("委托详情加载失败：%s", e)
	}
	tt := cosTreatRender(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"处理窗口", "委托跟进", "怎么处理", "催一下",
		"目标", "给出 R3 积压的催拆建议（含催拆对象）", "核查 SO-10002 的 R3「积压」，给出催拆建议",
		"完成标准", "给出可执行的催拆建议", "当前卡点", "等待负责人回执",
		"催办记录", "已催 1 次 / 上限 3 次", "还没有交回处理结果（催办不代替结果）",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("处理窗口缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("催一下"); err != nil {
		t.Fatalf("点击催一下失败: %v", err)
	}
	cosWBChatWait(t, "处理窗口内催办接口被调用", func() bool {
		return f.count("/delegations/D-1/nudge") == 1 &&
			!wi.busy["delegation:D-1"] && !wi.fetching && f.inboxCalls() >= 1
	})
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "✓ 已催一下（第 3 次会自动升维）") {
		t.Errorf("催办后缺成功反馈\n%s", got)
	}
}

func TestCosTreatCardShowsDetailAndRejectNote(t *testing.T) {
	cosTreatTestReset(t)
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, wi, wb := cosWBAdviceSetup(t, f, "ops")
	it, ok := cosWBFindInboxItem(wi.data, "card:CC-1")
	if !ok {
		t.Fatal("fixture 缺 card:CC-1")
	}
	a.cosTreatOpen(panel, it, "workbench")
	cosTreatWait(t, "确认卡详情加载", func() bool {
		st := cosTreatGet()
		return !st.detailLoading && (st.card != nil || st.detailErr != "")
	})
	if e := cosTreatGet().detailErr; e != "" {
		t.Fatalf("确认卡详情加载失败：%s", e)
	}
	tt := cosTreatRender(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"处理窗口", "等你确认", "怎么处理", "先核对下面的摘要和依据",
		"批准", "驳回", "驳回原因（可选）",
		"客户申请改期到 12-31", "规则 R10 命中：改期需要运营确认",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("处理窗口缺 %q\n%s", want, texts)
		}
	}
	r, ok := tt.Find("驳回原因（可选）")
	if !ok {
		t.Fatalf("找不到驳回原因输入框标签")
	}
	tt.ClickAt(r.X+r.W+120, r.Y+r.H/2)
	tt.Frame()
	tt.Type("改期依据不充分")
	tt.Frame()
	if got := *cosWBCardNote(wb, "card:CC-1"); got != "改期依据不充分" {
		t.Fatalf("驳回备注未绑定 = %q", got)
	}
	if err := tt.Click("驳回"); err != nil {
		t.Fatalf("点击驳回失败: %v", err)
	}
	cosWBChatWait(t, "带备注的驳回接口被调用", func() bool {
		return f.count("/confirmation-cards/CC-1/reject") == 1 &&
			!wi.busy["card:CC-1"] && !wi.fetching && f.inboxCalls() >= 1
	})
	notes := f.notesCopy()
	found := false
	for _, n := range notes {
		if n == "改期依据不充分" {
			found = true
		}
	}
	if !found {
		t.Fatalf("驳回接口没有收到备注：%v", notes)
	}
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"✓ 已驳回，已记录原因", "这件事已完成"} {
		if !strings.Contains(after, want) {
			t.Errorf("驳回后缺 %q\n%s", want, after)
		}
	}
	for _, bad := range []string{"批准", "驳回原因（可选）"} {
		if _, ok := tt.Find(bad); ok {
			t.Errorf("驳回后不应再出现 %q", bad)
		}
	}
}

func TestCosTreatReadOnlyHasNoWriteActions(t *testing.T) {
	cosTreatTestReset(t)
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, wi, _ := cosWBAdviceSetup(t, f, "viewer")
	it, _ := cosWBFindInboxItem(wi.data, "flow:SWF-2")
	a.cosTreatOpen(panel, it, "workbench")
	cosTreatWait(t, "流程详情加载", func() bool {
		st := cosTreatGet()
		return !st.detailLoading && (st.flow != nil || st.detailErr != "")
	})
	tt := cosTreatRender(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "当前账号仅可查看") {
		t.Errorf("只读窗口应说明不能写\n%s", texts)
	}
	if _, ok := tt.Find("标记本步完成"); ok {
		t.Errorf("只读账号不应出现写按钮\n%s", texts)
	}
	if _, ok := tt.Find("处理下一件"); !ok {
		t.Errorf("只读账号仍应能看下一件\n%s", texts)
	}
}

func TestCosTreatMentionMatchesRealWorkItem(t *testing.T) {
	cosTreatTestReset(t)
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, _, _ := cosWBAdviceSetup(t, f, "ops")
	a.cosTreatOpenMention(panel, cosMention{
		ID: "M1", Sender: "履约值班 Agent", Channel: "orders",
		CreatedAt: "2026-12-30T03:40:00Z", Text: "履约值班 Agent · 待办催办\n单号 SO-10001 请确认",
	})
	cosTreatWait(t, "消息匹配到真实岗位待办", func() bool {
		st := cosTreatGet()
		return st.hasItem && st.item.ID == "flow:SWF-2"
	})
	tt := cosTreatRender(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"处理窗口", "来自通知", "来源消息", "单号 SO-10001 请确认",
		"怎么处理", "标记本步完成", "依据与上下文",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("消息处理窗口缺 %q\n%s", want, texts)
		}
	}
	// 不匹配的消息：如实显示，不给可执行动作。
	a.cosTreatOpenMention(panel, cosMention{
		ID: "M2", Sender: "履约值班 Agent", Channel: "orders",
		CreatedAt: "2026-12-30T03:40:00Z", Text: "单号 SO-99999 请看一下",
	})
	cosTreatWait(t, "不匹配时不伪造待办", func() bool {
		return !cosTreatGet().hasItem
	})
	tt2 := cosTreatRender(t, a, panel)
	texts2 := strings.Join(tt2.Texts(), "\n")
	for _, want := range []string{"没有匹配到当前岗位的可执行待办", "查订单 SO-99999"} {
		if !strings.Contains(texts2, want) {
			t.Errorf("未匹配消息窗口缺 %q\n%s", want, texts2)
		}
	}
	for _, bad := range []string{"标记本步完成", "催一下"} {
		if _, ok := tt2.Find(bad); ok {
			t.Errorf("未匹配消息不应出现动作 %q\n%s", bad, texts2)
		}
	}
}

func TestCosWBRightTabMessagesOpensTreatmentForMention(t *testing.T) {
	cosTreatTestReset(t)
	oldM, oldR, oldMain := cosmentionsSt, cosReadsSt, cosMainSt
	t.Cleanup(func() {
		cosmentionsSt, cosReadsSt, cosMainSt = oldM, oldR, oldMain
	})
	cosReadsSt = &cosReadsStore{path: filepath.Join(t.TempDir(), "reads.json"), reads: map[string][]string{}}

	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, wi, wb := cosWBAdviceSetup(t, f, "ops")
	panel.section = cosSecMentions
	cosMainSt = panel
	cosmentionsSt = &cosmentionsState{
		tenant: "TEN-WI",
		data: &cosMentionsResp{
			Count: 1,
			Items: []cosMention{{
				ID: "M1", Sender: "履约值班 Agent", Channel: "orders",
				CreatedAt: "2026-12-30T03:40:00Z", Text: "履约值班 Agent · 待办催办\n单号 SO-10001 请确认",
			}},
		},
	}
	// 主区不放会话消息，避免其它「处理」按钮抢点击目标。
	wb.chat[wi.role] = nil
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"通知", "履约值班 Agent", "单号 SO-10001", "去全部任务看单"} {
		if !strings.Contains(texts, want) {
			t.Errorf("右侧通知 tab 缺 %q\n%s", want, texts)
		}
	}
	if cosWBRightActiveTab(panel, wb) != cosWBRightTabMessages {
		t.Fatalf("通知 section 应映射到通知 tab，实际 %q", cosWBRightActiveTab(panel, wb))
	}
	if err := tt.Click("处理"); err != nil {
		t.Fatalf("点击通知消息的处理失败: %v", err)
	}
	tt.Frame()
	if !cosTreatGet().open {
		t.Fatal("点击处理应打开统一处理窗口")
	}
	// cosWBRenderTester 直接画内容区；生产里处理窗口由 cosMainShell 全局挂载。
	tt2 := cosTreatRender(t, a, panel)
	after := strings.Join(tt2.Texts(), "\n")
	for _, want := range []string{"处理窗口", "来源消息", "怎么处理", "标记本步完成"} {
		if !strings.Contains(after, want) {
			t.Errorf("通知消息打开的处理窗口缺 %q\n%s", want, after)
		}
	}
}

func TestCosWBRightTabMessagesMapping(t *testing.T) {
	if got := cosWBRightSectionTab(cosSecMentions); got != cosWBRightTabMessages {
		t.Fatalf("cosSecMentions 应映射到通知 tab，got %q", got)
	}
	panel := &cosPanel{section: cosSecMentions}
	if got := cosWBRightActiveTab(panel, &cosWBState{}); got != cosWBRightTabMessages {
		t.Fatalf("active tab = %q, want messages", got)
	}
	// 通知是窄栏内容，不应按 720 宽模块处理。
	if cosWBRightIsModuleTab(cosWBRightTabMessages) {
		t.Fatal("通知 tab 不应按 720 宽模块处理")
	}
}

func TestCosWorkbenchSummaryRowOpensTreatment(t *testing.T) {
	cosTreatTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	wb.rightCollapsed = true // 本用例点摘要建议条：右栏收起时摘要才列事项（右栏展开时只给数量）
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	// 值班摘要建议条点一下就直接开处理窗口，不再只是选中右栏。
	if err := tt.Click("第2件待确认：SO-10001"); err != nil {
		t.Fatalf("点击值班摘要建议条失败: %v", err)
	}
	tt.Frame()
	st := cosTreatGet()
	if !st.open || !st.hasItem || st.item.ID != "flow:SWF-2" || st.origin != "summary" {
		t.Fatalf("摘要建议条应打开 flow:SWF-2 处理窗口，got open=%v id=%q origin=%q", st.open, st.item.ID, st.origin)
	}
	if wb.selectedID != "flow:SWF-2" {
		t.Fatalf("selectedID = %q, want flow:SWF-2", wb.selectedID)
	}
}

func TestCosRightRailRowOpensTreatment(t *testing.T) {
	cosTreatTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	// Orca 式：点右栏条目（SO-10001）直接开处理窗口，不再顶部挂「当前事项」按钮。
	if err := tt.Click("SO-10001"); err != nil {
		t.Fatalf("点击右栏条目失败: %v", err)
	}
	tt.Frame()
	st := cosTreatGet()
	if !st.open || !st.hasItem || st.item.ID != "flow:SWF-2" || st.origin != "right" {
		t.Fatalf("右栏条目应打开 flow:SWF-2 窗口，got open=%v id=%q origin=%q", st.open, st.item.ID, st.origin)
	}
	if wb.selectedID != "flow:SWF-2" {
		t.Fatalf("selectedID = %q, want flow:SWF-2", wb.selectedID)
	}
}

func TestCosTreatLongMentionCollapsesSourceMessage(t *testing.T) {
	cosTreatTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	_, _ = cosWBTestGlobals(t, panel, cosWBTestData(1))
	long := "开头 " + strings.Repeat("这是很长的日报正文。", 40) + " 结尾"
	a := &App{}
	a.cosTreatOpenMention(panel, cosMention{
		ID: "ML", Sender: "履约值班 Agent", Channel: "orders",
		CreatedAt: "2026-12-30T03:40:00Z", Text: long,
	})
	tt := cosTreatRender(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "展开全文") || !strings.Contains(texts, "开头") {
		t.Errorf("长消息默认应显示摘要和展开入口\n%s", texts)
	}
	if strings.Contains(texts, "结尾") {
		t.Errorf("折叠态不应把长日报全文铺满窗口\n%s", texts)
	}
	if err := tt.Click("展开全文"); err != nil {
		t.Fatalf("点击展开全文失败: %v", err)
	}
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(after, "结尾") || !strings.Contains(after, "收起") {
		t.Errorf("展开后应显示全文与收起入口\n%s", after)
	}
}
