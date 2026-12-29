package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// R5 缺客户名：平台没有源端补名接口。催办必须找盛包数据运维，且必须用源单号，
// 不能再用内部行号 @盛包仓管（用户截图：卡片 2187…-01、草稿却写单号 925）。
func TestCosBoardMentionDraftR5UsesSourceOrderAndDataOps(t *testing.T) {
	in := cosBoardInstance{
		RuleID: "R5", WorkflowID: "r5_customer_fix", WorkflowName: "R5 缺客户名补录流程",
		ObjectID: "925", Order: &cosBoardOrderBrief{OrderNo: "2187949303009118-01"},
		CurrentStepName: "运营核对并补客户名",
	}
	if got := cosBoardSubject(in); got != "2187949303009118-01" {
		t.Fatalf("subject = %q, want source order no", got)
	}
	got := cosBoardMentionDraft(in)
	want := "@盛包数据运维 请跟进：R5 缺客户名补录流程 · 单号 2187949303009118-01（请在源端 WayLink 补齐客户名；平台无补录接口） —— 承诺 OS 流程看板"
	if got != want {
		t.Fatalf("R5 draft = %q\nwant %q", got, want)
	}
	// 没有源单号才回退内部行号；非 R5 仍沿用 @盛包仓管。
	in2 := cosBoardInstance{RuleID: "R10", WorkflowName: "R10 部分发货未发齐闭环", ObjectID: "10270"}
	if got := cosBoardMentionDraft(in2); !strings.HasPrefix(got, "@盛包仓管 请跟进：R10 部分发货未发齐闭环 · 单号 10270") {
		t.Fatalf("R10 draft changed unexpectedly: %q", got)
	}
}

func TestCosBoardR5DetailShowsWhereAndOrder(t *testing.T) {
	oldBoard := cosboardSt
	cosboardSt = &cosboardState{
		expanded: map[string]bool{},
		adv:      map[string]*cosboardAdv{},
		mention:  map[string]*cosboardMention{},
	}
	t.Cleanup(func() { cosboardSt = oldBoard })
	oldFold := cosOMFoldOpen
	cosOMFoldOpen = map[string]bool{}
	t.Cleanup(func() { cosOMFoldOpen = oldFold })

	in := cosBoardInstance{
		ID: "SWF-R5-TEST", RuleID: "R5", WorkflowID: "r5_customer_fix",
		WorkflowName: "R5 缺客户名补录流程", ObjectType: "order", ObjectID: "925",
		Owner: "运营履约", Status: "in_progress", StatusLabel: "进行中",
		CurrentStep: "ops_fix_customer", CurrentStepName: "运营核对并补客户名",
		CanAdvance: true, AdvanceLabel: "已核对并提交",
		AgentStateLabel: "待运营处理：运营核对并补客户名",
		Order: &cosBoardOrderBrief{
			OrderNo: "2187949303009118-01", Customer: "",
			Goods: "热敏打印纸80X80无芯-70G/卷-50米/卷-50卷/箱【TJF】", BusinessDate: "2026-10-19",
		},
		Steps: []cosBoardStep{
			{Key: "ops_fix_customer", Name: "运营核对并补客户名", Owner: "运营", Kind: "manual", Hint: "核对客户归属并补录/修正客户名；不要在群里公开客户隐私。"},
			{Key: "wait_customer_fix", Name: "等待客户名补齐回读", Owner: "系统", Kind: "wait", Hint: "runner 回读 customer_name/matched_customer_name，有值后自动销项。"},
			{Key: "done", Name: "已关单（客户名回读）", Owner: "系统", Kind: "end", Hint: "只认源数据回读，不认口头已补。"},
		},
		History: []cosBoardHistoryItem{
			{At: "2026-12-30T00:06:00Z", Note: "履约值班 Agent 在 #订单·履约 平台内催办（累计第 2 次）"},
		},
	}
	panel := &cosPanel{client: &cosClient{role: "ops", tenant: "TEN-X"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1400).Children(func() {
			(&App{}).cosboardDetail(c, panel, themeLightForTest(), in)
		})
	}, 1020, 1440)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"订单 2187949303009118-01（内部行号 925）", "客户名缺失", "热敏打印纸80X80无芯",
		"在哪补：源端 WayLink（本平台没有补客户名的接口，不能在这里补录）",
		"谁来做：盛包数据运维（IT）在源端补齐客户名；运营先核对客户归属",
		"当前步骤：运营核对客户归属（补名在源端）",
		"已核对并通知 IT，等源端回读", "@盛包数据运维 催补名（发到 #订单·履约）",
		"复制单号", "查看流程步骤与催办记录",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("R5 detail missing %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{
		"已核对并提交", "运营核对并补客户名", "Agent：待运营处理", "@盛包仓管", "累计第 2 次",
	} {
		if strings.Contains(texts, bad) {
			t.Fatalf("R5 detail should not show misleading text %q\n%s", bad, texts)
		}
	}

	// 展开步骤与催办记录：看得到修正后的步骤文案和历史，不再默认铺满。
	if err := tt.Click("查看流程步骤与催办记录"); err != nil {
		t.Fatalf("open R5 steps fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起流程步骤与催办记录", "运营核对客户归属（平台不补名）",
		"由 IT 在源端 WayLink 补客户名", "等待客户名补齐回读",
		"履约值班 Agent 在 #订单·履约平台内催办（累计第 2 次）",
	} {
		if !strings.Contains(opened, want) {
			t.Fatalf("opened R5 steps missing %q\n%s", want, opened)
		}
	}

	// 催办：对象改盛包数据运维，不再 @仓管。
	if err := tt.Click("@盛包数据运维 催补名（发到 #订单·履约）"); err != nil {
		t.Fatalf("open R5 mention: %v", err)
	}
	tt.Frame()
	mention := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(mention, "发到 #订单·履约 · 提及：盛包数据运维 · 发布人=你（人点才发）") {
		t.Fatalf("R5 mention target/note wrong\n%s", mention)
	}

	// 推进按钮语义：只记录「已核对并通知 IT」，不是平台补录成功。
	if err := tt.Click("已核对并通知 IT，等源端回读"); err != nil {
		t.Fatalf("click R5 advance label: %v", err)
	}
	tt.Frame()
	confirm := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(confirm, "确认「已核对并通知 IT，等源端回读」？") || !strings.Contains(confirm, "推进后进入「等待客户名补齐回读」") {
		t.Fatalf("R5 advance confirm text wrong\n%s", confirm)
	}
}
