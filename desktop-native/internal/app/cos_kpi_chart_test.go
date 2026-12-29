package app

// KPI 图表化守卫：目标解析/达成度/维度结论/迷你趋势（纯函数）。
// 夹具按 curl 实测 operations-kpi / history 形状（2026-12-28）。

import "testing"

func f64p(v float64) *float64 { return &v }

func TestCosKPIParseTarget(t *testing.T) {
	cases := []struct {
		in  string
		num float64
		dir string
		ok  bool
	}{
		{"≥80%", 80, "higher", true},
		{"≤20%", 20, "lower", true},
		{"≤2%", 2, "lower", true},
		{"0 单", 0, "", true},
		{"0 项", 0, "", true},
		{"0%", 0, "", true},
		{"≥95%", 95, "higher", true},
		{"新鲜", 0, "", false}, // 非数字目标：不画条不编
		{"", 0, "", false},
	}
	for _, tc := range cases {
		num, dir, ok := cosKPIParseTarget(tc.in)
		if ok != tc.ok || (ok && (num != tc.num || dir != tc.dir)) {
			t.Fatalf("parse(%q) = (%v,%q,%v) want (%v,%q,%v)", tc.in, num, dir, ok, tc.num, tc.dir, tc.ok)
		}
	}
}

func TestCosKPIAttain(t *testing.T) {
	// 实测：存量签收率 53.1 vs ≥80% → 未达（ratio 66.4）
	r, met, ok := cosKPIAttain(f64p(53.1), "higher", "≥80%")
	if !ok || met || r < 66 || r > 67 {
		t.Fatalf("53.1 vs ≥80: r=%v met=%v ok=%v", r, met, ok)
	}
	// 达标（higher）：system 催办覆盖率 100 vs ≥95% → 绿 100
	if r, met, ok := cosKPIAttain(f64p(100), "higher", "≥95%"); !ok || !met || r != 100 {
		t.Fatalf("100 vs ≥95: %v %v %v", r, met, ok)
	}
	// lower 达标：回单 AI 识别失败率 0.4 vs ≤2% → 100
	if r, met, ok := cosKPIAttain(f64p(0.4), "lower", "≤2%"); !ok || !met || r != 100 {
		t.Fatalf("0.4 vs ≤2: %v %v %v", r, met, ok)
	}
	// lower 未达：回单待审批 25 vs ≤10% → ratio 10/25=40
	if r, met, ok := cosKPIAttain(f64p(25), "lower", "≤10%"); !ok || met || r != 40 {
		t.Fatalf("25 vs ≤10: %v %v %v", r, met, ok)
	}
	// lower 且目标 0：值 0 达标；值 3212 → 未达 ratio 0（不编接近度）
	if _, met, ok := cosKPIAttain(f64p(0), "lower", "0 单"); !ok || !met {
		t.Fatal("0 vs 0 单应达标")
	}
	if r, met, ok := cosKPIAttain(f64p(3212), "lower", "0 单"); !ok || met || r != 0 {
		t.Fatalf("3212 vs 0 单: %v %v %v", r, met, ok)
	}
	// 无值 → ok=false（不画条）
	if _, _, ok := cosKPIAttain(nil, "higher", "≥80%"); ok {
		t.Fatal("value nil 应 ok=false")
	}
	// 无目标 / 非数字目标 → ok=false
	if _, _, ok := cosKPIAttain(f64p(3), "lower", ""); ok {
		t.Fatal("无目标应 ok=false")
	}
	if _, _, ok := cosKPIAttain(f64p(1), "higher", "新鲜"); ok {
		t.Fatal("非数字目标应 ok=false")
	}
}

func TestCosKPIDimConclusion(t *testing.T) {
	dim := cosKPIDimension{Name: "履约结果", Metrics: []cosKPIMetric{
		{Key: "a", Value: f64p(53.1), Direction: "higher", Target: "≥80%"}, // 未达
		{Key: "b", Value: f64p(100), Direction: "higher", Target: "≥95%"},  // 达标
		{Key: "c", Value: f64p(9801), Direction: "none"},                   // 无目标（不算）
		{Key: "d", Value: nil, Status: "unavailable", Target: "≥80%"},      // 缺值（不算）
	}}
	if got := cosKPIDimConclusion(dim); got != "履约结果 · 1/2 达标" {
		t.Fatalf("conclusion = %q", got)
	}
	// 没有任何可算目标 → 空串（只显维度名，不编）
	dim2 := cosKPIDimension{Name: "x", Metrics: []cosKPIMetric{{Value: f64p(1), Direction: "none"}}}
	if got := cosKPIDimConclusion(dim2); got != "" {
		t.Fatalf("无可算目标应空：%q", got)
	}
}

func TestCosKPITrends(t *testing.T) {
	h := &cosKPIHistory{Granularity: coskpiGranDaily, Snapshots: []cosKPISnapshot{
		{PeriodKey: "2026-12-27", Metrics: map[string]cosKPIMetricSnap{"signed_rate": {Value: f64p(53.1)}, "x": {Value: nil}}},
		{PeriodKey: "2026-12-25", Metrics: map[string]cosKPIMetricSnap{"signed_rate": {Value: f64p(61.5)}, "x": {Value: nil}}},
		{PeriodKey: "2026-12-26", Metrics: map[string]cosKPIMetricSnap{"signed_rate": {Value: f64p(55.0)}}},
	}}
	tr := cosKPITrends(h)
	got := tr["signed_rate"]
	if len(got) != 3 || got[0] != 61.5 || got[1] != 55.0 || got[2] != 53.1 {
		t.Fatalf("应按 period_key 升序的 3 期：%v", got)
	}
	// 只有 1 个有效值的指标不给（1 期不画不编）
	if _, ok := tr["x"]; ok {
		t.Fatal("1 期不该给趋势")
	}
	// 非 daily → 不给
	if tr2 := cosKPITrends(&cosKPIHistory{Granularity: coskpiGranWeekly, Snapshots: h.Snapshots}); tr2 != nil {
		t.Fatal("weekly 不给趋势")
	}
	// 只有 1 期 snapshot → 不给
	if tr3 := cosKPITrends(&cosKPIHistory{Granularity: coskpiGranDaily, Snapshots: h.Snapshots[:1]}); tr3 != nil {
		t.Fatal("1 期快照不给趋势")
	}
}
