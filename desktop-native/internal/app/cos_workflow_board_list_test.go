package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestCosBoardListDetailFlow 流程看板从三列卡改为通栏列表 + 详情页：
// 列表态画工具栏状态视图/筛选/计数/加载更多 + 通栏行；点行 → 详情（列表隐藏，
// 统一标题带「← 全部任务 + 标题 + meta」），返回清详情回列表。
func TestCosBoardListDetailFlow(t *testing.T) {
	oldBoard, oldIA := cosboardSt, cosIASt
	t.Cleanup(func() { cosboardSt, cosIASt = oldBoard, oldIA })
	oldPrev := cosListTextPrev
	t.Cleanup(func() { cosListTextPrev = oldPrev })
	cosListTextPrev = map[*string]string{}
	cosIASt = &cosIAState{tenant: "TEN-X", tasksTab: "board", rulesOpen: map[string]bool{}}

	instA := cosBoardInstance{
		ID: "WF-A", RuleID: "R4", WorkflowName: "签收催办流程", Status: "in_progress", StatusLabel: "进行中",
		CurrentStepName: "催签收单", Owner: "小张",
		CreatedAt: time.Now().Add(-48 * time.Hour).Format(time.RFC3339),
		Order:     &cosBoardOrderBrief{OrderNo: "SO-A", Customer: "客户甲", Goods: "热敏打印纸"},
	}
	instB := cosBoardInstance{
		ID: "WF-B", RuleID: "R10", WorkflowName: "部分发货未发齐闭环", Status: "closed", StatusLabel: "已关闭",
		CurrentStepName: "已关单", OwnerAccount: &cosBoardOwnerAcct{DisplayName: "小李"},
		CreatedAt: time.Now().Add(-72 * time.Hour).Format(time.RFC3339),
		ClosedAt:  time.Now().Add(-24 * time.Hour).Format(time.RFC3339),
		Order:     &cosBoardOrderBrief{OrderNo: "SO-B", Customer: "客户乙"},
	}
	st := &cosboardState{
		tenant: "TEN-X",
		data: &cosBoardResp{
			Total: 3, Offset: 0, Limit: 50,
			Counts:    map[string]int{"total": 3, "in_progress": 2, "closed": 1},
			Instances: []cosBoardInstance{instA, instB},
		},
		loaded:   2,
		adv:      map[string]*cosboardAdv{},
		mention:  map[string]*cosboardMention{},
		expanded: map[string]bool{},
	}
	st.fetchedSig = cosBoardFilterSig(st)
	cosboardSt = st

	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "board-list-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1300).Height(1200).Children(func() {
			a.cosIATasksContent(c, panel, themeLightForTest())
		})
	}, 1320, 1220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")

	for _, want := range []string{
		"全部任务", "流程看板",
		// 工具栏：真实状态视图（计数取 counts 真值）+ 筛选/我的/刷新
		"全部 3", "进行中 2", "已关闭 1", "已替代 0", "我的", "刷新",
		"日期", "近 7 天", "搜索",
		// 真实计数/加载更多
		"已加载 2 / 共 3 条", "加载更多（已加载 2 / 共 3）",
		// 通栏行真实字段：流程/规则、对象号、状态、负责人、账龄
		"签收催办流程", "SO-A", "小张", "进行中",
		"部分发货未发齐闭环", "SO-B", "小李", "已关闭",
		"当前步骤", "账龄",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("list view missing %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"加载本列更多", "流程看板（点卡展开步骤/断点", "本列 0 条"} {
		if strings.Contains(texts, bad) {
			t.Fatalf("old column board text should be gone %q\n%s", bad, texts)
		}
	}

	// 点行 → 详情页（列表隐藏；外层标题带改画「← 全部任务 + 标题 + meta」）。
	if err := tt.Click("SO-A"); err != nil {
		t.Fatalf("click board row: %v", err)
	}
	tt.Frame()
	detail := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 全部任务", "签收催办流程", "进行中 · 小张",
		"订单 SO-A", "客户 客户甲", "当前步骤：催签收单",
	} {
		if !strings.Contains(detail, want) {
			t.Fatalf("board detail missing %q\n%s", want, detail)
		}
	}
	for _, bad := range []string{"SO-B", "部分发货未发齐闭环", "加载更多", "全部 3"} {
		if strings.Contains(detail, bad) {
			t.Fatalf("detail should hide list/tabs %q\n%s", bad, detail)
		}
	}

	// 返回：清详情态回列表。
	if err := tt.Click("← 全部任务"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	back := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"SO-A", "SO-B", "加载更多（已加载 2 / 共 3）", "流程看板"} {
		if !strings.Contains(back, want) {
			t.Fatalf("back to list missing %q\n%s", want, back)
		}
	}
	if st.openID != "" {
		t.Fatalf("back should clear openID, got %q", st.openID)
	}

	// provider：title=流程名、meta=状态·负责人、back 清 openID；列表态返回 false。
	if _, ok := cosboardDetailProvider(); ok {
		t.Fatal("provider should be false in list state")
	}
	st.openID = "WF-B"
	d, ok := cosboardDetailProvider()
	if !ok || d.title != "部分发货未发齐闭环" || d.meta != "已关闭 · 小李" || d.back == nil {
		t.Fatalf("provider detail = %+v, ok=%v", d, ok)
	}
	d.back()
	if st.openID != "" {
		t.Fatalf("provider back should clear openID, got %q", st.openID)
	}
}

// TestCosBoardStatusViewsAndFetchPagination 状态视图计数取全量 counts 真值；
// 状态筛选/加载更多走后端真实 status/offset/total；租户切换清详情态。
func TestCosBoardStatusViewsAndFetchPagination(t *testing.T) {
	oldBoard, oldIA := cosboardSt, cosIASt
	t.Cleanup(func() { cosboardSt, cosIASt = oldBoard, oldIA })
	oldPrev := cosListTextPrev
	t.Cleanup(func() { cosListTextPrev = oldPrev })
	cosListTextPrev = map[*string]string{}

	var mu sync.Mutex
	var queries []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		queries = append(queries, q)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case q.Get("status") == "closed":
			fmt.Fprint(w, `{"instances":[{"id":"W-C","rule_id":"R10","status":"closed","order":{"order_no":"SO-C"}}],"total":1,"offset":0,"limit":50,"counts":{"total":1,"closed":1}}`)
		case q.Get("offset") == "1":
			fmt.Fprint(w, `{"instances":[{"id":"W-2","rule_id":"R10","status":"in_progress","order":{"order_no":"SO-2"}}],"total":3,"offset":1,"limit":50,"counts":{"total":3,"in_progress":2,"closed":1}}`)
		default:
			fmt.Fprint(w, `{"instances":[{"id":"W-1","rule_id":"R10","status":"in_progress","order":{"order_no":"SO-1"}}],"total":3,"offset":0,"limit":50,"counts":{"total":3,"in_progress":2,"closed":1}}`)
		}
	}))
	defer srv.Close()

	client := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-B", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: client, prefix: "board-fetch-"}
	cosboardSt = &cosboardState{
		tenant:  "TEN-B",
		filters: cosListFilterState{Search: "订单", DateFrom: "2026-12-01", DateTo: "2026-12-29"},
		ownerIn: "小张",
		mine:    true,
		rule:    "R10",
	}
	st := cosboardGetState()
	a := &App{}
	a.cosboardFetch(panel)
	cosboardWaitFor(t, func() bool { return !st.fetching && st.data != nil })

	if len(queries) != 1 {
		t.Fatalf("fetch 请求数 = %d，want 1", len(queries))
	}
	q := queries[0]
	for k, want := range map[string]string{
		"limit": "50", "offset": "0", "q": "订单", "date_from": "2026-12-01", "date_to": "2026-12-29",
		"owner": "小张", "mine": "true", "rule_id": "R10", "tab_counts": "true",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("查询参数 %s = %q，want %q（all=%v）", k, got, want, q)
		}
	}
	if q.Get("status") != "" {
		t.Errorf("全部视图不应带 status，got %q", q.Get("status"))
	}
	if st.loaded != 1 || st.nextOff != 1 || st.data.Total != 3 {
		t.Fatalf("首屏状态不对：loaded=%d nextOff=%d total=%d", st.loaded, st.nextOff, st.data.Total)
	}
	if st.fullCounts == nil || st.fullCounts["total"] != 3 || st.fullTotal != 3 {
		t.Fatalf("全量计数应保存 data.Counts 真值：%+v / %d", st.fullCounts, st.fullTotal)
	}
	for _, want := range []string{"全部 3", "进行中 2", "已关闭 1", "已替代 0"} {
		found := false
		for _, v := range cosboardStatusViews(st) {
			if v.Label == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("status view missing %q: %+v", want, cosboardStatusViews(st))
		}
	}

	// 加载更多：真实 offset=1 续拉并按 id 追加，total 保持服务端真值。
	a.cosboardMore(panel)
	cosboardWaitFor(t, func() bool { return !st.moreBusy && st.loaded == 2 })
	if len(queries) != 2 {
		t.Fatalf("load more 请求数 = %d，want 2", len(queries))
	}
	if got := queries[1].Get("offset"); got != "1" {
		t.Fatalf("load more offset = %q，want 1", got)
	}
	if len(st.data.Instances) != 2 || st.data.Instances[1].ID != "W-2" || st.data.Total != 3 {
		t.Fatalf("load more 追加结果不对：%+v", st.data.Instances)
	}

	// 切到「已关闭」：走服务端 status 参数；状态过滤响应不覆盖全量 counts 标签。
	st.status = "closed"
	a.cosboardFetch(panel)
	cosboardWaitFor(t, func() bool { return !st.fetching && st.data != nil && st.fetchedSig == cosBoardFilterSig(st) })
	if len(queries) != 3 {
		t.Fatalf("status fetch 请求数 = %d，want 3", len(queries))
	}
	if got := queries[2].Get("status"); got != "closed" {
		t.Fatalf("status fetch status = %q，want closed", got)
	}
	if got := queries[2].Get("offset"); got != "0" {
		t.Fatalf("status fetch offset = %q，want 0", got)
	}
	if st.data.Total != 1 || len(st.data.Instances) != 1 || st.data.Instances[0].ID != "W-C" {
		t.Fatalf("状态视图数据不对：%+v", st.data)
	}
	if st.fullCounts["total"] != 3 || st.fullTotal != 3 {
		t.Fatalf("状态过滤响应不应覆盖全量计数：%+v / %d", st.fullCounts, st.fullTotal)
	}
	if got := cosboardStatusViews(st)[1].Label; got != "进行中 2" {
		t.Fatalf("状态过滤后标签应仍为全量真值，got %q", got)
	}

	// 租户切换：内容渲染首帧即清详情态/状态视图/全量计数。
	cosboardSt = &cosboardState{
		tenant: "TEN-OLD", fetching: true, openID: "W-OLD", status: "closed",
		fullCounts: map[string]int{"total": 9}, fullTotal: 9,
		data: &cosBoardResp{Total: 1, Instances: []cosBoardInstance{{ID: "W-OLD", Status: "closed"}}},
	}
	other := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-NEW"}, prefix: "board-tenant-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			(&App{}).cosboardContent(c, other, themeLightForTest())
		})
	}, 1220, 820)
	tt.Frame()
	got := cosboardGetState()
	if got.openID != "" || got.status != "" || got.fullCounts != nil {
		t.Fatalf("换租户应清详情/状态/全量计数：openID=%q status=%q full=%+v", got.openID, got.status, got.fullCounts)
	}

	// provider 在租户不一致时同样拒绝旧租户详情。
	cosboardSt = &cosboardState{
		tenant: "TEN-OLD", openID: "W-1",
		data: &cosBoardResp{Instances: []cosBoardInstance{{ID: "W-1", WorkflowName: "旧租户流程", Status: "in_progress"}}},
	}
	cosIASt = &cosIAState{tenant: "TEN-NEW", tasksTab: "board", rulesOpen: map[string]bool{}}
	if _, ok := cosboardDetailProvider(); ok {
		t.Fatal("provider should reject detail from another tenant")
	}
	if cosboardSt.openID != "" {
		t.Fatalf("tenant switch should clear openID, got %q", cosboardSt.openID)
	}
}

func cosboardWaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待条件超时")
}
