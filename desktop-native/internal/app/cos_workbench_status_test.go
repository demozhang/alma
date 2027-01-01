package app

// Orca 式状态分组测试：已计划（未来提醒/升级）、已关闭（done_items）、自动化（autopilot+rules）、
// 点条目直接开统一处理窗口；不显示「当前事项」详情面板。

import (
	"io"
	"net/http"
	"net/http/httptest"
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
		"提醒 · " + dayOf(now.Add(2*time.Hour)), "升级 · " + dayOf(now.Add(4*time.Hour)),
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("状态分组缺 %q\n%s", want, texts)
		}
	}
	// Orca 式默认折叠：次要分段（自动运行）默认收起，点组头才展开。
	if strings.Contains(texts, "自动安排处理") {
		t.Errorf("自动运行分组默认应收起（堆砌）\n%s", texts)
	}
	if err := tt.Click("自动运行"); err != nil {
		t.Fatalf("点自动运行组头失败: %v", err)
	}
	tt.Frame()
	expandedAuto := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(expandedAuto, "自动安排处理") {
		t.Errorf("展开自动运行应显示自动化内容\n%s", expandedAuto)
	}
	if err := tt.Click("自动运行"); err != nil {
		t.Fatalf("再点自动运行组头失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "自动安排处理") {
		t.Errorf("再点自动运行组头应收起\n%s", texts)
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
	// 组头整行可点：点「已完成」组头展开（不再有独立「展开」小按钮）。
	for _, gone := range []string{"展开", "收起"} {
		if cosWBRightExactTexts(tt.Texts(), gone) {
			t.Errorf("分组折叠不应再放独立 %q 小按钮（整行可点）\n%s", gone, strings.Join(tt.Texts(), "\n"))
		}
	}
	if err := tt.Click("已完成"); err != nil {
		t.Fatalf("点已完成组头失败: %v", err)
	}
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
	if err := tt.Click("自动运行"); err != nil {
		t.Fatalf("点自动运行组头失败: %v", err)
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

// Orca 式右栏待办默认态（2027-01-02）：只有「需要你决定 / 处理中」默认展开；
// 次要分组（等结果/已完成/自动运行）默认收起且整行可点；空分组只留组头计数，
// 不再铺「暂时没有…」占位句（堆砌）。组头里的行内动作先拿点击，不触发展开。
func TestCosWBRightTodoOrcaDefaultCollapse(t *testing.T) {
	old := cosWBExecSt
	t.Cleanup(func() { cosWBExecSt = old })
	cosWBExecSt = nil
	cosTreatTestReset(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbo-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(8))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	// 主分组默认展开：待决定卡 + 处理中前 5 条 + 再显示入口。
	for _, want := range []string{"需要你决定", "处理中", "10720 申请改期到 12-31", "SO-10001", "再显示 2 项"} {
		if !strings.Contains(texts, want) {
			t.Errorf("默认待办缺主分组内容 %q\n%s", want, texts)
		}
	}
	// 次要分组默认收起；空分组只留组头计数，不铺占位句。
	for _, bad := range []string{
		"SO-WAIT-1", "今天暂时没有已完成的事", "暂时没有安排后续提醒的事", "自动安排处理",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("默认待办不应铺开次要/空分组内容 %q\n%s", bad, texts)
		}
	}
	// 空分组仍保留组头（计数 0 也要看得见）。
	for _, want := range []string{"等结果", "已安排", "已完成", "自动运行"} {
		if !strings.Contains(texts, want) {
			t.Errorf("默认待办缺分组头 %q\n%s", want, texts)
		}
	}
	// 点「等结果」整行（组头按钮）展开 → 显示真实等待项；再点收起。
	if err := tt.Click("等结果"); err != nil {
		t.Fatalf("点等结果组头失败: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, "SO-WAIT-1") {
		t.Errorf("展开等结果应显示等待项\n%s", opened)
	}
	if err := tt.Click("等结果"); err != nil {
		t.Fatalf("再点等结果组头失败: %v", err)
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "SO-WAIT-1") {
		t.Errorf("再点组头应收起等结果\n%s", strings.Join(tt.Texts(), "\n"))
	}
	// 组头行内「管理」按钮：打开管理抽屉，不把自动运行分组展开。
	if err := tt.Click("管理"); err != nil {
		t.Fatalf("点自动运行组头「管理」失败: %v", err)
	}
	tt.Frame()
	if !wb.autoManageOpen {
		t.Errorf("点「管理」应打开自动化管理抽屉")
	}
	if wb.showAuto {
		t.Errorf("点组头行内「管理」不应顺带展开自动运行分组")
	}
	wb.autoManageOpen = false
	tt.Frame()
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
