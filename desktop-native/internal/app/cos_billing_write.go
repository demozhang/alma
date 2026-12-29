package app

// 计费规则编辑（P2，批4 平台写代理）：
//   PUT /platform/billing-rules/{rule_id}          全量字段（旧 console bodyForRule 同字段）
//   PUT /platform/customer-pricing-rules/{rule_id} 全量字段（旧 console bodyForCpr 同字段）
// 数据来自 GET /reconcile/billing-rules/sources 的 sources[].items；owner/ops、二次确认、写审计。
// EDIP pricing-rules：仅 source_table=v2 可改（PUT /reconcile/billing-rules/edip/{id}），
// ETL 规则只读；EDIP 独立结构化编辑表单在下一步补齐，本页先展示并提示只读。

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosBillingWriteState struct {
	kind    string // billing-rules | customer-pricing-rules
	ruleID  string
	fields  map[string]string
	ptrs    map[string]*string
	enabled bool
	busy    string
	confirm string
	note    string
	err     string
}

func (st *cosBillingWriteState) fieldPtr(k string) *string {
	if st.ptrs == nil {
		st.ptrs = map[string]*string{}
	}
	if st.ptrs[k] == nil {
		v := st.fields[k]
		st.ptrs[k] = &v
	}
	return st.ptrs[k]
}

func (st *cosBillingWriteState) syncFields() {
	if st.fields == nil {
		st.fields = map[string]string{}
	}
	for k, p := range st.ptrs {
		if p != nil {
			st.fields[k] = *p
		}
	}
}

var cosBillingWriteSt *cosBillingWriteState

func cosBillingWriteGetState() *cosBillingWriteState {
	if cosBillingWriteSt == nil {
		cosBillingWriteSt = &cosBillingWriteState{}
	}
	return cosBillingWriteSt
}

func cosBillingStr(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		s := strings.TrimSpace(fmt.Sprint(v))
		if s == "<nil>" {
			return ""
		}
		return s
	}
}

func cosBillingD10(s string) any {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	if len(t) > 10 {
		return t[:10]
	}
	return t
}

func cosBillingID(m map[string]any) string { return cosBillingStr(m, "id") }

func cosBillingRuleTitle(m map[string]any) string {
	for _, k := range []string{"name", "code", "rule_name"} {
		if s := cosBillingStr(m, k); s != "" {
			return s
		}
	}
	if id := cosBillingID(m); id != "" {
		return "#" + id
	}
	return "未命名规则"
}

func cosBillingRuleSummary(m map[string]any, kind string) string {
	parts := []string{}
	if kind == "billing-rules" {
		parts = append(parts, "类型="+orDash(cosBillingStr(m, "rule_type")))
		for _, k := range []string{"uv_model_code", "flat_monthly_yuan", "per_km_yuan", "per_km_base_yuan", "per_km_base_km", "per_piece_yuan", "per_day_yuan", "effective_from", "effective_to"} {
			if s := cosBillingStr(m, k); s != "" {
				parts = append(parts, k+"="+s)
			}
		}
	} else if kind == "customer-pricing-rules" {
		parts = append(parts, "客户="+orDash(cosBillingStr(m, "customer_id")), "mode="+orDash(cosBillingStr(m, "mode")), "enabled="+orDash(cosBillingStr(m, "enabled")))
		for _, k := range []string{"base_fare_yuan", "base_km", "per_km_yuan", "per_piece_yuan", "per_day_yuan", "per_month_yuan", "region", "priority", "effective_from", "effective_to"} {
			if s := cosBillingStr(m, k); s != "" {
				parts = append(parts, k+"="+s)
			}
		}
	} else {
		for _, k := range []string{"scope", "rule_type", "source_table", "enabled", "effective_from", "effective_to"} {
			if s := cosBillingStr(m, k); s != "" {
				parts = append(parts, k+"="+s)
			}
		}
	}
	return strings.Join(parts, " · ")
}

func cosBillingParseFloat(s, field string) (float64, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, fmt.Errorf("%s 需为数字", field)
	}
	return v, nil
}

func cosBillingParseInt(s, field string) (int, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, nil
	}
	v, err := strconv.Atoi(t)
	if err != nil {
		return 0, fmt.Errorf("%s 需为整数", field)
	}
	return v, nil
}

// cosBillingRuleBody 生成 PUT /platform/billing-rules/{id} 全量 body。
func cosBillingRuleBody(fields map[string]string) (map[string]any, error) {
	name := strings.TrimSpace(fields["name"])
	if name == "" {
		return nil, fmt.Errorf("规则名称必填")
	}
	rt := strings.TrimSpace(fields["rule_type"])
	if rt == "" {
		rt = "per_km"
	}
	nums := map[string]float64{}
	for _, k := range []string{"flat_monthly_yuan", "per_km_yuan", "per_km_base_yuan", "per_km_base_km", "per_piece_yuan", "per_day_yuan"} {
		v, err := cosBillingParseFloat(fields[k], k)
		if err != nil {
			return nil, err
		}
		nums[k] = v
	}
	return map[string]any{
		"name": name, "rule_type": rt, "uv_model_code": strings.TrimSpace(fields["uv_model_code"]),
		"flat_monthly_yuan": nums["flat_monthly_yuan"], "per_km_yuan": nums["per_km_yuan"],
		"per_km_base_yuan": nums["per_km_base_yuan"], "per_km_base_km": nums["per_km_base_km"],
		"per_piece_yuan": nums["per_piece_yuan"], "per_day_yuan": nums["per_day_yuan"],
		"effective_from": cosBillingD10(fields["effective_from"]), "effective_to": cosBillingD10(fields["effective_to"]),
	}, nil
}

// cosBillingCprBody 生成 PUT /platform/customer-pricing-rules/{id} 全量 body。
func cosBillingCprBody(item map[string]any, fields map[string]string, enabled bool) (map[string]any, error) {
	cid := strings.TrimSpace(cosBillingStr(item, "customer_id"))
	if strings.TrimSpace(fields["customer_id"]) != "" {
		cid = strings.TrimSpace(fields["customer_id"])
	}
	if cid == "" {
		return nil, fmt.Errorf("customer_id 缺失")
	}
	nums := map[string]float64{}
	for _, k := range []string{"base_fare_yuan", "base_km", "per_km_yuan", "per_piece_yuan", "per_day_yuan", "per_month_yuan", "safety_fee_per_car_day", "employee_incentive_pct"} {
		v, err := cosBillingParseFloat(fields[k], k)
		if err != nil {
			return nil, err
		}
		nums[k] = v
	}
	prio, err := cosBillingParseInt(fields["priority"], "priority")
	if err != nil {
		return nil, err
	}
	var cidVal any = cid
	if n, err := strconv.Atoi(cid); err == nil {
		cidVal = n
	}
	return map[string]any{
		"customer_id": cidVal, "name": strings.TrimSpace(fields["name"]),
		"order_type": strings.TrimSpace(fields["order_type"]), "route_pattern": strings.TrimSpace(fields["route_pattern"]),
		"mode":           strings.TrimSpace(fields["mode"]),
		"base_fare_yuan": nums["base_fare_yuan"], "base_km": nums["base_km"], "per_km_yuan": nums["per_km_yuan"],
		"per_piece_yuan": nums["per_piece_yuan"], "per_day_yuan": nums["per_day_yuan"], "per_month_yuan": nums["per_month_yuan"],
		"safety_fee_per_car_day": nums["safety_fee_per_car_day"], "uv_model_code": strings.TrimSpace(fields["uv_model_code"]),
		"region": strings.TrimSpace(fields["region"]), "priority": prio, "employee_incentive_pct": nums["employee_incentive_pct"],
		"effective_from": cosBillingD10(fields["effective_from"]), "effective_to": cosBillingD10(fields["effective_to"]),
		"enabled": enabled, "remark": strings.TrimSpace(fields["remark"]),
	}, nil
}

// cosEdipBody 生成 PUT /reconcile/billing-rules/edip/{id}（仅 source_table=v2）。
func cosEdipBody(item map[string]any, fields map[string]string, enabled bool) (map[string]any, error) {
	ef := strings.TrimSpace(fields["effective_from"])
	if ef == "" {
		return nil, fmt.Errorf("effective_from（生效开始 YYYY-MM-DD）必填")
	}
	scope := strings.TrimSpace(fields["scope"])
	if scope == "" {
		return nil, fmt.Errorf("scope 必填")
	}
	cid := strings.TrimSpace(fields["customer_id"])
	if scope == "customer" && cid == "" {
		return nil, fmt.Errorf("scope=customer 时必须填 customer_id")
	}
	if scope == "vehicle" && strings.TrimSpace(fields["vehicle_code"]) == "" {
		return nil, fmt.Errorf("scope=vehicle 时必须填 vehicle_code")
	}
	var cidVal any = nil
	if cid != "" {
		if n, err := strconv.Atoi(cid); err == nil {
			cidVal = n
		} else {
			cidVal = cid
		}
	}
	nums := map[string]float64{}
	for _, k := range []string{"base_fare_yuan", "base_km", "per_km_yuan", "per_piece_yuan", "per_day_yuan", "per_month_yuan", "safety_fee_per_car_day", "employee_incentive_pct"} {
		v, err := cosBillingParseFloat(fields[k], k)
		if err != nil {
			return nil, err
		}
		nums[k] = v
	}
	prio, err := cosBillingParseInt(fields["priority"], "priority")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"scope": scope, "rule_type": strings.TrimSpace(fields["rule_type"]),
		"customer_id": cidVal, "vehicle_code": strings.TrimSpace(fields["vehicle_code"]),
		"vehicle_brand": strings.TrimSpace(fields["vehicle_brand"]), "vehicle_model": strings.TrimSpace(fields["vehicle_model"]),
		"route_code": strings.TrimSpace(fields["route_code"]), "route_pattern": strings.TrimSpace(fields["route_pattern"]),
		"region_code": strings.TrimSpace(fields["region_code"]), "uv_model_code": strings.TrimSpace(fields["uv_model_code"]),
		"order_type": strings.TrimSpace(fields["order_type"]), "task_code": strings.TrimSpace(fields["task_code"]),
		"base_fare_yuan": nums["base_fare_yuan"], "base_km": nums["base_km"], "per_km_yuan": nums["per_km_yuan"],
		"per_piece_yuan": nums["per_piece_yuan"], "per_day_yuan": nums["per_day_yuan"], "per_month_yuan": nums["per_month_yuan"],
		"safety_fee_per_car_day": nums["safety_fee_per_car_day"], "employee_incentive_pct": nums["employee_incentive_pct"],
		"tiers_json": item["tiers_json"], "components_json": item["components_json"],
		"enabled": enabled, "effective_from": ef, "effective_to": cosBillingD10(fields["effective_to"]),
		"priority": prio, "notes": strings.TrimSpace(fields["notes"]),
	}, nil
}

func (c *cosClient) cosBillingPutFor(tenant, path string, body map[string]any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.cosJSONDoFor(tenant, "PUT", path, raw, nil, 60*time.Second)
}

func cosBillingEditFieldsFromItem(m map[string]any, kind string) map[string]string {
	keys := []string{"name", "rule_type", "uv_model_code", "flat_monthly_yuan", "per_km_yuan", "per_km_base_yuan", "per_km_base_km", "per_piece_yuan", "per_day_yuan", "effective_from", "effective_to"}
	if kind == "customer-pricing-rules" {
		keys = []string{"customer_id", "name", "order_type", "route_pattern", "mode", "base_fare_yuan", "base_km", "per_km_yuan", "per_piece_yuan", "per_day_yuan", "per_month_yuan", "safety_fee_per_car_day", "uv_model_code", "region", "priority", "employee_incentive_pct", "effective_from", "effective_to", "enabled", "remark"}
	}
	if kind == "edip-pricing-rules" {
		keys = []string{"scope", "rule_type", "customer_id", "vehicle_code", "vehicle_brand", "vehicle_model", "route_code", "route_pattern", "region_code", "uv_model_code", "order_type", "task_code", "base_fare_yuan", "base_km", "per_km_yuan", "per_piece_yuan", "per_day_yuan", "per_month_yuan", "safety_fee_per_car_day", "employee_incentive_pct", "enabled", "effective_from", "effective_to", "priority", "notes"}
	}
	out := map[string]string{}
	for _, k := range keys {
		v := cosBillingStr(m, k)
		if len(v) > 10 && strings.HasSuffix(k, "_from") || len(v) > 10 && strings.HasSuffix(k, "_to") {
			v = v[:10]
		}
		out[k] = v
	}
	return out
}

func (a *App) cosBillingEditOpen(m map[string]any, kind string) {
	st := cosBillingWriteGetState()
	st.kind, st.ruleID = kind, cosBillingID(m)
	st.fields = cosBillingEditFieldsFromItem(m, kind)
	st.ptrs = nil
	st.enabled = cosBillingStr(m, "enabled") == "true"
	st.confirm, st.err, st.note = "", "", ""
}

func (a *App) cosBillingSave(s *cosPanel, item map[string]any) {
	st := cosBillingWriteGetState()
	if st.busy != "" || st.kind == "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	var path string
	var body map[string]any
	var err error
	if st.kind == "billing-rules" {
		path = "/platform/billing-rules/" + st.ruleID
		body, err = cosBillingRuleBody(st.fields)
	} else if st.kind == "edip-pricing-rules" {
		path = "/reconcile/billing-rules/edip/" + st.ruleID
		body, err = cosEdipBody(item, st.fields, st.enabled)
	} else {
		path = "/platform/customer-pricing-rules/" + st.ruleID
		body, err = cosBillingCprBody(item, st.fields, st.enabled)
	}
	if err != nil {
		st.err, st.note = "保存失败："+err.Error(), ""
		return
	}
	kind, rid := st.kind, st.ruleID
	st.busy, st.confirm, st.err, st.note = "save", "", "", ""
	go func() {
		err := s.client.cosBillingPutFor(cur, path, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.err = "保存失败：" + err.Error()
				return
			}
			st.note = "已保存 " + kind + " #" + rid + "（全量字段 PUT，写审计）"
			st.kind, st.ruleID, st.fields = "", "", nil
		})
		a.update(func() { a.cosbillingFetch(s) })
	}()
}

func (a *App) cosBillingToggle(s *cosPanel, item map[string]any, kind string) {
	st := cosBillingWriteGetState()
	if st.busy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	rid := cosBillingID(item)
	var path string
	var body map[string]any
	var err error
	label := ""
	if kind == "billing-rules" {
		fields := cosBillingEditFieldsFromItem(item, kind)
		to := strings.TrimSpace(fields["effective_to"])
		from := strings.TrimSpace(fields["effective_from"])
		today := cosOpsToday()
		yesterday := time.Now().In(time.FixedZone("CST", 8*3600)).AddDate(0, 0, -1).Format("2006-01-02")
		if to != "" && to < today {
			// 已停止 → 重新生效
			fields["effective_to"] = ""
			if from == "" || from > today {
				fields["effective_from"] = today
			}
			label = "让计费规则重新生效"
		} else {
			stop := yesterday
			if from != "" && stop < from {
				stop = from
			}
			fields["effective_to"] = stop
			label = "停止计费规则（生效结束=" + stop + "）"
		}
		body, err = cosBillingRuleBody(fields)
		path = "/platform/billing-rules/" + rid
	} else {
		fields := cosBillingEditFieldsFromItem(item, kind)
		next := !(cosBillingStr(item, "enabled") == "true")
		if next {
			label = "启用客户计费规则"
		} else {
			label = "停用客户计费规则"
		}
		body, err = cosBillingCprBody(item, fields, next)
		path = "/platform/customer-pricing-rules/" + rid
	}
	if err != nil {
		st.err, st.note = "操作失败："+err.Error(), ""
		return
	}
	st.busy, st.err, st.note = "toggle", "", ""
	go func() {
		err := s.client.cosBillingPutFor(cur, path, body)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if err != nil {
				st.err = "操作失败：" + err.Error()
				return
			}
			st.note = "已执行：" + label + "（写审计）"
		})
		a.update(func() { a.cosbillingFetch(s) })
	}()
}

func cosBillingFieldsView(c *ui.Context, s *cosPanel, p *theme.Palette, kind string, st *cosBillingWriteState) {
	if kind == "edip-pricing-rules" {
		ui.Text(c, "EDIP 定价规则（PUT /reconcile/billing-rules/edip/{id}；写入将重算受影响任务；仅 source_table=v2）").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		row3 := func(a, b, cc string) {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("edip-edit-"+a)), st.fieldPtr(a)).Grow(1).MinWidth(0).Placeholder(a)
				ui.TextInput(c.Key(s.key("edip-edit-"+b)), st.fieldPtr(b)).Grow(1).MinWidth(0).Placeholder(b)
				if cc != "" {
					ui.TextInput(c.Key(s.key("edip-edit-"+cc)), st.fieldPtr(cc)).Grow(1).MinWidth(0).Placeholder(cc)
				}
			})
		}
		row3("scope", "rule_type", "effective_from")
		row3("effective_to", "customer_id", "vehicle_code")
		row3("vehicle_brand", "vehicle_model", "route_code")
		row3("route_pattern", "region_code", "uv_model_code")
		row3("order_type", "task_code", "priority")
		row3("base_fare_yuan", "base_km", "per_km_yuan")
		row3("per_piece_yuan", "per_day_yuan", "per_month_yuan")
		row3("safety_fee_per_car_day", "employee_incentive_pct", "notes")
		return
	}
	ui.TextInput(c.Key(s.key("bill-edit-name")), st.fieldPtr("name")).FillWidth().Margin(4, 0, 0, 0).Placeholder("规则名称（必填）")
	if kind == "billing-rules" {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("bill-edit-type")), st.fieldPtr("rule_type")).Width(130).Placeholder("rule_type")
			ui.TextInput(c.Key(s.key("bill-edit-model")), st.fieldPtr("uv_model_code")).Grow(1).MinWidth(0).Placeholder("uv_model_code（空=通用）")
		})
		for _, f := range []struct{ key, ph string }{{"flat_monthly_yuan", "固定月租（元）"}, {"per_km_yuan", "每公里（元）"}, {"per_km_base_yuan", "起步价（元）"}, {"per_km_base_km", "起步含公里"}, {"per_piece_yuan", "每件（元）"}, {"per_day_yuan", "每天（元）"}} {
			ui.TextInput(c.Key(s.key("bill-edit-"+f.key)), st.fieldPtr(f.key)).FillWidth().Margin(3, 0, 0, 0).Placeholder(f.ph + "（" + f.key + "）")
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("bill-edit-from")), st.fieldPtr("effective_from")).Grow(1).MinWidth(0).Placeholder("effective_from YYYY-MM-DD")
			ui.TextInput(c.Key(s.key("bill-edit-to")), st.fieldPtr("effective_to")).Grow(1).MinWidth(0).Placeholder("effective_to（空=长期）")
		})
		return
	}
	ioRow := func(k1, k2, k3 string) {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("bill-edit-"+k1)), st.fieldPtr(k1)).Grow(1).MinWidth(0).Placeholder(k1)
			ui.TextInput(c.Key(s.key("bill-edit-"+k2)), st.fieldPtr(k2)).Grow(1).MinWidth(0).Placeholder(k2)
			if k3 != "" {
				ui.TextInput(c.Key(s.key("bill-edit-"+k3)), st.fieldPtr(k3)).Grow(1).MinWidth(0).Placeholder(k3)
			}
		})
	}
	ioRow("mode", "uv_model_code", "region")
	ioRow("base_fare_yuan", "base_km", "per_km_yuan")
	ioRow("per_piece_yuan", "per_day_yuan", "per_month_yuan")
	ioRow("safety_fee_per_car_day", "priority", "employee_incentive_pct")
	ioRow("effective_from", "effective_to", "remark")
	ui.Text(c, "order_type="+orDash(st.fields["order_type"])+" · route_pattern="+orDash(st.fields["route_pattern"])+" · customer_id="+orDash(st.fields["customer_id"])+"（保留原值）").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
}

func (a *App) cosBillingRulesSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosbillingState, sources []cosBillingSource) {
	if len(sources) == 0 {
		return
	}
	canWrite := cosRoleCanManageConsole(s)
	ws := cosBillingWriteGetState()
	ui.Text(c, "计费规则明细（车辆计费规则 / 客户计费规则可编辑与启停；EDIP 规则按来源展示）").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 4, 0).Wrap()
	if ws.err != "" {
		ui.Text(c, ws.err).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
	}
	if ws.note != "" && ws.err == "" {
		ui.Text(c, ws.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(2, 0, 0, 0).Wrap()
	}
	shown := 0
	for _, src := range sources {
		kind := strings.TrimSpace(src.Kind)
		if kind == "" {
			kind = strings.TrimSpace(src.ID)
		}
		if len(src.Items) == 0 {
			continue
		}
		ui.Text(c, fmt.Sprintf("%s（%s · %d 条）", src.Label, kind, len(src.Items))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 4, 0)
		for _, it := range src.Items {
			shown++
			if shown > 120 {
				break
			}
			rid := cosBillingID(it)
			ui.Column(c.Key("bill-rule-"+kind+"-"+rid)).FillWidth().Padding(8).Margin(0, 0, 5, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, cosBillingRuleTitle(it)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
					ui.Text(c, "#"+rid).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				})
				ui.Text(c, cosBillingRuleSummary(it, kind)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				if kind == "edip-pricing-rules" {
					if cosBillingStr(it, "source_table") == "v2" {
						ui.Text(c, "EDIP v2 规则：可编辑（写入将重算受影响任务）；ETL 同步规则只读。").FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
					} else {
						ui.Text(c, "ETL 同步规则（"+orDash(cosBillingStr(it, "source_table"))+"）只读：请到原平台修改后重跑 ETL。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						return
					}
				}
				if !canWrite {
					return
				}
				if ws.kind == kind && ws.ruleID == rid {
					ui.Column(c.Key("bill-edit-box")).FillWidth().Padding(8).Margin(4, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
						ui.Text(c, "编辑 "+kind+" #"+rid+"（PUT 全量字段；写审计）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
						cosBillingFieldsView(c, s, p, kind, ws)
						if kind == "customer-pricing-rules" {
							ui.PopoverMenuButton(c, func() string {
								if ws.enabled {
									return "启用=true"
								}
								return "启用=false"
							}(), func(m *ui.Menu) {
								if m.Item("启用=true").Checked(ws.enabled).Chosen() {
									ws.enabled = true
									ws.confirm = ""
								}
								if m.Item("启用=false").Checked(!ws.enabled).Chosen() {
									ws.enabled = false
									ws.confirm = ""
								}
							})
						}
						if ws.err != "" {
							ui.Text(c, ws.err).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
						}
						ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Button(c, "收起").Key(s.key("bill-edit-close")).Shrink(0).OnClick(func() { ws.kind, ws.ruleID, ws.fields, ws.confirm, ws.err = "", "", nil, "", "" })
							ui.Box(c).Grow(1)
							if ws.busy == "save" {
								ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
							} else if ws.confirm == "save" {
								confirmHint := "确认保存并写审计？"
								if kind == "edip-pricing-rules" {
									confirmHint = "确认保存 EDIP 定价规则？将写入 EDIP 并重算受影响任务。"
								}
								ui.Text(c, confirmHint).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
								ui.Button(c, "取消").Key(s.key("bill-edit-cancel")).Shrink(0).OnClick(func() { ws.confirm = "" })
								ui.Button(c, "确认保存").Key(s.key("bill-edit-ok")).Shrink(0).OnClick(func() { a.cosBillingSave(s, it) })
							} else {
								ui.Button(c, "保存").Key(s.key("bill-edit-save")).Shrink(0).OnClick(func() {
									ws.syncFields()
									ws.err, ws.note = "", ""
									if kind == "billing-rules" {
										if _, err := cosBillingRuleBody(ws.fields); err != nil {
											ws.err = "保存失败：" + err.Error()
											return
										}
									} else {
										if _, err := cosBillingCprBody(it, ws.fields, ws.enabled); err != nil {
											ws.err = "保存失败：" + err.Error()
											return
										}
									}
									ws.confirm = "save"
								})
							}
						})
					})
				} else if kind == "billing-rules" || kind == "customer-pricing-rules" {
					ui.Row(c).FillWidth().Margin(3, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Box(c).Grow(1)
						if ws.busy == "toggle" {
							ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
							return
						}
						ui.Button(c, "编辑").Key(s.key("bill-edit-open-" + kind + "-" + rid)).Shrink(0).OnClick(func() { a.cosBillingEditOpen(it, kind) })
						toggleTxt := "启用/停用"
						if kind == "billing-rules" {
							to := cosBillingStr(it, "effective_to")
							if to != "" && to < cosOpsToday() {
								toggleTxt = "重新生效"
							} else {
								toggleTxt = "停止"
							}
						} else {
							if cosBillingStr(it, "enabled") == "true" {
								toggleTxt = "停用"
							} else {
								toggleTxt = "启用"
							}
						}
						ui.Button(c, toggleTxt).Key(s.key("bill-toggle-" + kind + "-" + rid)).Shrink(0).OnClick(func() { a.cosBillingToggle(s, it, kind) })
					})
				}
			})
		}
	}
	if shown > 120 {
		ui.Text(c, fmt.Sprintf("仅显示前 120 条（共 %d 条）。", shown)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	}
}
