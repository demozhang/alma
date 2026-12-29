package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlatformPlanTasksForDecodesAndFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/tenants/TEN-U/platform/plan-tasks" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{
			"source":"prod-plan-tasks","day":"2026-12-29","date":"2026-12-29",
			"counts":{"total":2,"changed":1,"changed_src":{"plan_tune_rebalance":1},"conflict":1,
				"billing_warn":1,"no_coords":1,"import_dup_groups":0,"dup_move_groups":0,
				"dp_all":2,"dispatch_all":0,"unassigned_live":1,"cancelled_empty":0,
				"stale_dp_count":1,"latest_batch_id":1649,"latest_dp_count":1,"stale_batch_ids":[1647,1645]},
			"rows":[
				{"task_id":1,"task_no":"DP-261229-001","origin":"532W","dest":"532FN","origin_name":"小橘充电站","dest_name":"台湾花园营业店",
				 "route_code":"532W532FN0500","distance_km":56.53,"vehicle_code":"LHT-A","vehicle_plate":"鲁B20132T",
				 "surface_status":"pending","surface_status_label":"待发","matched":false,"required_cabin":"A","required_cabin_display":"X6",
				 "planned_depart_at":"2026-12-29T05:00:00","status":"planned","changed":true,"route_changed":false,"rebalanced":true,
				 "moved_by_car":false,"changed_src_label":"调排布","vehicle_ok":false,"billing_warn":true,"coords_ok":false,
				 "conflict_with":278329,"batch_id":1649},
				{"task_id":2,"task_no":"DP-261229-002","origin":"532W","dest":"532FN","origin_name":"","dest_name":"",
				 "vehicle_code":"","vehicle_plate":"","surface_status":"planned","surface_status_label":"计划","matched":true,
				 "planned_depart_at":"","status":"planned","changed":false,"vehicle_ok":true,"coords_ok":true,"batch_id":1649}
			],
			"by_vehicle":[{"vehicle_code":"LHT-A","vehicle_plate":"鲁B20132T","vehicle_status":"online","battery_pct":88.0,"task_ids":[1]}]
		}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	d, err := c.platformPlanTasksFor("TEN-U")
	if err != nil {
		t.Fatalf("platformPlanTasksFor: %v", err)
	}
	if d.Counts.Total != 2 || d.Counts.Changed != 1 || d.Counts.Conflict != 1 || d.Counts.BillingWarn != 1 ||
		d.Counts.NoCoords != 1 || d.Counts.StaleDpCount != 1 || d.Counts.LatestBatchID != 1649 || len(d.Counts.StaleBatchIDs) != 2 {
		t.Fatalf("counts decode: %+v", d.Counts)
	}
	if len(d.Rows) != 2 || len(d.ByVehicle) != 1 || d.ByVehicle[0].TaskIDs[0] != 1 {
		t.Fatalf("rows/by_vehicle decode: %+v %+v", d.Rows, d.ByVehicle)
	}
	r := d.Rows[0]
	if !cosPlanTaskIsChanged(r) || !cosPlanTaskMatchesFilter(r, "changed") || !cosPlanTaskMatchesFilter(r, "conflict") ||
		!cosPlanTaskMatchesFilter(r, "billing_warn") || !cosPlanTaskMatchesFilter(r, "no_coords") ||
		!cosPlanTaskMatchesFilter(r, "vehicle_warn") || !cosPlanTaskMatchesFilter(r, "unmatched") ||
		cosPlanTaskMatchesFilter(r, "unassigned") {
		t.Fatalf("row filters wrong: %+v", r)
	}
	r2 := d.Rows[1]
	if cosPlanTaskIsChanged(r2) || !cosPlanTaskMatchesFilter(r2, "unassigned") || cosPlanTaskMatchesFilter(r2, "changed") {
		t.Fatalf("row2 filters wrong: %+v", r2)
	}
	opts := cosPlanFilterOptions(d.Rows)
	counts := map[string]int{}
	for _, o := range opts {
		counts[o.Key] = o.Count
	}
	if counts[""] != 2 || counts["changed"] != 1 || counts["unmatched"] != 1 || counts["unassigned"] != 1 ||
		counts["conflict"] != 1 || counts["billing_warn"] != 1 || counts["no_coords"] != 1 || counts["vehicle_warn"] != 1 {
		t.Fatalf("filter option counts: %+v", counts)
	}
	if err := c.platformPlanTasksAvailableProbe(); err != nil {
		t.Fatalf("probe should be nil: %v", err)
	}
}

func TestPlatformPlanTasks403HidesNav(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"FEATURE_NOT_AVAILABLE: 当前工作区未启用该功能。"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-SB"}
	_, err := c.platformPlanTasksFor("TEN-SB")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !cosAvailHiddenByErr(err) {
		t.Fatalf("err = %#v", err)
	}
}

func TestCosPlanFormatters(t *testing.T) {
	r := cosPlanTaskRow{
		TaskNo: "DP-1", OriginName: "小橘充电站", DestName: "台湾花园营业店",
		VehiclePlate: "鲁B20132T", SurfaceStatusLabel: "待发", PlannedDepartAt: "2026-12-29T05:00:00",
	}
	if got := cosPlanRouteText(r); got != "小橘充电站 → 台湾花园营业店" {
		t.Errorf("route = %q", got)
	}
	if got := cosPlanVehicleText(r); got != "鲁B20132T" {
		t.Errorf("vehicle = %q", got)
	}
	if got := cosPlanStatusLabel(r); got != "待发" {
		t.Errorf("status = %q", got)
	}
	if got := cosPlanDepartText(r.PlannedDepartAt); got != "2026-12-29 05:00" {
		t.Errorf("depart = %q", got)
	}
	if got := cosPlanDepartText(""); got != "—" {
		t.Errorf("depart empty = %q", got)
	}
	r2 := cosPlanTaskRow{Origin: "532W", Dest: "532FN", ActualVehiclePlate: "鲁B9", Status: "planned"}
	if got := cosPlanRouteText(r2); got != "532W → 532FN" {
		t.Errorf("route fallback = %q", got)
	}
	if got := cosPlanVehicleText(cosPlanTaskRow{ActualVehiclePlate: "鲁B9"}); got != "实际 鲁B9" {
		t.Errorf("vehicle actual = %q", got)
	}
	if got := cosPlanVehicleText(cosPlanTaskRow{}); got != "未派车" {
		t.Errorf("vehicle none = %q", got)
	}
	if got := cosPlanStatusLabel(cosPlanTaskRow{Status: "planned"}); got != "planned" {
		t.Errorf("status fallback = %q", got)
	}
	if got := cosPlanConflictText(float64(278329)); got != "278329" {
		t.Errorf("conflict number = %q", got)
	}
	if got := cosPlanConflictText("DP-2"); got != "DP-2" {
		t.Errorf("conflict string = %q", got)
	}
	if got := cosPlanConflictText(nil); got != "" {
		t.Errorf("conflict nil = %q", got)
	}
}
