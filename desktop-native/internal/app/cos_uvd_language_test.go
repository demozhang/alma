package app

import (
	"strings"
	"testing"
)

// 产品语言第一批：无人车首页先给一句「今天先做什么」，来源用业务叫法。
func TestCosUVDSourceLabel(t *testing.T) {
	cases := map[string]string{
		"":              "车辆平台",
		"platform live": "车辆平台",
		"excel":         "导入的表格",
		"cache":         "最近一次记录",
		"snapshot":      "最近一次记录",
		"other":         "系统记录",
	}
	for in, want := range cases {
		if got := cosUVDSourceLabel(in); got != want {
			t.Errorf("cosUVDSourceLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCosUVDTodayFocusPriority(t *testing.T) {
	tasks := &cosPlatformTasks{Items: []cosPlatformTask{}}
	cases := []struct {
		name string
		t    *cosPlatformTasks
		d    *cosOpsAlerts
		want string
	}{
		{
			name: "执行中低电最优先",
			t:    tasks,
			d: &cosOpsAlerts{
				LowBattery: []cosOpsLowBattery{{Executing: true}},
				TaskDelay:  []cosOpsTaskDelay{{TaskNo: "T-1"}},
			},
			want: "先处理在线低电车辆：1 台车正在执行任务，电量已偏低，建议尽快安排换车或充电。",
		},
		{
			name: "待卸货超时",
			t:    tasks,
			d:    &cosOpsAlerts{PendingUnload: []cosOpsPendingUnload{{TaskNo: "T-2", Severity: "error"}}},
			want: "先确认到站卸货：有车辆等待确认已经超时，核对车牌后再确认是否已卸完。",
		},
		{
			name: "普通待卸货",
			t:    tasks,
			d:    &cosOpsAlerts{PendingUnload: []cosOpsPendingUnload{{TaskNo: "T-3", Severity: "warn"}}},
			want: "先确认到站卸货：有 1 单已到站或已完成，但还没确认卸货，核对车牌后再确认。",
		},
		{
			name: "任务延误",
			t:    tasks,
			d:    &cosOpsAlerts{TaskDelay: []cosOpsTaskDelay{{TaskNo: "T-4"}, {TaskNo: "T-5"}}},
			want: "先看任务延误：有 2 单已过计划发车时间还没走，先核实原因再安排。",
		},
		{
			name: "非执行中低电",
			t:    tasks,
			d:    &cosOpsAlerts{LowBattery: []cosOpsLowBattery{{Online: true}}},
			want: "今天暂时没有紧急异常；有 1 台车电量偏低，可安排充电或换车。",
		},
		{
			name: "没有报警",
			t:    tasks,
			d:    &cosOpsAlerts{},
			want: "今天暂时没有需要马上处理的报警，可以看看下面的任务，或在右侧处理日常事项。",
		},
		{
			name: "报警未加载时仍按任务说清到站待卸",
			t:    &cosPlatformTasks{Counts: map[string]int{"arrived": 2}},
			want: "有 2 单已到站但还没确认卸货，核对车牌后再确认。",
		},
		{
			name: "没有数据不编结论",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosUVDTodayFocus(tc.t, nil, tc.d)
			if got != tc.want {
				t.Fatalf("cosUVDTodayFocus() = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "只读") || strings.Contains(got, "源端") || strings.Contains(got, "平台数据") {
				t.Fatalf("首页建议不应出现技术词：%q", got)
			}
		})
	}
}
