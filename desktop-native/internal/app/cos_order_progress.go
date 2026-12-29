package app

// 订单级下钻（2026-12-28 派单·创始人「这是规则 不是异常的订单信息」「要能看订单信息和状态」）：
// A. 异常分区每张规则卡（R1…R11）加「看订单 ▾」→ 展开命中该规则的订单列表 + 单笔生命周期；
// B. 订单分区下方加「订单」列表（同数据源）——搜索/状态筛选/分页/点行看生命周期。
//
// 真值（curl 实测盛包 TEN-39A + 读码 core/app/api/app_plugins.py + console/slack.html 调用）：
//   GET .../app-plugins/shengbao-waylink/alerts/order-progress?limit&offset
//       [&fulfillment_status=CSV][&q=][&only_blocked=true][&date_from][&date_to]
//     → {total_orders, filtered_total, limit, offset, business_day,
//        orders:[{external_id, customer, goods, fulfillment_status, business_date, age_days,
//                 warehouse_mode, rule_hits:[{rule,title,severity,threshold_days,overdue_days}],
//                 rule_count, blocker_count, max_overdue_days}]}
//   ⚠️ **没有 rule 参数**（FastAPI 签名 + console slack.html 请求串都只有 fulfillment_status/q/
//      only_blocked/date_from/date_to/limit/offset）→ 规则命中筛只能**前端按 rule_hits 筛**
//      （界面如实标注「前端筛」），不猜参数名。
//   GET .../orders/order/{external_id}/lifecycle → 单笔生命周期（current_node/current_status/
//     path/recommended_action/business_date/age_days/sync_abnormal/nodes[]/alerts[]/breakpoint）
//
// 状态中文映射照 console slack.html FS_ZH（真值同源）：PENDING 待处理…CLOSED_MIXED 混合闭环。
// 红线：只读；不新造写口；缺值「—」不编；mygo Key 构造前设。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 数据模型 ----

type cosOrderHit struct {
	Rule        string `json:"rule"`
	Title       string `json:"title"`
	Severity    string `json:"severity"`
	OverdueDays *int   `json:"overdue_days"`
}

type cosOrderRow struct {
	ExternalID        string        `json:"external_id"`
	Customer          string        `json:"customer"`
	Goods             string        `json:"goods"`
	FulfillmentStatus string        `json:"fulfillment_status"`
	BusinessDate      string        `json:"business_date"`
	AgeDays           int           `json:"age_days"`
	WarehouseMode     string        `json:"warehouse_mode"`
	RuleHits          []cosOrderHit `json:"rule_hits"`
	RuleCount         int           `json:"rule_count"`
	MaxOverdueDays    int           `json:"max_overdue_days"`
}

type cosOrderProgress struct {
	TotalOrders   int           `json:"total_orders"`
	FilteredTotal int           `json:"filtered_total"`
	Limit         int           `json:"limit"`
	Offset        int           `json:"offset"`
	BusinessDay   string        `json:"business_day"`
	Orders        []cosOrderRow `json:"orders"`
}

type cosLifecycleNode struct {
	Node      string `json:"node"`
	Label     string `json:"label"`
	State     string `json:"state"`
	EnteredAt string `json:"entered_at"`
	Rule      string `json:"rule"`
	Verdict   string `json:"verdict"`
	Note      string `json:"note"`
}

type cosLifecycleAlert struct {
	Rule    string `json:"rule"`
	Verdict string `json:"verdict"`
	Owner   string `json:"owner"`
	Note    string `json:"note"`
}

type cosOrderLifecycle struct {
	ExternalID        string              `json:"external_id"`
	Customer          string              `json:"customer"`
	Goods             string              `json:"goods"`
	Path              string              `json:"path"`
	CurrentNode       string              `json:"current_node"`
	CurrentStatus     string              `json:"current_status"`
	RecommendedAction string              `json:"recommended_action"`
	BusinessDate      string              `json:"business_date"`
	AgeDays           int                 `json:"age_days"`
	ParentOrderNo     string              `json:"parent_order_no"` // 父单号（2026-12-28 实测 9778→2682735870676477）
	SyncAbnormal      bool                `json:"sync_abnormal"`
	Nodes             []cosLifecycleNode  `json:"nodes"`
	Alerts            []cosLifecycleAlert `json:"alerts"`
	Breakpoint        *struct {
		Rule       string `json:"rule"`
		NodeLabel  string `json:"node_label"`
		Severity   string `json:"severity"`
		Reason     string `json:"reason"`
		Owner      string `json:"owner"`
		NextAction string `json:"next_action"`
	} `json:"breakpoint"`
}

// orderProgress 拉订单进度页（只读）。statusCSV/q 为空不传该参数。
func (c *cosClient) orderProgress(limit, offset int, statusCSV, q string, onlyBlocked bool) (*cosOrderProgress, error) {
	return c.orderProgressFiltered(limit, offset, statusCSV, q, "", "", onlyBlocked)
}

// orderProgressFiltered 同上，另带 business_date 闭区间筛选（后端真值：
// date_from/date_to 参数存在，照 console slack.html 请求串钉死）。
func (c *cosClient) orderProgressFiltered(limit, offset int, statusCSV, q, dateFrom, dateTo string, onlyBlocked bool) (*cosOrderProgress, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit < 1 || limit > 200 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	path := fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/alerts/order-progress?limit=%d&offset=%d",
		tenant, cosAlertsPlugin, limit, offset)
	if s := strings.TrimSpace(statusCSV); s != "" {
		path += "&fulfillment_status=" + urlQueryEscape(s)
	}
	if s := strings.TrimSpace(q); s != "" {
		path += "&q=" + urlQueryEscape(s)
	}
	if s := strings.TrimSpace(dateFrom); s != "" {
		path += "&date_from=" + urlQueryEscape(s)
	}
	if s := strings.TrimSpace(dateTo); s != "" {
		path += "&date_to=" + urlQueryEscape(s)
	}
	if onlyBlocked {
		path += "&only_blocked=true"
	}
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有「订单进度」数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "订单进度拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosOrderProgress
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// orderLifecycle 单笔订单生命周期（只读；object_type=order 实测 200）。
func (c *cosClient) orderLifecycleOf(externalID string) (*cosOrderLifecycle, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + tenant + "/app-plugins/" + cosAlertsPlugin +
		"/orders/order/" + urlQueryEscape(strings.TrimSpace(externalID)) + "/lifecycle"
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "订单生命周期拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosOrderLifecycle
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosOrderObjectFields 取某子单的对象字段（objects/order?q= 再按 external_id 精确匹配）。
// 用途：「照这单再下一单」要 客户/商品/数量/收货人/电话/地址——lifecycle 里没有这些。
type cosOrderObjRow struct {
	ExternalID string         `json:"external_id"`
	Fields     map[string]any `json:"fields"`
}

type cosOrderObjList struct {
	Objects []cosOrderObjRow `json:"objects"`
	Total   int              `json:"total"`
}

func (c *cosClient) cosOrderObjectOf(externalID string) (map[string]any, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + tenant + "/app-plugins/" + cosAlertsPlugin +
		"/objects/order?limit=20&q=" + urlQueryEscape(strings.TrimSpace(externalID))
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "订单对象拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosOrderObjList
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	want := strings.TrimSpace(externalID)
	for i := range out.Objects {
		if strings.TrimSpace(out.Objects[i].ExternalID) == want {
			return out.Objects[i].Fields, nil
		}
	}
	return nil, nil
}

// cosReorderSentence 「照这单再下一单」的下单语句（纯函数，测试靶；与 Web 控制台
// 「生成下单语句」同一文案格式）：
//
//	下单：客户「…」，商品「…」，数量 N[，交货 YYYY-MM-DD]，收货：收货人 / 电话 / 地址。
//
// 某段缺就不拼（不编）。数量是 float64（JSON 数字）；整数不带小数点。
func cosReorderSentence(customer, goods, qty, date, recv, phone, addr string) string {
	customer, goods = strings.TrimSpace(customer), strings.TrimSpace(goods)
	qty = strings.TrimSpace(qty)
	if qty == "" {
		qty = "1"
	}
	parts := []string{"下单：客户「" + customer + "」", "商品「" + goods + "」", "数量 " + qty}
	if d := strings.TrimSpace(date); d != "" {
		parts[len(parts)-1] += "，交货 " + d
	}
	var contact []string
	for _, v := range []string{recv, phone, addr} {
		if t := strings.TrimSpace(v); t != "" {
			contact = append(contact, t)
		}
	}
	if len(contact) > 0 {
		parts = append(parts, "收货："+strings.Join(contact, " / "))
	}
	return strings.Join(parts, "，") + "。"
}

// cosQuantityText 对象字段里的数量（JSON 数字 float64 / 字符串都容）→ 文本；缺回 ""。
func cosQuantityText(v any) string {
	switch n := v.(type) {
	case float64:
		if n == float64(int64(n)) {
			return fmt.Sprintf("%d", int64(n))
		}
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", n), "0"), ".")
	case string:
		return strings.TrimSpace(n)
	}
	return ""
}

// cosStrField map 里取字符串字段（缺/非串回 ""）。
func cosStrField(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[k].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// ---- 纯函数 ----

// cosFSLabel 履约状态中文（照 console slack.html FS_ZH 真值表；未知原样）。
func cosFSLabel(st string) string {
	switch st {
	case "PENDING":
		return "待处理"
	case "PENDING_PICK":
		return "待拣货"
	case "PICKING":
		return "拣货中"
	case "PICKED":
		return "已拣货"
	case "SHIPPED":
		return "已发货"
	case "DELIVERING":
		return "配送中"
	case "DELIVERED":
		return "已送达"
	case "PART_SIGNED":
		return "部分签收"
	case "SIGNED":
		return "已签收"
	case "CANCELLED":
		return "已取消"
	case "TRANSFERRED":
		return "已转后续履约"
	case "REASSIGNED":
		return "已转派"
	case "CLOSED_MIXED":
		return "混合闭环"
	case "":
		return "—"
	}
	return st
}

// cosFSInk 履约状态语义色（词汇表）：已签收/混合闭环=绿；取消/转出=灰；
// 待处理/待拣货=琥珀（待办）；拣货中/已拣货/已发货/部分签收=Primary（进行中）。
func cosFSInk(p *theme.Palette, st string) ui.Color {
	switch st {
	case "SIGNED", "CLOSED_MIXED":
		return cosIndGreen(p)
	case "CANCELLED", "TRANSFERRED", "REASSIGNED":
		return p.MutedForeground
	case "PENDING", "PENDING_PICK":
		return cvIndAmber(p)
	}
	return p.Primary
}

// cosOrderHitRule 该订单是否命中某规则（前端筛：rule_hits[].rule == rule）。
func cosOrderHitRule(o cosOrderRow, rule string) bool {
	for _, h := range o.RuleHits {
		if h.Rule == rule {
			return true
		}
	}
	return false
}

// cosOrderFilterRule 前端按规则筛（无服务端 rule 参数，真值见文件头）。纯函数，测试靶。
func cosOrderFilterRule(rows []cosOrderRow, rule string) []cosOrderRow {
	if rule == "" {
		return rows
	}
	var out []cosOrderRow
	for _, o := range rows {
		if cosOrderHitRule(o, rule) {
			out = append(out, o)
		}
	}
	return out
}

// cosFSStatusOptions 状态下拉选项（value=CSV、label 中文）——照 console slack.html
// _statusOpts 口径（同真值，支持多状态 CSV）。
var cosFSStatusOptions = [][2]string{
	{"", "全部状态"},
	{"PENDING", "待处理"},
	{"PENDING_PICK", "待拣货"},
	{"PICKING", "拣货中"},
	{"PICKED", "已拣货"},
	{"SHIPPED,DELIVERING,DELIVERED", "已发货 / 在途"},
	{"SIGNED", "已签收"},
	{"PART_SIGNED,CLOSED_MIXED,CANCELLED,TRANSFERRED,REASSIGNED", "部分签收 / 已取消 / 已转出"},
}

func cosFSStatusLabel(csv string) string {
	for _, o := range cosFSStatusOptions {
		if o[0] == csv {
			return o[1]
		}
	}
	return csv
}

// urlQueryEscape 简单 query 转义（utf-8 百分号编码）。
func urlQueryEscape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// ---- 状态：每个规则下钻一份 + 订单分区列表一份 ----

type cosOrderListState struct {
	open    bool // A 场景（规则下钻）展开态：看订单 ▾ / 收起订单 ▴
	loading bool
	err     string

	// B 场景（订单分区）：rows=服务端一页；offset 当前页起点。
	// A 场景（规则下钻）：rows=累计命中（前端筛）；scanned=已扫描服务端条数。
	rows          []cosOrderRow
	total         int // 服务端 total_orders
	filteredTotal int // 服务端 filtered_total（当前 status/q 条件）
	offset        int
	limit         int
	status        string
	q             string
	dateFrom      string // 业务日筛选起（后端 date_from 真参数）
	dateTo        string // 业务日筛选止（后端 date_to 真参数）
	rule          string // 非空 → 前端按 rule_hits 筛（A 场景）
	scanned       int
	exhausted     bool
	busy          bool // 加载中（首次/翻页/筛选）

	// 单笔生命周期（点行展开）
	detailID      string
	detailLoading bool
	detailErr     string
	detail        *cosOrderLifecycle
	detailObj     map[string]any // 该单的对象字段（objects/order，用于「照这单再下一单」）
}

var cosAlertsRuleOrders = map[string]*cosOrderListState{} // rule → state
var cosOrdersListSt *cosOrderListState                    // 订单分区「订单」列表

func cosRuleOrdersSt(rule string) *cosOrderListState {
	st := cosAlertsRuleOrders[rule]
	if st == nil {
		st = &cosOrderListState{limit: 20, rule: rule}
		cosAlertsRuleOrders[rule] = st
	}
	return st
}

func cosOrdersListState() *cosOrderListState {
	if cosOrdersListSt == nil {
		cosOrdersListSt = &cosOrderListState{limit: 20}
	}
	return cosOrdersListSt
}

// cosOrderListReload 从头加载（首开/筛选变化/刷新）：B 拉一页 20；A 循环拉服务端 200/页
// 直到凑够 ≥limit 条命中或扫完（前端筛）。
func (a *App) cosOrderListReload(s *cosPanel, st *cosOrderListState) {
	if st.busy {
		return
	}
	st.busy, st.err = true, ""
	st.offset, st.scanned, st.exhausted = 0, 0, false
	st.rows = nil
	c := s.client
	if c == nil {
		st.busy, st.err = false, "COS 客户端未就绪"
		return
	}
	rule, status, q, limit := st.rule, st.status, strings.TrimSpace(st.q), st.limit
	go func() {
		if rule == "" {
			pv, err := c.orderProgressFiltered(limit, 0, status, q, st.dateFrom, st.dateTo, false)
			a.cosMutateState(s, func() {
				st.busy = false
				if err != nil {
					st.err = err.Error()
					return
				}
				st.rows = pv.Orders
				st.total, st.filteredTotal = pv.TotalOrders, pv.FilteredTotal
			})
			return
		}
		// A：规则下钻——前端筛。服务端 200/页循环，最多 5 页一回合。
		var hits []cosOrderRow
		scanned := 0
		filteredTotal, total := 0, 0
		exhausted := false
		for round := 0; round < 5 && len(hits) < limit; round++ {
			pv, err := c.orderProgressFiltered(200, scanned, status, q, st.dateFrom, st.dateTo, true)
			if err != nil {
				a.cosMutateState(s, func() {
					st.busy = false
					st.err = err.Error()
				})
				return
			}
			total, filteredTotal = pv.TotalOrders, pv.FilteredTotal
			scanned += len(pv.Orders)
			hits = append(hits, cosOrderFilterRule(pv.Orders, rule)...)
			if len(pv.Orders) == 0 || scanned >= pv.FilteredTotal {
				exhausted = true
				break
			}
		}
		a.cosMutateState(s, func() {
			st.busy = false
			st.rows = hits
			st.total, st.filteredTotal = total, filteredTotal
			st.scanned, st.exhausted = scanned, exhausted
		})
	}()
}

// cosOrderListMore 「加载更多」：B 翻下一页；A 继续扫描下一批（前端筛）。
func (a *App) cosOrderListMore(s *cosPanel, st *cosOrderListState) {
	if st.busy || st.exhausted {
		return
	}
	c := s.client
	if c == nil {
		return
	}
	st.busy = true
	rule, status, q := st.rule, st.status, strings.TrimSpace(st.q)
	if rule == "" {
		next := st.offset + st.limit
		go func() {
			pv, err := c.orderProgressFiltered(st.limit, next, status, q, st.dateFrom, st.dateTo, false)
			a.cosMutateState(s, func() {
				st.busy = false
				if err != nil {
					st.err = err.Error()
					return
				}
				st.offset = next
				st.rows = pv.Orders
				st.total, st.filteredTotal = pv.TotalOrders, pv.FilteredTotal
			})
		}()
		return
	}
	scanned := st.scanned
	go func() {
		var hits []cosOrderRow
		filteredTotal, total := st.filteredTotal, st.total
		exhausted := false
		for round := 0; round < 5 && len(hits) < st.limit; round++ {
			pv, err := c.orderProgressFiltered(200, scanned, status, q, st.dateFrom, st.dateTo, true)
			if err != nil {
				a.cosMutateState(s, func() {
					st.busy = false
					st.err = err.Error()
				})
				return
			}
			total, filteredTotal = pv.TotalOrders, pv.FilteredTotal
			scanned += len(pv.Orders)
			hits = append(hits, cosOrderFilterRule(pv.Orders, rule)...)
			if len(pv.Orders) == 0 || scanned >= pv.FilteredTotal {
				exhausted = true
				break
			}
		}
		a.cosMutateState(s, func() {
			st.busy = false
			st.rows = append(st.rows, hits...)
			st.total, st.filteredTotal = total, filteredTotal
			st.scanned, st.exhausted = scanned, exhausted
		})
	}()
}

// cosOrderDetailToggle 点行：展开/收起该单生命周期（首次展开拉 lifecycle）。
func (a *App) cosOrderDetailToggle(s *cosPanel, st *cosOrderListState, id string) {
	if st.detailID == id {
		st.detailID = ""
		return
	}
	st.detailID = id
	st.detail, st.detailErr, st.detailObj = nil, "", nil
	c := s.client
	if c == nil {
		st.detailErr = "COS 客户端未就绪"
		return
	}
	st.detailLoading = true
	go func() {
		lc, err := c.orderLifecycleOf(id)
		var obj map[string]any
		if err == nil {
			obj, _ = c.cosOrderObjectOf(id) // 缺了不影响 lifecycle 展示
		}
		a.cosMutateState(s, func() {
			if st.detailID != id {
				return // 已切走
			}
			st.detailLoading = false
			if err != nil {
				st.detailErr = err.Error()
				return
			}
			st.detail, st.detailObj = lc, obj
		})
	}()
}

// ---- 视图：筛选行 + 列表 + 分页 + 生命周期 ----

// cosOrderListFilter 状态下拉（PopoverMenuButton，menu 直选）+ 搜索框 + 搜索钮 + 业务日起止输入。
// scope 区分实例（"rules-R4" / "orders-tab"）保证 Key 不撞。日期/搜索点「搜索」后从头重载
// （后端 date_from/date_to/q 真参数）。
func (a *App) cosOrderListFilter(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderListState, scope string) {
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		// 状态下拉（select 等价物）：当前选项打勾，选后从头重载
		ui.PopoverMenuButton(c, cosFSStatusLabel(st.status), func(m *ui.Menu) {
			for _, o := range cosFSStatusOptions {
				it := m.Item(o[1]).Checked(o[0] == st.status)
				if it.Chosen() {
					st.status = o[0]
					a.cosOrderListReload(s, st)
				}
			}
		})
		ui.TextInput(c.Key(s.key("ord-q-"+scope)), &st.q).Grow(1).MinWidth(0).Placeholder("搜单号 / 客户 / 商品")
		ui.Box(c).Width(118).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("ord-df-"+scope)), &st.dateFrom).Placeholder("业务日 起")
		})
		ui.Box(c).Width(118).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("ord-dt-"+scope)), &st.dateTo).Placeholder("业务日 止")
		})
		sb := ui.ButtonBase(c.Key(s.key("ord-search-" + scope))).Shrink(0).Label("搜索")
		sb.Children(func() { ui.Text(c, "搜索").FontSize(textXs).TextColor(p.Primary) })
		if sb.Clicked() {
			a.cosOrderListReload(s, st)
		}
		if st.q != "" || st.status != "" || st.dateFrom != "" || st.dateTo != "" {
			cb := ui.ButtonBase(c.Key(s.key("ord-clear-" + scope))).Shrink(0).Label("清空筛选")
			cb.Children(func() { ui.Text(c, "清空筛选").FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1) })
			if cb.Clicked() {
				st.q, st.status, st.dateFrom, st.dateTo = "", "", "", ""
				a.cosOrderListReload(s, st)
			}
		}
	})
	if df, dt := strings.TrimSpace(st.dateFrom), strings.TrimSpace(st.dateTo); df != "" && !cosDateIsValid(df) || dt != "" && !cosDateIsValid(dt) {
		ui.Text(c, "业务日期样式请照 2026-12-29 填（样式不对不会生效）").FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0)
	}
	if st.rule == "" && (st.dateFrom != "" || st.dateTo != "") {
		ui.Text(c, "业务日筛选走后端日期参数，不是本地过滤").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	}
}

// cosOrderRowsView 列表本体（rows 逐条）+ 底部：合计/加载更多或分页。
func (a *App) cosOrderRowsView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderListState, scope string, paged bool) {
	if st.err != "" {
		cosErrLine(c, p, st.err)
	}
	if st.loading || st.busy && len(st.rows) == 0 {
		cosLoadingLine(c, p)
		return
	}
	// 合计如实：B=filtered_total/total；A=前端筛命中 + 已扫/服务端 filtered_total。
	if st.rule != "" {
		head := fmt.Sprintf("前端筛（无服务端 rule 参数）：命中 %s %d 条 · 已扫描 %d / 服务端 filtered_total %d（total %d）",
			st.rule, len(st.rows), st.scanned, st.filteredTotal, st.total)
		ui.Text(c, head).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(2).Wrap()
	} else {
		head := fmt.Sprintf("合计 %d 条（total %d）", st.filteredTotal, st.total)
		ui.Text(c, head).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
	}
	if len(st.rows) == 0 && !st.busy {
		cosEmptyLine(c, p, "没有匹配的订单")
		return
	}
	for i := range st.rows {
		a.cosOrderRowView(c, s, p, st, st.rows[i], scope, i)
	}
	// 分页/加载更多
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		if paged {
			if st.offset > 0 {
				prev := ui.ButtonBase(c.Key(s.key("ord-prev-" + scope))).Shrink(0).Label("上一页")
				prev.Children(func() { ui.Text(c, "上一页").FontSize(textXs).TextColor(p.MutedForeground) })
				if prev.Clicked() && !st.busy {
					st.offset -= st.limit
					if st.offset < 0 {
						st.offset = 0
					}
					// 直接拉该 offset 一页（不走 Reload，因为 Reload 会把 offset 归 0）
					c2 := s.client
					if c2 != nil {
						st.busy = true
						off, status, q := st.offset, st.status, strings.TrimSpace(st.q)
						go func() {
							pv, err := c2.orderProgressFiltered(st.limit, off, status, q, st.dateFrom, st.dateTo, false)
							a.cosMutateState(s, func() {
								st.busy = false
								if err != nil {
									st.err = err.Error()
									return
								}
								st.rows = pv.Orders
								st.total, st.filteredTotal = pv.TotalOrders, pv.FilteredTotal
							})
						}()
					}
				}
			}
			nextOff := st.offset + len(st.rows)
			if nextOff < st.filteredTotal && len(st.rows) > 0 {
				nb := ui.ButtonBase(c.Key(s.key("ord-next-" + scope))).Shrink(0).Label("下一页")
				nb.Children(func() { ui.Text(c, "下一页").FontSize(textXs).TextColor(p.Primary) })
				if nb.Clicked() && !st.busy {
					a.cosOrderListMore(s, st)
				}
			}
			ui.Text(c, fmt.Sprintf("%d–%d / %d", st.offset+1, st.offset+len(st.rows), st.filteredTotal)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			return
		}
		if st.busy {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground)
			return
		}
		if !st.exhausted {
			mb := ui.ButtonBase(c.Key(s.key("ord-more-" + scope))).Shrink(0).Label("加载更多")
			mb.Children(func() { ui.Text(c, "加载更多").FontSize(textXs).TextColor(p.Primary) })
			if mb.Clicked() {
				a.cosOrderListMore(s, st)
			}
			ui.Text(c, fmt.Sprintf("已扫描 %d / %d", st.scanned, st.filteredTotal)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		} else {
			ui.Text(c, fmt.Sprintf("已扫完 %d 条（过滤服务端 filtered_total）", st.scanned)).
				FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
		}
	})
}

// cosOrderRowView 一行订单：状态徽标 + 单号 + 客户/商品 + business_date/超期 + 命中规则标签；
// 点行展开单笔生命周期（cosOrderLifecycleView）。
func (a *App) cosOrderRowView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderListState, o cosOrderRow, scope string, idx int) {
	key := fmt.Sprintf("ord-row-%s-%s", scope, o.ExternalID)
	open := st.detailID == o.ExternalID
	b := ui.ButtonBase(c.Key(s.key(key))).FillWidth().Shrink(0).Radius(radiusXs).
		Padding(5, 6).AlignItems(ui.Start).Margin(2, 0, 0, 0).Label(o.ExternalID)
	if open {
		b.Background(p.Muted.Alpha(0.5))
	} else if b.Hovered() {
		b.Background(p.Muted.Alpha(0.3))
	}
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(o.ExternalID)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			g2Badge(c, cosFSLabel(o.FulfillmentStatus), cosFSInk(p, o.FulfillmentStatus), ui.Color{}, p.Border)
			ui.Text(c, orDash(o.Customer)).FontSize(textXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			due := orDash(o.BusinessDate)
			if o.AgeDays > 0 {
				due += fmt.Sprintf(" · 已过 %d 天", o.AgeDays)
			}
			ui.Text(c, due).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		})
		if g := strings.TrimSpace(o.Goods); g != "" {
			ui.Text(c, g).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
		}
		if len(o.RuleHits) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(4).Margin(2, 0, 0, 0).Children(func() {
				for _, h := range o.RuleHits {
					txt := h.Rule + " " + h.Title
					if h.OverdueDays != nil {
						txt += fmt.Sprintf(" · 超期 %d 天", *h.OverdueDays)
					}
					ink := p.MutedForeground
					switch h.Severity {
					case "error":
						ink = p.Destructive
					case "warn":
						ink = cvIndAmber(p)
					}
					g2Badge(c, txt, ink, ui.Color{}, p.Border)
				}
			})
		}
	})
	if b.Clicked() {
		a.cosOrderDetailToggle(s, st, o.ExternalID)
	}
	if open {
		// 单笔生命周期展开区
		ui.Column(c).FillWidth().Margin(2, 0, 2, 0).Padding(8).Radius(radiusXs).
			Background(p.Muted.Alpha(0.35)).Children(func() {
			if st.detailLoading {
				cosLoadingLine(c, p)
				return
			}
			if st.detailErr != "" {
				cosErrLine(c, p, st.detailErr)
				return
			}
			if st.detail != nil {
				a.cosOrderLifecycleView(c, s, p, st.detail, st.detailObj)
			}
		})
	}
}

// cosOrderLifecycleView 单笔生命周期：当前节点/路径/建议动作/断点/节点时间线/命中告警。
func (a *App) cosOrderLifecycleView(c *ui.Context, s *cosPanel, p *theme.Palette, lc *cosOrderLifecycle, obj map[string]any) {
	// 单号行（创始人 2026-12-28「显示单号」+「想复制单号粘贴到对话，复制不了」）：
	// 文本 Selectable（可拖选）+ 挨着放小复制钮（同抽屉消息复制 ghostIcon+
	// WriteClipboard，点一下进剪贴板）；父单号同款。缺父单号不显示不编。
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(2).Margin(0, 0, 0, 2).Children(func() {
		ui.Text(c, "单号 "+orDash(lc.ExternalID)).Selectable().FontSize(textXs).
			TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		if (ghostIcon{w: 19.5, radius: radiusMd, icon: 11.4, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, luCopy, "复制单号").Clicked() {
			c.WriteClipboard(strings.TrimSpace(lc.ExternalID))
		}
		if pn := strings.TrimSpace(lc.ParentOrderNo); pn != "" {
			ui.Text(c, "· 父单号 "+pn).Selectable().FontSize(textXs).
				TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			if (ghostIcon{w: 19.5, radius: radiusMd, icon: 11.4, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, luCopy, "复制父单号").Clicked() {
				c.WriteClipboard(pn)
			}
		}
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "当前："+orDash(lc.CurrentNode)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
		g2Badge(c, cosFSLabel(lc.CurrentStatus), cosFSInk(p, lc.CurrentStatus), ui.Color{}, p.Border)
		ui.Text(c, orDash(lc.Path)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
	})
	if lc.SyncAbnormal {
		ui.Text(c, "同步异常（源端状态待核）").FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0)
	}
	if lc.Breakpoint != nil && strings.TrimSpace(lc.Breakpoint.Reason) != "" {
		ui.Text(c, fmt.Sprintf("断点 %s · 责任 %s：%s", orDash(lc.Breakpoint.Rule), orDash(lc.Breakpoint.Owner), lc.Breakpoint.Reason)).
			FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		if na := strings.TrimSpace(lc.Breakpoint.NextAction); na != "" {
			ui.Text(c, "下一步："+na).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}
	if s := strings.TrimSpace(lc.RecommendedAction); s != "" {
		ui.Text(c, "建议动作："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if len(lc.Alerts) > 0 {
		for _, al := range lc.Alerts {
			ui.Text(c, fmt.Sprintf("命中 %s（%s）%s", orDash(al.Rule), orDash(al.Verdict), orDash(al.Note))).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}
	if len(lc.Nodes) > 0 {
		var parts []string
		for _, n := range lc.Nodes {
			mark := ""
			switch n.State {
			case "done":
				mark = "✓"
			case "warn":
				mark = "⚠"
			}
			t := n.Label
			if mark != "" {
				t = mark + " " + t
			}
			if n.EnteredAt != "" {
				t += "（" + n.EnteredAt + "）"
			}
			parts = append(parts, t)
		}
		ui.Text(c, "节点："+strings.Join(parts, " → ")).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(2, 0, 0, 0).Wrap()
	}
	// 「照这单再下一单」（创始人 2026-12-28）：从对象字段带出 客户/商品/数量/交货/收货人
	// /电话/地址 → 拼成与 Web 控制台「生成下单语句」同一格式的句子 → 人点确认 → 直接
	// 发到 #上线·下单（fulfillment）频道（与 Web 表单「发送」同一个接口，不跳 Web）。
	// 也可只复制；缺对象字段不画（不编）。
	if len(obj) > 0 {
		cust := cosStrField(obj, "customer_name")
		if cust == "" {
			cust = lc.Customer
		}
		goods := cosStrField(obj, "goods_name")
		if goods == "" {
			goods = lc.Goods
		}
		date := cosStrField(obj, "planned_ship_date")
		if date == "" {
			date = cosStrField(obj, "delivery_date")
		}
		sent := cosReorderSentence(cust, goods, cosQuantityText(obj["quantity"]), date,
			cosStrField(obj, "receiver_name"), cosStrField(obj, "receiver_phone"), cosStrField(obj, "dropoff_address"))
		key := "reorder-" + lc.ExternalID
		if !cosapprUI().expanded[key] {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
				rb := ui.PrimaryButton(c, "照这单再下一单（发到 #上线·下单）").Key(s.key("ord-reorder-" + lc.ExternalID))
				rb.Shrink(0)
				if rb.Clicked() {
					cosapprUI().expanded[key] = true
				}
				cp := ui.ButtonBase(c.Key(s.key("ord-reorder-copy-" + lc.ExternalID))).Shrink(0).Label("复制")
				cp.Children(func() { ui.Text(c, "复制").FontSize(textXs).TextColor(p.MutedForeground) })
				if cp.Clicked() {
					c.WriteClipboard(sent)
					a.cosMutateState(s, func() { s.note = "已复制下单语句" })
				}
			})
			ui.Text(c, sent).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
		} else {
			ui.Text(c, "将发送到 #上线·下单（发送人=当前登录账号；发送后仍要人在 waylink 录单）：").
				FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
			ui.Text(c, sent).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(3).Wrap()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ok := ui.PrimaryButton(c, "确认发送").Key(s.key("ord-reorder-ok-" + lc.ExternalID))
				ok.Shrink(0)
				if ok.Clicked() {
					a.cosOrderReorderSend(s, lc.ExternalID, sent)
				}
				cc := ui.ButtonBase(c.Key(s.key("ord-reorder-cancel-" + lc.ExternalID))).Shrink(0).Label("取消")
				cc.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
				if cc.Clicked() {
					delete(cosapprUI().expanded, key)
				}
			})
		}
	}
}

// cosOrderReorderSend 确认后把下单语句发到 #上线·下单（fulfillment）频道——
// 与控制台「盛包下单 → 生成下单语句 → 发送」同一个接口（POST /slack/channels/{slug}/messages），
// 客户端里一步到位不用跳 Web。人点「确认发送」才发；发送人=当前登录租户账号
// （平台管理员在 RLS 下只读→ 500，会显示人话提示：换租户账号登录）。
func (a *App) cosOrderReorderSend(s *cosPanel, id, sent string) {
	client := s.client
	key := "reorder-" + id
	go func() {
		err := client.cosBoardPostMessage("fulfillment", sent)
		a.cosMutateState(s, func() {
			if err != nil {
				s.note = "发送失败：" + err.Error()
				return
			}
			delete(cosapprUI().expanded, key)
			s.note = "已发到 #上线·下单（下单语句）——下一步：人去 waylink 录单"
		})
	}()
}

// cosRuleOrdersSection 异常分区规则卡的「看订单 ▾」+ 展开区。
func (a *App) cosRuleOrdersSection(c *ui.Context, s *cosPanel, p *theme.Palette, rule string) {
	st := cosAlertsRuleOrders[rule]
	if st == nil || !st.open {
		return
	}
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		a.cosOrderListFilter(c, s, p, st, "rules-"+rule)
		a.cosOrderRowsView(c, s, p, st, "rules-"+rule, false)
	})
}

// cosRuleOrdersBtn 规则卡上的「看订单 ▾」小文字钮（open 才拉数，懒加载）。
func (a *App) cosRuleOrdersBtn(c *ui.Context, s *cosPanel, p *theme.Palette, rule string) ui.Element {
	st := cosRuleOrdersSt(rule)
	lbl := "看订单 ▾"
	if st.open {
		lbl = "收起订单 ▴"
	}
	b := ui.ButtonBase(c.Key(s.key("alerts-orders-" + rule))).Shrink(0).Label(lbl)
	b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
	if b.Clicked() {
		st.open = !st.open
		if st.open && len(st.rows) == 0 && !st.loading && st.err == "" {
			a.cosOrderListReload(s, st)
		}
	}
	return b
}

// cosOrdersTabView 订单分区的「订单」列表区（服务端分页 20/页 + 搜索 + 状态筛选 + 点行看生命周期）。
func (a *App) cosOrdersTabView(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosOrdersListState()
	if len(st.rows) == 0 && !st.busy && st.err == "" && st.filteredTotal == 0 && st.total == 0 {
		a.cosOrderListReload(s, st) // 首开拉一页
	}
	a.cosOrderListFilter(c, s, p, st, "orders-tab")
	a.cosOrderRowsView(c, s, p, st, "orders-tab", true)
}
