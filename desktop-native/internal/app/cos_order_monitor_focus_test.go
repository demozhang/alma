package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosOMFocusRules(t *testing.T) {
	alerts := []cosAlertRule{
		{Rule: "R5", Severity: "info", Title: "订单缺客户名", Count: 3353, Samples: []cosAlertSample{
			{ExternalID: "3076", OrderNo: "2198202047090150-01", Status: "SIGNED"},
		}},
		{Rule: "R1", Severity: "error", Title: "同步状态异常", Count: 6, Samples: []cosAlertSample{
			{ExternalID: "10303", OrderNo: "2650234724953850-01", Status: "PICKED"},
		}},
		{Rule: "R11", Severity: "warn", Title: "签收/验收异常待处理", Count: 87, Samples: []cosAlertSample{
			{ExternalID: "2975", OrderNo: "2197688607458740-01", Customer: "石器时代", Status: "SIGNED", Reason: "官方异常：1 件"},
			{ExternalID: "2939", OrderNo: "2197076577957467-03", Status: "SIGNED"},
			{ExternalID: "2975", OrderNo: "2197688607458740-01", Status: "SIGNED"}, // 重复样例
		}},
		{Rule: "R9", Severity: "warn", Title: "已拣货待发/少拣差异", Count: 16, Samples: []cosAlertSample{
			{ExternalID: "2497", OrderNo: "2197173121366179-03", Status: "SIGNED"},
		}},
		{Rule: "R15", Severity: "warn", Title: "12月平衡合拢 对账数量差异", Count: 19, Samples: []cosAlertSample{
			{ExternalID: "2218268435643981", OrderNo: "2218268435643981", ObjectType: "reconcile_line", Customer: "三十六味", Reason: "送货 3 / 系统下单 4，差异 -1"},
		}},
		{Rule: "R14", Severity: "info", Title: "客户档案字段缺失", Count: 42, Samples: []cosAlertSample{
			{ExternalID: "W0152", ObjectType: "customer", Customer: "武圣羊汤", Status: "缺：区域"},
		}},
		{Rule: "R2", Severity: "error", Title: "无样例规则", Count: 100}, // 有命中但没有样例 → 不造单号
	}
	shown, hiddenRules, hiddenHits := cosOMFocusRules(alerts, 4, 2)
	if len(shown) != 4 {
		t.Fatalf("shown rules = %d, want 4: %+v", len(shown), shown)
	}
	wantOrder := []string{"R1", "R11", "R15", "R9"}
	for i, want := range wantOrder {
		if shown[i].Rule != want {
			t.Fatalf("rule[%d] = %q, want %q (severity/count order)", i, shown[i].Rule, want)
		}
	}
	if got := len(shown[1].Samples); got != 2 {
		t.Fatalf("R11 samples = %d, want 2 (maxSamples=2, deduped)", got)
	}
	if shown[1].Samples[0].ExternalID != "2975" || shown[1].Samples[1].ExternalID != "2939" {
		t.Fatalf("R11 sample order = %+v", shown[1].Samples)
	}
	if hiddenRules != 3 || hiddenHits != 3495 {
		t.Fatalf("hidden = %d rules / %d hits, want 3 / 3495 (R2 100 + R5 3353 + R14 42)", hiddenRules, hiddenHits)
	}

	// 订单样例可点开生命周期；对账行/客户不是订单，不能硬跳。
	r1 := shown[0].Samples[0]
	if !r1.Clickable() || r1.DisplayID() != "10303" || r1.StatusLabel() != "已拣货" {
		t.Fatalf("R1 sample should be clickable order: %+v", r1)
	}
	if r1.ObjectLabel() != "订单" {
		t.Fatalf("R1 object label = %q", r1.ObjectLabel())
	}
	r15 := shown[2].Samples[0]
	if r15.Clickable() {
		t.Fatalf("reconcile_line sample must not open order lifecycle: %+v", r15)
	}
	if r15.ObjectLabel() != "对账行" || r15.DisplayID() != "2218268435643981" {
		t.Fatalf("R15 sample label/id = %q/%q", r15.ObjectLabel(), r15.DisplayID())
	}
	if got := cosOMFocusSampleDetail(r15); got != "送货 3 / 系统下单 4，差异 -1" {
		t.Fatalf("R15 detail = %q", got)
	}
	// R9 的 order_no 是源单号，生命周期接口认 external_id；弹详情必须传 external_id。
	r9 := shown[3].Samples[0]
	if !r9.Clickable() || r9.DisplayID() != "2497" {
		t.Fatalf("R9 sample should use external_id 2497: %+v", r9)
	}
	// 订单样例的补充说明只取原因（状态已由徽标展示），不把原始 SIGNED 再铺一行。
	if got := cosOMFocusSampleDetail(cosOMFocusSample{ExternalID: "1", OrderNo: "O-1", Status: "SIGNED"}); got != "" {
		t.Fatalf("order detail without reason = %q, want empty", got)
	}
	if got := cosOMFocusSampleDetail(cosOMFocusSample{ExternalID: "W0152", ObjectType: "customer", Status: "缺：区域"}); got != "缺：区域" {
		t.Fatalf("customer detail fallback = %q", got)
	}
	customer := cosOMFocusSample{ExternalID: "W0152", ObjectType: "customer", Customer: "武圣羊汤", Status: "缺：区域"}
	if customer.Clickable() || customer.ObjectLabel() != "客户" {
		t.Fatalf("customer sample must be non-clickable: %+v", customer)
	}
}

func TestCosOMFocusSeverityAndEmpty(t *testing.T) {
	cases := map[string]string{
		"error": "错误", "warn": "警告", "info": "提示", "": "提示",
	}
	for sev, want := range cases {
		if got := cosOMFocusSeverityLabel(sev); got != want {
			t.Fatalf("severity %q label = %q, want %q", sev, got, want)
		}
	}
	if got := cosOMFocusSeverityRank("error"); got >= cosOMFocusSeverityRank("warn") || cosOMFocusSeverityRank("warn") >= cosOMFocusSeverityRank("info") {
		t.Fatalf("severity ranks must be error < warn < info")
	}
	shown, hiddenRules, hiddenHits := cosOMFocusRules(nil, 4, 2)
	if len(shown) != 0 || hiddenRules != 0 || hiddenHits != 0 {
		t.Fatalf("empty alerts => %v / %d / %d", shown, hiddenRules, hiddenHits)
	}
	// 规则命中但没有任何样例：不展示假订单，全部计入未展开。
	shown, hiddenRules, hiddenHits = cosOMFocusRules([]cosAlertRule{{Rule: "R4", Count: 9, Severity: "warn"}}, 4, 2)
	if len(shown) != 0 || hiddenRules != 1 || hiddenHits != 9 {
		t.Fatalf("no-sample alerts => %v / %d / %d", shown, hiddenRules, hiddenHits)
	}
}

// 点订单行后的只读弹层：带出规则/负责人上下文，不出现「业务日 —」或「— · 商品」这类假占位。
func TestCosOrdersDueDetailOverlayShowsRuleNotes(t *testing.T) {
	old := cosOrdersDueDetailSt
	t.Cleanup(func() { cosOrdersDueDetailSt = old })
	cosOrdersDueDetailSt = &cosOrdersDueDetailState{
		open:    true,
		orderNo: "2975",
		sample: cosOrdersTaskSample{
			OrderNo: "2975", Goods: "【石器时代】餐盒专属链接2【WLZT】", StatusLabel: "已签收",
		},
		notes: []string{"命中 R11 签收/验收异常待处理", "负责人：运营+司机"},
		lc: &cosOrderLifecycle{
			ExternalID: "2975", Goods: "【石器时代】餐盒专属链接2【WLZT】",
			CurrentNode: "签收完结", CurrentStatus: "SIGNED",
		},
	}
	panel := cosB1Panel()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(800).Children(func() {
			(&App{}).cosOrdersDueDetailOverlay(c, panel, themeLightForTest())
		})
	}, 920, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"订单详情", "命中 R11 签收/验收异常待处理", "负责人：运营+司机", "关闭"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("overlay missing %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"业务日 —", "— · 【石器时代】"} {
		if strings.Contains(texts, bad) {
			t.Fatalf("overlay leaked placeholder %q\n%s", bad, texts)
		}
	}
}
