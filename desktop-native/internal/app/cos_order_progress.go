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
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 数据模型 ----

type cosOrderHit struct {
	Rule          string `json:"rule"`
	Title         string `json:"title"`
	Severity      string `json:"severity"`
	OverdueDays   *int   `json:"overdue_days"`
	ThresholdDays *int   `json:"threshold_days"`
}

type cosOrderRow struct {
	ExternalID        string        `json:"external_id"`
	OrderNo           string        `json:"order_no"`
	Customer          string        `json:"customer"`
	Goods             string        `json:"goods"`
	FulfillmentStatus string        `json:"fulfillment_status"`
	BusinessDate      string        `json:"business_date"`
	AgeDays           int           `json:"age_days"`
	WarehouseMode     string        `json:"warehouse_mode"`
	RuleHits          []cosOrderHit `json:"rule_hits"`
	RuleCount         int           `json:"rule_count"`
	BlockerCount      int           `json:"blocker_count"`
	MaxOverdueDays    int           `json:"max_overdue_days"`
	// 2026-12-31：后端新增的真实金额（整数分）与下单数量；缺失为 null（不补 0，不拿其它数量冒充）。
	AmountCents *int64   `json:"amount_cents"`
	Quantity    *float64 `json:"quantity"`
	// 敏感字段被掩码时后端额外标 hidden；区别于「源端未提供」。
	AmountHidden   bool `json:"amount_hidden"`
	QuantityHidden bool `json:"quantity_hidden"`
}

type cosOrderProgress struct {
	TotalOrders     int           `json:"total_orders"`
	FilteredTotal   int           `json:"filtered_total"`
	Limit           int           `json:"limit"`
	Offset          int           `json:"offset"`
	BusinessDay     string        `json:"business_day"`
	GeneratedAt     string        `json:"generated_at"`
	BusinessDateMin string        `json:"business_date_min"`
	BusinessDateMax string        `json:"business_date_max"`
	Orders          []cosOrderRow `json:"orders"`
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
		Rule            string `json:"rule"`
		NodeLabel       string `json:"node_label"`
		Severity        string `json:"severity"`
		Reason          string `json:"reason"`
		Owner           string `json:"owner"`
		NextAction      string `json:"next_action"`
		CurrentStep     string `json:"current_step"`
		CurrentStepName string `json:"current_step_name"`
		WorkflowStatus  string `json:"workflow_status"`
	} `json:"breakpoint"`
}

// orderProgress 拉订单进度页（只读）。statusCSV/q 为空不传该参数。
func (c *cosClient) orderProgress(limit, offset int, statusCSV, q string, onlyBlocked bool) (*cosOrderProgress, error) {
	return c.orderProgressFiltered(limit, offset, statusCSV, q, "", "", onlyBlocked)
}

// orderProgressFiltered 同上，另带 business_date 闭区间筛选（后端真值：
// date_from/date_to 参数存在，照 console slack.html 请求串钉死）。
func (c *cosClient) orderProgressFiltered(limit, offset int, statusCSV, q, dateFrom, dateTo string, onlyBlocked bool) (*cosOrderProgress, error) {
	return c.orderProgressFilteredMore(limit, offset, statusCSV, q, dateFrom, dateTo, onlyBlocked, "", "", "")
}

// orderProgressFilteredMore 在 orderProgressFiltered 基础上再带后端真参数 customer/goods/rule
// （客户/商品子串、单条规则精确命中）——仅新工作台订单列表使用；旧调用保持空值不传。
func (c *cosClient) orderProgressFilteredMore(limit, offset int, statusCSV, q, dateFrom, dateTo string, onlyBlocked bool,
	customer, goods, rule string) (*cosOrderProgress, error) {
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
	if s := strings.TrimSpace(customer); s != "" {
		path += "&customer=" + urlQueryEscape(s)
	}
	if s := strings.TrimSpace(goods); s != "" {
		path += "&goods=" + urlQueryEscape(s)
	}
	if s := strings.ToUpper(strings.TrimSpace(rule)); s != "" {
		path += "&rule=" + urlQueryEscape(s)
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
		"/objects/order?limit=1&external_id=" + urlQueryEscape(strings.TrimSpace(externalID))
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

// cosOrderRowMatchesQ 单条订单是否命中搜索词——与后端 order-progress 的 q 口径一致
// （2026-12-29 local-8010 b154a52d 实测：大小写不敏感的整串包含，在 external_id/
// customer/goods 三字段拼串上匹配；无分词 AND——多词带空格按字面整串匹配，通常 0 命中）。
// 后端已分页返回，客户端不再二次过滤（会破坏 filtered_total 口径）；此函数是口径锚点，
// 供守卫测试钉住语义，防止前后端口径漂移。
func cosOrderRowMatchesQ(o cosOrderRow, q string) bool {
	needle := strings.ToLower(strings.TrimSpace(q))
	if needle == "" {
		return true
	}
	hay := strings.ToLower(strings.Join([]string{o.ExternalID, o.Customer, o.Goods}, " "))
	return strings.Contains(hay, needle)
}

// cosOrderQMultiHint 多词搜索提示：后端 q 无分词 AND，多词带空格按整串匹配多半查不到，
// 给拆分建议（最多列前 3 个词）。
func cosOrderQMultiHint(q string) string {
	toks := strings.Fields(strings.TrimSpace(q))
	if len(toks) < 2 {
		return ""
	}
	show := toks
	if len(show) > 3 {
		show = show[:3]
	}
	return "多词组合搜索后端不支持（按整串模糊匹配单号/客户/商品）；可拆开搜，如「" +
		strings.Join(show, "」「") + "」"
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
	customer      string // 客户子串筛选（后端 customer 真参数）
	goods         string // 商品子串筛选（后端 goods 真参数）
	ruleFilter    string // 单条规则精确筛选（后端 rule 真参数；与 A 场景固定下钻的 rule 分开）
	dateFrom      string // 业务日筛选起（后端 date_from 真参数）
	dateTo        string // 业务日筛选止（后端 date_to 真参数）
	rule          string // 非空 → 前端按 rule_hits 筛（A 场景）
	onlyBlocked   bool   // 只看有规则命中（后端 only_blocked=true 真参数）
	generatedAt   string // 列表数据生成时间（服务端 generated_at）
	scanned       int
	exhausted     bool
	busy          bool // 加载中（首次/翻页/筛选）

	// 单笔生命周期（点行展开）
	detailID      string
	detailLoading bool
	detailErr     string
	detail        *cosOrderLifecycle
	detailObj     map[string]any // 该单的对象字段（objects/order，用于「照这单再下一单」）

	// 搜索防抖与请求防乱序（2026-12-29 创始人反馈订单页搜索报错+要模糊查询）：
	// reqSeq 每次从头重载 +1，响应回来时代次不符就丢弃（旧 q/旧租户结果不回写）；
	// debSeq/debTimer 是 q 输入的 500ms 防抖（停顿自动查一次），直搜/切状态/清空会作废它。
	reqSeq   int
	debSeq   int
	debTimer *time.Timer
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

// 搜索防抖时长（输入停顿后自动查一次；点搜索/回车立即查）；测试可调小提速。
var cosOrderSearchDebounce = 500 * time.Millisecond

// cosOrderDatesOK 业务日起止都可以直接用后端参数：都空、或都合法（半截非法不自动发，
// 提示行已说明样式；此时点「搜索」仍会发，由后端 422 中文报错）。
func cosOrderDatesOK(st *cosOrderListState) bool {
	df, dt := strings.TrimSpace(st.dateFrom), strings.TrimSpace(st.dateTo)
	return (df == "" || cosDateIsValid(df)) && (dt == "" || cosDateIsValid(dt))
}

// cosOrderListKickNow 立即从头重载：点「搜索」/回车/切状态/日期改定/清空筛选/重试。
// 顺带作废挂起的 q 防抖（cosOrderListReload 内统一处理）。
func (a *App) cosOrderListKickNow(s *cosPanel, st *cosOrderListState) {
	a.cosOrderListReload(s, st)
}

// cosOrderListKickDebounced q 输入变化后停顿 500ms 自动重载（继续输入重新计时）。
// 挂起期间点搜索/切状态/清空会作废它（debSeq 代次比对）；换租户后也不发。
// 定时器回调只调 cosMutateState（UI 线程落定），不直接摸状态。
func (a *App) cosOrderListKickDebounced(s *cosPanel, st *cosOrderListState) {
	c := s.client
	if c == nil {
		return
	}
	tenant, _ := c.tenantInfo()
	st.debSeq++
	seq := st.debSeq
	if st.debTimer != nil {
		st.debTimer.Stop()
	}
	st.debTimer = time.AfterFunc(cosOrderSearchDebounce, func() {
		a.cosMutateState(s, func() {
			if st.debSeq != seq || s.client != c {
				return // 已被更新的输入或直搜作废；或面板已换客户端
			}
			if cur, _ := c.tenantInfo(); cur != tenant {
				return // 换租户：旧租户的搜索不带给新租户
			}
			a.cosOrderListReload(s, st)
		})
	})
}

// cosOrderListReload 从头加载（首开/筛选变化/刷新）：B 拉一页 20；A 循环拉服务端 200/页
// 直到凑够 ≥limit 条命中或扫完（前端筛）。
// 防乱序：每次调用 reqSeq+1，响应回来时代次不符就丢弃——旧 q/旧租户的响应不会覆盖新结果
// （此前 st.busy 直接吞掉新的筛选请求，输入变化会被静默丢弃，且旧响应回写误导）。
func (a *App) cosOrderListReload(s *cosPanel, st *cosOrderListState) {
	// 作废挂起防抖（直搜/切状态/清空/重试直接调用都不再等防抖）
	if st.debTimer != nil {
		st.debTimer.Stop()
		st.debTimer = nil
	}
	st.debSeq++
	st.reqSeq++
	seq := st.reqSeq
	st.busy, st.err = true, ""
	st.offset, st.scanned, st.exhausted = 0, 0, false
	// 刷新/筛选在途时保留旧行，响应回来整体替换（Orca 审计 #8：刷新不吃掉旧数据）；
	// 错误态由 notice/表格上方错误行提示，不再整页闪空。
	c := s.client
	if c == nil {
		st.busy, st.err = false, "COS 客户端未就绪"
		return
	}
	tenant, _ := c.tenantInfo()
	rule, status, q, limit, df, dt, onlyBlocked := st.rule, st.status, strings.TrimSpace(st.q), st.limit, st.dateFrom, st.dateTo, st.onlyBlocked
	custFilter, goodsFilter, ruleFilter := strings.TrimSpace(st.customer), strings.TrimSpace(st.goods), strings.TrimSpace(st.ruleFilter)
	// 代次/租户守卫：响应回来时先看还是不是「这一轮」、还在不在「这个租户」。
	fresh := func() bool {
		if seq != st.reqSeq {
			return false
		}
		if cur, _ := c.tenantInfo(); cur != tenant {
			return false // 换租户：旧租户结果不回写（2026-12-28 真机教训同款守卫）
		}
		return true
	}
	go func() {
		if rule == "" {
			pv, err := c.orderProgressFilteredMore(limit, 0, status, q, df, dt, onlyBlocked,
				custFilter, goodsFilter, ruleFilter)
			a.cosMutateState(s, func() {
				if !fresh() {
					return
				}
				st.busy = false
				if err != nil {
					st.err = err.Error()
					return
				}
				st.rows = pv.Orders
				st.total, st.filteredTotal = pv.TotalOrders, pv.FilteredTotal
				st.generatedAt = pv.GeneratedAt
			})
			return
		}
		// A：规则下钻——前端筛。服务端 200/页循环，最多 5 页一回合。
		var hits []cosOrderRow
		scanned := 0
		filteredTotal, total := 0, 0
		generatedAt := ""
		exhausted := false
		for round := 0; round < 5 && len(hits) < limit; round++ {
			pv, err := c.orderProgressFiltered(200, scanned, status, q, df, dt, onlyBlocked)
			if err != nil {
				a.cosMutateState(s, func() {
					if !fresh() {
						return
					}
					st.busy = false
					st.err = err.Error()
				})
				return
			}
			total, filteredTotal = pv.TotalOrders, pv.FilteredTotal
			generatedAt = pv.GeneratedAt
			scanned += len(pv.Orders)
			hits = append(hits, cosOrderFilterRule(pv.Orders, rule)...)
			if len(pv.Orders) == 0 || scanned >= pv.FilteredTotal {
				exhausted = true
				break
			}
		}
		a.cosMutateState(s, func() {
			if !fresh() {
				return
			}
			st.busy = false
			st.rows = hits
			st.total, st.filteredTotal = total, filteredTotal
			st.generatedAt = generatedAt
			st.scanned, st.exhausted = scanned, exhausted
		})
	}()
}

// cosOrderListMore 「加载更多」：B 翻下一页；A 继续扫描下一批（前端筛）。
// 与 Reload 同款代次/租户守卫：期间若有新筛选/翻页/换租户，本次结果不回写。
func (a *App) cosOrderListMore(s *cosPanel, st *cosOrderListState) {
	if st.busy || st.exhausted {
		return
	}
	c := s.client
	if c == nil {
		return
	}
	st.busy = true
	seq := st.reqSeq
	tenant, _ := c.tenantInfo()
	rule, status, q, df, dt, onlyBlocked := st.rule, st.status, strings.TrimSpace(st.q), st.dateFrom, st.dateTo, st.onlyBlocked
	custFilter, goodsFilter, ruleFilter := strings.TrimSpace(st.customer), strings.TrimSpace(st.goods), strings.TrimSpace(st.ruleFilter)
	fresh := func() bool {
		if seq != st.reqSeq {
			return false
		}
		if cur, _ := c.tenantInfo(); cur != tenant {
			return false
		}
		return true
	}
	if rule == "" {
		next := st.offset + st.limit
		go func() {
			pv, err := c.orderProgressFilteredMore(st.limit, next, status, q, df, dt, onlyBlocked,
				custFilter, goodsFilter, ruleFilter)
			a.cosMutateState(s, func() {
				if !fresh() {
					return
				}
				st.busy = false
				if err != nil {
					st.err = err.Error()
					return
				}
				st.offset = next
				st.rows = pv.Orders
				st.total, st.filteredTotal = pv.TotalOrders, pv.FilteredTotal
				st.generatedAt = pv.GeneratedAt
			})
		}()
		return
	}
	scanned := st.scanned
	go func() {
		var hits []cosOrderRow
		filteredTotal, total := st.filteredTotal, st.total
		generatedAt := st.generatedAt
		exhausted := false
		for round := 0; round < 5 && len(hits) < st.limit; round++ {
			pv, err := c.orderProgressFiltered(200, scanned, status, q, df, dt, onlyBlocked)
			if err != nil {
				a.cosMutateState(s, func() {
					if !fresh() {
						return
					}
					st.busy = false
					st.err = err.Error()
				})
				return
			}
			total, filteredTotal = pv.TotalOrders, pv.FilteredTotal
			generatedAt = pv.GeneratedAt
			scanned += len(pv.Orders)
			hits = append(hits, cosOrderFilterRule(pv.Orders, rule)...)
			if len(pv.Orders) == 0 || scanned >= pv.FilteredTotal {
				exhausted = true
				break
			}
		}
		a.cosMutateState(s, func() {
			if !fresh() {
				return
			}
			st.busy = false
			st.rows = append(st.rows, hits...)
			st.total, st.filteredTotal = total, filteredTotal
			st.generatedAt = generatedAt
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
// scope 区分实例（"rules-R4" / "orders-tab"）保证 Key 不撞。搜索交互（2026-12-29 修）：
// q 边打边防抖 500ms 自动查（停顿触发）；点「搜索」/回车立即查；状态/日期改定/清空立即查
// 并作废挂起的防抖；半截非法日期不自动发（样式提示行说明，后端 date_from/date_to 真参数）。
func (a *App) cosOrderListFilter(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderListState, scope string) {
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		// 状态下拉（select 等价物）：当前选项打勾，选后立即从头重载
		ui.PopoverMenuButton(c, cosFSStatusLabel(st.status), func(m *ui.Menu) {
			for _, o := range cosFSStatusOptions {
				it := m.Item(o[1]).Checked(o[0] == st.status)
				if it.Chosen() {
					st.status = o[0]
					a.cosOrderListKickNow(s, st)
				}
			}
		})
		// q 输入：边打边防抖（同仓 cosListTextPrev 变化探测底座）；回车/搜索钮立即查。
		qPrev, qSeen := cosListTextPrev[&st.q]
		qIn := ui.TextInput(c.Key(s.key("ord-q-"+scope)), &st.q).Grow(1).MinWidth(0).Placeholder("搜单号 / 客户 / 商品")
		if qSeen && qPrev != st.q {
			cosListTextPrev[&st.q] = st.q
			a.cosOrderListKickDebounced(s, st)
		} else if !qSeen {
			cosListTextPrev[&st.q] = st.q
		}
		if qIn.Submitted() {
			a.cosOrderListKickNow(s, st)
		}
		// 日期输入：改定（合法或清空）立即重载；半截非法不自动发，等样式提示行把关。
		dfPrev, dfSeen := cosListTextPrev[&st.dateFrom]
		ui.Box(c).Width(118).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("ord-df-"+scope)), &st.dateFrom).Placeholder("业务日 起")
		})
		if dfSeen && dfPrev != st.dateFrom {
			cosListTextPrev[&st.dateFrom] = st.dateFrom
			if cosOrderDatesOK(st) {
				a.cosOrderListKickNow(s, st)
			}
		} else if !dfSeen {
			cosListTextPrev[&st.dateFrom] = st.dateFrom
		}
		dtPrev, dtSeen := cosListTextPrev[&st.dateTo]
		ui.Box(c).Width(118).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("ord-dt-"+scope)), &st.dateTo).Placeholder("业务日 止")
		})
		if dtSeen && dtPrev != st.dateTo {
			cosListTextPrev[&st.dateTo] = st.dateTo
			if cosOrderDatesOK(st) {
				a.cosOrderListKickNow(s, st)
			}
		} else if !dtSeen {
			cosListTextPrev[&st.dateTo] = st.dateTo
		}
		sb := ui.ButtonBase(c.Key(s.key("ord-search-" + scope))).Shrink(0).Label("搜索")
		sb.Children(func() { ui.Text(c, "搜索").FontSize(textXs).TextColor(p.Primary) })
		if sb.Clicked() {
			a.cosOrderListKickNow(s, st)
		}
		if st.q != "" || st.status != "" || st.dateFrom != "" || st.dateTo != "" {
			cb := ui.ButtonBase(c.Key(s.key("ord-clear-" + scope))).Shrink(0).Label("清空筛选")
			cb.Children(func() { ui.Text(c, "清空筛选").FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1) })
			if cb.Clicked() {
				st.q, st.status, st.dateFrom, st.dateTo = "", "", "", ""
				cosListSyncPrev(&st.q) // 外部直改后同步探测基线，避免下一帧误报「变化」再拉一次
				cosListSyncPrev(&st.dateFrom)
				cosListSyncPrev(&st.dateTo)
				a.cosOrderListKickNow(s, st)
			}
		}
	})
	if df, dt := strings.TrimSpace(st.dateFrom), strings.TrimSpace(st.dateTo); df != "" && !cosDateIsValid(df) || dt != "" && !cosDateIsValid(dt) {
		ui.Text(c, "业务日期样式请照 2026-12-29 填（样式不对不会生效）").FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0)
	}
	if st.rule == "" && (st.dateFrom != "" || st.dateTo != "") {
		ui.Text(c, "业务日筛选走后端日期参数，不是本地过滤").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
	}
	if hint := cosOrderQMultiHint(st.q); hint != "" {
		ui.Text(c, hint).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
}

// cosOrderRowsView 列表本体（rows 逐条）+ 底部：合计/加载更多或分页。
func (a *App) cosOrderRowsView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosOrderListState, scope string, paged bool) {
	if st.err != "" {
		cosErrLine(c, p, st.err)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
			rb := ui.ButtonBase(c.Key(s.key("ord-retry-" + scope))).Shrink(0).Label("重试")
			rb.Children(func() { ui.Text(c, "重试").FontSize(textXs).TextColor(p.Primary) })
			if rb.Clicked() {
				a.cosOrderListReload(s, st)
			}
			ui.Text(c, "按当前筛选重新加载（搜索失败也点这里）").FontSize(textXs).
				TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		if len(st.rows) == 0 {
			// 报错时不出「合计 N 条 / 没有匹配的订单」：total 是旧值，会误导
			// （创始人截图：合计 10107 条 + 没有匹配的订单 = 旧 total 残留）。
			return
		}
		// 有旧行：保留展示，合计标注「上次结果」（翻页失败等场景 rows 还在）。
	}
	if st.loading || st.busy && len(st.rows) == 0 {
		cosLoadingLine(c, p)
		return
	}
	// 合计如实：B=filtered_total/total；A=前端筛命中 + 已扫/服务端 filtered_total。
	if st.rule != "" {
		head := fmt.Sprintf("前端筛（无服务端 rule 参数）：命中 %s %d 条 · 已扫描 %d / 服务端 filtered_total %d（total %d）",
			st.rule, len(st.rows), st.scanned, st.filteredTotal, st.total)
		if st.err != "" {
			head = "上次结果 · " + head
		}
		ui.Text(c, head).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).MaxLines(2).Wrap()
	} else {
		head := fmt.Sprintf("合计 %d 条（total %d）", st.filteredTotal, st.total)
		if st.err != "" {
			head = "上次结果 · " + head
		}
		ui.Text(c, head).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
	}
	if len(st.rows) == 0 && !st.busy {
		hint := "没有匹配的订单"
		extra := ""
		if q := strings.TrimSpace(st.q); q != "" {
			extra += "搜索：" + q
		}
		if st.status != "" {
			if extra != "" {
				extra += " · "
			}
			extra += "状态：" + cosFSStatusLabel(st.status)
		}
		if extra != "" {
			hint += "（" + extra + "）"
		}
		cosEmptyLine(c, p, hint)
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
						seq := st.reqSeq
						tenant, _ := c2.tenantInfo()
						off, status, q, df, dt, onlyBlocked := st.offset, st.status, strings.TrimSpace(st.q), st.dateFrom, st.dateTo, st.onlyBlocked
						custFilter, goodsFilter, ruleFilter := strings.TrimSpace(st.customer), strings.TrimSpace(st.goods), strings.TrimSpace(st.ruleFilter)
						go func() {
							pv, err := c2.orderProgressFilteredMore(st.limit, off, status, q, df, dt, onlyBlocked,
								custFilter, goodsFilter, ruleFilter)
							a.cosMutateState(s, func() {
								if seq != st.reqSeq {
									return
								}
								if cur, _ := c2.tenantInfo(); cur != tenant {
									return
								}
								st.busy = false
								if err != nil {
									st.err = err.Error()
									return
								}
								st.rows = pv.Orders
								st.total, st.filteredTotal = pv.TotalOrders, pv.FilteredTotal
								st.generatedAt = pv.GeneratedAt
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
				a.cosOrderLifecycleView(c, s, p, st.detail, st.detailObj, "ord")
			}
		})
	}
}

// cosLifecycleActionRedundant 推荐动作与断点的下一步是同一件事时不再重复显示：
// 后端 recommended_action 常是「责任人：<next_action>」。
func cosLifecycleActionRedundant(rec, next string) bool {
	r := strings.Join(strings.Fields(strings.TrimSpace(rec)), " ")
	n := strings.Join(strings.Fields(strings.TrimSpace(next)), " ")
	if r == "" || n == "" {
		return false
	}
	return r == n || strings.HasSuffix(r, n) || strings.HasSuffix(n, r)
}

// cosLifecycleSelfOwned 断点责任人是否就是当前登录账号（只用于说明“归你处理”，不推断权限）。
func cosLifecycleSelfOwned(owner, self string) bool {
	owner, self = strings.TrimSpace(owner), strings.TrimSpace(self)
	if owner == "" || self == "" {
		return false
	}
	return len(cosAlertMentionTargets(owner, self)) == 0
}

// cosLifecycleBreakpointTitle 断点标题：归当前账号处理时直说，否则给出责任人。
func cosLifecycleBreakpointTitle(rule, owner, self string) string {
	r := strings.TrimSpace(rule)
	if r == "" {
		r = "异常"
	}
	if cosLifecycleSelfOwned(owner, self) {
		return "归你处理 · " + r
	}
	if o := strings.TrimSpace(owner); o != "" {
		return "卡点 " + r + " · 责任 " + o
	}
	return "卡点 " + r
}

// cosLifecycleProblemLabel 从原因里取问题短名（冒号前的短语，如「部分发货未发齐」）；
// 过长或不含冒号就不取，避免把整句解释搬进标题。
func cosLifecycleProblemLabel(reason string) string {
	s := strings.TrimSpace(reason)
	if s == "" {
		return ""
	}
	for _, sep := range []string{"：", ":"} {
		if i := strings.Index(s, sep); i > 0 {
			label := strings.TrimSpace(s[:i])
			if n := len([]rune(label)); n > 0 && n <= 24 {
				return label
			}
			break
		}
	}
	return ""
}

// cosOrderLifecycleView 单笔生命周期：先给「卡在哪 + 怎么处理」，规则命中/节点时间线
// 默认收起，不再把同一段说明重复铺三遍；「照这单再下一单」收成底部次要入口。
// scope 区分同一单出现在不同容器（订单列表行 ord / 只读弹层 due）时的状态 key。
func (a *App) cosOrderLifecycleView(c *ui.Context, s *cosPanel, p *theme.Palette, lc *cosOrderLifecycle, obj map[string]any, scope string) {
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
		ui.Text(c, "同步异常（平台状态待核对）").FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0)
	}
	bp := lc.Breakpoint
	var reason, next string
	if bp != nil {
		reason = strings.TrimSpace(bp.Reason)
		next = strings.TrimSpace(bp.NextAction)
	}
	rec := strings.TrimSpace(lc.RecommendedAction)
	self := cosAlertMentionSelfName(s)
	hasBP := bp != nil && (reason != "" || next != "" || strings.TrimSpace(bp.Rule) != "" || strings.TrimSpace(bp.Owner) != "")
	if hasBP {
		// 卡点块：问题短标题 + 关键参数 chips + 下一步短动作 + 入口；长原因/完整步骤收进折叠。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if strings.TrimSpace(bp.Severity) != "" {
				cosStatusPill(c, p, cosOMFocusSeverityLabel(bp.Severity))
			}
			title := cosLifecycleBreakpointTitle(bp.Rule, bp.Owner, self)
			if problem := cosLifecycleProblemLabel(reason); problem != "" && !strings.Contains(title, problem) {
				title += " · " + problem
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		})
		params := cosIssueParamsOf(bp.Rule, reason, lc.CurrentStatus)
		if d := strings.TrimSpace(lc.BusinessDate); d != "" {
			params = append(params, cosIssueParam{Label: "业务日", Value: d})
		}
		if lc.AgeDays > 0 {
			params = append(params, cosIssueParam{Label: "账龄", Value: fmt.Sprintf("%d 天", lc.AgeDays), Tone: "warn"})
		}
		cosIssueParamChips(c, p, params)
		step := strings.TrimSpace(bp.CurrentStepName)
		running := strings.EqualFold(strings.TrimSpace(bp.WorkflowStatus), "in_progress")
		hint := cosWorkRuleHint(bp.Rule)
		if hint == "" {
			hint = next
		}
		if hint == "" {
			hint = rec
		}
		if hint != "" || (step != "" && running) {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				if hint != "" {
					ui.Text(c, "下一步："+hint).FontSize(textSm).TextColor(p.Foreground).FontWeight(500).Grow(1).MinWidth(0).Wrap()
				}
				// 有进行中的流程实例时给出入口：真正的人工推进（如 R10「已确认拆批/补发」）
				// 在流程看板里人点确认；本详情卡只读，不代点。
				if step != "" && running {
					jb := ui.ButtonBase(c.Key(s.key("ord-life-board-" + scope + "-" + lc.ExternalID))).Shrink(0).Label("去流程看板处理 ›")
					jb.Children(func() {
						ui.Text(c, "去流程看板处理 ›").FontSize(textXs).TextColor(p.Primary)
					})
					if jb.Clicked() {
						// 从只读弹层点去流程看板时先关弹层，避免之后回到订单页又弹出旧详情。
						if st := cosOrdersDueDetailSt; st != nil && st.open {
							a.cosOrdersDueDetailClose()
						}
						if cosAskRuleJump(bp.Rule) == cosSecBoard {
							a.cosboardOpenRule(s, bp.Rule)
						} else {
							a.cosEnterSection(s, cosSecBoard)
						}
					}
				}
			})
		}
		if step != "" && running {
			ui.Text(c, "当前步骤："+step).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	} else if rec != "" {
		ui.Text(c, "下一步："+rec).FontSize(textSm).TextColor(p.Foreground).FontWeight(500).Margin(4, 0, 0, 0).Wrap()
	}
	// 完整原因/处理步骤/规则命中/节点时间线默认收起；首屏只留问题、关键参数与下一步。
	var foldLines []string
	if reason != "" {
		foldLines = append(foldLines, "原因："+reason)
	}
	if next != "" {
		foldLines = append(foldLines, "完整处理步骤："+next)
	}
	if hasBP && next != "" && rec != "" && !cosLifecycleActionRedundant(rec, next) {
		foldLines = append(foldLines, "建议动作："+rec)
	}
	if len(lc.Alerts) > 0 {
		foldLines = append(foldLines, "规则命中")
		for _, al := range lc.Alerts {
			parts := make([]string, 0, 5)
			if r := strings.TrimSpace(al.Rule); r != "" {
				parts = append(parts, r)
			}
			if v := strings.TrimSpace(cosHumanOrderMonitorText(al.Verdict)); v != "" {
				parts = append(parts, v)
			}
			if n := strings.TrimSpace(cosHumanOrderMonitorText(al.Note)); n != "" {
				parts = append(parts, n)
			}
			if ow := strings.TrimSpace(al.Owner); ow != "" {
				parts = append(parts, "负责人 "+ow)
			}
			if len(parts) > 0 {
				foldLines = append(foldLines, "• "+strings.Join(parts, " · "))
			}
		}
	}
	if len(lc.Nodes) > 0 {
		foldLines = append(foldLines, "节点")
		for _, n := range lc.Nodes {
			mark := "·"
			switch strings.ToLower(strings.TrimSpace(n.State)) {
			case "done", "completed", "ok":
				mark = "✓"
			case "warn", "warning":
				mark = "⚠"
			}
			label := strings.TrimSpace(n.Label)
			if label == "" {
				label = cosOMNodeLabel(n.Node)
			}
			line := "  " + mark + " " + orDash(label)
			state := cosOMNodeStateLabel(n.State)
			if strings.EqualFold(strings.TrimSpace(n.State), "current") {
				state = "当前"
			}
			if state != "" {
				line += " · " + state
			}
			if r := strings.TrimSpace(n.Rule); r != "" {
				line += " · 规则 " + r
			}
			if ts := strings.TrimSpace(n.EnteredAt); ts != "" {
				line += " · " + cosalertsTime(ts)
			}
			foldLines = append(foldLines, line)
		}
	}
	if len(foldLines) > 0 {
		label := "查看过程与规则明细"
		meta := make([]string, 0, 2)
		if len(lc.Nodes) > 0 {
			meta = append(meta, fmt.Sprintf("节点 %d 个", len(lc.Nodes)))
		}
		if len(lc.Alerts) > 0 {
			meta = append(meta, fmt.Sprintf("规则命中 %d 条", len(lc.Alerts)))
		}
		if len(meta) > 0 {
			label += "（" + strings.Join(meta, " · ") + "）"
		}
		cosOMFold(c, p, "life-"+scope+"-"+lc.ExternalID, label, "收起过程与规则明细", strings.Join(foldLines, "\n"))
	}
	// 「照这单再下一单」（创始人 2026-12-28 的能力保留）：给这单再开一张新单，不是处理
	// 当前卡点的动作。收到详情底部，默认只留一行次要入口；点了才展开下单语句/复制/确认发送。
	// 缺对象字段不画（不编）。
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
		key := "reorder-" + scope + "-" + lc.ExternalID
		if !cosapprUI().expanded[key] {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(8, 0, 0, 0).Children(func() {
				rb := ui.ButtonBase(c.Key(s.key("ord-reorder-" + scope + "-" + lc.ExternalID))).Shrink(0).Label("照这单再下一单 ›")
				rb.Children(func() {
					ui.Text(c, "照这单再下一单 ›").FontSize(textXs).TextColor(p.MutedForeground)
				})
				if rb.Clicked() {
					cosapprUI().expanded[key] = true
				}
			})
		} else {
			ui.Column(c).FillWidth().Margin(8, 0, 0, 0).Children(func() {
				ui.Text(c, "照这单再下一单（发到 #上线·下单）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
				ui.Text(c, "发送人=当前登录账号；发送后仍要人在 waylink 录单：").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				ui.Text(c, sent).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ok := ui.PrimaryButton(c, "确认发送").Key(s.key("ord-reorder-ok-" + scope + "-" + lc.ExternalID))
					ok.Shrink(0)
					if ok.Clicked() {
						a.cosOrderReorderSend(s, scope, lc.ExternalID, sent)
					}
					cp := ui.ButtonBase(c.Key(s.key("ord-reorder-copy-" + scope + "-" + lc.ExternalID))).Shrink(0).Label("复制")
					cp.Children(func() { ui.Text(c, "复制").FontSize(textXs).TextColor(p.MutedForeground) })
					if cp.Clicked() {
						c.WriteClipboard(sent)
						a.cosMutateState(s, func() { s.note = "已复制下单语句" })
					}
					cc := ui.ButtonBase(c.Key(s.key("ord-reorder-cancel-" + scope + "-" + lc.ExternalID))).Shrink(0).Label("取消")
					cc.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
					if cc.Clicked() {
						delete(cosapprUI().expanded, key)
					}
				})
			})
		}
	}
}

// cosOrderReorderSend 确认后把下单语句发到 #上线·下单（fulfillment）频道——
// 与控制台「盛包下单 → 生成下单语句 → 发送」同一个接口（POST /slack/channels/{slug}/messages），
// 客户端里一步到位不用跳 Web。人点「确认发送」才发；发送人=当前登录租户账号
// （平台管理员在 RLS 下只读→ 500，会显示人话提示：换租户账号登录）。
func (a *App) cosOrderReorderSend(s *cosPanel, scope, id, sent string) {
	client := s.client
	key := "reorder-" + scope + "-" + id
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
