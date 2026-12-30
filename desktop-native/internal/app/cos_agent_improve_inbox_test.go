package app

// Agent 改进工作项并入「我的工作」的守卫（2026-12-31）：
// 后端按岗位聚合为一条 agent_improvement 待办；前端处理窗口给真实说明与「查看研判」，
// 点击后直达「全部任务 → Agent 改进」并按岗位队列的 kind 过滤；不写源端。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosAgentInboxItemTest(agentKind string) cosWorkInboxItem {
	return cosWorkInboxItem{
		ID: "agent-improvement:运营经理", Kind: "agent_improvement", State: "todo",
		RoleKey: "运营经理", RoleLabel: "运营经理",
		Title:   "Agent 自动改进 · 2 项待处理",
		Summary: "库存核账 2 · 源单补录 0；AI 按证据给出根因、下一步与负责人，点「查看研判」逐条处理；源端核对/补录后由 Agent 回读自动闭单。",
		Actions: []string{"open_agent"}, ActionKind: "open_agent",
		RefID: "运营经理", Source: "agent_improvement", AgentKind: agentKind,
		WaitedMinutes: 180,
	}
}

func TestCosTreatAgentImprovementShowsGuidanceAndOpensQueue(t *testing.T) {
	cosTreatTestReset(t)
	oldWI, oldIA, oldAG := cosWISt, cosIASt, cosAgentImproveSt
	t.Cleanup(func() { cosWISt, cosIASt, cosAgentImproveSt = oldWI, oldIA, oldAG })
	it := cosAgentInboxItemTest("inventory_reconcile")
	cosWISt = &cosWorkInboxState{
		tenant: "TEN-AG", role: "运营经理",
		data: &cosWorkInboxResp{Items: []cosWorkInboxItem{it}},
		busy: map[string]bool{}, actErr: map[string]string{}, notes: map[string]string{},
	}
	cosIASt = &cosIAState{tenant: "TEN-AG", tasksTab: "tasks", rulesOpen: map[string]bool{}}
	cosAgentImproveSt = &cosAgentImproveState{tenant: "TEN-AG", kind: "source_doc_missing", status: "open"}
	// 切分区可能触发既有看板/工作台拉取：空对象 mock 承接，不连真实后端。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	panel := &cosPanel{
		client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-AG",
			role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "tag-", section: cosSecBoard,
	}
	a := &App{}
	a.cosTreatOpen(panel, it, "workbench")
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(900).Children(func() {
			a.cosTreatOverlay(c, panel, themeLightForTest())
		})
	}, 1020, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"处理窗口", "Agent 改进", "Agent 自动改进 · 2 项待处理",
		"怎么处理", "这是 Agent 自动巡检生成的改进队列", "查看研判",
		"库存核账 2 · 源单补录 0", "负责岗位 运营经理",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("Agent 改进待办处理窗口缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	if err := tt.Click("查看研判"); err != nil {
		t.Fatalf("click 查看研判: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "Agent 改进排队筛选生效", func() bool {
		ag := cosAgentImproveGet()
		return ag.kind == "inventory_reconcile" && ag.status == "open" && !ag.loading
	})
	if panel.section != cosSecBoard {
		t.Fatalf("应切到全部任务，got %q", panel.section)
	}
	if got := cosIAGetState().tasksTab; got != "agent" {
		t.Fatalf("tasksTab = %q，应直达 Agent 改进", got)
	}
	if st := cosTreatGet(); st.open {
		t.Fatalf("跳转后处理窗口应关闭")
	}
}

func TestCosAgentImproveOpenQueueSupplyKind(t *testing.T) {
	oldIA, oldAG := cosIASt, cosAgentImproveSt
	t.Cleanup(func() { cosIASt, cosAgentImproveSt = oldIA, oldAG })
	cosIASt = &cosIAState{tenant: "TEN-AG", tasksTab: "tasks", rulesOpen: map[string]bool{}}
	cosAgentImproveSt = &cosAgentImproveState{tenant: "TEN-AG", kind: "", status: "open"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	panel := &cosPanel{
		client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-AG",
			role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "tag-", section: cosSecInventory,
	}
	a := &App{}
	a.cosAgentImproveOpenQueue(panel, "source_doc_missing")
	cosWaitFor(t, "供应队列筛选生效", func() bool {
		ag := cosAgentImproveGet()
		return ag.kind == "source_doc_missing" && ag.status == "open" && !ag.loading
	})
	if panel.section != cosSecBoard || cosIAGetState().tasksTab != "agent" {
		t.Fatalf("应切到全部任务→Agent 改进，got section=%q tasksTab=%q",
			panel.section, cosIAGetState().tasksTab)
	}
}
