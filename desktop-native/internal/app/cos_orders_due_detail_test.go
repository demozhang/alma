package app

import "testing"

func TestCosOrdersTaskOverdueClickable(t *testing.T) {
	days := 22
	cases := []struct {
		name string
		s    cosOrdersTaskSample
		want bool
	}{
		{"overdue with order no", cosOrdersTaskSample{OrderNo: "7780", DueState: "overdue", OverdueDays: &days}, true},
		{"overdue without order no", cosOrdersTaskSample{OrderNo: "  ", DueState: "overdue"}, false},
		{"today is not clickable as overdue", cosOrdersTaskSample{OrderNo: "7780", DueState: "today"}, false},
		{"plain plan is not clickable", cosOrdersTaskSample{OrderNo: "7780", DueState: "plan"}, false},
	}
	for _, tc := range cases {
		if got := cosOrdersTaskOverdueClickable(tc.s); got != tc.want {
			t.Fatalf("%s: clickable=%v, want %v", tc.name, got, tc.want)
		}
	}
}
