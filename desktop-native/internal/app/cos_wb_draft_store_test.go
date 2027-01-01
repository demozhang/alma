package app

// 2027-01-02 P0：工作台草稿落盘（跨重启恢复文字/引用/待发 @；图片/附件不落盘并如实提示）
// 与 ↑ 历史回填的验收测试。所有落盘使用 t.TempDir() 注入路径，不写真实 home。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosWBDraftStoreTestReset(t *testing.T) string {
	t.Helper()
	oldPath := cosWBDraftsPathOverride
	t.Cleanup(func() {
		cosWBDraftsPathOverride = oldPath
		cosWBDraftsMu.Lock()
		cosWBDraftsLastErr = nil
		cosWBDraftsMu.Unlock()
	})
	path := filepath.Join(t.TempDir(), cosWBDraftsFileName)
	cosWBDraftsPathOverride = path
	return path
}

func cosWBDraftStoreTestRead(t *testing.T, path string) cosWBDraftsFile {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取草稿文件失败: %v", err)
	}
	var f cosWBDraftsFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("解析草稿文件失败: %v\n%s", err, raw)
	}
	return f
}

func TestCosWBDraftStoreRoundTripAcrossRestart(t *testing.T) {
	cosWBThreadTestReset(t)
	path := cosWBDraftStoreTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS", email: "ops@example.com"}
	panel := &cosPanel{client: c, prefix: "wbd-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	roleKey := roleKeyForChat(wi.role)
	cosWBThreadsEnsure(panel, wb)

	wb.input = "未发出的草稿"
	wb.notice = &cosWBChatQuote{Kind: "notice", Sender: "系统", Text: "待办提醒", RoleKey: roleKey}
	wb.pendingMentions = []cosWBMentionMember{{ID: "U1", DisplayName: "张三"}}
	wb.images = []string{"data:image/png;base64,AAA"}
	wb.attachments = []cosWBPendingAttachment{{Name: "a.pdf", Bytes: 3, Base64: "eA=="}}
	cosWBDraftPersistFor(panel, wb, roleKey)
	if wb.draftUnsaved {
		t.Fatalf("正常写盘不应标未保存: %v", cosWBDraftsLastErr)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("草稿文件未生成: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("草稿文件权限 = %o，want 600", perm)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "base64") || strings.Contains(string(raw), "AAA") || strings.Contains(string(raw), "eA==") {
		t.Fatalf("图片/附件（base64）不应写进草稿文件: %s", raw)
	}
	f := cosWBDraftStoreTestRead(t, path)
	if f.Version != cosWBDraftsStoreVersion || len(f.Drafts) != 1 {
		t.Fatalf("草稿文件内容不对: %+v", f)
	}
	key := cosWBThreadKey("TEN-WI", "USR-OPS", roleKey, cosWBThreadsHomeThread)
	sd, ok := f.Drafts[key]
	if !ok || sd.Input != "未发出的草稿" || sd.Notice == nil || sd.Notice.Text != "待办提醒" ||
		len(sd.Mentions) != 1 || !sd.HadAttachments {
		t.Fatalf("草稿槽内容不对: key=%q value=%+v", key, sd)
	}
	if sd.Notice.RoleKey != "" {
		t.Fatalf("通知引用的 RoleKey 不应落盘（由槽位补）: %+v", sd.Notice)
	}

	// 模拟重启：清空运行时全局，按同一身份重新绑定并恢复。
	cosWISt, cosWBSt = nil, nil
	wi2, wb2 := cosWBTestGlobals(t, panel, cosWBTestData(1))
	cosWBThreadsEnsure(panel, wb2)
	cosWBDraftRestore(wb2, roleKeyForChat(wi2.role), "")
	if wb2.input != "未发出的草稿" || wb2.notice == nil || wb2.notice.Text != "待办提醒" ||
		wb2.notice.RoleKey != roleKey || len(wb2.pendingMentions) != 1 || wb2.pendingMentions[0].ID != "U1" {
		t.Fatalf("重启后草稿未完整恢复: input=%q notice=%+v mentions=%+v", wb2.input, wb2.notice, wb2.pendingMentions)
	}
	if len(wb2.images) != 0 || len(wb2.attachments) != 0 {
		t.Fatalf("图片/附件不应随草稿恢复: images=%d attachments=%d", len(wb2.images), len(wb2.attachments))
	}
	if !wb2.draftLostAttach {
		t.Fatal("原草稿带过图片/附件时应提示重新添加")
	}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "上次草稿里的图片/附件不随草稿保存，请重新添加") || !strings.Contains(texts, "知道了") {
		t.Errorf("恢复草稿应提示图片/附件需重新添加\n%s", texts)
	}
	if err := tt.Click("知道了"); err != nil {
		t.Fatalf("点击知道了失败: %v", err)
	}
	tt.Frame()
	if wb2.draftLostAttach {
		t.Fatal("点「知道了」后应关闭提示")
	}
	if cosWBSt != wb2 {
		t.Fatal("测试全局状态异常")
	}
}

func TestCosWBDraftUnsavedMarkerOnWriteFailure(t *testing.T) {
	cosWBThreadTestReset(t)
	oldPath := cosWBDraftsPathOverride
	t.Cleanup(func() {
		cosWBDraftsPathOverride = oldPath
		cosWBDraftsMu.Lock()
		cosWBDraftsLastErr = nil
		cosWBDraftsMu.Unlock()
	})
	cosWBDraftsPathOverride = t.TempDir() // 目录路径不可当作文件写 → 写盘失败
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbdu-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	roleKey := roleKeyForChat(wi.role)
	cosWBThreadsEnsure(panel, wb)

	cosWBSt = wb // ensure render uses the same state as persist
	wb.input = "写不进去的草稿"
	cosWBDraftPersistFor(panel, wb, roleKey)
	if !wb.draftUnsaved {
		t.Fatal("写盘失败应标未保存，不冒充已保存")
	}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "草稿仅本次运行保留（未保存）") {
		t.Errorf("写盘失败应在输入区上方如实提示未保存\n%s", texts)
	}
	if strings.Contains(texts, "已保存") {
		t.Errorf("未保存时不应声称已保存\n%s", texts)
	}

	// 恢复到可写路径后再次保存：未保存提示消失，文件里有草稿。
	cosWBDraftsPathOverride = filepath.Join(t.TempDir(), cosWBDraftsFileName)
	cosWBDraftPersistFor(panel, wb, roleKey)
	if wb.draftUnsaved {
		t.Fatalf("恢复可写路径后不应仍标未保存: %v", cosWBDraftsLastErr)
	}
	f := cosWBDraftStoreTestRead(t, cosWBDraftsPathOverride)
	if len(f.Drafts) != 1 {
		t.Fatalf("应写入 1 个草稿槽: %+v", f)
	}
}

func TestCosWBComposerTypingPersistsDraftAndSendClearsIt(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	oldHist := wbHistory
	wbHistory = &inputHistory{pref: "cos.workbench.history.byBox", loaded: true}
	t.Cleanup(func() { wbHistory = oldHist })
	cosWBThreadTestReset(t)
	path := cosWBDraftStoreTestReset(t)

	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbd-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	roleKey := roleKeyForChat(wi.role)
	cosWBThreadsEnsure(panel, wb)
	a := &App{}
	wb.focusComposer = true
	tt := cosWBRenderTester(t, a, panel)
	tt.Frame()
	tt.Type("输入中的草稿")
	tt.Frame()
	if wb.input != "输入中的草稿" {
		t.Fatalf("输入未绑定: %q", wb.input)
	}
	f := cosWBDraftStoreTestRead(t, path)
	key := cosWBThreadKey("TEN-WI", "USR-OPS", roleKey, cosWBThreadsHomeThread)
	if sd, ok := f.Drafts[key]; !ok || sd.Input != "输入中的草稿" {
		t.Fatalf("输入变化应自动落盘: key=%q file=%+v", key, f)
	}
	if wb.draftUnsaved {
		t.Fatalf("自动落盘不应标未保存: %v", cosWBDraftsLastErr)
	}

	// ↑ 历史：先发一条，随后空框 Up 回填；Down 回到空框。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"好\",\"model\":\"test-model\"}}\n\n")
	}))
	defer srv.Close()
	c.base, c.hc = srv.URL, srv.Client()
	if !a.cosWBSend(panel, wb.input) {
		t.Fatalf("发送失败: %v", wb.chatErr)
	}
	cosWBChatWait(t, "发送完成", func() bool { return !wb.busy && len(wb.chat[roleKey]) == 2 })
	f = cosWBDraftStoreTestRead(t, path)
	if _, ok := f.Drafts[key]; ok {
		t.Fatalf("发送成功后应删除当前草稿槽: %+v", f)
	}
	box := cosWBHistoryBoxKey(panel, roleKey, "")
	items := wbHistory.items(box)
	if len(items) != 1 || items[0] != "输入中的草稿" {
		t.Fatalf("发送后应记入本岗位会话的 ↑ 历史: box=%q items=%v", box, items)
	}
	// 空输入框 Up 回填最近一条，Down 回到空框。
	wb.input = ""
	wb.focusComposer = true
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if wb.input != "输入中的草稿" {
		t.Fatalf("空框 Up 应回填最近发送: %q", wb.input)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if wb.input != "" {
		t.Fatalf("Down 应回到空框: %q", wb.input)
	}
}

func TestCosWBHistoryIsolatedByRoleAndSession(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	oldHist := wbHistory
	wbHistory = &inputHistory{pref: "cos.workbench.history.byBox", loaded: true}
	t.Cleanup(func() { wbHistory = oldHist })
	cosWBThreadTestReset(t)

	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS", email: "ops@example.com"}
	panel := &cosPanel{client: c, prefix: "wbh-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	roleKey := roleKeyForChat(wi.role)
	cosWBThreadsEnsure(panel, wb)

	boxHome := cosWBHistoryBoxKey(panel, roleKey, "")
	boxLocal := cosWBHistoryBoxKey(panel, roleKey, "local:one")
	boxOtherRole := cosWBHistoryBoxKey(panel, "财务经理", "")
	if boxHome == boxLocal || boxHome == boxOtherRole || boxLocal == boxOtherRole {
		t.Fatalf("历史盒键应按租户/账号/岗位/会话隔离: %q %q %q", boxHome, boxLocal, boxOtherRole)
	}
	wbHistory.Add(boxHome, "主会话的问题")
	wbHistory.Add(boxLocal, "本地会话的问题")
	if got := wbHistory.items(boxOtherRole); len(got) != 0 {
		t.Fatalf("别岗位不应共享历史: %v", got)
	}
	// 同一问题连续发送折叠，不重复堆叠。
	wbHistory.Add(boxHome, "主会话的问题")
	if got := wbHistory.items(boxHome); len(got) != 1 {
		t.Fatalf("连续重复应折叠: %v", got)
	}
	// 当前主会话 Up 只取主会话历史。
	wb.input = ""
	wb.focusComposer = true
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if wb.input != "主会话的问题" {
		t.Fatalf("主会话 Up 应取主会话历史: %q", wb.input)
	}
	if wb.draftUnsaved {
		t.Fatalf("测试环境不应写真实 home")
	}
}
