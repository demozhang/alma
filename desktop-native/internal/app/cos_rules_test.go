package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCosDecodeBusinessRulesAndDetailRows(t *testing.T) {
	raw := `{"business_rules":{
		"version":"2026-12-27.1","business_day":"2026-12-29","can_manage":true,
		"rule_settings":{"updated_at":"2026-12-28T05:07:54Z","updated_by":"USR-1","note":"按1129配置"},
		"rules":[{
			"id":"R4","module":"订单履约","title":"发货后长期未签收",
			"status_condition":"fulfillment_status = SHIPPED",
			"time_condition":"business_date 距业务今天 > 30 天",
			"split_condition":"shipped_at 有值",
			"owner":"运营履约","default_owner":"运营+司机","owner_user_id":"USR-9",
			"action":"催签收","exception":"已签收不命中","basis":"纪要 5.2",
			"threshold_days":30,"default_threshold_days":30,"threshold_label":"阈值待确认",
			"fields":["fulfillment_status","business_date"],"enabled":false,
			"workflow_id":"r4_sign","workflow_name":"R4 签收催办",
			"rule_version":"2026-12-27.1","hit_count":2,"hit_severity":"warn","hit_summary":"2 单超期"
		}]}}`
	br, err := cosDecodeBusinessRules([]byte(raw))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if br.Version != "2026-12-27.1" || br.BusinessDay != "2026-12-29" || !br.CanManage || len(br.Rules) != 1 {
		t.Fatalf("meta mismatch: %+v", br)
	}
	if br.RuleSettings == nil || !strings.Contains(br.RuleSettings.Note, "1129") {
		t.Fatalf("rule_settings not decoded: %+v", br.RuleSettings)
	}
	r := br.Rules[0]
	if cosRuleEnabled(r) {
		t.Fatal("enabled=false should be disabled")
	}
	if got := cosRuleOwnerText(r); got != "运营履约（默认 运营+司机）" {
		t.Fatalf("owner text = %q", got)
	}
	if got := cosRuleThresholdText(r); got != "30 天 · 阈值待确认" {
		t.Fatalf("threshold text = %q", got)
	}
	if _, ok := cosrulesFindRule(br.Rules, " r4 "); !ok {
		t.Fatal("case/space-insensitive find failed")
	}
	rows := cosRuleDetailRows(r)
	got := map[string]string{}
	for _, kv := range rows {
		got[kv.Label] = kv.Value
	}
	for k, want := range map[string]string{
		"状态条件": "fulfillment_status = SHIPPED",
		"时间条件": "business_date 距业务今天 > 30 天",
		"拆单条件": "shipped_at 有值",
		"动作":   "催签收",
		"异常处理": "已签收不命中",
		"负责人":  "运营履约（默认 运营+司机）",
		"负责账号": "USR-9",
		"预警阈值": "30 天 · 阈值待确认",
		"关联流程": "R4 签收催办",
		"触发字段": "fulfillment_status · business_date",
		"依据":   "纪要 5.2",
	} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	// 空字段不编造；未关联流程如实写「未关联流程」；默认阈值与当前不同才展示默认。
	empty := cosBusinessRule{ID: "R9"}
	if cosRuleEnabled(empty) != true {
		t.Error("nil enabled should default to enabled")
	}
	emptyRows := cosRuleDetailRows(empty)
	foundWF := false
	for _, kv := range emptyRows {
		if kv.Value == "" {
			t.Errorf("empty value emitted for %s", kv.Label)
		}
		if kv.Label == "关联流程" && kv.Value == "未关联流程" {
			foundWF = true
		}
	}
	if !foundWF {
		t.Error("workflow fallback row missing")
	}
	days, def := 10, 15
	different := cosBusinessRule{ThresholdDays: &days, DefaultThresholdDays: &def}
	if got := cosRuleThresholdText(different); got != "10 天 · 默认 15 天" {
		t.Errorf("threshold diff = %q", got)
	}
	// 确认 business_rules 缺失时明确报错，不静默当空。
	if _, err := cosDecodeBusinessRules([]byte(`{"alerts":[]}`)); err == nil {
		t.Error("missing business_rules should error")
	}
	// 规则字段可解码（防止 json tag 拼错）。
	var resp cosRulesResp
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || resp.BusinessRules == nil {
		t.Fatalf("resp unmarshal: %v", err)
	}
}
