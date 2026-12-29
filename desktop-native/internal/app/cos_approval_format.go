package app

// 审批卡片的可读化格式（2026-12-27）：
// 原卡片只显示原始 action（platform.group_swap）和通用「换车接替，待确认」，
// 8 张换车审批看起来一模一样；问 Agent 的上下文也只有 action 名，助手没法逐张给建议。
// 这里只从后端 payload 真值（summary / params / preview / autopilot_alert）提取：
// 人类可读标题、触发原因、关键事实；卡片与 COS 助手上下文共用同一套格式，避免两处口径漂移。

import (
	"fmt"
	"strings"
	"time"
)

// cosApprovalActionLabels 与后端/旧控制台同口径的动作中文名；未登记的动作如实回落原始 code。
var cosApprovalActionLabels = map[string]string{
	"platform.group_swap":                        "整组换车",
	"platform.align_day":                         "对账对齐",
	"reconcile.backfill_missing":                 "对账补漏",
	"platform.plan_tune":                         "计划调整",
	"platform.retire_vehicle":                    "车辆退役",
	"platform.change_vehicle":                    "车辆变更",
	"shengbao.purge_objects":                     "清理待删除快照",
	"shengbao.rule_settings":                     "规则参数变更",
	"shengbao.business_action":                   "业务操作",
	"shengbao.business_action.receivable_adjust": "补应收/改账",
	"shengbao.business_action.external_followup": "对外发送/跟进",
	"slack.workflows.update":                     "工作流程变更",
}

func cosApprovalStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func cosApprovalNum(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return v, true
		case int:
			return float64(v), true
		case int64:
			return float64(v), true
		}
	}
	return 0, false
}

func (a cosApproval) summary() map[string]any {
	if s, ok := a.Payload["summary"].(map[string]any); ok {
		return s
	}
	return map[string]any{}
}

func (a cosApproval) params() map[string]any {
	if p, ok := a.Payload["params"].(map[string]any); ok {
		return p
	}
	return map[string]any{}
}

// riskReasons 取 summary.risk.reasons（换车分层策略给的依据）。
func (a cosApproval) riskReasons() []string {
	r, ok := a.summary()["risk"].(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	if list, ok := r["reasons"].([]any); ok {
		for _, x := range list {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	}
	if len(out) == 0 {
		if s := cosApprovalStr(r, "reason"); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (a cosApproval) day() string {
	if d := cosApprovalStr(a.params(), "day"); d != "" {
		return d
	}
	return cosApprovalStr(a.Payload, "day")
}

// cosApprovalShortDay 2026-12-27 → 12-27；非标准格式原样返回。
func cosApprovalShortDay(d string) string {
	if len(d) >= 10 && d[4] == '-' && d[7] == '-' {
		return d[5:10]
	}
	return d
}

// taskBriefs 取审批涉及的任务（preview[].tasks[]，带计划发车时间）；没有则回落 params.task_nos。
func (a cosApproval) taskBriefs() []string {
	var out []string
	if pv, ok := a.Payload["preview"].([]any); ok {
		for _, row := range pv {
			m, ok := row.(map[string]any)
			if !ok {
				continue
			}
			tasks, ok := m["tasks"].([]any)
			if !ok {
				continue
			}
			for _, t := range tasks {
				tm, ok := t.(map[string]any)
				if !ok {
					continue
				}
				no := cosApprovalStr(tm, "task_no")
				if no == "" {
					continue
				}
				brief := no
				if at := cosApprovalStr(tm, "planned_depart_at"); at != "" {
					if i := strings.Index(at, "T"); i >= 0 && len(at) >= i+6 {
						brief += "（" + at[i+1:i+6] + " 计划发车）"
					}
				}
				out = append(out, brief)
			}
		}
	}
	if len(out) == 0 {
		if list, ok := a.params()["task_nos"].([]any); ok {
			for _, x := range list {
				if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
		}
	}
	return out
}

func (a cosApproval) taskCount() (int, bool) {
	if n, ok := cosApprovalNum(a.summary(), "task_count"); ok {
		return int(n), true
	}
	if briefs := a.taskBriefs(); len(briefs) > 0 {
		return len(briefs), true
	}
	return 0, false
}

// cosApprovalActionText 审批动作的界面中文名：已知动作映射中文，业务动作按 kind 细化，
// 未知动作给中性中文（原始 action 只进技术详情/助手上下文）。
func cosApprovalActionText(ap cosApproval) string {
	if l, ok := cosApprovalActionLabels[strings.TrimSpace(ap.Action)]; ok {
		return l
	}
	if ap.Action == "shengbao.business_action" {
		switch strings.TrimSpace(cosApprovalStr(ap.params(), "kind")) {
		case "receivable_adjust":
			return "补应收/改账"
		case "external_followup":
			return "对外发送/跟进"
		case "":
			return "业务操作"
		default:
			return "业务操作"
		}
	}
	switch {
	case strings.Contains(ap.Action, "receivable_adjust"):
		return "补应收/改账"
	case strings.Contains(ap.Action, "external_followup"):
		return "对外发送/跟进"
	case strings.Contains(ap.Action, "workflow"):
		return "工作流程变更"
	}
	return "其他审批事项"
}

// cosApprovalDisplayTitle 界面标题：优先可读摘要/title，未知动作回落中性中文而不是裸 code。
func cosApprovalDisplayTitle(ap cosApproval) string {
	t := firstLine(ap.describe())
	if t == "" || t == ap.Action {
		t = ap.title()
	}
	if t == "" || t == ap.Action || t == "待批审批" {
		t = cosApprovalActionText(ap)
	}
	return t
}

// actionLabel 动作的中文名；未登记时如实回落原始 action（仅技术/助手上下文用）。
func (a cosApproval) actionLabel() string {
	if l, ok := cosApprovalActionLabels[a.Action]; ok {
		return l
	}
	if a.Action != "" {
		return a.Action
	}
	return "待批审批"
}

// title 人类可读标题：车辆、日期、趟数等关键区分信息全部进标题，避免 8 张卡长得一样。
func (a cosApproval) title() string {
	switch a.Action {
	case "platform.group_swap":
		sm, par := a.summary(), a.params()
		oldv := cosApprovalStr(sm, "old_vehicle_plate", "old_vehicle_code")
		if oldv == "" {
			oldv = cosApprovalStr(par, "old_vehicle")
		}
		newv := cosApprovalStr(sm, "new_vehicle_plate", "new_vehicle_code")
		if newv == "" {
			newv = cosApprovalStr(par, "new_vehicle")
		}
		parts := []string{"整组换车"}
		if d := a.day(); d != "" {
			parts = append(parts, cosApprovalShortDay(d))
		}
		if oldv != "" || newv != "" {
			parts = append(parts, strings.TrimSpace(oldv+" → "+newv))
		}
		if tc, ok := a.taskCount(); ok {
			if tc == 0 {
				parts = append(parts, "无任务 · 换车储备/补能")
			} else {
				parts = append(parts, fmt.Sprintf("%d 趟待发车", tc))
			}
		}
		return strings.Join(parts, " · ")
	case "reconcile.backfill_missing":
		sm := a.summary()
		parts := []string{"对账补漏"}
		if d := a.day(); d != "" {
			parts = append(parts, d)
		}
		if n, ok := cosApprovalNum(sm, "eligible_count"); ok {
			parts = append(parts, fmt.Sprintf("拟补 %d 条", int(n)))
		}
		if cents := a.amountCents(); cents > 0 {
			parts = append(parts, fmt.Sprintf("¥%.2f", float64(cents)/100))
		}
		return strings.Join(parts, " · ")
	case "shengbao.purge_objects":
		return cosPurgeTitles(a)
	case "platform.align_day":
		sm := a.summary()
		parts := []string{"对账对齐"}
		if d := a.day(); d != "" {
			parts = append(parts, cosApprovalShortDay(d))
		}
		if n, ok := cosApprovalNum(sm, "changed"); ok {
			parts = append(parts, fmt.Sprintf("%d 条差异", int(n)))
		}
		if b, ok := a.Payload["batch"].(map[string]any); ok {
			idx, ok1 := cosApprovalNum(b, "index")
			total, ok2 := cosApprovalNum(b, "total")
			if ok1 && ok2 && total > 1 {
				parts = append(parts, fmt.Sprintf("第 %d/%d 批", int(idx), int(total)))
			}
		}
		return strings.Join(parts, " · ")
	default:
		return a.actionLabel()
	}
}

// facts 卡片第二层关键事实（每行一条，最多保留 3 个任务号避免卡片过长）。
func (a cosApproval) facts() []string {
	var out []string
	switch a.Action {
	case "shengbao.purge_objects":
		out = append(out, fmt.Sprintf("%d 条订单快照（清理候选）", cosPurgeCount(a)))
		if r := cosPurgeReason(a); r != "" {
			out = append(out, "理由："+r)
		}
		if who := cosMemberLabel(cosPurgeRequester(a)); who != "" {
			out = append(out, "申请人："+who)
		}
		if ids := cosPurgeIDs(a); len(ids) > 0 {
			shown, tail := ids, ""
			if len(shown) > 3 {
				tail = fmt.Sprintf(" 等 %d 条", len(shown))
				shown = shown[:3]
			}
			out = append(out, "关联单号："+strings.Join(shown, "、")+tail)
		}
		return out
	case "platform.group_swap":
		sm := a.summary()
		var bits []string
		if b, ok := cosApprovalNum(sm, "battery_pct"); ok {
			bits = append(bits, fmt.Sprintf("新车电量 %d%%", int(b)))
		}
		if st := cosApprovalStr(sm, "new_vehicle_status"); st != "" {
			lbl := cosHumanTerm(st)
			if lbl == "" {
				if cosHumanHasHan(st) {
					lbl = st
				} else {
					lbl = "其他状态"
				}
			}
			bits = append(bits, "新车状态 "+lbl)
		}
		if cc, ok := cosApprovalNum(sm, "conflict_count"); ok && cc > 0 {
			bits = append(bits, fmt.Sprintf("冲突任务 %d 个", int(cc)))
		}
		if gate := strings.TrimSpace(cosApprovalStr(a.Payload, "assign_gate")); gate != "" {
			if t := cosHumanTerm(gate); t != "" {
				gate = t
			} else if !cosHumanHasHan(gate) {
				gate = "已检查"
			}
			bits = append(bits, "派车闸："+gate)
		}
		if warn, ok := sm["billing_warn"].(bool); ok && warn {
			bits = append(bits, "有计费告警")
		}
		if reasons := a.riskReasons(); len(reasons) > 0 {
			bits = append(bits, "风险依据："+strings.Join(reasons, "；"))
		}
		if len(bits) > 0 {
			out = append(out, strings.Join(bits, " · "))
		}
		if briefs := a.taskBriefs(); len(briefs) > 0 {
			shown, tail := briefs, ""
			if len(shown) > 3 {
				tail = fmt.Sprintf(" 等 %d 趟", len(shown))
				shown = shown[:3]
			}
			out = append(out, "涉及任务："+strings.Join(shown, "、")+tail)
		}
		if len(a.riskReasons()) == 0 {
			if r := strings.TrimSpace(a.risk()); r != "" {
				out = append(out, "风险："+riskLabel(r))
			}
		}
	case "reconcile.backfill_missing":
		sm := a.summary()
		if n, ok := cosApprovalNum(sm, "skipped"); ok {
			out = append(out, fmt.Sprintf("未计费/无价跳过 %d 条", int(n)))
		}
		if list, ok := a.params()["task_nos"].([]any); ok && len(list) > 0 {
			out = append(out, fmt.Sprintf("本批范围 %d 个任务编号", len(list)))
		}
	case "platform.align_day":
		sm := a.summary()
		var bits []string
		for _, pair := range []struct{ key, label string }{
			{"amount_changed", "金额"}, {"time_changed", "时间"},
			{"status_changed", "状态"}, {"evidence_changed", "证据"},
		} {
			if n, ok := cosApprovalNum(sm, pair.key); ok {
				bits = append(bits, fmt.Sprintf("%s %d 条", pair.label, int(n)))
			}
		}
		if len(bits) > 0 {
			out = append(out, "本批要改："+strings.Join(bits, " · "))
		}
		if list, ok := a.params()["task_nos"].([]any); ok && len(list) > 0 {
			out = append(out, fmt.Sprintf("本批范围 %d 个任务编号", len(list)))
		}
	}
	return out
}

// when 提出时间（本地时区，MM-DD HH:MM）；解析失败原样返回。
func (a cosApproval) when() string {
	s := strings.TrimSpace(a.RequestedAt)
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.Local().Format("01-02 15:04")
	}
	return s
}

// metaLine 卡片底部元信息：提出时间 / 发起人 / 过期时间 / 审批 ID。
func (a cosApproval) metaLine() string {
	var bits []string
	if w := a.when(); w != "" {
		bits = append(bits, "提出 "+w)
	}
	if src := cosApprovalStr(a.Payload, "requested_by", "source"); src != "" {
		bits = append(bits, "发起人 "+src)
	}
	if a.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, a.ExpiresAt); err == nil {
			bits = append(bits, "过期 "+t.Local().Format("01-02 15:04"))
		}
	}
	if a.ID != "" {
		bits = append(bits, "审批 "+a.ID)
	}
	return strings.Join(bits, " · ")
}

// promptLine 给 COS 助手上下文的一行摘要（含动作、风险、触发原因、关键事实、审批 ID）。
func (a cosApproval) promptLine() string {
	parts := []string{a.title()}
	if r := strings.TrimSpace(a.risk()); r != "" {
		parts = append(parts, "风险 "+riskLabel(r))
	}
	if why := strings.TrimSpace(a.describe()); why != "" && why != a.title() {
		parts = append(parts, "触发/说明："+why)
	}
	parts = append(parts, a.facts()...)
	if a.Action != "" {
		parts = append(parts, "动作 "+a.Action)
	}
	if a.ID != "" {
		parts = append(parts, "审批 "+a.ID)
	}
	return strings.Join(parts, "；")
}
