package app

// 无人车「巡检」入口（2026-12-31 P0）：
//   GET  /v1/tenants/{t}/agent/proactive/runs?limit=10  规则巡检历史（只读）
//   POST /v1/tenants/{t}/agent/proactive/runs            立即规则巡检（owner/ops；只生成本地待确认草稿，不写平台）
//   GET  /v1/tenants/{t}/agent/proactive/plans?limit=10  AI 只读摘要历史
//   POST /v1/tenants/{t}/agent/proactive/plans           AI 只读摘要（owner/ops；点击才调用模型，只读工具）
//
// 失败/未核实要显示真实错误，不把失败 run 的 0 计数当成「0 异常」。
// 技术详情走既有折叠组件（cosHumanTechFold），不展示原始 prompt/密钥。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecPatrol = "patrol"

// cosINavPatrol 巡检图标（扫描框 + 对勾，与 UVD 导航同描边风格）。
var cosINavPatrol = lucide(`<path d="M3 7V5a2 2 0 0 1 2-2h2"/><path d="M17 3h2a2 2 0 0 1 2 2v2"/><path d="M21 17v2a2 2 0 0 1-2 2h-2"/><path d="M7 21H5a2 2 0 0 1-2-2v-2"/><path d="m9 12 2 2 4-4"/>`)

// 超时：后端规则巡检最长 180s、模型规划最长 90s；前端留一点余量，避免提前断开仍在后台执行的任务。
const (
	cosPatrolRunTimeoutDefault  = 200 * time.Second
	cosPatrolPlanTimeoutDefault = 120 * time.Second
)

// 变量而非常量：定向测试可缩短超时验证真实中断（生产仍用上面的默认值）。
var (
	cosPatrolRunTimeout  = cosPatrolRunTimeoutDefault
	cosPatrolPlanTimeout = cosPatrolPlanTimeoutDefault
)

// ---- 客户端（只读 GET + owner/ops 触发的 POST）----

func (c *cosClient) cosPatrolRunsFor(tenant string) ([]cosProactiveRun, error) {
	var out struct {
		Items []cosProactiveRun `json:"items"`
	}
	if err := c.cosSysGetJSON(tenant, "/agent/proactive/runs?limit=10", &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *cosClient) cosPatrolPlansFor(tenant string) ([]cosProactivePlan, error) {
	var out struct {
		Items []cosProactivePlan `json:"items"`
	}
	if err := c.cosSysGetJSON(tenant, "/agent/proactive/plans?limit=10", &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *cosClient) cosPatrolRunNowFor(tenant string) (*cosProactiveRun, error) {
	var out struct {
		OK  bool             `json:"ok"`
		Run *cosProactiveRun `json:"run"`
	}
	if err := c.cosPluginPostJSONFor(tenant, "/agent/proactive/runs", map[string]any{}, &out, cosPatrolRunTimeout); err != nil {
		return nil, err
	}
	if out.Run == nil {
		return nil, fmt.Errorf("巡检接口未返回 run")
	}
	return out.Run, nil
}

func (c *cosClient) cosPatrolPlanNowFor(tenant string) (*cosProactivePlan, error) {
	var out struct {
		OK   bool              `json:"ok"`
		Plan *cosProactivePlan `json:"plan"`
	}
	if err := c.cosPluginPostJSONFor(tenant, "/agent/proactive/plans", map[string]any{}, &out, cosPatrolPlanTimeout); err != nil {
		return nil, err
	}
	if out.Plan == nil {
		return nil, fmt.Errorf("AI 摘要接口未返回 plan")
	}
	return out.Plan, nil
}

// ---- 状态与拉取 ----

type cosProactivePlanStep struct {
	Seq         int    `json:"seq"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	ResultChars int    `json:"result_chars"`
}

type cosProactivePlan struct {
	ID            string                 `json:"id"`
	Trigger       string                 `json:"trigger"`
	ControlledBy  string                 `json:"controlled_by"`
	Goal          string                 `json:"goal"`
	Status        string                 `json:"status"`
	Error         string                 `json:"error"`
	Text          string                 `json:"text"`
	Steps         []cosProactivePlanStep `json:"steps"`
	EvidenceCount int                    `json:"evidence_count"`
	DurationMs    *int64                 `json:"duration_ms"`
	CreatedAt     string                 `json:"created_at"`
	FinishedAt    string                 `json:"finished_at"`
}

type cosPatrolState struct {
	tenant        string
	loading       bool
	loaded        bool
	runs          []cosProactiveRun
	runsErr       string
	plans         []cosProactivePlan
	plansErr      string
	busy          string // "run" | "plan"
	actionErr     string
	actionNote    string
	showAllDrafts bool
	// 步骤详情：showStepDetails=用户主动展开；hideStepDetails=用户主动收起（覆盖失败/未核实的默认展开）。
	showStepDetails bool
	hideStepDetails bool
	showPlanSteps   bool
	showAllHistory  bool
	// planOpen AI 摘要正文里逐条/逐事实的展开态：key = planID|item|n 或 planID|kv|标签。
	planOpen map[string]bool
	fetchSeq int // 拉取代次：换租户/重试时旧响应丢弃
}

var cosPatrolSt *cosPatrolState

func cosPatrolGetState() *cosPatrolState {
	if cosPatrolSt == nil {
		cosPatrolSt = &cosPatrolState{}
	}
	return cosPatrolSt
}

func (a *App) cosPatrolEnsure(s *cosPanel) {
	st := cosPatrolGetState()
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if st.loading && st.tenant == cur {
		return
	}
	if st.loaded && st.tenant == cur {
		return
	}
	a.cosPatrolFetch(s)
}

func (a *App) cosPatrolReload(s *cosPanel) {
	st := cosPatrolGetState()
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if st.loading && st.tenant == cur {
		return
	}
	a.cosPatrolFetch(s)
}

func (a *App) cosPatrolFetch(s *cosPanel) {
	st := cosPatrolGetState()
	if s == nil || s.client == nil {
		return
	}
	if s.client.hc == nil {
		return // 测试/未登录态没有 HTTP 客户端：不拉取，避免空指针
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.runsErr, st.plansErr = "未登录或没有可用租户", ""
		return
	}
	if st.tenant != cur {
		st.tenant = cur
		st.runs, st.plans = nil, nil
		st.runsErr, st.plansErr = "", ""
		st.showAllDrafts = false
		st.showStepDetails, st.hideStepDetails = false, false
		st.showPlanSteps = false
		st.showAllHistory = false
		st.planOpen = nil
	}
	st.fetchSeq++
	seq := st.fetchSeq
	st.loading = true
	go func() {
		runs, rerr := s.client.cosPatrolRunsFor(cur)
		plans, perr := s.client.cosPatrolPlansFor(cur)
		if (rerr != nil && a.cosAuthGone(s, rerr)) || (perr != nil && a.cosAuthGone(s, perr)) {
			a.cosMutateState(s, func() { st.loading = false })
			return
		}
		a.cosMutateState(s, func() {
			if seq != st.fetchSeq {
				return // 已有更新一轮拉取（换租户/重试），旧结果丢弃
			}
			st.loading, st.loaded = false, true
			if now, _ := s.client.tenantInfo(); now != cur {
				// 租户守卫：切走后旧结果不回写；清掉 loaded 让新租户下一帧重新拉。
				st.loaded = false
				st.runs, st.plans, st.runsErr, st.plansErr = nil, nil, "", ""
				return
			}
			if rerr != nil {
				st.runsErr = rerr.Error()
			} else {
				st.runs, st.runsErr = runs, ""
			}
			if perr != nil {
				st.plansErr = perr.Error()
			} else {
				st.plans, st.plansErr = plans, ""
			}
		})
	}()
}

// cosPatrolTrigger 立即规则巡检（kind=run）或只读 AI 摘要（kind=plan）。
// 两个动作都会重新拉取 runs + plans；AI 摘要只 POST /agent/proactive/plans，不触发规则巡检。
func (a *App) cosPatrolTrigger(s *cosPanel, kind string) {
	st := cosPatrolGetState()
	if s == nil || s.client == nil || st.busy != "" {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.actionErr = "未登录或没有可用租户"
		return
	}
	st.busy, st.actionErr, st.actionNote = kind, "", ""
	go func() {
		var actionErr error
		switch kind {
		case "plan":
			pl, err := s.client.cosPatrolPlanNowFor(cur)
			switch {
			case err != nil:
				actionErr = fmt.Errorf("AI 摘要失败：%w", err)
			case pl == nil:
				actionErr = fmt.Errorf("AI 摘要失败：接口未返回 plan")
			case !strings.EqualFold(strings.TrimSpace(pl.Status), "ok"):
				actionErr = fmt.Errorf("AI 摘要未成功：%s", cosPatrolErrText(cosPatrolPlanReadableError(pl.Error), "模型未返回最终建议"))
			}
		default:
			rn, err := s.client.cosPatrolRunNowFor(cur)
			switch {
			case err != nil:
				actionErr = fmt.Errorf("立即巡检失败：%w", err)
			case rn == nil:
				actionErr = fmt.Errorf("立即巡检失败：接口未返回 run")
			case cosPatrolRunHardFailed(*rn):
				actionErr = fmt.Errorf("立即巡检未成功：%s", cosPatrolErrText(rn.Error, "巡检未完成"))
			}
		}
		runs, rerr := s.client.cosPatrolRunsFor(cur)
		plans, perr := s.client.cosPatrolPlansFor(cur)
		authErr := actionErr
		if authErr == nil {
			authErr = rerr
		}
		if authErr == nil {
			authErr = perr
		}
		if authErr != nil && a.cosAuthGone(s, authErr) {
			a.cosMutateState(s, func() { st.busy = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.busy = ""
			if now, _ := s.client.tenantInfo(); now != cur {
				return // 租户守卫：切走后旧动作结果不回写
			}
			st.fetchSeq++ // 丢弃动作期间旧一轮 GET，避免旧历史覆盖新结果
			st.loading, st.loaded = false, true
			if actionErr != nil {
				st.actionErr, st.actionNote = actionErr.Error(), ""
			} else if kind == "plan" {
				st.actionNote = "AI 摘要已生成（只读，不写平台、不建审批）"
			} else if len(runs) > 0 && cosPatrolRunNeedsVerify(runs[0]) {
				st.actionNote = "巡检已完成，但有未核实项，请查看下方证据"
			} else {
				st.actionNote = "巡检已完成，已刷新历史与最新结果"
			}
			if rerr != nil {
				st.runsErr = rerr.Error()
			} else {
				st.runs, st.runsErr, st.loaded = runs, "", true
			}
			if perr != nil {
				st.plansErr = perr.Error()
			} else {
				st.plans, st.plansErr = plans, ""
			}
		})
	}()
}

// ---- 纯函数（测试靶）----

func cosPatrolErrText(preferred, fallback string) string {
	if s := strings.TrimSpace(preferred); s != "" {
		return s
	}
	return fallback
}

// cosPatrolReadableError 把巡检运行里的原始技术错误转成人话；原始 error 仍完整保留在
// 底部「查看规则巡检原始数据（JSON）」折叠里，排查不丢证据。
func cosPatrolReadableError(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "invalid token"):
		return "平台访问令牌无效或已过期，请刷新平台凭据后重试"
	case strings.Contains(low, "attributeerror"), strings.Contains(low, "traceback"),
		strings.Contains(low, "modulenotfounderror"), strings.Contains(low, "importerror"),
		strings.Contains(low, "nameerror"), strings.Contains(low, "typeerror"), strings.Contains(low, "keyerror"):
		return "巡检后台服务出错，未完成核实（详情见技术详情）"
	}
	if cosHumanHasHan(s) {
		return s
	}
	switch {
	case strings.Contains(low, "timeout") || strings.Contains(low, "timed out"):
		return "巡检超时，未完成核实"
	case strings.Contains(low, "http 401"):
		return "平台未授权（HTTP 401），请检查平台凭据"
	case strings.Contains(low, "http 403"):
		return "平台拒绝访问（HTTP 403），请检查平台凭据权限"
	case strings.Contains(low, "http 429"):
		return "平台请求过于频繁（HTTP 429），请稍后重试"
	case strings.Contains(low, "http 5") || strings.Contains(low, "bad gateway") || strings.Contains(low, "service unavailable"):
		return "平台服务暂时不可用，请稍后重试"
	}
	return "巡检未完成，详情见技术详情"
}

// cosPatrolPlanReadableError 把 AI 摘要（模型规划器）的原始错误转成人话；
// 原始 error 仍完整保留在底部「查看 AI 摘要原始数据（JSON）」折叠里，排查不丢证据。
func cosPatrolPlanReadableError(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "attributeerror"), strings.Contains(low, "traceback"),
		strings.Contains(low, "modulenotfounderror"), strings.Contains(low, "importerror"),
		strings.Contains(low, "nameerror"), strings.Contains(low, "typeerror"), strings.Contains(low, "keyerror"):
		return "AI 摘要后台服务出错，未生成建议（详情见技术详情）"
	case strings.Contains(low, "invalid token"):
		return "平台访问令牌无效或已过期，请刷新平台凭据后重试"
	}
	if cosHumanHasHan(s) {
		return s
	}
	switch {
	case strings.Contains(low, "timeout") || strings.Contains(low, "timed out"):
		return "AI 摘要超时，未生成建议，请稍后重试"
	case strings.Contains(low, "http 401"):
		return "AI 摘要请求未授权（HTTP 401），请检查模型配置"
	case strings.Contains(low, "http 429"):
		return "AI 摘要请求过于频繁（HTTP 429），请稍后重试"
	case strings.Contains(low, "http 5") || strings.Contains(low, "bad gateway") || strings.Contains(low, "service unavailable"):
		return "AI 摘要后台服务暂时不可用，请稍后重试"
	}
	return "AI 摘要未完成，详情见技术详情"
}

func cosPatrolRunIsOK(run cosProactiveRun) bool {
	status := strings.ToLower(strings.TrimSpace(run.Status))
	if status != "" && status != "ok" {
		return false
	}
	sum := strings.ToLower(strings.TrimSpace(run.Summary.Status))
	if sum != "" && sum != "ok" {
		return false
	}
	return true
}

// cosPatrolRunHardFailed run 是否明确失败（HTTP 200 但 status=failed/error，或摘要明确失败）。
// warning/unverified 不算硬失败：要展示「未核实」，不能丢掉返回的证据。
func cosPatrolRunHardFailed(run cosProactiveRun) bool {
	for _, v := range []string{run.Status, run.Summary.Status} {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "failed", "error", "skipped_platform_unavailable":
			return true
		}
	}
	return false
}

// cosPatrolRunNeedsVerify run 返回了但未完成核实（warning/unverified/verify 步骤告警）。
func cosPatrolRunNeedsVerify(run cosProactiveRun) bool {
	for _, v := range []string{run.Status, run.Summary.Status} {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "warning", "unverified":
			return true
		}
	}
	for _, step := range run.Steps {
		if strings.EqualFold(strings.TrimSpace(step.Status), "warning") {
			return true
		}
		for _, d := range step.Drafts {
			if cosPatrolDraftUnverified(d.Status) {
				return true
			}
		}
	}
	return false
}

func cosPatrolRunStatusLabel(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "ok":
		return "成功"
	case "failed", "error":
		return "失败"
	case "warning", "unverified":
		return "未核实"
	case "running":
		return "运行中"
	case "":
		return "未知状态"
	}
	if cosHumanHasHan(st) {
		return st
	}
	return cosCaseStatusLabel(st)
}

func cosPatrolStepStatusLabel(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "ok":
		return "完成"
	case "failed", "error":
		return "失败"
	case "warning", "unverified":
		return "未核实"
	}
	return cosPatrolRunStatusLabel(st)
}

func cosPatrolStepNameLabel(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "observe_plan_draft":
		return "扫描平台排布并生成草稿"
	case "verify_drafts":
		return "回读草稿状态"
	case "receipt":
		return "记录回执"
	case "":
		return "步骤"
	}
	return name
}

func cosPatrolRunTriggerLabel(trigger string) string {
	if strings.EqualFold(strings.TrimSpace(trigger), "scheduler") {
		return "定时触发"
	}
	return cosTriggerLabel(trigger)
}

func cosPatrolDurationText(ms *int64) string {
	if ms == nil || *ms < 0 {
		return "—"
	}
	d := *ms
	switch {
	case d < 1000:
		return fmt.Sprintf("%d 毫秒", d)
	case d < 60000:
		return fmt.Sprintf("%.1f 秒", float64(d)/1000)
	default:
		return fmt.Sprintf("%d 分 %d 秒", d/60000, (d%60000)/1000)
	}
}

func cosPatrolTimeText(created, finished string) string {
	for _, raw := range []string{created, finished} {
		if t := cosHumanDateTime(raw); t != "" {
			return t
		}
		if s := strings.TrimSpace(raw); s != "" {
			return s
		}
	}
	return "—"
}

// cosPatrolSummaryLine 成功 run 的摘要计数：发现/新草稿/已有/冷却/跳过。
func cosPatrolSummaryLine(sum cosProactiveSummary) string {
	return fmt.Sprintf("发现告警 %d · 新草稿 %d · 已有 %d · 冷却 %d · 跳过 %d",
		sum.Alerts, sum.Drafted, sum.Existing, sum.Cooldown, sum.Skipped)
}

func cosPatrolDraftReadbackLabel(st string) string {
	if strings.EqualFold(strings.TrimSpace(st), "missing") {
		return "未找到（未核实）"
	}
	return cosProDraftStatusLabel(st)
}

func cosPatrolDraftUnverified(st string) bool {
	s := strings.ToLower(strings.TrimSpace(st))
	return s == "missing" || (s != "" && s != "pending" && s != "approved" && s != "rejected")
}

func cosPatrolReasonLabel(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "":
		return "—"
	case "low_battery":
		return "低电量"
	case "late":
		return "任务延误"
	case "vehicle_mismatch":
		return "车辆不一致"
	}
	if cosHumanHasHan(reason) {
		return reason
	}
	if t := cosHumanTerm(reason); t != "" {
		return t
	}
	return reason
}

func cosPatrolCandidateErrLabel(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "cooldown_after_terminal":
		return "冷却期内，暂不重造草稿"
	case "no_pending_tasks":
		return "没有待发任务，未生成草稿"
	case "no_fleet_candidate":
		return "没有可用车队候选"
	case "no_eligible_fleet_candidate":
		return "没有通过平台预览的候选车"
	case "empty_preview_not_drafted":
		return "平台预览为空，未生成草稿"
	case "":
		return "未返回原因"
	}
	return code
}

func cosPatrolPlanStepName(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return "只读工具"
	}
	if cosHumanHasHan(s) {
		return s
	}
	switch strings.ToLower(s) {
	case "list_tasks", "tasks", "get_tasks":
		return "查询任务列表"
	case "list_vehicles", "vehicles", "get_vehicles":
		return "查询车辆列表"
	case "list_alerts", "get_alerts", "alerts":
		return "查询报警"
	case "list_plan_tasks", "plan_tasks", "get_plan_tasks":
		return "查询排班任务"
	case "list_unload", "pending_unload", "get_pending_unload":
		return "查询待卸货"
	case "list_orders", "orders":
		return "查询订单"
	case "get_work_inbox", "work_inbox":
		return "查询待办"
	}
	return "只读查询"
}

// cosPatrolRunStatusKey 综合 run.Status + summary.Status（+ 步骤回读）推导状态：
// failed/error/skipped_platform_unavailable → 失败；warning/unverified/未核实回读 → 未核实；
// running → 运行中；其余成功。summary 失败不能仍显示成功。
func cosPatrolRunStatusKey(run cosProactiveRun) string {
	if cosPatrolRunHardFailed(run) {
		return "failed"
	}
	for _, v := range []string{run.Status, run.Summary.Status} {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "running":
			return "running"
		case "warning", "unverified":
			return "warning"
		}
	}
	if cosPatrolRunNeedsVerify(run) {
		return "warning"
	}
	return "ok"
}

func cosPatrolRunStatusText(run cosProactiveRun) string {
	return cosPatrolRunStatusLabel(cosPatrolRunStatusKey(run))
}

// cosPatrolSummaryStatusText summary.status 人话化（主视图不裸露英文状态）。
func cosPatrolSummaryStatusText(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "", "ok":
		return "正常"
	case "failed", "error":
		return "巡检失败"
	case "skipped_platform_unavailable":
		return "平台数据不可用，巡检未完成"
	case "warning", "unverified":
		return "存在未核实项"
	case "running":
		return "运行中"
	}
	if cosHumanHasHan(st) {
		return st
	}
	return "异常（详见原始数据）"
}

// cosPatrolHumanizeAlertCounts 把 observe 步骤的 alerts=… 技术摘要转成中文计数。
func cosPatrolHumanizeAlertCounts(raw string) (string, bool) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return "", false
	}
	labels := map[string]string{
		"alerts": "发现告警", "drafted": "新草稿", "existing": "已有草稿",
		"cooldown": "冷却", "skipped": "跳过",
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		kv := strings.SplitN(f, "=", 2)
		if len(kv) != 2 {
			return "", false
		}
		label, ok := labels[strings.ToLower(strings.TrimSpace(kv[0]))]
		val := strings.TrimSpace(kv[1])
		if !ok || val == "" {
			return "", false
		}
		parts = append(parts, label+" "+val)
	}
	return strings.Join(parts, " · "), true
}

// cosPatrolStepDetailSummary 展开后的步骤摘要人话化：
// alerts=… → 中文；未写平台 → 已记录本次回执，未写平台；其余中文/真实错误原样保留。
func cosPatrolStepDetailSummary(step cosProactiveStep) string {
	raw := strings.TrimSpace(step.Summary)
	if raw == "" {
		return ""
	}
	if out, ok := cosPatrolHumanizeAlertCounts(raw); ok {
		return out
	}
	if strings.Contains(raw, "未写平台") {
		return "已记录本次回执，未写平台"
	}
	if strings.Contains(raw, "Goal/Run/Step") {
		return "Goal、Run、Step、成功标准与耗时已记录"
	}
	if s := strings.ToLower(strings.TrimSpace(step.Status)); s == "failed" || s == "error" {
		return cosPatrolReadableError(raw)
	}
	return raw
}

// cosPatrolStepDraftReadback 草稿回读聚合：正常状态聚合为一句；异常/未核实草稿单独列出 ID。
func cosPatrolStepDraftReadback(drafts []cosProactiveStepDraft) (summary string, unverified []cosProactiveStepDraft) {
	pending, approved, rejected := 0, 0, 0
	for _, d := range drafts {
		switch strings.ToLower(strings.TrimSpace(d.Status)) {
		case "pending":
			pending++
		case "approved":
			approved++
		case "rejected":
			rejected++
		default:
			unverified = append(unverified, d)
		}
	}
	normal := pending + approved + rejected
	if normal == 0 {
		return "", unverified
	}
	parts := make([]string, 0, 3)
	if pending > 0 {
		parts = append(parts, fmt.Sprintf("待批 %d", pending))
	}
	if approved > 0 {
		parts = append(parts, fmt.Sprintf("已批 %d", approved))
	}
	if rejected > 0 {
		parts = append(parts, fmt.Sprintf("已驳 %d", rejected))
	}
	summary = fmt.Sprintf("已回读 %d 个草稿", normal)
	if len(parts) > 0 {
		summary += "（" + strings.Join(parts, " · ") + "）"
	}
	return summary, unverified
}

// cosPatrolCandidateSourceLabel 候选来源 key 人话化（原始值只在底部 JSON 折叠里保留）。
func cosPatrolCandidateSourceLabel(src string) string {
	s := strings.TrimSpace(src)
	switch strings.ToLower(s) {
	case "":
		return ""
	case "platform.match-candidates", "platform.match_candidates", "match-candidates", "match_candidates":
		return "平台候选匹配"
	case "swap_recommend", "platform.swap_recommend":
		return "平台换车推荐"
	case "fleet_fallback":
		return "车队兜底候选"
	}
	if cosHumanHasHan(s) {
		return s
	}
	if t := cosHumanTerm(s); t != "" && t != s {
		return t
	}
	return "其他候选来源"
}

// ---- 视图 ----

func cosPatrolBadgeInk(p *theme.Palette, status string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ok":
		return cosIndGreen(p)
	case "failed", "error":
		return p.Destructive
	case "warning", "unverified":
		return cvIndAmber(p)
	}
	return p.MutedForeground
}

func (a *App) cosPatrolContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	st := cosPatrolGetState()
	a.cosPatrolEnsure(s)
	canWrite := cosRoleCanWriteCard(s)
	cur, _ := s.client.tenantInfo()
	ui.Column(c.Key("cos-patrol")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		cosOrcaHeader(c, s, p, "patrol", "巡检", "只读巡检 · 草稿待确认", "", nil, nil, "", nil, func() {
			if mgBtn(c.Key(s.key("patrol-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新", Spin: st.loading, Disabled: st.loading}).Shrink(0).Clicked() {
				a.cosPatrolReload(s)
			}
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				cosPatrolBoundaryStrip(c, p)
				if canWrite {
					busy := st.busy != "" || st.loading
					ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Margin(8, 0, 0, 0).Children(func() {
						if mgBtn(c.Key(s.key("patrol-run")), p, btnOpt{V: btnPrimary, Label: "立即巡检", Spin: st.busy == "run", Disabled: busy}).Shrink(0).Clicked() {
							a.cosPatrolTrigger(s, "run")
						}
						if mgBtn(c.Key(s.key("patrol-plan")), p, btnOpt{V: btnOutlineSm, Label: "AI 摘要", Spin: st.busy == "plan", Disabled: busy}).Shrink(0).Clicked() {
							a.cosPatrolTrigger(s, "plan")
						}
						switch {
						case st.busy == "run":
							ui.Text(c, "巡检运行中…").FontSize(textXs).TextColor(p.MutedForeground)
						case st.busy == "plan":
							ui.Text(c, "AI 摘要生成中…").FontSize(textXs).TextColor(p.MutedForeground)
						case st.loading && st.loaded:
							ui.Text(c, "正在刷新…").FontSize(textXs).TextColor(p.MutedForeground)
						}
					})
				} else {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(8, 0, 0, 0).Children(func() {
						cosOrcaPill(c, p, "当前角色只读", "default")
						ui.Text(c, "触发巡检或生成摘要需负责人或运营").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
					})
					if st.loading && st.loaded {
						ui.Text(c, "正在刷新…").FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0)
					}
				}
				if st.actionErr != "" {
					cosPatrolNoticeBlock(c, p, cosPatrolReadableError(st.actionErr), true)
				}
				if st.actionNote != "" && st.actionErr == "" {
					cosPatrolNoticeBlock(c, p, st.actionNote, false)
				}
				if st.loading && !st.loaded && len(st.runs) == 0 && len(st.plans) == 0 && st.runsErr == "" && st.plansErr == "" {
					ui.Text(c, "正在读取巡检数据…").FontSize(textXs).TextColor(p.MutedForeground).Margin(10, 0, 0, 0)
					cosLoadingLine(c, p)
					return
				}
				a.cosPatrolRunsSection(c, s, p, st)
				if len(st.runs) > 0 && len(st.runs[0].Summary.Drafts) > 0 {
					a.cosPatrolDraftsSection(c, s, p, st, st.runs[0].Summary.Drafts)
				}
				a.cosPatrolPlansSection(c, s, p, st, canWrite)
				a.cosPatrolEarlierRunsSection(c, s, p, st)
				if len(st.runs) > 0 {
					cosHumanTechFoldWithLabel(c, p, "patrol-runs-"+cur, "查看规则巡检原始数据（JSON）", cosHumanJSON(st.runs))
				}
				if len(st.plans) > 0 {
					cosHumanTechFoldWithLabel(c, p, "patrol-plans-"+cur, "查看 AI 摘要原始数据（JSON）", cosHumanJSON(st.plans))
				}
			})
		})
	})
}

// cosPatrolBoundaryStrip 巡检三步图示（替代整段说明文字）：
// 规则巡检（只读）→ 待确认草稿（不自动批准）→ AI 摘要（点击才调用）。
func cosPatrolBoundaryStrip(c *ui.Context, p *theme.Palette) {
	type boundStep struct {
		label string
		ink   ui.Color
	}
	steps := []boundStep{
		{"规则巡检 · 只读不写平台", cosIndGreen(p)},
		{"待确认草稿 · 不自动批准", cvIndAmber(p)},
		{"AI 摘要 · 点击才调用", p.MutedForeground},
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Children(func() {
		for i, st := range steps {
			st := st
			if i > 0 {
				ui.Text(c, "→").FontSize(textXs).TextColor(p.MutedForeground.Alpha(0.65)).Shrink(0)
			}
			ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
				ui.Box(c).Width(6).Height(6).Radius(3).Background(st.ink).Shrink(0)
				ui.Text(c, st.label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			})
		}
	})
}

// cosPatrolNoticeBlock 操作结果/错误提示块（语义色底 + 描边，不裸文本）。
func cosPatrolNoticeBlock(c *ui.Context, p *theme.Palette, text string, destructive bool) {
	ink := cosIndGreen(p)
	if destructive {
		ink = p.Destructive
	}
	ui.Column(c).FillWidth().Padding(8, 10).Radius(radiusSm).Border(1, ink.Alpha(0.35)).Background(ink.Alpha(0.07)).Margin(8, 0, 0, 0).Children(func() {
		ui.Text(c, text).FontSize(textXs).TextColor(ink).Wrap()
	})
}

// cosPatrolErrorBlock 拉取失败块：清晰错误文案 + mgBtn「重试」。
func (a *App) cosPatrolErrorBlock(c *ui.Context, s *cosPanel, p *theme.Palette, key, text string, retry func()) {
	ui.Column(c).FillWidth().Padding(9, 10).Radius(radiusSm).Border(1, p.Destructive.Alpha(0.35)).Background(p.Destructive.Alpha(0.06)).Margin(0, 0, 8, 0).Children(func() {
		ui.Text(c, text).FontSize(textXs).TextColor(p.Destructive).Wrap()
		ui.Row(c).FillWidth().Children(func() {
			if mgBtn(c.Key(s.key(key)), p, btnOpt{V: btnGhost, Sm: true, Label: "重试"}).Shrink(0).Margin(4, 0, 0, 0).Clicked() {
				retry()
			}
		})
	})
}

func cosPatrolAlertCountTiles(c *ui.Context, p *theme.Palette, sum cosProactiveSummary) {
	ui.Row(c).FillWidth().Wrap().Gap(6).Margin(6, 0, 0, 0).Children(func() {
		cosStatTile(c, p, "发现告警", fmt.Sprintf("%d", sum.Alerts), ui.Color{})
		cosStatTile(c, p, "新草稿", fmt.Sprintf("%d", sum.Drafted), ui.Color{})
		cosStatTile(c, p, "已有草稿", fmt.Sprintf("%d", sum.Existing), ui.Color{})
	})
}

func cosPatrolSecondaryCounts(c *ui.Context, p *theme.Palette, sum cosProactiveSummary) {
	parts := make([]string, 0, 2)
	if sum.Cooldown > 0 {
		parts = append(parts, fmt.Sprintf("冷却 %d", sum.Cooldown))
	}
	if sum.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("跳过 %d", sum.Skipped))
	}
	if len(parts) == 0 {
		return
	}
	ui.Text(c, strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
}

func (a *App) cosPatrolRunsSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState) {
	hasOld := len(st.runs) > 0
	if st.runsErr != "" {
		msg := "巡检历史拉取失败：" + st.runsErr
		if hasOld {
			msg = "刷新失败，以下为上次结果：" + st.runsErr
		}
		a.cosPatrolErrorBlock(c, s, p, "patrol-retry-runs", msg, func() { a.cosPatrolReload(s) })
	}
	if len(st.runs) == 0 {
		if st.runsErr != "" {
			return
		}
		a.cosPatrolEmptyRunsCard(c, s, p, cosRoleCanWriteCard(s))
		return
	}
	a.cosPatrolLatestRunCard(c, s, p, st, st.runs[0])
}

func (a *App) cosPatrolEmptyRunsCard(c *ui.Context, s *cosPanel, p *theme.Palette, canWrite bool) {
	a.cosBriefCard(c, p, func() {
		ui.Text(c, "暂无巡检记录").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
		detail := "当前角色只读，有巡检记录后会在这里展示。"
		if canWrite {
			detail = "点击上方「立即巡检」运行规则巡检；只生成本地待确认草稿，不写平台。"
		}
		ui.Text(c, detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
	})
}

func (a *App) cosPatrolLatestRunCard(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState, run cosProactiveRun) {
	sum := run.Summary
	statusKey := cosPatrolRunStatusKey(run)
	a.cosBriefCard(c, p, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "最近一次巡检").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0)
			g2Badge(c, cosPatrolRunStatusLabel(statusKey), cosPatrolBadgeInk(p, statusKey), ui.Color{}, p.Border)
		})
		cosPatrolMetaGrid(c, p, []cosPatrolMetaItem{
			{Label: "时间", Value: cosPatrolTimeText(run.CreatedAt, run.FinishedAt)},
			{Label: "业务日", Value: orDash(strings.TrimSpace(run.Day))},
			{Label: "耗时", Value: cosPatrolDurationText(run.DurationMs)},
			{Label: "触发", Value: cosPatrolRunTriggerLabel(run.Trigger)},
		})
		errText := strings.TrimSpace(run.Error)
		if errText != "" {
			ui.Text(c, "失败原因："+cosPatrolReadableError(errText)).FontSize(textXs).TextColor(p.Destructive).Margin(5, 0, 0, 0).Wrap()
		}
		switch statusKey {
		case "failed":
			ui.Text(c, "未核实：本轮巡检未成功，不能当作 0 异常。").FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
			if errText == "" && !strings.EqualFold(strings.TrimSpace(sum.Status), "ok") && strings.TrimSpace(sum.Status) != "" {
				ui.Text(c, "失败原因："+cosPatrolSummaryStatusText(sum.Status)).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
			}
			if sum.Alerts > 0 || sum.Drafted > 0 || sum.Existing > 0 {
				ui.Text(c, "失败前已记录的计数（不代表全量）：").FontSize(textXs).TextColor(p.MutedForeground).Margin(5, 0, 0, 0).Wrap()
				cosPatrolAlertCountTiles(c, p, sum)
			}
			cosPatrolSecondaryCounts(c, p, sum)
		case "warning":
			ui.Text(c, "未核实：存在未核实项，请核对下方步骤与草稿回读；以下计数需核对，不代表全量。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
			if sum.Alerts > 0 || sum.Drafted > 0 || sum.Existing > 0 {
				cosPatrolAlertCountTiles(c, p, sum)
			}
			cosPatrolSecondaryCounts(c, p, sum)
		case "running":
			ui.Text(c, "巡检运行中，结果尚未返回；完成后会刷新。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		default:
			if sum.Alerts == 0 && sum.Drafted == 0 && sum.Existing == 0 {
				ui.Text(c, "本轮没有发现告警").FontSize(textSm).TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
			} else {
				cosPatrolAlertCountTiles(c, p, sum)
			}
			cosPatrolSecondaryCounts(c, p, sum)
		}
		// 扫描步骤：默认紧凑列表；详情可展开（失败/未核实默认展开，错误不隐藏）。
		ui.Text(c, "扫描步骤").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 2, 0)
		if len(run.Steps) == 0 {
			ui.Text(c, "未返回步骤证据。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		} else {
			detailsOpen := st.showStepDetails || (!st.hideStepDetails && (statusKey == "failed" || statusKey == "warning" || cosPatrolRunNeedsVerify(run)))
			for i, step := range run.Steps {
				cosPatrolStepRow(c, p, step, i == len(run.Steps)-1, detailsOpen)
			}
			if detailsOpen {
				if cs := cosPatrolCandidateSourceLabel(sum.CandidateSource); cs != "" {
					ui.Text(c, "候选来源："+cs).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
				}
			}
			label := "查看步骤详情"
			if detailsOpen {
				label = "收起步骤详情"
			}
			ui.Row(c).FillWidth().Children(func() {
				if mgBtn(c.Key(s.key("patrol-steps-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Margin(4, 0, 0, 0).Clicked() {
					if detailsOpen {
						st.showStepDetails, st.hideStepDetails = false, true
					} else {
						st.showStepDetails, st.hideStepDetails = true, false
					}
				}
			})
		}
		// 人工告警明细（保留）
		if n := len(sum.ManualAlerts); n > 0 {
			ui.Text(c, fmt.Sprintf("需人工看告警（%d）", n)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 3, 0)
			for _, raw := range sum.ManualAlerts {
				if txt := cosProAlertText(raw); txt != "" {
					ui.Text(c, "· "+txt).Selectable().FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
			}
		}
		// 未生成草稿的候选原因（保留并人话化）
		if n := len(sum.CandidateErrors); n > 0 {
			ui.Text(c, fmt.Sprintf("未生成草稿的候选（%d）", n)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 3, 0)
			for _, ce := range sum.CandidateErrors {
				cosPatrolCandidateErrorRow(c, p, ce)
			}
		}
		if len(sum.Drafts) == 0 {
			ui.Text(c, "本轮未生成待确认草稿。").FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		}
	})
}

// cosPatrolStepRow 扫描步骤时序图示：状态圆点 + 连接线 + 人话步骤名 + 状态（不显示英文技术摘要）；
// 展开详情时，详情嵌在对应步骤下方。
func cosPatrolStepRow(c *ui.Context, p *theme.Palette, step cosProactiveStep, last, detailsOpen bool) {
	ink := cosIndGreen(p)
	if s := strings.ToLower(strings.TrimSpace(step.Status)); s == "failed" || s == "error" {
		ink = p.Destructive
	} else if s != "" && s != "ok" {
		ink = cvIndAmber(p)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Margin(5, 0, 0, 0).Children(func() {
		ui.Column(c).Width(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(10).Height(10).Radius(5).Background(ink).Shrink(0)
			if !last && !detailsOpen {
				ui.Box(c).Width(1).Height(12).Background(p.Border).Shrink(0)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, fmt.Sprintf("步骤 %d", step.Seq)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, cosPatrolStepNameLabel(step.Name)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				ui.Text(c, cosPatrolStepStatusLabel(step.Status)).FontSize(textXs).FontWeight(600).TextColor(ink).Shrink(0)
			})
			if detailsOpen {
				cosPatrolStepDetail(c, p, step)
			}
		})
	})
}

// cosPatrolStepDetail 步骤详情（展开时）：人话摘要 + 草稿回读聚合 + 仅列未核实草稿 ID。
func cosPatrolStepDetail(c *ui.Context, p *theme.Palette, step cosProactiveStep) {
	summary := cosPatrolStepDetailSummary(step)
	readback, unverified := cosPatrolStepDraftReadback(step.Drafts)
	if summary == "" && readback == "" && len(unverified) == 0 {
		return
	}
	ui.Column(c).FillWidth().Padding(7, 8).Margin(3, 0, 0, 2).Radius(radiusXs).Background(p.Muted.Alpha(0.25)).Children(func() {
		if summary != "" {
			ui.Text(c, summary).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
		if readback != "" {
			ui.Text(c, readback).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
		}
		for _, d := range unverified {
			ui.Text(c, fmt.Sprintf("未核实草稿 %s（%s）", orDash(strings.TrimSpace(d.ID)), cosPatrolDraftReadbackLabel(d.Status))).
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(1, 0, 0, 0).Wrap()
		}
	})
}

// cosPatrolDraftsSection 待确认草稿独立成节（只在有草稿时出现；最多 10 条 + 显示全部）。
func (a *App) cosPatrolDraftsSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState, drafts []cosProactiveDraft) {
	n := len(drafts)
	if n == 0 {
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(12, 0, 4, 0).Children(func() {
		ui.Text(c, fmt.Sprintf("待确认草稿（%d）", n)).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Grow(1)
		ui.Text(c, "需人工确认").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
	})
	limit := n
	if !st.showAllDrafts && limit > 10 {
		limit = 10
	}
	for i := 0; i < limit; i++ {
		cosPatrolDraftRow(c, p, drafts[i])
	}
	if n > 10 && !st.showAllDrafts {
		ui.Row(c).FillWidth().Children(func() {
			if mgBtn(c.Key(s.key("patrol-drafts-all")), p, btnOpt{V: btnGhost, Sm: true, Label: fmt.Sprintf("显示全部 %d 条", n)}).Shrink(0).Margin(4, 0, 0, 0).Clicked() {
				st.showAllDrafts = true
			}
		})
	}
}

func cosPatrolDraftRow(c *ui.Context, p *theme.Palette, d cosProactiveDraft) {
	ui.Column(c).FillWidth().Margin(4, 0, 6, 0).Padding(9, 10).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.75)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosProDraftTitle(d)).Selectable().FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			if d.Existing {
				g2Badge(c, "已存在", p.MutedForeground, ui.Color{}, p.Border)
			}
			ink := p.MutedForeground
			switch d.Status {
			case "pending":
				ink = cvIndAmber(p)
			case "approved":
				ink = cosIndGreen(p)
			case "rejected", "failed":
				ink = p.Destructive
			}
			g2Badge(c, cosProDraftStatusLabel(d.Status), ink, ui.Color{}, p.Border)
		})
		meta := make([]string, 0, 2)
		if strings.TrimSpace(d.Reason) != "" {
			if reason := strings.TrimSpace(cosPatrolReasonLabel(d.Reason)); reason != "" && reason != "—" {
				meta = append(meta, "原因 "+reason)
			}
		}
		if d.TaskCount > 0 {
			meta = append(meta, fmt.Sprintf("涉及任务 %d 条", d.TaskCount))
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).Wrap()
		}
	})
}

func cosPatrolCandidateErrorRow(c *ui.Context, p *theme.Palette, ce cosProactiveCandidateError) {
	parts := make([]string, 0, 3)
	if v := strings.TrimSpace(ce.OldVehicle); v != "" {
		parts = append(parts, "旧车 "+v)
	}
	if v := strings.TrimSpace(ce.Candidate); v != "" {
		parts = append(parts, "候选 "+v)
	}
	if v := strings.TrimSpace(ce.Error); v != "" {
		parts = append(parts, cosPatrolCandidateErrLabel(v))
	}
	if len(parts) == 0 {
		return
	}
	ui.Text(c, "· "+strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
		Margin(2, 0, 0, 0).Wrap()
}

// cosPatrolPlansSection AI 摘要（只读）：位于更早的巡检之前；最近一次卡 + 更早摘要紧凑行。
func (a *App) cosPatrolPlansSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState, canWrite bool) {
	ui.Text(c, fmt.Sprintf("AI 摘要（只读，%d）", len(st.plans))).FontSize(cosTextRow).FontWeight(600).
		TextColor(p.Foreground).Margin(12, 0, 4, 0)
	if st.plansErr != "" {
		msg := "AI 摘要历史拉取失败：" + st.plansErr
		if len(st.plans) > 0 {
			msg = "刷新失败，以下为上次结果：" + st.plansErr
		}
		a.cosPatrolErrorBlock(c, s, p, "patrol-retry-plans", msg, func() { a.cosPatrolReload(s) })
	}
	if len(st.plans) == 0 {
		if st.plansErr != "" {
			return
		}
		a.cosBriefCard(c, p, func() {
			ui.Text(c, "暂无 AI 摘要").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
			detail := "当前角色只读，有摘要后会在这里展示。"
			if canWrite {
				detail = "点击上方「AI 摘要」生成只读建议；不会自动调用模型。"
			}
			ui.Text(c, detail).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		})
		return
	}
	latest := st.plans[0]
	a.cosBriefCard(c, p, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "最近一次 AI 摘要").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0)
			g2Badge(c, cosPatrolRunStatusLabel(latest.Status), cosPatrolBadgeInk(p, latest.Status), ui.Color{}, p.Border)
		})
		cosPatrolMetaGrid(c, p, []cosPatrolMetaItem{
			{Label: "时间", Value: cosPatrolTimeText(latest.CreatedAt, latest.FinishedAt)},
			{Label: "耗时", Value: cosPatrolDurationText(latest.DurationMs)},
			{Label: "触发", Value: cosPatrolRunTriggerLabel(latest.Trigger)},
			{Label: "证据步骤", Value: fmt.Sprintf("%d 步", latest.EvidenceCount)},
		})
		if errText := cosPatrolPlanReadableError(latest.Error); errText != "" {
			ui.Text(c, "失败原因："+errText).FontSize(textXs).TextColor(p.Destructive).Margin(5, 0, 0, 0).Wrap()
		}
		if txt := strings.TrimSpace(latest.Text); txt != "" {
			// AI 摘要正文是模型输出的 Markdown 报告：先解析成章节/事实/条目/表格块再画卡片，
			// 不把整段报告糊成文字墙，也不让 ** 等标记原样显示。
			ui.Column(c).FillWidth().Margin(2, 0, 0, 0).Children(func() {
				cosPatrolSummaryView(c, s, p, st, latest.ID, cosPatrolSummaryParse(txt))
			})
		} else if strings.EqualFold(strings.TrimSpace(latest.Status), "ok") {
			ui.Text(c, "模型未返回建议文本。").FontSize(textXs).TextColor(p.MutedForeground).Margin(5, 0, 0, 0).Wrap()
		}
		if len(latest.Steps) > 0 {
			label := "查看只读工具轨迹"
			if st.showPlanSteps {
				label = "收起只读工具轨迹"
			}
			ui.Row(c).FillWidth().Children(func() {
				if mgBtn(c.Key(s.key("patrol-plan-steps-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Margin(6, 0, 0, 0).Clicked() {
					st.showPlanSteps = !st.showPlanSteps
				}
			})
			if st.showPlanSteps {
				ui.Column(c).FillWidth().Padding(7, 8).Margin(4, 0, 0, 0).Radius(radiusXs).Background(p.Muted.Alpha(0.25)).Children(func() {
					for _, stp := range latest.Steps {
						line := fmt.Sprintf("步骤 %d · %s · 返回 %d 字符", stp.Seq, cosPatrolPlanStepName(stp.Name), stp.ResultChars)
						ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					}
				})
			}
		}
	})
	if len(st.plans) > 1 {
		ui.Text(c, fmt.Sprintf("更早的 AI 摘要（%d）", len(st.plans)-1)).FontSize(textXs).FontWeight(600).
			TextColor(p.Foreground).Margin(8, 0, 3, 0)
		for _, pl := range st.plans[1:] {
			line := fmt.Sprintf("%s · %s · 耗时 %s", cosPatrolTimeText(pl.CreatedAt, pl.FinishedAt),
				cosPatrolRunStatusLabel(pl.Status), cosPatrolDurationText(pl.DurationMs))
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			if errText := cosPatrolPlanReadableError(pl.Error); errText != "" {
				ui.Text(c, "失败原因："+errText).FontSize(textXs).TextColor(p.Destructive).Wrap()
			}
		}
	}
}

// cosPatrolEarlierRunsSection 更早的巡检：底部紧凑行，默认最多 3 条，无 PRA ID。
func (a *App) cosPatrolEarlierRunsSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState) {
	if len(st.runs) <= 1 {
		return
	}
	others := st.runs[1:]
	n := len(others)
	ui.Text(c, fmt.Sprintf("更早的巡检（%d）", n)).FontSize(textXs).FontWeight(600).
		TextColor(p.MutedForeground).Margin(12, 0, 4, 0)
	limit := n
	if !st.showAllHistory && limit > 3 {
		limit = 3
	}
	for i := 0; i < limit; i++ {
		cosPatrolRunHistoryRow(c, p, others[i])
	}
	if n > 3 {
		label := fmt.Sprintf("查看全部 %d 次", n)
		if st.showAllHistory {
			label = "收起"
		}
		ui.Row(c).FillWidth().Children(func() {
			if mgBtn(c.Key(s.key("patrol-history-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Margin(4, 0, 0, 0).Clicked() {
				st.showAllHistory = !st.showAllHistory
			}
		})
	}
}

func cosPatrolRunHistoryRow(c *ui.Context, p *theme.Palette, run cosProactiveRun) {
	statusKey := cosPatrolRunStatusKey(run)
	parts := []string{
		cosPatrolTimeText(run.CreatedAt, run.FinishedAt),
		"业务日 " + orDash(strings.TrimSpace(run.Day)),
		"耗时 " + cosPatrolDurationText(run.DurationMs),
	}
	if tr := strings.ToLower(strings.TrimSpace(run.Trigger)); tr != "" && tr != "scheduler" && tr != "cron" && tr != "schedule" && tr != "scheduled" {
		parts = append(parts, "触发 "+cosPatrolRunTriggerLabel(run.Trigger))
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, strings.Join(parts, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
		ui.Text(c, cosPatrolRunStatusLabel(statusKey)).FontSize(textXs).FontWeight(600).
			TextColor(cosPatrolBadgeInk(p, statusKey)).Shrink(0)
	})
	if errText := strings.TrimSpace(run.Error); errText != "" {
		ui.Text(c, "失败原因："+cosPatrolReadableError(errText)).FontSize(textXs).TextColor(p.Destructive).Margin(1, 0, 0, 0).Wrap()
	} else if statusKey == "failed" {
		ui.Text(c, "失败原因："+cosPatrolSummaryStatusText(run.Summary.Status)).FontSize(textXs).TextColor(p.Destructive).Margin(1, 0, 0, 0).Wrap()
	}
}
