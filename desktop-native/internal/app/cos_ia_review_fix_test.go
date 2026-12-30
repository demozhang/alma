package app

import (
	"strings"
	"testing"
)

// 审阅修复守卫：R5「已核对并通知 IT」必须真实 @ 盛包数据运维（后端按 "@display_name" 识别 mention）。
func TestCosRoleHomeR5NotifyTextMentionsDataOps(t *testing.T) {
	got := cosRoleHomeR5NotifyText(cosAlertRule{Rule: "R5", Samples: []cosAlertSample{{ExternalID: "3076"}}})
	for _, want := range []string{"@盛包数据运维", "源端 WayLink", "3076"} {
		if !strings.Contains(got, want) {
			t.Fatalf("R5 通知文本缺 %q：%s", want, got)
		}
	}
	if strings.HasPrefix(strings.TrimSpace(got), "已核对") {
		t.Fatalf("R5 通知文本没有以 @ 开头，后端不会记录 mention：%s", got)
	}
}

// 只读角色（viewer/sales）在「全部任务」不应看到仍带写入口的「跟单」页签；有操作权限才显示。
// 2026-12-30 任务中心改造：原「任务」页签升级为任务中心，旧流程看板保留为同名的
// 「流程看板」页签；本轮新增 Agent 改进（只读可看，运行按钮由角色控制）。
func TestCosIATaskTabsByOperate(t *testing.T) {
	op := cosIATaskTabs(true)
	if len(op) != 5 || op[0].id != "tasks" || op[1].id != "board" || op[1].label != "流程看板" ||
		op[2].id != "rules" || op[3].id != "agent" || op[3].label != "Agent 改进" ||
		op[4].id != "follow" || op[4].label != "跟单" {
		t.Fatalf("可操作角色应看到 任务/流程看板/按规则/Agent 改进/跟单，got %+v", op)
	}
	ro := cosIATaskTabs(false)
	if len(ro) != 4 || ro[0].id != "tasks" || ro[1].id != "board" || ro[2].id != "rules" || ro[3].id != "agent" {
		t.Fatalf("只读角色只应看到 任务/流程看板/按规则/Agent 改进，got %+v", ro)
	}
	for _, tab := range ro {
		if tab.id == "follow" {
			t.Fatalf("只读角色不应看到跟单页签：%+v", ro)
		}
	}
}

// 岗位标签短名/自定义名不能退化成「显示全部规则」（审阅重要 #5）：财务短名只认财务规则、
// 仓管不串到 R2、供应认 R7、云端常见的「运营」标签按运营规则过滤。
func TestCosWorkRuleAliases(t *testing.T) {
	cases := []struct {
		label, rule string
		want        bool
	}{
		{"财务", "R2", true}, {"财务", "R4", false},
		{"仓管", "R3", true}, {"仓管", "R2", false}, {"仓管", "R7", false},
		{"供应", "R7", true}, {"供应", "R2", false},
		// prod 的财务/供应/仓管等账号共用基础标签「运营」：不能收窄成运营规则，否则隐藏其本岗任务。
		{"运营", "R4", true}, {"运营", "R2", true}, {"运营", "R7", true},
		{"运营经理", "R2", false}, {"运营经理", "R10", true},
		{"销售", "R5", true}, {"销售", "R2", false},
		{"数据运维", "R1", true}, {"数据运维", "R7", false},
		{"财务经理", "R2", true}, {"运营经理", "R10", true},
		// 2026-12-30 prod 新增角色：客户经理（viewer）与销售经理同口径（只读 R5/R14），不能退化成看全部。
		{"客户经理", "R5", true}, {"客户经理", "R2", false}, {"销售经理", "R5", true}, {"销售经理", "R2", false},
	}
	for _, c := range cases {
		if got := cosWorkRuleForRole(c.rule, c.label); got != c.want {
			t.Errorf("cosWorkRuleForRole(%q, %q) = %v, want %v", c.rule, c.label, got, c.want)
		}
	}
	if got := cosRoleHomeRuleHint("财务"); !strings.Contains(got, "R2") || !strings.Contains(got, "财务") {
		t.Fatalf("短名岗位提示应显示归一后的规则：%q", got)
	}
}
