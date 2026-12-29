package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosVehicleWrites(t *testing.T) {
	var calls []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/tenants/TEN-X/platform/customers" {
			fmt.Fprint(w, `{"items":[{"id":23,"name":"固安客户","code":"C23"},{"id":"CUST-2","customer_name":"大湖客户"}],"count":2}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"platform_status":200,"result":{}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	custs, err := c.cosVehicleCustomersFor("TEN-X")
	if err != nil || len(custs) != 2 || custs[0].idText() != "23" || custs[0].label() != "固安客户" || custs[1].idText() != "CUST-2" || custs[1].label() != "大湖客户" {
		t.Fatalf("customers = %+v err=%v", custs, err)
	}
	steps := []struct {
		m, p string
		b    map[string]any
	}{
		{"PUT", "/platform/vehicles/42/plate", map[string]any{"plate_no": "冀A12345"}},
		{"PUT", "/platform/vehicles/42/usage", map[string]any{"usage_type": "backup"}},
		{"PUT", "/platform/vehicles/42/activation", map[string]any{"activated_at": nil}},
		{"POST", "/platform/vehicles/V1/v3-dispatch", map[string]any{"enabled": true}},
		{"POST", "/platform/vehicles/42/archive", nil},
		{"POST", "/platform/vehicles/42/unarchive", nil},
		{"POST", "/platform/vehicle-customer-bindings", map[string]any{"vehicle_id": "42", "customer_id": "23", "priority": 50, "enabled": true}},
	}
	for _, st := range steps {
		if err := c.cosVehicleWriteCallFor("TEN-X", st.m, st.p, st.b); err != nil {
			t.Fatalf("%s %s: %v", st.m, st.p, err)
		}
	}
	if len(calls) != 8 || calls[1] != "PUT /v1/tenants/TEN-X/platform/vehicles/42/plate" || calls[4] != "POST /v1/tenants/TEN-X/platform/vehicles/V1/v3-dispatch" || calls[5] != "POST /v1/tenants/TEN-X/platform/vehicles/42/archive" || calls[7] != "POST /v1/tenants/TEN-X/platform/vehicle-customer-bindings" {
		t.Fatalf("calls = %v", calls)
	}
	if bodies[1]["plate_no"] != "冀A12345" || bodies[2]["usage_type"] != "backup" || bodies[4]["enabled"] != true {
		t.Fatalf("bodies = %v", bodies)
	}
	if bodies[7]["customer_id"] != "23" || bodies[7]["priority"] != float64(50) {
		t.Fatalf("bind body = %v", bodies[7])
	}
}

func TestCosVehicleIDHelpers(t *testing.T) {
	if got := cosVehicleIDText(float64(42)); got != "42" {
		t.Errorf("float=%q", got)
	}
	if got := cosVehicleIDText(" C-1 "); got != "C-1" {
		t.Errorf("str=%q", got)
	}
	if got := cosVehicleIDText(json.Number("123")); got != "123" {
		t.Errorf("num=%q", got)
	}
	if got := cosVehicleIDText(nil); got != "" {
		t.Errorf("nil=%q", got)
	}
	cu := cosPlatformCustomer{ID: "9", CustomerCode: "C9"}
	if cu.label() != "C9" {
		t.Errorf("label=%q", cu.label())
	}
	cu2 := cosPlatformCustomer{ID: "9", Code: "C8"}
	if cu2.label() != "C8" {
		t.Errorf("label2=%q", cu2.label())
	}
	cu3 := cosPlatformCustomer{ID: "9"}
	if cu3.label() != "9" {
		t.Errorf("label3=%q", cu3.label())
	}
	_ = strings.TrimSpace("")
}

func TestCosVehicleAutoDispatch(t *testing.T) {
	var method, path string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && r.URL.Path == "/v1/tenants/TEN-X/platform/auto-dispatch" {
			fmt.Fprint(w, `{"source":"prod-auto-dispatch","mode":"auto","vehicles":[{"code":"V1","auto_dispatch_enabled":true},{"code":"V2","auto_dispatch_enabled":false}]}`)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/platform/auto-dispatch/set" {
			fmt.Fprint(w, `{"ok":true,"platform_status":200,"result":{"ok":true}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	m, err := c.cosVehicleAutoDispatchFor("TEN-X")
	if err != nil || !m["V1"] || m["V2"] || len(m) != 2 {
		t.Fatalf("auto map = %v err=%v", m, err)
	}
	if err := c.cosVehicleWriteCallFor("TEN-X", "POST", "/platform/auto-dispatch/set", map[string]any{"codes": []string{"V1"}, "enabled": false}); err != nil {
		t.Fatal(err)
	}
	if method != "POST" || path != "/v1/tenants/TEN-X/platform/auto-dispatch/set" {
		t.Fatalf("request = %s %s", method, path)
	}
	codes, _ := body["codes"].([]any)
	if len(codes) != 1 || codes[0] != "V1" || body["enabled"] != false {
		t.Fatalf("body = %v", body)
	}
}
