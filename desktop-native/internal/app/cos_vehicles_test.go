package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlatformVehiclesForDecodesListAndSummary(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-U/platform/vehicles":
			fmt.Fprint(w, `{"read_only":true,"source":"platform live","total":2,
				"counts":{"offline":1,"online":1},
				"display_counts":{"正常":1,"维修中":1},
				"items":[
					{"code":"LHT-A","plate_no":"鲁B30001T","status":"online","display_status":"正常",
					 "derived_status":{"code":"normal","label":"正常","confidence":"high"},
					 "location_text":"充电站附近","battery_percent":89.0,"gps_updated_age_min":30,
					 "model":"A","model_name":"A 柜 · 大货箱","in_maintenance":false,
					 "city":"青岛","updated_at":"2026-12-28T17:00:00Z","is_pilot":true},
					{"code":"LHT-B","plate_no":"鲁B30002T","status":"offline","display_status":"维修中",
					 "battery_percent":9.5,"gps_updated_age_min":16442.3,"in_maintenance":true,
					 "model":"B","city":"廊坊","updated_at":"2026-12-28T16:00:00Z"}
				]}`)
		case "/v1/tenants/TEN-U/platform/vehicle-summary":
			fmt.Fprint(w, `{"read_only":true,"source":"platform live","total":2,"counts":{"offline":1,"online":1},"maintenance":1,"low_battery":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	d, err := c.platformVehiclesFor("TEN-U")
	if err != nil {
		t.Fatalf("platformVehiclesFor: %v", err)
	}
	if d.List == nil || d.Summary == nil || d.List.Total != 2 || len(d.List.Items) != 2 || d.Summary.Maintenance != 1 || d.Summary.LowBattery != 1 {
		t.Fatalf("decode mismatch: %+v %+v", d.List, d.Summary)
	}
	v := d.List.Items[0]
	if cosVehicleTitle(v) != "鲁B30001T" || cosVehicleDisplayLabel(v) != "正常" || !v.IsPilot || v.BatteryPercent == nil || *v.BatteryPercent != 89 {
		t.Fatalf("item decode: %+v", v)
	}
	if d.List.Items[1].BatteryPercent == nil || !cosVehicleBatteryLow(d.List.Items[1].BatteryPercent) {
		t.Fatalf("low battery decode: %+v", d.List.Items[1])
	}
	if got := cosVehiclesFiltered(d.List.Items, "维修中"); len(got) != 1 || got[0].Code != "LHT-B" {
		t.Fatalf("filter = %+v", got)
	}
	if got := cosVehiclesFiltered(d.List.Items, ""); len(got) != 2 {
		t.Fatalf("all filter = %d", len(got))
	}
	// summary probe 可用（200 → nil）
	if err := c.platformVehiclesAvailableProbe(); err != nil {
		t.Fatalf("probe should be nil: %v", err)
	}
}

func TestPlatformVehiclesFor403HidesNav(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"FEATURE_NOT_AVAILABLE: 当前工作区未启用该功能。"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	_, err := c.platformVehiclesFor("TEN-SB")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !strings.Contains(he.Msg, "FEATURE_NOT_AVAILABLE") {
		t.Fatalf("err = %#v", err)
	}
	if !cosAvailHiddenByErr(err) {
		t.Fatal("403 should hide vehicles nav")
	}
}

func TestCosVehicleFormatters(t *testing.T) {
	if got := cosVehiclePlatformStatusText("online"); got != "在线" {
		t.Errorf("online label = %q", got)
	}
	if got := cosVehiclePlatformStatusText("charging"); got != "充电" {
		t.Errorf("charging label = %q", got)
	}
	if got := cosVehiclePlatformStatusText("weird"); got != "weird" {
		t.Errorf("unknown status = %q", got)
	}
	p := 89.0
	if got := cosVehicleBatteryText(&p); got != "电量 89%" {
		t.Errorf("battery 89 = %q", got)
	}
	p2 := 9.5
	if got := cosVehicleBatteryText(&p2); got != "电量 9.5%" {
		t.Errorf("battery 9.5 = %q", got)
	}
	if got := cosVehicleBatteryText(nil); got != "电量 —" {
		t.Errorf("battery nil = %q", got)
	}
	if !cosVehicleBatteryLow(&p2) || cosVehicleBatteryLow(&p) || cosVehicleBatteryLow(nil) {
		t.Error("low battery threshold mismatch")
	}
	age30 := 30.0
	if got := cosVehicleGpsAgeText(&age30); got != "GPS 30 分钟前" {
		t.Errorf("age 30 = %q", got)
	}
	age90 := 90.0
	if got := cosVehicleGpsAgeText(&age90); got != "GPS 1.5 小时前" {
		t.Errorf("age 90 = %q", got)
	}
	age16442 := 16442.3
	if got := cosVehicleGpsAgeText(&age16442); got != "GPS 11.4 天前" {
		t.Errorf("age long = %q", got)
	}
	if got := cosVehicleGpsAgeText(nil); got != "GPS 时间未知" {
		t.Errorf("age nil = %q", got)
	}
	order := cosVehicleDisplayOrder(map[string]int{"离线": 1, "其他": 2, "正常": 3, "维修中": 4})
	want := "正常,离线,维修中,其他"
	if got := strings.Join(order, ","); got != want {
		t.Errorf("display order = %q, want %q", got, want)
	}
	v := cosVehicle{Code: "C1"}
	if got := cosVehicleTitle(v); got != "C1" {
		t.Errorf("title fallback = %q", got)
	}
	if got := cosVehicleDisplayLabel(cosVehicle{Status: "offline"}); got != "离线" {
		t.Errorf("display fallback = %q", got)
	}
}
