package app

// 工作账本（Work Ledger，2026-12-29 P1 全局入口）：
//   GET  /work-ledger/summary
//   GET  /work-ledger/items?view=&status=&q=&limit=&offset=
//   GET  /work-ledger/items/{id}
//   POST /work-ledger/items（owner/ops）
//   POST /work-ledger/items/{id}/results|acceptances|deliveries|wait-conditions|handoff|waive-obligations|close
// 写门槛由服务端兜底：结果/验收/投递/等待/交接/关单 require_card_writer；
// 豁免未履行责任（waive-obligations）与契约修订 require_owner，UI 仅 owner 显示豁免。

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const cosSecWorkLedger = "work-ledger"

type cosWLItem struct {
	ID                      string         `json:"id"`
	Title                   string         `json:"title"`
	DisplayTitle            string         `json:"display_title"`
	Status                  string         `json:"status"`
	ServiceKey              string         `json:"service_key"`
	PluginID                string         `json:"plugin_id"`
	SourceType              string         `json:"source_type"`
	SourceID                string         `json:"source_id"`
	ObjectType              string         `json:"object_type"`
	ObjectID                string         `json:"object_id"`
	ParentID                string         `json:"parent_id"`
	Relation                string         `json:"relation"`
	Kind                    string         `json:"kind"`
	RuleID                  string         `json:"rule_id"`
	RuleTitle               string         `json:"rule_title"`
	RuleShort               string         `json:"rule_short"`
	WorkflowID              string         `json:"workflow_id"`
	StageName               string         `json:"stage_name"`
	NextStageName           string         `json:"next_stage_name"`
	OwnerRole               string         `json:"owner_role"`
	OwnerUserID             string         `json:"owner_user_id"`
	OwnerAccount            map[string]any `json:"owner_account"`
	ResponsibleAgentID      string         `json:"responsible_agent_id"`
	ProgressSummary         string         `json:"progress_summary"`
	CurrentStage            string         `json:"current_stage"`
	StagesTotal             int            `json:"stages_total"`
	StagesDone              int            `json:"stages_done"`
	BlockerCode             string         `json:"blocker_code"`
	BlockerReason           string         `json:"blocker_reason"`
	WaitingSince            string         `json:"waiting_since"`
	DueAt                   string         `json:"due_at"`
	RemainingObligations    []any          `json:"remaining_obligations"`
	ObligationsWaivedBy     string         `json:"obligations_waived_by"`
	ObligationsWaivedReason string         `json:"obligations_waived_reason"`
	NeedsManual             bool           `json:"needs_manual"`
	CreatedAt               string         `json:"created_at"`
	UpdatedAt               string         `json:"updated_at"`
}

func (it cosWLItem) title() string {
	if s := strings.TrimSpace(it.DisplayTitle); s != "" {
		return s
	}
	if s := strings.TrimSpace(it.Title); s != "" {
		return s
	}
	return it.ID
}

func (it cosWLItem) ownerLabel() string {
	if s := strings.TrimSpace(it.OwnerRole); s != "" {
		return cosHumanRole(s)
	}
	if s := strings.TrimSpace(it.OwnerUserID); s != "" {
		return s
	}
	if len(it.OwnerAccount) > 0 {
		if s := strings.TrimSpace(fmt.Sprint(it.OwnerAccount["display_name"])); s != "" && s != "<nil>" {
			return s
		}
		if s := strings.TrimSpace(fmt.Sprint(it.OwnerAccount["email"])); s != "" && s != "<nil>" {
			return s
		}
	}
	return "未指定"
}

type cosWLListResp struct {
	Items  []cosWLItem `json:"items"`
	View   string      `json:"view"`
	Limit  int         `json:"limit"`
	Offset int         `json:"offset"`
	Count  int         `json:"count"`
	Total  int         `json:"total"`
}

type cosWLSummary struct {
	GeneratedAt string `json:"generated_at"`
	Counts      struct {
		Active             int `json:"active"`
		Mine               int `json:"mine"`
		Delegated          int `json:"delegated"`
		Waiting            int `json:"waiting"`
		Blocked            int `json:"blocked"`
		Overdue            int `json:"overdue"`
		PendingObligations int `json:"pending_obligations"`
	} `json:"counts"`
	ByRule      []map[string]any `json:"by_rule"`
	ByOwner     []map[string]any `json:"by_owner"`
	HandoffText string           `json:"handoff_text"`
}

type cosWLResult struct {
	ID           string `json:"id"`
	Summary      string `json:"summary"`
	Status       string `json:"status"`
	ExecutorKind string `json:"executor_kind"`
	ExecutorID   string `json:"executor_id"`
	CreatedAt    string `json:"created_at"`
}

type cosWLAcceptance struct {
	ID        string `json:"id"`
	ResultID  string `json:"result_id"`
	Verdict   string `json:"verdict"`
	Notes     string `json:"notes"`
	DecidedAt string `json:"decided_at"`
}

type cosWLDelivery struct {
	ID           string `json:"id"`
	AcceptanceID string `json:"acceptance_id"`
	Channel      string `json:"channel"`
	ChannelRef   string `json:"channel_ref"`
	Status       string `json:"status"`
	DeliveredAt  string `json:"delivered_at"`
}

type cosWLWait struct {
	ID           string         `json:"id"`
	Kind         string         `json:"kind"`
	ObjectType   string         `json:"object_type"`
	ObjectID     string         `json:"object_id"`
	Condition    map[string]any `json:"condition"`
	Status       string         `json:"status"`
	RegisteredAt string         `json:"registered_at"`
	ExpiresAt    string         `json:"expires_at"`
}

type cosWLCloseGate struct {
	OK       bool  `json:"ok"`
	Blockers []any `json:"blockers"`
}

type cosWLDetail struct {
	cosWLItem
	SevenFields    map[string]any    `json:"seven_fields"`
	Contract       map[string]any    `json:"contract"`
	Results        []cosWLResult     `json:"results"`
	Acceptances    []cosWLAcceptance `json:"acceptances"`
	Deliveries     []cosWLDelivery   `json:"deliveries"`
	WaitConditions []cosWLWait       `json:"wait_conditions"`
	CloseGate      cosWLCloseGate    `json:"close_gate"`
}

// ---- 客户端 ----

func (c *cosClient) cosWLListFor(tenant, view, status, q string) (*cosWLListResp, error) {
	return c.cosWLListFilteredFor(tenant, view, status, q, "", "", "", "", "", "", "", 0)
}

// cosWLListFilteredFor 工作账本列表（后端真值：view/status/q/date_field/date_from/date_to/
// owner/rule_id/category/order_status/limit/offset 全存在，见 local-8010 work_ledger.py 签名）。
func (c *cosClient) cosWLListFilteredFor(tenant, view, status, q, dateField, dateFrom, dateTo, owner, ruleID, category, orderStatus string, offset int) (*cosWLListResp, error) {
	qm := url.Values{}
	if strings.TrimSpace(view) != "" {
		qm.Set("view", strings.TrimSpace(view))
	}
	if strings.TrimSpace(status) != "" {
		qm.Set("status", strings.TrimSpace(status))
	}
	if strings.TrimSpace(q) != "" {
		qm.Set("q", strings.TrimSpace(q))
	}
	if strings.TrimSpace(dateField) != "" {
		qm.Set("date_field", strings.TrimSpace(dateField))
	}
	if strings.TrimSpace(dateFrom) != "" {
		qm.Set("date_from", strings.TrimSpace(dateFrom))
	}
	if strings.TrimSpace(dateTo) != "" {
		qm.Set("date_to", strings.TrimSpace(dateTo))
	}
	if strings.TrimSpace(owner) != "" {
		qm.Set("owner", strings.TrimSpace(owner))
	}
	if strings.TrimSpace(ruleID) != "" {
		qm.Set("rule_id", strings.TrimSpace(ruleID))
	}
	if strings.TrimSpace(category) != "" {
		qm.Set("category", strings.TrimSpace(category))
	}
	if strings.TrimSpace(orderStatus) != "" {
		qm.Set("order_status", strings.TrimSpace(orderStatus))
	}
	if offset > 0 {
		qm.Set("offset", strconv.Itoa(offset))
	}
	qm.Set("limit", "100")
	b, err := c.cosTenantGetBytesFor(tenant, "/work-ledger/items?"+qm.Encode())
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosWLListResp](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosWLSummaryFor(tenant string) (*cosWLSummary, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/work-ledger/summary")
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosWLSummary](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosWLDetailFor(tenant, itemID string) (*cosWLDetail, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/work-ledger/items/"+url.PathEscape(itemID))
	if err != nil {
		return nil, err
	}
	r, err := cosDecodeSource[cosWLDetail](b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *cosClient) cosWLPostFor(tenant, path string, body map[string]any) (map[string]any, error) {
	var out map[string]any
	if err := c.cosPluginPostJSONFor(tenant, "/work-ledger"+path, body, &out, 60*time.Second); err != nil {
		return nil, err
	}
	return out, nil
}

// ---- 纯函数 ----

// ---- 筛选标签（纯函数；后端 date_field/category/order_status 真值映射） ----

var cosWLDateFieldOptions = [][2]string{
	{"updated_at", "按更新时间"},
	{"created_at", "按创建时间"},
	{"business_date", "按业务日"},
	{"planned_ship_date", "按计划发货日"},
}

func cosWLDateFieldLabel(v string) string {
	for _, o := range cosWLDateFieldOptions {
		if o[0] == v {
			return o[1]
		}
	}
	return "按更新时间"
}

func cosWLCategoryLabel(v string) string {
	switch v {
	case "manual":
		return "分类：人工"
	case "auto":
		return "分类：自动"
	}
	return "分类：全部"
}

// cosWLOrderStatusOptions 订单状态选项（与订单进度页 FS_ZH 真值同源；单值）。
func cosWLOrderStatusOptions() [][2]string {
	return [][2]string{
		{"PENDING", "待处理"}, {"PENDING_PICK", "待拣货"}, {"PICKING", "拣货中"}, {"PICKED", "已拣货"},
		{"SHIPPED", "已发货"}, {"DELIVERING", "配送中"}, {"DELIVERED", "已送达"}, {"PART_SIGNED", "部分签收"},
		{"SIGNED", "已签收"}, {"CANCELLED", "已取消"}, {"TRANSFERRED", "已转后续履约"},
		{"REASSIGNED", "已转派"}, {"CLOSED_MIXED", "混合闭环"},
	}
}

func cosWLOrderStatusLabel(v string) string {
	if v == "" {
		return "订单状态：全部"
	}
	for _, o := range cosWLOrderStatusOptions() {
		if o[0] == v {
			return "订单状态：" + o[1]
		}
	}
	if cosHumanHasHan(v) {
		return "订单状态：" + v
	}
	return "订单状态：其他"
}

func cosWLStatusLabel(st string) string {
	switch strings.TrimSpace(st) {
	case "open", "pending", "todo", "ready":
		return "待处理"
	case "in_progress", "running", "active":
		return "进行中"
	case "waiting":
		return "等待中"
	case "blocked":
		return "待解决"
	case "submitted":
		return "已提交"
	case "delivered":
		return "已交付"
	case "accepted":
		return "已确认"
	case "done", "completed", "closed":
		return "已完成"
	case "cancelled", "canceled":
		return "已取消"
	case "rejected":
		return "已驳回"
	case "rework":
		return "返工中"
	}
	s := strings.TrimSpace(st)
	if s == "" {
		return "待处理"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanStatus(s); t != "" && t != "未知状态" {
		return t
	}
	return "其他状态"
}

func cosWLVerdictLabel(v string) string {
	switch strings.TrimSpace(v) {
	case "accepted":
		return "通过"
	case "rejected":
		return "驳回"
	}
	s := strings.TrimSpace(v)
	if s == "" {
		return "待确认"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "待确认"
}

func cosWLWaitStatusLabel(st string) string {
	switch strings.TrimSpace(st) {
	case "waiting":
		return "等待中"
	case "active":
		return "生效中"
	case "cancelled", "canceled":
		return "已取消"
	case "satisfied", "met":
		return "已满足"
	case "triggered":
		return "已触发"
	case "expired":
		return "已过期"
	}
	s := strings.TrimSpace(st)
	if s == "" {
		return "等待中"
	}
	if t := cosHumanTerm(s); t != "" {
		return t
	}
	if cosHumanHasHan(s) {
		return s
	}
	return "其他状态"
}

// cosWLGateBlockerLines 关单闸阻塞 → 每项一行中文（code 映射优先，其次清理 detail 英文术语）。
func cosWLGateBlockerLines(g cosWLCloseGate) []string {
	out := make([]string, 0, len(g.Blockers))
	for _, b := range g.Blockers {
		if line := cosWLBlockerLine(b); line != "" {
			out = append(out, cosPlainText(line))
		}
	}
	return out
}

func cosWLBlockerLine(b any) string {
	switch x := b.(type) {
	case map[string]any:
		return cosWLBlockerMapLine(x)
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return ""
		}
		if strings.HasPrefix(s, "{") {
			var m map[string]any
			if json.Unmarshal([]byte(s), &m) == nil {
				return cosWLBlockerMapLine(m)
			}
		}
		if c := cosHumanKnownCode(s); c != "" {
			return c
		}
		if d := cosHumanCleanDetail(s); d != "" {
			return d
		}
		if cosHumanHasHan(s) {
			return s
		}
		return "还有条件未满足，请先处理后重试"
	default:
		if cosHumanBlank(x) {
			return ""
		}
		return "还有条件未满足，请先处理后重试"
	}
}

func cosWLBlockerMapLine(m map[string]any) string {
	code := cosWLAnyStr(m["code"])
	detail := cosWLAnyStr(m["detail"])
	if c := cosHumanKnownCode(code); c != "" {
		if code == "open_wait_conditions" {
			if n := cosWLWaitCount(detail); n > 0 {
				return fmt.Sprintf("还有 %d 个等待条件未满足", n)
			}
		}
		return c
	}
	if d := cosHumanCleanDetail(detail); d != "" {
		return d
	}
	if code != "" {
		return cosHumanCode(code)
	}
	return "还有条件未满足，请先处理后重试"
}

func cosWLWaitCount(detail string) int {
	re := regexp.MustCompile("(\\d+)\\s*个等待条件")
	if m := re.FindStringSubmatch(detail); len(m) > 1 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	return 0
}

func cosWLAnyStr(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case fmt.Stringer:
		return strings.TrimSpace(x.String())
	}
	return ""
}

// cosWLBlockerReasonText 工作项阻塞原因：code 中文优先，其次清理后的中文原因。
func cosWLBlockerReasonText(code, reason string) string {
	if c := cosHumanKnownCode(code); c != "" {
		return c
	}
	if d := cosHumanCleanDetail(reason); d != "" {
		return d
	}
	if s := strings.TrimSpace(reason); s != "" && cosHumanHasHan(s) {
		return s
	}
	if s := strings.TrimSpace(code); s != "" {
		return cosHumanCode(s)
	}
	return "还有前置事项要处理"
}

// cosWLWaitLine 等待条件一行中文（不露 WWC- 编号与 order_item/object_state 原文）。
func cosWLWaitLine(w cosWLWait) string {
	parts := []string{"等待事项"}
	if obj := cosHumanObjectLabel(w.ObjectType, w.ObjectID); obj != "" {
		parts = append(parts, obj)
	}
	kind := cosHumanTerm(w.Kind)
	if kind == "" {
		if cosHumanHasHan(w.Kind) {
			kind = w.Kind
		} else if strings.TrimSpace(w.Kind) != "" {
			kind = "等待项"
		}
	}
	status := cosWLWaitStatusLabel(w.Status)
	if kind != "" {
		if status != "" {
			parts = append(parts, kind+"："+status)
		} else {
			parts = append(parts, kind)
		}
	} else if status != "" {
		parts = append(parts, "状态："+status)
	}
	if w.ExpiresAt != "" {
		parts = append(parts, "到期 "+cosalertsTime(w.ExpiresAt))
	}
	return cosPlainText(strings.Join(parts, " · "))
}

// cosWLContractLines 交付契约 → 结构化中文说明（不含原始 JSON 与英文 key）。
func cosWLContractLines(contract map[string]any) []string {
	if len(contract) == 0 {
		return []string{"交付要求：还没设置"}
	}
	out := make([]string, 0, 16)
	used := map[string]bool{}
	addSection := func(field, title string) {
		v, ok := contract[field]
		if !ok {
			return
		}
		used[field] = true
		list := cosWLAnyList(v)
		if len(list) == 0 {
			out = append(out, title+"：暂无")
			return
		}
		out = append(out, title+"：")
		for _, it := range list {
			if line := cosWLContractItemLine(it); line != "" {
				out = append(out, "· "+line)
			}
		}
	}
	addSection("c01_expected_artifacts", "需要提交的材料")
	addSection("c02_acceptance_criteria", "需要满足的条件")
	addSection("c03_delivery_targets", "交给谁")
	addSection("c04_delivery_channels", "在哪里交付")
	if v, ok := contract["policy"]; ok {
		used["policy"] = true
		s := cosWLAnyStr(v)
		if s == "" {
			out = append(out, "证据来源：未设置")
		} else if t := cosHumanTerm(s); t != "" {
			out = append(out, "证据来源："+t)
		} else if cosHumanHasHan(s) {
			out = append(out, "证据来源："+s)
		} else {
			out = append(out, "证据来源：其他方式")
		}
	}
	if v, ok := contract["approved_by"]; ok {
		used["approved_by"] = true
		if cosHumanBlank(v) {
			out = append(out, "确认人：尚未确认")
		} else {
			s := cosWLAnyStr(v)
			if s == "" {
				s = cosHumanValue(v)
			}
			out = append(out, "确认人："+s)
		}
	}
	if v, ok := contract["required"]; ok {
		used["required"] = true
		switch b := v.(type) {
		case bool:
			out = append(out, "是否必需："+cosHumanBool(b))
		case string:
			switch strings.ToLower(strings.TrimSpace(b)) {
			case "true", "1", "yes":
				out = append(out, "是否必需：是")
			case "false", "0", "no":
				out = append(out, "是否必需：否")
			}
		}
	}
	keys := make([]string, 0, len(contract))
	for k := range contract {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	others := make([]string, 0, len(keys))
	for _, k := range keys {
		if used[k] {
			continue
		}
		if line := cosWLContractOtherText(k, contract[k]); line != "" {
			others = append(others, line)
		}
	}
	if len(others) > 0 {
		out = append(out, "其他条款："+strings.Join(others, "；"))
	}
	if len(out) == 0 {
		return []string{"交付要求：还没设置"}
	}
	for i := range out {
		out[i] = cosPlainText(out[i])
	}
	return out
}

// cosWLContractOtherText 契约里未内建的附加条款：ISO 时间 → 友好时间、system 串 → 中文来源；
// 内部编号/英文枚举不裸露在主文案（原值在明细的技术详情 JSON 里）。
func cosWLContractOtherText(k string, v any) string {
	if cosHumanBlank(v) {
		return ""
	}
	label := cosHumanKeyLabel(k)
	if label == "" {
		label = cosHumanTerm(k)
	}
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return ""
		}
		if iso := cosHumanDateTime(s); iso != "" {
			if label == "" {
				label = "时间"
			}
			return label + "：" + iso
		}
		if src := cosHumanInternalSource(s); src != "" {
			if label != "" {
				return label + "：" + src
			}
			return src
		}
		if t := cosHumanTerm(s); t != "" {
			if label != "" {
				return label + "：" + t
			}
			return t
		}
		if lt := cosHumanLabelText(s); cosHumanHasHan(lt) {
			if label != "" {
				return label + "：" + lt
			}
			return lt
		}
		// 未知内部值/内部编号：主文案给中文概述，原值在技术详情 JSON。
		if label != "" {
			return label + "：详见技术详情"
		}
		return "其他信息（详见技术详情）"
	case bool:
		if label == "" {
			return cosHumanBool(x)
		}
		return label + "：" + cosHumanBool(x)
	default:
		val := cosHumanDataText(v)
		if val == "" || val == "暂无" {
			if label != "" {
				return label + "：详见技术详情"
			}
			return "其他信息（详见技术详情）"
		}
		if label != "" {
			return label + "：" + val
		}
		return val
	}
}

// cosHumanStageLabel 阶段/环节名称中夹带的英文枚举中文化（如「订单 SIGNED 回读」→「订单已签收回读」）。
func cosHumanStageLabel(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	if !cosHumanHasHan(t) {
		if term := cosHumanTerm(t); term != "" {
			return term
		}
		if cosHumanIDLike(t) {
			return t
		}
		return "处理环节"
	}
	return cosHumanLabelText(t)
}

func cosWLAnyList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case nil:
		return nil
	}
	if cosHumanBlank(v) {
		return nil
	}
	return nil
}

func cosWLContractItemLine(v any) string {
	switch x := v.(type) {
	case map[string]any:
		title := cosWLAnyStr(x["label"])
		if title == "" {
			title = cosWLAnyStr(x["title"])
		}
		if title == "" {
			title = cosWLAnyStr(x["name"])
		}
		if title == "" {
			if k := cosWLAnyStr(x["key"]); k != "" {
				if l := cosHumanKeyLabel(k); l != "" {
					title = l
				}
			}
		}
		if title == "" {
			title = "未命名条款"
		}
		title = cosHumanLabelText(title)
		if title == "" {
			title = "未命名条款"
		}
		line := title
		switch r := x["required"].(type) {
		case bool:
			if r {
				line += "（必需）"
			} else {
				line += "（可选）"
			}
		case string:
			switch strings.ToLower(strings.TrimSpace(r)) {
			case "true", "1", "yes":
				line += "（必需）"
			case "false", "0", "no":
				line += "（可选）"
			}
		}
		used := map[string]bool{"label": true, "title": true, "name": true, "required": true, "key": true}
		if kv := cosWLAnyStr(x["kind"]); kv != "" {
			used["kind"] = true
			kl := cosHumanTerm(kv)
			if kl == "" {
				if cosHumanHasHan(kv) {
					kl = kv
				} else {
					kl = "其他"
				}
			}
			line += " · 类型：" + kl
		}
		if params, ok := x["params"].(map[string]any); ok && len(params) > 0 {
			used["params"] = true
			if c := cosWLConditionText(params); c != "" {
				line += " · " + c
			}
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		extra := make([]string, 0, len(keys))
		for _, k := range keys {
			if used[k] {
				continue
			}
			if line := cosWLContractOtherText(k, x[k]); line != "" {
				extra = append(extra, line)
			}
		}
		if len(extra) > 0 {
			line += " · 其他说明：" + strings.Join(extra, "、")
		}
		return line
	case string:
		s := cosHumanLabelText(strings.TrimSpace(x))
		if s == "" {
			return "暂无"
		}
		return s
	default:
		return cosHumanValue(v)
	}
}

func cosWLConditionText(params map[string]any) string {
	ct := cosWLAnyStr(params["condition_type"])
	vals := cosWLHumanValues(params["values"])
	head := ""
	if ct != "" {
		if t := cosHumanTerm(ct); t != "" {
			head = t
		} else if cosHumanHasHan(ct) {
			head = ct
		} else {
			head = "条件"
		}
	}
	if head != "" {
		if len(vals) > 0 {
			return head + "：" + strings.Join(vals, "、")
		}
		return head
	}
	if len(vals) > 0 {
		return "取值：" + strings.Join(vals, "、")
	}
	return ""
}

func cosWLHumanValues(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s := cosHumanValue(e)
			if s != "" && s != "暂无" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if t := cosHumanTerm(e); t != "" {
				out = append(out, t)
			} else if strings.TrimSpace(e) != "" {
				out = append(out, e)
			}
		}
		return out
	}
	if s := cosHumanValue(v); s != "" && s != "暂无" {
		return []string{s}
	}
	return nil
}

// cosWLRemainingObligationsText 未履行责任 → 中文概述（不露 JSON）。
func cosWLRemainingObligationsText(list []any) string {
	lines := make([]string, 0, len(list))
	for _, it := range list {
		if line := cosWLAnyItemLine(it); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return cosPlainText(strings.Join(lines, "；"))
}

func cosWLAnyItemLine(v any) string {
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return ""
		}
		if c := cosHumanKnownCode(s); c != "" {
			return c
		}
		if d := cosHumanCleanDetail(s); d != "" {
			return d
		}
		if cosHumanHasHan(s) {
			return s
		}
		return "待处理事项"
	case map[string]any:
		for _, k := range []string{"label", "title", "name", "reason", "detail", "description", "message"} {
			if s := cosWLAnyStr(x[k]); s != "" {
				if d := cosHumanCleanDetail(s); d != "" {
					return d
				}
				return cosHumanLabelText(s)
			}
		}
		if c := cosWLAnyStr(x["code"]); c != "" {
			return cosHumanCode(c)
		}
		if done, ok := x["done"].(bool); ok {
			if done {
				return "已完成"
			}
			return "尚未完成"
		}
		return "待处理事项"
	default:
		if cosHumanBlank(v) {
			return ""
		}
		return "待处理事项"
	}
}

func cosWLCompact(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	s := string(raw)
	if len([]rune(s)) > 300 {
		s = string([]rune(s)[:300]) + "…"
	}
	return s
}

// cosWLFlowDisplayLabel 流程名展示：主文案只留业务名称，内部流程编号留在技术详情里。
func cosWLFlowDisplayLabel(workflowID string) string {
	s := cosHumanFlowLabel(workflowID)
	if i := strings.LastIndex(s, "（"); i > 0 && strings.HasSuffix(s, "）") {
		return strings.TrimSpace(s[:i])
	}
	return s
}

func cosWLGateText(g cosWLCloseGate) string {
	if g.OK {
		return "完成条件：可以结束"
	}
	lines := cosWLGateBlockerLines(g)
	if len(lines) == 0 {
		return "完成条件：还有要求没满足"
	}
	return "还不能结束：" + strings.Join(lines, "；")
}

// ---- 状态 ----

type cosWLState struct {
	tenant        string
	fetching      bool
	err           string
	view          string
	status        string
	q             string
	list          *cosWLListResp
	summary       *cosWLSummary
	listErr       string
	detailID      string
	detail        *cosWLDetail
	detailLoading bool
	detailErr     string
	busy          string
	confirm       string
	form          string // create | result | accept | deliver | wait | handoff | waive
	note          string
	actErr        string
	// 多维筛选（后端真参数；cosWLListFilteredFor 透传）
	dates        cosListFilterState // 日期范围（date_from/date_to）
	dateField    string             // 更新时间/创建时间/业务日/计划发货日
	ownerIn      string             // 负责人
	ruleID       string             // 规则编号
	category     string             // ""|manual|auto
	orderStatus  string             // 订单状态
	loadingMore  bool
	appendedMore bool
	fetchedSig   string // 已按此筛选签名拉过（变化→重拉）
	// create
	cTitle, cObjType, cObjID, cOwnerUser, cOwnerRole, cRuleID, cServiceKey string
	// contract revise（owner-only）
	ctReason, ctApprovedBy     string
	ctRequired                 bool
	ctC01, ctC02, ctC03, ctC04 string
	// action inputs
	resSummary      string
	accVerdict      string
	accResultID     string
	accNotes        string
	delChannel      string
	delChannelRef   string
	delAcceptanceID string
	waitKind        string
	waitObjType     string
	waitObjID       string
	waitIDToCancel  string
	hoOwnerUser     string
	hoOwnerRole     string
	hoAgentID       string
	hoReason        string
	waiveReason     string
}

var cosWLSt *cosWLState

func cosWLGetState() *cosWLState {
	if cosWLSt == nil {
		cosWLSt = &cosWLState{view: "all", status: "active", accVerdict: "accepted", cObjType: "order", cServiceKey: "shengbao-manual", waitKind: "object_state", waitObjType: "order_item", ctRequired: true, ctC01: "[]", ctC02: "[]", ctC03: "[]", ctC04: "[]"}
	}
	return cosWLSt
}

func (a *App) cosWLEnsure(s *cosPanel) {
	st := cosWLGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching {
		return
	}
	if st.list != nil && st.tenant == cur && st.err == "" && cosWLFilterSig(st) == st.fetchedSig {
		return
	}
	a.cosWLFetch(s)
}

// cosWLFilterSig 工作账本当前筛选签名（view/状态/关键词/日期/负责人/规则/分类/订单状态）；
// 无附加筛选时仍包含 view/status（它们就是筛选）。与 fetchedSig 对照触发重拉。
func cosWLFilterSig(st *cosWLState) string {
	return strings.Join([]string{
		st.view, st.status, strings.TrimSpace(st.q), st.dateField,
		strings.TrimSpace(st.dates.DateFrom), strings.TrimSpace(st.dates.DateTo),
		strings.TrimSpace(st.ownerIn), strings.TrimSpace(st.ruleID),
		st.category, strings.TrimSpace(st.orderStatus),
	}, "|")
}

func (a *App) cosWLMore(s *cosPanel) {
	st := cosWLGetState()
	if st.fetching || st.loadingMore || st.list == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if st.tenant != cur {
		return
	}
	st.loadingMore = true
	off := len(st.list.Items)
	view, status, q := st.view, st.status, st.q
	go func() {
		more, le := cosFetchRetry2(func() (*cosWLListResp, error) {
			return s.client.cosWLListFilteredFor(cur, view, status, q, st.dateField, st.dates.DateFrom, st.dates.DateTo, st.ownerIn, st.ruleID, st.category, st.orderStatus, off)
		})
		a.cosMutateState(s, func() {
			st.loadingMore = false
			if st.tenant != cur {
				return
			}
			if le != nil {
				st.listErr = le.Error()
				return
			}
			if len(more.Items) == 0 {
				st.appendedMore = true // 已到底
				return
			}
			st.list.Items = append(st.list.Items, more.Items...)
			st.list.Total, st.list.Count = more.Total, len(st.list.Items)
		})
	}()
}

func (a *App) cosWLFetch(s *cosPanel) {
	st := cosWLGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.err, st.listErr = true, "", ""
	st.appendedMore = false
	view, status, q := st.view, st.status, st.q
	sig := cosWLFilterSig(st)
	dateField, dateFrom, dateTo := st.dateField, st.dates.DateFrom, st.dates.DateTo
	owner, ruleID, category, orderStatus := st.ownerIn, st.ruleID, st.category, st.orderStatus
	go func() {
		// 首屏分段加载：先更新工作项列表，再异步补汇总计数（7117 项时 summary 较慢，不阻塞首屏）。
		list, le := cosFetchRetry2(func() (*cosWLListResp, error) {
			return s.client.cosWLListFilteredFor(cur, view, status, q, dateField, dateFrom, dateTo, owner, ruleID, category, orderStatus, 0)
		})
		if le != nil && a.cosAuthGone(s, le) {
			a.cosMutateState(s, func() { st.fetching = false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching = false
			st.fetchedSig = sig
			if st.tenant != cur {
				st.detailID, st.detail, st.form, st.busy, st.confirm = "", nil, "", "", ""
				st.note, st.actErr, st.detailErr = "", "", ""
				st.view, st.status, st.q = "all", "active", ""
				st.dateField = ""
				st.dates.cosListClear()
				st.ownerIn, st.ruleID, st.category, st.orderStatus = "", "", "", ""
				st.cTitle, st.cObjID, st.cOwnerUser, st.cOwnerRole, st.cRuleID = "", "", "", "", ""
				st.cObjType, st.cServiceKey = "order", "shengbao-manual"
				st.resSummary, st.accNotes, st.accResultID, st.accVerdict = "", "", "", "accepted"
				st.delChannel, st.delChannelRef, st.delAcceptanceID = "", "", ""
				st.waitKind, st.waitObjType, st.waitObjID, st.hoOwnerUser, st.hoOwnerRole, st.hoAgentID, st.hoReason, st.waiveReason = "object_state", "order_item", "", "", "", "", "", ""
				st.waitIDToCancel = ""
				st.summary = nil
			}
			st.tenant = cur
			if le != nil {
				st.listErr = le.Error()
				st.list = nil
			} else {
				st.list = list
				st.listErr = ""
			}
		})
		if le != nil {
			return
		}
		sum, se := cosFetchRetry2(func() (*cosWLSummary, error) { return s.client.cosWLSummaryFor(cur) })
		if se != nil && a.cosAuthGone(s, se) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if se != nil {
				st.summary = nil
			} else {
				st.summary = sum
			}
		})
	}()
}

func (a *App) cosWLFetchDetail(s *cosPanel) {
	st := cosWLGetState()
	id := st.detailID
	if strings.TrimSpace(id) == "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.detailLoading, st.detailErr = true, ""
	go func() {
		d, err := cosFetchRetry2(func() (*cosWLDetail, error) { return s.client.cosWLDetailFor(cur, id) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.detailLoading = false })
			return
		}
		a.cosMutateState(s, func() {
			if st.detailID != id {
				return
			}
			st.detailLoading = false
			if err != nil {
				st.detailErr = err.Error()
				return
			}
			st.detail, st.detailErr = d, ""
		})
	}()
}

func (a *App) cosWLOpenDetail(s *cosPanel, id string) {
	st := cosWLGetState()
	st.detailID, st.detail, st.detailErr, st.form, st.confirm, st.busy, st.note, st.actErr = id, nil, "", "", "", "", "", ""
	// 初始化验收默认结果 id（若有最近结果）
	a.cosWLFetchDetail(s)
}

func (a *App) cosWLPost(s *cosPanel, action, path string, body map[string]any) {
	st := cosWLGetState()
	if st.busy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	st.busy, st.confirm, st.note, st.actErr = action, "", "", ""
	go func() {
		_, err := s.client.cosWLPostFor(cur, path, body)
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
				st.actErr = cosWLWriteErrorText(action, err)
				return
			}
			switch action {
			case "create":
				st.form = ""
				st.cTitle, st.cObjID, st.cOwnerUser, st.cOwnerRole, st.cRuleID = "", "", "", "", ""
				st.note = "已新建手工工作项（已记录操作）"
			case "result":
				st.form, st.resSummary = "", ""
				st.note = "已提交处理结果（已记录操作）"
			case "accept":
				st.form, st.accNotes = "", ""
				st.note = "已记录确认结果（已记录操作）"
			case "deliver":
				st.form, st.delChannelRef, st.delAcceptanceID = "", "", ""
				st.note = "已记录交付（已记录操作）"
			case "wait":
				st.form, st.waitObjID = "", ""
				st.note = "已登记等待事项（已记录操作）"
			case "wait-cancel":
				st.note, st.waitIDToCancel = "已取消等待事项（已记录操作）", ""
			case "handoff":
				st.form, st.hoReason = "", ""
				st.note = "已交接工作项（已记录操作）"
			case "waive":
				st.form, st.waiveReason = "", ""
				st.note = "已免除剩余要求（仅所有者，已记录操作）"
			case "contract":
				st.form, st.ctReason = "", ""
				st.note = "已调整完成要求（仅所有者，已记录操作）"
			case "close":
				st.note = "已完成并结束（已记录操作）"
			}
		})
		a.update(func() {
			if st.detailID != "" {
				a.cosWLFetchDetail(s)
			}
			a.cosWLFetch(s)
		})
	}()
}

func cosWLWriteErrorText(action string, err error) string {
	p := map[string]string{"create": "新建失败：", "result": "提交处理结果失败：", "accept": "确认失败：", "deliver": "记录交付失败：", "wait": "登记等待失败：", "wait-cancel": "取消失败：", "handoff": "交接失败：", "waive": "免除要求失败：", "close": "完成失败：", "contract": "调整要求失败："}[action]
	if p == "" {
		p = "操作失败："
	}
	return p + cosHumanError(err)
}

func (a *App) cosWLCreateSubmit(s *cosPanel) {
	st := cosWLGetState()
	title := strings.TrimSpace(st.cTitle)
	if title == "" {
		st.actErr, st.note = "新建失败：标题必填", ""
		return
	}
	if len([]rune(title)) > 200 {
		st.actErr, st.note = "新建失败：标题不超过 200 字", ""
		return
	}
	svc := strings.TrimSpace(st.cServiceKey)
	if svc == "" {
		svc = "shengbao-manual"
	}
	objt := strings.TrimSpace(st.cObjType)
	if objt == "" {
		objt = "order"
	}
	st.form = ""
	body := map[string]any{
		"title": title, "service_key": svc, "object_type": objt, "object_id": strings.TrimSpace(st.cObjID),
		"owner_user_id": strings.TrimSpace(st.cOwnerUser), "owner_role": strings.TrimSpace(st.cOwnerRole),
		"rule_id": strings.TrimSpace(st.cRuleID), "source_type": "manual",
	}
	a.cosWLPost(s, "create", "/items", body)
}

func (a *App) cosWLDetailActionSubmit(s *cosPanel, action string) {
	st := cosWLGetState()
	d := st.detail
	if d == nil {
		return
	}
	id := d.ID
	base := "/items/" + url.PathEscape(id)
	switch action {
	case "result":
		sm := strings.TrimSpace(st.resSummary)
		if sm == "" || len([]rune(sm)) > 1000 {
			st.actErr, st.note = "提交处理结果失败：处理结果摘要必填，且不超过 1000 字", ""
			return
		}
		a.cosWLPost(s, "result", base+"/results", map[string]any{"summary": sm})
	case "accept":
		v := strings.TrimSpace(st.accVerdict)
		if v == "" {
			v = "accepted"
		}
		if v != "accepted" && v != "rejected" {
			st.actErr, st.note = "确认失败：结论只能选择「通过」或「驳回」", ""
			return
		}
		note := strings.TrimSpace(st.accNotes)
		if len([]rune(note)) > 1000 {
			st.actErr, st.note = "确认失败：备注不超过 1000 字", ""
			return
		}
		a.cosWLPost(s, "accept", base+"/acceptances", map[string]any{"verdict": v, "result_id": strings.TrimSpace(st.accResultID), "notes": note})
	case "deliver":
		ch := strings.TrimSpace(st.delChannel)
		if ch == "" {
			st.actErr, st.note = "记录交付失败：请选择交付方式", ""
			return
		}
		a.cosWLPost(s, "deliver", base+"/deliveries", map[string]any{"channel": ch, "channel_ref": strings.TrimSpace(st.delChannelRef), "acceptance_id": strings.TrimSpace(st.delAcceptanceID)})
	case "wait":
		kind := strings.TrimSpace(st.waitKind)
		if kind == "" {
			kind = "object_state"
		}
		ot := strings.TrimSpace(st.waitObjType)
		if ot == "" {
			ot = "order_item"
		}
		a.cosWLPost(s, "wait", base+"/wait-conditions", map[string]any{"kind": kind, "object_type": ot, "object_id": strings.TrimSpace(st.waitObjID)})
	case "wait-cancel":
		if st.waitIDToCancel == "" {
			return
		}
		a.cosWLPost(s, "wait-cancel", base+"/wait-conditions/"+url.PathEscape(st.waitIDToCancel)+"/cancel", map[string]any{})
	case "handoff":
		body := map[string]any{
			"owner_user_id": strings.TrimSpace(st.hoOwnerUser), "owner_role": strings.TrimSpace(st.hoOwnerRole),
			"responsible_agent_id": strings.TrimSpace(st.hoAgentID), "reason": strings.TrimSpace(st.hoReason),
		}
		if strings.TrimSpace(st.hoOwnerUser) == "" && strings.TrimSpace(st.hoOwnerRole) == "" && strings.TrimSpace(st.hoAgentID) == "" {
			st.actErr, st.note = "交接失败：负责人账号、负责人角色或负责智能体至少填写一项", ""
			return
		}
		a.cosWLPost(s, "handoff", base+"/handoff", body)
	case "waive":
		r := strings.TrimSpace(st.waiveReason)
		if r == "" || len([]rune(r)) > 300 {
			st.actErr, st.note = "豁免失败：原因必填且不超过 300 字", ""
			return
		}
		a.cosWLPost(s, "waive", base+"/waive-obligations", map[string]any{"reason": r})
	case "contract":
		reason := strings.TrimSpace(st.ctReason)
		if reason == "" || len([]rune(reason)) > 300 {
			st.actErr, st.note = "调整要求失败：修订原因必填，且不超过 300 字", ""
			return
		}
		c01, err := cosWLParseContractList(st.ctC01, "c01_expected_artifacts")
		if err != nil {
			st.actErr, st.note = "调整要求失败："+err.Error(), ""
			return
		}
		c02, err := cosWLParseContractList(st.ctC02, "c02_acceptance_criteria")
		if err != nil {
			st.actErr, st.note = "调整要求失败："+err.Error(), ""
			return
		}
		c03, err := cosWLParseContractList(st.ctC03, "c03_delivery_targets")
		if err != nil {
			st.actErr, st.note = "调整要求失败："+err.Error(), ""
			return
		}
		c04, err := cosWLParseContractList(st.ctC04, "c04_delivery_channels")
		if err != nil {
			st.actErr, st.note = "调整要求失败："+err.Error(), ""
			return
		}
		a.cosWLPost(s, "contract", base+"/contracts", map[string]any{
			"c01_expected_artifacts": c01, "c02_acceptance_criteria": c02,
			"c03_delivery_targets": c03, "c04_delivery_channels": c04,
			"required": st.ctRequired, "change_reason": reason, "approved_by": strings.TrimSpace(st.ctApprovedBy),
		})
	case "close":
		a.cosWLPost(s, "close", base+"/close", map[string]any{})
	}
}

// cosWLParseContractList 解析契约某字段的 JSON 数组文本（空串视为 []）。
func cosWLParseContractList(text, field string) ([]any, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return []any{}, nil
	}
	var out []any
	if err := json.Unmarshal([]byte(t), &out); err != nil {
		label := cosHumanKeyLabel(field)
		if label == "" {
			label = "该条款"
		}
		return nil, fmt.Errorf("%s不是合法的列表格式，请检查方括号、引号与逗号", label)
	}
	if out == nil {
		out = []any{}
	}
	return out, nil
}

// cosWLContractPrefill 从已有契约（或空契约）生成表单初值。
func cosWLContractPrefill(contract map[string]any) (c01, c02, c03, c04 string, required bool) {
	required = true
	if len(contract) == 0 {
		return "[]", "[]", "[]", "[]", true
	}
	enc := func(k string) string {
		if v, ok := contract[k]; ok && v != nil {
			raw, err := json.Marshal(v)
			if err == nil {
				return string(raw)
			}
		}
		return "[]"
	}
	if v, ok := contract["required"].(bool); ok {
		required = v
	}
	return enc("c01_expected_artifacts"), enc("c02_acceptance_criteria"), enc("c03_delivery_targets"), enc("c04_delivery_channels"), required
}
