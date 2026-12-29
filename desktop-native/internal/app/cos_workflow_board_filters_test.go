package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestCosBoardPageFilteredParams 流程看板服务端筛选参数透传（后端真值钉死）。
func TestCosBoardPageFilteredParams(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		got = r.URL.Query()
		fmt.Fprint(w, `{"templates":[],"instances":[],"total":0,"offset":0,"limit":50,"counts":{}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-S"}
	if _, err := c.cosBoardPageFiltered(50, 100, "in_progress", "R4", cosBoardQFilters{
		Q: "订单", DateFrom: "2026-12-01", DateTo: "2026-12-29", Owner: "小张", Mine: true, TabCount: true,
	}); err != nil {
		t.Fatalf("cosBoardPageFiltered: %v", err)
	}
	want := map[string]string{
		"limit": "50", "offset": "100", "status": "in_progress", "rule_id": "R4",
		"q": "订单", "date_from": "2026-12-01", "date_to": "2026-12-29",
		"owner": "小张", "mine": "true", "tab_counts": "true",
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Fatalf("param %s = %q, want %q (all: %v)", k, got.Get(k), v, got)
		}
	}
	// 不带筛选不传
	if _, err := c.cosBoardPage(50, 0, "", ""); err != nil {
		t.Fatalf("cosBoardPage: %v", err)
	}
	for _, k := range []string{"q", "date_from", "date_to", "owner", "mine", "tab_counts", "status", "rule_id"} {
		if got.Get(k) != "" {
			t.Fatalf("param %s should be empty, got %q", k, got.Get(k))
		}
	}
}

func TestCosBoardFilterSig(t *testing.T) {
	st := &cosboardState{}
	base := cosBoardFilterSig(st)
	st.mine = true
	if cosBoardFilterSig(st) == base {
		t.Fatalf("mine toggle should change sig")
	}
	st.filters.Search = "流程"
	if cosBoardFilterSig(st) == cosBoardFilterSig(&cosboardState{mine: true}) {
		t.Fatalf("search should change sig")
	}
	qf := cosboardQFiltersNow(st)
	if !qf.Mine || !qf.TabCount || qf.Q != "流程" {
		t.Fatalf("qfilters now wrong: %+v", qf)
	}
	// 非法日期不传
	st.filters.DateFrom = "2026/12/01"
	qf = cosboardQFiltersNow(st)
	if qf.DateFrom != "" {
		t.Fatalf("invalid date should not be passed: %+v", qf)
	}
}

// TestCosBoardFilterBarRender 流程看板筛选条渲染守卫：日期/搜索/负责人/我的/清空；
// 主文案无英文残留；筛选激活不触发网络（fetchedSig 对齐）。
func TestCosBoardFilterBarRender(t *testing.T) {
	old := cosboardSt
	st := &cosboardState{
		tenant: "TEN-X",
		data: &cosBoardResp{
			Total: 1, Counts: map[string]int{"total": 1, "in_progress": 1},
			Instances: []cosBoardInstance{{
				ID: "WF-1", WorkflowName: "订单履约", Status: "in_progress", StatusLabel: "进行中",
				ObjectID: "O1", Owner: "小张", CreatedAt: "2026-12-29T01:00:00Z",
			}},
		},
		filters: cosListFilterState{Search: "履约", DatePreset: cosDatePresetLast7, DateFrom: "2026-12-23", DateTo: "2026-12-29"},
		ownerIn: "小张",
	}
	st.loaded = 1
	st.fetchedSig = cosBoardFilterSig(st)
	st.expanded, st.adv, st.mention = map[string]bool{}, map[string]*cosboardAdv{}, map[string]*cosboardMention{}
	st.colOff, st.colBusy, st.colErr = map[string]int{}, map[string]bool{}, map[string]string{}
	st.bulkConfirm, st.bulkBusy = map[string]bool{}, map[string]bool{}
	cosboardSt = st
	t.Cleanup(func() { cosboardSt = old })
	cosListTextPrev = map[*string]string{}
	panel := cosB1Panel()
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1300).Height(1600).Children(func() {
			a.cosboardContent(c, panel, themeLightForTest())
		})
	}, 1320, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "board filters", texts, []string{
		"日期", "近 7 天", "搜索", "清空筛选", "清空负责人",
		"流程看板筛选走后端参数（关键词/日期/负责人/我的），不是本地过滤。",
		"我的", "已加载 1 / 共 1 条",
	})
	cosBatch2NoLeak(t, "board filters", texts, []string{
		"date_from", "date_to", "tab_counts", "mine=", "owner=", "{", "}",
	})
}
