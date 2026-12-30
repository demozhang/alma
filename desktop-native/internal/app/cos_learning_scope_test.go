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

func TestCosLearningNextGuidanceByScopeState(t *testing.T) {
	capOf := func(status, version string) *cosLearningCapability {
		return &cosLearningCapability{
			Name: "shengbao.agent_improvement_decide", Version: version, Status: status,
			StatusLabel: "已上线",
		}
	}
	cases := []struct {
		name       string
		summary    cosLearningSummary
		isOwner    bool
		canOperate bool
		wantStep   string
		wantHint   string
	}{
		{"待审案例优先", cosLearningSummary{CasesTotal: 1, CasesCaptured: 1},
			true, true, "还有 1 条学习案例待确认", "确认转测试案例"},
		{"只有测试集未生成候选", cosLearningSummary{CasesTotal: 1, CasesCaptured: 0, EvalCasesTotal: 1},
			true, true, "已有测试案例，尚未生成候选能力", "生成候选能力"},
		{"候选待回放", cosLearningSummary{EvalCasesTotal: 1, CapabilitiesTotal: 1, LatestCandidate: capOf("draft", "1.0.0")},
			true, true, "尚未历史回放", "历史回放"},
		{"回放通过待 owner", cosLearningSummary{EvalCasesTotal: 1, CapabilitiesTotal: 1, LatestCandidate: capOf("eval_passed", "1.0.0")},
			true, true, "已通过回放，等待 owner 受控上线", "受控上线（owner）"},
		{"ops 不能上线", cosLearningSummary{EvalCasesTotal: 1, CapabilitiesTotal: 1, LatestCandidate: capOf("eval_passed", "1.0.0")},
			false, true, "等待 owner 受控上线", "仅 owner"},
		{"回放未过门禁", cosLearningSummary{EvalCasesTotal: 1, CapabilitiesTotal: 1, LatestCandidate: capOf("eval_failed", "1.0.0")},
			true, true, "回放未通过门禁", "门禁失败项"},
		{"候选被驳回", cosLearningSummary{EvalCasesTotal: 1, CapabilitiesTotal: 1, LatestCandidate: capOf("rejected", "1.0.0")},
			true, true, "已被驳回", "重新生成候选"},
		{"已上线生效", cosLearningSummary{CasesTotal: 3, ActiveCapability: capOf("active", "1.0.0")},
			true, true, "下一轮 AI 研判会按它做后验校验", "只约束本地自动调优先级"},
		{"无案例", cosLearningSummary{},
			true, true, "暂无学习案例", "采纳/驳回/人工修改"},
		{"只读账号提示", cosLearningSummary{CasesCaptured: 2},
			false, false, "还有 2 条学习案例待确认", "当前账号只读"},
	}
	for _, tc := range cases {
		g := cosLearningNextGuidance(&cosLearningOverview{Summary: tc.summary}, tc.isOwner, tc.canOperate)
		if !strings.Contains(g.Step, tc.wantStep) {
			t.Errorf("%s: step = %q，缺 %q", tc.name, g.Step, tc.wantStep)
		}
		if !strings.Contains(g.Hint, tc.wantHint) {
			t.Errorf("%s: hint = %q，缺 %q", tc.name, g.Hint, tc.wantHint)
		}
		if tc.canOperate == false && !strings.Contains(g.Hint, "当前账号只读") && !strings.Contains(g.Hint, "仅 owner") {
			t.Errorf("%s: 只读/非 owner 应明确提示：%q", tc.name, g.Hint)
		}
	}
}

func TestCosLearningGuidanceRenderedInPage(t *testing.T) {
	old := coslearningSt
	t.Cleanup(func() { coslearningSt = old })
	ov := mustOverview(t, probeLearningOverview)
	ov.Scope = "shengbao-waylink:agent_improvement"
	ov.ScopeLabel = "盛包 · Agent 改进研判"
	ov.Summary = cosLearningSummary{
		CasesTotal: 1, CasesCaptured: 1,
	}
	ov.Cases = []cosLearningCase{{
		ID: "COC-GUIDE-1", Scope: ov.Scope, ScopeLabel: ov.ScopeLabel,
		HumanDecision: "approve", HumanDecisionLabel: "采纳",
		Status: "captured", StatusLabel: "待确认",
	}}
	ov.Capabilities = nil
	ov.EvalCases = nil
	ov.Scopes = append(ov.Scopes, cosLearningScope{
		Key: ov.Scope, Label: ov.ScopeLabel, CasesTotal: 1, CasesCaptured: 1,
	})
	coslearningSt = &coslearningState{tenant: "TEN-X", scope: ov.Scope, data: ov}
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "owner", roleLabel: "所有者"}, prefix: "learn-guide-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2800).Children(func() {
			a.coslearningContent(c, panel, themeLightForTest())
		})
	}, 1220, 2820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"下一步", "还有 1 条学习案例待确认",
		"确认转测试案例", "确认后会进入测试集，再生成候选能力",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("学习闭环下一步指引缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
}
