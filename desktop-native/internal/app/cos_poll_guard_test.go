package app

// 轮询租户守卫回归（2026-12-28 事故：切到「无人车运营」后工作台仍显示盛包 10 张清理审批）。

import "testing"

func TestCosPollApplyAllowed(t *testing.T) {
	if !cosPollApplyAllowed("TEN-A", "TEN-A") {
		t.Fatal("同租户应允许写回")
	}
	for _, tc := range [][2]string{{"TEN-B", "TEN-A"}, {"", "TEN-A"}, {"TEN-A", ""}, {"", ""}} {
		if cosPollApplyAllowed(tc[0], tc[1]) {
			t.Fatalf("跨租户/空租户不应写回：cur=%q want=%q", tc[0], tc[1])
		}
	}
}
