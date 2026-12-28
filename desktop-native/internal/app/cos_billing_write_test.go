package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func themeLightForTest() *theme.Palette { return theme.Light() }

func TestCosBillingRuleBodies(t *testing.T) {
	body, err := cosBillingRuleBody(map[string]string{
		"name": " 车规A ", "rule_type": "per_km", "uv_model_code": "M1",
		"flat_monthly_yuan": "100", "per_km_yuan": "1.5", "per_km_base_yuan": "10", "per_km_base_km": "5",
		"per_piece_yuan": "0.5", "per_day_yuan": "20", "effective_from": "2026-01-01T00:00:00Z", "effective_to": "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if body["name"] != "车规A" || body["rule_type"] != "per_km" || body["per_km_yuan"] != float64(1.5) || body["effective_from"] != "2026-01-01" || body["effective_to"] != nil {
		t.Fatalf("rule body = %v", body)
	}
	if _, err := cosBillingRuleBody(map[string]string{"name": ""}); err == nil {
		t.Error("empty name should fail")
	}
	if _, err := cosBillingRuleBody(map[string]string{"name": "x", "per_km_yuan": "abc"}); err == nil {
		t.Error("bad number should fail")
	}

	item := map[string]any{"customer_id": float64(23), "order_type": "planned", "route_pattern": "*", "employee_incentive_pct": float64(5)}
	fields := map[string]string{
		"name": "客户价", "mode": "start_plus_overage", "base_fare_yuan": "8", "base_km": "3", "per_km_yuan": "2",
		"per_piece_yuan": "0", "per_day_yuan": "0", "per_month_yuan": "0", "safety_fee_per_car_day": "1", "uv_model_code": "M2",
		"region": "固安", "priority": "10", "employee_incentive_pct": "5", "effective_from": "2026-02-02", "effective_to": "", "remark": " 备注 ",
	}
	cpr, err := cosBillingCprBody(item, fields, true)
	if err != nil {
		t.Fatal(err)
	}
	if cpr["customer_id"] != 23 || cpr["name"] != "客户价" || cpr["mode"] != "start_plus_overage" || cpr["enabled"] != true || cpr["remark"] != "备注" || cpr["priority"] != 10 || cpr["employee_incentive_pct"] != float64(5) {
		t.Fatalf("cpr body = %v", cpr)
	}
	if cpr["effective_to"] != nil || cpr["effective_from"] != "2026-02-02" {
		t.Fatalf("cpr dates = %v", cpr)
	}
	if _, err := cosBillingCprBody(map[string]any{}, map[string]string{"name": "x"}, true); err == nil {
		t.Error("missing customer_id should fail")
	}
	if _, err := cosBillingCprBody(item, map[string]string{"name": "x", "priority": "x"}, true); err == nil {
		t.Error("bad priority should fail")
	}

	fieldsFrom := cosBillingEditFieldsFromItem(map[string]any{
		"id": float64(9), "name": "n", "enabled": true, "effective_from": "2026-01-01T12:00:00Z",
		"effective_to": "2026-12-31", "customer_id": float64(7), "mode": "per_km", "priority": float64(50),
	}, "customer-pricing-rules")
	if fieldsFrom["effective_from"] != "2026-01-01" || fieldsFrom["effective_to"] != "2026-12-31" || fieldsFrom["enabled"] != "true" || fieldsFrom["customer_id"] != "7" || fieldsFrom["priority"] != "50" {
		t.Fatalf("fields = %v", fieldsFrom)
	}
	if cosBillingRuleTitle(map[string]any{"id": float64(9)}) != "#9" || cosBillingRuleTitle(map[string]any{"code": "C1"}) != "C1" {
		t.Error("title mismatch")
	}
	if sum := cosBillingRuleSummary(map[string]any{"mode": "per_km", "enabled": true}, "customer-pricing-rules"); !strings.Contains(sum, "mode=per_km") || !strings.Contains(sum, "enabled=true") {
		t.Errorf("summary = %q", sum)
	}
}

func TestCosBillingPutClient(t *testing.T) {
	var method, path string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"platform_status":200,"result":{}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	if err := c.cosBillingPutFor("TEN-X", "/platform/billing-rules/R1", map[string]any{"name": "n"}); err != nil {
		t.Fatal(err)
	}
	if err := c.cosBillingPutFor("TEN-X", "/platform/customer-pricing-rules/C1", map[string]any{"name": "c"}); err != nil {
		t.Fatal(err)
	}
	if method != "PUT" || path != "/v1/tenants/TEN-X/platform/customer-pricing-rules/C1" {
		t.Fatalf("request = %s %s", method, path)
	}
	if body["name"] != "c" {
		t.Fatalf("body=%v", body)
	}
}

func TestCosBillingPageHasNoConsoleJump(t *testing.T) {
	for _, fn := range []string{"cos_billing.go", "cos_billing_write.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(b); strings.Contains(s, "OpenCosConsole") || strings.Contains(s, "控制台管理") {
			t.Errorf("%s still contains console jump", fn)
		}
	}
}

func TestCosEdipBody(t *testing.T) {
	item := map[string]any{"tiers_json": []any{map[string]any{"km": 10}}, "components_json": map[string]any{"x": 1}}
	fields := map[string]string{
		"scope": "customer", "rule_type": "start_plus_overage", "customer_id": "23", "vehicle_code": "",
		"base_fare_yuan": "8", "base_km": "3", "per_km_yuan": "2", "effective_from": "2026-12-01", "effective_to": "",
		"priority": "5", "enabled": "true", "notes": " 备注 ",
	}
	body, err := cosEdipBody(item, fields, true)
	if err != nil {
		t.Fatal(err)
	}
	if body["scope"] != "customer" || body["customer_id"] != 23 || body["rule_type"] != "start_plus_overage" || body["per_km_yuan"] != float64(2) || body["enabled"] != true || body["effective_from"] != "2026-12-01" || body["notes"] != "备注" || body["priority"] != 5 {
		t.Fatalf("edip body = %v", body)
	}
	if body["tiers_json"] == nil || body["components_json"] == nil {
		t.Fatalf("tiers/components lost: %v", body)
	}
	if _, err := cosEdipBody(item, map[string]string{"scope": "customer", "customer_id": "1"}, true); err == nil {
		t.Error("missing effective_from should fail")
	}
	if _, err := cosEdipBody(item, map[string]string{"effective_from": "2026-12-01", "scope": "customer"}, true); err == nil {
		t.Error("scope=customer without customer_id should fail")
	}
	if _, err := cosEdipBody(item, map[string]string{"effective_from": "2026-12-01", "scope": "vehicle"}, true); err == nil {
		t.Error("scope=vehicle without vehicle_code should fail")
	}
	if _, err := cosEdipBody(item, map[string]string{"effective_from": "2026-12-01", "scope": "global", "per_km_yuan": "x"}, true); err == nil {
		t.Error("bad number should fail")
	}
}

func TestCosEdipPutPathAndBillingRulesRender(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.Method + " " + r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"rule":{"id":5}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	item := map[string]any{"tiers_json": []any{"t1"}, "components_json": map[string]any{"c": 1}}
	fields := map[string]string{"scope": "global", "rule_type": "per_km", "effective_from": "2026-12-01", "per_km_yuan": "2"}
	body, err := cosEdipBody(item, fields, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.cosBillingPutFor("TEN-X", "/reconcile/billing-rules/edip/5", body); err != nil {
		t.Fatal(err)
	}
	if gotPath != "PUT /v1/tenants/TEN-X/reconcile/billing-rules/edip/5" {
		t.Fatalf("path=%s", gotPath)
	}
	if gotBody["tiers_json"] == nil || gotBody["components_json"] == nil || gotBody["effective_from"] != "2026-12-01" || gotBody["enabled"] != true {
		t.Fatalf("body=%v", gotBody)
	}

	// 渲染级防回退：billing-rules/customer-pricing-rules/EDIP v2 显示编辑按钮，ETL 只读。
	p := themeLightForTest()
	sources := []cosBillingSource{
		{ID: "billing-rules", Kind: "billing-rules", Label: "车辆计费规则", Count: 1, Items: []map[string]any{{"id": float64(1), "name": "车规A", "rule_type": "per_km"}}},
		{ID: "customer-pricing-rules", Kind: "customer-pricing-rules", Label: "客户计费规则", Count: 1, Items: []map[string]any{{"id": float64(2), "name": "客规B", "mode": "per_km", "enabled": true}}},
		{ID: "edip-pricing-rules", Kind: "edip-pricing-rules", Label: "EDIP · 定价规则", Count: 2, Items: []map[string]any{
			{"id": float64(5), "source_table": "v2", "rule_type": "per_km", "scope": "global"},
			{"id": float64(6), "source_table": "etl", "rule_type": "per_km", "scope": "global"},
		}},
	}
	panel := &cosPanel{client: &cosClient{role: "owner"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() {
			(&App{}).cosBillingRulesSection(c, panel, p, &cosbillingState{}, sources)
		})
	}, 920, 900)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"车规A", "客规B", "EDIP · 定价规则", "编辑", "ETL 同步规则（etl）只读"} {
		if !strings.Contains(texts, want) {
			t.Errorf("render missing %q; texts=%q", want, texts)
		}
	}
	if strings.Count(texts, "编辑") < 3 {
		t.Errorf("expected edit buttons for billing/cpr/EDIP v2, texts=%q", texts)
	}
}
