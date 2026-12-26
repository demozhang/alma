package app

// 学习闭环分区（cos_learning.go）的守卫测试：用 2026-12-27 真机探到的
// learning-loop/overview 与 evaluate 返回形状（PROBE-learning.md）钉死字段语义——
// 一致率可空（null 不编 0）、replay=null 是「没回放过」、试算 features 只从该场景的
// 测试案例取、422 的 code/detail 原样展示、平台级端点的空态是「还没有学习案例」
// 而不是「换租户」引导。

import (
	"encoding/json"
	"strings"
	"testing"
)

// 盛包租户 TEN-39A1D2B883C44122 实测（截取本分区用到的字段，值不改）。
const probeLearningOverview = `{
  "generated_at": "2026-12-26T19:52:24.309773+00:00",
  "scope": "shengbao-waylink:delivery_change",
  "scope_label": "盛包 · R7 改交期",
  "capability_name": "shengbao.change_order_decide",
  "case_status_labels": {"captured": "待确认", "confirmed": "已转测试案例", "excluded": "已忽略"},
  "capability_status_labels": {"draft": "草稿", "eval_failed": "回放未过门禁", "eval_passed": "回放通过·待上线",
    "active": "已受控上线", "rejected": "已驳回", "superseded": "已被新版本替代", "retired": "已下线"},
  "decision_labels": {"approve": "批准", "reject": "驳回", "manual": "转人工"},
  "thresholds": {"min_history_cases": 1, "min_coverage_pct": 50.0},
  "summary": {"cases_total": 4, "cases_captured": 2, "cases_confirmed": 2, "cases_excluded": 0,
    "eval_cases_total": 2, "capabilities_total": 2, "shadow_decisions_total": 1,
    "active_capability": {"id": "LCP-D4666284F4D74C01", "name": "shengbao.change_order_decide",
      "version": "1.1.0", "status": "active", "status_label": "已受控上线",
      "scope": "shengbao-waylink:delivery_change", "scope_label": "盛包 · R7 改交期", "auto_handle": false},
    "latest_candidate": null},
  "effect": {
    "capability": {"id": "LCP-D4666284F4D74C01", "name": "shengbao.change_order_decide",
      "version": "1.1.0", "status": "active", "status_label": "已受控上线",
      "scope": "shengbao-waylink:delivery_change", "scope_label": "盛包 · R7 改交期", "auto_handle": false},
    "shadow_total": 1, "shadow_decided": 1, "agree": 1, "false_accept": 0,
    "over_restrict": 0, "pending_excluded": 0, "agreement_rate": 1.0,
    "note": "上线后的影子判断与实际人工决定对照。"},
  "scopes": [
    {"key": "shengbao-waylink:delivery_change", "label": "盛包 · R7 改交期",
     "cases_total": 4, "cases_captured": 2, "cases_confirmed": 2, "cases_excluded": 0,
     "eval_cases_total": 2, "capabilities_total": 2, "shadow_decisions_total": 1,
     "active_capability": {"id": "LCP-D4666284F4D74C01", "name": "shengbao.change_order_decide",
       "version": "1.1.0", "status": "active", "status_label": "已受控上线",
       "scope": "shengbao-waylink:delivery_change",
       "replay": {"replay_id": "LRP-E509315FA2A9434C", "replayed_at": "2026-12-26T09:18:49.664011+00:00",
         "rules_count": 2, "history": {"total": 3, "auto_decided": 2, "matched": 2, "mismatched": 0,
           "manual_routed": 1, "false_accept": 0, "false_reject": 0,
           "auto_coverage_pct": 66.7, "accuracy_pct": 100.0}}},
     "latest_candidate": null},
    {"key": "shengbao-waylink:shengbao.purge_objects:shengbao_cleanup",
     "label": "shengbao-waylink · shengbao.purge_objects · shengbao_cleanup",
     "cases_total": 6, "cases_captured": 6, "cases_confirmed": 0, "cases_excluded": 0,
     "eval_cases_total": 0, "capabilities_total": 1, "shadow_decisions_total": 0,
     "active_capability": null,
     "latest_candidate": {"id": "LCP-830BF748E19B4C1A", "name": "shengbao.purge_decide",
       "version": "1.0.0", "status": "draft", "status_label": "草稿", "replay": null}}
  ],
  "eval_cases": [
    {"id": "BEV-F04913753AD3462F", "case_id": "COC-62F29D8D7B9644FD",
     "capability": "shengbao.change_order_decide",
     "signature": "R7|factory_direct|delay:8d+", "signature_label": "R7 · 工厂直发 · 改期8天以上",
     "features": {"rule_id": "R7", "mode_class": "factory_direct", "delay_bucket": "8d+"},
     "order_no": "2210835756384567-05", "expected": "reject", "expected_label": "驳回",
     "human_reason": "本地 UI 验证后驳回；未批准所以没有任何源端写入",
     "at": "2026-12-26T09:17:50.701481+00:00",
     "scope": "shengbao-waylink:delivery_change", "scope_label": "盛包 · R7 改交期"}
  ],
  "capabilities": [
    {"id": "LCP-D4666284F4D74C01", "name": "shengbao.change_order_decide",
     "version": "1.1.0", "status": "active", "status_label": "已受控上线",
     "scope": {"action": "shengbao.business_action", "kind": "delivery_change"},
     "rules": [], "auto_handle": false, "activated_at": "", "replay": null}
  ],
  "caveats": ["捕获范围：已决定的审批；pending/过期不算人工判断。",
    "能力规则由已确认测试案例按特征签名归纳。",
    "受控上线后的能力只给影子判断，不改审批状态、不写源端。"]
}`

// 演示租户 TEN-22F63CC834B94DFF 实测：平台级端点 → 200 空壳（scopes[] 空、
// 一致率 null）。不是 404，所以没有「换租户」引导。
const probeLearningEmpty = `{
  "generated_at": "2026-12-26T19:52:24.309773+00:00",
  "scope": "shengbao-waylink:delivery_change",
  "scope_label": "盛包 · R7 改交期",
  "thresholds": {"min_history_cases": 1, "min_coverage_pct": 50.0},
  "summary": {"cases_total": 0, "cases_captured": 0, "cases_confirmed": 0, "cases_excluded": 0,
    "eval_cases_total": 0, "capabilities_total": 0, "shadow_decisions_total": 0,
    "active_capability": null, "latest_candidate": null},
  "effect": {"capability": null, "shadow_total": 0, "shadow_decided": 0, "agree": 0,
    "false_accept": 0, "over_restrict": 0, "pending_excluded": 0, "agreement_rate": null,
    "note": "上线后的影子判断与实际人工决定对照。"},
  "scopes": [], "cases": [], "eval_cases": [], "capabilities": [], "decisions": [],
  "caveats": ["捕获范围：已决定的审批。"]
}`

// evaluate 命中实测（features 原样回显，matched_rule 有值）。
const probeLearningEvaluate = `{
  "scope": "shengbao-waylink:delivery_change",
  "scope_label": "盛包 · R7 改交期",
  "features": {"rule_id": "R7", "mode_class": "factory_direct", "delay_bucket": "8d+"},
  "signature": "R7|factory_direct|delay:8d+",
  "signature_label": "R7 · 工厂直发 · 改期8天以上",
  "decision": "reject", "decision_label": "驳回",
  "matched_rule": {"signature": "R7|factory_direct|delay:8d+",
    "signature_label": "R7 · 工厂直发 · 改期8天以上",
    "when": {"rule_id": "R7", "mode_class": "factory_direct", "delay_bucket": "8d+"},
    "then": "reject", "then_label": "驳回", "support": 1,
    "case_ids": ["COC-62F29D8D7B9644FD"], "eval_case_ids": ["BEV-F04913753AD3462F"]},
  "capability": {"id": "LCP-D4666284F4D74C01", "name": "shengbao.change_order_decide",
    "version": "1.1.0", "status": "active", "status_label": "已受控上线", "auto_handle": false},
  "shadow": true, "auto_handled": false,
  "reason": "命中 shengbao.change_order_decide@1.1.0 规则 → 驳回"
}`

// 未覆盖情形实测：matched_rule 为 null，decision=manual（不编命中规则）。
const probeLearningEvaluateUncovered = `{
  "scope": "shengbao-waylink:delivery_change",
  "features": {"rule_id": "R9", "mode_class": "unknown", "delay_bucket": "999d"},
  "signature": "R9|unknown|delay:999d",
  "decision": "manual", "decision_label": "转人工", "matched_rule": null,
  "capability": null, "shadow": true, "auto_handled": false,
  "reason": "当前能力 1.1.0 未覆盖该情形，转人工"
}`

func mustOverview(t *testing.T, raw string) *cosLearningOverview {
	t.Helper()
	var ov cosLearningOverview
	if err := json.Unmarshal([]byte(raw), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	return &ov
}

// 字段语义：effect 一致率、scope 行数据、测试案例 features 原类型。
func TestCosLearningOverviewDecode(t *testing.T) {
	ov := mustOverview(t, probeLearningOverview)
	if ov.Effect.Capability == nil || ov.Effect.AgreementRate == nil || *ov.Effect.AgreementRate != 1.0 {
		t.Fatalf("effect 应有生效能力与 100%% 一致率：%+v", ov.Effect)
	}
	if ov.Effect.ShadowTotal != 1 || ov.Effect.Agree != 1 || ov.Effect.FalseAccept != 0 {
		t.Fatalf("effect 计数：%+v", ov.Effect)
	}
	if len(ov.Scopes) != 2 || ov.Scopes[0].Key != "shengbao-waylink:delivery_change" {
		t.Fatalf("scopes: %+v", ov.Scopes)
	}
	sc0 := ov.Scopes[0]
	if sc0.CasesTotal != 4 || sc0.CasesCaptured != 2 || sc0.EvalCasesTotal != 2 || sc0.ShadowDecisionsTotal != 1 {
		t.Fatalf("scope 计数：%+v", sc0)
	}
	if sc0.ActiveCapability == nil || sc0.ActiveCapability.Replay == nil || sc0.ActiveCapability.Replay.History == nil {
		t.Fatalf("active 能力应带回放：%+v", sc0.ActiveCapability)
	}
	// 真值回归：顶层 capabilities[].scope 是对象（2026-12-27 盛包真机实测
	// json:cannot unmarshal object into ...capabilities.0.scope 炸掉整个 overview），
	// 必须能解且内容保留；而 scopes/effect/summary 里的 capability.scope 是字符串，也照旧能解。
	if len(ov.Capabilities) != 1 || !strings.Contains(string(ov.Capabilities[0].Scope), "delivery_change") {
		t.Fatalf("顶层 capabilities[0].scope 应为对象且保留内容：%s", ov.Capabilities[0].Scope)
	}
	if string(ov.Scopes[0].ActiveCapability.Scope) != `"shengbao-waylink:delivery_change"` {
		t.Fatalf("scopes[0] 能力 scope 应为字符串形状：%s", ov.Scopes[0].ActiveCapability.Scope)
	}
	if h := sc0.ActiveCapability.Replay.History; h.AccuracyPct != 100.0 || h.AutoCoveragePct != 66.7 || h.Total != 3 {
		t.Fatalf("回放分：%+v", h)
	}
	// 草稿场景：没有生效能力，候选是 draft 且 replay=null（没回放过，不是 0）
	sc1 := ov.Scopes[1]
	if sc1.ActiveCapability != nil || sc1.LatestCandidate == nil || sc1.LatestCandidate.Replay != nil {
		t.Fatalf("草稿场景形状：%+v", sc1)
	}
	if len(ov.EvalCases) != 1 {
		t.Fatalf("eval_cases: %d", len(ov.EvalCases))
	}
	f := ov.EvalCases[0].Features
	if len(f) != 3 || f["rule_id"] != "R7" || f["delay_bucket"] != "8d+" {
		t.Fatalf("features 应原样保留：%+v", f)
	}
	if len(ov.Caveats) != 3 {
		t.Fatalf("caveats: %d", len(ov.Caveats))
	}
	if ov.CaseStatusLabels["captured"] != "待确认" {
		t.Fatalf("状态字典：%+v", ov.CaseStatusLabels)
	}
}

// 空态口径：平台级端点，非盛包租户 200 空壳 → 「还没有学习案例」，
// 且不得出现「换租户」引导（没有 404 分支）。
func TestCosLearningEmptyStateHasNoTenantHint(t *testing.T) {
	ov := mustOverview(t, probeLearningEmpty)
	if len(ov.Scopes) != 0 {
		t.Fatalf("空壳租户 scopes 应为空：%+v", ov.Scopes)
	}
	if ov.Effect.Capability != nil || ov.Effect.AgreementRate != nil {
		t.Fatalf("无能力时一致率应为 null（不编 0）：%+v", ov.Effect)
	}
	if !strings.Contains(cosLearningEmptyText, "还没有学习案例") {
		t.Fatalf("空态文案：%q", cosLearningEmptyText)
	}
	if strings.Contains(cosLearningEmptyText, "换租户") || strings.Contains(cosLearningEmptyText, "盛包") {
		t.Fatalf("平台级端点不得有换租户引导：%q", cosLearningEmptyText)
	}
	if got := cosLearningAgreementHead(ov); got != cosLearningNoActive {
		t.Fatalf("hero 应说尚无受控上线能力，实得 %q", got)
	}
	// nil overview（还没拉到）同样不编数
	if got := cosLearningAgreementHead(nil); got != cosLearningNoActive {
		t.Fatalf("nil 应有同样口径，实得 %q", got)
	}
	// 真值回归：agreement_rate 是 0..1 比率（1.0=100%），展示必须 ×100
	//（2026-12-27 盛包真机实测曾把 1/1 条一致显示成 1.0%）。
	if got := cosLearningAgreementHead(mustOverview(t, probeLearningOverview)); !strings.Contains(got, "影子一致率 100.0%") {
		t.Fatalf("一致率应显示 100.0%%，实得 %q", got)
	}
}

// scope 列表行：有回放的写分数，没回放的如实写「未回放」（不编 0%）。
func TestCosLearningScopeLine(t *testing.T) {
	ov := mustOverview(t, probeLearningOverview)
	line0 := cosLearningScopeLine(ov.Scopes[0])
	for _, want := range []string{"案例 4", "捕获 2", "转测试集 2", "shengbao.change_order_decide@1.1.0",
		"已受控上线", "回放 100.0%", "覆盖 66.7%", "影子判断 1"} {
		if !strings.Contains(line0, want) {
			t.Fatalf("行 %q 缺 %q", line0, want)
		}
	}
	line1 := cosLearningScopeLine(ov.Scopes[1])
	if !strings.Contains(line1, "未回放") || !strings.Contains(line1, "草稿（未上线）") {
		t.Fatalf("草稿行应说未回放：%q", line1)
	}
	if strings.Contains(line1, "0.0%") {
		t.Fatalf("没回放不得写 0%%：%q", line1)
	}
	// 无能力场景也不许 panic
	empty := cosLearningScopeLine(cosLearningScope{Key: "x", Label: "x"})
	if !strings.Contains(empty, "无能力") {
		t.Fatalf("无能力行：%q", empty)
	}
}

// 试算输入：只取该场景 eval_cases[0].features；没有测试集 → nil（视图显示
// 「无测试集，不能试算」，不发请求）。
func TestCosLearningTrialFeaturesByScope(t *testing.T) {
	ov := mustOverview(t, probeLearningOverview)
	ec := cosLearningTrialCase(ov, "shengbao-waylink:delivery_change")
	if ec == nil || len(ec.Features) != 3 || ec.Features["rule_id"] != "R7" {
		t.Fatalf("应取到该场景第一条测试案例的特征：%+v", ec)
	}
	if got := cosLearningFeaturesText(ec.Features); got != "delay_bucket=8d+ · mode_class=factory_direct · rule_id=R7" {
		t.Fatalf("特征展示应按 key 排序：%q", got)
	}
	if cosLearningTrialCase(ov, "shengbao-waylink:purge") != nil {
		t.Fatal("没有测试集的场景不该编出案例")
	}
	if cosLearningTrialCase(nil, "x") != nil {
		t.Fatal("nil overview 不该有案例")
	}
	if cosLearningNoEvalCase != "无测试集，不能试算" {
		t.Fatalf("空态文案：%q", cosLearningNoEvalCase)
	}
}

// 422 如实：features 空 → LEARNING_FEATURES_INVALID 的 code+detail 原样进 error；
// 空 features 客户端先挡（服务端必 422）。
func TestCosLearningEvaluateErrorVerbatim(t *testing.T) {
	body := []byte(`{"type":"about:blank","title":"Invalid features","status":422,` +
		`"code":"LEARNING_FEATURES_INVALID",` +
		`"detail":"features 必须是非空对象：键为特征名、值为字符串/数字/布尔（嵌套对象请先拍平）。","request_id":"92f3e7e"}`)
	err := cosLearningError("只读试算", 422, body)
	if err == nil {
		t.Fatal("422 必须报错")
	}
	for _, want := range []string{"422", "LEARNING_FEATURES_INVALID", "features 必须是非空对象"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误 %q 缺 %q", err.Error(), want)
		}
	}
	// scope 非法同样如实
	err = cosLearningError("只读试算", 422, []byte(`{"code":"LEARNING_SCOPE_INVALID","detail":"scope 只能是 1–120 位字母/数字/下划线/点/冒号/短横线。"}`))
	if !strings.Contains(err.Error(), "LEARNING_SCOPE_INVALID") {
		t.Fatalf("scope 422：%v", err)
	}
	// 无 detail 时也不编内容
	if got := cosLearningError("学习闭环拉取", 500, []byte(`{}`)); got.Error() != "学习闭环拉取失败（HTTP 500）" {
		t.Fatalf("无 detail：%q", got.Error())
	}
	// 客户端空 features 守卫（不发请求，文案与视图一致）
	c := &cosClient{}
	if _, err := c.cosLearningEvaluate("x", map[string]any{}); err == nil {
		t.Fatal("空 features 应被客户端挡住")
	} else if !strings.Contains(err.Error(), cosLearningNoEvalCase) {
		t.Fatalf("空 features 文案：%v", err)
	}
}

// evaluate 响应：命中展示 decision_label/命中规则；未覆盖 matched_rule=null → 不编规则。
func TestCosLearningEvaluateResultDecode(t *testing.T) {
	var hit cosEvaluateResult
	if err := json.Unmarshal([]byte(probeLearningEvaluate), &hit); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if hit.DecisionLabel != "驳回" || hit.MatchedRule == nil || hit.MatchedRule.Support != 1 {
		t.Fatalf("命中形状：%+v", hit)
	}
	if !hit.Shadow || hit.AutoHandled {
		t.Fatal("只读试算恒 shadow:true / auto_handled:false")
	}
	if hit.Capability == nil || hit.Capability.Version != "1.1.0" {
		t.Fatalf("能力：%+v", hit.Capability)
	}
	var miss cosEvaluateResult
	if err := json.Unmarshal([]byte(probeLearningEvaluateUncovered), &miss); err != nil {
		t.Fatalf("decode uncovered: %v", err)
	}
	if miss.Decision != "manual" || miss.MatchedRule != nil || miss.Capability != nil {
		t.Fatalf("未覆盖形状：%+v", miss)
	}
}

// 刷新/换租户后旧试算不作数：单例清状态、同租户不重复起请求的判定形状
// （用状态机字段验证，不起网络）。
func TestCosLearningStateGating(t *testing.T) {
	coslearningSt = &coslearningState{
		tenant: "TEN-39A1D2B883C44122",
		data:   mustOverview(t, probeLearningOverview),
		trial: &cosLearningTrial{
			Scope: "shengbao-waylink:delivery_change", ScopeLabel: "盛包 · R7 改交期",
			Features: map[string]any{"rule_id": "R7"},
			Result:   &cosEvaluateResult{DecisionLabel: "驳回"},
		},
	}
	st := coslearningGetState()
	// 数据已在手且租户一致 → ensure 不重拉
	sameTenant := st.data != nil && st.err == "" && st.tenant == "TEN-39A1D2B883C44122"
	// 换租户 → 必须重拉，且旧试算清掉
	otherTenant := st.tenant != "TEN-22F63CC834B94DFF"
	if !sameTenant || !otherTenant {
		t.Fatalf("判脏逻辑坏：same=%v other=%v", sameTenant, otherTenant)
	}
	// 试算中不重复发（Running 时再点忽略）
	busy := st.trial != nil && st.trial.Running
	if busy {
		t.Fatal("样例不该是运行中")
	}
	st.trial.Running = true
	if !(st.trial != nil && st.trial.Running) {
		t.Fatal("Running 应可见")
	}
	// 试算失败（如 422）保留原文、清空结果
	st.trial.Running, st.trial.Err, st.trial.Result = false, "只读试算失败（HTTP 422 LEARNING_FEATURES_INVALID）：features 必须是非空对象。", nil
	if st.trial.Result != nil || !strings.Contains(st.trial.Err, "LEARNING_FEATURES_INVALID") {
		t.Fatalf("错误试算留存：%+v", st.trial)
	}
	coslearningSt = nil
}
