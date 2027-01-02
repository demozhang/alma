package app

// 订单中心（2026-12-30 原型 v1）守卫：
//   - 订单中心渲染（页头/tabs/搜索/列表/右侧详情/这单的任务/生命周期/折叠证据）；
//   - 搜索过滤（真实 q 参数 + 防抖/直搜 + 清空 + 空态）；
//   - 选中订单详情（workflows 任务卡展开、lifecycle 节点/时间、无任务时规则命中/空态）；
//   - 阶段总览 tab 仍可达旧内容（阶段分布/今日任务/数据边界）；
//   - 只读角色（viewer）无写按钮（＋下单/卸货确认/照这单再下一单/确认发送）；
//   - 错误态（列表失败/生命周期失败重试/任务失败）。
// 全部走 httptest 真实 HTTP 路径（不 mock 客户端方法）；仅用既有只读接口形状。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const cosOCTestTenant = "TEN-OC"

type cosOCMock struct {
	mu            sync.Mutex
	qCalls        []string
	statusCalls   []string
	failProgress  bool
	failLifecycle bool
	failTasks     bool
	emptyOrders   bool
	progressCalls int
}

func (m *cosOCMock) set(fn func(*cosOCMock)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn(m)
}

func (m *cosOCMock) snapshot() (qs, statuses []string, progressCalls int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.qCalls...), append([]string(nil), m.statusCalls...), m.progressCalls
}

func cosOCOrdersFixture() []cosOrderRow {
	return []cosOrderRow{
		{
			ExternalID: "2187949303009118-01", Customer: "石器时代",
			Goods: "热敏打印纸80X80无芯-70G/卷-50米/卷-50卷/箱【TJF】", FulfillmentStatus: "SIGNED",
			BusinessDate: "2026-10-19", AgeDays: 2, WarehouseMode: "",
			RuleHits:  []cosOrderHit{{Rule: "R5", Title: "缺客户名", Severity: "warn"}},
			RuleCount: 1,
		},
		{
			ExternalID: "2207431441499136-03", Customer: "小焦烧烤",
			Goods: "【小焦烧烤】餐盒专属链接【WLZT】", FulfillmentStatus: "PICKED",
			BusinessDate: "2026-12-29", AgeDays: 1,
			RuleHits: nil, RuleCount: 0,
		},
	}
}

const cosOCLifecycleA = `{
  "external_id":"2187949303009118-01",
  "parent_order_no":"2187949303009118",
  "customer":"石器时代",
  "goods":"热敏打印纸80X80无芯-70G/卷-50米/卷-50卷/箱【TJF】",
  "path":"自仓 / 组货到自仓",
  "current_node":"已签收",
  "current_status":"SIGNED",
  "recommended_action":"盛包数据运维：在源端 WayLink 补齐客户名后回读销项",
  "business_date":"2026-10-19",
  "age_days":2,
  "sync_abnormal":false,
  "breakpoint":{
    "rule":"R5","node_label":"已签收","severity":"warn",
    "reason":"缺客户名：源端订单客户名为空，需盛包数据运维在源端 WayLink 补名",
    "owner":"盛包数据运维",
    "next_action":"核对客户归属并通知数据运维在源端补名；回读后自动销项",
    "current_step":"wait_customer_fix",
    "current_step_name":"等待客户名补齐回读",
    "workflow_status":"in_progress"
  },
  "alerts":[{"rule":"R5","verdict":"warn","owner":"盛包数据运维","note":"缺客户名：源端订单客户名为空"}],
  "nodes":[
    {"node":"place","label":"下单","state":"done","entered_at":"2026-10-19 09:00:00"},
    {"node":"pick","label":"拣配","state":"done","entered_at":"2026-10-19 10:00:00"},
    {"node":"ship","label":"发货","state":"done","entered_at":"2026-10-19 12:00:00"},
    {"node":"accept","label":"签收","state":"done","entered_at":"2026-10-20 08:00:00"},
    {"node":"close","label":"回读闭单","state":"current","rule":"R5","entered_at":"2026-10-20 08:00:00"}
  ]
}`

const cosOCLifecycleB = `{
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

const cosOCWorkflowOpen = `{
  "id":"wf-r5-open","rule_id":"R5","workflow_id":"r5_customer_fix","workflow_name":"缺客户名跟进",
  "object_type":"order","object_id":"2187949303009118-01","owner":"盛包数据运维",
  "status":"in_progress","status_label":"进行中",
  "current_step":"ops_fix_customer","current_step_name":"运营核对客户归属",
  "can_advance":true,"advance_label":"已核对并通知 IT",
  "created_at":"2026-10-20T00:00:00Z","updated_at":"2026-10-20T01:00:00Z",
  "order":{"order_no":"2187949303009118-01","customer":"石器时代","goods":"热敏打印纸80X80无芯-70G/卷-50米/卷-50卷/箱【TJF】","business_date":"2026-10-19","fulfillment_status":"SIGNED"},
  "break_info":{"rule":"R5","reason":"缺客户名：源端订单客户名为空，需盛包数据运维在源端 WayLink 补名"},
  "steps":[{"key":"ops_fix_customer","name":"运营核对客户归属","owner":"运营履约","kind":"manual","action_label":"已核对并通知 IT","hint":"核对客户归属并通知数据运维"}],
  "history":[{"at":"2026-10-20T01:00:00Z","note":"已通知数据运维补名","actor":"系统","action":"notify"}]
}`

const cosOCWorkflowClosed = `{
  "id":"wf-r5-closed","rule_id":"R5","workflow_id":"r5_customer_fix","workflow_name":"缺客户名跟进",
  "object_type":"order","object_id":"2187949303009118-01","owner":"盛包数据运维",
  "status":"closed","status_label":"已关闭",
  "current_step":"done","current_step_name":"已完成",
  "close_reason_label":"已回读闭单",
  "created_at":"2026-10-19T00:00:00Z","updated_at":"2026-10-20T00:00:00Z",
  "order":{"order_no":"2187949303009118-01","customer":"石器时代","goods":"热敏打印纸80X80无芯-70G/卷-50米/卷-50卷/箱【TJF】","business_date":"2026-10-19","fulfillment_status":"SIGNED"},
  "steps":[],
  "history":[]
}`

const cosOCBoardJSON = `{
  "tenant_id":"TEN-OC","business_day":"2026-12-30","generated_at":"2026-12-30T02:04:00Z",
  "today":{"order_count":3,"previous_day":"2026-12-29","previous_day_count":2,"amount_total_cents":12300,"amount_covered":3,"stages":[]},
  "stock":{"total":12,"stages":[{"key":"shipped","label":"已发货待验收","count":12}],"acceptance":{}},
  "tasks":[],"durations":{"window_days":7},
  "workflow":{"total_open":2,"manual_pending":1},
  "caveats":["今日新单按 business_date 统计"]
}`

func cosOCNewMock() (*cosOCMock, *httptest.Server) {
	m := &cosOCMock{}
	allOrders := cosOCOrdersFixture()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		q := r.URL.Query()
		switch {
		case strings.HasSuffix(path, "/alerts/order-progress"):
			m.mu.Lock()
			m.progressCalls++
			m.qCalls = append(m.qCalls, q.Get("q"))
			m.statusCalls = append(m.statusCalls, q.Get("fulfillment_status"))
			fail, empty := m.failProgress, m.emptyOrders
			m.mu.Unlock()
			if fail {
				http.Error(w, `{"code":"UPSTREAM","detail":"boom"}`, http.StatusInternalServerError)
				return
			}
			needle := strings.ToLower(strings.TrimSpace(q.Get("q")))
			wantStatus := strings.TrimSpace(q.Get("fulfillment_status"))
			filtered := make([]cosOrderRow, 0, len(allOrders))
			for _, o := range allOrders {
				if needle != "" && !strings.Contains(strings.ToLower(o.ExternalID+" "+o.Customer+" "+o.Goods), needle) {
					continue
				}
				if wantStatus != "" && !cosOCStatusCSVContains(wantStatus, o.FulfillmentStatus) {
					continue
				}
				filtered = append(filtered, o)
			}
			total := len(allOrders)
			if empty {
				total = 0
				filtered = filtered[:0]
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
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_orders": total, "filtered_total": len(filtered), "limit": limit, "offset": offset,
				"business_day": "2026-12-30", "orders": filtered[offset:end],
			})
		case strings.Contains(path, "/orders/order/") && strings.HasSuffix(path, "/lifecycle"):
			id := strings.TrimPrefix(path, "/v1/tenants/"+cosOCTestTenant+"/app-plugins/shengbao-waylink/orders/order/")
			id = strings.TrimSuffix(id, "/lifecycle")
			m.mu.Lock()
			fail := m.failLifecycle
			m.mu.Unlock()
			if fail {
				http.Error(w, `{"code":"UPSTREAM","detail":"lifecycle boom"}`, http.StatusInternalServerError)
				return
			}
			switch id {
			case "2187949303009118-01":
				fmt.Fprint(w, cosOCLifecycleA)
			case "2207431441499136-03":
				fmt.Fprint(w, cosOCLifecycleB)
			default:
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"code":"NOT_FOUND"}`)
			}
		case strings.HasSuffix(path, "/objects/order"):
			id := strings.TrimSpace(q.Get("external_id"))
			if id == "" {
				id = strings.TrimSpace(q.Get("q"))
			}
			fields := map[string]any{}
			switch {
			case strings.Contains(id, "2187949303009118"):
				fields = map[string]any{
					"customer_name": "石器时代", "goods_name": "热敏打印纸80X80无芯-70G/卷-50米/卷-50卷/箱【TJF】",
					"quantity": float64(1), "planned_qty": float64(5), "picked_qty": float64(1),
					"shipped_qty": float64(0), "planned_ship_date": "2026-10-20",
					"warehouse_mode": "self", "order_no": "2187949303009118-01",
					"parent_order_no": "2187949303009118", "receiver_name": "尚瑞华",
					"delivery_date": "2026-10-20",
				}
			case strings.Contains(id, "2207431441499136"):
				fields = map[string]any{
					"customer_name": "小焦烧烤", "goods_name": "【小焦烧烤】餐盒专属链接【WLZT】",
					"quantity": float64(3), "order_no": "2207431441499136-03",
				}
			}
			objs := []map[string]any{}
			if len(fields) > 0 {
				objs = append(objs, map[string]any{"external_id": id, "fields": fields})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"objects": objs, "total": len(objs)})
		case strings.HasSuffix(path, "/workflows"):
			m.mu.Lock()
			fail := m.failTasks
			m.mu.Unlock()
			if fail {
				http.Error(w, `{"code":"UPSTREAM","detail":"workflows boom"}`, http.StatusInternalServerError)
				return
			}
			qq := strings.TrimSpace(q.Get("q"))
			rule := strings.TrimSpace(q.Get("rule_id"))
			instances := []json.RawMessage{}
			if strings.Contains(qq, "2187949303009118") && (rule == "" || strings.EqualFold(rule, "R5")) {
				instances = append(instances, json.RawMessage(cosOCWorkflowOpen), json.RawMessage(cosOCWorkflowClosed))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"instances": instances, "total": len(instances), "offset": 0, "limit": 50,
				"counts": map[string]int{"total": 2, "in_progress": 1, "closed": 1, "superseded": 0},
			})
		case strings.HasSuffix(path, "/order-lifecycle"):
			fmt.Fprint(w, cosOCBoardJSON)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"NOT_FOUND"}`)
		}
	}))
	return m, srv
}

func cosOCStatusCSVContains(csv, status string) bool {
	for _, part := range strings.Split(csv, ",") {
		if strings.TrimSpace(part) == status {
			return true
		}
	}
	return false
}

func cosOCTestBoard() *cosOrdersBoard {
	bd := &cosOrdersBoard{TenantID: cosOCTestTenant, BusinessDay: "2026-12-30", GeneratedAt: "2026-12-30T02:04:00Z"}
	bd.Today.OrderCount = 3
	bd.Today.PreviousDay = "2026-12-29"
	bd.Today.PreviousDayCount = 2
	bd.Today.AmountTotalCents = 12300
	bd.Today.AmountCovered = 3
	bd.Stock.Total = 12
	bd.Stock.Stages = []cosOrdersStage{{Key: "shipped", Label: "已发货待验收", Count: 12}}
	bd.Tasks = []cosOrdersTask{{
		Key: "pick", Label: "备货", ActionHint: "确认库存并完成拣货", Count: 8, DueToday: 2, Overdue: 1,
		RuleCounts: map[string]int{"R3": 1}, Samples: []cosOrdersTaskSample{},
	}}
	bd.Durations.WindowDays = 7
	bd.Workflow.TotalOpen = 2
	bd.Workflow.ManualPending = 1
	bd.Caveats = []string{"今日新单按 business_date 统计"}
	return bd
}

func cosOCSetup(t *testing.T, srv *httptest.Server, role string) (*App, *cosPanel) {
	t.Helper()
	oldOC := cosOCSt
	oldList := cosOrdersListSt
	oldOrders := cosordersSt
	oldUI := cosapprUISt
	oldFold := cosOMFoldOpen
	oldTech := cosTechOpenSt
	oldBoard := cosboardSt
	oldRuleStates := cosAlertsRuleOrders
	oldPatterns := cosListTextPrev
	oldDeb := cosOrderSearchDebounce
	cosOCSt = nil
	cosOrdersListSt = nil
	cosAlertsRuleOrders = map[string]*cosOrderListState{}
	cosListTextPrev = map[*string]string{}
	cosordersSt = &cosordersState{board: cosOCTestBoard()}
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	cosOMFoldOpen = map[string]bool{}
	cosTechOpenSt = map[string]bool{}
	cosboardSt = nil
	cosOrderSearchDebounce = 20 * time.Millisecond
	t.Cleanup(func() {
		cosOCSt = oldOC
		cosOrdersListSt = oldList
		cosordersSt = oldOrders
		cosapprUISt = oldUI
		cosOMFoldOpen = oldFold
		cosTechOpenSt = oldTech
		cosboardSt = oldBoard
		cosAlertsRuleOrders = oldRuleStates
		cosListTextPrev = oldPatterns
		cosOrderSearchDebounce = oldDeb
	})
	cl := &cosClient{base: srv.URL, hc: srv.Client(), tenant: cosOCTestTenant, role: role}
	if role == "owner" {
		cl.roleLabel = "所有者"
	}
	panel := &cosPanel{client: cl, prefix: "cosm-oc-", section: cosSecOrders}
	return &App{}, panel
}

func cosOCRender(t *testing.T, a *App, s *cosPanel) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1300).Height(1400).Children(func() {
			a.cosordersContent(c, s, themeLightForTest())
		})
	}, 1320, 1440)
	tt.Frame()
	return tt
}

func cosOCWaitList(t *testing.T, wantN int) *cosOrderCenterState {
	t.Helper()
	cosWaitFor(t, "订单列表加载完成", func() bool {
		st := cosOCSt
		return st != nil && st.list != nil && !st.list.busy && !st.list.loading && len(st.list.rows) == wantN
	})
	return cosOCSt
}

func cosOCWaitDetail(t *testing.T, wantID string, wantTasks int) *cosOrderCenterState {
	t.Helper()
	cosWaitFor(t, "订单详情加载完成（"+wantID+"）", func() bool {
		st := cosOCSt
		return st != nil && st.selectedID == wantID && !st.lcLoading && st.lc != nil &&
			!st.tasksLoading && !st.objLoading && len(st.tasks) == wantTasks
	})
	return cosOCSt
}

func TestCosOrderCenterRenderAndDetail(t *testing.T) {
	m, srv := cosOCNewMock()
	defer srv.Close()
	a, s := cosOCSetup(t, srv, "owner")
	tt := cosOCRender(t, a, s)
	cosOCWaitList(t, 2)
	tt.Frame() // 自动选中第一单
	st := cosOCWaitDetail(t, "2187949303009118-01", 2)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")

	// 页头 + tabs + 顶部搜索/刷新 + 权限内真实入口。
	for _, want := range []string{
		"订单", "订单中心", "阶段总览", "搜索", "刷新", "＋ 下单", "卸货确认",
		"共 2 个订单", "2187949303009118-01", "石器时代", "小焦烧烤", "2207431441499136-03",
		"业务日 2026-10-19", "规则命中 1",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("订单中心首屏缺 %q\n%s", want, texts)
		}
	}
	// 右侧详情：订单头/关键参数/这单的任务/生命周期/折叠证据。
	for _, want := range []string{
		"复制", "已签收", "热敏打印纸80X80无芯", "数量", "金额", "未提供", "父单号 2187949303009118",
		"当前节点 已签收", "账龄 2 天", "计划发货 2026-10-20",
		"这单的任务", "2 个 · 待处理 1", "缺客户名",
		"待你处理", "已核对完成", "当前步骤：运营核对客户归属",
		"下一步：在流程看板人工确认「已核对并通知 IT」", "负责人 盛包数据运维", "看任务 ›",
		"生命周期", "以平台核对结果为准", "当前：已签收（已签收）", "下单", "拣配", "发货", "签收", "核对后完成",
		"查看过程与规则明细（节点 5 个 · 规则命中 1 条）", "照这单再下一单 ›",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("订单详情缺 %q\n%s", want, texts)
		}
	}
	// 默认折叠：原因/完整步骤/口径边界不铺在首屏。
	for _, bad := range []string{"完整处理步骤：", "口径与边界", "单笔金额/应收/单价取对象接口真实字段", "原因：缺客户名：源端订单客户名为空"} {
		if strings.Contains(texts, bad) {
			t.Fatalf("首屏不该铺开 %q\n%s", bad, texts)
		}
	}

	// 展开「过程与规则明细」：原因/步骤/规则命中/节点明细/口径。
	if err := tt.Click("查看过程与规则明细（节点 5 个 · 规则命中 1 条）"); err != nil {
		t.Fatalf("click evidence fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起过程与规则明细", "原因：缺客户名：源端订单客户名为空",
		"完整处理步骤：核对客户归属并通知数据运维在源端补名；回读后自动销项",
		"规则命中", "R5 · 警告", "节点明细", "✓ 下单", "核对后完成 · 当前 · 规则 R5",
		"口径与边界", "单笔金额、应收和单价来自订单记录",
	} {
		if !strings.Contains(opened, want) {
			t.Fatalf("展开过程与规则明细缺 %q\n%s", want, opened)
		}
	}

	// 点任务展开：真实步骤/断点/最近动态 + 真实入口「去流程看板处理 ›」。
	if err := tt.Click("看任务 ›"); err != nil {
		t.Fatalf("click 看任务: %v", err)
	}
	tt.Frame()
	expanded := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起任务 ▴", "完整问题：缺客户名：平台订单客户名为空",
		"▶ 运营核对客户归属（运营履约） — 核对客户归属并通知数据运维",
		"卡点（R5）：缺客户名", "已通知数据运维补名", "去流程看板处理 ›",
	} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("任务展开缺 %q\n%s", want, expanded)
		}
	}
	if err := tt.Click("去流程看板处理 ›"); err != nil {
		t.Fatalf("click 去流程看板处理: %v", err)
	}
	bst := cosboardGetState()
	if s.section != cosSecBoard {
		t.Fatalf("去流程看板处理应切到流程看板分区，got %q", s.section)
	}
	if bst.rule != "R5" || strings.TrimSpace(bst.filters.Search) != "2187949303009118-01" {
		t.Fatalf("看板筛选应带规则+单号，got rule=%q q=%q", bst.rule, bst.filters.Search)
	}

	// 刷新：重新拉列表与选中单详情（真实请求计数增加）。
	qs0, _, calls0 := m.snapshot()
	_ = qs0
	_ = st
	tt.Frame()
	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("click 刷新: %v", err)
	}
	cosWaitFor(t, "刷新后重新拉列表", func() bool {
		_, _, calls := m.snapshot()
		return calls > calls0
	})
	tt.Frame()
	cosOCWaitList(t, 2)
	tt.Frame()
	cosOCWaitDetail(t, "2187949303009118-01", 2)
}

func TestCosOrderCenterSearchAndEmpty(t *testing.T) {
	m, srv := cosOCNewMock()
	defer srv.Close()
	a, s := cosOCSetup(t, srv, "owner")
	tt := cosOCRender(t, a, s)
	cosOCWaitList(t, 2)
	tt.Frame()
	cosOCWaitDetail(t, "2187949303009118-01", 2)

	// 点左侧第二单：右侧切到该单详情（无任务/无规则命中空态）。
	if err := tt.Click("2207431441499136-03"); err != nil {
		t.Fatalf("click 左侧第二单: %v", err)
	}
	tt.Frame()
	cosOCWaitDetail(t, "2207431441499136-03", 0)
	tt.Frame()
	textsB := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已拣货", "暂无关联的流程任务或规则命中", "查看过程与规则明细（节点 2 个）"} {
		if !strings.Contains(textsB, want) {
			t.Fatalf("选中第二单详情缺 %q\n%s", want, textsB)
		}
	}
	if err := tt.Click("2187949303009118-01"); err != nil {
		t.Fatalf("click 左侧第一单: %v", err)
	}
	tt.Frame()
	cosOCWaitDetail(t, "2187949303009118-01", 2)
	tt.Frame()

	// 点搜索框输入「小焦」：防抖（20ms）后自动发真实 q 请求，只留匹配订单，并自动选中它。
	r, ok := tt.Find("搜索")
	if !ok {
		t.Fatalf("找不到搜索按钮")
	}
	tt.ClickAt(r.X-220, r.Y+r.H/2)
	tt.Frame()
	tt.Type("小焦")
	cosWaitFor(t, "搜索请求带 q=小焦 并返回 1 条", func() bool {
		st := cosOCSt
		if st == nil || st.list == nil || st.list.busy {
			return false
		}
		return len(st.list.rows) == 1 && st.list.rows[0].ExternalID == "2207431441499136-03"
	})
	tt.Frame()
	cosOCWaitDetail(t, "2207431441499136-03", 0)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"找到 1 个订单（共 2）", "小焦烧烤", "2207431441499136-03", "已拣货", "暂无关联的流程任务或规则命中", "查看过程与规则明细（节点 2 个）"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("搜索结果 UI 缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "2187949303009118-01") {
		t.Fatalf("过滤后不该再显示旧订单：\n%s", texts)
	}

	// 清除：回到 2 条；选中单仍在结果里则保持选中（不清空右栏）。
	if err := tt.Click("清除"); err != nil {
		t.Fatalf("click 清除: %v", err)
	}
	tt.Frame()
	cosOCWaitList(t, 2)
	tt.Frame()
	cosOCWaitDetail(t, "2207431441499136-03", 0)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"共 2 个订单", "2187949303009118-01", "2207431441499136-03"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("清除后应恢复完整列表，缺 %q：\n%s", want, texts)
		}
	}

	// 空态：搜索无结果 → 左侧空态 + 右侧未选择提示 + 清除入口仍在。
	if lst := cosOCSt.list; lst != nil {
		lst.q = "不存在"
	}
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("click 搜索（空结果）: %v", err)
	}
	tt.Frame()
	cosOCWaitList(t, 0)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"没有找到订单", "换个单号 / 客户 / 商品 / 状态试试", "找到 0 个订单（共 2）", "从左侧选择一笔订单"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("搜索空态缺 %q\n%s", want, texts)
		}
	}

	// 状态筛选：走真实 fulfillment_status 参数（与 q 同一条搜索/重载路径）。
	if err := tt.Click("清除"); err != nil {
		t.Fatalf("click 清除（空态恢复）: %v", err)
	}
	tt.Frame()
	cosOCWaitList(t, 2)
	tt.Frame()
	if st := cosOCSt; st != nil && st.list != nil {
		st.list.status = "SIGNED"
	}
	tt.Frame() // 状态标签变短会挪动按钮位置，先重画再点「搜索」
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("click 搜索（状态筛选）: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "状态筛选生效（只留已签收）", func() bool {
		st := cosOCSt
		return st != nil && st.list != nil && !st.list.busy &&
			len(st.list.rows) == 1 && st.list.rows[0].ExternalID == "2187949303009118-01"
	})
	tt.Frame()
	cosOCWaitDetail(t, "2187949303009118-01", 2)
	tt.Frame()
	cosOCWaitDetail(t, "2187949303009118-01", 2)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"找到 1 个订单（共 2）", "状态：已签收", "石器时代", "2187949303009118-01"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("状态筛选 UI 缺 %q\n%s", want, texts)
		}
	}
	_, statuses, _ := m.snapshot()
	gotStatus := false
	for _, v := range statuses {
		if v == "SIGNED" {
			gotStatus = true
		}
	}
	if !gotStatus {
		t.Fatalf("状态筛选应走真实 fulfillment_status 参数，实际请求：%v", statuses)
	}
}

func TestCosOrderCenterStageTabStillReachable(t *testing.T) {
	_, srv := cosOCNewMock()
	defer srv.Close()
	a, s := cosOCSetup(t, srv, "owner")
	tt := cosOCRender(t, a, s)
	cosOCWaitList(t, 2)
	tt.Frame()
	cosOCWaitDetail(t, "2187949303009118-01", 2)
	tt.Frame()

	if err := tt.Click("阶段总览"); err != nil {
		t.Fatalf("click 阶段总览: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"订单中心", "阶段总览", "订单到哪一步了：阶段分布 + 今日任务（备货/发货/验收/关单）",
		"今日新单 3", "存量 12 单", "阶段分布", "备货", "8 单", "数据边界说明（1 条）▸",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("阶段总览缺 %q\n%s", want, texts)
		}
	}
	// 页头也有「订单中心」徽标：点 tab 条上最后一个同名元素（tab 按钮/文字）。
	ocRects := tt.FindAll("订单中心")
	if len(ocRects) == 0 {
		t.Fatalf("找不到订单中心 tab")
	}
	ocTab := ocRects[len(ocRects)-1]
	tt.ClickAt(ocTab.X+ocTab.W/2, ocTab.Y+ocTab.H/2)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"订单中心", "这单的任务", "生命周期", "查看过程与规则明细（节点 5 个 · 规则命中 1 条）"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("切回订单中心缺 %q\n%s", want, texts)
		}
	}
}

func TestCosOrderCenterReadOnlyHasNoWriteButtons(t *testing.T) {
	_, srv := cosOCNewMock()
	defer srv.Close()
	a, s := cosOCSetup(t, srv, "viewer")
	tt := cosOCRender(t, a, s)
	cosOCWaitList(t, 2)
	tt.Frame()
	cosOCWaitDetail(t, "2187949303009118-01", 2)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"订单中心", "看任务 ›", "复制", "这单的任务", "生命周期"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("只读角色仍应能看订单详情，缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"＋ 下单", "卸货确认", "照这单再下一单", "确认发送"} {
		if strings.Contains(texts, bad) {
			t.Fatalf("只读角色不该出现写入口 %q\n%s", bad, texts)
		}
	}
	// 只读角色仍可展开任务并跳流程看板（看板自己按权限决定推进/催办是否出现）。
	if err := tt.Click("看任务 ›"); err != nil {
		t.Fatalf("viewer click 看任务: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(opened, "去流程看板处理 ›") {
		t.Fatalf("只读角色应可去流程看板（只读查看）：\n%s", opened)
	}
	for _, bad := range []string{"＋ 下单", "卸货确认", "照这单再下一单", "确认发送", "可推进：去流程看板由人点确认"} {
		if strings.Contains(opened, bad) {
			t.Fatalf("只读角色展开任务后不该出现写入口 %q\n%s", bad, opened)
		}
	}
}

func TestCosOrderCenterErrorsAndRetry(t *testing.T) {
	// 列表失败：人话错误 + 重试；不显示误导的旧合计/空态。
	t.Run("list error", func(t *testing.T) {
		m, srv := cosOCNewMock()
		defer srv.Close()
		m.set(func(m *cosOCMock) { m.failProgress = true })
		a, s := cosOCSetup(t, srv, "owner")
		tt := cosOCRender(t, a, s)
		cosWaitFor(t, "列表报错", func() bool {
			st := cosOCSt
			return st != nil && st.list != nil && !st.list.busy && st.list.err != ""
		})
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"订单加载失败", "服务暂时不可用", "重试"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("列表错误态缺 %q\n%s", want, texts)
			}
		}
		for _, bad := range []string{"共 2 个订单", "没有找到订单"} {
			if strings.Contains(texts, bad) {
				t.Fatalf("列表错误态不该显示 %q\n%s", bad, texts)
			}
		}
	})

	// 生命周期失败：列表仍在，右侧错误 + 重试；恢复后重试成功。
	t.Run("detail error retry", func(t *testing.T) {
		m, srv := cosOCNewMock()
		defer srv.Close()
		m.set(func(m *cosOCMock) { m.failLifecycle = true })
		a, s := cosOCSetup(t, srv, "owner")
		tt := cosOCRender(t, a, s)
		cosOCWaitList(t, 2)
		tt.Frame()
		cosWaitFor(t, "详情报错", func() bool {
			st := cosOCSt
			return st != nil && st.selectedID == "2187949303009118-01" && !st.lcLoading && st.lcErr != ""
		})
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"共 2 个订单", "2187949303009118-01", "服务暂时不可用", "重试"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("详情错误态缺 %q\n%s", want, texts)
			}
		}
		m.set(func(m *cosOCMock) { m.failLifecycle = false })
		if err := tt.Click("重试"); err != nil {
			t.Fatalf("click 详情重试: %v", err)
		}
		tt.Frame()
		cosOCWaitDetail(t, "2187949303009118-01", 2)
		tt.Frame()
		texts = strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"这单的任务", "生命周期", "查看过程与规则明细（节点 5 个 · 规则命中 1 条）"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("重试成功后缺 %q\n%s", want, texts)
			}
		}
	})

	// 流程任务失败：生命周期照常展示，任务区错误 + 重试；恢复后重试成功。
	t.Run("tasks error retry", func(t *testing.T) {
		m, srv := cosOCNewMock()
		defer srv.Close()
		m.set(func(m *cosOCMock) { m.failTasks = true })
		a, s := cosOCSetup(t, srv, "owner")
		tt := cosOCRender(t, a, s)
		cosOCWaitList(t, 2)
		tt.Frame()
		cosWaitFor(t, "任务报错", func() bool {
			st := cosOCSt
			return st != nil && st.selectedID == "2187949303009118-01" && !st.tasksLoading && st.tasksErr != ""
		})
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"这单的任务", "服务暂时不可用", "生命周期", "查看过程与规则明细（节点 5 个 · 规则命中 1 条）"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("任务错误态缺 %q\n%s", want, texts)
			}
		}
		m.set(func(m *cosOCMock) { m.failTasks = false })
		if err := tt.Click("重试"); err != nil {
			t.Fatalf("click 任务重试: %v", err)
		}
		tt.Frame()
		cosOCWaitDetail(t, "2187949303009118-01", 2)
		tt.Frame()
		texts = strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "待你处理") || !strings.Contains(texts, "2 个 · 待处理 1") {
			t.Fatalf("任务重试成功后缺任务卡：\n%s", texts)
		}
	})

	// 订单列表为空（源端无单）：左侧空态 + 右侧未选择提示。
	t.Run("empty orders", func(t *testing.T) {
		m, srv := cosOCNewMock()
		defer srv.Close()
		m.set(func(m *cosOCMock) { m.emptyOrders = true })
		a, s := cosOCSetup(t, srv, "owner")
		tt := cosOCRender(t, a, s)
		cosWaitFor(t, "空列表加载完成", func() bool {
			st := cosOCSt
			return st != nil && st.list != nil && !st.list.busy && !st.list.loading && len(st.list.rows) == 0 && st.list.total == 0
		})
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"共 0 个订单", "没有找到订单", "从左侧选择一笔订单"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("空列表态缺 %q\n%s", want, texts)
			}
		}
	})
}

func TestCosOrderCenterPureHelpers(t *testing.T) {
	in := cosBoardInstance{ID: "a", ObjectID: "2187949303009118-01", Status: "closed"}
	if !cosOCTaskBelongsToOrder(in, "2187949303009118-01", "") {
		t.Fatal("object_id 精确匹配应命中")
	}
	if cosOCTaskBelongsToOrder(in, "2187949303009118", "") {
		t.Fatal("父单号不能按前缀乱匹配")
	}
	byOrderNo := cosBoardInstance{ID: "b", ObjectID: "925", Status: "in_progress",
		Order: &cosBoardOrderBrief{OrderNo: "2187949303009118-01"}}
	if !cosOCTaskBelongsToOrder(byOrderNo, "2187949303009118-01", "") {
		t.Fatal("order.order_no 精确匹配应命中")
	}
	sorted := cosOCSortTasks([]cosBoardInstance{
		{ID: "c", Status: "closed"}, {ID: "s", Status: "superseded"},
		{ID: "a", Status: "in_progress"}, {ID: "x", Status: "weird"},
		{ID: "a2", Status: "in_progress"},
	})
	got := []string{}
	for _, it := range sorted {
		got = append(got, it.ID)
	}
	if strings.Join(got, ",") != "a,a2,c,s,x" {
		t.Fatalf("任务排序 = %v，want 待处理在前且同状态稳定", got)
	}
	lc := lifecycleR10ForTest(t)
	lines := strings.Join(cosOCEvidenceLines(lc), "\n")
	for _, want := range []string{"原因：", "完整处理步骤：", "规则命中", "节点明细", "口径与边界", "单笔金额、应收和单价来自订单记录；缺失或当前账号无权查看时显示未提供，不用汇总金额代替。"} {
		if !strings.Contains(lines, want) {
			t.Fatalf("证据折叠缺 %q：\n%s", want, lines)
		}
	}
	if cosOCListCountText(&cosOrderListState{filteredTotal: 3, total: 10}) != "共 3 个订单" {
		t.Fatalf("无筛选条数文案不对")
	}
	if got := cosOCListCountText(&cosOrderListState{q: "羊汤", filteredTotal: 1, total: 10}); got != "找到 1 个订单（共 10）" {
		t.Fatalf("搜索条数文案 = %q", got)
	}
	if got := cosOCListCountText(&cosOrderListState{err: "x", filteredTotal: 9, total: 9}); got != "订单加载失败" {
		t.Fatalf("错误条数文案 = %q", got)
	}
}

func TestCosOrderCenterPagination(t *testing.T) {
	const total = 25
	rows := make([]cosOrderRow, 0, total)
	for i := 1; i <= total; i++ {
		rows = append(rows, cosOrderRow{
			ExternalID: fmt.Sprintf("ORD-%02d", i), Customer: fmt.Sprintf("客户%02d", i),
			Goods: "测试商品", FulfillmentStatus: "PENDING", BusinessDate: "2026-12-29",
		})
	}
	var mu sync.Mutex
	var offsets []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/alerts/order-progress"):
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if limit <= 0 {
				limit = 20
			}
			off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			mu.Lock()
			offsets = append(offsets, off)
			mu.Unlock()
			start := off
			if start > len(rows) {
				start = len(rows)
			}
			end := start + limit
			if end > len(rows) {
				end = len(rows)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_orders": total, "filtered_total": total, "limit": limit, "offset": off,
				"orders": rows[start:end],
			})
		case strings.Contains(path, "/orders/order/") && strings.HasSuffix(path, "/lifecycle"):
			id := strings.TrimPrefix(path, "/v1/tenants/"+cosOCTestTenant+"/app-plugins/shengbao-waylink/orders/order/")
			id = strings.TrimSuffix(id, "/lifecycle")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"external_id": id, "current_node": "待处理", "current_status": "PENDING",
				"business_date": "2026-12-29",
				"nodes":         []any{map[string]any{"node": "place", "label": "下单", "state": "done", "entered_at": "2026-12-29 09:00:00"}},
			})
		case strings.HasSuffix(path, "/objects/order"):
			_ = json.NewEncoder(w).Encode(map[string]any{"objects": []any{}, "total": 0})
		case strings.HasSuffix(path, "/workflows"):
			_ = json.NewEncoder(w).Encode(map[string]any{"instances": []any{}, "total": 0, "offset": 0, "limit": 50})
		case strings.HasSuffix(path, "/order-lifecycle"):
			fmt.Fprint(w, cosOCBoardJSON)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a, s := cosOCSetup(t, srv, "owner")
	tt := cosOCRender(t, a, s)
	cosOCWaitList(t, 20)
	tt.Frame()
	cosOCWaitDetail(t, "ORD-01", 0)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"共 25 个订单", "1–20 / 25", "下一页", "ORD-01", "ORD-20"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("第一页缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("下一页"); err != nil {
		t.Fatalf("click 下一页: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "翻到第二页", func() bool {
		st := cosOCSt
		return st != nil && st.list != nil && !st.list.busy && st.list.offset == 20 && len(st.list.rows) == 5
	})
	tt.Frame()
	cosOCWaitDetail(t, "ORD-21", 0)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"21–25 / 25", "上一页", "ORD-21", "ORD-25"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("第二页缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "ORD-01") {
		t.Fatalf("第二页不该再出现第一页订单：\n%s", texts)
	}
	if err := tt.Click("上一页"); err != nil {
		t.Fatalf("click 上一页: %v", err)
	}
	tt.Frame()
	cosWaitFor(t, "翻回第一页", func() bool {
		st := cosOCSt
		return st != nil && st.list != nil && !st.list.busy && st.list.offset == 0 && len(st.list.rows) == 20
	})
	tt.Frame()
	cosOCWaitDetail(t, "ORD-01", 0)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "1–20 / 25") || !strings.Contains(texts, "ORD-01") {
		t.Fatalf("回到第一页缺内容：\n%s", texts)
	}
	mu.Lock()
	gotOffsets := append([]int(nil), offsets...)
	mu.Unlock()
	wantOffsets := []int{0, 20, 0}
	if len(gotOffsets) < len(wantOffsets) {
		t.Fatalf("分页请求 offset = %v，want 至少 %v", gotOffsets, wantOffsets)
	}
	for i, want := range wantOffsets {
		if gotOffsets[i] != want {
			t.Fatalf("分页请求 offset = %v，want 前三次 %v", gotOffsets, wantOffsets)
		}
	}
}
