package app

// 合发整合守卫：第 1 批草稿/划词状态 + 搜索批 ⌘K 会话跳转。
// 从 ⌘K 打开会话也是「切岗位/会话」，必须把旧草稿归到旧 scope、恢复目标草稿，并清空划词引用浮层。

import (
	"testing"
)

func TestCosPaletteOpenSessionKeepsDraftIsolation(t *testing.T) {
	cosWBThreadTestReset(t)
	wi := &cosWorkInboxState{
		tenant: "TEN-S", role: "运营经理",
		busy: map[string]bool{}, actErr: map[string]string{}, notes: map[string]string{},
	}
	wb := &cosWBState{
		tenant: "TEN-S", roleTenant: "TEN-S", rolePinned: true,
		chat: map[string][]cosWorkChatMsg{}, drafts: map[string]cosWBDraft{},
	}
	cosWISt, cosWBSt = wi, wb
	// 当前岗位主会话的待发草稿（文本+图片+通知引用）。
	wb.input = "运营经理草稿"
	wb.images = []string{"data:image/png;base64,AAA"}
	wb.notice = &cosWBChatQuote{Kind: "notice", Sender: "系统", Text: "待办提醒", RoleKey: "运营经理"}
	// 目标岗位/本地会话已有另一份草稿。
	wb.drafts[cosWBDraftScopeKey("财务经理", "local:x")] = cosWBDraft{
		Input: "财务草稿", PendingMentions: []cosWBMentionMember{{ID: "U2", DisplayName: "李四"}},
	}
	// 当前有一个划词引用浮层状态，切换时应清掉。
	wb.selQuote = cosWBSelQuoteState{open: true, msgKey: "运营经理#1", text: "片段"}
	wb.selScopes = map[uint64]cosWBQuoteScope{123: {msgKey: "运营经理#1"}}

	panel := &cosPanel{prefix: "r2-int-", client: cosSearchTestClient(t, "TEN-S", "盛包", "USR-1")}
	(&App{}).cosPaletteOpenSession(panel, "财务经理", "local:x")

	if wi.role != "财务经理" || wb.sessionID != "local:x" || panel.section != cosSecInbox {
		t.Fatalf("⌘K 开会话应切到财务经理/local:x/工作台: role=%q sid=%q section=%q", wi.role, wb.sessionID, panel.section)
	}
	if wb.input != "财务草稿" || len(wb.images) != 0 || wb.notice != nil ||
		len(wb.pendingMentions) != 1 || wb.pendingMentions[0].ID != "U2" {
		t.Fatalf("应恢复目标会话草稿且不带旧图片/通知引用: input=%q images=%d notice=%+v mentions=%+v",
			wb.input, len(wb.images), wb.notice, wb.pendingMentions)
	}
	old := wb.drafts[cosWBDraftScopeKey("运营经理", "")]
	if old.Input != "运营经理草稿" || len(old.Images) != 1 || old.Notice == nil || old.Notice.Text != "待办提醒" {
		t.Fatalf("旧岗位主会话草稿应先存回自己的 scope: %+v", old)
	}
	if wb.selQuote.open || wb.selQuote.msgKey != "" || wb.selScopes != nil {
		t.Fatalf("切会话应清空划词引用浮层/scope 表: %+v scopes=%v", wb.selQuote, wb.selScopes)
	}
}
