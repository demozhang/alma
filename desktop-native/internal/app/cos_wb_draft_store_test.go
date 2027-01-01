package app

// 2027-01-02 P0：工作台草稿落盘（跨重启恢复文字/引用/待发 @；图片/附件不落盘并如实提示）
// 与 ↑ 历史回填的验收测试。所有落盘使用 t.TempDir() 注入路径，不写真实 home。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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

// 独立审查修复：取消引用通知 / 关掉「重新添加图片附件」提示后，下一帧和重启都不能被草稿池还原；
// 同时覆盖真实首次进入（rolePinned=false、roleTenant 空）走 cosWBInitRole 的恢复路径。
func TestCosWBDraftNoticeClearAndLostAttachAckSurviveReload(t *testing.T) {
	cosWBThreadTestReset(t)
	path := cosWBDraftStoreTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS", email: "ops@example.com"}
	panel := &cosPanel{client: c, prefix: "wbdr-"}
	roleKey := "运营经理"

	// 先按正常路径写一份含通知引用 + 曾带附件的落盘草稿。
	{
		oldWI, oldWB := cosWISt, cosWBSt
		wi := &cosWorkInboxState{tenant: "TEN-WI", data: cosWBTestData(1), role: roleKey,
			busy: map[string]bool{}, actErr: map[string]string{}}
		wb := &cosWBState{tenant: "TEN-WI", roleTenant: "TEN-WI", rolePinned: true, chat: map[string][]cosWorkChatMsg{}}
		cosWISt, cosWBSt = wi, wb
		wb.notice = &cosWBChatQuote{Kind: "notice", Sender: "系统", Text: "待办提醒", RoleKey: roleKey}
		wb.attachments = []cosWBPendingAttachment{{Name: "a.pdf", Bytes: 3, Base64: "eA=="}}
		cosWBDraftPersistFor(panel, wb, roleKey)
		cosWISt, cosWBSt = oldWI, oldWB
	}
	if f := cosWBDraftStoreTestRead(t, path); len(f.Drafts) != 1 {
		t.Fatalf("应先写入 1 个草稿槽: %+v", f)
	}

	freshBoot := func() (*cosPanel, *cosWorkInboxState, *cosWBState) {
		oldWI, oldWB := cosWISt, cosWBSt
		t.Cleanup(func() { cosWISt, cosWBSt = oldWI, oldWB })
		wi := &cosWorkInboxState{tenant: "TEN-WI", data: cosWBTestData(1),
			busy: map[string]bool{}, actErr: map[string]string{}}
		wb := &cosWBState{tenant: "TEN-WI", chat: map[string][]cosWorkChatMsg{}}
		cosWISt, cosWBSt = wi, wb
		cosWBThreadsEnsure(panel, wb)
		return panel, wi, wb
	}

	// 首次进入：InitRole 默认落在登录人岗位并恢复草稿（引用条 + 丢失附件提示）。
	p1, _, wb1 := freshBoot()
	a := &App{}
	tt := cosWBRenderTester(t, a, p1)
	if wb1.notice == nil || wb1.notice.Text != "待办提醒" {
		t.Fatalf("首次进入应恢复草稿里的通知引用: %+v", wb1.notice)
	}
	if !wb1.draftLostAttach {
		t.Fatal("首次进入应提示原草稿含图片/附件")
	}
	if err := tt.Click("知道了"); err != nil {
		t.Fatalf("点击知道了失败: %v", err)
	}
	for range 3 {
		tt.Frame()
	}
	if wb1.draftLostAttach {
		t.Fatal("点「知道了」后多帧都不应被草稿还原提示")
	}
	// 「知道了」本身也要写回草稿：槽里 HadAttachments 已清掉、通知引用仍在；
	// 否则下次载入/重启又会提示重新添加。
	if f := cosWBDraftStoreTestRead(t, path); len(f.Drafts) != 1 {
		t.Fatalf("点「知道了」后应保留 1 个草稿槽且已写回: %+v", f)
	} else {
		for _, sd := range f.Drafts {
			if sd.HadAttachments || sd.Notice == nil {
				t.Fatalf("点「知道了」后落盘应为 HadAttachments=false 且通知引用仍在: %+v", sd)
			}
		}
	}
	// 丢弃引用后多帧也不能被还原。
	if err := tt.Click("取消引用通知"); err != nil {
		t.Fatalf("点击取消引用通知失败: %v", err)
	}
	for range 3 {
		tt.Frame()
	}
	if wb1.notice != nil {
		t.Fatalf("点「取消引用通知」后多帧都不应被草稿还原: %+v", wb1.notice)
	}
	if f := cosWBDraftStoreTestRead(t, path); len(f.Drafts) != 0 {
		t.Fatalf("清空引用与附件记录后落盘草稿应删除该槽（重启不再回来）: %+v", f.Drafts)
	}

	// 再模拟重启：确认引用与「重新添加附件」提示都不再出现。
	p2, wi2, wb2 := freshBoot()
	tt2 := cosWBRenderTester(t, a, p2)
	if wb2.notice != nil {
		t.Fatalf("重启后不应恢复已取消的通知引用: %+v", wb2.notice)
	}
	if wb2.draftLostAttach {
		t.Fatal("重启后不应再次提示「重新添加图片/附件」")
	}
	texts := strings.Join(tt2.Texts(), "\n")
	if strings.Contains(texts, "取消引用通知") || strings.Contains(texts, "请重新添加") {
		t.Errorf("重启后不应再出现已关闭的草稿提示:\n%s", texts)
	}
	if i := wi2.role; i != roleKey {
		t.Fatalf("首次进入仍应落在登录人岗位: %q", i)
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

// 草稿按「租户 + 账号」隔离：切租户先按旧身份写回、清空内存、按新身份载入；
// 新租户看不到旧租户草稿，切回旧租户仍能恢复文字与通知引用。
func TestCosWBDraftStoreTenantIsolation(t *testing.T) {
	cosWBThreadTestReset(t)
	cosWBDraftStoreTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-A", email: "a@example.com"}
	panel := &cosPanel{client: c, prefix: "wbtt-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(1))
	roleKey := "运营经理"
	cosWBThreadsEnsure(panel, wb)

	wb.input = "租户 A 的草稿"
	wb.notice = &cosWBChatQuote{Kind: "notice", Sender: "系统", Text: "A 通知", RoleKey: roleKey}
	cosWBDraftPersistFor(panel, wb, roleKey)
	if got := cosWBDraftLoadIdentity("TEN-WI", "USR-A"); len(got) == 0 ||
		got[cosWBDraftScopeKey(roleKey, "")].Input != "租户 A 的草稿" {
		t.Fatalf("租户 A 的草稿应按 A 身份落盘: %+v", got)
	}
	if got := cosWBDraftLoadIdentity("TEN-OTHER", "USR-B"); len(got) != 0 {
		t.Fatalf("租户 B 不应看到租户 A 的草稿: %+v", got)
	}

	a := &App{}
	c.mu.Lock()
	c.tenant, c.userID, c.email = "TEN-OTHER", "USR-B", "b@example.com"
	c.mu.Unlock()
	a.cosWBSyncTenant(panel)
	if wb.tenant != "TEN-OTHER" || wb.input != "" || wb.notice != nil || len(wb.drafts) != 0 {
		t.Fatalf("切租户应清空输入/引用且不带入旧租户草稿: tenant=%q input=%q notice=%+v drafts=%d",
			wb.tenant, wb.input, wb.notice, len(wb.drafts))
	}

	wb.input = "租户 B 的草稿"
	cosWBDraftPersistFor(panel, wb, roleKey)
	if got := cosWBDraftLoadIdentity("TEN-WI", "USR-A"); len(got) == 0 ||
		got[cosWBDraftScopeKey(roleKey, "")].Input != "租户 A 的草稿" {
		t.Fatalf("租户 B 写盘不应覆盖租户 A 的草稿: %+v", got)
	}

	c.mu.Lock()
	c.tenant, c.userID, c.email = "TEN-WI", "USR-A", "a@example.com"
	c.mu.Unlock()
	a.cosWBSyncTenant(panel)
	cosWBDraftRestore(wb, roleKey, "")
	if wb.input != "租户 A 的草稿" || wb.notice == nil || wb.notice.Text != "A 通知" {
		t.Fatalf("切回租户 A 应恢复原草稿: input=%q notice=%+v", wb.input, wb.notice)
	}
	if got := cosWBDraftLoadIdentity("TEN-OTHER", "USR-B"); len(got) == 0 ||
		got[cosWBDraftScopeKey(roleKey, "")].Input != "租户 B 的草稿" {
		t.Fatalf("租户 B 的草稿应保留在 B 身份下: %+v", got)
	}
}

// 草稿预算：最多 48 个槽（淘汰最久未更新），文件总大小不超过 256 KiB（继续淘汰最旧槽），
// 最新槽始终保留。
func TestCosWBDraftStoreBudgetEviction(t *testing.T) {
	cosWBThreadTestReset(t)
	path := cosWBDraftStoreTestReset(t)
	oldNow := cosWBDraftsNow
	t.Cleanup(func() { cosWBDraftsNow = oldNow })
	base := time.Unix(1700000000, 0)
	n := 0
	cosWBDraftsNow = func() time.Time {
		n++
		return base.Add(time.Duration(n) * time.Second)
	}
	wb := &cosWBState{}
	for i := 0; i < cosWBDraftsMaxEntries+1; i++ {
		wb.input = fmt.Sprintf("槽位%d", i)
		if err := cosWBDraftSaveSlot("TEN-WI", "USR-OPS", "岗位", fmt.Sprintf("s%d", i), wb); err != nil {
			t.Fatalf("第 %d 个草稿保存失败: %v", i, err)
		}
	}
	f := cosWBDraftStoreTestRead(t, path)
	if len(f.Drafts) != cosWBDraftsMaxEntries {
		t.Fatalf("超过 48 槽应裁到 48，got %d", len(f.Drafts))
	}
	oldKey := cosWBThreadKey("TEN-WI", "USR-OPS", "岗位", cosWBThreadsThreadKeyForSession("s0"))
	newKey := cosWBThreadKey("TEN-WI", "USR-OPS", "岗位", cosWBThreadsThreadKeyForSession(fmt.Sprintf("s%d", cosWBDraftsMaxEntries)))
	if _, ok := f.Drafts[oldKey]; ok {
		t.Fatal("最久未更新的槽应被淘汰")
	}
	if _, ok := f.Drafts[newKey]; !ok {
		t.Fatal("最新槽应保留")
	}

	big := strings.Repeat("a", 15<<10)
	for i := 0; i < 20; i++ {
		wb.input = fmt.Sprintf("%d:", i) + big
		if err := cosWBDraftSaveSlot("TEN-WI", "USR-OPS", "大岗位", fmt.Sprintf("big%d", i), wb); err != nil {
			t.Fatalf("大草稿 %d 保存失败: %v", i, err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取草稿文件失败: %v", err)
	}
	if len(raw) > cosWBDraftsMaxFileBytes {
		t.Fatalf("草稿文件应裁到 ≤256KiB，got %d", len(raw))
	}
	f = cosWBDraftStoreTestRead(t, path)
	lastKey := cosWBThreadKey("TEN-WI", "USR-OPS", "大岗位", cosWBThreadsThreadKeyForSession("big19"))
	if _, ok := f.Drafts[lastKey]; !ok {
		t.Fatal("文件大小淘汰后最新槽应保留")
	}
}

// 坏 JSON 草稿文件：读取报错但不崩溃、不阻断输入；下一次保存重建有效文件。
func TestCosWBDraftStoreCorruptFileRecovers(t *testing.T) {
	cosWBThreadTestReset(t)
	path := cosWBDraftStoreTestReset(t)
	if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cosWBDraftLoadIdentity("TEN-WI", "USR-OPS"); got != nil {
		t.Fatalf("坏文件应返回空草稿而不是崩溃/假数据: %+v", got)
	}
	cosWBDraftsMu.Lock()
	lastErr := cosWBDraftsLastErr
	cosWBDraftsMu.Unlock()
	if lastErr == nil {
		t.Fatal("坏文件应把错误记到 cosWBDraftsLastErr（不静默）")
	}
	wb := &cosWBState{input: "坏文件后重建的草稿"}
	if err := cosWBDraftSaveSlot("TEN-WI", "USR-OPS", "运营经理", "", wb); err != nil {
		t.Fatalf("坏文件后保存应重建成功: %v", err)
	}
	f := cosWBDraftStoreTestRead(t, path)
	if len(f.Drafts) != 1 {
		t.Fatalf("重建后应只有新草稿: %+v", f)
	}
}

// 超 16 KiB 的草稿按 UTF-8 边界截断保存（不截坏多字节字符）。
func TestCosWBDraftStoreTruncatesOversizeInputAtUTF8Boundary(t *testing.T) {
	cosWBThreadTestReset(t)
	path := cosWBDraftStoreTestReset(t)
	long := strings.Repeat("字", 6000) // 18000 bytes > 16 KiB
	wb := &cosWBState{input: long}
	if err := cosWBDraftSaveSlot("TEN-WI", "USR-OPS", "运营经理", "", wb); err != nil {
		t.Fatalf("超长草稿保存不应失败: %v", err)
	}
	f := cosWBDraftStoreTestRead(t, path)
	if len(f.Drafts) != 1 {
		t.Fatalf("应有 1 个草稿槽: %+v", f)
	}
	for _, sd := range f.Drafts {
		if len(sd.Input) > cosWBDraftsMaxInputBytes || len(sd.Input) == 0 {
			t.Fatalf("草稿应截到 1..%d 字节，got %d", cosWBDraftsMaxInputBytes, len(sd.Input))
		}
		if !utf8.ValidString(sd.Input) {
			t.Fatal("截断不应产生非法 UTF-8")
		}
		if !strings.HasSuffix(sd.Input, "…（已截断）") {
			t.Fatalf("超长草稿应如实带截断提示: %q", sd.Input[len(sd.Input)-24:])
		}
		body := strings.TrimSuffix(sd.Input, "…（已截断）")
		if !strings.HasPrefix(long, body) {
			t.Fatal("截断后的草稿正文应为原文字前缀")
		}
	}
}
