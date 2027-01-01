package app

import (
	"strings"
	"testing"
)

// 短表把「怎么算出来的」放进可展开说明，每行只留台账能快速扫过的字段；
// 来源未知不能沉默，不能把估算写成历史，也不能把系统内预排说成已给无人车下发。
func TestCosTaskFormShortLedgerHelpers(t *testing.T) {
	for _, tc := range []struct {
		source string
		trips  int
		want   string
	}{
		{"history_avg", 3, "历史3趟"},
		{" history_avg ", 0, "历史"},
		{"coordinate_estimate", 0, "估算"},
		{"", 0, "来源未知"},
		{"distance_matrix", 2, "来源未知"},
	} {
		if got := cosTaskFormShortDistanceSource(tc.source, tc.trips); got != tc.want {
			t.Errorf("short distance source(%q,%d) = %q, want %q", tc.source, tc.trips, got, tc.want)
		}
	}
	if got := cosTaskFormShortStation("316FN", "顺丰速运（后屯店）"); got != "316FN" {
		t.Errorf("short station with code = %q, want 316FN", got)
	}
	if got := cosTaskFormShortStation(" ", "顺丰速运（后屯店）"); got != "顺丰速运（后屯店）" {
		t.Errorf("short station without code = %q, want full name fallback", got)
	}
	if got := cosTaskFormShortStation("", ""); got != "—" {
		t.Errorf("short station empty = %q, want dash placeholder", got)
	}
}

func TestCosTaskFormSelectedVehicleLineShortAndHonest(t *testing.T) {
	u := cosTaskFormUnit{PlateNo: "冀A10001"}
	if got := cosTaskFormSelectedVehicleLine("", nil, false, u); got != "待排" {
		t.Errorf("unassigned line = %q, want 待排", got)
	}
	veh := &cosTaskFormVehicle{VehicleCode: "X6T0001", PlateNo: "冀A10001", Model: "X6", Recommended: true}
	if got := cosTaskFormSelectedVehicleLine("X6T0001", veh, false, u); got != "冀A10001 · 推荐" {
		t.Errorf("recommended line = %q, want 冀A10001 · 推荐", got)
	}
	blocked := &cosTaskFormVehicle{VehicleCode: "X6T9002", PlateNo: "冀A00002", Model: "X6", BlockedReason: "charging"}
	if got := cosTaskFormSelectedVehicleLine("X6T9002", blocked, true, u); got != "冀A00002 · 手动指定 · 充电中" {
		t.Errorf("manual charging line = %q", got)
	}
	if got := cosTaskFormSelectedVehicleLine("X6T9999", nil, true, cosTaskFormUnit{PlateNo: "冀A09999"}); got != "冀A09999 · 手动指定 · 不在候选" {
		t.Errorf("manual vehicle missing from candidates = %q", got)
	}
	if got := cosTaskFormSelectedVehicleLine("X6T9999", nil, true, cosTaskFormUnit{}); got != "X6T9999 · 手动指定 · 不在候选" {
		t.Errorf("manual vehicle without plate should fall back to code, got %q", got)
	}
	for _, line := range []string{
		cosTaskFormSelectedVehicleLine("X6T0001", veh, false, u),
		cosTaskFormSelectedVehicleLine("X6T9002", blocked, true, u),
	} {
		for _, verbose := range []string{"车辆：", "X6", "仍可指定", "最终以调车结果为准", "选择 "} {
			if strings.Contains(line, verbose) {
				t.Errorf("short vehicle line %q must not repeat verbose text %q", line, verbose)
			}
		}
	}
	if got := cosTaskFormBlockedReasonText("brand_new_backend_reason"); got != "暂不可用" {
		t.Errorf("unknown blocked reason fallback = %q, want 暂不可用", got)
	}
}

func TestCosTaskFormResultStatusTextSaysPreplannedNotDispatched(t *testing.T) {
	for _, tc := range []struct{ status, want string }{
		{cosTaskFormStatusCreated, "已建单 · 预排未完成"},
		{cosTaskFormStatusDispatched, "已建单 · 已预排"},
		{cosTaskFormStatusSkipped, "已建单 · 未预排"},
	} {
		got := cosTaskFormResultStatusText(&cosTaskFormUnitResult{Status: tc.status})
		if got != tc.want {
			t.Errorf("result status %q = %q, want %q", tc.status, got, tc.want)
		}
		for _, claim := range []string{"自动派车", "已派车", "未派车"} {
			if strings.Contains(got, claim) {
				t.Errorf("result status %q overstates external dispatch with %q", got, claim)
			}
		}
	}
}
