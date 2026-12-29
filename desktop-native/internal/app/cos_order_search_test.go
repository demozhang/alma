package app

// 订单进度页搜索体验守卫（2026-12-29 创始人反馈「搜索报错 + 要能模糊查询」）：
// 防抖只发一个延迟请求 / 点搜索立即发 / 旧响应不覆盖新结果 / 换租户不回写 /
// 报错态不误导（不渲染「合计 N 条 + 没有匹配的订单」、有重试）/ q 口径与后端真值一致。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosOrderSearchPanel(srv *httptest.Server) (*App, *cosPanel, *cosClient) {
	cl := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-1"}
	return &App{}, &cosPanel{client: cl, prefix: "cosm-"}, cl
}

// TestCosOrderRowMatchesQ 钉住 q 口径：与后端 order-progress 一致（2026-12-29 local-8010
// b154a52d 实测）——大小写不敏感的整串包含，external_id/customer/goods 三字段拼串；
// 多词带空格按字面整串匹配（后端无分词 AND，实测 0 命中）。
func TestCosOrderRowMatchesQ(t *testing.T) {
	row := cosOrderRow{
		ExternalID: "10867", Customer: "武圣羊汤 / 学清路店",
		Goods: "【武圣羊汤】专属链接【WLQY】", FulfillmentStatus: "PENDING",
	}
	other := cosOrderRow{ExternalID: "10868", Customer: "云尊府", Goods: "餐具包【WL】"}
	for _, q := range []string{"羊汤", "武圣", "羊", "wlqy", "WLQY", "10867", "867", "专属链接"} {
		if !cosOrderRowMatchesQ(row, q) {
			t.Errorf("q=%q 应命中（口径=三字段拼串整串包含）", q)
		}
	}
	for _, q := range []string{"云尊", "餐具包"} {
		if cosOrderRowMatchesQ(row, q) {
			t.Errorf("q=%q 不应命中 row", q)
		}
		if !cosOrderRowMatchesQ(other, q) {
			t.Errorf("q=%q 应命中 other", q)
		}
	}
	if !cosOrderRowMatchesQ(row, "") {
		t.Fatal("空 q 应放行（true）——cosOrderRowMatchesQ 与后端空 needle 语义一致")
	}
	// 多词带空格：字面整串包含，实测 0 命中（「武圣羊汤 / …」没有「羊汤 武圣」子串）。
	if cosOrderRowMatchesQ(row, "羊汤 武圣") {
		t.Fatal("多词带空格应不命中（后端无分词 AND）")
	}
}

func TestCosOrderQMultiHint(t *testing.T) {
	if cosOrderQMultiHint("") != "" || cosOrderQMultiHint("羊汤") != "" {
		t.Fatal("单词/空词不该出多词提示")
	}
	h := cosOrderQMultiHint("羊汤 武圣")
	if !strings.Contains(h, "羊汤") || !strings.Contains(h, "武圣") || !strings.Contains(h, "拆开搜") {
		t.Fatalf("多词提示不对：%q", h)
	}
	if strings.Contains(cosOrderQMultiHint("a b c d e"), "d") {
		t.Fatal("提示最多列前 3 个词")
	}
}

func cosOrderSearchOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"total_orders":2,"filtered_total":2,"orders":[`+
		`{"external_id":"10867","customer":"武圣羊汤 / 学清路店","goods":"【武圣羊汤】","fulfillment_status":"PENDING"},`+
		`{"external_id":"10844","customer":"云尊府","goods":"【云尊府】餐具包","fulfillment_status":"PENDING"}]}`)
}

// TestCosOrderSearchDebounceAndKick 防抖与直搜：快速连续输入只发 1 个延迟请求；
// 点「搜索」立即发；直搜作废挂起的防抖；清空/切状态走同一条立即路径。
func TestCosOrderSearchDebounceAndKick(t *testing.T) {
	oldDeb := cosOrderSearchDebounce
	cosOrderSearchDebounce = 40 * time.Millisecond
	defer func() { cosOrderSearchDebounce = oldDeb }()

	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		cosOrderSearchOK(w)
	}))
	defer srv.Close()
	a, s, _ := cosOrderSearchPanel(srv)
	st := &cosOrderListState{limit: 20}

	// 快速连续输入 4 次：防抖期内 0 请求；停顿后只发 1 个。
	for _, q := range []string{"武", "武圣", "武圣羊", "武圣羊汤"} {
		st.q = q
		a.cosOrderListKickDebounced(s, st)
	}
	time.Sleep(10 * time.Millisecond)
	if got := atomic.LoadInt64(&hits); got != 0 {
		t.Fatalf("防抖期内不该发请求，hits=%d", got)
	}
	cosWaitFor(t, "防抖后自动查一次", func() bool {
		return atomic.LoadInt64(&hits) == 1 && !st.busy
	})
	time.Sleep(cosOrderSearchDebounce + 30*time.Millisecond)
	if got := atomic.LoadInt64(&hits); got != 1 {
		t.Fatalf("连续输入应只发 1 个请求，hits=%d", got)
	}

	// 点「搜索」立即发，不等防抖。
	st.q = "羊汤"
	a.cosOrderListKickNow(s, st)
	cosWaitFor(t, "点搜索立即发", func() bool {
		return atomic.LoadInt64(&hits) == 2 && !st.busy
	})

	// 直搜作废挂起的防抖：先挂一个防抖，再立即 KickNow → 防抖不再补发。
	st.q = "云尊"
	a.cosOrderListKickDebounced(s, st)
	a.cosOrderListKickNow(s, st)
	cosWaitFor(t, "直搜后发 1 次", func() bool {
		return atomic.LoadInt64(&hits) == 3 && !st.busy
	})
	time.Sleep(cosOrderSearchDebounce + 40*time.Millisecond)
	if got := atomic.LoadInt64(&hits); got != 3 {
		t.Fatalf("直搜应作废挂起防抖，hits=%d", got)
	}
}

// TestCosOrderSearchSeqGuardAndTenantGuard 防乱序：新筛选不再被 busy 吞掉（旧实现静默丢弃），
// 旧响应按 reqSeq 丢弃不回写；换租户后旧租户结果不回写（2026-12-28 真机教训同款守卫）。
func TestCosOrderSearchSeqGuardAndTenantGuard(t *testing.T) {
	barrier := func() (arrived, release chan struct{}) {
		return make(chan struct{}), make(chan struct{})
	}
	sigArrived := func(ch chan struct{}, once *sync.Once) {
		once.Do(func() { close(ch) })
	}
	s1a, s1r := barrier()
	s2a, s2r := barrier()
	var once1, once2 sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("q") {
		case "slow1":
			sigArrived(s1a, &once1)
			<-s1r
			fmt.Fprint(w, `{"total_orders":1,"filtered_total":1,"orders":[{"external_id":"slow1","customer":"旧结果","goods":"","fulfillment_status":"PENDING"}]}`)
		case "slow2":
			sigArrived(s2a, &once2)
			<-s2r
			fmt.Fprint(w, `{"total_orders":1,"filtered_total":1,"orders":[{"external_id":"slow2","customer":"旧租户结果","goods":"","fulfillment_status":"PENDING"}]}`)
		case "fast":
			fmt.Fprint(w, `{"total_orders":1,"filtered_total":1,"orders":[{"external_id":"fast","customer":"新结果","goods":"","fulfillment_status":"PENDING"}]}`)
		default:
			cosOrderSearchOK(w)
		}
	}))
	defer srv.Close()
	a, s, cl := cosOrderSearchPanel(srv)
	st := &cosOrderListState{limit: 20}

	// ① 旧响应不覆盖新结果：slow1 在途时输入新 q 立即重载（旧实现 busy 直接吞掉）。
	st.q = "slow1"
	a.cosOrderListReload(s, st)
	<-s1a
	st.q = "fast"
	a.cosOrderListReload(s, st)
	cosWaitFor(t, "新结果先到", func() bool {
		return !st.busy && len(st.rows) == 1 && st.rows[0].ExternalID == "fast"
	})
	close(s1r)
	time.Sleep(80 * time.Millisecond)
	if len(st.rows) != 1 || st.rows[0].ExternalID != "fast" {
		t.Fatalf("旧响应覆盖了新结果：rows=%+v", st.rows)
	}
	if st.err != "" {
		t.Fatalf("不该报错：%s", st.err)
	}

	// ② 换租户：TEN-1 的 slow2 在途时切到 TEN-2 并重载，旧租户结果不回写。
	st.q = "slow2"
	a.cosOrderListReload(s, st)
	<-s2a
	cl.mu.Lock()
	cl.tenant = "TEN-2"
	cl.mu.Unlock()
	st.q = "fast"
	a.cosOrderListReload(s, st)
	cosWaitFor(t, "新租户结果先到", func() bool {
		return !st.busy && len(st.rows) == 1 && st.rows[0].ExternalID == "fast"
	})
	close(s2r)
	time.Sleep(80 * time.Millisecond)
	if len(st.rows) != 1 || st.rows[0].ExternalID != "fast" {
		t.Fatalf("旧租户响应覆盖了新租户结果：rows=%+v", st.rows)
	}
	if st.err != "" {
		t.Fatalf("不该报错：%s", st.err)
	}
}

// TestCosOrderSearchErrorStateUI 报错态渲染：不显示误导的「合计 N 条 / 没有匹配的订单」
// （创始人截图：合计 10107 条 + 没有匹配的订单 = 旧 total 残留），中文人话 + 重试按钮；
// 有旧行时保留展示并标注「上次结果」。
func TestCosOrderSearchErrorStateUI(t *testing.T) {
	a := &App{}
	s := &cosPanel{prefix: "cosm-"}
	p := themeLightForTest()
	st := &cosOrderListState{limit: 20}
	st.err = "Get \"http://127.0.0.1:8010/v1/tenants/T/x\": malformed HTTP response \"\\x00\\x00\""
	st.total, st.filteredTotal = 10107, 10107

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Children(func() { a.cosOrderRowsView(c, s, p, st, "orders-tab", true) })
	}, 920, 700)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "服务暂时繁忙，请稍后重试") {
		t.Fatalf("错误应显示中文人话：%q", texts)
	}
	if !strings.Contains(texts, "重试") {
		t.Fatalf("报错态应有重试按钮：%q", texts)
	}
	for _, misleading := range []string{"没有匹配的订单", "合计 10107"} {
		if strings.Contains(texts, misleading) {
			t.Fatalf("报错且无结果时不该显示 %q：%q", misleading, texts)
		}
	}

	// 有旧行（翻页失败场景）：保留展示 + 合计标注「上次结果」。
	st.rows = []cosOrderRow{{ExternalID: "10867", Customer: "武圣羊汤 / 学清路店", Goods: "【武圣羊汤】", FulfillmentStatus: "PENDING"}}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"上次结果", "武圣羊汤", "重试", "服务暂时繁忙，请稍后重试"} {
		if !strings.Contains(texts, want) {
			t.Errorf("有旧行报错态缺 %q：%q", want, texts)
		}
	}

	// 空态回显搜索词（查不到时用户知道自己搜了什么）。
	st.err = ""
	st.rows = nil
	st.q, st.status = "羊汤 武圣", "PENDING"
	st.filteredTotal, st.total = 0, 10107
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"没有匹配的订单", "搜索：羊汤 武圣", "状态：待处理"} {
		if !strings.Contains(texts, want) {
			t.Errorf("空态回显缺 %q：%q", want, texts)
		}
	}
}
