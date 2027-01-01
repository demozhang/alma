package app

// 统一工作台 · 订单新 View 模板（table）测试：
//   - 新骨架：标题带 / 一句话 / 建议≤3 / 工具栏 / 高密度表 / 右侧当前对象详情；
//     不出现旧订单中心页头（查单、办单主视图…）与旧大标题重复。
//   - 真实 state 种子 + 本地假 Transport（不发真实网络）：状态 chips 走真实
//     fulfillment_status 参数、搜索走真实 q 参数、清除/空态/错误不造假。
//   - 点行/「看这单」选中右侧详情（复用订单中心详情体）。
//   - viewer 无写按钮；无人车旧内容仍可达，cos_sections.go dispatch 仍走旧分支。

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const cosWBOTestTenant = "TEN-WBO"

const cosWBOLifecycleA = `{
  "external_id":"2187949303009118-01",
  "parent_order_no":"2187949303009118",
  "customer":"石器时代",
  "goods":"热敏打印纸80X80无芯",
  "path":"自仓 / 组货到自仓",
  "current_node":"已签收",
  "current_status":"SIGNED",
  "business_date":"2026-10-19",
  "age_days":2,
  "breakpoint":{"rule":"R5","node_label":"已签收","severity":"warn",
    "reason":"缺客户名：源端订单客户名为空","owner":"盛包数据运维",
    "next_action":"核对客户归属并通知数据运维在源端补名",
    "current_step":"wait_customer_fix","current_step_name":"等待客户名补齐回读",
    "workflow_status":"in_progress"},
  "alerts":[{"rule":"R5","verdict":"warn","owner":"盛包数据运维","note":"缺客户名：源端订单客户名为空"}],
  "nodes":[
    {"node":"place","label":"下单","state":"done","entered_at":"2026-10-19 09:00:00"},
    {"node":"close","label":"回读闭单","state":"current","rule":"R5","entered_at":"2026-10-20 08:00:00"}
  ]
}`

const cosWBOLifecycleB = `{
  "external_id":"2207431441499136-03",
  "parent_order_no":"2207431441499136",
  "customer":"小焦烧烤",
  "goods":"【小焦烧烤】餐盒专属链接【WLZT】",
  "path":"自仓 / 组货到自仓",
  "current_node":"已拣货",
  "current_status":"PICKED",
  "business_date":"2026-12-29",
  "age_days":1,
  "nodes":[
    {"node":"place","label":"下单","state":"done","entered_at":"2026-12-29 09:00:00"},
    {"node":"picked","label":"已拣货","state":"current","entered_at":"2026-12-29 10:00:00"}
  ],
  "alerts":[]
}`

const cosWBOBoardJSON = `{
  "tenant_id":"TEN-WBO","business_day":"2026-12-30","generated_at":"2026-12-30T02:04:00Z",
  "today":{"order_count":2,"previous_day":"2026-12-29","previous_day_count":1,"stages":[]},
  "stock":{"total":2,"stages":[],"acceptance":{}},
  "tasks":[],"durations":{"window_days":7},"workflow":{"total_open":0,"manual_pending":0},"caveats":[]
}`

func cosWBOOrdersFixture() []cosOrderRow {
	return []cosOrderRow{
		{
			ExternalID: "2187949303009118-01", Customer: "石器时代",
			Goods: "热敏打印纸80X80无芯", FulfillmentStatus: "SIGNED",
			BusinessDate: "2026-10-19", AgeDays: 2,
			RuleHits:  []cosOrderHit{{Rule: "R5", Title: "缺客户名", Severity: "warn"}},
			RuleCount: 1,
		},
		{
			ExternalID: "2207431441499136-03", Customer: "小焦烧烤",
			Goods: "【小焦烧烤】餐盒专属链接【WLZT】", FulfillmentStatus: "PICKED",
			BusinessDate: "2026-12-29", AgeDays: 1,
		},
	}
}

// cosWBOFakeTransport 本地假 Transport：覆盖订单进度/生命周期/对象/流程/阶段看板，
// 不 bind 端口、不发真实网络。
type cosWBOFakeTransport struct {
	mu            sync.Mutex
	allOrders     []cosOrderRow
	qCalls        []string
	statusCalls   []string
	customerCalls []string
	goodsCalls    []string
	ruleCalls     []string
	progressCalls int
	failProgress  bool
}

func (rt *cosWBOFakeTransport) snapshot() (qs, statuses []string, calls int) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return append([]string(nil), rt.qCalls...), append([]string(nil), rt.statusCalls...), rt.progressCalls
}

func (rt *cosWBOFakeTransport) filterSnapshot() (customers, goods, rules []string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return append([]string(nil), rt.customerCalls...), append([]string(nil), rt.goodsCalls...), append([]string(nil), rt.ruleCalls...)
}

func cosWBOResponse(req *http.Request, code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func cosWBOStatusCSVContains(csv, status string) bool {
	for _, part := range strings.Split(csv, ",") {
		if strings.TrimSpace(part) == status {
			return true
		}
	}
	return false
}

func (rt *cosWBOFakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	q := req.URL.Query()
	switch {
	case strings.HasSuffix(path, "/alerts/order-progress"):
		rt.mu.Lock()
		rt.progressCalls++
		rt.qCalls = append(rt.qCalls, q.Get("q"))
		rt.statusCalls = append(rt.statusCalls, q.Get("fulfillment_status"))
		rt.customerCalls = append(rt.customerCalls, q.Get("customer"))
		rt.goodsCalls = append(rt.goodsCalls, q.Get("goods"))
		rt.ruleCalls = append(rt.ruleCalls, q.Get("rule"))
		fail := rt.failProgress
		orders := append([]cosOrderRow(nil), rt.allOrders...)
		rt.mu.Unlock()
		if fail {
			return cosWBOResponse(req, http.StatusInternalServerError, `{"code":"UPSTREAM","detail":"boom"}`), nil
		}
		needle := strings.ToLower(strings.TrimSpace(q.Get("q")))
		wantStatus := strings.TrimSpace(q.Get("fulfillment_status"))
		wantCustomer := strings.ToLower(strings.TrimSpace(q.Get("customer")))
		wantGoods := strings.ToLower(strings.TrimSpace(q.Get("goods")))
		wantRule := strings.ToUpper(strings.TrimSpace(q.Get("rule")))
		filtered := make([]cosOrderRow, 0, len(orders))
		for _, o := range orders {
			if needle != "" && !strings.Contains(strings.ToLower(o.ExternalID+" "+o.Customer+" "+o.Goods), needle) {
				continue
			}
			if wantStatus != "" && !cosWBOStatusCSVContains(wantStatus, o.FulfillmentStatus) {
				continue
			}
			if wantCustomer != "" && !strings.Contains(strings.ToLower(o.Customer), wantCustomer) {
				continue
			}
			if wantGoods != "" && !strings.Contains(strings.ToLower(o.Goods), wantGoods) {
				continue
			}
			if wantRule != "" {
				hit := false
				for _, h := range o.RuleHits {
					if strings.EqualFold(h.Rule, wantRule) {
						hit = true
						break
					}
				}
				if !hit {
					continue
				}
			}
			filtered = append(filtered, o)
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 20
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		if offset < 0 {
			offset = 0
		}
		if offset > len(filtered) {
			offset = len(filtered)
		}
		end := offset + limit
		if end > len(filtered) {
			end = len(filtered)
		}
		body, _ := json.Marshal(map[string]any{
			"total_orders": len(orders), "filtered_total": len(filtered),
			"limit": limit, "offset": offset, "business_day": "2026-12-30",
			"orders": filtered[offset:end],
		})
		return cosWBOResponse(req, http.StatusOK, string(body)), nil
	case strings.Contains(path, "/orders/order/") && strings.HasSuffix(path, "/lifecycle"):
		id := strings.TrimPrefix(path, "/v1/tenants/"+cosWBOTestTenant+"/app-plugins/shengbao-waylink/orders/order/")
		id = strings.TrimSuffix(id, "/lifecycle")
		switch id {
		case "2187949303009118-01":
			return cosWBOResponse(req, http.StatusOK, cosWBOLifecycleA), nil
		case "2207431441499136-03":
			return cosWBOResponse(req, http.StatusOK, cosWBOLifecycleB), nil
		}
		return cosWBOResponse(req, http.StatusNotFound, `{"code":"NOT_FOUND"}`), nil
	case strings.HasSuffix(path, "/objects/order"):
		return cosWBOResponse(req, http.StatusOK, `{"objects":[],"total":0}`), nil
	case strings.HasSuffix(path, "/workflows"):
		return cosWBOResponse(req, http.StatusOK,
			`{"instances":[],"total":0,"offset":0,"limit":50}`), nil
	case strings.HasSuffix(path, "/order-lifecycle"):
		return cosWBOResponse(req, http.StatusOK, cosWBOBoardJSON), nil
	}
	return cosWBOResponse(req, http.StatusNotFound, `{"code":"NOT_FOUND"}`), nil
}

func cosWBOMustLifecycle(t *testing.T, raw string) *cosOrderLifecycle {
	t.Helper()
	var lc cosOrderLifecycle
	if err := json.Unmarshal([]byte(raw), &lc); err != nil {
		t.Fatalf("decode lifecycle: %v", err)
	}
	return &lc
}

type cosWBOTestEnv struct {
	app  *App
	s    *cosPanel
	rt   *cosWBOFakeTransport
	rows []cosOrderRow
}

func cosWBOSetup(t *testing.T, role string, rows []cosOrderRow) *cosWBOTestEnv {
	t.Helper()
	oldOC := cosOCSt
	oldOrca := cosWBOrcaSt
	oldList := cosOrdersListSt
	oldOrders := cosordersSt
	oldUI := cosapprUISt
	oldPrev := cosListTextPrev
	oldDeb := cosOrderSearchDebounce
	oldQuick := cosQuickOrderSt
	oldUnload := cosUnloadSt
	oldRuleStates := cosAlertsRuleOrders
	cosOCSt = nil
	cosWBOrcaSt = cosWBOrcaState{tenant: cosWBOTestTenant}
	cosOrdersListSt = nil
	cosAlertsRuleOrders = map[string]*cosOrderListState{}
	cosListTextPrev = map[*string]string{}
	cosOrderSearchDebounce = 20 * time.Millisecond
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	cosQuickOrderSt = nil
	cosUnloadSt = nil
	cosordersSt = &cosordersState{board: &cosOrdersBoard{
		TenantID: cosWBOTestTenant, BusinessDay: "2026-12-30", GeneratedAt: "2026-12-30T02:04:00Z",
		Caveats: []string{"今日新单按 business_date 统计"},
	}}
	t.Cleanup(func() {
		cosOCSt = oldOC
		cosWBOrcaSt = oldOrca
		cosOrdersListSt = oldList
		cosordersSt = oldOrders
		cosapprUISt = oldUI
		cosListTextPrev = oldPrev
		cosOrderSearchDebounce = oldDeb
		cosQuickOrderSt = oldQuick
		cosUnloadSt = oldUnload
		cosAlertsRuleOrders = oldRuleStates
	})
	rt := &cosWBOFakeTransport{allOrders: append([]cosOrderRow(nil), rows...)}
	cl := &cosClient{
		base: "http://cos-wbo.test", hc: &http.Client{Transport: rt},
		tenant: cosWBOTestTenant, tenantName: "盛包测试", role: role,
	}
	panel := &cosPanel{client: cl, prefix: "wbo-test-", section: cosSecOrders}
	lst := &cosOrderListState{
		limit: 20, rows: append([]cosOrderRow(nil), rows...),
		total: len(rows), filteredTotal: len(rows),
	}
	st := &cosOrderCenterState{
		tenant: cosWBOTestTenant, tab: cosOCTabCenter,
		list: lst, listStarted: true,
		taskOpen: map[string]bool{},
	}
	if len(rows) > 0 {
		st.selectedID = rows[0].ExternalID
		if rows[0].ExternalID == "2187949303009118-01" {
			st.lc = cosWBOMustLifecycle(t, cosWBOLifecycleA)
		} else {
			st.lc = cosWBOMustLifecycle(t, cosWBOLifecycleB)
		}
	}
	cosOCSt = st
	return &cosWBOTestEnv{app: &App{}, s: panel, rt: rt, rows: rows}
}

func cosWBORender(t *testing.T, env *cosWBOTestEnv) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(1100).Children(func() {
			env.app.cosWorkbenchOrdersView(c, env.s, themeLightForTest())
		})
	}, 1520, 1120)
	tt.Frame()
	return tt
}

func cosWBOCountExact(texts []string, want string) int {
	n := 0
	for _, t := range texts {
		if t == want {
			n++
		}
	}
	return n
}

func TestCosWorkbenchOrdersViewTemplate(t *testing.T) {
	env := cosWBOSetup(t, "owner", cosWBOOrdersFixture())
	tt := cosWBORender(t, env)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"订单", "订单中心", "阶段总览",
		"数据截至 " + cosalertsTime("2026-12-30T02:04:00Z"),
		"搜索", "状态：全部状态", "筛选", "已签收",
		"单号", "客户", "状态", "命中规则 / 异常", "业务日 · 账龄",
		"2187949303009118-01", "石器时代", "已签收", "R5 缺客户名", "2026-10-19 · 账龄 2 天",
		"2207431441499136-03", "小焦烧烤", "已拣货",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("订单列表缺 %q\n%s", want, texts)
		}
	}
	// Orca 式收敛（2027-01-02）：8 个状态选项收进「状态：…」下拉，不再横排一行被搜索框挤出可视区；
	// 下拉里全部状态都要能选到（不丢任何筛选能力）。
	if err := tt.Click("状态：全部状态"); err != nil {
		t.Fatalf("点状态下拉失败: %v", err)
	}
	tt.Frame()
	menu := strings.Join(tt.Texts(), "\n")
	for _, o := range cosFSStatusOptions {
		if !strings.Contains(menu, o[1]) {
			t.Errorf("状态下拉缺选项 %q\n%s", o[1], menu)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// 次要筛选（业务日起止/客户/商品/规则/只看命中）默认收进「筛选」按钮，不铺一整行输入框；
	// 点开后才出现，且展开行支持换行（窄右栏不溢出）。
	for _, bad := range []string{"业务日起", "客户筛选", "商品筛选", "规则筛选", "只看有规则命中"} {
		if _, ok := tt.Find(bad); ok {
			t.Errorf("订单默认态不应铺开次要筛选 %q\n%s", bad, texts)
		}
	}
	if err := tt.Click("筛选"); err != nil {
		t.Fatalf("点筛选开关失败: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"业务日起", "业务日止", "客户筛选", "商品筛选", "规则筛选", "只看有规则命中"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("展开筛选后缺 %q\n%s", want, opened)
		}
	}
	// 关回去，后续行点击不被筛选行影响布局。
	_ = tt.Click("筛选")
	tt.Frame()
	// Orca RailPage 对齐：列表页不再放「一句话/建议」横幅与右侧详情栏。
	for _, bad := range []string{"建议先看", "本页 2 单", "订单详情", "已选"} {
		if strings.Contains(texts, bad) {
			t.Errorf("订单列表不应再出现自造横幅/右详情 %q\n%s", bad, texts)
		}
	}
	for _, bad := range []string{"查单、办单主视图", "原来散在订单监控", "阶段分布 + 今日任务"} {
		if strings.Contains(texts, bad) {
			t.Errorf("订单新模板不应出现旧页头内容 %q\n%s", bad, texts)
		}
	}
	if n := cosWBOCountExact(tt.Texts(), "订单"); n != 1 {
		t.Errorf("标题带「订单」应只出现一次，got %d\n%s", n, texts)
	}

	// 点行 → 详情页（同区域替换列表，标题带出现返回）。
	if err := tt.Click("2207431441499136-03"); err != nil {
		t.Fatalf("click second order row: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "第二单详情加载完成", func() bool {
		st := cosOCSt
		return st != nil && st.selectedID == "2207431441499136-03" &&
			!st.lcLoading && !st.tasksLoading && !st.objLoading &&
			st.lc != nil && st.lc.CurrentNode == "已拣货"
	})
	tt.Frame()
	texts2 := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 订单", "2207431441499136-03", "当前节点 已拣货",
		"【小焦烧烤】餐盒专属链接【WLZT】", "生命周期", "查看过程与规则明细（节点 2 个）",
	} {
		if !strings.Contains(texts2, want) {
			t.Errorf("订单详情页缺 %q\n%s", want, texts2)
		}
	}
	if strings.Contains(texts2, "业务日 · 账龄") {
		t.Errorf("详情页不应仍显示列表表头\n%s", texts2)
	}
	// 返回列表，再点第一单。
	if err := tt.Click("← 订单"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "单号") {
		t.Fatalf("返回后应回到订单列表")
	}
	if err := tt.Click("2187949303009118-01"); err != nil {
		t.Fatalf("click first order row: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "第一单详情加载完成", func() bool {
		st := cosOCSt
		return st != nil && st.selectedID == "2187949303009118-01" &&
			!st.lcLoading && st.lc != nil && st.lc.CurrentNode == "已签收"
	})
	tt.Frame()
	texts3 := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts3, "当前节点 已签收") || !strings.Contains(texts3, "← 订单") {
		t.Errorf("第一单详情应显示已签收\n%s", texts3)
	}
}

func TestCosWorkbenchOrdersViewSearchFilterAndEmpty(t *testing.T) {
	env := cosWBOSetup(t, "owner", cosWBOOrdersFixture())
	tt := cosWBORender(t, env)
	// 状态筛选：打开「状态：全部状态」下拉 → 选「已签收」（列表行里也有同名状态 pill，
	// 下拉画在最上层，取最后一个匹配项）。
	if err := tt.Click("状态：全部状态"); err != nil {
		t.Fatalf("点状态下拉失败: %v", err)
	}
	tt.Frame()
	rects := tt.FindAll("已签收")
	if len(rects) < 2 {
		t.Fatalf("状态下拉里找不到「已签收」选项（匹配 %d 个）", len(rects))
	}
	r := rects[len(rects)-1]
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	cosWaitFor(t, "状态筛选生效（只留已签收）", func() bool {
		st := cosOCSt
		return st != nil && st.list != nil && st.list.status == "SIGNED" &&
			!st.list.busy && len(st.list.rows) == 1 &&
			st.list.rows[0].ExternalID == "2187949303009118-01"
	})
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"2187949303009118-01", "石器时代", "已签收"} {
		if !strings.Contains(texts, want) {
			t.Errorf("状态筛选后缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "2207431441499136-03") {
		t.Errorf("状态筛选后不该显示未命中的订单\n%s", texts)
	}
	_, statuses, _ := env.rt.snapshot()
	found := false
	for _, v := range statuses {
		if v == "SIGNED" {
			found = true
		}
	}
	if !found {
		t.Errorf("状态筛选应走真实 fulfillment_status 参数，实际：%v", statuses)
	}

	// 清除：回到全部 2 单。
	if err := tt.Click("清除"); err != nil {
		t.Fatalf("click 清除: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "清除筛选恢复全部", func() bool {
		st := cosOCSt
		return st != nil && st.list != nil && st.list.status == "" &&
			!st.list.busy && len(st.list.rows) == 2
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"2187949303009118-01", "2207431441499136-03"} {
		if !strings.Contains(texts, want) {
			t.Errorf("清除后缺 %q\n%s", want, texts)
		}
	}

	// 搜索：真实 q 参数，「小焦」只留第二单；列表页不自动弹详情。
	st := cosOCSt
	st.list.q = "小焦"
	cosListSyncPrev(&st.list.q)
	tt.Frame()
	if rs := tt.FindAll("搜索"); len(rs) > 0 {
		sort.Slice(rs, func(i, j int) bool { return rs[i].Y < rs[j].Y })
		rr := rs[0]
		tt.ClickAt(rr.X+rr.W/2, rr.Y+rr.H/2)
	} else {
		t.Fatalf("找不到搜索按钮")
	}
	tt.Frame()
	cosWaitFor(t, "搜索返回小焦烧烤", func() bool {
		s2 := cosOCSt
		return s2 != nil && s2.list != nil && !s2.list.busy &&
			strings.TrimSpace(s2.list.q) == "小焦" && len(s2.list.rows) == 1 &&
			s2.list.rows[0].ExternalID == "2207431441499136-03"
	})
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"2207431441499136-03", "小焦烧烤", "单号"} {
		if !strings.Contains(texts, want) {
			t.Errorf("搜索后缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "2187949303009118-01") || strings.Contains(texts, "← 订单") {
		t.Errorf("搜索后不该显示未命中订单/自动进详情\n%s", texts)
	}
	qs, _, _ := env.rt.snapshot()
	qFound := false
	for _, v := range qs {
		if strings.TrimSpace(v) == "小焦" {
			qFound = true
		}
	}
	if !qFound {
		t.Errorf("搜索应走真实 q 参数，实际：%v", qs)
	}

	// 空态：搜索不存在 → 不造假行、不显示旧数据。
	st = cosOCSt
	st.list.q = "不存在"
	cosListSyncPrev(&st.list.q)
	tt.Frame()
	if rs := tt.FindAll("搜索"); len(rs) > 0 {
		sort.Slice(rs, func(i, j int) bool { return rs[i].Y < rs[j].Y })
		rr := rs[0]
		tt.ClickAt(rr.X+rr.W/2, rr.Y+rr.H/2)
	} else {
		t.Fatalf("找不到搜索按钮（空结果）")
	}
	tt.Frame()
	cosWaitFor(t, "搜索空结果", func() bool {
		s2 := cosOCSt
		return s2 != nil && s2.list != nil && !s2.list.busy && len(s2.list.rows) == 0
	})
	tt.Frame()
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"没有找到订单", "换个单号 / 客户 / 商品 / 状态试试"} {
		if !strings.Contains(texts, want) {
			t.Errorf("搜索空态缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"2187949303009118-01", "2207431441499136-03", "当前节点 已签收"} {
		if strings.Contains(texts, bad) {
			t.Errorf("搜索空态不该显示旧数据 %q\n%s", bad, texts)
		}
	}
}

func TestCosWorkbenchOrdersViewErrorNoFake(t *testing.T) {
	env := cosWBOSetup(t, "owner", nil)
	st := cosOCSt
	st.selectedID = ""
	st.list.rows = nil
	st.list.total, st.list.filteredTotal = 0, 0
	st.list.busy, st.list.loading = false, false
	st.list.err = "订单进度拉取失败（HTTP 500）"
	tt := cosWBORender(t, env)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"订单读取失败：订单进度拉取失败（HTTP 500）", "重试"} {
		if !strings.Contains(texts, want) {
			t.Errorf("订单错误态缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"没有找到订单", "共 2 个订单", "R5 缺客户名"} {
		if strings.Contains(texts, bad) {
			t.Errorf("订单错误态不应出现 %q\n%s", bad, texts)
		}
	}
}

func TestCosWorkbenchOrdersViewStageTabStillReachable(t *testing.T) {
	env := cosWBOSetup(t, "owner", cosWBOOrdersFixture())
	tt := cosWBORender(t, env)
	if err := tt.Click("阶段总览"); err != nil {
		t.Fatalf("click 阶段总览: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if cosOCSt == nil || cosOCSt.tab != cosOCTabStage {
		t.Fatalf("阶段总览 tab 未生效，tab=%q", func() string {
			if cosOCSt == nil {
				return ""
			}
			return cosOCSt.tab
		}())
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"订单", "订单中心", "阶段总览",
		"订单到哪一步了：阶段分布 + 今日任务（备货/发货/验收/关单）",
		"存量 0 单 · 阶段分布", "数据边界说明",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("阶段总览 tab 缺 %q\n%s", want, texts)
		}
	}
	// 切回订单中心：列表仍在。
	if err := tt.Click("订单中心"); err != nil {
		t.Fatalf("click 订单中心: %v", err)
	}
	tt.Frame()
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"单号", "2187949303009118-01", "2207431441499136-03"} {
		if !strings.Contains(texts, want) {
			t.Errorf("切回订单中心缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "订单详情") {
		t.Errorf("订单列表不应再带右侧详情栏\n%s", texts)
	}
}

func TestCosWorkbenchOrdersViewViewerReadOnly(t *testing.T) {
	env := cosWBOSetup(t, "viewer", cosWBOOrdersFixture())
	st := cosOCSt
	st.obj = map[string]any{
		"customer_name": "石器时代", "goods_name": "热敏打印纸80X80无芯",
		"quantity": float64(1), "planned_ship_date": "2026-10-20",
		"warehouse_mode": "self",
	}
	tt := cosWBORender(t, env)
	texts := strings.Join(tt.Texts(), "\n")
	for _, bad := range []string{"＋ 下单", "＋下单", "卸货确认"} {
		if strings.Contains(texts, bad) {
			t.Errorf("只读角色列表不该出现写入口 %q\n%s", bad, texts)
		}
	}
	if !strings.Contains(texts, "2187949303009118-01") {
		t.Fatalf("只读角色仍应能看订单列表\n%s", texts)
	}
	// 点行进入详情：仍只读，详情真实展示。
	if err := tt.Click("2187949303009118-01"); err != nil {
		t.Fatalf("click row: %v", err)
	}
	tt.Frame()
	tt.Frame()
	texts2 := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts2, "复制") || !strings.Contains(texts2, "生命周期") || !strings.Contains(texts2, "这单的任务") {
		t.Errorf("只读角色仍应能看订单详情\n%s", texts2)
	}
	for _, bad := range []string{"＋ 下单", "＋下单", "卸货确认", "照这单再下一单", "确认发送"} {
		if strings.Contains(texts2, bad) {
			t.Errorf("只读角色详情不该出现写入口 %q\n%s", bad, texts2)
		}
	}
}

func TestCosWorkbenchOrdersViewRefreshWiring(t *testing.T) {
	env := cosWBOSetup(t, "owner", cosWBOOrdersFixture())
	tt := cosWBORender(t, env)
	// 顶栏刷新（cosRefreshSectionData）：沿用旧分支触发订单中心真实重载。
	_, _, calls0 := env.rt.snapshot()
	env.app.cosRefreshSectionData(env.s)
	cosWaitFor(t, "顶栏刷新触发订单列表重载", func() bool {
		_, _, calls := env.rt.snapshot()
		return calls > calls0
	})
	tt.Frame()
	cosWaitFor(t, "刷新后列表仍完整", func() bool {
		st := cosOCSt
		return st != nil && st.list != nil && !st.list.busy && len(st.list.rows) == 2
	})
	tt.Frame()
	// 新模板标题带「刷新」按钮同样走 cosOrderCenterRefresh（真实列表+详情 loader）。
	_, _, calls1 := env.rt.snapshot()
	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("click 刷新: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "订单模板刷新按钮触发重载", func() bool {
		_, _, calls := env.rt.snapshot()
		return calls > calls1
	})
}

func TestCosWorkbenchOrdersViewUnmannedKeepsOldAndDispatch(t *testing.T) {
	// 1) 旧内容函数仍可渲染（无人车分支走的就是它）：旧页头文案仍在。
	env := cosWBOSetup(t, "owner", cosWBOOrdersFixture())
	env.s.client.tenantName = "无人车测试租户"
	if !cosTenantIsUnmanned(env.s) {
		t.Fatalf("tenantName 含无人车应判为无人车租户")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1300).Height(1400).Children(func() {
			env.app.cosordersContent(c, env.s, themeLightForTest())
		})
	}, 1320, 1440)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "查单、办单主视图：订单信息 + 这单的任务 + 生命周期") {
		t.Errorf("无人车旧订单页内容被破坏\n%s", texts)
	}
	// 2) cos_sections.go dispatch：订单 case 仍按 cosTenantIsUnmanned 走旧内容，否则走新模板。
	srcBytes, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatalf("read cos_sections.go: %v", err)
	}
	src := string(srcBytes)
	start := strings.Index(src, "case cosSecOrders:")
	if start < 0 {
		t.Fatalf("cos_sections.go 找不到 case cosSecOrders")
	}
	end := strings.Index(src[start:], "case cosSecAlerts:")
	if end < 0 {
		t.Fatalf("cos_sections.go 找不到订单分支后的 case cosSecAlerts")
	}
	branch := src[start : start+end]
	for _, want := range []string{
		"if cosTenantIsUnmanned(s)",
		"a.cosUVDWorkbenchContent(c, s, p)",
		"a.cosUnifiedWorkbenchContent(c, s, p)",
	} {
		if !strings.Contains(branch, want) {
			t.Errorf("订单 dispatch 分支缺 %q\n%s", want, branch)
		}
	}
	right := cosWBTestReadFile(t, "cos_workbench_right_tabs.go")
	if !strings.Contains(right, "a.cosWorkbenchOrdersView(c, s, p)") {
		t.Errorf("右栏模块 dispatch 缺订单新模板 a.cosWorkbenchOrdersView")
	}
}
