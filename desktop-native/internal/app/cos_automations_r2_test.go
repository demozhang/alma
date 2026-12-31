package app

// 2026-12-31 Orca 第二轮第 1 批：自动化规则表单只展示真实生效的 rate_limit；
// condition / output 后端当前不评估，不再给可填输入（避免“填了以为生效”），旧值保存时原样保留。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosAutomationFormHidesInactiveConditionOutput(t *testing.T) {
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "au2-"}
	st := &cosAutomationsState{
		tenant:   "TEN-X",
		formOpen: true,
		form: cosAutomationForm{
			editingID: "ARL-1", Name: "规则", SourceType: "channel", SourceID: "C1",
			TriggerType: "keyword", Keyword: "加急", TaskType: "workflow.custom", Role: "operations",
			ConditionJSON: `{"max_amount_cents":1000}`, RateLimitJSON: `{"max_per_hour":10}`,
			OutputJSON: `{"channel":"wecom"}`, ApprovalRequired: true, Enabled: true,
		},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(1800).Children(func() {
			(&App{}).cosAutomationFormView(c, panel, themeLightForTest(), st)
		})
	}, 1220, 1820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"编辑自动化规则 ARL-1",
		"触发条件/输出配置当前不生效，已在表单中隐藏；编辑旧规则时已有值会原样保留。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("自动化表单缺少说明 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"触发条件（键值对象，默认空）", "输出配置（键值对象，默认空）"} {
		if strings.Contains(texts, gone) {
			t.Errorf("自动化表单不应再展示未生效字段的输入提示 %q\n%s", gone, texts)
		}
	}

	// 保存时已有 condition/output 不得被清空或改写（只隐藏输入，不丢旧配置）。
	f, body, err := cosAutomationValidate(st.form)
	if err != nil {
		t.Fatalf("旧规则应能通过校验: %v", err)
	}
	if f.ConditionJSON != `{"max_amount_cents":1000}` || f.OutputJSON != `{"channel":"wecom"}` {
		t.Fatalf("表单状态不应改写旧 condition/output: cond=%q out=%q", f.ConditionJSON, f.OutputJSON)
	}
	cond, _ := body["condition"].(map[string]any)
	out, _ := body["output"].(map[string]any)
	rl, _ := body["rate_limit"].(map[string]any)
	if cond["max_amount_cents"] != float64(1000) {
		t.Errorf("保存 body 应保留旧 condition: %+v", body["condition"])
	}
	if out["channel"] != "wecom" {
		t.Errorf("保存 body 应保留旧 output: %+v", body["output"])
	}
	if rl["max_per_hour"] != float64(10) {
		t.Errorf("保存 body 应保留 rate_limit: %+v", body["rate_limit"])
	}
}
