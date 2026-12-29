package app

// 岗位首页「我的工作」（cos_role_home.go）测试：
// 审批分工过滤 / 本岗异常过滤 / 流程账号+岗位过滤 / 首屏只拉三块（httptest 计数 +
// 源码守卫）/ 渲染三块与空态、错误态、只读角色无写按钮。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// ---- 审批过滤（口径同工作台 cosWbApprovalVisible）----

func cosRoleHomeTestClient(role, roleLabel, uid string) *cosClient {
	return &cosClient{tenant: "TEN-X", role: role, roleLabel: roleLabel, userID: uid, email: uid + "@cos.local"}
}

func cosRoleHomeTestPanel(c *cosClient) *cosPanel {
	return &cosPanel{client: c, prefix: "rht-"}
}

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
	// APV-FRESH 不在固定动作目录（kind 缺）→ 不预拦保留；APV-ASSIGNED 被分工行点名他人 → 滤掉。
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

// ---- 异常过滤 ----

func TestCosRoleHomeAlertsFor(t *testing.T) {
	alerts := []cosAlertRule{
		{Rule: "R2", Severity: "warn", Count: 1, Owner: "财务"},
		{Rule: "R7", Severity: "info", Count: 9, Owner: "供应经理"},
		{Rule: "R4", Severity: "error", Count: 3, Owner: "运营履约"},
		{Rule: "R12", Severity: "warn", Count: 20, Owner: "财务"},
		{Rule: "R5", Severity: "info", Count: 2, Owner: "运营"},
	}
	// 财务经理：只剩 R2/R12/R15，warn 内按 count 降序。
	got := cosRoleHomeAlertsFor(alerts, "财务经理")
	if len(got) != 2 || got[0].Rule != "R12" || got[1].Rule != "R2" {
		t.Fatalf("财务经理 = %+v，want [R12 R2]（warn 内 count 降序）", got)
	}
	// 供应经理：只剩 R7。
	got = cosRoleHomeAlertsFor(alerts, "供应经理")
	if len(got) != 1 || got[0].Rule != "R7" {
		t.Fatalf("供应经理 = %+v，want [R7]", got)
	}
	// 未知 label：全留，error→warn→info。
	got = cosRoleHomeAlertsFor(alerts, "未知岗位")
	if len(got) != 5 || got[0].Rule != "R4" || got[1].Rule != "R12" || got[2].Rule != "R2" {
		t.Fatalf("未知 label 全留 + 严重度排序 = %+v", got)
	}
	// 空 label：全留。
	got = cosRoleHomeAlertsFor(alerts, "")
	if len(got) != 5 {
		t.Fatalf("空 label 全留 = %+v", got)
	}
	// 销售经理：R5/R14。
	got = cosRoleHomeAlertsFor(alerts, "销售经理")
	if len(got) != 1 || got[0].Rule != "R5" {
		t.Fatalf("销售经理 = %+v，want [R5]", got)
	}
}

func TestCosRoleHomeRuleHint(t *testing.T) {
	if got := cosRoleHomeRuleHint("财务经理"); got != "按岗位职责过滤：财务经理 → R2/R12/R15" {
		t.Errorf("财务经理 hint = %q", got)
	}
	if got := cosRoleHomeRuleHint(""); got != "岗位未配置规则映射，显示全部异常" {
		t.Errorf("空 label hint = %q", got)
	}
	if got := cosRoleHomeRuleHint("未知岗位"); got != "岗位未配置规则映射，显示全部异常" {
		t.Errorf("未知 label hint = %q", got)
	}
}

// ---- 流程过滤 ----

func TestCosRoleHomeFlows(t *testing.T) {
	insts := []cosBoardInstance{
		{ID: "W-MINE-1", RuleID: "R4", WorkflowName: "R4 履约跟进", Status: "in_progress",
			CanAdvance: true, OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-MINE-2", RuleID: "R2", Status: "in_progress", // 财务规则，运营经理岗位外
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-OTHER", RuleID: "R4", Status: "in_progress", // 别人的（email 匹配不到）
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-FIN", Email: "fin@cos.local"}},
		{ID: "W-NOACCT", RuleID: "R4", Status: "in_progress"}, // 没绑 owner_account 不算我的
		{ID: "W-MINE-3", RuleID: "R4", Status: "closed", // 我的但已关单，不进待推进
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-MINE-4", RuleID: "R15", Status: "in_progress", // 我的、运营职责内
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS"}},
		{ID: "W-MINE-EMAIL", RuleID: "R7", Status: "in_progress", // 邮箱匹配
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-X", Email: "ops@cos.local"}},
	}
	v := cosRoleHomeFlows(insts, "USR-OPS", "ops@cos.local", "运营经理")
	// 我的 = 5（MINE-1/2/3/4/EMAIL）；R2 出运营职责；closed 不进 Rows；EMAIL 的 R7 出职责。
	// Rows = MINE-1、MINE-4；可推进的 MINE-1 排前。
	if v.MineTotal != 5 || v.MineInProgress != 4 {
		t.Fatalf("MineTotal=%d MineInProgress=%d，want 5/4", v.MineTotal, v.MineInProgress)
	}
	if len(v.Rows) != 2 || v.Rows[0].ID != "W-MINE-1" || v.Rows[1].ID != "W-MINE-4" {
		t.Fatalf("Rows = %+v，want [W-MINE-1 W-MINE-4]（可推进排前，closed/R2/R7 不进）", v.Rows)
	}
	// 空 label：只按账号过滤（R2/R7 都留）；email 没传时 W-MINE-EMAIL（只有邮箱匹配）不算我的。
	v2 := cosRoleHomeFlows(insts, "USR-OPS", "", "")
	if v2.MineTotal != 4 || len(v2.Rows) != 3 {
		t.Fatalf("空 label Rows = %+v，want 3 条（MINE-1/2/4，EMAIL 需 email 才匹配）", v2.Rows)
	}
	// 账号空：全不算我的（不猜文字 owner）。
	v3 := cosRoleHomeFlows(insts, "", "", "运营经理")
	if v3.MineTotal != 0 || len(v3.Rows) != 0 {
		t.Fatalf("账号空 MineTotal=%d Rows=%+v，want 0/0", v3.MineTotal, v3.Rows)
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
		"cosWbApprovalVisible", "cosWorkRuleForRole", "cosBoardMineMatch"} {
		if !strings.Contains(src, want) {
			t.Fatalf("cos_role_home.go 缺 %q（过滤/跳转必须走既有 helper）", want)
		}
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
		ui.Column(c).Width(1100).Height(1800).Children(func() {
			a.cosMyWorkHomeContent(c, panel, themeLightForTest())
		})
	}, 1120, 1820)
	tt.Frame()
	return strings.Join(tt.Texts(), "\n")
}

func TestCosRoleHomeRenderOpsThreeBlocks(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{{
			ID: "APV-1", Action: "shengbao.purge_objects", Status: "pending",
			RequestedAt: "2026-12-29T06:00:00Z",
		}},
		Alerts: []cosAlertRule{{
			Rule: "R4", Severity: "error", Title: "物流未闭环", Count: 5,
			Owner: "运营履约", Summary: "已发货但签收未回读",
		}},
		Flows: &cosBoardResp{
			Instances: []cosBoardInstance{{
				ID: "W-1", RuleID: "R4", WorkflowName: "R4 履约跟进", Status: "in_progress",
				CanAdvance:      true,
				AdvanceLabel:    "运营核实物流",
				CurrentStepName: "待核实物流",
				StatusLabel:     "进行中",
				UpdatedAt:       "2026-12-29T08:00:00Z",
				OwnerAccount:    &cosBoardOwnerAcct{ID: "USR-OPS", Email: "ops@cos.local"},
				Order:           &cosBoardOrderBrief{Customer: "客户甲", Goods: "面单", BusinessDate: "2026-12-28"},
			}},
			Total: 1,
		},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{
		"我的工作 · 运营经理",
		"待我确认的审批（1）",
		"待处理异常（本岗）（1 条）",
		"待我推进的流程（1）",
		"批准", "驳回", "去处理",
		"R4 物流未闭环", "5 条命中", "负责人：运营履约",
		"按岗位职责过滤：运营经理 → R3/R4/R5/R8/R9/R10/R11/R14/R15",
		"推进：运营核实物流", "去流程看板",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("ops 三块渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}

func TestCosRoleHomeRenderEmptyStates(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{Pending: []cosApproval{}, Alerts: []cosAlertRule{}, Flows: nil}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, want := range []string{
		"没有待你确认的审批 ✓",
		"本岗暂无异常 ✓",
		"名下没有要推进的流程 ✓",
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
		Alerts: []cosAlertRule{{Rule: "R5", Severity: "info", Title: "缺客户名", Count: 2, Owner: "运营"}},
		Flows: &cosBoardResp{Instances: []cosBoardInstance{{
			ID: "W-1", RuleID: "R5", Status: "in_progress", CanAdvance: true,
			AdvanceLabel: "补客户名", OwnerAccount: &cosBoardOwnerAcct{ID: "USR-VIEW"},
		}}, Total: 1},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-VIEW", "viewer", data)
	texts := cosRoleHomeRenderTexts(t, cosRoleHomeTestPanel(c), st)
	for _, bad := range []string{"批准", "驳回", "推进："} {
		if strings.Contains(texts, bad) {
			t.Errorf("viewer 不应出现写按钮 %q\n--- texts ---\n%s", bad, texts)
		}
	}
	for _, want := range []string{"你的角色只读，无待确认审批", "去流程看板"} {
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
	if strings.Contains(texts, "待我确认的审批") {
		t.Fatalf("整页错误态不应渲染三块：\n%s", texts)
	}
}
