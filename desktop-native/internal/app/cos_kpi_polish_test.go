package app

// 运营 KPI 界面优化守卫（2026-12-29 截图反馈）：去重复摘要、两列网格、
// 达标/未达标/无目标徽标。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosKPIPolishRender(t *testing.T) {
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })

	const tenant = "TEN-KPI-POLISH"
	oldSt := coskpiSt
	k := &cosKPI{}
	k.Overall.State = "ok"
	k.Overall.Headline = "整体平稳"
	k.Summary.MetricTotal = 6
	k.Summary.Measured = 5
	k.Summary.Proxy = 1
	k.Dimensions = []cosKPIDimension{{
		ID: "d1", Name: "履约结果",
		Metrics: []cosKPIMetric{
			{Key: "on_time", Label: "履约准时率", Value: f64p(98.2), Display: "98.2%", Status: "measured", Direction: "higher", Target: "≥95%"},
			{Key: "next_day", Label: "次日达率", Value: f64p(91.0), Display: "91.0%", Status: "measured", Direction: "higher", Target: "≥98%"},
			{Key: "watch", Label: "观察指标", Value: f64p(3.0), Display: "3 单", Status: "measured", Target: ""},
			{Key: "gap", Label: "缺源指标", Value: nil, Display: "—", Status: "unavailable"},
			{Key: "proxy", Label: "代理指标", Value: f64p(7.0), Display: "7 单", Status: "proxy", Direction: "higher", Target: "≥10 单"},
		},
	}}
	k.RuleHits = []cosKPIRuleHit{{Rule: "R4", Title: "签收催办", Count: 96, Severity: "warn", Owner: "运营履约"}}
	k.GeneratedAt = "2026-12-29T08:00:00Z"
	k.BusinessDay = "2026-12-28"
	k.Sync.DataFresh = true
	coskpiSt = &coskpiState{tenant: tenant, data: k, gran: coskpiGranDaily}
	t.Cleanup(func() { coskpiSt = oldSt })

	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2200).Children(func() {
			(&App{}).coskpiContent(c, panel, themeLightForTest())
		})
	}, 1220, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "kpi polish", texts, []string{
		"总体", "正常", "整体平稳", "可算指标", "5/6", "规则命中", "96 单",
		"目标均为建议值，非考核线；缺 = 数据源未就绪，不补 0。",
		"履约结果 · 1/3 达标", "履约准时率", "98.2%", "达标", "目标 ≥95%",
		"次日达率", "91.0%", "未达标", "目标 ≥98%",
		"观察指标", "3 单", "无目标", "缺源指标", "缺", "代理指标", "7 单（代理）",
		"规则命中排行", "R4 签收催办", "责任：运营履约",
	})
	// 去重复摘要：hero 卡的重复口径行与「总体：」前缀不再出现。
	cosBatch2NoLeak(t, "kpi polish", texts, []string{
		"指标 6 项", "总体：", "higher", "measured", "unavailable", "proxy", "d1",
	})
	// 徽标语义色（纯函数）：达标绿 / 未达标琥珀 / 缺灰。
	p := themeLightForTest()
	if cosStatusPillInk(p, "达标") != cosIndGreen(p) {
		t.Error("达标应绿")
	}
	if cosStatusPillInk(p, "未达标") != cvIndAmber(p) {
		t.Error("未达标应琥珀")
	}
	if cosStatusPillInk(p, "缺") != p.MutedForeground {
		t.Error("缺应灰")
	}
}
