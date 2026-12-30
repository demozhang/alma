package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosPlanTaskMatchesSearch(t *testing.T) {
	r := cosPlanTaskRow{
		TaskNo: "DP-261229-001", VehiclePlate: "鲁B20132T", VehicleCode: "LHT-A",
		Origin: "532W", Dest: "532FN", OriginName: "小橘充电站", DestName: "台湾花园营业店",
		RequiredCabinDisplay: "X6", BatchID: 1649, ChangedSrcLabel: "调排布",
		SurfaceStatusLabel: "待发",
	}
	cases := []struct {
		q    string
		want bool
	}{
		{"DP-261229", true},
		{"dp-261229", true}, // 大小写不敏感
		{"鲁b20132t", true},  // 车牌大小写
		{"小橘", true},        // 起点名
		{"台湾花园", true},      // 终点名
		{"X6", true},        // 车型
		{"1649", true},      // 批次号
		{"调排布", true},       // 变更来源
		{"待发", true},        // 状态标签
		{"小橘 台湾花园", true},   // 多词跨字段
		{"小橘 不存在", false},   // 缺一词
		{"DP-261230", false},
	}
	for _, c := range cases {
		if got := cosPlanTaskMatchesSearch(r, c.q); got != c.want {
			t.Errorf("cosPlanTaskMatchesSearch(%q) = %v, want %v", c.q, got, c.want)
		}
	}
	if !cosMatchText("", cosPlanTaskSearchText(r)...) {
		t.Errorf("empty search should match all")
	}
}

// TestPlatformPlanTasksDayParam 后端 day 参数真的传过去（真值：plan-tasks?day= 存在）。
func TestPlatformPlanTasksDayParam(t *testing.T) {
	var gotDay string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		gotDay = r.URL.Query().Get("day")
		fmt.Fprint(w, `{"source":"prod-plan-tasks","day":"2026-12-28","date":"2026-12-28",
			"counts":{},"rows":[],"by_vehicle":[]}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	if _, err := c.platformPlanTasksForDay("TEN-U", "2026-12-28"); err != nil {
		t.Fatalf("platformPlanTasksForDay: %v", err)
	}
	if gotDay != "2026-12-28" {
		t.Fatalf("day param not passed, got %q", gotDay)
	}
	if _, err := c.platformPlanTasksFor("TEN-U"); err != nil {
		t.Fatalf("platformPlanTasksFor: %v", err)
	}
	if gotDay != "" {
		t.Fatalf("empty day should not be sent, got %q", gotDay)
	}
}

// TestCosPlanFilterBarRender 排布表筛选渲染守卫：搜索条 + 日期条 + chips +
// 车辆校验说明 + 徽标点击筛选；主文案无英文残留。
func TestCosPlanFilterBarRender(t *testing.T) {
	old := cosplanSt
	cosplanSt = &cosplanState{
		tenant: "TEN-X", fetched: "",
		data: &cosPlanTasksResp{
			Source: "prod-plan-tasks", Day: "2026-12-29", Date: "2026-12-29",
			Counts: cosPlanCounts{Total: 2, Changed: 1},
			Rows: []cosPlanTaskRow{
				{TaskNo: "DP-261229-001", OriginName: "小橘充电站", DestName: "台湾花园营业店",
					VehiclePlate: "鲁B20132T", VehicleOK: false, BillingWarn: true, BatchID: 1649,
					Changed: true, SurfaceStatusLabel: "待发"},
				{TaskNo: "DP-261229-002", OriginName: "西站", DestName: "东站",
					VehicleOK: true, BatchID: 1650},
			},
		},
	}
	t.Cleanup(func() { cosplanSt = old })
	cosListTextPrev = map[*string]string{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1600).Children(func() {
			a.cosplanContent(c, panel, themeLightForTest())
		})
	}, 1120, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "plan filters", texts, []string{
		"搜索", "日期", "今天", "昨天", "自定义",
		"全部 2", "有变更 1", "车辆校验 1", "未匹配 2", "未派车 1", "计费告警 1", "无坐标 2",
		"排布表", "2 个任务",
	})
	cosBatch2NoLeak(t, "plan filters", texts, []string{
		"vehicle_warn", "cosMatchText", "YYYY-MM-DD", "{", "}", "plan-filter-",
	})
	// 点行内「车辆校验」徽标 → 筛选激活 + 中文说明出现
	if err := tt.Click("车辆校验"); err != nil {
		t.Fatalf("click 车辆校验 badge: %v", err)
	}
	tt.Frame()
	if cosplanSt.filter != "vehicle_warn" {
		t.Fatalf("badge click should set vehicle_warn filter, got %q", cosplanSt.filter)
	}
	texts = strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "plan vehicle warn desc", texts, []string{
		"车辆校验是什么", "平台在排布表里给这些任务标了「车辆校验」未通过",
		"具体校验原因平台当前没有随行返回", "清空筛选",
	})
	cosBatch2NoLeak(t, "plan vehicle warn desc", texts, []string{"vehicle_ok", "VehicleOK", "{", "}"})
	// 搜索本地过滤（仅当前页标注）
	cosplanSt.search = "台湾花园"
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "DP-261229-001") || strings.Contains(texts, "DP-261229-002") {
		t.Fatalf("search local filter broken:\n%s", texts)
	}
	if !strings.Contains(texts, "搜索仅当前页本地过滤") {
		t.Fatalf("local filter note missing:\n%s", texts)
	}
	// 清空筛选
	if err := tt.Click("清空筛选"); err != nil {
		t.Fatalf("click 清空筛选: %v", err)
	}
	tt.Frame()
	if cosplanSt.search != "" || cosplanSt.filter != "" {
		t.Fatalf("clear filters broken: %+v", cosplanSt)
	}
}
