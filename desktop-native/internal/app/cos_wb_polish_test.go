package app

// 工作台界面优化守卫（2026-12-29 创始人多轮截图反馈）：快捷键/技术文案去除、
// 待办卡片化、同类告警（通知）合并计数、「深挖今天」降级为头部次级小钮。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestCosWbNotesGrouped 同标题通知合并计数（纯函数）。
func TestCosWbNotesGrouped(t *testing.T) {
	notes := []cosWfNote{
		{ID: "A1", Title: "流程进展 · 履约值班 Agent", Status: "ok", At: "2026-12-29T10:00:00Z", Summary: "推进 29"},
		{ID: "A2", Title: "流程进展 · 履约值班 Agent", Status: "ok", At: "2026-12-29T09:00:00Z", Summary: "已关单 4"},
		{ID: "A3", Title: "流程进展 · 履约值班 Agent", Status: "failed", At: "2026-12-29T08:00:00Z", Summary: "拉取失败"},
		{ID: "B1", Title: "库存预警", Status: "ok", At: "2026-12-29T07:00:00Z", Summary: "3 单覆盖不足"},
		{ID: "C1", Title: "", Status: "ok", At: "2026-12-29T06:00:00Z"},
	}
	gs := cosWbNotesGrouped(notes)
	if len(gs) != 3 {
		t.Fatalf("合并组数 = %d, want 3", len(gs))
	}
	if gs[0].N != 3 || !gs[0].Failed || gs[0].Latest.ID != "A1" {
		t.Fatalf("第一组不对：%+v", gs[0])
	}
	if gs[1].N != 1 || gs[1].Latest.ID != "B1" {
		t.Fatalf("第二组不对：%+v", gs[1])
	}
	if gs[2].Title != "通知" || gs[2].N != 1 {
		t.Fatalf("空标题组应兜底「通知」：%+v", gs[2])
	}
}

// TestCosWorkbenchPolishRender 工作台整页守卫：无快捷键/技术文案、待办卡片化、
// 「深挖今天」在头部为次级小钮（idle 说明文案与清理旧房间不再占行）。
func TestCosWorkbenchPolishRender(t *testing.T) {
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	oldDigest := cosDigestSt
	cosDigestSt = &cosDigestState{}
	t.Cleanup(func() { cosDigestSt = oldDigest })

	const tenant = "TEN-WB-POLISH"
	cosAvailMu.Lock()
	oldAvail := cosAvailByTenant[tenant]
	cosAvailByTenant[tenant] = &cosAvailEntry{hidden: map[string]bool{cosSecAlerts: true}}
	cosAvailMu.Unlock()
	t.Cleanup(func() {
		cosAvailMu.Lock()
		if oldAvail == nil {
			delete(cosAvailByTenant, tenant)
		} else {
			cosAvailByTenant[tenant] = oldAvail
		}
		cosAvailMu.Unlock()
	})

	panel := &cosPanel{
		client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-",
		inbox: &cosInbox{Items: []cosInboxItem{{
			Bucket: "todo", RefID: "INB-P-1", Priority: 3, AgeMinutes: 30,
			Title: "对账补漏待办", Summary: "订单 3602 金额差异 45 元",
		}}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(1600).Children(func() {
			(&App{}).cosWorkbenchContent(c, panel, themeLightForTest())
		})
	}, 1220, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "workbench polish", texts, []string{
		"要你办 1 件", "AI 分诊后按结论筛", "对账补漏待办", "订单 3602 金额差异 45 元",
		"深挖今天", "逐条处理",
	})
	// 快捷键/技术文案与 idle 说明行不再上主屏。
	cosBatch2NoLeak(t, "workbench polish", texts, []string{
		"J/K", "Enter 进详情", "开一个小诺协作房间", "清理旧房间",
	})
	// 待办卡片化：桶名与徽标重复时不重复单列（bucket=todo → 徽标已是「待办」），
	// raw 桶名不上屏。
	cosBatch2NoLeak(t, "workbench polish", texts, []string{"todo · ", "todo\n"})
}

// TestCosWbAlertsNotesGroupedRender 工作台异常摘要：同标题通知合并 ×N + 最新摘要。
func TestCosWbAlertsNotesGroupedRender(t *testing.T) {
	const tenant = "TEN-WB-ALERTS"
	oldSt := cosalertsSt
	cosalertsSt = &cosalertsState{
		tenant: tenant,
		data: &cosAlertsData{
			Alerts: &cosAlertsResp{},
			Wf: &cosWfOverview{Notifications: []cosWfNote{
				{ID: "A1", Title: "流程进展 · 履约值班 Agent", Status: "ok", At: "2026-12-29T10:00:00Z", Summary: "推进 29（本轮未变 10133）"},
				{ID: "A2", Title: "流程进展 · 履约值班 Agent", Status: "ok", At: "2026-12-29T09:00:00Z", Summary: "已关单 4"},
				{ID: "A3", Title: "流程进展 · 履约值班 Agent", Status: "ok", At: "2026-12-29T08:00:00Z", Summary: "重开 2"},
			}},
		},
	}
	t.Cleanup(func() { cosalertsSt = oldSt })

	panel := &cosPanel{client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(600).Children(func() {
			(&App{}).cosWbAlertsSection(c, panel, themeLightForTest())
		})
	}, 920, 620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "wb alerts grouped", texts, []string{
		"最近通知（合并同类 3 条）", "流程进展 · 履约值班 Agent ×3",
		"推进 29（本轮未变 10133）", "去异常 →",
	})
	for _, gone := range []string{"A1", "A2", "A3"} {
		if strings.Contains(texts, gone) {
			t.Errorf("通知 id 不应上屏：%q", gone)
		}
	}
}
