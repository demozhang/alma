package app

// 「深挖今天」摘要拼装守卫（只拼内存数据；无数据 ok=false 不编）。

import (
	"strings"
	"testing"
)

func TestCosDigestPrompt(t *testing.T) {
	if _, ok := cosDigestPrompt(&cosPanel{}); ok {
		t.Fatal("没有任何已加载数据应 ok=false（不编）")
	}
	s := &cosPanel{}
	s.brief = &cosBrief{}
	s.brief.TodayOrders.Count = 153
	s.brief.TodayOrders.PreviousDayCount = 71
	s.brief.TodayOrders.AmountTotal = 26941.55
	s.brief.Execution.ActiveOrders = 9796
	s.brief.Execution.SignedRate = 52.5
	s.brief.Workflow.Total = 22010
	s.brief.Workflow.ManualPending = 7323
	s.approvals = make([]cosApproval, 3)
	prompt, ok := cosDigestPrompt(s)
	if !ok {
		t.Fatal("有 brief 应 ok")
	}
	for _, want := range []string{"今日运营", "153", "26941.55", "52.5%", "待批审批 3 张", "只给建议"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt 缺 %q：%s", want, prompt)
		}
	}
}
