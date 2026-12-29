package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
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
	ot, idf, rows := cosMappingFromConfig(cfg, 0)
	if ot != "order" || idf != "id" || len(rows) != 3 {
		t.Fatalf("from config = %q %q %+v", ot, idf, rows)
	}
	// 顺序按源字段排序：amt, legacy, orderNo
	if rows[0].Source != "amt" || rows[0].Unit != "分" || rows[1].Target != "customer_name" || rows[2].Meaning != "订单号" {
		t.Fatalf("rows = %+v", rows)
	}
	patch, err := cosMappingPatchFor(map[string]any{}, 0, "order", "id", rows)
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
	if _, err := cosMappingPatchFor(map[string]any{}, 0, "bad", "id", rows); err == nil {
		t.Error("bad object type should fail")
	}
	// 盛包 waylink 实测对象类型（后端 KNOWN_OBJECT_TYPES）必须能保存，不得被 4 类白名单挡掉。
	if _, err := cosMappingPatchFor(map[string]any{}, 0, "parent_order", "id", rows); err != nil {
		t.Errorf("parent_order should be allowed: %v", err)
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

// cosCfgCanon 把 Go 值做一次 JSON 往返，对齐 wire/深拷贝后的数值类型（int→float64）。
func cosCfgCanon(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// ---- 2026-12-29 P0 数据安全守卫：保存映射绝不丢其它对象/transform/未知键 ----

func cosTenObjConfig(t *testing.T) (map[string]any, map[string]any) {
	t.Helper()
	types := []string{"customer", "order", "parent_order", "sign_receipt", "inventory_balance",
		"inventory_movement", "picking_order", "picking_item", "product", "receivable"}
	objects := make([]any, 0, len(types))
	for i, tp := range types {
		objects = append(objects, map[string]any{
			"type":     tp,
			"id_field": fmt.Sprintf("id%d", i),
			"field_map": map[string]any{
				fmt.Sprintf("f%d", i): map[string]any{"target": fmt.Sprintf("std%d", i), "meaning": "含义", "unit": "", "transform": nil},
			},
		})
	}
	// 对象 0（默认编辑对象）带 transform 与未知键，验证 UI 往返不丢。
	obj0 := objects[0].(map[string]any)
	fm0 := obj0["field_map"].(map[string]any)
	fm0["orderNo"] = map[string]any{"target": "order_no", "meaning": "订单号", "unit": "", "transform": "yuan_to_cents", "meta": "keep"}
	fm0["amt"] = map[string]any{"target": "amount_cents", "meaning": "金额", "unit": "分", "transform": nil}
	obj0["source_url"] = "/fetch"
	obj0["custom_meta"] = map[string]any{"a": 1}
	// 对象 1 也有 transform，验证「编辑对象 0 时对象 1 原样保留」。
	obj1 := objects[1].(map[string]any)
	obj1["field_map"].(map[string]any)["bal"] = map[string]any{"target": "quantity", "meaning": "数量", "unit": "", "transform": "cents_to_yuan", "extra": "x"}
	cfg := map[string]any{"objects": objects}
	return cfg, obj0
}

func TestCosMappingPatchPreservesOtherObjects(t *testing.T) {
	cfg, _ := cosTenObjConfig(t)
	// 编辑对象 0：改含义、加一行、删一行（amt），保留 orderNo 的 transform/未知键。
	rows := []cosMappingRow{
		{Source: "orderNo", Target: "order_no", Meaning: "订单编号", Unit: ""},
		{Source: "newrow", Target: "sku_code", Meaning: "新增行", Unit: ""},
	}
	patch, err := cosMappingPatchFor(cfg, 0, "order", "id", rows)
	if err != nil {
		t.Fatal(err)
	}
	objs, _ := patch["objects"].([]any)
	if len(objs) != 10 {
		t.Fatalf("patch must keep all 10 objects, got %d", len(objs))
	}
	orig, _ := cfg["objects"].([]any)
	// 其余 9 个对象必须与原始完全一致（顺序/transform/未知键都不丢）。
	for i := 1; i < 10; i++ {
		if !reflect.DeepEqual(objs[i], cosCfgCanon(t, orig[i])) {
			t.Errorf("object %d changed by editing object 0:\n got=%v\nwant=%v", i, objs[i], orig[i])
		}
	}
	obj, _ := objs[0].(map[string]any)
	if obj["type"] != "order" || obj["id_field"] != "id" {
		t.Fatalf("edited object header = %v", obj)
	}
	if obj["source_url"] != "/fetch" || obj["custom_meta"] == nil {
		t.Fatalf("object-level unknown keys lost: %v", obj)
	}
	fm, _ := obj["field_map"].(map[string]any)
	entry, _ := fm["orderNo"].(map[string]any)
	if entry["target"] != "order_no" || entry["meaning"] != "订单编号" || entry["transform"] != "yuan_to_cents" || entry["meta"] != "keep" {
		t.Fatalf("edited row lost transform/unknown keys: %v", entry)
	}
	if _, has := fm["amt"]; has {
		t.Fatalf("deleted row amt should be removed from this object only: %v", fm)
	}
	nr, _ := fm["newrow"].(map[string]any)
	if nr["target"] != "sku_code" || nr["transform"] != nil {
		t.Fatalf("new row = %v", nr)
	}
	if _, has := nr["transform"]; !has {
		t.Fatalf("new row must carry transform key: %v", nr)
	}
}

func TestCosMappingPatchOtherObjectIndexAndNewObject(t *testing.T) {
	cfg, _ := cosTenObjConfig(t)
	// 编辑对象 1（inventory_balance→改主键），对象 0 的 transform 不能被碰。
	rows := []cosMappingRow{{Source: "bal", Target: "quantity", Meaning: "实时数量", Unit: ""}}
	patch, err := cosMappingPatchFor(cfg, 1, "inventory_balance", "balance_id", rows)
	if err != nil {
		t.Fatal(err)
	}
	objs, _ := patch["objects"].([]any)
	if len(objs) != 10 {
		t.Fatalf("objects = %d", len(objs))
	}
	orig, _ := cfg["objects"].([]any)
	for _, i := range []int{0, 2, 3, 4, 5, 6, 7, 8, 9} {
		if !reflect.DeepEqual(objs[i], cosCfgCanon(t, orig[i])) {
			t.Errorf("object %d changed by editing object 1", i)
		}
	}
	obj, _ := objs[1].(map[string]any)
	if obj["type"] != "inventory_balance" || obj["id_field"] != "balance_id" {
		t.Fatalf("edited object = %v", obj)
	}
	fm, _ := obj["field_map"].(map[string]any)
	bal, _ := fm["bal"].(map[string]any)
	if bal["transform"] != "cents_to_yuan" || bal["extra"] != "x" || bal["meaning"] != "实时数量" {
		t.Fatalf("edited row = %v", bal)
	}
	// 旧行 f1 被删除（UI 只提交了一行）；该对象其它键不丢。
	if _, has := fm["f1"]; has {
		t.Fatalf("f1 should be deleted: %v", fm)
	}
	// 新建对象：idx==对象数 → 追加第 11 个，前 10 个原样。
	patch2, err := cosMappingPatchFor(cfg, 10, "product", "product_id", rows)
	if err != nil {
		t.Fatal(err)
	}
	objs2, _ := patch2["objects"].([]any)
	if len(objs2) != 11 {
		t.Fatalf("new object should append: %d", len(objs2))
	}
	for i := 0; i < 10; i++ {
		if !reflect.DeepEqual(objs2[i], cosCfgCanon(t, orig[i])) {
			t.Errorf("object %d changed when creating new object", i)
		}
	}
	// 空 config → 第一个对象。
	patch3, err := cosMappingPatchFor(map[string]any{}, 0, "customer", "id", []cosMappingRow{{Source: "a", Target: "name"}})
	if err != nil {
		t.Fatal(err)
	}
	objs3, _ := patch3["objects"].([]any)
	if len(objs3) != 1 {
		t.Fatalf("empty config should create first object: %d", len(objs3))
	}
}

func TestCosConfigVerifyMapping(t *testing.T) {
	cfg := map[string]any{"objects": []any{map[string]any{
		"type": "order", "id_field": "id",
		"field_map": map[string]any{
			"a": map[string]any{"target": "order_no", "meaning": "订单号", "unit": "", "transform": "yuan_to_cents"},
		},
	}}}
	expect := map[string]any{"a": map[string]any{"target": "order_no", "meaning": "订单号", "unit": ""}}
	if err := cosConfigVerifyMapping(cfg, 0, expect); err != nil {
		t.Fatalf("matching config should verify: %v", err)
	}
	// 回读不一致 → 中文错误 + 字段级技术详情。
	bad := map[string]any{"a": map[string]any{"target": "amount_cents", "meaning": "订单号", "unit": ""}}
	err := cosConfigVerifyMapping(cfg, 0, bad)
	if err == nil || !strings.Contains(err.Error(), "回读") || !strings.Contains(err.Error(), "a.target") || !strings.Contains(err.Error(), "order_no") {
		t.Fatalf("mismatch error = %v", err)
	}
	if err := cosConfigVerifyMapping(cfg, 1, expect); err == nil || !strings.Contains(err.Error(), "第 2 个") {
		t.Fatalf("missing object error = %v", err)
	}
	if err := cosConfigVerifyMapping(cfg, 0, map[string]any{"gone": map[string]any{"target": "x", "meaning": "", "unit": ""}}); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("missing field error = %v", err)
	}
}

func TestCosMappingFromConfigIndex(t *testing.T) {
	cfg, _ := cosTenObjConfig(t)
	ot, idf, rows := cosMappingFromConfig(cfg, 1)
	if ot != "order" || idf != "id1" {
		t.Fatalf("idx1 = %q %q", ot, idf)
	}
	if len(rows) != 2 || rows[0].Source != "bal" || rows[1].Source != "f1" {
		t.Fatalf("idx1 rows = %+v", rows)
	}
	ot, idf, rows = cosMappingFromConfig(cfg, 99)
	if ot != "order" || idf != "id" || rows != nil {
		t.Fatalf("out-of-range should fall back to defaults: %q %q %+v", ot, idf, rows)
	}
}

// cosCfgMockServer 模拟 GET/PATCH app-plugins：PATCH 按后端契约整体替换合并，便于回读校验。
type cosCfgMockServer struct {
	mu      sync.Mutex
	config  map[string]any
	patch   map[string]any
	fail422 bool
	calls   []string
}

func (m *cosCfgMockServer) hit(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.calls = append(m.calls, r.Method+" "+r.URL.RequestURI())
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/app-plugins") && !strings.Contains(r.URL.Path, "/app-plugins/"):
		m.mu.Lock()
		raw, _ := json.Marshal(m.config)
		m.mu.Unlock()
		fmt.Fprintf(w, `{"plugins":[{"id":"p1","name":"盛包数据源","status":"active","config":%s}],"per":{}}`, raw)
	case r.Method == http.MethodPatch && r.URL.Path == "/v1/tenants/TEN-1/app-plugins/p1":
		bodyRaw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(bodyRaw, &req)
		m.mu.Lock()
		if m.fail422 {
			m.mu.Unlock()
			w.WriteHeader(422)
			fmt.Fprint(w, `{"code":"CONFIG_PATCH_FORBIDDEN_FIELD","detail":"config_patch 不能修改受保护本地键（notices）；它们各有专用接口"}`)
			return
		}
		cp, _ := req["config_patch"].(map[string]any)
		m.patch = cp
		cosCfgTestMerge(m.config, cp)
		m.mu.Unlock()
		fmt.Fprint(w, `{"ok":true,"id":"p1","action":"updated","changed":["config"],"config_updated":true,"credential_updated":false}`)
	default:
		http.NotFound(w, r)
	}
}

func cosCfgTestMerge(dst, patch map[string]any) {
	for k, v := range patch {
		if v == nil {
			delete(dst, k)
			continue
		}
		if vm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				cosCfgTestMerge(dm, vm)
				continue
			}
		}
		dst[k] = v
	}
}

func TestCosConfigCenterMappingSavePreservesObjects(t *testing.T) {
	cfg, _ := cosTenObjConfig(t)
	mock := &cosCfgMockServer{config: cfg}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	defer withConsoleURL("platform-admin", true)()
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-1", Name: "盛包"})
	s := cosDrillConsolePanel(cosSecConfigCenter, srv.URL, srv.Client())
	old := cosConfigCenterSt
	cosConfigCenterSt = nil
	t.Cleanup(func() { cosConfigCenterSt = old })
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(900).Children(func() {
			a.cosConfigCenterContent(c, s, themeLightForTest())
		})
	}, 1020, 920)
	tt.Frame()
	cosWaitFor(t, "config center loaded", func() bool {
		st := cosConfigCenterSt
		return st != nil && !st.loading && st.tenant == "TEN-1" && st.plugins != nil
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "编辑对象：对象 1 · 客户（customer）· 主键 id0") {
		t.Fatalf("object selector missing; texts=%q", texts)
	}
	// 默认编辑对象 0（order）：直接保存 → PATCH 必须携带全部 10 个对象。
	if err := tt.Click("保存映射"); err != nil {
		t.Fatalf("click 保存映射: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认保存映射？仅替换「对象 1") || !strings.Contains(texts, "其余 9 个对象原样保留") {
		t.Fatalf("confirm scope text missing; texts=%q", texts)
	}
	if err := tt.Click("确认保存"); err != nil {
		t.Fatalf("click 确认保存: %v", err)
	}
	cosWaitFor(t, "mapping saved", func() bool {
		st := cosConfigCenterSt
		return st != nil && st.busy == "" && st.note != ""
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "保存回读校验失败") {
		t.Fatalf("verify failed; texts=%q", texts)
	}
	if !strings.Contains(texts, "已保存字段映射") {
		t.Fatalf("save note missing; texts=%q", texts)
	}
	mock.mu.Lock()
	patch := mock.patch
	mock.mu.Unlock()
	cp := patch["objects"]
	objs, _ := cp.([]any)
	if len(objs) != 10 {
		t.Fatalf("PATCH objects = %d, must keep all 10", len(objs))
	}
	orig, _ := cfg["objects"].([]any)
	for i := 1; i < 10; i++ {
		if !reflect.DeepEqual(objs[i], cosCfgCanon(t, orig[i])) {
			t.Errorf("PATCH changed object %d (should be untouched)", i)
		}
	}
	obj0, _ := objs[0].(map[string]any)
	fm0, _ := obj0["field_map"].(map[string]any)
	entry, _ := fm0["orderNo"].(map[string]any)
	if entry["transform"] != "yuan_to_cents" || entry["meta"] != "keep" {
		t.Fatalf("PATCH dropped transform/unknown keys on edited object: %v", entry)
	}
	if obj0["source_url"] != "/fetch" {
		t.Fatalf("PATCH dropped object-level unknown key: %v", obj0)
	}
}

func TestCosConfigCenterMappingSaveFailureChineseError(t *testing.T) {
	cfg, _ := cosTenObjConfig(t)
	mock := &cosCfgMockServer{config: cfg, fail422: true}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	defer withConsoleURL("platform-admin", true)()
	cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-1", Name: "盛包"})
	s := cosDrillConsolePanel(cosSecConfigCenter, srv.URL, srv.Client())
	old := cosConfigCenterSt
	cosConfigCenterSt = nil
	t.Cleanup(func() { cosConfigCenterSt = old })
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(900).Children(func() {
			a.cosConfigCenterContent(c, s, themeLightForTest())
		})
	}, 1020, 920)
	tt.Frame()
	cosWaitFor(t, "config center loaded", func() bool {
		st := cosConfigCenterSt
		return st != nil && !st.loading && st.tenant == "TEN-1" && st.plugins != nil
	})
	tt.Frame()
	if err := tt.Click("保存映射"); err != nil {
		t.Fatalf("click 保存映射: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认保存"); err != nil {
		t.Fatalf("click 确认保存: %v", err)
	}
	cosWaitFor(t, "mapping save failed", func() bool {
		st := cosConfigCenterSt
		return st != nil && st.busy == "" && st.actErr != ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "保存映射失败") || !strings.Contains(texts, "受保护") {
		t.Fatalf("save failure must render Chinese error block; texts=%q", texts)
	}
	if st := cosConfigCenterSt; st != nil && st.note != "" {
		t.Fatalf("failure must not leave success note: %q", st.note)
	}
}
