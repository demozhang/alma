package app

// 工作台渲染崩溃边界守卫：
//   - body panic 只拦这一块，画中文兜底（不露 raw panic 文案），其他区域继续可用；
//   - panic 后清掉本页加载态，日志同类同 key 只记一次，后续帧不重复跑会 panic 的 body；
//   - 点「重试」后清除失败记录，下一帧重新渲染正常内容；
//   - 帧内嵌套容器 panic 时 mygo 的 parent 栈能恢复，兜底画在正确父级下。
// 注：WASM 构建走同一份 Go recover 代码（GOOS=js GOARCH=wasm 构建验证见验收命令）。

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestCosSectionBoundaryCatchesPanicAndRecovers(t *testing.T) {
	cosBoundaryResetAll()
	t.Cleanup(cosBoundaryResetAll)

	c := &cosClient{tenant: "TEN-B", role: "ops", roleLabel: "运营经理", userID: "USR-B"}
	panel := &cosPanel{client: c, prefix: "wbb-"}
	panel.loading = true
	p := themeLightForTest()
	a := &App{}

	var logs bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(oldOut) })

	calls := 0
	panicNow := true
	render := func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(700).Children(func() {
			a.cosSectionBoundary(ctx, panel, p, "main:boundary-test", "这个页面", 0, "回到工作台", cosSecInbox, func() {
				calls++
				if panicNow {
					// 模拟真实页面在嵌套容器 Children 里 panic：验证 mygo parent 栈能恢复，
					// 兜底不会画进已半截的容器里。
					ui.Column(ctx).Children(func() {
						panic("test render boom")
					})
				}
				ui.Text(ctx, "正常内容回来了")
			})
		})
	}
	tt := ui.NewTester(render, 920, 720)
	tt.Frame()

	if calls != 1 {
		t.Fatalf("第一帧应只尝试渲染一次 body，got %d", calls)
	}
	if panel.loading {
		t.Fatal("panic 后应清掉本页加载态（s.loading）")
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"这个页面这次没有画出来", "已拦截这一块", "重试", "回到工作台"} {
		if !strings.Contains(texts, want) {
			t.Errorf("崩溃兜底缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "正常内容回来了") {
		t.Errorf("panic 帧不应出现正常内容\n%s", texts)
	}
	if strings.Contains(texts, "test render boom") {
		t.Errorf("主文案不应露出 raw panic 文案\n%s", texts)
	}
	key := cosBoundaryKey(panel, "main:boundary-test")
	if _, ok := cosBoundaryLookup(key); !ok {
		t.Fatal("应记录失败状态，避免后续帧反复 panic")
	}
	if n := strings.Count(logs.String(), "cos render boundary:"); n != 1 {
		t.Fatalf("同类错误日志应只记一次，got %d\n%s", n, logs.String())
	}

	// 第二帧：不重跑会 panic 的 body，不重复刷日志，兜底仍在。
	tt.Frame()
	if calls != 1 {
		t.Fatalf("失败状态未清除前不应再跑 body，calls=%d", calls)
	}
	if n := strings.Count(logs.String(), "cos render boundary:"); n != 1 {
		t.Fatalf("后续帧不应重复刷日志，got %d\n%s", n, logs.String())
	}

	// 修好数据后点「重试」：清失败记录，下一帧成功渲染正常内容。
	panicNow = false
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("点重试失败: %v", err)
	}
	tt.Frame()
	if calls < 2 {
		t.Fatalf("点重试后应重新执行 body，calls=%d", calls)
	}
	if _, ok := cosBoundaryLookup(key); ok {
		t.Fatal("点重试后应清除失败记录")
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "正常内容回来了") {
		t.Errorf("重试成功后应显示正常内容\n%s", texts)
	}
	if strings.Contains(texts, "这次没有画出来") {
		t.Errorf("重试成功后不应残留兜底占位\n%s", texts)
	}
}

// 右栏边界保持右栏宽度与左分隔线，且切换模块按钮按当前分区显示。
func TestCosSectionBoundaryRightPanelFallback(t *testing.T) {
	cosBoundaryResetAll()
	t.Cleanup(cosBoundaryResetAll)

	c := &cosClient{tenant: "TEN-B2", role: "ops", roleLabel: "运营经理", userID: "USR-B2"}
	panel := &cosPanel{client: c, prefix: "wbr-", section: cosSecOrders}
	p := themeLightForTest()
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(700).Children(func() {
			a.cosSectionBoundary(ctx, panel, p, "right:orders", "右侧模块", 342, "切到待办", cosSecInbox, func() {
				panic("right module boom")
			})
		})
	}, 920, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"右侧模块这次没有画出来", "重试", "切到待办"} {
		if !strings.Contains(texts, want) {
			t.Errorf("右栏兜底缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "right module boom") {
		t.Errorf("右栏主文案不应露出 raw panic\n%s", texts)
	}
}

// 左栏岗位列表边界：渲染 panic 只兑底左栏，不露 raw panic，清加载态，可点重试恢复；
// 左栏不提供「切换模块」按钮；sidebar.go 必须经过 cosWorkbenchLeftBoundary 包裹。
func TestCosSectionBoundaryLeftSidebarFallbackAndRecovers(t *testing.T) {
	cosBoundaryResetAll()
	t.Cleanup(cosBoundaryResetAll)
	oldFn := cosWBSidebarNavFn
	t.Cleanup(func() { cosWBSidebarNavFn = oldFn })

	c := &cosClient{tenant: "TEN-L", role: "ops", roleLabel: "运营经理", userID: "USR-L"}
	panel := &cosPanel{client: c, prefix: "wbl-"}
	panel.loading = true
	p := themeLightForTest()
	a := &App{}
	calls := 0
	panicNow := true
	cosWBSidebarNavFn = func(_ *App, ctx *ui.Context, _ *theme.Palette) {
		calls++
		if panicNow {
			ui.Column(ctx).Children(func() { panic("left nav boom") })
		}
		ui.Text(ctx, "岗位导航正常")
	}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(280).Height(400).Children(func() {
			a.cosWorkbenchLeftBoundary(ctx, panel, p)
		})
	}, 300, 420)
	tt.Frame()
	if calls != 1 {
		t.Fatalf("第一帧应只尝试一次左栏 body，got %d", calls)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"岗位列表这次没有画出来", "已拦截这一块", "重试"} {
		if !strings.Contains(texts, want) {
			t.Errorf("左栏兑底缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "left nav boom") {
		t.Errorf("左栏主文案不应露出 raw panic\n%s", texts)
	}
	if strings.Contains(texts, "回到工作台") || strings.Contains(texts, "切到待办") {
		t.Errorf("左栏兑底不应带模块切换按钮\n%s", texts)
	}
	if panel.loading {
		t.Fatal("左栏 panic 后应清掉 panel.loading")
	}
	if _, ok := cosBoundaryLookup(cosBoundaryKey(panel, "left")); !ok {
		t.Fatal("左栏失败应记录在 scope=left 下")
	}

	panicNow = false
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("点重试失败: %v", err)
	}
	tt.Frame()
	if calls < 2 {
		t.Fatalf("点重试后应重新渲染左栏，calls=%d", calls)
	}
	if got := strings.Join(tt.Texts(), "\n"); !strings.Contains(got, "岗位导航正常") {
		t.Errorf("重试后应显示左栏正常内容\n%s", got)
	}

	raw, err := os.ReadFile("sidebar.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "a.cosWorkbenchLeftBoundary(c, s, p)") {
		t.Error("sidebar.go 左栏岗位导航必须经 cosWorkbenchLeftBoundary 包裹")
	}
}
