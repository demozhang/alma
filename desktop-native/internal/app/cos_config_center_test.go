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
	// 保存流程测试用普通租户 owner 面板（控制台模式如实只读，见 TestCosConfigTabsNoNumberingAndConsoleReadOnly）。
	s := &cosPanel{client: &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-1", tenantName: "盛包"}, section: cosSecConfigCenter, prefix: "cosm-"}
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
	// 保存流程测试用普通租户 owner 面板（控制台模式如实只读，见 TestCosConfigTabsNoNumberingAndConsoleReadOnly）。
	s := &cosPanel{client: &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-1", tenantName: "盛包"}, section: cosSecConfigCenter, prefix: "cosm-"}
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

// ---- 2026-12-30 映射与权限彻底走查：权限保存 read-modify-write / derived 保 view /
// ---- 标准字段候选词典与后端同源 / 数值字段预检对齐 / 控制台只读与面包屑 ----

func TestCosPermApplyEditsAndVerify(t *testing.T) {
	freshRows := []cosCapPermRow{
		{ID: "p1.order.query", ReadScope: "tenant", Sensitive: "phone"},
		{ID: "p1.customer.query", ReadScope: "owner_only", Sensitive: ""},
		{ID: "p1.product.query", ReadScope: "tenant", Sensitive: ""},
	}
	edited := []cosCapPermRow{
		{ID: "p1.order.query", ReadScope: "owner_only", Sensitive: "phone, address"},
		{ID: "p1.customer.query", ReadScope: "tenant", Sensitive: ""},  // 与 fresh 不同 → 应用
		{ID: "p1.gone.query", ReadScope: "owner_only", Sensitive: "x"}, // 服务端已消失 → 忽略不复活
	}
	out, applied := cosPermApplyEdits(freshRows, edited)
	if len(applied) != 2 {
		t.Fatalf("applied = %d (%+v)", len(applied), applied)
	}
	if out[0].ReadScope != "owner_only" || out[0].Sensitive != "phone, address" {
		t.Fatalf("out[0] = %+v", out[0])
	}
	if out[1].ReadScope != "tenant" || out[2].ReadScope != "tenant" {
		t.Fatalf("other rows must stay fresh: %+v", out)
	}
	cfg := map[string]any{"capabilities": []any{map[string]any{
		"capability":     map[string]any{"id": "p1.order.query", "object_type": "order"},
		"implementation": map[string]any{"driver": "http", "id_field": "id", "field_map": map[string]any{}},
		"tenant_config":  map[string]any{"read_scope": "owner_only", "sensitive_fields": []any{"phone", "address"}},
	}}}
	if err := cosConfigVerifyPerm(cfg, "p1", applied[:1]); err != nil {
		t.Fatalf("matching verify = %v", err)
	}
	if err := cosConfigVerifyPerm(cfg, "p1", []cosCapPermRow{{ID: "p1.order.query", ReadScope: "tenant", Sensitive: ""}}); err == nil || !strings.Contains(err.Error(), "回读") {
		t.Fatalf("mismatch verify = %v", err)
	}
	if err := cosConfigVerifyPerm(map[string]any{}, "p1", []cosCapPermRow{{ID: "p1.order.query"}}); err == nil || !strings.Contains(err.Error(), "消失") {
		t.Fatalf("gone verify = %v", err)
	}
}

func TestCosCapabilitiesDerivedKeepsViewAndSourcePath(t *testing.T) {
	// 实测盛包 10 对象全部带 view=raw；派生迁移丢 view 会改变后端取行行为（父单聚合等）。
	cfg := map[string]any{"objects": []any{map[string]any{
		"type": "parent_order", "id_field": "order_no", "view": "raw", "source_path": "data.parents",
		"field_map": map[string]any{"a": "order_no"},
	}}}
	caps, rows, derived, had := cosCapabilitiesFromConfig(cfg, "p1")
	if !derived || !had || len(caps) != 1 || rows[0].ID != "p1.parent_order.query" {
		t.Fatalf("derived = %v rows=%+v der=%v had=%v", caps, rows, derived, had)
	}
	impl, _ := caps[0]["implementation"].(map[string]any)
	if impl["view"] != "raw" || impl["source_path"] != "data.parents" {
		t.Fatalf("derived implementation lost view/source_path: %v", impl)
	}
	patch, err := cosCapabilitiesPatch(caps, rows, derived, had)
	if err != nil {
		t.Fatal(err)
	}
	if v, has := patch["objects"]; !has || v != nil {
		t.Fatalf("derived patch must migrate via objects:null: %v", patch)
	}
	out, _ := patch["capabilities"].([]any)
	first, _ := out[0].(map[string]any)
	migrated, _ := first["implementation"].(map[string]any)
	if migrated["view"] != "raw" || migrated["source_path"] != "data.parents" {
		t.Fatalf("migrated implementation lost view/source_path: %v", migrated)
	}
}

func TestCosMappingPatchKeepsNonMapEntries(t *testing.T) {
	cfg := map[string]any{"objects": []any{
		map[string]any{"type": "order", "id_field": "id", "field_map": map[string]any{"a": "order_no"}},
		"legacy-scalar",
		map[string]any{"type": "customer", "id_field": "id", "field_map": map[string]any{"b": "name"}},
	}}
	// 编辑第 2 个可编辑对象（customer，map 条目下标 1）：非 map 条目与其余对象原样保留。
	patch, err := cosMappingPatchFor(cfg, 1, "customer", "cid", []cosMappingRow{{Source: "b", Target: "name"}})
	if err != nil {
		t.Fatal(err)
	}
	objs, _ := patch["objects"].([]any)
	if len(objs) != 3 {
		t.Fatalf("objects = %d", len(objs))
	}
	orig, _ := cfg["objects"].([]any)
	if !reflect.DeepEqual(objs[0], cosCfgCanon(t, orig[0])) {
		t.Fatalf("object 0 changed: %v", objs[0])
	}
	if objs[1] != "legacy-scalar" {
		t.Fatalf("non-map entry lost: %v", objs[1])
	}
	obj2, _ := objs[2].(map[string]any)
	if obj2["type"] != "customer" || obj2["id_field"] != "cid" {
		t.Fatalf("edited object = %v", obj2)
	}
}

func TestCosNumericStdFieldMatchesBackendSemantics(t *testing.T) {
	// 与后端 ontology/field_semantics.json 同源：unit∈{分,%,元} 共 13 个。
	// 此前前端只拦 3 个，credit_limit_cents 等 10 个漏拦——前端放行、后端 422 才报。
	wantNumeric := []string{"after_sale_reduced_amount_cents", "amount_cents", "balance_cents",
		"base_starting_price_cents", "battery_percent", "collected_amount_cents",
		"credit_limit_cents", "credit_occupied_cents", "order_total_amount_cents",
		"outstanding_amount_cents", "receivable_amount_cents", "total_amount_cents", "unit_price_cents"}
	for _, f := range wantNumeric {
		if !cosNumericStdField(f) {
			t.Errorf("%s should be numeric", f)
		}
	}
	for _, f := range []string{"name", "status", "quantity", "order_no", "note"} {
		if cosNumericStdField(f) {
			t.Errorf("%s should not be numeric", f)
		}
	}
	if _, err := cosMappingBuildFieldMap([]cosMappingRow{{Source: "cl", Target: "credit_limit_cents"}}); err == nil || !strings.Contains(err.Error(), "单位") {
		t.Fatalf("credit_limit_cents without unit should fail with unit hint: %v", err)
	}
	// 13 类对象类型全部有标准字段词典（候选下拉全覆盖）。
	for _, tp := range cosMappingObjectTypes {
		if _, ok := cosStdFieldsByType[tp]; !ok || len(cosStdFieldsByType[tp]) == 0 {
			t.Errorf("object type %s missing std field dictionary", tp)
		}
	}
}

func TestCosConfigMappingStdFieldPicker(t *testing.T) {
	cfg, _ := cosTenObjConfig(t)
	mock := &cosCfgMockServer{config: cfg}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	// 普通租户视图（owner 可写）才有 ▾ 候选按钮。
	s := &cosPanel{client: &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-1", tenantName: "盛包"}, section: cosSecConfigCenter, prefix: "cosm-"}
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
	// 打开第一行「平台标准字段」候选词典（▾ 按钮）：PopoverMenu 绘制在窗口内，
	// 菜单项直接作为元素可点击（不经过系统菜单 Tester.Menu）。
	if err := tt.Click("▾"); err != nil {
		t.Fatalf("click ▾: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	if !strings.Contains(texts, "name · 名称") || !strings.Contains(texts, "credit_limit_cents · 信用额度（数值·需单位）") {
		t.Fatalf("std field menu missing entries; texts=%q", texts)
	}
	if err := tt.Click("name · 名称"); err != nil {
		t.Fatalf("click menu item: %v; texts=%q", err, strings.Join(tt.Texts(), "|"))
	}
	tt.Frame()
	st := cosConfigCenterSt
	if len(st.mapRows) == 0 || st.mapRows[0].Target != "name" {
		t.Fatalf("picker must fill target: rows=%+v", st.mapRows)
	}
}

func TestCosConfigTabsNoNumberingAndConsoleReadOnly(t *testing.T) {
	cfg, _ := cosTenObjConfig(t)
	run := func(console bool) *ui.Tester {
		mock := &cosCfgMockServer{config: cfg}
		srv := httptest.NewServer(http.HandlerFunc(mock.hit))
		t.Cleanup(srv.Close)
		cosResetConsoleDrillState(t)
		var s *cosPanel
		if console {
			defer withConsoleURL("platform-admin", true)()
			cosConsoleDrillSelect(cosPlatformTenant{ID: "TEN-1", Name: "盛包"})
			s = cosDrillConsolePanel(cosSecConfigCenter, srv.URL, srv.Client())
		} else {
			s = &cosPanel{client: &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-1", tenantName: "盛包"}, section: cosSecConfigCenter, prefix: "cosm-"}
		}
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
		return tt
	}
	// 普通租户视图：owner 可写，tab 无 ②/③ 编号残留。
	tt := run(false)
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "② 保存映射") || strings.Contains(texts, "③ 权限约束") {
		t.Fatalf("numbered tab residue; texts=%q", texts)
	}
	if !strings.Contains(texts, "字段映射") || !strings.Contains(texts, "权限约束") {
		t.Fatalf("tabs missing; texts=%q", texts)
	}
	if !tt.HasText("保存映射") {
		t.Fatalf("owner must be able to save; texts=%q", texts)
	}
	// 控制台模式：如实只读（后端 require_card_writer 只认 owner/ops，平台管理员写必 403）。
	tt2 := run(true)
	if tt2.HasText("保存映射") || tt2.HasText("＋加一行映射") {
		t.Fatalf("console mode must be read-only; texts=%q", strings.Join(tt2.Texts(), "\n"))
	}
	if !tt2.HasText("控制台模式为只读") {
		t.Fatalf("console read-only hint missing; texts=%q", strings.Join(tt2.Texts(), "\n"))
	}
}

func TestCosSettingsBreadcrumbHiddenInConsoleMode(t *testing.T) {
	// 控制台模式下「映射与权限」不再显示「← 设置」面包屑（控制台无设置导航，点了跳出）。
	defer withConsoleURL("platform-admin", true)()
	s := cosDrillConsolePanel(cosSecConfigCenter, "http://x", &http.Client{})
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosSettingsBreadcrumb(c, s, themeLightForTest())
	}, 800, 600)
	tt.Frame()
	if tt.HasText("← 设置") {
		t.Fatalf("breadcrumb must be hidden in console mode: %q", strings.Join(tt.Texts(), "|"))
	}
	// 普通租户视图保留设置面包屑（映射与权限是设置成员页）。
	s2 := &cosPanel{client: &cosClient{}, section: cosSecConfigCenter, prefix: "cosm-"}
	tt2 := ui.NewTester(func(c *ui.Context) {
		a.cosSettingsBreadcrumb(c, s2, themeLightForTest())
	}, 800, 600)
	tt2.Frame()
	if !tt2.HasText("← 设置") || !tt2.HasText("映射与权限") {
		t.Fatalf("tenant view should keep breadcrumb: %q", strings.Join(tt2.Texts(), "|"))
	}
}

func TestCosConfigCenterPermSavePreservesOtherCapabilities(t *testing.T) {
	cfg := map[string]any{"capabilities": []any{
		map[string]any{
			"capability":     map[string]any{"id": "p1.order.query", "version": "1.0.0", "domain": "general", "object_type": "order", "effects": []any{"read"}, "risk_level": "L1"},
			"implementation": map[string]any{"driver": "http", "source_url": "/fetch", "id_field": "id", "field_map": map[string]any{"a": map[string]any{"target": "order_no", "meaning": "订单号", "unit": "", "transform": nil}}},
			"tenant_config":  map[string]any{"read_scope": "tenant", "sensitive_fields": []any{"phone"}},
		},
		map[string]any{
			"capability":     map[string]any{"id": "p1.customer.query", "version": "1.0.0", "domain": "general", "object_type": "customer", "effects": []any{"read"}, "risk_level": "L1"},
			"implementation": map[string]any{"driver": "http", "id_field": "id", "field_map": map[string]any{}},
			"tenant_config":  map[string]any{"read_scope": "owner_only", "extra": "keep"},
		},
	}}
	mock := &cosCfgMockServer{config: cfg}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	s := &cosPanel{client: &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-1", tenantName: "盛包"}, section: cosSecConfigCenter, prefix: "cosm-"}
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
	if err := tt.Click("权限约束"); err != nil {
		t.Fatalf("click perm tab: %v", err)
	}
	tt.Frame()
	// 模拟并发：UI 加载完成后，服务端新增第三个能力（别人在同一时间保存的）。
	mock.mu.Lock()
	mock.config["capabilities"] = append(mock.config["capabilities"].([]any), map[string]any{
		"capability":     map[string]any{"id": "p1.product.query", "version": "1.0.0", "domain": "general", "object_type": "product", "effects": []any{"read"}, "risk_level": "L1"},
		"implementation": map[string]any{"driver": "http", "id_field": "id", "field_map": map[string]any{}},
		"tenant_config":  map[string]any{"read_scope": "tenant"},
	})
	mock.mu.Unlock()
	// 编辑第一行（order.query）：租户内可见 → 仅负责人可见。
	if err := tt.Click("租户内可见（默认）"); err != nil {
		t.Fatalf("open scope menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click("改为 仅负责人可见"); err != nil {
		t.Fatalf("choose owner_only: %v; texts=%q", err, strings.Join(tt.Texts(), "|"))
	}
	tt.Frame()
	if err := tt.Click("保存权限"); err != nil {
		t.Fatalf("click 保存权限: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认保存"); err != nil {
		t.Fatalf("click 确认保存: %v", err)
	}
	cosWaitFor(t, "perm saved", func() bool {
		st := cosConfigCenterSt
		return st != nil && st.busy == "" && st.note != ""
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "保存回读校验失败") || strings.Contains(texts, "保存权限失败") {
		t.Fatalf("perm save must not fail; texts=%q", texts)
	}
	if !strings.Contains(texts, "仅更新所选能力") {
		t.Fatalf("save note missing; texts=%q", texts)
	}
	mock.mu.Lock()
	patch := mock.patch
	mock.mu.Unlock()
	capsOut, _ := patch["capabilities"].([]any)
	if len(capsOut) != 3 {
		t.Fatalf("PATCH capabilities = %d, must include concurrent new capability", len(capsOut))
	}
	c0, _ := capsOut[0].(map[string]any)
	tc0, _ := c0["tenant_config"].(map[string]any)
	if tc0["read_scope"] != "owner_only" {
		t.Fatalf("edited capability not applied: %v", tc0)
	}
	c1, _ := capsOut[1].(map[string]any)
	tc1, _ := c1["tenant_config"].(map[string]any)
	if tc1["read_scope"] != "owner_only" || tc1["extra"] != "keep" {
		t.Fatalf("unedited capability changed: %v", tc1)
	}
	c2, _ := capsOut[2].(map[string]any)
	cap2, _ := c2["capability"].(map[string]any)
	if cap2["id"] != "p1.product.query" {
		t.Fatalf("concurrent capability lost: %v", cap2)
	}
	if _, has := patch["objects"]; has {
		t.Fatalf("real caps must not migrate objects: %v", patch)
	}
}

func TestCosMappingRoundTripLargeOrderObject(t *testing.T) {
	// 真实盛包 order 对象 34 行（实测 207 字段/10 对象）规模：UI 读取→patch 生成不丢行、不丢 transform。
	types := []string{"order", "parent_order", "sign_receipt", "inventory_balance", "inventory_movement",
		"picking_order", "picking_item", "customer", "product", "receivable"}
	objects := make([]any, 0, len(types))
	for _, tp := range types {
		fm := map[string]any{}
		fields := cosStdFieldsByType[tp]
		for j, f := range fields {
			entry := map[string]any{"target": f, "meaning": "", "unit": "", "transform": nil}
			if cosNumericStdField(f) {
				entry["unit"] = "元"
				if j%3 == 0 {
					entry["transform"] = "yuan_to_cents"
				}
			}
			fm[fmt.Sprintf("src_%d", j)] = entry
		}
		objects = append(objects, map[string]any{
			"type": tp, "id_field": "id", "view": "raw", "field_map": fm,
		})
	}
	cfg := map[string]any{"objects": objects}
	// 编辑 order（下标 0，34 行）：改一行含义、加一行、删一行，其余全部原样。
	_, _, rows := cosMappingFromConfig(cfg, 0)
	if len(rows) != len(cosStdFieldsByType["order"]) {
		t.Fatalf("order rows = %d, want %d", len(rows), len(cosStdFieldsByType["order"]))
	}
	for i := range rows {
		if rows[i].Source == "src_1" {
			rows[i].Meaning = "改过的含义"
		}
	}
	// 新增行 target 用词典外字段：自由文本路径仍允许（后端不校验 target 是否在词典内）。
	rows = append(rows, cosMappingRow{Source: "new_field", Target: "custom_target_x", Meaning: "新增", Unit: ""})
	patch, err := cosMappingPatchFor(cfg, 0, "order", "detail_id", rows)
	if err != nil {
		t.Fatal(err)
	}
	objs, _ := patch["objects"].([]any)
	if len(objs) != 10 {
		t.Fatalf("objects = %d", len(objs))
	}
	orig, _ := cfg["objects"].([]any)
	for i := 1; i < 10; i++ {
		if !reflect.DeepEqual(objs[i], cosCfgCanon(t, orig[i])) {
			t.Errorf("object %d changed by editing large order object", i)
		}
	}
	obj0, _ := objs[0].(map[string]any)
	if obj0["view"] != "raw" {
		t.Fatalf("object-level view lost: %v", obj0)
	}
	fm, _ := obj0["field_map"].(map[string]any)
	if len(fm) != len(rows) {
		t.Fatalf("field_map entries = %d, want %d", len(fm), len(rows))
	}
	// 数值字段的 transform（yuan_to_cents）在 UI 往返后保留（2026-12-25 金额事故防线）。
	kept := 0
	for _, v := range fm {
		if m, ok := v.(map[string]any); ok && m["transform"] == "yuan_to_cents" {
			kept++
		}
	}
	if kept == 0 {
		t.Fatal("all transforms lost in round trip")
	}
	if e, ok := fm["src_1"].(map[string]any); !ok || e["meaning"] != "改过的含义" {
		t.Fatalf("edited row = %v", fm["src_1"])
	}
	if _, ok := fm["new_field"]; !ok {
		t.Fatalf("new row missing: %v", fm)
	}
}

func TestCosConfigMappingLargeObjectRenders(t *testing.T) {
	// 真实盛包 order 对象 34 行渲染冒烟：不崩、34 个候选按钮、保存按钮可用。
	fields := cosStdFieldsByType["order"]
	fm := map[string]any{}
	for i, f := range fields {
		entry := map[string]any{"target": f, "meaning": "", "unit": "", "transform": nil}
		if cosNumericStdField(f) {
			entry["unit"] = "元"
		}
		fm[fmt.Sprintf("src_%02d", i)] = entry
	}
	cfg := map[string]any{"objects": []any{map[string]any{
		"type": "order", "id_field": "detail_id", "view": "raw", "field_map": fm,
	}}}
	mock := &cosCfgMockServer{config: cfg}
	srv := httptest.NewServer(http.HandlerFunc(mock.hit))
	defer srv.Close()
	cosResetConsoleDrillState(t)
	s := &cosPanel{client: &cosClient{role: "owner", base: srv.URL, hc: srv.Client(), tenant: "TEN-1", tenantName: "盛包"}, section: cosSecConfigCenter, prefix: "cosm-"}
	old := cosConfigCenterSt
	cosConfigCenterSt = nil
	t.Cleanup(func() { cosConfigCenterSt = old })
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(3600).Children(func() {
			a.cosConfigCenterContent(c, s, themeLightForTest())
		})
	}, 1020, 3620)
	tt.Frame()
	cosWaitFor(t, "config center loaded", func() bool {
		st := cosConfigCenterSt
		return st != nil && !st.loading && st.tenant == "TEN-1" && st.plugins != nil
	})
	tt.Frame()
	st := cosConfigCenterSt
	if len(st.mapRows) != len(fields) {
		t.Fatalf("rows = %d, want %d", len(st.mapRows), len(fields))
	}
	if !tt.HasText("保存映射") || !tt.HasText("编辑对象：对象 1 · 订单（order）· 主键 detail_id") {
		t.Fatalf("large object view missing controls; texts=%q", strings.Join(tt.Texts(), "|"))
	}
}
