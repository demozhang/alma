package app

// 切片 2'7 守卫：通知三桶的桶名映射与角标口径（纯函数）。

import "testing"

func TestCosTodoBucketLabel(t *testing.T) {
	cases := map[string]string{
		"reply":      "待回复",
		"relay_gate": "接力闸",
		"review":     "待复核",
		"stuck":      "卡住",
		"approval":   "待审批",
		"proactive":  "主动巡检",
		"learning":   "学习",
		"weird_new":  "weird_new", // 未知桶如实原样，不编
	}
	for in, want := range cases {
		if got := cosTodoBucketLabel(in); got != want {
			t.Fatalf("cosTodoBucketLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCosTodoBadgeCount(t *testing.T) {
	items := []cosInboxItem{
		{Bucket: "review", Priority: 2},                  // 三桶非 L2 → 计
		{Bucket: "reply", Priority: 1},                   // 三桶非 L2 → 计
		{Bucket: "review", Priority: 4},                  // 三桶但自身是 L2 → 不重复计
		{Bucket: "relay_gate", Priority: 3}, // priority>=3 → L2 判定内，不重复计
		{Bucket: "learning", Priority: 2},                // 非三桶 → 不计
	}
	// L2 计数来自 levels（服务端）；这里 levels 给 7 模拟真实混合。
	got := cosTodoBadgeCount(map[string]int{"L2": 7}, items)
	if got != 9 { // 7 + review(非L2) + reply(非L2)
		t.Fatalf("badge = %d, want 9", got)
	}
	if got := cosTodoBadgeCount(nil, nil); got != 0 {
		t.Fatalf("空数据应为 0，got %d", got)
	}
}
