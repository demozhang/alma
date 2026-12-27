package app

// 2026-12-27 审批卡片可读化守卫：用户截图里 8 张 platform.group_swap 卡片一模一样，
// 问 Agent 上下文也只有 action 名。这里锁死：卡片标题/事实带车辆、日期、趟数、任务号、
// 风险与触发原因；助手上下文逐张编号列出这些信息并能区分；风险对象 {level,reasons} 能解析。

import (
	"encoding/json"
	"strings"
	"testing"
)

const cosTestGroupSwapPayload = `{
  "intent_type":"platform.group_swap",
  "params":{"day":"2026-12-27","old_vehicle":"LHTCA2B3XSA6JA008","new_vehicle":"LHTDA4B42SABKA089","allow_conflict":false,"source":"ops-autopilot"},
  "day":"2026-12-27",
  "summary":{"task_count":1,"old_vehicle_code":"LHTCA2B3XSA6JA008","old_vehicle_plate":"鲁B50301T","new_vehicle_code":"LHTDA4B42SABKA089","new_vehicle_plate":"鲁B20104T","new_vehicle_status":"online","battery_pct":68.0,"conflict_count":0,"conflict_task_nos":[],"assign_gate":"","billing_warn":false,"eligible":true,"risk":{"level":"low","reasons":["候选车在线且任务 ≤3 且无计费告警"]}},
  "preview":[{"date":"2026-12-27","old_vehicle_plate":"鲁B50301T","new_vehicle_plate":"鲁B20104T","task_count":1,"tasks":[{"task_id":277505,"task_no":"DP-261227-079-2","planned_depart_at":"2026-12-27T15:50:00"}]}],
  "requested_by":"ops-autopilot","source":"ops-autopilot","autopilot_reason":"late","autopilot_alert":"任务 DP-261227-079-2 已过计划发车 22 分钟仍未发车（鲁B50301T）"
}`

const cosTestGroupSwapPayload2 = `{
  "intent_type":"platform.group_swap",
  "params":{"day":"2026-12-27","old_vehicle":"LHTCA2B39SA3TA001","new_vehicle":"LHTDA4B41SABKA097","source":"ops-autopilot"},
  "day":"2026-12-27",
  "summary":{"task_count":2,"old_vehicle_plate":"鲁B50303T","new_vehicle_plate":"鲁B20111T","new_vehicle_status":"online","battery_pct":71.0,"conflict_count":0,"billing_warn":false,"risk":{"level":"medium","reasons":["待换任务 2 趟超低风险线"]}},
  "preview":[{"tasks":[{"task_no":"DP-261227-062-2","planned_depart_at":"2026-12-27T15:10:00"},{"task_no":"DP-261227-119","planned_depart_at":"2026-12-27T21:50:00"}]}],
  "requested_by":"ops-autopilot","autopilot_alert":"任务 DP-261227-062-2 已过计划发车 30 分钟仍未发车（鲁B50303T）"
}`

const cosTestBackfillPayload = `{
  "day":"2026-12-27",
  "params":{"day":"2026-12-27","task_nos":["DP-1","DP-2"]},
  "summary":{"eligible_count":2,"total_cents":5121,"skipped":1}
}`

func cosTestApproval(t *testing.T, id, action, payloadJSON, requestedAt string) cosApproval {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
		t.Fatalf("bad payload json: %v", err)
	}
	return cosApproval{ID: id, Action: action, Status: "pending", RequestedAt: requestedAt, Payload: payload}
}

func cosJoin(parts []string) string { return strings.Join(parts, " | ") }

func TestCosApprovalGroupSwapFormat(t *testing.T) {
	ap := cosTestApproval(t, "APV-E974D269A7C74DE8", "platform.group_swap", cosTestGroupSwapPayload,
		"2026-12-27T08:11:34.489267+00:00")
	if got := ap.risk(); got != "low" {
		t.Fatalf("risk()=%q want low（payload summary.risk 是对象，曾导致徽标不显示）", got)
	}
	title := ap.title()
	for _, want := range []string{"整组换车", "12-27", "鲁B50301T → 鲁B20104T", "1 趟待发车"} {
		if !strings.Contains(title, want) {
			t.Fatalf("title %q missing %q", title, want)
		}
	}
	if strings.Contains(title, "platform.group_swap") {
		t.Fatalf("title 不应再是原始 action：%q", title)
	}
	if why := ap.describe(); !strings.Contains(why, "已过计划发车 22 分钟") {
		t.Fatalf("describe 应带 autopilot_alert，got %q", why)
	}
	facts := cosJoin(ap.facts())
	for _, want := range []string{"新车电量 68%", "风险依据：候选车在线", "DP-261227-079-2（15:50 计划发车）"} {
		if !strings.Contains(facts, want) {
			t.Fatalf("facts %q missing %q", facts, want)
		}
	}
	meta := ap.metaLine()
	for _, want := range []string{"发起人 ops-autopilot", "APV-E974D269A7C74DE8", "提出 12-27"} {
		if !strings.Contains(meta, want) {
			t.Fatalf("meta %q missing %q", meta, want)
		}
	}
	line := ap.promptLine()
	for _, want := range []string{title, "风险 低", "触发/说明：", "DP-261227-079-2", "动作 platform.group_swap", "审批 APV-E974D269A7C74DE8"} {
		if !strings.Contains(line, want) {
			t.Fatalf("promptLine %q missing %q", line, want)
		}
	}
}

func TestCosAskPromptApprovalsListsDistinctDetails(t *testing.T) {
	ap1 := cosTestApproval(t, "APV-1", "platform.group_swap", cosTestGroupSwapPayload,
		"2026-12-27T08:11:34.489267+00:00")
	ap2 := cosTestApproval(t, "APV-2", "platform.group_swap", cosTestGroupSwapPayload2,
		"2026-12-27T08:12:00.000000+00:00")
	s := &cosPanel{
		client:    &cosClient{tenant: "TEN-X", tenantName: "无人车运营台账"},
		approvals: []cosApproval{ap1, ap2},
	}
	prompt := (&App{}).cosAskPromptApprovals(s)
	for _, want := range []string{
		"【承诺 OS · 审批】租户：无人车运营台账", "待批 2 张：",
		"1) 整组换车", "2) 整组换车",
		"鲁B50301T → 鲁B20104T", "鲁B50303T → 鲁B20111T",
		"DP-261227-079-2", "DP-261227-062-2",
		"已过计划发车 22 分钟", "已过计划发车 30 分钟",
		"风险 低", "风险 中", "逐张按编号给建议",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "\n- platform.group_swap") {
		t.Fatalf("prompt 不应退回只有 action 名的旧格式:\n%s", prompt)
	}
	if strings.Count(prompt, "整组换车") != 2 {
		t.Fatalf("每张审批应各有一行可读标题，got %d:\n%s", strings.Count(prompt, "整组换车"), prompt)
	}
	// 超过 12 张时折叠剩余数量，不静默丢。
	many := &cosPanel{client: s.client}
	for i := 0; i < 15; i++ {
		many.approvals = append(many.approvals, ap1)
	}
	pm := (&App{}).cosAskPromptApprovals(many)
	if !strings.Contains(pm, "待批 15 张") || !strings.Contains(pm, "另有 3 张（未列出）") {
		t.Fatalf("cap 折叠缺失:\n%s", pm)
	}
}

func TestCosApprovalBackfillAlignAndUnknown(t *testing.T) {
	bf := cosTestApproval(t, "APV-BF", "reconcile.backfill_missing", cosTestBackfillPayload, "")
	bt := bf.title()
	for _, want := range []string{"对账补漏", "2026-12-27", "拟补 2 条", "¥51.21"} {
		if !strings.Contains(bt, want) {
			t.Fatalf("backfill title %q missing %q", bt, want)
		}
	}
	if bf.risk() != "" {
		t.Fatalf("backfill 无 risk，got %q", bf.risk())
	}
	bfFacts := cosJoin(bf.facts())
	for _, want := range []string{"未计费/无价跳过 1 条", "本批范围 2 个 task_no"} {
		if !strings.Contains(bfFacts, want) {
			t.Fatalf("backfill facts %q missing %q", bfFacts, want)
		}
	}
	if pl := bf.promptLine(); !strings.Contains(pl, bt) || !strings.Contains(pl, "动作 reconcile.backfill_missing") {
		t.Fatalf("backfill promptLine %q 缺标题或动作", pl)
	}
	al := cosTestApproval(t, "APV-AD", "platform.align_day", `{
  "day":"2026-12-27","params":{"day":"2026-12-27","task_nos":["T1","T2","T3"]},
  "summary":{"changed":5,"amount_changed":1,"time_changed":2,"status_changed":1,"evidence_changed":1},
  "batch":{"index":1,"total":2}
}`, "")
	for _, want := range []string{"对账对齐", "12-27", "5 条差异", "第 1/2 批"} {
		if !strings.Contains(al.title(), want) {
			t.Fatalf("align title %q missing %q", al.title(), want)
		}
	}
	if f := cosJoin(al.facts()); !strings.Contains(f, "金额 1 条") || !strings.Contains(f, "本批范围 3 个 task_no") {
		t.Fatalf("align facts %q", f)
	}
	unk := cosTestApproval(t, "APV-U", "custom.action", `{}`, "")
	if unk.title() != "custom.action" || unk.actionLabel() != "custom.action" {
		t.Fatalf("unknown action 应如实回落原始 code，got title=%q", unk.title())
	}
	if unk.describe() != "" || len(unk.facts()) != 0 {
		t.Fatalf("unknown action 不应编造描述/事实")
	}
}
