package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	mu       sync.Mutex
	boards   []bdBoard
	cards    map[string][]bdCard
	nextID   int
	patchLog []string
	postCard []string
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
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			f.nextID++
			board := bdBoard{ID: "b_new_" + string(rune('0'+f.nextID)), Name: stringVal(b, "name"),
				Cwd: stringVal(b, "cwd"), Agent: stringVal(b, "agent"), Workspace: stringVal(b, "workspace")}
			f.boards = append(f.boards, board)
			_ = json.NewEncoder(w).Encode(map[string]any{"board": board})
		}
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	id := parts[0]
	if len(parts) == 2 && parts[1] == "cards" && r.Method == http.MethodPost {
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
