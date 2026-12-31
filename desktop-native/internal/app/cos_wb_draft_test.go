package app

// 2026-12-31 Orca 第二轮第 1 批：草稿按岗位/会话隔离的守卫测试。
// 不再把 A 岗位/会话的输入、图片、附件、待发 @、通知引用带到 B 岗位/会话；切回时恢复自己的草稿。

import (
	"strings"
	"testing"
)

func cosWBDraftTestFill(wb *cosWBState, roleKey, input string) {
	wb.input = input
	wb.images = []string{"data:image/png;base64,AAA"}
	wb.imageNames = []string{"a.png"}
	wb.attachments = []cosWBPendingAttachment{{Name: "a.pdf", Bytes: 3, Base64: "eA=="}}
	wb.pendingMentions = []cosWBMentionMember{{ID: "U1", DisplayName: "张三", RoleLabel: roleKey}}
	wb.notice = &cosWBChatQuote{Kind: "notice", Sender: "系统", Text: "待办提醒", RoleKey: roleKey}
	wb.attachErr = "旧错误"
}

func TestCosWBDraftRoleSwitchIsolation(t *testing.T) {
	_, panel, wi, wb, roleA := cosWBThreadLocalSeed(t)
	cosWBThreadsEnsure(panel, wb)
	cosWBThreadsSavePanel(panel, wb)

	cosWBDraftTestFill(wb, roleA, "A 岗位草稿")
	cosWBSelectRole(panel, "财务经理")
	if wb.input != "" || len(wb.images) != 0 || len(wb.imageNames) != 0 || len(wb.attachments) != 0 ||
		len(wb.pendingMentions) != 0 || wb.notice != nil || wb.attachErr != "" {
		t.Fatalf("切到 B 岗位不应带着 A 岗位的草稿: input=%q images=%d attachments=%d mentions=%d notice=%+v err=%q",
			wb.input, len(wb.images), len(wb.attachments), len(wb.pendingMentions), wb.notice, wb.attachErr)
	}
	if got := wb.chat[roleA]; len(got) != 4 {
		t.Fatalf("切岗位不应改动 A 岗位线程: %d", len(got))
	}

	// B 岗位写自己的草稿。
	wb.input = "B 岗位草稿"
	wb.pendingMentions = []cosWBMentionMember{{ID: "U2", DisplayName: "李四"}}
	// 切回 A 岗位：恢复 A 的草稿（含图片/附件/@/通知引用/错误提示）。
	cosWBSelectRole(panel, roleA)
	if wb.input != "A 岗位草稿" || len(wb.images) != 1 || len(wb.attachments) != 1 ||
		len(wb.pendingMentions) != 1 || wb.pendingMentions[0].ID != "U1" ||
		wb.notice == nil || wb.notice.Text != "待办提醒" || wb.attachErr != "旧错误" {
		t.Fatalf("切回 A 岗位应恢复 A 的完整草稿: input=%q images=%d attachments=%d mentions=%+v notice=%+v err=%q",
			wb.input, len(wb.images), len(wb.attachments), wb.pendingMentions, wb.notice, wb.attachErr)
	}
	if !wb.rolePinned || wi.role != roleA {
		t.Fatalf("岗位选择状态不对: role=%q pinned=%v", wi.role, wb.rolePinned)
	}

	// 再切到 B：恢复 B 自己的草稿，不应混入 A 的图片/附件/通知。
	cosWBSelectRole(panel, "财务经理")
	if wb.input != "B 岗位草稿" || len(wb.images) != 0 || len(wb.attachments) != 0 ||
		len(wb.pendingMentions) != 1 || wb.pendingMentions[0].ID != "U2" ||
		wb.notice != nil || wb.attachErr != "" {
		t.Fatalf("切回 B 岗位应恢复 B 的草稿: input=%q images=%d attachments=%d mentions=%+v notice=%+v err=%q",
			wb.input, len(wb.images), len(wb.attachments), wb.pendingMentions, wb.notice, wb.attachErr)
	}
}

func TestCosWBDraftLocalThreadIsolation(t *testing.T) {
	a, panel, _, wb, roleKey := cosWBThreadLocalSeed(t)
	cosWBThreadsEnsure(panel, wb)
	cosWBThreadsSavePanel(panel, wb)

	cosWBDraftTestFill(wb, roleKey, "主会话草稿")
	a.cosWBThreadSwitchLocal(panel, "local:one")
	if wb.sessionID != "local:one" {
		t.Fatalf("应切到本地会话: %q", wb.sessionID)
	}
	if wb.input != "" || len(wb.images) != 0 || len(wb.attachments) != 0 ||
		len(wb.pendingMentions) != 0 || wb.notice != nil || wb.attachErr != "" {
		t.Fatalf("切到本地会话不应带主会话草稿: input=%q images=%d attachments=%d mentions=%d notice=%+v err=%q",
			wb.input, len(wb.images), len(wb.attachments), len(wb.pendingMentions), wb.notice, wb.attachErr)
	}

	// 本地会话一写自己的草稿。
	wb.input = "本地一草稿"
	wb.attachments = []cosWBPendingAttachment{{Name: "b.pdf", Bytes: 1, Base64: "eQ=="}}
	wb.pendingMentions = []cosWBMentionMember{{ID: "U2", DisplayName: "李四"}}

	// 新建另一个本地会话：旧本地会话草稿入库，新会话输入为空。
	a.cosWBThreadNewLocal(panel)
	if wb.input != "" || len(wb.attachments) != 0 || len(wb.pendingMentions) != 0 {
		t.Fatalf("新建本地会话不应带上一会话草稿: input=%q attachments=%d mentions=%d",
			wb.input, len(wb.attachments), len(wb.pendingMentions))
	}
	wb.input = "本地二草稿"

	// 切回本地会话一：恢复自己的草稿，不带主会话图片。
	a.cosWBThreadSwitchLocal(panel, "local:one")
	if wb.sessionID != "local:one" || wb.input != "本地一草稿" || len(wb.images) != 0 ||
		len(wb.attachments) != 1 || wb.attachments[0].Name != "b.pdf" ||
		len(wb.pendingMentions) != 1 || wb.pendingMentions[0].ID != "U2" ||
		wb.notice != nil {
		t.Fatalf("切回本地会话一应恢复其草稿: sid=%q input=%q images=%d attachments=%d mentions=%+v notice=%+v",
			wb.sessionID, wb.input, len(wb.images), len(wb.attachments), wb.pendingMentions, wb.notice)
	}
	if got := wb.chat[roleKey]; len(got) != 0 {
		t.Fatalf("本地会话一应为空线程(没有被草稿串入): %+v", got)
	}

	// 切回主会话：恢复主会话完整草稿。
	a.cosWBThreadSwitchLocal(panel, "")
	if wb.sessionID != "" || wb.input != "主会话草稿" || len(wb.images) != 1 ||
		len(wb.attachments) != 1 || len(wb.pendingMentions) != 1 || wb.pendingMentions[0].ID != "U1" ||
		wb.notice == nil || wb.notice.Text != "待办提醒" || wb.attachErr != "旧错误" {
		t.Fatalf("切回主会话应恢复主会话完整草稿: sid=%q input=%q images=%d attachments=%d mentions=%+v notice=%+v err=%q",
			wb.sessionID, wb.input, len(wb.images), len(wb.attachments), wb.pendingMentions, wb.notice, wb.attachErr)
	}
	if got := wb.chat[roleKey]; len(got) != 4 {
		t.Fatalf("切回主会话应恢复 4 条消息: %d", len(got))
	}
}

// 第 1 批小修：本地线程存储超上限会清理最早内容；会话菜单必须提前说明上限与后果，
// 不再是静默删除/截短（存储常量与文案同一来源）。
func TestCosWBThreadMenuLimitHintDisclosesLimits(t *testing.T) {
	hint := cosWBThreadMenuLimitHint()
	for _, want := range []string{"最多 50 个会话", "每个最近 100 条消息", "总大小上限 1 MiB", "超出会清理最早内容"} {
		if !strings.Contains(hint, want) {
			t.Errorf("会话菜单上限说明缺少 %q: %q", want, hint)
		}
	}
}
