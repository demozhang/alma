package app

// 统一 Runtime 共享壳（H-20270102-02）· 后端适配层 + 本地 mock fixture。
//
// 边界（任务卡 H-20270102-02）：后端契约由 H-20270102-01 冻结；本文件只定义
// 前端所需的最小只读/决策接口 cosRuntimeAdapter 并提供本地 mock 实现（默认启用、
// 仅内存、不连真实后端、不写业务库、不调用旧的直连确认卸货写口）。
// 真实 HTTP 适配器由 01 契约合入后另接（见 cosRuntimeRemoteAdapter：默认未接入，
// 明确返回中文「尚未接后端」错误，不伪造成功）。
//
// 写动作语义全部走 Action Gate / H-23 审批链路（待 01 契约接入）：
//   - 决策「提交审批」只创建 pending 审批（真人两击，AI/系统拒绝）；
//   - 审批「批准/驳回」必须另一真人，两击确认，驳回必填原因；
//   - 回执未知只能只读对账，不盲重试；外部写不可回滚。

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

var errCosRTNotWired = errors.New("尚未接后端契约（只展示本地样例，未写任何业务数据）")

type cosRuntimeAdapter interface {
	Name() string
	// Ready 是否已接入真实后端并可供生产入口展示（mock/占位 remote 均为 false，入口默认隐藏）。
	Ready() bool
	// DefaultActor 仅用于本地 mock 样例；真实 adapter 必须返回零值，由集成壳从登录会话注入 actor。
	DefaultActor() cosRTActor
	// FilterMeta 筛选词表（城市/类型/优先级/来源/岗位/逾期）由 adapter 提供，组件不写死样例数据。
	FilterMeta() cosRTFilterMeta
	WorkItems() ([]cosRTWorkItemVM, error)
	WorkItem(id string) (*cosRTWorkItemVM, error)
	Decision(id string) (*cosRTDecisionVM, error)
	Approvals() ([]cosRTApprovalVM, error)
	Approval(id string) (*cosRTApprovalVM, error)
	Receipt(id string) (*cosRTReceiptVM, error)
	Alerts() ([]cosRTAlertVM, error)
	Dashboard() (*cosRTDashboardVM, error)
	SubmitProposal(decisionID string, actor cosRTActor) (cosRTApprovalVM, error)
	DecideApproval(approvalID, action, reason string, actor cosRTActor) (cosRTApprovalVM, *cosRTReceiptVM, error)
	ReconcileReceipt(receiptID string, actor cosRTActor) (cosRTReceiptVM, error)
	BreakerTrip(reason string, actor cosRTActor) error
	AlertAct(alertID, action, note string, actor cosRTActor) (cosRTAlertVM, *cosRTWorkItemVM, error)
	Calls() map[string]int
}

// cosRuntimeRemoteAdapter 真实后端占位（H-20270102-01 契约未合入前不接）：
// 每个动作都明确返回中文「尚未接后端契约」，避免出现假成功。
type cosRuntimeRemoteAdapter struct{}

func (cosRuntimeRemoteAdapter) Name() string             { return "remote" }
func (cosRuntimeRemoteAdapter) Ready() bool              { return false }
func (cosRuntimeRemoteAdapter) DefaultActor() cosRTActor { return cosRTActor{} }
func (cosRuntimeRemoteAdapter) FilterMeta() cosRTFilterMeta {
	return cosRTFilterMeta{}
}
func (cosRuntimeRemoteAdapter) WorkItems() ([]cosRTWorkItemVM, error) {
	return nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) WorkItem(string) (*cosRTWorkItemVM, error) {
	return nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) Decision(string) (*cosRTDecisionVM, error) {
	return nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) Approvals() ([]cosRTApprovalVM, error) {
	return nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) Approval(string) (*cosRTApprovalVM, error) {
	return nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) Receipt(string) (*cosRTReceiptVM, error) {
	return nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) Alerts() ([]cosRTAlertVM, error) {
	return nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) Dashboard() (*cosRTDashboardVM, error) {
	return nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) SubmitProposal(string, cosRTActor) (cosRTApprovalVM, error) {
	return cosRTApprovalVM{}, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) DecideApproval(string, string, string, cosRTActor) (cosRTApprovalVM, *cosRTReceiptVM, error) {
	return cosRTApprovalVM{}, nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) ReconcileReceipt(string, cosRTActor) (cosRTReceiptVM, error) {
	return cosRTReceiptVM{}, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) BreakerTrip(string, cosRTActor) error { return errCosRTNotWired }
func (cosRuntimeRemoteAdapter) AlertAct(string, string, string, cosRTActor) (cosRTAlertVM, *cosRTWorkItemVM, error) {
	return cosRTAlertVM{}, nil, errCosRTNotWired
}
func (cosRuntimeRemoteAdapter) Calls() map[string]int { return map[string]int{} }

// ---- mock adapter ----

type cosRTMockAdapter struct {
	mu            sync.Mutex
	items         []cosRTWorkItemVM
	decisions     map[string]cosRTDecisionVM
	approvals     map[string]cosRTApprovalVM
	approvalOrder []string
	receipts      map[string]cosRTReceiptVM
	alerts        []cosRTAlertVM
	fpToWI        map[string]string // 报警 fingerprint → 工作项（转工作项去重）
	dash          cosRTDashboardVM
	calls         map[string]int
}

// NewCosRTMockAdapter 创建本地只读样例适配器（纯内存、确定性、无真实租户/PII）。
func NewCosRTMockAdapter() *cosRTMockAdapter {
	m := &cosRTMockAdapter{
		decisions: map[string]cosRTDecisionVM{},
		approvals: map[string]cosRTApprovalVM{},
		receipts:  map[string]cosRTReceiptVM{},
		fpToWI:    map[string]string{},
		calls:     map[string]int{},
	}
	m.seed()
	return m
}

func (m *cosRTMockAdapter) Name() string { return "mock" }
func (m *cosRTMockAdapter) Ready() bool  { return false }
func (m *cosRTMockAdapter) DefaultActor() cosRTActor {
	return cosRTActor{UserID: "U-2001", Name: "运营负责人", Role: "owner"}
}

// FilterMeta 本地样例筛选词表（真实 adapter 由后端返回自己的元数据）。
func (m *cosRTMockAdapter) FilterMeta() cosRTFilterMeta {
	types := []cosRTOption{{Value: "", Label: "全部"}}
	for _, t := range []string{"alert", "task_exception", "unload_check", "swap_candidate", "task_change", "auto_dispatch_watch", "approval_followup", "data_quality"} {
		types = append(types, cosRTOption{Value: t, Label: cosRTTypeLabel(t)})
	}
	return cosRTFilterMeta{Groups: []cosRTFilterGroup{
		{Key: "city", Label: "城市", Options: []cosRTOption{{"", "全部"}, {"青岛", "青岛"}, {"廊坊", "廊坊"}, {"烟台", "烟台"}}},
		{Key: "type", Label: "类型", Options: types},
		{Key: "priority", Label: "优先级", Options: []cosRTOption{{"", "全部"}, {"1", "高"}, {"2", "中"}, {"3", "低"}}},
		{Key: "source", Label: "来源", Options: []cosRTOption{{"", "全部"}, {"ops_alert", "平台报警"}, {"platform_event", "平台事件"}, {"approval", "审批"}, {"chat", "对话"}, {"timer", "定时"}, {"webhook", "外部回调"}, {"breaker", "熔断"}, {"sla", "SLA 超时"}}},
		{Key: "owner", Label: "岗位", Options: []cosRTOption{{"", "全部"}, {"运营经理", "运营经理"}, {"所有者", "所有者"}}},
		{Key: "overdue", Label: "逾期", Options: []cosRTOption{{"", "全部"}, {"1", "仅超时"}}},
	}}
}

func (m *cosRTMockAdapter) bump(k string) {
	m.calls[k]++
}

func (m *cosRTMockAdapter) Calls() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]int{}
	for k, v := range m.calls {
		out[k] = v
	}
	return out
}

func cosRTCloneDiff(in []cosRTDiffRow) []cosRTDiffRow {
	if in == nil {
		return nil
	}
	out := make([]cosRTDiffRow, len(in))
	copy(out, in)
	return out
}

func cosRTCloneEvidence(in []cosRTEvidenceRef) []cosRTEvidenceRef {
	if in == nil {
		return nil
	}
	out := make([]cosRTEvidenceRef, len(in))
	for i, e := range in {
		out[i] = e
		if e.Fields != nil {
			out[i].Fields = append([]string(nil), e.Fields...)
		}
	}
	return out
}

func cosRTCloneWorkItem(w cosRTWorkItemVM) cosRTWorkItemVM {
	w.EvidenceRefs = cosRTCloneEvidence(w.EvidenceRefs)
	w.Diff = cosRTCloneDiff(w.Diff)
	if w.Timeline != nil {
		w.Timeline = append([]cosRTTimelineItem(nil), w.Timeline...)
	}
	if w.Related != nil {
		w.Related = append([]cosRTRelatedRef(nil), w.Related...)
	}
	if w.AllowedActions != nil {
		w.AllowedActions = append([]string(nil), w.AllowedActions...)
	}
	if w.Missing != nil {
		w.Missing = append([]string(nil), w.Missing...)
	}
	if w.EvidenceCount != nil {
		v := *w.EvidenceCount
		w.EvidenceCount = &v
	}
	return w
}

func cosRTCloneApproval(a cosRTApprovalVM) cosRTApprovalVM {
	a.Diff = cosRTCloneDiff(a.Diff)
	a.EvidenceRefs = cosRTCloneEvidence(a.EvidenceRefs)
	if a.ApproverCandidates != nil {
		a.ApproverCandidates = append([]string(nil), a.ApproverCandidates...)
	}
	return a
}

func cosRTCloneReceipt(r cosRTReceiptVM) cosRTReceiptVM {
	if r.Readback != nil {
		r.Readback = append([]cosRTReadbackField(nil), r.Readback...)
	}
	if r.Mismatch != nil {
		r.Mismatch = append([]string(nil), r.Mismatch...)
	}
	if r.AllowedNext != nil {
		r.AllowedNext = append([]string(nil), r.AllowedNext...)
	}
	if r.ProxyUsed != nil {
		v := *r.ProxyUsed
		r.ProxyUsed = &v
	}
	if r.ProxyRetried != nil {
		v := *r.ProxyRetried
		r.ProxyRetried = &v
	}
	if r.IdempotentReplay != nil {
		v := *r.IdempotentReplay
		r.IdempotentReplay = &v
	}
	return r
}

func cosRTCloneAlert(a cosRTAlertVM) cosRTAlertVM {
	a.EvidenceRefs = cosRTCloneEvidence(a.EvidenceRefs)
	return a
}

func (m *cosRTMockAdapter) seed() {
	evTask := cosRTEvidenceRef{
		ID: "E1", Source: "platform_live", Tool: "query_task_detail",
		Entity: "task", EntityID: "DP-20270102-0001",
		AsOf: "2027-01-02T02:10:00Z", AsOfBasis: "business_timestamp",
		Fields: []string{"status", "unloaded_at", "arrived_at"}, SnapshotHash: "sha256:e1a1…mock",
		Quote: "任务已到站停靠，状态待卸货，unloaded_at 未提供",
	}
	evDoor := cosRTEvidenceRef{
		ID: "E2", Source: "platform_snapshot", Tool: "analyze_door_frame",
		Entity: "task", EntityID: "DP-20270102-0001",
		AsOf: "2027-01-02T02:04:00Z", AsOfBasis: "business_timestamp",
		Fields: []string{"door_closed", "box_empty"}, SnapshotHash: "sha256:e2b2…mock",
		Quote: "只读画面分析：箱门关闭、箱内为空（只读分析，不等于卸货事实）",
	}
	evLedger := cosRTEvidenceRef{
		ID: "E3", Source: "tenant_ledger", Tool: "query_decision_evidence",
		Entity: "work_item", EntityID: "WI-20270102-001",
		AsOf: "2027-01-02T02:10:00Z", AsOfBasis: "business_timestamp",
		Fields: []string{"op", "decision_id"}, SnapshotHash: "sha256:e3c3…mock",
		Quote: "本租户台账：工作项已分诊，尚无审批与写记录",
	}

	cnt3 := 3
	cnt2 := 2
	cnt1 := 1
	cnt4 := 4
	m.items = []cosRTWorkItemVM{
		{
			ID: "WI-20270102-001", Type: "alert", Title: "待卸货超时：任务 DP-20270102-0001",
			Source: "ops_alert", SourceRef: "pending_unload:DP-20270102-0001",
			Status: cosRTStatusTriaged, Severity: "warning", Priority: 1, City: "青岛",
			OwnerRole: "运营经理", Assignee: "",
			SLA: cosRTSLA{DueAt: "2027-01-02T04:00:00Z"}, EvidenceCount: &cnt3, RiskLevel: "中",
			DataAsOf: "2027-01-02T02:10:00Z", DataAsOfBasis: "business_timestamp",
			AlertID: "AL-20270102-001", AlertLevel: "L2", DecisionID: "DEC-20270102-001",
			ActionID: "platform.task.confirm_unload", ApprovalID: "APV-20270102-001",
			TraceID:      "",
			Scope:        cosRTScope{Org: "运营中心", Site: "青岛站", Shift: "早班", BusinessDay: "2027-01-02"},
			Description:  "平台报警：任务到站后超过 60 分钟未确认卸货；规则已分诊并给出只读建议（不自动写）。",
			EvidenceRefs: []cosRTEvidenceRef{evTask, evDoor, evLedger},
			Diff: []cosRTDiffRow{
				{Field: "卸货状态", Before: "待卸货", After: "待执行后回读确认（尚未写入）"},
				{Field: "unloaded_at", Before: "未提供", After: "待执行后回读"},
			},
			Timeline: []cosRTTimelineItem{
				{At: "2027-01-02T01:20:00Z", Actor: "报警规则", Kind: "notice", Text: "产生待卸超时报警（阈值 60 分钟）"},
				{At: "2027-01-02T01:20:05Z", Actor: "值班规则", Kind: "status", Text: "工作项已创建并分诊到运营经理"},
				{At: "2027-01-02T02:10:00Z", Actor: "规则引擎", Kind: "decision", Text: "生成只读决策：建议提交确认卸货审批（草稿）"},
			},
			Related: []cosRTRelatedRef{
				{Kind: "task", ID: "DP-20270102-0001", Label: "任务 DP-20270102-0001", StatusZH: "待卸货"},
				{Kind: "vehicle", ID: "UVD-0003", Label: "车辆 UVD-0003", StatusZH: "运营使用"},
				{Kind: "alert", ID: "AL-20270102-001", Label: "待卸超时报警", StatusZH: "未处理"},
				{Kind: "decision", ID: "DEC-20270102-001", Label: "只读决策", StatusZH: "建议提交审批"},
				{Kind: "approval", ID: "APV-20270102-001", Label: "确认卸货审批", StatusZH: "待审批"},
			},
			AllowedActions: []string{"open_approval", "view_evidence"},
			CreatedBy:      "报警规则", CreatedAt: "2027-01-02T01:20:05Z", UpdatedAt: "2027-01-02T02:10:00Z",
		},
		{
			ID: "WI-20270102-002", Type: "unload_check", Title: "卸货确认待审批：DP-20270102-0002",
			Source: "approval", SourceRef: "APV-20270102-001",
			Status: cosRTStatusAwaitingApproval, Severity: "warning", Priority: 1, City: "青岛",
			OwnerRole: "运营经理", SLA: cosRTSLA{DueAt: "2027-01-02T03:00:00Z"}, EvidenceCount: &cnt2,
			RiskLevel: "中", DataAsOf: "2027-01-02T02:15:00Z", DataAsOfBasis: "business_timestamp",
			DecisionID: "DEC-20270102-001", ActionID: "platform.task.confirm_unload", ApprovalID: "APV-20270102-001",
			Scope:        cosRTScope{Org: "运营中心", Site: "青岛站", Shift: "早班", BusinessDay: "2027-01-02"},
			Description:  "真人已提交确认卸货审批；等待另一位有审批权限的人处理。",
			EvidenceRefs: []cosRTEvidenceRef{evTask, evLedger},
			Timeline: []cosRTTimelineItem{
				{At: "2027-01-02T02:12:00Z", Actor: "调度值班员", Kind: "notice", Text: "提交确认卸货审批申请（待审批）"},
			},
			Related: []cosRTRelatedRef{
				{Kind: "approval", ID: "APV-20270102-001", Label: "确认卸货审批", StatusZH: "待审批"},
			},
			AllowedActions: []string{"open_approval"}, CreatedBy: "调度值班员", CreatedAt: "2027-01-02T02:12:00Z", UpdatedAt: "2027-01-02T02:15:00Z",
		},
		{
			ID: "WI-20270102-003", Type: "task_change", Title: "改任务：DP-20270102-0003 改期到下午",
			Source: "chat", SourceRef: "DP-20270102-0003",
			Status: cosRTStatusExecuting, Severity: "info", Priority: 2, City: "廊坊",
			OwnerRole: "运营经理", SLA: cosRTSLA{Breached: false}, EvidenceCount: &cnt1, RiskLevel: "低",
			DataAsOf: "2027-01-02T02:18:00Z", DataAsOfBasis: "business_timestamp", ReceiptID: "RC-20270102-004",
			Scope:       cosRTScope{Org: "运营中心", Site: "廊坊站", Shift: "早班", BusinessDay: "2027-01-02"},
			Description: "改任务已进入服务端执行阶段，尚未确认成功；回执状态以服务端为准。",
			Timeline: []cosRTTimelineItem{
				{At: "2027-01-02T02:18:00Z", Actor: "执行代理", Kind: "execute", Text: "服务端执行中（未确认成功）"},
			},
			AllowedActions: []string{"view_receipt"}, CreatedBy: "运营值班员", CreatedAt: "2027-01-02T02:00:00Z", UpdatedAt: "2027-01-02T02:18:00Z",
		},
		{
			ID: "WI-20270102-004", Type: "unload_check", Title: "确定卸货：DP-20270102-0004 等待回读",
			Source: "platform_event", SourceRef: "DP-20270102-0004",
			Status: cosRTStatusVerifying, Severity: "warning", Priority: 2, City: "青岛",
			OwnerRole: "运营经理", SLA: cosRTSLA{}, EvidenceCount: &cnt2, RiskLevel: "中",
			DataAsOf: "2027-01-02T02:19:00Z", DataAsOfBasis: "business_timestamp", ReceiptID: "RC-20270102-005",
			Scope:          cosRTScope{Org: "运营中心", Site: "青岛站", Shift: "早班", BusinessDay: "2027-01-02"},
			Description:    "等待服务端回读核验（unloaded_at 与平台事件）；回读通过前不判成功。",
			AllowedActions: []string{"view_receipt"}, CreatedBy: "平台事件", CreatedAt: "2027-01-02T02:05:00Z", UpdatedAt: "2027-01-02T02:19:00Z",
		},
		{
			ID: "WI-20270102-005", Type: "alert", Title: "低电报警：车辆 UVD-0007 电量 12%",
			Source: "ops_alert", SourceRef: "low_battery:UVD-0007",
			Status: cosRTStatusEscalated, Severity: "error", Priority: 1, City: "烟台",
			OwnerRole: "运营经理", SLA: cosRTSLA{DueAt: "2027-01-02T02:00:00Z", Breached: true, EscalationLevel: 1},
			EvidenceCount: &cnt1, RiskLevel: "中", DataAsOf: "2027-01-02T01:55:00Z", DataAsOfBasis: "business_timestamp",
			AlertID: "AL-20270102-002", AlertLevel: "L1",
			Scope:          cosRTScope{Org: "运营中心", Site: "烟台站", Shift: "早班", BusinessDay: "2027-01-02"},
			Description:    "电量低于 15% 阈值，已升级到负责人；只读监督，不提供写入口。",
			AllowedActions: []string{"view_evidence"}, CreatedBy: "报警规则", CreatedAt: "2027-01-02T01:55:00Z", UpdatedAt: "2027-01-02T02:05:00Z",
		},
		{
			ID: "WI-20270102-006", Type: "alert", Title: "任务读取失败：DP-20270102-0006 待核",
			Source: "ops_alert", SourceRef: "task_error:DP-20270102-0006",
			Status: cosRTStatusFailed, Severity: "warning", Priority: 2, City: "青岛",
			OwnerRole: "运营经理", SLA: cosRTSLA{}, EvidenceCount: nil, RiskLevel: "中",
			DataAsOf: "2027-01-02T02:12:00Z", DataAsOfBasis: "fetched_at",
			AlertID: "AL-20270102-003", AlertLevel: "L1", DecisionID: "DEC-20270102-002",
			Scope:          cosRTScope{Org: "运营中心", Site: "青岛站", Shift: "早班", BusinessDay: "2027-01-02"},
			Description:    "平台任务读取失败：读不到任务数据，待核（不显示为 0）。",
			Missing:        []string{"平台任务详情（读取失败）", "到站 / 停靠时间"},
			AllowedActions: []string{"open_decision", "view_evidence"},
			CreatedBy:      "报警规则", CreatedAt: "2027-01-02T02:12:00Z", UpdatedAt: "2027-01-02T02:12:00Z",
		},
		{
			ID: "WI-20270102-007", Type: "task_change", Title: "改任务：DP-20270101-0009 已完成",
			Source: "approval", SourceRef: "APV-20270102-006",
			Status: cosRTStatusClosed, Severity: "info", Priority: 3, City: "青岛",
			OwnerRole: "运营经理", SLA: cosRTSLA{}, EvidenceCount: &cnt4, RiskLevel: "低",
			DataAsOf: "2027-01-01T09:41:30Z", DataAsOfBasis: "business_timestamp",
			ActionID: "platform.task.confirm_unload", ApprovalID: "APV-20270102-006", ReceiptID: "RC-20270102-001",
			Scope:       cosRTScope{Org: "运营中心", Site: "青岛站", Shift: "晚班", BusinessDay: "2027-01-01"},
			Description: "历史已完成样例：审批通过、服务端执行并回读通过，回执留档可查。",
			Diff: []cosRTDiffRow{
				{Field: "卸货状态", Before: "待卸货", After: "已卸货"},
				{Field: "unloaded_at", Before: "未提供", After: "2027-01-01T09:41:12Z"},
			},
			Timeline: []cosRTTimelineItem{
				{At: "2027-01-01T09:40:00Z", Actor: "调度值班员", Kind: "approval", Text: "另一位真人审批通过"},
				{At: "2027-01-01T09:41:12Z", Actor: "服务端代理", Kind: "execute", Text: "平台已受理确认卸货"},
				{At: "2027-01-01T09:41:30Z", Actor: "回读核验", Kind: "readback", Text: "回读 unloaded_at 非空、平台事件已核：已验证"},
			},
			Related: []cosRTRelatedRef{
				{Kind: "approval", ID: "APV-20270102-006", Label: "确认卸货审批", StatusZH: "已核销"},
				{Kind: "receipt", ID: "RC-20270102-001", Label: "确认卸货回执", StatusZH: "已回读"},
			},
			AllowedActions: []string{"view_receipt"}, CreatedBy: "调度值班员", CreatedAt: "2027-01-01T09:39:00Z", UpdatedAt: "2027-01-01T09:41:30Z",
		},
		{
			ID: "WI-20270102-008", Type: "unload_check", Title: "确定卸货：DP-20270102-0008 结果待核验",
			Source: "platform_event", SourceRef: "DP-20270102-0008",
			Status: cosRTStatusVerifying, Severity: "warning", Priority: 2, City: "青岛",
			OwnerRole: "运营经理", SLA: cosRTSLA{}, EvidenceCount: &cnt2, RiskLevel: "中",
			DataAsOf: "2027-01-02T02:18:30Z", DataAsOfBasis: "business_timestamp",
			ApprovalID: "APV-20270102-005", ActionID: "platform.task.confirm_unload", ReceiptID: "RC-20270102-008",
			Scope:          cosRTScope{Org: "运营中心", Site: "青岛站", Shift: "早班", BusinessDay: "2027-01-02"},
			Description:    "服务端执行结果未知，待只读对账核验；未确认成功前不显示成功。",
			EvidenceRefs:   []cosRTEvidenceRef{evTask, evLedger},
			AllowedActions: []string{"open_approval", "view_receipt"},
			CreatedBy:      "执行代理", CreatedAt: "2027-01-02T02:18:00Z", UpdatedAt: "2027-01-02T02:18:30Z",
		},
		{
			// L0 静默项：不进收件箱（只留审计痕）；守卫测试断言标题不出现。
			ID: "WI-20270102-L0", Type: "alert", Title: "L0 静默空跑记录（不进收件箱）",
			Source: "ops_alert", SourceRef: "noop:silent", Status: cosRTStatusOpen, Severity: "info", Priority: 3, City: "青岛",
			OwnerRole: "运营经理", DataAsOf: "2027-01-02T02:00:00Z", AlertID: "AL-20270102-005", AlertLevel: "L0",
		},
	}

	m.decisions["DEC-20270102-001"] = cosRTDecisionVM{
		ID: "DEC-20270102-001", WorkItemID: "WI-20270102-001", Type: "proposal", Outcome: "propose",
		Code:     "UNLOAD_EVIDENCE_SUFFICIENT",
		ReasonZH: "平台只读证据显示任务已到站停靠且货单匹配，建议提交「确认卸货」审批（当前仅草稿，未写入源端）。",
		Options: []cosRTDecisionOption{
			{Label: "提交确认卸货审批", Detail: "目标任务 DP-20270102-0001（车辆 UVD-0003，青岛站）；需另一位有权限的真人审批后由服务端执行并回读。", Recommended: true, Feasible: true},
			{Label: "继续等待 / 人工核对", Detail: "现场未确认或证据有缺口时不提交。", Feasible: true},
		},
		Rejected: []cosRTDecisionOption{
			{Label: "直接写入平台", Detail: "对话与 AI 不持写权，绕过 Action Gate 的写请求一律拒绝。", Feasible: false, BlockedReason: "不得绕过 Action Gate，也不得由 AI 代批"},
		},
		Impact:      "任务 DP-20270102-0001（青岛站，车辆 UVD-0003）；写入后回读 unloaded_at 与平台事件；影响后续排布与对账口径。",
		RuleVersion: "confirm_unload.evidence.v1", PolicyID: "platform.task.confirm_unload", SolverVersion: "unload-evidence.v1",
		AsOf: "2027-01-02T02:10:00Z", SnapshotHash: "sha256:9f2c4b7a…mock",
		EvidenceRefs: []cosRTEvidenceRef{evTask, evDoor, evLedger},
		ProposedAction: &cosRTProposedAction{
			ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
			TargetLabel:   "任务 DP-20270102-0001 · 车辆 UVD-0003 · 青岛站",
			ParamsSummary: "任务标识 DP-20270102-0001（参数由服务端只读重建，不信任模型/客户端）",
			Expected:      "写入后回读 unloaded_at 非空、平台事件出现确认卸货记录",
			OnFailure:     "回读不符即失败并熔断；外部写不可回滚，需在源平台人工核验",
			DraftOnly:     true, Wired: true, Allowed: true,
		},
		ActorKind: "rule", ActorLabel: "规则引擎（只读判定）",
		AIProvenance: "model=mock-rule · turn=mock-0001 · prompt_hash=sha256:7b1e…mock",
		Reviewer:     "待另一位真人审批", ReviewerKind: "human",
		ApprovalID: "APV-20270102-001", CreatedAt: "2027-01-02T02:10:00Z",
	}
	m.decisions["DEC-20270102-002"] = cosRTDecisionVM{
		ID: "DEC-20270102-002", WorkItemID: "WI-20270102-006", Type: "triage", Outcome: "insufficient_evidence",
		Code:     "INSUFFICIENT_EVIDENCE",
		ReasonZH: "平台任务读取失败，缺少到站与货单证据，无法给出可确认结论（不编造数字）。",
		Missing:  []string{"平台任务详情（读取失败）", "到站 / 停靠时间", "货单匹配证据"},
		Options:  nil, Rejected: nil,
		Impact:      "任务 DP-20270102-0006 结论待补；未产生任何写动作。",
		RuleVersion: "confirm_unload.evidence.v1", PolicyID: "confirm_unload.evidence",
		AsOf: "2027-01-02T02:12:00Z", EvidenceRefs: nil,
		ProposedAction: nil,
		ActorKind:      "rule", ActorLabel: "规则引擎（只读判定）", Reviewer: "",
		CreatedAt: "2027-01-02T02:12:00Z",
	}
	m.decisions["DEC-20270102-003"] = cosRTDecisionVM{
		ID: "DEC-20270102-003", WorkItemID: "WI-20270102-002", Type: "approval_outcome", Outcome: "reject",
		Code:     "SELF_APPROVAL_BLOCKED",
		ReasonZH: "申请人本人与审批人为同一人，系统拒绝自批（需另一位有审批权限的真人处理）。",
		Missing:  nil, Options: nil, Rejected: []cosRTDecisionOption{
			{Label: "自批申请", Detail: "审批人必须不同于申请人。", Feasible: false, BlockedReason: "申请人本人不可审批"},
		},
		Impact:      "确认卸货审批 APV-20270102-002 保持待审批；未产生写动作。",
		RuleVersion: "approval.policy.v1", PolicyID: "platform.task.confirm_unload",
		AsOf: "2027-01-02T02:16:00Z", EvidenceRefs: nil,
		ActorKind: "system", ActorLabel: "审批硬闸（系统）", Reviewer: "服务端硬闸", CreatedAt: "2027-01-02T02:16:00Z",
	}

	humanReq := "调度值班员"
	approvals := []cosRTApprovalVM{
		{
			ID: "APV-20270102-001", WorkItemID: "WI-20270102-001", DecisionID: "DEC-20270102-001",
			ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
			Status: "pending", RequesterID: "U-1001", RequesterName: humanReq, RequesterRole: "运营",
			RequesterKind: "human", ApproverCandidates: []string{"运营经理（岗位）", "所有者"},
			RequesterIsApprover: false,
			ExpiresAt:           "2027-01-02T03:10:00Z", TTLRemainingMs: 1500000, Expired: false,
			Limits: cosRTApprovalLimits{HasLimits: true, PerDay: 10, UsedToday: 3, Remaining: 7},
			Change: cosRTApprovalChange{
				What:          "确认任务 DP-20270102-0001 已卸货（写平台卸货确认）",
				Why:           "待卸超时报警（≥60 分钟）；平台只读证据显示已到站停靠、货单匹配 1 单",
				Whom:          "任务 DP-20270102-0001 · 车辆 UVD-0003 · 青岛站",
				WorstCase:     "若车辆实际未完成卸货，会错误记为已卸货，影响后续排任务与对账",
				Recovery:      "外部平台写不可回滚；如误写需在源平台人工修复，并保留审计与 L2 记录",
				ExternalWrite: true,
			},
			Diff: []cosRTDiffRow{
				{Field: "卸货状态", Before: "待卸货", After: "已卸货（写入后回读确认）"},
				{Field: "unloaded_at", Before: "未提供", After: "写入后回读"},
			},
			EvidenceRefs: []cosRTEvidenceRef{evTask, evDoor},
			DataAsOf:     "2027-01-02T02:10:00Z", H23State: "proposed",
			AllowedApprove: true, AllowedReject: true, CreatedAt: "2027-01-02T02:12:00Z",
		},
		{
			ID: "APV-20270102-002", WorkItemID: "WI-20270102-002", DecisionID: "DEC-20270102-003",
			ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
			Status: "pending", RequesterID: "U-2001", RequesterName: "运营负责人", RequesterRole: "所有者",
			RequesterKind: "human", ApproverCandidates: []string{"所有者"},
			RequesterIsApprover: true, ExpiresAt: "2027-01-02T03:00:00Z", TTLRemainingMs: 600000,
			Limits:       cosRTApprovalLimits{HasLimits: true, PerDay: 10, UsedToday: 4, Remaining: 6},
			Change:       cosRTApprovalChange{What: "确认卸货（自批样例）", Why: "用于验证申请人本人不可审批", Whom: "任务 DP-20270102-0002", WorstCase: "自批风险", Recovery: "外部写不可回滚", ExternalWrite: true},
			EvidenceRefs: []cosRTEvidenceRef{evTask}, DataAsOf: "2027-01-02T02:10:00Z",
			H23State: "proposed", AllowedApprove: false, AllowedReject: false,
			ServerNoteZH: "申请人本人不可审批自己的申请，需另一位有权限的人处理",
		},
		{
			ID: "APV-20270102-003", WorkItemID: "WI-20270102-002", DecisionID: "DEC-20270102-003",
			ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
			Status: "pending", RequesterID: "U-1001", RequesterName: humanReq, RequesterRole: "运营",
			RequesterKind: "human", ExpiresAt: "2027-01-02T01:00:00Z", TTLRemainingMs: 0, Expired: true,
			Limits:   cosRTApprovalLimits{HasLimits: true, PerDay: 10, UsedToday: 9, Remaining: 1},
			Change:   cosRTApprovalChange{What: "确认卸货（过期样例）", Why: "用于验证过期后禁用", Whom: "任务 DP-20270102-0002", WorstCase: "过期不可执行", Recovery: "重新提交申请", ExternalWrite: true},
			DataAsOf: "2027-01-02T00:20:00Z", H23State: "expired", AllowedApprove: true, AllowedReject: true,
		},
		{
			ID: "APV-20270102-004", WorkItemID: "WI-20270102-001", DecisionID: "DEC-20270102-001",
			ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
			Status: "pending", RequesterID: "AI-AGENT-01", RequesterName: "运营助手", RequesterRole: "AI",
			RequesterKind: "ai", ExpiresAt: "2027-01-02T03:00:00Z", TTLRemainingMs: 900000,
			Change:   cosRTApprovalChange{What: "AI 提交样例（应被拒绝）", Why: "验证 AI 不能作为申请人", Whom: "任务 DP-20270102-0001", WorstCase: "越权", Recovery: "不可执行", ExternalWrite: true},
			DataAsOf: "2027-01-02T02:10:00Z", H23State: "proposed", AllowedApprove: false, AllowedReject: false,
			ServerNoteZH: "AI/系统不能作为申请人，需由真人重新提交申请",
		},
		{
			ID: "APV-20270102-006", WorkItemID: "WI-20270102-007", DecisionID: "DEC-20270102-001",
			ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
			Status: "approved", RequesterID: "U-1001", RequesterName: humanReq, RequesterRole: "运营",
			RequesterKind: "human", DecidedBy: "U-2001", DecidedAt: "2027-01-01T09:40:00Z",
			ExpiresAt: "2027-01-01T10:10:00Z", TTLRemainingMs: 0, Expired: false,
			Change:   cosRTApprovalChange{What: "确认任务 DP-20270101-0009 已卸货", Why: "历史已完成样例", Whom: "任务 DP-20270101-0009", WorstCase: "无", Recovery: "已完成回读", ExternalWrite: true},
			DataAsOf: "2027-01-01T09:40:00Z", H23State: "confirmed", ReceiptID: "RC-20270102-001",
			AllowedApprove: false, AllowedReject: false,
		},
		{
			ID: "APV-20270102-005", WorkItemID: "WI-20270102-008", DecisionID: "DEC-20270102-001",
			ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
			Status: "approved", RequesterID: "U-1001", RequesterName: humanReq, RequesterRole: "运营",
			RequesterKind: "human", DecidedBy: "U-2001", DecidedAt: "2027-01-02T02:18:00Z",
			ExpiresAt: "2027-01-02T03:10:00Z", TTLRemainingMs: 0, Expired: false,
			Limits:       cosRTApprovalLimits{HasLimits: true, PerDay: 10, UsedToday: 4, Remaining: 6},
			Change:       cosRTApprovalChange{What: "确认任务 DP-20270102-0004 已卸货", Why: "待卸超时报警；已由另一位真人审批通过", Whom: "任务 DP-20270102-0004 · 青岛站", WorstCase: "若实际未卸货会错误记为已卸货", Recovery: "外部写不可回滚，需在源平台人工核验", ExternalWrite: true},
			EvidenceRefs: []cosRTEvidenceRef{evTask}, DataAsOf: "2027-01-02T02:10:00Z",
			H23State: "unknown_reconcile", ReceiptID: "RC-20270102-008", AllowedApprove: false, AllowedReject: false,
		},
	}
	for _, a := range approvals {
		m.approvals[a.ID] = a
		m.approvalOrder = append(m.approvalOrder, a.ID)
	}

	m.receipts["RC-20270102-001"] = cosRTReceiptVM{
		ID: "RC-20270102-001", WorkItemID: "WI-20270102-007", ApprovalID: "APV-20270102-006",
		ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
		CommandID: "CMD-H23-APV-20270102-006", TraceID: "act:mock-0001",
		IdempotencyKeyHash:      "sha256:4c1f9a7b2e8d0f31…",
		State:                   "verified",
		PlatformResponseSummary: "平台已受理：任务 DP-20270101-0009 状态已卸货（服务端代理，凭据不出服务端）",
		Readback: []cosRTReadbackField{
			{Field: "unloaded_at", Expected: "非空", Actual: "2027-01-01T09:41:12Z", Matched: true, Present: true, AsOf: "2027-01-01T09:41:30Z"},
			{Field: "status", Expected: "已卸货", Actual: "completed", Matched: true, Present: true, AsOf: "2027-01-01T09:41:30Z"},
			{Field: "平台事件", Expected: "出现确认卸货记录", Actual: "confirm_unload 1 条", Matched: true, Present: true, AsOf: "2027-01-01T09:41:30Z"},
		},
		ReadbackCheckedAt: "2027-01-01T09:41:30Z",
		ProxyUsed:         cosRTBoolPtr(true), ProxyRetried: cosRTBoolPtr(false), IdempotentReplay: cosRTBoolPtr(false),
		EventLogID: "EV-20270101-0042", DurationMs: 860,
		AllowedNext: []string{"audit", "evidence"},
		MessageZH:   "已确认 DP-20270101-0009：回读 unloaded_at 非空、平台事件已核（平台实时）",
		NextStepZH:  "已完成闭环，可在审计查看事件或查看原始证据。",
		UpdatedAt:   "2027-01-01T09:41:30Z",
	}
	m.receipts["RC-20270102-002"] = cosRTReceiptVM{
		ID: "RC-20270102-002", WorkItemID: "WI-20270102-008", ApprovalID: "APV-20270102-001",
		ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
		CommandID: "CMD-H23-APV-20270102-001", TraceID: "act:mock-0002",
		IdempotencyKeyHash:      "sha256:9d3c2b1a…",
		State:                   "unknown",
		PlatformResponseSummary: "平台响应超时：未确认写入是否成功（结果未知）",
		Readback: []cosRTReadbackField{
			{Field: "unloaded_at", Expected: "非空", Matched: false, Present: false},
			{Field: "status", Expected: "已卸货", Matched: false, Present: false},
		},
		ProxyUsed: cosRTBoolPtr(true), IdempotentReplay: cosRTBoolPtr(false),
		AllowedNext: []string{"reconcile", "manual", "audit"},
		ErrorCode:   "PLATFORM_TIMEOUT", ErrorMessageZH: "平台响应超时",
		ErrorDetail: "upstream timeout after 10s (mock)",
		MessageZH:   "结果未知，待核验：平台响应超时，未确认写入是否成功。",
		NextStepZH:  "请勿重复提交；可执行只读对账核验，或转人工核对。",
		UpdatedAt:   "2027-01-02T02:18:30Z",
	}
	m.receipts["RC-20270102-003"] = cosRTReceiptVM{
		ID: "RC-20270102-003", WorkItemID: "WI-20270102-004", ApprovalID: "APV-20270102-001",
		ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
		CommandID: "CMD-H23-APV-20270102-003", TraceID: "act:mock-0003",
		IdempotencyKeyHash:      "sha256:1a2b3c4d…",
		State:                   "mismatch",
		PlatformResponseSummary: "平台已返回受理，但回读不一致",
		Readback: []cosRTReadbackField{
			{Field: "unloaded_at", Expected: "非空", Actual: "", Matched: false, Present: false},
		},
		Mismatch:  []string{"unloaded_at 回读为空（期望非空）", "平台事件未新增确认卸货记录"},
		ProxyUsed: cosRTBoolPtr(true), IdempotentReplay: cosRTBoolPtr(false),
		EventLogID: "EV-20270102-0099", DurationMs: 1240,
		AllowedNext: []string{"manual", "audit"},
		ErrorCode:   "ACTION_READBACK_MISMATCH", ErrorMessageZH: "回读不符",
		ErrorDetail: "expected unloaded_at non-empty; got empty (mock)",
		MessageZH:   "回读不符：未记成功，已触发熔断与 L2；外部写不可回滚，请在源平台人工核验。",
		NextStepZH:  "请人工在源平台核验；不要重复提交。",
		UpdatedAt:   "2027-01-02T02:16:40Z",
	}
	m.receipts["RC-20270102-004"] = cosRTReceiptVM{
		ID: "RC-20270102-004", WorkItemID: "WI-20270102-003", ApprovalID: "",
		ActionID: "platform.task.change", ActionLabelZH: "改任务",
		CommandID: "CMD-H23-APV-20270102-004", TraceID: "act:mock-0004",
		IdempotencyKeyHash:      "sha256:5e6f7a8b…",
		State:                   "executing",
		PlatformResponseSummary: "请求已发出，等待服务端完成（未确认成功）",
		IdempotentReplay:        cosRTBoolPtr(false),
		AllowedNext:             []string{"audit"},
		MessageZH:               "服务端执行中，尚未确认成功。",
		NextStepZH:              "等待回读结果；请勿重复提交。",
		UpdatedAt:               "2027-01-02T02:18:00Z",
	}
	m.receipts["RC-20270102-005"] = cosRTReceiptVM{
		ID: "RC-20270102-005", WorkItemID: "WI-20270102-004", ApprovalID: "",
		ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
		CommandID: "CMD-H23-APV-20270102-005", TraceID: "act:mock-0005",
		IdempotencyKeyHash:      "sha256:7c8d9e0f…",
		State:                   "verifying",
		PlatformResponseSummary: "平台已受理，正在回读核验（尚未确认成功）",
		Readback: []cosRTReadbackField{
			{Field: "unloaded_at", Expected: "非空", Matched: false, Present: false},
		},
		AllowedNext: []string{"audit"},
		MessageZH:   "正在回读核验，尚未确认成功。",
		NextStepZH:  "等待回读完成后再看结论。",
		UpdatedAt:   "2027-01-02T02:19:00Z",
	}
	m.receipts["RC-20270102-006"] = cosRTReceiptVM{
		ID: "RC-20270102-006", WorkItemID: "WI-20270102-004", ApprovalID: "APV-20270102-001",
		ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
		CommandID: "CMD-H23-APV-20270102-007", TraceID: "act:mock-0006",
		IdempotencyKeyHash:      "sha256:0a1b2c3d…",
		State:                   "failed",
		PlatformResponseSummary: "平台校验拒绝（未改动源端）",
		AllowedNext:             []string{"manual", "audit"},
		ErrorCode:               "PLATFORM_REJECTED", ErrorMessageZH: "平台校验拒绝",
		ErrorDetail: "platform returned 422: task not in pending-unload state (mock)",
		MessageZH:   "失败：平台校验拒绝（未改动源端），不自动重试。",
		NextStepZH:  "核对任务状态后，如需继续请重新提案审批。",
		UpdatedAt:   "2027-01-02T02:17:00Z",
	}
	m.receipts["RC-20270102-007"] = cosRTReceiptVM{
		ID: "RC-20270102-007", WorkItemID: "WI-20270102-007", ApprovalID: "APV-20270102-006",
		ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
		CommandID: "CMD-H23-APV-20270102-006", TraceID: "act:mock-0001",
		IdempotencyKeyHash:      "sha256:4c1f9a7b2e8d0f31…",
		State:                   "verified",
		PlatformResponseSummary: "幂等重放：返回首次受理结果，未重复执行",
		Readback: []cosRTReadbackField{
			{Field: "unloaded_at", Expected: "非空", Actual: "2027-01-01T09:41:12Z", Matched: true, Present: true, AsOf: "2027-01-01T09:41:30Z"},
		},
		ProxyUsed: cosRTBoolPtr(true), IdempotentReplay: cosRTBoolPtr(true),
		EventLogID: "EV-20270101-0042", DurationMs: 32,
		AllowedNext: []string{"audit"},
		MessageZH:   "已确认（幂等重放，未重复执行）：回读 unloaded_at 非空、平台事件已核",
		NextStepZH:  "同一幂等键同参重放，没有重复写源端。",
		UpdatedAt:   "2027-01-01T09:43:00Z",
	}

	m.receipts["RC-20270102-008"] = cosRTReceiptVM{
		ID: "RC-20270102-008", WorkItemID: "WI-20270102-004", ApprovalID: "APV-20270102-005",
		ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
		CommandID: "CMD-H23-APV-20270102-005", TraceID: "act:mock-0008",
		IdempotencyKeyHash: "sha256:8e9f0a1b…",
		State:              "unknown", DurationMs: -1,
		PlatformResponseSummary: "平台响应超时：未确认写入是否成功（结果未知）",
		Readback: []cosRTReadbackField{
			{Field: "unloaded_at", Expected: "非空", Matched: false, Present: false},
			{Field: "status", Expected: "已卸货", Matched: false, Present: false},
		},
		ProxyUsed: cosRTBoolPtr(true), IdempotentReplay: cosRTBoolPtr(false),
		AllowedNext: []string{"reconcile", "manual", "audit"},
		ErrorCode:   "PLATFORM_TIMEOUT", ErrorMessageZH: "平台响应超时",
		ErrorDetail: "upstream timeout after 10s (mock)",
		MessageZH:   "结果未知，待核验：平台响应超时，未确认写入是否成功。",
		NextStepZH:  "请勿重复提交；可执行只读对账核验，或转人工核对。",
		UpdatedAt:   "2027-01-02T02:18:30Z",
	}
	m.receipts["RC-20270102-009"] = cosRTReceiptVM{
		ID: "RC-20270102-009", WorkItemID: "WI-20270102-003", ApprovalID: "",
		ActionID: "platform.task.change", ActionLabelZH: "改任务",
		CommandID: "CMD-H23-APV-20270102-009", TraceID: "act:mock-0009",
		IdempotencyKeyHash: "sha256:0c1d2e3f…",
		State:              "submitted", DurationMs: -1,
		PlatformResponseSummary: "请求已提交，等待服务端受理（尚未执行）",
		AllowedNext:             []string{"audit"},
		MessageZH:               "已提交：等待服务端执行（不代表成功）。",
		NextStepZH:              "等待服务端受理与回读；请勿重复提交。",
		UpdatedAt:               "2027-01-02T02:17:30Z",
	}
	m.alerts = []cosRTAlertVM{
		{
			ID: "AL-20270102-001", Kind: "pending_unload", Severity: "warning", Level: "L2",
			EntityType: "task", EntityID: "DP-20270102-0001", EntityName: "任务 DP-20270102-0001",
			Title: "待卸货超时：DP-20270102-0001", DedupeKey: "pending_unload:DP-20270102-0001:20270102",
			Fingerprint: "fp-pending-0001", OccurredAt: "2027-01-02T01:20:00Z", DataAsOf: "2027-01-02T02:10:00Z",
			EvidenceRefs: []cosRTEvidenceRef{evTask}, SOPRef: "SOP-UNLOAD-01",
			WhyZH:     "任务到站后超过 60 分钟未确认卸货（阈值 60 分钟）",
			OwnerRole: "运营经理", State: "open", WorkItemID: "WI-20270102-001",
			Ackable: true, Ignorable: true, Escalatable: true, Linkable: true,
		},
		{
			ID: "AL-20270102-002", Kind: "low_battery", Severity: "info", Level: "L1",
			EntityType: "vehicle", EntityID: "UVD-0007", EntityName: "车辆 UVD-0007",
			Title: "低电：车辆 UVD-0007 电量 12%", DedupeKey: "low_battery:UVD-0007:20270102T01",
			Fingerprint: "fp-battery-0007", OccurredAt: "2027-01-02T01:55:00Z", DataAsOf: "2027-01-02T01:55:00Z",
			EvidenceRefs: []cosRTEvidenceRef{{
				ID: "E1", Source: "platform_live", Tool: "query_vehicle_archive",
				Entity: "vehicle", EntityID: "UVD-0007", AsOf: "2027-01-02T01:55:00Z", AsOfBasis: "business_timestamp",
				Fields: []string{"battery_percent"}, Quote: "电量 12%（低于 15% 阈值）",
			}},
			SOPRef: "SOP-BATTERY-01", WhyZH: "电量低于 15% 阈值", OwnerRole: "运营经理",
			State: "open", WorkItemID: "WI-20270102-005", Ackable: true, Ignorable: true, Linkable: true,
		},
		{
			ID: "AL-20270102-003", Kind: "task_error", Severity: "warning", Level: "L1",
			EntityType: "task", EntityID: "DP-20270102-0006", EntityName: "任务 DP-20270102-0006",
			Title: "任务读取失败：DP-20270102-0006", DedupeKey: "task_error:DP-20270102-0006",
			Fingerprint: "fp-task-error-0006", OccurredAt: "2027-01-02T02:12:00Z", DataAsOf: "2027-01-02T02:12:00Z",
			SOPRef: "SOP-TASK-ERROR-01", WhyZH: "平台任务接口读取失败（待核）", OwnerRole: "运营经理",
			State: "open", WorkItemID: "WI-20270102-006", Ackable: true, Ignorable: false, Escalatable: true, Linkable: true,
			TaskError: true, ErrorNoteZH: "平台任务读取失败，暂无任务数据（读不到，不显示为 0）",
		},
		{
			ID: "AL-20270102-004", Kind: "breaker", Severity: "error", Level: "L2",
			EntityType: "breaker", EntityID: "h23_breaker", EntityName: "单动作代理熔断器",
			Title: "单动作代理熔断：回读不符", DedupeKey: "breaker:h23:20270102T0216",
			Fingerprint: "fp-breaker-0001", OccurredAt: "2027-01-02T02:16:40Z", DataAsOf: "2027-01-02T02:16:40Z",
			EvidenceRefs: []cosRTEvidenceRef{{
				ID: "E1", Source: "tenant_ledger", Tool: "query_action_run",
				Entity: "receipt", EntityID: "RC-20270102-003", AsOf: "2027-01-02T02:16:40Z", AsOfBasis: "business_timestamp",
				Fields: []string{"state", "mismatch"}, Quote: "回读不符已触发熔断，立即转只读",
			}},
			SOPRef: "SOP-BREAKER-01", WhyZH: "回读不符触发熔断，转只读并通知 L2；不自动重置",
			OwnerRole: "所有者", State: "open", Ackable: true, Escalatable: true,
		},
		{
			ID: "AL-20270102-005", Kind: "task_delay", Severity: "info", Level: "L0",
			EntityType: "task", EntityID: "DP-20270102-0008", EntityName: "任务 DP-20270102-0008",
			Title: "L0 静默空跑记录（仅审计可查）", DedupeKey: "noop:20270102T02",
			Fingerprint: "fp-l0-0001", OccurredAt: "2027-01-02T02:00:00Z", DataAsOf: "2027-01-02T02:00:00Z",
			WhyZH: "空跑无变化，L0 静默不进收件箱", OwnerRole: "运营经理", State: "closed",
		},
		{
			ID: "AL-20270102-006", Kind: "approval", Severity: "info", Level: "L2",
			EntityType: "approval", EntityID: "APV-20270102-001", EntityName: "确认卸货审批",
			Title: "待审批：确认卸货 DP-20270102-0001", DedupeKey: "approval:APV-20270102-001",
			Fingerprint: "fp-approval-0001", OccurredAt: "2027-01-02T02:12:00Z", DataAsOf: "2027-01-02T02:12:00Z",
			WhyZH: "真人提交确认卸货申请，等待另一位有审批权限的人处理", OwnerRole: "运营经理",
			State: "open", WorkItemID: "WI-20270102-002", Ackable: true, Linkable: true,
		},
		{
			ID: "AL-20270102-007", Kind: "task_delay", Severity: "warning", Level: "L1",
			EntityType: "task", EntityID: "DP-20270102-0008", EntityName: "任务 DP-20270102-0008",
			Title: "任务延迟：DP-20270102-0008 延迟 12 分钟", DedupeKey: "task_delay:DP-20270102-0008:20270102",
			Fingerprint: "fp-delay-0008", OccurredAt: "2027-01-02T02:08:00Z", DataAsOf: "2027-01-02T02:08:00Z",
			WhyZH: "任务延迟超过 10 分钟阈值（待转工作项跟进）", OwnerRole: "运营经理",
			State: "open", Ackable: true, Ignorable: true, Escalatable: true, Linkable: true,
		},
		{
			ID: "AL-20270102-008", Kind: "sla", Severity: "warning", Level: "L2",
			EntityType: "approval", EntityID: "APV-20270102-001", EntityName: "确认卸货审批",
			Title: "SLA 超时：确认卸货审批 APV-20270102-001", DedupeKey: "sla:approval:APV-20270102-001",
			Fingerprint: "fp-sla-0001", OccurredAt: "2027-01-02T02:15:00Z", DataAsOf: "2027-01-02T02:15:00Z",
			WhyZH: "审批首响已超过 SLA 窗口（30 分钟），等待另一位有审批权限的人处理", OwnerRole: "所有者",
			State: "open", WorkItemID: "WI-20270102-002", Ackable: true, Escalatable: true, Linkable: true,
		},
	}

	m.dash = cosRTDashboardVM{
		AsOf:            "2027-01-02T02:10:00Z",
		WithApproval:    cosRTKPIValue{Collected: false, Note: "待 H-20270102-01 度量契约采集基线"},
		WithoutApproval: cosRTKPIValue{Collected: false, Note: "待 H-20270102-01 度量契约采集基线"},
		Accuracy:        cosRTKPIValue{Collected: false, Note: "待真实 Gold Set / 样本核算"},
		SLA:             cosRTKPIValue{Collected: false, Note: "待 SLA 策略与派生统计"},
		ManualTakeover:  cosRTKPIValue{Collected: false, Note: "口径待拍板"},
		ReadbackConsist: cosRTKPIValue{Collected: false, Note: "待真实执行回读样本"},
		AuditCoverage:   cosRTKPIValue{Collected: false, Note: "待 event_log 审计查询接入（保留期/独立审计角色待拍板）"},
		CountsCollected: true, PendingApproval: 1, Executing: 1, Failed: 1, BreakerTrips: 1, BreakerAlertID: "AL-20270102-004",
		DuplicateCount: "", UnauthorizedCount: "",
		Buckets: []cosRTBucket{
			{Label: "青岛站 · 待卸超时", Total: 1, Closed: 0, Note: "样本不足（门槛 ≥200，待拍板）", Sufficient: false},
		},
		ShiftSummary: []string{
			"待审批 1 件：确认卸货 DP-20270102-0001（等待另一位有审批权限的人）",
			"执行中 1 件、待回读 1 件（尚未确认成功，以回执为准）",
			"异常 2 件：低电报警 UVD-0007、任务读取失败 DP-20270102-0006（待核）",
			"未采集指标不显示为 0；待口径采集后补基线",
		},
		NoteZH: "过渡数据源：本页为本地只读样例（未接后端聚合）；未采集指标一律「待采集」，不编造数字。",
	}
	// 报警 fingerprint → 工作项索引（去重：同一 fingerprint 的多个报警只建/关联同一工作项）。
	for _, a := range m.alerts {
		if fp := strings.TrimSpace(a.Fingerprint); fp != "" && strings.TrimSpace(a.WorkItemID) != "" {
			m.fpToWI[fp] = a.WorkItemID
		}
	}
}

func (m *cosRTMockAdapter) WorkItems() ([]cosRTWorkItemVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]cosRTWorkItemVM, 0, len(m.items))
	for _, w := range m.items {
		out = append(out, cosRTCloneWorkItem(w))
	}
	return out, nil
}

func (m *cosRTMockAdapter) WorkItem(id string) (*cosRTWorkItemVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.items {
		if w.ID == id {
			c := cosRTCloneWorkItem(w)
			return &c, nil
		}
	}
	return nil, fmt.Errorf("未找到工作项 %s（可能已关闭或不在当前租户范围）", id)
}

func (m *cosRTMockAdapter) Decision(id string) (*cosRTDecisionVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.decisions[id]
	if !ok {
		return nil, fmt.Errorf("未找到决策 %s（尚未生成结论或不在当前租户范围）", id)
	}
	c := d
	c.EvidenceRefs = cosRTCloneEvidence(d.EvidenceRefs)
	if d.Options != nil {
		c.Options = append([]cosRTDecisionOption(nil), d.Options...)
	}
	if d.Rejected != nil {
		c.Rejected = append([]cosRTDecisionOption(nil), d.Rejected...)
	}
	if d.Missing != nil {
		c.Missing = append([]string(nil), d.Missing...)
	}
	if d.ProposedAction != nil {
		pa := *d.ProposedAction
		c.ProposedAction = &pa
	}
	return &c, nil
}

func (m *cosRTMockAdapter) Approvals() ([]cosRTApprovalVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]cosRTApprovalVM, 0, len(m.approvalOrder))
	for _, id := range m.approvalOrder {
		if a, ok := m.approvals[id]; ok {
			out = append(out, cosRTCloneApproval(a))
		}
	}
	return out, nil
}

func (m *cosRTMockAdapter) Approval(id string) (*cosRTApprovalVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[id]
	if !ok {
		return nil, fmt.Errorf("未找到审批 %s（可能已结束或不在当前租户范围）", id)
	}
	c := cosRTCloneApproval(a)
	return &c, nil
}

func (m *cosRTMockAdapter) Receipt(id string) (*cosRTReceiptVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.receipts[id]
	if !ok {
		return nil, fmt.Errorf("未找到回执 %s（尚无回执或不在当前租户范围）", id)
	}
	c := cosRTCloneReceipt(r)
	return &c, nil
}

func (m *cosRTMockAdapter) Alerts() ([]cosRTAlertVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]cosRTAlertVM, 0, len(m.alerts))
	for _, a := range m.alerts {
		out = append(out, cosRTCloneAlert(a))
	}
	return out, nil
}

func (m *cosRTMockAdapter) Dashboard() (*cosRTDashboardVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.dash
	if d.Buckets != nil {
		d.Buckets = append([]cosRTBucket(nil), d.Buckets...)
	}
	if d.ShiftSummary != nil {
		d.ShiftSummary = append([]string(nil), d.ShiftSummary...)
	}
	return &d, nil
}

func (m *cosRTMockAdapter) SubmitProposal(decisionID string, actor cosRTActor) (cosRTApprovalVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bump("submit_proposal")
	if actor.Viewer || actor.PlatformDrill || !cosRTActorCanWrite(actor) {
		return cosRTApprovalVM{}, errors.New(cosRTReadonlyNote(actor))
	}
	d, ok := m.decisions[decisionID]
	if !ok {
		return cosRTApprovalVM{}, fmt.Errorf("未找到决策 %s", decisionID)
	}
	if d.ProposedAction == nil || !d.ProposedAction.DraftOnly {
		return cosRTApprovalVM{}, errors.New("当前结论没有可提交的动作草稿")
	}
	if !d.ProposedAction.Wired {
		return cosRTApprovalVM{}, errors.New("仅建议：该动作尚未接写口，未写源端")
	}
	if !d.ProposedAction.Allowed {
		note := strings.TrimSpace(d.ProposedAction.DisabledNote)
		if note == "" {
			note = "服务端未允许当前账号提交该动作"
		}
		return cosRTApprovalVM{}, errors.New(note)
	}
	if d.ApprovalID != "" {
		if a, ok := m.approvals[d.ApprovalID]; ok {
			// 同一决策已有审批：不重复创建（幂等）。
			return cosRTCloneApproval(a), nil
		}
	}
	// 已存在同动作 + 同 WorkItem 的活跃提案 → 返回已有（不重复创建）。
	for _, id := range m.approvalOrder {
		a := m.approvals[id]
		if a.WorkItemID == d.WorkItemID && a.ActionID == d.ProposedAction.ActionID &&
			(a.Status == "pending" || a.H23State == "proposed") {
			return cosRTCloneApproval(a), nil
		}
	}
	id := "APV-" + strings.TrimPrefix(decisionID, "DEC-")
	if _, exists := m.approvals[id]; exists {
		id += "-2"
	}
	ap := cosRTApprovalVM{
		ID: id, WorkItemID: d.WorkItemID, DecisionID: d.ID,
		ActionID: d.ProposedAction.ActionID, ActionLabelZH: d.ProposedAction.ActionLabelZH,
		Status: "pending", RequesterID: actor.UserID, RequesterName: actor.Name, RequesterRole: actor.Role,
		RequesterKind: "human", ApproverCandidates: []string{"运营经理（岗位）", "所有者"},
		RequesterIsApprover: false, ExpiresAt: "2027-01-02T03:10:00Z", TTLRemainingMs: 1500000,
		Limits: cosRTApprovalLimits{HasLimits: true, PerDay: 10, UsedToday: 4, Remaining: 6},
		Change: cosRTApprovalChange{
			What: d.ProposedAction.ActionLabelZH + "：" + d.ProposedAction.TargetLabel,
			Why:  d.ReasonZH, Whom: d.ProposedAction.TargetLabel,
			WorstCase:     "若证据与实际不符，可能错误变更业务状态并影响后续排布与对账",
			Recovery:      "外部平台写不可回滚；如误写需在源平台人工修复，并保留审计与 L2 记录",
			ExternalWrite: true,
		},
		Diff:         cosRTCloneDiff(d.DiffForApproval()),
		EvidenceRefs: cosRTCloneEvidence(d.EvidenceRefs),
		DataAsOf:     d.AsOf, H23State: "proposed",
		AllowedApprove: true, AllowedReject: true, CreatedAt: "2027-01-02T02:20:00Z",
	}
	m.approvals[id] = ap
	m.approvalOrder = append(m.approvalOrder, id)
	m.decisions[d.ID] = func() cosRTDecisionVM { dd := d; dd.ApprovalID = id; return dd }()
	for i := range m.items {
		if m.items[i].ID == d.WorkItemID {
			m.items[i].Status = cosRTStatusAwaitingApproval
			m.items[i].ApprovalID = id
			m.items[i].UpdatedAt = "2027-01-02T02:20:00Z"
		}
	}
	return cosRTCloneApproval(ap), nil
}

// DiffForApproval 决策 → 审批前后差异（草稿期只给可核对字段，不假定已写）。
func (d cosRTDecisionVM) DiffForApproval() []cosRTDiffRow {
	if d.ProposedAction == nil {
		return nil
	}
	if d.Type == "proposal" && strings.Contains(d.ProposedAction.ActionID, "confirm_unload") {
		return []cosRTDiffRow{
			{Field: "卸货状态", Before: "待卸货", After: "已卸货（写入后回读确认）"},
			{Field: "unloaded_at", Before: "未提供", After: "写入后回读"},
		}
	}
	return []cosRTDiffRow{{Field: "动作目标", Before: "未变更", After: d.ProposedAction.TargetLabel + "（写入后回读确认）"}}
}

func (m *cosRTMockAdapter) DecideApproval(approvalID, action, reason string, actor cosRTActor) (cosRTApprovalVM, *cosRTReceiptVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ap, ok := m.approvals[approvalID]
	if !ok {
		return cosRTApprovalVM{}, nil, fmt.Errorf("未找到审批 %s", approvalID)
	}
	if allowed, why := cosRTApprovalCanAct(actor, ap, action); !allowed {
		return cosRTApprovalVM{}, nil, errors.New(why)
	}
	if action == "reject" && strings.TrimSpace(reason) == "" {
		return cosRTApprovalVM{}, nil, errors.New("驳回必须填写中文原因")
	}
	if action != "approve" && action != "reject" {
		return cosRTApprovalVM{}, nil, errors.New("不支持的审批动作")
	}
	m.bump("decide_approval")
	now := "2027-01-02T02:20:00Z"
	ap.DecidedBy = actor.Name
	if ap.DecidedBy == "" {
		ap.DecidedBy = actor.UserID
	}
	ap.DecidedAt = now
	ap.ReasonZH = strings.TrimSpace(reason)
	ap.TTLRemainingMs = 0
	if action == "reject" {
		ap.Status = "rejected"
		ap.H23State = "rejected"
		m.approvals[approvalID] = ap
		m.updateWorkItemForApproval(ap, cosRTStatusRejected, "")
		m.bump("decide_reject")
		return cosRTCloneApproval(ap), nil, nil
	}
	// approve：服务端代理执行 + 回读（mock 返回已回读；未知分支见 reconcile）。
	ap.Status = "approved"
	ap.H23State = "confirmed"
	ap.ReceiptID = "RC-" + strings.TrimPrefix(approvalID, "APV-")
	rc := cosRTReceiptVM{
		ID: ap.ReceiptID, WorkItemID: ap.WorkItemID, ApprovalID: ap.ID,
		ActionID: ap.ActionID, ActionLabelZH: ap.ActionLabelZH,
		CommandID: "CMD-H23-" + ap.ID, TraceID: "act:mock-" + strings.TrimPrefix(ap.ID, "APV-"),
		IdempotencyKeyHash:      "sha256:5c9e2f7a…",
		State:                   "verified",
		PlatformResponseSummary: "平台已受理：" + ap.Change.Whom + "（服务端代理，凭据不出服务端）",
		Readback: []cosRTReadbackField{
			{Field: "unloaded_at", Expected: "非空", Actual: now, Matched: true, Present: true, AsOf: now},
			{Field: "平台事件", Expected: "出现确认卸货记录", Actual: "confirm_unload 1 条", Matched: true, Present: true, AsOf: now},
		},
		ReadbackCheckedAt: now,
		ProxyUsed:         cosRTBoolPtr(true), ProxyRetried: cosRTBoolPtr(false), IdempotentReplay: cosRTBoolPtr(false),
		EventLogID: "EV-20270102-0200", DurationMs: 912,
		AllowedNext: []string{"audit", "evidence"},
		MessageZH:   "已确认：" + ap.Change.Whom + "，回读 unloaded_at 非空、平台事件已核（平台实时）",
		NextStepZH:  "已完成闭环，回执已留档，可在审计查看事件。",
		UpdatedAt:   now,
	}
	ap.WriteStatus = "pending_approval"
	m.approvals[approvalID] = ap
	m.receipts[rc.ID] = rc
	m.updateWorkItemForApproval(ap, cosRTStatusClosed, rc.ID)
	m.bump("decide_approve")
	outAP := cosRTCloneApproval(ap)
	outRC := cosRTCloneReceipt(rc)
	return outAP, &outRC, nil
}

func (m *cosRTMockAdapter) updateWorkItemForApproval(ap cosRTApprovalVM, status, receiptID string) {
	for i := range m.items {
		if m.items[i].ID != ap.WorkItemID {
			continue
		}
		m.items[i].Status = status
		if receiptID != "" && (m.items[i].ReceiptID == "" || m.items[i].Type == "unload_check") {
			m.items[i].ReceiptID = receiptID
		}
		m.items[i].UpdatedAt = "2027-01-02T02:20:00Z"
	}
}

func (m *cosRTMockAdapter) ReconcileReceipt(receiptID string, actor cosRTActor) (cosRTReceiptVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bump("reconcile")
	if actor.Viewer || actor.PlatformDrill || !cosRTActorCanWrite(actor) {
		return cosRTReceiptVM{}, errors.New(cosRTReadonlyNote(actor))
	}
	rc, ok := m.receipts[receiptID]
	if !ok {
		return cosRTReceiptVM{}, fmt.Errorf("未找到回执 %s", receiptID)
	}
	if rc.State != "unknown" && rc.State != "unknown_reconcile" {
		return cosRTReceiptVM{}, errors.New("当前回执不需要对账（只有结果未知/待核验才可只读对账）")
	}
	now := "2027-01-02T02:25:00Z"
	rc.State = "verified"
	rc.Readback = []cosRTReadbackField{
		{Field: "unloaded_at", Expected: "非空", Actual: now, Matched: true, Present: true, AsOf: now},
		{Field: "平台事件", Expected: "出现确认卸货记录", Actual: "confirm_unload 1 条（只读核对）", Matched: true, Present: true, AsOf: now},
	}
	rc.ReadbackCheckedAt = now
	rc.Mismatch = nil
	rc.ErrorCode = ""
	rc.ErrorMessageZH = ""
	rc.ErrorDetail = ""
	rc.AllowedNext = []string{"audit", "evidence"}
	rc.MessageZH = "回执未知，回读证实：已确认写入（只读对账，未二次调用平台）"
	rc.NextStepZH = "已完成闭环；未重复执行，回执已留档。"
	rc.UpdatedAt = now
	rc.IdempotentReplay = cosRTBoolPtr(false)
	m.receipts[receiptID] = rc
	m.bump("reconciled_verified")
	return cosRTCloneReceipt(rc), nil
}

func (m *cosRTMockAdapter) BreakerTrip(reason string, actor cosRTActor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bump("breaker_trip")
	if actor.Viewer || actor.PlatformDrill || !cosRTActorCanWrite(actor) {
		return errors.New(cosRTReadonlyNote(actor))
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("停用/熔断必须填写原因")
	}
	m.dash.BreakerTrips++
	return nil
}

func (m *cosRTMockAdapter) AlertAct(alertID, action, note string, actor cosRTActor) (cosRTAlertVM, *cosRTWorkItemVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bump("alert_" + action)
	if actor.Viewer || actor.PlatformDrill || !cosRTActorCanWrite(actor) {
		return cosRTAlertVM{}, nil, errors.New(cosRTReadonlyNote(actor))
	}
	idx := -1
	for i := range m.alerts {
		if m.alerts[i].ID == alertID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return cosRTAlertVM{}, nil, fmt.Errorf("未找到报警 %s", alertID)
	}
	a := m.alerts[idx]
	if strings.EqualFold(a.Level, "L0") {
		return cosRTAlertVM{}, nil, errors.New("L0 静默项不进收件箱，仅审计可查")
	}
	switch action {
	case "ack":
		if a.State == "open" {
			a.State = "acked"
		}
	case "ignore":
		if strings.TrimSpace(note) == "" {
			return cosRTAlertVM{}, nil, errors.New("忽略报警必须填写原因")
		}
		a.State = "ignored"
		a.ClosedNoteZH = strings.TrimSpace(note)
		a.ClosedBy = actor.Name
	case "escalate":
		a.State = "escalated"
	case "close":
		if strings.TrimSpace(note) == "" {
			return cosRTAlertVM{}, nil, errors.New("关单必须填写结论（含证据/恢复依据）")
		}
		a.State = "closed"
		a.ClosedNoteZH = strings.TrimSpace(note)
		a.ClosedBy = actor.Name
	case "to_workitem":
		// fingerprint 去重（优先）：同一 fingerprint 的其它报警已建过工作项 → 只关联，不重复建单。
		if m.fpToWI == nil {
			m.fpToWI = map[string]string{}
		}
		if fp := strings.TrimSpace(a.Fingerprint); fp != "" && m.fpToWI[fp] != "" {
			a.WorkItemID = m.fpToWI[fp]
		}
		if strings.TrimSpace(a.WorkItemID) != "" {
			a.State = "linked"
			m.alerts[idx] = a
			for i := range m.items {
				if m.items[i].ID == a.WorkItemID {
					wi := cosRTCloneWorkItem(m.items[i])
					return cosRTCloneAlert(a), &wi, nil
				}
			}
		}
		if !a.Linkable && strings.TrimSpace(a.WorkItemID) == "" {
			return cosRTAlertVM{}, nil, errors.New("服务端未允许把该报警转为工作项")
		}
		suffix := strings.TrimPrefix(alertID, "AL-")
		id := "WI-AL-" + suffix
		if fp := strings.TrimSpace(a.Fingerprint); fp != "" {
			if _, exists := m.fpToWI[fp]; !exists {
				m.fpToWI[fp] = id
			}
		}
		cnt := 0
		if len(a.EvidenceRefs) > 0 {
			cnt = len(a.EvidenceRefs)
		}
		wi := cosRTWorkItemVM{
			ID: id, Type: "alert", Title: a.Title, Source: "ops_alert", SourceRef: a.DedupeKey,
			Status: cosRTStatusOpen, Severity: a.Severity, Priority: 2, City: "青岛",
			OwnerRole: a.OwnerRole, EvidenceCount: &cnt, DataAsOf: a.DataAsOf, DataAsOfBasis: "business_timestamp",
			AlertID: a.ID, AlertLevel: a.Level, Description: a.WhyZH,
			EvidenceRefs: cosRTCloneEvidence(a.EvidenceRefs), AllowedActions: []string{"view_evidence"},
			CreatedBy: "报警规则", CreatedAt: a.OccurredAt, UpdatedAt: a.OccurredAt,
		}
		m.items = append(m.items, wi)
		a.WorkItemID = id
		a.State = "linked"
		m.alerts[idx] = a
		out := cosRTCloneWorkItem(wi)
		return cosRTCloneAlert(a), &out, nil
	default:
		return cosRTAlertVM{}, nil, errors.New("不支持的报警动作")
	}
	m.alerts[idx] = a
	return cosRTCloneAlert(a), nil, nil
}
