package app

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCosWBAnswerPreview(t *testing.T) {
	if _, _, ok := cosWBAnswerPreview("结论。\n依据。"); ok {
		t.Fatal("短回答不应折叠")
	}
	lines := []string{"结论：还有两条待办。"}
	for i := 0; i < 12; i++ {
		lines = append(lines, fmt.Sprintf("依据%d：这是一段足够长的说明文字，用来看长回答是否在换行处收起。", i+1))
	}
	long := strings.Join(lines, "\n")
	preview, total, ok := cosWBAnswerPreview(long)
	if !ok {
		t.Fatal("长回答应可折叠")
	}
	if total != len([]rune(long)) {
		t.Fatalf("全文字数 = %d，want %d", total, len([]rune(long)))
	}
	if preview == "" || len([]rune(preview)) > 241 || !strings.HasPrefix(long, preview) {
		t.Fatalf("预览不合规：%q", preview)
	}
	if strings.Contains(preview, "依据12") {
		t.Fatal("预览不应包含尾段")
	}
	if _, _, ok := cosWBAnswerPreview("```\n" + strings.Repeat("x", 300) + "\n```"); ok {
		t.Fatal("代码块不应按行截断折叠")
	}
	table := "| a | b |\n|---|---|\n" + strings.Repeat("| x | y |\n", 40)
	if _, _, ok := cosWBAnswerPreview(table); ok {
		t.Fatal("表格不应按行截断折叠")
	}
}

func TestCosWBToolLabel(t *testing.T) {
	for tool, want := range map[string]string{
		"query_work_inbox":      "查岗位待办",
		"query_effect_feedback": "查效果反馈",
		"query_shengbao_orders": "查订单",
		"query_shengbao_alerts": "查规则命中",
		"query_money_compare":   "查应收对账",
		"query_workspace_docs":  "查资料",
		"some_internal_tool_v2": "查数据",
	} {
		if got := cosWBToolLabel(tool); got != want {
			t.Errorf("cosWBToolLabel(%q) = %q，want %q", tool, got, want)
		}
	}
}

func TestCosWBLongAnswerCollapsesAndExpands(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wba-", section: cosSecInbox}
	cosMainSt = panel
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	lines := []string{"结论：还有两条待办。", ""}
	for i := 0; i < 8; i++ {
		lines = append(lines, fmt.Sprintf("依据%d：这是一段较长的说明文字，用来看长回答是否在换行处收起。", i+1))
	}
	lines = append(lines, "尾部唯一句子：找运营经理处理。")
	long := strings.Join(lines, "\n")
	wb.chat[wi.role] = []cosWorkChatMsg{{
		RoleKey: wi.role, Role: "assistant", Text: long, WorkedSeconds: 3,
		StartedAt: time.Now().Add(-3 * time.Second).UnixMilli(),
	}}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	label := fmt.Sprintf("展开全文（共 %d 字）", len([]rune(long)))
	if !strings.Contains(texts, label) {
		t.Fatalf("长回答缺展开按钮 %q\n%s", label, texts)
	}
	if !strings.Contains(texts, "结论：还有两条待办。") {
		t.Fatalf("精简预览缺结论\n%s", texts)
	}
	if strings.Contains(texts, "尾部唯一句子") {
		t.Fatalf("默认应隐藏尾段\n%s", texts)
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("点击展开失败: %v", err)
	}
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(after, "尾部唯一句子") || !strings.Contains(after, "收起") {
		t.Fatalf("展开后应显示全文和收起\n%s", after)
	}
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("点击收起失败: %v", err)
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "尾部唯一句子") {
		t.Fatal("收起后应再次隐藏尾段")
	}
}

func TestCosWIEnsureAutoRefreshAfterTTL(t *testing.T) {
	f := newCosWBChatFixture(t, func() *cosWorkInboxResp { return cosWBTestData(1) })
	panel := cosWBChatPanel(f)
	wi, _ := cosWBTestGlobals(t, panel, cosWBTestData(1))
	wi.fetchedAt = time.Now().Add(-2 * cosWIRefreshAfter)
	a := &App{}
	a.cosWIEnsure(panel)
	cosWBChatWait(t, "工作台数据过 TTL 后自动刷新", func() bool {
		return f.inboxCalls() >= 1 && !wi.fetching
	})
	if time.Since(wi.fetchedAt) > time.Minute {
		t.Fatalf("刷新后 fetchedAt 未更新：%v", wi.fetchedAt)
	}
}
