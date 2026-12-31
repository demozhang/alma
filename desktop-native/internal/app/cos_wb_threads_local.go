package app

// 本地会话（2026-12-31 第 2 批，Orca Bot chats / fork / rewind 的本地版）：
//   - 一个身份+岗位下可有多个本地会话；用 wb.sessionID="local:<id>" 复用既有线程存储
//     （线程 key = session:local:<id>），不新建表、不改后端；主会话仍是 home，真实通知来源会话仍是 session:<id>。
//   - 新建/切换/分叉只影响本机对话记录；分叉=复制到某条消息为止的前缀到新会话；回退=删除该用户消息及
//     后续本地消息并把原话放回输入框（需确认）。明确不回滚审批/委托/订单/源端业务。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWBThreadTitle 当前会话展示标题：真实来源会话用 sessionTitle；本地会话取首条用户消息；不在会话里返回空。
func cosWBThreadTitle(wb *cosWBState, roleKey string) string {
	if wb == nil {
		return ""
	}
	if !strings.HasPrefix(strings.TrimSpace(wb.sessionID), "local:") {
		return strings.TrimSpace(wb.sessionTitle)
	}
	for _, m := range wb.chat[roleKey] {
		if m.Role == "user" && strings.TrimSpace(m.Text) != "" {
			return cosChatStreamClip(strings.TrimSpace(strings.ReplaceAll(m.Text, "\n", " ")), 32)
		}
	}
	return ""
}

// cosWBThreadSwitchLocal 切到指定本地会话（空 sessionID = 岗位主会话）；正在回答时不切，避免串写。
func (a *App) cosWBThreadSwitchLocal(s *cosPanel, sessionID string) {
	wb := cosWBGet()
	sessionID = strings.TrimSpace(sessionID)
	if wb == nil || wb.busy || s == nil || s.client == nil {
		return
	}
	if strings.TrimSpace(wb.sessionID) == sessionID {
		return
	}
	roleKey := cosWBChatRoleKey(s)
	cosWBDraftStore(wb, roleKey, wb.sessionID)
	wb.sessionID, wb.sessionTitle, wb.notice = sessionID, "", nil
	wb.queue = map[string][]string{}
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	wb.rewindPending, wb.rewindAt, wb.rewindRole = false, 0, ""
	wb.chatErr = ""
	wb.findJumpKey = ""
	wb.scrollToEnd = true
	wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
	cosWBThreadsEnsure(s, wb)
	cosWBDraftRestore(wb, roleKey, wb.sessionID)
}

// cosWBThreadNewLocal 新建一个空本地会话并切过去；首条消息发出时随既有线程存储落盘。
func (a *App) cosWBThreadNewLocal(s *cosPanel) {
	// 以纳秒生成 id；同机同一账号内再经租户/账号/岗位/线程 key 隔离。
	sid := fmt.Sprintf("local:%d", time.Now().UnixNano())
	a.cosWBThreadSwitchLocal(s, sid)
}

// cosWBThreadFork 从当前岗位会话的第 upTo 条消息（含）分叉出新本地会话：
// 原会话不动；新会话复制该前缀（当前岗位）并切过去；不影响其它岗位线程。
func (a *App) cosWBThreadFork(s *cosPanel, roleKey string, upTo int) {
	wb := cosWBGet()
	if wb == nil || wb.busy || s == nil || s.client == nil {
		return
	}
	msgs := wb.chat[roleKey]
	if upTo < 0 || upTo >= len(msgs) {
		return
	}
	prefix := append([]cosWorkChatMsg(nil), msgs[:upTo+1]...)
	tenant, _ := s.client.tenantInfo()
	if strings.TrimSpace(tenant) == "" {
		wb.chatErr = "未登录，不能分叉本地会话"
		return
	}
	uid, email, _, _, _ := s.client.myIdentity()
	user := cosWBThreadsAccount(uid, email)
	// 先把当前会话存盘（含刚产生的消息），再写新会话；失败不切会话。
	cosWBThreadsSavePanel(s, wb)
	newSID := fmt.Sprintf("local:%d", time.Now().UnixNano())
	if err := cosWBThreadsStoreSaveManySession(tenant, user, newSID, map[string][]cosWorkChatMsg{roleKey: prefix}); err != nil {
		wb.chatErr = "分叉保存失败：" + err.Error()
		return
	}
	roleScopeKey := cosWBChatRoleKey(s)
	cosWBDraftStore(wb, roleScopeKey, wb.sessionID)
	wb.sessionID, wb.sessionTitle, wb.notice = newSID, "", nil
	wb.queue = map[string][]string{}
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	wb.rewindPending, wb.rewindAt, wb.rewindRole = false, 0, ""
	wb.chatErr = ""
	wb.scrollToEnd = true
	wb.selQuote, wb.selScopes = cosWBSelQuoteState{}, nil
	cosWBThreadsEnsure(s, wb)
	cosWBDraftRestore(wb, roleScopeKey, wb.sessionID)
}

// cosWBThreadMenuLimitHint 会话菜单里的本机存储口径说明：把上限与超出后的后果提前告知，
// 避免旧会话/旧消息被清理时用户毫不知情（存储常量见 cos_workbench_thread_store.go）。
func cosWBThreadMenuLimitHint() string {
	return fmt.Sprintf("本地记录仅存本机：最多 %d 个会话 / 每个最近 %d 条消息 / 总大小上限 1 MiB；超出会清理最早内容",
		cosWBThreadsMaxThreads, cosWBThreadsMaxMessages)
}

// cosWBThreadMenu 会话菜单：主会话、本地会话列表（真实线程文件，按岗位）、新建本地会话。
// 仅本地记录；真实通知来源会话不列在这里。
func (a *App) cosWBThreadMenu(s *cosPanel, wb *cosWBState, roleKey string) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		if wb == nil || s == nil || s.client == nil {
			m.Item("会话信息不可用").Disabled(true)
			return
		}
		tenant, _ := s.client.tenantInfo()
		uid, email, _, _, _ := s.client.myIdentity()
		user := cosWBThreadsAccount(uid, email)
		sid := strings.TrimSpace(wb.sessionID)
		homeLabel := "主会话"
		if sid == "" {
			homeLabel += "（当前）"
		}
		if m.Item(homeLabel).Chosen() {
			a.cosWBThreadSwitchLocal(s, "")
		}
		threads := cosWBThreadsListLocal(tenant, user, roleKey)
		currentFound := false
		for _, th := range threads {
			label := th.Title
			if th.UpdatedAt > 0 {
				label += " · " + time.UnixMilli(th.UpdatedAt).Format("01-02 15:04")
			}
			if th.SessionID == sid {
				label += "（当前）"
				currentFound = true
			}
			if m.Item(label).Chosen() {
				a.cosWBThreadSwitchLocal(s, th.SessionID)
			}
		}
		if strings.HasPrefix(sid, "local:") && !currentFound {
			m.Item("当前本地会话（新，尚未保存）").Disabled(true)
		}
		m.Separator()
		if m.Item("＋ 新建本地会话").Chosen() {
			a.cosWBThreadNewLocal(s)
		}
		if len(threads) > 0 {
			m.Item("本地会话仅保存在本机；不回滚审批/委托/订单").Disabled(true)
		}
		m.Item(cosWBThreadMenuLimitHint()).Disabled(true)
	}
}

// cosWBRewindRequest 请求回退到某条用户消息（需在 UI 二次确认后才执行）。带图消息不提供回退。
func cosWBRewindRequest(roleKey string, idx int) {
	wb := cosWBGet()
	if wb == nil || wb.busy || roleKey == "" {
		return
	}
	msgs := wb.chat[roleKey]
	if idx < 0 || idx >= len(msgs) {
		return
	}
	u := msgs[idx]
	if u.Role != "user" || strings.TrimSpace(u.Text) == "" || len(u.Images) > 0 {
		return
	}
	wb.rewindPending, wb.rewindAt, wb.rewindRole = true, idx, roleKey
}

func (a *App) cosWBRewindCancel() {
	wb := cosWBGet()
	if wb == nil {
		return
	}
	wb.rewindPending, wb.rewindAt, wb.rewindRole = false, 0, ""
}

// cosWBConfirmRewind 确认回退：删当前岗位会话该用户消息及之后的本地消息，原话放回输入框；
// 保留原通知/消息引用；不影响任何服务端业务；回退后清掉本岗位队列以免错配上下文。
func (a *App) cosWBConfirmRewind(s *cosPanel, roleKey string) {
	wb := cosWBGet()
	if wb == nil || wb.busy || !wb.rewindPending || wb.rewindRole != roleKey {
		return
	}
	msgs := wb.chat[roleKey]
	idx := wb.rewindAt
	if idx < 0 || idx >= len(msgs) || msgs[idx].Role != "user" {
		wb.rewindPending, wb.rewindAt, wb.rewindRole = false, 0, ""
		return
	}
	u := msgs[idx]
	wb.chat[roleKey] = append([]cosWorkChatMsg(nil), msgs[:idx]...)
	wb.input = u.Text
	wb.chatErr = ""
	wb.notice = nil
	if u.Quote != nil {
		q := *u.Quote
		wb.notice = &q
	}
	if wb.queue != nil {
		delete(wb.queue, roleKey)
	}
	wb.stopThenSend, wb.stopThenSendRole = false, ""
	wb.rewindPending, wb.rewindAt, wb.rewindRole = false, 0, ""
	wb.focusComposer = true
	wb.scrollToEnd = true
	cosWBThreadsSavePanel(s, wb)
}

// cosWBRewindBar 输入区上方的回退确认条：写清会删本地消息、不回滚业务，二次确认才执行。
func (a *App) cosWBRewindBar(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, roleKey string) {
	if wb == nil || !wb.rewindPending || wb.rewindRole != roleKey {
		return
	}
	preview := ""
	if wb.rewindAt >= 0 && wb.rewindAt < len(wb.chat[roleKey]) {
		preview = cosChatStreamClip(strings.TrimSpace(wb.chat[roleKey][wb.rewindAt].Text), 40)
	}
	ui.Row(c).FillWidth().Shrink(0).Margin(0, 0, 8, 0).Padding(6, 8).Radius(8).
		Border(1, p.Border).Background(cosWBOrangeBg(p).Alpha(0.4)).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "回退会删除本地这条及之后的消息（不回滚审批/委托/订单）："+preview).
			FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		if mgBtn(c.Key(s.key("wb-rewind-confirm")), p, btnOpt{
			V: btnPrimary, Sm: true, Label: "确认回退",
		}).Shrink(0).Clicked() {
			a.cosWBConfirmRewind(s, roleKey)
		}
		if mgBtn(c.Key(s.key("wb-rewind-cancel")), p, btnOpt{
			V: btnGhost, Sm: true, Label: "取消回退",
		}).Shrink(0).Clicked() {
			a.cosWBRewindCancel()
		}
	})
}
