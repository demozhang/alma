package app

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestCosWorkbenchB2HumanizedRender 工作台：WorkflowNotExecutable 类错误/raw workflow 串/
// 提交方 workflow-validator/Workflow 实例验证 全部中文化，原始内容默认收起折叠。
func TestCosWorkbenchB2HumanizedRender(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	oldUI := cosapprUISt
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	t.Cleanup(func() { cosapprUISt = oldUI })

	const tenant = "TEN-WB-B2"
	cosAvailMu.Lock()
	oldAvail := cosAvailByTenant[tenant]
	cosAvailByTenant[tenant] = &cosAvailEntry{hidden: map[string]bool{cosSecAlerts: true}}
	cosAvailMu.Unlock()
	t.Cleanup(func() {
		cosAvailMu.Lock()
		if oldAvail == nil {
			delete(cosAvailByTenant, tenant)
		} else {
			cosAvailByTenant[tenant] = oldAvail
		}
		cosAvailMu.Unlock()
	})

	panel := &cosPanel{
		client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-",
		approvals: []cosApproval{{
			ID: "APV-B2-1", Action: "slack.workflows.update", RequestedAt: "2026-12-29T01:00:00Z",
			Reason:  "WorkflowNotExecutable: 步骤 1 需要同步数据，但插件 aichat 没有配置 data_url 或对象定义…",
			Payload: map[string]any{"summary": map[string]any{"task_type": "workflow.custom", "submitted_by": "workflow-validator"}},
		}},
		inbox: &cosInbox{Items: []cosInboxItem{{
			Bucket: "todo", RefID: "INB-B2-1", Priority: 3, AgeMinutes: 30,
			Title:   "Workflow 实例验证 · 🧩 盛包 waylink（只读） · 自动化工作流",
			Summary: "workflow.custom · 提交方 workflow-validator",
		}}},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(1800).Children(func() {
			(&App{}).cosWorkbenchContent(c, panel, themeLightForTest())
		})
	}, 1220, 1820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "workbench", texts, []string{
		"流程暂时无法执行：缺少同步数据配置",
		"流程实例验证 · 🧩 盛包数据源（只读） · 自动化工作流",
		"任务类型：自定义工作流", "提交方：流程校验器",
		"查看技术详情",
	})
	cosBatch2NoLeak(t, "workbench", texts, []string{
		"WorkflowNotExecutable", "workflow.custom", "workflow-validator", "Workflow 实例验证",
		"waylink", "data_url", "aichat", `{"`,
	})
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click workbench tech fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, "WorkflowNotExecutable") || !strings.Contains(opened, "data_url") {
		t.Errorf("workbench tech fold missing raw error:\n%s", opened)
	}

	// 错误行路径：counts=0 时常驻错误行走 cosErrLine（中文主文案 + 原始错误折叠）。
	panelErr := &cosPanel{
		client: &cosClient{role: "owner", tenant: tenant}, prefix: "cosm-",
		err: "审批：WorkflowNotExecutable: 步骤 1 需要同步数据，但插件 aichat 没有配置 data_url 或对象定义…",
	}
	cosTechOpenSt = map[string]bool{}
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	ttErr := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(800).Children(func() {
			(&App{}).cosWorkbenchContent(c, panelErr, themeLightForTest())
		})
	}, 1020, 820)
	ttErr.Frame()
	errTexts := strings.Join(ttErr.Texts(), "\n")
	cosBatch2Want(t, "workbench err", errTexts, []string{"审批：流程暂时无法执行：缺少同步数据配置", "查看技术详情"})
	cosBatch2NoLeak(t, "workbench err", errTexts, []string{"WorkflowNotExecutable", "data_url", "aichat"})
	if err := ttErr.Click("查看技术详情"); err != nil {
		t.Fatalf("click workbench err fold: %v", err)
	}
	ttErr.Frame()
	if openedErr := strings.Join(ttErr.Texts(), "\n"); !strings.Contains(openedErr, "WorkflowNotExecutable") {
		t.Errorf("workbench error tech fold missing raw error:\n%s", openedErr)
	}
}

// TestCosRulesB2HumanizedRender 业务规则：ISO 时间友好化、条件表达式中文化、
// 原始字段/表达式只在默认收起的技术详情；租户专属 404 降噪为中性说明不放重试。
func TestCosRulesB2HumanizedRender(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	oldRules := cosrulesSt
	t.Cleanup(func() { cosrulesSt = oldRules })

	friendly := cosHumanDateTime("2026-12-28T07:54:15+00:00")
	cosrulesSt = &cosrulesState{
		tenant: "TEN-R-B2", expanded: map[string]bool{"R1": true, "R2": true},
		data: &cosBusinessRules{
			Version: "2026-12-27.1", BusinessDay: "2026-12-29", CanManage: true,
			RuleSettings: &cosRuleSettingsMeta{UpdatedAt: "2026-12-28T07:54:15+00:00", UpdatedBy: "USR-1", Note: "按1129配置"},
			Rules: []cosBusinessRule{
				{
					ID: "R1", Module: "同步健康", Title: "同步状态异常（源端已无/过期）",
					StatusCondition: "同步副本状态 row.status ∈ {delete_candidate, stale}（不是订单履约状态）",
					TimeCondition:   "business_date 距业务今天 > 30 天",
					SplitCondition:  "warehouse_mode ∈ {01,02,03,04}",
					Owner:           "运营", Action: "核对源端", Enabled: boolPtr(true),
					Fields: []string{"sync_status"}, RuleVersion: "2026-12-27.1",
				},
				{
					ID: "R2", Module: "应收", Title: "已签收但应收为 0",
					StatusCondition: "fulfillment_status = SIGNED，且 receivable_amount 有值并 ≤ 0",
					TimeCondition:   "签收后每次重算即查",
					Owner:           "财务", Action: "核对签收单", Enabled: boolPtr(true),
					Fields: []string{"customer_name", "matched_customer_name"}, RuleVersion: "2026-12-27.1",
				},
			},
		},
		edits: map[string]*cosRuleEdit{}, accountsLoaded: false,
	}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-R-B2"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2600).Children(func() {
			(&App{}).cosrulesContent(c, panel, themeLightForTest())
		})
	}, 1220, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "rules", texts, []string{
		"规则参数上次修改 " + friendly,
		"行状态 属于 待删除候选、超期",
		"业务日期 距业务今天 大于 30 天",
		"履约状态 为 已签收，且 应收金额 有值且 ≤ 0",
		"客户名称 · 匹配客户名称",
		"查看技术详情（JSON）",
	})
	cosBatch2NoLeak(t, "rules", texts, []string{
		"2026-12-28T07:54:15", "row.status", "row_state", "delete_candidate", "SHIPPED", "SIGNED",
		"business_date", "customer_name", "matched_customer_name", "fulfillment_status",
		"receivable_amount", "warehouse_mode", "data_fresh", `{"`,
	})
	if err := tt.Click("查看技术详情（JSON）"); err != nil {
		t.Fatalf("click rules tech fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, `"status_condition"`) || !strings.Contains(opened, "row.status") {
		t.Errorf("rules tech fold missing raw JSON:\n%s", opened)
	}

	// 无人车（无报警数据源）点进业务规则：中性提示，不放红错/重试。
	cosrulesSt = &cosrulesState{
		tenant: "TEN-UV-B2",
		err:    "当前租户没有「报警与通知」数据源（盛包插件专属）",
	}
	panelUV := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-UV-B2"}, prefix: "cosm-"}
	cosTechOpenSt = map[string]bool{}
	ttUV := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(600).Children(func() {
			(&App{}).cosrulesContent(c, panelUV, themeLightForTest())
		})
	}, 1020, 620)
	ttUV.Frame()
	uvTexts := strings.Join(ttUV.Texts(), "\n")
	cosBatch2Want(t, "rules tenant unavailable", uvTexts, []string{"盛包专属功能，当前租户未启用", "查看技术详情"})
	cosBatch2NoLeak(t, "rules tenant unavailable", uvTexts, []string{"当前租户没有", "盛包插件专属", "重试"})
	if err := ttUV.Click("查看技术详情"); err != nil {
		t.Fatalf("click rules unavailable fold: %v", err)
	}
	ttUV.Frame()
	if openedUV := strings.Join(ttUV.Texts(), "\n"); !strings.Contains(openedUV, "盛包插件专属") {
		t.Errorf("rules unavailable tech fold missing raw error:\n%s", openedUV)
	}
}

func boolPtr(b bool) *bool { return &b }

// TestCosOnboardingB2HumanizedRender 开通向导（盛包 + 无人车证据）：无 ready=false/英文阶段/
// 裸 key/原始 JSON 主文案；证据结构化中文摘要；技术详情默认收起、点开可见原文。
func TestCosOnboardingB2HumanizedRender(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	oldOnb := cosOnboardingSt
	t.Cleanup(func() { cosOnboardingSt = oldOnb })

	cosOnboardingSt = &cosOnboardingState{
		tenant: "TEN-O-B2",
		overview: &cosOnboardingOverview{
			TenantID: "TEN-O-B2", Ready: false,
			Stages:            []string{"observe", "propose", "execute", "autonomous"},
			StageDistribution: map[string]int{"observe": 1, "propose": 1, "execute": 0, "autonomous": 0},
			Checklist: []cosOnboardingChecklistItem{
				{Key: "agent_jobs", Label: "Agent 编制（AgentJob）", OK: true},
				{Key: "agent_policies", Label: "权限策略（AgentPolicy）", OK: false},
				{Key: "skills", Label: "技能库（Skill）", OK: true},
				{Key: "any_job_execute", Label: "至少一个 job 到达 execute", OK: false},
			},
		},
		templates: []cosJobTemplate{
			{JobKey: "reconciliation", Title: "对账岗", Role: "finance", Scope: "日清"},
		},
		agents: []cosAgentRow{
			{ID: "AG-1", AgentID: "bot-1", Name: "对账值班 Agent", Role: "operations", Status: "active", Owner: "t@t"},
		},
		jobs: []cosAgentJobRow{
			{
				ID: "AJ-1", JobKey: "reconciliation", Title: "对账岗", AgentID: "bot-1",
				HumanOwner: "老板", OnboardingStage: "observe", Status: "active",
				OnboardingEvidence: map[string]any{
					"day":        "2026-12-15",
					"diff_count": float64(387),
					"diff_kinds": map[string]any{"missing_in_source": float64(45), "status_mismatch": float64(5)},
					"gate":       map[string]any{"propose": map[string]any{"shadow_match_rate": 0.9}},
				},
			},
			{
				ID: "AJ-2", JobKey: "reconciliation", Title: "对账岗", AgentID: "bot-1",
				HumanOwner: "老板", OnboardingStage: "propose", Status: "active",
				OnboardingEvidence: map[string]any{
					"shadow_match_rate": 0.95, "source": "console", "actor": "owner@x.com",
				},
			},
		},
	}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-O-B2"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2600).Children(func() {
			(&App{}).cosOnboardingContent(c, panel, themeLightForTest())
		})
	}, 1220, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "onboarding", texts, []string{
		"就绪状态：未就绪", "Agent 岗位配置", "权限策略", "技能库", "至少一个岗位进入执行阶段",
		"观察：1", "建议：1", "执行：0", "自治：0",
		"下一阶段「建议」：证据门槛 影子匹配率 ≥ 90%",
		"下一阶段「执行」：证据门槛 审批通过率 ≥ 80%",
		"日期：2026-12-15", "差异数：387 条",
		"差异分布：源端缺失 45 条、状态不一致 5 条",
		"闸门条件（建议）：影子匹配率 ≥ 90%",
		"影子匹配率：95%", "来源：控制台", "操作人：owner@x.com",
		"角色：运营", "所有者：t@t", "角色：财务",
		"查看技术详情（JSON）", "查看技术详情",
	})
	cosBatch2NoLeak(t, "onboarding", texts, []string{
		"ready=", "AgentJob", "AgentPolicy", "Skill）", "Agent 编制",
		"observe", "propose", "execute", "autonomous",
		"shadow_match_rate", "approval_rate", "exception_rate",
		"role=", "owner=", "agent=", "reconciliation", "fulfillment",
		`{"day"`, `"diff_count"`, `"diff_kinds"`, "0.95", "data_fresh",
	})
	if err := tt.Click("查看技术详情（JSON）"); err != nil {
		t.Fatalf("click onboarding overview fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, `"ready": false`) || !strings.Contains(opened, "Agent 编制（AgentJob）") {
		t.Errorf("onboarding overview tech fold missing raw JSON:\n%s", opened)
	}
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click onboarding evidence fold: %v", err)
	}
	tt.Frame()
	openedEv := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(openedEv, `"diff_count": 387`) || !strings.Contains(openedEv, "missing_in_source") {
		t.Errorf("onboarding evidence tech fold missing raw JSON:\n%s", openedEv)
	}
}

// TestCosWorkflowsB2HumanizedRender 工作流程：epoch ms 友好化、WorkflowNotExecutable 中文概述、
// 去 Builder、data_url 中文化、错误折叠、卡片原始 JSON 默认收起。
func TestCosWorkflowsB2HumanizedRender(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	oldWf := cosWorkflowsSt
	t.Cleanup(func() { cosWorkflowsSt = oldWf })

	friendly := cosHumanEpochMsText(1798186792855)
	cosWorkflowsSt = &cosWorkflowsState{
		tenant: "TEN-WF-B2",
		data: &cosWorkflowsResp{
			Count: 1,
			Items: []map[string]any{{
				"id": "wf-1", "name": "催发货", "description": "说明 data_url",
				"trigger": "daily", "enabled": true, "created_at": float64(1798186792855),
				"data_url": "/fetch",
				"validation": map[string]any{
					"ok":    false,
					"error": "WorkflowNotExecutable: 步骤 1 需要同步数据，但插件 aichat 没有配置 data_url 或对象定义…",
				},
				"steps": []any{map[string]any{"key": "notify"}},
			}},
		},
		actErr: "提交工作流程变更审批失败：Get \"http://127.0.0.1:8011/x\": context deadline exceeded",
	}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-WF-B2"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2000).Children(func() {
			(&App{}).cosWorkflowsContent(c, panel, themeLightForTest())
		})
	}, 1220, 2020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "workflows", texts, []string{
		"高级编辑（JSON）", "催发货", "触发方式：每日",
		"创建时间：" + friendly, "同步数据地址",
		"校验结果：流程暂时无法执行：缺少同步数据配置",
		"提交工作流程变更审批失败：加载超时，请稍后重试",
		"查看技术详情（JSON）", "查看技术详情",
	})
	cosBatch2NoLeak(t, "workflows", texts, []string{
		"1798186792855", "WorkflowNotExecutable", "Builder", "编辑 JSON（Builder）",
		"data_url", "aichat", "http://", "context deadline", `{"`,
	})
	if err := tt.Click("查看技术详情（JSON）"); err != nil {
		t.Fatalf("click workflow card tech fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, `"created_at": 1798186792855`) || !strings.Contains(opened, `"data_url"`) {
		t.Errorf("workflow card tech fold missing raw JSON:\n%s", opened)
	}
}

// TestCosOpsIntelOverviewB2Readable 运维与智能总览：可读中文分区卡片（状态摘要/关键指标/
// 可读条目），主文案无 trace_id/模型 ID/路径/other，原始 JSON 在默认收起技术详情。
func TestCosOpsIntelOverviewB2Readable(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })

	st := &cosOpsIntelState{
		tab: "observability", obsLoaded: true,
		obsOverview: map[string]any{
			"window_days":  float64(30),
			"generated_at": "2026-12-29T03:00:00Z",
			"tenant": map[string]any{
				"total": float64(5), "open": float64(2), "investigating": float64(1),
				"fixed": float64(1), "dismissed": float64(1), "auto_count": float64(2), "manual_count": float64(3),
				"by_status":     map[string]any{"open": float64(2), "investigating": float64(1), "fixed": float64(1), "dismissed": float64(1)},
				"by_severity":   map[string]any{"high": float64(2), "medium": float64(2), "other": float64(1)},
				"by_category":   map[string]any{"tool_pipeline": float64(2), "other": float64(3)},
				"by_error_kind": map[string]any{"timeout": float64(0), "other": float64(2)},
			},
			"runtime": map[string]any{
				"runs": map[string]any{
					"total": float64(10), "ok": float64(8), "failed": float64(2),
					"success_rate": 0.8, "avg_latency_ms": float64(120), "p95_latency_ms": float64(300), "warnings": float64(1),
				},
				"steps": map[string]any{
					"total": float64(20), "failed": float64(2),
					"by_name": []any{map[string]any{"name": "tool_call", "total": float64(5), "failed": float64(2)}},
				},
				"chat": map[string]any{
					"turns": float64(4), "tool_calls": float64(3), "avg_rounds": float64(2), "avg_latency_ms": float64(150),
					"models": map[string]any{"Qwen4-35B-A3B-oQe-mtp": float64(4)},
					"tools":  []any{map[string]any{"name": "web_search", "count": float64(2)}, map[string]any{"name": "weird_tool", "count": float64(1)}},
				},
			},
			"learning": map[string]any{
				"days": float64(30), "signal_count": float64(12),
				"patterns": []any{map[string]any{
					"label": "数据链错误", "category": "tool_pipeline", "count": float64(2),
					"active_count": float64(1), "fixed_count": float64(1), "recurring": true,
					"recommendation": "补 trace_id 并查 evals/harness/failures.jsonl",
				}},
				"actions": []any{"补 trace_id 证据后再判", "其他/待归因占比 40%"},
			},
			"ai_summary": map[string]any{
				"status": "ok", "model": "Qwen4-35B-A3B-oQe-mtp",
				"text":         "复盘：请补 trace_id 并回看 evals/harness/failures.jsonl，other 项暂缓（Qwen4-35B-A3B-oQe-mtp）。",
				"generated_at": "2026-12-29T03:00:00Z",
			},
		},
	}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-OI-B2"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(2600).Children(func() {
			(&App{}).cosOpsIntelObsTab(c, panel, themeLightForTest(), st, true)
		})
	}, 1120, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "ops overview", texts, []string{
		"状态摘要", "关键指标", "可读条目",
		"统计窗口：近 30 天", "AI 复盘：已生成",
		"状态摘要：近 30 天错例 5 条", "待处理 2 条", "排查中 1 条", "已修复 1 条", "已忽略 1 条",
		"按状态：已忽略 1、已修复 1、排查中 1、待处理 2",
		"按严重程度：高 2、中 2、其他 1",
		"按错误类型：其他 2",
		"运行成功率", "80%", "工具调用 失败 2 次",
		"常用工具：联网搜索 2 次、其他工具 1 次",
		"请补链路编号并回看评测失败记录，其他项暂缓（模型）",
		"查看技术详情（JSON）",
	})
	cosBatch2NoLeak(t, "ops overview", texts, []string{
		"trace_id", "Qwen4-35B", "evals/harness", "failures.jsonl",
		"open_cases", "by_status", "by_category", "by_severity", "by_error_kind",
		"other", "tool_call", "weird_tool", "Qwen4-35B-A3B-oQe-mtp", `{"`,
	})
	if err := tt.Click("查看技术详情（JSON）"); err != nil {
		t.Fatalf("click ops overview tech fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, "trace_id") || !strings.Contains(opened, "Qwen4-35B-A3B-oQe-mtp") || !strings.Contains(opened, "evals/harness/failures.jsonl") {
		t.Errorf("ops overview tech fold missing raw JSON:\n%s", opened)
	}
}

// TestCosPlatformAdminB2ChineseAppsAndScopes 平台管理：内置应用中文业务名、scope 中文化、
// 原始 AppID/JSON 只在默认收起技术详情。
func TestCosPlatformAdminB2ChineseAppsAndScopes(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	oldPlat := cosPlatformAdminSt
	t.Cleanup(func() { cosPlatformAdminSt = oldPlat })

	cosPlatformAdminSt = &cosPlatformAdminState{
		tab: "governance", loaded: true,
		tenants:   []cosPlatformTenant{{ID: "TEN-P-B2", Name: "盛包", Status: "active"}},
		govTenant: "TEN-P-B2", govLoaded: true,
		policy:      &cosAppPolicy{InstallApprovalRequired: true, RequireReason: false},
		polApproval: true,
		apps: []cosAppItem{
			{AppID: "ai", Name: "主 Agent", Icon: "✦", Kind: "internal", AvailableScopes: []string{"workspace:read", "chat:write"}},
			{AppID: "wfadmin", Name: "wfadmin", Icon: "🧩", Kind: "internal", AvailableScopes: []string{"workflow:read", "workflow:write"}},
			{AppID: "langbot", Name: "langbot", Icon: "💬", Kind: "internal", AvailableScopes: []string{"channels:read", "data:read"}},
			{AppID: "github", Name: "github", Icon: "🐙", Kind: "internal", AvailableScopes: []string{"repo:read", "issue:write"}},
		},
		requests: []cosAppRequest{{
			ID: "APRQ-1", AppID: "ai", Kind: "install", Scopes: []string{"workspace:read"},
			Reason: "需要", Status: "pending", CreatedBy: "老板", CreatedAt: "2026-12-29T01:00:00Z",
		}},
	}
	panel := &cosPanel{client: &cosClient{role: "owner", platform: true, tenant: "TEN-P-B2"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2600).Children(func() {
			(&App{}).cosPlatformAdminContent(c, panel, themeLightForTest())
		})
	}, 1220, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "platform apps", texts, []string{
		"AI 助手", "流程管理", "LangBot", "GitHub 集成",
		"可授权权限：读取工作区、发送消息",
		"可授权权限：读取流程、管理流程",
		"可授权权限：读取频道、读取数据",
		"可授权权限：读取代码仓库、写入工单",
		"APRQ-1 · AI 助手 · 安装申请", "授权范围：读取工作区",
		"查看技术详情（JSON）",
	})
	cosBatch2NoLeak(t, "platform apps", texts, []string{
		"(ai)", "wfadmin", "langbot", "github", "workspace:read", "chat:write",
		"workflow:read", "workflow:write", "channels:read", "data:read",
		"repo:read", "issue:write", "app_id", "available_scopes", `{"`,
	})
	if err := tt.Click("查看技术详情（JSON）"); err != nil {
		t.Fatalf("click platform apps tech fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, `"app_id": "ai"`) || !strings.Contains(opened, `"available_scopes"`) {
		t.Errorf("platform apps tech fold missing raw JSON:\n%s", opened)
	}
}

// TestCosSystemExtraDigestB2NeutralUnavailable 系统扩展 · 每日应收底稿：租户专属 404 降噪为
// 中性提示（不放红错/不让配置），真正 500 错误仍按错误显示+技术详情折叠。
func TestCosSystemExtraDigestB2NeutralUnavailable(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-S-B2"}, prefix: "cosm-"}

	tt := ui.NewTester(func(c *ui.Context) {
		st := &cosSysExtraState{
			tab: "digest", dgLoaded: true,
			dgErr: "HTTP 404 PLUGIN_NOT_FOUND：每日应收底稿需要启用 shengbao-waylink 插件。",
		}
		ui.Column(c).Width(1000).Height(700).Children(func() {
			(&App{}).cosSysExtraDigestTab(c, panel, themeLightForTest(), st, true)
		})
	}, 1020, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "digest unavailable", texts, []string{
		"每日应收底稿定时（云端定时任务按北京时间执行；需启用盛包数据源插件）",
		"盛包专属功能，当前租户未启用", "查看技术详情",
	})
	cosBatch2NoLeak(t, "digest unavailable", texts, []string{
		"PLUGIN_NOT_FOUND", "shengbao-waylink", "HTTP 404", "worker", "保存定时", "启用：", `{"`,
	})
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click digest unavailable fold: %v", err)
	}
	tt.Frame()
	if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "PLUGIN_NOT_FOUND") || !strings.Contains(opened, "shengbao-waylink") {
		t.Errorf("digest unavailable tech fold missing raw error:\n%s", opened)
	}

	// 真错误：仍然是错误主文案 + 技术详情折叠，不被降噪吃掉。
	cosTechOpenSt = map[string]bool{}
	ttErr := ui.NewTester(func(c *ui.Context) {
		st := &cosSysExtraState{tab: "digest", dgLoaded: true, dgErr: "HTTP 500：boom"}
		ui.Column(c).Width(1000).Height(700).Children(func() {
			(&App{}).cosSysExtraDigestTab(c, panel, themeLightForTest(), st, true)
		})
	}, 1020, 720)
	ttErr.Frame()
	errTexts := strings.Join(ttErr.Texts(), "\n")
	cosBatch2Want(t, "digest real error", errTexts, []string{"服务暂时不可用，请稍后重试", "查看技术详情"})
	cosBatch2NoLeak(t, "digest real error", errTexts, []string{"HTTP 500", "boom", "盛包专属功能"})
	if err := ttErr.Click("查看技术详情"); err != nil {
		t.Fatalf("click digest error fold: %v", err)
	}
	ttErr.Frame()
	if opened := strings.Join(ttErr.Texts(), "\n"); !strings.Contains(opened, "HTTP 500") || !strings.Contains(opened, "boom") {
		t.Errorf("digest error tech fold missing raw error:\n%s", opened)
	}
}

// TestCosBatch2B2FilesNoLegacyConsole 静态禁止旧控制台入口文案（B2-A 涉及文件）。
func TestCosBatch2B2FilesNoLegacyConsole(t *testing.T) {
	for _, fn := range []string{
		"cos_human_text.go", "cos_workbench.go", "cos_wb_group.go", "cos_appr22.go",
		"cos_rules.go", "cos_rules_write.go", "cos_onboarding.go",
		"cos_workflows.go", "cos_workflow_board.go", "cos_ops_intel.go",
		"cos_platform_admin.go", "cos_system_extra.go", "cos_palette.go",
	} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"OpenCosConsole", "控制台管理", "去控制台"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s contains forbidden console copy %q", fn, bad)
			}
		}
	}
}

// TestCosPaletteB2Labels 命令面板文案同步去 Builder/Agent 编制（保留既有入口 key）。
func TestCosPaletteB2Labels(t *testing.T) {
	a := &App{}
	panel := &cosPanel{client: &cosClient{role: "owner"}, prefix: "cosm-"}
	items := a.cosPaletteItems(panel)
	labels := map[string]string{}
	for _, it := range items {
		labels[it.key] = it.label
	}
	if !strings.Contains(labels["workflows"], "高级编辑 JSON") || strings.Contains(labels["workflows"], "Builder") {
		t.Errorf("palette workflows label = %q", labels["workflows"])
	}
	if !strings.Contains(labels["onboarding"], "Agent 岗位配置") || strings.Contains(labels["onboarding"], "Agent 编制") {
		t.Errorf("palette onboarding label = %q", labels["onboarding"])
	}
}
