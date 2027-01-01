package app

// 「今日工作」分区（2026-12-28 创始人：盛包各角色看今天自己工作进展 + owner 看全局每个
// 环节每个订单进展 + 超期报警 + 明日计划/建议/重点订单客户/待办；无人车看每天任务、
// 完成情况、故障率、车辆数等每日运营）。
//
// 只读聚合：数据全部来自既有 COS 端点（order-lifecycle / alerts / workflows?mine=true /
// workflows overview / approvals / inbox / platform tasks+vehicle-summary+screen-brief），
// 不新造后端 API、不写库、不编数（缺字段如实「—」）。建议是按当前数据确定性推导的
// 文本，不是 AI 编造；点入口可去对应分区处理（写动作仍由人点）。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecWork = "mywork"

// ---- 数据模型 ----

type cosMyWorkData struct {
	Tenant     string
	TenantName string
	Day        string
	UserName   string
	UserID     string
	Email      string
	Role       string
	RoleLabel  string
	Platform   bool
	Scope      string // owner | personal | unmanned

	Lifecycle       *cosOrdersBoard
	Alerts          []cosAlertRule
	Pending         []cosApproval
	Inbox           *cosInbox
	WorkflowsMine   *cosBoardResp
	WorkflowsGlobal *cosBoardResp
	OrderDiff       *cosOrderSnapshotDiff
	DeliveryPlan    *cosDeliveryPlan
	UnmannedTasks   *cosPlatformTasks
	UnmannedVeh     *cosVehicleSummary
	UnmannedScreen  *cosScreenBrief
}

type cosWorkSuggestion struct {
	Priority string // error | warn | info
	Rule     string
	Title    string
	Detail   string
	Action   string
}

type cosWorkFocusOrder struct {
	OrderNo  string
	Customer string
	Goods    string
	Stage    string
	Status   string
	Rule     string
	Reason   string
	AgeDays  int
	Overdue  int
	Priority string
}

type cosWorkFocusCustomer struct {
	Name   string
	Count  int
	Rules  []string
	Orders []string
}

type cosOrderDiffSide struct {
	FulfillmentStatus string   `json:"fulfillment_status"`
	RowStatus         string   `json:"row_status"`
	PlannedQty        *float64 `json:"planned_qty"`
	PickedQty         *float64 `json:"picked_qty"`
	ShippedQty        *float64 `json:"shipped_qty"`
	ReceivableAmount  *float64 `json:"receivable_amount"`
	WarehouseMode     string   `json:"warehouse_mode"`
	Customer          string   `json:"customer"`
	BusinessDate      string   `json:"business_date"`
}

type cosOrderDiffItem struct {
	ExternalID    string            `json:"external_id"`
	Customer      string            `json:"customer"`
	Goods         string            `json:"goods"`
	Changes       []string          `json:"changes"`
	ChangeType    string            `json:"change_type"`
	From          *cosOrderDiffSide `json:"from"`
	To            *cosOrderDiffSide `json:"to"`
	OrderNo       string            `json:"order_no"`
	BusinessDate  string            `json:"business_date"`
	WarehouseMode string            `json:"warehouse_mode"`
	RuleHits      []string          `json:"rule_hits"`
	PrevRuleHits  []string          `json:"prev_rule_hits"`
}

type cosOrderSnapshotDiff struct {
	TenantID      string             `json:"tenant_id"`
	PluginID      string             `json:"plugin_id"`
	DayFrom       string             `json:"day_from"`
	DayTo         string             `json:"day_to"`
	AvailableDays []string           `json:"available_days"`
	Baseline      bool               `json:"baseline"`
	Summary       map[string]int     `json:"summary"`
	TotalChanged  int                `json:"total_changed"`
	TotalItems    int                `json:"total_items"`
	Items         []cosOrderDiffItem `json:"items"`
	Caveats       []string           `json:"caveats"`
}

type cosDeliveryPlanMode struct {
	Mode  string `json:"mode"`
	Label string `json:"label"`
	Pick  int    `json:"pick"`
	Ship  int    `json:"ship"`
}

type cosDeliveryPlanSample struct {
	ExternalID        string `json:"external_id"`
	OrderNo           string `json:"order_no"`
	Customer          string `json:"customer"`
	Goods             string `json:"goods"`
	FulfillmentStatus string `json:"fulfillment_status"`
	WarehouseMode     string `json:"warehouse_mode"`
	PlannedPickDate   string `json:"planned_picking_date"`
	PlannedShipDate   string `json:"planned_ship_date"`
	Via               string `json:"via"`
}

type cosDeliveryPlanDay struct {
	Day       string                  `json:"day"`
	PickTotal int                     `json:"pick_total"`
	ShipTotal int                     `json:"ship_total"`
	ByMode    []cosDeliveryPlanMode   `json:"by_mode"`
	Samples   []cosDeliveryPlanSample `json:"samples"`
}

type cosDeliveryPlan struct {
	FromDay    string `json:"from_day"`
	ToDay      string `json:"to_day"`
	Days       int    `json:"days"`
	OpenOrders int    `json:"open_orders"`
	NoPickDate int    `json:"no_pick_date"`
	NoShipDate int    `json:"no_ship_date"`
	Overdue    struct {
		PickCount int                     `json:"pick_count"`
		ShipCount int                     `json:"ship_count"`
		Samples   []cosDeliveryPlanSample `json:"samples"`
	} `json:"overdue"`
	Plan   []cosDeliveryPlanDay `json:"plan"`
	Totals struct {
		Pick int `json:"pick"`
		Ship int `json:"ship"`
	} `json:"totals"`
	Caveats []string `json:"caveats"`
}

// orderDeliveryPlan 取 7 日交付计划（按计划拣货/发货日 + 仓模式 + 超期）。
func (c *cosClient) orderDeliveryPlan(days int) (*cosDeliveryPlan, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if days <= 0 || days > 14 {
		days = 7
	}
	path := fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/orders/delivery-plan?days=%d", tenant, cosAlertsPlugin, days)
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "交付计划拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosDeliveryPlan
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type cosOrderTimelineDay struct {
	Day               string   `json:"day"`
	CapturedAt        string   `json:"captured_at"`
	Customer          string   `json:"customer"`
	Goods             string   `json:"goods"`
	RowStatus         string   `json:"row_status"`
	FulfillmentStatus string   `json:"fulfillment_status"`
	WarehouseMode     string   `json:"warehouse_mode"`
	BusinessDate      string   `json:"business_date"`
	OrderNo           string   `json:"order_no"`
	ParentOrderNo     string   `json:"parent_order_no"`
	PlannedQty        *float64 `json:"planned_qty"`
	PickedQty         *float64 `json:"picked_qty"`
	ShippedQty        *float64 `json:"shipped_qty"`
	ReceivableAmount  *float64 `json:"receivable_amount"`
	RuleHits          []string `json:"rule_hits"`
	Changes           []string `json:"changes"`
	IsBaseline        bool     `json:"is_baseline"`
}

type cosOrderSnapshotTimeline struct {
	TenantID   string                `json:"tenant_id"`
	ExternalID string                `json:"external_id"`
	Customer   string                `json:"customer"`
	Goods      string                `json:"goods"`
	Count      int                   `json:"count"`
	Days       []cosOrderTimelineDay `json:"days"`
	Caveats    []string              `json:"caveats"`
}

// orderSnapshotTimeline 取单个订单日级时间线（只读）。
func (c *cosClient) orderSnapshotTimeline(externalID string) (*cosOrderSnapshotTimeline, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/orders/order-snapshots/timeline?external_id=%s",
		tenant, cosAlertsPlugin, url.QueryEscape(strings.TrimSpace(externalID)))
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "订单时间线拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosOrderSnapshotTimeline
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// orderSnapshotDiff 取盛包逐单每日进度变化（只读）。
func (c *cosClient) orderSnapshotDiff(limit int) (*cosOrderSnapshotDiff, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	path := fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/orders/order-snapshots/diff?limit=%d", tenant, cosAlertsPlugin, limit)
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有订单每日快照数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "订单每日变化拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosOrderSnapshotDiff
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 客户端只读取数 ----

type cosMyWorkState struct {
	sig     string
	loading bool
	err     string
	data    *cosMyWorkData

	// 单订单日级时间线（点击变化行「时间线」时懒加载；切走/刷新清空）
	timelineFor     string
	timelineLoading bool
	timelineErr     string
	timeline        *cosOrderSnapshotTimeline

	// 逐单每日进度变化的本地搜索（后端快照 diff 接口没有关键词参数）
	diffSearch string
}

var cosMyWorkSt *cosMyWorkState

func cosMyWorkGet() *cosMyWorkState {
	if cosMyWorkSt == nil {
		cosMyWorkSt = &cosMyWorkState{}
	}
	return cosMyWorkSt
}

func (c *cosClient) myIdentity() (uid, email, role, roleLabel string, platform bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.userID, c.email, c.role, c.roleLabel, c.platform
}

// cosWorkflowsMine 拉当前账号名下流程实例（mine=true；与流程看板「我的」同源）。
func (c *cosClient) cosWorkflowsMine(limit int) (*cosBoardResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	path := fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/workflows?limit=%d&offset=0&mine=true",
		tenant, cosAlertsPlugin, limit)
	resp, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有「流程看板」数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "我的任务拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosBoardResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) cosMyWorkEnsure(s *cosPanel) {
	st := cosMyWorkGet()
	cur, tname := s.client.tenantInfo()
	if cur == "" {
		return
	}
	uid, _, role, _, _ := s.client.myIdentity()
	sig := cur + "|" + tname + "|" + uid + "|" + role
	if st.loading || (st.data != nil && st.sig == sig) || (st.err != "" && st.sig == sig) {
		return
	}
	st.loading, st.err, st.sig = true, "", sig
	go func() {
		data, err := a.cosMyWorkFetch(s, sig)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if cur2, _ := s.client.tenantInfo(); cur2 != cur {
				return
			}
			st.loading = false
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = data, ""
		})
	}()
}

func (a *App) cosMyWorkRefresh(s *cosPanel) {
	st := cosMyWorkGet()
	st.sig = ""
	st.timelineFor, st.timeline, st.timelineErr, st.timelineLoading = "", nil, "", false
	a.cosMyWorkEnsure(s)
}

// cosMyWorkOpenTimeline 点某条变化订单的「时间线」：懒加载单订单日级快照时间线。
func (a *App) cosMyWorkOpenTimeline(s *cosPanel, externalID string) {
	st := cosMyWorkGet()
	if st.timelineFor == externalID && st.timeline != nil {
		st.timelineFor, st.timeline, st.timelineErr = "", nil, ""
		return
	}
	tid, _ := s.client.tenantInfo()
	st.timelineFor, st.timeline, st.timelineErr, st.timelineLoading = externalID, nil, "", true
	go func() {
		tl, err := s.client.orderSnapshotTimeline(externalID)
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != tid {
				return
			}
			if st.timelineFor != externalID {
				return
			}
			st.timelineLoading = false
			if err != nil {
				st.timelineErr = err.Error()
				return
			}
			st.timeline, st.timelineErr = tl, ""
		})
	}()
}

func (a *App) cosMyWorkFetch(s *cosPanel, sig string) (*cosMyWorkData, error) {
	c := s.client
	tenant, tname := c.tenantInfo()
	uid, email, role, roleLabel, platform := c.myIdentity()
	d := &cosMyWorkData{
		Tenant: tenant, TenantName: tname, Day: time.Now().Format("2006-01-02"),
		UserID: uid, Email: email, Role: role, RoleLabel: roleLabel, Platform: platform,
		Scope: "personal",
	}
	d.UserName, _, _ = c.cosWhoAmI()
	if roleLabel == "" {
		roleLabel = cosRoleLabel(role, platform)
	}
	d.RoleLabel = roleLabel
	isOwner := role == "owner" && !platform || (role == "owner" && platform)
	if role == "owner" {
		isOwner = true
	}
	if isOwner {
		d.Scope = "owner"
	}
	// 审批分工预判需要设置缓存（个人视角判断「待我批」/「不在分工」）。
	c.fetchApprovalSettings()

	// 人人都有：待批 + 待办/通知。
	if pending, err := c.pending(); err == nil {
		d.Pending = pending
	}
	if in, err := c.inbox(); err == nil {
		d.Inbox = in
	}

	// 无人车：能力注册表（unmanned_workspace）优先；未加载/旧后端回退旧展示名。
	// 能力明确说「不是无人车」时不再用 platform/tasks 可用性兜底，避免把别的租户误认成无人车。
	uvdKnown := false
	if _, ok := cosTenantCapEnabled(s, cosCapKeyUnmannedWorkspace); ok {
		uvdKnown = true
	}
	if cosTenantIsUnmanned(s) {
		d.Scope = "unmanned"
		t, errT := c.platformTasks()
		v, errV := c.vehicleSummary()
		sb, _ := c.screenBrief()
		if errT != nil && errV != nil {
			return nil, fmt.Errorf("当前租户没有无人车平台数据（旧演示租户请切到「无人车运营台账」）")
		}
		d.UnmannedTasks, d.UnmannedVeh, d.UnmannedScreen = t, v, sb
		return d, nil
	}
	if !uvdKnown {
		if t, errT := c.platformTasks(); errT == nil {
			d.Scope = "unmanned"
			d.UnmannedTasks = t
			d.UnmannedVeh, _ = c.vehicleSummary()
			d.UnmannedScreen, _ = c.screenBrief()
			return d, nil
		}
	}

	// 盛包：订单全链路 + 报警 + 流程。
	lc, lerr := c.orderLifecycle()
	if lerr == nil {
		d.Lifecycle = lc
	}
	al, aerr := c.cosAlerts()
	if aerr == nil && al != nil {
		d.Alerts = al.Alerts
	}
	if isOwner {
		if ov, e := c.cosBoardPage(1, 0, "", ""); e == nil {
			d.WorkflowsGlobal = ov
		}
	} else {
		if mine, e := c.cosWorkflowsMine(200); e == nil {
			d.WorkflowsMine = mine
		}
	}
	if diff, e := c.orderSnapshotDiff(20); e == nil {
		d.OrderDiff = diff
	}
	if plan, e := c.orderDeliveryPlan(7); e == nil {
		d.DeliveryPlan = plan
	}
	if lerr != nil && aerr != nil && d.WorkflowsMine == nil && d.WorkflowsGlobal == nil {
		return nil, fmt.Errorf("当前租户没有盛包运营数据源")
	}
	return d, nil
}

// ---- 确定性口径（纯函数，测试靶） ----

var cosWorkRoleRules = map[string][]string{
	"财务经理": {"R2", "R12", "R15"},
	"供应经理": {"R7"},
	"运营经理": {"R3", "R4", "R5", "R8", "R9", "R10", "R11", "R14", "R15"},
	"数据运维": {"R1", "R6"},
	"销售经理": {"R5", "R14"},
}

// cosWorkRuleForRole 个人视角的规则过滤（viewer 销售经理由前端收窄；ops 后端已按角色过滤）。
func cosWorkRuleForRole(rule, roleLabel string) bool {
	if strings.TrimSpace(roleLabel) == "" {
		return true
	}
	switch cosWorkRoleAlias(roleLabel) {
	case "销售经理":
		return rule == "R5" || rule == "R14"
	case "财务经理":
		return rule == "R2" || rule == "R12" || rule == "R15"
	case "供应经理":
		return rule == "R7"
	case "数据运维":
		return rule == "R1" || rule == "R6"
	case "运营经理":
		return rule == "R3" || rule == "R4" || rule == "R5" || rule == "R8" || rule == "R9" || rule == "R10" || rule == "R11" || rule == "R14" || rule == "R15"
	}
	return true
}

// cosWorkRoleAlias 把岗位标签归一到 cosWorkRoleRules 的键。后端 role_label 可能是
// 「运营」「财务」「供应」「仓管」「数据运维」等短名或自定义名（与 profile 的包含匹配一致），
// 若只认「财务经理/运营经理/供应经理」全名，未知标签会退化成「显示全部规则」，导致
// 财务看到 R4、仓管看到 R2 这类串岗。精确键优先，再做包含匹配。
func cosWorkRoleAlias(roleLabel string) string {
	label := strings.TrimSpace(roleLabel)
	if _, ok := cosWorkRoleRules[label]; ok {
		return label
	}
	switch {
	case strings.Contains(label, "财务"):
		return "财务经理"
	case strings.Contains(label, "供应"):
		return "供应经理"
	case strings.Contains(label, "仓"):
		// 仓储/仓管岗的可见规则先归入运营履约集合（R3 待拣、R9 少拣等都在其中），
		// 至少不会串到财务 R2 / 供应 R7；更细的仓管专属规则待后端岗位口径补齐。
		return "运营经理"
	case strings.Contains(label, "销售"):
		return "销售经理"
	case strings.Contains(label, "客户经理"):
		return "销售经理"
	case strings.Contains(label, "数据"):
		return "数据运维"
	case strings.Contains(label, "运营经理"):
		// 注意：prod 的财务/供应/仓管/数据等账号实测共用基础标签「运营」，它们不是运营经理；
		// 不能把通用「运营」收窄成运营规则（会隐藏财务名下的 R2、供应名下的 R7 等本岗任务）。
		// 通用「运营」走下面的兜底（返回原标签 → 显示全部规则），与上线前行为一致。
		return "运营经理"
	}
	return label
}

type cosWorkScopeAlerts struct {
	Rules []cosAlertRule
	Hits  int
}

func cosWorkAlertsFor(d *cosMyWorkData) cosWorkScopeAlerts {
	out := cosWorkScopeAlerts{}
	if d == nil {
		return out
	}
	for _, a := range d.Alerts {
		if d.Scope == "personal" && !cosWorkRuleForRole(a.Rule, d.RoleLabel) {
			continue
		}
		out.Rules = append(out.Rules, a)
		out.Hits += a.Count
	}
	sort.SliceStable(out.Rules, func(i, j int) bool {
		si, sj := cosSeverityRank(out.Rules[i].Severity), cosSeverityRank(out.Rules[j].Severity)
		if si != sj {
			return si < sj
		}
		return out.Rules[i].Count > out.Rules[j].Count
	})
	return out
}

func cosSeverityRank(s string) int {
	switch s {
	case "error":
		return 0
	case "warn":
		return 1
	}
	return 2
}

const cosWorkRuleSuggestion = "规则命中"

var cosWorkRuleActionHints = map[string]string{
	"R1":  "数据运维核实平台数据是否缺失或过期；确认不用清理时走审批（不会自动删除）",
	"R2":  "财务核对签收单并补应收（补应收/改账走审批）",
	"R3":  "仓管安排自仓拣配，运营盯当天进度",
	"R4":  "催签收、查物流；超过时间还没签收或缺客户名的订单，按 R4 清单处理",
	"R5":  "缺客户名（数据质量）：请数据运维在平台补齐客户名，不进默认待办",
	"R7":  "供应经理跟工厂交期，必要时提改交期审批",
	"R8":  "运营核对父子单是否拆批或状态还没同步（只包括还没开始处理的异常父单）",
	"R9":  "仓管先核实少拣/差异，运营确认补发/取消/转后续",
	"R10": "运营核对拆批与剩余发货：找仓管催仓库、找供应经理催工厂",
	"R11": "运营和司机核实签收或验收异常（少签/拒收），平台显示已解决后结束",
	"R12": "财务经理催收逾期应收并登记进展",
	"R14": "运营/销售补客户区域等档案字段（仅已建档客户）",
	"R15": "运营核对送货/签收证据，财务确认调账或补收（12月平衡合拢）",
}

func cosRuleWordByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// cosRuleCodeAt 找规则号 code 在 s 中的位置，要求前后不是字母/数字，且后面不紧跟数字
// （避免 R1 命中 R10/R11/R15）。
func cosRuleCodeAt(s, code string) int {
	from := 0
	for {
		i := strings.Index(s[from:], code)
		if i < 0 {
			return -1
		}
		i += from
		before := i == 0 || !cosRuleWordByte(s[i-1])
		after := i+len(code) >= len(s) || s[i+len(code)] < '0' || s[i+len(code)] > '9'
		if before && after {
			return i
		}
		from = i + 1
	}
}

// cosWorkRuleHint 规则 →「怎么处理」一句话（复合规则如「R10/R11」「R4/备货」取文本中最先
// 出现的完整 R 号，不按 map 顺序乱取）。
func cosWorkRuleHint(rule string) string {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return ""
	}
	if h := cosWorkRuleActionHints[rule]; h != "" {
		return h
	}
	bestPos, bestCode := -1, ""
	for code := range cosWorkRuleActionHints {
		i := cosRuleCodeAt(rule, code)
		if i < 0 {
			continue
		}
		if bestPos < 0 || i < bestPos || (i == bestPos && len(code) > len(bestCode)) {
			bestPos, bestCode = i, code
		}
	}
	return cosWorkRuleActionHints[bestCode]
}

func cosWorkSuggestions(d *cosMyWorkData) []cosWorkSuggestion {
	if d == nil {
		return nil
	}
	var out []cosWorkSuggestion
	if d.Scope == "unmanned" {
		st := cosUnmannedDailyStats(d.UnmannedTasks, d.UnmannedVeh)
		if st.Planned > 0 {
			out = append(out, cosWorkSuggestion{"warn", "", "今日还有待发车任务", fmt.Sprintf("待发车 %d 条未发车——明日先排车/派车，避免继续积压", st.Planned), "去今日运营排车"})
		}
		if st.Abnormal > 0 {
			out = append(out, cosWorkSuggestion{"warn", "", "源平台异常任务", fmt.Sprintf("异常 %d 条——回源平台核对异常原因与恢复条件", st.Abnormal), "去今日运营看任务"})
		}
		if st.Enroute > 0 {
			out = append(out, cosWorkSuggestion{"info", "", "在途任务跟进", fmt.Sprintf("在途 %d 条——跟进到达与卸货", st.Enroute), "去今日运营看任务"})
		}
		if st.PendingUnload > 0 {
			out = append(out, cosWorkSuggestion{"warn", "", "到站待卸", fmt.Sprintf("到站待卸 %d 条——尽快确认卸货，避免压车", st.PendingUnload), "去今日运营确认卸货"})
		}
		if st.Maintenance > 0 {
			out = append(out, cosWorkSuggestion{"warn", "", "车辆维修/故障", fmt.Sprintf("维修中 %d 台（故障率 %.1f%%）——跟进修复并安排替补车", st.Maintenance, st.FaultRate), "去车辆/今日运营"})
		}
		if st.LowBattery > 0 {
			out = append(out, cosWorkSuggestion{"warn", "", "低电量车辆", fmt.Sprintf("低电量 %d 台——明日优先安排充电", st.LowBattery), "去车辆"})
		}
		if st.Offline > 0 {
			out = append(out, cosWorkSuggestion{"info", "", "离线车辆", fmt.Sprintf("离线 %d 台——排查定位/网络", st.Offline), "去车辆"})
		}
		if st.Cancelled > 0 {
			out = append(out, cosWorkSuggestion{"info", "", "今日取消任务", fmt.Sprintf("取消 %d 条（取消率 %.1f%%）——核对是否异常取消", st.Cancelled, st.CancelRate), "去今日运营"})
		}
		if len(out) == 0 {
			out = append(out, cosWorkSuggestion{"info", "", "今日运营平稳", "暂无需要特别盯的任务/车辆异常", ""})
		}
		return out
	}

	// 盛包：按报警规则给建议（个人视角只看本角色规则）。
	sa := cosWorkAlertsFor(d)
	for _, a := range sa.Rules {
		if a.Count <= 0 {
			continue
		}
		hint := cosWorkRuleActionHints[a.Rule]
		if hint == "" {
			hint = a.Summary
		}
		if hint == "" {
			hint = cosWorkRuleSuggestion
		}
		prio := a.Severity
		if a.Rule == "R5" {
			prio = "info"
		}
		out = append(out, cosWorkSuggestion{prio, a.Rule, a.Title, fmt.Sprintf("%d 条：%s", a.Count, hint), "去异常"})
	}
	// 今日任务超期（全局/运营/供应/财务都能看到自己的侧重点）。
	if lc := d.Lifecycle; lc != nil {
		od, dt := 0, 0
		for _, t := range lc.Tasks {
			od += t.Overdue
			dt += t.DueToday
		}
		if od > 0 {
			out = append(out, cosWorkSuggestion{"warn", "", "任务超期", fmt.Sprintf("今日任务超期 %d 条（备货/发货/验收/关单）——明日优先清超期", od), "去订单"})
		} else if dt > 0 {
			out = append(out, cosWorkSuggestion{"info", "", "今日到期任务", fmt.Sprintf("今日到期 %d 条——下班前确认闭环", dt), "去订单"})
		}
	}
	// 待办事项（审批 / 我的任务）。
	if n := len(d.Pending); n > 0 {
		if d.Scope == "owner" {
			out = append(out, cosWorkSuggestion{"error", "", "待批审批", fmt.Sprintf("%d 张待批——按分工尽快拍板，批/驳仍由人点", n), "去工作台"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return cosSeverityRank(out[i].Priority) < cosSeverityRank(out[j].Priority) })
	return out
}

// cosWorkPendingMine 个人视角「待我批」数量（用客户端分工预判；scope owner 用全部待批）。
func cosWorkPendingMine(c *cosClient, d *cosMyWorkData) int {
	if d == nil {
		return 0
	}
	if d.Scope == "owner" {
		return len(d.Pending)
	}
	if c == nil {
		return 0
	}
	n := 0
	for _, ap := range d.Pending {
		if c.cosCanDecideApproval(ap) {
			n++
		}
	}
	return n
}

type cosUnmannedDaily struct {
	Total          int
	Completed      int
	Cancelled      int
	Planned        int
	Dispatched     int
	Enroute        int
	Arrived        int
	Unloaded       int
	Settled        int
	Abnormal       int
	Unknown        int
	UsesEffective  bool
	PendingUnload  int
	CompletionRate float64 // 源平台已完成 / (总任务-已取消)，无有效分母=0
	CancelRate     float64
	Vehicles       int
	Online         int
	Offline        int
	Charging       int
	Idle           int
	Maintenance    int
	LowBattery     int
	FaultRate      float64 // 维修中 / 车辆总数
	OnlineRate     float64
}

func cosUnmannedDailyStats(t *cosPlatformTasks, v *cosVehicleSummary) cosUnmannedDaily {
	var s cosUnmannedDaily
	if t != nil {
		s.Total = t.Total
		// 展示计数统一走有效状态（effective_counts 优先）；取副本，绝不改写 t.Counts。
		c, usedEff := cosUVDTaskDisplayCounts(t)
		s.UsesEffective = usedEff
		s.Completed = cosUVDTaskStatusCount(c, "completed")
		s.Cancelled = cosUVDTaskStatusCount(c, "cancelled")
		s.Planned = cosUVDTaskStatusCount(c, "planned")
		s.Dispatched = cosUVDTaskStatusCount(c, "dispatched")
		s.Enroute = cosUVDTaskStatusCount(c, "enroute")
		s.Arrived = cosUVDTaskStatusCount(c, "arrived")
		s.Unloaded = cosUVDTaskStatusCount(c, "unloaded")
		s.Settled = cosUVDTaskStatusCount(c, "settled")
		s.Abnormal = cosUVDTaskStatusCount(c, "abnormal")
		s.Unknown = cosUVDTaskUnknownCount(c)
		for _, it := range t.Items {
			if (it.Status == "arrived" || it.EffectiveStatus == "arrived") && it.UnloadedAt == "" {
				s.PendingUnload++
			}
		}
		base := s.Total - s.Cancelled
		if base > 0 {
			s.CompletionRate = float64(s.Completed) / float64(base) * 100
			s.CancelRate = float64(s.Cancelled) / float64(s.Total) * 100
		}
	}
	if v != nil {
		s.Vehicles = v.Total
		s.Online = v.Counts["online"]
		s.Offline = v.Counts["offline"]
		s.Charging = v.Counts["charging"]
		s.Idle = v.Counts["idle"]
		s.Maintenance = v.Maintenance
		s.LowBattery = v.LowBattery
		if s.Vehicles > 0 {
			s.FaultRate = float64(s.Maintenance) / float64(s.Vehicles) * 100
			s.OnlineRate = float64(s.Online) / float64(s.Vehicles) * 100
		}
	}
	return s
}

// cosWorkFocusOrders 重点盯的订单：报警样例 + 今日任务超期样例（按严重度/超期排序，去重）。
func cosWorkFocusOrders(d *cosMyWorkData, limit int) []cosWorkFocusOrder {
	if d == nil {
		return nil
	}
	if limit <= 0 {
		limit = 8
	}
	var out []cosWorkFocusOrder
	seen := map[string]bool{}
	sa := cosWorkAlertsFor(d)
	for _, a := range sa.Rules {
		for _, sp := range a.Samples {
			key := strings.TrimSpace(sp.ExternalID)
			if key == "" {
				key = strings.TrimSpace(sp.OrderNo)
			}
			if key == "" || seen[key+"|"+a.Rule] {
				continue
			}
			seen[key+"|"+a.Rule] = true
			out = append(out, cosWorkFocusOrder{
				OrderNo: sp.ExternalID, Customer: sp.Customer, Goods: sp.Goods,
				Stage: sp.Status, Status: sp.Status, Rule: a.Rule,
				Reason: sp.Reason, Priority: a.Severity,
			})
		}
	}
	if lc := d.Lifecycle; lc != nil {
		for _, tk := range lc.Tasks {
			for _, sp := range tk.Samples {
				if sp.DueState != "overdue" && sp.DueState != "today" {
					continue
				}
				key := strings.TrimSpace(sp.OrderNo)
				if key == "" || seen[key+"|task"] {
					continue
				}
				seen[key+"|task"] = true
				od := 0
				if sp.OverdueDays != nil {
					od = *sp.OverdueDays
				}
				out = append(out, cosWorkFocusOrder{
					OrderNo: key, Customer: sp.Customer, Goods: sp.Goods,
					Stage: sp.StageLabel, Status: sp.StatusLabel, Rule: tk.Label,
					Reason: cosOrdersTaskDueText(sp), Overdue: od,
					Priority: map[bool]string{true: "warn", false: "info"}[sp.DueState == "overdue"],
				})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := cosSeverityRank(out[i].Priority), cosSeverityRank(out[j].Priority)
		if si != sj {
			return si < sj
		}
		return out[i].Overdue > out[j].Overdue
	})
	// 按订单一单一条（同一订单多规则合并：保留最严重第一条，补规则名）。
	uniq := make([]cosWorkFocusOrder, 0, len(out))
	idxByNo := map[string]int{}
	for _, o := range out {
		if i, ok := idxByNo[o.OrderNo]; ok {
			if !strings.Contains(uniq[i].Rule, o.Rule) {
				uniq[i].Rule += "/" + o.Rule
			}
			continue
		}
		idxByNo[o.OrderNo] = len(uniq)
		uniq = append(uniq, o)
	}
	if len(uniq) > limit {
		uniq = uniq[:limit]
	}
	return uniq
}

func cosWorkFocusCustomers(orders []cosWorkFocusOrder, limit int) []cosWorkFocusCustomer {
	if limit <= 0 {
		limit = 5
	}
	m := map[string]*cosWorkFocusCustomer{}
	for _, o := range orders {
		name := strings.TrimSpace(o.Customer)
		if name == "" {
			continue
		}
		c := m[name]
		if c == nil {
			c = &cosWorkFocusCustomer{Name: name}
			m[name] = c
		}
		c.Count++
		if o.Rule != "" && !strings.Contains(strings.Join(c.Rules, ","), o.Rule) {
			c.Rules = append(c.Rules, o.Rule)
		}
		if o.OrderNo != "" && len(c.Orders) < 3 {
			c.Orders = append(c.Orders, o.OrderNo)
		}
	}
	out := make([]cosWorkFocusCustomer, 0, len(m))
	for _, c := range m {
		out = append(out, *c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ---- 视图 ----

func (a *App) cosMyWorkContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosMyWorkEnsure(s)
	a.cosBoardSyncEnsure(s, false)
	st := cosMyWorkGet()
	ui.Column(c.Key("cos-mywork")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			title := "今日工作"
			if st.data != nil && st.data.Scope == "owner" {
				title = "全局今日运营"
			} else if st.data != nil && st.data.Scope == "unmanned" {
				title = "无人车每日运营"
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c.Key(s.key("mywork-refresh")), "刷新").Shrink(0).OnClick(func() { a.cosMyWorkRefresh(s) })
		})
		if st.err != "" {
			ui.Column(c).Padding(12).Children(func() {
				cosErrLine(c, p, st.err)
				cur, curName := s.client.tenantInfo()
				if cosIsEmptyUnmannedDemo(cur, curName) {
					a.cosSwitchToUnmannedLedgerBtn(c, s, p)
				}
			})
			return
		}
		if st.loading && st.data == nil {
			cosLoadingLine(c, p)
			return
		}
		d := st.data
		if d == nil {
			cosLoadingLine(c, p)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if d.Scope == "unmanned" {
					a.cosMyWorkUnmanned(c, s, p, d)
					return
				}
				if d.Scope == "owner" {
					a.cosMyWorkOwner(c, s, p, d)
					return
				}
				a.cosMyWorkPersonal(c, s, p, d)
			})
		})
	})
}

func (a *App) cosMyWorkSection(c *ui.Context, p *theme.Palette, title, hint string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(14, 0, 6, 0).Children(func() {
		ui.Text(c, title).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		if hint != "" {
			ui.Text(c, hint).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		}
	})
}

func (a *App) cosMyWorkCard(c *ui.Context, p *theme.Palette, fn func()) {
	ui.Column(c).FillWidth().Padding(12).Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).
		Background(p.Card).Margin(0, 0, 10, 0).Children(fn)
}

// cosWorkDiffForScope 按角色过滤每日变化（个人只看自己规则相关的订单；owner 看全部）。
func cosWorkDiffForScope(d *cosMyWorkData) []cosOrderDiffItem {
	if d == nil || d.OrderDiff == nil {
		return nil
	}
	out := make([]cosOrderDiffItem, 0, len(d.OrderDiff.Items))
	for _, it := range d.OrderDiff.Items {
		if d.Scope != "personal" {
			out = append(out, it)
			continue
		}
		hit := false
		for _, rid := range append(append([]string{}, it.RuleHits...), it.PrevRuleHits...) {
			if cosWorkRuleForRole(rid, d.RoleLabel) {
				hit = true
				break
			}
		}
		if hit {
			out = append(out, it)
		}
	}
	return out
}

func cosDiffQtyText(label string, from, to *float64) string {
	f := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return fmt.Sprintf("%g", *v)
	}
	if (from == nil && to == nil) || (from != nil && to != nil && *from == *to) {
		return ""
	}
	return fmt.Sprintf("%s %s→%s", label, f(from), f(to))
}

func cosDiffBoardDetail(d *cosMyWorkData, items []cosOrderDiffItem) string {
	diff := d.OrderDiff
	if diff == nil {
		return ""
	}
	if diff.Baseline || diff.DayFrom == "" {
		cur := 0
		if diff.Summary != nil {
			cur = diff.Summary["total_cur"]
		}
		return fmt.Sprintf("盛包订单每日进度基线 · %s · %d 单（尚无上一日快照可比）", orDash(diff.DayTo), cur)
	}
	sum := diff.Summary
	lines := []string{fmt.Sprintf("盛包订单每日进度变化 · %s → %s", diff.DayFrom, diff.DayTo)}
	lines = append(lines, fmt.Sprintf("变化 %d 单：状态 %d · 新增 %d · 数量 %d · 金额 %d · 消失 %d（前日 %d / 当日 %d 单）",
		sum["changed"], sum["status"], sum["new"], sum["qty"], sum["money"], sum["removed"], sum["total_prev"], sum["total_cur"]))
	for i, it := range items {
		if i >= 10 {
			break
		}
		line := it.ExternalID
		if it.Customer != "" {
			line += " · " + it.Customer
		}
		if it.From != nil && it.To != nil && it.From.FulfillmentStatus != it.To.FulfillmentStatus {
			line += " · " + cosFSStatusLabel(it.From.FulfillmentStatus) + "→" + cosFSStatusLabel(it.To.FulfillmentStatus)
		}
		if len(it.RuleHits) > 0 {
			line += " · " + strings.Join(it.RuleHits, "/")
		}
		lines = append(lines, "· "+line)
	}
	return strings.Join(lines, "\n")
}

// cosOrderDiffItemMatches 进度变化行本地搜索：单号/客户/状态变化/规则命中。纯函数，测试靶。
func cosOrderDiffItemMatches(it cosOrderDiffItem, q string) bool {
	hay := []string{it.ExternalID, it.Customer, it.ChangeType, it.OrderNo, it.BusinessDate}
	if it.From != nil {
		hay = append(hay, cosFSLabel(it.From.FulfillmentStatus))
	}
	if it.To != nil {
		hay = append(hay, cosFSLabel(it.To.FulfillmentStatus))
	}
	hay = append(hay, it.RuleHits...)
	hay = append(hay, it.PrevRuleHits...)
	return cosMatchText(q, hay...)
}

func (a *App) cosMyWorkDiffSection(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosMyWorkData) {
	diff := d.OrderDiff
	if diff == nil {
		return
	}
	items := cosWorkDiffForScope(d)
	st := cosMyWorkGet()
	a.cosMyWorkSection(c, p, "逐单每日进度变化", func() string {
		if diff.Baseline || diff.DayFrom == "" {
			return "等待第二个日快照（每日自动捕获）"
		}
		return diff.DayFrom + " → " + diff.DayTo
	}())
	a.cosMyWorkCard(c, p, func() {
		// 本地搜索（后端 diff 接口没有关键词参数 → 仅当前页本地过滤）
		ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			cosListSearchInput(c, p, s.key("mywork-diff"), "搜索", "搜单号 / 客户 / 状态 / 规则", &st.diffSearch, nil)
			if strings.TrimSpace(st.diffSearch) != "" {
				cb := ui.ButtonBase(c.Key(s.key("mywork-diff-clear"))).Shrink(0).Label("清空搜索")
				cb.Children(func() { ui.Text(c, "清空搜索").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
				if cb.Clicked() {
					st.diffSearch = ""
					cosListSyncPrev(&st.diffSearch)
				}
			}
		})
		if strings.TrimSpace(st.diffSearch) != "" {
			cosLocalFilterNote(c, p, "后端快照差异接口没有关键词参数——仅当前页本地过滤。")
			kept := items[:0]
			for _, it := range items {
				if cosOrderDiffItemMatches(it, st.diffSearch) {
					kept = append(kept, it)
				}
			}
			items = kept
		}
		// 交看板：把这一天的变化汇总成一张每日跟踪卡（只建待办卡，不自动跑）。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			title := "盛包 · 订单每日进度变化 · " + orDash(diff.DayTo)
			ui.Text(c, "每日变化可交看板让 Agent 长期跟踪").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			b := ui.ButtonBase(c.Key(s.key("mywork-diff-board"))).Shrink(0).Label("交看板")
			b.Children(func() { ui.Text(c, "交看板").FontSize(textXs).TextColor(p.Primary) })
			if b.Clicked() {
				a.cosSendToBoard(s, title, cosDiffBoardDetail(d, items), "alma://cos/mywork")
			}
		})
		if diff.Baseline || diff.DayFrom == "" {
			cur := 0
			if diff.Summary != nil {
				cur = diff.Summary["total_cur"]
			}
			ui.Text(c, fmt.Sprintf("当前只有 %s 基线快照 %d 单；后台每天自动保存快照，明天起这里显示每单昨日→今日变化（状态/数量/金额/新增/消失）。", orDash(diff.DayTo), cur)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			return
		}
		sum := diff.Summary
		ui.Text(c, fmt.Sprintf("变化 %d 单：状态 %d · 新增 %d · 数量 %d · 金额 %d · 消失 %d（前日 %d / 当日 %d 单）",
			sum["changed"], sum["status"], sum["new"], sum["qty"], sum["money"], sum["removed"], sum["total_prev"], sum["total_cur"])).
			FontSize(textXs).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		if d.Scope == "personal" && len(items) == 0 && diff.TotalChanged > 0 {
			ui.Text(c, "（变化订单里没有命中你负责规则的；切 owner 看全部）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
		for i, it := range items {
			if i >= 8 && strings.TrimSpace(st.diffSearch) == "" {
				break
			}
			parts := []string{it.ExternalID}
			if it.Customer != "" {
				parts = append(parts, it.Customer)
			}
			if it.From != nil && it.To != nil && it.From.FulfillmentStatus != it.To.FulfillmentStatus {
				parts = append(parts, cosFSStatusLabel(it.From.FulfillmentStatus)+"→"+cosFSStatusLabel(it.To.FulfillmentStatus))
			} else if it.ChangeType == "new" && it.To != nil {
				parts = append(parts, "新增 · "+cosFSStatusLabel(it.To.FulfillmentStatus))
			} else if it.ChangeType == "removed" {
				parts = append(parts, "消失")
			}
			if it.From != nil && it.To != nil {
				for _, q := range []string{
					cosDiffQtyText("计划", it.From.PlannedQty, it.To.PlannedQty),
					cosDiffQtyText("已拣", it.From.PickedQty, it.To.PickedQty),
					cosDiffQtyText("已发", it.From.ShippedQty, it.To.ShippedQty),
				} {
					if q != "" {
						parts = append(parts, q)
					}
				}
				if it.From.ReceivableAmount != nil || it.To.ReceivableAmount != nil {
					if (it.From.ReceivableAmount == nil) != (it.To.ReceivableAmount == nil) || (it.From.ReceivableAmount != nil && it.To.ReceivableAmount != nil && *it.From.ReceivableAmount != *it.To.ReceivableAmount) {
						f := func(v *float64) string {
							if v == nil {
								return "—"
							}
							return fmt.Sprintf("¥%.2f", *v/100)
						}
						parts = append(parts, "应收 "+f(it.From.ReceivableAmount)+"→"+f(it.To.ReceivableAmount))
					}
				}
			}
			if len(it.RuleHits) > 0 {
				parts = append(parts, strings.Join(it.RuleHits, "/"))
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
				ui.Text(c, "· "+strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
				tb := ui.ButtonBase(c.Key(s.key("mywork-tl-" + it.ExternalID))).Shrink(0).Label("时间线")
				tb.Children(func() {
					lbl := "时间线"
					if st.timelineFor == it.ExternalID && st.timeline != nil {
						lbl = "收起"
					}
					ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary)
				})
				if tb.Clicked() {
					a.cosMyWorkOpenTimeline(s, it.ExternalID)
				}
			})
			if len(it.RuleHits) > 0 {
				if hint := cosWorkRuleHint(strings.Join(it.RuleHits, "/")); hint != "" {
					ui.Text(c, "怎么处理："+hint).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).Wrap()
				}
			}
			if st.timelineFor == it.ExternalID {
				if st.timelineLoading {
					ui.Text(c, "  时间线读取中…").FontSize(textXs).TextColor(p.MutedForeground)
				} else if st.timelineErr != "" {
					ui.Text(c, "  时间线读取失败："+st.timelineErr).FontSize(textXs).TextColor(p.Destructive)
				} else if st.timeline != nil {
					if len(st.timeline.Days) == 0 {
						ui.Text(c, "  暂无历史日快照（只有今天的基线）").FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 0)
					}
					for _, day := range st.timeline.Days {
						line := fmt.Sprintf("  %s · %s", day.Day, cosFSStatusLabel(day.FulfillmentStatus))
						if day.IsBaseline {
							line += "（基线）"
						} else if len(day.Changes) > 0 {
							line += "（" + strings.Join(day.Changes, "/") + "）"
						}
						if day.RuleHits != nil && len(day.RuleHits) > 0 {
							line += " · " + strings.Join(day.RuleHits, "/")
						}
						ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 0)
					}
				}
			}
		}
		if diff.TotalChanged > len(items) && d.Scope != "personal" {
			ui.Text(c, fmt.Sprintf("… 另有 %d 单变化，去订单监控看全量", diff.TotalChanged-len(items))).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
	})
}

func (a *App) cosMyWorkPlanSection(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosMyWorkData) {
	plan := d.DeliveryPlan
	if plan == nil {
		return
	}
	a.cosMyWorkSection(c, p, "7 日交付计划", plan.FromDay+" → "+plan.ToDay+" · 未终态 "+itoa(plan.OpenOrders)+" 单")
	a.cosMyWorkCard(c, p, func() {
		if cosPlanRsGet().ext != "" {
			a.cosPlanRsCard(c, s, p)
		}
		ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
			cosStatTile(c, p, "7 天计划拣货", fmt.Sprintf("%d 单", plan.Totals.Pick), ui.Color{})
			cosStatTile(c, p, "7 天计划发货", fmt.Sprintf("%d 单", plan.Totals.Ship), ui.Color{})
			if plan.Overdue.PickCount > 0 || plan.Overdue.ShipCount > 0 {
				cosStatTile(c, p, "已过计划日仍超期", fmt.Sprintf("拣 %d · 发 %d", plan.Overdue.PickCount, plan.Overdue.ShipCount), p.Destructive)
			}
		})
		ui.Text(c, "按计划日统计（不含终态）；点单号可看/改期计划发货日。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		for _, day := range plan.Plan {
			if day.PickTotal == 0 && day.ShipTotal == 0 {
				continue
			}
			short := day.Day
			if len(short) >= 10 {
				short = short[5:]
			}
			modeParts := make([]string, 0, len(day.ByMode))
			for _, m := range day.ByMode {
				if m.Pick == 0 && m.Ship == 0 {
					continue
				}
				label := m.Label
				if m.Mode != "" {
					label = m.Mode + " " + m.Label
				}
				modeParts = append(modeParts, fmt.Sprintf("%s 拣%d/发%d", label, m.Pick, m.Ship))
			}
			// 每日一行结构化卡片：日期块 + 拣货/发货数字 + 仓模式说明 + 样例单/改期/超期 pill。
			ui.Column(c.Key(s.key("plan-day-"+day.Day))).FillWidth().Padding(8, 10).Margin(0, 0, 5, 0).
				Radius(radiusSm).Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Width(46).Shrink(0).Children(func() {
						ui.Text(c, short).FontSize(textSm).FontWeight(700).TextColor(p.Foreground).MaxLines(1)
						ui.Text(c, "计划日").FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, "拣货").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
							ui.Text(c, itoa(day.PickTotal)).FontSize(textSm).FontWeight(700).TextColor(p.Foreground).Shrink(0)
							ui.Text(c, "发货").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Shrink(0)
							ui.Text(c, itoa(day.ShipTotal)).FontSize(textSm).FontWeight(700).TextColor(p.Foreground).Shrink(0)
							if len(modeParts) > 0 {
								ui.Text(c, strings.Join(modeParts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
									Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
							}
						})
						if len(day.Samples) > 0 {
							smp := day.Samples[0]
							line := orDash(smp.OrderNo)
							if line == "—" {
								line = smp.ExternalID
							}
							if smp.Customer != "" {
								line += " · " + smp.Customer
							}
							line += " · " + smp.FulfillmentStatus
							if smp.Via == "pick" {
								line += " · 计划拣货"
							} else if smp.Via == "ship" {
								line += " · 计划发货"
							}
							ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
						}
					})
					if len(day.Samples) > 0 {
						smp := day.Samples[0]
						role := strings.ToLower(strings.TrimSpace(s.client.role))
						if smp.Via == "ship" && smp.ExternalID != "" && (role == "owner" || role == "ops") {
							rb := ui.ButtonBase(c.Key(s.key("plan-rs-open-"+smp.ExternalID+"-"+day.Day))).Shrink(0).
								Height(26).Radius(6).Padding(0, 9).Border(1, p.Border.Alpha(0.7)).Label("改期")
							if rb.Hovered() {
								rb.Background(rowHover(p))
							}
							rb.Children(func() { ui.Text(c, "改期（计划发货日）").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
							if rb.Clicked() {
								a.cosPlanRsOpen(s, smp, day.Day)
							}
						}
					}
				})
			})
		}
		if plan.NoPickDate > 0 || plan.NoShipDate > 0 {
			ui.Text(c, fmt.Sprintf("计划日缺失：无计划拣货日 %d · 无计划发货日 %d（不计入上面日期）", plan.NoPickDate, plan.NoShipDate)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Row(c).Margin(4, 0, 0, 0).Children(func() {
			ui.Button(c.Key(s.key("mywork-plan-orders")), "打开订单监控").Shrink(0).OnClick(func() { a.cosEnterSection(s, cosSecOrders) })
		})
	})
}

func (a *App) cosMyWorkPersonal(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosMyWorkData) {
	sa := cosWorkAlertsFor(d)
	// 今日进展指标带。
	myInProg, myDoneToday, myActionable := 0, 0, 0
	if d.WorkflowsMine != nil {
		myInProg = d.WorkflowsMine.Counts["in_progress"]
		for _, in := range d.WorkflowsMine.Instances {
			if strings.HasPrefix(in.ClosedAt, d.Day) {
				myDoneToday++
			}
			if in.Status == "in_progress" && (in.CanAdvance || in.CanConfirmOps) {
				myActionable++
			}
		}
	}
	pendMine := cosWorkPendingMine(s.client, d)
	inboxN := 0
	if d.Inbox != nil {
		inboxN = d.Inbox.Total
	}
	metrics := []cosMetric{
		{Label: "我的进行中任务", Value: itoa(myInProg), Delta: fmt.Sprintf("可推进 %d", myActionable), Hint: "流程看板 ›", OnClick: func() { a.cosEnterSection(s, cosSecBoard) }},
		{Label: "今日已关单", Value: itoa(myDoneToday), Delta: "按今日 closed_at", Hint: "流程看板 ›", OnClick: func() { a.cosEnterSection(s, cosSecBoard) }},
		{Label: "待我审批", Value: itoa(pendMine), Delta: "按审批分工", Hint: "工作台 ›", OnClick: func() { a.cosEnterSection(s, cosSecWorkbench) }},
		{Label: "我负责规则命中", Value: itoa(sa.Hits), Delta: fmt.Sprintf("%d 类规则", len(sa.Rules)), Hint: "异常 ›", OnClick: func() { a.cosEnterSection(s, cosSecAlerts) }},
		{Label: "待办/通知", Value: itoa(inboxN), Delta: "团队待办", Hint: "工作台 ›", OnClick: func() { a.cosEnterSection(s, cosSecWorkbench) }},
	}
	a.cosMetricStrip(c, p, metrics)
	a.cosMyWorkDiffSection(c, s, p, d)
	a.cosMyWorkPlanSection(c, s, p, d)

	// 我的今日进展明细（任务/审批列表前几项）。
	a.cosMyWorkSection(c, p, "我的今日进展", d.TenantName+" · "+d.RoleLabel+" · "+d.Day)
	a.cosMyWorkCard(c, p, func() {
		if d.WorkflowsMine == nil || len(d.WorkflowsMine.Instances) == 0 {
			ui.Text(c, "名下暂无流程任务（待批/待办见工作台）。").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			shown := 0
			for _, in := range d.WorkflowsMine.Instances {
				if in.Status != "in_progress" {
					continue
				}
				oid := ""
				if in.Order != nil {
					oid = strings.TrimSpace(in.Order.OrderNo)
				}
				if oid == "" {
					oid = strings.TrimSpace(in.ObjectID)
				}
				parts := make([]string, 0, 6)
				if oid != "" {
					parts = append(parts, "单号 "+oid)
				}
				for _, v := range []string{in.RuleID, in.WorkflowName, in.CurrentStepName} {
					if t := strings.TrimSpace(v); t != "" {
						parts = append(parts, t)
					}
				}
				if in.Order != nil && strings.TrimSpace(in.Order.Customer) != "" {
					parts = append(parts, strings.TrimSpace(in.Order.Customer))
				}
				if in.CanAdvance || in.CanConfirmOps {
					parts = append(parts, "可推进")
				}
				ui.Text(c, "· "+strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				if hint := cosWorkRuleHint(in.RuleID); hint != "" {
					ui.Text(c, "  怎么处理："+hint).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
				shown++
				if shown >= 5 {
					break
				}
			}
			if shown == 0 {
				ui.Text(c, "名下进行中任务 0 条。").FontSize(textXs).TextColor(p.MutedForeground)
			}
		}
	})

	// 重点盯的订单 + 客户（先给具体单，再给汇总建议：什么单 → 什么问题 → 怎么处理）。
	a.cosMyWorkSection(c, p, "重点盯的订单与客户", "")
	a.cosMyWorkCard(c, p, func() {
		orders := cosWorkFocusOrders(d, 6)
		if len(orders) == 0 {
			ui.Text(c, "暂无重点订单（报警样例为空）。").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			for _, o := range orders {
				a.cosFocusOrderRow(c, s, p, o)
			}
			if sum := cosBoardSyncSummary(cosWorkFocusOrderRefs(orders)); sum != "" {
				ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
			custs := cosWorkFocusCustomers(orders, 5)
			if len(custs) > 0 {
				names := make([]string, 0, len(custs))
				for _, cu := range custs {
					names = append(names, fmt.Sprintf("%s（%d 单）", cu.Name, cu.Count))
				}
				ui.Text(c, "重点客户："+strings.Join(names, "、")).FontSize(textXs).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
			}
		}
	})

	// 明日计划与建议（规则级汇总；具体单见上方重点订单/逐单变化）。
	a.cosMyWorkSection(c, p, "明日计划与建议", "规则级汇总建议；具体单见上方「重点盯的订单」与「逐单每日进度变化」")
	a.cosMyWorkCard(c, p, func() {
		sugs := cosWorkSuggestions(d)
		if len(sugs) == 0 {
			ui.Text(c, "今天没有命中规则/超期事项，保持节奏即可。").FontSize(textXs).TextColor(p.MutedForeground)
			return
		}
		for _, sg := range sugs {
			line := sg.Title
			if sg.Rule != "" {
				line = sg.Rule + " " + sg.Title
			}
			ui.Text(c, "· "+line+" —— "+sg.Detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	})

	// 待办事项。
	a.cosMyWorkSection(c, p, "待办事项", "")
	a.cosMyWorkCard(c, p, func() {
		rows := []string{}
		rows = append(rows, fmt.Sprintf("待我审批 %d 张（按审批分工）", pendMine))
		rows = append(rows, fmt.Sprintf("我的进行中任务 %d 项（可推进 %d）", myInProg, myActionable))
		rows = append(rows, fmt.Sprintf("待办/通知 %d 条", inboxN))
		for _, r := range rows {
			ui.Text(c, "· "+r).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
	})
}

func (a *App) cosMyWorkOwner(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosMyWorkData) {
	sa := cosWorkAlertsFor(d)
	lc := d.Lifecycle
	todayN, stockN := 0, 0
	if lc != nil {
		todayN = lc.Today.OrderCount
		stockN = lc.Stock.Total
	}
	overdue := 0
	if lc != nil {
		for _, t := range lc.Tasks {
			overdue += t.Overdue
		}
	}
	metrics := []cosMetric{
		{Label: "今日新单", Value: itoa(todayN), Delta: fmt.Sprintf("存量 %d 单", stockN), Hint: "订单 ›", OnClick: func() { a.cosEnterSection(s, cosSecOrders) }},
		{Label: "任务超期", Value: itoa(overdue), Delta: "备货/发货/验收/关单", Hint: "订单 ›", OnClick: func() { a.cosEnterSection(s, cosSecOrders) }},
		{Label: "待批审批", Value: itoa(len(d.Pending)), Delta: "全局", Hint: "工作台 ›", OnClick: func() { a.cosEnterSection(s, cosSecWorkbench) }},
		{Label: "异常规则命中", Value: itoa(sa.Hits), Delta: fmt.Sprintf("%d 类规则", len(sa.Rules)), Hint: "异常 ›", OnClick: func() { a.cosEnterSection(s, cosSecAlerts) }},
	}
	a.cosMetricStrip(c, p, metrics)
	a.cosMyWorkDiffSection(c, s, p, d)
	a.cosMyWorkPlanSection(c, s, p, d)

	// 全局环节进度（存量 + 今日）。
	if lc != nil {
		a.cosMyWorkSection(c, p, "全局环节进展", fmt.Sprintf("存量 %d 单 · 今日 %d 单（逐单明细去订单监控筛选/点单看生命周期）", stockN, todayN))
		a.cosMyWorkCard(c, p, func() {
			ui.Text(c, "存量阶段").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(0, 0, 4, 0)
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				for _, stg := range lc.Stock.Stages {
					if stg.Count == 0 && stg.Key == "picking" {
						continue
					}
					cosStatTile(c, p, stg.Label, itoa(stg.Count), ui.Color{})
				}
			})
			ui.Text(c, "今日阶段").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 4, 0)
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				for _, stg := range lc.Today.Stages {
					ui.Text(c, fmt.Sprintf("%s %d", stg.Label, stg.Count)).FontSize(textXs).
						TextColor(p.MutedForeground).Padding(3, 8).Radius(999).
						Border(1, p.Border.Alpha(0.7)).Background(p.Muted.Alpha(0.25))
				}
			})
			td := lc.TodayDone
			ui.Text(c, fmt.Sprintf("今日完成：回单上传 %d · 待审 %d · 已回写 %d · 流程关单 %d", td.ReceiptsUploaded, td.ReceiptsReviewPending, td.ReceiptsWritebackDone, td.WorkflowsClosed)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
			ui.Row(c).Margin(6, 0, 0, 0).Children(func() {
				ui.Button(c.Key(s.key("mywork-owner-orders")), "打开订单监控（逐单）").Shrink(0).OnClick(func() { a.cosEnterSection(s, cosSecOrders) })
			})
		})
		// 四类任务（备货/发货/验收/关单）计数 + 样例。
		a.cosMyWorkSection(c, p, "今日任务（全局）", "每类给计数/超期/到期/规则 + 样例订单")
		a.cosMyWorkCard(c, p, func() {
			for _, tk := range lc.Tasks {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, tk.Label).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
					ui.Text(c, fmt.Sprintf("计 %d · 超期 %d · 今日到期 %d", tk.Count, tk.Overdue, tk.DueToday)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
				})
				if tk.ActionHint != "" {
					ui.Text(c, tk.ActionHint).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
				shown := 0
				for _, sp := range tk.Samples {
					line := fmt.Sprintf("· %s %s %s", orDash(sp.OrderNo), orDash(sp.Customer), sp.StageLabel)
					if due := cosOrdersTaskDueText(sp); due != "" {
						line += " · " + due
					}
					if len(sp.RuleIDs) > 0 {
						line += " · " + strings.Join(sp.RuleIDs, "/")
					}
					ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).MaxLines(1).Ellipsis("…")
					shown++
					if shown >= 2 {
						break
					}
				}
			}
		})
	}

	// 分角色进展 + 建议。
	a.cosMyWorkSection(c, p, "分角色进展与明日建议", "运营经理 / 供应经理 / 财务经理 / 销售经理")
	a.cosMyWorkCard(c, p, func() {
		roles := []struct{ name, rules string }{
			{"运营经理", "R3/R4/R5/R8/R9/R10/R11/R14/R15"},
			{"供应经理", "R7"},
			{"财务经理", "R2/R12/R15"},
			{"销售经理", "R5/R14（只读视角）"},
		}
		for _, r := range roles {
			ui.Text(c, r.name+"（"+r.rules+"）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(4, 0, 0, 0)
			lines := 0
			for _, sg := range cosWorkSuggestions(d) {
				if sg.Rule != "" && !strings.Contains(r.rules, sg.Rule) {
					continue
				}
				ui.Text(c, "· "+sg.Title+" —— "+sg.Detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
				lines++
				if lines >= 3 {
					break
				}
			}
			if lines == 0 {
				ui.Text(c, "· 该角色规则当前无命中/超期").FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0)
			}
		}
	})

	// 明日计划建议（全局）。
	a.cosMyWorkSection(c, p, "明日计划与建议（全局）", "")
	a.cosMyWorkCard(c, p, func() {
		sugs := cosWorkSuggestions(d)
		if len(sugs) == 0 {
			ui.Text(c, "全局暂无命中/超期事项。").FontSize(textXs).TextColor(p.MutedForeground)
			return
		}
		for _, sg := range sugs {
			line := sg.Title
			if sg.Rule != "" {
				line = sg.Rule + " " + sg.Title
			}
			ui.Text(c, "· "+line+" —— "+sg.Detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	})

	// 重点盯的订单/客户。
	a.cosMyWorkSection(c, p, "重点盯的订单与客户", "")
	a.cosMyWorkCard(c, p, func() {
		orders := cosWorkFocusOrders(d, 8)
		if len(orders) == 0 {
			ui.Text(c, "暂无重点订单样例（报警/任务样例为空）。").FontSize(textXs).TextColor(p.MutedForeground)
		} else {
			for _, o := range orders {
				a.cosFocusOrderRow(c, s, p, o)
			}
			if sum := cosBoardSyncSummary(cosWorkFocusOrderRefs(orders)); sum != "" {
				ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			}
			if custs := cosWorkFocusCustomers(orders, 6); len(custs) > 0 {
				names := make([]string, 0, len(custs))
				for _, cu := range custs {
					names = append(names, fmt.Sprintf("%s（%d 单）", cu.Name, cu.Count))
				}
				ui.Text(c, "重点客户："+strings.Join(names, "、")).FontSize(textXs).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
			}
		}
	})

	// 待办事项。
	inboxN := 0
	if d.Inbox != nil {
		inboxN = d.Inbox.Total
	}
	wfOpen := 0
	if d.WorkflowsGlobal != nil {
		wfOpen = d.WorkflowsGlobal.Counts["in_progress"]
	} else if lc != nil {
		wfOpen = lc.Workflow.TotalOpen
	}
	a.cosMyWorkSection(c, p, "待办事项（全局）", "")
	a.cosMyWorkCard(c, p, func() {
		rows := []string{
			fmt.Sprintf("待批审批 %d 张", len(d.Pending)),
			fmt.Sprintf("待办/通知 %d 条", inboxN),
			fmt.Sprintf("进行中流程 %d 条（人工待办 %d）", wfOpen, func() int {
				if lc != nil {
					return lc.Workflow.ManualPending
				}
				return 0
			}()),
			fmt.Sprintf("今日任务超期 %d 条", overdue),
		}
		for _, r := range rows {
			ui.Text(c, "· "+r).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
	})
}

func (a *App) cosMyWorkUnmanned(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosMyWorkData) {
	st := cosUnmannedDailyStats(d.UnmannedTasks, d.UnmannedVeh)
	a.cosOpsAlertsBanner(c, s, p)
	metrics := []cosMetric{
		{Label: "今日任务", Value: itoa(st.Total), Delta: fmt.Sprintf("源平台已完成 %d · 已取消 %d", st.Completed, st.Cancelled), Hint: "今日运营 ›", OnClick: func() { a.cosEnterSection(s, cosSecBrief) }},
		{Label: "源平台任务完成率", Value: fmt.Sprintf("%.1f%%", st.CompletionRate), Delta: "源平台已完成 /（总-已取消）"},
		{Label: "车辆总数", Value: itoa(st.Vehicles), Delta: fmt.Sprintf("在线 %d · 离线 %d", st.Online, st.Offline)},
		{Label: "车辆故障率", Value: fmt.Sprintf("%.1f%%", st.FaultRate), Delta: fmt.Sprintf("维修 %d 台", st.Maintenance)},
	}
	a.cosMetricStrip(c, p, metrics)

	a.cosMyWorkSection(c, p, "每日运营", d.TenantName+" · "+d.Day)
	a.cosMyWorkCard(c, p, func() {
		taskParts := []string{
			fmt.Sprintf("任务：今日共 %d 条（源平台任务状态）", st.Total),
			fmt.Sprintf("源平台已完成 %d（%.1f%%）", st.Completed, st.CompletionRate),
			fmt.Sprintf("已取消 %d（%.1f%%）", st.Cancelled, st.CancelRate),
			fmt.Sprintf("待发车 %d", st.Planned),
			fmt.Sprintf("在途 %d", st.Enroute),
			fmt.Sprintf("到站待卸 %d", st.PendingUnload),
		}
		if st.Dispatched > 0 {
			taskParts = append(taskParts, fmt.Sprintf("已发车 %d", st.Dispatched))
		}
		if st.Unloaded > 0 {
			taskParts = append(taskParts, fmt.Sprintf("已卸货 %d", st.Unloaded))
		}
		if st.Settled > 0 {
			taskParts = append(taskParts, fmt.Sprintf("已结算 %d", st.Settled))
		}
		if st.Abnormal > 0 {
			taskParts = append(taskParts, fmt.Sprintf("异常 %d", st.Abnormal))
		}
		if st.Unknown > 0 {
			taskParts = append(taskParts, fmt.Sprintf("未知状态 %d", st.Unknown))
		}
		ui.Text(c, strings.Join(taskParts, " · ")).
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		ui.Text(c, fmt.Sprintf("车辆：共 %d 台 · 在线 %d（%.1f%%）· 离线 %d · 充电 %d · 空闲 %d · 维修 %d（故障率 %.1f%%）· 低电量 %d",
			st.Vehicles, st.Online, st.OnlineRate, st.Offline, st.Charging, st.Idle, st.Maintenance, st.FaultRate, st.LowBattery)).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		if sb := d.UnmannedScreen; sb != nil {
			for i, ln := range sb.Lines {
				if i >= 3 {
					break
				}
				ui.Text(c, "· "+ln.Text).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			}
		}
		ui.Row(c).Margin(8, 0, 0, 0).Children(func() {
			ui.Button(c.Key(s.key("mywork-uvd-brief")), "打开今日运营").Shrink(0).OnClick(func() { a.cosEnterSection(s, cosSecBrief) })
		})
	})

	a.cosMyWorkSection(c, p, "今日异常与明日建议", "按今日任务/车辆数据确定性推导；异常可一键交看板跟踪")
	a.cosMyWorkCard(c, p, func() {
		sugs := cosWorkSuggestions(d)
		for _, sg := range sugs {
			line := "· " + sg.Title + " —— " + sg.Detail
			if strings.TrimSpace(sg.Title) == "今日运营平稳" {
				ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				continue
			}
			ref := cosBoardRef{Kind: "unmanned", RefID: cosBoardUnmannedSlug(sg.Title)}
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(2, 0, 0, 0).Children(func() {
				ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
				if _, ok := cosBoardSyncGet(ref); ok {
					a.cosBoardStatusBadge(c, p, ref)
					ob := ui.ButtonBase(c.Key(s.key("mywork-uvd-board-open-" + ref.RefID))).Shrink(0).Label("打开看板")
					ob.Children(func() { ui.Text(c, "打开看板").FontSize(textXs).TextColor(p.Primary) })
					if ob.Clicked() {
						a.cosOpenBoardPage()
					}
				} else {
					bb := ui.ButtonBase(c.Key(s.key("mywork-uvd-board-" + ref.RefID))).Shrink(0).Label("交看板")
					bb.Children(func() { ui.Text(c, "交看板").FontSize(textXs).TextColor(p.Primary) })
					if bb.Clicked() {
						title := "无人车异常 · " + sg.Title
						detail := fmt.Sprintf("%s · %s\n%s\n今日任务 %d（源平台已完成 %d / 已取消 %d / 待发车 %d / 在途 %d / 到站待卸 %d）；车辆 %d 台（在线 %d / 离线 %d / 维修 %d / 低电量 %d）",
							d.TenantName, d.Day, sg.Detail, st.Total, st.Completed, st.Cancelled, st.Planned, st.Enroute, st.PendingUnload,
							st.Vehicles, st.Online, st.Offline, st.Maintenance, st.LowBattery)
						a.cosSendToBoardRef(s, title, detail, "alma://cos/mywork", ref, "无人车异常")
					}
				}
			})
		}
		if sum := cosBoardSyncSummary(cosUnmannedAnomalyRefs(sugs)); sum != "" {
			ui.Text(c, sum).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
	})

	inboxN := 0
	if d.Inbox != nil {
		inboxN = d.Inbox.Total
	}
	a.cosMyWorkSection(c, p, "待办事项", "")
	a.cosMyWorkCard(c, p, func() {
		rows := []string{
			fmt.Sprintf("待批审批 %d 张", len(d.Pending)),
			fmt.Sprintf("待办/通知 %d 条", inboxN),
			fmt.Sprintf("今日到站待卸 %d 条", st.PendingUnload),
		}
		for _, r := range rows {
			ui.Text(c, "· "+r).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
	})
}
