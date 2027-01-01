package app

// COS 主栏功能区 · 流程看板（2026-12-28 派单：Lead 规格「instances 按状态分列、
// 列头计数、卡=流程名+对象+owner+账龄、点卡展开步骤/断点/关闭条件；只读，不调
// Alma Boards API——那会拉起编程 Agent」）。
//
// 真值（2026-12-28 curl 盛包 TEN-39A 实测钉死，别猜）：
//
//	GET /v1/tenants/{t}/app-plugins/shengbao-waylink/workflows?limit=50&offset=N
//	  → {instances[], counts{total,in_progress,await_sign,ops_confirm,closed,superseded},
//	     total, offset, limit, note, …(templates/notifications 同报警端点，这里忽略)}
//	  instances[]: {id, rule_id, workflow_id, workflow_name, workflow_version,
//	     object_type, object_id, threshold_days(null|天数), owner, owner_account{display_name,…},
//	     status, status_label, current_step, current_step_name,
//	     close_reason, close_reason_label, can_advance, advance_label,
//	     agent_state_label, created_at, updated_at, closed_at(""=没关),
//	     order{order_no, customer, goods, business_date, fulfillment_status, …},
//	     break_info(null | {rule, reason, evidence{…}}),
//	     history[]{at, note, actor, action, from_step, to_step},
//	     steps[]{key, name, owner, kind, action_label, hint}}
//	  · 状态取值（counts 键实测）：in_progress / await_sign / ops_confirm / closed / superseded；
//	    未知状态如实归「其他」列，不编。
//	  · limit 服务端封顶 200（试 500 只回 200）；本分区一次 50，「加载更多」按 offset 续拉。
//	  · 无人车租户同端点 404 PLUGIN_NOT_FOUND → 可用性裁剪照报警通知同一数据源
//	    （cos_avail.go：alerts 被裁则看板同裁，不再重复探）。
//
// 红线：只读；不新造写口；不调 Boards API；缺数据如实「—」不编。
// 状态纪律：本分区状态是本文件包级单例 cosboardSt，不动 cosPanel。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecBoard = "board"

// 催办（@仓管）用的频道与对口账号（2026-12-28 实测）：#订单·履约 是履约主频道；
// 成员目录里 盛包仓管 = shengbao-warehouse@cos.local（display_name「盛包仓管」）。
// slack 的 post_message 按「@display_name」子串识别 mention（服务端真值）。
const (
	cosBoardChannelSlug      = "orders"
	cosBoardMentionWarehouse = "盛包仓管"
	cosBoardMentionDataOps   = "盛包数据运维"
)

// isBoardR5 R5 缺客户名：后端口径是「数据质量展示」，平台没有源端补名接口；
// 真正补名在源端 WayLink（盛包数据运维/IT），回读后自动销项。
func isBoardR5(in cosBoardInstance) bool {
	return strings.EqualFold(strings.TrimSpace(in.RuleID), "R5") ||
		strings.EqualFold(strings.TrimSpace(in.WorkflowID), "r5_customer_fix")
}

// cosBoardSubject 卡片/详情/催办统一用源单号（Order.OrderNo），没有才回退内部对象号；
// 避免同一单在卡片显示 2187…-01、催办草稿却写 925。
func cosBoardSubject(in cosBoardInstance) string {
	if in.Order != nil && strings.TrimSpace(in.Order.OrderNo) != "" {
		return strings.TrimSpace(in.Order.OrderNo)
	}
	return strings.TrimSpace(in.ObjectID)
}

func cosBoardMentionTarget(in cosBoardInstance) string {
	return cosBoardMentionTargetFor(in, "")
}

// cosBoardMentionTargetFor 「催办」要 @ 谁（2026-12-30 真机测试修）：
// 原实现非 R5 一律 @盛包仓管，不管任务实际责任岗位——运营的 R8 父子单核对、
// R4 签收催办都 @仓管，仓管的 R3 反而 @自己。现在按实例责任人：
//   - R5 缺客户名：源端补名只有数据运维能做 → @盛包数据运维（创始人既有口径）；
//   - 其余：OwnerAccount 显示名 或 Owner 岗位映射（cosAlertMentionRole，支持
//     「仓管/运营」多岗位串）→ 去掉当前登录账号自己；只剩自己 = 无人可催 → ""；
//   - 实例没带负责人信息（旧数据/测试夹具）→ 仍兜底 @盛包仓管，保持原行为。
//
// self 传当前账号显示名（cosAlertMentionSelfName）；传 "" 时不做自身排除（草稿/测试）。
func cosBoardMentionTargetFor(in cosBoardInstance, self string) string {
	var cands []string
	if isBoardR5(in) {
		cands = []string{cosBoardMentionDataOps}
	} else {
		owner := strings.TrimSpace(in.Owner)
		if in.OwnerAccount != nil {
			if dn := strings.TrimSpace(in.OwnerAccount.DisplayName); dn != "" {
				owner = dn
			}
		}
		if owner != "" {
			cands = cosAlertMentionRole(owner)
			if len(cands) == 0 {
				cands = []string{owner} // 已是账号显示名（如「盛包运营履约」）
			}
		}
		if len(cands) == 0 {
			cands = []string{cosBoardMentionWarehouse}
		}
	}
	if len(cands) == 0 {
		return ""
	}
	if self == "" {
		return cands[0]
	}
	selfBase := cosAlertMentionBaseName(self)
	for _, c := range cands {
		if c == self || cosAlertMentionBaseName(c) == selfBase {
			continue
		}
		return c
	}
	return "" // 责任岗位就是当前账号自己：不催自己
}

// ---- 数据模型（只声明视图用到的字段，其余交给 json 忽略）----

type cosBoardStep struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Owner       string `json:"owner"`
	Kind        string `json:"kind"`
	ActionLabel string `json:"action_label"`
	Hint        string `json:"hint"`
}

type cosBoardHistoryItem struct {
	At       string `json:"at"`
	Note     string `json:"note"`
	Actor    string `json:"actor"`
	Action   string `json:"action"`
	FromStep string `json:"from_step"`
	ToStep   string `json:"to_step"`
}

// cosBoardBreak 是断点信息（break_info；null=没断）。evidence 结构随规则变
// （R11 是 exceptions[]…），视图只原样摘要 reason，evidence 用 RawMessage 容形状。
type cosBoardBreak struct {
	Rule     string          `json:"rule"`
	Reason   string          `json:"reason"`
	Evidence json.RawMessage `json:"evidence"`
}

type cosBoardOrderBrief struct {
	OrderNo           string `json:"order_no"`
	Customer          string `json:"customer"`
	Goods             string `json:"goods"`
	BusinessDate      string `json:"business_date"`
	FulfillmentStatus string `json:"fulfillment_status"`
}

// cosBoardCustomerFix R5 客户归属补名（先记平台；未写源端、未闭单）。
type cosBoardCustomerFix struct {
	CustomerName  string `json:"customer_name"`
	Note          string `json:"note"`
	SubmittedBy   string `json:"submitted_by"`
	SubmittedAt   string `json:"submitted_at"`
	Status        string `json:"status"`
	StatusLabel   string `json:"status_label"`
	SourceWritten bool   `json:"source_written"`
}

type cosBoardInstance struct {
	ID               string                `json:"id"`
	RuleID           string                `json:"rule_id"`
	WorkflowID       string                `json:"workflow_id"`
	WorkflowName     string                `json:"workflow_name"`
	WorkflowVersion  string                `json:"workflow_version"`
	ObjectType       string                `json:"object_type"`
	ObjectID         string                `json:"object_id"`
	ThresholdDays    *int                  `json:"threshold_days"`
	Owner            string                `json:"owner"`
	OwnerAccount     *cosBoardOwnerAcct    `json:"owner_account"`
	Status           string                `json:"status"`
	StatusLabel      string                `json:"status_label"`
	CurrentStep      string                `json:"current_step"`
	CurrentStepName  string                `json:"current_step_name"`
	CloseReason      string                `json:"close_reason"`
	CloseReasonLabel string                `json:"close_reason_label"`
	CanAdvance       bool                  `json:"can_advance"`
	CanConfirmOps    bool                  `json:"can_confirm_ops"`
	AdvanceLabel     string                `json:"advance_label"`
	AgentStateLabel  string                `json:"agent_state_label"`
	CreatedAt        string                `json:"created_at"`
	UpdatedAt        string                `json:"updated_at"`
	ClosedAt         string                `json:"closed_at"`
	Order            *cosBoardOrderBrief   `json:"order"`
	BreakInfo        *cosBoardBreak        `json:"break_info"`
	History          []cosBoardHistoryItem `json:"history"`
	Steps            []cosBoardStep        `json:"steps"`
	CustomerFix      *cosBoardCustomerFix  `json:"customer_fix"`
}

type cosBoardOwnerAcct struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
}

// cosBoardMineMatch 「我的任务」：流程实例的 owner_account（id 或 email）== 当前登录人。
// 没绑 owner_account 的实例不算我的（不猜文字 owner）。纯函数，测试靶。
func cosBoardMineMatch(in cosBoardInstance, userID, email string) bool {
	oa := in.OwnerAccount
	if oa == nil {
		return false
	}
	if userID != "" && oa.ID == userID {
		return true
	}
	if email != "" && strings.EqualFold(strings.TrimSpace(oa.Email), strings.TrimSpace(email)) {
		return true
	}
	return false
}

type cosBoardResp struct {
	Instances []cosBoardInstance `json:"instances"`
	Counts    map[string]int     `json:"counts"`
	Total     int                `json:"total"`
	Offset    int                `json:"offset"`
	Limit     int                `json:"limit"`
	Note      string             `json:"note"`
}

// ---- 客户端只读方法（挂 *cosClient）----

// cosBoardPage 拉一页流程实例。不走 cosShengbaoGet（它 1MB 读上限，一页 50 个
// 实例带 steps/history 可能顶到）——本方法自管 8MB 上限，404 翻译同口径。
// status 非空 → 按状态过滤分页（2026-12-28 起 GET 透传 status，服务层在计数/
// 分页前过滤；不传 = 与旧行为一致的全量列表）。
func (c *cosClient) cosBoardPage(limit, offset int, status, rule string) (*cosBoardResp, error) {
	return c.cosBoardPageFiltered(limit, offset, status, rule, cosBoardQFilters{})
}

// cosBoardQFilters 流程看板服务端筛选（后端真值：workflows 端点支持 q/date_from/date_to/
// owner/mine/tab_counts/status/rule_id）。
type cosBoardQFilters struct {
	Q        string
	DateFrom string
	DateTo   string
	Owner    string
	Mine     bool
	TabCount bool
}

// cosBoardPageFiltered 拉一页流程实例（带服务端筛选）。不走 cosShengbaoGet（它 1MB
// 读上限，一页 50 个实例带 steps/history 可能顶到）——本方法自管 8MB 上限，404 翻译同口径。
func (c *cosClient) cosBoardPageFiltered(limit, offset int, status, rule string, f cosBoardQFilters) (*cosBoardResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/workflows?limit=%d&offset=%d",
		tenant, cosAlertsPlugin, limit, offset)
	if st := strings.TrimSpace(status); st != "" {
		path += "&status=" + url.QueryEscape(st)
	}
	if r := strings.TrimSpace(rule); r != "" {
		path += "&rule_id=" + url.QueryEscape(r)
	}
	if s := strings.TrimSpace(f.Q); s != "" {
		path += "&q=" + url.QueryEscape(s)
	}
	if s := strings.TrimSpace(f.DateFrom); s != "" {
		path += "&date_from=" + url.QueryEscape(s)
	}
	if s := strings.TrimSpace(f.DateTo); s != "" {
		path += "&date_to=" + url.QueryEscape(s)
	}
	if s := strings.TrimSpace(f.Owner); s != "" {
		path += "&owner=" + url.QueryEscape(s)
	}
	if f.Mine {
		path += "&mine=true"
	}
	if f.TabCount {
		path += "&tab_counts=true"
	}
	resp, err := c.do("GET", path, nil)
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
		return nil, cosErrf(resp.StatusCode, "流程看板拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosBoardResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosBoardAdvanceResp 是 POST …/workflows/instances/{id}/advance 的响应 {ok, instance}。
type cosBoardAdvanceResp struct {
	OK       bool              `json:"ok"`
	Instance *cosBoardInstance `json:"instance"`
}

// cosBoardAdvance 人工推进流程实例（人点 + 可留空 note；POST 既有 advance 端点，
// 与 Web 控制台「待办任务」页同一个：action=confirm_ops(R4 兼容)/advance）。
// 只把当前 manual 步骤推进到下一步「等源端回读」；关单仍由 runner 回读决定。
func (c *cosClient) cosBoardAdvance(instanceID, action, note string) (*cosBoardAdvanceResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	body, _ := json.Marshal(map[string]any{"action": action, "note": note})
	path := "/v1/tenants/" + tenant + "/app-plugins/" + cosAlertsPlugin +
		"/workflows/instances/" + url.PathEscape(instanceID) + "/advance"
	resp, err := c.do("POST", path, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, cosIntentErr(resp.StatusCode, raw)
	}
	var out cosBoardAdvanceResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosBoardSaveCustomer R5 客户归属补名（先记平台）：POST 既有插件流程端点
// …/workflows/instances/{id}/customer-attribution。只写 COS 工作流实例（留痕/历史），
// 不改源端、不改订单客户名、不关单；闭单仍只认源端回读。
func (c *cosClient) cosBoardSaveCustomer(instanceID, customerName, note string) (*cosBoardAdvanceResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	body, _ := json.Marshal(map[string]any{"customer_name": customerName, "note": note})
	path := "/v1/tenants/" + tenant + "/app-plugins/" + cosAlertsPlugin +
		"/workflows/instances/" + url.PathEscape(instanceID) + "/customer-attribution"
	resp, err := c.do("POST", path, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, cosIntentErr(resp.StatusCode, raw)
	}
	var out cosBoardAdvanceResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 纯函数（分列/账龄口径，测试钉死）----

// cosBoardOtherCol 未知状态的兜底列键（如实归「其他」，不编状态）。
const cosBoardOtherCol = "other"

// cosBoardColOrder 已知状态列（固定顺序：先要办的，再收尾的）。
// 真值（服务端 shengbao_workflows.STATUS_ORDER + 2026-12-28 实测）：instance.status
// 只有三种取值 in_progress / closed / superseded。counts 里的 await_sign /
// ops_confirm 不是独立状态——它们是 in_progress 实例 current_step 的细分计数
// （服务端 active_steps），所以只作「进行中」列头副行，不能单独成列（会重复计数）。
var cosBoardColOrder = []struct{ key, label string }{
	{"in_progress", "进行中"},
	{"closed", "已关闭"},
	{"superseded", "已替代"},
}

// cosBoardNonStatusCountKeys counts 里不是状态的键（total 是总数；ops_confirm /
// await_sign 是进行中实例的步骤细分）——算「其他」列时要排除，不然「其他」=总数。
var cosBoardNonStatusCountKeys = map[string]bool{
	"total": true, "ops_confirm": true, "await_sign": true,
}

// cosBoardCol 一列：键 + 中文名 + 服务端总数（counts；「其他」列=counts 里未知状态之和）。
type cosBoardCol struct {
	Key   string
	Label string
	Total int
}

// cosBoardColKey 实例状态 → 列键；未知如实归 other。纯函数，测试靶。
func cosBoardColKey(status string) string {
	for _, o := range cosBoardColOrder {
		if o.key == status {
			return status
		}
	}
	return cosBoardOtherCol
}

// cosBoardColumns 生成列清单：已知状态里 counts>0 的按固定顺序 + 「其他」（若
// counts 有未知状态或已加载实例里有未知状态）。counts 缺的键如实 0，不编。
func cosBoardColumns(counts map[string]int, insts []cosBoardInstance) []cosBoardCol {
	cols := make([]cosBoardCol, 0, len(cosBoardColOrder)+1)
	for _, o := range cosBoardColOrder {
		if n := counts[o.key]; n > 0 {
			cols = append(cols, cosBoardCol{Key: o.key, Label: o.label, Total: n})
		}
	}
	// 「其他」：counts 里不属于已知状态的键之和。
	other := 0
	known := map[string]bool{}
	for _, o := range cosBoardColOrder {
		known[o.key] = true
	}
	for k, n := range counts {
		if !known[k] && !cosBoardNonStatusCountKeys[k] {
			other += n
		}
	}
	hasOther := other > 0
	if !hasOther {
		for i := range insts {
			if cosBoardColKey(insts[i].Status) == cosBoardOtherCol {
				hasOther = true
				break
			}
		}
	}
	if hasOther {
		cols = append(cols, cosBoardCol{Key: cosBoardOtherCol, Label: "其他", Total: other})
	}
	return cols
}

// cosBoardAgeDays 账龄（天）：created_at 到 now；已关单封在 closed_at。
// 解析失败回 -1（视图显示「—」，不编 0）。纯函数，测试靶。
func cosBoardAgeDays(inst cosBoardInstance, now time.Time) int {
	start, err := time.Parse(time.RFC3339, inst.CreatedAt)
	if err != nil {
		return -1
	}
	end := now
	if inst.ClosedAt != "" {
		if t, err := time.Parse(time.RFC3339, inst.ClosedAt); err == nil {
			end = t
		}
	}
	d := int(end.Sub(start).Hours() / 24)
	if d < 0 {
		d = 0
	}
	return d
}

// cosBoardAgeTone 账龄语义色（纯函数，测试靶）：
//
//	阈值缺失（threshold_days=null）→ ""（不标色，不编阈值）
//	账龄 > 阈值                    → "red"（超期）
//	账龄距阈值不足 1 天（>= 阈值-1）→ "amber"（临期）
//	其余                           → ""
func cosBoardAgeTone(ageDays int, threshold *int) string {
	if ageDays < 0 || threshold == nil || *threshold <= 0 {
		return ""
	}
	if ageDays > *threshold {
		return "red"
	}
	if ageDays >= *threshold-1 {
		return "amber"
	}
	return ""
}

// cosBoardAgeText 账龄一行文案。纯函数，测试靶。
func cosBoardAgeText(ageDays int) string {
	if ageDays < 0 {
		return "账龄 —"
	}
	return fmt.Sprintf("账龄 %d 天", ageDays)
}

// ---- 分区状态（包级单例，不动 cosPanel）----

// cosboardAdv 单实例的「推进」小表单状态（人点：填可选备注 → 两步确认 → POST）。
type cosboardAdv struct {
	note    string // 备注（可留空；服务端会给默认文案）
	confirm bool   // 第二步确认态（防误点）
	busy    bool
	err     string
}

type cosboardState struct {
	tenant   string // 数据属于哪个租户（换租户/退出后据此重拉）
	loading  bool
	fetching bool // 渲染线程同步置位，防重复起 goroutine
	err      string
	data     *cosBoardResp
	loaded   int                     // 已加载实例数（含追加页；按 id 去重）
	expanded map[string]bool         // 展开详情的实例 id
	adv      map[string]*cosboardAdv // 实例 id → 推进表单状态

	// 通栏列表 + 详情页（2026-12-30 Orca 对齐）：openID 非空 = 当前详情实例（列表隐藏）；
	// status 是工具栏的下划线状态视图（""=全部，其余=服务端 status 真值）。
	openID string
	status string
	// 状态视图计数：按状态过滤的响应里 counts 只统计该状态，不能覆盖全量标签；
	// 这里留最近一次「全部」响应的 counts/total 真值（nil=还没拉到过全量响应，回退 data）。
	fullCounts map[string]int
	fullTotal  int
	// 单列表翻页：「加载更多」按 offset 续拉（带当前状态/规则/筛选参数）。
	nextOff  int
	moreBusy bool
	moreErr  string
	moreDone bool

	// 按状态分列翻页（2026-12-28 起 GET 透传 status）：每列各自的 offset/在途/错误。
	// colOff[st] = 已在「status=st 过滤列表」里取到第几条（首屏取自初始页里该状态的
	// 条数——同一排序下过滤列表的前缀，数学上就是对的 offset）。
	colOff  map[string]int
	colBusy map[string]bool
	colErr  map[string]string
	// 一键推进（②）：每列 confirm/busy 状态（人点确认后逐条调 advance，有失败逐条报）。
	bulkConfirm map[string]bool
	bulkBusy    map[string]bool

	// mine = 只看「我的」：owner_account == 当前登录人（创始人 2026-12-28「傻瓜式：只看自己该办的」）。
	// 现在走后端 mine=true 参数（服务端按当前登录人过滤）；客户端不再二次筛。
	mine bool
	// rule 非空 = 只看某规则的实例（「去处理」从规则卡跳进来时设；清除回全量）。
	rule    string
	mention map[string]*cosboardMention // 实例 id → @催办表单
	// R5 客户归属补名（2026-12-30 创始人：先能写）实例 id → 表单状态。
	cust map[string]*cosboardCustForm

	// 筛选（后端真参数 q/date_from/date_to/owner/mine/tab_counts）
	filters    cosListFilterState
	ownerIn    string
	fetchedSig string // 已按此签名拉过（变化→重拉）
}

// cosboardMention 「@催办」小表单状态（人点：草稿→发送到 #订单·履约）。
// cosboardCustForm R5 客户归属补名表单（先记平台；源端写口开放后回写）。
type cosboardCustForm struct {
	name string
	note string
	busy bool
	err  string
}

type cosboardMention struct {
	open   bool
	inited bool
	text   string
	busy   bool
	err    string
}

var cosboardSt *cosboardState

func cosboardGetState() *cosboardState {
	if cosboardSt == nil {
		cosboardSt = &cosboardState{expanded: map[string]bool{}, adv: map[string]*cosboardAdv{}, mention: map[string]*cosboardMention{}, cust: map[string]*cosboardCustForm{}}
	}
	return cosboardSt
}

// custFor 取（懒建）某实例的 R5 客户归属补名表单状态。
func (st *cosboardState) custFor(id string) *cosboardCustForm {
	if st.cust == nil {
		st.cust = map[string]*cosboardCustForm{}
	}
	f := st.cust[id]
	if f == nil {
		f = &cosboardCustForm{}
		st.cust[id] = f
	}
	return f
}

// mentionFor 取（懒建）某实例的 @催办表单状态。
func (st *cosboardState) mentionFor(id string) *cosboardMention {
	if st.mention == nil {
		st.mention = map[string]*cosboardMention{}
	}
	m := st.mention[id]
	if m == nil {
		m = &cosboardMention{}
		st.mention[id] = m
	}
	return m
}

// advFor 取（懒建）某实例的推进表单状态。
func (st *cosboardState) advFor(id string) *cosboardAdv {
	if st.adv == nil {
		st.adv = map[string]*cosboardAdv{}
	}
	a := st.adv[id]
	if a == nil {
		a = &cosboardAdv{}
		st.adv[id] = a
	}
	return a
}

// cosboardEnsure 进入分区/发现租户变了就拉一次（幂等）。
func (a *App) cosboardEnsure(s *cosPanel) {
	st := cosboardGetState()
	cur, _ := s.client.tenantInfo()
	cosboardSyncTenant(st, cur)
	if st.fetching || st.loading {
		return
	}
	// 数据被外部入口清空（深链带规则/单号跳转）时回到「全部」视图，不复用上一轮的详情/状态。
	if st.data == nil && st.err == "" {
		st.status, st.openID = "", ""
	}
	if st.data != nil && st.err == "" && st.tenant == cur && cosBoardFilterSig(st) == st.fetchedSig {
		return
	}
	a.cosboardFetch(s)
}

// cosboardSyncTenant 租户变化时清本页的界面态：详情页、状态视图、全量计数（不跨租户）。
// 返回是否发生了切换。纯状态操作，不触发拉取。
func cosboardSyncTenant(st *cosboardState, cur string) bool {
	if st == nil || cur == "" || st.tenant == "" || st.tenant == cur {
		return false
	}
	st.openID = ""
	st.status = ""
	st.fullCounts, st.fullTotal = nil, 0
	st.nextOff, st.moreBusy, st.moreErr, st.moreDone = 0, false, "", false
	return true
}

// cosBoardFilterSig 流程看板筛选签名（关键词/日期/负责人/我的）。与 fetchedSig 对照触发重拉。
func cosBoardFilterSig(st *cosboardState) string {
	mine := "0"
	if st.mine {
		mine = "1"
	}
	return strings.TrimSpace(st.filters.Search) + "|" + strings.TrimSpace(st.filters.DateFrom) +
		"|" + strings.TrimSpace(st.filters.DateTo) + "|" + strings.TrimSpace(st.ownerIn) + "|" + mine +
		"|" + strings.TrimSpace(st.status)
}

// cosboardQFiltersNow 当前状态 → 服务端筛选参数（日期只在样式合法时传；tab_counts 恒开）。
func cosboardQFiltersNow(st *cosboardState) cosBoardQFilters {
	f := cosBoardQFilters{
		Q: strings.TrimSpace(st.filters.Search), Owner: strings.TrimSpace(st.ownerIn),
		Mine: st.mine, TabCount: true,
	}
	if cosDateIsValid(st.filters.DateFrom) {
		f.DateFrom = strings.TrimSpace(st.filters.DateFrom)
	}
	if cosDateIsValid(st.filters.DateTo) {
		f.DateTo = strings.TrimSpace(st.filters.DateTo)
	}
	return f
}

// cosboardFetch 拉第一页（50 条）替换整个看板；「加载更多」走 cosboardMore。
func (a *App) cosboardFetch(s *cosPanel) {
	st := cosboardGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	cosboardSyncTenant(st, cur)
	st.fetching, st.loading, st.err = true, true, ""
	sig := cosBoardFilterSig(st)
	status := strings.TrimSpace(st.status)
	go func() {
		rule := st.rule
		qf := cosboardQFiltersNow(st)
		resp, err := cosFetchRetry2(func() (*cosBoardResp, error) {
			return s.client.cosBoardPageFiltered(50, 0, status, rule, qf)
		})
		if err != nil && a.cosAuthGone(s, err) {
			return // 401 自愈回登录页
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if cur2, _ := s.client.tenantInfo(); cur2 != cur {
				cosboardSyncTenant(st, cur2)
				return // 请求在途时切了租户：旧响应不回写
			}
			cosboardSyncTenant(st, cur)
			st.tenant = cur
			st.fetchedSig = sig
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err, st.loaded = resp, "", len(resp.Instances)
			st.nextOff = len(resp.Instances)
			if resp.Offset > 0 {
				st.nextOff = resp.Offset + len(resp.Instances)
			}
			st.moreBusy, st.moreErr, st.moreDone = false, "", false
			if status == "" {
				// 只有「全部」响应的 counts 是全量真值；状态过滤响应只统计该状态，不覆盖标签。
				st.fullCounts, st.fullTotal = resp.Counts, resp.Total
			}
			st.expanded = map[string]bool{} // 换租户/刷新后旧展开不作数
			st.adv = map[string]*cosboardAdv{}
			st.colOff = cosBoardInitColOff(resp.Instances)
			st.colBusy, st.colErr = map[string]bool{}, map[string]string{}
			st.bulkConfirm, st.bulkBusy = map[string]bool{}, map[string]bool{}
			st.mention = map[string]*cosboardMention{}
		})
	}()
}

// cosboardMore 单列表「加载更多」：按当前状态视图/规则/筛选的真实 offset 续拉，
// 按 id 去重追加；total 用服务端返回（过滤后的视图总数），不编计数。
func (a *App) cosboardMore(s *cosPanel) {
	st := cosboardGetState()
	if st.data == nil || st.moreBusy || st.moreDone || st.fetching || st.loading {
		return
	}
	total := st.data.Total
	if total < len(st.data.Instances) {
		total = len(st.data.Instances)
	}
	if len(st.data.Instances) >= total {
		return
	}
	if st.nextOff <= 0 {
		st.nextOff = len(st.data.Instances)
	}
	st.moreBusy, st.moreErr = true, ""
	offset := st.nextOff
	sig := cosBoardFilterSig(st)
	status := strings.TrimSpace(st.status)
	cur, _ := s.client.tenantInfo()
	rule := st.rule
	qf := cosboardQFiltersNow(st)
	client := s.client
	go func() {
		resp, err := cosFetchRetry2(func() (*cosBoardResp, error) {
			return client.cosBoardPageFiltered(50, offset, status, rule, qf)
		})
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			st.moreBusy = false
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if st.data == nil || st.fetchedSig != sig {
				return // 筛选/视图已变，丢弃旧页
			}
			if err != nil {
				st.moreErr = err.Error()
				return
			}
			if len(resp.Instances) == 0 {
				st.moreDone = true
				return
			}
			seen := map[string]bool{}
			for i := range st.data.Instances {
				seen[st.data.Instances[i].ID] = true
			}
			added := 0
			for i := range resp.Instances {
				in := resp.Instances[i]
				if seen[in.ID] {
					continue
				}
				st.data.Instances = append(st.data.Instances, in)
				seen[in.ID] = true
				added++
			}
			if added == 0 {
				st.moreErr = "服务端未按当前筛选返回新数据（可能忽略了筛选/分页参数）：本页全是已加载过的实例"
				st.moreDone = true
				return
			}
			st.nextOff = offset + len(resp.Instances)
			st.loaded = len(st.data.Instances)
			if resp.Total > st.data.Total {
				st.data.Total = resp.Total
			}
		})
	}()
}

// cosBoardInitColOff 首屏（不带 status 的一页）→ 每个状态列的起始 offset：
// 该页里这个状态的条数。同一 updated_at 倒序下，过滤列表的前 k 条就是这一页里
// 该状态的 k 条（过滤不改相对顺序），所以 k 就是该列下一次请求的正确 offset。
// 纯函数，测试靶。
func cosBoardInitColOff(insts []cosBoardInstance) map[string]int {
	off := map[string]int{}
	for i := range insts {
		off[cosBoardColKey(insts[i].Status)]++
	}
	return off
}

// cosboardColMore 「加载本列更多」：带 status 向服务端要这一列自己的下一页
// （offset=colOff[status]），按 id 去重追加；counts 不被过滤响应覆盖（status
// 过滤后服务端 counts 只统计该状态，不能拿来当全量计数）。「其他」列不翻。
func (a *App) cosboardColMore(s *cosPanel, statusKey string) {
	st := cosboardGetState()
	if st.data == nil || st.colBusy[statusKey] {
		return
	}
	if st.colBusy == nil {
		st.colBusy = map[string]bool{}
	}
	if st.colErr == nil {
		st.colErr = map[string]string{}
	}
	st.colBusy[statusKey], st.colErr[statusKey] = true, ""
	off, client := st.colOff[statusKey], s.client
	go func() {
		rule := st.rule
		qf := cosboardQFiltersNow(st)
		resp, err := cosFetchRetry2(func() (*cosBoardResp, error) { return client.cosBoardPageFiltered(50, off, statusKey, rule, qf) })
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			st.colBusy[statusKey] = false
			if err != nil {
				st.colErr[statusKey] = err.Error()
				return
			}
			if st.data == nil {
				return
			}
			seen := map[string]bool{}
			for i := range st.data.Instances {
				seen[st.data.Instances[i].ID] = true
			}
			added := 0
			for i := range resp.Instances {
				if !seen[resp.Instances[i].ID] {
					st.data.Instances = append(st.data.Instances, resp.Instances[i])
					added++
				}
			}
			if len(resp.Instances) > 0 && added == 0 {
				// 服务端把 status 忽略了（旧版 API）：回的全是已加载过的行——
				// 如实报错并停住，不假装翻到了。
				st.colErr[statusKey] = "服务端未按状态过滤（该 API 还没部署 status 参数）：本页全是已载入的重复实例"
				return
			}
			st.colOff[statusKey] += len(resp.Instances)
			st.loaded = len(st.data.Instances)
		})
	}()
}

// ---- 通栏列表 + 详情页（Orca 对齐，2026-12-30）----

// init 注册「全部任务」的流程看板详情态 provider：详情页由外层统一标题带画
// 「← 全部任务 + 标题 + meta」，列表态返回 false 继续画「全部任务 + tabs」。
func init() {
	cosIATasksDetailProviders["board"] = cosboardDetailProvider
}

// cosboardDetailProvider 当前详情实例（st.openID）→ 标题/状态·负责人/返回。
// 列表态或实例已不在已加载列表里返回 false。换租户时先清详情态（不跨租户展示）。
func cosboardDetailProvider() (cosIATaskDetail, bool) {
	st := cosboardGetState()
	if ia := cosIAGetState(); ia != nil && ia.tenant != "" {
		cosboardSyncTenant(st, ia.tenant)
	}
	id := strings.TrimSpace(st.openID)
	if id == "" || st.data == nil {
		return cosIATaskDetail{}, false
	}
	for i := range st.data.Instances {
		if st.data.Instances[i].ID != id {
			continue
		}
		in := st.data.Instances[i]
		return cosIATaskDetail{
			title: cosboardDetailTitle(in),
			meta:  cosboardDetailMeta(in),
			back:  func() { st.openID = "" },
		}, true
	}
	st.openID = "" // 刷新/筛选后不在已加载列表：回列表，不留幽灵详情
	return cosIATaskDetail{}, false
}

// cosboardTitle 流程/问题短名（后端 workflow_name；空则规则号中文名；再空「流程实例」）。
func cosboardTitle(in cosBoardInstance) string {
	name := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.WorkflowName)))
	if name == "" {
		if rid := strings.TrimSpace(in.RuleID); rid != "" {
			name = cosHumanFlowLabel(rid)
		}
	}
	if name == "" {
		name = "流程实例"
	}
	return name
}

// cosboardDetailTitle 详情标题：流程名优先；没流程名时用对象号（源单号/内部对象号）。
func cosboardDetailTitle(in cosBoardInstance) string {
	if name := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.WorkflowName))); name != "" {
		return name
	}
	if subj := strings.TrimSpace(cosBoardSubject(in)); subj != "" {
		return subj
	}
	return cosboardTitle(in)
}

// cosboardOwnerText 负责人显示名（owner_account 显示名优先，其次文字 owner）。
func cosboardOwnerText(in cosBoardInstance) string {
	if in.OwnerAccount != nil {
		if dn := strings.TrimSpace(in.OwnerAccount.DisplayName); dn != "" {
			return dn
		}
	}
	if o := strings.TrimSpace(cosHumanWorkbenchText(in.Owner)); o != "" {
		return cosPlainText(o)
	}
	return "—"
}

// cosboardStatusText 状态中文（后端 status_label 优先，其次按 status 真值映射，未知不露英文）。
func cosboardStatusText(in cosBoardInstance) string {
	if lbl := strings.TrimSpace(cosHumanWorkbenchText(in.StatusLabel)); lbl != "" {
		return cosPlainText(lbl)
	}
	switch strings.TrimSpace(in.Status) {
	case "in_progress":
		return "进行中"
	case "closed":
		return "已关闭"
	case "superseded":
		return "已替代"
	}
	if s := strings.TrimSpace(cosHumanStatus(in.Status)); s != "" && s != "未知状态" {
		return s
	}
	return "其他"
}

// cosboardStatusTone 状态 pill 语义色。
func cosboardStatusTone(status string) string {
	switch strings.TrimSpace(status) {
	case "in_progress":
		return "blue"
	case "closed":
		return "green"
	}
	return ""
}

// cosboardDetailMeta 详情标题带右侧 meta：状态 · 负责人。
func cosboardDetailMeta(in cosBoardInstance) string {
	return cosboardStatusText(in) + " · " + cosboardOwnerText(in)
}

// cosboardStatusView 工具栏状态视图（键=服务端 status 真值，""=全部；标签带真实计数）。
type cosboardStatusView struct {
	Key   string
	Label string
}

var cosboardStatusViewDefs = []struct{ Key, Label string }{
	{"", "全部"},
	{"in_progress", "进行中"},
	{"closed", "已关闭"},
	{"superseded", "已替代"},
}

// cosboardViewCounts 状态视图计数来源：优先最近一次「全部」响应的 counts/total，
// 没拉到过全量响应时回退当前 data 的 counts/total（测试/异常状态也如实显示）。
func cosboardViewCounts(st *cosboardState) (map[string]int, int) {
	if st == nil {
		return nil, 0
	}
	if st.fullCounts != nil {
		return st.fullCounts, st.fullTotal
	}
	if st.data != nil {
		return st.data.Counts, st.data.Total
	}
	return nil, 0
}

// cosboardStatusViews 工具栏左侧下划线视图：全部 / 进行中 / 已关闭 / 已替代；
// 计数取 counts 真值（缺失按 0，与既有列口径一致），不编总数。
func cosboardStatusViews(st *cosboardState) []cosboardStatusView {
	counts, total := cosboardViewCounts(st)
	out := make([]cosboardStatusView, 0, len(cosboardStatusViewDefs))
	for _, d := range cosboardStatusViewDefs {
		n := 0
		if d.Key == "" {
			if counts != nil {
				if v, ok := counts["total"]; ok {
					n = v
				} else {
					n = total
				}
			} else {
				n = total
			}
		} else if counts != nil {
			n = counts[d.Key]
		}
		out = append(out, cosboardStatusView{Key: d.Key, Label: fmt.Sprintf("%s %d", d.Label, n)})
	}
	return out
}

// cosboardAdvanceable 当前已加载里可一键推进的实例（进行中 + can_advance）。
func cosboardAdvanceable(insts []cosBoardInstance) []cosBoardInstance {
	out := make([]cosBoardInstance, 0)
	for i := range insts {
		if insts[i].CanAdvance && insts[i].Status == "in_progress" {
			out = append(out, insts[i])
		}
	}
	return out
}

// cosboardNoticeText 提示带计数（真实已加载/总数；「我的」保留原口径；不编数字）。
func cosboardNoticeText(st *cosboardState, data *cosBoardResp) string {
	if st == nil || data == nil {
		return ""
	}
	shownN := len(data.Instances)
	total := data.Total
	if total < shownN {
		total = shownN
	}
	var s string
	if st.mine {
		s = fmt.Sprintf("我的 %d 条（已载 %d / 共 %d）", shownN, shownN, total)
	} else {
		s = fmt.Sprintf("已加载 %d / 共 %d 条", shownN, total)
	}
	if st.moreDone && shownN < total {
		s += " · 服务端未返回更多"
	}
	if st.fetching || st.loading {
		s += " · 加载中…"
	}
	return s
}

// ---- 视图 ----

// cosboardContent 流程看板页签（全部任务里）：Orca 通栏列表 + 详情页。
// 列表态：工具栏（状态下划线视图 + 我的/刷新）→ 紧凑筛选条（日期/搜索/负责人/清空）
// → 计数提示 → 已加载可推进的紧凑批量条 → 通栏列表（cosOrcaRow + hairline）
// → 加载更多。点行进入详情页：列表隐藏，详情体复用 cosboardDetail（R5 补名/推进/
// 催办/步骤历史原样保留）；外层标题带由 provider 画「← 全部任务 + 标题 + meta」。
// 不画页面大标题带（统一标题带由 cos_ia_pages.go 负责）。
func (a *App) cosboardContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosboardGetState()
	cur, _ := s.client.tenantInfo()
	cosboardSyncTenant(st, cur)
	// 外部入口（深链带规则/单号）会清 data：回到全部视图，不复用上一轮的详情/状态。
	if st.data == nil && st.err == "" && !st.fetching && !st.loading {
		st.status, st.openID = "", ""
	}
	if !st.fetching && !st.loading && (st.tenant != cur || (st.data == nil && st.err == "") || cosBoardFilterSig(st) != st.fetchedSig) {
		a.cosboardFetch(s)
	}
	// 详情态：st.openID 指向已加载实例时列表隐藏，只画详情体（Scroll + gutter 24）。
	if id := strings.TrimSpace(st.openID); id != "" && st.data != nil {
		for i := range st.data.Instances {
			in := st.data.Instances[i]
			if in.ID != id {
				continue
			}
			ui.Column(c.Key("cos-board")).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
					ui.Column(c).FillWidth().Padding(14, 24, 24, 24).Selectable().Children(func() {
						a.cosboardDetail(c, s, p, in)
					})
				})
			})
			return
		}
		st.openID = "" // 刷新/筛选后不在已加载列表：回列表，不留幽灵详情
	}
	if st.err != "" {
		ui.Column(c).FillWidth().Padding(12, 24, 12, 24).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 6, 0, 0).Children(func() {
				if mgBtn(c.Key(s.key("board-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).Shrink(0).Clicked() {
					a.cosboardFetch(s)
				}
			})
		})
		return
	}
	if st.data == nil {
		cosLoadingLine(c, p)
		return
	}
	data := st.data
	ui.Column(c.Key("cos-board")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 工具栏：左=真实状态视图（下划线，计数取 counts 真值），右=我的 / 刷新。
		cosOrcaToolbar(c, p, func() {
			for _, v := range cosboardStatusViews(st) {
				v := v
				key := strings.TrimSpace(v.Key)
				if key == "" {
					key = "all"
				}
				cosOrcaViewTab(c, s, p, "board-status-"+key, v.Label, st.status == v.Key, func() {
					if st.status == v.Key {
						return
					}
					st.status = v.Key
					st.openID = ""
					a.cosboardFetch(s) // 状态走服务端 status 参数（与任务中心同一真值）
				})
			}
		}, func() {
			// 「我的」切换（按 owner_account 对账号；平台管理员=上帝视角默认关）。
			cosOrcaChip(c, s, p, "board-mine", "我的", st.mine, func() {
				st.mine = !st.mine
				a.cosboardFetch(s) // 「我的」走后端 mine=true 参数，切换即重拉
			})
			if mgBtn(c.Key(s.key("board-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
				a.cosboardFetch(s)
			}
			if cosWLReadbackVisible(s) {
				if mgBtn(c.Key(s.key("board-readback-open")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "核对并完成"}).Shrink(0).Clicked() {
					a.cosWLReadbackOpen(s)
				}
			}
		})
		// 紧凑筛选条（后端 q/日期/负责人 真参数；「我的」也是后端参数）。
		ui.Column(c).FillWidth().Shrink(0).Padding(6, 24, 4, 24).Gap(4).Children(func() {
			ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
				cosDateRangeBar(c, p, s.key("board"), &st.filters, cosDateRangePresets(), nil)
				cosListSearchInput(c, p, s.key("board"), "搜索", "搜流程名 / 对象 / 负责人 / 订单", &st.filters.Search, nil)
				ui.Box(c).Width(104).Shrink(0).Children(func() {
					ui.TextInput(c.Key(s.key("board-owner")), &st.ownerIn).Placeholder("负责人")
				})
				cosClearFiltersLink(c, p, s.key("board-clear"), &st.filters, nil)
				if strings.TrimSpace(st.ownerIn) != "" {
					if mgBtn(c.Key(s.key("board-clear-owner")), p, btnOpt{V: btnGhost, Sm: true, Label: "清空负责人"}).Shrink(0).Clicked() {
						st.ownerIn = ""
					}
				}
				if st.rule != "" {
					ui.Text(c, "仅看 "+st.rule).FontSize(textXs).FontWeight(600).TextColor(p.Primary).Shrink(0).MaxLines(1)
					if mgBtn(c.Key(s.key("board-clear-rule")), p, btnOpt{V: btnGhost, Sm: true, Label: "清除筛选"}).Shrink(0).Clicked() {
						a.cosboardClearRule(s)
					}
				}
			})
			if st.filters.cosListActive() || strings.TrimSpace(st.ownerIn) != "" || st.rule != "" {
				cosLocalFilterNote(c, p, "流程看板筛选走后端参数（关键词/日期/负责人/我的），不是本地过滤。")
			}
		})
		// 提示带：真实计数/加载/错误（不是总结横幅）。
		cosOrcaNotice(c, p, cosboardNoticeText(st, data))
		// 一键推进（仅已加载可推进项）：列表上方紧凑批量条；真实写口沿用 cosBoardAdvance。
		if adv := cosboardAdvanceable(data.Instances); len(adv) > 0 && s.client != nil && s.client.cosCanOperate() {
			ui.Column(c).FillWidth().Shrink(0).Padding(4, 24, 4, 24).Children(func() {
				a.cosboardBulkAdvanceBar(c, s, p, cosBoardCol{Key: "loaded", Label: "已加载"}, data.Instances)
			})
		}
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				if len(data.Instances) == 0 {
					if st.mine {
						cosEmptyLine(c, p, "当前筛选下没有分给你的实例（服务端按你的账号过滤；可以关掉「我的」看全部，或点刷新）")
					} else {
						cosEmptyLine(c, p, "暂无流程实例")
					}
					return
				}
				cosOrcaListHead(c, p, func() {
					ui.Text(c, "流程 / 规则").Width(220).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, "对象号").Width(150).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, "状态").Width(76).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, "负责人").Width(100).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, "当前步骤").Grow(1).MinWidth(0).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
					ui.Text(c, "账龄").Width(80).FontSize(11).FontWeight(600).TextColor(p.MutedForeground).MaxLines(1)
				})
				now := time.Now()
				for i := range data.Instances {
					a.cosboardRow(c, s, p, data.Instances[i], now)
				}
				total := data.Total
				if total < len(data.Instances) {
					total = len(data.Instances)
				}
				if total > len(data.Instances) && !st.moreDone {
					lbl := fmt.Sprintf("加载更多（已加载 %d / 共 %d）", len(data.Instances), total)
					if st.moreBusy {
						lbl = "加载中…"
					}
					ui.Row(c).FillWidth().Shrink(0).Padding(8, 24, 16, 24).Children(func() {
						if mgBtn(c.Key(s.key("board-more")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: lbl}).Shrink(0).Clicked() && !st.moreBusy {
							a.cosboardMore(s)
						}
					})
				}
				if st.moreErr != "" {
					ui.Column(c).FillWidth().Padding(4, 24, 12, 24).Children(func() {
						cosHumanErrorBlock(c, p, "board-more-err", st.moreErr)
					})
				}
			})
		})
		a.cosWLReadbackOverlay(c, s, p, func() { a.cosboardFetch(s) })
	})
}

// cosboardStepText 当前步骤显示文案（R5 的源步骤「补客户名」容易被误读成本页可补，改成准确说法）。
func cosboardStepText(in cosBoardInstance) string {
	step := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.CurrentStepName)))
	if isBoardR5(in) && in.CurrentStep == "ops_fix_customer" {
		step = "运营核对客户归属（需在 WayLink 补全）"
	}
	return step
}

// cosboardRow 通栏列表一行（cosOrcaRow + 底部 hairline）：真实列 = 流程/规则、对象号、
// 状态、负责人、当前步骤、账龄；整行可点进入详情页（不再卡内展开/三列并排）。
func (a *App) cosboardRow(c *ui.Context, s *cosPanel, p *theme.Palette, in cosBoardInstance, now time.Time) {
	st := cosboardGetState()
	title := cosboardTitle(in)
	subject := orDash(cosBoardSubject(in))
	status := cosboardStatusText(in)
	owner := cosboardOwnerText(in)
	step := orDash(cosboardStepText(in))
	age := cosBoardAgeDays(in, now)
	ageInk := p.MutedForeground
	switch cosBoardAgeTone(age, in.ThresholdDays) {
	case "red":
		ageInk = p.Destructive
	case "amber":
		ageInk = cvIndAmber(p)
	}
	b := cosOrcaRow(c, s.key("board-row-"+in.ID), p, st.openID == in.ID, title, func() {
		st.openID = in.ID
	})
	b.BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.4)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Width(220).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
				if rule := strings.TrimSpace(in.RuleID); rule != "" {
					cosOrcaPill(c, p, rule, "")
				}
				ui.Text(c, title).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			ui.Text(c, subject).Width(150).FontSize(textXs).TextColor(p.Foreground).
				MaxLines(1).Ellipsis("…")
			ui.Column(c).Width(76).AlignItems(ui.Start).Children(func() {
				cosOrcaPill(c, p, status, cosboardStatusTone(in.Status))
			})
			ui.Text(c, owner).Width(100).FontSize(textXs).TextColor(p.MutedForeground).
				MaxLines(1).Ellipsis("…")
			ui.Text(c, step).Grow(1).MinWidth(0).FontSize(textXs).TextColor(p.MutedForeground).
				MaxLines(1).Ellipsis("…")
			ui.Text(c, cosBoardAgeText(age)).Width(80).FontSize(textXs).FontWeight(600).
				TextColor(ageInk).MaxLines(1)
		})
	})
}

// cosboardColumn 一列：列头（名+服务端计数+已加载）+ 卡列表（列内滚动）。
// counts 传进来只为一件事：「进行中」列头副行显示步骤细分（待签收/待运营确认）。
func (a *App) cosboardColumn(c *ui.Context, s *cosPanel, p *theme.Palette, col cosBoardCol, insts []cosBoardInstance, counts map[string]int) {
	st := cosboardGetState()
	loadedHere := len(insts)
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Margin(0, 0, 0, 8).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Padding(2, 2, 4, 2).Children(func() {
			ui.Text(c, col.Label).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1)
			// 列头计数=servers 真值；「其他」列无服务端细目，总数如实 0 时显示已加载数。
			n := col.Total
			shown := fmt.Sprintf("%d", n)
			if col.Key == cosBoardOtherCol && n == 0 {
				n, shown = loadedHere, fmt.Sprintf("%d", loadedHere)
			}
			g2Badge(c, shown, p.MutedForeground, ui.Color{}, p.Border)
			if n > loadedHere {
				ui.Text(c, fmt.Sprintf("载 %d", loadedHere)).
					FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		// 进行中的步骤细分（服务端 active_steps 真值：await_sign / ops_confirm）。
		if col.Key == "in_progress" {
			wait, ops := counts["await_sign"], counts["ops_confirm"]
			if wait > 0 || ops > 0 {
				ui.Text(c, fmt.Sprintf("当前步骤：待签收 %d · 待运营确认 %d", wait, ops)).
					FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Margin(0, 0, 4, 2).MaxLines(1)
			}
		}
		a.cosboardBulkAdvanceBar(c, s, p, col, insts)
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				if loadedHere == 0 && col.Total == 0 {
					ui.Text(c, "本列 0 条").FontSize(textXs).
						TextColor(p.MutedForeground).Padding(4, 2).MaxLines(2).Wrap()
					return
				}
				for i := range insts {
					a.cosboardCard(c, s, p, insts[i])
				}
				// 按状态翻本列更多（status 透传分页；「其他」列服务端没这过滤→不翻）。
				if col.Key != cosBoardOtherCol && col.Total > loadedHere {
					lbl := fmt.Sprintf("加载本列更多（已载 %d / 共 %d）", loadedHere, col.Total)
					if st.colBusy[col.Key] {
						lbl = "加载中…"
					}
					mb := ui.ButtonBase(c.Key(s.key("board-col-more-" + col.Key))).Shrink(0).Label(lbl)
					mb.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary) })
					if mb.Clicked() && !st.colBusy[col.Key] {
						a.cosboardColMore(s, col.Key)
					}
					if e := st.colErr[col.Key]; e != "" {
						cosHumanErrorBlock(c, p, "board-col-err-"+col.Key, e)
					}
				}
			})
		})
	})
}

// cosboardCard 一张实例卡：流程名 · 对象 · owner · 账龄（超期红/临期琥珀）；
// 点卡就地展开：当前步骤 / 全部步骤 / 断点 / 关闭条件 / 最近动态 / 订单摘要。
func (a *App) cosboardCard(c *ui.Context, s *cosPanel, p *theme.Palette, in cosBoardInstance) {
	st := cosboardGetState()
	open := st.expanded[in.ID]
	age := cosBoardAgeDays(in, time.Now())
	tone := cosBoardAgeTone(age, in.ThresholdDays)
	ageInk := p.MutedForeground
	switch tone {
	case "red":
		ageInk = p.Destructive
	case "amber":
		ageInk = cvIndAmber(p)
	}
	name := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.WorkflowName)))
	if name == "" {
		if rid := strings.TrimSpace(in.RuleID); rid != "" {
			name = cosHumanFlowLabel(rid)
		} else {
			name = "流程实例"
		}
	}
	subject := orDash(cosBoardSubject(in))
	owner := orDash(in.Owner)
	if in.OwnerAccount != nil && strings.TrimSpace(in.OwnerAccount.DisplayName) != "" {
		owner = in.OwnerAccount.DisplayName
	}
	b := ui.ButtonBase(c.Key(s.key("board-card-"+in.ID))).FillWidth().Shrink(0).
		Radius(radiusSm).Border(1, p.Border).Padding(6).AlignItems(ui.Start).Margin(0, 0, 6, 0)
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	// mygo 的 ButtonBase 孩子是横向 Row：卡内必须自包一层 Column，否则标题行/
	// 对象行/当前行会被并排压缩成三分之一宽（2026-12-28 真机截图实测）。
	b.Children(func() {
		ui.Column(c).FillWidth().MinWidth(0).Children(func() {
			ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, name).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Text(c, cosBoardAgeText(age)).FontSize(textXs).FontWeight(600).
					TextColor(ageInk).Shrink(0).MaxLines(1)
			})
			statusText := strings.TrimSpace(cosHumanWorkbenchText(in.StatusLabel))
			if statusText == "" {
				statusText = cosHumanStatus(in.Status)
			}
			kind := "对象"
			if in.Order != nil || strings.EqualFold(strings.TrimSpace(in.ObjectType), "order") {
				kind = "订单"
			}
			line := kind + " " + subject
			if isBoardR5(in) {
				line += " · 未填客户名"
			}
			line += " · " + cosPlainText(cosHumanWorkbenchText(owner)) + " · " + cosPlainText(statusText)
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
			if stepNow := cosboardStepText(in); !open && stepNow != "" {
				ui.Text(c, "当前："+stepNow).FontSize(textXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
			}
			if open {
				a.cosboardDetail(c, s, p, in)
			}
		})
	})
	if b.Clicked() {
		if st.expanded[in.ID] {
			delete(st.expanded, in.ID)
		} else {
			st.expanded[in.ID] = true
		}
	}
}

// cosboardDetail 卡展开体（只在 open 时渲染）：先给订单/源单号与「怎么处理」，
// 再给当前步骤、推进/催办；R5 是数据质量展示（平台无补名接口），明确写清去源端
// WayLink 由数据运维补名，不能伪装成本页可补录。
func (a *App) cosboardDetail(c *ui.Context, s *cosPanel, p *theme.Palette, in cosBoardInstance) {
	isR5 := isBoardR5(in)
	rawSubject := strings.TrimSpace(cosBoardSubject(in))
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		// 1) 订单/对象关键信息置顶：源单号（+ 内部行号）+ 客户/商品/业务日 + 复制单号。
		if od := in.Order; od != nil {
			line := "订单 " + orDash(rawSubject)
			if in.ObjectID != "" && strings.TrimSpace(in.ObjectID) != rawSubject {
				line += "（内部编号 " + strings.TrimSpace(in.ObjectID) + "）"
			}
			if cust := strings.TrimSpace(od.Customer); cust != "" {
				line += " · 客户 " + cust
			} else if isR5 {
				line += " · 未填客户名"
			}
			if g := strings.TrimSpace(od.Goods); g != "" {
				line += " · " + g
			}
			if d := strings.TrimSpace(od.BusinessDate); d != "" {
				line += " · 业务日期 " + d
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
				ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				if rawSubject != "" {
					cb := ui.ButtonBase(c.Key(s.key("board-copy-order-" + in.ID))).Shrink(0).Label("复制单号")
					cb.Children(func() { ui.Text(c, "复制单号").FontSize(textXs).TextColor(p.Primary) })
					if cb.Clicked() {
						c.WriteClipboard(rawSubject)
						a.cosMutateState(s, func() { s.note = "已复制单号 " + rawSubject })
					}
				}
			})
		}
		// 2) R5：去哪补、谁来做（平台无源端补名接口）。
		if isR5 {
			ui.Column(c).FillWidth().Padding(8).Radius(radiusXs).Background(p.Muted.Alpha(0.35)).
				Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "先在承诺 OS 登记：在下方填写核对后的客户名（仅留记录，不会改动订单）").
					FontSize(textXs).TextColor(p.Foreground).Wrap()
				ui.Text(c, "补全客户名：由数据运维（IT）在 WayLink 补齐；WayLink 支持写入后，再通过审批同步").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				ui.Text(c, "补齐后系统会自动核对并结束；这里登记不会改客户名，也不能直接结束（能否结束只以 WayLink 的核对结果为准）").
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			})
			a.cosboardCustomerFixBox(c, s, p, in)
		}
		// 3) 当前步骤（R5 源步骤文案「补客户名」容易误读成本页可补，改成准确说法）。
		stepNow := cosboardStepText(in)
		if stepNow != "" {
			ui.Text(c, "当前步骤："+stepNow).FontSize(textXs).
				TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
		// 4) 非 R5：步骤/断点/关闭条件/Agent/最近动态照旧。
		if !isR5 {
			if len(in.Steps) > 0 {
				for _, st := range in.Steps {
					mark := "·"
					if st.Key == in.CurrentStep {
						mark = "▶"
					}
					stepOwner := strings.TrimSpace(cosHumanWorkbenchText(st.Owner))
					if stepOwner == "" {
						stepOwner = "—"
					}
					line := fmt.Sprintf("%s %s（%s）", mark, cosPlainText(cosHumanWorkbenchText(st.Name)), stepOwner)
					if strings.TrimSpace(st.Hint) != "" {
						line += " — " + cosPlainText(cosHumanWorkbenchText(st.Hint))
					}
					ui.Text(c, line).FontSize(textXs).
						TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(3).Wrap()
				}
			}
		}
		if br := in.BreakInfo; br != nil {
			reason := orDash(cosHumanWorkbenchText(br.Reason))
			txt := "卡点：" + cosPlainText(reason)
			ui.Text(c, txt).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).MaxLines(3).Wrap()
		}
		if cr := strings.TrimSpace(cosHumanWorkbenchText(in.CloseReasonLabel)); cr != "" {
			ui.Text(c, "结束原因："+cosPlainText(cr)).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		} else if in.Status == "closed" || in.Status == "superseded" {
			// 没写关闭原因如实说，不编。
			ui.Text(c, "结束原因：—（未记录结束原因）").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
		}
		if !isR5 {
			if ag := strings.TrimSpace(cosHumanWorkbenchText(in.AgentStateLabel)); ag != "" {
				ui.Text(c, "智能助手："+cosPlainText(ag)).FontSize(textXs).
					TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
			}
		}
		if isR5 {
			// R5：步骤与催办记录折叠（避免三行步骤+多条催办铺满）；文案改成准确说法。
			var lines []string
			for _, st := range in.Steps {
				mark := "·"
				if st.Key == in.CurrentStep {
					mark = "▶"
				}
				name := cosPlainText(cosHumanWorkbenchText(st.Name))
				hint := cosPlainText(cosHumanWorkbenchText(st.Hint))
				if st.Key == "ops_fix_customer" {
					name = "运营核对客户归属（先在承诺 OS 登记）"
					hint = "核对客户归属并在承诺 OS 登记客户名；由数据运维（IT）在 WayLink 补齐（支持写入后通过审批同步）。"
				}
				line := fmt.Sprintf("%s %s（%s）", mark, name, orDash(cosPlainText(cosHumanWorkbenchText(st.Owner))))
				if strings.TrimSpace(hint) != "" {
					line += " — " + hint
				}
				lines = append(lines, line)
			}
			if n := len(in.History); n > 0 {
				lines = append(lines, "最近进展：")
				from := 0
				if n > 5 {
					from = n - 5
				}
				for _, h := range in.History[from:] {
					lines = append(lines, fmt.Sprintf("%s %s", cosalertsTime(h.At), orDash(cosPlainText(cosHumanWorkbenchText(h.Note)))))
				}
			}
			if len(lines) > 0 {
				cosOMFold(c, p, "board-r5-flow-"+in.ID, "查看处理步骤与沟通记录", "收起处理步骤与沟通记录", strings.Join(lines, "\n"))
			}
		} else if n := len(in.History); n > 0 {
			// 最近动态 3 条（history 尾=最新）。
			from := 0
			if n > 3 {
				from = n - 3
			}
			for _, h := range in.History[from:] {
				ui.Text(c, fmt.Sprintf("%s %s", cosalertsTime(h.At), orDash(cosPlainText(cosHumanWorkbenchText(h.Note))))).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(2).Wrap()
			}
		}
		// 可推进步（当前步骤 kind=manual）：人点 + 备注 + 两步确认 → POST advance
		// （与 Web 控制台「待办任务」页同一个端点；关单仍由 runner 回读决定）。
		if in.CanAdvance && in.Status == "in_progress" {
			a.cosboardAdvanceBox(c, s, p, in)
		}
		// 一键催办（R5 找数据运维补源端客户名；其余沿用 @仓管）：草稿 → 人点发送 → #订单·履约。
		if in.Status == "in_progress" {
			a.cosboardMentionBox(c, s, p, in)
		}
	})
}

// cosBoardMentionDraft @催办草稿（纯函数，测试靶）：按流程选对口账号 + 统一源单号 +
// 当前步骤。R5 找数据运维补源端客户名，其余沿用 @盛包仓管 催办。
func cosBoardMentionDraft(in cosBoardInstance) string {
	return cosBoardMentionDraftTo(in, cosBoardMentionTarget(in))
}

// cosBoardMentionDraftTo 按已确定的 @ 对象生成催办草稿（调用方已排除自己）。
func cosBoardMentionDraftTo(in cosBoardInstance, target string) string {
	name := strings.TrimSpace(in.WorkflowName)
	if name == "" {
		name = strings.TrimSpace(in.RuleID)
	}
	s := "@" + target + " 请跟进：" + name + " · 单号 " + cosBoardSubject(in)
	if isBoardR5(in) {
		if cf := in.CustomerFix; cf != nil && strings.TrimSpace(cf.CustomerName) != "" {
			return cosPlainText(s + "（客户名：" + cf.CustomerName + "；已在承诺 OS 登记，请在 WayLink 补全） —— 承诺 OS 流程看板")
		}
		return cosPlainText(s + "（请在 WayLink 补齐客户名；目前先在承诺 OS 登记，待 WayLink 支持写入后由审批同步） —— 承诺 OS 流程看板")
	}
	if step := strings.TrimSpace(in.CurrentStepName); step != "" {
		s += "（当前步骤：" + cosPlainText(step) + "）"
	}
	return cosPlainText(s + " —— 承诺 OS 流程看板")
}

// cosBoardPostMessage 发一条频道消息（人点发送；POST /slack/channels/{slug}/messages，
// 服务端按 @display_name 识别 mention）。既有端点，不新造写口。
func (c *cosClient) cosBoardPostMessage(slug, text string) error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	body, _ := json.Marshal(map[string]any{"text": text})
	path := "/v1/tenants/" + tenant + "/slack/channels/" + url.PathEscape(slug) + "/messages"
	resp, err := c.do("POST", path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return cosIntentErr(resp.StatusCode, raw)
	}
	return nil
}

// cosboardMentionBox 「@盛包仓管 催办」小表单（in_progress 才画）：点一下展开草稿
// （可改）→ 「发送」人点 → 发到 #订单·履约；成功 toast，失败 RFC7807 原样显示。
func (a *App) cosboardMentionBox(c *ui.Context, s *cosPanel, p *theme.Palette, in cosBoardInstance) {
	// 角色闸：viewer 只读——催办不画。
	if s.client != nil && !s.client.cosCanOperate() {
		return
	}
	st := cosboardGetState()
	mt := st.mentionFor(in.ID)
	target := cosBoardMentionTargetFor(in, cosAlertMentionSelfName(s))
	if target == "" {
		return // 责任岗位是自己/无人可催：不画催办（原来会 @错人，如运营的任务 @仓管）
	}
	action := "催办"
	if isBoardR5(in) {
		action = "提醒补客户名"
	}
	if !mt.open {
		b := ui.ButtonBase(c.Key(s.key("board-mention-" + in.ID))).Shrink(0).Label("@催办")
		b.Children(func() {
			ui.Text(c, "@"+target+" "+action+"（发到 #订单·履约）").FontSize(textXs).TextColor(p.Primary)
		})
		if b.Clicked() {
			mt.open, mt.err = true, ""
			if !mt.inited {
				mt.text, mt.inited = cosBoardMentionDraftTo(in, target), true
			}
		}
		return
	}
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.TextInput(c.Key(s.key("board-mention-text-"+in.ID)), &mt.text).Grow(1).MinWidth(0).
				Placeholder("要发到 #订单·履约 的消息")
			if mt.busy {
				ui.Text(c, "发送中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else {
				gb := ui.PrimaryButton(c, "发送").Key(s.key("board-mention-send-" + in.ID))
				gb.Shrink(0)
				if gb.Clicked() {
					a.cosboardMentionSend(s, mt, target)
				}
			}
			cb := ui.ButtonBase(c.Key(s.key("board-mention-cancel-" + in.ID))).Shrink(0).Label("取消")
			cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
			if cb.Clicked() {
				mt.open = false
			}
		})
		ui.Text(c, "发到 #订单·履约 · 提及："+target+" · 发布人=你（人点才发）").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
		if mt.err != "" {
			cosHumanErrorBlock(c, p, "board-mention-err-"+in.ID, mt.err)
		}
	})
}

// cosboardMentionSend 发送 @催办 草稿（人点）。
func (a *App) cosboardMentionSend(s *cosPanel, mt *cosboardMention, target string) {
	if mt.busy {
		return
	}
	text := strings.TrimSpace(mt.text)
	if text == "" {
		mt.err = "消息不能为空"
		return
	}
	mt.busy, mt.err = true, ""
	client := s.client
	go func() {
		err := client.cosBoardPostMessage(cosBoardChannelSlug, text)
		a.cosMutateState(s, func() {
			mt.busy = false
			if err != nil {
				mt.err = err.Error()
				return
			}
			mt.open, mt.inited, mt.text = false, false, ""
			s.note = "已发到 #订单·履约（@" + target + " 催办）"
		})
	}()
}

// cosboardOpenRule 「去处理」：带规则过滤进流程看板（创始人 2026-12-28「点击处理的
// 位置不对」——流程实例的推进/回读才在这；清 filter 后是全量看板）。
func (a *App) cosboardOpenRule(s *cosPanel, rule string) {
	st := cosboardGetState()
	st.rule = strings.TrimSpace(rule)
	st.data = nil
	st.openID = ""
	st.status = ""
	// 既有口径：进入「全部任务」默认页签（任务中心），规则过滤由 cosIAOnSectionEnter
	// 经 cosTasksAdoptBoardRule 带入（TestCosTasksDeepLinkOpenRuleAdoptsFilter 守卫）。
	a.cosEnterSection(s, cosSecBoard)
}

// cosboardClearRule 清除规则过滤（回全量看板）。
func (a *App) cosboardClearRule(s *cosPanel) {
	st := cosboardGetState()
	if st.rule == "" {
		return
	}
	st.rule = ""
	st.data = nil
	st.openID = ""
	st.status = ""
	st.fetching = false
	a.cosboardFetch(s)
}

// cosboardNextStepName 当前步骤的下一步名称（纯函数，测试靶）：
// steps 里当前步的下一项；没有则回 ""（视图不编）。
func cosboardNextStepName(steps []cosBoardStep, currentKey string) string {
	for i := range steps {
		if steps[i].Key == currentKey && i+1 < len(steps) {
			return steps[i+1].Name
		}
	}
	return ""
}

// cosboardAdvanceAction 推进 action（照控制台：R4 的待核实物流 can_confirm_ops →
// confirm_ops；其他模板 → advance；服务端两者都收，区别只记进 history）。
func cosboardAdvanceAction(in cosBoardInstance) string {
	if in.CanConfirmOps {
		return "confirm_ops"
	}
	return "advance"
}

// cosboardAdvanceBox 可推进步的小表单：备注输入（可空）+「<advance_label>」按钮
// → 两步确认（显示将进入的下一步「等待源端回读」）→ 确认后 POST；成功后整板重拉。
// cosboardCustomerFixBox R5 客户归属补名（先能写）：填核对后的客户名 → 保存到 COS 工作流实例。
// 只读角色只提示等待；保存不改源端/不改订单客户名/不关单（闭单只看源端回读）。
func (a *App) cosboardCustomerFixBox(c *ui.Context, s *cosPanel, p *theme.Palette, in cosBoardInstance) {
	if in.Status != "in_progress" {
		return
	}
	st := cosboardGetState()
	f := st.custFor(in.ID)
	ui.Column(c).FillWidth().Padding(8).Radius(radiusXs).Background(p.Muted.Alpha(0.2)).
		Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, "补全客户归属（先在承诺 OS 登记）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
		if cf := in.CustomerFix; cf != nil && strings.TrimSpace(cf.CustomerName) != "" {
			line := "已记录客户名：" + cf.CustomerName
			if by := strings.TrimSpace(cf.SubmittedBy); by != "" {
				line += " · 提交人 " + by
			}
			if ts := strings.TrimSpace(cf.SubmittedAt); ts != "" {
				line += " · " + cosalertsTime(ts)
			}
			if lbl := strings.TrimSpace(cf.StatusLabel); lbl != "" {
				line += " · " + cosPlainText(lbl)
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, "尚未写入 WayLink；能否结束只以 WayLink 的核对结果为准（支持写入后，再由审批同步）。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
		if s != nil && s.client != nil && s.client.cosCanOperate() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("board-cust-name-"+in.ID)), &f.name).Grow(1).MinWidth(0).
					Placeholder("核对后的客户名（≤80 字）")
				ui.TextInput(c.Key(s.key("board-cust-note-"+in.ID)), &f.note).Grow(1).MinWidth(0).
					Placeholder("备注：依据/谁核对（可留空）")
				lbl := "保存客户名（先登记）"
				if f.busy {
					lbl = "保存中…"
				}
				gb := ui.PrimaryButton(c, lbl).Key(s.key("board-cust-save-" + in.ID)).Shrink(0)
				if gb.Clicked() {
					a.cosboardCustomerSubmit(s, in, f)
				}
			})
			if f.err != "" {
				cosHumanErrorBlock(c, p, "board-cust-err-"+in.ID, f.err)
			}
		} else {
			ui.Text(c, "当前账号仅可查看：请负责人或运营登记客户名。").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		}
	})
}

// cosboardCustomerSubmit 保存客户名（先记 COS）→ 成功重拉看板；失败如实显示错误。
func (a *App) cosboardCustomerSubmit(s *cosPanel, in cosBoardInstance, f *cosboardCustForm) {
	if f == nil || f.busy || s == nil || s.client == nil {
		return
	}
	name := strings.TrimSpace(f.name)
	if name == "" {
		f.err = "请填写核对后的客户名"
		return
	}
	f.busy, f.err = true, ""
	note := strings.TrimSpace(f.note)
	client, id := s.client, in.ID
	go func() {
		_, err := client.cosBoardSaveCustomer(id, name, note)
		a.cosMutateState(s, func() {
			f.busy = false
			if err != nil {
				f.err = err.Error()
				return
			}
			f.name, f.note = "", ""
			s.note = "已登记客户名：" + name + "（仅记录在承诺 OS，尚未写入 WayLink；等待平台核对）"
			a.cosboardFetch(s)
		})
	}()
}

func (a *App) cosboardAdvanceBox(c *ui.Context, s *cosPanel, p *theme.Palette, in cosBoardInstance) {
	// 角色闸：viewer 只读——写钮不画（ops/owner 可推进）。
	if s.client != nil && !s.client.cosCanOperate() {
		return
	}
	st := cosboardGetState()
	adv := st.advFor(in.ID)
	lbl := strings.TrimSpace(cosPlainText(cosHumanWorkbenchText(in.AdvanceLabel)))
	if lbl == "" {
		lbl = "标记本步已完成"
	}
	if isBoardR5(in) && in.CurrentStep == "ops_fix_customer" {
		// R5 平台不能补名：按钮只表示「已核对并通知 IT」，不是已把客户名补齐。
		lbl = "已核对并通知 IT，等待平台核对"
	}
	nextName := cosPlainText(cosHumanWorkbenchText(cosboardNextStepName(in.Steps, in.CurrentStep)))
	if adv.busy {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Spinner(c).FontSize(textXs)
			ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground)
		})
		return
	}
	if !adv.confirm {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ph := "备注（可留空）"
			if isBoardR5(in) {
				ph = "备注：已通知谁/核对结果（可留空）"
			}
			ui.TextInput(c.Key(s.key("board-adv-note-"+in.ID)), &adv.note).Grow(1).MinWidth(0).
				Placeholder(ph)
			gb := ui.PrimaryButton(c, lbl).Key(s.key("board-adv-go-" + in.ID))
			gb.Shrink(0)
			if gb.Clicked() {
				adv.confirm, adv.err = true, ""
			}
		})
		if adv.err != "" {
			cosHumanErrorBlock(c, p, "board-adv-err-"+in.ID, adv.err)
		}
		return
	}
	// 第二步确认：说清后果（推进后进入下一步，由 runner 回读自动关单）。
	line := "确认「" + lbl + "」？"
	if nextName != "" {
		line += "处理后将进入「" + nextName + "」；系统会核对平台数据，符合条件时自动结束。"
	} else {
		line += "处理后将等待平台核对。"
	}
	ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ob := ui.PrimaryButton(c, "确认处理").Key(s.key("board-adv-ok-" + in.ID))
		ob.Shrink(0)
		if ob.Clicked() {
			a.cosboardAdvanceSubmit(s, in, adv, lbl)
		}
		cb := ui.ButtonBase(c.Key(s.key("board-adv-cancel-" + in.ID))).Shrink(0).Label("取消")
		cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
		if cb.Clicked() {
			adv.confirm = false
		}
		if strings.TrimSpace(adv.note) != "" {
			ui.Text(c, "备注："+strings.TrimSpace(adv.note)).FontSize(textXs).
				TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		}
	})
	if adv.err != "" {
		cosHumanErrorBlock(c, p, "board-adv-err-"+in.ID, adv.err)
	}
}

// cosboardAdvanceSubmit 确认后发 POST advance；成功清表单 + 整板重拉 + toast；
// 失败把服务端 RFC7807 detail 原样显示在表单下（不静默）。
func (a *App) cosboardAdvanceSubmit(s *cosPanel, in cosBoardInstance, adv *cosboardAdv, lbl string) {
	if adv.busy {
		return
	}
	adv.busy, adv.err = true, ""
	note := strings.TrimSpace(adv.note)
	action := cosboardAdvanceAction(in)
	client, id := s.client, in.ID
	go func() {
		res, err := client.cosBoardAdvance(id, action, note)
		a.cosMutateState(s, func() {
			adv.busy = false
			if err != nil {
				adv.err = err.Error()
				adv.confirm = false
				return
			}
			next := ""
			if res != nil && res.Instance != nil {
				next = cosPlainText(cosHumanWorkbenchText(res.Instance.CurrentStepName))
			}
			delete(cosboardGetState().adv, id)
			if next != "" {
				s.note = "已记录（" + lbl + "）→ " + next
			} else {
				s.note = "已记录（" + lbl + "）→ 等待平台核对"
			}
			a.cosboardFetch(s)
		})
	}()
}

// cosboardSortedStatuses 供测试/调试：已加载实例里出现过的状态（排序，稳定）。
func cosboardSortedStatuses(insts []cosBoardInstance) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, in := range insts {
		if !seen[in.Status] {
			seen[in.Status] = true
			out = append(out, in.Status)
		}
	}
	sort.Strings(out)
	return out
}

// cosboardBulkAdvanceBar 「已加载可推进 N 条 → 一键推进」（② 一键操作）：
// 单列表后仍只对已加载里 in_progress 且 can_advance 的实例；人点 → 确认（说明逐条
// 推进、有失败逐条报）→ 逐条调 cosBoardAdvance（默认备注，等价逐行点推进），完成后
// 整板重拉 + toast 汇总。col 参数仅作批量状态的键（单列表固定传 loaded）。
func (a *App) cosboardBulkAdvanceBar(c *ui.Context, s *cosPanel, p *theme.Palette, col cosBoardCol, insts []cosBoardInstance) {
	if s.client == nil || !s.client.cosCanOperate() {
		return
	}
	ids := cosboardAdvanceable(insts)
	if len(ids) == 0 {
		return
	}
	st := cosboardGetState()
	if st.bulkConfirm == nil {
		st.bulkConfirm = map[string]bool{}
	}
	if st.bulkBusy[col.Key] {
		ui.Text(c, "一键推进中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 2)
		return
	}
	if !st.bulkConfirm[col.Key] {
		lbl := "一键推进已加载 " + itoa(len(ids)) + " 条"
		b := ui.ButtonBase(c.Key(s.key("board-bulk-" + col.Key))).Shrink(0).Label(lbl)
		b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary) })
		if b.Clicked() {
			st.bulkConfirm[col.Key] = true
		}
		return
	}
	ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(6).Margin(2, 0, 4, 2).Children(func() {
		ui.Text(c, "确认逐条推进 "+itoa(len(ids))+" 条？（每单按默认为已核实/已确认；有失败逐条报）").
			FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
		okb := ui.PrimaryButton(c, "确认推进").Key(s.key("board-bulk-ok-" + col.Key))
		okb.Shrink(0)
		if okb.Clicked() {
			a.cosboardBulkAdvance(s, col.Key, ids)
		}
		cb := ui.ButtonBase(c.Key(s.key("board-bulk-cancel-" + col.Key))).Shrink(0).Label("取消")
		cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
		if cb.Clicked() {
			delete(st.bulkConfirm, col.Key)
		}
	})
}

// cosboardBulkAdvance 逐条推进（顺序执行，记录成功/失败；完成后整板重拉 + toast）。
func (a *App) cosboardBulkAdvance(s *cosPanel, colKey string, ids []cosBoardInstance) {
	st := cosboardGetState()
	if st.bulkBusy == nil {
		st.bulkBusy = map[string]bool{}
	}
	st.bulkBusy[colKey] = true
	delete(st.bulkConfirm, colKey)
	client := s.client
	todo := append([]cosBoardInstance(nil), ids...)
	go func() {
		okN, failN := 0, 0
		var firstErr string
		for _, in := range todo {
			_, err := client.cosBoardAdvance(in.ID, cosboardAdvanceAction(in), "")
			if err != nil {
				failN++
				if firstErr == "" {
					firstErr = in.ObjectID + "：" + cosHumanErrorText(err.Error())
				}
				continue
			}
			okN++
		}
		a.cosMutateState(s, func() {
			st.bulkBusy[colKey] = false
			if failN > 0 {
				s.note = "一键推进：成功 " + itoa(okN) + " / 失败 " + itoa(failN) + "（" + firstErr + "）"
			} else {
				s.note = "一键推进完成：" + itoa(okN) + " 条已推进"
			}
			a.cosboardFetch(s)
		})
	}()
}
