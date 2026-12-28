package app

import (
	"strings"
	"testing"
)

func TestCosReorderSentence(t *testing.T) {
	// 与 Web 控制台「生成下单语句」同格式（slack.html openRightShengbaoOrderDraft）。
	got := cosReorderSentence("一楼一", "【一楼一】北京专属链接【WL】", "1", "2026-12-28",
		"熊瑞", "13800000000", "北京市朝阳区…")
	want := "下单：客户「一楼一」，商品「【一楼一】北京专属链接【WL】」，数量 1，交货 2026-12-28，收货：熊瑞 / 13800000000 / 北京市朝阳区…。"
	if got != want {
		t.Fatalf("sentence mismatch:\n got %q\nwant %q", got, want)
	}
	// 无日期/无收货：不拼空段，不编。
	got = cosReorderSentence("甲", "乙", "", "", "", "", "")
	if got != "下单：客户「甲」，商品「乙」，数量 1。" {
		t.Fatalf("minimal sentence = %q", got)
	}
}

func TestCosQuantityText(t *testing.T) {
	cases := map[any]string{float64(3): "3", float64(10000): "10000", float64(1.5): "1.5", "5": "5", nil: ""}
	for in, want := range cases {
		if got := cosQuantityText(in); got != want {
			t.Fatalf("cosQuantityText(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestCosStrField(t *testing.T) {
	m := map[string]any{"a": " x ", "b": float64(1)}
	if cosStrField(m, "a") != "x" {
		t.Fatal("string field trim")
	}
	if cosStrField(m, "b") != "" || cosStrField(nil, "a") != "" {
		t.Fatal("non-string/missing must be empty")
	}
}

func TestCosBoardMineMatch(t *testing.T) {
	oa := &cosBoardOwnerAcct{ID: "USR-1", Email: "shengbao-ops@cos.local"}
	in := cosBoardInstance{OwnerAccount: oa}
	if !cosBoardMineMatch(in, "USR-1", "") {
		t.Fatal("owner id match must be mine")
	}
	if !cosBoardMineMatch(in, "", "shengbao-ops@cos.local") {
		t.Fatal("email match must be mine")
	}
	if cosBoardMineMatch(in, "USR-2", "other@cos.local") {
		t.Fatal("other account must not match")
	}
	if cosBoardMineMatch(cosBoardInstance{}, "USR-1", "x@y") {
		t.Fatal("missing owner_account must not match (don't guess)")
	}
}

func TestCosAlertMention(t *testing.T) {
	got := cosAlertMentionRole("仓管/运营履约")
	if len(got) != 2 || got[0] != "盛包仓管" || got[1] != "盛包运营履约" {
		t.Fatalf("role map wrong: %v", got)
	}
	d := cosAlertMentionDraft(cosAlertRule{Rule: "R4", Title: "发货后长期未签收", Count: 3241, Owner: "运营履约"})
	if !strings.HasPrefix(d, "@盛包运营履约 请跟进：R4 发货后长期未签收 · 命中 3241 条") {
		t.Fatalf("draft = %q", d)
	}
	if d := cosAlertMentionDraft(cosAlertRule{Rule: "R6", Title: "x", Count: 1, Owner: ""}); strings.HasPrefix(d, "@") {
		t.Fatalf("no owner must not @ anyone: %q", d)
	}
}

func TestCosWbVerdictApprove(t *testing.T) {
	for _, v := range []string{"建议：批准", "建议：通过", "验收", "同意"} {
		if !cosWbVerdictApprove(v) {
			t.Fatalf("%q should be approve-direction", v)
		}
	}
	for _, v := range []string{"建议：驳回", "驳回", "需核对", "", "催"} {
		if cosWbVerdictApprove(v) {
			t.Fatalf("%q must not be auto-approve", v)
		}
	}
}
