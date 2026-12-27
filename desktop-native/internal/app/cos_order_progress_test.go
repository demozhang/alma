package app

// 订单下钻守卫：状态中文/语义色、前端规则筛（无服务端 rule 参数）、状态选项、query 转义。

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestCosFSLabel(t *testing.T) {
	cases := map[string]string{
		"PENDING": "待处理", "PENDING_PICK": "待拣货", "PICKING": "拣货中", "PICKED": "已拣货",
		"SHIPPED": "已发货", "SIGNED": "已签收", "PART_SIGNED": "部分签收", "CLOSED_MIXED": "混合闭环",
		"CANCELLED": "已取消", "TRANSFERRED": "已转后续履约", "": "—", "WEIRD": "WEIRD",
	}
	for in, want := range cases {
		if got := cosFSLabel(in); got != want {
			t.Fatalf("label(%q)=%q want %q", in, got, want)
		}
	}
}

func TestCosFSInk(t *testing.T) {
	p := theme.Light()
	if cosFSInk(p, "SIGNED") != cosIndGreen(p) || cosFSInk(p, "CANCELLED") != p.MutedForeground ||
		cosFSInk(p, "PENDING_PICK") != cvIndAmber(p) || cosFSInk(p, "PICKED") != p.Primary {
		t.Fatal("状态语义色映射不对")
	}
}

func TestCosOrderFilterRule(t *testing.T) {
	rows := []cosOrderRow{
		{ExternalID: "1", RuleHits: []cosOrderHit{{Rule: "R10", Severity: "warn"}}},
		{ExternalID: "2", RuleHits: []cosOrderHit{{Rule: "R4"}, {Rule: "R1"}}},
		{ExternalID: "3"},
	}
	got := cosOrderFilterRule(rows, "R4")
	if len(got) != 1 || got[0].ExternalID != "2" {
		t.Fatalf("按 rule_hits 前端筛失败：%v", got)
	}
	if len(cosOrderFilterRule(rows, "R1")) != 1 {
		t.Fatal("R1 命中 2 第二规则应筛出")
	}
	if len(cosOrderFilterRule(rows, "R9")) != 0 {
		t.Fatal("无命中应空")
	}
	if len(cosOrderFilterRule(rows, "")) != 3 {
		t.Fatal("空 rule 应全放行")
	}
}

func TestCosFSStatusLabel(t *testing.T) {
	if cosFSStatusLabel("") != "全部状态" || cosFSStatusLabel("SIGNED") != "已签收" ||
		cosFSStatusLabel("SHIPPED,DELIVERING,DELIVERED") != "已发货 / 在途" {
		t.Fatal("状态选项 label 不对")
	}
	if cosFSStatusLabel("XX") != "XX" {
		t.Fatal("未知 CSV 应原样")
	}
}

func TestURLQueryEscape(t *testing.T) {
	if got := urlQueryEscape("鲁B50301T"); got != "%E9%B2%81B50301T" {
		t.Fatalf("escape=%q", got)
	}
	if got := urlQueryEscape("a b/c"); got != "a%20b%2Fc" {
		t.Fatalf("escape=%q", got)
	}
}
