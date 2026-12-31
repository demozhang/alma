package app

// 2026-12-31 Orca 第二轮第 1 批：2000 字发送前预检的守卫测试。
// 原文与最终问句（引用/系统补充后）都不能超过后端 ChatIn.question 上限；超限不发送、不丢输入、不丢队列/重试内容。

import (
	"net/http"
	"strings"
	"testing"
)

func TestCosWBQuestionLimitError(t *testing.T) {
	c := &cosClient{tenant: "TEN-X", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c}

	if got := cosWBQuestionLimitError(panel, "  ", nil); got != "" {
		t.Fatalf("空白问题不应报长度错误: %q", got)
	}
	if got := cosWBQuestionLimitError(panel, strings.Repeat("字", 2000), nil); got != "" {
		t.Fatalf("恰好 2000 字应通过预检: %q", got)
	}
	over := cosWBQuestionLimitError(panel, strings.Repeat("字", 2001), nil)
	if !strings.Contains(over, "2000") || !strings.Contains(over, "2001") {
		t.Fatalf("2001 字应报上限并带当前字数: %q", over)
	}

	// 1989 字（含 8 位单号）原文未超限，但 cosDataAskAugment 会追加系统补充，最终问句会超过 2000。
	orderText := strings.Repeat("字", 1980) + " 12345678"
	if n := cosWBQuestionRunes(orderText); n != 1989 {
		t.Fatalf("测试前置：原文应为 1989 字，got %d", n)
	}
	aug := cosWBQuestionLimitError(panel, orderText, nil)
	if aug == "" || !strings.Contains(aug, "系统补充") || !strings.Contains(aug, "2000") {
		t.Fatalf("单号补充后超限应被拦住并解释: %q", aug)
	}

	// 带通知引用时：原文本身超 2000 仍要被拦住；原文 1500 则引用组装后裁剪到 ≤2000 可以通过。
	quote := &cosWBChatQuote{Kind: "notice", Sender: "系统", Text: strings.Repeat("引", 500), RoleKey: "运营经理"}
	if got := cosWBQuestionLimitError(panel, strings.Repeat("字", 2001), quote); got == "" {
		t.Fatal("带引用时原文超 2000 仍应被拦住")
	}
	if got := cosWBQuestionLimitError(panel, strings.Repeat("字", 1500), quote); got != "" {
		t.Fatalf("带引用时原文 1500 字组装后应通过: %q", got)
	}
}

func TestCosWBSendRejectsOverlongWithoutMutation(t *testing.T) {
	a, panel, _, wb, roleKey := cosWBThreadLocalSeed(t)
	panel.client.hc = &http.Client{}
	longText := strings.Repeat("字", 2001)
	wb.input = longText
	wb.images = []string{"data:image/png;base64,AAA"}
	wb.imageNames = []string{"a.png"}
	beforeMsgs := len(wb.chat[roleKey])

	if ok := a.cosWBSend(panel, wb.input); ok {
		t.Fatal("超过 2000 字的问题不应被接受发送")
	}
	if wb.input != longText {
		t.Fatalf("拒绝发送应保留输入不丢字: got len=%d", len([]rune(wb.input)))
	}
	if len(wb.chat[roleKey]) != beforeMsgs {
		t.Fatalf("拒绝发送不应追加消息: before=%d after=%d", beforeMsgs, len(wb.chat[roleKey]))
	}
	if wb.busy || wb.status != "" {
		t.Fatalf("拒绝发送不应进入回答中状态: busy=%v status=%q", wb.busy, wb.status)
	}
	if !strings.Contains(wb.attachErr, "2000") || !strings.Contains(wb.attachErr, "2001") {
		t.Fatalf("应在输入区提示上限与当前字数: %q", wb.attachErr)
	}
	if len(wb.images) != 1 {
		t.Fatalf("拒绝发送不应清掉待发图片: %d", len(wb.images))
	}
}

func TestCosWBQueueSendNextKeepsOverlongQueued(t *testing.T) {
	a, panel, _, wb, roleKey := cosWBThreadLocalSeed(t)
	panel.client.hc = &http.Client{}
	longText := strings.Repeat("字", 2001)
	wb.queue = map[string][]string{roleKey: {longText}}

	a.cosWBQueueSendNext(panel, roleKey)
	if got := wb.queue[roleKey]; len(got) != 1 || got[0] != longText {
		t.Fatalf("超限排队消息不应被移出队列: %+v", got)
	}
	if wb.busy {
		t.Fatal("超限排队消息不应触发发送")
	}
	if !strings.Contains(wb.attachErr, "2000") {
		t.Fatalf("排队超限应给出长度提示: %q", wb.attachErr)
	}
}

func TestCosWBRetryLastKeepsFailedExchangeWhenOverlong(t *testing.T) {
	a, panel, _, wb, roleKey := cosWBThreadLocalSeed(t)
	panel.client.hc = &http.Client{}
	longText := strings.Repeat("字", 2001)
	wb.chat[roleKey] = []cosWorkChatMsg{
		{RoleKey: roleKey, Role: "user", Text: longText, SentAt: 1},
		{RoleKey: roleKey, Role: "assistant", Text: "失败半截", Failed: true, StartedAt: 2},
	}

	a.cosWBRetryLast(panel)
	if len(wb.chat[roleKey]) != 2 {
		t.Fatalf("超限重试不应删掉旧失败交换: %d", len(wb.chat[roleKey]))
	}
	if wb.busy {
		t.Fatal("超限重试不应触发发送")
	}
	if !strings.Contains(wb.attachErr, "2000") {
		t.Fatalf("重试超限应给出长度提示: %q", wb.attachErr)
	}
}
