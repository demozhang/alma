package app

// 运维与智能（健康度/用量）迁入统一工作台新壳：旧设置页壳（分区导航/← 设置 面包屑）不再承载
// 非无人车租户的该页；改为统一壳 + 右栏「运维」模块（主区会话不动），与全部任务/分析/资料同模板。
// 见 2027-01-01 创始人截图反馈「这个页面风格不还是老模板的吗」。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosOpsIntelUsesUnifiedWorkbenchModule(t *testing.T) {
	oldMain, oldWB, oldOps := cosMainSt, cosWBSt, cosOpsIntelSt
	t.Cleanup(func() {
		cosMainSt, cosWBSt, cosOpsIntelSt = oldMain, oldWB, oldOps
	})
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "oirm-", section: cosSecOpsIntel}
	cosMainSt = panel
	if !cosWorkbenchSidebarActive() {
		t.Fatal("非无人车租户的运维与智能应留在统一工作台新壳（不再落旧设置页壳）")
	}
	if got := cosWBRightSectionTab(cosSecOpsIntel); got != cosWBRightTabOps {
		t.Fatalf("运维与智能 section → right tab = %q，want %q", got, cosWBRightTabOps)
	}
	if !cosWBRightIsModuleTab(cosWBRightTabOps) {
		t.Fatal("运维应为完整模块右栏（720 宽），不是窄栏")
	}
	if got := cosWBRightActiveTab(panel, &cosWBState{}); got != cosWBRightTabOps {
		t.Fatalf("运维与智能 active tab = %q，want %q", got, cosWBRightTabOps)
	}
	cosOpsIntelSt = &cosOpsIntelState{
		tenant: "TEN-WI", tab: "health", hLoaded: true, health: &cosOpsHealthResp{},
		usage: map[string]any{"days": []any{map[string]any{
			"day": "2026-12-31", "calls": 2, "prompt": 10, "completion": 5, "total": 15,
			"estimated_calls": 1, "unknown_estimated_calls": 1,
			"latency_calls": 2, "latency_ms_sum": 100, "latency_ms_avg": 50.0,
		}}},
	}
	wb := &cosWBState{tenant: "TEN-WI", roleTenant: "TEN-WI", rolePinned: true, chat: map[string][]cosWorkChatMsg{}}
	cosWBSt = wb
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1500).Height(1000).Children(func() {
			a.cosWBRightTabsPanel(ctx, panel, themeLightForTest(), wb, cosWBRightTabOps)
		})
	}, 1520, 1020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"运维", "健康度/用量", "调度健康", "模型用量（近 7 天）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("右栏运维模块缺 %q\n%s", want, texts)
		}
	}
	// 旧设置页壳的面包屑不应再出现在新壳主区（否则新模板里还带一条老壳痕）。
	if strings.Contains(texts, "← 设置") {
		t.Errorf("新壳右栏运维模块不应带旧「← 设置」面包屑\n%s", texts)
	}
}
