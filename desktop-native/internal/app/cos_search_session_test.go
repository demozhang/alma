package app

// 2026-12-31 ⌘K / 顶栏搜索的本机会话结果：
//   - 只读当前租户 + 当前账号已保存的会话（岗位主会话 + 本地会话），不跨账号/租户/设备；
//   - 匹配标题与消息正文（多词 AND），打开时读一次快照，输入时只在内存过滤；
//   - 点击会话切到对应岗位与线程并进入工作台；回答中拒绝切换并提示。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosSearchResetPalette(t *testing.T) {
	t.Helper()
	old := cosPalSt
	cosPalSt = nil
	t.Cleanup(func() { cosPalSt = old })
}

// cosSearchTestClient 给会触发 cosEnterSection 异步刷新（inbox/mentions 等）的测试用：
// 真实 HTTP client + 本地空响应服务，避免 nil hc panic，也避免打到真实环境。
func cosSearchTestClient(t *testing.T, tenant, tenantName, userID string) *cosClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	return &cosClient{base: srv.URL, hc: srv.Client(), tenant: tenant, tenantName: tenantName, role: "owner", userID: userID}
}

func TestCosWBThreadsSearchSnapshotIsolatesAndMatches(t *testing.T) {
	cosWBThreadTestReset(t)
	if err := cosWBThreadsStoreSaveManySession("TEN-S", "U1", "local:1", map[string][]cosWorkChatMsg{
		"运营经理": {
			{Role: "user", Text: "巡检口径里超时怎么算"},
			{Role: "assistant", Text: "超时 15 分钟进入待核实。"},
		},
	}); err != nil {
		t.Fatalf("save local:1: %v", err)
	}
	if err := cosWBThreadsStoreSaveManySession("TEN-S", "U1", "", map[string][]cosWorkChatMsg{
		"财务经理": {
			{Role: "user", Text: "帮我查一下 OP-48645029 对账"},
			{Role: "assistant", Text: "已入账 ¥88.00"},
		},
	}); err != nil {
		t.Fatalf("save home: %v", err)
	}
	if err := cosWBThreadsStoreSaveManySession("TEN-S", "U2", "local:2", map[string][]cosWorkChatMsg{
		"运营经理": {{Role: "user", Text: "别人的账号 巡检"}},
	}); err != nil {
		t.Fatalf("save U2: %v", err)
	}
	if err := cosWBThreadsStoreSaveManySession("TEN-OTHER", "U1", "local:3", map[string][]cosWorkChatMsg{
		"运营经理": {{Role: "user", Text: "别的租户 巡检"}},
	}); err != nil {
		t.Fatalf("save other tenant: %v", err)
	}
	hits := cosWBThreadsSearchSnapshot("TEN-S", "U1")
	if len(hits) != 2 {
		t.Fatalf("当前租户+账号应有 2 个会话，got %d: %+v", len(hits), hits)
	}
	for _, h := range hits {
		if strings.Contains(h.hay, "别人的账号") || strings.Contains(h.hay, "别的租户") {
			t.Fatalf("会话快照跨账号/租户泄漏: %+v", h)
		}
	}
	// 正文命中（标题之外的第二条消息/后文也能搜到）。
	got := cosWBThreadSearchHits(hits, "巡检", 8)
	if len(got) != 1 || got[0].SessionID != "local:1" || got[0].Role != "运营经理" {
		t.Fatalf("巡检 命中 = %+v", got)
	}
	if !strings.Contains(got[0].Snippet, "巡检") || got[0].Title != "巡检口径里超时怎么算" {
		t.Fatalf("命中片段/标题不对: title=%q snippet=%q", got[0].Title, got[0].Snippet)
	}
	// 多词 AND：正文「超时 15 分钟」与标题「巡检」跨消息命中；两词不共存则不命中。
	if got := cosWBThreadSearchHits(hits, "巡检 15", 8); len(got) != 1 {
		t.Errorf("多词 AND 应命中 local:1，got %+v", got)
	}
	if got := cosWBThreadSearchHits(hits, "巡检 对账", 8); len(got) != 0 {
		t.Errorf("不同会话里的词不能拼成命中，got %+v", got)
	}
	// 岗位主会话（home）也纳入，映射回 SessionID=""。
	got = cosWBThreadSearchHits(hits, "48645029", 8)
	if len(got) != 1 || got[0].SessionID != "" || got[0].Role != "财务经理" {
		t.Fatalf("主会话命中 = %+v", got)
	}
	// 空查询返回最近 N 条；limit<=0 不限。
	if got := cosWBThreadSearchHits(hits, "", 1); len(got) != 1 {
		t.Errorf("空查询 limit=1 应返回 1 条，got %d", len(got))
	}
	if got := cosWBThreadSearchHits(hits, "", 0); len(got) != 2 {
		t.Errorf("空查询 limit=0 应返回全部 2 条，got %d", len(got))
	}
	if got := cosWBThreadsSearchSnapshot("TEN-S", ""); len(got) != 0 {
		t.Errorf("缺账号不应读取任何会话，got %d", len(got))
	}
}

func TestCosPaletteSessionSearchOpenAndBusyGuard(t *testing.T) {
	cosWBThreadTestReset(t)
	cosSearchResetPalette(t)
	if err := cosWBThreadsStoreSaveManySession("TEN-S", "USR-1", "local:1", map[string][]cosWorkChatMsg{
		"运营经理": {
			{Role: "user", Text: "巡检口径里超时怎么算"},
			{Role: "assistant", Text: "超时 15 分钟进入待核实。"},
		},
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	panel := &cosPanel{client: cosSearchTestClient(t, "TEN-S", "盛包", "USR-1"), prefix: "pal-sess-"}
	a := &App{}
	a.cosPaletteOpen(panel)
	st := cosPalGet()
	if !st.open || st.sessTenant != "TEN-S" || st.sessUser != "USR-1" || len(st.sessions) != 1 {
		t.Fatalf("打开面板应读取当前账号会话快照: open=%v tenant=%q user=%q n=%d", st.open, st.sessTenant, st.sessUser, len(st.sessions))
	}
	// 空查询：命令旧顺序（前两项 wb/mywork）保持，最近会话追加在后。
	empty := a.cosPaletteAllResults(panel, st)
	if len(empty) < 3 || empty[0].key != "wb" || empty[1].key != "mywork" {
		t.Fatalf("空查询命令顺序被破坏: %+v", empty[:min(3, len(empty))])
	}
	recentFound := false
	for _, it := range empty {
		if strings.HasPrefix(it.key, "session:") {
			recentFound = true
		}
	}
	if !recentFound {
		t.Fatal("空查询应展示最近本机会话")
	}
	// 输入关键词：匹配正文的会话出现，且不因 label 里片段不含全部词被二次过滤。
	st.query = "巡检"
	items := a.cosPaletteAllResults(panel, st)
	idx := -1
	for i, it := range items {
		if strings.HasPrefix(it.key, "session:") {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("查询应带出本机会话命中: %+v", items)
	}
	label := items[idx].label
	for _, want := range []string{"会话 · 运营经理 · ", "巡检"} {
		if !strings.Contains(label, want) {
			t.Errorf("会话结果 label 缺少 %q: %q", want, label)
		}
	}
	// 渲染：范围说明必须出现。
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(800).Height(700).Children(func() {
			a.cosPaletteOverlay(c, panel, themeLightForTest())
		})
	}, 820, 720)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"会话 · 运营经理 · ",
		"会话结果仅来自当前账号本机已保存的会话（最多 50 个 / 每个最近 100 条消息）；不搜服务端或其他设备。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("面板缺少 %q\n%s", want, texts)
		}
	}
	// 打开会话：切到对应岗位+线程，进入盛包工作台；不写盘（只加载）。
	items[idx].run()
	if panel.section != cosSecInbox {
		t.Fatalf("盛包会话应进入工作台 section=%q want %q", panel.section, cosSecInbox)
	}
	wb := cosWBGet()
	if wb.sessionID != "local:1" {
		t.Fatalf("sessionID = %q want local:1", wb.sessionID)
	}
	if wi := cosWIGet(); wi.role != "运营经理" {
		t.Fatalf("岗位未切到会话所属岗位: %q", wi.role)
	}
	// 回答中：拒绝切换且给出提示，不改变会话/分区。
	wb.busy = true
	panel.section = cosSecBoard
	wb.sessionID = "local:keep"
	panel.note = ""
	a.cosPaletteOpenSession(panel, "财务经理", "local:9")
	if wb.sessionID != "local:keep" || panel.section != cosSecBoard {
		t.Fatalf("回答中不应切会话/分区: session=%q section=%q", wb.sessionID, panel.section)
	}
	if panel.note == "" {
		t.Fatal("回答中切换应给用户提示")
	}
	wb.busy = false
	// 切换账号后重新打开：不显示上一个账号的会话。
	panel.client.userID = "USR-2"
	a.cosPaletteOpen(panel)
	if got := len(cosPalGet().sessions); got != 0 {
		t.Fatalf("换账号后不应读到上一个账号的会话，got %d", got)
	}
	if got := a.cosPaletteSessionItems(panel, cosPalGet()); len(got) != 0 {
		t.Fatalf("换账号后不应展示会话结果，got %d", len(got))
	}
}

func TestCosPaletteOpenSessionUVDEntersWorkbench(t *testing.T) {
	cosWBThreadTestReset(t)
	cosSearchResetPalette(t)
	if err := cosWBThreadsStoreSaveManySession("TEN-U", "USR-U", "local:u1", map[string][]cosWorkChatMsg{
		"无人车运营": {
			{Role: "user", Text: "今天有哪几单低电任务"},
			{Role: "assistant", Text: "有 2 单低电且正在执行。"},
		},
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	panel := &cosPanel{
		client: cosSearchTestClient(t, "TEN-U", "无人车运营台账", "USR-U"),
		prefix: "pal-uvd-",
	}
	a := &App{}
	a.cosPaletteOpen(panel)
	st := cosPalGet()
	st.query = "低电"
	items := a.cosPaletteAllResults(panel, st)
	idx := -1
	for i, it := range items {
		if strings.HasPrefix(it.key, "session:") {
			idx = i
		}
	}
	if idx < 0 || !strings.Contains(items[idx].label, "会话 · 无人车运营 · ") {
		t.Fatalf("无人车会话结果缺失或不带会话前缀: %+v", items)
	}
	items[idx].run()
	if panel.section != cosSecWorkbench {
		t.Fatalf("无人车会话应进工作台 section=%q want %q", panel.section, cosSecWorkbench)
	}
	if wb := cosWBGet(); wb.sessionID != "local:u1" {
		t.Fatalf("sessionID = %q want local:u1", wb.sessionID)
	}
	if wi := cosWIGet(); wi.role != "" {
		t.Fatalf("无人车不应设置盛包岗位过滤: %q", wi.role)
	}
}
