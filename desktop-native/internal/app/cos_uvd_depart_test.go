package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosDepartTestNow() time.Time {
	return time.Date(2027, 1, 1, 14, 50, 0, 0, cosDepartZone())
}

func TestCosDepartDeviationAndChainPure(t *testing.T) {
	now := cosDepartTestNow()
	cases := []struct {
		name                string
		planned, dispatched string
		now                 time.Time
		wantText, wantTone  string
	}{
		{"晚发", "2027-01-01T15:00:00", "2027-01-01T15:08:00", now, "晚发 8 分钟", "late"},
		{"早发", "2027-01-01T15:00:00", "2027-01-01T14:57:00", now, "早发 3 分钟", "early"},
		{"准点", "2027-01-01T15:00:00", "2027-01-01T15:00:30", now, "准点发车", "ok"},
		{"待发车", "2027-01-01T15:00:00", "", now, "待发车", "pending"},
		{"已过计划 35 分钟", "2027-01-01T15:00:00", "", time.Date(2027, 1, 1, 15, 35, 0, 0, cosDepartZone()), "已过计划发车 35 分钟", "late"},
		{"超过 2 小时按小时说", "2027-01-01T10:00:00", "", time.Date(2027, 1, 1, 13, 5, 0, 0, cosDepartZone()), "已过计划发车 3 小时 5 分钟", "late"},
		{"带时区计划转北京时间比较", "2027-01-01T07:00:00Z", "2027-01-01T15:05:00", now, "晚发 5 分钟", "late"},
		{"缺计划", "", "2027-01-01T15:05:00", now, "", "none"},
	}
	for _, tc := range cases {
		gotText, gotTone := cosDepartDeviationText(tc.planned, tc.dispatched, tc.now)
		if gotText != tc.wantText || gotTone != tc.wantTone {
			t.Errorf("%s: got (%q,%q) want (%q,%q)", tc.name, gotText, gotTone, tc.wantText, tc.wantTone)
		}
	}

	// 链：实际发车（含偏差）+ 到站/预计到达。
	late := cosDepartClock{PlannedAt: "2027-01-01T15:00:00", DispatchedAt: "2027-01-01T15:08:00", ArrivedAt: "2027-01-01T15:40:00", Status: "completed"}
	if got, want := cosDepartChainLine(late, now), "实际发车 2027-01-01 15:08（晚发 8 分钟） · 到站 2027-01-01 15:40"; got != want {
		t.Errorf("arrived chain=%q want %q", got, want)
	}
	pend := cosDepartClock{PlannedAt: "2027-01-01T15:00:00", Status: "planned"}
	if got, want := cosDepartChainLine(pend, now), "实际发车 待发车 · 预计到达 源端未提供"; got != want {
		t.Errorf("pending chain=%q want %q", got, want)
	}
	// 已发车/在途但源端缺 dispatched_at：不编差，如实写「源端未提供」。
	enroute := cosDepartClock{PlannedAt: "2027-01-01T15:00:00", Status: "enroute"}
	if got, want := cosDepartChainLine(enroute, now), "实际发车 源端未提供 · 预计到达 源端未提供"; got != want {
		t.Errorf("enroute missing dispatch chain=%q want %q", got, want)
	}

	// 详情完整链。
	detail := cosDepartDetailLine(late, now)
	if want := "计划发车 2027-01-01 15:00 → 实际发车 2027-01-01 15:08（晚发 8 分钟） → 到站 2027-01-01 15:40"; detail != want {
		t.Errorf("detail line=%q want %q", detail, want)
	}
	detailPend := cosDepartDetailLine(pend, now)
	if want := "计划发车 2027-01-01 15:00 → 实际发车 待发车 → 预计到达 源端未提供"; detailPend != want {
		t.Errorf("detail pending=%q want %q", detailPend, want)
	}
	if note := cosDepartETAGapNote(late); note != "" {
		t.Errorf("已到站不应再提示 ETA 缺口: %q", note)
	}
	if note := cosDepartETAGapNote(pend); !strings.Contains(note, "预计到达（ETA）：源端未提供") {
		t.Errorf("未到站应如实标 ETA 源端未提供: %q", note)
	}
}

func TestCosUVDDepartChainRenderedInBriefTaskRow(t *testing.T) {
	tk := cosPlatformTask{
		TaskNo: "DP-270101-045", PlateNo: "鲁B30054T", Origin: "起点", Dest: "终点",
		PlannedDepartAt: "2027-01-01T15:00:00", DispatchedAt: "2027-01-01T15:08:00",
		Status: "enroute", EffectiveStatus: "enroute",
	}
	s := &cosPanel{client: &cosClient{tenant: "TEN-UVD", role: "owner"}, prefix: "uvd-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(520).Children(func() {
			(&App{}).cosUnmannedBriefTaskRow(c, s, themeLightForTest(), tk, false)
		})
	}, 540, 300)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"车牌 鲁B30054T · 计划发车 2027-01-01 15:00",
		"实际发车 2027-01-01 15:08（晚发 8 分钟） · 预计到达 源端未提供",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("今日运营任务行缺 %q\n%s", want, texts)
		}
	}

	// 在途但源端缺 dispatched_at：如实写源端未提供，不编偏差。
	tk.DispatchedAt = ""
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(520).Children(func() {
			(&App{}).cosUnmannedBriefTaskRow(c, s, themeLightForTest(), tk, false)
		})
	}, 540, 300)
	tt2.Frame()
	if got := strings.Join(tt2.Texts(), "\n"); !strings.Contains(got, "实际发车 源端未提供 · 预计到达 源端未提供") {
		t.Errorf("缺 dispatched_at 应标源端未提供\n%s", got)
	}
}

func TestCosUVDDepartChainRenderedInReadonlyQueryAndDetail(t *testing.T) {
	today := cosOpsToday()
	cosUVDRenderCard(t, 480, 1100, "ops", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabQuery
		st.searchLoaded = true
		st.searchQ = "DP-261231-778"
		st.searchData = &cosPlatformTasksQueryResp{
			ReadOnly: true, From: today, To: today, Total: 1, Returned: 1,
			Items: []cosPlatformQueryTask{{
				TaskID: 302, TaskNo: "DP-261231-778", TaskDate: today, Status: "enroute", EffectiveStatus: "enroute",
				PlannedDepartAt: today + " 09:00:00", DispatchedAt: today + " 09:07:00",
				Origin: "起点A", Dest: "终点B",
			}},
		}
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{
			"计划发车 " + today + " 09:00",
			"实际发车 " + today + " 09:07（晚发 7 分钟） · 预计到达 源端未提供",
		} {
			if !strings.Contains(texts, want) {
				t.Fatalf("查单行缺 %q\n%s", want, texts)
			}
		}
	})

	// 详情：已到站（有到达时间，无 ETA 缺口提示）。
	detail := &cosTaskDetailResp{
		ReadOnly: true,
		Task: cosTaskDetailTask{
			TaskID: 303, TaskNo: "DP-261231-779", TaskDate: today, RawStatus: "arrived", EffectiveStatus: "arrived",
			PlannedDepartAt: today + " 09:00:00", DispatchedAt: today + " 09:09:00", ArrivedAt: today + " 09:40:00",
		},
	}
	cosUVDRenderCard(t, 480, 1800, "viewer", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabDet
		st.detailID = 303
		st.detailDay = today
		st.detailData = detail
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		want := "计划发车 " + today + " 09:00 → 实际发车 " + today + " 09:09（晚发 9 分钟） → 到站 " + today + " 09:40"
		if !strings.Contains(texts, want) {
			t.Fatalf("详情缺发车时间链 %q\n%s", want, texts)
		}
		if strings.Contains(texts, "预计到达（ETA）：源端未提供") {
			t.Fatalf("已到站任务不应再提示 ETA 缺口\n%s", texts)
		}
	})

	// 详情：未到站（计划发车 + 源端未提供 ETA）。
	detail2 := &cosTaskDetailResp{
		ReadOnly: true,
		Task: cosTaskDetailTask{
			TaskID: 304, TaskNo: "DP-261231-780", TaskDate: today, RawStatus: "planned", EffectiveStatus: "planned",
			PlannedDepartAt: today + " 09:00:00",
		},
	}
	cosUVDRenderCard(t, 480, 1800, "viewer", func(st *cosUVDReadonlyState) {
		st.tab = cosUVDReadonlyTabDet
		st.detailID = 304
		st.detailDay = today
		st.detailData = detail2
	}, func(tt *ui.Tester, _ *App, _ *cosPanel) {
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "→ 预计到达 源端未提供") {
			t.Fatalf("未到站详情应标预计到达 源端未提供\n%s", texts)
		}
		if !strings.Contains(texts, "预计到达（ETA）：源端未提供") {
			t.Fatalf("未到站详情应说明 ETA 缺口\n%s", texts)
		}
	})
}

func TestCosDepartChainRenderedInPlanCardAndOpsGroup(t *testing.T) {
	p := themeLightForTest()
	s := &cosPanel{client: &cosClient{tenant: "TEN-UVD", role: "owner"}, prefix: "uvd-"}

	// 排布卡片：有 dispatched_at / arrived_at 时显示真实链；缺时如实标源端未提供。
	row := cosPlanTaskRow{
		TaskID: 1, TaskNo: "DP-261229-001", Origin: "起点", Dest: "终点", VehiclePlate: "鲁B20132T",
		PlannedDepartAt: "2027-01-01T15:00:00", DispatchedAt: "2027-01-01T15:06:00", Status: "enroute",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		(&App{}).cosPlanRowCard(c, s, p, row, &cosplanState{})
	}, 520, 400)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"计划 2027-01-01 15:00", "实际发车 2027-01-01 15:06（晚发 6 分钟） · 预计到达 源端未提供"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("排布卡片缺 %q\n%s", want, texts)
		}
	}

	// 排车分组任务行。
	g := cosOpsGroup{VehicleCode: "V1", VehiclePlate: "鲁B30001T", Tasks: []cosOpsPlanRow{{
		TaskID: 2, TaskNo: "DP-270101-001", Origin: "起点", Dest: "终点", VehicleCode: "V1", VehiclePlate: "鲁B30001T",
		PlannedDepartAt: "2027-01-01T15:00:00", DispatchedAt: "2027-01-01T15:12:00", Status: "enroute",
	}}}
	oldOps := cosOpsSt
	t.Cleanup(func() { cosOpsSt = oldOps })
	cosOpsSt = &cosOpsState{tenant: "TEN-UVD"}
	tt2 := ui.NewTester(func(c *ui.Context) {
		(&App{}).cosOpsGroupBlock(c, s, p, g)
	}, 520, 400)
	tt2.Frame()
	if got := strings.Join(tt2.Texts(), "\n"); !strings.Contains(got, "实际发车 2027-01-01 15:12（晚发 12 分钟） · 预计到达 源端未提供") {
		t.Fatalf("排车分组任务行缺发车时间链\n%s", got)
	}
}

// UVD-OS-02 时序图示：五步横排，已有时间绿点+时间，第一个缺时间「待完成」，其余「—」。
func TestCosUVDDepartStepsRender(t *testing.T) {
	p := themeLightForTest()
	clk := cosDepartClock{
		PlannedAt: "2027-01-01T15:00:00", DispatchedAt: "2027-01-01T15:08:00",
		ArrivedAt: "2027-01-01T15:40:00", Status: "arrived",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(520).Children(func() { cosUVDDepartSteps(c, p, clk) })
	}, 540, 200)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"计划发车", "2027-01-01 15:00", "实际发车", "2027-01-01 15:08",
		"到站", "2027-01-01 15:40", "卸货", "待完成", "完成",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("时序图示缺 %q\n%s", want, texts)
		}
	}
	if n := strings.Count(texts, "待完成"); n != 1 {
		t.Errorf("应只有一个当前待完成节点，实际 %d 个\n%s", n, texts)
	}

	// 全部完成：无「待完成」，五步都有时间。
	clk.UnloadedAt, clk.CompletedAt = "2027-01-01T15:55:00", "2027-01-01T16:00:00"
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(520).Children(func() { cosUVDDepartSteps(c, p, clk) })
	}, 540, 200)
	tt2.Frame()
	got := strings.Join(tt2.Texts(), "\n")
	if strings.Contains(got, "待完成") {
		t.Errorf("全部完成不应有「待完成」\n%s", got)
	}
	for _, want := range []string{"2027-01-01 15:55", "2027-01-01 16:00"} {
		if !strings.Contains(got, want) {
			t.Errorf("全部完成缺 %q\n%s", want, got)
		}
	}
}
