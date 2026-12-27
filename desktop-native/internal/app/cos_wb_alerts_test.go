package app

// 工作台异常摘要守卫：报警摘要 top-N（排序沿用 cosalertsSortRules error>warn>info、
// 同级 count 降序）+ 剩余计数。

import "testing"

func TestCosWbAlertsTop(t *testing.T) {
	rules := []cosAlertRule{
		{Rule: "R5", Severity: "info", Count: 3348},
		{Rule: "R4", Severity: "warn", Count: 3242},
		{Rule: "R1", Severity: "error", Count: 1917},
		{Rule: "R2", Severity: "error", Count: 2},
		{Rule: "R7", Severity: "warn", Count: 143},
		{Rule: "R9", Severity: "warn", Count: 16},
	}
	top, rest := cosWbAlertsTop(rules, 5)
	if len(top) != 5 || rest != 1 {
		t.Fatalf("top=%d rest=%d", len(top), rest)
	}
	want := []string{"R1", "R2", "R4", "R7", "R9"} // error 降序 → warn 降序 → info
	for i, w := range want {
		if top[i].Rule != w {
			t.Fatalf("top[%d]=%s want %s（顺序应 error>warn>info、同级 count 降序）", i, top[i].Rule, w)
		}
	}
	// 不足 n 条 → 全给且 rest=0
	all, r2 := cosWbAlertsTop(rules[:3], 5)
	if len(all) != 3 || r2 != 0 {
		t.Fatalf("不足 n：len=%d rest=%d", len(all), r2)
	}
	// 空输入不 panic
	if got, r3 := cosWbAlertsTop(nil, 5); len(got) != 0 || r3 != 0 {
		t.Fatal("空输入应 0/0")
	}
}
