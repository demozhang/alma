package app

// 2027-01-01 创始人反馈：工作台「看板」入口点开还是 Alma/Herdr 旧页面（This computer / Orvia /
// Herdr / Install Claude Code）。本文件锁定工作台内 COS 原生跟进看板：
//  - 所有「看板 / 打开看板」入口进入工作台内 kanban 分区，不再 navigate 到旧 /agents/boards；
//  - 页面直接展示当前租户看板的四列与卡片，去掉旧 Alma 深链和 COS marker；
//  - 人工只可标记完成 / 重新打开（todo ↔ done），绝不向 doing 移动（避免旧 herdr 启动逻辑）；
//  - viewer/platform 不显示写按钮，也不能直接移动卡片；
//  - 写失败保留卡片状态并如实提示，成功后重新回读看板与报警关联。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

type kanbanPatchCall struct {
	Path string
	Body map[string]any
}

type fakeKanbanServer struct {
	mu         sync.Mutex
	board      bdBoard
	cards      []bdCard
	getList    int
	getDetail  int
	patches    []kanbanPatchCall
	failPatch  bool
	unexpected []string
}

func (f *fakeKanbanServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/boards")
	if (path == "" || path == "/") && r.Method == http.MethodGet {
		f.mu.Lock()
		f.getList++
		board := f.board
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"boards": []bdBoard{board}})
		return
	}
	if path == "/"+f.board.ID && r.Method == http.MethodGet {
		f.mu.Lock()
		f.getDetail++
		board := f.board
		cards := append([]bdCard(nil), f.cards...)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"board": board, "cards": cards})
		return
	}
	if strings.HasPrefix(path, "/cards/") && r.Method == http.MethodPatch {
		id := strings.TrimPrefix(path, "/cards/")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.patches = append(f.patches, kanbanPatchCall{Path: r.URL.Path, Body: body})
		if f.failPatch {
			http.Error(w, `{"error":"patch failed"}`, http.StatusInternalServerError)
			return
		}
		col, _ := body["column"].(string)
		for i := range f.cards {
			if f.cards[i].ID == id {
				f.cards[i].Column = col
				if col == "done" && f.cards[i].FinishedAt == "" {
					f.cards[i].FinishedAt = "2027-01-01T08:30:00.000Z"
				}
				if col == "todo" {
					f.cards[i].FinishedAt = ""
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"card": f.cards[i]})
				return
			}
		}
		http.Error(w, `{"error":"card not found"}`, http.StatusNotFound)
		return
	}
	f.mu.Lock()
	f.unexpected = append(f.unexpected, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	http.Error(w, "unsupported", http.StatusMethodNotAllowed)
}

func (f *fakeKanbanServer) snapshot() (list, detail int, patches []kanbanPatchCall, unexpected []string, cards []bdCard) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.getList, f.getDetail, append([]kanbanPatchCall(nil), f.patches...), append([]string(nil), f.unexpected...), append([]bdCard(nil), f.cards...)
}

func kanbanBoardFixture() *fakeKanbanServer {
	f := &fakeKanbanServer{board: bdBoard{
		ID: "b_h7mh7o", Name: "承诺 OS 跟进 · 无人车",
		CreatedAt: "2027-01-01T06:25:45.573Z", UpdatedAt: "2027-01-01T06:25:45.573Z",
	}}
	f.cards = []bdCard{
		{
			ID: "c_delay", BoardID: "b_h7mh7o",
			Title: "无人车任务延误 · DP-270101-008-3",
			Body: "来自承诺 OS：任务延误 65 分钟。\n\n" +
				"入口：alma://cos/brief?item=task_delay%3ADP-270101-008-3\n" +
				"请长期跟踪并在有进展时汇总建议。\n\n" +
				"COS 关联：[[cos-link:unmanned:task_delay:DP-270101-008-3]]",
			Column: "todo", Order: 1, CreatedAt: "2027-01-01T06:25:45.573Z", UpdatedAt: "2027-01-01T06:25:45.573Z",
		},
		{
			ID: "c_low", BoardID: "b_h7mh7o",
			Title:  "无人车低电量 · 鲁B20104T",
			Body:   "低电量 18%。\n\n" + cosBoardRefMarker(cosBoardRef{Kind: "unmanned", RefID: "low_battery:LHTDA4B42SABKA089"}),
			Column: "todo", Order: 0, CreatedAt: "2027-01-01T05:10:00.000Z", UpdatedAt: "2027-01-01T05:10:00.000Z",
		},
		{
			ID: "c_done", BoardID: "b_h7mh7o",
			Title:  "昨日已处理事项",
			Body:   "已在昨日完成。",
			Column: "done", Order: 0, CreatedAt: "2026-12-31T05:00:00.000Z", UpdatedAt: "2026-12-31T10:00:00.000Z",
			FinishedAt: "2026-12-31T10:00:00.000Z",
		},
	}
	return f
}

func newKanbanTestApp(t *testing.T, f *fakeKanbanServer) *App {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	a := New()
	a.bd.cur = &bdState{
		host: herdr.LocalHostID,
		be:   &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL, HTTP: srv.Client()},
	}
	oldSt := *cosKanbanSt
	*cosKanbanSt = cosKanbanState{}
	t.Cleanup(func() { *cosKanbanSt = oldSt })
	oldMain := cosMainSt
	cosMainSt = nil
	t.Cleanup(func() { cosMainSt = oldMain })
	resetBoardEntrySync(t)
	return a
}

func kanbanPanel(role string) *cosPanel {
	return &cosPanel{
		client: &cosClient{
			tenant: "TEN-2304A003CD164EDC", tenantName: "无人车运营台账",
			role: role, userID: "USR-KANBAN",
		},
		prefix: "kanban-",
	}
}

func waitKanbanText(t *testing.T, tt *ui.Tester, wants ...string) string {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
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
	t.Fatalf("等待看板文案 %v 超时；最后文本：\n%s", wants, last)
	return ""
}

func waitKanbanCondition(t *testing.T, tt *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if tt != nil {
			tt.Frame()
		}
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待「%s」超时", what)
}

func TestCosKanbanBodyTextCleansMarkersAndLegacyLinks(t *testing.T) {
	body := "来自承诺 OS：任务延误。\r\n\r\n入口：alma://cos/brief?x=1\r\n第二段\nCOS 关联：[[cos-link:unmanned:task_delay:T-1]]\n"
	got := cosKanbanBodyText(body)
	want := "来自承诺 OS：任务延误。\n\n第二段"
	if got != want {
		t.Fatalf("正文净化 = %q，want %q", got, want)
	}
	if cols := cosKanbanColumns; len(cols) != 4 || cols[0].Label != "待跟进" || cols[1].Label != "进行中" || cols[2].Label != "待验收" || cols[3].Label != "完成" {
		t.Fatalf("看板列定义变化：%+v", cols)
	}
	cards := []bdCard{{ID: "b", Column: "todo", Order: 2}, {ID: "a", Column: "todo", Order: 1}, {ID: "x", Column: "done"}}
	gotCards := cosKanbanCardsIn(cards, "todo")
	if len(gotCards) != 2 || gotCards[0].ID != "a" || gotCards[1].ID != "b" {
		t.Fatalf("按列筛选/排序结果 = %+v", gotCards)
	}
}

func TestCosKanbanPageRendersNativeBoardInsideWorkbench(t *testing.T) {
	f := kanbanBoardFixture()
	a := newKanbanTestApp(t, f)
	s := kanbanPanel("owner")
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosKanbanContent(c, s, themeLightForTest())
	}, 1200, 840)
	texts := waitKanbanText(t, tt,
		"跟进看板", "承诺 OS 跟进 · 无人车", "待跟进", "进行中", "待验收", "完成",
		"无人车任务延误 · DP-270101-008-3", "无人车低电量 · 鲁B20104T", "昨日已处理事项", "查看详情")
	for _, legacy := range []string{"This computer", "Orvia", "Install Claude Code", "Connecting…", "Herdr", "Boards"} {
		if strings.Contains(texts, legacy) {
			t.Errorf("工作台内看板不应出现旧 Alma/Herdr 页文案 %q\n%s", legacy, texts)
		}
	}
	if strings.Contains(texts, "[[cos-link:") || strings.Contains(texts, "入口：alma://") {
		t.Errorf("卡片不应把 COS 内部标记/旧深链直接露给用户\n%s", texts)
	}
	if a.cvRoute() == bdRoute {
		t.Fatalf("渲染工作台看板不应跳旧路由 %q", bdRoute)
	}
	if _, ok := tt.Find("标记完成"); !ok {
		t.Errorf("owner 应看到人工标记完成按钮\n%s", texts)
	}
	if _, ok := tt.Find("重新打开"); !ok {
		t.Errorf("owner 应看到已完成卡片的重新打开按钮\n%s", texts)
	}
	list, detail, patches, unexpected, _ := f.snapshot()
	if list < 1 || detail < 1 {
		t.Fatalf("看板只读回读次数不足：list=%d detail=%d", list, detail)
	}
	if len(patches) != 0 || len(unexpected) != 0 {
		t.Fatalf("仅渲染不应写看板或发其他请求：patches=%v unexpected=%v", patches, unexpected)
	}
}

func TestCosKanbanOpenBoardPageEntersWorkbenchNotLegacyRoute(t *testing.T) {
	f := kanbanBoardFixture()
	a := newKanbanTestApp(t, f)
	s := kanbanPanel("ops")
	cosMainSt = s
	a.cosOpenBoardPage()
	if s.section != cosSecKanban {
		t.Fatalf("cosOpenBoardPage 分区 = %q，want %q", s.section, cosSecKanban)
	}
	if a.cvRoute() == bdRoute {
		t.Fatalf("cosOpenBoardPage 仍跳到旧 Alma/Herdr 路由 %q", bdRoute)
	}
	list, detail, patches, unexpected, _ := f.snapshot()
	if list+detail+len(patches)+len(unexpected) != 0 {
		t.Fatalf("仅进入分区不应产生网络请求：list=%d detail=%d patches=%v unexpected=%v", list, detail, patches, unexpected)
	}
}

func TestCosKanbanViewerAndNonWriterRolesCannotMoveCards(t *testing.T) {
	for _, role := range []string{"viewer", "platform", ""} {
		role := role
		t.Run("role="+role, func(t *testing.T) {
			f := kanbanBoardFixture()
			a := newKanbanTestApp(t, f)
			s := kanbanPanel(role)
			tt := ui.NewTester(func(c *ui.Context) {
				a.cosKanbanContent(c, s, themeLightForTest())
			}, 1200, 840)
			texts := waitKanbanText(t, tt, "无人车任务延误 · DP-270101-008-3", "查看详情")
			if _, ok := tt.Find("标记完成"); ok {
				t.Errorf("角色 %q 不应看到标记完成按钮\n%s", role, texts)
			}
			if _, ok := tt.Find("重新打开"); ok {
				t.Errorf("角色 %q 不应看到重新打开按钮\n%s", role, texts)
			}
			a.cosKanbanMove(s, "c_delay", "done")
			if !strings.Contains(cosKanbanSt.ActionErr, "仅所有者或运营") {
				t.Fatalf("角色 %q 直接调用移动应被拒并提示权限：err=%q", role, cosKanbanSt.ActionErr)
			}
			_, _, patches, unexpected, cards := f.snapshot()
			if len(patches) != 0 || len(unexpected) != 0 {
				t.Fatalf("角色 %q 不应写看板：patches=%v unexpected=%v", role, patches, unexpected)
			}
			if cards[0].ID == "c_delay" && cards[0].Column != "todo" {
				t.Fatalf("角色 %q 不应改变卡片列：%q", role, cards[0].Column)
			}
		})
	}
}

func TestCosKanbanDetailCleansBodyAndMarksDone(t *testing.T) {
	f := kanbanBoardFixture()
	f.cards = f.cards[:1]
	a := newKanbanTestApp(t, f)
	s := kanbanPanel("owner")
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosKanbanContent(c, s, themeLightForTest())
	}, 1200, 840)
	waitKanbanText(t, tt, "无人车任务延误 · DP-270101-008-3", "查看详情")
	if err := tt.Click("查看详情"); err != nil {
		t.Fatalf("点击查看详情失败：%v", err)
	}
	texts := waitKanbanText(t, tt, "事项详情", "来自承诺 OS：任务延误 65 分钟。", "请长期跟踪并在有进展时汇总建议。", "标记为完成")
	if strings.Contains(texts, "[[cos-link:") || strings.Contains(texts, "入口：alma://") {
		t.Errorf("详情不应显示内部 marker 或旧 Alma 深链\n%s", texts)
	}
	if err := tt.Click("标记为完成"); err != nil {
		t.Fatalf("点击「标记为完成」失败：%v", err)
	}
	waitKanbanCondition(t, tt, "PATCH done 并回读为完成", func() bool {
		_, _, patches, _, cards := f.snapshot()
		return len(patches) == 1 && len(cards) == 1 && cards[0].Column == "done" && cosKanbanSt.Cards[0].Column == "done" && !cosKanbanSt.Busy["c_delay"]
	})
	_, _, patches, unexpected, _ := f.snapshot()
	if len(patches) != 1 {
		t.Fatalf("应只写一次：%+v", patches)
	}
	if patches[0].Path != "/api/boards/cards/c_delay" {
		t.Fatalf("PATCH 路径 = %q", patches[0].Path)
	}
	if len(patches[0].Body) != 1 || patches[0].Body["column"] != "done" {
		t.Fatalf("PATCH body 应只有 column=done：%+v", patches[0].Body)
	}
	if len(unexpected) != 0 {
		t.Fatalf("不应有其他写/未知请求：%v", unexpected)
	}
	if cosKanbanSt.ActionErr != "" {
		t.Fatalf("成功后不应残留错误：%q", cosKanbanSt.ActionErr)
	}
	// 完成后的卡片应出现在「完成」列，并可人工重新打开。
	texts = waitKanbanText(t, tt, "重新打开", "完成于")
	if strings.Contains(texts, "This computer") || strings.Contains(texts, "Herdr") {
		t.Fatalf("操作后不应跳到旧页面\n%s", texts)
	}
}

func TestCosKanbanMoveRejectsDoingAndShowsPatchFailure(t *testing.T) {
	f := kanbanBoardFixture()
	f.cards = f.cards[:1]
	a := newKanbanTestApp(t, f)
	s := kanbanPanel("owner")
	tt := ui.NewTester(func(c *ui.Context) {
		a.cosKanbanContent(c, s, themeLightForTest())
	}, 1200, 840)
	waitKanbanText(t, tt, "无人车任务延误 · DP-270101-008-3", "标记完成")

	// 绝不提供「进行中」动作：旧 Alma 后端会尝试启动 herdr Agent，Web 上必然失败。
	a.cosKanbanMove(s, "c_delay", "doing")
	_, _, patches, unexpected, cards := f.snapshot()
	if len(patches) != 0 || len(unexpected) != 0 || cards[0].Column != "todo" || cosKanbanSt.Cards[0].Column != "todo" {
		t.Fatalf("doing 必须被拒绝且零写入：patches=%v unexpected=%v cards=%+v st=%+v", patches, unexpected, cards, cosKanbanSt.Cards)
	}

	// 写失败：保留卡片在待跟进，不提前改成完成；显示错误；之后可重试成功。
	f.mu.Lock()
	f.failPatch = true
	f.mu.Unlock()
	a.cosKanbanMove(s, "c_delay", "done")
	waitKanbanCondition(t, tt, "PATCH 失败后的错误提示", func() bool {
		_, _, patches, _, _ := f.snapshot()
		return len(patches) == 1 && !cosKanbanSt.Busy["c_delay"] && cosKanbanSt.ActionErr != ""
	})
	if !strings.Contains(cosKanbanSt.ActionErr, "更新看板卡片失败") {
		t.Fatalf("失败提示不清晰：%q", cosKanbanSt.ActionErr)
	}
	texts := waitKanbanText(t, tt, "更新看板卡片失败")
	if strings.Contains(texts, "完成于") {
		t.Fatalf("写失败不应把卡片提前显示为完成\n%s", texts)
	}
	_, _, _, _, cards = f.snapshot()
	if cards[0].Column != "todo" || cosKanbanSt.Cards[0].Column != "todo" {
		t.Fatalf("写失败后卡片列不应变化：server=%q local=%q", cards[0].Column, cosKanbanSt.Cards[0].Column)
	}

	f.mu.Lock()
	f.failPatch = false
	f.mu.Unlock()
	a.cosKanbanMove(s, "c_delay", "done")
	waitKanbanCondition(t, tt, "失败后重试成功", func() bool {
		_, _, patches, _, cs := f.snapshot()
		return len(patches) == 2 && len(cs) == 1 && cs[0].Column == "done" && cosKanbanSt.Cards[0].Column == "done" && cosKanbanSt.ActionErr == ""
	})
	_, _, patches, _, _ = f.snapshot()
	for _, pc := range patches {
		if pc.Body["column"] != "done" || len(pc.Body) != 1 {
			t.Fatalf("每次 PATCH 只应带 column=done：%+v", pc)
		}
	}
}
