package app

// 通知 → 来源会话（Orca sessionId 口径）守卫（2026-12-31 创始人：「能增加上吗」）：
// ① 通知带 session_id 时，「对话」打开对应来源会话（与岗位主会话分开存/载，不串历史）；
// ② 同一来源会话再次打开，历史还在；「返回主会话」回到岗位主会话，两边互不丢失；
// ③ 无 session_id 的旧通知回退既有行为（当前岗位主会话 + 引用通知）；
// ④ 来源会话顶部固定显示「来源会话 · 来源」+「返回主会话」。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cosWBSessionTestPath(t *testing.T) string {
	t.Helper()
	old := cosWBThreadsPathOverride
	path := filepath.Join(t.TempDir(), "threads.json")
	cosWBThreadsPathOverride = path
	t.Cleanup(func() { cosWBThreadsPathOverride = old })
	return path
}

func cosWBSessionMsgs(prefix string) []cosWorkChatMsg {
	return []cosWorkChatMsg{
		{RoleKey: "运营经理", Role: "user", Text: prefix + "问题"},
		{RoleKey: "运营经理", Role: "assistant", Text: prefix + "回答"},
	}
}

func cosWBSessionPanel() *cosPanel {
	return &cosPanel{
		client:  &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix:  "wbsess-",
		section: cosSecInbox,
	}
}

func TestCosWBChatQuoteCarriesSessionID(t *testing.T) {
	var it cosMention
	if err := json.Unmarshal([]byte(`{"id":"CHM-1","channel":"ops-room","sender":"张三","text":"请核对这条","session_id":"slack:ops-room:CHM-0"}`), &it); err != nil {
		t.Fatal(err)
	}
	if it.SessionID != "slack:ops-room:CHM-0" {
		t.Fatalf("通知应解析 session_id，实际 %q", it.SessionID)
	}
	q := cosWBChatQuoteFromMention(it)
	if q == nil || q.SessionID != "slack:ops-room:CHM-0" || q.ID != "CHM-1" {
		t.Fatalf("通知引用应带来源会话和通知 ID，实际 %+v", q)
	}
}

func TestCosWBNotifyOpensSourceSessionAndReturnsHome(t *testing.T) {
	cosWBSessionTestPath(t)
	panel := cosWBSessionPanel()
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(0))
	wi.role = "运营经理"
	wb.chat[wi.role] = cosWBSessionMsgs("主会话")
	cosWBThreadsEnsure(panel, wb) // 首次绑定身份（home）
	cosWBThreadsSavePanel(panel, wb)
	a := &App{}

	it := cosMention{ID: "CHM-1", Channel: "ops-room", Sender: "张三", Text: "请核对这条", SessionID: "slack:ops-room:CHM-1"}
	a.cosWBNotifyOpenChat(panel, it)
	if wb.sessionID != "slack:ops-room:CHM-1" {
		t.Fatalf("sessionID = %q", wb.sessionID)
	}
	if wb.sessionTitle != "张三 · ops-room" {
		t.Errorf("sessionTitle = %q", wb.sessionTitle)
	}
	if wb.notice == nil || wb.notice.ID != "CHM-1" || wb.notice.SessionID != it.SessionID {
		t.Fatalf("应把真实通知挂到来源会话输入区，notice=%+v", wb.notice)
	}
	if len(wb.chat[wi.role]) != 0 {
		t.Fatalf("来源会话不应混入岗位主会话消息，实际 %+v", wb.chat[wi.role])
	}
	// 在来源会话里产生一轮问答并落盘。
	wb.chat[wi.role] = append(cosWBSessionMsgs("来源会话"),
		cosWorkChatMsg{RoleKey: wi.role, Role: "user", Text: "引用问题", Quote: wb.notice},
	)
	wb.notice = nil
	cosWBThreadsSavePanel(panel, wb)

	a.cosWBSessionGoHome(panel)
	if wb.sessionID != "" || wb.sessionTitle != "" || wb.notice != nil {
		t.Fatalf("返回主会话应清来源标识与引用，session=%q title=%q notice=%+v", wb.sessionID, wb.sessionTitle, wb.notice)
	}
	home := wb.chat[wi.role]
	if len(home) != 2 || home[0].Text != "主会话问题" || home[1].Text != "主会话回答" {
		t.Fatalf("返回后应恢复主会话历史，实际 %+v", home)
	}
	// 从同一条通知再次进入：来源会话历史（含引用）仍在，主会话已被保存。
	a.cosWBNotifyOpenChat(panel, it)
	got := wb.chat[wi.role]
	if len(got) != 3 || !strings.HasPrefix(got[0].Text, "来源会话") || got[2].Text != "引用问题" {
		t.Fatalf("再次打开来源会话应恢复其历史，实际 %+v", got)
	}
	if got[2].Quote == nil || got[2].Quote.ID != "CHM-1" {
		t.Errorf("来源会话里的通知引用应持久化，实际 %+v", got[2].Quote)
	}
	// 无 session_id 的旧通知：回退当前岗位主会话并引用，不伪造来源会话。
	old := cosMention{ID: "CHM-OLD", Channel: "ops-room", Sender: "李四", Text: "旧通知"}
	a.cosWBNotifyOpenChat(panel, old)
	if wb.sessionID != "" {
		t.Errorf("无 session_id 的通知应回退主会话，实际 sessionID=%q", wb.sessionID)
	}
	if wb.notice == nil || wb.notice.ID != "CHM-OLD" || wb.notice.SessionID != "" {
		t.Errorf("回退主会话后应引用旧通知，notice=%+v", wb.notice)
	}
	if got := wb.chat[wi.role]; len(got) != 2 || got[0].Text != "主会话问题" {
		t.Errorf("旧通知回退后应显示主会话历史，实际 %+v", got)
	}
}

func TestCosWBThreadsStoreSessionIsolation(t *testing.T) {
	cosWBSessionTestPath(t)
	home := cosWBSessionMsgs("主会话")
	sess := cosWBSessionMsgs("来源会话")
	if err := cosWBThreadsStoreSaveMany("TEN-WI", "USR-OPS", map[string][]cosWorkChatMsg{"运营经理": home}); err != nil {
		t.Fatal(err)
	}
	if err := cosWBThreadsStoreSaveManySession("TEN-WI", "USR-OPS", "slack:ops-room:CHM-1",
		map[string][]cosWorkChatMsg{"运营经理": sess}); err != nil {
		t.Fatal(err)
	}
	gotHome := cosWBThreadsStoreLoadSession("TEN-WI", "USR-OPS", "")
	gotSess := cosWBThreadsStoreLoadSession("TEN-WI", "USR-OPS", "slack:ops-room:CHM-1")
	if len(gotHome["运营经理"]) != 2 || gotHome["运营经理"][0].Text != "主会话问题" {
		t.Errorf("主会话应独立保存，实际 %+v", gotHome)
	}
	if len(gotSess["运营经理"]) != 2 || gotSess["运营经理"][0].Text != "来源会话问题" {
		t.Errorf("来源会话应独立保存，实际 %+v", gotSess)
	}
	if other := cosWBThreadsStoreLoadSession("TEN-WI", "USR-OPS", "slack:ops-room:CHM-9"); len(other) != 0 {
		t.Errorf("其它来源会话不应串数据，实际 %+v", other)
	}
}

func TestCosWBNotifySourceSessionUIAndGoHome(t *testing.T) {
	cosWBSessionTestPath(t)
	panel := cosWBSessionPanel()
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(0))
	wi.role = "运营经理"
	wb.chat[wi.role] = cosWBSessionMsgs("主会话")
	cosWBThreadsEnsure(panel, wb)
	cosWBThreadsSavePanel(panel, wb)
	a := &App{}
	it := cosMention{ID: "CHM-UI", Channel: "ops-room", Sender: "张三", Text: "群里的真实通知",
		SessionID: "slack:ops-room:CHM-UI"}
	a.cosWBNotifyOpenChat(panel, it)
	wb.chat[wi.role] = cosWBSessionMsgs("来源会话")
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"来源会话 · 张三 · ops-room", "返回主会话", "来源会话问题", "来源会话回答"} {
		if !strings.Contains(texts, want) {
			t.Errorf("来源会话界面缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "主会话问题") {
		t.Errorf("来源会话界面不应显示主会话消息\n%s", texts)
	}
	if err := tt.Click("返回主会话"); err != nil {
		t.Fatalf("点返回主会话失败: %v", err)
	}
	tt.Frame()
	if wb.sessionID != "" {
		t.Errorf("点返回后应回到主会话，实际 sessionID=%q", wb.sessionID)
	}
	homeTexts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(homeTexts, "主会话问题") || strings.Contains(homeTexts, "返回主会话") {
		t.Errorf("返回后应显示主会话消息且不再有来源条\n%s", homeTexts)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(cosWBThreadsPathOverride), "threads.json")); err != nil {
		t.Errorf("会话线程文件未落盘: %v", err)
	}
}

func TestCosWBThreadsWebLocalStoragePersistence(t *testing.T) {
	oldMode, oldRead, oldWrite, oldOverride :=
		cosWBThreadsWebMode, cosWBThreadsWebRead, cosWBThreadsWebWrite, cosWBThreadsPathOverride
	t.Cleanup(func() {
		cosWBThreadsWebMode, cosWBThreadsWebRead, cosWBThreadsWebWrite, cosWBThreadsPathOverride =
			oldMode, oldRead, oldWrite, oldOverride
	})
	cosWBThreadsPathOverride = ""
	cosWBThreadsWebMode = true
	var mem []byte
	cosWBThreadsWebRead = func() ([]byte, bool) { return append([]byte(nil), mem...), true }
	cosWBThreadsWebWrite = func(b []byte) bool { mem = append([]byte(nil), b...); return true }
	// Web（WASM）没有可写 $HOME：主会话与来源会话线程走 localStorage 同一份 JSON；
	// 返回主线/重新打开来源会话/刷新页面都从这里读回，不再丢聊天记录。
	home := cosWBSessionMsgs("主会话")
	sess := cosWBSessionMsgs("来源会话")
	if err := cosWBThreadsStoreSaveMany("TEN-WI", "USR-OPS", map[string][]cosWorkChatMsg{"运营经理": home}); err != nil {
		t.Fatalf("Web 主会话保存失败: %v", err)
	}
	if len(mem) == 0 {
		t.Fatal("Web 模式应写入 localStorage（内存替身）")
	}
	if err := cosWBThreadsStoreSaveManySession("TEN-WI", "USR-OPS", "slack:ops-room:CHM-1",
		map[string][]cosWorkChatMsg{"运营经理": sess}); err != nil {
		t.Fatalf("Web 来源会话保存失败: %v", err)
	}
	gotHome := cosWBThreadsStoreLoadSession("TEN-WI", "USR-OPS", "")
	gotSess := cosWBThreadsStoreLoadSession("TEN-WI", "USR-OPS", "slack:ops-room:CHM-1")
	if len(gotHome["运营经理"]) != 2 || gotHome["运营经理"][0].Text != "主会话问题" {
		t.Fatalf("Web 主会话恢复失败: %+v", gotHome)
	}
	if len(gotSess["运营经理"]) != 2 || gotSess["运营经理"][0].Text != "来源会话问题" {
		t.Fatalf("Web 来源会话恢复失败: %+v", gotSess)
	}
	// 同一份 localStorage JSON 里两个线程键都在（home 与 session: 分开）。
	if !strings.Contains(string(mem), "|home") || !strings.Contains(string(mem), "|session:slack:ops-room:CHM-1") {
		t.Errorf("localStorage 应同时保留主会话与来源会话两个线程键: %s", string(mem))
	}
}
