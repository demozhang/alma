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

func TestCosPalFilter(t *testing.T) {
	items := []cosPalItem{
		{key: "wb", label: "工作台"},
		{key: "refresh", label: "刷新当前数据"},
		{key: "digest", label: "深挖今天（开协作房间）"},
	}
	if got := cosPalFilter(items, ""); len(got) != 3 {
		t.Fatalf("空查询应全返回，got %d", len(got))
	}
	if got := cosPalFilter(items, "刷新"); len(got) != 1 || got[0].key != "refresh" {
		t.Fatalf("子串匹配失败：%v", got)
	}
	if got := cosPalFilter(items, "DIGEST"); len(got) != 1 || got[0].key != "digest" {
		t.Fatalf("key 大小写不敏感匹配失败：%v", got)
	}
	if got := cosPalFilter(items, "不存在的命令"); len(got) != 0 {
		t.Fatalf("无匹配应空：%v", got)
	}
}
