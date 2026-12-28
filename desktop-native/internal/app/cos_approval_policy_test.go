package app

import "testing"

func testApprovalSettings() *cosApprovalSettings {
	cfg := &cosApprovalSettings{}
	cfg.Actions = []cosApprovalActionMeta{
		{Key: "shengbao.business_action.receivable_adjust", Label: "补应收/改账"},
		{Key: "shengbao.business_action.external_followup", Label: "对外发送/跟进"},
	}
	cfg.Settings.ApproverRoles = []string{"owner", "ops"}
	cfg.Settings.ApproverUserIDs = []string{"U-OWNER"}
	cfg.Settings.ActionAssignments = []cosApprovalAssignment{
		{ActionKey: "shengbao.business_action.receivable_adjust", RoleName: "财务经理", UserID: "U-FIN"},
		{ActionKey: "shengbao.business_action.receivable_adjust", RoleName: "所有者", UserID: "U-OWNER"},
		{ActionKey: "shengbao.business_action.external_followup", RoleName: "运营经理", UserID: "U-OPS"},
	}
	return cfg
}

func testBizApproval(kind string) cosApproval {
	return cosApproval{
		ID: "APV-T", Action: "shengbao.business_action",
		Payload: map[string]any{"params": map[string]any{"kind": kind}},
	}
}

func TestCosCanDecideApprovalMirrorsApprovalSettings(t *testing.T) {
	cfg := testApprovalSettings()
	ops := &cosClient{tenant: "T1", role: "ops", userID: "U-OPS", apprCfgTenant: "T1", apprCfg: cfg}
	fin := &cosClient{tenant: "T1", role: "ops", userID: "U-FIN", apprCfgTenant: "T1", apprCfg: cfg}
	owner := &cosClient{tenant: "T1", role: "owner", userID: "U-OWNER", apprCfgTenant: "T1", apprCfg: cfg}
	viewer := &cosClient{tenant: "T1", role: "viewer", userID: "U-SALES", apprCfgTenant: "T1", apprCfg: cfg}

	rec := testBizApproval("receivable_adjust")
	if ops.cosCanDecideApproval(rec) {
		t.Fatalf("运营不在补应收/改账分工里，不应预判可批")
	}
	if !fin.cosCanDecideApproval(rec) || !owner.cosCanDecideApproval(rec) {
		t.Fatalf("财务经理/所有者应在补应收分工里")
	}
	if viewer.cosCanDecideApproval(rec) {
		t.Fatalf("viewer 不可批")
	}
	ext := testBizApproval("external_followup")
	if !ops.cosCanDecideApproval(ext) {
		t.Fatalf("运营经理应在对外跟进分工里")
	}
	if fin.cosCanDecideApproval(ext) {
		t.Fatalf("财务不在对外跟进分工里")
	}
	// 非盛包固定动作：不预拦，交后端判定。
	plat := cosApproval{ID: "APV-P", Action: "reconcile.backfill_missing", Payload: map[string]any{}}
	if !ops.cosCanDecideApproval(plat) {
		t.Fatalf("平台动作应交后端判定，不预拦")
	}
	// 设置没拉到：不预拦（owner/ops）。
	noCfg := &cosClient{tenant: "T1", role: "ops", userID: "U-X", apprCfgTenant: "T1", apprCfg: nil}
	if !noCfg.cosCanDecideApproval(rec) {
		t.Fatalf("审批设置未加载时应交后端判定，不预拦")
	}
	// 只有分工行时按指定人（与后端一致：分工覆盖默认审批人）。
	onlyFin := testApprovalSettings()
	onlyFin.Settings.ActionAssignments = onlyFin.Settings.ActionAssignments[:1]
	boss := &cosClient{tenant: "T1", role: "owner", userID: "U-OWNER", apprCfgTenant: "T1", apprCfg: onlyFin}
	if boss.cosCanDecideApproval(rec) {
		t.Fatalf("分工表有行时只认指定人（与后端 assert_can_decide 对齐）")
	}
}

func TestCosRuleHasOrderRowsAndAlertSampleLine(t *testing.T) {
	if cosRuleHasOrderRows("R4") != true || cosRuleHasOrderRows("R15") != false || cosRuleHasOrderRows("R14") != false {
		t.Fatalf("看订单下钻只给订单级规则；R14/R15 走 samples")
	}
	line := cosAlertSampleLine(cosAlertSample{
		ExternalID: "2218268435643981", Customer: "三十六味", Status: "送货 3 / 系统下单 4，差异 -1", Reason: "表内差异 -1",
	})
	if line == "" || !containsAll(line, "2218268435643981", "三十六味", "差异 -1") {
		t.Fatalf("sample 行应带单号/客户/差异：%q", line)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !stringsContains(s, p) {
			return false
		}
	}
	return true
}

func stringsContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
