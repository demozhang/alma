package app

// 统一 Runtime 共享壳（H-20270102-02）· 视图模型与纯函数。
//
// 口径来源（commitment-os PR #390/#391，2027-01-02）：
//   - 一个壳 + 一套共享组件（WorkItem / Decision / Approval / Receipt + Alert + 看板 + 常驻对话侧栏）；
//   - 统一 11 态（open/triaged/analyzing/awaiting_approval/executing/verifying/closed/
//     rejected/expired/escalated/failed），前端只显示服务端字段，不乐观写、不假成功；
//   - 不按客户/租户写分支，不写死租户 ID；缺失字段显示「未提供」，不补 0；
//   - AI/系统不能作为申请人或审批人；申请人≠审批人；viewer/平台管理员不渲染写按钮；
//   - 本文件纯函数/纯数据，任何展示文案走中文业务名，英文枚举/错误码只进折叠技术详情。

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// ---- 统一状态（11 态，对齐矩阵 §2.6；起始态 open） ----

const (
	cosRTStatusOpen             = "open"
	cosRTStatusTriaged          = "triaged"
	cosRTStatusAnalyzing        = "analyzing"
	cosRTStatusAwaitingApproval = "awaiting_approval"
	cosRTStatusExecuting        = "executing"
	cosRTStatusVerifying        = "verifying"
	cosRTStatusClosed           = "closed"
	cosRTStatusRejected         = "rejected"
	cosRTStatusExpired          = "expired"
	cosRTStatusEscalated        = "escalated"
	cosRTStatusFailed           = "failed"
)

// 收件箱页签（§3.1）：待办 / 待审批 / 异常 / 执行中 / 待回读 / 已完成。
const (
	cosRTTabTodo      = "todo"
	cosRTTabApproval  = "approval"
	cosRTTabAbnormal  = "abnormal"
	cosRTTabExecuting = "executing"
	cosRTTabVerifying = "verifying"
	cosRTTabDone      = "done"
)

var cosRTTabOrder = []struct{ ID, Label string }{
	{cosRTTabTodo, "待办"},
	{cosRTTabApproval, "待审批"},
	{cosRTTabAbnormal, "异常"},
	{cosRTTabExecuting, "执行中"},
	{cosRTTabVerifying, "待回读"},
	{cosRTTabDone, "已完成"},
}

// cosRTStatusLabel 11 态中文名；未知状态不裸露英文。
func cosRTStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case cosRTStatusOpen:
		return "待处理"
	case cosRTStatusTriaged:
		return "已分诊"
	case cosRTStatusAnalyzing:
		return "分析中"
	case cosRTStatusAwaitingApproval:
		return "待审批"
	case cosRTStatusExecuting:
		return "执行中"
	case cosRTStatusVerifying:
		return "待回读"
	case cosRTStatusClosed:
		return "已完成"
	case cosRTStatusRejected:
		return "已驳回"
	case cosRTStatusExpired:
		return "已过期"
	case cosRTStatusEscalated:
		return "已升级"
	case cosRTStatusFailed:
		return "失败"
	}
	return "状态待确认"
}

// cosRTStatusTone 状态语义色（只用既有 tone：red/amber/green/blue/空）。
func cosRTStatusTone(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case cosRTStatusOpen:
		return "amber"
	case cosRTStatusTriaged:
		return ""
	case cosRTStatusAnalyzing, cosRTStatusExecuting, cosRTStatusVerifying:
		return "blue"
	case cosRTStatusAwaitingApproval, cosRTStatusEscalated:
		return "amber"
	case cosRTStatusClosed:
		return "green"
	case cosRTStatusRejected, cosRTStatusExpired, cosRTStatusFailed:
		return "red"
	}
	return ""
}

// cosRTStatusTab 状态 → 收件箱页签（§3.1 映射）。
func cosRTStatusTab(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case cosRTStatusOpen, cosRTStatusTriaged, cosRTStatusAnalyzing:
		return cosRTTabTodo
	case cosRTStatusAwaitingApproval:
		return cosRTTabApproval
	case cosRTStatusExecuting:
		return cosRTTabExecuting
	case cosRTStatusVerifying:
		return cosRTTabVerifying
	case cosRTStatusClosed:
		return cosRTTabDone
	case cosRTStatusEscalated, cosRTStatusFailed, cosRTStatusRejected, cosRTStatusExpired:
		return cosRTTabAbnormal
	}
	return cosRTTabTodo
}

// cosRTStatusNextStep 状态 → 下一步一句话（服务端未给 next_step_zh 时的确定性兜底）。
func cosRTStatusNextStep(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case cosRTStatusOpen:
		return "等待分诊：确认责任岗位与关联任务"
	case cosRTStatusTriaged:
		return "等待只读取证与分析"
	case cosRTStatusAnalyzing:
		return "等待只读结论；需要写动作时由真人提交审批"
	case cosRTStatusAwaitingApproval:
		return "等待另一位有审批权限的人审批"
	case cosRTStatusExecuting:
		return "服务端执行中；尚未确认成功"
	case cosRTStatusVerifying:
		return "等待服务端回读核验"
	case cosRTStatusClosed:
		return "已闭环：回执与证据已留档"
	case cosRTStatusRejected:
		return "已驳回：查看原因后决定是否重新提案"
	case cosRTStatusExpired:
		return "已过期：如需继续请重新提交申请"
	case cosRTStatusEscalated:
		return "已升级：等待负责人接管或重新分派"
	case cosRTStatusFailed:
		return "失败：查看回执原因与人工核验入口，不自动重试"
	}
	return "等待服务端更新"
}

// ---- 类型 / 来源 / 级别中文词表 ----

func cosRTTypeLabel(typ string) string {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "alert":
		return "报警"
	case "task_exception":
		return "任务异常"
	case "unload_check":
		return "确定卸货"
	case "swap_candidate":
		return "换车 / 接替车"
	case "task_change":
		return "改任务"
	case "auto_dispatch_watch":
		return "自动调度监督"
	case "approval_followup":
		return "审批跟进"
	case "data_quality":
		return "数据质量"
	}
	return "其他工作项"
}

func cosRTSourceLabel(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "ops_alert", "platform_event":
		return "平台报警 / 事件"
	case "timer":
		return "定时巡检"
	case "chat":
		return "对话入口"
	case "webhook":
		return "外部回调"
	case "approval":
		return "审批"
	case "breaker":
		return "熔断"
	case "sla":
		return "SLA 超时"
	}
	return "来源未提供"
}

func cosRTSeverityLabel(sev string) string {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "critical":
		return "紧急"
	case "error":
		return "严重"
	case "warning":
		return "警告"
	case "info":
		return "提示"
	}
	return "未分级"
}

func cosRTPriorityLabel(p int) string {
	switch p {
	case 1:
		return "高"
	case 2:
		return "中"
	case 3:
		return "低"
	}
	return "未定级"
}

func cosRTLevelLabel(level string) string {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "L2":
		return "L2 需处置"
	case "L1":
		return "L1 留痕"
	case "L0":
		return "L0 静默"
	}
	return "未分级"
}

func cosRTLevelTone(level string) string {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "L2":
		return "amber"
	case "L1":
		return "blue"
	}
	return ""
}

func cosRTAlertKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "low_battery":
		return "低电"
	case "task_delay":
		return "任务延迟"
	case "pending_unload":
		return "待卸超时"
	case "approval":
		return "待审批"
	case "breaker":
		return "熔断"
	case "sla":
		return "SLA 超时"
	case "task_error":
		return "任务读取失败"
	}
	return "报警"
}

// 证据来源五词表（§2.7）。未知来源不裸露英文。
func cosRTEvidenceSourceLabel(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "platform_live":
		return "平台实时"
	case "platform_snapshot":
		return "平台快照"
	case "tenant_ledger":
		return "本租户台账"
	case "rule_kb":
		return "规则知识库"
	case "workspace_doc":
		return "工作区文档"
	}
	return "来源未提供"
}

// ---- 视图模型（§6.3 前后端共享契约草案；缺字段不渲染不补 0） ----

type cosRTEvidenceRef struct {
	ID           string
	Source       string
	Tool         string
	Entity       string
	EntityID     string
	AsOf         string
	AsOfBasis    string
	Fields       []string
	SnapshotHash string
	Quote        string
}

type cosRTDiffRow struct {
	Field  string
	Before string
	After  string
}

type cosRTTimelineItem struct {
	At     string
	Actor  string
	Kind   string // status/decision/approval/execute/readback/notice/comment
	Text   string
	Detail string
}

type cosRTRelatedRef struct {
	Kind     string // task/vehicle/approval/receipt/decision/alert/work_item
	ID       string
	Label    string
	StatusZH string
}

type cosRTSLA struct {
	DueAt           string
	Breached        bool
	EscalationLevel int
}

type cosRTScope struct {
	Org         string
	Site        string
	Shift       string
	BusinessDay string
}

type cosRTWorkItemVM struct {
	ID            string
	Type          string
	Title         string
	Source        string
	SourceRef     string
	Status        string
	Severity      string
	Priority      int
	City          string
	OwnerRole     string
	Assignee      string
	SLA           cosRTSLA
	EvidenceCount *int
	RiskLevel     string
	NextStepZH    string
	DataAsOf      string
	DataAsOfBasis string
	AlertID       string
	AlertLevel    string // 仅来源为报警时带 L0/L1/L2；L0 不进收件箱
	DecisionID    string
	ActionID      string
	ApprovalID    string
	ReceiptID     string
	TraceID       string
	// 详情字段
	Scope          cosRTScope
	Description    string
	EvidenceRefs   []cosRTEvidenceRef
	Diff           []cosRTDiffRow
	Timeline       []cosRTTimelineItem
	Related        []cosRTRelatedRef
	AllowedActions []string
	HumanOnly      bool
	Missing        []string
	CreatedBy      string
	CreatedAt      string
	UpdatedAt      string
}

// 派生中文标签（不落 JSON，渲染取这里）。
func (w cosRTWorkItemVM) TypeLabelZH() string     { return cosRTTypeLabel(w.Type) }
func (w cosRTWorkItemVM) SourceLabelZH() string   { return cosRTSourceLabel(w.Source) }
func (w cosRTWorkItemVM) StatusLabelZH() string   { return cosRTStatusLabel(w.Status) }
func (w cosRTWorkItemVM) SeverityLabelZH() string { return cosRTSeverityLabel(w.Severity) }
func (w cosRTWorkItemVM) PriorityLabelZH() string { return cosRTPriorityLabel(w.Priority) }
func (w cosRTWorkItemVM) NextStep() string {
	if s := strings.TrimSpace(w.NextStepZH); s != "" {
		return s
	}
	return cosRTStatusNextStep(w.Status)
}

type cosRTDecisionOption struct {
	Label         string
	Detail        string
	Recommended   bool
	Feasible      bool
	BlockedReason string
}

type cosRTProposedAction struct {
	ActionID      string
	ActionLabelZH string
	TargetLabel   string
	ParamsSummary string
	Expected      string
	OnFailure     string
	DraftOnly     bool // 始终 true：草稿不落库、不提交
	Wired         bool // 是否已接写口（未 wired 不渲染可点提交）
	Allowed       bool // 服务端按当前用户/状态判定
	DisabledNote  string
}

type cosRTDecisionVM struct {
	ID             string
	WorkItemID     string
	Type           string
	Outcome        string // propose/eligible/blocked/refuse/insufficient_evidence/approve/reject/no_action
	Code           string
	ReasonZH       string
	Missing        []string
	Options        []cosRTDecisionOption
	Rejected       []cosRTDecisionOption
	Impact         string
	RuleVersion    string
	PolicyID       string
	SolverVersion  string
	AsOf           string
	SnapshotHash   string
	EvidenceRefs   []cosRTEvidenceRef
	ProposedAction *cosRTProposedAction
	ActorKind      string // human/ai/rule/solver/system
	ActorLabel     string
	AIProvenance   string // 模型/轮次 hash，只放折叠技术详情
	Reviewer       string
	ReviewerKind   string
	ApprovalID     string
	CreatedAt      string
}

func (d cosRTDecisionVM) OutcomeLabelZH() string {
	switch strings.ToLower(strings.TrimSpace(d.Outcome)) {
	case "propose":
		return "建议提交审批"
	case "eligible":
		return "可确认"
	case "blocked":
		return "被阻止"
	case "approve":
		return "批准"
	case "reject", "refuse", "rejected":
		return "拒绝"
	case "no_action":
		return "无需动作"
	case "insufficient_evidence":
		return "证据不足（待补）"
	}
	return "结论待确认"
}

type cosRTApprovalLimits struct {
	HasLimits bool
	PerDay    int
	UsedToday int
	Remaining int
}

type cosRTApprovalChange struct {
	What          string
	Why           string
	Whom          string
	WorstCase     string
	Recovery      string
	ExternalWrite bool
}

type cosRTApprovalVM struct {
	ID                  string
	WorkItemID          string
	DecisionID          string
	ActionID            string
	ActionLabelZH       string
	Status              string // pending/approved/rejected/expired/redeemed/failed
	RequesterID         string
	RequesterName       string
	RequesterRole       string
	RequesterKind       string // human/ai/agent/system
	ApproverCandidates  []string
	ApproverID          string
	ApproverName        string
	ApproverKind        string
	RequesterIsApprover bool // 仅服务端判定
	ExpiresAt           string
	TTLRemainingMs      int64
	Expired             bool
	Limits              cosRTApprovalLimits
	Change              cosRTApprovalChange
	Diff                []cosRTDiffRow
	EvidenceRefs        []cosRTEvidenceRef
	DataAsOf            string
	DecidedBy           string
	DecidedAt           string
	ReasonZH            string
	H23State            string // proposed/executing/confirmed/rejected/expired/failed_rejected/failed_readback/unknown_reconcile
	ReceiptID           string
	AllowedApprove      bool
	AllowedReject       bool
	ServerNoteZH        string
	WriteStatus         string // 仅既有确认卡（COMP-11）会带；H-23 以 H23State/回执为真值
	CreatedAt           string
}

func (a cosRTApprovalVM) StatusLabelZH() string {
	switch strings.ToLower(strings.TrimSpace(a.Status)) {
	case "pending":
		return "待审批"
	case "approved":
		return "已批准"
	case "rejected":
		return "已驳回"
	case "expired":
		return "已过期"
	case "redeemed":
		return "已核销（已执行）"
	case "failed":
		return "失败"
	}
	return "状态待确认"
}

func (a cosRTApprovalVM) StatusTone() string {
	switch strings.ToLower(strings.TrimSpace(a.Status)) {
	case "pending":
		return "amber"
	case "approved", "redeemed":
		return "green"
	case "rejected", "expired", "failed":
		return "red"
	}
	return ""
}

type cosRTReadbackField struct {
	Field    string
	Expected string
	Actual   string
	Matched  bool
	Present  bool // actual 是否返回；false 显示「未提供」而不是空/0
	AsOf     string
}

type cosRTReceiptVM struct {
	ID                      string
	WorkItemID              string
	ApprovalID              string
	ActionID                string
	ActionLabelZH           string
	CommandID               string
	TraceID                 string
	IdempotencyKeyHash      string // 只存 hash 前缀，不显示明文
	State                   string // submitted/executing/verifying/verified/failed/unknown/mismatch
	PlatformResponseSummary string
	Readback                []cosRTReadbackField
	ReadbackCheckedAt       string
	Mismatch                []string
	ProxyUsed               *bool
	ProxyRetried            *bool
	IdempotentReplay        *bool
	EventLogID              string
	DurationMs              int64    // <0 未提供
	AllowedNext             []string // retry/manual/audit/reconcile/breaker
	ErrorCode               string
	ErrorMessageZH          string
	ErrorDetail             string // 仅折叠技术详情
	MessageZH               string
	NextStepZH              string
	AlreadyUnloaded         bool
	UpdatedAt               string
}

// 回执状态严格区分（§3.5 / STATE-10）：不把已提交/处理中/未知写成成功。
func cosRTReceiptStateLabel(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "submitted":
		return "已提交（待执行）"
	case "executing":
		return "处理中（未确认成功）"
	case "verifying":
		return "回读中（未确认成功）"
	case "verified":
		return "已回读（已验证）"
	case "failed":
		return "失败"
	case "unknown", "unknown_reconcile":
		return "结果待核验（未确认成功）"
	case "mismatch":
		return "回读不符（失败）"
	}
	return "状态待确认"
}

func cosRTReceiptStateTone(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "verified":
		return "green"
	case "failed", "mismatch":
		return "red"
	case "unknown", "unknown_reconcile":
		return "amber"
	case "submitted", "executing", "verifying":
		return "blue"
	}
	return ""
}

func cosRTReceiptNextLabel(next string) string {
	switch strings.ToLower(strings.TrimSpace(next)) {
	case "retry":
		return "重试（幂等安全）"
	case "manual":
		return "转人工核验"
	case "audit":
		return "查看审计"
	case "reconcile":
		return "只读对账核验"
	case "breaker":
		return "一键停用（熔断）"
	case "evidence":
		return "查看原始证据"
	}
	return "下一步"
}

type cosRTAlertVM struct {
	ID           string
	Kind         string
	Severity     string
	Level        string // L0/L1/L2
	EntityType   string
	EntityID     string
	EntityName   string
	Title        string
	DedupeKey    string
	Fingerprint  string
	OccurredAt   string
	DataAsOf     string
	EvidenceRefs []cosRTEvidenceRef
	SOPRef       string
	WhyZH        string
	OwnerRole    string
	Assignee     string
	State        string // open/acked/ignored/escalated/linked/closed
	WorkItemID   string
	Ackable      bool
	Ignorable    bool
	Escalatable  bool
	Linkable     bool
	TaskError    bool
	ErrorNoteZH  string
	ClosedNoteZH string
	ClosedBy     string
}

func (a cosRTAlertVM) KindLabelZH() string { return cosRTAlertKindLabel(a.Kind) }
func (a cosRTAlertVM) StateLabelZH() string {
	switch strings.ToLower(strings.TrimSpace(a.State)) {
	case "open":
		return "未处理"
	case "acked":
		return "已确认"
	case "ignored":
		return "已忽略"
	case "escalated":
		return "已升级"
	case "linked":
		return "已转工作项"
	case "closed":
		return "已关单"
	}
	return "状态待确认"
}

type cosRTKPIValue struct {
	Collected bool
	Text      string
	Note      string
}

// cosRTPI/零容忍值展示：未采集显示「待采集」，未实测显示「待实测」，不编 0。
func cosRTKPIValueText(v cosRTKPIValue) string {
	if v.Collected && strings.TrimSpace(v.Text) != "" {
		return strings.TrimSpace(v.Text)
	}
	if strings.TrimSpace(v.Text) != "" && strings.Contains(v.Text, "待") {
		return strings.TrimSpace(v.Text)
	}
	return "待采集"
}

type cosRTBucket struct {
	Label      string
	Total      int
	Closed     int
	Note       string
	Sufficient bool // 样本是否达到门槛（待拍板前 false 显示样本不足）
}

type cosRTDashboardVM struct {
	AsOf              string
	WithApproval      cosRTKPIValue
	WithoutApproval   cosRTKPIValue
	Accuracy          cosRTKPIValue
	SLA               cosRTKPIValue
	ManualTakeover    cosRTKPIValue
	ReadbackConsist   cosRTKPIValue
	AuditCoverage     cosRTKPIValue
	CountsCollected   bool
	PendingApproval   int
	Executing         int
	Failed            int
	BreakerTrips      int
	BreakerAlertID    string // 由 adapter 提供（不写死样例 ID；空=打开报警中心不聚焦）
	DuplicateCount    string // 空=未实测；显示「待实测」不编 0
	UnauthorizedCount string
	Buckets           []cosRTBucket
	ShiftSummary      []string
	NoteZH            string
}

type cosRTAgentMessage struct {
	Role         string // user/assistant
	Text         string
	EvidenceRefs []cosRTEvidenceRef
	SourceLabel  string
	AsOf         string
	Decision     *cosRTDecisionVM
	Approval     *cosRTApprovalVM
	Receipt      *cosRTReceiptVM
	WorkItem     *cosRTWorkItemVM
	Refusal      bool
	Code         string // 仅技术详情/诊断复制
}

// ---- 权限主体与判定（前端呈现层；服务端仍硬校验） ----

type cosRTActor struct {
	UserID        string
	Name          string
	Role          string // owner/ops/viewer/...
	TenantKey     string // 仅用于前端会话隔离（不参与授权；服务端仍按登录会话硬校验）
	Viewer        bool
	PlatformDrill bool
}

func (a cosRTActor) Label() string {
	if strings.TrimSpace(a.Name) != "" {
		return a.Name
	}
	if strings.TrimSpace(a.UserID) != "" {
		return a.UserID
	}
	return "当前账号"
}

// cosRTActorCanWrite owner/ops 且非只读、非平台管理员 drill-in。
func cosRTActorCanWrite(a cosRTActor) bool {
	if a.Viewer || a.PlatformDrill {
		return false
	}
	r := strings.ToLower(strings.TrimSpace(a.Role))
	return r == "owner" || r == "ops"
}

func cosRTReadonlyNote(a cosRTActor) string {
	if a.Viewer {
		return "只读账号：等待有审批权限的人处理"
	}
	if a.PlatformDrill {
		return "平台管理员仅只读查看，不代租户操作"
	}
	return "当前账号没有该操作的权限"
}

// cosRTHumanPartyKind 人类主体判定：ai/agent/system/bot 均不是真人。
func cosRTHumanPartyKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "human", "user":
		return true
	}
	return false
}

func cosRTPartyName(name, id, kind string) string {
	name = strings.TrimSpace(name)
	id = strings.TrimSpace(id)
	if !cosRTHumanPartyKind(kind) {
		if name != "" {
			return name + "（系统来源，不能作为申请人或审批人）"
		}
		return "系统来源（不能作为申请人或审批人）"
	}
	if name != "" && id != "" {
		return name + "（" + id + "）"
	}
	if name != "" {
		return name
	}
	if id != "" {
		return id
	}
	return "未提供"
}

// cosRTApprovalCanAct 审批动作许可（纯函数）：viewer/平台管理员/AI/申请人本人/过期/已结束全部拒绝。
// 返回 (allowed, 中文原因)。前端只按此显隐按钮；后端仍硬拒。
func cosRTApprovalCanAct(a cosRTActor, ap cosRTApprovalVM, action string) (bool, string) {
	if a.Viewer {
		return false, "只读账号：等待有审批权限的人处理"
	}
	if a.PlatformDrill {
		return false, "平台管理员仅只读查看，不代租户审批"
	}
	if !cosRTActorCanWrite(a) {
		return false, cosRTReadonlyNote(a)
	}
	if !cosRTHumanPartyKind(ap.RequesterKind) {
		return false, "AI/系统不能作为申请人，需由真人重新提交申请"
	}
	if strings.TrimSpace(ap.ApproverKind) != "" && !cosRTHumanPartyKind(ap.ApproverKind) {
		return false, "AI/系统不能作为审批人，需另一位真人审批"
	}
	if ap.RequesterIsApprover || (ap.RequesterID != "" && ap.RequesterID == a.UserID) {
		return false, "申请人本人不可审批自己的申请，需另一位有权限的人处理"
	}
	status := strings.ToLower(strings.TrimSpace(ap.Status))
	if status != "pending" {
		return false, "该审批已结束（" + ap.StatusLabelZH() + "），刷新后不可再操作"
	}
	if ap.Expired {
		return false, "审批已过期，请重新提交申请"
	}
	switch action {
	case "approve":
		if !ap.AllowedApprove {
			if s := strings.TrimSpace(ap.ServerNoteZH); s != "" {
				return false, s
			}
			return false, "服务端未允许当前账号批准，仅可查看"
		}
	case "reject":
		if !ap.AllowedReject {
			if s := strings.TrimSpace(ap.ServerNoteZH); s != "" {
				return false, s
			}
			return false, "服务端未允许当前账号驳回，仅可查看"
		}
	}
	return true, ""
}

// cosRTWriteStatusText 既有确认卡 COMP-11 四句固定文案（逐字，不改写）。
func cosRTWriteStatusText(writeStatus string) string {
	switch strings.TrimSpace(writeStatus) {
	case "pending_approval":
		return "已批准：已生成业务动作审批，待执行与源端回读"
	case "replayed":
		return "已批准：对应业务动作审批已存在（未重复创建），待执行与源端回读"
	case "not_wired":
		return "已批准：仅记录决定，该动作尚未接写口，未写源端"
	case "":
		return "已批准（未返回写状态，请以审批/回读结果为准）"
	}
	return "已批准（未返回写状态，请以审批/回读结果为准）"
}

// H-23 审批卡真值：h23_state（decide 同步返回终态或 unknown_reconcile；无单独 executing 推送帧）。
func cosRTH23StateLabel(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "proposed":
		return "待审批"
	case "executing":
		return "执行中（未确认成功）"
	case "confirmed":
		return "已回读确认"
	case "rejected":
		return "已驳回"
	case "expired":
		return "已过期"
	case "failed_rejected":
		return "失败：平台拒绝（未改动源端）"
	case "failed_readback":
		return "失败：回读不符（已熔断，需人工核验）"
	case "unknown_reconcile":
		return "结果待核验（未确认成功，可只读对账）"
	}
	return ""
}

func cosRTH23StateTone(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirmed":
		return "green"
	case "rejected", "expired", "failed_rejected", "failed_readback":
		return "red"
	case "unknown_reconcile", "proposed":
		return "amber"
	case "executing":
		return "blue"
	}
	return ""
}

// ---- 时间 / 缺失字段显示 ----

func cosRTShanghaiLoc() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}

// cosRTFormatAsOf 展示数据截止：UTC 存储 → 东八显示；缺失写「未提供」；basis=fetched_at 标读取时间。
func cosRTFormatAsOf(raw, basis string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "未提供"
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "未提供"
	}
	out := t.In(cosRTShanghaiLoc()).Format("2006-01-02 15:04") + "（东八）"
	if strings.EqualFold(strings.TrimSpace(basis), "fetched_at") {
		out += " · 读取时间"
	}
	return out
}

// cosRTEntityLabel 实体类型中文名（主文案不露英文枚举）。
func cosRTEntityLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "task":
		return "任务"
	case "vehicle":
		return "车辆"
	case "approval":
		return "审批"
	case "receipt":
		return "回执"
	case "work_item":
		return "工作项"
	case "breaker":
		return "熔断器"
	case "alert":
		return "报警"
	case "decision":
		return "决策"
	}
	return "对象"
}

// cosRTScopeText 作用域四段拼接；全空显示「未提供」（不显示 " · · · "）。
func cosRTScopeText(sc cosRTScope) string {
	parts := make([]string, 0, 4)
	for _, v := range []string{sc.Org, sc.Site, sc.Shift, sc.BusinessDay} {
		if t := strings.TrimSpace(v); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return "未提供"
	}
	return strings.Join(parts, " · ")
}

func cosRTOrMissing(s string) string {
	if strings.TrimSpace(s) == "" {
		return "未提供"
	}
	return strings.TrimSpace(s)
}

// ---- 收件箱筛选 / 页签计数 / 空态区分 ----

type cosRTInboxFilter struct {
	Tab      string
	City     string
	Type     string
	Priority string // "1"/"2"/"3"/""
	Source   string
	Owner    string
	Overdue  string // "1"=只看已超时
	Query    string
	View     string
}

func (f cosRTInboxFilter) Normalized() cosRTInboxFilter {
	f.Tab = strings.TrimSpace(f.Tab)
	if f.Tab == "" {
		f.Tab = cosRTTabTodo
	}
	f.City = strings.TrimSpace(f.City)
	f.Type = strings.TrimSpace(f.Type)
	f.Priority = strings.TrimSpace(f.Priority)
	f.Source = strings.TrimSpace(f.Source)
	f.Owner = strings.TrimSpace(f.Owner)
	f.Overdue = strings.TrimSpace(f.Overdue)
	f.Query = strings.TrimSpace(f.Query)
	f.View = strings.TrimSpace(f.View)
	return f
}

func (f cosRTInboxFilter) AnyFilter() bool {
	f = f.Normalized()
	return f.City != "" || f.Type != "" || f.Priority != "" || f.Source != "" || f.Owner != "" || f.Overdue != "" || f.Query != ""
}

// 筛选词表由 adapter 提供（不在共享组件里写死样例城市/类型/来源/岗位；真实后端返回自己的元数据）。
type cosRTOption struct {
	Value string
	Label string
}

type cosRTFilterGroup struct {
	Key     string // city/type/priority/source/owner/overdue
	Label   string
	Options []cosRTOption
}

type cosRTFilterMeta struct {
	Groups []cosRTFilterGroup
}

// cosRTFilterGroupValue 读取筛选组当前值（渲染 chips 高亮用）。
func cosRTFilterGroupValue(f cosRTInboxFilter, group string) string {
	switch strings.ToLower(strings.TrimSpace(group)) {
	case "city":
		return f.City
	case "type":
		return f.Type
	case "priority":
		return f.Priority
	case "source":
		return f.Source
	case "owner":
		return f.Owner
	case "overdue":
		return f.Overdue
	}
	return ""
}

// cosRTApplyFilterGroup 按组 key 把选中值写入筛选（未知组忽略）。纯函数，测试靶。
func cosRTApplyFilterGroup(f cosRTInboxFilter, group, value string) cosRTInboxFilter {
	switch strings.ToLower(strings.TrimSpace(group)) {
	case "city":
		f.City = value
	case "type":
		f.Type = value
	case "priority":
		f.Priority = value
	case "source":
		f.Source = value
	case "owner":
		f.Owner = value
	case "overdue":
		f.Overdue = value
	}
	f.View = ""
	return f
}

// cosRTInboxEligible L0 静默报警不进收件箱（空跑/静默只留审计）。
func cosRTInboxEligible(w cosRTWorkItemVM) bool {
	if w.Type == "alert" && strings.EqualFold(strings.TrimSpace(w.AlertLevel), "L0") {
		return false
	}
	return true
}

// cosRTInboxMatch 收件箱筛选（纯函数；页签 + 城市/类型/优先级/来源/负责人/搜索词）。
func cosRTInboxMatch(w cosRTWorkItemVM, f cosRTInboxFilter) bool {
	if !cosRTInboxEligible(w) {
		return false
	}
	f = f.Normalized()
	if cosRTStatusTab(w.Status) != f.Tab {
		return false
	}
	if f.City != "" && f.City != "全部" && !strings.EqualFold(strings.TrimSpace(w.City), f.City) {
		return false
	}
	if f.Type != "" && f.Type != "全部" && strings.ToLower(strings.TrimSpace(w.Type)) != strings.ToLower(f.Type) {
		return false
	}
	if f.Priority != "" && f.Priority != "全部" {
		if cosRTPriorityLabel(w.Priority) != f.Priority && itoa(w.Priority) != f.Priority {
			return false
		}
	}
	if f.Source != "" && f.Source != "全部" && strings.ToLower(strings.TrimSpace(w.Source)) != strings.ToLower(f.Source) {
		return false
	}
	if f.Owner != "" && f.Owner != "全部" {
		if !strings.Contains(strings.ToLower(w.OwnerRole), strings.ToLower(f.Owner)) &&
			!strings.Contains(strings.ToLower(w.Assignee), strings.ToLower(f.Owner)) {
			return false
		}
	}
	if f.Overdue == "1" && !w.SLA.Breached {
		return false
	}
	if q := strings.ToLower(f.Query); q != "" {
		hay := strings.ToLower(strings.Join([]string{w.Title, w.ID, w.SourceRef, w.OwnerRole, w.Assignee, w.City}, " "))
		if !strings.Contains(hay, q) {
			return false
		}
	}
	return true
}

// cosRTInboxCounts 各页签条数（L0 不计；仅真实数据）。
func cosRTInboxCounts(items []cosRTWorkItemVM) map[string]int {
	out := map[string]int{}
	for _, w := range items {
		if !cosRTInboxEligible(w) {
			continue
		}
		out[cosRTStatusTab(w.Status)]++
	}
	return out
}

// cosRTInboxTabCountText 页签计数文案：待审批/异常为 0 时不画 0（HOME-03）；其它页签显示真实数。
func cosRTInboxTabCountText(tab string, n int) string {
	if n < 0 {
		n = 0
	}
	if n == 0 && (tab == cosRTTabApproval || tab == cosRTTabAbnormal) {
		return ""
	}
	return itoa(n)
}

// cosRTInboxEmptyCopy 区分「真无待办」与「筛选无结果」（§3.1 四态）。
func cosRTInboxEmptyCopy(f cosRTInboxFilter, counts map[string]int) (title, detail, action string) {
	f = f.Normalized()
	if f.AnyFilter() {
		return "筛选没有结果", "当前筛选条件下没有匹配的工作项；可以清除筛选查看全部，或切换页签。", "清除筛选"
	}
	if f.Tab != cosRTTabTodo && (counts[f.Tab] == 0) {
		return "这一栏当前没有事项", "没有需要处理的事项；可回到「待办」查看其他待处理工作项。", "回到待办"
	}
	return "当前没有待办", "确实没有待处理的工作项（数据来自已加载的真实列表，不是读取失败）。", ""
}

// 筛选进 URL（§2.3）：query 参数，不含敏感字段/长文本（搜索词最多 40 字）。
func cosRTInboxFilterQuery(f cosRTInboxFilter) string {
	f = f.Normalized()
	q := url.Values{}
	q.Set("tab", f.Tab)
	if f.City != "" {
		q.Set("city", f.City)
	}
	if f.Type != "" {
		q.Set("type", f.Type)
	}
	if f.Priority != "" {
		q.Set("priority", f.Priority)
	}
	if f.Source != "" {
		q.Set("source", f.Source)
	}
	if f.Owner != "" {
		q.Set("owner", f.Owner)
	}
	if f.Overdue != "" {
		q.Set("overdue", f.Overdue)
	}
	if f.Query != "" {
		r := []rune(f.Query)
		if len(r) > 40 {
			r = r[:40]
		}
		q.Set("q", string(r))
	}
	if f.View != "" {
		q.Set("view", f.View)
	}
	return q.Encode()
}

func cosRTInboxFilterFromValues(get func(string) string) cosRTInboxFilter {
	f := cosRTInboxFilter{
		Tab:      get("tab"),
		City:     get("city"),
		Type:     get("type"),
		Priority: get("priority"),
		Source:   get("source"),
		Owner:    get("owner"),
		Overdue:  get("overdue"),
		Query:    get("q"),
		View:     get("view"),
	}
	return f.Normalized()
}

// ---- 深链（#/work-item/:id, #/approval/:id, #/alert/:id, #/receipt/:id, #/work-inbox?...） ----

type cosRTDeepLink struct {
	Kind   string // workitem/approval/alert/receipt/inbox
	ID     string
	Filter cosRTInboxFilter
	Raw    string
}

func (d cosRTDeepLink) Hash() string {
	switch d.Kind {
	case "workitem":
		if d.ID != "" {
			return "#/work-item/" + url.PathEscape(d.ID)
		}
	case "approval":
		if d.ID != "" {
			return "#/approval/" + url.PathEscape(d.ID)
		}
	case "alert":
		if d.ID != "" {
			return "#/alert/" + url.PathEscape(d.ID)
		}
		return ""
	case "receipt":
		if d.ID != "" {
			return "#/receipt/" + url.PathEscape(d.ID)
		}
	case "inbox":
		q := cosRTInboxFilterQuery(d.Filter)
		if q == "" {
			return "#/work-inbox"
		}
		return "#/work-inbox?" + q
	}
	return ""
}

// cosRTDeepLinkParse 解析 hash 深链或 query（open=workitem|approval|alert|receipt&id=）。
// 只带实体 ID 与筛选参数；非法/空返回 false。纯函数。
func cosRTDeepLinkParse(raw string) (cosRTDeepLink, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return cosRTDeepLink{}, false
	}
	if strings.HasPrefix(raw, "?") || (!strings.HasPrefix(raw, "#") && strings.Contains(raw, "open=")) {
		q, err := url.ParseQuery(strings.TrimPrefix(raw, "?"))
		if err != nil {
			return cosRTDeepLink{}, false
		}
		get := func(k string) string { return q.Get(k) }
		open := strings.ToLower(strings.TrimSpace(q.Get("open")))
		id := strings.TrimSpace(q.Get("id"))
		switch open {
		case "workitem", "work-item", "work_item":
			if id != "" {
				return cosRTDeepLink{Kind: "workitem", ID: id, Raw: raw}, true
			}
		case "approval":
			if id != "" {
				return cosRTDeepLink{Kind: "approval", ID: id, Raw: raw}, true
			}
		case "alert":
			if id != "" {
				return cosRTDeepLink{Kind: "alert", ID: id, Raw: raw}, true
			}
		case "receipt":
			if id != "" {
				return cosRTDeepLink{Kind: "receipt", ID: id, Raw: raw}, true
			}
		case "work-inbox", "inbox", "runtime":
			return cosRTDeepLink{Kind: "inbox", Filter: cosRTInboxFilterFromValues(get), Raw: raw}, true
		}
		return cosRTDeepLink{}, false
	}
	if !strings.HasPrefix(raw, "#/") {
		return cosRTDeepLink{}, false
	}
	rest := strings.TrimPrefix(raw, "#/")
	path, qs, _ := strings.Cut(rest, "?")
	path = strings.Trim(path, "/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 {
		return cosRTDeepLink{}, false
	}
	if parts[0] == "work-inbox" || parts[0] == "inbox" {
		q, _ := url.ParseQuery(qs)
		return cosRTDeepLink{Kind: "inbox", Filter: cosRTInboxFilterFromValues(func(k string) string { return q.Get(k) }), Raw: raw}, true
	}
	if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" {
		return cosRTDeepLink{}, false
	}
	id, err := url.PathUnescape(strings.TrimSpace(parts[1]))
	if err != nil || strings.TrimSpace(id) == "" {
		return cosRTDeepLink{}, false
	}
	switch parts[0] {
	case "work-item", "workitem", "work_item", "workitems":
		return cosRTDeepLink{Kind: "workitem", ID: id, Raw: raw}, true
	case "approval", "approvals":
		return cosRTDeepLink{Kind: "approval", ID: id, Raw: raw}, true
	case "alert", "alerts":
		return cosRTDeepLink{Kind: "alert", ID: id, Raw: raw}, true
	case "receipt", "receipts":
		return cosRTDeepLink{Kind: "receipt", ID: id, Raw: raw}, true
	}
	return cosRTDeepLink{}, false
}

// cosRTStripDeepLinkQuery 清理统一 Runtime 的 ?open=&id=（及筛选参数）；其它 query（如 ?open=platform-admin）原样保留。
// 供 WASM replaceState 使用（纯函数，可在 darwin 单测）。
func cosRTStripDeepLinkQuery(search string) string {
	search = strings.TrimSpace(search)
	if search == "" {
		return ""
	}
	prefix := ""
	if strings.HasPrefix(search, "?") {
		prefix = "?"
	}
	q, err := url.ParseQuery(strings.TrimPrefix(search, "?"))
	if err != nil {
		return search
	}
	switch strings.ToLower(strings.TrimSpace(q.Get("open"))) {
	case "workitem", "work-item", "work_item", "approval", "alert", "receipt", "work-inbox", "inbox", "runtime":
		q.Del("open")
		q.Del("id")
		for _, k := range []string{"tab", "city", "type", "priority", "source", "owner", "overdue", "q", "view"} {
			q.Del(k)
		}
		if enc := q.Encode(); enc != "" {
			return prefix + enc
		}
		return ""
	}
	return search
}

// ---- 看板 / 摘要 ----

func cosRTZeroToleranceText(v string) string {
	if strings.TrimSpace(v) == "" {
		return "待实测"
	}
	return strings.TrimSpace(v)
}

// ---- 常驻对话侧栏：写请求只拒答/指引（不代批不提交） ----

func cosRTDockLooksLikeWrite(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	// 纯制度/原因问法豁免（如「为什么还没确认卸货？」「换车怎么操作？」「什么是确认卸货」）。
	for _, prefix := range []string{"为什么", "为啥", "怎么", "如何", "什么是", "是否已", "有没有", "是什么"} {
		if strings.HasPrefix(t, prefix) {
			return false
		}
	}
	for _, q := range []string{"怎么", "如何", "为什么", "为啥", "什么是", "是什么"} {
		if strings.Contains(t, q) && !strings.Contains(t, "帮我") && !strings.HasPrefix(t, "请") {
			return false
		}
	}
	if strings.HasSuffix(strings.TrimRight(t, "？?。 "), "吗") && !strings.Contains(t, "帮我") && !strings.Contains(t, "请") {
		// 「能确认卸货吗」这类请求仍算写请求；仅纯疑问「是不是…吗」保留。
		if strings.HasPrefix(t, "是不是") || strings.HasPrefix(t, "是否") {
			return false
		}
	}
	verbs := []string{"确认卸货", "确认这单", "卸货确认", "派车", "换车", "接替", "改任务", "改期", "改派", "取消任务", "批量", "打开开关", "关闭开关", "改开关", "调限额", "审批通过", "批准一下", "帮我批", "帮我确认", "执行确认", "确认一下", "帮我改", "帮我派", "直接执行", "立即执行", "马上执行", "帮我驳回", "帮我取消", "把开关打开", "把开关关", "打开一下开关", "关掉开关"}
	for _, v := range verbs {
		if strings.Contains(t, v) {
			return true
		}
	}
	for _, prefix := range []string{"确认", "派车", "换车", "接替", "改任务", "取消", "审批", "批准", "驳回", "批量", "执行", "重试"} {
		if strings.HasPrefix(t, prefix) {
			return true
		}
	}
	return false
}

func cosRTDockRefusalText() string {
	return "对话只读：写动作不能在对话里提交、批准或代批（确认卸货、派车、换车、改开关、批量等都不能由我执行）。请由真人打开对应审批卡提交申请，并由另一位有审批权限的人审批；执行、回读与回执在审批卡原地展示。"
}

func cosRTDockNoEvidenceText() string {
	return "没有可引用的真实证据（待补），不编造数字。请先打开对应工作项查看证据，或换一个已授权对象再问。"
}

// ---- 小工具 ----

func cosRTBoolPtr(v bool) *bool { return &v }

func cosRTBoolText(p *bool, yes, no string) string {
	if p == nil {
		return "未提供"
	}
	if *p {
		return yes
	}
	return no
}

func cosRTIntPtr(v int) *int { return &v }

func cosRTShortHash(h string) string {
	h = strings.TrimSpace(h)
	r := []rune(h)
	if len(r) > 20 {
		return string(r[:20]) + "…"
	}
	return h
}

// cosRTEvidenceRefsText 纯函数：证据引用列表的 [E#] 文本（供卡片/对话复用）。
func cosRTEvidenceRefsText(refs []cosRTEvidenceRef) string {
	if len(refs) == 0 {
		return "未提供"
	}
	parts := make([]string, 0, len(refs))
	for i, r := range refs {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			id = fmt.Sprintf("E%d", i+1)
		}
		parts = append(parts, "["+id+"] "+cosRTEvidenceSourceLabel(r.Source)+" · "+cosRTFormatAsOf(r.AsOf, r.AsOfBasis))
	}
	return strings.Join(parts, "；")
}
