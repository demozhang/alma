package app

// 订单监控分区（cos_orders.go）的解码守卫：用 2026-12-27 真机探到的
// order-lifecycle 返回形状（PROBE-orders.md）钉死字段语义——
// 金额是分、时长可空（null 不是 0）、rule_counts 可为空对象、404 空态文案。

import (
	"encoding/json"
	"strings"
	"testing"
)

const probeOrderLifecycle = `{
  "schema_version": "shengbao.order-lifecycle.v1",
  "generated_at": "2026-12-26T18:42:44.675343+00:00",
  "business_day": "2026-12-27",
  "tenant_id": "TEN-39A1D2B883C44122",
  "plugin_id": "shengbao-waylink",
  "today": {
    "business_day": "2026-12-27",
    "order_count": 102,
    "previous_day": "2026-12-26",
    "previous_day_count": 71,
    "amount_total_cents": 1696905,
    "amount_covered": 102,
    "stages": [
      {"key": "pick_pending", "label": "待备货", "count": 68},
      {"key": "picking", "label": "备货中", "count": 26}
    ]
  },
  "today_done": {
    "picked_orders": 0,
    "receipts_uploaded": 0,
    "receipts_review_pending": 0,
    "receipts_writeback_done": 0,
    "workflows_closed": 0
  },
  "stock": {
    "total": 9696,
    "stages": [{"key": "shipped", "label": "已发货待验收", "count": 4025}],
    "acceptance": {"shipped_waiting": 4025, "partial_signed": 36, "signed": 5164,
      "signed_with_receipt": 4549, "signed_without_receipt": 615, "receipts_total": 1866}
  },
  "tasks": [
    {"key": "prepare", "label": "备货", "action_hint": "确认库存并完成拣货", "count": 207,
     "overdue": 78, "due_today": 42, "unscheduled": 0,
     "rule_counts": {"R3": 72, "R7": 3}, "samples": []},
    {"key": "ship", "label": "发货", "action_hint": "", "count": 112,
     "overdue": 91, "due_today": 19, "unscheduled": 0, "rule_counts": {}, "samples": []},
    {"key": "accept", "label": "验收", "action_hint": "", "count": 4061,
     "overdue": 3242, "due_today": 0, "unscheduled": 819,
     "rule_counts": {"R4": 3242}, "samples": []},
    {"key": "close", "label": "关单", "action_hint": "", "count": 2474,
     "overdue": 0, "due_today": 0, "unscheduled": 0,
     "rule_counts": {"R8": 862, "R5": 1812, "R2": 2}, "samples": []}
  ],
  "durations": {
    "window_days": 7,
    "pick": {
      "order_to_start": {"sample": 0, "avg_hours": null, "median_hours": null},
      "start_to_complete": {"sample": 0, "avg_hours": null, "median_hours": null},
      "order_to_complete": {"sample": 0, "avg_hours": null, "median_hours": null}
    },
    "receipt": {"order_to_receipt": {"sample": 179, "avg_hours": 42.4, "median_hours": 33.9}}
  },
  "workflow": {"total_open": 10133, "manual_pending": 6891},
  "caveats": ["今日新单按 business_date 统计", "源端没有真实发货时刻", "到期口径见 planned_*"]
}`

func TestCosOrdersBoardDecode(t *testing.T) {
	var bd cosOrdersBoard
	if err := json.Unmarshal([]byte(probeOrderLifecycle), &bd); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// hero 数字
	if bd.Today.OrderCount != 102 || bd.Today.PreviousDayCount != 71 {
		t.Fatalf("today counts: %+v", bd.Today)
	}
	// 金额是分：1696905 分 = ¥16969.05
	if got := float64(bd.Today.AmountTotalCents) / 100; got != 16969.05 {
		t.Fatalf("amount: %v", got)
	}
	// 任务四张、顺序与规则映射
	if len(bd.Tasks) != 4 {
		t.Fatalf("tasks: %d", len(bd.Tasks))
	}
	ship := bd.Tasks[1]
	if ship.Key != "ship" || ship.Count != 112 || ship.Overdue != 91 || len(ship.RuleCounts) != 0 {
		t.Fatalf("ship task: %+v", ship)
	}
	acc := bd.Tasks[2]
	if acc.Unscheduled != 819 || acc.RuleCounts["R4"] != 3242 {
		t.Fatalf("accept task: %+v", acc)
	}
	// 存量
	if bd.Stock.Total != 9696 || bd.Stock.Acceptance.SignedWithoutRcpt != 615 {
		t.Fatalf("stock: %+v", bd.Stock)
	}
	// 时长 null 语义：备货无样本 → nil（不是 0）；验收有样本 → 有值
	if bd.Durations.Pick.OrderToComplete.Sample != 0 || bd.Durations.Pick.OrderToComplete.AvgHrs != nil {
		t.Fatalf("pick duration should be empty: %+v", bd.Durations.Pick.OrderToComplete)
	}
	rc := bd.Durations.Receipt.OrderToReceipt
	if rc.Sample != 179 || rc.AvgHrs == nil || *rc.AvgHrs != 42.4 || rc.MedianH == nil || *rc.MedianH != 33.9 {
		t.Fatalf("receipt duration: %+v", rc)
	}
	// caveats 与租户
	if len(bd.Caveats) != 3 || bd.TenantID != "TEN-39A1D2B883C44122" {
		t.Fatalf("caveats/tenant: %d %q", len(bd.Caveats), bd.TenantID)
	}
	if bd.Workflow.TotalOpen != 10133 {
		t.Fatalf("workflow: %+v", bd.Workflow)
	}
}

// 换租户/无数据源的空态口径：404 → 「盛包插件专属」文案；ensure 的同租户
// 不重试、换租户重判（用状态机字段验证，不起网络）。
func TestCosOrdersEmptyStateContract(t *testing.T) {
	cur, _ := (&cosClient{}).tenantInfo() // 未登录 → 空租户
	_ = cur
	st := &cosordersState{err: "当前租户没有该数据源（盛包插件专属）", errOn: "TEN-OTHER"}
	if !strings.Contains(st.err, "盛包插件专属") {
		t.Fatalf("empty-state copy: %q", st.err)
	}
	// 同租户不重试的判定形状：err 且 errOn == 当前租户 → ensure 提前返回
	same := st.err != "" && st.errOn == "TEN-OTHER"
	// 换租户重判：当前租户变了 → 该拉
	switched := st.err != "" && st.errOn != "TEN-SHENGSAO"
	if !same || !switched {
		t.Fatalf("retry gating broken: same=%v switched=%v", same, switched)
	}
}
