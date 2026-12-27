package app

// 切片 2'5 守卫：L2 门控的纯判定函数（cosNewApprovalIDs）。
// 门控语义：首轮只建基线不通知；只有「基线里没有的新 id」才触发 L2——
// 本测试锁死集合对比的保序与去重语义，通知通道本身（osascript）不在此测。

import "testing"

func TestCosNewApprovalIDs(t *testing.T) {
	cases := []struct {
		name      string
		prev, cur []string
		want      []string
	}{
		{"首轮有基线前的空基线", []string{}, []string{"A", "B"}, []string{"A", "B"}},
		{"无新增", []string{"A", "B"}, []string{"A", "B"}, nil},
		{"新增一张", []string{"A"}, []string{"A", "B"}, []string{"B"}},
		{"新增多张保序", []string{"A", "C"}, []string{"C", "D", "A", "E"}, []string{"D", "E"}},
		{"删了不算新增", []string{"A", "B"}, []string{"A"}, nil},
		{"既删又增", []string{"A", "B"}, []string{"A", "C"}, []string{"C"}},
		{"全空", []string{}, []string{}, nil},
		{"cur 空（全批完）", []string{"A"}, []string{}, nil},
		{"基线内重复 id 不影响判定", []string{"A", "A"}, []string{"A", "B"}, []string{"B"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosNewApprovalIDs(tc.prev, tc.cur)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v want %v", got, tc.want)
				}
			}
		})
	}
}
