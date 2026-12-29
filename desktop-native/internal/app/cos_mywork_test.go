package app

import (
	"strings"
	"testing"
)

func TestCosWorkAlertsRoleFilterAndSuggestions(t *testing.T) {
	d := &cosMyWorkData{
		Scope: "personal", RoleLabel: "财务经理",
		Alerts: []cosAlertRule{
			{Rule: "R2", Severity: "error", Title: "已签收但应收为 0", Count: 2, Owner: "财务"},
			{Rule: "R15", Severity: "warn", Title: "对账差异", Count: 19, Owner: "财务+运营"},
			{Rule: "R4", Severity: "warn", Title: "长期未签收", Count: 3000, Owner: "运营履约"},
		},
	}
	sa := cosWorkAlertsFor(d)
	if len(sa.Rules) != 2 || sa.Hits != 21 {
		t.Fatalf("财务经理只应看本角色规则：%+v", sa)
	}
	sugs := cosWorkSuggestions(d)
	if len(sugs) == 0 || sugs[0].Priority != "error" || sugs[0].Rule != "R2" {
		t.Fatalf("error 规则应排第一：%+v", sugs)
	}
	// owner 看全部
	d.Scope = "owner"
	sa = cosWorkAlertsFor(d)
	if len(sa.Rules) != 3 || sa.Hits != 3021 {
		t.Fatalf("owner 应看全局规则：%+v", sa)
	}
}

func TestCosWorkFocusOrdersAndCustomers(t *testing.T) {
	d := &cosMyWorkData{
		Scope: "owner",
		Alerts: []cosAlertRule{{
			Rule: "R4", Severity: "warn", Title: "长期未签收", Count: 2,
			Samples: []cosAlertSample{
				{ExternalID: "O-1", Customer: "客户甲", Status: "SHIPPED", Reason: "超 30 天"},
				{ExternalID: "O-2", Customer: "客户甲", Status: "SHIPPED"},
			},
		}},
		Lifecycle: &cosOrdersBoard{Tasks: []cosOrdersTask{{
			Label: "备货", Samples: []cosOrdersTaskSample{{
				OrderNo: "O-1", Customer: "客户甲", StageLabel: "待备货", DueState: "overdue", OverdueDays: intPtr(5),
			}},
		}}},
	}
	orders := cosWorkFocusOrders(d, 8)
	if len(orders) != 2 {
		t.Fatalf("重点订单去重后应 2 条：%+v", orders)
	}
	if orders[0].OrderNo != "O-1" || !strings.Contains(orders[0].Rule, "R4") || !strings.Contains(orders[0].Rule, "备货") {
		t.Fatalf("O-1 应合并规则：%+v", orders[0])
	}
	custs := cosWorkFocusCustomers(orders, 5)
	if len(custs) != 1 || custs[0].Name != "客户甲" || custs[0].Count != 2 {
		t.Fatalf("重点客户聚合：%+v", custs)
	}
}

func intPtr(n int) *int { return &n }

func TestCosUnmannedDailyStats(t *testing.T) {
	tasks := &cosPlatformTasks{Total: 420, Counts: map[string]int{"completed": 206, "cancelled": 123, "planned": 90, "enroute": 1}, Items: []cosPlatformTask{{TaskNo: "T1", Status: "arrived"}, {TaskNo: "T2", Status: "arrived", UnloadedAt: "2026-12-28T10:00:00"}}}
	veh := &cosVehicleSummary{Total: 100, Counts: map[string]int{"online": 70, "offline": 25, "charging": 3, "idle": 2}, Maintenance: 2, LowBattery: 9}
	st := cosUnmannedDailyStats(tasks, veh)
	if st.Completed != 206 || st.Cancelled != 123 || st.Planned != 90 || st.PendingUnload != 1 {
		t.Fatalf("task stats: %+v", st)
	}
	if st.CompletionRate < 69 || st.CompletionRate > 70 {
		t.Fatalf("完成率应约 69.4%%：%v", st.CompletionRate)
	}
	if st.FaultRate < 1.9 || st.FaultRate > 2.1 || st.OnlineRate != 70 {
		t.Fatalf("fault/online rate: %+v", st)
	}
	d := &cosMyWorkData{Scope: "unmanned", UnmannedTasks: tasks, UnmannedVeh: veh}
	if sugs := cosWorkSuggestions(d); len(sugs) == 0 {
		t.Fatalf("无人车应给出明日建议")
	}
}

func TestCosBoardCardTextCarriesContextAndReadOnly(t *testing.T) {
	got := cosBoardCardText("盛包", "盛包财务", "财务经理", "R15 对账差异 19 行", "alma://cos/alerts")
	if !strings.Contains(got, "承诺 OS · 盛包 · 盛包财务（财务经理）") || !strings.Contains(got, "R15 对账差异 19 行") ||
		!strings.Contains(got, "alma://cos/alerts") || !strings.Contains(got, "只读，不代替人审批") {
		t.Fatalf("看板正文缺上下文/深链/只读纪律：%q", got)
	}
}

func TestCosWorkDiffForScopeAndQtyText(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	d := &cosMyWorkData{Scope: "personal", RoleLabel: "财务经理", OrderDiff: &cosOrderSnapshotDiff{
		Items: []cosOrderDiffItem{
			{ExternalID: "O-1", RuleHits: []string{"R2"}},
			{ExternalID: "O-2", RuleHits: []string{"R4"}},
			{ExternalID: "O-3", PrevRuleHits: []string{"R15"}},
		},
	}}
	got := cosWorkDiffForScope(d)
	if len(got) != 2 || got[0].ExternalID != "O-1" || got[1].ExternalID != "O-3" {
		t.Fatalf("财务经理只看 R2/R12/R15 相关变化：%+v", got)
	}
	d.Scope = "owner"
	if len(cosWorkDiffForScope(d)) != 3 {
		t.Fatalf("owner 看全部变化")
	}
	if q := cosDiffQtyText("已发", f(1), f(2)); q != "已发 1→2" {
		t.Fatalf("qty text: %q", q)
	}
	if q := cosDiffQtyText("已发", f(1), f(1)); q != "" {
		t.Fatalf("same qty should be empty: %q", q)
	}
}
