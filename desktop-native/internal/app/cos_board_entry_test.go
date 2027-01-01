package app

// 2027-01-01 创始人反馈：已交看板成功，但统一工作台看不到看板入口；
// 刷新后报警行仍显示「交看板」。锁定两条修复：
//  1. 无人车统一侧栏「真实功能」下提供常驻「看板」入口（点击进入工作台内 COS 原生跟进看板，不跳旧 Alma/Herdr 页）；
//  2. 今日运营报警横幅与报警独立页进入/刷新时只读回读当前租户看板关联，
//     已交的报警行显示当前看板列状态 +「打开看板」，不写平台、不写看板。

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func resetBoardEntrySync(t *testing.T) {
	t.Helper()
	cosBoardSyncSt.mu.Lock()
	prevLinks := cosBoardSyncSt.links
	prevTenant := cosBoardSyncSt.tenant
	prevAt := cosBoardSyncSt.at
	prevErr := cosBoardSyncSt.err
	prevLoading := cosBoardSyncSt.loading
	cosBoardSyncSt.links = map[string]cosBoardLinkInfo{}
	cosBoardSyncSt.tenant = ""
	cosBoardSyncSt.at = time.Time{}
	cosBoardSyncSt.err = ""
	cosBoardSyncSt.loading = false
	cosBoardSyncSt.mu.Unlock()
	t.Cleanup(func() {
		cosBoardSyncSt.mu.Lock()
		cosBoardSyncSt.links = prevLinks
		cosBoardSyncSt.tenant = prevTenant
		cosBoardSyncSt.at = prevAt
		cosBoardSyncSt.err = prevErr
		cosBoardSyncSt.loading = prevLoading
		cosBoardSyncSt.mu.Unlock()
	})
	cosOpsAlertBannerResetTab()
	t.Cleanup(cosOpsAlertBannerResetTab)
	oldAlerts := cosOpsAlertsSt
	t.Cleanup(func() { cosOpsAlertsSt = oldAlerts })
}

func waitBoardEntryText(t *testing.T, tt *ui.Tester, ref cosBoardRef, wantStatus string, wants ...string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		tt.Frame()
		last = strings.Join(tt.Texts(), "\n")
		info, ok := cosBoardSyncGet(ref)
		if ok && info.Status == wantStatus && strings.Contains(last, "看板·"+wantStatus) {
			all := true
			for _, w := range wants {
				if !strings.Contains(last, w) {
					all = false
					break
				}
			}
			if all {
				return last
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待看板关联 %s=%s 超时；最后文本：\n%s", ref.Key(), wantStatus, last)
	return ""
}

func TestCosUVDWorkbenchSidebarShowsBoardEntry(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	s := &cosPanel{
		client: &cosClient{
			tenant: "TEN-2304A003CD164EDC", tenantName: "无人车运营台账",
			role: "owner", roleLabel: "所有者", userID: "USR-UVD",
		},
		prefix: "boardnav-", section: cosSecBrief,
	}
	cosMainSt = s
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(320).Height(900).Children(func() {
			a.cosWorkbenchSidebarHeader(c, themeLightForTest())
			a.cosWorkbenchSidebarNav(c, themeLightForTest())
		})
	}, 340, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"真实功能", "12 项", "协同", "看板", "已交事项与跟进看板"} {
		if !strings.Contains(texts, want) {
			t.Errorf("无人车侧栏缺少看板入口文案 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("看板"); err != nil {
		t.Fatalf("点击看板入口失败（可能不在可视区或被遮挡）: %v\n%s", err, texts)
	}
	tt.Frame()
	if got := s.section; got != cosSecKanban {
		t.Fatalf("点击看板后分区 = %q，want %q（route=%q note=%q）", got, cosSecKanban, a.cvRoute(), s.note)
	}
	if got := a.cvRoute(); got == bdRoute {
		t.Fatalf("点击看板不应跳到旧 Alma/Herdr 看板路由 %q（分区=%q）", bdRoute, s.section)
	}
	if !cosWorkbenchSidebarActive() {
		t.Fatalf("进入工作台内看板后应继续使用统一工作台侧栏（保留真实功能与协同·看板入口），不能切回旧分区导航")
	}
}

func boardEntryFixture(t *testing.T, column string) (*App, *cosPanel, *fakeBoardsServer, cosBoardRef) {
	t.Helper()
	resetBoardEntrySync(t)
	ref := cosBoardRef{Kind: "unmanned", RefID: "task_delay:T-D1"}
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f.boards = []bdBoard{{ID: "b_uvd", Name: "承诺 OS 跟进 · 无人车"}}
	f.cards["b_uvd"] = []bdCard{{
		ID: "c_delay", BoardID: "b_uvd", Title: "无人车任务延误 · T-D1",
		Body:   "来自承诺 OS\n\n" + cosBoardRefMarker(ref),
		Column: column,
	}}
	a, _ := newAlertBoardFeedbackApp(t, f)
	d := cosOpsTestData("2027-01-01")
	d.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("T-D1", 30)}
	d.Counts.TaskDelay, d.Counts.Total = 1, 1
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-2304A003CD164EDC", data: d, at: time.Now()}
	s := &cosPanel{
		client: &cosClient{
			tenant: "TEN-2304A003CD164EDC", tenantName: "无人车运营台账",
			role: "ops", userID: "USR-ALERT",
		},
		prefix: "boardentry-",
	}
	return a, s, f, ref
}

func TestCosOpsAlertsBannerRefreshesExistingBoardLink(t *testing.T) {
	a, s, f, ref := boardEntryFixture(t, "doing")
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosOpsAlertsBanner(c, s, themeLightForTest())
	}, 480, 1200)
	tt.SetScale(2)
	tt.Frame()
	texts := waitBoardEntryText(t, tt, ref, "进行中", "打开看板")
	if strings.Contains(texts, "已放到看板") {
		t.Fatalf("进入页面不应伪造新的交看板成功提示\n%s", texts)
	}
	if _, ok := tt.Find("交看板"); ok {
		t.Fatalf("已关联的报警行不应再显示「交看板」按钮：\n%s", texts)
	}
	// 强制刷新后应读到看板列的最新状态（不是只看本地缓存）。
	f.mu.Lock()
	f.cards["b_uvd"][0].Column = "done"
	f.mu.Unlock()
	a.cosBoardSyncEnsureIfAvailable(s, true)
	texts = waitBoardEntryText(t, tt, ref, "完成", "打开看板")
	if _, ok := tt.Find("交看板"); ok {
		t.Fatalf("刷新后已关联行仍显示「交看板」：\n%s", texts)
	}
	f.mu.Lock()
	writes := len(f.postBoards) + len(f.postCard) + f.patchCount
	f.mu.Unlock()
	if writes != 0 {
		t.Fatalf("只读回读看板不应发生写请求，writes=%d", writes)
	}
}

func TestCosOpsAlertsContentRefreshesExistingBoardLink(t *testing.T) {
	a, s, f, ref := boardEntryFixture(t, "todo")
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(480).Height(1200).Children(func() {
			a.cosOpsAlertsContent(c, s, themeLightForTest())
		})
	}, 500, 1220)
	tt.SetScale(2)
	tt.Frame()
	texts := waitBoardEntryText(t, tt, ref, "待跟进", "打开看板")
	if _, ok := tt.Find("交看板"); ok {
		t.Fatalf("报警独立页已关联行不应再显示「交看板」按钮：\n%s", texts)
	}
	f.mu.Lock()
	writes := len(f.postBoards) + len(f.postCard) + f.patchCount
	f.mu.Unlock()
	if writes != 0 {
		t.Fatalf("报警独立页回读看板不应发生写请求，writes=%d", writes)
	}
}

func TestCosBoardSyncEnsureIfAvailableSkipsWithoutBackend(t *testing.T) {
	resetBoardEntrySync(t)
	a := &App{}
	s := &cosPanel{client: &cosClient{tenant: "TEN-NO-BOARD", tenantName: "无人车运营台账", role: "ops"}}
	a.cosBoardSyncEnsureIfAvailable(s, false)
	cosBoardSyncSt.mu.Lock()
	defer cosBoardSyncSt.mu.Unlock()
	if cosBoardSyncSt.tenant != "" || cosBoardSyncSt.err != "" || !cosBoardSyncSt.at.IsZero() || cosBoardSyncSt.loading {
		t.Fatalf("无本地看板后端时不应写入同步状态/错误：tenant=%q err=%q loading=%v at=%v",
			cosBoardSyncSt.tenant, cosBoardSyncSt.err, cosBoardSyncSt.loading, cosBoardSyncSt.at)
	}
}
