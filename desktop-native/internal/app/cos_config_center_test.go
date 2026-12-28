package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosConfigCenterClient(t *testing.T) {
	var method, path string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		if path == "/v1/tenants/TEN-X/app-plugins/p1" && body["config_patch"] != nil {
			if _, hasCfg := body["config"]; hasCfg {
				w.WriteHeader(422)
				fmt.Fprint(w, `{"detail":"extra_forbidden"}`)
				return
			}
			fmt.Fprint(w, `{"ok":true,"id":"p1","action":"updated","changed":["config"],"config_updated":true,"credential_updated":false}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	resp, err := c.cosConfigPatchFor("TEN-X", "p1", map[string]any{"objects": []any{map[string]any{"type": "order"}}})
	if err != nil || !resp.OK || !resp.ConfigUpdated || len(resp.Changed) != 1 || resp.Changed[0] != "config" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	if method != "PATCH" || path != "/v1/tenants/TEN-X/app-plugins/p1" {
		t.Fatalf("path=%s %s", method, path)
	}
	cp, _ := body["config_patch"].(map[string]any)
	if cp == nil || cp["objects"] == nil {
		t.Fatalf("body=%v", body)
	}
	if _, has := body["config"]; has {
		t.Fatalf("must not send config: %v", body)
	}
	// 422 透传
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"detail":"config_patch 不能改受保护本地键 notices","code":"CONFIG_PATCH_FORBIDDEN_FIELD"}`)
	}))
	defer srvErr.Close()
	_, err = (&cosClient{base: srvErr.URL, hc: srvErr.Client()}).cosConfigPatchFor("TEN-X", "p1", map[string]any{"notices": []any{}})
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 422 || !strings.Contains(he.Msg, "受保护") {
		t.Fatalf("err=%#v", err)
	}
}

func TestCosMappingHelpers(t *testing.T) {
	cfg := map[string]any{"objects": []any{map[string]any{
		"type": "order", "id_field": "id",
		"field_map": map[string]any{
			"orderNo": map[string]any{"target": "order_no", "meaning": "订单号", "unit": "", "transform": nil},
			"amt":     map[string]any{"target": "amount_cents", "meaning": "金额", "unit": "分", "transform": nil},
			"legacy":  "customer_name",
		},
	}}}
	ot, idf, rows := cosMappingFromConfig(cfg)
	if ot != "order" || idf != "id" || len(rows) != 3 {
		t.Fatalf("from config = %q %q %+v", ot, idf, rows)
	}
	// 顺序按源字段排序：amt, legacy, orderNo
	if rows[0].Source != "amt" || rows[0].Unit != "分" || rows[1].Target != "customer_name" || rows[2].Meaning != "订单号" {
		t.Fatalf("rows = %+v", rows)
	}
	patch, err := cosMappingPatch("order", "id", rows)
	if err != nil {
		t.Fatal(err)
	}
	objs, _ := patch["objects"].([]any)
	if len(objs) != 1 {
		t.Fatalf("patch = %v", patch)
	}
	obj, _ := objs[0].(map[string]any)
	fm, _ := obj["field_map"].(map[string]any)
	entry, _ := fm["orderNo"].(map[string]any)
	if entry["target"] != "order_no" || entry["meaning"] != "订单号" || entry["unit"] != "" || entry["transform"] != nil {
		t.Fatalf("entry = %v", entry)
	}
	if _, has := entry["transform"]; !has {
		t.Fatalf("transform key missing: %v", entry)
	}
	// 数值字段缺单位拦截
	if _, err := cosMappingBuildFieldMap([]cosMappingRow{{Source: "amt", Target: "amount_cents"}}); err == nil {
		t.Error("numeric without unit should fail")
	}
	if _, err := cosMappingBuildFieldMap([]cosMappingRow{{Source: "a", Target: "x"}, {Source: "b", Target: "x"}}); err == nil {
		t.Error("duplicate target should fail")
	}
	if _, err := cosMappingBuildFieldMap([]cosMappingRow{{Source: "a", Target: "x"}, {Source: "a", Target: "y"}}); err == nil {
		t.Error("duplicate source should fail")
	}
	if _, err := cosMappingBuildFieldMap([]cosMappingRow{{Source: "a"}}); err == nil {
		t.Error("half row should fail")
	}
	if _, err := cosMappingBuildFieldMap(nil); err == nil {
		t.Error("empty rows should fail")
	}
	if _, err := cosMappingPatch("bad", "id", rows); err == nil {
		t.Error("bad object type should fail")
	}
}

func TestCosCapabilitiesHelpers(t *testing.T) {
	// 已有 capabilities：保留其它键，仅改 tenant_config
	cfg := map[string]any{"capabilities": []any{map[string]any{
		"capability":     map[string]any{"id": "p1.order.query", "version": "1.2.0", "domain": "ops", "object_type": "order", "description": "d"},
		"implementation": map[string]any{"driver": "http", "source_url": "/fetch", "token": "***", "id_field": "id", "field_map": map[string]any{"a": "b"}},
		"tenant_config":  map[string]any{"read_scope": "tenant", "sensitive_fields": []any{"phone"}, "extra": "keep"},
	}}}
	caps, rows, derived, hadObj := cosCapabilitiesFromConfig(cfg, "p1")
	if len(caps) != 1 || len(rows) != 1 || derived || hadObj || rows[0].ID != "p1.order.query" || rows[0].ReadScope != "tenant" || rows[0].Sensitive != "phone" {
		t.Fatalf("caps=%v rows=%+v derived=%v hadObj=%v", caps, rows, derived, hadObj)
	}
	rows[0].ReadScope = "owner_only"
	rows[0].Sensitive = " phone, customer_name , phone "
	patch, err := cosCapabilitiesPatch(caps, rows, derived, hadObj)
	if err != nil {
		t.Fatal(err)
	}
	if _, hasObj := patch["objects"]; hasObj {
		t.Fatalf("objects should not be deleted when caps existed: %v", patch)
	}
	capsOut, _ := patch["capabilities"].([]any)
	first, _ := capsOut[0].(map[string]any)
	tc, _ := first["tenant_config"].(map[string]any)
	if tc["read_scope"] != "owner_only" || tc["extra"] != "keep" {
		t.Fatalf("tenant_config=%v", tc)
	}
	sens, _ := tc["sensitive_fields"].([]any)
	if len(sens) != 2 || sens[0] != "phone" || sens[1] != "customer_name" {
		t.Fatalf("sens=%v", sens)
	}
	impl, _ := first["implementation"].(map[string]any)
	if impl["token"] != "***" {
		t.Fatalf("token must be preserved in payload (backend skips ***): %v", impl)
	}
	// 清空敏感字段 → 删除 key
	rows[0].Sensitive = ""
	patch2, err := cosCapabilitiesPatch(caps, rows, derived, hadObj)
	if err != nil {
		t.Fatal(err)
	}
	c2, _ := patch2["capabilities"].([]any)
	f2, _ := c2[0].(map[string]any)
	tc2, _ := f2["tenant_config"].(map[string]any)
	if _, has := tc2["sensitive_fields"]; has {
		t.Fatalf("sensitive_fields should be deleted: %v", tc2)
	}

	// 旧格式仅 objects → 包装 + objects:null
	cfgOld := map[string]any{"objects": []any{map[string]any{"type": "order", "id_field": "id", "field_map": map[string]any{"a": "b"}, "read_scope": "owner_only", "sensitive_fields": []any{"phone"}}}}
	capsD, rowsD, der, had := cosCapabilitiesFromConfig(cfgOld, "p1")
	if !der || !had || len(capsD) != 1 || rowsD[0].ID != "p1.order.query" || rowsD[0].ReadScope != "owner_only" || rowsD[0].Sensitive != "phone" {
		t.Fatalf("derived caps=%v rows=%+v der=%v had=%v", capsD, rowsD, der, had)
	}
	patchD, err := cosCapabilitiesPatch(capsD, rowsD, der, had)
	if err != nil {
		t.Fatal(err)
	}
	if v, has := patchD["objects"]; !has || v != nil {
		t.Fatalf("derived patch must delete objects via null: %v", patchD)
	}
	// 无 caps 无 objects
	patchE, err := cosCapabilitiesPatch(nil, nil, false, false)
	if err == nil || patchE != nil {
		t.Error("no caps should fail")
	}
	rowsBad := []cosCapPermRow{{ID: "x", ReadScope: "world"}}
	if _, err := cosCapabilitiesPatch(caps, rowsBad, false, false); err == nil {
		t.Error("bad scope should fail")
	}
}
