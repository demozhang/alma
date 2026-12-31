package app

import (
	"strings"
	"testing"
)

func TestCosWBRefOptionsUsesRealInboxItems(t *testing.T) {
	data := cosWBTestData(2)
	opts := cosWBRefOptions(data)
	if len(opts) != 3 { // 2 条 todo + 1 条 waiting；不编示例项
		t.Fatalf("引用候选数 = %d，want 3：%+v", len(opts), opts)
	}
	if opts[0].Token != "@SO-10720" || !strings.Contains(opts[0].Label, "10720 申请改期到 12-31") {
		t.Fatalf("首条引用应为真实待办 SO-10720：%+v", opts[0])
	}
	if opts[2].Token != "@等待源端发齐回读：SO-WAIT-1" {
		t.Fatalf("无单号时回退真实标题：%+v", opts[2])
	}
	if got := cosWBRefOptions(nil); len(got) != 0 {
		t.Fatalf("无数据不应编候选：%+v", got)
	}
	wb := &cosWBState{}
	cosWBInsertReference(wb, "@SO-10720")
	if wb.input != "@SO-10720 " || !wb.focusComposer {
		t.Fatalf("插入引用后 input=%q focus=%v", wb.input, wb.focusComposer)
	}
	wb.input = "请帮我查一下 @SO-10720 的状态"
	cosWBInsertReference(wb, "@SO-10720")
	if strings.Count(wb.input, "@SO-10720") != 1 {
		t.Fatalf("同一引用不应重复插入：%q", wb.input)
	}
}

func TestCosWBSlashCommandsFilterRealConsultQuestions(t *testing.T) {
	all := cosWBSlashCommands("/")
	if len(all) != 16 {
		t.Fatalf("斜杠命令候选 = %d，want 16 条真实常见咨询", len(all))
	}
	inv := cosWBSlashCommands("/开票")
	if len(inv) != 4 {
		t.Fatalf("/开票 命中 = %d，want 4：%+v", len(inv), inv)
	}
	prod := cosWBSlashCommands("/产品")
	if len(prod) != 4 || prod[0].Text != "你们有没有 XX？" || !prod[0].NeedsInput {
		t.Fatalf("/产品 应按真实场景命中找产品 4 条：%+v", prod)
	}
	if got := cosWBSlashCommands("/不存在的命令"); len(got) != 0 {
		t.Fatalf("未知命令不应编造：%+v", got)
	}
}

func TestCosWBComposerMentionAndSlashMenus(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbm-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(2))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"引用 / 通知", "常见咨询"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("composer 缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("引用 / 通知"); err != nil {
		t.Fatalf("点开引用/通知失败：%v", err)
	}
	tt.Frame()
	open := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(open, "SO-10720 · 10720 申请改期到 12-31") {
		t.Fatalf("@ 菜单应列真实待办：\n%s", open)
	}
	if !strings.Contains(open, "等待源端发齐回读：SO-WAIT-1") {
		t.Fatalf("@ 菜单应列等待中真实事项：\n%s", open)
	}
	if err := tt.Click("SO-10720 · 10720 申请改期到 12-31"); err != nil {
		t.Fatalf("选引用事项失败：%v", err)
	}
	tt.Frame()
	if !strings.Contains(wb.input, "@SO-10720") {
		t.Fatalf("选引用后输入框应含 @SO-10720：%q", wb.input)
	}
	wb.input = "/产品"
	tt.Frame()
	slash := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(slash, "斜杠命令 · 常见咨询") || !strings.Contains(slash, "你们有没有 XX？（先填入再改）") {
		t.Fatalf("输入 /产品 应列出真实斜杠候选：\n%s", slash)
	}
	if err := tt.Click("你们有没有 XX？（先填入再改）"); err != nil {
		t.Fatalf("选斜杠候选失败：%v", err)
	}
	tt.Frame()
	if wb.input != "你们有没有 XX？" {
		t.Fatalf("含占位符问法应填入输入框等待修改：input=%q", wb.input)
	}
	if wb.busy {
		t.Fatalf("含占位符问法不应直接发送")
	}
}
