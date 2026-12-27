package app

// 切片 2'2 守卫：过期判定/过滤匹配/payload 值格式化的纯函数（不连网）。

import (
	"strings"
	"testing"
	"time"
)

var apprNow = time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)

func TestCosApprExpired(t *testing.T) {
	cases := []struct {
		name string
		ts   string
		want bool
	}{
		{"无过期时间不判过期", "", false},
		{"未到期", "2026-12-28T09:00:00Z", false},
		{"已到期", "2026-12-28T08:11:34.489267Z", false}, // 08:11 > 08:00 未过
		{"早已过期", "2026-12-27T08:11:34Z", true},
		{"解析不了不判过期（不编语义）", "not-a-time", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ap := cosApproval{ExpiresAt: tc.ts}
			if got := cosApprExpired(ap, apprNow); got != tc.want {
				t.Fatalf("cosApprExpired(%q) = %v, want %v", tc.ts, got, tc.want)
			}
		})
	}
}

func TestCosApprMatch(t *testing.T) {
	ap := cosApproval{
		Action: "platform.group_swap",
		Payload: map[string]any{"summary": map[string]any{
			"old_vehicle_plate": "鲁B20104T",
			"task_count":        float64(4), // 非字符串值不进草堆
		}},
	}
	if !cosApprMatch(ap, "") {
		t.Fatal("空关键词应全放行")
	}
	if !cosApprMatch(ap, "group_swap") {
		t.Fatal("action 子串应命中")
	}
	if !cosApprMatch(ap, "鲁B20104") {
		t.Fatal("车牌（summary 字符串值）子串应命中")
	}
	if !cosApprMatch(ap, "GROUP_SWAP") { // 大小写不敏感
		t.Fatal("大写查询应大小写不敏感命中 action")
	}
	if cosApprMatch(ap, "不存在的词") {
		t.Fatal("无关词不应命中")
	}
}

func TestCosApprVal(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{nil, "无"},
		{"", "无"},
		{"  ", "无"},
		{true, "是"},
		{false, "否"},
		{float64(71), "71"},
		{float64(71.5), "71.5"},
		{[]any{}, "无"},
		{[]any{"a", "b"}, "a、b"},
		{map[string]any{"k": "v"}, "k=v"},
	}
	for _, tc := range cases {
		if got := cosApprVal(tc.in); got != tc.want {
			t.Fatalf("cosApprVal(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCosApprTime(t *testing.T) {
	got := cosApprTime("2026-12-28T08:11:34.489267Z")
	want := time.Date(2026, 12, 28, 8, 11, 34, 489267000, time.UTC).Local().Format("2006-01-02 15:04")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if s := cosApprTime("garbage"); !strings.Contains(s, "garbage") {
		t.Fatalf("解析不了应原样返回，got %q", s)
	}
}
