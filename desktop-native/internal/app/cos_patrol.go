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
	fetchSeq      int // 拉取代次：换租户/重试时旧响应丢弃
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
				actionErr = fmt.Errorf("AI 摘要未成功：%s", cosPatrolErrText(pl.Error, "模型未返回最终建议"))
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
	if s := strings.TrimSpace(name); s != "" {
		return s
	}
	return "只读工具"
}

// ---- 视图 ----

func (a *App) cosPatrolContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	st := cosPatrolGetState()
	a.cosPatrolEnsure(s)
	canWrite := cosRoleCanWriteCard(s)
	cur, _ := s.client.tenantInfo()
	ui.Column(c.Key("cos-patrol")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		cosOrcaHeader(c, s, p, "patrol", "巡检", "只读运行 · 待确认草稿 · 不写平台", "", nil, nil, "", nil, nil)
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				ui.Text(c, "规则巡检只生成本地待确认草稿，不写平台；AI 摘要只读，不写平台、不建审批。").
					FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				if canWrite {
					busy := st.busy != "" || st.loading
					ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Margin(6, 0, 0, 0).Children(func() {
						ui.Button(c, "立即巡检").Key(s.key("patrol-run")).Shrink(0).Disabled(busy).
							OnClick(func() { a.cosPatrolTrigger(s, "run") })
						ui.Button(c, "AI 摘要").Key(s.key("patrol-plan")).Shrink(0).Disabled(busy).
							OnClick(func() { a.cosPatrolTrigger(s, "plan") })
						switch st.busy {
						case "run":
							ui.Text(c, "巡检运行中…").FontSize(textXs).TextColor(p.MutedForeground)
						case "plan":
							ui.Text(c, "AI 摘要生成中…").FontSize(textXs).TextColor(p.MutedForeground)
						case "":
							if st.loading {
								ui.Text(c, "刷新中…").FontSize(textXs).TextColor(p.MutedForeground)
							}
						}
					})
					ui.Text(c, "AI 摘要只在点击时调用模型（只读工具、最多 3 条建议），不会自动触发。").
						FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
				} else {
					ui.Text(c, "当前角色只读：巡检触发与 AI 摘要需 owner/ops（card writer）。").
						FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
				}
				if st.actionErr != "" {
					ui.Text(c, st.actionErr).FontSize(textXs).TextColor(p.Destructive).Margin(6, 0, 0, 0).Wrap()
				}
				if st.actionNote != "" && st.actionErr == "" {
					ui.Text(c, st.actionNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
				}
				if st.loading && !st.loaded && len(st.runs) == 0 && len(st.plans) == 0 &&
					st.runsErr == "" && st.plansErr == "" {
					cosLoadingLine(c, p)
					return
				}
				a.cosPatrolRunsSection(c, s, p, st)
				a.cosPatrolPlansSection(c, s, p, st, canWrite)
				if len(st.runs) > 0 {
					cosHumanTechFold(c, p, "patrol-runs-"+cur, cosHumanJSON(st.runs))
				}
				if len(st.plans) > 0 {
					cosHumanTechFold(c, p, "patrol-plans-"+cur, cosHumanJSON(st.plans))
				}
			})
		})
	})
}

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

func (a *App) cosPatrolRunsSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(12, 0, 4, 0).Children(func() {
		ui.Text(c, fmt.Sprintf("巡检历史（%d）", len(st.runs))).FontSize(cosTextRow).FontWeight(600).
			TextColor(p.Foreground).Grow(1)
		if st.loading && st.loaded {
			ui.Text(c, "刷新中…").FontSize(textXs).TextColor(p.MutedForeground)
		}
		if st.runsErr != "" {
			ui.Button(c, "重试").Key(s.key("patrol-retry-runs")).Shrink(0).
				OnClick(func() { a.cosPatrolReload(s) })
		}
	})
	if st.runsErr != "" {
		ui.Text(c, "巡检历史拉取失败："+st.runsErr).FontSize(textXs).TextColor(p.Destructive).
			Margin(2, 0, 0, 0).Wrap()
	}
	if len(st.runs) == 0 {
		if st.runsErr == "" {
			ui.Text(c, "暂无巡检记录。").FontSize(textXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).Wrap()
		}
		return
	}
	runs := st.runs
	a.cosPatrolLatestRunCard(c, s, p, runs[0], &st.showAllDrafts)
	if len(runs) > 1 {
		ui.Text(c, fmt.Sprintf("更早的巡检（%d）", len(runs)-1)).FontSize(textXs).FontWeight(600).
			TextColor(p.Foreground).Margin(10, 0, 3, 0)
		for _, r := range runs[1:] {
			a.cosPatrolRunHistoryRow(c, p, r)
		}
	}
}

func (a *App) cosPatrolRunHistoryRow(c *ui.Context, p *theme.Palette, run cosProactiveRun) {
	line := fmt.Sprintf("%s · %s · %s · 业务日 %s · 耗时 %s · 触发 %s",
		orDash(strings.TrimSpace(run.ID)), cosPatrolTimeText(run.CreatedAt, run.FinishedAt),
		cosPatrolRunStatusLabel(run.Status), orDash(strings.TrimSpace(run.Day)),
		cosPatrolDurationText(run.DurationMs), cosPatrolRunTriggerLabel(run.Trigger))
	ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
	if errText := strings.TrimSpace(run.Error); errText != "" {
		ui.Text(c, "  失败原因："+errText).FontSize(textXs).TextColor(p.Destructive).Wrap()
	}
}

func (a *App) cosPatrolLatestRunCard(c *ui.Context, s *cosPanel, p *theme.Palette, run cosProactiveRun, showAll *bool) {
	sum := run.Summary
	ok := cosPatrolRunIsOK(run)
	hardFailed := cosPatrolRunHardFailed(run)
	ui.Column(c.Key("cos-patrol-latest")).FillWidth().Padding(10).Margin(4, 0, 8, 0).Radius(radiusSm).
		Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "最近一次巡检").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
			g2Badge(c, cosPatrolRunStatusLabel(run.Status), cosPatrolBadgeInk(p, run.Status), ui.Color{}, p.Border)
		})
		meta := []string{
			"时间 " + cosPatrolTimeText(run.CreatedAt, run.FinishedAt),
			"业务日 " + orDash(strings.TrimSpace(run.Day)),
			"耗时 " + cosPatrolDurationText(run.DurationMs),
			"触发 " + cosPatrolRunTriggerLabel(run.Trigger),
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).Wrap()
		if id := strings.TrimSpace(run.ID); id != "" {
			ui.Text(c, "Run "+id).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		errText := strings.TrimSpace(run.Error)
		if errText != "" {
			ui.Text(c, "失败原因："+errText).FontSize(textXs).TextColor(p.Destructive).
				Margin(4, 0, 0, 0).Wrap()
		}
		switch {
		case ok:
			ui.Text(c, cosPatrolSummaryLine(sum)).FontSize(textXs).TextColor(p.Foreground).
				Margin(4, 0, 0, 0).Wrap()
			if cs := strings.TrimSpace(sum.CandidateSource); cs != "" {
				ui.Text(c, "候选来源："+cs).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(2, 0, 0, 0).Wrap()
			}
		case !hardFailed:
			ui.Text(c, cosPatrolSummaryLine(sum)).FontSize(textXs).TextColor(p.Foreground).
				Margin(4, 0, 0, 0).Wrap()
			ui.Text(c, "未核实：存在未核实项，请核对下方步骤证据与草稿回读状态。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
			if cs := strings.TrimSpace(sum.CandidateSource); cs != "" {
				ui.Text(c, "候选来源："+cs).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(2, 0, 0, 0).Wrap()
			}
		default:
			ui.Text(c, "未核实：本轮巡检未成功，异常未完成核实，不能当作 0 异常。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
			if sum.Status != "" && !strings.EqualFold(strings.TrimSpace(sum.Status), "ok") && errText == "" {
				ui.Text(c, "摘要状态："+sum.Status).FontSize(textXs).TextColor(p.Destructive).
					Margin(2, 0, 0, 0).Wrap()
			}
			if sum.Alerts > 0 || sum.Drafted > 0 || sum.Existing > 0 || sum.Cooldown > 0 || sum.Skipped > 0 {
				ui.Text(c, "失败前已记录的计数（不代表全量）："+cosPatrolSummaryLine(sum)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
		}
		// 扫描步骤证据
		ui.Text(c, "扫描步骤证据").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
			Margin(8, 0, 3, 0)
		if len(run.Steps) == 0 {
			ui.Text(c, "未返回步骤证据。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
		for _, step := range run.Steps {
			a.cosPatrolStepRow(c, p, step)
		}
		// 人工告警明细
		if n := len(sum.ManualAlerts); n > 0 {
			ui.Text(c, fmt.Sprintf("需人工看告警（%d）", n)).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Margin(8, 0, 3, 0)
			for _, raw := range sum.ManualAlerts {
				if txt := cosProAlertText(raw); txt != "" {
					ui.Text(c, "· "+txt).Selectable().FontSize(textXs).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).Wrap()
				}
			}
		}
		// 待确认草稿
		if n := len(sum.Drafts); n > 0 {
			ui.Text(c, fmt.Sprintf("待确认草稿（%d）", n)).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Margin(8, 0, 3, 0)
			limit := n
			if !*showAll && limit > 10 {
				limit = 10
			}
			for i := 0; i < limit; i++ {
				cosPatrolDraftRow(c, p, sum.Drafts[i])
			}
			if n > 10 && !*showAll {
				ui.Button(c, fmt.Sprintf("显示全部 %d 条", n)).Key(s.key("patrol-drafts-all")).
					Shrink(0).Margin(4, 0, 0, 0).OnClick(func() { *showAll = true })
			}
		} else if ok {
			ui.Text(c, "本轮未生成待确认草稿。").FontSize(textXs).TextColor(p.MutedForeground).
				Margin(6, 0, 0, 0).Wrap()
		}
		// 未核实/跳过原因（候选未生成草稿的真实原因）
		if n := len(sum.CandidateErrors); n > 0 {
			ui.Text(c, fmt.Sprintf("未核实/跳过原因（%d）", n)).FontSize(textXs).FontWeight(600).
				TextColor(p.Foreground).Margin(8, 0, 3, 0)
			for _, ce := range sum.CandidateErrors {
				cosPatrolCandidateErrorRow(c, p, ce)
			}
		}
	})
}

func (a *App) cosPatrolStepRow(c *ui.Context, p *theme.Palette, step cosProactiveStep) {
	label := fmt.Sprintf("步骤 %d · %s · %s", step.Seq, cosPatrolStepNameLabel(step.Name),
		cosPatrolStepStatusLabel(step.Status))
	ink := p.Foreground
	if s := strings.ToLower(strings.TrimSpace(step.Status)); s == "failed" || s == "error" {
		ink = p.Destructive
	} else if s != "" && s != "ok" {
		ink = cvIndAmber(p)
	}
	ui.Text(c, label).FontSize(textXs).TextColor(ink).Margin(5, 0, 0, 0).Wrap()
	if s := strings.TrimSpace(step.Summary); s != "" {
		ui.Text(c, "  "+s).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	}
	for _, d := range step.Drafts {
		status := strings.TrimSpace(d.Status)
		if cosPatrolDraftUnverified(status) {
			ui.Text(c, fmt.Sprintf("  · 未核实：草稿 %s 回读状态异常（%s）",
				orDash(strings.TrimSpace(d.ID)), orDash(status))).
				FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
			continue
		}
		ui.Text(c, fmt.Sprintf("  · 草稿 %s：已回读（%s）", orDash(strings.TrimSpace(d.ID)),
			cosPatrolDraftReadbackLabel(status))).
			FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	}
}

func cosPatrolDraftRow(c *ui.Context, p *theme.Palette, d cosProactiveDraft) {
	ui.Column(c).FillWidth().Margin(5, 0, 0, 0).Padding(7).Radius(radiusXs).
		Background(p.Muted.Alpha(0.28)).Children(func() {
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
		meta := make([]string, 0, 3)
		if id := strings.TrimSpace(d.ApprovalID); id != "" {
			meta = append(meta, "审批 "+id)
		}
		meta = append(meta, fmt.Sprintf("趟数 %d", d.TaskCount), "原因 "+cosPatrolReasonLabel(d.Reason))
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(3, 0, 0, 0).Wrap()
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

func (a *App) cosPatrolPlansSection(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosPatrolState, canWrite bool) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(12, 0, 4, 0).Children(func() {
		ui.Text(c, fmt.Sprintf("AI 摘要（只读，%d）", len(st.plans))).FontSize(cosTextRow).FontWeight(600).
			TextColor(p.Foreground).Grow(1)
		if st.plansErr != "" {
			ui.Button(c, "重试").Key(s.key("patrol-retry-plans")).Shrink(0).
				OnClick(func() { a.cosPatrolReload(s) })
		}
	})
	if st.plansErr != "" {
		ui.Text(c, "AI 摘要历史拉取失败："+st.plansErr).FontSize(textXs).TextColor(p.Destructive).
			Margin(2, 0, 0, 0).Wrap()
	}
	if len(st.plans) == 0 {
		if st.plansErr == "" {
			empty := "暂无 AI 摘要。"
			if canWrite {
				empty = "暂无 AI 摘要。点击「AI 摘要」生成只读建议（不会自动调用模型）。"
			}
			ui.Text(c, empty).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		return
	}
	plans := st.plans
	latest := plans[0]
	ui.Column(c.Key("cos-patrol-plan-latest")).FillWidth().Padding(10).Margin(4, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "最近一次 AI 摘要").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1)
			g2Badge(c, cosPatrolRunStatusLabel(latest.Status), cosPatrolBadgeInk(p, latest.Status), ui.Color{}, p.Border)
		})
		meta := []string{
			"时间 " + cosPatrolTimeText(latest.CreatedAt, latest.FinishedAt),
			"耗时 " + cosPatrolDurationText(latest.DurationMs),
			"触发 " + cosPatrolRunTriggerLabel(latest.Trigger),
		}
		if latest.EvidenceCount > 0 {
			meta = append(meta, fmt.Sprintf("证据步骤 %d", latest.EvidenceCount))
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(4, 0, 0, 0).Wrap()
		if id := strings.TrimSpace(latest.ID); id != "" {
			ui.Text(c, "Plan "+id).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		if errText := strings.TrimSpace(latest.Error); errText != "" {
			ui.Text(c, "失败原因："+errText).FontSize(textXs).TextColor(p.Destructive).
				Margin(4, 0, 0, 0).Wrap()
		}
		if txt := strings.TrimSpace(latest.Text); txt != "" {
			ui.Text(c, txt).Selectable().FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).
				Margin(5, 0, 0, 0).Wrap()
		} else if strings.EqualFold(strings.TrimSpace(latest.Status), "ok") {
			ui.Text(c, "模型未返回建议文本。").FontSize(textXs).TextColor(p.MutedForeground).
				Margin(4, 0, 0, 0).Wrap()
		}
		if len(latest.Steps) > 0 {
			ui.Text(c, "只读工具轨迹").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
				Margin(8, 0, 3, 0)
			for _, stp := range latest.Steps {
				line := fmt.Sprintf("· 步骤 %d · %s · 返回 %d 字符", stp.Seq,
					cosPatrolPlanStepName(stp.Name), stp.ResultChars)
				ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(2, 0, 0, 0).Wrap()
			}
		}
	})
	if len(plans) > 1 {
		ui.Text(c, fmt.Sprintf("更早的 AI 摘要（%d）", len(plans)-1)).FontSize(textXs).
			FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 3, 0)
		for _, pl := range plans[1:] {
			line := fmt.Sprintf("%s · %s · %s · 耗时 %s", orDash(strings.TrimSpace(pl.ID)),
				cosPatrolTimeText(pl.CreatedAt, pl.FinishedAt), cosPatrolRunStatusLabel(pl.Status),
				cosPatrolDurationText(pl.DurationMs))
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
			if errText := strings.TrimSpace(pl.Error); errText != "" {
				ui.Text(c, "  失败原因："+errText).FontSize(textXs).TextColor(p.Destructive).Wrap()
			}
		}
	}
}
