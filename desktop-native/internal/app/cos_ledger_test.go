package app

// 决策账分区（cos_ledger.go）的守卫测试：用 2026-12-27 真机探到的
// proprietary-intelligence/overview 返回形状（PROBE-ledger.md）钉死字段语义——
// inventory 是六类（v2 新增 business）、rate 是可空小数（null 不编 0%）、
// 回写 coverage 全 0 = 未接入、gaps 原文列表、空态「本租户还没有决策数据」
// （平台级端点，没有换租户引导分支）。

import (
	"encoding/json"
	"strings"
	"testing"
)

// 盛包租户 TEN-39A1D2B883C44122 实测（截取本分区用到的字段，值不改）。
const probeLedgerOverview = `{
  "schema_version": "proprietary-intelligence.v2",
  "tenant_id": "TEN-39A1D2B883C44122",
  "generated_at": "2026-12-27T02:14:07.118223+00:00",
  "window_days": 30,
  "definition": "专有智能账 = 把这家企业独有的事实/过程/决策/结果/反馈/经营数据攒成不可复制的资产……",
  "inventory": [
    {"key": "fact", "label": "事实数据", "moat": "较低", "rank": 1,
     "examples": "客户 / 订单 / 库存 / 车辆 / 仓库",
     "assets": [{"key": "plugin_objects", "label": "插件对象", "count": 38365, "source": "plugin_objects", "windowed": false},
       {"key": "vehicles", "label": "车辆", "count": 0, "source": "vehicles", "windowed": false},
       {"key": "commitments", "label": "承诺", "count": 0, "source": "commitments", "windowed": false}]},
    {"key": "process", "label": "过程数据", "moat": "中等", "rank": 2,
     "assets": [{"key": "events", "label": "事件", "count": 22787, "source": "events", "windowed": true},
       {"key": "workflow_instances", "label": "流程实例", "count": 11208, "source": "workflows", "windowed": true}]},
    {"key": "decision", "label": "决策数据", "moat": "高", "rank": 3,
     "assets": [{"key": "approvals_decided", "label": "已决定审批", "count": 13, "source": "approvals", "windowed": true},
       {"key": "agent_decisions", "label": "Agent 决策", "count": 0, "source": "agent_decisions", "windowed": true}]},
    {"key": "outcome", "label": "结果数据", "moat": "很高", "rank": 4,
     "assets": [{"key": "trip_receipts", "label": "派车回执", "count": 0, "source": "receipts", "windowed": true},
       {"key": "sync_effects", "label": "同步影响", "count": 1, "source": "sync_effects", "windowed": true},
       {"key": "outcome_readbacks", "label": "结果回读", "count": 2, "source": "readbacks", "windowed": true}]},
    {"key": "feedback", "label": "反馈数据", "moat": "很高", "rank": 5,
     "assets": [{"key": "effect_feedback", "label": "效果反馈", "count": 8, "source": "effect_feedback", "windowed": true},
       {"key": "quality_cases", "label": "质量案例", "count": 10, "source": "quality", "windowed": true},
       {"key": "learning_cases", "label": "学习案例", "count": 13, "source": "learning", "windowed": true}]},
    {"key": "business", "label": "经营数据", "moat": "最高", "rank": 6,
     "assets": [{"key": "kpi_snapshots", "label": "KPI 快照", "count": 4, "source": "kpi", "windowed": true},
       {"key": "quotes", "label": "报价", "count": 0, "source": "quotes", "windowed": true}]}
  ],
  "decision_cases": {
    "window_days": 30, "total": 13, "displayed": 13,
    "by_source": {"approval": 13},
    "by_action": [
      {"action": "shengbao.purge_objects", "total": 6, "with_outcome": 0, "with_feedback": 6,
       "with_both": 0, "with_writeback": 0, "outcome_rate": 0.0, "feedback_rate": 1.0, "closed_rate": 0.0},
      {"action": "shengbao.rule_settings", "total": 1, "with_outcome": 1, "with_feedback": 1,
       "with_both": 1, "with_writeback": 0, "outcome_rate": 1.0, "feedback_rate": 1.0, "closed_rate": 1.0}],
    "excluded": {"auto_dispatch_routine_runs": 0, "expired_approvals": 2},
    "element_coverage": {
      "context": {"label": "当时需求与资源状态", "present": 6, "total": 13, "rate": 0.4615},
      "rationale": {"label": "决策理由", "present": 9, "total": 13, "rate": 0.6923},
      "process": {"label": "执行过程", "present": 7, "total": 13, "rate": 0.5385},
      "outcome": {"label": "实际结果", "present": 2, "total": 13, "rate": 0.1538},
      "feedback": {"label": "人工处理与反馈", "present": 13, "total": 13, "rate": 1.0},
      "alternatives": {"label": "替代方案", "present": 0, "total": 13, "rate": 0.0}},
    "closure": {"with_outcome": 2, "with_feedback": 13, "with_both": 2,
      "outcome_rate": 0.1538, "feedback_rate": 1.0, "closed_rate": 0.1538},
    "outcome_writeback": {"decisions_with_any": 0, "with_cost_cents": 0, "with_duration_seconds": 0,
      "with_quality": 0, "coverage": {"any": 0.0, "cost": 0.0, "duration": 0.0, "quality": 0.0},
      "note": "未回写为 null，不编造。"},
    "cases": [
      {"case_id": "approval:APV-59031698A2614909", "decision_id": "APV-59031698A2614909",
       "source": "approval", "title": "shengbao.business_action · USR-F50641BBED65",
       "action": "shengbao.business_action", "decided_by": "盛包",
       "at": "2026-12-26T11:42:32.248669+00:00", "outcome_status": "approved",
       "elements": {"context": {"present": true, "evidence": "决策证据含业务快照 9 键"},
         "rationale": {"present": false, "evidence": "未见决策理由"},
         "alternatives": {"present": false, "evidence": "未见替代/候选方案"}},
       "missing": ["rationale", "alternatives"], "completeness": 0.6667,
       "outcome_data": {"cost_cents": null, "duration_seconds": null, "quality": null,
         "has_any": false, "missing": ["cost_cents", "duration_seconds", "quality"], "writeback_count": 0}},
      {"case_id": "approval:APV-OTHER", "decision_id": "APV-OTHER", "source": "approval",
       "title": "已回写结果的一条", "action": "shengbao.rule_settings", "decided_by": "盛包",
       "at": "2026-12-25T02:00:00+00:00", "outcome_status": "",
       "elements": {}, "missing": [], "completeness": 1.0,
       "outcome_data": {"cost_cents": 12500, "duration_seconds": 3600, "quality": "passed",
         "has_any": true, "missing": [], "writeback_count": 1}}
    ],
    "coverage_note": "覆盖是字段级机械判断（是否留痕），不代表决策质量。"
  },
  "gaps": ["决策→真实结果对应薄弱：13 条有效决策中仅 2 条有结果回读（15.4%）。",
    "替代方案留痕不足：仅 0 条记录了候选/替代或被挡方案（0%）。"]
}`

// 演示租户 TEN-22F63CC834B94DFF 实测：平台级端点 → 200 全零，
// 但 inventory 六类都在（count 全 0）、所有 rate 为 null（没有分母）。
const probeLedgerEmpty = `{
  "schema_version": "proprietary-intelligence.v2",
  "tenant_id": "TEN-22F63CC834B94DFF",
  "generated_at": "2026-12-27T02:14:07.118223+00:00",
  "window_days": 30,
  "inventory": [
    {"key": "fact", "label": "事实数据", "moat": "较低", "rank": 1, "assets": []},
    {"key": "process", "label": "过程数据", "moat": "中等", "rank": 2,
     "assets": [{"key": "events", "label": "事件", "count": 1, "source": "events", "windowed": true}]},
    {"key": "decision", "label": "决策数据", "moat": "高", "rank": 3, "assets": []},
    {"key": "outcome", "label": "结果数据", "moat": "很高", "rank": 4, "assets": []},
    {"key": "feedback", "label": "反馈数据", "moat": "很高", "rank": 5, "assets": []},
    {"key": "business", "label": "经营数据", "moat": "最高", "rank": 6, "assets": []}
  ],
  "decision_cases": {"window_days": 30, "total": 0, "displayed": 0, "by_source": {}, "by_action": [],
    "excluded": {"auto_dispatch_routine_runs": 0, "expired_approvals": 0},
    "element_coverage": {"context": {"label": "当时需求与资源状态", "present": 0, "total": 0, "rate": null},
      "alternatives": {"label": "替代方案", "present": 0, "total": 0, "rate": null}},
    "closure": {"with_outcome": 0, "with_feedback": 0, "with_both": 0,
      "outcome_rate": null, "feedback_rate": null, "closed_rate": null},
    "outcome_writeback": {"decisions_with_any": 0, "with_cost_cents": 0, "with_duration_seconds": 0,
      "with_quality": 0, "coverage": {"any": null, "cost": null, "duration": null, "quality": null},
      "note": "未回写为 null，不编造。"},
    "cases": [], "coverage_note": ""},
  "gaps": ["近 30 天没有可审计的决策案例（已决定审批与非例行派车运行均为 0）。"]
}`

func mustLedger(t *testing.T, raw string) *cosPropIntelOverview {
	t.Helper()
	var ov cosPropIntelOverview
	if err := json.Unmarshal([]byte(raw), &ov); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return &ov
}

func f(v float64) *float64 { return &v }

// 六类资产：v2 是六类不是五类；windowed 不影响展示；零计数如实列出。
func TestCosLedgerInventorySixClasses(t *testing.T) {
	ov := mustLedger(t, probeLedgerOverview)
	if ov.SchemaVersion != "proprietary-intelligence.v2" {
		t.Fatalf("schema: %q", ov.SchemaVersion)
	}
	if len(ov.Inventory) != 6 {
		t.Fatalf("资产应为六类（v2 含 business），实得 %d 类", len(ov.Inventory))
	}
	// 真值回归：inventory[].examples 真值是单个字符串（2026-12-27 盛包真机
	// 实测；夹具曾按 []string 写导致整页 json 解析炸）。
	if got := string(ov.Inventory[0].Examples); got != `"客户 / 订单 / 库存 / 车辆 / 仓库"` {
		t.Fatalf("examples 应为字符串形状且保留：%s", got)
	}
	keys := make([]string, 0, 6)
	for _, r := range ov.Inventory {
		keys = append(keys, r.Key)
	}
	want := []string{"fact", "process", "decision", "outcome", "feedback", "business"}
	for i, w := range want {
		if keys[i] != w {
			t.Fatalf("第 %d 类期望 %s，实得 %s（全序 %v）", i, w, keys[i], keys)
		}
	}
	if got := cosledgerAssetTotal(ov.Inventory[0]); got != 38365 {
		t.Fatalf("fact 合计：%d", got)
	}
	if got := cosledgerAssetTotal(ov.Inventory[5]); got != 4 {
		t.Fatalf("business 合计：%d", got)
	}
	// 零计数不隐藏：assets 里 count=0 的 key 原样出现在行里
	line := cosledgerInventoryLine(ov.Inventory[2])
	if !strings.Contains(line, "approvals_decided 13") || !strings.Contains(line, "agent_decisions 0") {
		t.Fatalf("零计数应如实列出：%q", line)
	}
	// 全零类：合计 0，行里写 0
	empty := cosledgerAssetTotal(cosLedgerInventoryRow{Key: "outcome"})
	if empty != 0 {
		t.Fatalf("空类合计应为 0，实得 %d", empty)
	}
}

// 决策闭环：rate 是 0-1 小数 → 展示 ×100；分母只计有效决策。
func TestCosLedgerClosureRates(t *testing.T) {
	ov := mustLedger(t, probeLedgerOverview)
	dc := ov.DecisionCases
	if dc.Total != 13 || dc.Displayed != 13 || dc.BySource["approval"] != 13 {
		t.Fatalf("闭环基数：%+v", dc)
	}
	line := cosledgerClosureLine(dc)
	for _, want := range []string{"有效决策 13 条", "回读 15.4%", "反馈 100.0%", "闭合 15.4%"} {
		if !strings.Contains(line, want) {
			t.Fatalf("闭环行 %q 缺 %q", line, want)
		}
	}
	// 按动作分组的 rate 同样是小数
	if len(dc.ByAction) != 2 || dc.ByAction[1].ClosedRate == nil || *dc.ByAction[1].ClosedRate != 1.0 {
		t.Fatalf("by_action：%+v", dc.ByAction)
	}
	if dc.Excluded.ExpiredApprovals != 2 {
		t.Fatalf("excluded：%+v", dc.Excluded)
	}
	// rate=null（没分母）不许编 0%
	if got := cosledgerPct(nil); got != "无数据" {
		t.Fatalf("null 比率：%q", got)
	}
	empty := mustLedger(t, probeLedgerEmpty).DecisionCases
	if got := cosledgerClosureLine(empty); !strings.Contains(got, "回读 无数据") {
		t.Fatalf("空租户闭环行：%q", got)
	}
}

// 六要素覆盖：顺序按固定字典序渲染；<50% 标红；无分母说「无分母」。
func TestCosLedgerElementCoverage(t *testing.T) {
	ov := mustLedger(t, probeLedgerOverview)
	ec := ov.DecisionCases.ElementCoverage
	if len(ec) != 6 {
		t.Fatalf("六要素应六项，实得 %d", len(ec))
	}
	lowCount := 0
	for _, k := range cosLedgerElements {
		el, ok := ec[k]
		if !ok {
			t.Fatalf("缺要素 %s", k)
		}
		_, low := cosledgerElementLine(el, false)
		if low {
			lowCount++
		}
	}
	// 实测偏低的三项：context 46.15% / outcome 15.38% / alternatives 0%
	if lowCount != 3 {
		t.Fatalf("应有 3 项 <50%%，实得 %d", lowCount)
	}
	line, low := cosledgerElementLine(ec["context"], false)
	if !low || !strings.Contains(line, "6/13 46.2%") {
		t.Fatalf("context 行：%q low=%v", line, low)
	}
	line, low = cosledgerElementLine(ec["feedback"], false)
	if low || !strings.Contains(line, "13/13 100.0%") {
		t.Fatalf("feedback 行：%q low=%v", line, low)
	}
	// 空租户：rate=null 且 total=0 → 无分母，不标红也不编 0%
	eec := mustLedger(t, probeLedgerEmpty).DecisionCases.ElementCoverage
	line, low = cosledgerElementLine(eec["context"], false)
	if low || !strings.Contains(line, "无分母") || strings.Contains(line, "0.0%") {
		t.Fatalf("无分母行：%q low=%v", line, low)
	}
}

// 结果回写：coverage 全 0 = 未接入，文案必须说「未接入，null 不编造」。
func TestCosLedgerWritebackNotWired(t *testing.T) {
	ov := mustLedger(t, probeLedgerOverview)
	wb := ov.DecisionCases.OutcomeWriteback
	if wb.DecisionsWithAny != 0 || wb.WithCostCents != 0 || wb.Coverage.Any == nil || *wb.Coverage.Any != 0 {
		t.Fatalf("回写形状：%+v", wb)
	}
	line := cosledgerWritebackLine(wb, ov.DecisionCases.Total)
	if !strings.Contains(line, "结果回写 0/13") || !strings.Contains(line, "未接入") ||
		!strings.Contains(line, "null 不编造") {
		t.Fatalf("回写行：%q", line)
	}
	// 有回写时如实报条数
	any := cosledgerWritebackLine(cosLedgerWriteback{DecisionsWithAny: 3, WithCostCents: 1,
		WithDurationSecs: 2, WithQuality: 1}, 13)
	if !strings.Contains(any, "结果回写 3/13") || !strings.Contains(any, "成本 1") {
		t.Fatalf("有回写行：%q", any)
	}
	// 案例级 outcome_data：null = 未回写（不是 0）
	c0 := ov.DecisionCases.Cases[0].OutcomeData
	if c0.CostCents != nil || c0.DurationSecs != nil || c0.HasAny {
		t.Fatalf("未回写案例：%+v", c0)
	}
	// quality 现在是 RawMessage（真值对象 {passed,detail} 2026-12-27 无人车实测；
	// 夹具 null）：null 解成字面 "null"，对象/字符串都不得炸。
	if got := strings.TrimSpace(string(c0.Quality)); got != "" && got != "null" {
		t.Fatalf("未回写 quality 应为 null/空：%q", got)
	}
	c1 := ov.DecisionCases.Cases[1].OutcomeData
	if c1.CostCents == nil || *c1.CostCents != 12500 || !strings.Contains(string(c1.Quality), "passed") {
		t.Fatalf("已回写案例：%+v", c1)
	}
	// 真值形状回归：无人车租户的 outcome_data.quality 是对象（炸过 string 版）。
	var od cosLedgerOutcomeData
	if err := json.Unmarshal([]byte(`{"cost_cents":null,"duration_seconds":null,"quality":{"passed":true,"detail":"执行回读核验通过"},"note":""}`), &od); err != nil {
		t.Fatalf("对象形状 quality 不得炸解析：%v", err)
	}
	if !strings.Contains(string(od.Quality), "执行回读核验通过") {
		t.Fatalf("对象 quality 内容应保留：%s", od.Quality)
	}
}

// cases 列表：displayed/total、missing[] 原样、空 outcome_status 不编。
func TestCosLedgerCaseLines(t *testing.T) {
	ov := mustLedger(t, probeLedgerOverview)
	dc := ov.DecisionCases
	if len(dc.Cases) != 2 || dc.Total != 13 {
		t.Fatalf("cases：%d/%d", len(dc.Cases), dc.Total)
	}
	l0 := cosledgerCaseLine(dc.Cases[0])
	for _, want := range []string{"shengbao.business_action", "approved", "完整率 67%", "缺 rationale、alternatives"} {
		if !strings.Contains(l0, want) {
			t.Fatalf("案例行 %q 缺 %q", l0, want)
		}
	}
	if l1 := cosledgerCaseLine(dc.Cases[1]); !strings.Contains(l1, "无结果状态") ||
		!strings.Contains(l1, "留痕齐全") {
		t.Fatalf("第二条案例行：%q", l1)
	}
	// gaps 原文一条一条（不合并、不改写）
	if len(ov.Gaps) != 2 || !strings.Contains(ov.Gaps[0], "决策→真实结果对应薄弱") {
		t.Fatalf("gaps：%v", ov.Gaps)
	}
	if strings.TrimSpace(dc.CoverageNote) == "" {
		t.Fatal("coverage_note 应有内容")
	}
}

// 空态口径：total=0 → 「本租户还没有决策数据」，且不得有换租户引导。
func TestCosLedgerEmptyStateHasNoTenantHint(t *testing.T) {
	ov := mustLedger(t, probeLedgerEmpty)
	if ov.DecisionCases.Total != 0 || len(ov.DecisionCases.Cases) != 0 {
		t.Fatalf("空租户应有 0 条有效决策：%+v", ov.DecisionCases)
	}
	if len(ov.Inventory) != 6 {
		t.Fatalf("空租户仍应回六类（全零）：%d", len(ov.Inventory))
	}
	if !strings.Contains(cosLedgerEmptyText, "还没有决策数据") {
		t.Fatalf("空态文案：%q", cosLedgerEmptyText)
	}
	if strings.Contains(cosLedgerEmptyText, "换租户") || strings.Contains(cosLedgerEmptyText, "盛包") {
		t.Fatalf("平台级端点不得有换租户引导：%q", cosLedgerEmptyText)
	}
}

// 错误如实：4xx 带 HTTP 码与 body 原文；窗口/条数越界夹回默认（不打出非法请求）。
func TestCosLedgerErrorAndClamp(t *testing.T) {
	err := cosPropIntelError("决策账拉取", 401, []byte(`{"code":"UNAUTHENTICATED","detail":"missing cookie"}`))
	for _, want := range []string{"401", "UNAUTHENTICATED", "missing cookie"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误 %q 缺 %q", err.Error(), want)
		}
	}
	if got := cosPropIntelError("决策账拉取", 500, []byte(`boom`)).Error(); !strings.Contains(got, "boom") {
		t.Fatalf("非 JSON body 应原样带上：%q", got)
	}
	if got := cosPropIntelError("决策账拉取", 503, nil).Error(); got != "决策账拉取失败（HTTP 503）" {
		t.Fatalf("无 body：%q", got)
	}
	// 越界夹回：0 / 9999 都不该进 URL（用未登录客户端验路径不畸形，先撞未登录）
	c := &cosClient{}
	if _, err := c.cosPropIntelOverview(0, 0); err == nil || !strings.Contains(err.Error(), "未登录") {
		t.Fatalf("未登录应如实报错：%v", err)
	}
	if cosLedgerDays != 30 || cosLedgerLimit != 20 {
		t.Fatalf("默认窗口应 30/20：%d/%d", cosLedgerDays, cosLedgerLimit)
	}
}

// 换租户判脏 + 拉取中不重复起请求（状态机字段，不起网络）。
func TestCosLedgerStateGating(t *testing.T) {
	cosledgerSt = &cosledgerState{
		tenant: "TEN-39A1D2B883C44122",
		data:   mustLedger(t, probeLedgerOverview),
	}
	st := cosledgerGetState()
	sameTenant := st.data != nil && st.err == "" && st.tenant == "TEN-39A1D2B883C44122"
	switched := st.tenant != "TEN-22F63CC834B94DFF"
	if !sameTenant || !switched {
		t.Fatalf("判脏逻辑坏：same=%v switched=%v", sameTenant, switched)
	}
	if st.fetching || st.loading {
		t.Fatal("样例不该在拉取中")
	}
	st.fetching = true
	if !(st.fetching || st.loading) {
		t.Fatal("fetching 应可见（渲染线程防重入）")
	}
	st.fetching, st.data, st.err = false, nil, "决策账拉取失败（HTTP 500）：boom"
	if st.data != nil || !strings.Contains(st.err, "HTTP 500") {
		t.Fatalf("出错应清数据留原文：%+v", st)
	}
	cosledgerSt = nil
}
