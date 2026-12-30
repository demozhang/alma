package app

// 订单中心文字可复制守卫（创始人 2026-12-30 截图反馈「订单中心文字不能选中复制」）：
//   - 右侧详情整块套 .Selectable()（源码守卫；mygo 引擎语义：按钮内文字不可拖选，
//     控件拥有自己的文字，所以列表行只能给复制按钮）；
//   - 顶部「复制」「复制摘要」「复制父单号」、列表行内「复制」、任务展开区「复制任务摘要」
//     的剪贴板内容正确且非空（httptest 真实 HTTP 路径 + ui.Tester 剪贴板）；
//   - 内层复制控件不吞外层点击：点行内「复制」不改选中订单，点行文字仍正常选单；
//   - 纯函数 cosOCSummaryLine / cosOCTaskSummaryText 跳过空段与占位值。

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 源码守卫：详情可选中容器 + 三个新复制入口都在（按钮在可点容器内是唯一的复制通路，
// 引擎不允许按钮内文字拖选；这两条一起钉死，防止有人把 Selectable 或复制按钮撤掉）。
func TestCosOrderCenterCopySourceGuards(t *testing.T) {
	b, err := os.ReadFile("cos_order_center.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{
		// 详情整块可选中（右侧详情滚动区里的内容列）。
		"Padding(12).Selectable()",
		// 列表行内复制单号按钮（行是整卡可点按钮，文字不可拖选）。
		"oc-row-copy-",
		// 详情头「复制摘要」。
		"oc-copy-summary",
		// 任务展开区「复制任务摘要」。
		"oc-task-copy-",
		// 既有入口不回归：复制单号 / 复制父单号。
		`"oc-copy-" + titleNo`,
		`"oc-copy-parent-" + pn`,
		// 纯函数测试靶存在。
		"func cosOCSummaryLine(",
		"func cosOCTaskSummaryText(",
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("cos_order_center.go 缺 %q（文字可复制守卫）", want)
		}
	}
}

func TestCosOrderCenterCopyPureHelpers(t *testing.T) {
	// 摘要行：跳过空段与占位值，不留悬空分隔符。
	if got, want := cosOCSummaryLine("NO-1", "石器时代", "打印纸", "2026-10-19"),
		"NO-1 · 石器时代 · 打印纸 · 2026-10-19"; got != want {
		t.Fatalf("摘要行 = %q, want %q", got, want)
	}
	if got, want := cosOCSummaryLine("NO-1", "未提供", "（客户名缺失）", "  "), "NO-1"; got != want {
		t.Fatalf("占位值应跳过: %q, want %q", got, want)
	}
	if got := cosOCSummaryLine("", "", "", ""); got != "" {
		t.Fatalf("全空应返回空串（不复制）: %q", got)
	}

	// 任务摘要：订单/规则/问题/状态/当前步骤/下一步/负责人，空段跳过。
	in := cosBoardInstance{
		ID: "W-1", ObjectID: "ROW-9", RuleID: "R5", Status: "in_progress", CanAdvance: true,
		CurrentStepName: "运营核对客户归属",
		OwnerAccount:    &cosBoardOwnerAcct{DisplayName: "盛包数据运维"},
		BreakInfo:       &cosBoardBreak{Rule: "R5", Reason: "缺客户名：源端订单客户名为空"},
		AdvanceLabel:    "已核对并通知 IT",
		Order:           &cosBoardOrderBrief{OrderNo: "2187949303009118-01"},
	}
	got := cosOCTaskSummaryText(in)
	for _, want := range []string{
		"订单 2187949303009118-01", "规则 R5",
		"问题：缺客户名：源端订单客户名为空", "状态 待你处理",
		"当前步骤：运营核对客户归属", "负责人：盛包数据运维",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("任务摘要缺 %q：%q", want, got)
		}
	}
	if strings.Contains(got, " ·  · ") || strings.HasPrefix(got, " ·") || strings.HasSuffix(got, " ·") {
		t.Fatalf("任务摘要有悬空分隔符：%q", got)
	}
	if got := cosOCTaskSummaryText(cosBoardInstance{}); got != "" {
		t.Fatalf("空实例应返回空串（不复制）：%q", got)
	}
}

// 行为守卫：复制按钮写入正确内容；行内复制不吞选单点击；点行仍正常选单。
func TestCosOrderCenterCopyButtons(t *testing.T) {
	_, srv := cosOCNewMock()
	defer srv.Close()
	a, s := cosOCSetup(t, srv, "owner")
	tt := cosOCRender(t, a, s)
	cosOCWaitList(t, 2)
	tt.Frame() // 自动选中第一单
	st := cosOCWaitDetail(t, "2187949303009118-01", 2)
	tt.Frame()

	tt.SetClipboard("")
	// 顶部「复制摘要」：单号 · 客户 · 商品 · 业务日，非空且带真实值。
	if err := tt.Click("复制摘要"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, "2187949303009118-01") ||
		!strings.Contains(got, "石器时代") || !strings.Contains(got, "2026-10-19") {
		t.Fatalf("复制摘要剪贴板 = %q", got)
	}
	if note := s.note; !strings.Contains(note, "摘要") {
		t.Fatalf("复制摘要应有轻提示，note = %q", note)
	}

	// 顶部「复制父单号」：只复制父单号本身。
	tt.SetClipboard("")
	if err := tt.Click("复制父单号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "2187949303009118" {
		t.Fatalf("复制父单号剪贴板 = %q", got)
	}

	// 列表行内「复制」（第二行）：复制该行单号，且不改选中订单（内层控件先拿点击）。
	tt.SetClipboard("")
	rows := tt.FindAll("复制")
	var rowCopy ui.Rect
	found := false
	for _, r := range rows {
		if r.X < 400 { // 左侧列表区（详情区在右侧 x≥400 一带）
			rowCopy, found = r, true
			break
		}
	}
	if !found {
		t.Fatalf("列表行内没有「复制」按钮：%v", rows)
	}
	// 行按钮的 Label 是单号：点行内复制应落在第二行（取列表区里最靠下的一个）。
	lowest, best := rowCopy, float32(-1)
	for _, r := range rows {
		if r.X < 400 && r.Y > best {
			lowest, best = r, r.Y
		}
	}
	tt.ClickAt(lowest.X+lowest.W/2, lowest.Y+lowest.H/2)
	tt.Frame()
	if got := tt.Clipboard(); got != "2207431441499136-03" {
		t.Fatalf("行内复制剪贴板 = %q, want 第二行单号", got)
	}
	if st.selectedID != "2187949303009118-01" {
		t.Fatalf("点行内复制不应改选中订单，got %q", st.selectedID)
	}

	// 详情头「复制」：复制标题单号本身。
	tt.SetClipboard("")
	var headCopy ui.Rect
	for _, r := range rows {
		if r.X >= 400 {
			headCopy = r
			break
		}
	}
	if headCopy.W == 0 {
		t.Fatal("详情头没有「复制」按钮")
	}
	tt.ClickAt(headCopy.X+headCopy.W/2, headCopy.Y+headCopy.H/2)
	tt.Frame()
	if got := tt.Clipboard(); got != "2187949303009118-01" {
		t.Fatalf("详情头复制剪贴板 = %q", got)
	}

	// 展开任务 → 「复制任务摘要」：单号/问题/负责人一行。
	if err := tt.Click("看任务 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("")
	if err := tt.Click("复制任务摘要"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got := tt.Clipboard()
	for _, want := range []string{"2187949303009118-01", "问题：", "负责人：盛包数据运维"} {
		if !strings.Contains(got, want) {
			t.Fatalf("复制任务摘要缺 %q：%q", want, got)
		}
	}

	// 点行文字（非控件区域）仍正常选单。
	if err := tt.Click("小焦烧烤"); err != nil {
		t.Fatal(err)
	}
	cosWaitFor(t, "点第二行应切换选中订单", func() bool {
		return cosOCSt.selectedID == "2207431441499136-03"
	})
}
