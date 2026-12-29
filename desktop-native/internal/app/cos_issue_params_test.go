package app

import (
	"strings"
	"testing"
)

func cosIssueParamsText(params []cosIssueParam) string {
	parts := make([]string, 0, len(params))
	for _, p := range params {
		parts = append(parts, p.Label+"="+p.Value)
	}
	return strings.Join(parts, "|")
}

// 用真实样例的 reason/status 验证关键参数抽取；解析不到就不出标签，绝不编数字。
func TestCosIssueParamsOfRealSamples(t *testing.T) {
	cases := []struct {
		name, rule, reason, status, want string
	}{
		{
			"R10 完整原因", "R10",
			"部分发货未发齐：计划 1 件，已拣 1 件，已发 0 件（1 个发货批次），尚差 1 件；需运营履约确认拆批/剩余发货", "",
			"计划=1 件|已拣=1 件|已发=0 件|尚差=1 件|发货批次=1 个",
		},
		{
			"R10 无批次", "R10", "计划 2 件，已拣 2 件，已发 1 件，尚差 1 件", "",
			"计划=2 件|已拣=2 件|已发=1 件|尚差=1 件",
		},
		{
			"R9 少拣", "R9",
			"官方异常 FE2118602616184844288（PICKING_SHORTAGE / PENDING_HANDLE）：5 件；少拣 5 件（应拣 5 / 实拣 0）；差异阶段 待通知；待人工处理 5 件（manual_handle_qty）", "SIGNED",
			"应拣=5 件|实拣=0 件|少拣=5 件|待人工=5 件",
		},
		{
			"R11 异常件数", "R11",
			"官方异常 FE2119084853470556160（SIGN_EXCEPTION / PENDING_HANDLE）：1 件", "SIGNED",
			"异常件数=1 件",
		},
		{
			"R15 原因优先", "R15", "送货 3 / 系统下单 4，表内差异 -1；备注：与小焦核实", "",
			"送货=3|系统下单=4|差异=-1",
		},
		{
			"R15 状态回落", "R15", "", "送货 3 / 系统下单 4，差异 -1",
			"送货=3|系统下单=4|差异=-1",
		},
		{
			"R14 状态", "R14", "", "缺：区域", "缺失字段=区域",
		},
		{
			"R14 原因回落", "R14", "本地档案字段缺 区域（已建档客户）", "", "缺失字段=区域",
		},
		{"R2", "R2", "", "SIGNED", "应收=0"},
		{"R4", "R4", "", "SHIPPED", "超期=超 30 天未签收"},
		{"R7", "R7", "", "SHIPPED", "超期=超 15 天"},
		{"R3", "R3", "", "PICKING", "超期=超 3 天未拣配"},
		{"R5", "R5", "", "SIGNED", "问题=缺客户名"},
		{"R8", "R8", "", "PICKING", "问题=父单明细状态不一致"},
		{"R1", "R1", "", "delete_candidate", "问题=源端已无/过期"},
		{"复合规则取第一个", "R10/R11", "计划 2 件，已拣 2 件，已发 0 件，尚差 2 件", "",
			"计划=2 件|已拣=2 件|已发=0 件|尚差=2 件"},
		{"未知规则空数据", "R99", "", "", ""},
	}
	for _, tc := range cases {
		got := cosIssueParamsOf(tc.rule, tc.reason, tc.status)
		if cosIssueParamsText(got) != tc.want {
			t.Fatalf("%s params = %s, want %s", tc.name, cosIssueParamsText(got), tc.want)
		}
	}
}

func TestCosRuleHasFlowAndPrimaryCode(t *testing.T) {
	for _, r := range []string{"R4", "R9", "R10", "R11", "R10/R11"} {
		if !cosRuleHasFlow(r) {
			t.Fatalf("%q should map to a workflow", r)
		}
	}
	for _, r := range []string{"R1", "R2", "R3", "R5", "R7", "R8", "R14", "R15"} {
		if cosRuleHasFlow(r) {
			t.Fatalf("%q has no default workflow and must not offer flow board", r)
		}
	}
	if got := cosPrimaryRuleCode("R10/R11"); got != "R10" {
		t.Fatalf("primary code = %q, want R10", got)
	}
	if got := cosPrimaryRuleCode("R4/备货"); got != "R4" {
		t.Fatalf("primary code = %q, want R4", got)
	}
}
