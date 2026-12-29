package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosPlatformTaskMatchesSearch(t *testing.T) {
	tk := cosPlatformTask{TaskNo: "DP-261229-001", PlateNo: "鲁B20132T", VehicleCode: "LHT-A",
		Origin: "532W", Dest: "532FN", Status: "enroute"}
	cases := []struct {
		q    string
		want bool
	}{
		{"", true},
		{"dp-261229", true},
		{"鲁b20132t", true},
		{"LHT-A", true},
		{"532FN", true},
		{"在途", true},
		{"DP-261230", false},
	}
	for _, c := range cases {
		if got := cosPlatformTaskMatchesSearch(tk, c.q); got != c.want {
			t.Errorf("cosPlatformTaskMatchesSearch(%q) = %v, want %v", c.q, got, c.want)
		}
	}
}

func TestCosOrderDiffItemMatches(t *testing.T) {
	f := &cosOrderDiffSide{FulfillmentStatus: "PICKED"}
	t2 := &cosOrderDiffSide{FulfillmentStatus: "SHIPPED"}
	it := cosOrderDiffItem{ExternalID: "O-1", Customer: "门店甲", ChangeType: "status", From: f, To: t2, RuleHits: []string{"R4"}}
	for q, want := range map[string]bool{
		"": true, "O-1": true, "门店甲": true, "已拣货": true, "已发货": true,
		"R4": true, "门店乙": false, "O-2": false,
	} {
		if got := cosOrderDiffItemMatches(it, q); got != want {
			t.Errorf("cosOrderDiffItemMatches(%q) = %v, want %v", q, got, want)
		}
	}
}

// TestCosUnmannedBriefSearchRender 无人车今日运营搜索渲染守卫：搜索框 + 本地过滤标注；
// 过滤生效（只留匹配任务）；主文案无英文残留。
func TestCosUnmannedBriefSearchRender(t *testing.T) {
	old := cosUnmannedSt
	st := &cosUnmannedState{
		tenant: "TEN-X",
		tasks: &cosPlatformTasks{
			Day: "2026-12-29", Total: 2, Counts: map[string]int{"enroute": 1, "planned": 1},
			Items: []cosPlatformTask{
				{TaskNo: "DP-261229-001", PlateNo: "鲁B20132T", Origin: "532W", Dest: "532FN", Status: "enroute", EffectiveStatus: "enroute"},
				{TaskNo: "DP-261229-002", PlateNo: "鲁B30094T", Origin: "532W", Dest: "532FN", Status: "planned", EffectiveStatus: "planned"},
			},
		},
		veh:    &cosVehicleSummary{Total: 1, Counts: map[string]int{"online": 1}},
		search: "鲁B20132T",
	}
	cosUnmannedSt = st
	t.Cleanup(func() { cosUnmannedSt = old })
	cosListTextPrev = map[*string]string{}
	panel := cosB1Panel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(2000).Children(func() {
			a.cosUnmannedBriefContent(c, panel, themeLightForTest())
		})
	}, 1120, 2020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "unmanned search", texts, []string{
		"搜索", "后端任务接口没有关键词参数——仅当前页本地过滤。",
		"进行中与待发任务 · 1 条（今日共 2）", "鲁B20132T",
	})
	cosBatch2NoLeak(t, "unmanned search", texts, []string{
		"鲁B30094T", "cosMatchText", "q=", "{", "}",
	})
}
