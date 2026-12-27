package app

// 「建议调整」规则提案守卫：改成什么 → 结构化 rule（阈值/负责人）、payload 组装。

import (
	"strings"
	"testing"
)

func TestCosRuleSuggestionRule(t *testing.T) {
	// R4 可改阈值：纯数字 → threshold_days（int）
	r, err := cosRuleSuggestionRule("R4", "30")
	if err != nil || r["id"] != "R4" || r["threshold_days"] != 30 {
		t.Fatalf("R4 阈值：%v err=%v", r, err)
	}
	// 非阈值可改规则（R1）填数字 → 如实拒绝不猜
	if _, err := cosRuleSuggestionRule("R1", "30"); err == nil || !strings.Contains(err.Error(), "R3/R4/R7") {
		t.Fatalf("R1 阈值应拒：%v", err)
	}
	// 越界阈值
	if _, err := cosRuleSuggestionRule("R4", "0"); err == nil {
		t.Fatal("0 天应拒")
	}
	if _, err := cosRuleSuggestionRule("R4", "999"); err == nil {
		t.Fatal("999 天应拒")
	}
	// 非数字 → 负责人（去「负责人：」前缀）
	r, err = cosRuleSuggestionRule("R1", "负责人：数据运维")
	if err != nil || r["owner"] != "数据运维" || r["id"] != "R1" {
		t.Fatalf("负责人：%v err=%v", r, err)
	}
	if _, has := r["threshold_days"]; has {
		t.Fatal("负责人提案不该带 threshold_days")
	}
	// 空文本 → 拒
	if _, err := cosRuleSuggestionRule("R4", "  "); err == nil {
		t.Fatal("空改成什么应拒")
	}
}

func TestCosRuleProposalPayload(t *testing.T) {
	body, err := cosRuleProposalPayload("R4", "30", "超期口径太松，连续一周误报")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	rules, ok := body["rules"].([]map[string]any)
	if !ok || len(rules) != 1 || rules[0]["id"] != "R4" || rules[0]["threshold_days"] != 30 {
		t.Fatalf("rules 结构不对：%v", body["rules"])
	}
	if body["reason"] != "超期口径太松，连续一周误报" {
		t.Fatalf("reason 不对：%v", body["reason"])
	}
	// 理由空 → 拒（后端 INVALID_RULE_PROPOSAL 的口径，前端先拦）
	if _, err := cosRuleProposalPayload("R4", "30", "  "); err == nil {
		t.Fatal("空理由应拒")
	}
	// 理由超 500 字 → 拒
	if _, err := cosRuleProposalPayload("R4", "30", strings.Repeat("字", 501)); err == nil {
		t.Fatal("超长理由应拒")
	}
}
