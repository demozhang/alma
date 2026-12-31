package app

import (
	"fmt"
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
		"搜索", "后端任务接口没有关键词参数——仅搜今日已加载任务（数据日 2026-12-29）；不搜历史/跨日。",
		"今日任务 · 匹配 1 条（今日共 2）", "鲁B20132T",
	})
	cosBatch2NoLeak(t, "unmanned search", texts, []string{
		"鲁B30094T", "cosMatchText", "q=", "{", "}",
	})
}

// 今日运营任务搜索扩为当日全量：先取 cosActiveTasks(...,10) 再过滤会漏掉第 11 条之后的
// 进行中/待发任务，也搜不到已完成/已取消。cosSearchTasks 直接过滤 t.Items 全量。
func TestCosSearchTasksCoversFullDayBeyondTopTen(t *testing.T) {
	items := make([]cosPlatformTask, 0, 16)
	for i := 1; i <= 11; i++ {
		items = append(items, cosPlatformTask{
			TaskNo: fmt.Sprintf("T%02d-在途", i), Status: "enroute", EffectiveStatus: "enroute",
			PlannedDepartAt: fmt.Sprintf("2026-12-31T08:%02d:00+08:00", i),
		})
	}
	items = append(items,
		cosPlatformTask{TaskNo: "T12-完成", Status: "completed", EffectiveStatus: "completed", CompletedAt: "2026-12-31T15:00:00+08:00"},
		cosPlatformTask{TaskNo: "T13-完成", Status: "completed", EffectiveStatus: "completed", CompletedAt: "2026-12-31T16:00:00+08:00"},
		cosPlatformTask{TaskNo: "T14-取消", Status: "cancelled", EffectiveStatus: "cancelled"},
	)
	// 旧路径先截前 10 条：T11 之后的在途任务不在旧搜索范围里。
	oldActive := cosActiveTasks(items, 10)
	if len(oldActive) != 10 {
		t.Fatalf("旧路径应截断为 10 条，got %d", len(oldActive))
	}
	for _, tk := range oldActive {
		if tk.TaskNo == "T11-在途" {
			t.Fatal("旧路径不应包含第 11 条在途任务（前提校验）")
		}
	}
	for _, tc := range []struct {
		q    string
		want []string
	}{
		{"T11-在途", []string{"T11-在途"}},
		{"T12-完成", []string{"T12-完成"}},
		{"已完成", []string{"T12-完成", "T13-完成"}},
		{"已取消", []string{"T14-取消"}},
		{"T14 取消", []string{"T14-取消"}},
		{"不存在的关键词", nil},
	} {
		got := cosSearchTasks(items, tc.q)
		if len(got) != len(tc.want) {
			t.Errorf("q=%q got %d 条 want %d 条: %+v", tc.q, len(got), len(tc.want), got)
			continue
		}
		for i := range tc.want {
			if got[i].TaskNo != tc.want[i] {
				t.Errorf("q=%q [%d] = %q want %q", tc.q, i, got[i].TaskNo, tc.want[i])
			}
		}
	}
	if got := cosSearchTasks(items, "   "); got != nil {
		t.Errorf("空查询应返回 nil（保留原进行中/待发视图），got %+v", got)
	}
	// 任务 ID 也可搜。
	if got := cosSearchTasks([]cosPlatformTask{{TaskNo: "T-ID", TaskID: 123456, Status: "enroute"}}, "123456"); len(got) != 1 {
		t.Errorf("应能按 task_id 搜到任务，got %+v", got)
	}
}

func TestCosSearchTasksSortsByStatusRank(t *testing.T) {
	items := []cosPlatformTask{
		{TaskNo: "排序-取消", Status: "cancelled", EffectiveStatus: "cancelled"},
		{TaskNo: "排序-完成", Status: "completed", EffectiveStatus: "completed"},
		{TaskNo: "排序-待发", Status: "planned", EffectiveStatus: "planned", PlannedDepartAt: "2026-12-31T09:00:00+08:00"},
		{TaskNo: "排序-在途", Status: "enroute", EffectiveStatus: "enroute", PlannedDepartAt: "2026-12-31T10:00:00+08:00"},
	}
	got := cosSearchTasks(items, "排序")
	want := []string{"排序-在途", "排序-待发", "排序-完成", "排序-取消"}
	if len(got) != len(want) {
		t.Fatalf("got %d 条 want %d 条", len(got), len(want))
	}
	for i := range want {
		if got[i].TaskNo != want[i] {
			t.Errorf("排序[%d] = %q want %q", i, got[i].TaskNo, want[i])
		}
	}
}

// 渲染验证：搜索后结果卡替换为「今日任务 · 匹配…」，能显示前 10 条之外的已完成任务；
// 无匹配时明确说是「今日任务里没有匹配」而不是“当前没有在途或待发任务”。
func TestCosUnmannedBriefSearchIncludesCompletedAndEmptyState(t *testing.T) {
	items := make([]cosPlatformTask, 0, 15)
	for i := 1; i <= 12; i++ {
		items = append(items, cosPlatformTask{
			TaskNo: fmt.Sprintf("DP-261231-%03d", i), PlateNo: fmt.Sprintf("鲁B%05dT", i),
			Origin: "532W", Dest: "532FN", Status: "enroute", EffectiveStatus: "enroute",
		})
	}
	items = append(items,
		cosPlatformTask{TaskNo: "DP-261231-013", PlateNo: "鲁B99901T", Origin: "532W", Dest: "532FN",
			Status: "completed", EffectiveStatus: "completed", CompletedAt: "2026-12-31T15:00:00+08:00"},
		cosPlatformTask{TaskNo: "DP-261231-014", PlateNo: "鲁B99902T", Origin: "532W", Dest: "532FN",
			Status: "completed", EffectiveStatus: "completed", CompletedAt: "2026-12-31T16:00:00+08:00"},
		cosPlatformTask{TaskNo: "DP-261231-015", PlateNo: "鲁B99903T", Origin: "532W", Dest: "532FN",
			Status: "cancelled", EffectiveStatus: "cancelled"},
	)
	old := cosUnmannedSt
	st := &cosUnmannedState{
		tenant: "TEN-X",
		tasks: &cosPlatformTasks{Day: "2026-12-31", Total: 15, Counts: map[string]int{"enroute": 12, "completed": 2, "cancelled": 1},
			Items: items},
		veh:    &cosVehicleSummary{Total: 1, Counts: map[string]int{"online": 1}},
		search: "DP-261231-013",
	}
	cosUnmannedSt = st
	t.Cleanup(func() { cosUnmannedSt = old })
	cosListTextPrev = map[*string]string{}
	panel := cosB1Panel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(3200).Children(func() {
			a.cosUnmannedBriefContent(c, panel, themeLightForTest())
		})
	}, 1120, 3220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "unmanned completed search", texts, []string{
		"今日任务 · 匹配 1 条（今日共 15）", "DP-261231-013", "已完成",
		"仅搜今日已加载任务（数据日 2026-12-31）",
	})
	if strings.Contains(texts, "DP-261231-014") || strings.Contains(texts, "DP-261231-001") {
		t.Errorf("搜索只应显示命中的已完成任务，不应带出未命中任务\n%s", texts)
	}
	// 无匹配：明确是搜索无结果，与“当前没有在途或待发任务”区分。
	st.search = "不存在的关键词"
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "unmanned no search hit", texts, []string{
		"今日任务 · 匹配 0 条（今日共 15）",
		"今日任务里没有匹配“不存在的关键词”（已搜今日全部 15 条）",
	})
	if strings.Contains(texts, "当前没有在途或待发任务") {
		t.Errorf("搜索无结果不应显示成“当前没有在途或待发任务”\n%s", texts)
	}
	// 清空搜索恢复原「进行中与待发」视图（最多 10 条）。
	st.search = ""
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "unmanned search cleared", texts, []string{
		"进行中与待发任务 · 10 条（今日共 15）", "DP-261231-001",
	})
}
