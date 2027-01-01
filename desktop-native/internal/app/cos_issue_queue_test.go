package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 规则摘要（怎么处理）必须随规则带出，供订单监控和今日运营共用的问题单块显示。
func TestCosOMFocusRulesCarrySummary(t *testing.T) {
	rules, _, _ := cosOMFocusRules([]cosAlertRule{{
		Rule: "R10", Severity: "warn", Title: "部分发货未发齐", Count: 70, Owner: "运营履约",
		Summary: "70 条订单已发数量小于计划数量，需核对拆批/剩余发货计划并回读发齐。",
		Samples: []cosAlertSample{{ExternalID: "10817", OrderNo: "2656157806016755-01", Customer: "石器时代", Status: "PICKED"}},
	}}, 3, 2)
	if len(rules) != 1 {
		t.Fatalf("rules = %d, want 1", len(rules))
	}
	if rules[0].Summary != "70 条订单已发数量小于计划数量，需核对拆批/剩余发货计划并回读发齐。" {
		t.Fatalf("rule summary lost: %q", rules[0].Summary)
	}
}

func TestCosWorkRuleHint(t *testing.T) {
	cases := map[string]string{
		"R10":        "运营核对拆批与剩余发货：找仓管催仓库、找供应经理催工厂",
		"R10/R11":    "运营核对拆批与剩余发货：找仓管催仓库、找供应经理催工厂",
		"R4/备货":      "催签收、查物流；超过时间还没签收或缺客户名的订单，按 R4 清单处理",
		"R15":        "运营核对送货/签收证据，财务确认调账或补收（12月平衡合拢）",
		"":           "",
		"not-a-rule": "",
	}
	for in, want := range cases {
		if got := cosWorkRuleHint(in); got != want {
			t.Fatalf("cosWorkRuleHint(%q) = %q, want %q", in, got, want)
		}
	}
}

// 问题单块：规则 + 什么问题 + 怎么处理 + 具体订单（可点详情）。
func TestCosIssueRuleBlockShowsOrderProblemAndHowTo(t *testing.T) {
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-X"}, prefix: "cosm-issue-"}
	rule := cosOMFocusRule{
		Rule: "R10", Severity: "warn", Title: "部分发货未发齐", Count: 70, Owner: "运营履约",
		Summary: "70 条订单已发数量小于计划数量，需核对拆批/剩余发货计划并回读发齐。",
		Samples: []cosOMFocusSample{{
			ExternalID: "10817", OrderNo: "2656157806016755-01", Customer: "石器时代",
			Goods: "【石器时代】餐盒专属链接2【WLZT】", Status: "PICKED",
			Reason: "计划 1 件，已拣 1 件，已发 0 件，尚差 1 件", BusinessDate: "2026-12-29",
		}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(600).Children(func() {
			(&App{}).cosIssueRuleBlock(c, panel, themeLightForTest(), rule, "test")
		})
	}, 1020, 620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"警告", "R10 部分发货未发齐", "命中 70 条", "负责人 运营履约",
		"下一步：运营核对拆批与剩余发货：找仓管催仓库、找供应经理催工厂",
		"计划 1 件", "已拣 1 件", "已发 0 件", "尚差 1 件", "业务日 2026-12-29",
		"10817", "石器时代", "已拣货", "详情 ›", "去流程看板 ›", "查看完整说明",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("issue block missing %q\n%s", want, texts)
		}
	}
	// 长解释默认收起：规则摘要与完整原因不在首屏。
	for _, bad := range []string{
		"怎么处理：", "70 条订单已发数量小于计划数量，需核对拆批/剩余发货计划并回读发齐。",
		"计划 1 件，已拣 1 件，已发 0 件，尚差 1 件",
	} {
		if strings.Contains(texts, bad) {
			t.Fatalf("default issue block should fold %q\n%s", bad, texts)
		}
	}
	if err := tt.Click("查看完整说明"); err != nil {
		t.Fatalf("open issue full text: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起完整说明",
		"规则说明：70 条订单已发数量小于计划数量，需核对拆批/剩余发货计划并回读发齐。",
		"· 10817：计划 1 件，已拣 1 件，已发 0 件，尚差 1 件",
	} {
		if !strings.Contains(opened, want) {
			t.Fatalf("opened issue block missing %q\n%s", want, opened)
		}
	}
}

// 今日运营顶部也要先给具体订单（问题单队列），而不是只有经营结论文字。
func TestCosBriefIssueQueueRendersConcreteOrders(t *testing.T) {
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	const tenant = "TEN-ISSUE-BRIEF"
	oldOrders := cosordersSt
	cosordersSt = &cosordersState{board: &cosOrdersBoard{TenantID: tenant, Tasks: []cosOrdersTask{{Key: "pick", Label: "备货", Count: 8}}}}
	t.Cleanup(func() { cosordersSt = oldOrders })
	oldAlerts := cosalertsSt
	cosalertsSt = &cosalertsState{
		tenant: tenant,
		data: &cosAlertsData{Alerts: &cosAlertsResp{
			GeneratedAt: "2026-12-30T01:00:00Z",
			Alerts: []cosAlertRule{
				{Rule: "R10", Severity: "warn", Title: "部分发货未发齐", Count: 70, Owner: "运营履约",
					Summary: "70 条订单已发数量小于计划数量，需核对拆批/剩余发货计划并回读发齐。",
					Samples: []cosAlertSample{
						{ExternalID: "10817", OrderNo: "2656157806016755-01", Customer: "石器时代", Goods: "【石器时代】餐盒专属链接2【WLZT】", Status: "PICKED", Reason: "计划 1 件，已拣 1 件，已发 0 件，尚差 1 件"},
						{ExternalID: "10818", OrderNo: "2656157806016755-01", Customer: "石器时代", Goods: "【石器时代】定制品&打印纸专属链接3【WLZT】", Status: "PICKED"},
					}},
				{Rule: "R2", Severity: "error", Title: "已签收但应收为 0", Count: 2, Owner: "财务",
					Summary: "2 条已签收订单应收金额为 0，需核对补应收。",
					Samples: []cosAlertSample{{ExternalID: "9785", OrderNo: "2619749454656910-02", Customer: "石器时代 / 亚运村店", Status: "SIGNED"}}},
				{Rule: "R14", Severity: "info", Title: "客户档案字段缺失", Count: 42, Owner: "运营"},
			},
		}},
	}
	t.Cleanup(func() { cosalertsSt = oldAlerts })

	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-"}
	panel.brief = &cosBrief{}
	panel.brief.Overall.VerdictLabel = "总体良好"
	panel.brief.Overall.Summary = "今日整体平稳，剩余问题按分工跟进。"
	panel.brief.Priorities = []cosBriefPriority{{Category: "同步", Title: "源端数据过期", Severity: "warn", Action: "先核源端状态再决定清理或补录"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2400).Children(func() {
			(&App{}).cosBriefContent(c, panel, themeLightForTest())
		})
	}, 1220, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"待处理问题单", "异常页全部 ›",
		"R2 已签收但应收为 0", "下一步：财务核对签收单并补应收（补应收/改账走审批）", "应收 0", "9785",
		"R10 部分发货未发齐", "下一步：运营核对拆批与剩余发货：找仓管催仓库、找供应经理催工厂",
		"计划 1 件", "已拣 1 件", "已发 0 件", "尚差 1 件", "10817", "石器时代", "详情 ›",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("brief issue queue missing %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{
		"怎么处理：", "70 条订单已发数量小于计划数量，需核对拆批/剩余发货计划并回读发齐。",
		"2 条已签收订单应收金额为 0，需核对补应收。",
	} {
		if strings.Contains(texts, bad) {
			t.Fatalf("brief issue queue should fold %q\n%s", bad, texts)
		}
	}
	// 具体问题单在经营风险之前，先回答「哪一单」。
	i, j := strings.Index(texts, "待处理问题单"), strings.Index(texts, "首要风险")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("待处理问题单 must appear before 首要风险 (issue@%d risk@%d)", i, j)
	}
}

func TestCosFocusOrderRowShowsHowTo(t *testing.T) {
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-X"}, prefix: "cosm-"}
	o := cosWorkFocusOrder{
		OrderNo: "ISSUE-TEST-10720", Customer: "石器时代", Rule: "R10",
		Reason: "部分发货未发齐", Status: "已拣货", Stage: "已备货",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(400).Children(func() {
			(&App{}).cosFocusOrderRow(c, panel, themeLightForTest(), o)
		})
	}, 1020, 420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"ISSUE-TEST-10720", "R10", "部分发货未发齐",
		"下一步：运营核对拆批与剩余发货：找仓管催仓库、找供应经理催工厂",
		"跟单", "交看板",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("focus order row missing %q\n%s", want, texts)
		}
	}
	// 带数字参数的原因：行内不再铺整句，拆成关键参数 chips（含超期）。
	o2 := cosWorkFocusOrder{
		OrderNo: "ISSUE-TEST-10721", Customer: "石器时代", Rule: "R10",
		Reason: "计划 1 件，已拣 1 件，已发 0 件，尚差 1 件", Status: "PICKED", Stage: "已备货", Overdue: 2,
	}
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(400).Children(func() {
			(&App{}).cosFocusOrderRow(c, panel, themeLightForTest(), o2)
		})
	}, 1020, 420)
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	for _, want := range []string{"计划 1 件", "已拣 1 件", "已发 0 件", "尚差 1 件", "超期 2 天", "已拣货"} {
		if !strings.Contains(texts2, want) {
			t.Fatalf("focus order chips missing %q\n%s", want, texts2)
		}
	}
	if strings.Contains(texts2, "计划 1 件，已拣 1 件，已发 0 件，尚差 1 件") {
		t.Fatalf("full reason must not be repeated inline when params parsed\n%s", texts2)
	}
}
