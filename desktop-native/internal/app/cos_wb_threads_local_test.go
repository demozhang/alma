package app

// 2026-12-31 第 2 批测试：本地会话（列表/新建/切换/分叉）与本地回退（需确认、回填输入框、不回滚业务）。

import (
	"strings"
	"testing"
	"time"
)

func cosWBThreadLocalSeed(t *testing.T) (*App, *cosPanel, *cosWorkInboxState, *cosWBState, string) {
	t.Helper()
	cosWBThreadTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS", email: "ops@example.com"}
	panel := &cosPanel{client: c, prefix: "wbtl-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	roleKey := roleKeyForChat(wi.role)
	now := time.Now().UnixMilli()
	wb.chat[roleKey] = []cosWorkChatMsg{
		{RoleKey: roleKey, Role: "user", Text: "第一问", SentAt: now},
		{RoleKey: roleKey, Role: "assistant", Text: "第一答", StartedAt: now, WorkedSeconds: 1},
		{RoleKey: roleKey, Role: "user", Text: "第二问", SentAt: now},
		{RoleKey: roleKey, Role: "assistant", Text: "第二答", StartedAt: now, WorkedSeconds: 1},
	}
	return &App{}, panel, wi, wb, roleKey
}

func TestCosWBThreadForkCopiesPrefixAndSwitches(t *testing.T) {
	a, panel, _, wb, roleKey := cosWBThreadLocalSeed(t)
	// 先让当前主会话线程被识别（模拟正常进入工作台后已 ensure）。
	cosWBThreadsEnsure(panel, wb)
	cosWBThreadsSavePanel(panel, wb)
	a.cosWBThreadFork(panel, roleKey, 1)
	if !strings.HasPrefix(wb.sessionID, "local:") {
		t.Fatalf("分叉后应切到本地会话: sessionID=%q", wb.sessionID)
	}
	forkSID := wb.sessionID
	forkMsgs := wb.chat[roleKey]
	if len(forkMsgs) != 2 || forkMsgs[0].Text != "第一问" || forkMsgs[1].Text != "第一答" {
		t.Fatalf("分叉应复制到该消息为止的前缀: %+v", forkMsgs)
	}
	home := cosWBThreadsStoreLoad("TEN-WI", "USR-OPS", roleKey, cosWBThreadsHomeThread)
	if len(home) != 4 {
		t.Fatalf("原主会话不应被改动，仍应 4 条，got %d", len(home))
	}
	list := cosWBThreadsListLocal("TEN-WI", "USR-OPS", roleKey)
	if len(list) != 1 || list[0].SessionID != forkSID || list[0].Title != "第一问" || list[0].Messages != 2 {
		t.Fatalf("本地会话列表不对: %+v", list)
	}
	// 新建另一个本地会话（空）并切回主会话。
	a.cosWBThreadNewLocal(panel)
	if wb.sessionID == forkSID || !strings.HasPrefix(wb.sessionID, "local:") {
		t.Fatalf("新建本地会话应换新 id: %q", wb.sessionID)
	}
	if len(wb.chat[roleKey]) != 0 {
		t.Fatalf("新本地会话应为空: %+v", wb.chat[roleKey])
	}
	a.cosWBThreadSwitchLocal(panel, "")
	if wb.sessionID != "" || len(wb.chat[roleKey]) != 4 {
		t.Fatalf("切回主会话应恢复 4 条: sid=%q msgs=%d", wb.sessionID, len(wb.chat[roleKey]))
	}
	// 再切回第一个分叉会话应恢复前缀。
	a.cosWBThreadSwitchLocal(panel, forkSID)
	if wb.sessionID != forkSID || len(wb.chat[roleKey]) != 2 || wb.chat[roleKey][0].Text != "第一问" {
		t.Fatalf("切回分叉会话应恢复前缀: %+v", wb.chat[roleKey])
	}
}

func TestCosWBThreadMenuShowsLocalAndCreatesNew(t *testing.T) {
	a, panel, _, wb, roleKey := cosWBThreadLocalSeed(t)
	cosWBThreadsEnsure(panel, wb)
	cosWBThreadsSavePanel(panel, wb)
	a.cosWBThreadFork(panel, roleKey, 1) // 生成一个本地会话，供菜单列出
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("会话"); err != nil {
		t.Fatalf("找不到会话菜单按钮: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"主会话", "第一问", "＋ 新建本地会话"} {
		if !strings.Contains(texts, want) {
			t.Errorf("会话菜单缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("＋ 新建本地会话"); err != nil {
		t.Fatalf("找不到新建本地会话: %v", err)
	}
	tt.Frame()
	if !strings.HasPrefix(wb.sessionID, "local:") || len(wb.chat[roleKey]) != 0 {
		t.Fatalf("新建后应切到空本地会话: sid=%q msgs=%d", wb.sessionID, len(wb.chat[roleKey]))
	}
}

func TestCosWBRewindNeedsConfirmAndRestoresInput(t *testing.T) {
	a, panel, wi, wb, roleKey := cosWBThreadLocalSeed(t)
	_ = wi
	// 越权/错误角色确认不应生效。
	cosWBRewindRequest(roleKey, 2)
	if !wb.rewindPending || wb.rewindAt != 2 {
		t.Fatalf("回退请求未挂起: pending=%v at=%d", wb.rewindPending, wb.rewindAt)
	}
	a.cosWBConfirmRewind(panel, "另一个岗位")
	if len(wb.chat[roleKey]) != 4 {
		t.Fatalf("错误岗位确认不应删除消息: %d", len(wb.chat[roleKey]))
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"确认回退", "取消回退", "不回滚审批/委托/订单", "第二问"} {
		if !strings.Contains(texts, want) {
			t.Errorf("回退确认条缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("取消回退"); err != nil {
		t.Fatalf("找不到取消回退: %v", err)
	}
	tt.Frame()
	if wb.rewindPending || len(wb.chat[roleKey]) != 4 {
		t.Fatal("取消回退不应删除消息")
	}
	// 再请求并确认：删第二问及之后，原话回填输入框。
	cosWBRewindRequest(roleKey, 2)
	tt.Frame()
	if err := tt.Click("确认回退"); err != nil {
		t.Fatalf("找不到确认回退: %v", err)
	}
	tt.Frame()
	if wb.rewindPending {
		t.Fatal("确认后应清掉回退状态")
	}
	if len(wb.chat[roleKey]) != 2 || wb.chat[roleKey][0].Text != "第一问" || wb.chat[roleKey][1].Text != "第一答" {
		t.Fatalf("回退后应只剩前缀: %+v", wb.chat[roleKey])
	}
	if wb.input != "第二问" {
		t.Fatalf("回退后原话应放回输入框: %q", wb.input)
	}
	home := cosWBThreadsStoreLoad("TEN-WI", "USR-OPS", roleKey, cosWBThreadsHomeThread)
	if len(home) != 2 {
		t.Fatalf("回退应同步保存本地线程（2 条），got %d", len(home))
	}
}
