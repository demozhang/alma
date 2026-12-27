package app

// 对账补漏详情 + 诊断 prompt 明细 + 采纳门（纯函数）。真值夹具按 curl 实测
// APV-8389C992A5FF4A2A（TEN-2304 reconcile.backfill_missing）形状。

import (
	"strings"
	"testing"
)

func reconcileFixture() cosApproval {
	cs := make([]any, 0, 29)
	cs = append(cs, map[string]any{
		"task_no": "OP-49736524", "amount_cents": float64(990), "plate_no": "鲁B50301T",
		"vehicle_code": "LHTCA2B3XSA6JA008", "origin_site_name": "小橘充电站", "dest_site_name": "532DLD064",
		"completed_at": "2026-12-27T09:23:38",
	})
	for i := 1; i < 29; i++ {
		cs = append(cs, map[string]any{"task_no": "OP-X", "amount_cents": float64(100), "plate_no": "鲁B1"})
	}
	return cosApproval{
		ID: "APV-8389C992A5FF4A2A", Action: "reconcile.backfill_missing",
		Payload: map[string]any{
			"day":        "2026-12-27",
			"summary":    map[string]any{"eligible_count": float64(29), "total_cents": float64(64793), "skipped": float64(1)},
			"candidates": cs,
		},
	}
}

func TestCosReconcileSummaryLine(t *testing.T) {
	got := cosReconcileSummaryLine(reconcileFixture())
	if got != "29 单 · 合计 ¥647.93 · 跳过 1 单 · 业务日 2026-12-27" {
		t.Fatalf("summary line = %q", got)
	}
	// 跳 0 不写；无 summary → 空
	ap := cosApproval{Payload: map[string]any{"summary": map[string]any{"eligible_count": float64(2), "total_cents": float64(1500), "skipped": float64(0)}}}
	if s := cosReconcileSummaryLine(ap); strings.Contains(s, "跳过") || !strings.Contains(s, "2 单") || !strings.Contains(s, "¥15.00") {
		t.Fatalf("zero-skipped line = %q", s)
	}
	if s := cosReconcileSummaryLine(cosApproval{}); s != "" {
		t.Fatalf("empty = %q", s)
	}
}

func TestCosReconcileCandLine(t *testing.T) {
	cs, _ := reconcileFixture().Payload["candidates"].([]any)
	m, _ := cs[0].(map[string]any)
	got := cosReconcileCandLine(m)
	for _, want := range []string{"OP-49736524", "鲁B50301T", "¥9.90", "小橘充电站 → 532DLD064"} {
		if !strings.Contains(got, want) {
			t.Fatalf("cand line 缺 %q：%q", want, got)
		}
	}
	if s := cosReconcileCandLine(map[string]any{}); s != "" {
		t.Fatalf("空 candidate 应空串：%q", s)
	}
}

func TestCosDiagActionable(t *testing.T) {
	yes := []string{"批准", "驳回", "验收", "返工", "同意", "通过", "建议批准", "建议驳回"}
	no := []string{"", "需核对", "建议需核对", "要你判断", "信息不足", "批准前需核对", "人工判断", "缺数据先补充"}
	for _, v := range yes {
		if !cosDiagActionable(v) {
			t.Fatalf("%q 应可采纳", v)
		}
	}
	for _, v := range no {
		if cosDiagActionable(v) {
			t.Fatalf("%q 不该出采纳", v)
		}
	}
}

func TestCosDiagPromptApprovalHasReconcileDetail(t *testing.T) {
	p := cosDiagPromptApproval(reconcileFixture())
	for _, want := range []string{
		"明细汇总：29 单 · 合计 ¥647.93 · 跳过 1 单",
		"候选明细（共 29 条，列前 5 条）",
		"- OP-49736524 · 鲁B50301T · ¥9.90",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt 缺 %q：\n%s", want, p)
		}
	}
	if strings.Count(p, "\n- ") != 5 {
		t.Fatalf("应只列前 5 条候选，got %d", strings.Count(p, "\n- "))
	}
	// 非补漏类审批不该带候选明细段
	p2 := cosDiagPromptApproval(cosApproval{Action: "platform.group_swap"})
	if strings.Contains(p2, "候选明细（共") {
		t.Fatal("group_swap 不该有补漏候选明细段")
	}
}
