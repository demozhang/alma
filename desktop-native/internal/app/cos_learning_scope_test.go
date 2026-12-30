package app

// 学习闭环按场景查看/切换（2026-12-31）：Agent 改进反馈进入
// shengbao-waylink:agent_improvement 场景后，owner 可从记分卡直达「分析 → 学习闭环」
// 并选中该场景；页面可切换场景查看案例/候选能力。只读 overview，不产生写请求。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosLearningSetScopeFetchesSelectedScope(t *testing.T) {
	old := coslearningSt
	t.Cleanup(func() { coslearningSt = old })
	coslearningSt = &coslearningState{tenant: "TEN-X"}
	var gotScope string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/learning-loop/overview") {
			gotScope = r.URL.Query().Get("scope")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "owner", roleLabel: "所有者"}, prefix: "learn-scope-"}
	a := &App{}
	a.cosLearningSetScope(panel, "shengbao-waylink:agent_improvement")
	cosWaitFor(t, "学习闭环选中场景加载完成", func() bool {
		st := coslearningGetState()
		return st.data != nil && !st.loading && !st.fetching
	})
	if gotScope != "shengbao-waylink:agent_improvement" {
		t.Fatalf("overview 请求 scope = %q，应带选中场景", gotScope)
	}
	st := coslearningGetState()
	if st.scope != "shengbao-waylink:agent_improvement" || st.trial != nil || st.confirmCap != "" {
		t.Fatalf("切场景应清旧试算/二次确认，got %+v", st)
	}
}

func TestCosLearningOpenScopeFromAgentImprove(t *testing.T) {
	oldLearning, oldIA := coslearningSt, cosIASt
	t.Cleanup(func() { coslearningSt, cosIASt = oldLearning, oldIA })
	coslearningSt = &coslearningState{}
	cosIASt = &cosIAState{tenant: "TEN-X", tasksTab: "agent", analysisTab: "kpi", rulesOpen: map[string]bool{}}
	var gotScope string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/learning-loop/overview") {
			gotScope = r.URL.Query().Get("scope")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "owner", roleLabel: "所有者"}, prefix: "learn-open-", section: cosSecBoard}
	a := &App{}
	a.cosLearningOpenScope(panel, "shengbao-waylink:agent_improvement")
	cosWaitFor(t, "学习闭环直达加载完成", func() bool {
		st := coslearningGetState()
		return st.data != nil && !st.loading && !st.fetching
	})
	if panel.section != cosSecAnalysis {
		t.Fatalf("应切到分析分区，got %q", panel.section)
	}
	if got := cosIAGetState().analysisTab; got != "learning" {
		t.Fatalf("analysisTab = %q，应直达学习闭环", got)
	}
	if got := coslearningGetState().scope; got != "shengbao-waylink:agent_improvement" {
		t.Fatalf("scope = %q", got)
	}
	if gotScope != "shengbao-waylink:agent_improvement" {
		t.Fatalf("overview 请求 scope = %q", gotScope)
	}
}

func TestCosLearningScopeChipsShowAllScopes(t *testing.T) {
	old := coslearningSt
	t.Cleanup(func() { coslearningSt = old })
	ov := mustOverview(t, probeLearningOverview)
	ov.Scope = "shengbao-waylink:agent_improvement"
	ov.ScopeLabel = "盛包 · Agent 改进研判"
	ov.Scopes = append(ov.Scopes, cosLearningScope{
		Key: "shengbao-waylink:agent_improvement", Label: "盛包 · Agent 改进研判",
		CasesTotal: 1, CasesCaptured: 1,
	})
	coslearningSt = &coslearningState{tenant: "TEN-X", scope: ov.Scope, data: ov}
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "owner", roleLabel: "所有者"}, prefix: "learn-chips-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2600).Children(func() {
			a.coslearningContent(c, panel, themeLightForTest())
		})
	}, 1220, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"盛包 · R7 改交期", "盛包 · Agent 改进研判 · 1"} {
		if !strings.Contains(texts, want) {
			t.Errorf("学习闭环场景切换 chips 缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}
