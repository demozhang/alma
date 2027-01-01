package app

// 订单巡检 Bot 前端测试：自动化组 Bot 行、报告弹窗内容、立即巡检 POST、只读账号不画巡检按钮。

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosPatrolTestReportJSON() string {
	return `{"run_id":"EVT-PAT-1","bot":{"id":"shengbao-order-patrol","name":"订单巡检 Bot","role":"巡检全部订单状态与处理结果","interval_minutes":30,"read_only":false,"auto_handles":true},"status":"ok","trigger":"watch","ran_at":"2026-12-30T15:40:00Z","duration_ms":1234,"orders":{"total":4,"active":3,"sync_abnormal":1,"status_counts":{"SHIPPED":2,"SIGNED":1,"PENDING":1},"active_status_counts":{"SHIPPED":2,"SIGNED":1},"data_updated_at":"2026-12-30T15:35:00Z"},"rules":{"enabled":["R4"],"hit_orders":2,"blocker_orders":2,"hits_by_rule":{"R4":2},"handled_rules":["R4"]},"handling":{"workflows_open":1,"workflows_manual_pending":1,"workflows_waiting":0,"workflows_closed_today":2,"delegations_open":2,"delegations_autopilot_open":1,"delegations_escalated":1,"delegations_closed_today":3,"cards_pending":1,"cards_decided_today":2},"agent":{"name":"盛包履约值班 Agent","status":"ok","total_runs":5,"latest_run_at":"2026-12-30T15:30:00Z","latest_finished_at":"2026-12-30T15:30:05Z","latest_trigger":"watch","latest_error":"","latest_metrics":{"hits":2}},"auto_actions":{"agent":{"ran":true,"agent_run_id":"RUN-1","status":"ok","workflow_created":1,"workflow_advanced":0,"workflow_closed":2,"workflow_superseded":0,"chased_today":3,"newly_chased":1,"handled_since_last_run":0},"autopilot":{"ran":true,"created":1,"closed":1,"skipped_existing":0,"skipped_covered":1,"candidates":2}},"anomalies":[{"key":"unhandled_hits","severity":"warn","label":"命中但当前没有在办处理（需补派/核对）","count":1,"pair_count":2,"samples":[{"external_id":"PAT-HIT-1","order_no":"PAT-HIT-1","customer":"巡检客户","status":"SHIPPED","rules":["R4"]}]},{"key":"stale_handling","severity":"warn","label":"源端已不命中但处理仍开启（需回读核销）","count":1,"samples":[{"kind":"delegation","id":"D-1","rule_id":"R4","object_id":"PAT-GONE","title":"核查 PAT-GONE"}]}],"unhandled":{"orders":1,"pairs":2,"samples":[{"external_id":"PAT-HIT-1","order_no":"PAT-HIT-1","customer":"巡检客户","status":"SHIPPED","rules":["R4"]}]},"stale":{"workflows":0,"delegations":1,"samples":[{"kind":"delegation","id":"D-1","rule_id":"R4","object_id":"PAT-GONE","title":"核查 PAT-GONE"}]},"notes":["只读巡检：不改订单/金额/库存，不自动批准、不外发；报告只写 EventLog。"]}`
}

func cosPatrolTestLatestJSON() string {
	return `{"available":true,"bot":{"id":"shengbao-order-patrol","name":"订单巡检 Bot","role":"巡检全部订单状态与处理结果","interval_minutes":30,"read_only":false,"auto_handles":true},"interval_minutes":30,"report":` +
		cosPatrolTestReportJSON() +
		`,"history":[{"run_id":"EVT-PAT-1","ran_at":"2026-12-30T15:40:00Z","status":"ok","orders_total":4,"hit_orders":2,"anomalies":2}],"next_due_at":"2026-12-30T16:10:00Z"}`
}

func cosPatrolWait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

func TestCosOrderPatrolRowReportAndRun(t *testing.T) {
	old := cosWBExecSt
	t.Cleanup(func() { cosWBExecSt = old })
	cosWBExecSt = nil
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, _, _ := cosWBAdviceSetup(t, f, "ops")
	tt := cosWBRenderTester(t, a, panel)
	cosPatrolWait(t, "订单巡检报告加载", func() bool {
		st := cosWBExecSt
		return st != nil && st.patrolDone && st.apDone && st.rulesDone
	})
	tt.Frame()
	// 自动运行分组默认折叠（Orca 次要分组默认收起）：点组头展开后再核对巡检行。
	if err := tt.Click("自动运行"); err != nil {
		t.Fatalf("点自动运行组头失败: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"自动运行", "订单巡检助手", "查看报告", "立即巡检", "全部订单 4", "有异常 2", "异常项 2"} {
		if !strings.Contains(texts, want) {
			t.Errorf("自动化区缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("查看报告"); err != nil {
		t.Fatalf("点击查看报告失败: %v", err)
	}
	tt.Frame()
	st := cosWBExecGet()
	if !st.patrolOpen {
		t.Fatal("查看报告应打开巡检报告弹窗")
	}
	pt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(820).Children(func() {
			a.cosOrderPatrolOverlay(c, panel, themeLightForTest())
		})
	}, 1020, 840)
	pt.Frame()
	rep := strings.Join(pt.Texts(), "\n")
	for _, want := range []string{
		"订单巡检报告", "每 30 分钟 · 自动处理", "订单巡检 Bot · 巡检全部订单状态与处理结果",
		"全部订单", "全部 4 条 · 在单 3 条 · 同步异常 1 条", "已发货 2", "已签收 1",
		"规则命中", "命中订单 2（阻断 2）", "规则分布：R4 2",
		"处理结果", "在办 1（人工待办 1 · 等待回读 0）· 今日关闭 2",
		"在办 2（自动调度 1 · 已升维 1）· 今日关闭 3",
		"待你选择 1 · 今日已决定 2", "盛包履约值班 Agent", "共运行 5 次",
		"本次自动处理", "自动调度：新建委托 1 · 核销过时自动委托 1 · 跳过已有 0 · 已有流程/卡接管 1", "值班 Agent：流程新建 1 / 推进 0 / 关闭 2 / 取代 0 · 今日催办 3（本轮新增 1）", "异常与待处理", "命中但当前没有在办处理（需补派/核对）", "PAT-HIT-1",
		"源端已不命中但处理仍开启（需回读核销）", "PAT-GONE", "巡检口径",
	} {
		if !strings.Contains(rep, want) {
			t.Errorf("巡检报告缺 %q\n%s", want, rep)
		}
	}
	// 关闭报告 → 点立即巡检：POST 只生成报告，成功后自动打开。
	st.patrolOpen = false
	tt.Frame()
	if err := tt.Click("立即巡检"); err != nil {
		t.Fatalf("点击立即巡检失败: %v", err)
	}
	cosPatrolWait(t, "立即巡检 POST 完成", func() bool {
		return f.count("/order-patrol/run") == 1 && !st.patrolRunning
	})
	if st.patrolRunErr != "" {
		t.Fatalf("立即巡检失败：%s", st.patrolRunErr)
	}
	if !st.patrolOpen || st.patrol == nil || st.patrol.Report == nil || st.patrol.Report.RunID != "EVT-PAT-1" {
		t.Fatalf("立即巡检应回填并打开报告：%+v", st.patrol)
	}
}

func TestCosOrderPatrolRowReadOnlyHasNoRunButton(t *testing.T) {
	old := cosWBExecSt
	t.Cleanup(func() { cosWBExecSt = old })
	cosWBExecSt = nil
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, _, _ := cosWBAdviceSetup(t, f, "viewer")
	tt := cosWBRenderTester(t, a, panel)
	cosPatrolWait(t, "巡检查询完成", func() bool {
		st := cosWBExecSt
		return st != nil && st.patrolDone
	})
	tt.Frame()
	if err := tt.Click("自动运行"); err != nil {
		t.Fatalf("点自动运行组头失败: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "订单巡检助手") || !strings.Contains(texts, "查看报告") {
		t.Errorf("只读账号仍应能看巡检报告\n%s", texts)
	}
	if _, ok := tt.Find("立即巡检"); ok {
		t.Errorf("只读账号不应出现「立即巡检」写操作\n%s", texts)
	}
}
