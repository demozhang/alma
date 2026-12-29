package app

import (
	"testing"
	"time"
)

func TestCosAlertOwnersNewRoleAliases(t *testing.T) {
	if got := cosAlertOwners("运营"); len(got) != 1 || got[0] != "运营履约" {
		t.Fatalf("运营别名应归到运营履约 chip：%v", got)
	}
	if got := cosAlertOwners("财务+运营"); len(got) != 2 || got[0] != "财务" || got[1] != "运营履约" {
		t.Fatalf("财务+运营应拆成财务与运营履约：%v", got)
	}
	if got := cosAlertOwners("运营+司机"); len(got) != 1 || got[0] != "运营+司机" {
		t.Fatalf("运营+司机 应保持共管 chip：%v", got)
	}
	for _, tc := range []struct{ owner, filter string }{
		{"财务+运营", "财务"}, {"财务+运营", "运营履约"}, {"运营", "运营履约"}, {"运营+司机", "运营+司机"},
	} {
		if !cosAlertMatchesOwner(tc.owner, tc.filter) {
			t.Fatalf("owner %q 应匹配 chip %q", tc.owner, tc.filter)
		}
	}
}

func TestCosWbApprovalVisibleFiltersByAssignment(t *testing.T) {
	cfg := testApprovalSettings() // receivable_adjust→U-FIN/U-OWNER; external_followup→U-OPS
	now := time.Now()
	rec := testBizApproval("receivable_adjust")
	rec.ID = "APV-REC"
	ext := testBizApproval("external_followup")
	ext.ID = "APV-EXT"
	expired := testBizApproval("external_followup")
	expired.ID = "APV-EXP"
	expired.ExpiresAt = "2020-01-01T00:00:00Z"

	ops := &cosPanel{client: &cosClient{tenant: "T1", role: "ops", userID: "U-OPS", apprCfgTenant: "T1", apprCfg: cfg}, approvals: []cosApproval{rec, ext, expired}}
	if cosWbApprovalVisible(ops, &ops.approvals[0], now) {
		t.Fatalf("运营不应在工作台看到财务的补应收审批")
	}
	if !cosWbApprovalVisible(ops, &ops.approvals[1], now) {
		t.Fatalf("运营应看到自己的对外跟进审批")
	}
	if cosWbApprovalVisible(ops, &ops.approvals[2], now) {
		t.Fatalf("过期审批不应算待办")
	}
	if n := cosWbVisibleApprovalCount(ops, now); n != 1 {
		t.Fatalf("可审批数应为 1，得 %d", n)
	}
	if c := cosWbCounts(ops, 0, now); c[""] != 1 {
		t.Fatalf("工作台要你办只算可批审批：%v", c)
	}
	viewer := &cosPanel{client: &cosClient{tenant: "T1", role: "viewer", userID: "U-V", apprCfgTenant: "T1", apprCfg: cfg}, approvals: []cosApproval{ext}}
	if cosWbApprovalVisible(viewer, &viewer.approvals[0], now) {
		t.Fatalf("viewer 工作台不应有可批审批")
	}
}
