package app

// 工作台会话结构化待办 → 可执行「意见卡」：
// 长模板压缩成对象 + 规则/动作副行；直接提供真实动作（催一下/标记本步完成/看订单/右栏查看），
// 失败回填真实错误且按钮保持可点，只读账号不出现写按钮。

import (
	"strings"
	"testing"
	"time"
)

func cosWBAdviceTestData() *cosWorkInboxResp {
	d := cosWBTestData(2)
	d.Items = append(d.Items, cosWorkInboxItem{
		ID: "delegation:D-1", Kind: "delegation", State: "todo", RoleKey: "运营经理",
		RoleLabel: "运营经理", Title: "核查 SO-10002 的 R3「积压」，给出催拆建议",
		Customer: "客户乙", ObjectID: "8116", RuleID: "R3",
		ActionKind: "delegation_nudge", Actions: []string{"nudge"}, RefID: "D-1",
		WaitedMinutes: 75,
	})
	return d
}

func cosWBAdviceMessages() []cosWorkChatMsg {
	return []cosWorkChatMsg{{
		RoleKey: "运营经理", Role: "assistant", Text: "建议先处理 SO-10001 的待确认，再催 R3 积压。",
		StartedAt: time.Now().UnixMilli(), WorkedSeconds: 3,
		Items: []cosWorkStructuredItem{
			{
				ID: "flow:SWF-2", Type: "flow", State: "todo", RoleKey: "运营经理",
				Title: "协议待办：SO-10001", RuleID: "R10", Actions: []string{"advance"},
				Object: cosWorkStructuredObject{Type: "order", ID: "10001", OrderNo: "SO-10001"},
			},
			{
				ID: "delegation:D-1", Type: "delegation", State: "todo", RoleKey: "运营经理",
				Title: "核查 SO-10002 的 R3「积压」，给出催拆建议", RuleID: "R3", Actions: []string{"nudge"},
				Object: cosWorkStructuredObject{Type: "order", ID: "SO-10002"},
			},
		},
	}}
}

func cosWBAdviceSetup(t *testing.T, f *cosWBChatFixture, role string) (*App, *cosPanel, *cosWorkInboxState, *cosWBState) {
	t.Helper()
	c := &cosClient{base: f.srv.URL, hc: f.srv.Client(), tenant: "TEN-WI", role: role, roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBAdviceTestData())
	wb.chat[wi.role] = cosWBAdviceMessages()
	return &App{}, panel, wi, wb
}

func TestCosWBItemAdviceCardActions(t *testing.T) {
	cosTreatTestReset(t)
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, wi, wb := cosWBAdviceSetup(t, f, "ops")
	wb.rightCollapsed = true // 意见卡测试：右栏收起时中间才承担动作面（右栏展开时去重，另测）
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"SO-10001", "协议待办 · R10",
		"SO-10002", "R3 积压 · 客户乙",
		"需要你处理", "标记本步完成", "催一下", "看订单", "在右栏查看 ↗",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("意见卡缺 %q\n%s", want, texts)
		}
	}
	// 卡片头部点击 → 右栏当前事项。
	if err := tt.Click("SO-10001"); err != nil {
		t.Fatalf("点击意见卡头部失败: %v", err)
	}
	tt.Frame()
	if wb.selectedID != "flow:SWF-2" {
		t.Fatalf("点击意见卡头部后 selectedID = %q, want flow:SWF-2", wb.selectedID)
	}
	// 意见卡「处理」→ 打开统一处理窗口（状态落在 flow:SWF-2；生产由 cosMainShell 挂载弹层）。
	if err := tt.Click("处理"); err != nil {
		t.Fatalf("找不到意见卡处理按钮: %v", err)
	}
	tt.Frame()
	if st := cosTreatGet(); !st.open || !st.hasItem || st.item.ID != "flow:SWF-2" {
		t.Fatalf("意见卡处理应打开 flow:SWF-2 处理窗口，got open=%v item=%q", st.open, st.item.ID)
	}
	cosTreatClose()
	// 标记本步完成：真实调用流程推进接口。
	if err := tt.Click("标记本步完成"); err != nil {
		t.Fatalf("找不到标记本步完成按钮: %v", err)
	}
	cosWBChatWait(t, "流程推进接口被调用并刷新收件箱", func() bool {
		return f.count("/workflows/instances/SWF-2/advance") == 1 &&
			!wi.busy["flow:SWF-2"] && !wi.fetching && f.inboxCalls() >= 1
	})
	if e := wi.actErr["flow:SWF-2"]; e != "" {
		t.Fatalf("推进失败: %s", e)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "✓ 已推进本步，等待源端回读") {
		t.Errorf("推进成功后应显示真实成功反馈（等待源端回读，不假报已刷新）\n%s", got)
	}
	// 催一下：真实调用委托催办接口。
	if err := tt.Click("催一下"); err != nil {
		t.Fatalf("找不到催一下按钮: %v", err)
	}
	cosWBChatWait(t, "催办接口被调用并刷新收件箱", func() bool {
		return f.count("/delegations/D-1/nudge") == 1 &&
			!wi.busy["delegation:D-1"] && !wi.fetching && f.inboxCalls() >= 2
	})
	if e := wi.actErr["delegation:D-1"]; e != "" {
		t.Fatalf("催办失败: %s", e)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "✓ 已催一下（第 3 次会自动升维）") {
		t.Errorf("催办成功后应显示真实成功反馈\n%s", got)
	}
}

func TestCosWBItemAdviceCardFailureKeepsActionable(t *testing.T) {
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	f.setItemFail(false, true)
	a, panel, wi, wb := cosWBAdviceSetup(t, f, "ops")
	wb.rightCollapsed = true
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("催一下"); err != nil {
		t.Fatalf("找不到催一下按钮: %v", err)
	}
	cosWBChatWait(t, "催办失败回填", func() bool {
		return f.count("/delegations/D-1/nudge") == 1 &&
			!wi.busy["delegation:D-1"] && wi.actErr["delegation:D-1"] != ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "失败：催办失败（HTTP 500）") {
		t.Errorf("应显示真实失败原因\n%s", texts)
	}
	if !strings.Contains(texts, "催一下") {
		t.Errorf("失败后按钮应保持可操作\n%s", texts)
	}
}

func TestCosWBItemAdviceCardReadOnly(t *testing.T) {
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, _, wb := cosWBAdviceSetup(t, f, "viewer")
	wb.rightCollapsed = true
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "只读账号：等待审批人/负责人处理") {
		t.Errorf("只读账号应看到说明\n%s", texts)
	}
	for _, bad := range []string{"标记本步完成", "催一下"} {
		if strings.Contains(texts, bad) {
			t.Errorf("只读账号不应出现写按钮 %q\n%s", bad, texts)
		}
	}
	if !strings.Contains(texts, "在右栏查看 ↗") {
		t.Errorf("只读账号仍可查看右栏详情\n%s", texts)
	}
}

func TestCosWBItemAdviceCardOrderLink(t *testing.T) {
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, _, wb := cosWBAdviceSetup(t, f, "ops")
	wb.rightCollapsed = true
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("看订单"); err != nil {
		t.Fatalf("找不到看订单按钮: %v", err)
	}
	if panel.section != cosSecOrders {
		t.Fatalf("点击看订单后 section = %q, want %q", panel.section, cosSecOrders)
	}
}

// 右栏「待办」可见时：中间不重复列同批意见卡/摘要事项，只给指向；右栏收起后恢复卡片。
func TestCosWBRightRailDedupesChatCardsAndSummary(t *testing.T) {
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, _, wb := cosWBAdviceSetup(t, f, "ops")
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	// 摘要与消息都只指向右栏，不重复事项/卡片。
	for _, want := range []string{
		"待办清单已在右侧按状态分组列出（待办 3 件 · 等待中 1 件）；点右栏一条直接打开处理窗口。",
		"工作台待办已列在右侧「待办」（本批 2 项）",
		"SO-10001 第2件待确认 · R10 · 石器时代",
		"SO-10002 #8116 R3 积压 · 客户乙",
		"点右栏条目直接处理；中间不重复显示。",
		"#8116", // 右栏委托行仍用对象号 8116 区分同订单多条委托
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("右栏可见时应给去重指向 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"协议待办 · R10", "标记本步完成", "催一下", "在右栏查看 ↗"} {
		if strings.Contains(texts, bad) {
			t.Errorf("右栏已露出同批事项时中间不应重复 %q\n%s", bad, texts)
		}
	}
	// 右栏收起：中间重新承担可执行意见卡 + 摘要建议条（信息不丢）。
	wb.rightCollapsed = true
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"协议待办 · R10", "标记本步完成", "催一下", "在右栏查看 ↗"} {
		if !strings.Contains(texts, want) {
			t.Errorf("右栏收起后中间应恢复意见卡 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"工作台待办已列在右侧「待办」（本批 2 项）", "待办清单已在右侧按状态分组列出"} {
		if strings.Contains(texts, bad) {
			t.Errorf("右栏收起后不应再显示指向右栏的去重文案 %q\n%s", bad, texts)
		}
	}
}
