package app

// 审批卡内容摘要守卫（创始人「对账补漏，待确认」只有标题没内容）：facts 纯函数。

import (
	"strings"
	"testing"
)

func TestCosApprovalFactsReconcile(t *testing.T) {
	// 按 curl 实测 reconcile.backfill_missing payload（TEN-2304 待批 APV-8389…）
	ap := cosApproval{
		Action: "reconcile.backfill_missing",
		Payload: map[string]any{
			"day": "2026-12-27",
			"summary": map[string]any{
				"eligible_count": float64(29), "total_cents": float64(64793), "skipped": float64(1),
			},
			"candidates": []any{map[string]any{
				"task_no": "OP-49736524", "amount_cents": float64(990), "plate_no": "鲁B50301T",
			}},
		},
	}
	got := cosApprovalFacts(ap)
	for _, want := range []string{"29 条", "¥647.93", "跳过 1", "业务日 2026-12-27", "首条 OP-49736524 鲁B50301T ¥9.90"} {
		if !strings.Contains(got, want) {
			t.Fatalf("facts 缺 %q：%s", want, got)
		}
	}
	// skipped=0 不写「跳过 0」；无 candidates 不写首条
	ap2 := cosApproval{Action: "reconcile.backfill_missing", Payload: map[string]any{
		"summary": map[string]any{"eligible_count": float64(2), "total_cents": float64(1500), "skipped": float64(0)},
	}}
	g2 := cosApprovalFacts(ap2)
	if strings.Contains(g2, "跳过") || strings.Contains(g2, "首条") {
		t.Fatalf("零值不该写：%s", g2)
	}
	if !strings.Contains(g2, "2 条") || !strings.Contains(g2, "¥15.00") {
		t.Fatalf("facts 数字不对：%s", g2)
	}
}

func TestCosApprovalFactsSwapAndOther(t *testing.T) {
	swap := cosApproval{Action: "platform.group_swap", Payload: map[string]any{
		"summary": map[string]any{"old_vehicle_plate": "鲁B20130T", "new_vehicle_plate": "鲁B20109T"},
	}}
	if got := cosApprovalFacts(swap); got != "鲁B20130T → 鲁B20109T" {
		t.Fatalf("swap facts = %q", got)
	}
	other := cosApproval{Action: "x.y", Payload: map[string]any{
		"summary": map[string]any{"note": "客户改期", "n": float64(3)},
	}}
	if got := cosApprovalFacts(other); !strings.Contains(got, "备注：客户改期") || strings.Contains(got, "note=") {
		t.Fatalf("其它 action 应给中文标签的 summary 字符串值：%q", got)
	}
	if got := cosApprovalFacts(cosApproval{Action: "x.y"}); got != "" {
		t.Fatalf("没 payload 应空：%q", got)
	}
}
