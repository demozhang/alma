package app

// COS 工作台会话代码块对齐 Orca NativeChatCodeBlock 的测试：
// 选项只注入 COS 会话、不改共享 a.md；有语言/无语言布局；hover 才显的覆盖按钮；
// 复制 1.5s 回执；换行切换；真实 cosWorkbenchMsg 走新渲染器。

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func cosWBCodeTestRender(t *testing.T, a *App, wb *cosWBState, src string, w, h int) *ui.Tester {
	t.Helper()
	md := a.cosWBMarkdownOptionsFor(wb, true)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(float32(w)).Height(float32(h)).Padding(20).Children(func() {
			markdown.View(c, src, &md)
		})
	}, w, h)
	for range 4 {
		tt.Frame()
	}
	return tt
}

func TestCosWBCodeLanguageLabels(t *testing.T) {
	cases := map[string]string{
		"":           "纯文本",
		"text":       "纯文本",
		"plain":      "纯文本",
		"txt":        "纯文本",
		"plaintext":  "纯文本",
		"go":         "Go",
		"golang":     "golang", // Orca 未知 fence 原样显示
		"py":         "Python",
		"python":     "Python",
		"sh":         "Shell",
		"bash":       "Bash",
		"zsh":        "Shell",
		"yml":        "YAML",
		"yaml":       "YAML",
		"ts":         "TypeScript",
		"mts":        "TypeScript",
		"js":         "JavaScript",
		"mjs":        "JavaScript",
		"c++":        "C++",
		"cpp":        "C++",
		"md":         "Markdown",
		"powershell": "PowerShell",
		"ps1":        "PowerShell",
		"mylang":     "mylang",
		"JSON":       "JSON",
	}
	for in, want := range cases {
		if got := cosWBCodeLanguageLabel(in); got != want {
			t.Errorf("cosWBCodeLanguageLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCosWBCodeOptionsInjectedWithoutMutatingSharedMarkdown(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.applyMarkdownTheme(themeLightForTest())
	origBlock := reflect.ValueOf(a.md.CodeBlock).Pointer()
	origPad := a.md.Theme.CodeBlockPadding

	o := a.cosWBMarkdownOptionsFor(&cosWBState{}, true)
	if o.CodeBlock == nil {
		t.Fatal("COS 会话没有注入代码块渲染器")
	}
	if reflect.ValueOf(o.CodeBlock).Pointer() == origBlock {
		t.Fatal("COS 会话仍用共享 a.md.CodeBlock，没有走 cosWBCodeBlock")
	}
	if o.Theme == nil || o.Theme.CodeBlockPadding != 0 {
		t.Fatalf("COS 会话 CodeBlockPadding = %v, want 0（避免与 px-3 叠加）", o.Theme)
	}
	if reflect.ValueOf(a.md.CodeBlock).Pointer() != origBlock {
		t.Fatal("cosWBMarkdownOptionsFor 改写了共享 a.md.CodeBlock")
	}
	if a.md.Theme.CodeBlockPadding != origPad {
		t.Fatalf("改写了共享 a.md.Theme.CodeBlockPadding: %v → %v", origPad, a.md.Theme.CodeBlockPadding)
	}
}

func TestCosWBCodeBlockTaggedLayoutCopyAndWrap(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.applyMarkdownTheme(themeLightForTest())
	long := `x := "` + strings.Repeat("alpha beta gamma ", 12) + `"`
	src := "```go\n" + long + "\n```\n"
	tt := cosWBCodeTestRender(t, a, &cosWBState{}, src, 620, 500)

	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"Go", "自动换行", "复制代码"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("有语言代码块缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"Copy code", "Wrap lines"} {
		if strings.Contains(texts, bad) {
			t.Errorf("COS 代码块不应再用旧英文文案 %q", bad)
		}
	}

	langRect, ok := tt.Find("Go")
	if !ok {
		t.Fatalf("缺少语言标签: %v", tt.Texts())
	}
	codeRect, ok := tt.Find(long)
	if !ok {
		t.Fatalf("缺少代码行: %v", tt.Texts())
	}
	if langRect.Y+langRect.H > codeRect.Y+0.5 || rectsOverlap(langRect, codeRect) {
		t.Fatalf("语言标签 %+v 与第一行代码 %+v 重叠", langRect, codeRect)
	}

	if err := tt.Click("复制代码"); err != nil {
		t.Fatalf("点击复制代码失败: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != long {
		t.Fatalf("复制内容 = %q, want %q", got, long)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已复制") {
		t.Fatal("复制后应显示「已复制」")
	}
	tt.Advance(cosWBCodeCopyHold + 100*time.Millisecond)
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "已复制") {
		t.Fatal("1.5 秒后「已复制」应恢复为「复制代码」")
	}

	r0, ok := tt.Find(long)
	if !ok {
		t.Fatalf("换行前缺代码行: %v", tt.Texts())
	}
	if err := tt.Click("自动换行"); err != nil {
		t.Fatalf("点击自动换行失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "关闭自动换行") {
		t.Fatalf("换行开启后按钮应为「关闭自动换行」\n%s", texts)
	}
	r1, ok := tt.Find(long)
	if !ok {
		t.Fatalf("换行后缺代码行: %v", tt.Texts())
	}
	if r1.H <= r0.H {
		t.Fatalf("换行后长行高度应增加: 之前 %+v，之后 %+v", r0, r1)
	}
}

func TestCosWBCodeBlockPlainTextLanguageLabel(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.applyMarkdownTheme(themeLightForTest())
	tt := cosWBCodeTestRender(t, a, &cosWBState{}, "```text\nhello\n```\n", 500, 300)
	if !tt.HasText("纯文本") {
		t.Fatalf("text fence 应显示「纯文本」（Orca 映射）: %v", tt.Texts())
	}
}

func TestCosWBCodeBlockUntaggedHoverRevealAndWrap(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.applyMarkdownTheme(themeLightForTest())
	cmd := `ssh -T -o BatchMode=yes root@192.168.50.167 "docker exec -i -w /app/backend matcher python3 -m app.mcp_server.cli --help"`
	src := "```\n" + cmd + "\n```\n"
	tt := cosWBCodeTestRender(t, a, &cosWBState{}, src, 560, 500)

	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "纯文本") {
		t.Errorf("无语言代码块不应有语言栏: %v", tt.Texts())
	}
	for _, want := range []string{"复制代码", "自动换行"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("无语言代码块缺操作 %q: %v", want, tt.Texts())
		}
	}

	// 静止（指针不在块上）：按钮虽在树中，但 IgnoreInput 且透明，点击不应生效。
	copyRect, ok := tt.Find("复制代码")
	if !ok {
		t.Fatalf("缺复制按钮: %v", tt.Texts())
	}
	tt.ClickAt(copyRect.X+copyRect.W/2, copyRect.Y+copyRect.H/2)
	tt.Frame()
	if got := tt.Clipboard(); got != "" {
		t.Fatalf("未悬停时不应可点击复制，clipboard = %q", got)
	}

	codeRect, ok := tt.Find(cmd)
	if !ok {
		t.Fatalf("缺代码行: %v", tt.Texts())
	}
	tt.Move(codeRect.X+20, codeRect.Y+6)
	for range 4 {
		tt.Frame()
	}
	copyRect, _ = tt.Find("复制代码")
	tt.ClickAt(copyRect.X+copyRect.W/2, copyRect.Y+copyRect.H/2)
	tt.Frame()
	if got := tt.Clipboard(); got != cmd {
		t.Fatalf("悬停后点击复制应写入剪贴板: got %q want %q", got, cmd)
	}

	// 悬停态下切换换行；折行后的代码不能压到右上角覆盖按钮。
	wrapRect, ok := tt.Find("自动换行")
	if !ok {
		t.Fatalf("缺换行按钮: %v", tt.Texts())
	}
	tt.ClickAt(wrapRect.X+wrapRect.W/2, wrapRect.Y+wrapRect.H/2)
	for range 4 {
		tt.Frame()
	}
	if !tt.HasText("关闭自动换行") {
		t.Fatalf("换行开启后按钮应为「关闭自动换行」: %v", tt.Texts())
	}
	wrappedCode, ok := tt.Find(cmd)
	if !ok {
		t.Fatalf("换行后缺代码行: %v", tt.Texts())
	}
	copyAfter, _ := tt.Find("复制代码")
	noWrapAfter, _ := tt.Find("关闭自动换行")
	if rectsOverlap(copyAfter, wrappedCode) {
		t.Fatalf("覆盖复制按钮 %+v 与折行代码 %+v 重叠", copyAfter, wrappedCode)
	}
	if rectsOverlap(noWrapAfter, wrappedCode) {
		t.Fatalf("覆盖换行按钮 %+v 与折行代码 %+v 重叠", noWrapAfter, wrappedCode)
	}
}

// 无语言代码块的操作按钮未悬停时也要能被 Tab 聚焦：用指针穿透（PassThrough）而不是 IgnoreInput，
// 因为 mygo 的 IgnoreInput 会把按钮移出 focusOrder 与无障碍树，键盘/读屏用户永远够不到复制与换行。
func TestCosWBCodeBlockUntaggedKeyboardReachable(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.applyMarkdownTheme(themeLightForTest())
	cmd := "echo hello"
	tt := cosWBCodeTestRender(t, a, &cosWBState{}, "```\n"+cmd+"\n```\n", 560, 320)

	focused := false
	for range 12 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused("复制代码") {
			focused = true
			break
		}
	}
	if !focused {
		t.Fatalf("Tab 应能聚焦无语言代码块的「复制代码」按钮: %v", tt.Texts())
	}
	for range 4 {
		tt.Frame()
	}
	// 聚焦后覆盖层显现，Enter 能真正触发复制（键盘可达，不只视觉可见）。
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := tt.Clipboard(); got != cmd {
		t.Fatalf("键盘聚焦后按 Enter 应复制代码: got %q want %q", got, cmd)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已复制") {
		t.Fatal("键盘复制后应显示「已复制」")
	}
}

func TestCosWBCodeBlockDarkPalette(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.applyMarkdownTheme(theme.Dark())
	tt := cosWBCodeTestRender(t, a, &cosWBState{}, "```python\nprint(1)\n```\n", 500, 300)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"Python", "自动换行", "复制代码", "print(1)"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("深色代码块缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("复制代码"); err != nil {
		t.Fatalf("深色点复制失败: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "print(1)" {
		t.Fatalf("深色复制内容 = %q, want print(1)", got)
	}
}

func TestCosWBCodeBlockInWorkbenchMessage(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbcb-", section: cosSecInbox}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	msg := cosWorkChatMsg{
		RoleKey: wi.role, Role: "assistant",
		Text:          "看这段代码：\n\n```go\nfmt.Println(\"hi\")\n```\n\n```\nplain line\n```",
		StartedAt:     time.Now().Add(-3 * time.Second).UnixMilli(),
		WorkedSeconds: 3,
	}
	wb.chat[wi.role] = []cosWorkChatMsg{msg}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(700).Children(func() {
			a.cosWorkbenchMsg(ctx, panel, themeLightForTest(), wb, wi, &cosWorkInboxResp{}, msg, wi.role, 0, "")
		})
	}, 900, 700)
	for range 4 {
		tt.Frame()
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"Go", "自动换行", "复制代码", "plain line"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("工作台消息里的代码块缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "Copy code") {
		t.Errorf("工作台消息不应出现旧代码块按钮文案\n%s", texts)
	}
	// 两个代码块（有语言 + 无语言）各有一组操作按钮。
	copyRects := tt.FindAll("复制代码")
	if got := len(copyRects); got != 2 {
		t.Fatalf("复制代码按钮数 = %d, want 2", got)
	}
	r := copyRects[0]
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if got := tt.Clipboard(); got != `fmt.Println("hi")` {
		t.Fatalf("工作台消息复制内容 = %q, want fmt.Println(\"hi\")", got)
	}
}
