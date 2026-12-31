package app

// 统一处理窗口内的订单详情：点右栏条目即可同时看订单关键信息与处理动作。
// 覆盖：单号提取（不乱猜对象号）、详情渲染（加载/成功/不可用）、真实接口取数（进度→生命周期→对象）。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosTreatOrderRefOf(t *testing.T) {
	cases := []struct {
		name string
		it   cosWorkInboxItem
		want string
	}{
		{"带 order_no 优先", cosWorkInboxItem{Kind: "flow", OrderNo: "2641291751579422-01", Subject: "SO-999"}, "2641291751579422-01"},
		{"流程标题里取单号", cosWorkInboxItem{Kind: "flow", Title: "待确认拆批：SO-10001"}, "SO-10001"},
		{"委托标题里取单号", cosWorkInboxItem{Kind: "delegation", Title: "核查 SO-10002 的 R3「积压」，给出催拆建议"}, "SO-10002"},
		{"确认卡用 subject 单号", cosWorkInboxItem{Kind: "card", Subject: "SO-10003"}, "SO-10003"},
		{"纯对象号不猜", cosWorkInboxItem{Kind: "flow", Title: "待处理", Subject: "10869", ObjectID: "10869"}, ""},
		{"非订单对象不取", cosWorkInboxItem{Kind: "flow", ObjectType: "receivable", OrderNo: "SO-10004"}, ""},
	}
	for _, tc := range cases {
		if got := cosTreatOrderRefOf(tc.it); got != tc.want {
			t.Errorf("%s: cosTreatOrderRefOf = %q，want %q", tc.name, got, tc.want)
		}
	}
}

func cosTreatOrderTestRender(t *testing.T, st *cosTreatmentState) string {
	t.Helper()
	panel := &cosPanel{client: &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理"}, prefix: "tord-"}
	old := cosTreatSt
	t.Cleanup(func() { cosTreatSt = old })
	cosTreatSt = st
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(900).Children(func() {
			a.cosTreatOverlay(c, panel, themeLightForTest())
		})
	}, 1020, 920)
	tt.Frame()
	return strings.ReplaceAll(strings.Join(tt.Texts(), "\n"), "\n", " ")
}

func TestCosTreatOrderSectionShowsOrderWithHandling(t *testing.T) {
	cosTreatTestReset(t)
	oldWI, oldWB := cosWISt, cosWBSt
	t.Cleanup(func() { cosWISt, cosWBSt = oldWI, oldWB })
	wi := &cosWorkInboxState{tenant: "TEN-WI", role: "运营经理", data: cosWBTestData(2), busy: map[string]bool{}, actErr: map[string]string{}}
	cosWISt, cosWBSt = wi, &cosWBState{tenant: "TEN-WI"}
	it, _ := cosWBFindInboxItem(wi.data, "flow:SWF-2")
	st := &cosTreatmentState{
		open: true, origin: "right", hasItem: true, item: it, loadID: "flow:SWF-2|flow|SWF-2",
		orderRef: "SO-10001",
		orderRow: &cosOrderRow{
			ExternalID: "895", OrderNo: "SO-10001", Customer: "客户甲", Goods: "面单",
			FulfillmentStatus: "SHIPPED", BusinessDate: "2026-12-30", AgeDays: 5,
			RuleHits: []cosOrderHit{{Rule: "R10", Title: "部分发货未发齐", Severity: "warn"}},
		},
		orderLc: &cosOrderLifecycle{
			ExternalID: "895", Customer: "客户甲", Goods: "面单", CurrentStatus: "SHIPPED",
			CurrentNode: "已发货", Path: "自仓", BusinessDate: "2026-12-30", AgeDays: 5,
			ParentOrderNo: "P-10001", SyncAbnormal: true,
		},
		orderObj: map[string]any{
			"quantity": float64(4), "planned_qty": float64(4), "picked_qty": float64(4),
			"shipped_qty": float64(3), "warehouse_mode": "01", "planned_ship_date": "2026-12-31",
		},
	}
	text := cosTreatOrderTestRender(t, st)
	for _, want := range []string{
		"订单详情", "只读", "订单 SO-10001", "已发货", "同步异常",
		"客户 客户甲", "商品 面单", "业务日 2026-12-30", "数量 4",
		"当前节点 已发货", "路径 自仓", "账龄 5 天", "父单号 P-10001",
		"计划发货 2026-12-31", "计划数量 4", "已拣数量 4", "已发数量 3",
		"命中 R10 部分发货未发齐",
		"怎么处理", // 订单详情下方仍是原来的处理指引与动作，同一个弹窗内可处理
	} {
		if !strings.Contains(text, want) {
			t.Errorf("处理窗口订单详情缺 %q\n--- texts ---\n%s", want, text)
		}
	}

	// 加载中/拿不到时如实写，不造字段；处理区仍在。
	st.orderLoading, st.orderRow, st.orderLc, st.orderObj = true, nil, nil, nil
	text = cosTreatOrderTestRender(t, st)
	if !strings.Contains(text, "正在读取订单详情…") || !strings.Contains(text, "怎么处理") {
		t.Errorf("加载态应如实显示读取中且保留处理区\n%s", text)
	}
	st.orderLoading, st.orderErr = false, "未在当前在单里找到该订单"
	text = cosTreatOrderTestRender(t, st)
	if !strings.Contains(text, "订单详情暂不可用：未在当前在单里找到该订单") {
		t.Errorf("不可用时应如实说明\n%s", text)
	}
	if strings.Contains(text, "客户 客户甲") {
		t.Errorf("不可用时不应用旧数据冒充\n%s", text)
	}
	if !strings.Contains(text, "怎么处理") {
		t.Errorf("订单详情不可用不应影响处理区\n%s", text)
	}
}

func TestCosTreatLoadOrderFetchesExistingOrder(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/alerts/order-progress"):
			_, _ = io.WriteString(w, `{"orders":[{"external_id":"895","order_no":"SO-10001","customer":"客户甲","goods":"面单","fulfillment_status":"SHIPPED","business_date":"2026-12-30","age_days":5,"warehouse_mode":"01","rule_hits":[{"rule":"R10","title":"部分发货未发齐","severity":"warn"}]}],"total_orders":1,"filtered_total":1,"limit":20,"offset":0}`)
		case strings.HasSuffix(r.URL.Path, "/orders/order/895/lifecycle"):
			_, _ = io.WriteString(w, `{"external_id":"895","customer":"客户甲","goods":"面单","current_status":"SHIPPED","current_node":"已发货","business_date":"2026-12-30","age_days":5,"path":"自仓","parent_order_no":"P-10001","sync_abnormal":true}`)
		case strings.HasSuffix(r.URL.Path, "/objects/order"):
			_, _ = io.WriteString(w, `{"objects":[{"external_id":"895","fields":{"quantity":4,"planned_qty":4,"picked_qty":4,"shipped_qty":3,"warehouse_mode":"01","planned_ship_date":"2026-12-31"}}],"total":1}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	client := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理"}
	panel := &cosPanel{client: client, prefix: "tload-"}
	old := cosTreatSt
	t.Cleanup(func() { cosTreatSt = old })
	key := "flow:W-1|flow|SWF-1"
	cosTreatSt = &cosTreatmentState{loadID: key, orderLoading: true, orderRef: "SO-10001"}
	a := &App{}
	a.cosTreatLoadOrder(panel, client, key, "SO-10001")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := cosTreatGet()
		if !st.orderLoading {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := cosTreatGet()
	if st.orderLoading {
		t.Fatal("订单详情加载超时")
	}
	if st.orderErr != "" {
		t.Fatalf("订单详情加载失败：%s", st.orderErr)
	}
	if st.orderRow == nil || st.orderRow.ExternalID != "895" || st.orderRow.OrderNo != "SO-10001" {
		t.Fatalf("订单行 = %+v", st.orderRow)
	}
	if st.orderRow.RuleHits == nil || len(st.orderRow.RuleHits) != 1 || st.orderRow.RuleHits[0].Rule != "R10" {
		t.Fatalf("订单命中规则未取到：%+v", st.orderRow.RuleHits)
	}
	if st.orderLc == nil || st.orderLc.CurrentNode != "已发货" || st.orderLc.ParentOrderNo != "P-10001" {
		t.Fatalf("订单生命周期 = %+v", st.orderLc)
	}
	if st.orderObj == nil || st.orderObj["planned_qty"] != float64(4) || st.orderObj["planned_ship_date"] != "2026-12-31" {
		t.Fatalf("订单对象字段 = %+v", st.orderObj)
	}
	joined := strings.Join(paths, "\n")
	for _, want := range []string{
		"/alerts/order-progress?", "q=SO-10001",
		"/orders/order/895/lifecycle?", "/objects/order?", "external_id=895",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("订单详情取数缺请求 %q\n%s", want, joined)
		}
	}
}

// 右栏点条目 → 打开统一处理窗口并自动带订单详情（走真实取数，不依赖旧版「当前事项」按钮）。
func TestCosTreatOpenFromRailLoadsOrderDetail(t *testing.T) {
	cosTreatTestReset(t)
	f := newCosWBChatFixture(t, cosWBAdviceTestData)
	a, panel, wi, _ := cosWBAdviceSetup(t, f, "ops")
	it, ok := cosWBFindInboxItem(wi.data, "flow:SWF-2")
	if !ok {
		t.Fatal("fixture 缺 flow:SWF-2")
	}
	a.cosTreatOpen(panel, it, "right")
	st := cosTreatGet()
	if !st.open || !st.hasItem || st.item.ID != "flow:SWF-2" || st.orderRef != "SO-10001" {
		t.Fatalf("处理窗口应带订单号：open=%v item=%q orderRef=%q", st.open, st.item.ID, st.orderRef)
	}
	// fixture 无订单接口会如实报不可用；关键是不卡住处理动作。
	cosTreatWait(t, "订单详情加载结束", func() bool { return !st.orderLoading })
	if st.orderLoading {
		t.Fatal("订单详情加载不应卡住处理窗口")
	}
}
