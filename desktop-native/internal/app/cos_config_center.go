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

var cosMappingObjectTypes = []string{"customer", "order", "vehicle", "site"}
var cosNumericStdFields = map[string]bool{"balance_cents": true, "amount_cents": true, "battery_percent": true}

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

type cosCapPermRow struct {
	ID        string
	ReadScope string
	Sensitive string
}

type cosConfigCenterState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	plugins  []cosConfigPlugin
	selected string
	tab      string // mapping | perm
	// mapping
	mapObjType string
	mapIDField string
	mapRows    []cosMappingRow
	// perm
	capRaw     []map[string]any
	capDerived bool
	capRows    []cosCapPermRow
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

func cosMappingFromConfig(cfg map[string]any) (objType, idField string, rows []cosMappingRow) {
	objType, idField = "order", "id"
	obj, ok := cosConfigFirstObject(cfg)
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
		if cosNumericStdFields[dst] && unit == "" {
			return nil, fmt.Errorf("数值字段「%s」（%s）必须填写单位（如 分、元、%%）", cosHumanDataFieldLabel(dst), src)
		}
		seenTargets[dst] = src
		out[src] = map[string]any{"target": dst, "meaning": meaning, "unit": unit, "transform": nil}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少填写一行完整映射（客户字段 → 平台标准字段）")
	}
	return out, nil
}

func cosMappingPatch(objType, idField string, rows []cosMappingRow) (map[string]any, error) {
	objType = strings.TrimSpace(objType)
	if objType == "" {
		return nil, fmt.Errorf("对象类型必填")
	}
	ok := false
	for _, t := range cosMappingObjectTypes {
		if t == objType {
			ok = true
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
	fm, err := cosMappingBuildFieldMap(rows)
	if err != nil {
		return nil, err
	}
	return map[string]any{"objects": []any{map[string]any{"type": objType, "id_field": idField, "field_map": fm}}}, nil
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
			caps = append(caps, map[string]any{
				"capability": map[string]any{
					"id": pluginID + "." + otype + ".query", "version": "1.0.0", "domain": "general",
					"object_type": otype, "description": "（旧格式自动包装）", "effects": []any{"read"}, "risk_level": "L1",
				},
				"implementation": map[string]any{"driver": "http", "source_url": srcURL, "id_field": idField, "field_map": fm},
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
	a.cosConfigCenterLoadPlugin(p)
	st.busy, st.confirm, st.note, st.actErr = "", "", "", ""
}

func (a *App) cosConfigCenterLoadPlugin(p *cosConfigPlugin) {
	st := cosConfigCenterGetState()
	if p == nil {
		return
	}
	objType, idField, rows := cosMappingFromConfig(p.Config)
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
				return
			}
			if st.tenant != cur {
				st.selected, st.tab, st.busy, st.confirm, st.note, st.actErr = "", "mapping", "", "", "", ""
			}
			st.tenant, st.err, st.plugins = cur, "", list
			if st.selected == "" && len(list) > 0 {
				st.selected = list[0].ID
			}
			if p := cosConfigPluginByID(list, st.selected); p != nil {
				a.cosConfigCenterLoadPlugin(p)
			}
		})
	}()
}

func (a *App) cosConfigSaveMapping(s *cosPanel) {
	st := cosConfigCenterGetState()
	if st.busy != "" || st.selected == "" {
		return
	}
	patch, err := cosMappingPatch(st.mapObjType, st.mapIDField, st.mapRows)
	if err != nil {
		st.actErr, st.note = "保存映射失败："+err.Error(), ""
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	pid := st.selected
	st.busy, st.confirm, st.actErr, st.note = "mapping", "", "", ""
	go func() {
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
				st.note = "已保存字段映射（整份替换并写入审计）"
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
	patch, err := cosCapabilitiesPatch(st.capRaw, st.capRows, st.capDerived, st.hadObjects)
	if err != nil {
		st.actErr, st.note = "保存权限失败："+err.Error(), ""
		return
	}
	cur, _ := cosConsoleDrillTenant(s)
	pid := st.selected
	st.busy, st.confirm, st.actErr, st.note = "perm", "", "", ""
	go func() {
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
				st.note = "已保存权限约束（整份替换并写入审计）"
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
	canWrite := cosRoleCanManageConsole(s)
	ui.Column(c.Key("cos-config-center")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "映射与权限 · 字段映射 / 权限约束（保存后写入审计；所有者或运营可改，只读成员仅查看）").
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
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
			for _, tb := range []struct{ id, label string }{{"mapping", "② 保存映射"}, {"perm", "③ 权限约束"}} {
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
					a.cosConfigMappingView(c, s, p, st, pl, canWrite)
				} else {
					a.cosConfigPermView(c, s, p, st, pl, canWrite)
				}
			})
		})
	})
}

func (a *App) cosConfigMappingView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosConfigCenterState, pl *cosConfigPlugin, canWrite bool) {
	plLabel := strings.TrimSpace(pl.Name)
	if plLabel == "" {
		plLabel = pl.ID
	}
	ui.Text(c, "字段映射（当前插件 "+plLabel+"；保存时整份替换映射表，不做逐条合并）").
		FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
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
	ui.Text(c, "字段映射表（客户字段 → 平台标准字段；金额、余额、电量百分比等数值字段必须填写单位）").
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
				ui.Text(c, "确认保存映射？将整份替换当前字段映射并写入审计。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "取消").Key(s.key("cfg-map-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
				ui.Button(c, "确认保存").Key(s.key("cfg-map-ok")).Shrink(0).OnClick(func() { a.cosConfigSaveMapping(s) })
			} else {
				ui.Button(c, "保存映射").Key(s.key("cfg-map-save")).Shrink(0).OnClick(func() {
					if _, err := cosMappingPatch(st.mapObjType, st.mapIDField, st.mapRows); err != nil {
						st.actErr, st.note = "保存映射失败："+err.Error(), ""
						return
					}
					st.actErr, st.note, st.confirm = "", "", "mapping"
				})
			}
		})
	} else {
		ui.Text(c, "当前角色只读：映射修改需所有者或运营操作。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
	}
}

func (a *App) cosConfigPermView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosConfigCenterState, pl *cosConfigPlugin, canWrite bool) {
	plLabel := strings.TrimSpace(pl.Name)
	if plLabel == "" {
		plLabel = pl.ID
	}
	ui.Text(c, "权限约束（谁能看这些数据 / 敏感字段）· 插件 "+plLabel).
		FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
	if st.capDerived {
		ui.Text(c, "旧格式：当前只配置了字段映射，还没有权限约束；保存时会自动升级为新的权限约束格式。").
			FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
	}
	ui.Text(c, "保存时整份替换权限约束；已脱敏保存的占位内容会原样跳过，不会覆盖真实密钥。").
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
					if m.Item("租户内可见（默认）").Checked(row.ReadScope != "owner_only").Chosen() {
						row.ReadScope = "tenant"
						st.confirm = ""
					}
					if m.Item("仅负责人可见").Checked(row.ReadScope == "owner_only").Chosen() {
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
				ui.Text(c, "确认保存权限约束？将整份替换当前权限设置并写入审计。"+cosConsoleDrillConfirmTag(s)).FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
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
