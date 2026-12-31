package app

// 2026-12-31 无人车财务对账「单号查询」（只读）：
//   - 接既有后端 POST /reconcile/order-query（任务号/订单号 → 承诺台账/当日平台行程/当前差异）；
//   - 只读：不执行返回的 actions，不调用任何写接口；
//   - 结果只在同一租户 + 当前输入下展示；清空/切业务日/切租户后旧响应作废。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCosReconcileOrderQueryForPostsOnlyReadQuery(t *testing.T) {
	var gotMethod, gotURI, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotURI = r.Method, r.URL.RequestURI()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"q":"OP-48645029","day":"2026-12-31","found":true,"summary":"已入账：已完成 ¥88.00；金额一致 → 无需操作。",
			"attention":false,"operation":"none","actions":[],
			"ledger":{"found":true,"commitment_id":"C-1","order_id":"OP-48645029","external_task_no":"OP-48645029",
				"amount_cents":8800,"status":"fulfilled","status_label":"已完成","title":"无人车订单",
				"origin_code":"A","dest_code":"B","created_by":"U1","closed_at":null},
			"platform":{"found":true,"task_no":"OP-48645029","status":"completed","status_label":"已完成",
				"amount_cents":8800,"billing":1,"billable":true,"billing_label":"计费","task_kind":"有货单",
				"plate_no":"鲁B12345","origin":"A","dest":"B","completed_at":"2026-12-31T10:00:00+08:00"},
			"diff":null,"review":null,"platform_error":"","read_only":true}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	resp, err := c.cosReconcileOrderQueryFor("TEN-U", " OP-48645029 ", "2026-12-31")
	if err != nil {
		t.Fatalf("cosReconcileOrderQueryFor: %v", err)
	}
	if gotMethod != "POST" || gotURI != "/v1/tenants/TEN-U/reconcile/order-query" {
		t.Fatalf("method/uri = %s %s", gotMethod, gotURI)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(gotBody), &body); err != nil {
		t.Fatalf("request body: %v (%s)", err, gotBody)
	}
	if body["q"] != "OP-48645029" || body["day"] != "2026-12-31" {
		t.Fatalf("request body = %v", body)
	}
	if len(body) != 2 {
		t.Fatalf("只应发 q/day 两个字段，got %v", body)
	}
	if resp.Q != "OP-48645029" || resp.Day != "2026-12-31" || !resp.Found || !resp.ReadOnly {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.Ledger == nil || !resp.Ledger.Found || resp.Ledger.AmountCents != 8800 || resp.Ledger.StatusLabel != "已完成" {
		t.Fatalf("ledger = %+v", resp.Ledger)
	}
	if resp.Platform == nil || !resp.Platform.Found || resp.Platform.AmountCents == nil || *resp.Platform.AmountCents != 8800 ||
		resp.Platform.PlateNo != "鲁B12345" || resp.Platform.BillingLabel != "计费" {
		t.Fatalf("platform = %+v", resp.Platform)
	}
	// 未选业务日时不发送 day：交给后端取最新对账报告日（否则今天）。
	if _, err := c.cosReconcileOrderQueryFor("TEN-U", "OP-1", "  "); err != nil {
		t.Fatalf("query without day: %v", err)
	}
	body = nil
	if err := json.Unmarshal([]byte(gotBody), &body); err != nil {
		t.Fatalf("request body(no day): %v", err)
	}
	if _, ok := body["day"]; ok {
		t.Fatalf("未选业务日时不应发送 day: %v", body)
	}
	// 空输入/空租户在本地拒绝，不发请求。
	gotURI = ""
	if _, err := c.cosReconcileOrderQueryFor("TEN-U", "   ", ""); err == nil {
		t.Fatal("空单号应报错")
	}
	if _, err := c.cosReconcileOrderQueryFor("", "OP-1", ""); err == nil {
		t.Fatal("空租户应报错")
	}
	if gotURI != "" {
		t.Fatalf("空输入不应发请求，got URI %q", gotURI)
	}
}

func TestCosReconcileOrderQueryForSurfacesBackendDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"detail":"请输入任务号/订单号，例如 OP-48645029。","title":"请输入单号"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-U"}
	_, err := c.cosReconcileOrderQueryFor("TEN-U", "OP-X", "")
	if err == nil || !strings.Contains(err.Error(), "请输入任务号/订单号") {
		t.Fatalf("422 应带后端人话提示，got %v", err)
	}
}

func TestCosReconcileOrderQueryTextHelpers(t *testing.T) {
	if got := cosReconcileDiffKindLabel("unmanned_missing_in_os"); got != "无人车平台有单、台账没有（漏单）" {
		t.Errorf("unmanned_missing_in_os label = %q", got)
	}
	if got := cosReconcileDiffKindLabel("missing_in_os"); got != "台账缺少这一单（漏单）" {
		t.Errorf("missing_in_os label = %q", got)
	}
	if got := cosReconcileDiffKindLabel("future_kind"); got != "当前对账差异" {
		t.Errorf("未知差异类型应给人话兜底，got %q", got)
	}
	if got := cosReconcileOrderAmountText(nil); got != "金额未提供" {
		t.Errorf("nil amount = %q", got)
	}
	zero := 0
	if got := cosReconcileOrderAmountText(&zero); got != "¥0.00" {
		t.Errorf("zero amount = %q", got)
	}
	if got := cosReconcileOrderQueryLedgerText(nil); got != "" {
		t.Errorf("nil ledger = %q", got)
	}
	ledger := cosReconcileOrderQueryLedgerText(&cosReconcileOrderQueryLedger{
		Found: true, OrderID: "OP-1", ExternalTaskNo: "EXT-1", AmountCents: 8800, StatusLabel: "已完成",
		Title: "无人车订单", OriginCode: "A", DestCode: "B", CreatedBy: "U1",
	})
	for _, want := range []string{"状态 已完成", "金额 ¥88.00", "单号 OP-1", "外部任务号 EXT-1", "标题 无人车订单", "行程 A → B", "创建人 U1"} {
		if !strings.Contains(ledger, want) {
			t.Errorf("ledger text missing %q: %q", want, ledger)
		}
	}
	if got := cosReconcileOrderQueryPlatformText(nil); got != "" {
		t.Errorf("nil platform = %q", got)
	}
	platform := cosReconcileOrderQueryPlatformText(&cosReconcileOrderQueryPlatform{
		Found: true, StatusLabel: "已完成", AmountCents: nil, BillingLabel: "计费", TaskKind: "有货单",
		PlateNo: "鲁B1", Origin: "A", Dest: "B", CompletedAt: "2026-12-31T10:00:00+08:00",
	})
	for _, want := range []string{"状态 已完成", "金额未提供", "计费", "有货单", "车牌 鲁B1", "A → B", "完成时间"} {
		if !strings.Contains(platform, want) {
			t.Errorf("platform text missing %q: %q", want, platform)
		}
	}
	if strings.Contains(platform, "金额 金额未提供") {
		t.Errorf("platform text amount should not duplicate 金额: %q", platform)
	}
	diff := cosReconcileOrderQueryDiffText(&cosReconcileOrderQueryDiff{Kind: "unmanned_missing_in_os", OrderID: "OP-9", AmountCents: &zero})
	for _, want := range []string{"无人车平台有单、台账没有（漏单）", "单号 OP-9", "金额 ¥0.00"} {
		if !strings.Contains(diff, want) {
			t.Errorf("diff text missing %q: %q", want, diff)
		}
	}
	if strings.Contains(diff, "unmanned_missing_in_os") {
		t.Errorf("diff text should not leak raw kind: %q", diff)
	}
	if got := cosReconcileOrderQueryDiffText(nil); got != "" {
		t.Errorf("nil diff = %q", got)
	}
}

func cosSearchReconcileTestData() *cosReconcileData {
	return &cosReconcileData{
		Platform: &cosPlatformCompareResp{Compare: cosPlatformCompare{Day: "2026-12-31", PlatformDone: 1, SystemDone: 1, Matched: 1}},
		Ops:      &cosOpsCompareResp{GeneratedAt: "2026-12-31T01:00:00Z", Days: []cosReconDay{}, DayBasis: "Asia/Shanghai"},
	}
}

func TestCosReconcileOrderQueryFetchAndRender(t *testing.T) {
	var gotQ string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reconcile/order-query") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotQ, _ = body["q"].(string)
			fmt.Fprint(w, `{"q":"OP-48645029","day":"2026-12-31","found":true,"attention":true,"operation":"manual_review",
				"summary":"当前对账报告里还有这单差异：无人车平台有行程、我们台账没有。请选择操作方式：",
				"actions":[{"id":"supplement","label":"认可补单","description":"按平台金额补录这一趟（生成单条审批并立即通过；不写平台，不伪造源数据）","requires_reason":true,"day":"2026-12-31","kind":"unmanned_missing_in_os","order_id":"OP-48645029"},
					{"id":"waive","label":"放弃（无需补录）","description":"从待处理差异收起","requires_reason":true}],
				"ledger":{"found":true,"commitment_id":"C-1","order_id":"OP-48645029","external_task_no":"OP-48645029","amount_cents":8800,
					"status":"fulfilled","status_label":"已完成","title":"无人车订单","origin_code":"A","dest_code":"B","created_by":"U1","closed_at":null},
				"platform":{"found":true,"task_no":"OP-48645029","status":"completed","status_label":"已完成","amount_cents":8800,"billing":1,
					"billable":true,"billing_label":"计费","task_kind":"有货单","plate_no":"鲁B12345","origin":"A","dest":"B","completed_at":"2026-12-31T10:00:00+08:00"},
				"diff":{"kind":"unmanned_missing_in_os","order_id":"OP-48645029","amount_cents":8800},
				"review":null,"platform_error":"","read_only":true}`)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	old := cosreconcileSt
	st := &cosreconcileState{
		tenant: "TEN-X", orderQ: "OP-48645029", data: cosSearchReconcileTestData(),
		day: cosListFilterState{DatePreset: cosDatePresetToday, DateFrom: cosOpsToday(), DateTo: cosOpsToday()},
	}
	st.fetchedDay = st.day.cosListFilterDay()
	cosreconcileSt = st
	t.Cleanup(func() { cosreconcileSt = old })
	cosListTextPrev = map[*string]string{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	a := &App{}
	a.cosReconcileOrderQuery(panel)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (st.orderBusy || st.orderResp == nil) {
		time.Sleep(10 * time.Millisecond)
	}
	if st.orderBusy || st.orderResp == nil {
		t.Fatalf("查询未完成: busy=%v err=%q resp=%+v", st.orderBusy, st.orderErr, st.orderResp)
	}
	if gotQ != "OP-48645029" {
		t.Fatalf("后端收到 q = %q", gotQ)
	}
	if st.orderForTenant != "TEN-X" {
		t.Fatalf("orderForTenant = %q", st.orderForTenant)
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1500).Children(func() {
			a.cosreconcileContent(c, panel, themeLightForTest())
		})
	}, 1120, 1520)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"单号查询（只读）",
		"输入任务号 / 订单号，只读核对承诺台账、当日平台行程与当前对账差异；不会改账或自动执行处置。",
		"查询「OP-48645029」· 业务日 2026-12-31",
		"需关注",
		"当前对账报告里还有这单差异：无人车平台有行程、我们台账没有。请选择操作方式：",
		"承诺台账：状态 已完成 · 金额 ¥88.00 · 单号 OP-48645029 · 标题 无人车订单 · 行程 A → B · 创建人 U1",
		"平台行程：状态 已完成 · 金额 ¥88.00 · 计费 · 有货单 · 车牌 鲁B12345 · A → B · 完成时间",
		"当前对账差异：无人车平台有单、台账没有（漏单） · 单号 OP-48645029 · 金额 ¥88.00",
		"参考处理方式（仅查询，不会自动执行；需处理请到对应差异/处置流程）：",
		"· 认可补单：按平台金额补录这一趟",
		"范围：单号精确匹配",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("单号查询渲染缺少 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"unmanned_missing_in_os", "payload_model", `"q":`} {
		if strings.Contains(texts, gone) {
			t.Errorf("主视图不应裸露技术原文 %q\n%s", gone, texts)
		}
	}
	// 清空：输入、结果、错误一起清掉。
	if err := tt.Click("清空"); err != nil {
		t.Fatalf("click 清空: %v", err)
	}
	tt.Frame()
	if st.orderQ != "" || st.orderResp != nil || st.orderErr != "" || st.orderForTenant != "" {
		t.Fatalf("清空后应复位: q=%q resp=%+v err=%q forTenant=%q", st.orderQ, st.orderResp, st.orderErr, st.orderForTenant)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "承诺台账：") || strings.Contains(texts, "查询「OP-48645029」") {
		t.Errorf("清空后不应保留旧结果\n%s", texts)
	}
	// 空输入提交给明确提示，不发请求。
	a.cosReconcileOrderQuery(panel)
	if st.orderErr == "" {
		t.Fatal("空输入应给明确提示")
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "请输入任务号/订单号") {
		t.Errorf("空输入提示缺失\n%s", texts)
	}
}

func TestCosReconcileOrderQueryStaleResponseDropped(t *testing.T) {
	release := make(chan struct{})
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"q":"OP-STALE","day":"2026-12-31","found":true,"summary":"旧响应","read_only":true}`)
		close(done)
	}))
	defer srv.Close()
	old := cosreconcileSt
	st := &cosreconcileState{tenant: "TEN-X", orderQ: "OP-STALE"}
	cosreconcileSt = st
	t.Cleanup(func() { cosreconcileSt = old })
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X", base: srv.URL, hc: srv.Client()}, prefix: "cosm-"}
	(&App{}).cosReconcileOrderQuery(panel)
	if !st.orderBusy {
		t.Fatal("查询发起后应处于 busy")
	}
	// 模拟用户清空/切业务日/切租户：旧响应到达时 seq 已变，不得回填结果。
	st.orderQ, st.orderErr, st.orderResp, st.orderForTenant, st.orderBusy = "", "", nil, "", false
	st.orderSeq++
	close(release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stale 请求未完成")
	}
	time.Sleep(80 * time.Millisecond)
	if st.orderResp != nil || st.orderForTenant != "" || st.orderErr != "" {
		t.Fatalf("过期响应不应回填: resp=%+v forTenant=%q err=%q", st.orderResp, st.orderForTenant, st.orderErr)
	}
	if st.orderBusy {
		t.Fatal("过期响应不应把新状态改回 busy")
	}
}
