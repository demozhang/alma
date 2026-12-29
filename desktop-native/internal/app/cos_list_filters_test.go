package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosMatchTextWordsAndCase(t *testing.T) {
	cases := []struct {
		q    string
		hay  []string
		want bool
	}{
		{"", nil, true},
		{"  ", []string{"anything"}, true},
		{"DP-261229", []string{"dp-261229-001"}, true}, // 大小写不敏感
		{"鲁b20132t", []string{"鲁B20132T"}, true},       // 车牌大小写
		{"盛包 订单", []string{"盛包订单中心", "客户甲"}, true},     // 多词跨字段 AND
		{"盛包 订单", []string{"盛包配送"}, false},             // 缺一词不命中
		{"小橘 充电站", []string{"小橘充电站"}, true},            // 多词同字段
		{"  小橘   ", []string{"小橘充电站"}, true},           // trim
		{"不存在", []string{"盛包", "订单"}, false},
		{"xyz", []string{"", "—"}, false}, // 空 hay 不命中
	}
	for i, c := range cases {
		if got := cosMatchText(c.q, c.hay...); got != c.want {
			t.Errorf("case %d cosMatchText(%q, %v) = %v, want %v", i, c.q, c.hay, got, c.want)
		}
	}
}

func TestCosDateRangeResolvePresets(t *testing.T) {
	today := "2026-12-29"
	cases := []struct {
		key      string
		wantFrom string
		wantTo   string
	}{
		{cosDatePresetToday, "2026-12-29", "2026-12-29"},
		{cosDatePresetYesterday, "2026-12-28", "2026-12-28"},
		{cosDatePresetLast7, "2026-12-23", "2026-12-29"},
		{cosDatePresetLast30, "2026-11-30", "2026-12-29"},
		{cosDatePresetCustom, "", ""},
		{"bogus", "", ""},
	}
	for _, c := range cases {
		from, to := cosDateRangeResolve(c.key, today)
		if from != c.wantFrom || to != c.wantTo {
			t.Errorf("cosDateRangeResolve(%q, %s) = %q,%q want %q,%q", c.key, today, from, to, c.wantFrom, c.wantTo)
		}
	}
	if from, to := cosDateRangeResolve(cosDatePresetToday, "not-a-date"); from != "" || to != "" {
		t.Errorf("bad today should resolve empty, got %q %q", from, to)
	}
	// 跨月：近 30 天（1 月 15 日往回 29 天 = 去年 12 月 17 日）
	from, to := cosDateRangeResolve(cosDatePresetLast30, "2027-01-15")
	if from != "2026-12-17" || to != "2027-01-15" {
		t.Errorf("month boundary: got %q %q", from, to)
	}
	if d := cosDayResolve(cosDatePresetYesterday, "2026-12-29"); d != "2026-12-28" {
		t.Errorf("cosDayResolve yesterday = %q", d)
	}
	if !cosDateIsValid("2026-12-29") || cosDateIsValid("2026-13-01") || cosDateIsValid("12/29") || cosDateIsValid("") {
		t.Errorf("cosDateIsValid wrong")
	}
}

func TestCosDateRangePresetsLabelsChinese(t *testing.T) {
	var all []string
	for _, pr := range cosDateRangePresets() {
		all = append(all, pr.Label)
	}
	for _, pr := range cosDayPresets() {
		all = append(all, pr.Label)
	}
	joined := strings.Join(all, "|")
	for _, want := range []string{"今天", "昨天", "近 7 天", "近 30 天", "自定义"} {
		if !strings.Contains(joined, want) {
			t.Errorf("preset labels missing %q in %q", want, joined)
		}
	}
	for _, bad := range []string{"today", "yesterday", "last7", "last30", "custom", "YYYY"} {
		if strings.Contains(joined, bad) {
			t.Errorf("preset labels leaked %q", bad)
		}
	}
}

// TestCosListFilterBarRender 渲染守卫：搜索框 + 日期范围条（预设 + 起止输入 + 清空筛选）
// 主文案无英文残留；预设点击后起止解析正确。
func TestCosListFilterBarRender(t *testing.T) {
	cosListTextPrev = map[*string]string{}
	st := &cosListFilterState{}
	changes := 0
	onChange := func() { changes++ }
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	_ = panel
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(800).Children(func() {
			cosListSearchInput(c, themeLightForTest(), "t1", "搜索", "搜任务号 / 车牌", &st.Search, onChange)
			cosDateRangeBar(c, themeLightForTest(), "t1", st, cosDateRangePresets(), onChange)
			cosClearFiltersLink(c, themeLightForTest(), "t1-clear", st, onChange)
			cosLocalFilterNote(c, themeLightForTest(), "仅当前页本地过滤")
		})
	}, 1120, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "list-filters", texts, []string{
		"搜索", "日期", "今天", "昨天", "近 7 天", "近 30 天", "自定义", "仅当前页本地过滤",
	})
	cosBatch2NoLeak(t, "list-filters", texts, []string{
		"today", "yesterday", "last7", "last30", "custom", "YYYY-MM-DD", "onInput", "{", "}",
	})
	// 点「今天」：预设生效，起止解析成今天
	if err := tt.Click("今天"); err != nil {
		t.Fatalf("click 今天: %v", err)
	}
	tt.Frame()
	if st.DatePreset != cosDatePresetToday || st.DateFrom != cosOpsToday() || st.DateTo != cosOpsToday() {
		t.Fatalf("preset today not applied: %+v", st)
	}
	if changes == 0 {
		t.Fatalf("onChange not fired on preset click")
	}
	if !st.cosListActive() {
		t.Fatalf("filter should be active after preset")
	}
	// 清空筛选
	if err := tt.Click("清空筛选"); err != nil {
		t.Fatalf("click 清空筛选: %v", err)
	}
	tt.Frame()
	if st.cosListActive() {
		t.Fatalf("filter not cleared: %+v", st)
	}
	// 非法日期提示
	st.DateFrom = "2026/12/29"
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "起始日期样式不对") {
		t.Fatalf("invalid date hint missing:\n%s", texts)
	}
}
