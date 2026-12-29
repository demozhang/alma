package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosVehicleMatchesSearch(t *testing.T) {
	v := cosVehicle{
		Code: "LHT-A", PlateNo: "鲁B20132T", Vin: "VIN123", Model: "X6",
		LocationText: "充电站附近", Status: "online", DisplayStatus: "正常",
	}
	cases := []struct {
		q    string
		want bool
	}{
		{"", true},
		{"鲁b20132t", true},
		{"lht-a", true},
		{"VIN123", true},
		{"X6", true},
		{"充电站", true},
		{"正常", true},
		{"鲁b 充电站", true},
		{"鲁C", false},
	}
	for _, c := range cases {
		if got := cosVehicleMatchesSearch(v, c.q); got != c.want {
			t.Errorf("cosVehicleMatchesSearch(%q) = %v, want %v", c.q, got, c.want)
		}
	}
}

// TestCosVehiclesSearchRender 车辆页搜索渲染守卫：搜索框 + 清空 + 本地过滤标注；
// 搜索过滤生效（只留匹配车）；主文案无英文残留。
func TestCosVehiclesSearchRender(t *testing.T) {
	old := cosvehiclesSt
	batt := 88.0
	st := &cosvehiclesState{
		tenant: "TEN-X",
		data: &cosVehiclesData{
			List: &cosVehiclesListResp{
				Total: 2, Counts: map[string]int{"online": 1, "offline": 1},
				DisplayCounts: map[string]int{"正常": 1, "离线": 1},
				Items: []cosVehicle{
					{Code: "LHT-A", PlateNo: "鲁B20132T", Status: "online", DisplayStatus: "正常", BatteryPercent: &batt},
					{Code: "LHT-B", PlateNo: "鲁B30094T", Status: "offline", DisplayStatus: "离线", BatteryPercent: &batt},
				},
			},
			Summary: &cosVehicleSummaryResp{Total: 2, Counts: map[string]int{"online": 1, "offline": 1}},
		},
		search: "鲁B20132T",
	}
	cosvehiclesSt = st
	t.Cleanup(func() { cosvehiclesSt = old })
	cosListTextPrev = map[*string]string{}
	panel := cosB1Panel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1500).Children(func() {
			a.cosvehiclesContent(c, panel, themeLightForTest())
		})
	}, 1120, 1520)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "vehicles search", texts, []string{
		"搜索", "清空搜索", "后端车辆接口没有关键词参数——仅当前页本地过滤。",
		"鲁B20132T",
	})
	cosBatch2NoLeak(t, "vehicles search", texts, []string{
		"鲁B30094T", "q=", "search=", "{", "}",
	})
}
