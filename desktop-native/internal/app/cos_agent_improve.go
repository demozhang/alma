package app

// Agent 自主改进 v1（2026-12-30，按《运营梳理1.0》与本轮 brief 的 L3 白名单边界）：
//
// 数据源（COS 后端只读 + 本地工作项写口）：
//   GET  /v1/tenants/{t}/app-plugins/shengbao-waylink/agent-improvements
//        → 汇总（负库存/缺来源单号/工作项计数/上次巡检）+ 统一 WorkItem 行
//   POST .../agent-improvements/run
//        → 运行一次 Agent 巡检；只新增/更新/回读闭单本地工作项，不写 WayLink
//
// Agent 能自动做：扫描负库存 239 条、缺来源单号流水 81 条 → 自动建单；条件消失 → 自动闭单。
// Agent 不能自动做：改库存/期初/入库/出库、回写采购单号/批次/单价、改阈值、采购/补货、
// 改价/改账/赔付、对外承诺。所有运行写 EventLog，任务挂现有 work_items 统一表。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosAgentImproveKindCount struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type cosAgentImproveTaskSummary struct {
	Total  int                        `json:"total"`
	Open   int                        `json:"open"`
	Closed int                        `json:"closed"`
	ByKind []cosAgentImproveKindCount `json:"by_kind"`
	ByRole []cosAgentImproveKindCount `json:"by_role"`
}

type cosAgentImproveSources struct {
	NegativeInventory  int                `json:"negative_inventory"`
	NegativeByCategory map[string]int     `json:"negative_by_category"`
	NegativeByUnit     map[string]float64 `json:"negative_by_unit"`
	SnapshotMax        string             `json:"snapshot_max"`
	SourceGap          int                `json:"source_gap"`
	InboundMissing     int                `json:"inbound_missing"`
	OutboundMissing    int                `json:"outbound_missing"`
}

type cosAgentImproveLastRun struct {
	At                string `json:"at"`
	AtLabel           string `json:"at_label"`
	Trigger           string `json:"trigger"`
	Opened            int    `json:"opened"`
	Updated           int    `json:"updated"`
	Reopened          int    `json:"reopened"`
	Closed            int    `json:"closed"`
	Unchanged         int    `json:"unchanged"`
	NegativeInventory int    `json:"negative_inventory"`
	SourceGap         int    `json:"source_gap"`
}

type cosAgentImproveAgent struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Mode     string   `json:"mode"`
	AutoRun  string   `json:"auto_run"`
	CanAuto  []string `json:"can_auto"`
	NotAuto  []string `json:"not_auto"`
	Readback string   `json:"readback"`
}

type cosAgentImproveAI struct {
	RootCause          string                   `json:"root_cause"`
	Diagnosis          string                   `json:"diagnosis"`
	Evidence           []string                 `json:"evidence"`
	NextStep           string                   `json:"next_step"`
	Owner              string                   `json:"owner"`
	OwnerLabel         string                   `json:"owner_label"`
	Confidence         string                   `json:"confidence"`
	ConfidenceLabel    string                   `json:"confidence_label"`
	Priority           int                      `json:"priority"`
	CandidateSourceNo  string                   `json:"candidate_source_no"`
	CandidateSource    string                   `json:"candidate_source"`
	CandidateSourceLbl string                   `json:"candidate_source_label"`
	CandidateBasis     string                   `json:"candidate_basis"`
	RequiresHuman      bool                     `json:"requires_human"`
	AnalyzedAt         string                   `json:"analyzed_at"`
	AnalyzedLabel      string                   `json:"analyzed_label"`
	Model              string                   `json:"model"`
	EvidenceHash       string                   `json:"evidence_hash"`
	RiskNote           string                   `json:"risk_note"`
	Learning           *cosAgentImproveLearning `json:"learning"`
}

// AI 研判命中的已上线学习能力（只读后验校验）：命中驳回/人工修改模式时暂停自动调本优先级。
type cosAgentImproveLearningCapability struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Scope       string `json:"scope"`
	ScopeLabel  string `json:"scope_label"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
}

type cosAgentImproveLearningRule struct {
	SignatureLabel string `json:"signature_label"`
	ThenLabel      string `json:"then_label"`
	Support        int    `json:"support"`
}

type cosAgentImproveLearning struct {
	Capability     *cosAgentImproveLearningCapability `json:"capability"`
	SystemDecision string                             `json:"system_decision"`
	DecisionLabel  string                             `json:"decision_label"`
	MatchedRule    *cosAgentImproveLearningRule       `json:"matched_rule"`
	Guard          string                             `json:"guard"`
	GuardLabel     string                             `json:"guard_label"`
	Note           string                             `json:"note"`
}

type cosAgentImproveAIRun struct {
	At              string `json:"at"`
	AtLabel         string `json:"at_label"`
	Trigger         string `json:"trigger"`
	Processed       int    `json:"processed"`
	Analyzed        int    `json:"analyzed"`
	Failed          int    `json:"failed"`
	Rejected        int    `json:"rejected"`
	PriorityChanged int    `json:"priority_changed"`
	CandidateFound  int    `json:"candidate_found"`
	Model           string `json:"model"`
	Tokens          int    `json:"tokens"`
	DurationMs      int    `json:"duration_ms"`
}

type cosAgentImproveAISummary struct {
	Available      bool                                    `json:"available"`
	Model          string                                  `json:"model"`
	Reason         string                                  `json:"reason"`
	Message        string                                  `json:"message"`
	Open           int                                     `json:"open"`
	Analyzed       int                                     `json:"analyzed"`
	Rejected       int                                     `json:"rejected"`
	Pending        int                                     `json:"pending"`
	CandidateFound int                                     `json:"candidate_found"`
	ByConfidence   map[string]int                          `json:"by_confidence"`
	TopCauses      []cosAgentImproveCauseCount             `json:"top_causes"`
	ByKind         map[string]cosAgentImproveKindAISummary `json:"by_kind"`
	LastRun        *cosAgentImproveAIRun                   `json:"last_run"`
	Version        string                                  `json:"version"`
}

type cosAgentImproveCauseCount struct {
	Cause string `json:"cause"`
	Count int    `json:"count"`
}

// 按类型（inventory_reconcile / source_doc_missing）的 AI 覆盖与根因 Top；
// 数据来自后端 summary.ai.by_kind，只统计 open 项的最新有效研判。
type cosAgentImproveKindAISummary struct {
	Open      int                         `json:"open"`
	Analyzed  int                         `json:"analyzed"`
	Rejected  int                         `json:"rejected"`
	Pending   int                         `json:"pending"`
	TopCauses []cosAgentImproveCauseCount `json:"top_causes"`
}

// cosAgentImproveScorecard AI 研判实效记分卡（只统计真实人工反馈；无反馈时采纳率为 null，
// 不编 0；采纳后回读闭单只表时间先后，不证明因果）。
type cosAgentImproveScorecard struct {
	FeedbackTotal  int      `json:"feedback_total"`
	Accepted       int      `json:"accepted"`
	Rejected       int      `json:"rejected"`
	Edited         int      `json:"edited"`
	AdoptionRate   *float64 `json:"adoption_rate"`
	AcceptedClosed int      `json:"accepted_closed"`
	Reopened       int      `json:"reopened"`
	LearnedCases   int      `json:"learned_cases"`
	LastFeedbackAt string   `json:"last_feedback_at"`
	Note           string   `json:"note"`
}

type cosAgentImproveMemoryLine struct {
	ID           string   `json:"id"`
	Topic        string   `json:"topic"`
	TopicLabel   string   `json:"topic_label"`
	Text         string   `json:"text"`
	EvidenceRefs []string `json:"evidence_refs"`
	UpdatedAt    string   `json:"updated_at"`
	UpdatedLabel string   `json:"updated_label"`
}

type cosAgentImproveMemoryRun struct {
	At                 string `json:"at"`
	AtLabel            string `json:"at_label"`
	Op                 string `json:"op"`
	Trigger            string `json:"trigger"`
	Summary            string `json:"summary"`
	TidySummary        string `json:"tidy_summary"`
	Learned            int    `json:"learned"`
	Replaced           int    `json:"replaced"`
	Merged             int    `json:"merged"`
	Archived           int    `json:"archived"`
	OpsCount           int    `json:"ops_count"`
	RejectedOperations int    `json:"rejected_operations"`
	SignalCount        int    `json:"signal_count"`
	Model              string `json:"model"`
	Tokens             int    `json:"tokens"`
	DurationMs         int    `json:"duration_ms"`
	Undone             bool   `json:"undone"`
	UndoneRunID        string `json:"undone_run_id"`
}

type cosAgentImproveMemoryHistory struct {
	At          string `json:"at"`
	AtLabel     string `json:"at_label"`
	Op          string `json:"op"`
	Trigger     string `json:"trigger"`
	Summary     string `json:"summary"`
	TidySummary string `json:"tidy_summary"`
	Learned     int    `json:"learned"`
	Replaced    int    `json:"replaced"`
	Merged      int    `json:"merged"`
	Archived    int    `json:"archived"`
	OpsCount    int    `json:"ops_count"`
	Undone      bool   `json:"undone"`
}

type cosAgentImproveMemory struct {
	Available   bool                           `json:"available"`
	Model       string                         `json:"model"`
	Reason      string                         `json:"reason"`
	Message     string                         `json:"message"`
	ActiveCount int                            `json:"active_count"`
	CanUndo     bool                           `json:"can_undo"`
	Lines       []cosAgentImproveMemoryLine    `json:"lines"`
	LastRun     *cosAgentImproveMemoryRun      `json:"last_run"`
	History     []cosAgentImproveMemoryHistory `json:"history"`
	Caveats     []string                       `json:"caveats"`
}

type cosAgentImproveSummary struct {
	Tasks     cosAgentImproveTaskSummary `json:"tasks"`
	Sources   cosAgentImproveSources     `json:"sources"`
	LastRun   *cosAgentImproveLastRun    `json:"last_run"`
	Agent     cosAgentImproveAgent       `json:"agent"`
	AI        cosAgentImproveAISummary   `json:"ai"`
	Scorecard cosAgentImproveScorecard   `json:"scorecard"`
	Memory    cosAgentImproveMemory      `json:"memory"`
}

type cosAgentImproveRow struct {
	ID              string             `json:"id"`
	Kind            string             `json:"kind"`
	KindLabel       string             `json:"kind_label"`
	ItemID          string             `json:"item_id"`
	Title           string             `json:"title"`
	Status          string             `json:"status"`
	StatusLabel     string             `json:"status_label"`
	Priority        int                `json:"priority"`
	PriorityLabel   string             `json:"priority_label"`
	Role            string             `json:"role"`
	RoleLabel       string             `json:"role_label"`
	OpenedAt        string             `json:"opened_at"`
	OpenedLabel     string             `json:"opened_label"`
	DueAt           string             `json:"due_at"`
	DueLabel        string             `json:"due_label"`
	ClosedAt        string             `json:"closed_at"`
	ClosedLabel     string             `json:"closed_label"`
	LastSyncedAt    string             `json:"last_synced_at"`
	LastSyncedLabel string             `json:"last_synced_label"`
	LinkType        string             `json:"link_type"`
	LinkID          string             `json:"link_id"`
	LinkLabel       string             `json:"link_label"`
	NextAction      string             `json:"next_action"`
	AI              *cosAgentImproveAI `json:"ai"`
}

type cosAgentImproveResp struct {
	GeneratedAt string                 `json:"generated_at"`
	Summary     cosAgentImproveSummary `json:"summary"`
	Rows        []cosAgentImproveRow   `json:"rows"`
	Total       int                    `json:"total"`
	Limit       int                    `json:"limit"`
	Offset      int                    `json:"offset"`
	Caveats     []string               `json:"caveats"`
}

type cosAgentImproveRunResult struct {
	Opened            int                           `json:"opened"`
	Updated           int                           `json:"updated"`
	Reopened          int                           `json:"reopened"`
	Closed            int                           `json:"closed"`
	Unchanged         int                           `json:"unchanged"`
	NegativeInventory int                           `json:"negative_inventory"`
	SourceGap         int                           `json:"source_gap"`
	RanAtLabel        string                        `json:"ran_at_label"`
	AI                *cosAgentImproveAnalyzeResult `json:"ai"`
}

type cosAgentImproveRunResp struct {
	OK  bool                     `json:"ok"`
	Run cosAgentImproveRunResult `json:"run"`
}

type cosAgentImproveAnalyzeResult struct {
	Available        bool     `json:"available"`
	Reason           string   `json:"reason"`
	Message          string   `json:"message"`
	Model            string   `json:"model"`
	Processed        int      `json:"processed"`
	Analyzed         int      `json:"analyzed"`
	Rejected         int      `json:"rejected"`
	Failed           int      `json:"failed"`
	SkippedUnchanged int      `json:"skipped_unchanged"`
	ConditionGone    int      `json:"condition_gone"`
	PriorityChanged  int      `json:"priority_changed"`
	CandidateFound   int      `json:"candidate_found"`
	Tokens           int      `json:"tokens"`
	DurationMs       int      `json:"duration_ms"`
	OpenTotal        int      `json:"open_total"`
	AnalyzedTotal    int      `json:"analyzed_total"`
	RejectedTotal    int      `json:"rejected_total"`
	PendingAfter     int      `json:"pending_after"`
	Errors           []string `json:"errors"`
}

type cosAgentImproveAnalyzeResp struct {
	OK      bool                         `json:"ok"`
	Analyze cosAgentImproveAnalyzeResult `json:"analyze"`
}

type cosAgentImproveMemoryTidyResult struct {
	Available   bool   `json:"available"`
	OK          bool   `json:"ok"`
	Skipped     bool   `json:"skipped"`
	Changed     bool   `json:"changed"`
	Reason      string `json:"reason"`
	Message     string `json:"message"`
	Summary     string `json:"summary"`
	TidySummary string `json:"tidy_summary"`
	RunID       string `json:"run_id"`
	Learned     int    `json:"learned"`
	Replaced    int    `json:"replaced"`
	Merged      int    `json:"merged"`
	Archived    int    `json:"archived"`
	RejectedOps int    `json:"rejected_operations"`
	SignalCount int    `json:"signal_count"`
	MemoryCount int    `json:"memory_count"`
	Tokens      int    `json:"tokens"`
	DurationMs  int    `json:"duration_ms"`
}

type cosAgentImproveMemoryUndoResult struct {
	OK          bool   `json:"ok"`
	Undone      bool   `json:"undone"`
	Reason      string `json:"reason"`
	Message     string `json:"message"`
	RunID       string `json:"run_id"`
	MemoryCount int    `json:"memory_count"`
}

type cosAgentImproveMemoryResp struct {
	OK       bool                             `json:"ok"`
	Memory   *cosAgentImproveMemoryTidyResult `json:"memory"`
	Undo     *cosAgentImproveMemoryUndoResult `json:"undo"`
	Overview *cosAgentImproveMemory           `json:"overview"`
}

type cosAgentImproveFeedback struct {
	Created             bool   `json:"created"`
	AlreadyRecorded     bool   `json:"already_recorded"`
	WorkItemID          string `json:"work_item_id"`
	AICommentID         string `json:"ai_comment_id"`
	Decision            string `json:"decision"`
	DecisionLabel       string `json:"decision_label"`
	CaseID              string `json:"case_id"`
	LearningCaseCreated bool   `json:"learning_case_created"`
	Message             string `json:"message"`
}

type cosAgentImproveFeedbackResp struct {
	OK       bool                     `json:"ok"`
	Feedback *cosAgentImproveFeedback `json:"feedback"`
}

type cosAgentImproveState struct {
	tenant         string
	kind           string // ""=全部 / inventory_reconcile / source_doc_missing
	status         string // ""=全部 / open / closed
	openID         string // 当前打开详情的工作项 ID（列表态为空）
	data           *cosAgentImproveResp
	rows           []cosAgentImproveRow
	loading        bool
	moreLoading    bool
	running        bool
	analyzing      bool
	memoryBusy     bool
	memoryOpen     bool
	feedbackBusy   bool
	feedbackFor    string
	feedbackMsg    string
	feedbackErr    string
	feedbackEditID string // 正在填写「人工修改」说明的工作项 ID
	feedbackNote   string // 人工修改说明（edited 必填）
	aiOpen         int
	aiCovered      int
	err            string
	moreErr        string
	runErr         string
	analyzeErr     string
	memoryErr      string
	gen            int
}

var cosAgentImproveSt *cosAgentImproveState

func cosAgentImproveGet() *cosAgentImproveState {
	if cosAgentImproveSt == nil {
		cosAgentImproveSt = &cosAgentImproveState{status: "open"}
	}
	return cosAgentImproveSt
}

func (c *cosClient) cosAgentImproveList(kind, status string, limit, offset int) (*cosAgentImproveResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	vals := url.Values{}
	vals.Set("limit", strconv.Itoa(limit))
	vals.Set("offset", strconv.Itoa(offset))
	if strings.TrimSpace(kind) != "" {
		vals.Set("kind", strings.TrimSpace(kind))
	}
	if strings.TrimSpace(status) != "" {
		vals.Set("status", strings.TrimSpace(status))
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/agent-improvements?" + vals.Encode()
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
			return nil, cosErrf(404, "当前租户没有库存数据源（盛包插件专属）")
		}
		return nil, cosErrf(resp.StatusCode, "问题整理清单读取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAgentImproveResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosAgentImproveRun() (*cosAgentImproveRunResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/agent-improvements/run"
	// 巡检后会自动做首小批 AI 研判，可能超过普通 API 的 20 秒客户端超时。
	resp, err := c.doLong(http.MethodPost, path, nil, 300*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "自动巡检运行失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAgentImproveRunResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosAgentImproveAnalyze(limit int) (*cosAgentImproveAnalyzeResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit <= 0 || limit > 60 {
		limit = 12
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/agent-improvements/analyze?limit=" + strconv.Itoa(limit)
	// 单次会并发调用多批模型，走 300 秒长超时；失败时前端停止循环并显示真实错误。
	resp, err := c.doLong(http.MethodPost, path, nil, 300*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "系统分析失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAgentImproveAnalyzeResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosAgentImproveMemoryAction(action string) (*cosAgentImproveMemoryResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/agent-improvements/memory/" + action
	// 整理学习记忆需要调用模型，走 300 秒长超时。
	resp, err := c.doLong(http.MethodPost, path, nil, 300*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "学习记忆操作失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAgentImproveMemoryResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosAgentImproveFeedback(workItemID, decision, note string) (*cosAgentImproveFeedbackResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	body, _ := json.Marshal(map[string]string{"decision": decision, "note": note})
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin +
		"/agent-improvements/" + url.PathEscape(workItemID) + "/feedback"
	resp, err := c.doLong(http.MethodPost, path, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "建议反馈提交失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAgentImproveFeedbackResp
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *App) cosAgentImproveEnsure(s *cosPanel) {
	st := cosAgentImproveGet()
	if s == nil || s.client == nil || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.tenant == cur && (st.data != nil || st.err != "") {
		return
	}
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveLoad(s *cosPanel, reset bool) {
	st := cosAgentImproveGet()
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if !reset {
		if st.moreLoading || st.data == nil || len(st.rows) >= st.data.Total {
			return
		}
	}
	offset := 0
	if !reset {
		offset = len(st.rows)
	}
	st.gen++
	gen := st.gen
	kind, status := st.kind, st.status
	if reset {
		st.loading, st.err, st.moreErr = true, "", ""
		st.moreLoading = false
		st.openID = ""
		st.tenant, st.data, st.rows = cur, nil, nil
	} else {
		st.moreLoading, st.moreErr = true, ""
	}
	client := s.client
	go func() {
		d, err := client.cosAgentImproveList(kind, status, 50, offset)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			if reset {
				st.loading = false
				if err != nil {
					st.err, st.data, st.rows = err.Error(), nil, nil
					return
				}
				st.data, st.rows, st.err = d, append([]cosAgentImproveRow(nil), d.Rows...), ""
				return
			}
			st.moreLoading = false
			if err != nil {
				st.moreErr = err.Error()
				return
			}
			if d != nil {
				st.rows = append(st.rows, d.Rows...)
			}
		})
	}()
}

func (a *App) cosAgentImproveRefresh(s *cosPanel) {
	st := cosAgentImproveGet()
	st.openID = ""
	st.tenant, st.data, st.rows, st.err, st.moreErr, st.analyzeErr, st.memoryErr = "", nil, nil, "", "", "", ""
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveSetKind(s *cosPanel, kind string) {
	st := cosAgentImproveGet()
	if st.kind == kind {
		return
	}
	st.kind = kind
	st.openID = ""
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveSetStatus(s *cosPanel, status string) {
	st := cosAgentImproveGet()
	if st.status == status {
		return
	}
	st.status = status
	st.openID = ""
	st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
	a.cosAgentImproveLoad(s, true)
}

func (a *App) cosAgentImproveRunNow(s *cosPanel) {
	st := cosAgentImproveGet()
	if st.running || st.analyzing || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.running, st.runErr = true, ""
	client := s.client
	go func() {
		_, err := client.cosAgentImproveRun()
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			st.running = false
			if err != nil {
				st.runErr = err.Error()
				return
			}
			st.runErr = ""
			st.openID = ""
			st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
		})
		if err == nil {
			a.cosAgentImproveLoad(s, true)
		}
	}()
}

// cosAgentImproveAnalyzeAll 逐批调用 AI 研判直到没有未分析项（每批 12 项，最多 40 批）。
// 只触发本地研判/优先级，不改 WayLink；模型失败/输出没过证据校验时停止并如实提示。
func (a *App) cosAgentImproveAnalyzeAll(s *cosPanel) {
	st := cosAgentImproveGet()
	if st.analyzing || st.running || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.data != nil {
		st.aiOpen = st.data.Summary.AI.Open
		st.aiCovered = st.data.Summary.AI.Analyzed + st.data.Summary.AI.Rejected
	}
	st.analyzing, st.analyzeErr = true, ""
	client := s.client
	go func() {
		lastErr := ""
		for i := 0; i < 40; i++ {
			resp, err := client.cosAgentImproveAnalyze(12)
			if err != nil {
				lastErr = err.Error()
				break
			}
			if resp == nil {
				lastErr = "系统分析没有返回结果"
				break
			}
			res := resp.Analyze
			a.cosMutateState(s, func() {
				if cur2, _ := client.tenantInfo(); cur2 != cur {
					return
				}
				st.aiOpen = res.OpenTotal
				st.aiCovered = res.AnalyzedTotal + res.RejectedTotal
				if !res.Available && strings.TrimSpace(res.Message) != "" {
					st.analyzeErr = res.Message
				} else if res.Analyzed == 0 && res.Rejected == 0 && len(res.Errors) > 0 {
					st.analyzeErr = res.Errors[0]
				}
			})
			if !res.Available {
				lastErr = strings.TrimSpace(res.Message)
				break
			}
			// 没有新进展就停止：模型连续失败或输出全被证据校验拒绝时，不空转重复烧模型。
			if res.Processed == 0 || (res.Analyzed == 0 && res.Rejected == 0) {
				break
			}
			if res.PendingAfter <= 0 {
				break
			}
		}
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			st.analyzing = false
			if lastErr != "" {
				st.analyzeErr = lastErr
			}
			st.openID = ""
			st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
		})
		a.cosAgentImproveLoad(s, true)
	}()
}

// cosAgentImproveMemoryRun 整理/撤销学习记忆；只写本地 append-only 记忆，完成后重新拉列表显示结果。
func (a *App) cosAgentImproveMemoryRun(s *cosPanel, action string) {
	st := cosAgentImproveGet()
	if st.memoryBusy || st.running || st.analyzing || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.memoryBusy, st.memoryErr = true, ""
	client := s.client
	go func() {
		resp, err := client.cosAgentImproveMemoryAction(action)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			st.memoryBusy = false
			if err != nil {
				st.memoryErr = err.Error()
			} else if resp != nil {
				if action == "undo" && resp.Undo != nil && !resp.Undo.Undone {
					st.memoryErr = resp.Undo.Message
				} else if action == "tidy" && resp.Memory != nil && !resp.Memory.OK {
					st.memoryErr = resp.Memory.Message
				}
			}
			st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
		})
		a.cosAgentImproveLoad(s, true)
	}()
}

func (a *App) cosAgentImproveMemoryTidy(s *cosPanel) {
	a.cosAgentImproveMemoryRun(s, "tidy")
}

func (a *App) cosAgentImproveMemoryUndo(s *cosPanel) {
	a.cosAgentImproveMemoryRun(s, "undo")
}

// cosAgentImproveFeedbackSend 采纳/驳回 AI 研判 → 本地学习案例；不刷新列表，先在详情显示结果。
func (a *App) cosAgentImproveFeedbackSend(s *cosPanel, workItemID, decision string) {
	st := cosAgentImproveGet()
	if st.feedbackBusy || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	note := ""
	if decision == "edited" {
		note = strings.TrimSpace(st.feedbackNote)
		if note == "" {
			st.feedbackFor, st.feedbackEditID = workItemID, workItemID
			st.feedbackMsg, st.feedbackErr = "", "人工修改必须填写说明：改了什么（例如核对哪段流水/期初、把建议改成什么）"
			return
		}
	}
	st.feedbackBusy, st.feedbackFor = true, workItemID
	st.feedbackMsg, st.feedbackErr = "", ""
	kind, status := st.kind, st.status
	client := s.client
	go func() {
		resp, err := client.cosAgentImproveFeedback(workItemID, decision, note)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			st.feedbackBusy = false
			if err != nil {
				st.feedbackErr = err.Error()
				return
			}
			if resp != nil && resp.Feedback != nil {
				st.feedbackMsg = strings.TrimSpace(resp.Feedback.Message)
				if st.feedbackMsg == "" {
					st.feedbackMsg = "已记录反馈。"
				}
				if decision == "edited" && st.feedbackEditID == workItemID {
					st.feedbackEditID, st.feedbackNote = "", ""
				}
			}
		})
		if err != nil {
			return
		}
		// 反馈成功后只刷新 summary（limit=1），让返回列表时的记分卡/根因立即反映这次人工判断；
		// 不重置 openID，不影响正在看的详情。
		if d, e := client.cosAgentImproveList(kind, status, 1, 0); e == nil && d != nil {
			a.cosMutateState(s, func() {
				if cur2, _ := client.tenantInfo(); cur2 != cur {
					return
				}
				if st.data != nil {
					st.data.Summary = d.Summary
				}
			})
		}
	}()
}

func cosAgentImproveCountOfKind(list []cosAgentImproveKindCount, code string) int {
	for _, x := range list {
		if x.Code == code {
			return x.Count
		}
	}
	return 0
}

func (a *App) cosAgentImproveGoInventory(s *cosPanel, view string) {
	cosAgentImproveGet().openID = ""
	a.cosEnterSection(s, cosSecInventory)
	a.cosInventorySetView(s, view)
}

// cosAgentImproveOpenQueue 从任意待办/问题页打开「全部任务 → Agent 改进」，
// 并把筛选切到待处理 + 指定 kind（空=全部）。只清理本地筛选并发既有只读列表请求。
func (a *App) cosAgentImproveOpenQueue(s *cosPanel, kind string) {
	a.cosEnterSection(s, cosSecBoard)
	ia := cosIAGetState()
	cosIASyncTenant(ia, s)
	ia.tasksTab = "agent"
	kind = strings.TrimSpace(kind)
	st := cosAgentImproveGet()
	if st.kind != kind || st.status != "open" {
		st.kind, st.status = kind, "open"
		st.openID = ""
		st.tenant, st.data, st.rows, st.err, st.moreErr = "", nil, nil, "", ""
		a.cosAgentImproveLoad(s, true)
	}
}

// cosAgentImproveFindRow 在当前已载入的工作项里找详情行（找不到就不进详情）。
func cosAgentImproveFindRow(st *cosAgentImproveState, id string) (cosAgentImproveRow, bool) {
	if st == nil || strings.TrimSpace(id) == "" {
		return cosAgentImproveRow{}, false
	}
	for _, r := range st.rows {
		if r.ID == id {
			return r, true
		}
	}
	return cosAgentImproveRow{}, false
}

// cosAgentImproveDetailProvider 「全部任务」统一标题带的详情态提供者。
// 列表态返回 ok=false；点行后返回标题（工作项标题）、meta（类型·状态·负责人）与返回动作（清 openID）。
func cosAgentImproveDetailProvider() (cosIATaskDetail, bool) {
	st := cosAgentImproveSt
	if st == nil || strings.TrimSpace(st.openID) == "" {
		return cosIATaskDetail{}, false
	}
	r, ok := cosAgentImproveFindRow(st, st.openID)
	if !ok {
		st.openID = ""
		return cosIATaskDetail{}, false
	}
	meta := orDash(r.KindLabel) + " · " + orDash(r.StatusLabel) + " · 负责人 " + orDash(r.RoleLabel)
	return cosIATaskDetail{
		title: r.Title,
		meta:  meta,
		back: func() {
			st.openID = ""
			st.feedbackFor, st.feedbackMsg, st.feedbackErr = "", "", ""
		},
	}, true
}

func init() {
	cosIATasksDetailProviders["agent"] = cosAgentImproveDetailProvider
}

// cosAgentImproveNoticeText 提示带的一行真实摘要（不造数：全部来自本次接口返回与当前状态）。
func cosAgentImproveNoticeText(st *cosAgentImproveState) string {
	if st == nil || st.data == nil {
		return ""
	}
	d := st.data
	sm := d.Summary
	invCount := cosAgentImproveCountOfKind(sm.Tasks.ByKind, "inventory_reconcile")
	srcCount := cosAgentImproveCountOfKind(sm.Tasks.ByKind, "source_doc_missing")
	last := "上次自动巡检 尚未运行"
	if sm.LastRun != nil {
		last = fmt.Sprintf("上次自动巡检 %s（新建 %d · 更新 %d · 完成 %d）",
			orDash(sm.LastRun.AtLabel), sm.LastRun.Opened, sm.LastRun.Updated, sm.LastRun.Closed)
	}
	parts := []string{
		fmt.Sprintf("共 %d 项", sm.Tasks.Total),
		fmt.Sprintf("待处理 %d", sm.Tasks.Open),
		fmt.Sprintf("已关闭 %d", sm.Tasks.Closed),
		fmt.Sprintf("库存核账 %d", invCount),
		fmt.Sprintf("源单补录 %d", srcCount),
		fmt.Sprintf("已加载 %d / 共 %d 条", len(st.rows), d.Total),
		fmt.Sprintf("来源负库存 %d 条", sm.Sources.NegativeInventory),
		fmt.Sprintf("缺来源单号 %d 条（入库 %d / 出库 %d）",
			sm.Sources.SourceGap, sm.Sources.InboundMissing, sm.Sources.OutboundMissing),
		last,
	}
	if v := strings.TrimSpace(sm.Agent.AutoRun); v != "" {
		parts = append(parts, v)
	}
	ai := sm.AI
	switch {
	case st.analyzing:
		covered := st.aiCovered
		open := st.aiOpen
		if open == 0 {
			open = ai.Open
		}
		parts = append(parts, fmt.Sprintf("正在分析 %d / %d", covered, open))
		if ai.Model != "" {
			parts = append(parts, "分析模型 "+ai.Model)
		}
	case ai.Available:
		parts = append(parts, fmt.Sprintf("系统已分析 %d / 待处理 %d（高可信 %d · 候选单号 %d · 未过校验 %d）",
			ai.Analyzed, ai.Open, ai.ByConfidence["high"], ai.CandidateFound, ai.Rejected))
		if ai.Pending > 0 {
			parts = append(parts, fmt.Sprintf("待系统分析 %d 项", ai.Pending))
		}
		if ai.LastRun != nil && strings.TrimSpace(ai.LastRun.AtLabel) != "" {
			parts = append(parts, fmt.Sprintf("上次系统分析 %s（分析 %d · 调整优先级 %d · 丢弃 %d）",
				ai.LastRun.AtLabel, ai.LastRun.Analyzed, ai.LastRun.PriorityChanged, ai.LastRun.Rejected))
		}
	case ai.Reason != "" || ai.Message != "":
		msg := strings.TrimSpace(ai.Message)
		if msg == "" {
			msg = "未配置模型，仅显示规则清单"
		}
		parts = append(parts, "智能分析暂不可用："+cosPlainText(msg))
	}
	return strings.Join(parts, " · ")
}

func cosAgentImproveTopCauses(list []cosAgentImproveCauseCount, n int) []cosAgentImproveCauseCount {
	if n <= 0 {
		return nil
	}
	out := make([]cosAgentImproveCauseCount, 0, n)
	for _, x := range list {
		cause := strings.TrimSpace(x.Cause)
		if cause == "" || x.Count <= 0 {
			continue
		}
		out = append(out, cosAgentImproveCauseCount{Cause: cause, Count: x.Count})
		if len(out) >= n {
			break
		}
	}
	return out
}

func cosAgentImproveKindLabel(kind string) string {
	switch strings.TrimSpace(kind) {
	case "inventory_reconcile":
		return "库存核账"
	case "source_doc_missing":
		return "源单补录"
	}
	return "全部类型"
}

// cosAgentImproveRootCauseView 根据当前 kind 筛选选对口径：未筛选看全局；
// 筛选库存核账/源单补录时只用该类型的覆盖与根因（后端 summary.ai.by_kind）。
func cosAgentImproveRootCauseView(
	ai cosAgentImproveAISummary, kind string,
) (top []cosAgentImproveCauseCount, analyzed, open int, label string) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return cosAgentImproveTopCauses(ai.TopCauses, 3), ai.Analyzed, ai.Open, "全部类型"
	}
	ks, ok := ai.ByKind[kind]
	if !ok {
		return nil, 0, 0, cosAgentImproveKindLabel(kind)
	}
	return cosAgentImproveTopCauses(ks.TopCauses, 3), ks.Analyzed, ks.Open, cosAgentImproveKindLabel(kind)
}

// cosAgentImproveRootCauses 把后端已聚合的 AI 根因 Top 3 呈现为可扫读的洞察：
// 真实根因 + 条数 + AI 覆盖；按当前筛选使用全局或该类型口径，不编造分类。
func (a *App) cosAgentImproveRootCauses(c *ui.Context, p *theme.Palette, ai cosAgentImproveAISummary, kind string) {
	top, analyzed, open, label := cosAgentImproveRootCauseView(ai, kind)
	if len(top) == 0 || analyzed <= 0 {
		return
	}
	ui.Column(c).FillWidth().Shrink(0).Margin(2, 24, 4, 24).Padding(6, 8).Radius(radiusSm).
		Border(1, p.Border).Background(p.Muted.Alpha(0.18)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("常见原因前 %d 项 · %s", len(top), label)).FontSize(textXs).FontWeight(600).
				TextColor(p.Primary).Shrink(0)
			ui.Text(c, fmt.Sprintf("已分析 %d / 待处理 %d", analyzed, open)).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		for _, cause := range top {
			ui.Text(c, fmt.Sprintf("· %s · %d 项", cause.Cause, cause.Count)).
				FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

// cosAgentImproveScorecard AI 研判实效记分卡：只用真实人工反馈与回读事件，无反馈不画假比率。
func (a *App) cosAgentImproveScorecard(c *ui.Context, s *cosPanel, p *theme.Palette, sc cosAgentImproveScorecard) {
	ui.Column(c).FillWidth().Shrink(0).Margin(2, 24, 4, 24).Padding(8, 10).Radius(radiusSm).
		Border(1, p.Border).Background(p.Muted.Alpha(0.22)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "建议采纳情况").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			ui.Text(c, "只统计真实人工反馈").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			if sc.FeedbackTotal > 0 && strings.TrimSpace(sc.LastFeedbackAt) != "" {
				ui.Text(c, "最近反馈 "+cosalertsTime(sc.LastFeedbackAt)).FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0)
			}
		})
		if sc.FeedbackTotal == 0 {
			ui.Text(c, "暂时没有人工反馈，所以不显示采纳率；在详情里点「采纳建议」或「驳回」后，会记入学习案例。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		} else {
			rate := "—"
			if sc.AdoptionRate != nil {
				rate = fmt.Sprintf("%.1f%%", *sc.AdoptionRate*100)
			}
			ui.Text(c, fmt.Sprintf("人工反馈 %d · 采纳 %d · 驳回 %d · 人工修改 %d · 人工采纳率 %s",
				sc.FeedbackTotal, sc.Accepted, sc.Rejected, sc.Edited, rate)).
				FontSize(textXs).TextColor(p.Foreground).Wrap().Margin(2, 0, 0, 0)
			ui.Text(c, fmt.Sprintf("采纳后平台核对已完成 %d · 重开 %d · 进入学习案例 %d",
				sc.AcceptedClosed, sc.Reopened, sc.LearnedCases)).
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(1, 0, 0, 0)
			ui.Text(c, "统计方式：每个事项取最新一次人工反馈；采纳率 = 采纳 ÷ 全部反馈，没有反馈时不显示；采纳后是否完成只说明时间先后，不证明因果关系。").
				FontSize(textXs).TextColor(p.MutedForeground).Wrap().Margin(2, 0, 0, 0)
		}
		if s != nil {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
				if mgBtn(c.Key(s.key("agent-scorecard-learning")), p, btnOpt{
					V: btnGhost, Sm: true, Label: "学习案例与能力",
				}).Shrink(0).Tooltip("打开「分析 → 学习闭环」，查看人工反馈案例、候选能力、回放与受控上线").Clicked() {
					a.cosLearningOpenScope(s, "shengbao-waylink:agent_improvement")
				}
				ui.Text(c, "查看反馈案例、候选能力与受控上线").FontSize(textXs).
					TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
		}
	})
}

// cosAgentImproveMemoryPanel Agent 长期学习记忆（Orca Tidy-up 口径）：
// 显示条数/上次整理摘要，可展开查看经验，owner/ops 可“整理学习记忆”或“撤销上次整理”。
func (a *App) cosAgentImproveMemoryPanel(c *ui.Context, s *cosPanel, p *theme.Palette, mem cosAgentImproveMemory, canOperate bool) {
	st := cosAgentImproveGet()
	summary := fmt.Sprintf("处理经验 %d 条", mem.ActiveCount)
	if lr := mem.LastRun; lr != nil {
		switch {
		case strings.TrimSpace(lr.TidySummary) != "" && lr.Op == "memory.undo":
			summary += " · " + lr.TidySummary
		case strings.TrimSpace(lr.TidySummary) != "":
			summary += " · 上次整理：" + lr.TidySummary
		case strings.TrimSpace(lr.Summary) != "":
			summary += " · " + lr.Summary
		}
	} else if !mem.Available && strings.TrimSpace(mem.Message) != "" {
		summary += " · " + mem.Message
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(4, 24).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, summary).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).
			MaxLines(2).Wrap()
		if mem.ActiveCount > 0 {
			label := "查看经验"
			if st.memoryOpen {
				label = "收起经验"
			}
			if mgBtn(c.Key(s.key("agent-memory-view")), p, btnOpt{
				V: btnOutlineSm, Sm: true, Label: label,
			}).Shrink(0).Clicked() {
				st.memoryOpen = !st.memoryOpen
			}
		}
		if canOperate && mem.Available {
			label := "整理处理经验"
			if st.memoryBusy {
				label = "正在整理…"
			}
			if mgBtn(c.Key(s.key("agent-memory-tidy")), p, btnOpt{
				V: btnOutline, Sm: true, Label: label, Disabled: st.memoryBusy,
			}).Shrink(0).Clicked() {
				a.cosAgentImproveMemoryTidy(s)
			}
			if mem.CanUndo {
				if mgBtn(c.Key(s.key("agent-memory-undo")), p, btnOpt{
					V: btnOutline, Sm: true, Label: "撤销上次整理", Disabled: st.memoryBusy,
				}).Shrink(0).Clicked() {
					a.cosAgentImproveMemoryUndo(s)
				}
			}
		}
	})
	if st.memoryOpen && len(mem.Lines) > 0 {
		ui.Column(c).FillWidth().Shrink(0).Padding(4, 24, 6, 24).Gap(2).Children(func() {
			for _, line := range mem.Lines {
				txt := "· [" + orDash(line.TopicLabel) + "] " + cosPlainText(line.Text)
				if strings.TrimSpace(line.UpdatedLabel) != "" {
					txt += "（" + line.UpdatedLabel + "）"
				}
				ui.Text(c, txt).FontSize(textXs).TextColor(p.Foreground).Wrap()
			}
		})
	}
	if st.memoryOpen && len(mem.History) > 0 {
		ui.Column(c).FillWidth().Shrink(0).Padding(4, 24, 6, 24).Gap(2).Children(func() {
			ui.Text(c, "经验整理记录（最近 "+itoa(len(mem.History))+" 次整理/撤销）").
				FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Wrap()
			for i, h := range mem.History {
				if i >= 5 {
					break
				}
				what := strings.TrimSpace(h.TidySummary)
				if h.Undone {
					what = "撤销整理：" + what
				} else {
					what = "整理：" + orDash(what)
					if h.Learned+h.Replaced+h.Merged+h.Archived > 0 {
						what += fmt.Sprintf("（新增/更新 %d · 替换 %d · 合并 %d · 归档 %d）",
							h.Learned, h.Replaced, h.Merged, h.Archived)
					}
				}
				ui.Text(c, "· "+orDash(h.AtLabel)+" "+what).FontSize(textXs).
					TextColor(p.MutedForeground).MaxLines(2).Wrap()
			}
		})
	}
}

func (a *App) cosAgentImproveContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosAgentImproveEnsure(s)
	st := cosAgentImproveGet()
	if strings.TrimSpace(st.openID) != "" {
		if r, ok := cosAgentImproveFindRow(st, st.openID); ok {
			a.cosAgentImproveDetail(c, s, p, r)
			return
		}
		st.openID = ""
	}
	ui.Column(c.Key("cos-agent-improve")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if st.err != "" && st.data == nil {
			ui.Column(c).Padding(12, 24).Children(func() {
				cosErrLine(c, p, st.err)
				if mgBtn(c.Key(s.key("agent-improve-retry")), p, btnOpt{
					V: btnOutlineSm, Sm: true, Label: "重试",
				}).Shrink(0).Clicked() {
					a.cosAgentImproveRefresh(s)
				}
			})
			return
		}
		if st.data == nil || st.loading {
			cosLoadingLine(c, p)
			return
		}
		d := st.data
		sm := d.Summary
		invCount := cosAgentImproveCountOfKind(sm.Tasks.ByKind, "inventory_reconcile")
		srcCount := cosAgentImproveCountOfKind(sm.Tasks.ByKind, "source_doc_missing")
		canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
		// Orca RailPage 工具栏：左=状态下划线视图（真实 Tasks 计数），右=kind 筛选 + 运行巡检。
		cosOrcaToolbar(c, p, func() {
			cosOrcaViewTab(c, s, p, "agent-status-open", "待处理 "+itoa(sm.Tasks.Open), st.status == "open", func() {
				a.cosAgentImproveSetStatus(s, "open")
			})
			cosOrcaViewTab(c, s, p, "agent-status-closed", "已关闭 "+itoa(sm.Tasks.Closed), st.status == "closed", func() {
				a.cosAgentImproveSetStatus(s, "closed")
			})
			cosOrcaViewTab(c, s, p, "agent-status-all", "全部 "+itoa(sm.Tasks.Total), st.status == "", func() {
				a.cosAgentImproveSetStatus(s, "")
			})
		}, func() {
			cosOrcaChip(c, s, p, "agent-kind-all", "全部 "+itoa(sm.Tasks.Total), st.kind == "", func() {
				a.cosAgentImproveSetKind(s, "")
			})
			cosOrcaChip(c, s, p, "agent-kind-inventory", "库存核账 "+itoa(invCount), st.kind == "inventory_reconcile", func() {
				a.cosAgentImproveSetKind(s, "inventory_reconcile")
			})
			cosOrcaChip(c, s, p, "agent-kind-source", "源单补录 "+itoa(srcCount), st.kind == "source_doc_missing", func() {
				a.cosAgentImproveSetKind(s, "source_doc_missing")
			})
			if canOperate {
				if sm.AI.Available && sm.AI.Pending > 0 {
					label := fmt.Sprintf("系统分析（待 %d）", sm.AI.Pending)
					if st.analyzing {
						label = fmt.Sprintf("正在分析 %d/%d", st.aiCovered, st.aiOpen)
					}
					if mgBtn(c.Key(s.key("agent-improve-analyze")), p, btnOpt{
						V: btnOutline, Sm: true, Label: label, Disabled: st.analyzing || st.running,
					}).Shrink(0).Clicked() {
						a.cosAgentImproveAnalyzeAll(s)
					}
				} else if sm.AI.Available && sm.AI.Open > 0 && sm.AI.Pending == 0 {
					ui.Text(c, "已完成分析").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
				label := "运行自动巡检"
				if st.running {
					label = "自动巡检中…"
				}
				if mgBtn(c.Key(s.key("agent-improve-run")), p, btnOpt{
					V: btnPrimary, Sm: true, Label: label, Disabled: st.running,
				}).Shrink(0).Clicked() {
					a.cosAgentImproveRunNow(s)
				}
			} else {
				ui.Text(c, "当前账号仅可查看；运行巡检需要所有者或运营。").FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		if st.runErr != "" {
			ui.Row(c).FillWidth().Shrink(0).Padding(6, 24).Children(func() { cosErrLine(c, p, st.runErr) })
		}
		if st.analyzeErr != "" {
			ui.Row(c).FillWidth().Shrink(0).Padding(6, 24).Children(func() { cosErrLine(c, p, st.analyzeErr) })
		}
		cosOrcaNotice(c, p, cosAgentImproveNoticeText(st))
		a.cosAgentImproveRootCauses(c, p, sm.AI, st.kind)
		a.cosAgentImproveScorecard(c, s, p, sm.Scorecard)
		if sm.Memory.Available || sm.Memory.ActiveCount > 0 || sm.Memory.LastRun != nil || strings.TrimSpace(sm.Memory.Message) != "" {
			a.cosAgentImproveMemoryPanel(c, s, p, sm.Memory, canOperate)
		}
		if st.memoryErr != "" {
			ui.Row(c).FillWidth().Shrink(0).Padding(6, 24).Children(func() { cosErrLine(c, p, st.memoryErr) })
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				switch {
				case len(st.rows) == 0:
					ui.Column(c).Padding(16, 24).Children(func() {
						if sm.Tasks.Total == 0 {
							cosEmptyLine(c, p, "还没有待整理的问题；点「运行自动巡检」，或等 WayLink 同步后自动生成")
						} else {
							cosEmptyLine(c, p, "当前筛选下没有工作项")
						}
					})
				default:
					// Orca BotItemsList：不画七列表头，按优先级（高→中→低→其他→已关闭）分组；
					// 组头 28px/12px semibold muted + 计数，组内保持后端顺序。
					ui.Column(c).FillWidth().Padding(2, 16, 0, 16).Children(func() {
						for gi, g := range cosAgentImproveGroupRows(st.rows) {
							if gi > 0 {
								ui.Box(c).Height(6)
							}
							ui.Row(c).FillWidth().Shrink(0).Height(28).AlignItems(ui.Center).Gap(6).Padding(0, 8).Children(func() {
								ui.Text(c, g.Label).FontSize(cosTextMeta).FontWeight(600).
									TextColor(p.MutedForeground.Alpha(0.8)).Shrink(0).MaxLines(1)
								ui.Text(c, itoa(len(g.Items))).FontSize(cosTextMeta).FontWeight(600).
									TextColor(p.MutedForeground.Alpha(0.8)).Shrink(0).MaxLines(1)
							})
							for _, r := range g.Items {
								a.cosAgentImproveRow(c, s, p, r)
							}
						}
					})
				}
				if st.moreErr != "" {
					ui.Column(c).Padding(4, 24).Children(func() { cosErrLine(c, p, st.moreErr) })
				}
				if len(st.rows) < d.Total {
					ui.Row(c).FillWidth().Shrink(0).Padding(6, 24).AlignItems(ui.Center).Children(func() {
						if st.moreLoading {
							ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground)
						} else if mgBtn(c.Key(s.key("agent-improve-more")), p, btnOpt{
							V: btnOutlineSm, Sm: true,
							Label: fmt.Sprintf("加载更多（%d / %d）", len(st.rows), d.Total),
						}).Shrink(0).Clicked() {
							a.cosAgentImproveLoad(s, false)
						}
					})
				}
				if len(d.Caveats) > 0 {
					ui.Column(c).FillWidth().Padding(8, 24, 12, 24).Gap(2).Children(func() {
						for _, cv := range d.Caveats {
							ui.Text(c, "· "+cosPlainText(cv)).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(2).Wrap()
						}
					})
				}
			})
		})
	})
}

// cosAgentImproveDetail 工作项详情（Orca 同区域详情页：外层统一标题带负责标题/meta/返回，这里只画详情体）。
func (a *App) cosAgentImproveDetail(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAgentImproveRow) {
	ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 24).Selectable().Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				tone := ""
				if r.Status != "closed" {
					tone = "red"
				}
				cosOrcaPill(c, p, orDash(r.StatusLabel), tone)
				ui.Text(c, fmt.Sprintf("负责人 %s · 优先级 %s · 截止 %s",
					orDash(r.RoleLabel), orDash(r.PriorityLabel), orDash(r.DueLabel))).
					FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			})
			nextText := cosPlainText(strings.TrimSpace(r.NextAction))
			nextPrefix := "下一步："
			if r.AI != nil && strings.TrimSpace(r.AI.NextStep) != "" {
				nextText = cosPlainText(strings.TrimSpace(r.AI.NextStep))
				nextPrefix = "下一步（系统建议）："
			}
			if nextText != "" {
				ui.Text(c, nextPrefix+nextText).FontSize(textSm).TextColor(p.Foreground).
					Margin(8, 0, 0, 0).Wrap()
			}
			if ai := r.AI; ai != nil {
				ui.Column(c).FillWidth().Margin(10, 0, 0, 0).Gap(3).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "系统分析").FontSize(textSm).FontWeight(600).TextColor(p.Primary).
							Shrink(0)
						cosOrcaPill(c, p, "可信度 "+orDash(ai.ConfidenceLabel), "")
						meta := ""
						if ai.AnalyzedLabel != "" {
							meta = "分析于 " + ai.AnalyzedLabel
						}
						if ai.Model != "" {
							if meta != "" {
								meta += " · "
							}
							meta += "分析模型 " + ai.Model
						}
						if meta != "" {
							ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).
								Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
						}
					})
					if root := strings.TrimSpace(ai.RootCause); root != "" {
						ui.Text(c, "原因："+cosPlainText(root)).FontSize(textSm).TextColor(p.Foreground).Wrap()
					}
					if diag := strings.TrimSpace(ai.Diagnosis); diag != "" {
						ui.Text(c, "说明："+cosPlainText(diag)).FontSize(textXs).TextColor(p.Foreground).Wrap()
					}
					if len(ai.Evidence) > 0 {
						ui.Text(c, "依据（均来自当前已有数据）：").FontSize(textXs).
							TextColor(p.MutedForeground).Wrap()
						for _, ev := range ai.Evidence {
							if strings.TrimSpace(ev) == "" {
								continue
							}
							ui.Text(c, "· "+cosPlainText(ev)).FontSize(textXs).TextColor(p.Foreground).Wrap()
						}
					}
					if owner := strings.TrimSpace(ai.OwnerLabel); owner != "" {
						ui.Text(c, "系统建议负责人："+owner).FontSize(textXs).
							TextColor(p.MutedForeground).Wrap()
					}
					if cand := strings.TrimSpace(ai.CandidateSourceNo); cand != "" {
						line := "候选来源单号：" + cand + "（待人工确认"
						if src := strings.TrimSpace(ai.CandidateSourceLbl); src != "" {
							line += " · 来自" + src
						}
						line += "）"
						ui.Text(c, line).FontSize(textXs).TextColor(p.Primary).Wrap()
						if basis := strings.TrimSpace(ai.CandidateBasis); basis != "" {
							ui.Text(c, "候选依据："+basis).FontSize(textXs).
								TextColor(p.MutedForeground).Wrap()
						}
					}
					if lr := ai.Learning; lr != nil && lr.Capability != nil && strings.TrimSpace(lr.Capability.Version) != "" {
						line := fmt.Sprintf("已上线学习能力 %s %s：本次输出判定「%s」",
							orDash(lr.Capability.Name), lr.Capability.Version, orDash(lr.DecisionLabel))
						if lr.MatchedRule != nil && strings.TrimSpace(lr.MatchedRule.SignatureLabel) != "" {
							line += " · 命中「" + strings.TrimSpace(lr.MatchedRule.SignatureLabel) + "」"
							if lr.MatchedRule.Support > 0 {
								line += fmt.Sprintf("（历史人工判断 %d 条）", lr.MatchedRule.Support)
							}
						}
						if strings.TrimSpace(lr.GuardLabel) != "" {
							line += " · " + strings.TrimSpace(lr.GuardLabel)
						}
						ui.Text(c, line).FontSize(textXs).TextColor(p.Primary).Wrap()
						if note := strings.TrimSpace(lr.Note); note != "" {
							ui.Text(c, cosPlainText(note)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						}
					}
					note := strings.TrimSpace(ai.RiskNote)
					if note == "" {
						note = "系统只根据当前已有数据给出分析和建议；修改库存、期初，或回写来源单号、采购、批次，仍需人工确认和审批。"
					}
					ui.Text(c, cosPlainText(note)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				})
			}
			canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
			if canOperate && r.Status == "open" && r.AI != nil {
				st := cosAgentImproveGet()
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(10, 0, 0, 0).Children(func() {
					ui.Text(c, "这条系统建议：").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					label := "采纳建议"
					if st.feedbackBusy && st.feedbackFor == r.ID {
						label = "提交中…"
					}
					if mgBtn(c.Key(s.key("agent-ai-feedback-ok-"+r.ID)), p, btnOpt{
						V: btnOutline, Sm: true, Label: label, Disabled: st.feedbackBusy,
					}).Shrink(0).Clicked() {
						a.cosAgentImproveFeedbackSend(s, r.ID, "accepted")
					}
					if mgBtn(c.Key(s.key("agent-ai-feedback-no-"+r.ID)), p, btnOpt{
						V: btnOutline, Sm: true, Label: "驳回", Disabled: st.feedbackBusy,
					}).Shrink(0).Clicked() {
						a.cosAgentImproveFeedbackSend(s, r.ID, "rejected")
					}
					if mgBtn(c.Key(s.key("agent-ai-feedback-edit-"+r.ID)), p, btnOpt{
						V: btnOutline, Sm: true, Label: "人工修改", Disabled: st.feedbackBusy,
					}).Shrink(0).Clicked() {
						if st.feedbackEditID != r.ID {
							st.feedbackNote = ""
						}
						st.feedbackFor, st.feedbackEditID = r.ID, r.ID
						st.feedbackMsg, st.feedbackErr = "", ""
					}
				})
				if st.feedbackEditID == r.ID {
					ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Gap(4).Children(func() {
						ui.Text(c, "改了什么（必填）").FontSize(textXs).FontWeight(600).
							TextColor(p.Foreground)
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.TextInput(c.Key(s.key("agent-ai-feedback-note-"+r.ID)), &st.feedbackNote).
								Grow(1).MinWidth(0).Placeholder("写清怎么改：核对哪些流水/期初/单据，或把建议改成什么")
							if mgBtn(c.Key(s.key("agent-ai-feedback-edit-submit-"+r.ID)), p, btnOpt{
								V: btnPrimary, Sm: true, Label: "提交人工修改",
								Disabled: st.feedbackBusy || strings.TrimSpace(st.feedbackNote) == "",
							}).Shrink(0).Clicked() {
								a.cosAgentImproveFeedbackSend(s, r.ID, "edited")
							}
							if mgBtn(c.Key(s.key("agent-ai-feedback-edit-cancel-"+r.ID)), p, btnOpt{
								V: btnGhost, Sm: true, Label: "取消",
							}).Shrink(0).Clicked() {
								st.feedbackEditID, st.feedbackNote = "", ""
								st.feedbackErr = ""
							}
						})
						ui.Text(c, "人工修改会作为人工判断记入学习案例（不会改动系统原来的分析，也不会改库存或来源单号）；后续以平台核对结果判断是否完成。").
							FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					})
				}
				if st.feedbackFor == r.ID && st.feedbackMsg != "" {
					ui.Text(c, st.feedbackMsg).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(4, 0, 0, 0).Wrap()
				}
				if st.feedbackFor == r.ID && st.feedbackErr != "" {
					ui.Text(c, st.feedbackErr).FontSize(textXs).TextColor(p.Destructive).
						Margin(4, 0, 0, 0).Wrap()
				}
			}
			if strings.TrimSpace(r.LinkLabel) != "" {
				ui.Text(c, r.LinkLabel).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(6, 0, 0, 0).Wrap()
			}
			timeText := "系统建单 " + orDash(r.OpenedLabel) + " · 最后巡检 " + orDash(r.LastSyncedLabel)
			if r.Status == "closed" {
				timeText += " · 完成 " + orDash(r.ClosedLabel)
			}
			ui.Text(c, timeText).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(6, 0, 0, 0).Wrap()
			detailLine := func(label, val string) {
				if strings.TrimSpace(val) == "" {
					return
				}
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(72)
					ui.Text(c, val).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				})
			}
			detailLine("类型", r.KindLabel)
			detailLine("工作项", r.ID)
			detailLine("对象", r.ItemID)
			if strings.TrimSpace(r.LinkType) != "" || strings.TrimSpace(r.LinkID) != "" {
				detailLine("关联", strings.TrimSpace(r.LinkType)+" · "+strings.TrimSpace(r.LinkID))
			}
			if r.Status == "open" {
				label, view := "去库存核账", "reconcile"
				if r.Kind == "source_doc_missing" {
					label, view = "去库存流水", "movement"
				}
				if mgBtn(c.Key(s.key("agent-improve-go-"+r.ID)), p, btnOpt{
					V: btnOutline, Sm: true, Label: label,
				}).Shrink(0).AlignSelf(ui.Start).Margin(10, 0, 0, 0).Clicked() {
					a.cosAgentImproveGoInventory(s, view)
				}
			}
		})
	})
}

// cosAgentImproveAILine 列表行第二行：AI 根因 + 置信度 + 候选单号（如有）。无 AI 返回空。
func cosAgentImproveAILine(r cosAgentImproveRow) string {
	if r.AI == nil {
		return ""
	}
	root := strings.TrimSpace(r.AI.RootCause)
	if root == "" {
		return ""
	}
	line := "系统分析的原因：" + cosPlainText(root)
	if c := strings.TrimSpace(r.AI.ConfidenceLabel); c != "" {
		line += " · 可信度 " + c
	}
	if cand := strings.TrimSpace(r.AI.CandidateSourceNo); cand != "" {
		line += " · 候选单号 " + cand + "（待人工确认）"
	}
	return line
}

// cosAgentImproveNext AI 研判存在时下一步优先显示 AI 建议（带「AI：」前缀，便于与规则兜底区分）。
func cosAgentImproveNext(r cosAgentImproveRow) string {
	if r.AI != nil && strings.TrimSpace(r.AI.NextStep) != "" {
		return "系统建议：" + cosPlainText(strings.TrimSpace(r.AI.NextStep))
	}
	return cosPlainText(r.NextAction)
}

type cosAgentImproveRowGroup struct {
	Label string
	Items []cosAgentImproveRow
}

// cosAgentImproveGroupRows 按 Orca BotItemsList 的分组口径：未关闭按优先级（高→中→低→其他），
// 已关闭归一「已关闭」放最后；组内保持后端顺序，不重排不丢行。
func cosAgentImproveGroupRows(list []cosAgentImproveRow) []cosAgentImproveRowGroup {
	by := make(map[string][]cosAgentImproveRow, 5)
	for _, r := range list {
		key := "已关闭"
		if strings.TrimSpace(r.Status) != "closed" {
			switch strings.TrimSpace(r.PriorityLabel) {
			case "高":
				key = "高优先级"
			case "中":
				key = "中优先级"
			case "低":
				key = "低优先级"
			default:
				key = "其他"
			}
		}
		by[key] = append(by[key], r)
	}
	out := make([]cosAgentImproveRowGroup, 0, len(by))
	for _, key := range []string{"高优先级", "中优先级", "低优先级", "其他", "已关闭"} {
		if items := by[key]; len(items) > 0 {
			out = append(out, cosAgentImproveRowGroup{Label: key, Items: items})
		}
	}
	return out
}

// cosAgentImprovePriorityGlyph 优先级/关闭状态图标（Orca BotItemStatusIcon 语义）：
// 高=橙点、中=黄半环、低=灰半环、已关闭=绿圆勾。
func cosAgentImprovePriorityGlyph(c *ui.Context, p *theme.Palette, r cosAgentImproveRow) {
	if strings.TrimSpace(r.Status) == "closed" {
		ui.Icon(c, cosTasksGlyphCheck).Size(11, 11).TextColor(cosIndGreen(p)).Shrink(0)
		return
	}
	switch strings.TrimSpace(r.PriorityLabel) {
	case "高":
		ui.Box(c).Width(10).Height(10).Radius(5).Background(cosWBOrangeInk(p)).Shrink(0)
	case "中":
		ui.Icon(c, cosTasksGlyphWorking).Size(11, 11).TextColor(cvIndAmber(p)).Shrink(0)
	default:
		ui.Icon(c, cosTasksGlyphWaiting).Size(11, 11).TextColor(p.MutedForeground).Shrink(0)
	}
}

func cosAgentImproveRowMeta(r cosAgentImproveRow) string {
	parts := make([]string, 0, 3)
	if v := strings.TrimSpace(r.RoleLabel); v != "" {
		parts = append(parts, "负责人 "+v)
	}
	if v := strings.TrimSpace(r.PriorityLabel); v != "" {
		parts = append(parts, "优先级 "+v)
	}
	if strings.TrimSpace(r.Status) == "closed" {
		parts = append(parts, "已关闭")
	} else if v := strings.TrimSpace(r.StatusLabel); v != "" {
		parts = append(parts, v)
	}
	return strings.Join(parts, " · ")
}

func cosAgentImproveRowNext(r cosAgentImproveRow) string {
	next := strings.TrimSpace(cosAgentImproveNext(r))
	if next == "" {
		return ""
	}
	if strings.HasPrefix(next, "下一步：") {
		return next
	}
	if strings.HasPrefix(next, "系统建议：") {
		return "下一步（系统建议）：" + strings.TrimPrefix(next, "系统建议：")
	}
	return "下一步：" + next
}

// cosAgentImproveRow Orca BotItemRow 式行：状态/优先级图标 + 12px muted 类型列 +
// 13px 标题 + 右侧截止/关闭时间 + 下方 AI 根因/关联建议 + 负责人/优先级/状态 + 下一步。
// 不再用七列表格把标题和下一步挤成一两个字；整行可点进入详情。
func (a *App) cosAgentImproveRow(c *ui.Context, s *cosPanel, p *theme.Palette, r cosAgentImproveRow) {
	st := cosAgentImproveGet()
	title := strings.TrimSpace(r.Title)
	if title == "" {
		title = orDash(r.ID)
	}
	b := ui.ButtonBase(c.Key(s.key("agent-improve-"+r.ID))).FillWidth().Shrink(0).Radius(4).
		Padding(5, 8).Margin(0, 0, 1, 0).AlignItems(ui.Start).Label(title)
	if st.openID == r.ID {
		b.Background(p.Muted.Alpha(0.55))
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
			ui.Row(c).Width(16).Height(20).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				cosAgentImprovePriorityGlyph(c, p, r)
			})
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, orDash(r.KindLabel)).Width(52).Shrink(0).FontSize(textXs).
						TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
					ui.Text(c, title).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					if strings.TrimSpace(r.Status) == "closed" {
						if due := strings.TrimSpace(r.ClosedLabel); due != "" {
							ui.Text(c, "关闭 "+due).Shrink(0).FontSize(textXs).
								TextColor(p.MutedForeground).MaxLines(1)
						}
					} else if due := strings.TrimSpace(r.DueLabel); due != "" {
						ui.Text(c, "截止 "+due).Shrink(0).FontSize(textXs).
							TextColor(p.MutedForeground).MaxLines(1)
					}
				})
				if aiLine := cosAgentImproveAILine(r); aiLine != "" {
					ui.Text(c, aiLine).FontSize(textXs).TextColor(p.Primary).
						MaxLines(1).Ellipsis("…").Margin(1, 0, 0, 0)
				} else if link := strings.TrimSpace(r.LinkLabel); link != "" {
					ui.Text(c, link).FontSize(textXs).TextColor(p.MutedForeground).
						MaxLines(1).Ellipsis("…").Margin(1, 0, 0, 0)
				}
				if meta := cosAgentImproveRowMeta(r); meta != "" {
					ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).
						MaxLines(1).Ellipsis("…").Margin(1, 0, 0, 0)
				}
				if next := cosAgentImproveRowNext(r); next != "" {
					ui.Text(c, next).FontSize(textXs).TextColor(p.MutedForeground).
						MaxLines(2).Wrap().Margin(1, 0, 0, 0)
				}
			})
		})
	})
	if b.Clicked() {
		if st.openID != r.ID {
			st.feedbackFor, st.feedbackMsg, st.feedbackErr = "", "", ""
			st.feedbackEditID, st.feedbackNote = "", ""
		}
		st.openID = r.ID
	}
}
