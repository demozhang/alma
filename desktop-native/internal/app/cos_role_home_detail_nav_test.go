package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 2026-12-30 创始人：任意一栏点「看详情」直接进任务详情（不再同时渲染三栏），
// 看完点「← 返回三栏」回到三栏列表。
func TestCosRoleHomeDetailRouteReplacesBoard(t *testing.T) {
	c := cosRoleHomeTestClient("ops", "运营经理", "USR-OPS")
	c.apprCfgTenant = "TEN-X"
	c.apprCfg = &cosApprovalSettings{}
	c.apprCfg.Settings.ApproverRoles = []string{"owner", "ops"}
	data := &cosRoleHomeData{
		Pending: []cosApproval{},
		Alerts:  []cosAlertRule{},
		Flows: &cosBoardResp{Instances: []cosBoardInstance{{
			ID: "W-1", RuleID: "R10", WorkflowName: "R10 部分发货跟进", Status: "in_progress",
			CanAdvance: true, CurrentStep: "s2",
			Order:        &cosBoardOrderBrief{OrderNo: "SO-101"},
			OwnerAccount: &cosBoardOwnerAcct{ID: "USR-OPS", DisplayName: "盛包运营"},
		}}, Total: 1},
	}
	st := cosRoleHomeTestState("TEN-X", "USR-OPS", "ops", data)
	old := cosRoleHomeSt
	cosRoleHomeSt = st
	t.Cleanup(func() { cosRoleHomeSt = old })

	panel := cosRoleHomeTestPanel(c)
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosMyWorkHomeContent(c, panel, themeLightForTest())
		})
	}, 1520, 2420)
	tt.Frame()
	boardText := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(boardText, "待你处理·拍板（1）") || !strings.Contains(boardText, "看详情") {
		t.Fatalf("初始应显示三栏与看详情：\n%s", boardText)
	}

	if err := tt.Click("看详情"); err != nil {
		t.Fatalf("click 看详情: %v", err)
	}
	tt.Frame()
	detailText := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(detailText, "任务详情") || !strings.Contains(detailText, "← 返回三栏") {
		t.Fatalf("点看详情后应直接进详情：\n%s", detailText)
	}
	for _, bad := range []string{"待你处理·拍板（", "Agent 跟进中（", "已回读闭单（"} {
		if strings.Contains(detailText, bad) {
			t.Errorf("详情页不应再出现三栏 %q：\n%s", bad, detailText)
		}
	}

	if err := tt.Click("← 返回三栏"); err != nil {
		t.Fatalf("click 返回三栏: %v", err)
	}
	tt.Frame()
	backText := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(backText, "待你处理·拍板（1）") || strings.Contains(backText, "← 返回三栏") {
		t.Fatalf("返回后应回到三栏列表：\n%s", backText)
	}
}
