package app

// 工具第二层详情人话版：用真实的查订单返回形状（note/计数/by_status/samples/source）
// 锁住「运营先看到中文结果，不先看到 JSON」；原始 JSON 折叠后才出现且内容完整。

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosWBToolDetailHumanizesOrderResult(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "toolhuman-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	note := "只统计本租户 waylink 插件 status=active 的订单明细行（父单是汇总不在这里，数量口径用 " +
		"query_commitment_stats）。by_status/customer_count 与 total 同一筛选口径；" +
		"signed_count 仅 SIGNED；part_signed_count 单列 PART_SIGNED，不能合并称已签收。" +
		"samples 按 business_date 从早到晚；amount_cents 是分，amount_yuan 是元（分÷100，回答金额用 amount_yuan）。"
	result := `{
		"total": 1, "active_order_total": 3, "filtered": true,
		"all_signed_count": 2, "all_part_signed_count": 1,
		"customer_count": 1, "all_customer_count": 2,
		"by_status": {"SIGNED": 1},
		"signed_count": 1, "part_signed_count": 0,
		"samples": [{"order_no": "2222778807334045-01", "customer": "某客户", "goods": "某商品",
			"fulfillment_status": "SIGNED", "business_date": "2026-12-30", "amount_yuan": 12.5}],
		"limit": 10, "source": "plugin_objects",
		"note": "` + note + `"
	}`
	msg := cosWorkChatMsg{
		RoleKey: wi.role, Role: "assistant", Text: "查到 1 单。",
		StartedAt: time.Now().UnixMilli(), WorkedSeconds: 2,
		Tools: []cosAIToolTrace{{Tool: "query_shengbao_orders", ResultChars: len(result), Result: result}},
		ToolCalls: []cosWBToolCall{{Tool: "query_shengbao_orders", Args: map[string]any{
			"q": "2222778807334045-01", "limit": float64(10),
		}, Chars: len(result), Result: result}},
	}
	wb.chat[wi.role] = []cosWorkChatMsg{msg}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Children(func() {
			(&App{}).cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
		})
	}, 900, 900)
	tt.Frame()
	if err := tt.Click("已核对 1 项数据"); err != nil {
		t.Fatalf("展开工具 run 失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("查订单"); err != nil {
		t.Fatalf("展开单条工具失败: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	flat := strings.ReplaceAll(texts, "\n", " ")
	for _, want := range []string{
		"查询条件", "搜索词", "“2222778807334045-01”", "最多返回", "10 条",
		"查询结果", "查到 1 条", "在单总数 3 单", "命中客户数 1 家", "全量客户数 2 家",
		"已签收 1 单", "部分签收 0 单", "全量已签收 2 单", "全量部分签收 1 单",
		"数据来源 平台同步的订单快照",
		"各履约状态", "已签收 1",
		"口径说明", "只统计本租户 waylink 插件 状态=有效 的订单明细行",
		"样例", "单号 2222778807334045-01", "客户：某客户", "商品：某商品",
		"履约状态：已签收", "业务日：2026-12-30", "金额：¥12.5",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("人话版详情缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 人话版默认不出现 JSON 字段名/花括号/原始工具名（这就是创始人截图里「还是代码啊」的地方）。
	for _, bad := range []string{
		"query_shengbao_orders", `"total"`, `"part_signed_count"`, `"samples"`, `"by_status"`,
		`"SIGNED"`, `"note"`, `"source"`, `"amount_yuan"`, `query_commitment_stats`,
		`status=active`, `{`, `}`,
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("人话版默认不应出现原始 JSON/工具名 %q\n--- texts ---\n%s", bad, texts)
		}
	}
	// 口径说明超长先折叠，可展开看全文。
	if !strings.Contains(texts, "展开说明") {
		t.Errorf("长口径说明应提供展开入口\n%s", texts)
	}
	if err := tt.Click("展开说明"); err != nil {
		t.Fatalf("展开说明失败: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "回答金额用 金额（元））。") {
		t.Errorf("展开说明后应看到完整口径\n%s", got)
	}
	// 原始数据折叠：默认不出现，点开才出现完整 JSON + 工具标识，可再收起。
	if err := tt.Click("查看原始数据"); err != nil {
		t.Fatalf("展开原始数据失败: %v", err)
	}
	tt.Frame()
	raw := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"工具标识：query_shengbao_orders", `"part_signed_count": 0`, `"samples": [`} {
		if !strings.Contains(raw, want) {
			t.Errorf("原始数据缺 %q\n--- texts ---\n%s", want, raw)
		}
	}
	if err := tt.Click("收起原始数据"); err != nil {
		t.Fatalf("收起原始数据失败: %v", err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "\n"); strings.Contains(got, `"part_signed_count"`) {
		t.Errorf("收起后不应还显示原始 JSON\n%s", got)
	}
}
