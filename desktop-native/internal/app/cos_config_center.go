package app

// 映射与权限配置中心（2026-12-29 P1，依赖 PR #117 config_patch fb06a073）：
//   GET   /app-plugins（读取 config，脱敏 *** 原样保留；仅编辑态持有，不展示密钥）
//   PATCH /app-plugins/{id} {config_patch:{objects:[...]}}   保存映射（完整新数组）
//   PATCH /app-plugins/{id} {config_patch:{capabilities:[...]}} 保存权限约束（完整新数组；
//         旧格式只有 objects 时按旧 console 同款包装为 capabilities 并 objects:null 迁移）
// 契约：dict 递归合并 / 数组标量整体替换 / "***" 不写 / null 删 key / 受保护键 422 /
// 合并后校验；响应 {ok,id,action,changed,config_updated,...}；写门槛 owner/ops。
// 映射声明：objects=[{type,id_field,field_map:{src:{target,meaning,unit,transform:null}}}]；
// 数值标准字段 balance_cents/amount_cents/battery_percent 必须填 unit（与后端同尺）。

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecConfigCenter = "config-center"

// 与后端 KNOWN_OBJECT_TYPES（core/app/services/plugin_mapping.py STANDARD_OBJECT_FIELDS）同源。
// 2026-12-29 数据安全修复：不再只允许 4 类——盛包 waylink 实有的 10 个对象类型
// （含 parent_order/sign_receipt/inventory_* 等）都能原样选择、编辑、保存，避免选不到就丢。
var cosMappingObjectTypes = []string{"customer", "order", "vehicle", "site", "task",
	"sign_receipt", "parent_order", "inventory_balance", "inventory_movement",
	"picking_order", "picking_item", "product", "receivable"}

type cosConfigPlugin struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Icon        string         `json:"icon"`
	Description string         `json:"description"`
	DataURL     string         `json:"data_url"`
	ActionsURL  string         `json:"actions_url"`
	PluginType  string         `json:"plugin_type"`
	AccessMode  string         `json:"access_mode"`
	Config      map[string]any `json:"config"`
}

type cosConfigPatchResp struct {
	OK            bool     `json:"ok"`
	ID            string   `json:"id"`
	Action        string   `json:"action"`
	Changed       []string `json:"changed"`
	ConfigUpdated bool     `json:"config_updated"`
}

type cosMappingRow struct {
	Source  string
	Target  string
	Meaning string
	Unit    string
}

// cosMapVerify 保存映射后回读校验的期望值：仅比对 UI 编辑过的字段，transform/未知键由后端保真。
type cosMapVerify struct {
	pluginID string
	objIdx   int
	fieldMap map[string]any
}

type cosCapPermRow struct {
	ID        string
	ReadScope string
	Sensitive string
}

// ---- 平台标准字段语义与对象类型字段表（与后端同源；更新时按 commit message 中的脚本重新生成） ----

// cosStdFieldDef 平台标准字段语义（同源 ontology/field_semantics.json：Label=业务含义，Unit=平台单位）。
type cosStdFieldDef struct {
	Label string // 业务含义（空=用字段名展示）
	Unit  string // 平台单位（分 / % / 元；空=非数值）
}

var cosStdFieldDefs = map[string]cosStdFieldDef{
	"address":                         {Label: "地址", Unit: "字符串"},
	"after_sale_reduced_amount_cents": {Label: "售后减免金额", Unit: "分"},
	"ai_status":                       {Label: "AI 识别状态", Unit: "枚举"},
	"allow_monthly_billing":           {Label: "是否允许月结（原码）", Unit: "原码"},
	"amount_cents":                    {Label: "金额", Unit: "分"},
	"balance_cents":                   {Label: "余额", Unit: "分"},
	"base_starting_price_cents":       {Label: "商品起始价", Unit: "分"},
	"battery_percent":                 {Label: "电量百分比", Unit: "%"},
	"billing_period":                  {Label: "账期", Unit: "日期"},
	"cancelled_qty":                   {Label: "已取消数量", Unit: "件"},
	"cash_on_delivery_due_days":       {Label: "货到付款账期", Unit: "天"},
	"category_name":                   {Label: "商品品类", Unit: "字符串"},
	"code":                            {Label: "编码", Unit: "字符串"},
	"collected_amount_cents":          {Label: "已收金额", Unit: "分"},
	"collection_accounts":             {Label: "收款账户列表", Unit: "列表"},
	"created_at":                      {Label: "创建时间", Unit: "ISO 时间"},
	"credit_limit_cents":              {Label: "信用额度", Unit: "分"},
	"credit_occupied_cents":           {Label: "已占用授信", Unit: "分"},
	"customer_code":                   {Label: "客户/门店编码", Unit: "字符串"},
	"customer_id":                     {Label: "客户节点内部 ID", Unit: "字符串"},
	"customer_name":                   {Label: "客户名称", Unit: "字符串"},
	"customer_type":                   {Label: "客户类型（原码）", Unit: "枚举"},
	"delivery_date":                   {Label: "送货日期", Unit: "日期"},
	"delivery_days":                   {Label: "送货日", Unit: "字符串"},
	"delivery_time_windows":           {Label: "送货时段", Unit: "列表"},
	"dest_site_name":                  {Label: "目的站点", Unit: "字符串"},
	"detail_id":                       {Label: "订单明细行 ID", Unit: "字符串"},
	"dropoff_address":                 {Label: "送达地址", Unit: "字符串"},
	"due_date":                        {Label: "到期日", Unit: "日期"},
	"email":                           {Label: "电子邮箱", Unit: "字符串"},
	"expected_receipt_qty":            {Label: "预计入库数量", Unit: "件"},
	"first_sign_time":                 {Label: "首次签收时间（源端文本，非验收口径结论）", Unit: "字符串"},
	"fulfillment_status":              {Label: "履约状态", Unit: "枚举"},
	"goods_name":                      {Label: "商品名称", Unit: "字符串"},
	"goods_spec":                      {Label: "商品规格", Unit: "字符串"},
	"image_url":                       {Label: "签收单影像", Unit: "URL"},
	"is_suspicious":                   {Label: "存疑标记（源端原码）", Unit: "布尔"},
	"line_order_nos":                  {Label: "父单下子订单号列表", Unit: "列表"},
	"manual_handle_qty":               {Label: "手工处理数量", Unit: "件"},
	"monthly_billing_settlement_day":  {Label: "月结结算日", Unit: "日"},
	"name":                            {Label: "名称", Unit: "字符串"},
	"node_type":                       {Label: "客户树节点类型（原码）", Unit: "枚举"},
	"note":                            {Label: "备注", Unit: "字符串"},
	"order_id":                        {Label: "上游订单内部 ID", Unit: "字符串"},
	"order_no":                        {Label: "订单号", Unit: "字符串"},
	"order_time":                      {Label: "下单时刻（源端北京时间文本）", Unit: "字符串"},
	"order_total_amount_cents":        {Label: "订单级金额合计（同一 orderNo 明细重复）", Unit: "分"},
	"origin_site_name":                {Label: "始发站点", Unit: "字符串"},
	"outstanding_amount_cents":        {Label: "未收余额", Unit: "分"},
	"parent_customer_code":            {Label: "上级客户编码", Unit: "字符串"},
	"parent_order_no":                 {Label: "父订单号", Unit: "字符串"},
	"payment_method":                  {Label: "结算方式（原码）", Unit: "枚举"},
	"pending_fulfillment_qty":         {Label: "待履约数量", Unit: "件"},
	"phone":                           {Label: "联系电话", Unit: "字符串"},
	"picked_qty":                      {Label: "已拣数量", Unit: "件"},
	"pickup_address":                  {Label: "取货地址", Unit: "字符串"},
	"planned_picking_date":            {Label: "计划拣货日期（不是实际拣货时刻）", Unit: "日期"},
	"planned_qty":                     {Label: "计划数量（源端 item-page，不是工厂产量）", Unit: "件"},
	"planned_ship_date":               {Label: "计划发货日期（不是实际发货时刻）", Unit: "日期"},
	"plate_no":                        {Label: "车牌号", Unit: "字符串"},
	"product_id":                      {Label: "商品内部 ID", Unit: "字符串"},
	"quantity":                        {Label: "数量", Unit: "件"},
	"receipt_no":                      {Label: "签收单号", Unit: "字符串"},
	"receivable_amount_cents":         {Label: "应收金额", Unit: "分"},
	"receivable_no":                   {Label: "应收单号", Unit: "字符串"},
	"receivable_qty":                  {Label: "应收数量", Unit: "件"},
	"receiver_name":                   {Label: "收货人", Unit: "字符串"},
	"receiver_phone":                  {Label: "收货人电话", Unit: "字符串"},
	"recognized_order_no":             {Label: "识别出的订单号", Unit: "字符串"},
	"recognized_receiver":             {Label: "识别收货方", Unit: "字符串"},
	"recognized_signer":               {Label: "识别签收人", Unit: "字符串"},
	"review_status":                   {Label: "审核状态", Unit: "枚举"},
	"role":                            {Label: "角色/用途", Unit: "枚举"},
	"saleable_status":                 {Label: "可售状态（原码）", Unit: "枚举"},
	"sales_unit":                      {Label: "销售单位", Unit: "字符串"},
	"shelf_status":                    {Label: "上架状态（原码）", Unit: "枚举"},
	"shipped_qty":                     {Label: "已发货数量", Unit: "件"},
	"sign_status":                     {Label: "签收状态（源端原码）", Unit: "枚举"},
	"signed_qty":                      {Label: "已签收数量", Unit: "件"},
	"sku_count":                       {Label: "SKU 数量", Unit: "个"},
	"spu_code":                        {Label: "SPU 编码", Unit: "字符串"},
	"status":                          {Label: "状态", Unit: "枚举"},
	"status_mixed":                    {Label: "明细履约状态是否不一致", Unit: "布尔"},
	"task_date":                       {Label: "任务日期", Unit: "日期"},
	"task_no":                         {Label: "任务号", Unit: "字符串"},
	"total_amount_cents":              {Label: "金额合计", Unit: "分"},
	"transferred_qty":                 {Label: "已转单数量", Unit: "件"},
	"unit_price_cents":                {Label: "商品单价", Unit: "分"},
	"upload_time":                     {Label: "上传时间（源端文本）", Unit: "字符串"},
	"uploader_name":                   {Label: "上传人", Unit: "字符串"},
	"vehicle_code":                    {Label: "车辆编码", Unit: "字符串"},
	"warehouse_mode":                  {Label: "仓模式", Unit: "枚举"},
	"write_back_status":               {Label: "回写状态（源端原码）", Unit: "枚举"},
}

// cosStdFieldsByType 各对象类型的平台标准字段（同源 STANDARD_OBJECT_FIELDS，13 类）。
var cosStdFieldsByType = map[string][]string{
	"customer":           {"address", "allow_cash_on_delivery", "allow_monthly_billing", "allow_offline_prepay", "allow_wechat_pay", "balance_cents", "cash_on_delivery_due_days", "create_time", "credit_limit_cents", "credit_occupied_cents", "customer_code", "customer_id", "customer_name", "customer_type", "delivery_days", "delivery_rule_override_enabled", "delivery_time_windows", "email", "goods_view_aggregation", "independent_contract_price", "monthly_billing_settlement_day", "name", "no_price_on_note", "node_type", "note", "parent_customer_code", "parent_id", "phone", "picking_lead_days", "picking_rule_override_enabled", "remark", "small_vehicle_only", "status", "update_time"},
	"inventory_balance":  {"balance_id", "goods_name", "inventory_unit", "location_id", "location_name", "quantity", "sku_code", "sku_id", "spec_code", "spec_display", "spec_summary", "update_time", "warehouse_id", "warehouse_name", "warning_threshold"},
	"inventory_movement": {"balance_id", "create_time", "goods_name", "inventory_unit", "location_name", "movement_id", "movement_type", "operator_name", "quantity_after", "quantity_before", "quantity_change", "reason", "remark", "sku_code", "sku_id", "source_no", "spec_code", "spec_summary", "warehouse_name"},
	"order":              {"amount_cents", "cancelled_qty", "created_at", "customer_name", "delivery_date", "detail_id", "dropoff_address", "expected_receipt_qty", "fulfillment_status", "goods_name", "goods_spec", "manual_handle_qty", "note", "order_no", "order_time", "order_total_amount_cents", "parent_order_no", "pending_fulfillment_qty", "picked_qty", "pickup_address", "planned_picking_date", "planned_qty", "planned_ship_date", "quantity", "receivable_amount_cents", "receivable_qty", "receiver_name", "receiver_phone", "sales_unit", "shipped_qty", "sign_status", "signed_qty", "status", "transferred_qty", "unit_price_cents", "warehouse_mode"},
	"parent_order":       {"amount_cents", "business_date", "customer_name", "dropoff_address", "fulfillment_status", "goods_name", "line_count", "line_order_nos", "note", "order_no", "parent_order_no", "quantity", "receiver_name", "status_mixed", "total_amount_cents", "warehouse_mode"},
	"picking_item":       {"actual_qty", "complete_time", "create_time", "diff_label", "diff_qty", "diff_type", "goods_code", "goods_name", "goods_spec", "order_detail_id", "order_id", "order_no", "picker_id", "picker_name", "picking_item_id", "picking_no", "picking_order_id", "picking_order_status", "picking_order_update_time", "picking_status", "plan_qty", "remark", "start_time", "update_time", "warehouse_mode", "warehouse_name"},
	"picking_order":      {"approve_time", "complete_time", "create_time", "delivery_date", "group_stage", "has_diff", "order_id", "order_no", "picker_id", "picker_name", "picking_id", "picking_no", "planned_picking_date", "remark", "source_type", "start_time", "status", "submit_time", "supplement_picking", "task_id", "task_name", "task_no", "warehouse_id", "warehouse_mode", "warehouse_name"},
	"product":            {"base_starting_price_cents", "category_name", "create_time", "goods_name", "main_image_thumbnail_url", "main_image_url", "product_id", "saleable_status", "sales_volume", "settlement_subject_id", "shelf_status", "sku_count", "spu_code", "visibility_mode", "visibility_store_count", "visibility_user_count"},
	"receivable":         {"after_sale_reduced_amount_cents", "billing_period", "collected_amount_cents", "collection_accounts", "create_time", "customer_id", "customer_name", "del_flag", "due_date", "first_sign_time", "outstanding_amount_cents", "overdue_time", "payment_method", "receivable_amount_cents", "receivable_id", "receivable_no", "settled_time", "status", "store_id", "update_time"},
	"sign_receipt":       {"ai_status", "image_url", "is_suspicious", "note", "order_id", "receipt_no", "recognized_order_no", "recognized_receiver", "recognized_signer", "review_status", "upload_time", "uploader_name", "write_back_status"},
	"site":               {"address", "code", "name", "note", "role"},
	"task":               {"customer_name", "dest_site_name", "note", "origin_site_name", "plate_no", "status", "task_date", "task_no", "vehicle_code"},
	"vehicle":            {"battery_percent", "code", "name", "note", "plate_no", "status"},
}

// cosNumericStdField 数值型标准字段（后端 _NUMERIC_UNITS 同源：unit∈{分,%%,元}），映射时必须填单位。
func cosNumericStdField(name string) bool {
	d, ok := cosStdFieldDefs[name]
	if !ok {
		return false
	}
	switch d.Unit {
	case "分", "%", "元":
		return true
	}
	return false
}

type cosPermVerify struct {
	pluginID string
	rows     []cosCapPermRow // 本次真正写入的能力（保存后回读校验）
}
type cosConfigCenterState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	plugins  []cosConfigPlugin
	selected string
	tab      string // mapping | perm
	// pendingSelect 从其他分区跳转时的待选插件：fetch 完成后优先选它（跨页入口不丢）。
	pendingSelect string
	// mapping
	mapObjType string
	mapIDField string
	mapObjIdx  int // 正在编辑的对象下标（==对象数时表示新建追加）
	mapRows    []cosMappingRow
	mapVerify  *cosMapVerify // 保存后回读校验期望（非 nil 时下次 fetch 完成即校验并清空）
	// perm
	capRaw     []map[string]any
	capDerived bool
	capRows    []cosCapPermRow
	permVerify *cosPermVerify // 权限保存后回读校验期望（非 nil 时下次 fetch 完成即校验并清空）
	hadObjects bool
	hadCaps    bool
	// shared
	busy    string
	confirm string
	note    string
	actErr  string
}

var cosConfigCenterSt *cosConfigCenterState

func cosConfigCenterGetState() *cosConfigCenterState {
	if cosConfigCenterSt == nil {
		cosConfigCenterSt = &cosConfigCenterState{tab: "mapping"}
	}
	return cosConfigCenterSt
}

func (c *cosClient) cosConfigPluginsFor(tenant string) ([]cosConfigPlugin, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/app-plugins")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[struct {
		Plugins []cosConfigPlugin `json:"plugins"`
	}](b)
	if err != nil {
		return nil, err
	}
	return r.Plugins, nil
}

func (c *cosClient) cosConfigPatchFor(tenant, pluginID string, patch map[string]any) (*cosConfigPatchResp, error) {
	raw, err := json.Marshal(map[string]any{"config_patch": patch})
	if err != nil {
		return nil, err
	}
	var out cosConfigPatchResp
	if err := c.cosJSONDoFor(tenant, "PATCH", "/app-plugins/"+pluginID, raw, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数 ----

func cosConfigPluginByID(list []cosConfigPlugin, id string) *cosConfigPlugin {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func cosConfigDeepCopyMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return map[string]any{}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	if out == nil {
		out = map[string]any{}
	}
	return out
}

func cosConfigFirstObject(cfg map[string]any) (map[string]any, bool) {
	arr, ok := cfg["objects"].([]any)
	if !ok || len(arr) == 0 {
		return map[string]any{}, false
	}
	if m, ok := arr[0].(map[string]any); ok {
		return m, true
	}
	return map[string]any{}, false
}

// cosConfigObjectCount 统计可编辑的对象数（只数 map 条目，与 cosMappingPatchFor 的下标口径一致）。
func cosConfigObjectCount(cfg map[string]any) int {
	arr, ok := cfg["objects"].([]any)
	if !ok {
		return 0
	}
	n := 0
	for _, it := range arr {
		if _, ok := it.(map[string]any); ok {
			n++
		}
	}
	return n
}

// cosConfigObjectLabelAt 对象选择器展示标签：序号 + 类型中文（附原始 type）+ 主键。
func cosConfigObjectLabelAt(cfg map[string]any, idx int) string {
	arr, ok := cfg["objects"].([]any)
	if ok && idx >= 0 && idx < len(arr) {
		if m, ok := arr[idx].(map[string]any); ok {
			t := cosConfigStr(m["type"])
			idf := cosConfigStr(m["id_field"])
			if t == "" {
				t = "?"
			}
			if idf == "" {
				idf = "?"
			}
			return fmt.Sprintf("对象 %d · %s（%s）· 主键 %s", idx+1, cosHumanObjectTypeLabel(t), t, idf)
		}
	}
	return fmt.Sprintf("对象 %d", idx+1)
}

func cosMappingFromConfig(cfg map[string]any, idx int) (objType, idField string, rows []cosMappingRow) {
	objType, idField = "order", "id"
	if idx < 0 {
		return objType, idField, nil
	}
	arr, ok := cfg["objects"].([]any)
	if !ok || idx >= len(arr) {
		return objType, idField, nil
	}
	obj, ok := arr[idx].(map[string]any)
	if !ok {
		return objType, idField, nil
	}
	if s := strings.TrimSpace(fmt.Sprint(obj["type"])); s != "" && s != "<nil>" {
		objType = s
	}
	if s := strings.TrimSpace(fmt.Sprint(obj["id_field"])); s != "" && s != "<nil>" {
		idField = s
	}
	fm, _ := obj["field_map"].(map[string]any)
	keys := make([]string, 0, len(fm))
	for k := range fm {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, src := range keys {
		row := cosMappingRow{Source: src}
		switch x := fm[src].(type) {
		case map[string]any:
			row.Target = strings.TrimSpace(fmt.Sprint(x["target"]))
			if s := strings.TrimSpace(fmt.Sprint(x["meaning"])); s != "<nil>" {
				row.Meaning = s
			}
			if s := strings.TrimSpace(fmt.Sprint(x["unit"])); s != "<nil>" {
				row.Unit = s
			}
		case string:
			row.Target = strings.TrimSpace(x)
		}
		if row.Target == "<nil>" {
			row.Target = ""
		}
		rows = append(rows, row)
	}
	return objType, idField, rows
}

func cosMappingBuildFieldMap(rows []cosMappingRow) (map[string]any, error) {
	out := map[string]any{}
	seenTargets := map[string]string{}
	for i, r := range rows {
		src := strings.TrimSpace(r.Source)
		dst := strings.TrimSpace(r.Target)
		meaning := strings.TrimSpace(r.Meaning)
		unit := strings.TrimSpace(r.Unit)
		if src == "" && dst == "" && meaning == "" && unit == "" {
			continue
		}
		if src == "" || dst == "" {
			return nil, fmt.Errorf("第 %d 行映射需同时填写「客户字段」与「平台标准字段」", i+1)
		}
		if _, dup := out[src]; dup {
			return nil, fmt.Errorf("客户字段重复：%s", src)
		}
		if prev, dup := seenTargets[dst]; dup {
			return nil, fmt.Errorf("平台标准字段重复：%s（%s 与 %s）", dst, prev, src)
		}
		if cosNumericStdField(dst) && unit == "" {
			def := cosStdFieldDefs[dst]
			label := def.Label
			if label == "" {
				label = cosHumanDataFieldLabel(dst)
			}
			hint := "如 分、元、%"
			if def.Unit != "" {
				hint = "平台单位为" + def.Unit + "（源数据若是元/件等请按实际填写）"
			}
			return nil, fmt.Errorf("数值字段「%s」（%s）必须填写单位（%s）", label, src, hint)
		}
		seenTargets[dst] = src
		out[src] = map[string]any{"target": dst, "meaning": meaning, "unit": unit, "transform": nil}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少填写一行完整映射（客户字段 → 平台标准字段）")
	}
	return out, nil
}

// cosMappingPatchFor 以服务端当前完整 config 为底（read-modify-write）生成保存 patch：
// 只原位替换下标 idx 的对象（idx==对象数=新建追加），其余对象深拷贝原样保留
// （顺序 / transform / 未知键都不丢）；目标对象的 field_map 只覆盖 UI 编辑过的字段，
// 未在 UI 出现的 transform/未知键原样保留。后端契约数组整体替换，必须回发完整 objects。
func cosMappingPatchFor(cfg map[string]any, idx int, objType, idField string, rows []cosMappingRow) (map[string]any, error) {
	objType = strings.TrimSpace(objType)
	if objType == "" {
		return nil, fmt.Errorf("对象类型必填")
	}
	ok := false
	for _, t := range cosMappingObjectTypes {
		if t == objType {
			ok = true
			break
		}
	}
	if !ok {
		labels := make([]string, 0, len(cosMappingObjectTypes))
		for _, t := range cosMappingObjectTypes {
			labels = append(labels, cosHumanObjectTypeLabel(t))
		}
		return nil, fmt.Errorf("对象类型只能选择：%s", strings.Join(labels, "、"))
	}
	idField = strings.TrimSpace(idField)
	if idField == "" {
		idField = "id"
	}
	if _, err := cosMappingBuildFieldMap(rows); err != nil {
		return nil, err
	}
	raw, _ := cfg["objects"].([]any)
	objects := make([]any, 0, len(raw)+1)
	for _, it := range raw {
		if m, ok := it.(map[string]any); ok {
			objects = append(objects, cosConfigDeepCopyMap(m))
		} else if it != nil {
			// 非 map 条目（罕见，但 read-modify-write 必须原样保留，不丢未知数据）。
			objects = append(objects, cosConfigDeepCopyAny(it))
		}
	}
	// 编辑下标按「第 idx 个可编辑对象（map 条目）」定位到数组下标；负数/越界=末尾追加。
	targetArr := -1
	seen := 0
	for i, it := range objects {
		if _, ok := it.(map[string]any); ok {
			if seen == idx {
				targetArr = i
				break
			}
			seen++
		}
	}
	if targetArr < 0 {
		targetArr = len(objects)
	}
	var base map[string]any
	if targetArr < len(objects) {
		base, _ = objects[targetArr].(map[string]any)
	} else {
		base = map[string]any{}
	}
	oldFM, _ := base["field_map"].(map[string]any)
	merged := map[string]any{}
	for _, r := range rows {
		src := strings.TrimSpace(r.Source)
		dst := strings.TrimSpace(r.Target)
		meaning := strings.TrimSpace(r.Meaning)
		unit := strings.TrimSpace(r.Unit)
		if src == "" && dst == "" && meaning == "" && unit == "" {
			continue
		}
		entry := map[string]any{
			"target":  dst,
			"meaning": meaning,
			"unit":    unit,
		}
		if prev, ok := oldFM[src].(map[string]any); ok {
			// UI 不展示 transform/未知键：原样保留，round-trip 不丢（yuan_to_cents 等换算不再被置 nil）。
			for k, v := range prev {
				if k == "target" || k == "meaning" || k == "unit" {
					continue
				}
				entry[k] = v
			}
			if _, has := prev["transform"]; !has {
				entry["transform"] = nil
			}
		} else {
			entry["transform"] = nil
		}
		merged[src] = entry
	}
	base["type"] = objType
	base["id_field"] = idField
	base["field_map"] = merged
	if targetArr == len(objects) {
		objects = append(objects, base)
	} else {
		objects[targetArr] = base
	}
	return map[string]any{"objects": objects}, nil
}

// cosConfigDeepCopyAny JSON 往返深拷贝任意值（保真保留非 map 条目；失败原样返回）。
func cosConfigDeepCopyAny(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

// cosConfigVerifyMapping 保存后回读校验：服务端 objects[idx].field_map 必须含每个期望源字段，
// 且 target/meaning/unit 与刚保存的一致（transform 等由后端保真，不比对）。
func cosConfigVerifyMapping(cfg map[string]any, idx int, expected map[string]any) error {
	objs, ok := cfg["objects"].([]any)
	if !ok || idx < 0 || idx >= len(objs) {
		return fmt.Errorf("服务端配置里找不到刚保存的对象（第 %d 个）；刷新后若仍不存在，说明保存未生效", idx+1)
	}
	obj, _ := objs[idx].(map[string]any)
	fm, _ := obj["field_map"].(map[string]any)
	var diffs []string
	for src, want := range expected {
		w, _ := want.(map[string]any)
		got, ok := fm[src].(map[string]any)
		if !ok {
			diffs = append(diffs, fmt.Sprintf("字段 %s 在服务端消失", src))
			continue
		}
		for _, k := range []string{"target", "meaning", "unit"} {
			if cosConfigStr(got[k]) != cosConfigStr(w[k]) {
				diffs = append(diffs, fmt.Sprintf("%s.%s 保存 %q、回读 %q", src, k, cosConfigStr(w[k]), cosConfigStr(got[k])))
			}
		}
	}
	if len(diffs) > 0 {
		return fmt.Errorf("服务端返回与刚才保存的映射不一致（%s）——可能被并发修改，请刷新后重试", strings.Join(diffs, "；"))
	}
	return nil
}

// cosCapabilitiesFromConfig 返回（深拷贝的完整 capabilities 数组、权限编辑行、是否旧格式包装、是否有 objects）。
func cosCapabilitiesFromConfig(cfg map[string]any, pluginID string) (caps []map[string]any, rows []cosCapPermRow, derived, hadObjects bool) {
	_, hadObjects = cosConfigFirstObject(cfg)
	if raw, ok := cfg["capabilities"].([]any); ok && len(raw) > 0 {
		for _, it := range raw {
			if m, ok := it.(map[string]any); ok {
				caps = append(caps, cosConfigDeepCopyMap(m))
			}
		}
	}
	if len(caps) == 0 && hadObjects {
		derived = true
		objs, _ := cfg["objects"].([]any)
		for _, it := range objs {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			otype := strings.TrimSpace(fmt.Sprint(m["type"]))
			if otype == "" || otype == "<nil>" {
				otype = "order"
			}
			idField := strings.TrimSpace(fmt.Sprint(m["id_field"]))
			if idField == "" || idField == "<nil>" {
				idField = "id"
			}
			fm := m["field_map"]
			if fm == nil {
				fm = map[string]any{}
			}
			scope := "tenant"
			if s := strings.TrimSpace(fmt.Sprint(m["read_scope"])); s == "owner_only" {
				scope = "owner_only"
			}
			var sens []any
			if arr, ok := m["sensitive_fields"].([]any); ok {
				sens = arr
			}
			srcURL := ""
			if s := strings.TrimSpace(fmt.Sprint(m["source_url"])); s != "" && s != "<nil>" {
				srcURL = s
			}
			tc := map[string]any{"read_scope": scope}
			if len(sens) > 0 {
				tc["sensitive_fields"] = sens
			}
			impl := map[string]any{"driver": "http", "source_url": srcURL, "id_field": idField, "field_map": fm}
			// 对象级 view/source_path 一并搬进 implementation：view 控制同一响应取哪份行
			// （waylink 父单聚合用，实测盛包 10 对象全部 view=raw），丢它会改变取行行为。
			if v := strings.TrimSpace(fmt.Sprint(m["view"])); v != "" && v != "<nil>" {
				impl["view"] = v
			}
			if v := strings.TrimSpace(fmt.Sprint(m["source_path"])); v != "" && v != "<nil>" {
				impl["source_path"] = v
			}
			caps = append(caps, map[string]any{
				"capability": map[string]any{
					"id": pluginID + "." + otype + ".query", "version": "1.0.0", "domain": "general",
					"object_type": otype, "description": "（旧格式自动包装）", "effects": []any{"read"}, "risk_level": "L1",
				},
				"implementation": impl,
				"tenant_config":  tc,
			})
		}
	}
	for _, c := range caps {
		capObj, _ := c["capability"].(map[string]any)
		id := ""
		if capObj != nil {
			id = strings.TrimSpace(fmt.Sprint(capObj["id"]))
			if id == "<nil>" {
				id = ""
			}
		}
		tc, _ := c["tenant_config"].(map[string]any)
		scope := "tenant"
		sens := []string{}
		if tc != nil {
			if s := strings.TrimSpace(fmt.Sprint(tc["read_scope"])); s == "owner_only" {
				scope = "owner_only"
			}
			if arr, ok := tc["sensitive_fields"].([]any); ok {
				for _, v := range arr {
					if sv := strings.TrimSpace(fmt.Sprint(v)); sv != "" && sv != "<nil>" {
						sens = append(sens, sv)
					}
				}
			}
		}
		rows = append(rows, cosCapPermRow{ID: id, ReadScope: scope, Sensitive: strings.Join(sens, ", ")})
	}
	return caps, rows, derived, hadObjects
}

func cosCapabilitiesPatch(caps []map[string]any, rows []cosCapPermRow, derived, hadObjects bool) (map[string]any, error) {
	if len(caps) == 0 {
		return nil, fmt.Errorf("没有可配置权限的业务能力（先保存字段映射生成能力）")
	}
	out := make([]any, 0, len(caps))
	for i, c := range caps {
		if i >= len(rows) {
			break
		}
		row := rows[i]
		scope := strings.TrimSpace(row.ReadScope)
		if scope != "tenant" && scope != "owner_only" {
			return nil, fmt.Errorf("能力 %s 的可见范围只能选择租户内可见或仅负责人可见", row.ID)
		}
		nc := cosConfigDeepCopyMap(c)
		tc, _ := nc["tenant_config"].(map[string]any)
		if tc == nil {
			tc = map[string]any{}
		}
		tc["read_scope"] = scope
		sens := cosAppCSV(row.Sensitive)
		if len(sens) > 0 {
			arr := make([]any, 0, len(sens))
			for _, s := range sens {
				arr = append(arr, s)
			}
			tc["sensitive_fields"] = arr
		} else {
			delete(tc, "sensitive_fields")
		}
		nc["tenant_config"] = tc
		out = append(out, nc)
	}
	patch := map[string]any{"capabilities": out}
	if derived && hadObjects {
		patch["objects"] = nil
	}
	return patch, nil
}

// cosPermApplyEdits 保存前重读后，把 UI 编辑行按能力 ID 应用到最新能力列表（read-modify-write）：
// 只改 matched 的能力，其余（含别人并发新增/删除的）以服务端最新为准；UI 行在服务端已
// 消失（ID 匹配不到）不复活。返回应用后的完整行列表与真正应用的行（用于保存后回读校验）。
func cosPermApplyEdits(freshRows, edited []cosCapPermRow) ([]cosCapPermRow, []cosCapPermRow) {
	out := append([]cosCapPermRow(nil), freshRows...)
	var applied []cosCapPermRow
	for i := range out {
		for _, e := range edited {
			if e.ID == out[i].ID && (e.ReadScope != out[i].ReadScope || e.Sensitive != out[i].Sensitive) {
				out[i].ReadScope, out[i].Sensitive = e.ReadScope, e.Sensitive
				applied = append(applied, out[i])
				break
			}
		}
	}
	return out, applied
}

// cosConfigVerifyPerm 权限保存后回读校验：只比对本次真正写入的能力（可见范围/敏感字段），
// 其它能力被并发修改不误报。
func cosConfigVerifyPerm(cfg map[string]any, pluginID string, want []cosCapPermRow) error {
	_, rows, _, _ := cosCapabilitiesFromConfig(cfg, pluginID)
	var diffs []string
	for _, w := range want {
		found := false
		for _, r := range rows {
			if r.ID == w.ID {
				found = true
				if r.ReadScope != w.ReadScope || r.Sensitive != w.Sensitive {
					diffs = append(diffs, fmt.Sprintf("%s 可见范围保存 %q、回读 %q；敏感字段保存 %q、回读 %q",
						w.ID, w.ReadScope, r.ReadScope, w.Sensitive, r.Sensitive))
				}
			}
		}
		if !found {
			diffs = append(diffs, fmt.Sprintf("能力 %s 在服务端消失", w.ID))
		}
	}
	if len(diffs) > 0 {
		return fmt.Errorf("服务端返回与刚才保存的权限约束不一致（%s）——可能被并发修改，请刷新后重试", strings.Join(diffs, "；"))
	}
	return nil
}

// ---- 状态/动作 ----

func (a *App) cosConfigCenterEnsure(s *cosPanel) {
	st := cosConfigCenterGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if st.fetching || st.loading {
		return
	}
	if st.plugins != nil && st.tenant == cur && st.err == "" {
		return
	}
	a.cosConfigCenterFetch(s)
}

func (a *App) cosConfigCenterSelectPlugin(s *cosPanel, p *cosConfigPlugin) {
	st := cosConfigCenterGetState()
	st.selected = p.ID
	st.mapObjIdx = 0
	a.cosConfigCenterLoadPlugin(p)
	st.busy, st.confirm, st.note, st.actErr = "", "", "", ""
	st.mapVerify, st.permVerify = nil, nil
}

// cosConfigCenterOpenPlugin 从其他分区（数据源页/应用市场）跳转打开指定插件的
// 映射与权限：状态已加载且同租户时立即选中；否则记 pendingSelect，fetch 完成后
// 优先选它（插件列表为空时按 pendingSelect 兜底，不被默认第一项覆盖）。
func (a *App) cosConfigCenterOpenPlugin(s *cosPanel, pluginID string) {
	st := cosConfigCenterGetState()
	st.pendingSelect = strings.TrimSpace(pluginID)
	cur, _ := cosConsoleDrillTenant(s)
	if st.plugins != nil && st.tenant == cur && st.err == "" {
		if p := cosConfigPluginByID(st.plugins, st.pendingSelect); p != nil {
			st.pendingSelect = ""
			a.cosConfigCenterSelectPlugin(s, p)
		}
	}
	a.cosEnterSection(s, cosSecConfigCenter)
}

func (a *App) cosConfigCenterLoadPlugin(p *cosConfigPlugin) {
	st := cosConfigCenterGetState()
	if p == nil {
		return
	}
	objType, idField, rows := cosMappingFromConfig(p.Config, st.mapObjIdx)
	st.mapObjType, st.mapIDField, st.mapRows = objType, idField, rows
	caps, capRows, derived, hadObjects := cosCapabilitiesFromConfig(p.Config, p.ID)
	st.capRaw, st.capRows, st.capDerived, st.hadObjects = caps, capRows, derived, hadObjects
	st.hadCaps = len(caps) > 0 && !derived
}

func (a *App) cosConfigCenterFetch(s *cosPanel) {
	st := cosConfigCenterGetState()
	if st.fetching {
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		list, err := cosFetchRetry2(func() ([]cosConfigPlugin, error) { return s.client.cosConfigPluginsFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.plugins = cur, err.Error(), nil
				st.mapVerify = nil
				st.permVerify = nil
				return
			}
			if st.tenant != cur {
				st.selected, st.tab, st.busy, st.confirm, st.note, st.actErr = "", "mapping", "", "", "", ""
				st.mapObjIdx, st.mapVerify, st.permVerify = 0, nil, nil
			}
			st.tenant, st.err, st.plugins = cur, "", list
			if st.pendingSelect != "" {
				if p := cosConfigPluginByID(list, st.pendingSelect); p != nil {
					st.selected = st.pendingSelect
				}
				st.pendingSelect = ""
			}
			if st.selected == "" && len(list) > 0 {
				st.selected = list[0].ID
			}
			if p := cosConfigPluginByID(list, st.selected); p != nil {
				a.cosConfigCenterLoadPlugin(p)
			}
			a.cosConfigCenterVerifyAfterFetch(list)
		})
	}()
}

// cosConfigCenterVerifyAfterFetch 保存后回读校验：只比对 UI 编辑过的 target/meaning/unit（映射）
// 与本次真正写入的能力（权限）；插件不在列表（目标租户已切换/插件被删）时不误报；不一致走中文错误块。
func (a *App) cosConfigCenterVerifyAfterFetch(list []cosConfigPlugin) {
	st := cosConfigCenterGetState()
	if st.mapVerify != nil {
		v := st.mapVerify
		st.mapVerify = nil
		p := cosConfigPluginByID(list, v.pluginID)
		if p != nil {
			if err := cosConfigVerifyMapping(p.Config, v.objIdx, v.fieldMap); err != nil {
				st.actErr = "保存回读校验失败：" + err.Error()
				st.note = ""
			}
		}
	}
	if st.permVerify != nil {
		v := st.permVerify
		st.permVerify = nil
		p := cosConfigPluginByID(list, v.pluginID)
		if p != nil {
			if err := cosConfigVerifyPerm(p.Config, v.pluginID, v.rows); err != nil {
				st.actErr = "保存回读校验失败：" + err.Error()
				st.note = ""
			}
		}
	}
}

func (a *App) cosConfigSaveMapping(s *cosPanel) {
	st := cosConfigCenterGetState()
	if st.busy != "" || st.selected == "" {
		return
	}
	pl := cosConfigPluginByID(st.plugins, st.selected)
	if pl == nil {
		st.actErr, st.note = "保存映射失败：找不到所选插件，请刷新后重试", ""
		return
	}
	objCount := cosConfigObjectCount(pl.Config)
	objIdx := st.mapObjIdx
	if objIdx < 0 || objIdx > objCount {
		objIdx = objCount
	}
	// 复制 UI 输入快照（goroutine 期间用户仍可编辑行，避免竞态与半途改值）。
	objType := st.mapObjType
	idField := st.mapIDField
	rows := append([]cosMappingRow(nil), st.mapRows...)
	// 先用当前缓存配置做同步预检：输入错误（行不全/类型非法/重复）就地中文提示，不发请求。
	if _, err := cosMappingPatchFor(pl.Config, objIdx, objType, idField, rows); err != nil {
		st.actErr, st.note = "保存映射失败："+err.Error(), ""
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	pid := st.selected
	st.busy, st.confirm, st.actErr, st.note = "mapping", "", "", ""
	go func() {
		// 保存前重读服务端最新 config，以它为底做 read-modify-write：
		// 避免把别人在两次加载之间改过的其它对象用旧副本盖掉（后端数组整体替换、无按对象写口）。
		freshList, ferr := s.client.cosConfigPluginsFor(cur)
		if ferr != nil && a.cosAuthGone(s, ferr) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		if ferr != nil {
			a.cosMutateState(s, func() {
				st.busy = ""
				st.actErr = "保存映射失败：保存前读取最新配置失败：" + ferr.Error()
			})
			return
		}
		var freshCfg map[string]any
		if freshList != nil {
			if fp := cosConfigPluginByID(freshList, pid); fp != nil {
				freshCfg = fp.Config
			}
		}
		newCount := cosConfigObjectCount(freshCfg)
		newIdx := objIdx
		if newIdx < 0 || newIdx > newCount {
			newIdx = newCount
		}
		patch, err := cosMappingPatchFor(freshCfg, newIdx, objType, idField, rows)
		if err != nil {
			a.cosMutateState(s, func() {
				st.busy = ""
				st.actErr = "保存映射失败：" + err.Error()
			})
			return
		}
		// 记录刚发送的期望值，保存后回读校验（transform/未知键由后端保真，不比对）。
		expectFM := map[string]any{}
		if objs, ok := patch["objects"].([]any); ok && newIdx >= 0 && newIdx < len(objs) {
			if m, ok := objs[newIdx].(map[string]any); ok {
				if fm, ok := m["field_map"].(map[string]any); ok {
					expectFM = cosConfigDeepCopyMap(fm)
				}
			}
		}
		resp, err := s.client.cosConfigPatchFor(cur, pid, patch)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.actErr = "保存映射失败：" + err.Error()
				return
			}
			if resp != nil && resp.ConfigUpdated {
				st.note = "已保存字段映射（仅替换所选对象，其余对象原样保留并写入审计）"
				st.mapVerify = &cosMapVerify{pluginID: pid, objIdx: newIdx, fieldMap: expectFM}
			} else {
				st.note = "映射已保存（内容没有变化）"
			}
			st.confirm = ""
		})
		a.update(func() { a.cosConfigCenterFetch(s) })
	}()
}

func (a *App) cosConfigSavePerm(s *cosPanel) {
	st := cosConfigCenterGetState()
	if st.busy != "" || st.selected == "" {
		return
	}
	// 先用当前缓存配置做同步预检：输入错误（可见范围非法/无能力）就地中文提示，不发请求。
	if _, err := cosCapabilitiesPatch(st.capRaw, st.capRows, st.capDerived, st.hadObjects); err != nil {
		st.actErr, st.note = "保存权限失败："+err.Error(), ""
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	pid := st.selected
	edited := append([]cosCapPermRow(nil), st.capRows...)
	st.busy, st.confirm, st.actErr, st.note = "perm", "", "", ""
	go func() {
		// 保存前重读服务端最新 config（同映射保存）：能力数组整体替换，不用旧快照盖掉并发改动。
		freshList, ferr := s.client.cosConfigPluginsFor(cur)
		if ferr != nil && a.cosAuthGone(s, ferr) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		if ferr != nil {
			a.cosMutateState(s, func() {
				st.busy = ""
				st.actErr = "保存权限失败：保存前读取最新配置失败：" + ferr.Error()
			})
			return
		}
		var freshCfg map[string]any
		if freshList != nil {
			if fp := cosConfigPluginByID(freshList, pid); fp != nil {
				freshCfg = fp.Config
			}
		}
		freshCaps, freshRows, freshDerived, freshHadObjects := cosCapabilitiesFromConfig(freshCfg, pid)
		if len(freshCaps) == 0 {
			a.cosMutateState(s, func() {
				st.busy = ""
				st.actErr = "保存权限失败：服务端当前没有可配置权限的业务能力（先保存字段映射生成能力），请刷新后重试"
			})
			return
		}
		// read-modify-write：把 UI 编辑按能力 ID 应用到最新列表，其余以服务端为准。
		rows, applied := cosPermApplyEdits(freshRows, edited)
		patch, err := cosCapabilitiesPatch(freshCaps, rows, freshDerived, freshHadObjects)
		if err != nil {
			a.cosMutateState(s, func() {
				st.busy = ""
				st.actErr = "保存权限失败：" + err.Error()
			})
			return
		}
		resp, err := s.client.cosConfigPatchFor(cur, pid, patch)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.actErr = "保存权限失败：" + err.Error()
				return
			}
			if resp != nil && resp.ConfigUpdated {
				if len(applied) == 0 && len(edited) > 0 {
					st.note = "已保存权限约束（本次编辑未匹配到服务端能力，可能已被并发修改；已按最新数据刷新，请检查）"
				} else {
					st.note = "已保存权限约束（仅更新所选能力的可见范围/敏感字段，其余原样保留并写入审计）"
					st.permVerify = &cosPermVerify{pluginID: pid, rows: applied}
				}
			} else {
				st.note = "权限约束已保存（内容没有变化）"
			}
			st.confirm = ""
		})
		a.update(func() { a.cosConfigCenterFetch(s) })
	}()
}

// ---- 视图 ----

func (a *App) cosConfigCenterContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosConfigCenterGetState()
	cur, _ := cosConsoleDrillTenant(s)
	if cosConsoleDrillNoTenant(s) {
		// 未选目标租户：不发请求、不报错，中性提示 + 顶部选择器。
		if st.tenant != "" || st.err != "" {
			st.tenant, st.err = "", ""
		}
		cosConsoleDrillEmptyView(c, p)
		return
	}
	if !st.fetching && (st.tenant != cur || (st.plugins == nil && st.err == "")) {
		a.cosConfigCenterFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("cfg-retry")).Shrink(0).OnClick(func() { a.cosConfigCenterFetch(s) })
			})
		})
		return
	}
	if st.plugins == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s) && !cosConsoleMode(s)
	consoleRO := cosConsoleMode(s)
	ui.Column(c.Key("cos-config-center")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "映射与权限 · 字段映射 / 权限约束（保存后写入审计；所有者或运营可改，只读成员仅查看）").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			a.cosAdminGuideLinkButton(c, s, p, "cfg-guide")
			ui.Button(c, "刷新").Key(s.key("cfg-refresh")).Shrink(0).OnClick(func() { a.cosConfigCenterFetch(s) })
		})
		// 插件 chips
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for i := range st.plugins {
				pl := &st.plugins[i]
				label := pl.Name
				if label == "" {
					label = pl.ID
				}
				active := st.selected == pl.ID
				b := ui.ButtonBase(c.Key(s.key("cfg-plugin-"+pl.ID))).Shrink(0).Radius(999).
					Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					a.cosConfigCenterSelectPlugin(s, pl)
				}
			}
		})
		// tabs
		ui.Row(c).FillWidth().Shrink(0).Gap(6).Margin(0, 12, 2, 6).Children(func() {
			for _, tb := range []struct{ id, label string }{{"mapping", "字段映射"}, {"perm", "权限约束"}} {
				active := st.tab == tb.id
				b := ui.ButtonBase(c.Key(s.key("cfg-tab-"+tb.id))).Shrink(0).Radius(999).
					Padding(3.25, 9.75).AlignItems(ui.Center).Label(tb.label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, tb.label).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					st.tab = tb.id
					st.confirm, st.actErr, st.note = "", "", ""
				}
			}
		})
		if st.actErr != "" {
			cosHumanErrorBlock(c, p, "cfg-act-err", st.actErr)
		}
		if st.note != "" && st.actErr == "" {
			ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 0, 0).Wrap()
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				pl := cosConfigPluginByID(st.plugins, st.selected)
				if pl == nil {
					cosEmptyLine(c, p, "没有应用插件。")
					return
				}
				if st.tab == "mapping" {
					a.cosConfigMappingView(c, s, p, st, pl, canWrite, consoleRO)
				} else {
					a.cosConfigPermView(c, s, p, st, pl, canWrite, consoleRO)
				}
			})
		})
	})
}

func (a *App) cosConfigMappingView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosConfigCenterState, pl *cosConfigPlugin, canWrite, consoleRO bool) {
	plLabel := strings.TrimSpace(pl.Name)
	if plLabel == "" {
		plLabel = pl.ID
	}
	ui.Text(c, "字段映射（当前插件 "+plLabel+"；保存时仅替换所选对象的字段映射，其余对象原样保留）").
		FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	objCount := cosConfigObjectCount(pl.Config)
	curObjLabel := fmt.Sprintf("新建对象（追加第 %d 个）", objCount+1)
	if st.mapObjIdx >= 0 && st.mapObjIdx < objCount {
		curObjLabel = cosConfigObjectLabelAt(pl.Config, st.mapObjIdx)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.PopoverMenuButton(c, "编辑对象："+curObjLabel, func(m *ui.Menu) {
			for i := 0; i < objCount; i++ {
				label := cosConfigObjectLabelAt(pl.Config, i)
				if m.Item(label).Checked(st.mapObjIdx == i).Chosen() {
					st.mapObjIdx = i
					objType, idField, rows := cosMappingFromConfig(pl.Config, i)
					st.mapObjType, st.mapIDField, st.mapRows = objType, idField, rows
					st.confirm, st.actErr, st.note = "", "", ""
				}
			}
			if m.Item(fmt.Sprintf("＋ 新建对象（追加第 %d 个）", objCount+1)).Checked(st.mapObjIdx == objCount).Chosen() {
				st.mapObjIdx = objCount
				st.mapObjType, st.mapIDField, st.mapRows = "order", "id", nil
				st.confirm, st.actErr, st.note = "", "", ""
			}
		})
		ui.PopoverMenuButton(c, "对象类型："+cosHumanObjectTypeLabel(st.mapObjType), func(m *ui.Menu) {
			for _, t := range cosMappingObjectTypes {
				if m.Item(cosHumanObjectTypeLabel(t)).Checked(st.mapObjType == t).Chosen() {
					st.mapObjType = t
					st.confirm = ""
				}
			}
		})
		ui.TextInput(c.Key(s.key("cfg-map-idfield")), &st.mapIDField).Width(150).Placeholder("主键字段（业务唯一标识）")
	})
	ui.Text(c, "字段映射表（客户字段 → 平台标准字段；可点 ▾ 从该对象类型的标准字段词典里选，也可手输；金额、余额、电量等数值字段必须填单位）").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 4, 0).Wrap()
	if len(st.mapRows) == 0 {
		ui.Text(c, "还没有字段映射行。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	for i := range st.mapRows {
		ii := i
		row := &st.mapRows[ii]
		ui.Column(c.Key(fmt.Sprintf("cfg-map-row-%d", ii))).FillWidth().Padding(7).Margin(0, 0, 5, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.TextInput(c.Key(s.key(fmt.Sprintf("cfg-map-src-%d", ii))), &row.Source).Grow(1).MinWidth(0).Placeholder("客户字段（源）")
				ui.Text(c, "→").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.TextInput(c.Key(s.key(fmt.Sprintf("cfg-map-dst-%d", ii))), &row.Target).Grow(1).MinWidth(0).Placeholder("平台标准字段")
				if canWrite {
					ui.PopoverMenuButton(c, "▾", func(m *ui.Menu) {
						fields := cosStdFieldsByType[st.mapObjType]
						if len(fields) == 0 {
							m.Item("（该对象类型暂无标准字段词典，请手输）").Disabled(true)
							return
						}
						for _, f := range fields {
							def := cosStdFieldDefs[f]
							label := f
							if def.Label != "" && def.Label != f {
								label += " · " + def.Label
							}
							if cosNumericStdField(f) {
								label += "（数值·需单位）"
							}
							usedElsewhere := false
							for j := range st.mapRows {
								if j != ii && st.mapRows[j].Target == f {
									usedElsewhere = true
									break
								}
							}
							if m.Item(label).Disabled(usedElsewhere).Chosen() {
								row.Target = f
								if row.Meaning == "" && def.Label != "" {
									row.Meaning = def.Label
								}
								st.confirm = ""
							}
						}
					})
				}
				ui.TextInput(c.Key(s.key(fmt.Sprintf("cfg-map-mean-%d", ii))), &row.Meaning).Grow(1).MinWidth(0).Placeholder("含义")
				ui.TextInput(c.Key(s.key(fmt.Sprintf("cfg-map-unit-%d", ii))), &row.Unit).Width(90).Placeholder("单位")
				if canWrite {
					ui.Button(c, "删").Key(s.key(fmt.Sprintf("cfg-map-del-%d", ii))).Shrink(0).OnClick(func() {
						st.mapRows = append(st.mapRows[:ii], st.mapRows[ii+1:]...)
						st.confirm = ""
					})
				}
			})
		})
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Button(c, "＋加一行映射").Key(s.key("cfg-map-add")).Shrink(0).OnClick(func() {
				st.mapRows = append(st.mapRows, cosMappingRow{})
				st.confirm = ""
			})
			ui.Box(c).Grow(1)
			if st.busy == "mapping" {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.confirm == "mapping" {
				scope := fmt.Sprintf("仅替换「%s」的字段映射（其余 %d 个对象原样保留）", curObjLabel, objCount-1)
				if st.mapObjIdx >= objCount {
					scope = fmt.Sprintf("新增第 %d 个对象（现有 %d 个对象原样保留）", objCount+1, objCount)
				}
				ui.Text(c, "确认保存映射？"+scope+"并写入审计。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("cfg-map-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认保存").Key(s.key("cfg-map-ok")).Shrink(0).OnClick(func() { a.cosConfigSaveMapping(s) })
			} else {
				ui.Button(c, "保存映射").Key(s.key("cfg-map-save")).Shrink(0).OnClick(func() {
					if _, err := cosMappingPatchFor(pl.Config, st.mapObjIdx, st.mapObjType, st.mapIDField, st.mapRows); err != nil {
						st.actErr, st.note = "保存映射失败："+err.Error(), ""
						return
					}
					st.actErr, st.note, st.confirm = "", "", "mapping"
				})
			}
		})
	} else if consoleRO {
		ui.Text(c, "控制台模式为只读：目标租户的映射需用该租户的运营或所有者账号登录后修改。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	} else {
		ui.Text(c, "当前角色只读：映射修改需所有者或运营操作。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	}
}

func (a *App) cosConfigPermView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosConfigCenterState, pl *cosConfigPlugin, canWrite, consoleRO bool) {
	plLabel := strings.TrimSpace(pl.Name)
	if plLabel == "" {
		plLabel = pl.ID
	}
	ui.Text(c, "权限约束（谁能看这些数据 / 敏感字段）· 插件 "+plLabel).
		FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	if st.capDerived {
		ui.Text(c, "旧格式：当前只配置了字段映射，还没有权限约束；保存时会自动升级为新的权限约束格式（字段映射会并入能力声明，不会丢）。").
			FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
	}
	ui.Text(c, "保存时只更新你改过的能力（可见范围/敏感字段），其余能力以服务端最新为准；已脱敏保存的占位内容会原样跳过。").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0).Wrap()
	if len(st.capRaw) == 0 {
		ui.Text(c, "还没有业务能力声明（先保存字段映射生成能力）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	for i := range st.capRaw {
		ii := i
		capMap := st.capRaw[ii]
		capObj, _ := capMap["capability"].(map[string]any)
		impl, _ := capMap["implementation"].(map[string]any)
		id := "(未命名)"
		version, domain, otype, risk, desc := "", "", "", "", ""
		if capObj != nil {
			if s := strings.TrimSpace(fmt.Sprint(capObj["id"])); s != "" && s != "<nil>" {
				id = s
			}
			version = cosConfigStr(capObj["version"])
			domain = cosConfigStr(capObj["domain"])
			otype = cosConfigStr(capObj["object_type"])
			risk = cosConfigStr(capObj["risk_level"])
			desc = cosConfigStr(capObj["description"])
		}
		fmCount := 0
		if impl != nil {
			if fm, ok := impl["field_map"].(map[string]any); ok {
				fmCount = len(fm)
			}
		}
		scope := "tenant"
		if ii < len(st.capRows) {
			scope = st.capRows[ii].ReadScope
		}
		ui.Column(c.Key("cfg-cap-"+fmt.Sprintf("%d", ii))).FillWidth().Padding(9).Margin(0, 0, 6, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, id).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				g2Badge(c, "v"+orDash(version), p.MutedForeground, ui.Color{}, p.Border)
				if domain != "" {
					g2Badge(c, cosHumanDomainLabel(domain), p.MutedForeground, ui.Color{}, p.Border)
				}
				if risk != "" {
					g2Badge(c, cosHumanRiskLevelLabel(risk), p.MutedForeground, ui.Color{}, p.Border)
				}
				if otype != "" {
					g2Badge(c, cosHumanObjectTypeLabel(otype), p.MutedForeground, ui.Color{}, p.Border)
				}
				if scope == "owner_only" {
					g2Badge(c, "仅负责人可见", cvIndAmber(p), ui.Color{}, p.Border)
				} else {
					g2Badge(c, "租户内可见", cosIndGreen(p), ui.Color{}, p.Border)
				}
			})
			meta := fmt.Sprintf("映射 %d 个字段", fmCount)
			if desc != "" {
				if s, _ := cosHumanDetailSummary(desc); s != "" {
					meta += " · " + s
				}
			}
			ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if !canWrite || len(st.capRows) <= ii {
				return
			}
			row := &st.capRows[ii]
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.PopoverMenuButton(c, func() string {
					if row.ReadScope == "owner_only" {
						return "仅负责人可见"
					}
					return "租户内可见（默认）"
				}(), func(m *ui.Menu) {
					if m.Item("改为 租户内可见（默认）").Checked(row.ReadScope != "owner_only").Chosen() {
						row.ReadScope = "tenant"
						st.confirm = ""
					}
					if m.Item("改为 仅负责人可见").Checked(row.ReadScope == "owner_only").Chosen() {
						row.ReadScope = "owner_only"
						st.confirm = ""
					}
				})
				ui.TextInput(c.Key(s.key(fmt.Sprintf("cfg-cap-sens-%d", ii))), &row.Sensitive).Grow(1).MinWidth(0).Placeholder("敏感字段（逗号分隔，填写客户字段名）")
			})
		})
	}
	if canWrite {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
			ui.Box(c).Grow(1)
			if st.busy == "perm" {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.confirm == "perm" {
				ui.Text(c, "确认保存权限约束？仅更新所选能力的可见范围与敏感字段（其余能力原样保留）并写入审计。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("cfg-perm-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认保存").Key(s.key("cfg-perm-ok")).Shrink(0).OnClick(func() { a.cosConfigSavePerm(s) })
			} else {
				ui.Button(c, "保存权限").Key(s.key("cfg-perm-save")).Shrink(0).OnClick(func() {
					if _, err := cosCapabilitiesPatch(st.capRaw, st.capRows, st.capDerived, st.hadObjects); err != nil {
						st.actErr, st.note = "保存权限失败："+err.Error(), ""
						return
					}
					st.actErr, st.note, st.confirm = "", "", "perm"
				})
			}
		})
	} else if consoleRO {
		ui.Text(c, "控制台模式为只读：目标租户的权限约束需用该租户的运营或所有者账号登录后修改。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	} else {
		ui.Text(c, "当前角色只读：权限约束修改需所有者或运营操作。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	}
}

func cosConfigStr(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "<nil>" {
		return ""
	}
	return s
}
