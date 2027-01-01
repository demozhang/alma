package app

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- WorkItem 详情 + Decision 卡 ----

func TestCosRTWorkItemDetailShowsEvidenceAsOfDiffAndTimeline(t *testing.T) {
	st, _ := cosRTTestStore(t)
	st.OpenInbox()
	st.OpenWorkItem("WI-20270102-001")
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTWorkItemDetailView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "工作项详情", "返回收件箱", "待卸货超时：任务 DP-20270102-0001",
		"元信息", "平台报警 / 事件", "数据截至：", "2027-01-02 10:10（东八）", "证据链",
		"[E1] 平台实时", "[E2] 平台快照", "[E3] 本租户台账", "只读画面分析",
		"预期变化 / 前后差异", "时间线", "关联对象", "复制工作项 ID")
	cosRTNotWantTexts(t, tt, "证据 0 条", "状态待确认")
	// 复制工作项 ID：可点、有可见回执
	if err := tt.Click("复制工作项 ID"); err != nil {
		t.Fatalf("click 复制工作项 ID: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "已复制")
	// 打开审批（同一对象，同一壳）：详情动作区 / 关联区均可
	if err := tt.Click("打开审批"); err != nil {
		t.Fatalf("click 打开审批: %v", err)
	}
	tt.Frame()
	if st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" {
		t.Fatalf("打开审批未指向同一审批：%+v", st.Approval.Data)
	}

	// 缺字段（证据计数 null / 缺口）显示未提供，不补 0
	st.OpenWorkItem("WI-20270102-006")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTWorkItemDetailView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "缺口（待补，不补 0）", "平台任务详情（读取失败）", "证据：未提供（待补，不补 0）。", "任务读取失败：DP-20270102-0006 待核")
	cosRTNotWantTexts(t, tt, "证据 0 条")
	// 详情读取错误（中文 + 重试）
	fault := &cosRTFaultAdapter{cosRTMockAdapter: NewCosRTMockAdapter(), workItemErr: errors.New("工作项不存在")}
	st = cosRTResetForTest(fault, cosRTDefaultActor())
	st.OpenWorkItem("WI-NOPE")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTWorkItemDetailView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "读取工作项失败", "工作项不存在", "重试")
}

func TestCosRTDecisionCardReadonlyAndTwoClickSubmit(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.OpenInbox()
	st.OpenWorkItem("WI-20270102-001")
	wi := *st.Detail.Item
	dec := *st.Detail.Decision
	render := func() *ui.Tester {
		// 每帧取最新兜底（两次点击之间状态会变）
		return cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
			cur := dec
			if st.Detail.Decision != nil {
				cur = *st.Detail.Decision
			}
			cosRTDecisionCard(c, themeLightForTest(), st, &cur, "", st.Detail.Note, true)
		})
	}
	tt := render()
	cosRTWantTexts(t, tt, "决策 / 结论", "建议提交审批", "生成者：规则引擎（只读判定）", "预期前后差异（尚未写入，以审批/回执为准）",
		"提交确认卸货审批", "推荐", "继续等待 / 人工核对", "被拒 / 不可行项", "直接写入平台",
		"不得绕过 Action Gate", "影响面", "口径/规则版本：confirm_unload.evidence.v1",
		"口径 / 求解器版本", "口径 platform.task.confirm_unload · 求解器 unload-evidence.v1",
		"动作草稿（未提交、不落库）", "确认卸货", "任务 DP-20270102-0001 · 车辆 UVD-0003 · 青岛站",
		"失败预案", "提交审批")
	cosRTNotWantTexts(t, tt, "平台暂不可用")
	// AI 只能生成草稿：不代批不提交
	if !strings.Contains(cosRTTextAll(tt), "AI / 规则只生成草稿与证据，不代批、不提交") {
		t.Error("AI 草稿边界提示缺失")
	}
	// 两击确认：第一击只武装，不调 adapter；第二击才提交
	if err := tt.Click("提交审批"); err != nil {
		t.Fatalf("click 提交审批: %v", err)
	}
	tt.Frame()
	if m.Calls()["submit_proposal"] != 0 {
		t.Fatalf("第一击不应提交：calls=%v", m.Calls())
	}
	if !strings.Contains(st.Detail.Note, "再次点击确认提交审批") {
		t.Fatalf("第一击确认提示缺失：%q", st.Detail.Note)
	}
	if err := tt.Click("提交审批"); err != nil {
		t.Fatalf("click 提交审批 2: %v", err)
	}
	tt.Frame()
	if m.Calls()["submit_proposal"] != 1 {
		t.Fatalf("第二击应提交一次：calls=%v", m.Calls())
	}
	if st.Approval.Data == nil || st.Approval.Data.Status != "pending" || st.Approval.Data.ID == "" {
		t.Fatalf("提交后应打开待审批：%+v", st.Approval.Data)
	}
	if !strings.Contains(st.Approval.Note, "等待另一位有审批权限的人处理") {
		t.Fatalf("提交后说明 = %q", st.Approval.Note)
	}
	// 同一决策再次提交：幂等不重复建单
	apID := st.Approval.Data.ID
	st.Detail = cosRTDetailState{Decision: &dec}
	st.SubmitDecisionTwoClick(dec.ID)
	st.SubmitDecisionTwoClick(dec.ID)
	if st.Approval.Data == nil || st.Approval.Data.ID != apID {
		t.Fatalf("幂等提交不应建新审批：%v -> %v", apID, st.Approval.Data)
	}

	// 证据不足：中性缺口（不是红色错误），无提交按钮、不露英文 code
	st, m = cosRTTestStore(t)
	st.OpenInbox()
	st.OpenWorkItem("WI-20270102-006")
	d2 := *st.Detail.Decision
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
		cosRTDecisionCard(c, themeLightForTest(), st, &d2, "", "", true)
	})
	cosRTWantTexts(t, tt, "证据不足（待补）", "证据缺口（待补，不编造）：", "平台任务详情（读取失败）",
		"到站 / 停靠时间", "货单匹配证据")
	cosRTNotWantTexts(t, tt, "提交审批", "INSUFFICIENT_EVIDENCE")

	// 未接写口：只建议，不渲染假按钮
	wi6 := wi
	decNotWired := cosRTDecisionVM{
		ID: "DEC-NW", WorkItemID: wi6.ID, Type: "proposal", Outcome: "propose",
		ReasonZH: "动作尚未接写口。", RuleVersion: "r1", AsOf: "2027-01-02T02:10:00Z",
		ActorKind: "rule", ActorLabel: "规则引擎",
		ProposedAction: &cosRTProposedAction{
			ActionID: "platform.task.confirm_unload", ActionLabelZH: "确认卸货",
			TargetLabel: "任务 X", DraftOnly: true, Wired: false, Allowed: false,
		},
	}
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
		cosRTDecisionCard(c, themeLightForTest(), st, &decNotWired, "", "", true)
	})
	cosRTWantTexts(t, tt, "仅建议：该动作尚未接写口，未写源端")
	if cosRTHasExact(tt, "提交审批") {
		t.Error("未接写口不应渲染提交审批按钮")
	}

	// 空 / 读取失败 / viewer 只读
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
		cosRTDecisionCard(c, themeLightForTest(), st, nil, "", "", true)
	})
	cosRTWantTexts(t, tt, "尚未生成结论")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
		cosRTDecisionCard(c, themeLightForTest(), st, nil, "平台暂不可用", "", true)
	})
	cosRTWantTexts(t, tt, "决策读取失败", "平台暂不可用")

	stV, _ := cosRTTestStore(t)
	stV.Actor = cosRTActor{UserID: "U-V", Name: "只读账号", Role: "viewer", Viewer: true}
	stV.OpenInbox()
	stV.OpenWorkItem("WI-20270102-001")
	dv := *stV.Detail.Decision
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
		cosRTDecisionCard(c, themeLightForTest(), stV, &dv, "", "", true)
	})
	cosRTWantTexts(t, tt, "只读账号：等待有审批权限的人处理")
	if cosRTHasExact(tt, "提交审批") {
		t.Error("viewer 不应渲染提交审批按钮")
	}
}

// ---- Approval 审批卡 ----

func TestCosRTApprovalCardRequiredFieldsAndPermissions(t *testing.T) {
	st, _ := cosRTTestStore(t)
	st.OpenInbox()
	st.OpenApproval("APV-20270102-001")
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), st, false) })
	cosRTWantTexts(t, tt, "审批卡", "待审批", "确认卸货", "改什么", "确认任务 DP-20270102-0001 已卸货",
		"为什么", "待卸超时报警（≥60 分钟）；平台只读证据显示已到站停靠、货单匹配 1 单",
		"影响谁", "任务 DP-20270102-0001 · 车辆 UVD-0003 · 青岛站", "最坏结果",
		"若车辆实际未完成卸货，会错误记为已卸货", "怎么恢复", "外部平台写不可回滚",
		"申请人：", "调度值班员（U-1001）", "运营", "审批人范围：", "运营经理（岗位）、所有者",
		"审批人须为申请人以外的另一位有审批权限的真人", "有效期至", "剩余约 25 分钟",
		"日限额 10 · 今日已用 3 · 剩余 7", "前后差异", "证据", "平台实时", "复制审批 ID", "批准", "驳回")
	cosRTNotWantTexts(t, tt, "源端已刷新", "READ_ONLY_ROLE")

	// viewer：按钮隐藏 + 固定文案
	stV, _ := cosRTTestStore(t)
	stV.Actor = cosRTActor{UserID: "U-V", Name: "只读账号", Role: "viewer", Viewer: true}
	stV.OpenApproval("APV-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), stV, false) })
	cosRTWantTexts(t, tt, "只读账号：等待有审批权限的人处理")
	if tt.HasText("批准") || tt.HasText("驳回") {
		t.Errorf("viewer 不应渲染审批按钮：%v", strings.Join(tt.Texts(), " | "))
	}
	// store 层守卫：viewer 直接调用也被拒
	stV.ApprovalApproveClick()
	if !strings.Contains(stV.Approval.Note, "只读账号") {
		t.Errorf("viewer store 守卫失败：%q", stV.Approval.Note)
	}

	// 平台管理员 drill-in 只读
	stP, _ := cosRTTestStore(t)
	stP.Actor = cosRTActor{UserID: "U-P", Name: "平台管理员", Role: "owner", PlatformDrill: true}
	stP.OpenApproval("APV-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), stP, false) })
	cosRTWantTexts(t, tt, "平台管理员仅只读查看，不代租户操作")
	if tt.HasText("批准") {
		t.Error("平台管理员不应渲染批准按钮")
	}

	// 申请人本人（服务端判定 requester_is_approver）：不可批
	stSelf, _ := cosRTTestStore(t)
	stSelf.OpenInbox()
	stSelf.OpenApproval("APV-20270102-002")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), stSelf, false) })
	cosRTWantTexts(t, tt, "申请人本人不可审批自己的申请")
	if tt.HasText("批准") || tt.HasText("驳回") {
		t.Error("申请人本人不应渲染可批按钮")
	}

	// AI 不能作为申请人：不渲染可批按钮
	stAI, _ := cosRTTestStore(t)
	stAI.OpenInbox()
	stAI.OpenApproval("APV-20270102-004")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), stAI, false) })
	cosRTWantTexts(t, tt, "AI/系统不能作为申请人", "运营助手（系统来源，不能作为申请人或审批人）")
	if tt.HasText("批准") || tt.HasText("驳回") {
		t.Error("AI 申请人不应渲染可批按钮")
	}
	if ok, _ := cosRTApprovalCanAct(cosRTDefaultActor(), *stAI.Approval.Data, "approve"); ok {
		t.Error("AI 申请人 cosRTApprovalCanAct 应为 false")
	}
	// AI 不能作为审批人
	apAI := *stAI.Approval.Data
	apAI.RequesterKind = "human"
	apAI.RequesterID = "U-1001"
	apAI.RequesterIsApprover = false
	apAI.ApproverKind = "ai"
	if ok, why := cosRTApprovalCanAct(cosRTDefaultActor(), apAI, "approve"); ok || !strings.Contains(why, "AI/系统不能作为审批人") {
		t.Errorf("AI 审批人应被拒绝：ok=%v why=%q", ok, why)
	}

	// 已过期：禁用 + 原因
	stExp, _ := cosRTTestStore(t)
	stExp.OpenInbox()
	stExp.OpenApproval("APV-20270102-003")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), stExp, false) })
	cosRTWantTexts(t, tt, "已过期", "审批已过期，请重新提交申请")
	if tt.HasText("批准") || tt.HasText("驳回") {
		t.Error("过期审批不应渲染可批按钮")
	}

	// 审批卡错误态：中文 + 重试
	fault := &cosRTFaultAdapter{cosRTMockAdapter: NewCosRTMockAdapter(), approvalErr: errors.New("审批读取失败")}
	st = cosRTResetForTest(fault, cosRTDefaultActor())
	st.OpenApproval("APV-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), st, false) })
	cosRTWantTexts(t, tt, "读取审批失败", "审批读取失败", "重试")
}

func TestCosRTApprovalTwoClickApproveAndRejectReason(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.OpenInbox()
	st.OpenApproval("APV-20270102-001")
	render := func() *ui.Tester {
		return cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), st, false) })
	}
	tt := render()
	// 第一击：只武装，不调用 adapter
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("click 批准: %v", err)
	}
	tt.Frame()
	if m.Calls()["decide_approval"] != 0 {
		t.Fatalf("第一击不应调用 decide：%v", m.Calls())
	}
	if !strings.Contains(st.Approval.Note, "再次点击确认批准") {
		t.Fatalf("第一击确认提示缺失：%q", st.Approval.Note)
	}
	// 第二击：提交，落真实返回状态（已批准 + 已回读 + 回执）
	if err := tt.Click("批准"); err != nil {
		t.Fatalf("click 批准 2: %v", err)
	}
	tt.Frame()
	if m.Calls()["decide_approval"] != 1 || m.Calls()["decide_approve"] != 1 {
		t.Fatalf("第二击应调用一次：%v", m.Calls())
	}
	if st.Approval.Data == nil || st.Approval.Data.Status != "approved" || st.Approval.Data.H23State != "confirmed" {
		t.Fatalf("审批终态 = %+v", st.Approval.Data)
	}
	if st.Approval.Receipt == nil || st.Approval.Receipt.State != "verified" {
		t.Fatalf("应带已回读回执：%+v", st.Approval.Receipt)
	}
	tt = render()
	cosRTWantTexts(t, tt, "已批准", "已回读确认", "动作回执", "已回读（已验证）", "回读核验",
		"unloaded_at", "审批 ID", "APV-20270102-001", "幂等重放", "否", "外部平台写不可回滚",
		"已批准并回读确认")
	cosRTNotWantTexts(t, tt, "源端已刷新")
	if cosRTHasExact(tt, "批准") || cosRTHasExact(tt, "驳回") {
		t.Error("终态不应保留可点批准/驳回按钮")
	}
	callsAfter := m.Calls()["decide_approval"]
	st.ApprovalApproveClick()
	if m.Calls()["decide_approval"] != callsAfter {
		t.Error("终态再次调用批准不应触发 adapter")
	}

	// 驳回：必须填写原因；两击确认；不调用平台
	st, m = cosRTTestStore(t)
	st.OpenInbox()
	st.OpenApproval("APV-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), st, false) })
	if err := tt.Click("驳回"); err != nil {
		t.Fatalf("click 驳回: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "驳回原因（必填，中文说明）", "确认驳回", "取消")
	if err := tt.Click("确认驳回"); err != nil {
		t.Fatalf("click 确认驳回 empty: %v", err)
	}
	tt.Frame()
	if !strings.Contains(st.Approval.Note, "驳回必须填写中文原因") {
		t.Fatalf("空原因提示缺失：%q", st.Approval.Note)
	}
	if m.Calls()["decide_approval"] != 0 {
		t.Fatal("空原因不应调用 adapter")
	}
	st.Approval.RejectReason = "证据不足，需现场核对"
	tt.Frame()
	if err := tt.Click("确认驳回"); err != nil {
		t.Fatalf("click 确认驳回 1: %v", err)
	}
	tt.Frame()
	if m.Calls()["decide_approval"] != 0 {
		t.Fatal("驳回第一击不应提交")
	}
	if !strings.Contains(st.Approval.Note, "再次点击确认驳回") {
		t.Fatalf("驳回第一击提示：%q", st.Approval.Note)
	}
	if err := tt.Click("确认驳回"); err != nil {
		t.Fatalf("click 确认驳回 2: %v", err)
	}
	tt.Frame()
	if m.Calls()["decide_approval"] != 1 || m.Calls()["decide_reject"] != 1 {
		t.Fatalf("驳回第二击应调用一次：%v", m.Calls())
	}
	if st.Approval.Data == nil || st.Approval.Data.Status != "rejected" || st.Approval.Data.H23State != "rejected" {
		t.Fatalf("驳回终态 = %+v", st.Approval.Data)
	}
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), st, false) })
	cosRTWantTexts(t, tt, "已驳回", "证据不足，需现场核对", "已驳回：原因已记录")
}

// ---- Receipt 回执卡 ----

func TestCosRTReceiptCardStatesStrictAndUnknownReconcile(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.OpenInbox()
	renderReceipt := func(id string) *ui.Tester {
		return cosRTTestRender(t, 900, 1200, func(c *ui.Context) {
			rc := st.Receipt.Data
			if rc == nil {
				ui.Text(c, "无回执")
				return
			}
			r := *rc
			cosRTReceiptCard(c, themeLightForTest(), st, &r, "drawer")
		})
	}
	// verified（完整字段）
	st.OpenReceipt("RC-20270102-001")
	tt := renderReceipt("")
	cosRTWantTexts(t, tt, "动作回执", "已回读（已验证）", "已确认 DP-20270101-0009",
		"回读核验（期望 vs 实际）", "unloaded_at", "期望 非空 · 实际 2027-01-01T09:41:12Z", "一致",
		"平台返回摘要", "代理执行", "是（服务端代理", "代理重试", "否", "幂等重放", "否",
		"审批 ID", "APV-20270102-006", "幂等摘要", "审计 ID", "EV-20270101-0042", "复制审计 ID",
		"耗时", "860 毫秒")
	cosRTNotWantTexts(t, tt, "结果待核验", "失败", "已回滚")
	// 幂等重放：显式说明未重复执行
	st.OpenReceipt("RC-20270102-007")
	tt = renderReceipt("")
	cosRTWantTexts(t, tt, "已回读（已验证）", "幂等重放，未重复执行", "是（未重复执行）")
	// 未知：不显示成功；只读对账需两击；对账后 verified 且未二次调用平台
	st.OpenReceipt("RC-20270102-002")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "回执详情", "结果待核验（未确认成功）", "未确认写入是否成功",
		"外部平台写不可回滚", "只读对账核验", "转人工核验")
	cosRTNotWantTexts(t, tt, "已回读（已验证）", "已成功")
	if err := tt.Click("只读对账核验"); err != nil {
		t.Fatalf("click 只读对账核验: %v", err)
	}
	tt.Frame()
	if m.Calls()["reconcile"] != 0 {
		t.Fatal("对账第一击不应调用")
	}
	if !strings.Contains(st.Receipt.Note, "再次点击确认执行只读对账") {
		t.Fatalf("对账确认提示 = %q", st.Receipt.Note)
	}
	if err := tt.Click("只读对账核验"); err != nil {
		t.Fatalf("click 只读对账核验 2: %v", err)
	}
	tt.Frame()
	if m.Calls()["reconcile"] != 1 || m.Calls()["decide_approval"] != 0 {
		t.Fatalf("对账应只调用 reconcile 一次，不调用写口：%v", m.Calls())
	}
	cosRTWantTexts(t, tt, "已回读（已验证）", "回执未知，回读证实", "未重复执行")
	// 重载后保持：瞬态清空后仍能从本地持久回执读回
	st.ReloadTransient()
	if st.Receipt.Data != nil {
		t.Fatal("重载瞬态应清空回执视图")
	}
	st.OpenReceipt("RC-20270102-002")
	if st.Receipt.Data == nil || st.Receipt.Data.State != "verified" {
		t.Fatalf("重载后回执未保持：%+v", st.Receipt.Data)
	}
	tt = renderReceipt("")
	cosRTWantTexts(t, tt, "回执未知，回读证实")
	if p, ok := st.persisted["RC-20270102-002"]; !ok || p.State != "verified" {
		t.Fatalf("持久回执缺失：%+v", st.persisted)
	}

	// mismatch：失败 + 回读不符项 + 不假回滚
	st.OpenReceipt("RC-20270102-003")
	tt = renderReceipt("")
	cosRTWantTexts(t, tt, "回读不符（失败）", "回读不符项", "unloaded_at 回读为空（期望非空）",
		"外部平台写不可回滚", "转人工核验", "实际 未提供", "不一致")
	cosRTNotWantTexts(t, tt, "已回读（已验证）")
	if cosRTHasExact(tt, "已回滚") || cosRTHasExact(tt, "已撤销") {
		t.Error("不应出现假回滚/假撤销文案")
	}
	if err := tt.Click("转人工核验"); err != nil {
		t.Fatalf("click 转人工核验: %v", err)
	}
	tt.Frame()
	if !strings.Contains(st.Receipt.Note, "人工核验") {
		t.Fatalf("转人工提示 = %q", st.Receipt.Note)
	}

	// executing / verifying / failed：状态严格区分
	st.OpenReceipt("RC-20270102-004")
	tt = renderReceipt("")
	cosRTWantTexts(t, tt, "处理中（未确认成功）", "服务端执行中，尚未确认成功")
	cosRTNotWantTexts(t, tt, "已回读（已验证）")
	st.OpenReceipt("RC-20270102-005")
	tt = renderReceipt("")
	cosRTWantTexts(t, tt, "回读中（未确认成功）", "正在回读核验，尚未确认成功")
	cosRTNotWantTexts(t, tt, "已回读（已验证）")
	st.OpenReceipt("RC-20270102-006")
	tt = renderReceipt("")
	cosRTWantTexts(t, tt, "失败", "平台校验拒绝", "失败：平台校验拒绝（未改动源端），不自动重试", "转人工核验")
	cosRTNotWantTexts(t, tt, "已回读（已验证）")

	// viewer：不渲染对账/下一步按钮
	stV, _ := cosRTTestStore(t)
	stV.Actor = cosRTActor{UserID: "U-V", Name: "只读账号", Role: "viewer", Viewer: true}
	stV.OpenReceipt("RC-20270102-002")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), stV) })
	cosRTWantTexts(t, tt, "只读账号：等待有审批权限的人处理", "查看审计")
	if cosRTHasExact(tt, "只读对账核验") || cosRTHasExact(tt, "转人工核验") || cosRTHasExact(tt, "一键停用（熔断）") {
		t.Error("viewer 不应渲染回执写/恢复动作按钮")
	}
	// viewer 仍可只读导航：RC-1（audit+evidence）有「查看审计 / 查看工作项证据」
	stV2, _ := cosRTTestStore(t)
	stV2.Actor = cosRTActor{UserID: "U-V", Name: "只读账号", Role: "viewer", Viewer: true}
	stV2.OpenReceipt("RC-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), stV2) })
	cosRTWantTexts(t, tt, "查看审计", "查看工作项证据", "只读账号：等待有审批权限的人处理")
}

func TestCosRTReceiptBreakerTwoClick(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.Open = true
	st.Receipt = cosRTReceiptState{Data: &cosRTReceiptVM{
		ID: "RC-BRK", WorkItemID: "WI-20270102-004", ActionLabelZH: "确认卸货",
		State: "failed", MessageZH: "回读不符：已失败", NextStepZH: "请人工核验",
		AllowedNext: []string{"breaker", "manual"},
		ProxyUsed:   cosRTBoolPtr(true), IdempotentReplay: cosRTBoolPtr(false),
		DurationMs: -1,
	}}
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "动作回执", "失败", "一键停用（熔断）")
	if err := tt.Click("一键停用（熔断）"); err != nil {
		t.Fatalf("click 一键停用: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "停用原因（必填）", "确认停用", "取消")
	if err := tt.Click("确认停用"); err != nil {
		t.Fatalf("click 确认停用 empty: %v", err)
	}
	tt.Frame()
	if !strings.Contains(st.BreakerNote, "必须填写原因") || m.Calls()["breaker_trip"] != 0 {
		t.Fatalf("空原因应拒绝：note=%q calls=%v", st.BreakerNote, m.Calls())
	}
	st.BreakerReason = "回读不符，立即转只读"
	tt.Frame()
	if err := tt.Click("确认停用"); err != nil {
		t.Fatalf("click 确认停用 1: %v", err)
	}
	tt.Frame()
	if m.Calls()["breaker_trip"] != 0 || !strings.Contains(st.BreakerNote, "再次点击确认停用") {
		t.Fatalf("第一击应只武装：note=%q calls=%v", st.BreakerNote, m.Calls())
	}
	if err := tt.Click("确认停用"); err != nil {
		t.Fatalf("click 确认停用 2: %v", err)
	}
	tt.Frame()
	if m.Calls()["breaker_trip"] != 1 {
		t.Fatalf("第二击应触发熔断：%v", m.Calls())
	}
	if st.BreakerOpen {
		t.Error("触发后应关闭确认框")
	}
	// 可见反馈：熔断成功文案渲染在回执卡（不只写未渲染的 st.Note）
	cosRTWantTexts(t, tt, "已触发一键停用（熔断）：写动作转只读，重置需 owner 填写原因")
	if st.Receipt.NoteID != "RC-BRK" {
		t.Errorf("回执提示未标明所属回执：%q", st.Receipt.NoteID)
	}
}

// ---- Alert 报警抽屉 ----

func TestCosRTAlertDrawerLevelsTaskErrorAndActions(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.OpenInbox()
	st.OpenAlerts("")
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTAlertDrawerView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "报警（需处置 / 留痕）", "L0 静默 1 条仅审计可查",
		"待卸货超时：DP-20270102-0001", "L2 需处置", "L0 静默",
		"为什么报：任务到站后超过 60 分钟未确认卸货（阈值 60 分钟）",
		"任务读取失败：DP-20270102-0006", "读不到，不显示为 0",
		"SLA 超时：确认卸货审批 APV-20270102-001", "为什么报：审批首响已超过 SLA 窗口（30 分钟）",
		"待审批：确认卸货 DP-20270102-0001", "低电：车辆 UVD-0007 电量 12%")
	cosRTNotWantTexts(t, tt, "L0 静默空跑记录（仅审计可查）", "L0 静默空跑记录")
	// 排序：L2 在 L1 前（聚焦为空时按层级）
	all := cosRTTextAll(tt)
	if i2, i1 := strings.Index(all, "待卸货超时：DP-20270102-0001"), strings.Index(all, "低电：车辆 UVD-0007 电量 12%"); i2 < 0 || i1 < 0 || i2 > i1 {
		t.Errorf("L2 应排在 L1 前：L2=%d L1=%d", i2, i1)
	}
	// 去处理：打开同一工作项（不是新建/跳旧页）
	if err := tt.Click("去处理"); err != nil {
		t.Fatalf("click 去处理: %v", err)
	}
	tt.Frame()
	if st.Detail.Item == nil || st.Detail.Item.ID != "WI-20270102-001" {
		t.Fatalf("去处理未打开同一工作项：%+v", st.Detail.Item)
	}
	if st.AlertOpen {
		t.Error("去处理后应关闭报警抽屉")
	}

	// 转工作项去重：已关联的 AL-1 不重复建单
	st, m = cosRTTestStore(t)
	st.OpenInbox()
	st.OpenAlerts("")
	before := len(st.Inbox.Data)
	st.AlertAction("AL-20270102-001", "to_workitem")
	if len(st.Inbox.Data) != before {
		t.Fatalf("已关联报警不应重复建单：%d -> %d", before, len(st.Inbox.Data))
	}
	if !strings.Contains(st.Alerts.Notes["AL-20270102-001"], "未重复建单") {
		t.Fatalf("去重提示缺失：%q", st.Alerts.Notes["AL-20270102-001"])
	}
	// 未关联的 AL-7：新建一次，再点返回同一工作项（不重复）
	st.AlertAction("AL-20270102-007", "to_workitem")
	afterFirst := len(st.Inbox.Data)
	if afterFirst != before+1 {
		t.Fatalf("未关联报警应新建 1 条：%d -> %d", before, afterFirst)
	}
	if st.findAlert("AL-20270102-007").WorkItemID != "WI-AL-20270102-007" {
		t.Fatalf("新工作项 ID = %+v", st.findAlert("AL-20270102-007"))
	}
	st.AlertAction("AL-20270102-007", "to_workitem")
	if len(st.Inbox.Data) != afterFirst {
		t.Fatalf("再次转工作项不应重复建单：%d -> %d", afterFirst, len(st.Inbox.Data))
	}

	// 忽略：必须先填原因，再确认；忽略后留痕
	st, m = cosRTTestStore(t)
	st.OpenInbox()
	st.OpenAlerts("AL-20270102-007")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTAlertDrawerView(c, themeLightForTest(), st) })
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("click 忽略: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "原因 / 结论（必填，中文）", "确认忽略")
	if err := tt.Click("确认忽略"); err != nil {
		t.Fatalf("click 确认忽略 empty: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_ignore"] != 0 {
		t.Fatalf("空原因不应调用 adapter：%v", m.Calls())
	}
	cosRTWantTexts(t, tt, "忽略报警必须填写原因")
	*st.AlertReason("AL-20270102-007") = "现场已确认恢复"
	tt.Frame()
	if err := tt.Click("确认忽略"); err != nil {
		t.Fatalf("click 确认忽略 2: %v", err)
	}
	tt.Frame()
	if m.Calls()["alert_ignore"] != 1 {
		t.Fatalf("应调用一次 ignore：%v", m.Calls())
	}
	cosRTWantTexts(t, tt, "已忽略 · 运营负责人：现场已确认恢复")

	// 关单：必须填结论
	st, m = cosRTTestStore(t)
	st.OpenInbox()
	st.OpenAlerts("")
	st.AlertOpenAction("AL-20270102-002", "close")
	st.AlertAction("AL-20270102-002", "close")
	if m.Calls()["alert_close"] != 0 {
		t.Fatal("空结论不应关单")
	}
	*st.AlertReason("AL-20270102-002") = "电量已补足，平台状态恢复"
	st.AlertAction("AL-20270102-002", "close")
	if m.Calls()["alert_close"] != 1 {
		t.Fatal("填结论后应关单")
	}
	if st.findAlert("AL-20270102-002").State != "closed" {
		t.Fatalf("关单状态 = %+v", st.findAlert("AL-20270102-002"))
	}

	// viewer：只读提示，无处置按钮
	stV, _ := cosRTTestStore(t)
	stV.Actor = cosRTActor{UserID: "U-V", Name: "只读账号", Role: "viewer", Viewer: true}
	stV.OpenInbox()
	stV.OpenAlerts("")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTAlertDrawerView(c, themeLightForTest(), stV) })
	cosRTWantTexts(t, tt, "只读账号：等待有审批权限的人处理")
	// 只读导航保留（查看证据/去处理同对象）；写动作隐藏
	if !cosRTHasExact(tt, "去处理") {
		t.Error("viewer 应保留只读导航「去处理」")
	}
	for _, label := range []string{"转工作项", "确认报警", "忽略", "升级", "关单"} {
		if cosRTHasExact(tt, label) {
			t.Errorf("viewer 不应渲染报警写动作按钮 %q", label)
		}
	}
}

// ---- 运营看板 ----

func TestCosRTDashboardHonestBaselineAndDrill(t *testing.T) {
	st, _ := cosRTTestStore(t)
	st.OpenDashboard()
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "运营看板（基础）", "本地只读样例", "自主闭环率（含审批）", "自主闭环率（不含审批）",
		"关键字段准确率", "SLA 达成率", "人工接管率", "回读一致率", "审计覆盖率", "待采集",
		"待 H-20270102-01 度量契约采集基线", "零容忍指标（未实测显示「待实测」，不编 0）",
		"重复副作用", "越权 / 未授权写", "待实测", "分桶（样本不足不给结论）", "样本不足",
		"交接班摘要", "待审批 1 件", "异常 2 件")
	all := cosRTTextAll(tt)
	if strings.Contains(all, "0%") {
		t.Error("未采集闭环率不应显示 0%")
	}
	if strings.Contains(all, "重复副作用：0") || strings.Contains(all, "越权 / 未授权写：0") {
		t.Error("未实测零容忍指标不应编 0")
	}
	if cosRTKPIValueText(cosRTKPIValue{Collected: false, Text: "0"}) != "待采集" {
		t.Error("未采集即使 Text=0 也应显示待采集")
	}
	if cosRTKPIValueText(cosRTKPIValue{Collected: true, Text: "42%"}) != "42%" {
		t.Error("已采集应显示真实值")
	}
	if got := cosRTZeroToleranceText(""); got != "待实测" {
		t.Errorf("零容忍未实测 = %q", got)
	}
	if got := cosRTZeroToleranceText("0"); got != "0" {
		t.Errorf("已实测 0 应显示 0：%q", got)
	}
	// 点数字下钻到同一对象/同一队列
	if err := tt.Click("待审批"); err != nil {
		t.Fatalf("click 待审批 tile: %v", err)
	}
	tt.Frame()
	if st.Mode != "inbox" || st.Inbox.Filter.Tab != cosRTTabApproval {
		t.Fatalf("看板下钻未到待审批队列：mode=%q filter=%+v", st.Mode, st.Inbox.Filter)
	}
	cosRTWantTexts(t, tt, "统一工作收件箱", "卸货确认待审批：DP-20270102-0002")
	// 熔断次数下钻打开同一报警
	st.OpenDashboard()
	tt.Frame()
	if err := tt.Click("熔断次数"); err != nil {
		t.Fatalf("click 熔断次数: %v", err)
	}
	tt.Frame()
	if !st.AlertOpen || st.Alerts.FocusID != "AL-20270102-004" {
		t.Fatalf("熔断下钻未打开报警：open=%v focus=%q", st.AlertOpen, st.Alerts.FocusID)
	}
	cosRTWantTexts(t, tt, "单动作代理熔断：回读不符")
}

func mustRTApproval(t *testing.T, st *cosRTStore, id string) *cosRTApprovalVM {
	t.Helper()
	ap, err := st.adapter.Approval(id)
	if err != nil {
		t.Fatalf("approval %s: %v", id, err)
	}
	return ap
}

// ---- 常驻 Agent 对话侧栏 ----

func TestCosRTAgentDockReadonlyRefusalDraftAndHostThread(t *testing.T) {
	st, m := cosRTTestStore(t)
	st.Dock.Open = true
	render := func() *ui.Tester {
		return cosRTTestRender(t, 380, 1100, func(c *ui.Context) {
			ui.Column(c).Width(360).Height(1100).FillHeight().Children(func() {
				cosRTAgentDockView(c, themeLightForTest(), st)
			})
		})
	}
	tt := render()
	cosRTWantTexts(t, tt, "运营助手（常驻）", "引用：未引用对象",
		"只读对话：写动作请到审批卡由真人提交、另一位真人审批；本侧栏不代批、不提交。",
		"只读提问（写动作请走审批卡）", "发送")
	// 无引用/无证据：拒答不编数字
	st.Dock.Input = "今天最急的几单？"
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("click 发送: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "没有可引用的真实证据（待补），不编造数字", "只读 / 待补")
	// 引用工作项：回答带 [E1]/来源/数据截至 + 同一组件预览卡（点开同一对象）
	st.DockSetReference("work_item", "WI-20270102-001", "")
	st.Dock.Input = "这单下一步做什么？"
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("click 发送 2: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "依据工作项 WI-20270102-001", "证据 [E1] 来自平台实时",
		"数据截至 2027-01-02 10:10（东八）", "打开工作项", "引用：工作项（WI-20270102-001）")
	if err := tt.Click("打开工作项"); err != nil {
		t.Fatalf("click 打开工作项: %v", err)
	}
	tt.Frame()
	if st.Detail.Item == nil || st.Detail.Item.ID != "WI-20270102-001" {
		t.Fatalf("dock 卡片未打开同一工作项：%+v", st.Detail.Item)
	}
	// 写请求：只拒答/指引，不调用任何写口/不创建审批
	before := m.Calls()
	st.Dock.Input = "帮我确认卸货"
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("click 发送 3: %v", err)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "对话只读：写动作不能在对话里提交、批准或代批", "审批卡")
	if st.Approval.Data != nil {
		t.Error("对话写请求不应创建/打开审批")
	}
	after := m.Calls()
	for _, k := range []string{"decide_approval", "submit_proposal", "breaker_trip", "reconcile"} {
		if after[k] != before[k] {
			t.Errorf("对话写请求不应调用 %s：before=%v after=%v", k, before, after)
		}
	}
	if strings.Contains(cosRTTextAll(tt), "READONLY_FORBIDDEN") {
		t.Error("主文案不应裸露英文 code")
	}
	// 草稿保留：收起/打开、切换对象抽屉都不丢
	st.Dock.Input = "草稿：查一下青岛待卸"
	st.DockClose()
	st.DockToggle()
	if st.Dock.Input != "草稿：查一下青岛待卸" {
		t.Fatalf("草稿丢失：%q", st.Dock.Input)
	}
	st.OpenApproval("APV-20270102-001")
	st.CloseApproval()
	st.OpenWorkItem("WI-20270102-001")
	st.CloseWorkItem()
	if st.Dock.Input != "草稿：查一下青岛待卸" {
		t.Fatalf("切换对象后草稿丢失：%q", st.Dock.Input)
	}
	// 审批/回执预览卡：点开同一对象（不在会话里审批）
	ap := mustRTApproval(t, st, "APV-20270102-001")
	st.Dock.Messages = append(st.Dock.Messages, cosRTAgentMessage{Role: "assistant", Text: "发现一条待审批。", Approval: ap})
	tt.Frame()
	cosRTWantTexts(t, tt, "打开审批卡", "审批 APV-20270102-001 · 确认卸货")
	if err := tt.Click("打开审批卡"); err != nil {
		t.Fatalf("click 打开审批卡: %v", err)
	}
	tt.Frame()
	if st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" {
		t.Fatalf("dock 审批卡未打开同一审批：%+v", st.Approval.Data)
	}
	// 宿主线程复用：HostThread 返回 true 时直接渲染 cosWorkbenchThread 占位（同一线程/composer）
	called := false
	st.Dock.HostThread = func(c *ui.Context, p *theme.Palette) bool {
		called = true
		ui.Text(c, "宿主线程占位").FontSize(textXs)
		return true
	}
	tt = cosRTTestRender(t, 380, 1100, func(c *ui.Context) {
		ui.Column(c).Width(360).Height(1100).FillHeight().Children(func() {
			cosRTAgentDockView(c, themeLightForTest(), st)
		})
	})
	if !called || !tt.HasText("宿主线程占位") {
		t.Fatalf("宿主线程未复用：called=%v texts=%v", called, tt.Texts())
	}
	if tt.HasText("只读提问（写动作请走审批卡）") {
		t.Error("宿主线程渲染时不应再画第二个 composer")
	}
	// HostThread 返回 false（线程数据未就绪）→ 回退共享卡片只读视图
	st.Dock.HostThread = func(c *ui.Context, p *theme.Palette) bool { return false }
	tt = cosRTTestRender(t, 380, 1100, func(c *ui.Context) {
		ui.Column(c).Width(360).Height(1100).FillHeight().Children(func() {
			cosRTAgentDockView(c, themeLightForTest(), st)
		})
	})
	cosRTWantTexts(t, tt, "只读提问（写动作请走审批卡）")
}

// ---- 统一壳覆盖层 + 深链 + 返回保留 ----

func TestCosRTOverlayDeepLinksAndNoPageJump(t *testing.T) {
	st, _ := cosRTTestStore(t)
	var replaced []string
	oldHash, oldReplace := cosWebHashHook, cosWebReplaceHashHook
	oldEntry := cosRTRuntimeEntryOverride
	cosRTRuntimeEntryOverride = cosRTBoolPtr(true)
	cosWebHashHook = func() string { return "" }
	cosWebReplaceHashHook = func(h string) { replaced = append(replaced, h) }
	t.Cleanup(func() {
		cosWebHashHook, cosWebReplaceHashHook = oldHash, oldReplace
		cosRTRuntimeEntryOverride = oldEntry
	})

	st.OpenInbox()
	st.SetFilter(cosRTInboxFilter{Tab: cosRTTabTodo, City: "青岛"}.Normalized())
	// 深链：work-item 直达（刷新/分享同一对象）
	if !st.ApplyDeepLink("#/work-item/WI-20270102-001") {
		t.Fatal("workitem deep link should apply")
	}
	if st.Detail.Item == nil || st.Detail.Item.ID != "WI-20270102-001" || !st.Open {
		t.Fatalf("workitem deep link = %+v", st.Detail.Item)
	}
	if got := replaced[len(replaced)-1]; got != "#/work-item/WI-20270102-001" {
		t.Errorf("hash = %q", got)
	}
	tt := cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "工作台 · 统一 Runtime", "工作项详情", "待卸货超时：任务 DP-20270102-0001")
	// 返回列表：筛选保留
	if err := tt.Click("返回收件箱"); err != nil {
		t.Fatalf("click 返回收件箱: %v", err)
	}
	tt.Frame()
	if st.Inbox.Filter.City != "青岛" || st.Inbox.Filter.Tab != cosRTTabTodo {
		t.Fatalf("深链返回丢筛选：%+v", st.Inbox.Filter)
	}
	// 深链：approval / alert / receipt
	st.ApplyDeepLink("#/approval/APV-20270102-001")
	if st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" {
		t.Fatalf("approval deep link = %+v", st.Approval.Data)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "审批卡", "确认卸货")
	st.CloseApproval()
	st.ApplyDeepLink("#/alert/AL-20270102-001")
	if !st.AlertOpen || st.Alerts.FocusID != "AL-20270102-001" {
		t.Fatalf("alert deep link = open %v focus %q", st.AlertOpen, st.Alerts.FocusID)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "报警（需处置 / 留痕）", "待卸货超时：DP-20270102-0001")
	st.CloseAlerts()
	st.ApplyDeepLink("#/receipt/RC-20270102-001")
	if st.Receipt.Data == nil || st.Receipt.Data.ID != "RC-20270102-001" {
		t.Fatalf("receipt deep link = %+v", st.Receipt.Data)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "回执详情", "已回读（已验证）")
	// 深链：收件箱筛选（URL query 复原页签/城市/搜索）
	f := cosRTInboxFilter{Tab: cosRTTabAbnormal, City: "烟台", Overdue: "1", Query: "低电"}
	if !st.ApplyDeepLink("#/work-inbox?" + cosRTInboxFilterQuery(f)) {
		t.Fatal("inbox filter deep link should apply")
	}
	if st.Inbox.Filter.Tab != cosRTTabAbnormal || st.Inbox.Filter.City != "烟台" || st.Inbox.Filter.Query != "低电" {
		t.Fatalf("inbox filter deep link = %+v", st.Inbox.Filter)
	}
	tt.Frame()
	cosRTWantTexts(t, tt, "低电报警：车辆 UVD-0007 电量 12%")
	// 地址栏 query（?open=approval&id=）与重复应用不重开
	cosWebHashHook = func() string { return "" }
	oldQuery := cosWebQueryHook
	qm := map[string]string{"open": "approval", "id": "APV-20270102-002"}
	cosWebQueryHook = func(k string) string { return qm[k] }
	t.Cleanup(func() { cosWebQueryHook = oldQuery })
	if !st.ApplyURL() {
		t.Fatal("query deep link should apply")
	}
	if st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-002" {
		t.Fatalf("query deep link = %+v", st.Approval.Data)
	}
	if st.ApplyURL() {
		t.Error("同一深链不应重复应用")
	}
	// CloseOverlay：退出覆盖层（回原分区原位置），深链清除（只 replaceState，不跳页）
	st.CloseOverlay()
	if st.Open {
		t.Error("CloseOverlay 后仍打开")
	}
	if got := replaced[len(replaced)-1]; got != "" {
		t.Errorf("关闭后 hash 应清空：%q", got)
	}
	// 顶栏入口：只切覆盖层状态，不改 section
	s := &cosPanel{section: cosSecOrders}
	a := &App{}
	a.cosRTOpenFromTopbar(s)
	if !st.Open || s.section != cosSecOrders {
		t.Fatalf("topbar open: open=%v section=%q", st.Open, s.section)
	}
	a.cosRTOpenFromTopbar(s)
	if !st.Open || st.Mode != "inbox" || st.Detail.Item != nil {
		t.Fatalf("topbar 再次点击应回收件箱首页：%+v", st)
	}
	// 主壳深链同步入口（cosRTSyncDeepLink）：hash 直达 approval
	cosWebHashHook = func() string { return "#/approval/APV-20270102-001" }
	cosWebQueryHook = oldQuery
	a.cosRTSyncDeepLink(nil)
	if st.Approval.Data == nil || st.Approval.Data.ID != "APV-20270102-001" {
		t.Fatalf("cosRTSyncDeepLink 未生效：%+v", st.Approval.Data)
	}
	if s.section != cosSecOrders {
		t.Errorf("深链不应改分区：%q", s.section)
	}
	// 刷新恢复同一对象：瞬态清空后地址栏 hash 仍能直达同一工作项
	st.CloseOverlay()
	st.ReloadTransient()
	cosWebHashHook = func() string { return "#/work-item/WI-20270102-006" }
	cosWebQueryHook = oldQuery
	a.cosRTSyncDeepLink(nil)
	if st.Detail.Item == nil || st.Detail.Item.ID != "WI-20270102-006" {
		t.Fatalf("刷新后深链未恢复同一对象：%+v", st.Detail.Item)
	}
	// 审批卡「去审批中心」入口（回调由集成壳注入）
	centerCalled := false
	st.OpenApprovalCenter = func() { centerCalled = true }
	st.OpenApproval("APV-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), st, false) })
	if err := tt.Click("去审批中心"); err != nil {
		t.Fatalf("click 去审批中心: %v", err)
	}
	if !centerCalled {
		t.Error("去审批中心回调未触发")
	}
	// 回执「查看审计」按钮（allowed_next=audit）
	st.OpenReceipt("RC-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTReceiptCard(c, themeLightForTest(), st, st.Receipt.Data, "drawer") })
	if cosRTHasExact(tt, "查看审计") {
		if err := tt.Click("查看审计"); err != nil {
			t.Fatalf("click 查看审计: %v", err)
		}
		tt.Frame()
		if !strings.Contains(st.Receipt.Note, "EV-20270101-0042") {
			t.Errorf("查看审计提示 = %q", st.Receipt.Note)
		}
	} else {
		t.Error("回执缺少查看审计入口")
	}
}

func TestCosRTNarrowScreenBasicsAndKeyboardFocus(t *testing.T) {
	st, _ := cosRTTestStore(t)
	st.OpenInbox()
	// 窄屏 390x900：收件箱/详情/审批/回执基础可用（不崩溃、标题与主要动作在窗口内）
	tt := cosRTTestRender(t, 390, 900, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "统一工作收件箱", "待卸货超时：任务 DP-20270102-0001")
	if r, ok := tt.Find("待卸货超时：任务 DP-20270102-0001"); !ok || r.X+r.W > 391 {
		t.Errorf("窄屏列表行超出窗口：%+v ok=%v", r, ok)
	}
	st.OpenWorkItem("WI-20270102-001")
	tt = cosRTTestRender(t, 390, 900, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "工作项详情", "待卸货超时：任务 DP-20270102-0001", "证据链")
	st.OpenApproval("APV-20270102-001")
	tt = cosRTTestRender(t, 390, 900, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "审批卡", "改什么", "最坏结果", "怎么恢复")
	if r, ok := tt.Find("批准"); !ok || r.X+r.W > 391 {
		t.Errorf("窄屏审批按钮超出窗口：%+v ok=%v", r, ok)
	}
	st.OpenReceipt("RC-20270102-002")
	tt = cosRTTestRender(t, 390, 900, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "回执详情", "结果待核验（未确认成功）")
	st.OpenAlerts("")
	tt = cosRTTestRender(t, 390, 900, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "报警（需处置 / 留痕）", "待卸货超时：DP-20270102-0001")
	st.OpenDashboard()
	tt = cosRTTestRender(t, 390, 900, func(c *ui.Context) { cosRTOverlayView(c, themeLightForTest(), st) })
	cosRTWantTexts(t, tt, "运营看板（基础）", "待采集")

	// 键盘可达：Tab 能聚焦到审批卡的主按钮，回车触发两击确认的第一击（不提交）
	st.OpenApproval("APV-20270102-001")
	tt = cosRTTestRender(t, 900, 1200, func(c *ui.Context) { cosRTApprovalCard(c, themeLightForTest(), st, false) })
	reached := false
	for i := 0; i < 120; i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused("批准") {
			reached = true
			break
		}
	}
	if !reached {
		t.Error("Tab 未聚焦到「批准」按钮（键盘不可达）")
	} else {
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if !strings.Contains(st.Approval.Note, "再次点击确认批准") {
			t.Errorf("键盘回车未触发第一击确认：%q", st.Approval.Note)
		}
		if st.Approval.Data.Status != "pending" {
			t.Error("第一击不应提交审批")
		}
	}
}

// ---- 源码守卫：不按租户写分支 / 不新增写口 / 不新造色值 ----

func TestCosRTRuntimeShellSourceGuards(t *testing.T) {
	components := []string{
		"cos_runtime_vm.go", "cos_runtime_adapter.go", "cos_runtime_store.go",
		"cos_runtime_ui.go", "cos_runtime_cards.go",
	}
	all := append(append([]string(nil), components...), "cos_runtime_shell.go")
	for _, f := range all {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		src := string(b)
		for _, banned := range []string{
			"TEN-", "ui.Hex(", "/platform/tasks/", "confirm-unload",
			"cosWebNavigate(", "window.location",
		} {
			if strings.Contains(src, banned) {
				t.Errorf("%s 不应包含 %q（不写死租户/不新增写口/不跳页/不新造色值）", f, banned)
			}
		}
	}
	// 共享组件/适配层/状态仓不得按租户分支，也不得直接切分区页。
	// 集成壳 cos_runtime_shell.go 仅复用既有工作台线程数据源与「去审批中心」既有页面入口（显式链接）。
	for _, f := range components {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"cosTenantIsUnmanned", "isUVD", "cosEnterSection"} {
			if strings.Contains(string(b), banned) {
				t.Errorf("%s 不应按租户分支/直接跳页 %q", f, banned)
			}
		}
	}
	// 样例数据/默认身份/固定线程键只能留在 mock adapter（接真实后端后组件不得再携带样例 ID/词表）。
	for _, f := range []string{"cos_runtime_vm.go", "cos_runtime_store.go", "cos_runtime_ui.go", "cos_runtime_cards.go", "cos_runtime_shell.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, banned := range []string{"AL-20270102-", "WI-20270102-", "DP-20270102-", "U-2001", "UVD-0003", "UVD-0007", "runtime-dock", "青岛", "廊坊", "烟台"} {
			if strings.Contains(src, banned) {
				t.Errorf("%s 不应硬编码样例数据/默认身份/线程键 %q", f, banned)
			}
		}
	}
	// adapter 文件：无网络调用（只前端 mock/接口占位）。
	if b, err := os.ReadFile("cos_runtime_adapter.go"); err == nil {
		for _, banned := range []string{"net/http", "/platform/tasks/", "confirm-unload"} {
			if strings.Contains(string(b), banned) {
				t.Errorf("cos_runtime_adapter.go 不应包含 %q", banned)
			}
		}
	}
}
