package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestCosBoardNameForTenant(t *testing.T) {
	if got := cosBoardNameForTenant("TEN-39A1D2B883C44122", "盛包"); got != "承诺 OS 跟进 · 盛包" {
		t.Fatalf("盛包 board name = %q", got)
	}
	if got := cosBoardNameForTenant("TEN-2304A003CD164EDC", "无人车运营台账"); got != "承诺 OS 跟进 · 无人车" {
		t.Fatalf("unmanned board name = %q", got)
	}
	if got := cosBoardNameForTenant("TEN-XYZ123456", ""); got != "承诺 OS 跟进 · 123456" {
		t.Fatalf("fallback board name = %q", got)
	}
	if !cosBoardIsManagedName("承诺 OS 跟进") || !cosBoardIsManagedName("承诺 OS 跟进 · 无人车") {
		t.Fatal("managed names")
	}
	if cosBoardIsManagedName("我的看板") {
		t.Fatal("non-managed name misdetected")
	}
}

type fakeBoardsServer struct {
	mu         sync.Mutex
	boards     []bdBoard
	cards      map[string][]bdCard
	nextID     int
	patchCount int
	patchLog   []string
	postCard   []string
	postBoards []map[string]any // POST /api/boards 的原始请求体（断言无 cwd 时不写空 cwd/agent）
	// 交看板反馈测试用故障/阻塞开关（其它用例保持零值即可）。
	boardPostHook func()
	failBoardPost bool
	failCardPost  bool
}

func (f *fakeBoardsServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/boards")
	if path == "" || path == "/" {
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"boards": f.boards})
		case http.MethodPost:
			if f.failBoardPost {
				http.Error(w, "boards unavailable", http.StatusInternalServerError)
				return
			}
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			if f.boardPostHook != nil {
				f.boardPostHook()
			}
			f.nextID++
			board := bdBoard{ID: "b_new_" + string(rune('0'+f.nextID)), Name: stringVal(b, "name"),
				Cwd: stringVal(b, "cwd"), Agent: stringVal(b, "agent"), Workspace: stringVal(b, "workspace")}
			f.boards = append(f.boards, board)
			f.postBoards = append(f.postBoards, b)
			_ = json.NewEncoder(w).Encode(map[string]any{"board": board})
		}
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	id := parts[0]
	if len(parts) == 2 && parts[1] == "cards" && r.Method == http.MethodPost {
		if f.failCardPost {
			http.Error(w, "add card failed", http.StatusInternalServerError)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		cd := bdCard{ID: "c_new", BoardID: id, Title: stringVal(req, "title"), Body: stringVal(req, "body"), Column: stringVal(req, "column")}
		if cd.Column == "" {
			cd.Column = "todo"
		}
		f.cards[id] = append(f.cards[id], cd)
		f.postCard = append(f.postCard, cd.Title)
		_ = json.NewEncoder(w).Encode(map[string]any{"card": cd})
		return
	}
	if r.Method == http.MethodPatch {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.patchCount++
		name := stringVal(req, "name")
		for i := range f.boards {
			if f.boards[i].ID == id {
				if name != "" {
					f.boards[i].Name = name
					f.patchLog = append(f.patchLog, id+"->"+name)
				}
				if v := stringVal(req, "cwd"); v != "" {
					f.boards[i].Cwd = v
				}
				if v := stringVal(req, "workspace"); v != "" {
					f.boards[i].Workspace = v
				}
				if v := stringVal(req, "agent"); v != "" {
					f.boards[i].Agent = v
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"board": f.boards[i]})
				return
			}
		}
		http.Error(w, "not found", 404)
		return
	}
	if r.Method == http.MethodGet {
		for _, b := range f.boards {
			if b.ID == id {
				_ = json.NewEncoder(w).Encode(map[string]any{"board": b, "cards": f.cards[id]})
				return
			}
		}
		http.Error(w, "not found", 404)
		return
	}
	http.Error(w, "unsupported", 405)
}

func stringVal(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func newFakeBoardState(t *testing.T, f *fakeBoardsServer) (*App, *bdState) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	a := &App{ctx: context.Background()}
	st := &bdState{host: herdr.LocalHostID, be: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL, HTTP: srv.Client()}}
	a.bd.cur = st
	return a, st
}

func TestCosBoardEnsureTenantBoardRenamesLegacyForShengbao(t *testing.T) {
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f.boards = []bdBoard{{ID: "b_legacy", Name: "承诺 OS 跟进"}}
	f.cards["b_legacy"] = []bdCard{{ID: "c1", BoardID: "b_legacy", Title: "跟进订单 10240", Column: "todo"}}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-39A1D2B883C44122", "盛包")
	if err != nil {
		t.Fatalf("ensure err: %v", err)
	}
	if b.ID != "b_legacy" || b.Name != "承诺 OS 跟进 · 盛包" {
		t.Fatalf("want legacy renamed, got %+v", b)
	}
	if len(f.patchLog) != 1 || f.patchLog[0] != "b_legacy->承诺 OS 跟进 · 盛包" {
		t.Fatalf("patch log = %v", f.patchLog)
	}
}

func TestCosBoardEnsureTenantBoardCreatesUnmannedBoardAndCopiesOnlyUnmanned(t *testing.T) {
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f.boards = []bdBoard{{ID: "b_legacy", Name: "承诺 OS 跟进"}}
	f.cards["b_legacy"] = []bdCard{
		{ID: "c1", BoardID: "b_legacy", Title: "跟进订单 10240 · 客户甲", Column: "todo"},
		{ID: "c2", BoardID: "b_legacy", Title: "无人车 · 每天每车公里/趟数与路线趟数（长期）", Body: "原正文", Column: "review", LastReply: "昨日平均 95.72km"},
		{ID: "c3", BoardID: "b_legacy", Title: "无人车异常 · 到站待卸", Body: "[[cos-link:unmanned:pending_unload]]", Column: "doing"},
	}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-2304A003CD164EDC", "无人车运营台账")
	if err != nil {
		t.Fatalf("ensure err: %v", err)
	}
	if b.Name != "承诺 OS 跟进 · 无人车" || b.ID == "b_legacy" {
		t.Fatalf("want new unmanned board, got %+v", b)
	}
	if len(f.postCard) != 2 {
		t.Fatalf("want only 2 unmanned cards copied, got %v", f.postCard)
	}
	for _, title := range f.postCard {
		if strings.HasPrefix(title, "跟进订单") {
			t.Fatalf("shengbao order card leaked into unmanned board: %s", title)
		}
	}
	foundReply := false
	for _, cd := range f.cards[b.ID] {
		if strings.Contains(cd.Body, "昨日平均 95.72km") {
			foundReply = true
		}
	}
	if !foundReply {
		t.Fatal("copied unmanned card lost last reply context")
	}
}

func TestCosBoardEnsureTenantBoardInheritsAndRepairsRunContext(t *testing.T) {
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f.boards = []bdBoard{
		{ID: "b_legacy", Name: "承诺 OS 跟进", Cwd: "/Users/zhanglei/commitment-os", Agent: "pi"},
		{ID: "b_uvd", Name: "承诺 OS 跟进 · 无人车", Cwd: "", Agent: "", Workspace: ""},
	}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-2304A003CD164EDC", "无人车运营台账")
	if err != nil {
		t.Fatalf("ensure err: %v", err)
	}
	if b.ID != "b_uvd" || b.Cwd != "/Users/zhanglei/commitment-os" || b.Agent != "pi" {
		t.Fatalf("existing tenant board not repaired with run context: %+v", b)
	}
	// 新建板也要继承 cwd/agent（否则卡片开始报 Say where it runs）
	f2 := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f2.boards = []bdBoard{{ID: "b_legacy", Name: "承诺 OS 跟进", Cwd: "/Users/zhanglei/commitment-os", Agent: "pi"}}
	a2, st2 := newFakeBoardState(t, f2)
	nb, err := a2.cosBoardEnsureTenantBoard(st2, "TEN-2304A003CD164EDC", "无人车运营台账")
	if err != nil {
		t.Fatalf("create err: %v", err)
	}
	if nb.Cwd != "/Users/zhanglei/commitment-os" || nb.Agent != "pi" {
		t.Fatalf("new tenant board missing inherited run context: %+v", nb)
	}
}

// stubCosBoardRunCtx 注入默认运行位置解析依赖，测试不依赖真实 home / 仓库目录。
func stubCosBoardRunCtx(t *testing.T, wd string, gitCommon func(string) (string, error), home string, isDir func(string) bool) {
	t.Helper()
	oldGetwd, oldHome, oldGit, oldDir := cosBoardGetwd, cosBoardUserHomeDir, cosBoardGitCommonDir, cosBoardDirExists
	t.Cleanup(func() {
		cosBoardGetwd, cosBoardUserHomeDir, cosBoardGitCommonDir, cosBoardDirExists = oldGetwd, oldHome, oldGit, oldDir
	})
	cosBoardGetwd = func() (string, error) { return wd, nil }
	cosBoardUserHomeDir = func() (string, error) { return home, nil }
	if gitCommon == nil {
		cosBoardGitCommonDir = func(string) (string, error) { return "", fmt.Errorf("not a git repo") }
	} else {
		cosBoardGitCommonDir = gitCommon
	}
	if isDir == nil {
		cosBoardDirExists = func(string) bool { return false }
	} else {
		cosBoardDirExists = isDir
	}
}

func TestCosBoardEnsureTenantBoardPatchesDefaultRunCtxWhenStoreHasNone(t *testing.T) {
	stubCosBoardRunCtx(t, "/tmp/wt", func(string) (string, error) { return "/tmp/alma-main/.git", nil }, "/tmp/home", nil)
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f.boards = []bdBoard{
		{ID: "b_tenant", Name: "承诺 OS 跟进 · 盛包"},
		{ID: "b_blank", Name: "我的看板"},
	}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-39A1D2B883C44122", "盛包")
	if err != nil {
		t.Fatalf("ensure err: %v", err)
	}
	if b.ID != "b_tenant" || b.Cwd != "/tmp/alma-main" || b.Agent != "pi" {
		t.Fatalf("tenant board not repaired with default run context: %+v", b)
	}
	if f.patchCount != 1 || len(f.boards) != 2 {
		t.Fatalf("want 1 PATCH and no new board, got patchCount=%d boards=%d", f.patchCount, len(f.boards))
	}
	if f.boards[0].Cwd != "/tmp/alma-main" || f.boards[0].Agent != "pi" {
		t.Fatalf("store board missing default run context: %+v", f.boards[0])
	}
	if f.boards[1].Cwd != "" || f.boards[1].Agent != "" {
		t.Fatalf("unrelated board must not be touched: %+v", f.boards[1])
	}
}

func TestCosBoardEnsureTenantBoardCreatesWithDefaultRunCtxWithoutInheritance(t *testing.T) {
	stubCosBoardRunCtx(t, "/tmp/wt", func(string) (string, error) { return "/tmp/alma-main/.git", nil }, "/tmp/home", nil)
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f.boards = []bdBoard{{ID: "b_blank", Name: "空白看板"}}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-2304A003CD164EDC", "无人车运营台账")
	if err != nil {
		t.Fatalf("create err: %v", err)
	}
	if b.Name != "承诺 OS 跟进 · 无人车" || b.ID == "b_blank" {
		t.Fatalf("want new tenant board, got %+v", b)
	}
	if b.Cwd != "/tmp/alma-main" || b.Agent != "pi" {
		t.Fatalf("new tenant board missing default run context: %+v", b)
	}
	if len(f.boards) != 2 || f.boards[1].Cwd != "/tmp/alma-main" || f.boards[1].Agent != "pi" {
		t.Fatalf("create request missing default run context: %+v", f.boards)
	}
}

func TestCosBoardEnsureTenantBoardKeepsExistingRunCtx(t *testing.T) {
	stubCosBoardRunCtx(t, "/tmp/wt", func(string) (string, error) { return "/tmp/alma-main/.git", nil }, "/tmp/home", nil)
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f.boards = []bdBoard{{ID: "b_tenant", Name: "承诺 OS 跟进 · 盛包", Cwd: "/keep/me", Agent: "codex"}}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-39A1D2B883C44122", "盛包")
	if err != nil {
		t.Fatalf("ensure err: %v", err)
	}
	if b.Cwd != "/keep/me" || b.Agent != "codex" {
		t.Fatalf("existing run context overwritten: %+v", b)
	}
	if f.patchCount != 0 || f.boards[0].Cwd != "/keep/me" || f.boards[0].Agent != "codex" {
		t.Fatalf("existing run context should not be PATCHed: patchCount=%d board=%+v", f.patchCount, f.boards[0])
	}
}

// 2027-01-01：Web/云端没有本地 cwd 时不再拒绝建板（创始人点「交看板」报「缺少运行位置」）。
// 无运行位置时只建板本体/保留已有板，不 PATCH/POST 空 cwd 或空 agent。
func TestCosBoardEnsureTenantBoardAllowsNoRunCtx(t *testing.T) {
	stubCosBoardRunCtx(t, "", nil, "/tmp/home", func(string) bool { return false })
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	f.boards = []bdBoard{{ID: "b_tenant", Name: "承诺 OS 跟进 · 盛包"}}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-39A1D2B883C44122", "盛包")
	if err != nil {
		t.Fatalf("无本地运行位置应保留已有看板，不应报错：%v", err)
	}
	if b == nil || b.ID != "b_tenant" || b.Cwd != "" {
		t.Fatalf("已有无用例看板应原样返回：%+v", b)
	}
	if f.patchCount != 0 || f.boards[0].Cwd != "" || f.boards[0].Agent != "" {
		t.Fatalf("board must not be written with empty ctx: patchCount=%d board=%+v", f.patchCount, f.boards[0])
	}
}

func TestCosBoardEnsureTenantBoardCreatesWithoutCwdOnWeb(t *testing.T) {
	stubCosBoardRunCtx(t, "", nil, "/tmp/home", func(string) bool { return false })
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-2304A003CD164EDC", "无人车运营台账")
	if err != nil {
		t.Fatalf("无 cwd 应仍能创建租户看板：%v", err)
	}
	if b == nil || b.Name != "承诺 OS 跟进 · 无人车" || b.ID == "" {
		t.Fatalf("created board = %+v", b)
	}
	if len(f.boards) != 1 || f.boards[0].Cwd != "" {
		t.Fatalf("boards = %+v", f.boards)
	}
	if len(f.postBoards) != 1 {
		t.Fatalf("POST /api/boards count = %d", len(f.postBoards))
	}
	if _, ok := f.postBoards[0]["cwd"]; ok {
		t.Fatalf("无运行位置时不能 POST 空/伪造 cwd：%+v", f.postBoards[0])
	}
	if _, ok := f.postBoards[0]["agent"]; ok {
		t.Fatalf("无运行位置时不应强制写 agent：%+v", f.postBoards[0])
	}
}

func TestCosBoardEnsureTenantBoardStillPassesCwdWhenResolvable(t *testing.T) {
	stubCosBoardRunCtx(t, "/tmp/alma", nil, "/tmp/home", func(string) bool { return true })
	f := &fakeBoardsServer{cards: map[string][]bdCard{}}
	a, st := newFakeBoardState(t, f)
	b, err := a.cosBoardEnsureTenantBoard(st, "TEN-2304A003CD164EDC", "无人车运营台账")
	if err != nil {
		t.Fatalf("ensure err: %v", err)
	}
	if b == nil || b.Cwd != "/tmp/alma" || b.Agent != "pi" {
		t.Fatalf("桌面端仍应自动带 cwd/agent：%+v", b)
	}
	if len(f.postBoards) != 1 || stringVal(f.postBoards[0], "cwd") != "/tmp/alma" || stringVal(f.postBoards[0], "agent") != "pi" {
		t.Fatalf("POST body = %+v", f.postBoards)
	}
}

func TestCosBoardDefaultRunCtx(t *testing.T) {
	t.Run("worktree uses main repo root from absolute common dir", func(t *testing.T) {
		gitCommon := func(dir string) (string, error) {
			if dir != "/tmp/wt" {
				t.Fatalf("git -C dir = %q, want /tmp/wt", dir)
			}
			return "/tmp/alma-main/.git", nil
		}
		stubCosBoardRunCtx(t, "/tmp/wt", gitCommon, "/tmp/home", nil)
		cwd, agent := cosBoardDefaultRunCtx()
		if cwd != "/tmp/alma-main" || agent != "pi" {
			t.Fatalf("default run ctx = (%q, %q), want (/tmp/alma-main, pi)", cwd, agent)
		}
	})

	t.Run("relative common dir joined with cwd", func(t *testing.T) {
		stubCosBoardRunCtx(t, "/tmp/alma-poc/desktop-native/internal/app",
			func(string) (string, error) { return "../../../.git", nil }, "/tmp/home", nil)
		cwd, agent := cosBoardDefaultRunCtx()
		if cwd != "/tmp/alma-poc" || agent != "pi" {
			t.Fatalf("default run ctx = (%q, %q), want (/tmp/alma-poc, pi)", cwd, agent)
		}
	})

	t.Run("git failure falls back to process cwd", func(t *testing.T) {
		stubCosBoardRunCtx(t, "/tmp/plainwd", nil, "/tmp/home", func(p string) bool { return p == "/tmp/plainwd" })
		cwd, agent := cosBoardDefaultRunCtx()
		if cwd != "/tmp/plainwd" || agent != "pi" {
			t.Fatalf("default run ctx = (%q, %q), want (/tmp/plainwd, pi)", cwd, agent)
		}
	})

	t.Run("home commitment-os fallback when cwd unavailable", func(t *testing.T) {
		home := "/tmp/fakehome"
		want := filepath.Join(home, "commitment-os")
		stubCosBoardRunCtx(t, "/tmp/gone", nil, home, func(p string) bool { return p == want })
		cwd, agent := cosBoardDefaultRunCtx()
		if cwd != want || agent != "pi" {
			t.Fatalf("default run ctx = (%q, %q), want (%q, pi)", cwd, agent, want)
		}
	})

	t.Run("empty when nothing resolves", func(t *testing.T) {
		stubCosBoardRunCtx(t, "", nil, "/tmp/fakehome", func(string) bool { return false })
		cwd, agent := cosBoardDefaultRunCtx()
		if cwd != "" || agent != "" {
			t.Fatalf("default run ctx = (%q, %q), want empty", cwd, agent)
		}
	})
}

func TestCosRoleMenuConsoleGate(t *testing.T) {
	viewer := &cosPanel{client: &cosClient{role: "viewer", roleLabel: "销售经理"}}
	if cosRoleCanManageConsole(viewer) {
		t.Fatal("viewer must not see console/legion admin menu")
	}
	for _, role := range []string{"owner", "ops"} {
		p := &cosPanel{client: &cosClient{role: role}}
		if !cosRoleCanManageConsole(p) {
			t.Fatalf("role %s must see console menu", role)
		}
	}
	if !cosRoleCanManageConsole(&cosPanel{client: &cosClient{role: "viewer", platform: true}}) {
		t.Fatal("platform admin should see console")
	}
}
