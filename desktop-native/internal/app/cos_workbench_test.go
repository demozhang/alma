package app

// 工作台筛选/分诊计数守卫（纯函数）。

import (
	"testing"
	"time"
)

func TestCosWbMatch(t *testing.T) {
	d := cosDiagGet()
	d.status["k-auto"] = "done"
	d.verdict["k-auto"] = "批准"
	d.status["k-check"] = "done"
	d.verdict["k-check"] = "需核对"
	d.status["k-none"] = ""
	d.status["k-run"] = "running"
	t.Cleanup(func() {
		delete(d.status, "k-auto")
		delete(d.status, "k-check")
		delete(d.status, "k-none")
		delete(d.status, "k-run")
	})

	cases := []struct {
		filter string
		key    string
		over   bool
		want   bool
	}{
		{"", "k-none", false, true},
		{"overdue", "k-none", true, true},
		{"overdue", "k-none", false, false},
		{"auto", "k-auto", false, true},
		{"auto", "k-check", false, false},
		{"check", "k-check", false, true},
		{"judge", "k-auto", false, false},
		{"none", "k-none", false, true},
		{"none", "k-run", false, true}, // 诊断中/失败/未诊断都算未诊断
		{"none", "k-auto", false, false},
	}
	for _, tc := range cases {
		if got := cosWbMatch(tc.filter, tc.key, tc.over); got != tc.want {
			t.Fatalf("match(%q,%q,%v)=%v want %v", tc.filter, tc.key, tc.over, got, tc.want)
		}
	}
}

func TestCosApprOverdue(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	old := cosApproval{RequestedAt: "2026-12-27T00:00:00Z"} // 36h 前
	fresh := cosApproval{RequestedAt: "2026-12-28T06:00:00Z"}
	noTime := cosApproval{}
	if !cosApprOverdue(old, now) {
		t.Fatal("36h 未处理应算超时")
	}
	if cosApprOverdue(fresh, now) {
		t.Fatal("6h 不算超时")
	}
	if cosApprOverdue(noTime, now) {
		t.Fatal("时间缺失不编超时")
	}
	if !cosApprOverdue(cosApproval{ExpiresAt: "2026-12-28T00:00:00Z"}, now) {
		t.Fatal("已过期应算超时")
	}
}
