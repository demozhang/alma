package app

// 工具核查详情的人话呈现（2026-12-31 创始人：「还是代码啊」——展开工具后不能直接铺 JSON）。
//
// 目标：运营看第二层详情时先看到「查了什么 / 结果怎样」，而不是花括号和英文字段：
//   - 「查询条件」把参数翻成 搜索词/岗位/最多返回/状态…（中文标签 + 值）；
//   - 「查询结果」数字逐项中文标签，口径说明单独成段（超长可展开），明细/样例按行卡片列；
//     状态码（SIGNED 等）与计数映射翻成中文；常见金额加 ¥、数量加单位；
//   - 原始 JSON 只放在「查看原始数据」折叠里（含工具标识与复制），默认不出现、不显示代码块。
// 不丢内容：人话视图只改呈现；任何原始字段仍可在原始数据里看到，复制也复制完整 JSON。

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// 折叠状态（包级；按消息+工具序号隔离）。
var (
	cosWBToolRawOpen  = map[string]bool{}
	cosWBToolNoteOpen = map[string]bool{}
)

// 字段/参数 → 运营中文标签。没收录的键退回原键（只去掉下划线），不编造含义。
var cosToolFieldLabels = map[string]string{
	// 查询参数
	"q": "搜索词", "query": "搜索词", "keyword": "关键词", "search": "搜索词",
	"limit": "最多返回", "offset": "跳过", "role_label": "岗位", "role": "岗位",
	"view": "视图", "rule": "规则", "rule_id": "规则", "status": "状态",
	"fulfillment_status": "履约状态", "customer": "客户", "goods": "商品",
	"days": "最近天数", "order_no": "单号", "order_id": "订单编号", "external_id": "对象编号",
	"plate": "车牌", "plate_no": "车牌", "vehicle_code": "车辆编号",
	// 结果：通用
	"total": "查到", "found": "找到", "count": "数量", "counts": "数量",
	"active_order_total": "在单总数", "filtered": "已按条件筛选",
	"all_signed_count": "全量已签收", "all_part_signed_count": "全量部分签收",
	"customer_count": "命中客户数", "all_customer_count": "全量客户数",
	"signed_count": "已签收", "part_signed_count": "部分签收",
	"by_status": "各履约状态", "by_type": "按类型", "by_rule": "按规则",
	"samples": "样例", "items": "明细", "rows": "明细", "results": "结果", "alerts": "规则命中",
	"instances": "流程实例", "notifications": "通知", "rules": "规则", "warnings": "提醒",
	"source": "数据来源", "note": "口径说明", "notes": "口径说明", "error": "查询失败",
	"denied": "无权查看", "as_of": "数据截至", "generated_at": "生成时间", "snapshot_id": "快照编号",
	"title": "标题", "message": "说明", "summary": "摘要", "text": "内容", "detail": "详情",
	"kind": "类型", "type": "类型", "name": "名称", "id": "编号", "description": "说明",
	"ok": "成功", "available": "可用", "scope": "范围", "hidden": "未显示",
	"open": "未结", "open_total": "未结合计", "completed": "已完成", "cancelled": "已取消",
	"active": "有效", "running": "运行中", "enabled": "启用", "checked": "已核对",
	"dataset_ref": "数据集", "data_label": "数据说明", "version": "版本",
	"workflow_id": "流程编号", "threshold_days": "阈值天数", "task_no": "任务号",
	"last_task_date": "最近任务日期", "day": "日期", "days_count": "天数",
	"updated_at": "更新时间", "completed_at": "完成时间", "unloaded_at": "卸货时间",
	"owner": "负责人", "owner_user_id": "负责人账号", "agent_id": "智能体编号",
	"amount_yuan": "金额", "amount_cents": "金额（分）", "amount_cents_total": "金额合计（分）",
	"signed_cents": "已签收金额（分）", "all_cents": "全量金额（分）",
	"business_date": "业务日", "warehouse_mode": "仓储模式", "mode": "模式",
	"receipt_no": "回单号", "upload_time": "上传时间", "uploader_name": "上传人",
	"recognized_order_no": "识别单号", "recognized_receiver": "识别收货人", "recognized_signer": "识别签收人",
	"has_image": "有签收影像", "ai_status": "AI 识别", "review_status": "审核状态",
	"write_back_status": "回写状态", "is_suspicious": "存疑标记",
	"status_counts_all": "全部回单状态", "all_receipts": "全部回单",
	"customer_name": "客户", "goods_name": "商品", "city": "城市", "city_area": "区域",
	"origin": "起点", "dest": "终点", "origin_site_code": "起点站", "dest_site_code": "终点站",
	"site_code": "站点", "sites": "站点", "route_key": "线路", "vehicle": "车辆",
	"data": "数据", "value": "值", "reason": "原因", "action": "动作", "severity": "级别",
}

var cosToolArgOrder = []string{
	"q", "query", "keyword", "search", "order_no", "order_id", "external_id",
	"customer", "goods", "status", "fulfillment_status", "rule", "rule_id",
	"view", "role_label", "days", "limit", "offset",
}

var cosToolResultOrder = []string{
	"total", "active_order_total", "customer_count", "all_customer_count",
	"signed_count", "part_signed_count", "all_signed_count", "all_part_signed_count",
	"filtered", "limit", "source", "as_of", "generated_at", "snapshot_id",
	"by_status", "by_type", "by_rule", "status_counts_all", "samples", "items", "rows", "results",
}

var cosToolUnits = map[string]string{
	"total": " 条", "active_order_total": " 单", "customer_count": " 家", "all_customer_count": " 家",
	"signed_count": " 单", "part_signed_count": " 单", "all_signed_count": " 单",
	"all_part_signed_count": " 单", "limit": " 条", "days": " 天", "day": " 天",
	"count": " 项", "open_total": " 项",
}

func cosToolIsScalar(v any) bool {
	switch v.(type) {
	case string, float64, float32, int, int64, bool, json.Number, nil:
		return true
	}
	return false
}

func cosToolLabel(key string) string {
	if l, ok := cosToolFieldLabels[key]; ok {
		return l
	}
	return strings.ReplaceAll(key, "_", " ")
}

// cosToolStatusName 订单/履约状态码 → 中文；非订单状态码的键原样返回。
func cosToolStatusName(v string) string {
	for _, o := range cosWLOrderStatusOptions() {
		if o[0] == v {
			return o[1]
		}
	}
	return v
}

func cosToolRuleCode(v string) bool {
	if len(v) < 2 || v[0] != 'R' {
		return false
	}
	for _, r := range v[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// cosToolMapKeyName 计数映射里的键（状态码/R 规则/已是中文的键）→ 可读名。
func cosToolMapKeyName(key string) string {
	if key == "" {
		return "（空）"
	}
	if cosToolRuleCode(key) {
		return "规则 " + key
	}
	if l, ok := cosToolFieldLabels[key]; ok {
		if s := cosToolStatusName(key); s != key {
			return s
		}
		return l
	}
	if s := cosToolStatusName(key); s != key {
		return s
	}
	return key
}

func cosToolSourceName(v string) string {
	switch v {
	case "plugin_objects":
		return "平台同步的订单快照"
	case "workflow_instances":
		return "流程实例"
	case "event_log":
		return "操作记录"
	case "":
		return "—"
	}
	return v
}

func cosToolViewName(v string) string {
	switch strings.ToLower(v) {
	case "overdue":
		return "超期"
	case "today":
		return "今日"
	case "all":
		return "全部"
	}
	return v
}

func cosToolNumberText(f float64) string {
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	s := strconv.FormatFloat(f, 'f', 2, 64)
	return strings.TrimRight(strings.TrimRight(s, "0"), ".")
}

// cosToolValueText 结果里的标量值：状态/来源翻中文、布尔是/否、数字加常见单位、金额加 ¥。
func cosToolValueText(key string, v any) string {
	switch x := v.(type) {
	case nil:
		return "—"
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return "—"
		}
		switch {
		case key == "source":
			return cosToolSourceName(s)
		case key == "view":
			return cosToolViewName(s)
		case strings.Contains(key, "status") || key == "state" || key == "fulfillment_status":
			return cosToolStatusName(s)
		}
		return s
	case bool:
		if x {
			return "是"
		}
		return "否"
	case float64:
		return cosToolNumberText(x) + cosToolUnits[key]
	case float32:
		return cosToolNumberText(float64(x)) + cosToolUnits[key]
	case int:
		return strconv.Itoa(x) + cosToolUnits[key]
	case int64:
		return strconv.FormatInt(x, 10) + cosToolUnits[key]
	case json.Number:
		return x.String() + cosToolUnits[key]
	}
	return ""
}

// cosToolArgValue 参数值：查询词加引号，状态/视图翻中文，数字带单位，数组顿号连接。
func cosToolArgValue(key string, v any) string {
	if x, ok := v.(string); ok {
		switch key {
		case "q", "query", "keyword", "search":
			return "“" + cosChatStreamClip(strings.TrimSpace(x), 60) + "”"
		case "view":
			return cosToolViewName(x)
		case "status", "fulfillment_status":
			return cosToolStatusName(x)
		}
	}
	if arr, ok := v.([]any); ok {
		parts := make([]string, 0, len(arr))
		for _, it := range arr {
			if s := cosToolCompactText(it); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "、")
	}
	if _, ok := v.(map[string]any); ok {
		return cosToolCompactText(v)
	}
	return cosToolValueText(key, v)
}

// cosToolCompactText 数组/对象的一行可读文本（只用于兜底/次要字段，不换行成 JSON）。
func cosToolCompactText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case bool:
		if x {
			return "是"
		}
		return "否"
	case float64:
		return cosToolNumberText(x)
	case []any:
		parts := make([]string, 0, len(x))
		for _, it := range x {
			if s := cosToolCompactText(it); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "、")
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			if s := cosToolCompactText(x[k]); s != "" {
				parts = append(parts, cosToolMapKeyName(k)+"："+s)
			}
		}
		return strings.Join(parts, "；")
	}
	return fmt.Sprint(v)
}

func cosToolOrderedKeys(m map[string]any, order []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(m))
	for _, k := range order {
		if _, ok := m[k]; ok {
			out = append(out, k)
			seen[k] = true
		}
	}
	rest := make([]string, 0, len(m))
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func cosToolAllNumbers(m map[string]any) bool {
	if len(m) == 0 {
		return false
	}
	for _, v := range m {
		switch v.(type) {
		case float64, float32, int, int64, json.Number:
		default:
			return false
		}
	}
	return true
}

// cosToolCountsChips 数量映射（如 by_status / 各回单状态）→ 一组可读胶囊「已签收 10931」。
func cosToolCountsChips(c *ui.Context, p *theme.Palette, m map[string]any) {
	type kv struct {
		name string
		n    float64
	}
	rows := make([]kv, 0, len(m))
	for k, v := range m {
		f, _ := v.(float64)
		if n, ok := v.(int); ok {
			f = float64(n)
		}
		rows = append(rows, kv{name: cosToolMapKeyName(k), n: f})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].n == rows[j].n {
			return rows[i].name < rows[j].name
		}
		return rows[i].n > rows[j].n
	})
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(4).Children(func() {
		for _, r := range rows {
			ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Padding(2, 8).Radius(6).
				Border(1, p.Border).Background(p.Background).Children(func() {
				ui.Text(c, r.name).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
				ui.Text(c, cosToolNumberText(r.n)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).MaxLines(1)
			})
		}
	})
}

// cosToolResultField 结果字段（标量）→ 中文标签+值；真/假/零值按字段语义处理。
func cosToolResultField(key string, v any) (cosODField, bool) {
	switch key {
	case "error", "denied", "note", "notes", "message", "summary", "text":
		if cosToolIsScalar(v) {
			return cosODField{}, false // 这些单独成段（错误/权限/口径说明）
		}
	case "ok":
		if b, ok := v.(bool); ok {
			return cosODField{}, !b // 成功不占一行；失败时显示
		}
	case "filtered":
		if b, ok := v.(bool); ok {
			return cosODField{}, !b // 只有加了筛选才显示
		}
	}
	if !cosToolIsScalar(v) {
		return cosODField{}, false
	}
	val := cosToolValueText(key, v)
	if strings.TrimSpace(val) == "" {
		return cosODField{}, false
	}
	return cosODField{Label: cosToolLabel(key), Value: val}, true
}

// cosToolProseBlock 说明/口径段：默认最多约 130 字，可展开看全文（全文始终来自真实返回）。
func (a *App) cosToolProseBlock(c *ui.Context, s *cosPanel, p *theme.Palette, key, label, text string, ink ui.Color) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Margin(5, 0, 0, 0)
	open := cosWBToolNoteOpen[key]
	rs := []rune(text)
	long := len(rs) > 130
	shown := text
	if long && !open {
		shown = string(rs[:130]) + "…"
	}
	ui.Text(c, shown).FontSize(textSm).LineHeight(1.5).TextColor(ink).Margin(1, 0, 0, 0).Wrap()
	if !long {
		return
	}
	lbl := "展开说明"
	if open {
		lbl = "收起说明"
	}
	if mgBtn(c.Key(s.key("wbtoolnote-"+key)), p, btnOpt{V: btnGhost, Sm: true, Label: lbl}).Shrink(0).Clicked() {
		cosWBToolNoteOpen[key] = !open
	}
}

// cosToolItemCard 明细/样例的一条：主标识（单号/回单号/标题）一行，其它字段用 · 分隔。
func cosToolItemCard(c *ui.Context, p *theme.Palette, item map[string]any) {
	primaryKey := ""
	primaryVal := ""
	for _, k := range []string{"order_no", "receipt_no", "task_no", "title", "name", "subject", "rule_id", "id"} {
		if v, ok := item[k]; ok && cosToolIsScalar(v) {
			if s := strings.TrimSpace(cosToolValueText(k, v)); s != "" && s != "—" {
				primaryKey, primaryVal = k, s
				break
			}
		}
	}
	switch primaryKey {
	case "order_no":
		primaryVal = "单号 " + primaryVal
	case "receipt_no":
		primaryVal = "回单 " + primaryVal
	}
	ui.Column(c).FillWidth().Padding(6, 9).Radius(8).Background(p.Muted.Alpha(0.55)).Margin(0, 0, 4, 0).Children(func() {
		_ = primaryKey
		if primaryVal != "" {
			ui.Text(c, primaryVal).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
		}
		parts := make([]string, 0, 6)
		for _, k := range cosToolOrderedKeys(item, cosToolResultOrder) {
			if k == primaryKey || k == "source" || k == "note" || k == "error" {
				continue
			}
			v, ok := item[k]
			if !ok || v == nil {
				continue
			}
			if !cosToolIsScalar(v) {
				if s := cosToolCompactText(v); s != "" {
					if len([]rune(s)) > 60 {
						s = string([]rune(s)[:60]) + "…"
					}
					parts = append(parts, cosToolMapKeyName(k)+"："+s)
				}
			} else {
				val := cosToolValueText(k, v)
				if val == "" || val == "—" {
					continue
				}
				if k == "amount_yuan" && val != "—" {
					val = "¥" + val
				}
				parts = append(parts, cosToolLabel(k)+"："+val)
			}
			if len(parts) >= 8 {
				break
			}
		}
		if len(parts) > 0 {
			ui.Text(c, strings.Join(parts, " · ")).FontSize(textXs).LineHeight(1.45).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

// cosToolRenderItems 明细/样例数组：对象逐条成卡片，标量用顿号一行；超长只列前 12 条并说明。
func (a *App) cosToolRenderItems(c *ui.Context, p *theme.Palette, arr []any) {
	if len(arr) == 0 {
		ui.Text(c, "没有明细").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	limit := len(arr)
	if limit > 12 {
		limit = 12
	}
	objs := 0
	for _, it := range arr[:limit] {
		if m, ok := it.(map[string]any); ok {
			objs++
			cosToolItemCard(c, p, m)
		}
	}
	if objs == 0 {
		ui.Text(c, cosToolCompactText(arr[:limit])).FontSize(textSm).LineHeight(1.5).TextColor(p.Foreground).Wrap()
	}
	if len(arr) > limit {
		ui.Text(c, fmt.Sprintf("共 %d 项，这里列前 %d 项；完整内容在原始数据里", len(arr), limit)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0).Wrap()
	}
}

// cosToolRenderMap 结果对象：数字字段 → 口径说明 → 分组计数 → 样例/明细；不出现花括号/引号。
func (a *App) cosToolRenderMap(c *ui.Context, s *cosPanel, p *theme.Palette, itemKey string, m map[string]any, depth int) {
	if depth > 3 {
		ui.Text(c, cosToolCompactText(m)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		return
	}
	if errText, ok := m["error"].(string); ok && strings.TrimSpace(errText) != "" {
		ui.Column(c).FillWidth().Padding(6, 9).Radius(8).Background(p.Destructive.Alpha(0.08)).
			Margin(0, 0, 4, 0).Children(func() {
			ui.Text(c, "查询失败："+strings.TrimSpace(errText)).FontSize(textSm).
				TextColor(p.Destructive).Wrap()
		})
	}
	if denied, ok := m["denied"].(bool); ok && denied {
		ui.Text(c, "当前角色无权查看这部分数据").FontSize(textSm).TextColor(p.Destructive).
			Margin(0, 0, 4, 0).Wrap()
	}
	keys := cosToolOrderedKeys(m, cosToolResultOrder)
	var fields []cosODField
	for _, k := range keys {
		if f, ok := cosToolResultField(k, m[k]); ok {
			fields = append(fields, f)
		}
	}
	if len(fields) > 0 {
		cosODFields(c, p, fields)
	}
	for _, nk := range []string{"note", "notes", "message", "summary", "text"} {
		if txt, ok := m[nk].(string); ok && strings.TrimSpace(txt) != "" {
			a.cosToolProseBlock(c, s, p, itemKey+":"+nk, cosToolLabel(nk),
				cosToolHumanNote(strings.TrimSpace(txt)), p.MutedForeground)
		}
	}
	for _, k := range keys {
		if k == "error" || k == "denied" {
			continue
		}
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case map[string]any:
			if len(x) == 0 {
				continue
			}
			cosODSectionTitle(c, p, cosToolLabel(k))
			if cosToolAllNumbers(x) {
				cosToolCountsChips(c, p, x)
			} else {
				a.cosToolRenderMap(c, s, p, itemKey+":"+k, x, depth+1)
			}
		case []any:
			if len(x) == 0 {
				cosODSectionTitle(c, p, cosToolLabel(k))
				ui.Text(c, "没有"+cosToolLabel(k)).FontSize(textXs).TextColor(p.MutedForeground)
				continue
			}
			cosODSectionTitle(c, p, cosToolLabel(k))
			a.cosToolRenderItems(c, p, x)
		}
	}
}

// cosToolParseResult 返回解析后的 JSON 值；不是 JSON（纯文本/markdown）返回 false。
func cosToolParseResult(raw string) (any, bool) {
	var v any
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &v) == nil {
		return v, true
	}
	return nil, false
}

// cosToolHumanNote 口径说明里夹带的内部字段/工具名换成运营能读的中文（仅改呈现；
// 原始 JSON 折叠里仍是后端原文，逐字可查）。只替换固定词，不改数值与结论。
func cosToolHumanNote(text string) string {
	repl := [][2]string{
		{"all_part_signed_count", "全量部分签收数"},
		{"all_signed_count", "全量已签收数"},
		{"all_customer_count", "全量客户数"},
		{"part_signed_count", "部分签收数"},
		{"signed_count", "已签收数"},
		{"customer_count", "客户数"},
		{"query_commitment_stats", "经营数据查询"},
		{"plugin_objects", "平台订单快照"},
		{"fulfillment_status", "履约状态"},
		{"business_date", "业务日"},
		{"customer_name", "客户名"},
		{"amount_cents", "金额（分）"},
		{"amount_yuan", "金额（元）"},
		{"by_status", "按状态统计"},
		{"status=active", "状态=有效"},
		{"PART_SIGNED", "部分签收"},
		{"SIGNED", "已签收"},
		{"samples", "样例"},
		{" total", " 合计"},
	}
	out := text
	for _, kv := range repl {
		out = strings.ReplaceAll(out, kv[0], kv[1])
	}
	return out
}

// cosWBToolHumanDetail 工具第二层详情的人话版：查询条件 → 查询结果 → 查看原始数据（默认折叠）。
func (a *App) cosWBToolHumanDetail(c *ui.Context, s *cosPanel, p *theme.Palette, itemKey string, e cosWBToolEntry) {
	meta := cosWBChatMetaSize(nil)
	if len(e.Args) > 0 {
		cosODSectionTitle(c, p, "查询条件")
		fields := make([]cosODField, 0, len(e.Args))
		for _, k := range cosToolOrderedKeys(e.Args, cosToolArgOrder) {
			v, ok := e.Args[k]
			if !ok || v == nil {
				continue
			}
			val := strings.TrimSpace(cosToolArgValue(k, v))
			if val == "" {
				continue
			}
			fields = append(fields, cosODField{Label: cosToolLabel(k), Value: val})
		}
		cosODFields(c, p, fields)
	}
	raw := strings.TrimSpace(e.Result)
	if raw != "" {
		cosODSectionTitle(c, p, "查询结果")
		if v, ok := cosToolParseResult(raw); ok {
			switch x := v.(type) {
			case map[string]any:
				a.cosToolRenderMap(c, s, p, itemKey, x, 0)
			case []any:
				a.cosToolRenderItems(c, p, x)
			case string:
				if strings.TrimSpace(x) != "" {
					ui.Text(c, x).FontSize(textSm).LineHeight(1.5).TextColor(p.Foreground).Wrap()
				}
			default:
				if s := cosToolCompactText(v); s != "" {
					ui.Text(c, s).FontSize(textSm).TextColor(p.Foreground).Wrap()
				}
			}
		} else {
			// 不是 JSON：可能是 markdown/一句结果，按普通文字显示（不用代码字体）。
			ui.Text(c, raw).FontSize(textSm).LineHeight(1.5).TextColor(p.Foreground).Wrap()
		}
	} else if e.Chars > 0 {
		ui.Text(c, "本次未记录返回内容（旧消息或后端未上报）").
			FontSize(meta).TextColor(p.MutedForeground).Wrap()
	}
	// 原始 JSON 只作排查用：默认折叠；折叠头不写代码内容。
	pretty := cosWBToolPrettyResult(e.Result)
	if strings.TrimSpace(pretty) == "" {
		return
	}
	open := cosWBToolRawOpen[itemKey]
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Margin(4, 0, 0, 0).Children(func() {
		lbl := "查看原始数据"
		if open {
			lbl = "收起原始数据"
		}
		if mgBtn(c.Key(s.key("wbtoolraw-"+itemKey)), p, btnOpt{V: btnGhost, Sm: true, Label: lbl}).
			Shrink(0).Clicked() {
			cosWBToolRawOpen[itemKey] = !open
		}
		ui.Box(c).Grow(1)
		a.ux58Copy(c, p, "wbtoolrawcopy:"+itemKey, pretty)
	})
	if !open {
		return
	}
	ui.Text(c, "工具标识："+e.Tool).FontSize(meta).TextColor(p.MutedForeground).
		Margin(1, 0, 2, 0).MaxLines(1).Ellipsis("…")
	cosWBToolCodeCard(c, s, p, "wb-tool-raw-"+itemKey, pretty)
}
