package app

// Orca 式状态分组测试：已计划（未来提醒/升级）、已关闭（done_items）、自动化（autopilot+rules）、
// 点条目直接开统一处理窗口；不显示「当前事项」详情面板。

import (
	"strings"
	"testing"
	"time"
)

func TestCosWBPlannedEventsUsesFutureRemindAndEscalate(t *testing.T) {
	now := time.Now()
	future := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339) }
	d := &cosWorkInboxResp{Items: []cosWorkInboxItem{
		{
			ID: "delegation:D1", Kind: "delegation", State: "todo", RoleKey: "运营经理",
			Title: "核查 SO-1 的 R3「积压」", RuleID: "R3",
			RemindAt: future(2 * time.Hour), EscalateAt: future(4 * time.Hour),
		},
		{
			ID: "card:C1", Kind: "card", State: "todo", RoleKey: "运营经理",
			Title: "改期卡", RuleID: "R10",
			RemindAt: future(-time.Hour), EscalateAt: future(3 * time.Hour),
		},
	}}
	ev := cosWBPlannedEvents(d, "运营经理")
	if len(ev) != 3 {
		t.Fatalf("planned = %d, want 3（过去提醒不计，升级/未来提醒要算）", len(ev))
	}
	if ev[0].Kind != "提醒" || ev[0].Item.ID != "delegation:D1" ||
		ev[1].Kind != "升级" || ev[1].Item.ID != "card:C1" ||
		ev[2].Kind != "升级" || ev[2].Item.ID != "delegation:D1" {
		t.Fatalf("planned 排序/来源不对: %+v", ev)
	}
	for _, x := range ev {
		lt := x.At.In(time.Local)
		wantDay := "今天"
		if ny, nm, nd := now.In(time.Local).AddDate(0, 0, 1).Date(); lt.Year() == ny && lt.Month() == time.Month(nm) && lt.Day() == nd {
			wantDay = "明天"
		}
		want := wantDay + " " + lt.Format("15:04")
		if x.TimeLabel != want {
			t.Errorf("计划时间应按本地日期显示 %q，got %q", want, x.TimeLabel)
		}
	}
	if got := cosWBPlannedEvents(d, "财务经理"); len(got) != 0 {
		t.Fatalf("岗位过滤后不应有其它岗位计划: %+v", got)
	}
}

func TestCosWBStatusGroupsShowPlannedAndClosed(t *testing.T) {
	cosTreatTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	data := cosWBTestData(3)
	now := time.Now()
	// 待确认卡：未来提醒 + 升级 → 已计划。
	data.Items[0].RemindAt = now.Add(2 * time.Hour).UTC().Format(time.RFC3339)
	data.Items[0].EscalateAt = now.Add(4 * time.Hour).UTC().Format(time.RFC3339)
	// 今日已关闭的一条真实条目（计数仍是 cosWBTestData 里的 2，用于验证「最近 N 件」说明）。
	data.DoneItems = []cosWorkInboxItem{{
		ID: "flow:DONE-1", Kind: "flow", State: "done", RoleKey: "运营经理",
		Title: "已关闭：SO-DONE-1", RuleID: "R10",
		ClosedAt: now.Add(-30 * time.Minute).UTC().Format(time.RFC3339),
	}}
	_, wb := cosWBTestGlobals(t, panel, data)
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	dayOf := func(t time.Time) string {
		l := t.In(time.Local)
		lnow := now.In(time.Local)
		if l.Year() == lnow.Year() && l.Month() == lnow.Month() && l.Day() == lnow.Day() {
			return "今天"
		}
		return "明天"
	}
	for _, want := range []string{
		"需要你决定", "处理中", "等结果", "已安排", "已完成", "自动运行",
		"提醒 · " + dayOf(now.Add(2*time.Hour)), "升级 · " + dayOf(now.Add(4*time.Hour)), "自动安排处理",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("状态分组缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "当前事项") {
		t.Errorf("右栏不再顶部挂当前事项面板\n%s", texts)
	}
	// 已计划行点「处理」→ 直接开待确认卡处理窗口（planned 来源）。
	if err := tt.Click("处理"); err != nil {
		t.Fatalf("点击已计划行处理按钮失败: %v", err)
	}
	tt.Frame()
	if st := cosTreatGet(); !st.open || st.item.ID != "card:CC-1" || st.origin != "planned" {
		t.Fatalf("已计划行应打开 card:CC-1 处理窗口，got open=%v id=%q origin=%q", st.open, st.item.ID, st.origin)
	}
	cosTreatClose()
	// 展开「已关闭」（等待中组也有展开按钮，按顺序取第二个）。
	expand := tt.FindAll("展开")
	if len(expand) < 2 {
		t.Fatalf("应有等待中/已关闭两个展开按钮，got %d", len(expand))
	}
	// 每个 mgBtn 的 Label 与子 Text 都会记一条，取最下方的「展开」（已关闭组）即可。
	last := expand[len(expand)-1]
	tt.ClickAt(last.X+last.W/2, last.Y+last.H/2)
	tt.Frame()
	closed := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(closed, "SO-DONE-1") {
		t.Errorf("展开已关闭应显示真实 done_items\n%s", closed)
	}
	if !strings.Contains(closed, "今天已完成共 2 件，这里显示最近 1 件") {
		t.Errorf("已关闭计数与可见条目数应如实说明\n%s", closed)
	}
	if err := tt.Click("SO-DONE-1"); err != nil {
		t.Fatalf("点击已关闭条目失败: %v", err)
	}
	tt.Frame()
	if st := cosTreatGet(); !st.open || st.item.ID != "flow:DONE-1" || st.origin != "right" {
		t.Fatalf("已关闭条目应打开处理窗口查看，got open=%v id=%q origin=%q", st.open, st.item.ID, st.origin)
	}
	_ = wb
}

func TestCosWBAutomationGroupShowsAutopilotAndEnabledRules(t *testing.T) {
	old := cosWBExecSt
	t.Cleanup(func() { cosWBExecSt = old })
	cosWBExecSt = nil
	f := newCosWBChatFixture(t, cosWBChatTestData1)
	c := &cosClient{base: f.srv.URL, hc: f.srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	wi, _ := cosWBTestGlobals(t, panel, cosWBChatTestData1())
	wi.data.Counts.Todo, wi.data.Counts.Waiting = 1, 0
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := cosWBExecSt
		if st != nil && st.rulesDone && st.apDone {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := cosWBExecSt
	if st == nil || !st.rulesDone || !st.apDone {
		t.Fatalf("自动化状态未加载: %+v", st)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"自动运行", "自动安排处理", "上次运行", "仍在处理的自动委托 2",
		"超期提醒", "定时触发 · 已启用", "关键词催办", "关键词 · 已启用",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("自动化分组缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "停用规则") {
		t.Errorf("停用规则不应算启用中的自动化\n%s", texts)
	}
}

// cosWBChatTestData1 轻量真实收件箱（1 张待确认卡），避免自动化分组测试和别的会话数据耦合。
func cosWBChatTestData1() *cosWorkInboxResp {
	return &cosWorkInboxResp{
		AsOfLabel: "16:40",
		Counts:    cosWorkInboxCounts{Todo: 1, DoneToday: 0},
		Roles:     []cosWorkInboxRole{{Key: "运营经理", Label: "运营经理", Todo: 1}},
		Items: []cosWorkInboxItem{{
			ID: "card:CC-1", Kind: "card", State: "todo", RoleKey: "运营经理",
			Title: "10720 申请改期到 12-31", RuleID: "R10",
			Actions: []string{"approve", "reject"}, RefID: "CC-1",
		}},
	}
}
