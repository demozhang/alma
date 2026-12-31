package app

// 通知已读语义（2026-12-31 方案 A）守卫：
// 进入通知分区不写已读；展开/动作/每卡按钮只标该条；顶部「全部标为已读」清零且重进不回弹；
// 租户隔离；空态不显示未读文案。已读只写本地记忆（cosReadsGet），不涉及后端写接口。

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosMentionsUnreadTestSetup(t *testing.T, tenant string, items []cosMention) (*cosPanel, string) {
	t.Helper()
	oldR, oldM, oldT, oldA := cosReadsSt, cosmentionsSt, cosMessageTodosSt, cosapprUISt
	t.Cleanup(func() { cosReadsSt, cosmentionsSt, cosMessageTodosSt, cosapprUISt = oldR, oldM, oldT, oldA })
	readsPath := filepath.Join(t.TempDir(), "reads.json")
	cosReadsSt = &cosReadsStore{path: readsPath, reads: map[string][]string{}}
	cosmentionsSt = &cosmentionsState{tenant: tenant, data: &cosMentionsResp{Items: items, Count: len(items)}}
	cosMessageTodosSt = &cosMessageTodosState{tenant: tenant, data: &cosMessageTodosResp{Items: nil, Count: 0}}
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.tenant = tenant
	panel := cosRoleHomeTestPanel(c)
	panel.section = cosSecInbox // 只验证已读语义，点「对话」不触发跨分区刷新
	return panel, readsPath
}

func cosMentionsUnreadRender(a *App, panel *cosPanel) *ui.Tester {
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(800).Children(func() {
			a.cosmentionsContent(c, panel, themeLightForTest())
		})
	}, 920, 820)
	tt.Frame()
	return tt
}

func cosMentionsUnreadTestItems() []cosMention {
	return []cosMention{
		{ID: "M1", Sender: "张三", Channel: "ops", CreatedAt: "2026-12-31T00:00:00Z", Text: "短消息一"},
		{ID: "M2", Sender: "李四", Channel: "ops", CreatedAt: "2026-12-31T00:01:00Z", Text: "短消息二"},
	}
}

func TestCosMentionsEnterDoesNotMarkRead(t *testing.T) {
	panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", cosMentionsUnreadTestItems())
	tt := cosMentionsUnreadRender(&App{}, panel)
	if got := len(cosReadsGet().readsFor("TEN-X")); got != 0 {
		t.Fatalf("进入通知分区不应写本地已读，实际已读 %d 条", got)
	}
	if got := cosMentionsUnread(panel); got != 2 {
		t.Fatalf("进入后未读数 = %d，want 2", got)
	}
	if got := cosNavItemBadge(panel, cosSecMentions); got != 2 {
		t.Fatalf("进入后侧栏未读角标 = %d，want 2", got)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"未读 2 条", "展开或操作后标记已读", "仅本机记录", "全部标为已读", "拉到 2 条 @ 你的提及",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("顶部缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "打开本区即算已读") {
		t.Errorf("不应再宣称打开本区即已读\n%s", texts)
	}
	if _, ok := tt.Find("标为已读"); !ok {
		t.Errorf("未读条目应显示每卡「标为已读」\n%s", texts)
	}
}

func TestCosMentionsExpandMarksOnlyThatRead(t *testing.T) {
	items := []cosMention{
		{ID: "M1", Sender: "张三", Channel: "ops", CreatedAt: "2026-12-31T00:00:00Z", Text: "长消息一：" + strings.Repeat("甲", 80)},
		{ID: "M2", Sender: "李四", Channel: "ops", CreatedAt: "2026-12-31T00:01:00Z", Text: "长消息二：" + strings.Repeat("乙", 80)},
	}
	panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", items)
	a := &App{}
	tt := cosMentionsUnreadRender(a, panel)
	if err := tt.Click("展开全文"); err != nil {
		t.Fatalf("展开第一条失败：%v", err)
	}
	tt.Frame()
	if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M1" {
		t.Fatalf("展开第一条后本地已读 = %v，want [M1]", got)
	}
	if got := cosMentionsUnread(panel); got != 1 {
		t.Fatalf("展开第一条后未读数 = %d，want 1", got)
	}
	if got := cosNavItemBadge(panel, cosSecMentions); got != 1 {
		t.Fatalf("展开第一条后侧栏角标 = %d，want 1", got)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "未读 1 条") {
		t.Errorf("展开第一条后顶部未读文案未更新\n%s", texts)
	}
	if _, ok := tt.Find("展开全文"); !ok {
		t.Errorf("第二条应仍可展开\n%s", texts)
	}
	if _, ok := tt.Find("标为已读"); !ok {
		t.Errorf("第二条仍为未读，应仍可标为已读\n%s", texts)
	}

	if err := tt.Click("展开全文"); err != nil {
		t.Fatalf("展开第二条失败：%v", err)
	}
	tt.Frame()
	if got := cosMentionsUnread(panel); got != 0 {
		t.Fatalf("两条都展开后未读数 = %d，want 0", got)
	}
	if got := cosNavItemBadge(panel, cosSecMentions); got != 0 {
		t.Fatalf("两条都展开后侧栏角标 = %d，want 0", got)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "全部已读 ✓") || !strings.Contains(texts, "仅本机记录") {
		t.Errorf("0 未读应有明确状态（全部已读 + 仅本机记录）\n%s", texts)
	}
	if strings.Contains(texts, "未读 0 条") {
		t.Errorf("0 未读不应显示「未读 0 条」\n%s", texts)
	}
	if _, ok := tt.Find("全部标为已读"); ok {
		t.Errorf("0 未读不应显示「全部标为已读」\n%s", texts)
	}
	if _, ok := tt.Find("标为已读"); ok {
		t.Errorf("0 未读不应显示每卡「标为已读」\n%s", texts)
	}
}

func TestCosMentionsChatActionMarksOnlyThatRead(t *testing.T) {
	panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", cosMentionsUnreadTestItems())
	cosWBSessionTestPath(t)
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	tt := cosMentionsUnreadRender(a, panel)
	if err := tt.Click("对话"); err != nil {
		t.Fatalf("点第一条「对话」失败：%v", err)
	}
	tt.Frame()
	if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M1" {
		t.Fatalf("点第一条对话后本地已读 = %v，want [M1]", got)
	}
	if wb.notice == nil || wb.notice.ID != "M1" {
		t.Fatalf("点对话应仍打开该条通知上下文，notice=%+v", wb.notice)
	}
	if got := cosMentionsUnread(panel); got != 1 {
		t.Fatalf("点第一条对话后未读数 = %d，want 1", got)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "未读 1 条") {
		t.Errorf("点对话后顶部未读文案未更新\n%s", texts)
	}
}

func TestCosMentionsOrderChipMarksReadBeforeLeaving(t *testing.T) {
	items := []cosMention{
		{ID: "M1", Sender: "张三", Channel: "orders", CreatedAt: "2026-12-31T00:00:00Z", Text: "单号 2614982635727426-01 这单我看一下"},
		{ID: "M2", Sender: "李四", Channel: "orders", CreatedAt: "2026-12-31T00:01:00Z", Text: "另一条消息"},
	}
	panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", items)
	oldOrders, oldOC := cosordersSt, cosOCSt
	t.Cleanup(func() { cosordersSt, cosOCSt = oldOrders, oldOC })
	cosordersSt = &cosordersState{board: &cosOrdersBoard{TenantID: "TEN-X"}}
	a := &App{}
	tt := cosMentionsUnreadRender(a, panel)
	if err := tt.Click("查订单 2614982635727426-01"); err != nil {
		t.Fatalf("点查订单失败：%v", err)
	}
	tt.Frame()
	if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M1" {
		t.Fatalf("点查订单应先标记该条已读，实际已读 = %v", got)
	}
	if got := cosMentionsUnread(panel); got != 1 {
		t.Fatalf("点查订单后未读数 = %d，want 1", got)
	}
	if panel.section != cosSecOrders {
		t.Errorf("点查订单应切到订单分区，section = %q", panel.section)
	}
	if oc := cosOCGetState(); oc.list == nil || oc.list.q != "2614982635727426-01" {
		t.Errorf("订单中心应带入单号查询，list = %+v", oc.list)
	}
}

func TestCosMentionsPerCardAndMarkAllReadPersist(t *testing.T) {
	panel, readsPath := cosMentionsUnreadTestSetup(t, "TEN-X", cosMentionsUnreadTestItems())
	a := &App{}
	tt := cosMentionsUnreadRender(a, panel)
	if err := tt.Click("标为已读"); err != nil {
		t.Fatalf("点第一条每卡「标为已读」失败：%v", err)
	}
	tt.Frame()
	if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M1" {
		t.Fatalf("每卡标为已读后本地已读 = %v，want [M1]", got)
	}
	if got := cosMentionsUnread(panel); got != 1 {
		t.Fatalf("每卡标为已读后未读数 = %d，want 1", got)
	}
	if got := cosNavItemBadge(panel, cosSecMentions); got != 1 {
		t.Fatalf("每卡标为已读后侧栏角标 = %d，want 1", got)
	}

	if err := tt.Click("全部标为已读"); err != nil {
		t.Fatalf("点「全部标为已读」失败：%v", err)
	}
	tt.Frame()
	if got := cosReadsGet().readsFor("TEN-X"); len(got) != 2 {
		t.Fatalf("全部标为已读后本地已读 = %v，want 2 条", got)
	}
	if got := cosMentionsUnread(panel); got != 0 {
		t.Fatalf("全部标为已读后未读数 = %d，want 0", got)
	}
	if got := cosNavItemBadge(panel, cosSecMentions); got != 0 {
		t.Fatalf("全部标为已读后侧栏角标 = %d，want 0", got)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "全部已读 ✓") {
		t.Errorf("全部标为已读后应显示全部已读状态\n%s", texts)
	}
	if _, ok := tt.Find("全部标为已读"); ok {
		t.Errorf("全部已读后不应再显示「全部标为已读」\n%s", texts)
	}

	// 模拟重启/重进：从同一文件重新读本地已读记忆，再渲染通知页，不应回弹。
	reloaded := &cosReadsStore{path: readsPath, reads: map[string][]string{}}
	reloaded.load()
	if got := reloaded.readsFor("TEN-X"); len(got) != 2 {
		t.Fatalf("已读记忆未落盘往返，got %v", got)
	}
	cosReadsSt = reloaded
	tt2 := cosMentionsUnreadRender(a, panel)
	texts = strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(texts, "全部已读 ✓") {
		t.Errorf("重进通知页不应回弹未读\n%s", texts)
	}
	if strings.Contains(texts, "未读 ") {
		t.Errorf("重进后不应再出现未读文案\n%s", texts)
	}
	if got := cosMentionsUnread(panel); got != 0 {
		t.Fatalf("重进后未读数 = %d，want 0", got)
	}
	if got := cosNavItemBadge(panel, cosSecMentions); got != 0 {
		t.Fatalf("重进后侧栏角标 = %d，want 0", got)
	}
}

func TestCosMentionsReadsIsolatedByTenant(t *testing.T) {
	items := cosMentionsUnreadTestItems()
	panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", items)
	a := &App{}
	tt := cosMentionsUnreadRender(a, panel)
	if err := tt.Click("全部标为已读"); err != nil {
		t.Fatalf("TEN-X 全部标为已读失败：%v", err)
	}
	tt.Frame()
	if got := len(cosReadsGet().readsFor("TEN-X")); got != 2 {
		t.Fatalf("TEN-X 已读 = %d 条，want 2", got)
	}

	// 切到 TEN-Y，列表里出现相同 id：仍是未读，TEN-X 的已读不被改写。
	panel.client.tenant = "TEN-Y"
	cosmentionsSt = &cosmentionsState{tenant: "TEN-Y", data: &cosMentionsResp{Items: items, Count: len(items)}}
	cosMessageTodosSt = &cosMessageTodosState{tenant: "TEN-Y", data: &cosMessageTodosResp{Items: nil, Count: 0}}
	tt2 := cosMentionsUnreadRender(a, panel)
	if got := len(cosReadsGet().readsFor("TEN-Y")); got != 0 {
		t.Fatalf("换租户后不应继承旧租户已读，实际 %d 条", got)
	}
	if got := cosMentionsUnread(panel); got != 2 {
		t.Fatalf("换租户后未读数 = %d，want 2", got)
	}
	if got := cosNavItemBadge(panel, cosSecMentions); got != 2 {
		t.Fatalf("换租户后侧栏角标 = %d，want 2", got)
	}
	if texts := strings.Join(tt2.Texts(), "\n"); !strings.Contains(texts, "未读 2 条") {
		t.Errorf("换租户后顶部应显示未读 2 条\n%s", texts)
	}
	if got := len(cosReadsGet().readsFor("TEN-X")); got != 2 {
		t.Fatalf("TEN-X 已读被换租户影响，实际 %d 条", got)
	}

	// TEN-Y 单条标记后只增 TEN-Y，TEN-X 不变。
	if err := tt2.Click("标为已读"); err != nil {
		t.Fatalf("TEN-Y 每卡标为已读失败：%v", err)
	}
	tt2.Frame()
	if got := cosReadsGet().readsFor("TEN-Y"); len(got) != 1 || got[0] != "M1" {
		t.Fatalf("TEN-Y 已读 = %v，want [M1]", got)
	}
	if got := len(cosReadsGet().readsFor("TEN-X")); got != 2 {
		t.Fatalf("TEN-X 已读不应被 TEN-Y 改动，实际 %d 条", got)
	}
	if got := cosMentionsUnread(panel); got != 1 {
		t.Fatalf("TEN-Y 单条标记后未读数 = %d，want 1", got)
	}
}

func TestCosMentionsEmptyStateStaysClean(t *testing.T) {
	panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", nil)
	tt := cosMentionsUnreadRender(&App{}, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "没有 @ 你的消息 ✓") {
		t.Fatalf("空态应保留「没有 @ 你的消息 ✓」\n%s", texts)
	}
	for _, unwanted := range []string{"未读", "全部标为已读", "仅本机记录", "标为已读"} {
		if strings.Contains(texts, unwanted) {
			t.Errorf("空态不应显示 %q\n%s", unwanted, texts)
		}
	}
	if got := len(cosReadsGet().readsFor("TEN-X")); got != 0 {
		t.Fatalf("空态不应写已读，实际 %d 条", got)
	}
	if got := cosMentionsUnread(panel); got != 0 {
		t.Fatalf("空态未读数 = %d，want 0", got)
	}
}

func TestCosMentionsAgentDigestExpandMarksRead(t *testing.T) {
	digestText := "🤖 履约值班 Agent · 待办催办 · 2026-12-30\n需要你处理：\n" +
		"• 单号 SO-1 · 任务：R5 缺客户名补录流程 · 当前：运营核对并补客户名 · 下一步：点「已核对并提交」\n" +
		"怎么处理：打开承诺 OS →「我的工作」→「待你处理·拍板」按单号找任务"
	items := []cosMention{
		{ID: "M1", Sender: "履约值班 Agent", Channel: "orders", CreatedAt: "2026-12-30T03:40:00Z", Text: digestText},
		{ID: "M2", Sender: "李四", Channel: "orders", CreatedAt: "2026-12-31T00:01:00Z", Text: "普通消息"},
	}
	panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", items)
	a := &App{}
	tt := cosMentionsUnreadRender(a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "查看通知原文") {
		t.Fatalf("机器人摘要卡未按结构化正文渲染\n%s", texts)
	}
	if err := tt.Click("查看通知原文"); err != nil {
		t.Fatalf("点「查看通知原文」失败：%v", err)
	}
	tt.Frame()
	if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M1" {
		t.Fatalf("展开通知原文后本地已读 = %v，want [M1]", got)
	}
	if got := cosMentionsUnread(panel); got != 1 {
		t.Fatalf("展开通知原文后未读数 = %d，want 1", got)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "收起通知原文") || !strings.Contains(texts, "怎么处理：打开承诺 OS") {
		t.Errorf("查看通知原文应展开该条全文\n%s", texts)
	}
}

func TestCosMentionFinanceDigestActionsMarkRead(t *testing.T) {
	mkItems := func() []cosMention {
		return []cosMention{{
			ID: "M-DIG", Sender: "财务对账助手", Channel: "finance",
			Text:      "财务日报原文（通知列表不铺全文）",
			CreatedAt: "2026-12-30T09:00:00+08:00", Digest: cosDigestTestFull(),
		}}
	}
	renderCard := func(panel *cosPanel, it cosMention) *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(700).Children(func() {
				(&App{}).cosFinanceDigestCard(c, panel, themeLightForTest(), "mention-"+it.ID, it.Digest, &it)
			})
		}, 1020, 720)
		tt.Frame()
		return tt
	}

	t.Run("查看完整底稿", func(t *testing.T) {
		cosDigestTestReset(t)
		items := mkItems()
		panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", items)
		tt := renderCard(panel, items[0])
		if _, ok := tt.Find("标为已读"); !ok {
			t.Fatalf("未读财务日报卡应显示每卡「标为已读」\n%s", strings.Join(tt.Texts(), "\n"))
		}
		if err := tt.Click("查看完整底稿"); err != nil {
			t.Fatalf("点查看完整底稿失败：%v", err)
		}
		tt.Frame()
		if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M-DIG" {
			t.Fatalf("查看完整底稿后本地已读 = %v，want [M-DIG]", got)
		}
		if got := cosMentionsUnread(panel); got != 0 {
			t.Fatalf("查看完整底稿后未读数 = %d，want 0", got)
		}
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "一分钟看板") {
			t.Errorf("查看完整底稿仍应打开抽屉\n%s", texts)
		}
		if _, ok := tt.Find("标为已读"); ok {
			t.Errorf("已读后财务日报卡不应再显示每卡「标为已读」\n%s", texts)
		}
	})

	t.Run("每卡标为已读", func(t *testing.T) {
		cosDigestTestReset(t)
		items := mkItems()
		panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", items)
		tt := renderCard(panel, items[0])
		if err := tt.Click("标为已读"); err != nil {
			t.Fatalf("点财务日报卡「标为已读」失败：%v", err)
		}
		tt.Frame()
		if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M-DIG" {
			t.Fatalf("标为已读后本地已读 = %v，want [M-DIG]", got)
		}
		if got := cosMentionsUnread(panel); got != 0 {
			t.Fatalf("标为已读后未读数 = %d，want 0", got)
		}
		if texts := strings.Join(tt.Texts(), "\n"); strings.Contains(texts, "一分钟看板") {
			t.Errorf("标为已读不应顺带打开完整底稿抽屉\n%s", texts)
		}
	})

	t.Run("看规则任务先标读再跳", func(t *testing.T) {
		cosDigestTestReset(t)
		cosboardSt = &cosboardState{fetching: true}
		items := mkItems()
		panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", items)
		tt := renderCard(panel, items[0])
		if err := tt.Click("看 R2 任务"); err != nil {
			t.Fatalf("点看 R2 任务失败：%v", err)
		}
		tt.Frame()
		if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M-DIG" {
			t.Fatalf("跳规则任务后本地已读 = %v，want [M-DIG]", got)
		}
		if panel.section != cosSecBoard {
			t.Errorf("看 R2 任务应切到流程看板，section = %q", panel.section)
		}
	})

	t.Run("对话", func(t *testing.T) {
		cosDigestTestReset(t)
		items := mkItems()
		panel, _ := cosMentionsUnreadTestSetup(t, "TEN-X", items)
		cosWBSessionTestPath(t)
		_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
		tt := renderCard(panel, items[0])
		if err := tt.Click("对话"); err != nil {
			t.Fatalf("点财务日报卡「对话」失败：%v", err)
		}
		tt.Frame()
		if got := cosReadsGet().readsFor("TEN-X"); len(got) != 1 || got[0] != "M-DIG" {
			t.Fatalf("点对话后本地已读 = %v，want [M-DIG]", got)
		}
		if wb.notice == nil || wb.notice.ID != "M-DIG" {
			t.Fatalf("点对话应仍打开该条财务日报上下文，notice=%+v", wb.notice)
		}
	})
}
