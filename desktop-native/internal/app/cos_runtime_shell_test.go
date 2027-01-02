package app

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// ---- 测试辅助 ----

// cosRTFaultAdapter 在 mock 适配器上按需注入读取失败（测四态错误/重试）。
type cosRTFaultAdapter struct {
	*cosRTMockAdapter
	inboxErr     error
	alertsErr    error
	dashboardErr error
	approvalErr  error
	receiptErr   error
	workItemErr  error
}

func (f *cosRTFaultAdapter) WorkItems() ([]cosRTWorkItemVM, error) {
	if f.inboxErr != nil {
		return nil, f.inboxErr
	}
	return f.cosRTMockAdapter.WorkItems()
}
func (f *cosRTFaultAdapter) WorkItem(id string) (*cosRTWorkItemVM, error) {
	if f.workItemErr != nil {
		return nil, f.workItemErr
	}
	return f.cosRTMockAdapter.WorkItem(id)
}
func (f *cosRTFaultAdapter) Alerts() ([]cosRTAlertVM, error) {
	if f.alertsErr != nil {
		return nil, f.alertsErr
	}
	return f.cosRTMockAdapter.Alerts()
}
func (f *cosRTFaultAdapter) Dashboard() (*cosRTDashboardVM, error) {
	if f.dashboardErr != nil {
		return nil, f.dashboardErr
	}
	return f.cosRTMockAdapter.Dashboard()
}
func (f *cosRTFaultAdapter) Approval(id string) (*cosRTApprovalVM, error) {
	if f.approvalErr != nil {
		return nil, f.approvalErr
	}
	return f.cosRTMockAdapter.Approval(id)
}
func (f *cosRTFaultAdapter) Receipt(id string) (*cosRTReceiptVM, error) {
	if f.receiptErr != nil {
		return nil, f.receiptErr
	}
	return f.cosRTMockAdapter.Receipt(id)
}

func cosRTDefaultActor() cosRTActor {
	return cosRTActor{UserID: "U-2001", Name: "运营负责人", Role: "owner"}
}

func cosRTTestStore(t *testing.T) (*cosRTStore, *cosRTMockAdapter) {
	t.Helper()
	cosUXCopyNote = ""
	m := NewCosRTMockAdapter()
	st := cosRTResetForTest(m, m.DefaultActor())
	return st, m
}

func cosRTTestRender(t *testing.T, w, h int, view func(c *ui.Context)) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(w)).Height(float32(h)).FillHeight().Children(func() {
			view(c)
		})
	}, w, h)
	tt.Frame()
	return tt
}

func cosRTTextAll(tt *ui.Tester) string { return strings.Join(tt.Texts(), "\n") }

func cosRTWantTexts(t *testing.T, tt *ui.Tester, wants ...string) {
	t.Helper()
	all := cosRTTextAll(tt)
	for _, want := range wants {
		if !strings.Contains(all, want) {
			t.Errorf("缺少文案 %q\n渲染文本：\n%s", want, all)
		}
	}
}

func cosRTNotWantTexts(t *testing.T, tt *ui.Tester, nots ...string) {
	t.Helper()
	all := cosRTTextAll(tt)
	for _, no := range nots {
		if strings.Contains(all, no) {
			t.Errorf("不应出现 %q\n渲染文本：\n%s", no, all)
		}
	}
}

func cosRTHasExact(tt *ui.Tester, want string) bool {
	for _, s := range tt.Texts() {
		if s == want {
			return true
		}
	}
	return false
}

func cosRTIndexText(tt *ui.Tester, want string) int {
	for i, s := range tt.Texts() {
		if s == want {
			return i
		}
	}
	return -1
}

// ---- 纯函数：状态词表 / 页签 / 计数 / 写状态四句 / H-23 状态 ----

func TestCosRTStatusLabelsAndTabs(t *testing.T) {
	cases := []struct{ status, label, tab string }{
		{cosRTStatusOpen, "待处理", cosRTTabTodo},
		{cosRTStatusTriaged, "已分诊", cosRTTabTodo},
		{cosRTStatusAnalyzing, "分析中", cosRTTabTodo},
		{cosRTStatusAwaitingApproval, "待审批", cosRTTabApproval},
		{cosRTStatusExecuting, "执行中", cosRTTabExecuting},
		{cosRTStatusVerifying, "待回读", cosRTTabVerifying},
		{cosRTStatusClosed, "已完成", cosRTTabDone},
		{cosRTStatusRejected, "已驳回", cosRTTabAbnormal},
		{cosRTStatusExpired, "已过期", cosRTTabAbnormal},
		{cosRTStatusEscalated, "已升级", cosRTTabAbnormal},
		{cosRTStatusFailed, "失败", cosRTTabAbnormal},
	}
	if len(cases) != 11 {
		t.Fatalf("11 态用例数 = %d", len(cases))
	}
	for _, c := range cases {
		if got := cosRTStatusLabel(c.status); got != c.label {
			t.Errorf("cosRTStatusLabel(%q) = %q, want %q", c.status, got, c.label)
		}
		if got := cosRTStatusTab(c.status); got != c.tab {
			t.Errorf("cosRTStatusTab(%q) = %q, want %q", c.status, got, c.tab)
		}
	}
	if got := cosRTStatusLabel("weird_status"); strings.Contains(got, "weird") || got != "状态待确认" {
		t.Errorf("未知状态不应露英文：%q", got)
	}
	if got := cosRTStatusNextStep(cosRTStatusFailed); !strings.Contains(got, "人工核验") {
		t.Errorf("failed next step = %q", got)
	}
	if got := cosRTReceiptStateLabel("unknown_reconcile"); got != "结果待核验（未确认成功）" {
		t.Errorf("unknown label = %q", got)
	}
	for _, st := range []string{"failed", "mismatch", "unknown"} {
		if got := cosRTReceiptStateLabel(st); strings.Contains(got, "已回读") || strings.Contains(got, "成功）") && !strings.Contains(got, "未确认成功") {
			t.Errorf("%s label must not look like success: %q", st, got)
		}
	}
	if cosRTReceiptStateLabel("mismatch") != "回读不符（失败）" || cosRTReceiptStateLabel("failed") != "失败" {
		t.Error("失败/回读不符文案不对")
	}
	if cosRTReceiptStateLabel("executing") == cosRTReceiptStateLabel("verified") {
		t.Error("处理中与已回读不能混")
	}
}

func TestCosRTInboxCountsOmitZeroForApprovalAndAbnormal(t *testing.T) {
	if got := cosRTInboxTabCountText(cosRTTabApproval, 0); got != "" {
		t.Errorf("待审批 0 应不画：%q", got)
	}
	if got := cosRTInboxTabCountText(cosRTTabAbnormal, 0); got != "" {
		t.Errorf("异常 0 应不画：%q", got)
	}
	if got := cosRTInboxTabCountText(cosRTTabTodo, 0); got != "0" {
		t.Errorf("待办 0 显示真实数：%q", got)
	}
	if got := cosRTInboxTabCountText(cosRTTabApproval, 2); got != "2" {
		t.Errorf("待审批 2 = %q", got)
	}
	items := []cosRTWorkItemVM{
		{ID: "WI-1", Status: cosRTStatusOpen},
		{ID: "WI-2", Status: cosRTStatusAwaitingApproval},
		{ID: "WI-3", Status: cosRTStatusFailed},
		{ID: "WI-4", Status: cosRTStatusOpen, Type: "alert", AlertLevel: "L0"},
	}
	counts := cosRTInboxCounts(items)
	if counts[cosRTTabTodo] != 1 || counts[cosRTTabApproval] != 1 || counts[cosRTTabAbnormal] != 1 {
		t.Fatalf("counts = %+v", counts)
	}
	if got := cosRTInboxCounts(items)[cosRTTabTodo]; got != 1 {
		t.Errorf("L0 应排除，todo=%d", got)
	}
}

func TestCosRTWriteStatusFourSentencesAndH23Labels(t *testing.T) {
	want := map[string]string{
		"pending_approval": "已批准：已生成业务动作审批，待执行与源端回读",
		"replayed":         "已批准：对应业务动作审批已存在（未重复创建），待执行与源端回读",
		"not_wired":        "已批准：仅记录决定，该动作尚未接写口，未写源端",
		"":                 "已批准（未返回写状态，请以审批/回读结果为准）",
	}
	for k, v := range want {
		if got := cosRTWriteStatusText(k); got != v {
			t.Errorf("write_status %q = %q, want %q", k, got, v)
		}
	}
	if strings.Contains(cosRTWriteStatusText("not_wired"), "源端已刷新") {
		t.Error("not_wired 不得写源端已刷新")
	}
	for _, bad := range []string{"executing", "confirmed", "rejected", "expired", "failed_rejected", "failed_readback", "unknown_reconcile", "bogus"} {
		if strings.Contains(cosRTH23StateLabel(bad), "源端已刷新") {
			t.Errorf("H23 状态不得写成源端已刷新：%s", bad)
		}
	}
	if got := cosRTH23StateLabel("failed_readback"); !strings.Contains(got, "失败") || !strings.Contains(got, "熔断") {
		t.Errorf("failed_readback = %q", got)
	}
	if got := cosRTH23StateLabel("unknown_reconcile"); !strings.Contains(got, "待核验") || !strings.Contains(got, "未确认成功") {
		t.Errorf("unknown_reconcile = %q", got)
	}
}

func TestCosRTDeepLinkParseAndFilterRoundTrip(t *testing.T) {
	for raw, want := range map[string]struct{ kind, id string }{
		"#/work-item/WI-20270102-001": {"workitem", "WI-20270102-001"},
		"#/approval/APV-20270102-001": {"approval", "APV-20270102-001"},
		"#/alert/AL-20270102-001":     {"alert", "AL-20270102-001"},
		"#/receipt/RC-20270102-001":   {"receipt", "RC-20270102-001"},
		"?open=workitem&id=WI-9":      {"workitem", "WI-9"},
		"?open=approval&id=APV-9":     {"approval", "APV-9"},
		"?open=alert&id=AL-9":         {"alert", "AL-9"},
		"?open=receipt&id=RC-9":       {"receipt", "RC-9"},
	} {
		got, ok := cosRTDeepLinkParse(raw)
		if !ok || got.Kind != want.kind || got.ID != want.id {
			t.Errorf("parse(%q) = %+v ok=%v", raw, got, ok)
		}
	}
	for _, bad := range []string{"", "#/nope", "#/work-item/", "https://x/y", "#/work-item/a/b"} {
		if _, ok := cosRTDeepLinkParse(bad); ok {
			t.Errorf("应拒绝深链 %q", bad)
		}
	}
	f := cosRTInboxFilter{Tab: cosRTTabAbnormal, City: "青岛", Type: "alert", Priority: "1", Source: "ops_alert", Owner: "运营经理", Overdue: "1", Query: "DP-2027", View: "我的视图 1"}
	q := cosRTInboxFilterQuery(f)
	u, err := url.ParseQuery(q)
	if err != nil {
		t.Fatal(err)
	}
	got := cosRTInboxFilterFromValues(func(k string) string { return u.Get(k) })
	if got != f {
		t.Fatalf("filter round trip = %+v, want %+v", got, f)
	}
	link, ok := cosRTDeepLinkParse("#/work-inbox?" + q)
	if !ok || link.Kind != "inbox" || link.Filter != f {
		t.Fatalf("inbox link parse = %+v ok=%v", link, ok)
	}
	if got := (cosRTDeepLink{Kind: "workitem", ID: "WI-1"}).Hash(); got != "#/work-item/WI-1" {
		t.Errorf("hash = %q", got)
	}
	if got := (cosRTDeepLink{Kind: "alert"}).Hash(); got != "" {
		t.Errorf("空 alert hash = %q", got)
	}
	// WASM replaceState 的 query 清理（纯函数）：只清统一 Runtime 深链，不动控制台 ?open=platform-admin
	for in, want := range map[string]string{
		"?open=approval&id=APV-1":            "",
		"?open=approval&id=APV-1&tenant=x":   "?tenant=x",
		"?open=runtime&tab=abnormal&city=青岛": "",
		"?open=platform-admin&tenant=T-1":    "?open=platform-admin&tenant=T-1",
		"?foo=bar":                           "?foo=bar",
		"":                                   "",
	} {
		if got := cosRTStripDeepLinkQuery(in); got != want {
			t.Errorf("cosRTStripDeepLinkQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCosRTDockWriteDetection(t *testing.T) {
	for _, s := range []string{"帮我确认卸货", "确认一下这单", "请派车吧", "把任务换车", "审批通过", "批量取消任务", "帮我打开开关", "直接执行", "帮我驳回", "帮我取消", "把开关打开"} {
		if !cosRTDockLooksLikeWrite(s) {
			t.Errorf("应识别为写请求：%q", s)
		}
	}
	for _, s := range []string{"为什么这个任务还没卸货？", "换车怎么操作？", "什么是确认卸货", "今天最急的几单？", "是不是已经确认了", ""} {
		if cosRTDockLooksLikeWrite(s) {
			t.Errorf("不应识别为写请求：%q", s)
		}
	}
}

// ---- 收件箱：四态 / 筛选 / 返回保留 / 只读 ----

func TestCosRTInboxNormalAndL0Hidden(t *testing.T) {
	st, _ := cosRTTestStore(t)
	st.OpenInbox()
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTInboxView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "统一工作收件箱", "本地只读样例", "待卸货超时：任务 DP-20270102-0001",
		"待审批", "异常", "执行中", "待回读", "已完成", "证据 3 条", "下一步：等待只读取证与分析")
	cosRTNotWantTexts(t, tt, "L0 静默空跑记录", "READONLY_FORBIDDEN")
	// L0 不进收件箱：数据断言（非空操作）+ 渲染断言
	foundL0 := false
	for _, w := range st.Inbox.Data {
		if w.ID == "WI-20270102-L0" {
			foundL0 = true
			if cosRTInboxEligible(w) {
				t.Error("L0 工作项不应通过收件箱准入")
			}
			for _, tab := range []string{cosRTTabTodo, cosRTTabApproval, cosRTTabAbnormal, cosRTTabExecuting, cosRTTabVerifying, cosRTTabDone} {
				if cosRTInboxMatch(w, cosRTInboxFilter{Tab: tab}) {
					t.Errorf("L0 工作项不应匹配收件箱页签 %q", tab)
				}
			}
		}
	}
	if !foundL0 {
		t.Fatal("fixture 应包含 L0 样例以验证准入过滤")
	}
	if counts := cosRTInboxCounts(st.Inbox.Data); counts[cosRTTabTodo] != 1 {
		t.Errorf("counts 不应计入 L0：%+v", counts)
	}
	if strings.Contains(cosRTTextAll(tt), "L0 静默空跑记录") {
		t.Fatal("L0 工作项不应出现在收件箱")
	}
}

func TestCosRTInboxFourStates(t *testing.T) {
	// 1) 加载态：不把加载中当 0/空
	st, _ := cosRTTestStore(t)
	st.Inbox = cosRTInboxState{Loading: true, Filter: cosRTInboxFilter{Tab: cosRTTabTodo}}
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTInboxView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "正在读取工作项队列", "加载中不代表 0 条")
	cosRTNotWantTexts(t, tt, "当前没有待办", "筛选没有结果")

	// 2) 空态（确实没有）
	st.Inbox = cosRTInboxState{Loaded: true, Data: nil, Filter: cosRTInboxFilter{Tab: cosRTTabTodo}.Normalized()}
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTInboxView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "当前没有待办", "确实没有待处理的工作项")

	// 3) 筛选无结果 → 清除筛选
	st, _ = cosRTTestStore(t)
	st.OpenInbox()
	st.SetFilter(cosRTInboxFilter{Tab: cosRTTabTodo, City: "烟台"}.Normalized())
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTInboxView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "筛选没有结果", "清除筛选")
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatalf("click 清除筛选: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "待卸货超时：任务 DP-20270102-0001")
	if st.Inbox.Filter.AnyFilter() {
		t.Fatalf("清除筛选后仍有筛选：%+v", st.Inbox.Filter)
	}

	// 4) 错误态 + 重试（错误中文 + 不冒充空数据）
	m := NewCosRTMockAdapter()
	fault := &cosRTFaultAdapter{cosRTMockAdapter: m, inboxErr: errors.New("平台暂不可用")}
	st = cosRTResetForTest(fault, cosRTDefaultActor())
	st.OpenInbox()
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTInboxView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "读取工作项失败", "平台暂不可用", "重试")
	cosRTNotWantTexts(t, tt, "当前没有待办", "筛选没有结果")
	fault.inboxErr = nil
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "待卸货超时：任务 DP-20270102-0001")
}

func TestCosRTInboxFiltersTabsSavedViewAndReturn(t *testing.T) {
	st, _ := cosRTTestStore(t)
	st.OpenInbox()
	var replaced []string
	oldHook := cosWebReplaceHashHook
	cosWebReplaceHashHook = func(h string) { replaced = append(replaced, h) }
	t.Cleanup(func() { cosWebReplaceHashHook = oldHook })

	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTInboxView(c, themeLightForTest(), st) })
	// 切到待审批页签
	if err := tt.Click("待审批"); err != nil {
		t.Fatalf("click 待审批: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "卸货确认待审批：DP-20270102-0002")
	cosRTNotWantTexts(t, tt, "待卸货超时：任务 DP-20270102-0001")

	// 执行中页签 + 城市筛选
	if err := tt.Click("执行中"); err != nil {
		t.Fatalf("click 执行中: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "改任务：DP-20270102-0003 改期到下午")
	if err := tt.Click("城市 青岛"); err != nil {
		t.Fatalf("click 城市 青岛: %v", err)
	}
	tt.Frame()
	cosRTNotWantTexts(t, tt, "改任务：DP-20270102-0003")
	if err := tt.Click("城市 廊坊"); err != nil {
		t.Fatalf("click 城市 廊坊: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "改任务：DP-20270102-0003 改期到下午")
	cosRTNotWantTexts(t, tt, "待卸货超时：任务 DP-20270102-0001")
	// 保存当前筛选（仅本机）
	if err := tt.Click("保存当前筛选"); err != nil {
		t.Fatalf("click 保存当前筛选: %v", err)
	}
	tt.Frame()
	if vs := st.SavedViews(); len(vs) != 1 || vs[0].Filter.City != "廊坊" || vs[0].Filter.Tab != cosRTTabExecuting {
		t.Fatalf("saved views = %+v", vs)
	}
	cosRTWantTexts(t, tt, "视图：我的视图 1")
	// 清筛选后点保存视图可复原
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatalf("click 清除筛选: %v", err)
	}
	tt.Frame()
	if err := tt.Click("视图：我的视图 1"); err != nil {
		t.Fatalf("click saved view: %v", err)
	}
	tt.Frame()
	if st.Inbox.Filter.City != "廊坊" || st.Inbox.Filter.View != "我的视图 1" {
		t.Fatalf("apply saved view filter = %+v", st.Inbox.Filter)
	}
	// 类型 + 搜索（DP 任务号）
	st.SetFilter(cosRTInboxFilter{Tab: cosRTTabTodo, Type: "alert", Query: "DP-20270102-0001"}.Normalized())
	tt.Frame()
	cosRTWantTexts(t, tt, "待卸货超时：任务 DP-20270102-0001")
	cosRTNotWantTexts(t, tt, "改任务：DP-20270102-0003")

	// 返回保留筛选/选中：同一壳覆盖层（不跳页）
	st.SetFilter(cosRTInboxFilter{Tab: cosRTTabTodo, City: "青岛"}.Normalized())
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	if err := tt.Click("待卸货超时：任务 DP-20270102-0001"); err != nil {
		t.Fatalf("click row: %v", err)
	}
	tt.Frame()
	if st.Detail.Item == nil || st.Detail.Item.ID != "WI-20270102-001" {
		t.Fatalf("row click did not open detail: %+v", st.Detail.Item)
	}
	cosRTWantTexts(t, tt, "工作项详情")
	if err := tt.Click("返回收件箱"); err != nil {
		t.Fatalf("click 返回收件箱: %v", err)
	}
	tt.Frame()
	if st.Inbox.Filter.City != "青岛" || st.Inbox.Filter.Tab != cosRTTabTodo {
		t.Fatalf("返回后筛选丢失：%+v", st.Inbox.Filter)
	}
	cosRTWantTexts(t, tt, "统一工作收件箱", "待卸货超时：任务 DP-20270102-0001")
	// 滚动保留：先塞多行让列表可滚动，记录位置，打开详情再返回不变
	for i := 0; i < 60; i++ {
		w := st.Inbox.Data[0]
		w.ID = "WI-20270102-BATCH-" + itoa(i)
		w.Title = "批量样例工作项 " + itoa(i)
		st.Inbox.Data = append(st.Inbox.Data, w)
	}
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	st.Inbox.Scroll.Y = 120
	tt.Frame()
	y := st.Inbox.Scroll.Y
	if y <= 0 {
		t.Fatalf("列表应可滚动（多个工作项）：%+v", st.Inbox.Scroll)
	}
	st.OpenWorkItem("WI-20270102-001")
	tt.Frame()
	cosRTWantTexts(t, tt, "工作项详情")
	if err := tt.Click("返回收件箱"); err != nil {
		t.Fatalf("click 返回收件箱2: %v", err)
	}
	tt.Frame()
	if st.Inbox.Scroll.Y != y {
		t.Fatalf("返回后滚动变化：got %v want %v", st.Inbox.Scroll.Y, y)
	}
	if st.Inbox.Filter.City != "青岛" {
		t.Fatalf("返回后筛选丢失2：%+v", st.Inbox.Filter)
	}
	// 筛选变化同步 URL hash（replaceState，不跳页）
	found := false
	for _, h := range replaced {
		if strings.Contains(h, "#/work-inbox?") && strings.Contains(h, "city=") {
			found = true
		}
	}
	if !found {
		t.Errorf("筛选未同步 URL hash：%v", replaced)
	}
}

func TestCosRTInboxViewerReadonly(t *testing.T) {
	st, _ := cosRTTestStore(t)
	cosRTResetForTest(st.adapter, cosRTActor{UserID: "U-VIEW", Name: "只读账号", Role: "viewer", Viewer: true})
	st = cosRTSt
	st.OpenInbox()
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTInboxView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "只读账号：等待有审批权限的人处理")
	cosRTNotWantTexts(t, tt, "批准", "驳回", "确认卸货")
}
