package app

import "testing"

// 发布前审阅阻断 2 守卫：订单中心任务卡「去流程看板处理」必须落在「全部任务 · 流程看板」页签，
// 并保留目标单号 + 规则过滤，不能被 IA 默认拉回任务中心而丢掉检索条件。
func TestCosOCGoBoardLandsOnBoardTabWithOrderFilter(t *testing.T) {
	oldBoard, oldTasks, oldIA := cosboardSt, cosTasksSt, cosIASt
	t.Cleanup(func() { cosboardSt, cosTasksSt, cosIASt = oldBoard, oldTasks, oldIA })
	cosIASt = nil
	cosboardSt = &cosboardState{fetching: true}
	panel := cosTasksTestPanel("owner", "", "")
	panel.section = cosSecBoard
	cosTasksSt = cosTasksTestState("TEN-X", "", "owner", false, cosTasksTestInstances(), 0)

	(&App{}).cosOCGoBoardFiltered(panel, "R11", "2218078825911471-01")

	if got := cosIAGetState().tasksTab; got != "board" {
		t.Fatalf("去流程看板后 tasksTab = %q，want board（流程看板页签）", got)
	}
	bst := cosboardGetState()
	if got := bst.rule; got != "R11" {
		t.Fatalf("流程看板 rule = %q，want R11", got)
	}
	if got := bst.filters.Search; got != "2218078825911471-01" {
		t.Fatalf("流程看板搜索 = %q，want 目标源单号（不能丢当前订单过滤）", got)
	}
	if panel.section != cosSecBoard {
		t.Fatalf("section = %q，want cosSecBoard", panel.section)
	}
}
