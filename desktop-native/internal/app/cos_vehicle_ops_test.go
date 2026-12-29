package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosVehicleOpsClient(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"read_only":true,"source":"platform vehicle-ops-report","days":30,"date_from":"2026-12-01","date_to":"2026-12-30","routes":[{"route_from":"固安","route_to":"大湖","from_code":"GA","to_code":"DH","trips":12,"km":345.5,"revenue":1234.5,"active":true,"nested":{"a":1}}],"note":"只读"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosVehicleOpsReportFor("TEN-X", 30)
	if err != nil || !d.ReadOnly || d.Days != 30 || d.DateFrom != "2026-12-01" || len(d.Routes) != 1 {
		t.Fatalf("report = %+v err=%v", d, err)
	}
	if gotPath != "/v1/tenants/TEN-X/platform/vehicle-ops-report" || gotQuery != "days=30" {
		t.Fatalf("request = %s?%s", gotPath, gotQuery)
	}
}

func TestCosVehicleOpsHelpers(t *testing.T) {
	rt := map[string]any{"route_from": "固安", "route_to": "大湖", "from_code": "GA", "to_code": "DH", "trips": float64(12), "km": 345.5, "active": true, "zero": float64(0), "nested": map[string]any{"a": 1}}
	if got := cosVehicleOpsRouteTitle(rt); got != "固安→大湖" {
		t.Errorf("title=%q", got)
	}
	rt2 := map[string]any{"from_code": "A", "to_code": "B"}
	if got := cosVehicleOpsRouteTitle(rt2); got != "A→B" {
		t.Errorf("title2=%q", got)
	}
	if got := cosVehicleOpsRouteTitle(map[string]any{}); got != "未命名线路" {
		t.Errorf("title empty=%q", got)
	}
	if got := cosVehicleOpsRouteTitle(map[string]any{"od": "A-B"}); got != "A-B" {
		t.Errorf("title od=%q", got)
	}
	ms := cosVehicleOpsRouteMetrics(rt, 0)
	joined := strings.Join(ms, "|")
	if !strings.Contains(joined, "trips=12") || !strings.Contains(joined, "km=345.5") || !strings.Contains(joined, "active=true") || !strings.Contains(joined, "zero=0") {
		t.Errorf("metrics=%q", joined)
	}
	if strings.Contains(joined, "route_from") || strings.Contains(joined, "nested") {
		t.Errorf("should skip route/nested: %q", joined)
	}
	short := cosVehicleOpsRouteMetrics(rt, 2)
	if len(short) > 2 {
		t.Errorf("max not applied: %v", short)
	}
}
