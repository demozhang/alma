package app

// 无人车版今日运营守卫：平台任务状态词/语义色、进行中任务挑选排序、tone 色。

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestCosPlatformTaskStatus(t *testing.T) {
	p := theme.Light()
	cases := map[string]string{"planned": "待发车", "enroute": "在途", "completed": "已完成", "cancelled": "已取消", "": "—", "x": "x"}
	for in, want := range cases {
		if got := cosPlatformTaskStatusLabel(in); got != want {
			t.Fatalf("label(%q)=%q want %q", in, got, want)
		}
	}
	if cosPlatformTaskStatusInk(p, "completed") != cosIndGreen(p) ||
		cosPlatformTaskStatusInk(p, "cancelled") != p.MutedForeground ||
		cosPlatformTaskStatusInk(p, "planned") != cvIndAmber(p) ||
		cosPlatformTaskStatusInk(p, "enroute") != p.Primary {
		t.Fatal("任务状态语义色映射不对")
	}
}

func TestCosActiveTasks(t *testing.T) {
	items := []cosPlatformTask{
		{TaskNo: "C1", Status: "completed"},
		{TaskNo: "X1", Status: "cancelled"},
		{TaskNo: "P2", Status: "planned", PlannedDepartAt: "2026-12-27T10:00:00"},
		{TaskNo: "E2", Status: "enroute", PlannedDepartAt: "2026-12-27T12:00:00"},
		{TaskNo: "E1", EffectiveStatus: "enroute", PlannedDepartAt: "2026-12-27T08:00:00"},
		{TaskNo: "P1", Status: "planned", PlannedDepartAt: "2026-12-27T09:00:00"},
	}
	got := cosActiveTasks(items, 10)
	if len(got) != 4 {
		t.Fatalf("应挑出 4 条在途/计划，got %d", len(got))
	}
	// enroute 在前按时间升序，然后 planned 按时间升序
	want := []string{"E1", "E2", "P1", "P2"}
	for i, w := range want {
		if got[i].TaskNo != w {
			t.Fatalf("got[%d]=%s want %s", i, got[i].TaskNo, w)
		}
	}
	// 截断 n
	if got2 := cosActiveTasks(items, 2); len(got2) != 2 || got2[0].TaskNo != "E1" {
		t.Fatalf("n=2 截断不对：%v", got2)
	}
}

func TestCosToneInk(t *testing.T) {
	p := theme.Dark()
	if cosToneInk(p, "warn") != cvIndAmber(p) || cosToneInk(p, "ok") != cosIndGreen(p) ||
		cosToneInk(p, "info") != p.MutedForeground || cosToneInk(p, "error") != p.Destructive {
		t.Fatal("tone 语义色不对")
	}
}
