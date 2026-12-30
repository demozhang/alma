package app

// 学习闭环操作面守卫（2026-12-31）：owner/ops 可同步案例、审核案例、生成候选、回放；
// 受控上线仅 owner 且两步确认；viewer 不出现任何操作按钮；客户端路径/body 与后端契约一致。

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosLearningActionState(role string, owner bool) *cosPanel {
	p := &cosPanel{client: &cosClient{role: role, tenant: "TEN-X"}, prefix: "learn-act-"}
	return p
}

func TestCosLearningActionRenderAndOwnerConfirmation(t *testing.T) {
	old := coslearningSt
	t.Cleanup(func() { coslearningSt = old })
	ov := mustOverview(t, probeLearningOverview)
	ov.Cases = []cosLearningCase{{
		ID: "COC-ACT-1", Scope: ov.Scope, ScopeLabel: ov.ScopeLabel,
		HumanDecision: "approve", HumanDecisionLabel: "批准", HumanReason: "核对过签收单与应收",
		Status: "captured", StatusLabel: "待确认",
	}}
	ov.Capabilities = []cosLearningCapability{{
		ID: "LCP-CAND-1", Name: "shengbao.change_order_decide", Version: "1.2.0",
		Status: "eval_passed", StatusLabel: "回放通过·待上线",
		Replay: &cosLearningReplay{History: &cosLearningReplayHistory{AutoCoveragePct: 80, AccuracyPct: 100}},
	}}
	coslearningSt = &coslearningState{tenant: "TEN-X", data: ov}
	panel := cosLearningActionState("owner", true)
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2600).Children(func() {
			a.coslearningContent(c, panel, themeLightForTest())
		})
	}, 1220, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"人工确认与受控上线", "同步学习案例", "生成候选能力",
		"待审案例 1 条", "确认转测试案例", "忽略",
		"历史回放", "受控上线（owner）", "回放覆盖 80.0% · 一致 100.0%",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("owner 学习操作面缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 第一次点击只进入二次确认，不直接上线。
	if err := tt.Click("受控上线（owner）"); err != nil {
		t.Fatalf("click rollout first step: %v", err)
	}
	tt.Frame()
	if coslearningSt.confirmCap != "LCP-CAND-1" {
		t.Fatalf("confirmCap = %q, want LCP-CAND-1", coslearningSt.confirmCap)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"确认上线（再点一次）", "再次点击“确认上线”才会提交"} {
		if !strings.Contains(texts, want) {
			t.Errorf("二次确认文案缺 %q\n%s", want, texts)
		}
	}

	// 运营：能回放/审核，但没有 owner 上线的按钮。
	coslearningSt.confirmCap = ""
	opsPanel := cosLearningActionState("ops", false)
	opsTT := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2600).Children(func() {
			a.coslearningContent(c, opsPanel, themeLightForTest())
		})
	}, 1220, 2620)
	opsTT.Frame()
	opsTexts := strings.Join(opsTT.Texts(), "\n")
	for _, want := range []string{"同步学习案例", "生成候选能力", "确认转测试案例", "历史回放"} {
		if !strings.Contains(opsTexts, want) {
			t.Errorf("ops 学习操作面缺 %q\n%s", want, opsTexts)
		}
	}
	if strings.Contains(opsTexts, "受控上线（owner）") {
		t.Errorf("ops 不应看到 owner 受控上线按钮\n%s", opsTexts)
	}
	// 只读角色：没有操作区/按钮。
	roPanel := cosLearningActionState("viewer", false)
	roTT := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2600).Children(func() {
			a.coslearningContent(c, roPanel, themeLightForTest())
		})
	}, 1220, 2620)
	roTT.Frame()
	roTexts := strings.Join(roTT.Texts(), "\n")
	for _, gone := range []string{"人工确认与受控上线", "同步学习案例", "生成候选能力", "确认转测试案例", "历史回放", "受控上线（owner）", "确认上线（再点一次）"} {
		if strings.Contains(roTexts, gone) {
			t.Errorf("只读角色不应看到 %q\n%s", gone, roTexts)
		}
	}
}

func TestCosLearningPostClient(t *testing.T) {
	var got []string
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		got = append(got, r.URL.Path+"?"+r.URL.RawQuery)
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		fmt.Fprint(w, `{"ok":true,"id":"LCP-1","status":"eval_passed"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "owner"}
	if _, err := c.cosLearningPost("同步学习案例", "/cases/sync", nil); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if _, err := c.cosLearningPost("生成候选能力", "/capabilities/generate?scope=shengbao-waylink%3Aagent_improvement", nil); err != nil {
		t.Fatalf("generate: %v", err)
	}
	if _, err := c.cosLearningPost("审核学习案例", "/cases/COC-1/review", map[string]any{"action": "confirm", "note": "核对过"}); err != nil {
		t.Fatalf("review: %v", err)
	}
	if _, err := c.cosLearningPost("历史回放", "/capabilities/LCP-1/replay", nil); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if _, err := c.cosLearningPost("受控上线", "/capabilities/LCP-1/rollout", map[string]any{"decision": "approve", "note": "owner 批准"}); err != nil {
		t.Fatalf("rollout: %v", err)
	}
	want := []string{
		"/v1/tenants/TEN-X/learning-loop/cases/sync?",
		"/v1/tenants/TEN-X/learning-loop/capabilities/generate?scope=shengbao-waylink%3Aagent_improvement",
		"/v1/tenants/TEN-X/learning-loop/cases/COC-1/review?",
		"/v1/tenants/TEN-X/learning-loop/capabilities/LCP-1/replay?",
		"/v1/tenants/TEN-X/learning-loop/capabilities/LCP-1/rollout?",
	}
	for i, w := range want {
		if i >= len(got) || got[i] != w {
			t.Errorf("request[%d] = %q, want %q", i, got[i], w)
		}
	}
	if !strings.Contains(bodies[2], `"action":"confirm"`) || !strings.Contains(bodies[2], `"note":"核对过"`) {
		t.Errorf("review body = %s", bodies[2])
	}
	if !strings.Contains(bodies[4], `"decision":"approve"`) {
		t.Errorf("rollout body = %s", bodies[4])
	}
}
