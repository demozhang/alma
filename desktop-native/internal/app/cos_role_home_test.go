package app

// 岗位首页「我的工作」（cos_role_home.go）测试：订单任务闭环台。
// 覆盖：审批分工过滤 / 关键参数与短动作解析 / 任务卡组装（规则+样例匹配）/ 流程三栏
// （需要你处理 / Agent 跟进中 / 已回读闭单·只认源端回读）/ 首屏只拉三块（httptest +
// 源码守卫）/ 渲染三栏与空态、错误态、只读角色无写按钮。

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosRoleHomeTestClient(role, roleLabel, uid string) *cosClient {
	return &cosClient{tenant: "TEN-X", role: role, roleLabel: roleLabel, userID: uid, email: uid + "@cos.local"}
}

func cosRoleHomeTestPanel(c *cosClient) *cosPanel {
	return &cosPanel{client: c, prefix: "rht-"}
}

// ---- 审批过滤（口径同工作台 cosWbApprovalVisible）----

func TestCosRoleHomeApprovalsSplit(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	mkPending := func() []cosApproval {
		return []cosApproval{
			{ID: "APV-FRESH", Action: "shengbao.business_action", Status: "pending",
				RequestedAt: "2026-12-29T10:00:00Z"},
			{ID: "APV-EXPIRED", Action: "shengbao.business_action", Status: "pending",
				RequestedAt: "2026-12-27T10:00:00Z", ExpiresAt: "2026-12-28T00:00:00Z"},
			{ID: "APV-ASSIGNED", Action: "shengbao.business_action", Status: "pending",
				RequestedAt: "2026-12-29T10:00:00Z",
				Payload:     map[string]any{"params": map[string]any{"kind": "receivable_adjust"}}},
		}
	}

	// ① owner + approver_roles=[owner,ops]、无 action_assignments → 兜底放行（过期除外）。
	c := cosRoleHomeTestClient("owner", "", "USR-OWNER")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	mine, others := cosRoleHomeApprovalsSplit(mkPending(), cosRoleHomeTestPanel(c), now)
	if len(mine) != 2 || mine[0].ID != "APV-FRESH" || mine[1].ID != "APV-ASSIGNED" {
		t.Fatalf("owner 兜底后 mine = %+v, others = %+v", mine, others)
	}
	if len(others) != 1 || others[0].ID != "APV-EXPIRED" {
		t.Fatalf("过期单应在 others：%+v", others)
	}

	// ② 有分工行 → 只认指定 user_id（ops 但未被点名 → 全滤掉）。
	c2 := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c2.apprCfgTenant = "TEN-X"
	c2.apprCfg = &cosApprovalSettings{}
	c2.apprCfg.Actions = []cosApprovalActionMeta{{Key: "shengbao.business_action.receivable_adjust"}}
	c2.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	c2.apprCfg.Settings.ActionAssignments = []cosApprovalAssignment{
		{ActionKey: "shengbao.business_action.receivable_adjust", RoleName: "财务经理", UserID: "USR-FIN"},
	}
	mine, others = cosRoleHomeApprovalsSplit(mkPending(), cosRoleHomeTestPanel(c2), now)
	if len(mine) != 1 || mine[0].ID != "APV-FRESH" {
		t.Fatalf("分工行只认指定人：mine = %+v", mine)
	}
	if len(others) != 2 {
		t.Fatalf("others = %+v", others)
	}

	// ③ 分工行点名当前 uid → 放行。
	c3 := cosRoleHomeTestClient("ops", "财务经理", "USR-FIN")
	c3.apprCfgTenant = "TEN-X"
	c3.apprCfg = &cosApprovalSettings{}
	c3.apprCfg.Actions = []cosApprovalActionMeta{{Key: "shengbao.business_action.receivable_adjust"}}
	c3.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	c3.apprCfg.Settings.ActionAssignments = []cosApprovalAssignment{
		{ActionKey: "shengbao.business_action.receivable_adjust", RoleName: "财务经理", UserID: "USR-FIN"},
	}
	mine, others = cosRoleHomeApprovalsSplit(mkPending(), cosRoleHomeTestPanel(c3), now)
	ids := make([]string, 0, len(mine))
	for _, ap := range mine {
		ids = append(ids, ap.ID)
	}
	if len(mine) != 2 || ids[0] != "APV-FRESH" || ids[1] != "APV-ASSIGNED" {
		t.Fatalf("分工行点名当前 uid 应放行：mine = %+v, others = %+v", ids, others)
	}

	// ④ 设置没拉到（cfg == nil）→ 不预拦交后端（可见）。
	c4 := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	mine, others = cosRoleHomeApprovalsSplit(mkPending(), cosRoleHomeTestPanel(c4), now)
	if len(mine) != 2 || len(others) != 1 {
		t.Fatalf("cfg nil 不预拦：mine = %+v, others = %+v", mine, others)
	}

	// ⑤ viewer（只读）→ 全滤到 others。
	c5 := cosRoleHomeTestClient("viewer", "销售经理", "USR-VIEW")
	c5.apprCfgTenant = "TEN-X"
	c5.apprCfg = &cosApprovalSettings{}
	c5.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	mine, others = cosRoleHomeApprovalsSplit(mkPending(), cosRoleHomeTestPanel(c5), now)
	if len(mine) != 0 || len(others) != 3 {
		t.Fatalf("viewer 全滤：mine = %+v, others = %+v", mine, others)
	}
}

// ---- 关键参数解析与短动作 ----

func TestCosRoleHomeSampleChips(t *testing.T) {
	// R10：计划/已拣/已发/批次/尚差 + 业务日。
	got := cosRoleHomeSampleChips("R10", cosAlertSample{
		Reason: "计划 4 件，已拣 4 件，已发 3 件（2 个发货批次），尚差 1 件", BusinessDay: "2026-12-28"})
	want := []string{"计划 4 件", "已拣 4 件", "已发 3 件", "尚差 1 件", "批次 2", "业务日 2026-12-28"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("R10 chips = %v, want %v", got, want)
	}
	// R9：应拣/实拣/少拣（实拣 ≥ 应拣不编少拣）。
	got = cosRoleHomeSampleChips("R9", cosAlertSample{Reason: "差异 5 件（应拣 5 / 实拣 0）；差异阶段 拣货"})
	want = []string{"应拣 5", "实拣 0", "少拣 5"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("R9 chips = %v, want %v", got, want)
	}
	got = cosRoleHomeSampleChips("R9", cosAlertSample{Reason: "差异 1 件（应拣 1 / 实拣 3）"})
	if len(got) != 2 || got[0] != "应拣 1" || got[1] != "实拣 3" {
		t.Fatalf("R9 无少拣 chips = %v", got)
	}
	// R12：未收金额 + 到期日。
	got = cosRoleHomeSampleChips("R12", cosAlertSample{
		Status: "未收 ¥1,234.50（到期 2026-12-20）", Reason: "未收 ¥1,234.50，到期 2026-12-20，账期 12月"})
	want = []string{"未收 ¥1,234.50", "到期 2026-12-20"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("R12 chips = %v, want %v", got, want)
	}
	// R15：送货/系统下单/差异。
	got = cosRoleHomeSampleChips("R15", cosAlertSample{Status: "送货 3 / 系统下单 4，差异 -1"})
	want = []string{"送货 3", "系统下单 4", "差异 -1"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("R15 chips = %v, want %v", got, want)
	}
	// 普通订单规则：业务日 + 状态中文。
	got = cosRoleHomeSampleChips("R4", cosAlertSample{Status: "SHIPPED", BusinessDay: "2026-11-10"})
	want = []string{"业务日 2026-11-10", "状态 已发货"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("R4 chips = %v, want %v", got, want)
	}
	// 解析不到：如实为空，不编。
	if got := cosRoleHomeSampleChips("R10", cosAlertSample{}); len(got) != 0 {
		t.Fatalf("无参数 chips = %v，want 空", got)
	}
}

func TestCosRoleHomeNextStep(t *testing.T) {
	r10 := cosAlertRule{Rule: "R10", Samples: []cosAlertSample{{Reason: "计划 4 件，已拣 4 件，已发 3 件，尚差 1 件"}}}
	if got := cosRoleHomeNextStep(r10); got != "跟仓管确认剩余 1 件发出时间，发齐回读关单" {
		t.Errorf("R10 next = %q", got)
	}
	if got := cosRoleHomeNextStep(cosAlertRule{Rule: "R10"}); got != "跟仓管确认剩余件数发出时间，发齐回读关单" {
		t.Errorf("R10 无参数 next = %q", got)
	}
	// R5（2026-12-30 创始人口径更新：先能写）：流程看板先登记客户名，再通知数据运维源端补名。
	if got := cosRoleHomeNextStep(cosAlertRule{Rule: "R5"}); got != "在流程看板登记核对后的客户名（先记平台），通知盛包数据运维在源端补名，等回读" {
		t.Errorf("R5 next = %q", got)
	}
	r9 := cosAlertRule{Rule: "R9", Samples: []cosAlertSample{{Reason: "差异 5 件（应拣 5 / 实拣 0）"}}}
	if got := cosRoleHomeNextStep(r9); got != "仓管核实少拣 5 件，确认补拣/取消后回读" {
		t.Errorf("R9 next = %q", got)
	}
	if got := cosRoleHomeNextStep(cosAlertRule{Rule: "R4"}); got != "催签收/查物流" {
		t.Errorf("R4 next = %q", got)
	}
	if got := cosRoleHomeNextStep(cosAlertRule{Rule: "RX"}); got != "" {
		t.Errorf("未知规则 next = %q，want 空", got)
	}
}

// ---- 审批卡关键参数 ----

func TestCosRoleHomeApprovalChips(t *testing.T) {
	ap := cosApproval{
		Action: "reconcile.backfill_missing",
		Payload: map[string]any{
			"summary": map[string]any{"eligible_count": float64(29), "total_cents": float64(64793), "risk": map[string]any{"level": "high"}},
		},
	}
	got := cosRoleHomeApprovalChips(ap)
	want := []string{"对象：对账补漏/对齐（条数与业务日见摘要）", "金额 ¥647.93", "数量 29", "风险 高"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("approval chips = %v, want %v", got, want)
	}
	ap2 := cosApproval{Action: "trip.unload", Payload: map[string]any{"order_no": "SO-9", "plate_no": "京A"}}
	got = cosRoleHomeApprovalChips(ap2)
	if len(got) == 0 || got[0] != "单号 SO-9" {
		t.Fatalf("unload chips = %v, want 单号 SO-9 开头", got)
	}
	if got := cosRoleHomeApprovalChips(cosApproval{Action: "x"}); len(got) != 0 {
		t.Fatalf("空审批 chips = %v，want 空", got)
	}
}

func TestCosRoleHomeApprovalWhat(t *testing.T) {
	ba := func(kind string) cosApproval {
		return cosApproval{Action: "shengbao.business_action", Payload: map[string]any{"params": map[string]any{"kind": kind}}}
	}
	if got := cosRoleHomeApprovalWhat(ba("receivable_adjust")); got != "补应收/改账" {
		t.Errorf("receivable_adjust = %q", got)
	}
	if got := cosRoleHomeApprovalWhat(ba("delivery_change")); got != "改交期" {
		t.Errorf("delivery_change = %q", got)
	}
	if got := cosRoleHomeApprovalWhat(ba("")); got != "业务操作" {
		t.Errorf("无 kind = %q", got)
	}
	if got := cosRoleHomeApprovalWhat(cosApproval{Action: "shengbao.purge_objects"}); got != "清理待删除快照" {
		t.Errorf("purge = %q", got)
	}
}

// ---- 任务卡组装（规则+样例匹配 chips）----

func TestCosRoleHomeTaskOf(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	alerts := []cosAlertRule{
		{Rule: "R10", Title: "部分发货未发齐", Samples: []cosAlertSample{
			{ExternalID: "EX-OTHER", OrderNo: "SO-999", Reason: "计划 9 件，已拣 9 件，已发 9 件，尚差 0 件"},
			{ExternalID: "EX-1", OrderNo: "SO-101", Reason: "计划 4 件，已拣 4 件，已发 3 件，尚差 1 件"},
		}},
	}
	in := cosBoardInstance{
		ID: "W-1", RuleID: "R10", Status: "in_progress", CanAdvance: true,
		Order: &cosBoardOrderBrief{OrderNo: "SO-101", Customer: "客户甲", Goods: "面单"},
	}
	task := cosRoleHomeTaskOf(in, alerts, now)
	if task.Rule.Rule != "R10" {
		t.Fatalf("rule = %+v，want R10", task.Rule)
	}
	if len(task.Chips) == 0 || task.Chips[0] != "计划 4 件" {
		t.Fatalf("chips 应来自 SO-101 的样例：%v", task.Chips)
	}
	// 匹配不到样例：不编 chips。
	task2 := cosRoleHomeTaskOf(cosBoardInstance{
		ID: "W-2", RuleID: "R10", Order: &cosBoardOrderBrief{OrderNo: "SO-NOPE"},
	}, alerts, now)
	if len(task2.Chips) != 0 || task2.Rule.Rule != "R10" {
		t.Fatalf("无样例 task = %+v", task2)
	}
	// 无对应规则：Rule 零值。
	task3 := cosRoleHomeTaskOf(cosBoardInstance{ID: "W-3", RuleID: "R4", Order: &cosBoardOrderBrief{OrderNo: "SO-X"}}, alerts, now)
	if task3.Rule.Rule != "" || len(task3.Chips) != 0 {
		t.Fatalf("无规则 task = %+v", task3)
	}
}

// 2026-12-30 审阅：R5 样例的 internal row id(external_id) 不能当源单号展示/复制/发通知。
func TestCosRoleHomeR5SampleUsesSourceOrderNo(t *testing.T) {
	r := cosAlertRule{Samples: []cosAlertSample{{ExternalID: "895", OrderNo: "2188002495153671-01", Status: "SIGNED"}}}
	if got := cosRoleHomeR5FirstOrder(r); got != "2188002495153671-01" {
		t.Fatalf("R5 首单 = %q，want 源单号 2188002495153671-01", got)
	}
	line := cosRoleHomeSampleLine(r.Samples[0])
	for _, want := range []string{"单号 2188002495153671-01", "行号 895", "已签收"} {
		if !strings.Contains(line, want) {
			t.Errorf("R5 样例行缺 %q：%q", want, line)
		}
	}
}

// ---- 流程三栏过滤 ----

func TestCosRoleHomeReadbackClosed(t *testing.T) {
	if cosRoleHomeReadbackClosed(cosBoardInstance{Status: "in_progress"}) {
		t.Error("进行中不是闭环")
	}
	if !cosRoleHomeReadbackClosed(cosBoardInstance{Status: "closed", CloseReasonLabel: "源端回读关单"}) {
		t.Error("源端回读关单应是闭环")
	}
	if !cosRoleHomeReadbackClosed(cosBoardInstance{Status: "closed", CloseReason: "回读条件满足"}) {
		t.Error("关闭原因含回读应是闭环")
	}
	if cosRoleHomeReadbackClosed(cosBoardInstance{Status: "closed", CloseReasonLabel: "人工取消"}) {
		t.Error("非回读关单不算闭环")
	}
	if cosRoleHomeReadbackClosed(cosBoardInstance{Status: "closed"}) {
		t.Error("关闭原因缺失不算闭环（只认源端回读）")
	}
}

func TestCosRoleHomeFlows(t *testing.T) {
	insts := []cosBoardInstance{
		{ID: "W-MINE-1", RuleID: "R4", Status: "in_progress", CanAdvance: true,
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-MINE-2", RuleID: "R2", Status: "in_progress", // 财务规则，运营经理岗位外
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-OTHER", RuleID: "R4", Status: "in_progress", // 别人的
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-FIN", Email: "fin@cos.local"}},
		{ID: "W-NOACCT", RuleID: "R4", Status: "in_progress"}, // 没绑 owner_account 不算我的
		{ID: "W-MINE-3", RuleID: "R4", Status: "closed", CloseReasonLabel: "源端回读关单", // 回读闭单
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-MINE-4", RuleID: "R15", Status: "in_progress", // 我的、不可推进 → Agent 跟进
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-MINE-5", RuleID: "R4", Status: "closed", CloseReasonLabel: "人工取消", // 非回读关单
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-MINE-EMAIL", RuleID: "R7", Status: "in_progress", // 邮箱匹配
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-X", Email: "ops@cos.local"}},
	}
	v := cosRoleHomeFlows(insts, "USR-OPS", "ops@cos.local", "运营经理")
	if v.MineTotal != 6 || v.MineInProgress != 4 {
		t.Fatalf("MineTotal=%d MineInProgress=%d，want 6/4", v.MineTotal, v.MineInProgress)
	}
	if len(v.Action) != 1 || v.Action[0].ID != "W-MINE-1" {
		t.Fatalf("Action = %+v，want [W-MINE-1]", v.Action)
	}
	if len(v.Waiting) != 1 || v.Waiting[0].ID != "W-MINE-4" {
		t.Fatalf("Waiting = %+v，want [W-MINE-4]", v.Waiting)
	}
	if len(v.Closed) != 1 || v.Closed[0].ID != "W-MINE-3" {
		t.Fatalf("Closed = %+v，want [W-MINE-3]（只认源端回读）", v.Closed)
	}
	if v.OtherClosed != 1 {
		t.Fatalf("OtherClosed = %d，want 1（人工取消不计入闭环）", v.OtherClosed)
	}
	// 账号空：全不算我的（不猜文字 owner）。
	v3 := cosRoleHomeFlows(insts, "", "", "运营经理")
	if v3.MineTotal != 0 {
		t.Fatalf("账号空 MineTotal=%d，want 0", v3.MineTotal)
	}
}

func TestCosRoleHomeFlowCardOf(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	in := cosBoardInstance{
		ID: "W-1", RuleID: "R4", WorkflowName: "R4 履约跟进", Status: "in_progress",
		CurrentStepName: "等签收回读", StatusLabel: "进行中",
		UpdatedAt:    "2026-12-29T10:00:00Z",
		OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS", DisplayName: "盛包运营"},
		Order:        &cosBoardOrderBrief{OrderNo: "SO-101", Customer: "客户甲", Goods: "面单", BusinessDate: "2026-12-28"},
	}
	fc := cosRoleHomeFlowCardOf(in, now)
	if fc.Name != "R4 履约跟进" || fc.OrderNo != "SO-101" || fc.Owner != "盛包运营" {
		t.Fatalf("flow card = %+v", fc)
	}
	if fc.WaitText != "2 小时" {
		t.Fatalf("wait text = %q，want 2 小时", fc.WaitText)
	}
	// 订单规则无 Order.OrderNo → 未关联单号（创始人：不用内部 ObjectID）。
	fc2 := cosRoleHomeFlowCardOf(cosBoardInstance{ID: "W-2", RuleID: "R4", ObjectID: "INTERNAL-1"}, now)
	if fc2.OrderNo != "未关联单号" {
		t.Fatalf("订单规则缺 OrderNo 应未关联，got %q", fc2.OrderNo)
	}
	// 非订单对象（R12 应收）：ObjectID 即业务单号可用。
	fc3 := cosRoleHomeFlowCardOf(cosBoardInstance{ID: "W-3", RuleID: "R12", ObjectID: "RCV-88"}, now)
	if fc3.OrderNo != "RCV-88" {
		t.Fatalf("非订单对象 ObjectID = %q，want RCV-88", fc3.OrderNo)
	}
	// 关单卡：关闭原因 + 时间。
	closed := cosBoardInstance{ID: "W-4", Status: "closed", CloseReasonLabel: "源端回读关单", ClosedAt: "2026-12-29T08:00:00Z"}
	fc4 := cosRoleHomeFlowCardOf(closed, now)
	if !strings.Contains(fc4.ClosedText, "源端回读关单") || !strings.Contains(fc4.ClosedText, "关单于") {
		t.Fatalf("closed text = %q", fc4.ClosedText)
	}
}

func TestCosRoleHomeNotHit(t *testing.T) {
	prev := []cosAlertRule{{Rule: "R4", Severity: "error", Count: 3}, {Rule: "R12", Severity: "warn", Count: 2}}
	cur := []cosAlertRule{{Rule: "R12", Severity: "warn", Count: 2}}
	got := cosRoleHomeNotHit(prev, cur)
	if len(got) != 1 || got[0].Rule != "R4" {
		t.Fatalf("notHit = %+v，want [R4]", got)
	}
	if got := cosRoleHomeNotHit(nil, cur); len(got) != 0 {
		t.Fatalf("无基线 notHit = %+v，want 空", got)
	}
}

// ---- 首屏只拉三块 ----

func TestCosRoleHomePullOnlyThreeSources(t *testing.T) {
	var mu sync.Mutex
	called := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		called = append(called, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/approval-settings":
			fmt.Fprint(w, `{"settings":{"approver_roles":["owner","ops"],"approver_user_ids":[],"action_assignments":[]},"actions":[]}`)
		case "/v1/tenants/TEN-X/approvals":
			fmt.Fprint(w, `[]`)
		case "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/alerts":
			fmt.Fprint(w, `{"alerts":[],"counts":{},"generated_at":""}`)
		case "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/workflows":
			fmt.Fprint(w, `{"instances":[],"counts":{},"total":0}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops", roleLabel: "运营经理"}
	d, apprErr, alertsErr, flowsErr := c.cosRoleHomePull()
	if apprErr != nil || alertsErr != nil || flowsErr != nil {
		t.Fatalf("pull errs: %v / %v / %v", apprErr, alertsErr, flowsErr)
	}
	if d == nil || d.Pending == nil || d.Alerts == nil || d.Flows == nil {
		t.Fatalf("三块数据缺失：%+v", d)
	}
	allowed := map[string]bool{
		"/v1/tenants/TEN-X/approval-settings":                      true,
		"/v1/tenants/TEN-X/approvals":                              true,
		"/v1/tenants/TEN-X/app-plugins/shengbao-waylink/alerts":    true,
		"/v1/tenants/TEN-X/app-plugins/shengbao-waylink/workflows": true,
	}
	for _, p := range called {
		if !allowed[p] {
			t.Fatalf("首屏拉到了不该拉的端点 %q（全部调用：%v）", p, called)
		}
	}
	for _, p := range []string{"/v1/tenants/TEN-X/approvals", "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/alerts", "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/workflows"} {
		if !strings.Contains(strings.Join(called, ","), p) {
			t.Fatalf("三块端点没拉全：%v", called)
		}
	}
}

// TestCosRoleHomePullIsConcurrent 首屏 4 个取数必须并发：原顺序链 settings→pending→
// alerts→workflows 在 prod 要 7~13s（等连接+串行）。每个端点人工延迟 200ms：
// 串行 ≥800ms，并发 ≈200~300ms。
func TestCosRoleHomePullIsConcurrent(t *testing.T) {
	var cur, peak int32
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&cur, 1)
		mu.Lock()
		if n > peak {
			peak = n
		}
		mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		atomic.AddInt32(&cur, -1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/approval-settings":
			fmt.Fprint(w, `{"settings":{"approver_roles":["owner","ops"]},"actions":[]}`)
		case "/v1/tenants/TEN-X/approvals":
			fmt.Fprint(w, `[]`)
		case "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/alerts":
			fmt.Fprint(w, `{"alerts":[{"rule":"R8","title":"父子单状态核对","count":2}],"counts":{}}`)
		case "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/workflows":
			fmt.Fprint(w, `{"instances":[{"id":"W-1","rule_id":"R8","status":"in_progress"}],"counts":{},"total":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops", roleLabel: "运营经理"}
	t0 := time.Now()
	d, apprErr, alertsErr, flowsErr := c.cosRoleHomePull()
	elapsed := time.Since(t0)
	if apprErr != nil || alertsErr != nil || flowsErr != nil {
		t.Fatalf("pull errs: %v / %v / %v", apprErr, alertsErr, flowsErr)
	}
	if d == nil || len(d.Alerts) != 1 || d.Flows == nil || len(d.Flows.Instances) != 1 {
		t.Fatalf("数据缺失：%+v", d)
	}
	if elapsed >= 700*time.Millisecond {
		t.Fatalf("cosRoleHomePull 用了 %v（4×200ms 串行会 ≥800ms），应并发", elapsed)
	}
	if atomic.LoadInt32(&peak) < 3 {
		t.Fatalf("峰值并发 = %d，应 ≥3（四块同时发）", peak)
	}
}

// TestCosRoleHomeNoHeavySources 源码守卫：本页不碰逐单变化/7 日计划/全量流程板/brief 等重接口。
func TestCosRoleHomeNoHeavySources(t *testing.T) {
	b, err := os.ReadFile("cos_role_home.go")
	if err != nil {
		t.Fatalf("read cos_role_home.go: %v", err)
	}
	src := string(b)
	for _, bad := range []string{"cosMyWorkEnsure", "orderSnapshotDiff", "orderDeliveryPlan",
		"cosBoardPage", "cosBoardSyncEnsure", ".brief()", "cosMyWorkContent"} {
		if strings.Contains(src, bad) {
			t.Fatalf("cos_role_home.go 首屏不得调用重接口 %q", bad)
		}
	}
	for _, want := range []string{"a.cosRoleHomeEnsure(s)", "a.cosEnterSection(s, cosSecApprovals)",
		"a.cosEnterSection(s, cosSecAlerts)", "a.cosEnterSection(s, cosSecBoard)",
		"cosWbApprovalVisible", "cosWorkRuleForRole", "cosBoardMineMatch",
		"cosBoardAdvance", "cosBoardPostMessage"} {
		if !strings.Contains(src, want) {
			t.Fatalf("cos_role_home.go 缺 %q（过滤/跳转/写口必须走既有 helper）", want)
		}
	}
}

// ---- 盛包专属数据源 404 静默降级（创始人 2026-12-30：给无人车没关系的错误不要显示）----

func TestCosRoleHomeQuietErr(t *testing.T) {
	// 盛包插件专属 404（实际文案）→ 静默降级。
	for _, raw := range []string{
		"当前租户没有「流程看板」数据源（盛包插件专属）",
		"当前租户没有「报警与通知」数据源（盛包插件专属）",
	} {
		if !cosRoleHomeQuietErr(cosErrf(404, "%s", raw)) {
			t.Errorf("quietErr(404 %q) = false，want true", raw)
		}
	}
	if !cosRoleHomeQuietErrText("当前租户没有委托数据源") {
		t.Errorf("quietErrText(当前租户没有委托数据源) = false，want true")
	}
	// 真实故障不吞：5xx / 403 权限 / 网络错 / 无「当前租户没有」语义的其他 404。
	for _, err := range []error{
		cosErrf(500, "拉取失败（HTTP 500）"),
		cosErrf(503, "我的任务拉取失败（HTTP 503）"),
		cosErrf(403, "没有权限执行此操作"),
		cosErrf(404, "拉取失败（HTTP 404）：审批不存在"),
		errors.New("dial tcp 127.0.0.1:8011: connect: connection refused"),
		errors.New("context deadline exceeded"),
		nil,
	} {
		if cosRoleHomeQuietErr(err) {
			t.Errorf("quietErr(%v) = true，want false（真实故障不吞）", err)
		}
	}
	for _, raw := range []string{"委托拉取失败（HTTP 500）", "拉取失败（HTTP 403）：TENANT_FORBIDDEN", "dial tcp: no such host", ""} {
		if cosRoleHomeQuietErrText(raw) {
			t.Errorf("quietErrText(%q) = true，want false（真实故障不吞）", raw)
		}
	}
}

// TestCosRoleHomePullQuietTenantUnavailable 无人车租户真值：approvals 正常 200、两个盛包
// 专属 app-plugins 端点 404 —— 拉取不得报错，Alerts 与 Flows 按空数据返回（三栏中性空态）。
func TestCosRoleHomePullQuietTenantUnavailable(t *testing.T) {
	var mu sync.Mutex
	codes := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		codes[r.URL.Path] = http.StatusOK
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/approval-settings":
			fmt.Fprint(w, `{"settings":{"approver_roles":["owner","ops"]},"actions":[]}`)
		case "/v1/tenants/TEN-X/approvals":
			fmt.Fprint(w, `[]`)
		default: // app-plugins/shengbao-waylink/* → 404（PLUGIN_NOT_FOUND）
			mu.Lock()
			codes[r.URL.Path] = http.StatusNotFound
			mu.Unlock()
			http.Error(w, `{"code":"PLUGIN_NOT_FOUND"}`, http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "owner", roleLabel: ""}
	d, apprErr, alertsErr, flowsErr := c.cosRoleHomePull()
	if apprErr != nil || alertsErr != nil || flowsErr != nil {
		t.Fatalf("静默降级后 errs = %v / %v / %v，want 全 nil", apprErr, alertsErr, flowsErr)
	}
	if d == nil || d.Pending == nil || d.Alerts == nil || len(d.Alerts) != 0 {
		t.Fatalf("Alerts 应按空列表返回：%+v", d)
	}
	if d.Flows == nil || len(d.Flows.Instances) != 0 {
		t.Fatalf("Flows 应按空看板返回：%+v", d)
	}
	for _, p := range []string{
		"/v1/tenants/TEN-X/app-plugins/shengbao-waylink/alerts",
		"/v1/tenants/TEN-X/app-plugins/shengbao-waylink/workflows",
	} {
		if codes[p] != http.StatusNotFound {
			t.Fatalf("端点 %q 应返回 404，got %d", p, codes[p])
		}
	}
}

// TestCosRoleHomePullApprovalsRealErrorOthersQuiet 审批真实失败 + 两盛包源 404：审批错误
// 保留（栏内中文+重试），Alerts/Flows 仍非 nil 空数据 → 不会误触整页错误。
func TestCosRoleHomePullApprovalsRealErrorOthersQuiet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/approval-settings":
			fmt.Fprint(w, `{"settings":{"approver_roles":["owner","ops"]},"actions":[]}`)
		case "/v1/tenants/TEN-X/approvals":
			http.Error(w, `boom`, http.StatusInternalServerError)
		default:
			http.Error(w, `{"code":"PLUGIN_NOT_FOUND"}`, http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "owner"}
	d, apprErr, alertsErr, flowsErr := c.cosRoleHomePull()
	if apprErr == nil {
		t.Fatalf("审批 500 应报错，got nil")
	}
	if alertsErr != nil || flowsErr != nil {
		t.Fatalf("两盛包源 404 应静默：alertsErr=%v flowsErr=%v", alertsErr, flowsErr)
	}
	if d.Pending != nil || d.Alerts == nil || d.Flows == nil {
		t.Fatalf("quiet 后数据形态：%+v（Pending nil 但 Alerts/Flows 非 nil，不触发整页错误）", d)
	}
}

// TestCosRoleHomePullRealErrorsNotQuiet 真实 5xx：错误照旧返回，不能吞。
func TestCosRoleHomePullRealErrorsNotQuiet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/approval-settings":
			fmt.Fprint(w, `{"settings":{"approver_roles":["owner","ops"]},"actions":[]}`)
		case "/v1/tenants/TEN-X/approvals":
			fmt.Fprint(w, `[]`)
		default:
			http.Error(w, `boom`, http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "owner"}
	d, apprErr, alertsErr, flowsErr := c.cosRoleHomePull()
	if apprErr != nil {
		t.Fatalf("审批 200 不应报错：%v", apprErr)
	}
	if alertsErr == nil || flowsErr == nil {
		t.Fatalf("502 真实故障不应吞：alertsErr=%v flowsErr=%v", alertsErr, flowsErr)
	}
	if d.Alerts != nil || d.Flows != nil {
		t.Fatalf("真实故障不应伪造空数据：%+v", d)
	}
}

// cosRoleHomeTestDelegSt 注入委托小节全局状态（还原函数交给调用方）。
// 2026-12-30 workbench 快照把委托并入 cosWorkbenchState；委托 404/5xx 走 wb.err。
func cosRoleHomeTestDelegSt(tenant string, data *cosDelegationsResp, errText string) func() {
	old := cosWorkbenchSt
	wb := &cosWorkbenchState{tenant: tenant, err: errText}
	if data != nil {
		wb.data = &cosWorkbenchSnapshot{Delegations: data.Items}
	}
	cosWorkbenchSt = wb
	return func() { cosWorkbenchSt = old }
}

// TestCosRoleHomeRenderQuietDegradedColumns 静默降级后的渲染：三栏中性空态、无红字/重试/
// 无「盛包插件专属」「当前租户没有」字样（含委托 404 静默）。
func TestCosRoleHomeRenderQuietDegradedColumns(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{},
		Alerts:  []cosAlertRule{},
		Flows:   &cosBoardResp{},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	restore := cosRoleHomeTestDelegSt("TEN-X", nil, "当前租户没有委托数据源")
	t.Cleanup(restore)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{
		"待你处理·拍板（0）", "Agent 跟进中（0）", "已回读闭单（0）",
		"现在没有需要你处理的事 ✓",
		"没有 Agent 跟进中的订单任务 ✓",
		"没有已回读闭单的订单任务 ✓",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("静默降级空态缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	for _, bad := range []string{"重试", "盛包插件专属", "当前租户没有", "委托："} {
		if strings.Contains(texts, bad) {
			t.Errorf("静默降级不应出现 %q\n--- texts ---\n%s", bad, texts)
		}
	}
}

// TestCosRoleHomeRenderRealErrorsKeepRetryAndApprovals 真实 5xx（流程/报警/委托）仍显示
// 中文错误+重试；审批卡照常显示，不误吞、不弄空。
func TestCosRoleHomeRenderRealErrorsKeepRetryAndApprovals(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{{
			ID: "APV-1", Action: "shengbao.business_action", Status: "pending",
			RequestedAt: "2026-12-29T06:00:00Z",
		}},
		Alerts: []cosAlertRule{},
		Flows:  nil,
	}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	st.flowsErr = "我的任务拉取失败（HTTP 500）"
	st.alertsErr = "拉取失败（HTTP 500）"
	restore := cosRoleHomeTestDelegSt("TEN-X", nil, "委托拉取失败（HTTP 500）")
	t.Cleanup(restore)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{"重试", "服务暂时不可用", "委托：委托拉取失败（HTTP 500）", "批准", "驳回", "去处理"} {
		if !strings.Contains(texts, want) {
			t.Errorf("真实故障态缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	for _, bad := range []string{"没有 Agent 跟进中的订单任务 ✓", "没有已回读闭单的订单任务 ✓"} {
		if strings.Contains(texts, bad) {
			t.Errorf("真实故障列不应显示空态 %q\n--- texts ---\n%s", bad, texts)
		}
	}
}

// TestCosRoleHomeRenderApprovalErrorOthersQuiet 审批真实错误 + 光看板/报警静默：① 栏
// 中文错误+重试，②③ 栏中性空态——不因隐藏盛包源错误而弄空/报错整页。
func TestCosRoleHomeRenderApprovalErrorOthersQuiet(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{Pending: nil, Alerts: []cosAlertRule{}, Flows: &cosBoardResp{}}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	st.apprErr = "拉取失败（HTTP 500）"
	restore := cosRoleHomeTestDelegSt("TEN-X", nil, "")
	t.Cleanup(restore)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{
		"重试", "服务暂时不可用",
		"没有 Agent 跟进中的订单任务 ✓", "没有已回读闭单的订单任务 ✓",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("审批错+其余静默态缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "审批、异常与流程数据都拉取失败") {
		t.Errorf("不应触发整页错误（其余源已静默降级）\n--- texts ---\n%s", texts)
	}
}

// ---- 渲染 ----

func cosRoleHomeTestState(tenant, uid, role string, data *cosRoleHomeData) *cosRoleHomeState {
	return &cosRoleHomeState{
		sig:     tenant + "|" + uid + "|" + role,
		data:    data,
		advBusy: map[string]bool{},
		advErr:  map[string]string{},
	}
}

func cosRoleHomeRenderTexts(t *testing.T, panel *cosPanel, st *cosRoleHomeState) string {
	t.Helper()
	old := cosRoleHomeSt
	cosRoleHomeSt = st
	t.Cleanup(func() { cosRoleHomeSt = old })
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosMyWorkHomeContent(c, panel, themeLightForTest())
		})
	}, 1520, 2420)
	tt.Frame()
	return strings.Join(tt.Texts(), "\n")
}

func TestCosRoleHomeRenderOpsTaskBoard(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{{
			ID: "APV-1", Action: "shengbao.business_action", Status: "pending",
			RequestedAt: "2026-12-29T06:00:00Z",
			Payload: map[string]any{"order_no": "SO-9001", "params": map[string]any{"kind": "receivable_adjust"},
				"summary": map[string]any{"total_cents": float64(64793)}},
		}},
		Alerts: []cosAlertRule{
			{Rule: "R10", Severity: "warn", Title: "部分发货未发齐", Count: 5, Owner: "运营履约",
				Samples: []cosAlertSample{
					{ExternalID: "EX-1", OrderNo: "SO-101", Customer: "客户甲", Goods: "面单", Status: "SHIPPED",
						Reason: "计划 4 件，已拣 4 件，已发 3 件（2 个发货批次），尚差 1 件", BusinessDay: "2026-12-28"},
				}},
			{Rule: "R5", Severity: "info", Title: "订单缺客户名", Count: 2, Owner: "运营",
				Samples: []cosAlertSample{
					{ExternalID: "EX-9", Customer: "", Goods: "箱子", Status: "PENDING", BusinessDay: "2026-12-28"},
				}},
			{Rule: "R12", Severity: "error", Title: "应收到期未回款", Count: 23, Owner: "财务",
				Samples: []cosAlertSample{{ExternalID: "RCV-1", Customer: "客户丙", Status: "未收 ¥888.00（到期 2026-12-01）"}}},
		},
		Flows: &cosBoardResp{
			Instances: []cosBoardInstance{
				{ID: "W-1", RuleID: "R10", WorkflowName: "R10 部分发货跟进", Status: "in_progress",
					CanAdvance:      true,
					AdvanceLabel:    "确认剩余发出时间",
					CurrentStepName: "待确认剩余发货",
					StatusLabel:     "进行中",
					UpdatedAt:       "2026-12-29T08:00:00Z",
					OwnerAccount:    &cosBoardOwnerAcct{ID: "USR-OPS", DisplayName: "盛包运营", Email: "ops@cos.local"},
					Order:           &cosBoardOrderBrief{OrderNo: "SO-101", Customer: "客户甲", Goods: "面单", BusinessDate: "2026-12-28"}},
				{ID: "W-2", RuleID: "R15", WorkflowName: "R15 对账差异跟进", Status: "in_progress",
					CurrentStepName: "等源端回读", StatusLabel: "进行中",
					UpdatedAt:    "2026-12-28T08:00:00Z",
					OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS", DisplayName: "盛包运营"},
					Order:        &cosBoardOrderBrief{OrderNo: "SO-102", Customer: "客户丁", Goods: "箱子", BusinessDate: "2026-12-27"}},
				{ID: "W-3", RuleID: "R4", WorkflowName: "R4 履约跟进", Status: "closed",
					CloseReasonLabel: "源端回读关单", ClosedAt: "2026-12-29T07:00:00Z",
					OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS", DisplayName: "盛包运营"},
					Order:        &cosBoardOrderBrief{OrderNo: "SO-103", Customer: "客户戊", Goods: "面单", BusinessDate: "2026-12-26"}},
			},
			Total: 3,
		},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{
		"我的工作 · 运营经理",
		"待你处理·拍板（3）", "Agent 跟进中（1）", "已回读闭单（1）",
		// 审批卡（拍板）：要批什么 + chips + 真实按钮。
		"批准", "驳回", "去处理",
		"单号 SO-9001", "金额 ¥647.93", "要批：补应收/改账",
		// R5 数据质量卡：先记平台口径 + 通知数据运维。
		"R5 订单缺客户名", "下一步：在流程看板登记核对后的客户名（先记平台），通知盛包数据运维在源端补名，等回读",
		"已核对并通知 IT", "单号 EX-9",
		// 可推进任务卡：源单号 + 问题名 + chips + 确认并推进 + 复制单号 + 看详情。
		"单号 SO-101", "R10 部分发货跟进", "计划 4 件", "尚差 1 件", "确认并推进", "复制单号", "看详情",
		// Agent 跟进中：等源端回读，无推进按钮，可催办。
		"单号 SO-102", "R15 对账差异跟进", "Agent 跟进中：当前步骤等源端/别人回读，本页无人工推进步",
		// 已回读闭单：关闭原因 + 时间。
		"单号 SO-103", "R4 履约跟进", "源端回读关单",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("ops 任务台渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 财务规则 R12 被岗位过滤拦下（不冒充本岗异常）；Agent 报告/规则长解释不铺首屏。
	if strings.Contains(texts, "R12 应收到期未回款") {
		t.Errorf("运营经理不应看到财务规则 R12：\n%s", texts)
	}
}

func TestCosRoleHomeRenderEmptyColumns(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{Pending: []cosApproval{}, Alerts: []cosAlertRule{}, Flows: nil}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{
		"待你处理·拍板（0）", "Agent 跟进中（0）", "已回读闭单（0）",
		"现在没有需要你处理的事 ✓ 可以点上方「问 COS」或「看今日总览」，也可以去订单里逛逛。",
		"没有 Agent 跟进中的订单任务 ✓",
		"没有已回读闭单的订单任务 ✓",
		// 2026-12-30 UI 友好化：一句「今天要做什么？」+ 三个快捷入口（参考创始人截图）
		"今天要做什么？", "有 0 件需要你处理、0 件正在跟进、0 件已结束", "问 COS", "看今日总览", "去订单",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("空态缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}

func TestCosRoleHomeRenderViewerNoWriteButtons(t *testing.T) {
	c := cosRoleHomeTestClient("viewer", "销售经理", "USR-VIEW")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{{
			ID: "APV-1", Action: "shengbao.purge_objects", Status: "pending",
			RequestedAt: "2026-12-29T06:00:00Z",
		}},
		Alerts: []cosAlertRule{{Rule: "R5", Severity: "info", Title: "订单缺客户名", Count: 2, Owner: "运营",
			Samples: []cosAlertSample{{ExternalID: "EX-1"}}}},
		Flows: &cosBoardResp{Instances: []cosBoardInstance{{
			ID: "W-1", RuleID: "R5", Status: "in_progress", CanAdvance: true,
			AdvanceLabel: "补客户名", OwnerAccount: &cosBoardOwnerAcct{ID: "USR-VIEW"},
		}}, Total: 1},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-VIEW", "viewer", data)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, bad := range []string{"批准", "驳回", "确认并推进", "已核对并通知 IT"} {
		if strings.Contains(texts, bad) {
			t.Errorf("viewer 不应出现写按钮 %q\n--- texts ---\n%s", bad, texts)
		}
	}
	for _, want := range []string{"你的角色只读，当前没有需要你处理的审批单", "看详情"} {
		if !strings.Contains(texts, want) {
			t.Errorf("viewer 渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}

func TestCosRoleHomeRenderPageError(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", nil)
	st.err = "审批、异常与流程数据都拉取失败，请重试"
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	if !strings.Contains(texts, "重试") || !strings.Contains(texts, "拉取失败") {
		t.Fatalf("整页错误态缺重试/文案：\n%s", texts)
	}
	if strings.Contains(texts, "需要你处理/拍板（") {
		t.Fatalf("整页错误态不应渲染三栏：\n%s", texts)
	}
}

// TestCosRoleHomeClosedColumnBackground 闭环栏背景计数：已不命中规则 + 非回读关单。
func TestCosRoleHomeClosedColumnBackground(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{},
		Alerts:  []cosAlertRule{{Rule: "R12", Severity: "error", Title: "应收到期未回款", Count: 23, Owner: "财务"}},
		Flows: &cosBoardResp{Instances: []cosBoardInstance{{
			ID: "W-X", RuleID: "R4", Status: "closed", CloseReasonLabel: "人工取消",
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"},
		}}, Total: 1},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	st.prevAlerts = []cosAlertRule{{Rule: "R4", Severity: "warn", Title: "发货后长期未签收", Count: 3, Owner: "运营+司机"}}
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{"1 类规则本轮已不命中", "1 条关单非源端回读（不计入闭环）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("闭环栏背景计数缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}

// ---- 智能体团队（详情三 tab）与任务详情 ----

func TestCosRoleHomeSessionOf(t *testing.T) {
	in := cosBoardInstance{
		ID: "W-1", RuleID: "R10", Status: "in_progress", CanAdvance: true,
		CreatedAt: "2026-12-30T09:00:00Z", UpdatedAt: "2026-12-30T10:00:00Z",
		History: []cosBoardHistoryItem{
			{At: "2026-12-30T09:30:00Z", Actor: "履约值班 Agent", Action: "催办", Note: "已通知盛包仓管"},
		},
	}
	rule := cosAlertRule{Rule: "R10", Title: "部分发货未发齐", Count: 5, Owner: "运营履约"}
	got := cosRoleHomeSessionOf(in, rule)
	if len(got) != 2 {
		t.Fatalf("session entries = %+v，want 2（巡检命中 + 催办记录）", got)
	}
	if !strings.Contains(got[0].Text, "巡检命中 R10 部分发货未发齐（5 条）") || got[0].Tone != "agent" {
		t.Errorf("entry0 = %+v", got[0])
	}
	if !strings.Contains(got[1].Text, "催办") || !strings.Contains(got[1].Text, "盛包仓管") {
		t.Errorf("entry1 = %+v", got[1])
	}
	// 闭环卡：追加「源端回读满足，自动闭单」。
	closed := cosBoardInstance{ID: "W-2", RuleID: "R4", Status: "closed",
		CloseReasonLabel: "源端回读关单", ClosedAt: "2026-12-30T11:00:00Z"}
	got = cosRoleHomeSessionOf(closed, cosAlertRule{})
	if len(got) != 1 || got[0].Tone != "done" || !strings.Contains(got[0].Text, "自动闭单") {
		t.Fatalf("closed session = %+v", got)
	}
}

func TestCosRoleHomeHandbookOf(t *testing.T) {
	in := cosBoardInstance{
		CurrentStep: "s2", Status: "in_progress", CanAdvance: true,
		Steps: []cosBoardStep{
			{Key: "s1", Name: "巡检命中", Owner: "履约值班 Agent"},
			{Key: "s2", Name: "确认拆批", Owner: "运营履约"},
			{Key: "s3", Name: "等源端回读", Owner: "系统"},
		},
	}
	got := cosRoleHomeHandbookOf(in, "运营经理")
	if len(got) != 3 || got[0].State != "done" || got[1].State != "current" || got[2].State != "todo" {
		t.Fatalf("handbook = %+v", got)
	}
	if got[1].By != "运营经理（你）" {
		t.Errorf("current by = %q", got[1].By)
	}
	// 不可推进的进行中：当前步=待回读，不标「轮到你」。
	got = cosRoleHomeHandbookOf(cosBoardInstance{CurrentStep: "s2", Status: "in_progress", CanAdvance: false,
		Steps: []cosBoardStep{{Key: "s1", Name: "a", Owner: "x"}, {Key: "s2", Name: "b", Owner: "y"}}}, "")
	if got[1].State != "todo" {
		t.Errorf("不可推进 current = %+v，want todo（待回读）", got[1])
	}
	// 无步骤 → 空（如实）。
	if got := cosRoleHomeHandbookOf(cosBoardInstance{}, ""); len(got) != 0 {
		t.Fatalf("无步骤 handbook = %+v，want 空", got)
	}
}

func TestCosRoleHomeTeamOf(t *testing.T) {
	in := cosBoardInstance{RuleID: "R10", Status: "in_progress", CanAdvance: true}
	got := cosRoleHomeTeamOf(in, cosAlertRule{Rule: "R10"}, "运营经理")
	if len(got) != 4 {
		t.Fatalf("team = %+v，want 4 员（Agent/你/仓管/系统）", got)
	}
	if got[0].State != "运行中" || got[1].State != "待你确认" {
		t.Errorf("agent/you states = %+v", got)
	}
	if got[2].Name != "盛包仓管" || got[2].State != "待通知" {
		t.Errorf("仓管 = %+v，want 待通知", got[2])
	}
	if got[3].State != "待回读" {
		t.Errorf("系统 = %+v，want 待回读", got[3])
	}
	// 闭环后全员已完成。
	closed := cosBoardInstance{RuleID: "R10", Status: "closed", CloseReasonLabel: "源端回读关单"}
	got = cosRoleHomeTeamOf(closed, cosAlertRule{Rule: "R10"}, "")
	for _, m := range got {
		if m.State != "已完成" {
			t.Errorf("closed member %s = %q，want 已完成", m.Name, m.State)
		}
	}
}

func TestCosRoleHomeEvidenceOf(t *testing.T) {
	in := cosBoardInstance{History: []cosBoardHistoryItem{
		{At: "2026-12-30T09:30:00Z", Actor: "履约值班 Agent", Action: "催办", Note: "请今日发出"},
	}}
	rule := cosAlertRule{Rule: "R10", Title: "部分发货未发齐", Owner: "运营履约", Summary: "已发小于计划"}
	got := cosRoleHomeEvidenceOf(in, rule)
	for _, want := range []string{"原因：已发小于计划", "规则口径：R10 部分发货未发齐 · 负责人 运营履约 · 只认源端回读关单", "催办记录"} {
		if !strings.Contains(got, want) {
			t.Errorf("evidence 缺 %q：%s", want, got)
		}
	}
	if got := cosRoleHomeEvidenceOf(cosBoardInstance{}, cosAlertRule{}); got != "" {
		t.Errorf("空证据 = %q，want 空", got)
	}
}

func TestCosRoleHomeR5Helpers(t *testing.T) {
	r := cosAlertRule{Rule: "R5", Samples: []cosAlertSample{{ExternalID: "EX-9"}}}
	if got := cosRoleHomeR5FirstOrder(r); got != "EX-9" {
		t.Errorf("r5 first order = %q", got)
	}
	if got := cosRoleHomeR5FirstOrder(cosAlertRule{Rule: "R5"}); got != "未关联单号" {
		t.Errorf("r5 无样例 = %q", got)
	}
	mr := cosRoleHomeR5MentionRule(r)
	if mr.Owner != "盛包数据运维" || !strings.Contains(mr.Title, "源端 WayLink") {
		t.Errorf("r5 mention rule = %+v", mr)
	}
}

// TestCosRoleHomeDetailRender 点卡进详情：任务详情 + 智能体团队 会话/开始/团队。
func TestCosRoleHomeDetailRender(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{},
		Alerts: []cosAlertRule{{Rule: "R10", Severity: "warn", Title: "部分发货未发齐", Count: 1, Owner: "运营履约",
			Samples: []cosAlertSample{{ExternalID: "EX-1", OrderNo: "SO-101", Status: "SHIPPED",
				Reason: "计划 4 件，已拣 4 件，已发 3 件，尚差 1 件"}}}},
		Flows: &cosBoardResp{Instances: []cosBoardInstance{{
			ID: "W-1", RuleID: "R10", WorkflowName: "R10 部分发货跟进", Status: "in_progress",
			CanAdvance: true, AdvanceLabel: "确认剩余发出时间",
			CurrentStep: "s2", CurrentStepName: "待确认剩余发货",
			CreatedAt: "2026-12-30T08:00:00Z", UpdatedAt: "2026-12-30T09:00:00Z",
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS", DisplayName: "盛包运营"},
			Order:        &cosBoardOrderBrief{OrderNo: "SO-101", Customer: "客户甲", Goods: "面单"},
			Steps: []cosBoardStep{
				{Key: "s1", Name: "巡检命中", Owner: "履约值班 Agent"},
				{Key: "s2", Name: "确认拆批", Owner: "运营履约"},
				{Key: "s3", Name: "等源端回读", Owner: "系统"},
			},
			History: []cosBoardHistoryItem{{At: "2026-12-30T08:30:00Z", Actor: "履约值班 Agent", Action: "催办", Note: "已拟草稿"}},
		}}, Total: 1},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	st.selected = "flow:W-1"
	st.teamTab = "session"
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{
		"任务详情", "← 返回三栏", "单号 SO-101",
		"下一步：你确认并推进（确认剩余发出时间）",
		"确认并推进", "去流程看板",
		"原因、规则口径与催办记录",
		"智能体团队", "会话", "开始", "团队",
		"巡检命中 R10 部分发货未发齐", "催办",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("详情渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 2026-12-30 创始人：看详情直接进详情，不再同时显示被挤窄的三栏。
	for _, bad := range []string{"待你处理·拍板（", "Agent 跟进中（", "已回读闭单（"} {
		if strings.Contains(texts, bad) {
			t.Errorf("详情渲染不应再显示三栏 %q\n--- texts ---\n%s", bad, texts)
		}
	}
}

// TestCosRoleHomeStartSessionRecord 「开始团队会话」落到会话并留下记录（本地记忆，不放假按钮）。
func TestCosRoleHomeStartSessionRecord(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{Pending: []cosApproval{}, Alerts: []cosAlertRule{},
		Flows: &cosBoardResp{Instances: []cosBoardInstance{{
			ID: "W-1", RuleID: "R10", WorkflowName: "R10 跟进", Status: "in_progress", CanAdvance: true,
			CurrentStep: "s2", OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"},
			Order: &cosBoardOrderBrief{OrderNo: "SO-101"},
			Steps: []cosBoardStep{{Key: "s1", Name: "a", Owner: "x"}, {Key: "s2", Name: "b", Owner: "y"}},
		}}, Total: 1},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	st.selected = "flow:W-1"
	st.teamTab = "start"
	old := cosRoleHomeSt
	cosRoleHomeSt = st
	panel := cosRoleHomeTestPanel(c)
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosMyWorkHomeContent(c, panel, themeLightForTest())
		})
	}, 1520, 2420)
	tt.Frame()
	if err := tt.Click("开始团队会话"); err != nil {
		t.Fatalf("click 开始团队会话: %v", err)
	}
	tt.Frame()
	if st.teamTab != "session" {
		t.Errorf("teamTab = %q，want session", st.teamTab)
	}
	if got := st.sessionLog["flow:W-1"]; len(got) != 1 || !strings.Contains(got[0].Text, "开始团队会话") {
		t.Errorf("sessionLog = %+v，want 开始团队会话记录", st.sessionLog["flow:W-1"])
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "点了「开始团队会话」。仅在本页记录") {
		t.Errorf("会话时间线缺开始记录：\n%s", texts)
	}
	cosRoleHomeSt = old
}
