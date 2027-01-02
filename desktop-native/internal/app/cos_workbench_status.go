package app

// Orca 式状态分组（2026-12-31 创始人参考 Orca 右栏）：
// 需要你选择 / 进行中 / 等待中 / 已计划 / 已关闭 / 自动化。
// - 需要你选择 = 待确认卡（approve/reject）
// - 进行中 = 流程人工步 / 委托催办（todo 非卡片）
// - 等待中 = 等源端回读/别人（waiting）
// - 已计划 = 确认卡/委托的 future remind_at / escalate_at（真值，不估算）
// - 已关闭 = 今日已关闭的具体流程/委托/决定卡（后端 done_items）
// - 自动化 = 自动调度 status（GET /autopilot/status）+ 启用的自动化规则（GET /slack/automation-rules）

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type cosAutopilotStatus struct {
	LastRunAt           string `json:"last_run_at"`
	OpenAutoDelegations int    `json:"open_auto_delegations"`
	ThrottleSeconds     int    `json:"throttle_seconds"`
	Note                string `json:"note"`
}

func (c *cosClient) cosAutopilotStatus() (*cosAutopilotStatus, error) {
	c.mu.Lock()
	tenant := strings.TrimSpace(c.tenant)
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", fmt.Sprintf("/v1/tenants/%s/autopilot/status", tenant), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "自动调度状态读取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosAutopilotStatus
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type cosWBExecState struct {
	tenant        string
	loading       bool
	rulesDone     bool
	apDone        bool
	patrolDone    bool
	rules         []cosAutomationRule
	rulesErr      string
	ap            *cosAutopilotStatus
	apErr         string
	patrol        *cosOrderPatrolLatest
	patrolErr     string
	patrolOpen    bool
	patrolRunning bool
	patrolRunErr  string
}

var cosWBExecSt *cosWBExecState

func cosWBExecGet() *cosWBExecState {
	if cosWBExecSt == nil {
		cosWBExecSt = &cosWBExecState{}
	}
	return cosWBExecSt
}

func cosWBExecInvalidate() {
	cosWBExecSt = nil
}

// cosWBExecInvalidateRules 自动化规则保存/删除后让右栏缓存失效，下一帧重新拉真值；
// 不丢自动调度状态/巡检报告，避免整个右栏闪回加载态。
func cosWBExecInvalidateRules(tenant string) {
	st := cosWBExecSt
	if st == nil || (tenant != "" && st.tenant != tenant) {
		return
	}
	st.rulesDone, st.rules, st.rulesErr = false, nil, ""
}

// cosWBExecEnsure 每个租户各拉一次：自动调度状态 + 自动化规则（失败不连累工作台，分组里如实显示）。
func (a *App) cosWBExecEnsure(s *cosPanel) {
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st := cosWBExecSt
	if st == nil || st.tenant != cur {
		st = &cosWBExecState{tenant: cur}
		cosWBExecSt = st
	}
	if st.loading || (st.rulesDone && st.apDone && st.patrolDone) {
		return
	}
	needRules, needAP, needPatrol := !st.rulesDone, !st.apDone, !st.patrolDone
	st.loading = true
	client := s.client
	go func() {
		var rules []cosAutomationRule
		var rulesErr string
		var ap *cosAutopilotStatus
		var apErr string
		var patrol *cosOrderPatrolLatest
		var patrolErr string
		if needPatrol {
			if r, err := client.cosOrderPatrolLatest(); err != nil {
				patrolErr = err.Error()
			} else {
				patrol = r
			}
		}
		if needRules {
			if r, err := client.cosAutomationRulesFor(cur); err != nil {
				rulesErr = err.Error()
			} else {
				rules = r
			}
		}
		if needAP {
			if r, err := client.cosAutopilotStatus(); err != nil {
				apErr = err.Error()
			} else {
				ap = r
			}
		}
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if cosWBExecSt == nil || cosWBExecSt != st || cosWBExecSt.tenant != cur {
				return
			}
			st.loading = false
			if needRules {
				st.rulesDone = true
				st.rules, st.rulesErr = rules, rulesErr
			}
			if needAP {
				st.apDone = true
				st.ap, st.apErr = ap, apErr
			}
			if needPatrol {
				st.patrolDone = true
				st.patrol, st.patrolErr = patrol, patrolErr
			}
		})
	}()
}

// cosWBExecRunPatrol 点「立即巡检」：后端巡检后先自动处理（自动调度/值班 Agent）再出报告；
// 结果回填右栏并自动打开报告，同时刷新收件箱与自动调度状态。
func (a *App) cosWBExecRunPatrol(s *cosPanel) {
	if s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st := cosWBExecGet()
	if st.tenant != cur {
		st = &cosWBExecState{tenant: cur}
		cosWBExecSt = st
	}
	if st.patrolRunning {
		return
	}
	st.patrolRunning = true
	st.patrolRunErr = ""
	st.patrolOpen = true
	client := s.client
	go func() {
		report, err := client.cosOrderPatrolRun()
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if cosWBExecSt != st || cosWBExecSt == nil {
				return
			}
			st.patrolRunning = false
			if err != nil {
				st.patrolRunErr = err.Error()
				return
			}
			if report == nil {
				st.patrolRunErr = "巡检接口未返回报告"
				return
			}
			latest := st.patrol
			if latest == nil {
				latest = &cosOrderPatrolLatest{}
			}
			latest.Available = true
			latest.Bot = report.Bot
			latest.IntervalMinutes = report.Bot.IntervalMinutes
			if latest.IntervalMinutes <= 0 {
				latest.IntervalMinutes = 30
			}
			latest.Report = report
			latest.NextDueAt = cosPatrolNextDue(report, latest.IntervalMinutes)
			latest.Reason = ""
			st.patrol = latest
			st.patrolDone = true
			st.patrolErr = ""
			st.patrolRunErr = ""
			// 巡检触发的自动处理可能新建/关闭委托或流程：刷新自动调度状态与收件箱，
			// 让右栏列表/计数下一帧反映真实结果（不依赖手工刷新）。
			ex := cosWBExecGet()
			if ex.tenant == cur {
				ex.apDone = false
			}
			a.cosWIFetch(s)
			// 全部任务列表也刷新：巡检可能自动建/关流程或委托，不能等用户手点刷新。
			if cosTasksSt != nil && cosTasksSt.data != nil {
				a.cosTasksFetch(s)
			}
		})
	}()
}

func cosWBEnabledRules(st *cosWBExecState) []cosAutomationRule {
	if st == nil || st.rules == nil {
		return nil
	}
	out := make([]cosAutomationRule, 0, len(st.rules))
	for _, r := range st.rules {
		if r.Enabled {
			out = append(out, r)
		}
	}
	return out
}

func cosWBTriggerLabel(trigger string) string {
	switch strings.TrimSpace(trigger) {
	case "mention":
		return "@ 触发"
	case "keyword":
		return "关键词"
	case "app.action":
		return "应用动作"
	case "app.webhook":
		return "Webhook"
	case "app.intake":
		return "应用接入"
	case "schedule.cron":
		return "定时触发"
	}
	return "事件触发"
}

func cosWBCountCards(items []cosWorkInboxItem) int {
	n := 0
	for _, it := range items {
		if it.Kind == "card" {
			n++
		}
	}
	return n
}

func cosWBItemStatusLabel(it cosWorkInboxItem) string {
	switch it.State {
	case "waiting":
		return "等结果"
	case "done":
		return "已完成"
	}
	if it.Kind == "card" {
		return "需要你决定"
	}
	return "处理中"
}

// cosWBPlanTimeLabel：只按真实时间格式化为「今天 HH:MM / 明天 HH:MM / MM-DD HH:MM」。
func cosWBPlanTimeLabel(t, now time.Time) string {
	lt, ln := t.In(time.Local), now.In(time.Local)
	y1, m1, d1 := lt.Date()
	y2, m2, d2 := ln.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return "今天 " + lt.Format("15:04")
	}
	ty, tm, td := ln.AddDate(0, 0, 1).Date()
	if y1 == ty && m1 == tm && d1 == td {
		return "明天 " + lt.Format("15:04")
	}
	return lt.Format("01-02 15:04")
}

type cosWBPlannedEvent struct {
	At        time.Time
	Kind      string // 提醒 / 升级
	Item      cosWorkInboxItem
	TimeLabel string
}

// cosWBPlannedEvents 已计划 = 未关闭事项上未来的提醒/升级时间（只读真值，不预测）。
func cosWBPlannedEvents(d *cosWorkInboxResp, role string) []cosWBPlannedEvent {
	if d == nil {
		return nil
	}
	now := time.Now()
	out := make([]cosWBPlannedEvent, 0, 8)
	for _, it := range d.Items {
		if role != "" && it.RoleKey != role {
			continue
		}
		if it.State == "done" {
			continue
		}
		for _, ev := range []struct{ at, kind string }{
			{it.RemindAt, "提醒"}, {it.EscalateAt, "升级"},
		} {
			raw := strings.TrimSpace(ev.at)
			if raw == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil || !t.After(now) {
				continue
			}
			out = append(out, cosWBPlannedEvent{
				At: t, Kind: ev.kind, Item: it, TimeLabel: cosWBPlanTimeLabel(t, now),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

func cosWBDoneItems(d *cosWorkInboxResp, role string) []cosWorkInboxItem {
	if d == nil {
		return nil
	}
	out := make([]cosWorkInboxItem, 0, len(d.DoneItems))
	for _, it := range d.DoneItems {
		if role != "" && it.RoleKey != role {
			continue
		}
		out = append(out, it)
	}
	return out
}
