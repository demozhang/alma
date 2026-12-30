package app

// 工作台聊天线程持久化测试（独立新文件，不改既有 cos_unified_workbench_test.go）。
// 所有落盘测试均注入 t.TempDir() 下的临时路径，不写真实 home。

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cosWBThreadTestReset 注入临时线程文件并隔离工作台全局状态；测试结束恢复。
func cosWBThreadTestReset(t *testing.T) string {
	t.Helper()
	oldPath, oldNow, oldHome := cosWBThreadsPathOverride, cosWBThreadsNow, cosWBThreadsHomeDir
	oldWI, oldWB := cosWISt, cosWBSt
	t.Cleanup(func() {
		cosWBThreadsPathOverride, cosWBThreadsNow, cosWBThreadsHomeDir = oldPath, oldNow, oldHome
		cosWISt, cosWBSt = oldWI, oldWB
		cosWBThreadsMu.Lock()
		cosWBThreadsLastErr = nil
		cosWBThreadsMu.Unlock()
	})
	path := filepath.Join(t.TempDir(), cosWBThreadsFileName)
	cosWBThreadsPathOverride = path
	cosWBThreadsNow = time.Now
	cosWISt, cosWBSt = nil, nil
	return path
}

func cosWBThreadTestReadFile(t *testing.T, path string) cosWBThreadsFile {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取线程文件失败: %v", err)
	}
	var f cosWBThreadsFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("解析线程文件失败: %v\n%s", err, raw)
	}
	return f
}

func TestCosWBThreadsSaveLoadRoundTrip(t *testing.T) {
	path := cosWBThreadTestReset(t)
	msgs := []cosWorkChatMsg{
		{RoleKey: "运营经理", Role: "user", Text: "R10 还有多少没确认？"},
		{
			RoleKey: "运营经理", Role: "assistant", Text: "R10 还有 117 件待确认。",
			Model: "deepseek-flash", TraceID: "TRACE-1",
			Tools: []cosAIToolTrace{{Tool: "query_work_inbox", ResultChars: 128}},
			ToolCalls: []cosWBToolCall{{
				Tool: "query_work_inbox", Args: map[string]any{"limit": float64(5)},
				Chars: 128, Result: `{"items":[{"id":"flow:1"}]}`,
			}},
			Items: []cosWorkStructuredItem{{
				ID: "flow:1", Type: "flow", State: "todo", RoleKey: "运营经理",
				Title: "协议待办：SO-10001", RuleID: "R10", Actions: []string{"advance"},
			}},
			Cards: []cosWorkStructuredCard{{
				ID: "CC-1", WorkItemID: "card:CC-1", Title: "协议确认卡：10720",
				State: "todo", Actions: []string{"approve", "reject"},
			}},
			View: map[string]any{"key": "work_inbox", "label": "工作台", "ephemeral": "不应落盘"},
		},
	}
	if err := cosWBThreadsStoreSaveMany("TEN-WI", "USR-OPS", map[string][]cosWorkChatMsg{"运营经理": msgs}); err != nil {
		t.Fatalf("保存线程失败: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("线程文件未生成: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("线程文件权限 = %o，want 600", perm)
	}
	if temps, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".alma-cos-workbench-threads-*.tmp")); len(temps) != 0 {
		t.Fatalf("原子写入后不应残留临时文件: %v", temps)
	}
	raw, _ := os.ReadFile(path)
	key := cosWBThreadKey("TEN-WI", "USR-OPS", "运营经理", cosWBThreadsHomeThread)
	if key != "TEN-WI|USR-OPS|运营经理|home" {
		t.Fatalf("线程键 = %q", key)
	}
	if !strings.Contains(string(raw), key) {
		t.Fatalf("线程文件键应含租户+账号+岗位+线程: %s", raw)
	}
	if strings.Contains(string(raw), "ephemeral") {
		t.Fatalf("SSE view 瞬时载荷不应落盘: %s", raw)
	}
	f := cosWBThreadTestReadFile(t, path)
	if f.Version != cosWBThreadsStoreVersion {
		t.Fatalf("version = %d，want %d", f.Version, cosWBThreadsStoreVersion)
	}
	if len(f.Threads) != 1 {
		t.Fatalf("threads 数 = %d，want 1", len(f.Threads))
	}
	loaded := cosWBThreadsStoreLoad("TEN-WI", "USR-OPS", "运营经理", cosWBThreadsHomeThread)
	if len(loaded) != 2 {
		t.Fatalf("加载消息数 = %d，want 2", len(loaded))
	}
	if loaded[0].Role != "user" || loaded[0].Text != "R10 还有多少没确认？" {
		t.Fatalf("user 消息恢复失败: %+v", loaded[0])
	}
	if loaded[1].Role != "assistant" || loaded[1].Text != "R10 还有 117 件待确认。" ||
		loaded[1].Model != "deepseek-flash" || loaded[1].TraceID != "TRACE-1" {
		t.Fatalf("assistant 消息恢复失败: %+v", loaded[1])
	}
	if loaded[1].View != nil {
		t.Fatalf("view 不应恢复（瞬时载荷）: %+v", loaded[1].View)
	}
	if len(loaded[1].Tools) != 1 || len(loaded[1].Items) != 1 || len(loaded[1].Cards) != 1 {
		t.Fatalf("tools/items/cards 应完整恢复: %+v", loaded[1])
	}
	if len(loaded[1].ToolCalls) != 1 || loaded[1].ToolCalls[0].Result != `{"items":[{"id":"flow:1"}]}` ||
		loaded[1].ToolCalls[0].Args["limit"] != float64(5) {
		t.Fatalf("tool_calls（参数+返回内容）应完整恢复: %+v", loaded[1].ToolCalls)
	}
	if err := cosWBThreadsLastError(); err != nil {
		t.Fatalf("正常读写不应有 lastErr: %v", err)
	}

	// 模拟重启：运行时全局清空，按当前 client 上下文（租户+账号）恢复。
	cosWBSt = nil
	client := &cosClient{tenant: "TEN-WI", userID: "USR-OPS"}
	wb := cosWBGet()
	cosWBThreadsEnsure(&cosPanel{client: client}, wb)
	got := wb.chat["运营经理"]
	if len(got) != 2 || got[1].Text != "R10 还有 117 件待确认。" {
		t.Fatalf("重启后线程未恢复: %+v", got)
	}
}

func TestCosWBThreadsIsolationByTenantUserRole(t *testing.T) {
	cosWBThreadTestReset(t)
	save := func(tenant, user, role, text string) {
		t.Helper()
		msgs := []cosWorkChatMsg{{RoleKey: role, Role: "user", Text: text}}
		if err := cosWBThreadsStoreSaveMany(tenant, user, map[string][]cosWorkChatMsg{role: msgs}); err != nil {
			t.Fatalf("保存 %s/%s/%s 失败: %v", tenant, user, role, err)
		}
	}
	save("TEN-A", "USR-1", "运营经理", "A-1-运营")
	save("TEN-A", "USR-1", "财务经理", "A-1-财务")
	save("TEN-A", "USR-2", "运营经理", "A-2-运营")
	save("TEN-B", "USR-1", "运营经理", "B-1-运营")

	check := func(tenant, user, role, want string) {
		t.Helper()
		got := cosWBThreadsStoreLoad(tenant, user, role, cosWBThreadsHomeThread)
		if len(got) != 1 || got[0].Text != want {
			t.Fatalf("%s/%s/%s 加载 = %+v，want %q", tenant, user, role, got, want)
		}
	}
	check("TEN-A", "USR-1", "运营经理", "A-1-运营")
	check("TEN-A", "USR-1", "财务经理", "A-1-财务")
	check("TEN-A", "USR-2", "运营经理", "A-2-运营")
	check("TEN-B", "USR-1", "运营经理", "B-1-运营")
	if got := cosWBThreadsStoreLoad("TEN-A", "USR-1", "供应经理", cosWBThreadsHomeThread); len(got) != 0 {
		t.Fatalf("未保存的岗位不应有线程: %+v", got)
	}

	// 按当前上下文加载：只看到本租户+本账号的岗位线程。
	for _, tc := range []struct {
		tenant, user string
		roles        map[string]string
	}{
		{"TEN-A", "USR-1", map[string]string{"运营经理": "A-1-运营", "财务经理": "A-1-财务"}},
		{"TEN-A", "USR-2", map[string]string{"运营经理": "A-2-运营"}},
		{"TEN-B", "USR-1", map[string]string{"运营经理": "B-1-运营"}},
	} {
		cosWBSt = nil
		wb := cosWBGet()
		client := &cosClient{tenant: tc.tenant, userID: tc.user}
		cosWBThreadsEnsure(&cosPanel{client: client}, wb)
		if len(wb.chat) != len(tc.roles) {
			t.Fatalf("%s/%s 加载岗位数 = %d，want %d: %+v", tc.tenant, tc.user, len(wb.chat), len(tc.roles), wb.chat)
		}
		for role, want := range tc.roles {
			got := wb.chat[role]
			if len(got) != 1 || got[0].Text != want {
				t.Fatalf("%s/%s 岗位 %s 加载 = %+v，want %q", tc.tenant, tc.user, role, got, want)
			}
		}
	}
}

func TestCosWBThreadTenantSwitchSavesOldAndLoadsNew(t *testing.T) {
	cosWBThreadTestReset(t)
	save := func(tenant, user, role, text string) {
		t.Helper()
		msgs := []cosWorkChatMsg{{RoleKey: role, Role: "user", Text: text}}
		if err := cosWBThreadsStoreSaveMany(tenant, user, map[string][]cosWorkChatMsg{role: msgs}); err != nil {
			t.Fatalf("保存 %s/%s/%s 失败: %v", tenant, user, role, err)
		}
	}
	save("T1", "USR-1", "运营经理", "T1 线程")
	save("T2", "USR-1", "运营经理", "T2 线程")

	client := &cosClient{tenant: "T1", userID: "USR-1"}
	panel := &cosPanel{client: client, prefix: "wbt-"}
	a := &App{}
	wb := cosWBGet()
	if got := a.cosWBSyncTenant(panel); got != "T1" {
		t.Fatalf("同步租户 = %q，want T1", got)
	}
	got := wb.chat["运营经理"]
	if len(got) != 1 || got[0].Text != "T1 线程" {
		t.Fatalf("T1 线程未加载: %+v", got)
	}
	// 模拟尚未落盘的运行时新消息，随后切租户：必须先按旧租户+旧账号存盘。
	wb.chat["运营经理"] = append(wb.chat["运营经理"], cosWorkChatMsg{RoleKey: "运营经理", Role: "user", Text: "T1 未落盘的新消息"})
	client.tenant = "T2"
	if got := a.cosWBSyncTenant(panel); got != "T2" {
		t.Fatalf("切换后租户 = %q，want T2", got)
	}
	got = wb.chat["运营经理"]
	if len(got) != 1 || got[0].Text != "T2 线程" {
		t.Fatalf("切租户后应只显示 T2 线程，且已清空旧租户: %+v", got)
	}
	old := cosWBThreadsStoreLoad("T1", "USR-1", "运营经理", cosWBThreadsHomeThread)
	if len(old) != 2 || old[0].Text != "T1 线程" || old[1].Text != "T1 未落盘的新消息" {
		t.Fatalf("旧租户线程未按旧身份保存: %+v", old)
	}
	t2 := cosWBThreadsStoreLoad("T2", "USR-1", "运营经理", cosWBThreadsHomeThread)
	if len(t2) != 1 || t2[0].Text != "T2 线程" {
		t.Fatalf("新租户线程被污染: %+v", t2)
	}

	// 同租户切账号：同样先存旧身份，再清空并加载新账号线程，不串号。
	save("T2", "USR-2", "运营经理", "T2 另一个账号")
	client.userID = "USR-2"
	cosWBThreadsEnsure(panel, wb)
	got = wb.chat["运营经理"]
	if len(got) != 1 || got[0].Text != "T2 另一个账号" {
		t.Fatalf("切账号后应只显示新账号线程: %+v", got)
	}
	oldU1 := cosWBThreadsStoreLoad("T2", "USR-1", "运营经理", cosWBThreadsHomeThread)
	if len(oldU1) != 1 || oldU1[0].Text != "T2 线程" {
		t.Fatalf("旧账号线程应保留在旧账号下: %+v", oldU1)
	}
}

func TestCosWBThreadRoleSwitchShowsOwnThreadAndSaves(t *testing.T) {
	cosWBThreadTestReset(t)
	save := func(role, text string) {
		t.Helper()
		msgs := []cosWorkChatMsg{{RoleKey: role, Role: "user", Text: text}}
		if err := cosWBThreadsStoreSaveMany("TEN-WI", "USR-OPS", map[string][]cosWorkChatMsg{role: msgs}); err != nil {
			t.Fatalf("保存岗位 %s 失败: %v", role, err)
		}
	}
	save("运营经理", "运营线程消息")
	save("财务经理", "财务线程消息")

	client := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: client, prefix: "wbt-"}
	wi := &cosWorkInboxState{
		tenant: "TEN-WI", data: cosWBTestData(3), role: "财务经理",
		busy: map[string]bool{}, actErr: map[string]string{},
	}
	wb := &cosWBState{
		tenant: "TEN-WI", roleTenant: "TEN-WI", rolePinned: true,
		chat: map[string][]cosWorkChatMsg{},
	}
	cosWISt, cosWBSt = wi, wb
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "财务线程消息") {
		t.Fatalf("财务岗位应显示财务线程\n%s", texts)
	}
	if strings.Contains(texts, "运营线程消息") {
		t.Fatalf("财务岗位不应显示运营线程\n%s", texts)
	}
	// 切岗位前把当前岗位未落盘消息保存，再切到运营岗位显示运营线程。
	wb.chat["财务经理"] = append(wb.chat["财务经理"], cosWorkChatMsg{RoleKey: "财务经理", Role: "user", Text: "财务未落盘"})
	cosWBSelectRole(panel, "运营经理")
	if wi.role != "运营经理" {
		t.Fatalf("岗位未切换: %q", wi.role)
	}
	fin := cosWBThreadsStoreLoad("TEN-WI", "USR-OPS", "财务经理", cosWBThreadsHomeThread)
	if len(fin) != 2 || fin[1].Text != "财务未落盘" {
		t.Fatalf("切岗位前未保存财务线程: %+v", fin)
	}
	tt2 := cosWBRenderTester(t, a, panel)
	texts2 := strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(texts2, "运营线程消息") {
		t.Fatalf("运营岗位应显示运营线程\n%s", texts2)
	}
	if strings.Contains(texts2, "财务线程消息") || strings.Contains(texts2, "财务未落盘") {
		t.Fatalf("运营岗位不应显示财务线程\n%s", texts2)
	}
}

func TestCosWBThreadsTrimMessagesAndDropTransient(t *testing.T) {
	path := cosWBThreadTestReset(t)
	total := cosWBThreadsMaxMessages + 5
	msgs := make([]cosWorkChatMsg, 0, total+3)
	for i := 0; i < total; i++ {
		role, text := "user", fmt.Sprintf("user-%d", i)
		if i%2 == 1 {
			role, text = "assistant", fmt.Sprintf("assistant-%d", i)
		}
		msgs = append(msgs, cosWorkChatMsg{RoleKey: "运营经理", Role: role, Text: text})
	}
	// 瞬时状态：流式空助手占位、纯空白助手、非 user/assistant 角色都不应落盘。
	msgs = append(msgs,
		cosWorkChatMsg{RoleKey: "运营经理", Role: "assistant"},
		cosWorkChatMsg{RoleKey: "运营经理", Role: "assistant", Text: "   "},
		cosWorkChatMsg{RoleKey: "运营经理", Role: "system", Text: "system-secret"},
	)
	if err := cosWBThreadsStoreSaveMany("T1", "U1", map[string][]cosWorkChatMsg{"运营经理": msgs}); err != nil {
		t.Fatalf("保存线程失败: %v", err)
	}
	loaded := cosWBThreadsStoreLoad("T1", "U1", "运营经理", cosWBThreadsHomeThread)
	if len(loaded) != cosWBThreadsMaxMessages {
		t.Fatalf("消息数 = %d，want 上限 %d", len(loaded), cosWBThreadsMaxMessages)
	}
	first := total - cosWBThreadsMaxMessages
	if loaded[0].Text != msgs[first].Text {
		t.Fatalf("裁剪后首条 = %q，want %q", loaded[0].Text, msgs[first].Text)
	}
	if loaded[len(loaded)-1].Text != msgs[total-1].Text {
		t.Fatalf("裁剪后末条 = %q，want %q", loaded[len(loaded)-1].Text, msgs[total-1].Text)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "system-secret") {
		t.Fatalf("瞬时/无效角色消息不应落盘: %s", raw)
	}
	f := cosWBThreadTestReadFile(t, path)
	st := f.Threads[cosWBThreadKey("T1", "U1", "运营经理", cosWBThreadsHomeThread)]
	if len(st.Messages) != cosWBThreadsMaxMessages {
		t.Fatalf("文件内消息数 = %d，want %d", len(st.Messages), cosWBThreadsMaxMessages)
	}
}

func TestCosWBThreadsCorruptFileAndWriteFailureDoNotPanic(t *testing.T) {
	path := cosWBThreadTestReset(t)
	if err := os.WriteFile(path, []byte(`{"version":1,"threads":{`), 0o600); err != nil {
		t.Fatalf("写入坏文件失败: %v", err)
	}
	if got := cosWBThreadsStoreLoad("T1", "U1", "ops", cosWBThreadsHomeThread); len(got) != 0 {
		t.Fatalf("坏 JSON 应返回空线程，实际 %+v", got)
	}
	if cosWBThreadsLastError() == nil {
		t.Fatal("坏 JSON 应记录 lastErr")
	}
	// 坏文件后仍能正常保存覆盖并恢复，不崩溃。
	okMsgs := []cosWorkChatMsg{{RoleKey: "ops", Role: "user", Text: "恢复"}}
	if err := cosWBThreadsStoreSaveMany("T1", "U1", map[string][]cosWorkChatMsg{"ops": okMsgs}); err != nil {
		t.Fatalf("坏文件后保存失败: %v", err)
	}
	if got := cosWBThreadsStoreLoad("T1", "U1", "ops", cosWBThreadsHomeThread); len(got) != 1 || got[0].Text != "恢复" {
		t.Fatalf("坏文件后恢复失败: %+v", got)
	}
	if err := cosWBThreadsLastError(); err != nil {
		t.Fatalf("成功保存后 lastErr 应清空: %v", err)
	}

	// 写入失败：父路径是普通文件（确定性触发，不依赖 chmod/root）。
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("创建阻塞文件失败: %v", err)
	}
	cosWBThreadsPathOverride = filepath.Join(blocker, "threads.json")
	if err := cosWBThreadsStoreSaveMany("T1", "U1", map[string][]cosWorkChatMsg{"ops": okMsgs}); err == nil {
		t.Fatal("父路径为普通文件时保存应返回错误")
	}
	if cosWBThreadsLastError() == nil {
		t.Fatal("写入失败应记录 lastErr")
	}
	if got := cosWBThreadsStoreLoad("T1", "U1", "ops", cosWBThreadsHomeThread); len(got) != 0 {
		t.Fatalf("不可读路径应返回空线程，实际 %+v", got)
	}
	if cosWBThreadsLastError() == nil {
		t.Fatal("读取失败应记录 lastErr")
	}

	// 读取路径是目录：不 panic、返回空、记录错误。
	cosWBThreadsPathOverride = t.TempDir()
	if got := cosWBThreadsStoreLoad("T1", "U1", "ops", cosWBThreadsHomeThread); len(got) != 0 {
		t.Fatalf("目录路径应返回空线程，实际 %+v", got)
	}
	if cosWBThreadsLastError() == nil {
		t.Fatal("目录路径读取应记录 lastErr")
	}
}

func TestCosWBThreadsDoesNotPersistSecretsOrTransientState(t *testing.T) {
	path := cosWBThreadTestReset(t)
	client := &cosClient{
		tenant: "T1", userID: "USR-1", email: "u1@example.com",
		cookie: "sid=TOP-SECRET-COOKIE",
	}
	wb := &cosWBState{chat: map[string][]cosWorkChatMsg{
		"运营经理": {
			{RoleKey: "运营经理", Role: "user", Text: "我的问题"},
			{
				RoleKey: "运营经理", Role: "assistant", Text: "我的回答",
				View: map[string]any{"ephemeral": "不应落盘", "secret": "VIEW-SECRET"},
			},
			{RoleKey: "运营经理", Role: "assistant"}, // 流式空占位
		},
	}}
	wb.chatErr = "TOP-SECRET-ERROR"
	wb.input = "未发送草稿"
	cosWBThreadsSavePanel(&cosPanel{client: client}, wb)

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取线程文件失败: %v", err)
	}
	text := string(raw)
	for _, bad := range []string{
		"TOP-SECRET-COOKIE", "sid=", "u1@example.com", "ephemeral", "VIEW-SECRET",
		"TOP-SECRET-ERROR", "未发送草稿", `"view"`,
	} {
		if strings.Contains(text, bad) {
			t.Errorf("线程文件不应包含 %q\n%s", bad, text)
		}
	}
	if !strings.Contains(text, "USR-1") {
		t.Fatalf("有 userID 时线程键应使用 userID: %s", text)
	}
	loaded := cosWBThreadsStoreLoad("T1", "USR-1", "运营经理", cosWBThreadsHomeThread)
	if len(loaded) != 2 {
		t.Fatalf("空助手占位应被剥离，实际 %d 条: %+v", len(loaded), loaded)
	}
	if loaded[1].View != nil {
		t.Fatalf("View 不应恢复: %+v", loaded[1].View)
	}
	if loaded[1].Text != "我的回答" {
		t.Fatalf("回答文本恢复失败: %+v", loaded[1])
	}
}

func TestCosWBThreadsLimitsEvictOldestThreadsAndCapFileSize(t *testing.T) {
	path := cosWBThreadTestReset(t)
	base := time.Unix(1700000000, 0).UTC()
	tick := 0
	cosWBThreadsNow = func() time.Time {
		tick++
		return base.Add(time.Duration(tick) * time.Second)
	}
	totalThreads := cosWBThreadsMaxThreads + 5
	for i := 0; i < totalThreads; i++ {
		role := fmt.Sprintf("role-%03d", i)
		msgs := []cosWorkChatMsg{{RoleKey: role, Role: "user", Text: fmt.Sprintf("线程 %d", i)}}
		if err := cosWBThreadsStoreSaveMany("T1", "U1", map[string][]cosWorkChatMsg{role: msgs}); err != nil {
			t.Fatalf("保存线程 %d 失败: %v", i, err)
		}
	}
	f := cosWBThreadTestReadFile(t, path)
	if len(f.Threads) != cosWBThreadsMaxThreads {
		t.Fatalf("文件线程数 = %d，want 上限 %d", len(f.Threads), cosWBThreadsMaxThreads)
	}
	for i := 0; i < totalThreads-cosWBThreadsMaxThreads; i++ {
		role := fmt.Sprintf("role-%03d", i)
		if got := cosWBThreadsStoreLoad("T1", "U1", role, cosWBThreadsHomeThread); len(got) != 0 {
			t.Fatalf("最旧线程 %s 应被淘汰，实际 %+v", role, got)
		}
	}
	newest := fmt.Sprintf("role-%03d", totalThreads-1)
	if got := cosWBThreadsStoreLoad("T1", "U1", newest, cosWBThreadsHomeThread); len(got) != 1 ||
		got[0].Text != fmt.Sprintf("线程 %d", totalThreads-1) {
		t.Fatalf("最新线程应保留: %+v", got)
	}

	// 文件总大小上限：新文件保存 20 条接近单条上限的线程（约 1.2 MiB），应淘汰最旧线程保持 <= 1 MiB。
	sizePath := filepath.Join(filepath.Dir(path), "size", cosWBThreadsFileName)
	cosWBThreadsPathOverride = sizePath
	big := strings.Repeat("长", 20000) // 3 字节/字 ≈ 60KB，小于单条上限 64KiB
	const bigThreads = 20
	for i := 0; i < bigThreads; i++ {
		role := fmt.Sprintf("big-%02d", i)
		msgs := []cosWorkChatMsg{{RoleKey: role, Role: "user", Text: fmt.Sprintf("%s-%02d", big, i)}}
		if err := cosWBThreadsStoreSaveMany("T1", "U1", map[string][]cosWorkChatMsg{role: msgs}); err != nil {
			t.Fatalf("保存大线程 %d 失败: %v", i, err)
		}
	}
	info, err := os.Stat(sizePath)
	if err != nil {
		t.Fatalf("大小上限测试文件未生成: %v", err)
	}
	if info.Size() > cosWBThreadsMaxFileBytes {
		t.Fatalf("线程文件大小 = %d，超过上限 %d", info.Size(), cosWBThreadsMaxFileBytes)
	}
	latestRole := fmt.Sprintf("big-%02d", bigThreads-1)
	if got := cosWBThreadsStoreLoad("T1", "U1", latestRole, cosWBThreadsHomeThread); len(got) != 1 ||
		!strings.HasPrefix(got[0].Text, big) {
		t.Fatalf("大小裁剪后最新线程应保留: %+v", got)
	}
	if got := cosWBThreadsStoreLoad("T1", "U1", "big-00", cosWBThreadsHomeThread); len(got) != 0 {
		t.Fatalf("文件大小上限应淘汰最旧线程，实际 %+v", got)
	}

	// 单条超大正文：截断并标注，文件仍不超上限。
	hugePath := filepath.Join(filepath.Dir(path), "huge", cosWBThreadsFileName)
	cosWBThreadsPathOverride = hugePath
	huge := strings.Repeat("A", cosWBThreadsMaxMsgTextBytes*3+100)
	hugeMsgs := []cosWorkChatMsg{{RoleKey: "role-huge", Role: "user", Text: huge}}
	if err := cosWBThreadsStoreSaveMany("T1", "U1", map[string][]cosWorkChatMsg{"role-huge": hugeMsgs}); err != nil {
		t.Fatalf("保存超大消息失败: %v", err)
	}
	hugeLoaded := cosWBThreadsStoreLoad("T1", "U1", "role-huge", cosWBThreadsHomeThread)
	if len(hugeLoaded) != 1 || !strings.Contains(hugeLoaded[0].Text, "已截断") {
		t.Fatalf("超大正文应截断并标注: %+v", hugeLoaded)
	}
	if len(hugeLoaded[0].Text) > cosWBThreadsMaxMsgTextBytes+len("…（已截断）") {
		t.Fatalf("截断后正文仍过长: %d 字节", len(hugeLoaded[0].Text))
	}
	if st, err := os.Stat(hugePath); err != nil || st.Size() > cosWBThreadsMaxFileBytes {
		t.Fatalf("超大消息文件超限: %v %v", st, err)
	}
}

func TestCosWBThreadsDefaultPathAndTestSafety(t *testing.T) {
	if flag.Lookup("test.v") == nil {
		t.Skip("只在 go test 下验证测试默认禁用落盘")
	}
	oldPath, oldHome := cosWBThreadsPathOverride, cosWBThreadsHomeDir
	t.Cleanup(func() {
		cosWBThreadsPathOverride, cosWBThreadsHomeDir = oldPath, oldHome
	})
	cosWBThreadsPathOverride = ""
	fakeHome := t.TempDir()
	cosWBThreadsHomeDir = func() (string, error) { return fakeHome, nil }
	wantDefault := filepath.Join(fakeHome, ".alma-cos-workbench-threads.json")
	if got := cosWBThreadsDefaultFilePath(); got != wantDefault {
		t.Fatalf("默认路径 = %q，want %q", got, wantDefault)
	}
	if got := cosWBThreadsFilePath(); got != "" {
		t.Fatalf("go test 未注入路径时应禁用落盘，实际 %q", got)
	}
	// 测试未注入路径时保存不产生真实 home 文件。
	wb := &cosWBState{chat: map[string][]cosWorkChatMsg{
		"运营经理": {{RoleKey: "运营经理", Role: "user", Text: "不应落盘"}},
	}}
	cosWBThreadsSaveFor(wb, "T1", "U1")
	if _, err := os.Stat(wantDefault); !os.IsNotExist(err) {
		t.Fatalf("测试默认不应写线程文件: %v", err)
	}

	// 账号标识：userID 缺失时用 email 兜底，再缺失用 anon（仍按租户+岗位隔离）。
	if got := cosWBThreadsAccount("", "a@example.com"); got != "a@example.com" {
		t.Fatalf("email 兜底 = %q", got)
	}
	if got := cosWBThreadsAccount("", ""); got != "anon" {
		t.Fatalf("匿名兜底 = %q", got)
	}
	cosWBThreadsPathOverride = filepath.Join(t.TempDir(), cosWBThreadsFileName)
	msgsA := []cosWorkChatMsg{{RoleKey: "运营经理", Role: "user", Text: "账号A"}}
	msgsB := []cosWorkChatMsg{{RoleKey: "运营经理", Role: "user", Text: "账号B"}}
	if err := cosWBThreadsStoreSaveMany("T1", cosWBThreadsAccount("", "a@example.com"), map[string][]cosWorkChatMsg{"运营经理": msgsA}); err != nil {
		t.Fatalf("保存账号A失败: %v", err)
	}
	if err := cosWBThreadsStoreSaveMany("T1", cosWBThreadsAccount("", "b@example.com"), map[string][]cosWorkChatMsg{"运营经理": msgsB}); err != nil {
		t.Fatalf("保存账号B失败: %v", err)
	}
	gotA := cosWBThreadsStoreLoad("T1", "a@example.com", "运营经理", cosWBThreadsHomeThread)
	gotB := cosWBThreadsStoreLoad("T1", "b@example.com", "运营经理", cosWBThreadsHomeThread)
	if len(gotA) != 1 || gotA[0].Text != "账号A" || len(gotB) != 1 || gotB[0].Text != "账号B" {
		t.Fatalf("email 兜底账号隔离失败: A=%+v B=%+v", gotA, gotB)
	}
}

func TestCosWBSendPersistsThreadOnCompletionAndError(t *testing.T) {
	cosWBThreadTestReset(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"status\",\"text\":\"正在分析…\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"持久化\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"持久化回答\",\"model\":\"deepseek-flash\",\"trace_id\":\"TRACE-PERSIST\"}}\n\n")
	}))
	defer srv.Close()
	client := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: client, prefix: "wbt-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	a := &App{}
	a.cosWBSend(panel, "重启后还在吗？")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !wb.busy && len(wb.chat[wi.role]) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if wb.busy {
		t.Fatal("发送未在限定时间完成")
	}
	loaded := cosWBThreadsStoreLoad("TEN-WI", "USR-OPS", wi.role, cosWBThreadsHomeThread)
	if len(loaded) != 2 || loaded[0].Role != "user" || loaded[0].Text != "重启后还在吗？" ||
		loaded[1].Role != "assistant" || loaded[1].Text != "持久化回答" || loaded[1].TraceID != "TRACE-PERSIST" {
		t.Fatalf("流式完成后线程未持久化: %+v", loaded)
	}
	// 模拟重启：清空运行时状态后按当前 tenant+user 恢复。
	cosWBSt = nil
	wb2 := cosWBGet()
	cosWBThreadsEnsure(panel, wb2)
	restored := wb2.chat["运营经理"]
	if len(restored) != 2 || restored[1].Text != "持久化回答" {
		t.Fatalf("重启后未恢复回答: %+v", restored)
	}

	// 错误路径：只保留用户消息；空助手占位与错误提示不落盘。
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"error\",\"code\":\"upstream\",\"title\":\"上游失败\",\"detail\":\"boom\"}\n\n")
	}))
	defer errSrv.Close()
	cosWBThreadsPathOverride = filepath.Join(filepath.Dir(cosWBThreadsPathOverride), "error-threads.json")
	client2 := &cosClient{base: errSrv.URL, hc: errSrv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel2 := &cosPanel{client: client2, prefix: "wbt2-"}
	cosWISt, cosWBSt = nil, nil
	_, wbErr := cosWBTestGlobals(t, panel2, cosWBTestData(3))
	a.cosWBSend(panel2, "会失败的问题")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !wbErr.busy && wbErr.chatErr != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if wbErr.busy || wbErr.chatErr == "" {
		t.Fatalf("错误路径未完成: busy=%v err=%q", wbErr.busy, wbErr.chatErr)
	}
	errLoaded := cosWBThreadsStoreLoad("TEN-WI", "USR-OPS", "运营经理", cosWBThreadsHomeThread)
	if len(errLoaded) != 1 || errLoaded[0].Role != "user" || errLoaded[0].Text != "会失败的问题" {
		t.Fatalf("错误路径应只保留用户消息: %+v", errLoaded)
	}
	raw, _ := os.ReadFile(cosWBThreadsPathOverride)
	if strings.Contains(string(raw), wbErr.chatErr) || strings.Contains(string(raw), "上游失败") {
		t.Fatalf("错误提示不应落盘: %s", raw)
	}
}
