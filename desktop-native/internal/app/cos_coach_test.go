package app

import (
	"strings"
	"testing"
)

func TestCosCoachPickAdvancesStepAndCompletesTask(t *testing.T) {
	tasks := []cosCoachTask{{
		ID:    "ops_scan_alerts",
		Title: "看懂本岗异常",
		Goal:  "找到本岗异常，读出一条报警的规则、负责人和下一步。",
		Steps: []cosCoachStep{
			{ID: "open_alerts", Title: "打开异常页", Check: "section_enter", TargetSection: "alerts"},
			{ID: "read_alert", Title: "读出报警要点", Check: "manual", TargetSection: "alerts"},
		},
	}}
	progress := map[string]cosCoachTaskProgress{
		"ops_scan_alerts": {StepsCompleted: []string{"open_alerts"}},
	}
	ti, si, ok := cosCoachPick(tasks, progress)
	if !ok || ti != 0 || si != 1 {
		t.Fatalf("pick = (%d,%d,%v), want (0,1,true)", ti, si, ok)
	}
	progress["ops_scan_alerts"] = cosCoachTaskProgress{
		Started: true, Completed: true, StepsCompleted: []string{"open_alerts", "read_alert"},
	}
	if _, _, ok := cosCoachPick(tasks, progress); ok {
		t.Fatal("all steps completed should pick nothing")
	}
}

func TestCosCoachContextCarriesRoleSectionTaskStepWithoutDoubling(t *testing.T) {
	st := cosCoachGet()
	old := *st
	t.Cleanup(func() { *cosCoachSt = old })
	*st = cosCoachState{
		enabled: true, tenant: "TEN-COACH", role: "运营经理",
		tasks: []cosCoachTask{{
			ID: "ops_scan_alerts", Title: "看懂本岗异常",
			Goal: "找到本岗异常，读出一条报警的规则、负责人和下一步。",
			Steps: []cosCoachStep{
				{ID: "open_alerts", Title: "打开异常页", Instruction: "从左侧进入异常。", Check: "section_enter", TargetSection: "alerts"},
				{ID: "read_alert", Title: "读出报警要点", Instruction: "打开一张报警卡。", Check: "manual", TargetSection: "alerts"},
			},
		}},
		progress: map[string]cosCoachTaskProgress{
			"ops_scan_alerts": {StepsCompleted: []string{"open_alerts"}},
		},
	}
	panel := &cosPanel{client: &cosClient{tenant: "TEN-COACH", role: "ops", roleLabel: "运营经理"}}
	block := (&App{}).cosCoachDecorate(panel, cosSecAlerts, "这条报警我看不懂")
	for _, want := range []string{
		cosCoachMarker, "角色：运营经理", "当前页面：全部任务 · 按规则", "当前课程：看懂本岗异常",
		"当前步骤：读出报警要点", "不要建议批准", "我的问题：这条报警我看不懂",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("coach context missing %q:\n%s", want, block)
		}
	}
	if again := (&App{}).cosCoachDecorate(panel, cosSecAlerts, block); again != block {
		t.Fatal("already decorated coach message should not be wrapped twice")
	}
	st.enabled = false
	if got := (&App{}).cosCoachDecorate(panel, cosSecAlerts, "普通提问"); got != "普通提问" {
		t.Fatalf("disabled coach changed question: %q", got)
	}
}

func TestCosCoachSectionNames(t *testing.T) {
	cases := map[string]string{
		cosSecAlerts: "全部任务 · 按规则", cosSecBoard: "全部任务", cosSecBrief: "总览",
		cosSecAnalysis: "分析", cosSecMentions: "通知归档", cosSecWorkspaceFiles: "资料与规则",
		cosSecApprovals: "审批", cosSecApprovalCenter: "审批分工",
	}
	for sec, want := range cases {
		if got := cosCoachSectionName(sec); got != want {
			t.Fatalf("section %s = %q, want %q", sec, got, want)
		}
	}
}

func TestCosCoachPlatformNoticeExplainsTenantOnly(t *testing.T) {
	for _, want := range []string{"平台管理员", "租户账号", "运营/财务/所有者"} {
		if !strings.Contains(cosCoachPlatformNotice, want) {
			t.Fatalf("platform notice must explain account requirement %q: %q", want, cosCoachPlatformNotice)
		}
	}
}
