package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosHealthRender(t *testing.T, st *cosOpsIntelState) string {
	t.Helper()
	old := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = old })
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1200).Children(func() {
			(&App{}).cosOpsIntelHealthTab(c, panel, themeLightForTest(), st)
		})
	}, 1020, 1220)
	tt.Frame()
	return strings.Join(tt.Texts(), "\n")
}

func TestCosOpsHealthPanelCardsRender(t *testing.T) {
	st := &cosOpsIntelState{tab: "health", hLoaded: true, health: &cosOpsHealthResp{
		WindowHours: 24, GeneratedAt: "2026-12-29T03:00:00Z",
		Jobs: []cosOpsHealthJob{
			{Job: "sync", Label: "同步", LastStatus: "ok", LastRunAt: "2026-12-31T15:26:00Z", Runs24h: 3, OK24h: 3, Failed24h: 0},
			{Job: "readback", Label: "回读", LastStatus: "failed", LastRunAt: "2026-12-31T15:20:00Z", Runs24h: 2, OK24h: 1, Failed24h: 1, LastError: "HTTP 500 内部错误"},
		},
		Notes: []string{"只读，不写业务表", "last_status/hourly only", "第二行中文说明"},
	}}
	texts := cosHealthRender(t, st)
	cosUsageWant(t, "调度健康-卡片", texts, []string{
		"调度健康", "窗口 24 小时", "任务 2 个", "正常 1 / 失败 1",
		"同步", "正常", "上次运行：", "运行 3 次", "成功 3", "失败 0",
		"回读", "失败", "运行 2 次", "成功 1", "失败 1", "错误：服务暂时不可用，请稍后重试",
		"说明：只读，不写业务表", "说明：第二行中文说明", "查看技术详情", "刷新",
	})
	if strings.Contains(texts, "last_status/hourly only") {
		t.Errorf("调度健康不应展示英文备注\n%s", texts)
	}
	cosUsageNoFieldLeak(t, "调度健康-卡片", texts)
}

func TestCosOpsHealthPanelEmptyState(t *testing.T) {
	st := &cosOpsIntelState{tab: "health", hLoaded: true, health: &cosOpsHealthResp{
		WindowHours: 24, GeneratedAt: "2026-12-29T03:00:00Z",
		Notes: []string{"只读"},
	}}
	texts := cosHealthRender(t, st)
	cosUsageWant(t, "调度健康-空态", texts, []string{
		"调度健康", "窗口 24 小时", "任务 0 个",
		"窗口内暂无定时任务运行记录。",
		"说明：只读", "查看技术详情", "刷新",
	})
	if strings.Contains(texts, "正常 ") || strings.Contains(texts, "失败 ") {
		t.Errorf("空态不应展示任务状态统计\n%s", texts)
	}
	cosUsageNoFieldLeak(t, "调度健康-空态", texts)
}

func TestCosOpsHealthPanelErrorState(t *testing.T) {
	st := &cosOpsIntelState{tab: "health", hLoaded: true, hErr: "健康数据加载失败"}
	texts := cosHealthRender(t, st)
	cosUsageWant(t, "调度健康-错误态", texts, []string{
		"健康数据加载失败", "刷新",
	})
	if strings.Contains(texts, "调度健康") {
		t.Errorf("错误态且无数据时不应展示调度健康标题\n%s", texts)
	}
}
