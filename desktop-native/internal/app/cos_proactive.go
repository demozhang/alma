package app

// 工作台「主动巡检」待办详情 + 可处理（2026-12-28 派单·创始人「告警什么的运营详情
// 都没有 也不能处理」）。
//
// 真值（值班 + 本会话 curl 实测 2026-12-28，无人车 TEN-2304）：
//   GET /v1/tenants/{t}/agent/proactive/runs/{id} → {"run": {id, trigger, goal, day,
//     status, duration_ms, steps[], summary:{status, day, alerts, drafted, existing,
//     cooldown, skipped, candidate_source, candidate_errors[], drafts[], manual_alerts[]}}}
//     drafts[] 一条：{approval_id, status("pending"…), old_vehicle, new_vehicle,
//       old_plate, new_plate, task_count, reason, existing, candidate_rule,
//       candidate_rank, candidate_evidence{…}, candidate_options[]}
//     实测最新 run PRA-F89C…：alerts=15, drafted=9, existing=2, cooldown=1, skipped=3,
//       drafts=11, manual_alerts=[]（全被自动草稿/跳过处理了）。
//   inbox 的 proactive 项：{bucket:"proactive", ref_type:"proactive_run",
//     ref_id:"PRA-…", title:"主动巡检：告警 15 · 换车草稿 33 · 需人工看 0 · 15 轮", …}。
//   draft.approval_id 就是一张待批（platform.group_swap）——「去审批」走既有双栏 +
//   既有 cosDecide（写口已存在，不新造）。
//   manual_alerts[] 条目是告警 dict（含 text 字段：low_battery/late 的已自动生成草稿，
//   其余 kind 进 manual_alerts）——有就列 text，没有就如实说只看计数。

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosProactiveDraft struct {
	ApprovalID    string `json:"approval_id"`
	Status        string `json:"status"`
	OldVehicle    string `json:"old_vehicle"`
	NewVehicle    string `json:"new_vehicle"`
	OldPlate      string `json:"old_plate"`
	NewPlate      string `json:"new_plate"`
	TaskCount     int    `json:"task_count"`
	Reason        string `json:"reason"`
	Existing      bool   `json:"existing"`
	CandidateRank int    `json:"candidate_rank"`
}

type cosProactiveSummary struct {
	Status          string                       `json:"status"`
	Day             string                       `json:"day"`
	Alerts          int                          `json:"alerts"`
	Drafted         int                          `json:"drafted"`
	Existing        int                          `json:"existing"`
	Cooldown        int                          `json:"cooldown"`
	Skipped         int                          `json:"skipped"`
	Drafts          []cosProactiveDraft          `json:"drafts"`
	ManualAlerts    []json.RawMessage            `json:"manual_alerts"`
	CandidateSource string                       `json:"candidate_source"`
	CandidateErrors []cosProactiveCandidateError `json:"candidate_errors"`
}

// cosProactiveStep 规则巡检的一步扫描证据（observe_plan_draft / verify_drafts / receipt）。
type cosProactiveStep struct {
	Seq     int                     `json:"seq"`
	Name    string                  `json:"name"`
	Status  string                  `json:"status"`
	Summary string                  `json:"summary"`
	Drafts  []cosProactiveStepDraft `json:"drafts"`
}

// cosProactiveStepDraft 回读草稿状态的一步（status=missing 表示未核实到审批）。
type cosProactiveStepDraft struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// cosProactiveCandidateError 候选未生成草稿的真实原因（未核实/跳过，不伪装成 0 异常）。
type cosProactiveCandidateError struct {
	OldVehicle string `json:"old_vehicle"`
	Candidate  string `json:"candidate"`
	Error      string `json:"error"`
}

type cosProactiveRun struct {
	ID           string              `json:"id"`
	Trigger      string              `json:"trigger"`
	ControlledBy string              `json:"controlled_by"`
	Goal         string              `json:"goal"`
	Day          string              `json:"day"`
	Status       string              `json:"status"`
	Error        string              `json:"error"`
	DurationMs   *int64              `json:"duration_ms"`
	Summary      cosProactiveSummary `json:"summary"`
	Steps        []cosProactiveStep  `json:"steps"`
	CreatedAt    string              `json:"created_at"`
	FinishedAt   string              `json:"finished_at"`
}

type cosProState struct {
	loading bool
	err     string
	run     *cosProactiveRun
}

// cosProByID 巡检 run 详情缓存（按 ref_id；同会话内不重复拉）。
var cosProByID = map[string]*cosProState{}

// proactiveRun GET /agent/proactive/runs/{id}（只读）。
func (c *cosClient) proactiveRun(id string) (*cosProactiveRun, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/agent/proactive/runs/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "巡检详情拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out struct {
		Run *cosProactiveRun `json:"run"`
	}
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	if out.Run == nil {
		return nil, fmt.Errorf("巡检详情为空（响应里没有 run）")
	}
	return out.Run, nil
}

// cosProEnsure 懒拉某 run 详情（幂等）。
func (a *App) cosProEnsure(s *cosPanel, id string) {
	st := cosProByID[id]
	if st == nil {
		st = &cosProState{}
		cosProByID[id] = st
	}
	if st.loading || st.run != nil {
		return
	}
	c := s.client
	if c == nil {
		return
	}
	st.loading, st.err = true, ""
	go func() {
		run, err := c.proactiveRun(id)
		a.cosMutateState(s, func() {
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.run = run
		})
	}()
}

// cosProCountLine 一行计数（纯函数，测试靶）：
// 「告警 N · 换车草稿 N（其中已存在 N 张）· 冷却 N · 跳过 N」——冷却 0 时不写。
func cosProCountLine(sum cosProactiveSummary) string {
	line := fmt.Sprintf("告警 %d · 换车草稿 %d（其中已存在 %d 张）", sum.Alerts, sum.Drafted, sum.Existing)
	if sum.Cooldown > 0 {
		line += fmt.Sprintf(" · 冷却 %d", sum.Cooldown)
	}
	line += fmt.Sprintf(" · 跳过 %d", sum.Skipped)
	return line
}

// cosProAlertText manual_alerts 一条的展示文本（纯函数）：有 text 用 text，
// 否则原文（截断），不编。
func cosProAlertText(raw json.RawMessage) string {
	var o struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &o) == nil && strings.TrimSpace(o.Text) != "" {
		return strings.TrimSpace(o.Text)
	}
	s := strings.TrimSpace(string(raw))
	if len([]rune(s)) > 120 {
		s = string([]rune(s)[:120]) + "…"
	}
	return s
}

// cosProDraftStatus 草稿状态 → 中文 + 语义色（纯函数思路：显示词分离便于测试）。
func cosProDraftStatusLabel(st string) string {
	switch st {
	case "pending":
		return "待批"
	case "approved":
		return "已批"
	case "rejected":
		return "已驳"
	case "expired":
		return "已过期"
	case "":
		return "—"
	}
	return st
}

// cosProactiveSection 卡片里的「看详情 ▾」+就地展开区（cosWbTodoRow / cosTodoCard 共用）。
func (a *App) cosProactiveSection(c *ui.Context, s *cosPanel, p *theme.Palette, it cosInboxItem) {
	if it.Bucket != "proactive" {
		return
	}
	key := "wb-pro-" + it.RefID
	open := cosapprUI().expanded[key]
	lbl := "看详情 ▾"
	if open {
		lbl = "收起 ▴"
	}
	// 行内小文字钮（包在 Row 里：Column 裸 Button 会被拉满整行）。
	ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key(s.key(key))).Shrink(0).Label(lbl)
		b.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.MutedForeground) })
		if b.Clicked() {
			ast := cosapprUI()
			if ast.expanded[key] {
				delete(ast.expanded, key)
			} else {
				ast.expanded[key] = true
			}
		}
	})
	if !open {
		return
	}
	a.cosProEnsure(s, it.RefID)
	a.cosProactiveDetail(c, s, p, it.RefID)
}

// cosProactiveDetail 主动巡检详情：一行计数 + 草稿列表（≤10 条+显示全部）+ 告警明细。
func (a *App) cosProactiveDetail(c *ui.Context, s *cosPanel, p *theme.Palette, id string) {
	st := cosProByID[id]
	if st == nil || (st.loading && st.run == nil) {
		cosLoadingLine(c, p)
		return
	}
	if st.err != "" && st.run == nil {
		ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
			cosErrLine(c, p, st.err)
			rb := ui.ButtonBase(c.Key(s.key("pro-retry-" + id))).Shrink(0).Label("重试")
			rb.Children(func() { ui.Text(c, "重试").FontSize(textXs).TextColor(p.MutedForeground) })
			if rb.Clicked() {
				delete(cosProByID, id)
				a.cosProEnsure(s, id)
			}
		})
		return
	}
	run := st.run
	sum := run.Summary
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(8).Radius(radiusXs).
		Background(p.Muted.Alpha(0.35)).Children(func() {
		// 1) 一行计数
		ui.Text(c, cosProCountLine(sum)).FontSize(textXs).TextColor(p.Foreground).Wrap()
		// 2) 草稿列表（最多 10 条 + 显示全部）
		allKey := "wb-pro-all-" + id
		showAll := cosapprUI().expanded[allKey]
		n := len(sum.Drafts)
		limit := n
		if !showAll && limit > 10 {
			limit = 10
		}
		for i := 0; i < limit; i++ {
			a.cosProDraftRow(c, s, p, sum.Drafts[i])
		}
		if n > 10 && !showAll {
			mb := ui.ButtonBase(c.Key(s.key(allKey))).Shrink(0).Margin(4, 0, 0, 0).
				Label(fmt.Sprintf("显示全部 %d 条 ▾", n))
			mb.Children(func() {
				ui.Text(c, fmt.Sprintf("显示全部 %d 条 ▾", n)).FontSize(textXs).TextColor(p.MutedForeground)
			})
			if mb.Clicked() {
				cosapprUI().expanded[allKey] = true
			}
		}
		// 3) 告警明细：manual_alerts 有就列；没有如实说只看计数（不编）
		if len(sum.ManualAlerts) > 0 {
			for _, raw := range sum.ManualAlerts {
				if txt := cosProAlertText(raw); txt != "" {
					ui.Text(c, "告警："+txt).Selectable().FontSize(textXs).TextColor(p.MutedForeground).
						Margin(2, 0, 0, 0).Wrap()
				}
			}
		} else {
			ui.Text(c, "该 run 仅给计数，逐条告警可在原生「运维与智能」页或 proactive run 查看").FontSize(textXs).
				TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
	})
}

// cosProDraftTitle 草稿行文本（显示/复制共用；纯函数，测试靶）：
//
//	· 有车牌 → 「鲁B20130T → 鲁B20109T」（实测 run drafts[0..] 有 old_plate/new_plate）
//	· 缺车牌（实测 drafts[2]/[3] plate=None、candidate_evidence.plate_no 也 None）
//	  → 「车架号 <vehicle_code> → 车架号 <vehicle_code>（车牌缺）」——如实标，不编车牌
func cosProDraftTitle(d cosProactiveDraft) string {
	side := func(plate, code string) string {
		if p := strings.TrimSpace(plate); p != "" {
			return p
		}
		if c := strings.TrimSpace(code); c != "" {
			return "车架号 " + c
		}
		return "—"
	}
	t := side(d.OldPlate, d.OldVehicle) + " → " + side(d.NewPlate, d.NewVehicle)
	if strings.TrimSpace(d.OldPlate) == "" || strings.TrimSpace(d.NewPlate) == "" {
		t += "（车牌缺）"
	}
	return t
}

// cosProDraftRow 一条草稿：旧车牌 → 新牌 · 状态徽标 · 「去审批」（选中进审批双栏+刷新待批）。
// 缺车牌时如实显示车架号+「车牌缺」（cosProDraftTitle）；行文本可选中复制 + 复制钮。
func (a *App) cosProDraftRow(c *ui.Context, s *cosPanel, p *theme.Palette, d cosProactiveDraft) {
	title := cosProDraftTitle(d)
	if strings.TrimSpace(d.OldVehicle) == "" && strings.TrimSpace(d.NewVehicle) == "" &&
		strings.TrimSpace(d.OldPlate) == "" && strings.TrimSpace(d.NewPlate) == "" && d.ApprovalID == "" {
		return // 什么都没有的行不画
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, title).Selectable().FontSize(textXs).TextColor(p.Foreground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		// 复制钮（同抽屉消息复制模式）：草稿行文本进剪贴板。
		if (ghostIcon{w: 19.5, radius: radiusMd, icon: 11.4, fg: p.MutedForeground, hoverBg: p.Muted.Alpha(.5)}).build(c, p, luCopy, "复制").Clicked() {
			c.WriteClipboard(title + " · " + cosProDraftStatusLabel(d.Status) + " " + d.ApprovalID)
		}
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
		if d.ApprovalID != "" {
			gb := ui.ButtonBase(c.Key(s.key("pro-draft-" + d.ApprovalID))).Shrink(0).Label("去审批")
			gb.Children(func() { ui.Text(c, "去审批").FontSize(textXs).TextColor(p.Primary) })
			if gb.Clicked() {
				cosapprUI().selected = d.ApprovalID
				a.cosRefreshMain(s) // 新草稿可能还不在待批列表里：刷新后「去审批」能选到
				a.cosEnterSection(s, cosSecApprovals)
			}
		}
	})
}
