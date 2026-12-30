package app

// 订单巡检 Bot 前端（2026-12-31「要有 bot 巡检所有订单状态和处理问题的结果」）：
// 数据来自后端 ops_order_patrol 的 EventLog 报告（GET /order-patrol），
// 自动化组展示「订单巡检 Bot」行；点开报告弹窗看全部订单状态/规则命中/处理结果/异常样本；
// 「立即巡检」走 POST /order-patrol/run：后端先让自动调度/值班 Agent 处理能自动处理的，
// 再写 EventLog 报告；订单/金额/库存仍只读，不自动批准 L2、不外发。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosOrderPatrolBot struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Role            string `json:"role"`
	IntervalMinutes int    `json:"interval_minutes"`
	ReadOnly        bool   `json:"read_only"`
	AutoHandles     bool   `json:"auto_handles"`
}

type cosOrderPatrolOrders struct {
	Total              int            `json:"total"`
	Active             int            `json:"active"`
	SyncAbnormal       int            `json:"sync_abnormal"`
	StatusCounts       map[string]int `json:"status_counts"`
	ActiveStatusCounts map[string]int `json:"active_status_counts"`
	DataUpdatedAt      string         `json:"data_updated_at"`
}

type cosOrderPatrolRules struct {
	Enabled       []string       `json:"enabled"`
	HitOrders     int            `json:"hit_orders"`
	BlockerOrders int            `json:"blocker_orders"`
	HitsByRule    map[string]int `json:"hits_by_rule"`
	HandledRules  []string       `json:"handled_rules"`
}

type cosOrderPatrolHandling struct {
	WorkflowsOpen            int `json:"workflows_open"`
	WorkflowsManualPending   int `json:"workflows_manual_pending"`
	WorkflowsWaiting         int `json:"workflows_waiting"`
	WorkflowsClosedToday     int `json:"workflows_closed_today"`
	DelegationsOpen          int `json:"delegations_open"`
	DelegationsAutopilotOpen int `json:"delegations_autopilot_open"`
	DelegationsEscalated     int `json:"delegations_escalated"`
	DelegationsClosedToday   int `json:"delegations_closed_today"`
	CardsPending             int `json:"cards_pending"`
	CardsDecidedToday        int `json:"cards_decided_today"`
}

type cosOrderPatrolAgent struct {
	Name             string         `json:"name"`
	Status           string         `json:"status"`
	TotalRuns        int            `json:"total_runs"`
	LatestRunAt      string         `json:"latest_run_at"`
	LatestFinishedAt string         `json:"latest_finished_at"`
	LatestTrigger    string         `json:"latest_trigger"`
	LatestError      string         `json:"latest_error"`
	LatestMetrics    map[string]any `json:"latest_metrics"`
}

type cosOrderPatrolAutoAutopilot struct {
	Ran             bool   `json:"ran"`
	Throttled       bool   `json:"throttled"`
	Reason          string `json:"reason"`
	LastRunAt       string `json:"last_run_at"`
	Created         int    `json:"created"`
	Closed          int    `json:"closed"`
	SkippedExisting int    `json:"skipped_existing"`
	SkippedCovered  int    `json:"skipped_covered"`
	Candidates      int    `json:"candidates"`
	Error           string `json:"error"`
}

type cosOrderPatrolAutoAgent struct {
	Ran                bool     `json:"ran"`
	AgentRunID         string   `json:"agent_run_id"`
	Status             string   `json:"status"`
	Reason             string   `json:"reason"`
	Error              string   `json:"error"`
	WorkflowCreated    int      `json:"workflow_created"`
	WorkflowReopened   int      `json:"workflow_reopened"`
	WorkflowAdvanced   int      `json:"workflow_advanced"`
	WorkflowClosed     int      `json:"workflow_closed"`
	WorkflowSuperseded int      `json:"workflow_superseded"`
	ChasedToday        int      `json:"chased_today"`
	NewlyChased        int      `json:"newly_chased"`
	HandledSinceLast   int      `json:"handled_since_last_run"`
	NextAction         string   `json:"next_action"`
	Warnings           []string `json:"warnings"`
}

type cosOrderPatrolAutoActions struct {
	Autopilot cosOrderPatrolAutoAutopilot `json:"autopilot"`
	Agent     cosOrderPatrolAutoAgent     `json:"agent"`
}

type cosOrderPatrolAnomaly struct {
	Key       string           `json:"key"`
	Severity  string           `json:"severity"`
	Label     string           `json:"label"`
	Count     int              `json:"count"`
	PairCount int              `json:"pair_count"`
	Samples   []map[string]any `json:"samples"`
}

type cosOrderPatrolUnhandled struct {
	Orders  int              `json:"orders"`
	Pairs   int              `json:"pairs"`
	Samples []map[string]any `json:"samples"`
}

type cosOrderPatrolStale struct {
	Workflows   int              `json:"workflows"`
	Delegations int              `json:"delegations"`
	Samples     []map[string]any `json:"samples"`
}

type cosOrderPatrolRun struct {
	RunID       string                     `json:"run_id"`
	Bot         cosOrderPatrolBot          `json:"bot"`
	Status      string                     `json:"status"`
	Trigger     string                     `json:"trigger"`
	RequestedBy string                     `json:"requested_by"`
	RanAt       string                     `json:"ran_at"`
	DurationMs  int                        `json:"duration_ms"`
	Orders      cosOrderPatrolOrders       `json:"orders"`
	Rules       cosOrderPatrolRules        `json:"rules"`
	Handling    cosOrderPatrolHandling     `json:"handling"`
	Agent       cosOrderPatrolAgent        `json:"agent"`
	AutoActions *cosOrderPatrolAutoActions `json:"auto_actions"`
	Anomalies   []cosOrderPatrolAnomaly    `json:"anomalies"`
	Unhandled   cosOrderPatrolUnhandled    `json:"unhandled"`
	Stale       cosOrderPatrolStale        `json:"stale"`
	Notes       []string                   `json:"notes"`
}

type cosOrderPatrolHistory struct {
	RunID       string `json:"run_id"`
	RanAt       string `json:"ran_at"`
	Status      string `json:"status"`
	OrdersTotal int    `json:"orders_total"`
	HitOrders   int    `json:"hit_orders"`
	Anomalies   int    `json:"anomalies"`
}

type cosOrderPatrolLatest struct {
	Available       bool                    `json:"available"`
	Reason          string                  `json:"reason"`
	Bot             cosOrderPatrolBot       `json:"bot"`
	IntervalMinutes int                     `json:"interval_minutes"`
	Report          *cosOrderPatrolRun      `json:"report"`
	History         []cosOrderPatrolHistory `json:"history"`
	NextDueAt       string                  `json:"next_due_at"`
}

func (c *cosClient) cosOrderPatrolLatest() (*cosOrderPatrolLatest, error) {
	c.mu.Lock()
	tenant := strings.TrimSpace(c.tenant)
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", fmt.Sprintf("/v1/tenants/%s/order-patrol", tenant), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "订单巡检报告拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosOrderPatrolLatest
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosOrderPatrolRun() (*cosOrderPatrolRun, error) {
	c.mu.Lock()
	tenant := strings.TrimSpace(c.tenant)
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	// 巡检后要先跑值班 Agent/自动调度，可能超过普通 API 的 20 秒客户端超时；
	// 走长超时（与 /chat 一致），否则后端还在处理、前端已报 context deadline exceeded。
	resp, err := c.doLong(http.MethodPost, fmt.Sprintf("/v1/tenants/%s/order-patrol/run", tenant), []byte("{}"), 300*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "立即巡检失败（HTTP %d）", resp.StatusCode)
	}
	var wrap struct {
		OK     bool              `json:"ok"`
		Report cosOrderPatrolRun `json:"report"`
	}
	if err := decodeJSONBody(resp.Body, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Report, nil
}

func (a *App) cosPatrolOpen(s *cosPanel) {
	if s != nil && s.client != nil {
		a.cosWBExecEnsure(s)
	}
	st := cosWBExecGet()
	st.patrolOpen = true
	st.patrolRunErr = ""
}

func cosPatrolNextDue(report *cosOrderPatrolRun, minutes int) string {
	if report == nil || strings.TrimSpace(report.RanAt) == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, report.RanAt)
	if err != nil {
		return ""
	}
	if minutes <= 0 {
		minutes = 30
	}
	return t.Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339)
}

func cosPatrolAnyString(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	case float64:
		return fmt.Sprintf("%v", x)
	}
	return ""
}

func cosPatrolSampleLine(m map[string]any) string {
	parts := make([]string, 0, 6)
	order := cosPatrolAnyString(m["order_no"])
	if order == "" {
		order = cosPatrolAnyString(m["external_id"])
	}
	if order != "" {
		parts = append(parts, order)
	}
	if c := cosPatrolAnyString(m["customer"]); c != "" {
		parts = append(parts, c)
	}
	if rules, ok := m["rules"].([]any); ok && len(rules) > 0 {
		rs := make([]string, 0, len(rules))
		for _, r := range rules {
			if s := cosPatrolAnyString(r); s != "" {
				rs = append(rs, s)
			}
		}
		if len(rs) > 0 {
			parts = append(parts, "规则 "+strings.Join(rs, "/"))
		}
	}
	if rid := cosPatrolAnyString(m["rule_id"]); rid != "" {
		parts = append(parts, rid)
	}
	if title := cosPatrolAnyString(m["title"]); title != "" {
		parts = append(parts, title)
	}
	if obj := cosPatrolAnyString(m["object_id"]); obj != "" {
		parts = append(parts, "对象 "+obj)
	}
	if goal := cosPatrolAnyString(m["goal"]); goal != "" {
		parts = append(parts, goal)
	}
	if er := cosPatrolAnyString(m["error"]); er != "" {
		parts = append(parts, er)
	}
	if len(parts) == 0 {
		if id := cosPatrolAnyString(m["id"]); id != "" {
			parts = append(parts, id)
		}
	}
	if len(parts) == 0 {
		return "（样本字段为空）"
	}
	return cosChatStreamClip(strings.Join(parts, " · "), 160)
}

func cosPatrolTriggerLabel(v string) string {
	switch strings.TrimSpace(v) {
	case "watch":
		return "定时巡检"
	case "manual":
		return "手动巡检"
	}
	return orDash(v)
}

func cosPatrolAgentStatusLabel(v string) string {
	switch strings.TrimSpace(v) {
	case "idle":
		return "未运行"
	case "ok":
		return "成功"
	case "failed":
		return "失败"
	}
	return orDash(v)
}

func cosPatrolStatusLabel(v string) string {
	if v == "" {
		return "未填"
	}
	for _, o := range cosWLOrderStatusOptions() {
		if o[0] == v {
			return o[1]
		}
	}
	return v
}

func cosPatrolStatusCountsLine(m map[string]int) string {
	parts := make([]string, 0, len(m))
	seen := map[string]bool{}
	for _, o := range cosWLOrderStatusOptions() {
		if n := m[o[0]]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", o[1], n))
			seen[o[0]] = true
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if n := m[k]; n > 0 {
			label := k
			if label == "" {
				label = "未填"
			}
			parts = append(parts, fmt.Sprintf("%s %d", label, n))
		}
	}
	if len(parts) == 0 {
		return "暂无"
	}
	return strings.Join(parts, " · ")
}

func cosPatrolRuleCountsLine(m map[string]int) string {
	if len(m) == 0 {
		return "暂无命中"
	}
	type kv struct {
		k string
		n int
	}
	arr := make([]kv, 0, len(m))
	for k, n := range m {
		arr = append(arr, kv{k, n})
	}
	sort.Slice(arr, func(i, j int) bool {
		if arr[i].n != arr[j].n {
			return arr[i].n > arr[j].n
		}
		return arr[i].k < arr[j].k
	})
	parts := make([]string, 0, len(arr))
	for _, x := range arr {
		parts = append(parts, fmt.Sprintf("%s %d", x.k, x.n))
	}
	return strings.Join(parts, " · ")
}

func (a *App) cosPatrolSectionTitle(c *ui.Context, p *theme.Palette, title, sub string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(10, 0, 2, 0).Children(func() {
		ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		if sub != "" {
			ui.Text(c, sub).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).
				Ellipsis("…")
		}
	})
}

func (a *App) cosPatrolKV(c *ui.Context, p *theme.Palette, label, value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Margin(3, 0, 0, 0).Children(func() {
		ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(84)
		ui.Text(c, value).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
	})
}

func (a *App) cosPatrolAnomaly(c *ui.Context, p *theme.Palette, an cosOrderPatrolAnomaly) {
	ink := p.Foreground
	switch an.Severity {
	case "warn":
		ink = cosWBOrangeInk(p)
	case "error":
		ink = p.Destructive
	case "info":
		ink = p.MutedForeground
	}
	countTxt := fmt.Sprintf("%d", an.Count)
	if an.PairCount > 0 && an.PairCount != an.Count {
		countTxt += fmt.Sprintf("（%d 条规则命中）", an.PairCount)
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
		ui.Box(c).Width(6).Height(6).Radius(3).Background(ink).Shrink(0)
		ui.Text(c, an.Label).FontSize(textXs).FontWeight(600).TextColor(ink).Grow(1).MinWidth(0).Wrap()
		ui.Text(c, countTxt).FontSize(textXs).TextColor(ink).Shrink(0)
	})
	for _, sm := range an.Samples {
		if line := cosPatrolSampleLine(sm); line != "" {
			ui.Text(c, "· "+line).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(1, 0, 0, 12).MaxLines(2).Wrap()
		}
	}
}

func (a *App) cosOrderPatrolOverlay(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosWBExecSt
	if st == nil || !st.patrolOpen {
		return
	}
	curW, curH := c.Size()
	width := float32(820)
	if curW < 900 {
		width = curW - 48
	}
	if width < 360 {
		width = 360
	}
	scrollH := curH - 220
	if scrollH < 280 {
		scrollH = 280
	}
	if scrollH > 660 {
		scrollH = 660
	}
	ui.Overlay(c, func() {
		back := ui.ButtonBase(c.Key("cos-patrol-back")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Label("Close").Background(p.Foreground.Alpha(0.18)).Modal()
		if back.Clicked() || back.OverlayShortcut(0, ui.KeyEscape) {
			st.patrolOpen = false
			return
		}
		back.Center()
		back.Children(func() {
			a.cosOrderPatrolPanel(c, s, p, st, width, scrollH)
		})
	})
}

func (a *App) cosOrderPatrolPanel(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWBExecState, width, scrollH float32) {
	canOperate := s != nil && s.client != nil && s.client.cosCanOperate()
	panel := ui.Column(c.Key("cos-patrol-panel")).Width(width).Radius(12).
		Border(1, p.Border).Background(p.Popover)
	panel.Children(func() {
		ui.Row(c).FillWidth().Padding(10, 14, 8, 14).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "订单巡检报告").FontSize(textSm).FontWeight(600).TextColor(cosWBOrangeInk(p)).Shrink(0)
			badge := "每 30 分钟 · 自动处理"
			if st.patrol != nil && st.patrol.Report != nil && st.patrol.Report.Bot.ReadOnly {
				badge = "每 30 分钟 · 只读"
			}
			ui.Text(c, badge).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).
				Padding(1, 6).Radius(4).Border(1, p.Border).Background(p.Muted.Alpha(0.35))
			ui.Box(c).Grow(1)
			if st.patrolRunning {
				ui.Text(c, "巡检中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if canOperate {
				if mgBtn(c.Key(s.key("patrol-run-modal")), p, btnOpt{V: btnGhost, Sm: true, Label: "立即巡检"}).Shrink(0).Clicked() {
					a.cosWBExecRunPatrol(s)
				}
			}
			if mgBtn(c.Key(s.key("patrol-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭"}).Shrink(0).Clicked() {
				st.patrolOpen = false
			}
		})
		ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
		ui.Scroll(c).FillWidth().MaxHeight(scrollH).Children(func() {
			ui.Column(c).FillWidth().Padding(12, 14, 18, 14).Children(func() {
				if st.patrolRunErr != "" {
					ui.Text(c, "立即巡检失败："+cosChatStreamClip(st.patrolRunErr, 160)).FontSize(textXs).
						TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
				}
				latest := st.patrol
				if latest == nil || latest.Report == nil {
					if st.patrolErr != "" && st.patrolDone {
						ui.Text(c, "巡检报告读取失败："+cosChatStreamClip(st.patrolErr, 160)).FontSize(textXs).
							TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					}
					if st.patrolRunning {
						cosLoadingLine(c, p)
						ui.Text(c, "正在巡检全部订单与处理结果，完成后会自动显示报告。").FontSize(textXs).
							TextColor(p.MutedForeground).Wrap()
					} else if !st.patrolDone {
						cosLoadingLine(c, p)
					} else {
						ui.Text(c, "还没有巡检报告。").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Wrap()
						ui.Text(c, "每 30 分钟会自动巡检全部订单状态与处理结果，并先让自动调度/值班 Agent 处理能自动处理的项；也可以点右上角「立即巡检」生成第一份报告。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
					}
					return
				}
				rep := latest.Report
				botName := rep.Bot.Name
				if botName == "" {
					botName = "订单巡检 Bot"
				}
				ui.Text(c, botName+" · 巡检全部订单状态与处理结果").FontSize(textSm).FontWeight(600).
					TextColor(p.Foreground).Wrap()
				meta := fmt.Sprintf("最近巡检 %s · %s · 耗时 %d ms · 状态 %s",
					orDash(cosalertsTime(rep.RanAt)), cosPatrolTriggerLabel(rep.Trigger), rep.DurationMs,
					map[string]string{"ok": "成功"}[rep.Status])
				if rep.Status != "ok" {
					meta = fmt.Sprintf("最近巡检 %s · %s · 耗时 %d ms · 状态 %s",
						orDash(cosalertsTime(rep.RanAt)), cosPatrolTriggerLabel(rep.Trigger), rep.DurationMs, orDash(rep.Status))
				}
				if latest.NextDueAt != "" {
					meta += " · 下次 ≥ " + cosalertsTime(latest.NextDueAt)
				}
				ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				if st.patrolRunning {
					ui.Text(c, "正在重新巡检…").FontSize(textXs).TextColor(cosWBOrangeInk(p)).Margin(3, 0, 0, 0)
				}

				a.cosPatrolSectionTitle(c, p, "全部订单", "含终态与同步异常")
				ui.Text(c, fmt.Sprintf("全部 %d 条 · 在单 %d 条 · 同步异常 %d 条",
					rep.Orders.Total, rep.Orders.Active, rep.Orders.SyncAbnormal)).
					FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
				ui.Text(c, "全部状态："+cosPatrolStatusCountsLine(rep.Orders.StatusCounts)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				ui.Text(c, "在单状态："+cosPatrolStatusCountsLine(rep.Orders.ActiveStatusCounts)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				if rep.Orders.DataUpdatedAt != "" {
					ui.Text(c, "订单数据更新至 "+cosalertsTime(rep.Orders.DataUpdatedAt)).
						FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
				}

				a.cosPatrolSectionTitle(c, p, "规则命中", "按现有确定性规则引擎重算")
				ui.Text(c, fmt.Sprintf("命中订单 %d（阻断 %d）",
					rep.Rules.HitOrders, rep.Rules.BlockerOrders)).
					FontSize(textXs).TextColor(p.Foreground).Margin(3, 0, 0, 0).Wrap()
				ui.Text(c, "规则分布："+cosPatrolRuleCountsLine(rep.Rules.HitsByRule)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()

				a.cosPatrolSectionTitle(c, p, "处理结果", "流程 / 委托 / 确认卡 / 履约值班 Agent")
				h := rep.Handling
				a.cosPatrolKV(c, p, "流程", fmt.Sprintf("在办 %d（人工待办 %d · 等待回读 %d）· 今日关闭 %d",
					h.WorkflowsOpen, h.WorkflowsManualPending, h.WorkflowsWaiting, h.WorkflowsClosedToday))
				a.cosPatrolKV(c, p, "委托", fmt.Sprintf("在办 %d（自动调度 %d · 已升维 %d）· 今日关闭 %d",
					h.DelegationsOpen, h.DelegationsAutopilotOpen, h.DelegationsEscalated, h.DelegationsClosedToday))
				a.cosPatrolKV(c, p, "确认卡", fmt.Sprintf("待你选择 %d · 今日已决定 %d", h.CardsPending, h.CardsDecidedToday))
				agentLine := fmt.Sprintf("%s · %s · 共运行 %d 次", rep.Agent.Name, cosPatrolAgentStatusLabel(rep.Agent.Status), rep.Agent.TotalRuns)
				if rep.Agent.LatestRunAt != "" {
					agentLine += " · 最近 " + cosalertsTime(rep.Agent.LatestRunAt)
				}
				if rep.Agent.LatestError != "" && rep.Agent.Status == "failed" {
					agentLine += " · " + cosChatStreamClip(rep.Agent.LatestError, 80)
				}
				a.cosPatrolKV(c, p, "值班 Agent", agentLine)

				if rep.AutoActions != nil {
					a.cosPatrolSectionTitle(c, p, "本次自动处理", "巡检后先让自动调度/值班 Agent 处理")
					ap := rep.AutoActions.Autopilot
					switch {
					case ap.Error != "":
						ui.Text(c, "自动调度失败："+cosChatStreamClip(ap.Error, 160)).FontSize(textXs).
							TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
					case ap.Throttled:
						ui.Text(c, "自动调度：10 分钟内已跑过，本轮节流（避免重复建单）").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
					case ap.Ran:
						ui.Text(c, fmt.Sprintf("自动调度：新建委托 %d · 核销过时自动委托 %d · 跳过已有 %d · 已有流程/卡接管 %d",
							ap.Created, ap.Closed, ap.SkippedExisting, ap.SkippedCovered)).
							FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
					default:
						reason := ap.Reason
						if reason == "" {
							reason = "未运行"
						}
						ui.Text(c, "自动调度："+reason).FontSize(textXs).TextColor(p.MutedForeground).
							Margin(2, 0, 0, 0).Wrap()
					}
					ag := rep.AutoActions.Agent
					switch {
					case ag.Error != "":
						ui.Text(c, "值班 Agent 失败："+cosChatStreamClip(ag.Error, 160)).FontSize(textXs).
							TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
					case ag.Ran:
						ui.Text(c, fmt.Sprintf("值班 Agent：流程新建 %d / 推进 %d / 关闭 %d / 取代 %d · 今日催办 %d（本轮新增 %d）",
							ag.WorkflowCreated, ag.WorkflowAdvanced, ag.WorkflowClosed, ag.WorkflowSuperseded,
							ag.ChasedToday, ag.NewlyChased)).
							FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
					default:
						if ag.Reason == "watch_cycle_already_ran_agent" {
							ui.Text(c, "值班 Agent：同一轮 watch 已运行，跳过重复执行").
								FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						} else {
							reason := ag.Reason
							if reason == "" {
								reason = "未运行"
							}
							ui.Text(c, "值班 Agent："+reason).FontSize(textXs).TextColor(p.MutedForeground).
								Margin(2, 0, 0, 0).Wrap()
						}
					}
				}

				a.cosPatrolSectionTitle(c, p, "异常与待处理", "能自动处理的已先处理；这里只列剩余项与证据")
				if len(rep.Anomalies) == 0 {
					ui.Text(c, "本轮未发现需提示的异常。").FontSize(textXs).TextColor(p.MutedForeground).
						Margin(3, 0, 0, 0)
				} else {
					for _, an := range rep.Anomalies {
						a.cosPatrolAnomaly(c, p, an)
					}
				}
				if len(rep.Notes) > 0 {
					a.cosPatrolSectionTitle(c, p, "巡检口径", "")
					for _, note := range rep.Notes {
						if strings.TrimSpace(note) != "" {
							ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						}
					}
				}
			})
		})
	})
}
