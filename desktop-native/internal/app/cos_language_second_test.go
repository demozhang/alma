package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 第二批通用基线：这些规则只在共用展示层实现，不区分客户、租户或应用。
// 无人车、盛包以及后续新客户都走同一套词表与同一个检查；新应用接入时不需要再写一份。
func TestCosPlainTextIsTenantNeutralAndCoversAllApps(t *testing.T) {
	cases := []struct{ raw, want string }{
		// 盛包：流程、工作账本、交付要求
		{"人工回读核销", "核对平台后确认完成"},
		{"源端回读后关单", "平台数据核对后结束"},
		{"交付契约未履行责任", "交付要求未完成要求"},
		{"阻塞：缺少投递凭证", "待解决：缺少交付记录"},
		{"待源端回写", "待同步到 WayLink"},
		{"WayLink 写口开放后", "WayLink 支持写入后"},
		{"验收标准", "需要满足的条件"},
		{"等待条件", "等待事项"},
		{"工厂回读已解决", "工厂问题已解决"},
		{"订单已签收回读", "订单已签收"},
		// 通知、异常与智能助手
		{"值班 Agent 只在有业务进展时通知", "值班助手只在有业务进展时通知"},
		{"巡检 Agent 未运行", "巡检助手未运行"},
		{"按 SOP 问助手", "按建议问助手"},
		{"小诺 Skill · 补应收", "处理建议 · 补应收"},
		{"Agent 草稿", "智能助手草稿"},
		// 通用审批
		{"L2 动作卡", "需要你批准的事项"},
		{"owner / ops", "所有者或运营"},
		{"owner/ops", "所有者或运营"},
		{"Workflow Builder 工作流程定义", "工作流程设置"},
		{"7 日交付计划：改订单计划发货日期 planned_ship_date", "7 日交付计划：改订单的计划发货日期"},
	}
	for _, tc := range cases {
		got := cosPlainText(tc.raw)
		if got != tc.want {
			t.Errorf("cosPlainText(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if hits := cosPlainBannedIn(got); len(hits) > 0 {
			t.Errorf("cosPlainText(%q) 结果仍含黑话 %v：%q", tc.raw, hits, got)
		}
		// 展示层替换必须是幂等的：同一段文字再渲染一次不该继续变。
		if again := cosPlainText(got); again != got {
			t.Errorf("cosPlainText 不幂等：%q -> %q -> %q", tc.raw, got, again)
		}
	}
	// 已写清楚的中文、单号、金额、时间不能因清理语言被改动。
	keep := []string{
		"仓库未发货 · 订单 10677（订单号 DP-1）",
		"已确认卸货：DP-270101-062-2",
		"低电车辆 3 台；预计运费 29.85 元；截至 16:16",
		"今日任务全部完成 ✓",
	}
	for _, s := range keep {
		if got := cosPlainText(s); got != s {
			t.Errorf("正常业务文案被改写：%q -> %q", s, got)
		}
	}
}

func TestCosPlainParamsTextKeepsMeaningAndHidesRawKeys(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{
			name:   "已知字段用业务名",
			params: map[string]any{"planned_ship_date": "2026-12-30", "qty": float64(3)},
			want:   "计划发货日期 2026-12-30；数量 3",
		},
		{
			name:   "新客户未登记字段只显示值",
			params: map[string]any{"ship_window": "下午", "driver_hint": "东门"},
			want:   "其他信息 东门、下午",
		},
		{
			name:   "中文自定义字段原样保留",
			params: map[string]any{"客户要求": "先电话联系"},
			want:   "客户要求 先电话联系",
		},
		{
			name:   "空值与布尔值",
			params: map[string]any{"note": "  ", "reason": true},
			want:   "备注 未填写；原因 是",
		},
		{
			name:   "嵌套内容引用技术详情",
			params: map[string]any{"lines": []any{map[string]any{"sku": "A1"}}},
			want:   "其他信息 见技术详情",
		},
		{
			name:   "没有补充参数",
			params: nil,
			want:   "无",
		},
	}
	for _, tc := range cases {
		got := cosPlainParamsText(tc.params)
		if got != tc.want {
			t.Errorf("%s: cosPlainParamsText(%v) = %q, want %q", tc.name, tc.params, got, tc.want)
		}
		for _, leak := range []string{"planned_ship_date", "qty", "ship_window", "driver_hint", "lines", "{"} {
			if strings.Contains(got, leak) {
				t.Errorf("%s: 主文案泄漏原始字段 %q：%q", tc.name, leak, got)
			}
		}
	}
}

func TestCosApprovalCenterCopyUsesPlainLanguage(t *testing.T) {
	cfg := &cosApprovalPolicyResp{
		Roles:   []cosApprovalPolicyRole{{Value: "ops", Label: "运营"}},
		Members: []cosApprovalPolicyMember{{ID: "U1", Label: "张三"}},
		Settings: cosApprovalPolicySettings{
			ApproverRoles:   []string{"ops"},
			ApproverUserIDs: []string{"U1"},
		},
	}
	if got := cosApprovalDefaultApproversText(cfg); got != "按岗位：运营 · 指定人员：张三" {
		t.Errorf("默认审批人摘要 = %q", got)
	}
	requireTexts := []struct {
		act  cosApprovalPolicyAction
		want string
	}{
		{cosApprovalPolicyAction{LockedRequired: true}, "必须审批"},
		{cosApprovalPolicyAction{RequireApproval: true}, "需要审批"},
		{cosApprovalPolicyAction{}, "无需审批"},
		{cosApprovalPolicyAction{ExecutionMode: "auto_apply_readback"}, "自动处理，并核对结果"},
		{cosApprovalPolicyAction{ExecutionMode: "manual_receipt"}, "只记录人工处理结果"},
		{cosApprovalPolicyAction{ExecutionMode: "manual"}, "由人工办理"},
	}
	for _, tc := range requireTexts {
		got := tc.want
		if strings.HasSuffix(tc.want, "审批") {
			got = cosApprovalRequireText(tc.act)
		} else {
			got = cosApprovalExecutionText(tc.act)
		}
		if got != tc.want {
			t.Errorf("审批文案 = %q, want %q（act=%+v）", got, tc.want, tc.act)
		}
		if hits := cosPlainBannedIn(got); len(hits) > 0 {
			t.Errorf("审批文案仍含内部说法 %v：%q", hits, got)
		}
	}
}

// TestCosSecondBatchViewsUsePlainLanguageForEveryTenant 用两个不同租户跑同一套
// “待确认卡 + 审批中心 + 核对确认弹窗”渲染，确认没有按客户写死的分支，
// 并且用户能看到的正文里没有回读、源端、契约、阻塞等内部说法。
func TestCosSecondBatchViewsUsePlainLanguageForEveryTenant(t *testing.T) {
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })

	for _, tenant := range []string{"TEN-APP-ALPHA", "TEN-APP-BETA"} {
		tenant := tenant
		t.Run(tenant, func(t *testing.T) {
			// 1) 审批中心里的待确认卡：批准与只读两种视角。
			c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
			c.tenant = tenant
			st := &cosapprovalcenterState{
				tenant: tenant, cardsFetched: true,
				cards: []cosConfirmationCard{{
					ID: "CC-" + tenant, Status: "pending", Channel: "page", ObjectType: "order",
					ObjectID: "10720", OrderNo: "SO-10720", RuleID: "R10", ActionType: "改期",
					Title:       "请确认这单能否改到新日期",
					Params:      map[string]any{"new_date": "2026-12-31", "customer_window": "下午送达"},
					EffectiveAt: "2026-12-31", Summary: "Agent 草稿：源端回读失败，请确认是否调整交付契约",
					ApproverRole: "运营经理", RemindAt: "2026-12-30T06:30:00Z", CreatedAt: "2026-12-30T06:00:00Z",
				}},
			}
			panel := cosRoleHomeTestPanel(c)
			texts := cosApprovalCenterRenderTexts(t, panel, st)
			for _, want := range []string{
				"订单 SO-10720 · 要办的事：改期",
				"补充信息：新的日期 2026-12-31；其他信息 下午送达",
				"智能助手草稿：平台数据核对失败，请确认是否调整交付要求",
				"批准", "驳回",
			} {
				if !strings.Contains(texts, want) {
					t.Errorf("待确认卡缺少日常文案 %q\n%s", want, texts)
				}
			}
			if hits := cosPlainBannedIn(texts); len(hits) > 0 {
				t.Errorf("待确认卡仍含内部说法 %v\n%s", hits, texts)
			}

			viewer := cosRoleHomeTestClient("viewer", "只读", "USR-VIEWER")
			viewer.tenant = tenant
			viewerTexts := cosApprovalCenterRenderTexts(t, cosRoleHomeTestPanel(viewer), st)
			if !strings.Contains(viewerTexts, "当前账号仅可查看：请有审批权限的人确认") {
				t.Errorf("只读视角缺少清晰说明\n%s", viewerTexts)
			}
			if strings.Contains(viewerTexts, "只读账号") || strings.Contains(viewerTexts, "L2") {
				t.Errorf("只读视角泄漏内部说法\n%s", viewerTexts)
			}

			// 2) 工作账本核对确认弹窗：同样面向所有租户。
			oldRB, oldWL := cosWLReadbackSt, cosWLSt
			cosWLReadbackSt, cosWLSt = nil, oldWL
			t.Cleanup(func() { cosWLReadbackSt = oldRB })
			rbPanel := &cosPanel{client: &cosClient{tenant: tenant, role: "ops"}, prefix: "cosm-" + tenant + "-"}
			rbState := cosWLReadbackGetState()
			rbState.Open, rbState.Tenant = true, tenant
			rbState.Preview = cosWLReadbackTestPreview("hash-" + tenant)
			rbState.Sel = cosWLReadbackDefaultSelection(rbState.Preview)
			rbState.Note = "已核对平台状态"
			tt := ui.NewTester(func(ctx *ui.Context) {
				ui.Column(ctx).Width(980).Height(900).Children(func() {
					(&App{}).cosWLReadbackOverlay(ctx, rbPanel, themeLightForTest(), func() {})
				})
			}, 1000, 920)
			tt.Frame()
			rbTexts := strings.Join(tt.Texts(), "\n")
			for _, want := range []string{
				"核对后确认完成", "平台已显示不用再跟进 · 仅所有者或运营本人确认",
				"可确认完成", "平台订单状态 已取消", "还有事项暂时不符合条件",
				"工作账本还没开启自动核对",
			} {
				if !strings.Contains(rbTexts, want) {
					t.Errorf("核对确认弹窗缺少 %q\n%s", want, rbTexts)
				}
			}
			if hits := cosPlainBannedIn(rbTexts); len(hits) > 0 {
				t.Errorf("核对确认弹窗仍含内部说法 %v\n%s", hits, rbTexts)
			}
		})
	}
}
