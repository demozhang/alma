package app

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// 2027-01-01 创始人反馈：无人车「今日运营」右栏报警里点「交看板」没看到反馈。
// 锁定两层修复：
//  1. 点击立刻在卡片内显示「交看板中…」，不依赖屏幕底部转瞬即逝的 toast；服务端无本地
//     cwd（Web/云端）时仍能建租户看板并加卡，不再报「缺少运行位置」；
//  2. 成功后在报警卡行内常驻「已放到看板…」并把行内动作换成「待跟进 + 打开看板」；
//     失败时行内出现「交看板失败」+「重试」，重试成功无需刷新整页。

func resetAlertBoardFeedbackGlobals(t *testing.T) {
	t.Helper()
	cosBoardSyncSt.mu.Lock()
	prevLinks, prevTenant, prevAt := cosBoardSyncSt.links, cosBoardSyncSt.tenant, cosBoardSyncSt.at
	cosBoardSyncSt.links = map[string]cosBoardLinkInfo{}
	cosBoardSyncSt.tenant = ""
	cosBoardSyncSt.mu.Unlock()
	t.Cleanup(func() {
		cosBoardSyncSt.mu.Lock()
		cosBoardSyncSt.links, cosBoardSyncSt.tenant, cosBoardSyncSt.at = prevLinks, prevTenant, prevAt
		cosBoardSyncSt.mu.Unlock()
	})
	cosOpsAlertBannerResetTab()
	t.Cleanup(cosOpsAlertBannerResetTab)
	oldAlerts := cosOpsAlertsSt
	t.Cleanup(func() { cosOpsAlertsSt = oldAlerts })
}

func newAlertBoardFeedbackApp(t *testing.T, f *fakeBoardsServer) (*App, *bdState) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	a := New()
	st := &bdState{
		host: herdr.LocalHostID,
		be:   &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL, HTTP: srv.Client()},
	}
	a.bd.cur = st
	return a, st
}

func alertBoardFeedbackPanel(t *testing.T, a *App) (*cosPanel, *ui.Tester, cosBoardRef) {
	t.Helper()
	d := cosOpsTestData("2027-01-01")
	d.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("T-D1", 30)}
	d.Counts.TaskDelay, d.Counts.Total = 1, 1
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-2304A003CD164EDC", data: d, at: time.Now()}
	s := &cosPanel{
		client: &cosClient{
			tenant: "TEN-2304A003CD164EDC", tenantName: "无人车运营台账", role: "ops", userID: "USR-ALERT",
		},
		prefix: "alertfb-",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosOpsAlertsBanner(c, s, a.palette(c))
	}, 480, 1200)
	tt.SetScale(2)
	tt.Frame()
	ref := cosBoardRef{Kind: "unmanned", RefID: "task_delay:T-D1"}
	return s, tt, ref
}

func waitAlertBoardText(t *testing.T, tt *ui.Tester, wants ...string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		tt.Frame()
		last = strings.Join(tt.Texts(), "\n")
		ok := true
		for _, w := range wants {
			if !strings.Contains(last, w) {
				ok = false
				break
			}
		}
		if ok {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待界面出现 %q 超时；当前文本：\n%s", strings.Join(wants, " / "), last)
	return last
}

func TestCosOpsAlertBoardActionInlineFeedbackOnWebCreate(t *testing.T) {
	resetAlertBoardFeedbackGlobals(t)
	stubCosBoardRunCtx(t, "", nil, "/tmp/home", func(string) bool { return false })
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	started := make(chan struct{})
	release := make(chan struct{})
	f.boardPostHook = func() {
		close(started)
		<-release
	}
	a, _ := newAlertBoardFeedbackApp(t, f)
	s, tt, ref := alertBoardFeedbackPanel(t, a)

	if err := tt.Click("交看板"); err != nil {
		t.Fatalf("click 交看板: %v", err)
	}
	tt.Frame()
	pending := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(pending, "交看板中…") {
		t.Fatalf("点击后应立即显示行内「交看板中…」：\n%s", pending)
	}
	if !strings.Contains(pending, "正在交给看板…") {
		t.Fatalf("报警卡内应显示「正在交给看板…」：\n%s", pending)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("点击后未发起新建看板请求")
	}
	// 再点一次不能重复建板。
	if err := tt.Click("交看板"); err == nil {
		tt.Frame()
	}
	close(release)

	texts := waitAlertBoardText(t, tt, "已放到看板", "待跟进", "打开看板")
	if !strings.Contains(texts, "承诺 OS 跟进 · 无人车") {
		t.Fatalf("成功反馈应写出看板名：\n%s", texts)
	}
	if strings.Contains(texts, "缺少运行位置") || strings.Contains(texts, "交看板失败") {
		t.Fatalf("Web 无本地 cwd 时不应再报缺少运行位置：\n%s", texts)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.boards) != 1 || f.boards[0].Name != "承诺 OS 跟进 · 无人车" || f.boards[0].Cwd != "" {
		t.Fatalf("应只建 1 块无 cwd 的无人车看板：%+v", f.boards)
	}
	if len(f.postBoards) != 1 {
		t.Fatalf("只应 POST 一次看板：%+v", f.postBoards)
	}
	if _, ok := f.postBoards[0]["cwd"]; ok {
		t.Fatalf("无 cwd 时不能 POST 空/伪造 cwd：%+v", f.postBoards[0])
	}
	cards := f.cards[f.boards[0].ID]
	if len(cards) != 1 || !strings.Contains(cards[0].Title, "T-D1") {
		t.Fatalf("应在租户看板加 1 张 T-D1 卡：%+v", cards)
	}
	if !strings.Contains(cards[0].Body, cosBoardRefMarker(ref)) {
		t.Fatalf("卡片正文缺关联标记 %q：%s", cosBoardRefMarker(ref), cards[0].Body)
	}
	if info, ok := cosBoardSyncGet(ref); !ok || info.Status != "待跟进" || info.CardID != "c_new" {
		t.Fatalf("看板关联状态未回写：%+v ok=%v", info, ok)
	}
	if s.boardNoteTone != "ok" || !strings.Contains(s.boardNote, "已放到看板") {
		t.Fatalf("看板行内反馈状态不符：tone=%q note=%q", s.boardNoteTone, s.boardNote)
	}
}

func TestCosOpsAlertBoardActionFailureThenRetrySucceeds(t *testing.T) {
	resetAlertBoardFeedbackGlobals(t)
	stubCosBoardRunCtx(t, "", nil, "/tmp/home", func(string) bool { return false })
	f := &fakeBoardsServer{cards: map[string][]bdCard{}, failBoardPost: true}
	a, _ := newAlertBoardFeedbackApp(t, f)
	_, tt, _ := alertBoardFeedbackPanel(t, a)

	if err := tt.Click("交看板"); err != nil {
		t.Fatalf("click 交看板: %v", err)
	}
	tt.Frame()
	failed := waitAlertBoardText(t, tt, "交看板失败", "重试")
	if !strings.Contains(failed, "交看板失败：") {
		t.Fatalf("失败反馈应写在报警卡内：\n%s", failed)
	}
	f.mu.Lock()
	if len(f.boards) != 0 {
		f.mu.Unlock()
		t.Fatalf("服务端失败时不应假装建好看板：%+v", f.boards)
	}
	f.failBoardPost = false
	f.mu.Unlock()

	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试: %v", err)
	}
	tt.Frame()
	texts := waitAlertBoardText(t, tt, "已放到看板", "打开看板")
	if strings.Contains(texts, "交看板失败：") {
		t.Fatalf("重试成功后不应仍显示失败反馈：\n%s", texts)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.boards) != 1 || len(f.cards[f.boards[0].ID]) != 1 {
		t.Fatalf("重试后应成功建板并加卡：boards=%+v cards=%+v", f.boards, f.cards)
	}
}

func TestCosSendToBoardRefWithoutHerdrShowsInlineFailure(t *testing.T) {
	resetAlertBoardFeedbackGlobals(t)
	// 空 App 没有任何看板后端（Herdr 未连接）：点「交看板」应直接走行内失败反馈，
	// 不进入 goroutine，也不留一个永远「交看板中…」的 busy 状态。
	a := &App{}
	s := &cosPanel{client: &cosClient{tenant: "TEN-2304A003CD164EDC", tenantName: "无人车运营台账", role: "ops", userID: "U"}, prefix: "alertfb-"}
	ref := cosBoardRef{Kind: "unmanned", RefID: "task_delay:T-NOHERDR"}
	a.cosSendToBoardRef(s, "无人车任务延误 · T-NOHERDR", "详情", "alma://cos/brief", ref, "无人车报警")
	key := ref.Key()
	if s.boardBusy[key] {
		t.Fatalf("无看板后端时应立即结束 busy：%+v", s.boardBusy)
	}
	if !strings.Contains(s.boardErrs[key], "看板服务未连接") {
		t.Fatalf("boardErrs = %q", s.boardErrs[key])
	}
	if s.boardNoteTone != "err" || !strings.Contains(s.boardNote, "交看板失败") {
		t.Fatalf("行内反馈 = tone %q note %q", s.boardNoteTone, s.boardNote)
	}
}

func TestCosOpsAlertsContentShowsBoardNote(t *testing.T) {
	resetAlertBoardFeedbackGlobals(t)
	d := cosOpsTestData("2027-01-01")
	d.TaskDelay = []cosOpsTaskDelay{cosOpsDelay("T-D1", 30)}
	d.Counts.TaskDelay, d.Counts.Total = 1, 1
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UV", data: d, at: time.Now()}
	a := &App{}
	panel := &cosPanel{
		client:        &cosClient{role: "ops", tenant: "TEN-UV", tenantName: "无人车运营台账"},
		prefix:        "alertpg-",
		boardNote:     "已放到看板「承诺 OS 跟进 · 无人车」待跟进（无人车报警）：无人车任务延误 · T-D1",
		boardNoteTone: "ok",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosOpsAlertsContent(c, panel, themeLightForTest())
	}, 500, 1000)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已放到看板「承诺 OS 跟进 · 无人车」") {
		t.Fatalf("报警独立页也应常驻显示交看板反馈：\n%s", texts)
	}
}
