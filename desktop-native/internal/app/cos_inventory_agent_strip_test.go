package app

// 负库存核账页接入 Agent 自动处理的守卫（2026-12-31 创始人：「如何真正用起来 agent自动如何处理」）。
// 页面必须显示真实工作项/AI 研判进度，owner/运营可从问题页直接触发巡检/补齐研判，
// 只读账号只能看进度与查看结果；Agent 不改库存/来源单号的红线仍是文案的一部分。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosInvAgentStripTestState() *cosAgentImproveState {
	st := cosAgentImproveTestState(nil)
	st.kind, st.status = "source_doc_missing", "closed"
	sm := &st.data.Summary
	sm.Tasks = cosAgentImproveTaskSummary{
		Total: 325, Open: 244, Closed: 81,
		ByKind: []cosAgentImproveKindCount{
			{Code: "inventory_reconcile", Label: "库存核账", Count: 244},
			{Code: "source_doc_missing", Label: "源单补录", Count: 81},
		},
	}
	sm.LastRun = &cosAgentImproveLastRun{
		AtLabel: "2026-12-31 04:30", Opened: 3, Updated: 321, Closed: 1,
	}
	sm.AI = cosAgentImproveAISummary{
		Available: true, Model: "deepseek-flash",
		Open: 244, Analyzed: 240, Pending: 4, CandidateFound: 12,
		ByConfidence: map[string]int{"high": 18, "medium": 170, "low": 52},
	}
	return st
}

func cosInvAgentStripRender(t *testing.T, panel *cosPanel) *ui.Tester {
	t.Helper()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(360).Background(themeLightForTest().Background).Children(func() {
			a.cosInventoryAgentStrip(c, panel, themeLightForTest())
		})
	}, 920, 380)
	tt.Frame()
	return tt
}

func TestCosInventoryAgentStripShowsRealProgressAndActions(t *testing.T) {
	oldInv, oldAg := cosInventorySt, cosAgentImproveSt
	t.Cleanup(func() { cosInventorySt, cosAgentImproveSt = oldInv, oldAg })
	cosInventorySt = &cosInventoryState{view: "reconcile"}
	cosAgentImproveSt = cosInvAgentStripTestState()

	tt := cosInvAgentStripRender(t, cosDataTestPanel("TEN-X"))
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"Agent 自动处理", "库存核账 + 源单补录",
		"工作项 325（待处理 244 · 已关闭 81）· 库存核账 244 · 源单补录 81",
		"AI 已研判 240 / 244 · 待研判 4 · 候选来源单号 12 条待人工确认 · 高置信 18",
		"上次巡检 2026-12-31 04:30：新增 3 · 更新 321 · 自动闭单 1",
		"改库存、补期初/入库、回写来源单号仍需人工确认并在 WayLink 源端处理",
		"让 Agent 处理", "补齐 AI 研判（待 4）", "查看库存核账研判",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("负库存核账页 Agent 条缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}

func TestCosInventoryAgentStripReadOnlyHasNoRunActions(t *testing.T) {
	oldInv, oldAg := cosInventorySt, cosAgentImproveSt
	t.Cleanup(func() { cosInventorySt, cosAgentImproveSt = oldInv, oldAg })
	cosInventorySt = &cosInventoryState{view: "reconcile"}
	cosAgentImproveSt = cosInvAgentStripTestState()
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "viewer", roleLabel: "只读", userID: "USR-V"}}
	tt := cosInvAgentStripRender(t, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"Agent 自动处理", "AI 已研判 240 / 244", "查看库存核账研判"} {
		if !strings.Contains(texts, want) {
			t.Errorf("只读账号应能看到 Agent 进度与查看入口：缺 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"让 Agent 处理", "补齐 AI 研判"} {
		if strings.Contains(texts, gone) {
			t.Errorf("只读账号不应看到可执行按钮 %q\n%s", gone, texts)
		}
	}
}

func TestCosInventoryOpenAgentJumpsToInventoryQueue(t *testing.T) {
	oldInv, oldAg, oldIA := cosInventorySt, cosAgentImproveSt, cosIASt
	t.Cleanup(func() { cosInventorySt, cosAgentImproveSt, cosIASt = oldInv, oldAg, oldIA })
	cosInventorySt = &cosInventoryState{view: "reconcile"}
	cosAgentImproveSt = cosInvAgentStripTestState()
	cosIASt = &cosIAState{tenant: "TEN-X", tasksTab: "tasks", rulesOpen: map[string]bool{}}
	// 切分区会触发既有看板/工作台拉取；用空对象 mock 服务承接，避免测试连真实后端。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	panel := &cosPanel{
		client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X",
			role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "data-", section: cosSecInventory,
	}

	tt := cosInvAgentStripRender(t, panel)
	if err := tt.Click("查看库存核账研判"); err != nil {
		t.Fatalf("click 查看库存核账研判: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "Agent 改进筛选生效", func() bool {
		ag := cosAgentImproveGet()
		return ag.kind == "inventory_reconcile" && ag.status == "open" && !ag.loading
	})
	if panel.section != cosSecBoard {
		t.Fatalf("应切到全部任务分区，got %q", panel.section)
	}
	if got := cosIAGetState().tasksTab; got != "agent" {
		t.Fatalf("tasksTab = %q，应直达 Agent 改进", got)
	}
	ag := cosAgentImproveGet()
	if ag.kind != "inventory_reconcile" || ag.status != "open" {
		t.Fatalf("应筛到库存核账待处理，got kind=%q status=%q", ag.kind, ag.status)
	}
}

// 生产统一的右栏工作台库存视图（负库存核账 tab）也必须出现 Agent 处理区，
// 否则只改独立页时运营在真实页面看不到入口（本轮生产复核发现并补上）。
func TestCosWorkbenchInventoryReconcileShowsAgentStrip(t *testing.T) {
	oldAg := cosAgentImproveSt
	t.Cleanup(func() { cosAgentImproveSt = oldAg })
	env := cosWBISetup(t, "ops")
	var rec cosInvRecResp
	if err := json.Unmarshal([]byte(cosWBIRecBody("", "", cosWBIRecRows())), &rec); err != nil {
		t.Fatalf("解析核账夹具: %v", err)
	}
	cosInventorySt = &cosInventoryState{
		tenant: cosWBITestTenant, view: "reconcile",
		recData: &rec, recRows: rec.Rows, recQInput: "", recQ: "",
	}
	cosAgentImproveSt = cosInvAgentStripTestState()
	cosAgentImproveSt.tenant = cosWBITestTenant
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(1100).Background(themeLightForTest().Background).Children(func() {
			env.app.cosWorkbenchInventoryView(c, env.s, themeLightForTest())
		})
	}, 920, 1120)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"Agent 自动处理", "库存核账 + 源单补录",
		"工作项 325（待处理 244 · 已关闭 81）· 库存核账 244 · 源单补录 81",
		"AI 已研判 240 / 244 · 待研判 4 · 候选来源单号 12 条待人工确认 · 高置信 18",
		"让 Agent 处理", "补齐 AI 研判（待 4）", "查看库存核账研判",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("工作台负库存核账视图缺 Agent 处理区内容 %q\n--- texts ---\n%s", want, texts)
		}
	}
}
