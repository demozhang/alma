package app

// 2026-12-31 选中回答片段→引用到聊天 的守卫测试：
//   - 选区按段落 rune 区间拼接/去空白；浮层位置夹在窗口内；
//   - 在工作台助手回答上划词 → 出现「引用到聊天」→ 点击后输入区引用条拿到所选片段（不是整条回答）；
//   - 非助手正文（用户气泡/摘要）的选区不出现这个按钮。

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosWBSelQuoteTextHelpers(t *testing.T) {
	if got := cosWBSelPartText(ui.SelectedText{Text: "Alpha 中文 tail", Start: 6, End: 8}); got != "中文" {
		t.Fatalf("cosWBSelPartText = %q, want 中文", got)
	}
	if got := cosWBSelPartText(ui.SelectedText{Text: "短", Start: 0, End: 0}); got != "" {
		t.Fatalf("空选区应为空串，got %q", got)
	}
	if got := cosWBSelPartText(ui.SelectedText{Text: "短", Start: 1, End: 99}); got != "" {
		t.Fatalf("越界选区应为空串，got %q", got)
	}
	text, ok := cosWBSelQuoteText([]ui.SelectedText{
		{Text: "Alpha beta gamma", Start: 6, End: 10},
		{Text: "delta epsilon", Start: 0, End: 5},
	})
	if !ok || text != "beta\ndelta" {
		t.Fatalf("多段选区应换行拼接并裁剪：ok=%v text=%q", ok, text)
	}
	if _, ok := cosWBSelQuoteText([]ui.SelectedText{{Text: "  \n\t ", Start: 0, End: 4}}); ok {
		t.Fatal("纯空白选区不应触发引用")
	}
	if _, ok := cosWBSelQuoteText(nil); ok {
		t.Fatal("空选区片段不应触发引用")
	}
	sig1 := cosWBSelSig(ui.TextSelection{Scope: 7, Parts: []ui.SelectedText{{ID: 2, Start: 0, End: 3}}})
	sig2 := cosWBSelSig(ui.TextSelection{Scope: 7, Parts: []ui.SelectedText{{ID: 2, Start: 0, End: 4}}})
	if sig1 == sig2 {
		t.Fatalf("选区范围变化应改变签名: %q", sig1)
	}
}

func TestCosWBSelPillPosClamps(t *testing.T) {
	left, top := cosWBSelPillPos(ui.Rect{X: 100, Y: 100, W: 200, H: 20}, 96, 26, 800, 600)
	if left != 204 || top != 126 {
		t.Fatalf("常规位置应贴选区右下角：left=%v top=%v", left, top)
	}
	// 贴左边界 + 贴近底部：left 夹到 8；下方放不下改为放上方。
	left, top = cosWBSelPillPos(ui.Rect{X: 10, Y: 590, W: 50, H: 20}, 96, 26, 300, 600)
	if left != 8 || top != 558 {
		t.Fatalf("越界应夹回窗口：left=%v top=%v", left, top)
	}
	// 贴右边界：left 不超过 ww-8-w。
	left, _ = cosWBSelPillPos(ui.Rect{X: 280, Y: 100, W: 20, H: 20}, 96, 26, 300, 600)
	if left != 196 {
		t.Fatalf("右边界 left = %v, want 196", left)
	}
}

func TestCosWBSelectionQuoteToolbar(t *testing.T) {
	a, panel, _, wb, roleKey := cosWBThreadLocalSeed(t)
	cosWBThreadsEnsure(panel, wb)
	const answer = "结论：库存核账需要核对仓库、库位与批次，超时十五分钟进入待核实。"
	now := time.Now().UnixMilli()
	wb.chat[roleKey] = []cosWorkChatMsg{
		{RoleKey: roleKey, Role: "user", Text: "请说明核对口径", SentAt: now},
		{RoleKey: roleKey, Role: "assistant", Text: answer, StartedAt: now, WorkedSeconds: 1},
	}
	var lastSel ui.TextSelection
	var hasSel bool
	var lastScopes map[uint64]cosWBQuoteScope
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(1000).Children(func() {
			a.cosUnifiedWorkbenchContent(c, panel, themeLightForTest())
		})
		lastSel, hasSel = c.TextSelection()
		lastScopes = wb.selScopes
	}, 1520, 1020)
	tt.Frame()
	r, ok := tt.Find(answer)
	if !ok {
		t.Fatalf("找不到助手回答正文；texts=%s", strings.Join(tt.Texts(), "\n"))
	}
	// 在回答正文里拖选一部分（不是整条消息）。
	tt.Press(r.X+2, r.Y+r.H/2)
	tt.Move(r.X+r.W*0.45, r.Y+r.H/2)
	tt.Release(r.X+r.W*0.45, r.Y+r.H/2)
	tt.Frame()
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "引用到聊天") {
		t.Fatalf("划词后应出现「引用到聊天」浮层；hasSel=%v sel=%+v scopes=%v\n%s", hasSel, lastSel, lastScopes, texts)
	}
	if !strings.Contains(texts, answer) {
		t.Fatalf("助手回答正文仍在（只读展示）\n%s", texts)
	}
	if err := tt.Click("引用到聊天"); err != nil {
		t.Fatalf("click 引用到聊天: %v", err)
	}
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("引用后应把焦点交给输入区")
	}
	q := wb.notice
	if q == nil {
		t.Fatal("点击后应写入输入区引用条 wb.notice")
	}
	if q.Kind != "message" || q.ID != roleKey+"#1" || q.RoleKey != roleKey || q.Sender == "" {
		t.Fatalf("引用定位不对: %+v", q)
	}
	if len([]rune(q.Text)) == 0 || len([]rune(q.Text)) >= len([]rune(answer)) {
		t.Fatalf("应只引用所选片段而不是整条回答: %q", q.Text)
	}
	if !strings.Contains(answer, q.Text) {
		t.Fatalf("引用片段应来自原回答: %q", q.Text)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"引用消息 · " + q.Sender, answer} {
		if !strings.Contains(texts, want) {
			t.Errorf("引用条/原回答缺失 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "引用到聊天") {
		t.Errorf("引用后划词浮层应消失\n%s", texts)
	}
}

func TestCosWBSelectionQuoteOnlyForAssistantBody(t *testing.T) {
	a, panel, _, wb, _ := cosWBThreadLocalSeed(t)
	cosWBThreadsEnsure(panel, wb)
	tt := cosWBRenderTester(t, a, panel)
	// 用户气泡「第一问」不在助手正文 Selectable 容器里（沿用根选区）：不应弹出回答片段引用按钮。
	r, ok := tt.Find("第一问")
	if !ok {
		t.Fatalf("找不到用户气泡文本；texts=%s", strings.Join(tt.Texts(), "\n"))
	}
	tt.Press(r.X+1, r.Y+r.H/2)
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Release(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "引用到聊天") {
		t.Errorf("用户气泡选区不应出现回答片段引用按钮\n%s", texts)
	}
	if wb.notice != nil {
		t.Fatalf("未点引用不应写入 notice: %+v", wb.notice)
	}
}
