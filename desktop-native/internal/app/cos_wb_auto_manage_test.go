package app

// 右栏「自动化」→「管理」不再跳旧的「设置/自动化规则」页：
// 打开工作台内抽屉，直接用右栏已拉到真值的规则渲染 CRUD；不切换 section。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosWBAutoManageSeed(t *testing.T, rules []cosAutomationRule) {
	t.Helper()
	oldExec, oldAuto := cosWBExecSt, cosAutomationsSt
	t.Cleanup(func() { cosWBExecSt, cosAutomationsSt = oldExec, oldAuto })
	cosWBExecSt = &cosWBExecState{
		tenant: "TEN-WI", rulesDone: true, apDone: true, patrolDone: true,
		rules: rules, ap: &cosAutopilotStatus{}, patrol: &cosOrderPatrolLatest{},
	}
	cosAutomationsSt = &cosAutomationsState{}
}

func TestCosWBAutoManageOpensInWorkbenchNotOldPage(t *testing.T) {
	rules := []cosAutomationRule{
		{ID: "auto-1", Name: "订单异常值班", SourceType: "channel", SourceID: "orders", TriggerType: "keyword", Enabled: true},
		{ID: "auto-2", Name: "日报催办", SourceType: "channel", SourceID: "orders", TriggerType: "schedule.cron", Enabled: true},
	}
	cosWBAutoManageSeed(t, rules)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wba-", section: cosSecInbox}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("管理"); err != nil {
		t.Fatalf("点自动化「管理」失败：%v", err)
	}
	tt.Frame()
	if panel.section != cosSecInbox {
		t.Fatalf("点管理不应跳离工作台：section=%q", panel.section)
	}
	if !wb.autoManageOpen {
		t.Fatal("点管理应打开工作台内管理抽屉")
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"自动化管理", "自动化规则 · 2 条", "订单异常值班", "日报催办", "关闭"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("工作台内自动化管理缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "服务暂时不可用") {
		t.Fatalf("复用右栏真值后不应再出现旧页服务报错\n%s", texts)
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("关闭自动化管理失败：%v", err)
	}
	tt.Frame()
	if wb.autoManageOpen {
		t.Fatal("关闭后抽屉应收起")
	}
}

func TestCosWBAutoManagePrimesRulesFromRightRail(t *testing.T) {
	rules := []cosAutomationRule{
		{ID: "auto-1", Name: "订单异常值班", Enabled: true},
		{ID: "auto-2", Name: "日报催办", Enabled: false},
	}
	cosWBAutoManageSeed(t, rules)
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "wbap-", section: cosSecInbox}
	a := &App{}
	a.cosWBAutoManageOpen(panel)
	st := cosAutomationsGetState()
	if !cosWBGet().autoManageOpen {
		t.Fatal("helper 应打开抽屉")
	}
	if st.tenant != "TEN-WI" || st.fetching || st.loading || st.err != "" {
		t.Fatalf("应从右栏真值首帧直接渲染，不再重复请求：%+v", st)
	}
	if len(st.rules) != 2 || st.rules[0].Name != "订单异常值班" || st.rules[1].Enabled {
		t.Fatalf("规则缓存不对：%+v", st.rules)
	}
	// 规则保存/删除后只让右栏规则缓存失效，不丢自动调度/巡检状态。
	cosWBExecSt.apDone = true
	cosWBExecInvalidateRules("OTHER")
	if !cosWBExecSt.rulesDone {
		t.Fatal("其它租户不应让本租户规则失效")
	}
	cosWBExecInvalidateRules("TEN-WI")
	if cosWBExecSt.rulesDone || cosWBExecSt.rules != nil {
		t.Fatalf("本租户保存后应让右栏重新拉规则：%+v", cosWBExecSt)
	}
	if !cosWBExecSt.apDone {
		t.Fatal("不应顺带丢掉自动调度状态")
	}
}

// 覆盖抽屉渲染本身也不触发联网加载：已经 prime 的规则直接显示。
func TestCosWBAutoManageOverlayRendersRules(t *testing.T) {
	rules := []cosAutomationRule{{ID: "auto-1", Name: "订单异常值班", Enabled: true}}
	cosWBAutoManageSeed(t, rules)
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "wbao-", section: cosSecInbox}
	a := &App{}
	a.cosWBAutoManageOpen(panel)
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	wb.autoManageOpen = true
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(700).Children(func() {
			a.cosWBAutoManageOverlay(c, panel, themeLightForTest(), wb)
		})
	}, 920, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"自动化管理", "订单异常值班", "关闭"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("抽屉缺 %q\n%s", want, texts)
		}
	}
}
