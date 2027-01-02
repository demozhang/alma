package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosWLReadbackTestPreview(hash string) *cosWLReadbackPreview {
	return &cosWLReadbackPreview{
		OK:           true,
		GeneratedAt:  "2027-01-01T06:00:00Z",
		PluginID:     "shengbao-waylink",
		SnapshotHash: hash,
		MaxBatch:     2,
		Counts: cosWLReadbackCounts{
			ManualOpen: 5, StillHit: 2, StaleManual: 3, Eligible: 3, Ineligible: 1,
			ByRule: map[string]int{"R8": 2, "R3": 1},
		},
		Eligible: []cosWLReadbackItem{
			{WorkflowInstanceID: "SWF-A", RuleID: "R3", RuleTitle: "仓库未发货", ObjectID: "10677", CurrentStep: "warehouse_chase", CurrentStepName: "仓库催发货", CloseReasonLabel: "仓库已发货回读", LedgerItemID: "WI-1", Order: map[string]any{"order_no": "DP-1", "customer": "客户甲", "fulfillment_status": "CANCELLED"}},
			{WorkflowInstanceID: "SWF-B", RuleID: "R7", RuleTitle: "工厂未按期发货", ObjectID: "10659", CurrentStep: "supply_followup", CurrentStepName: "供应经理跟进工厂", CloseReasonLabel: "工厂回读已解决", LedgerItemID: "WI-2", Order: map[string]any{"order_no": "DP-2", "customer": "客户乙", "fulfillment_status": "SIGNED"}},
			{WorkflowInstanceID: "SWF-C", RuleID: "R8", RuleTitle: "父子单状态不一致", ObjectID: "10865", CurrentStep: "ops_check_parent", CurrentStepName: "运营核对父子单", CloseReasonLabel: "父子单状态已一致", LedgerItemID: "WI-3", Order: map[string]any{"order_no": "DP-3", "customer": "客户丙", "fulfillment_status": "SIGNED"}},
		},
		Ineligible: []cosWLReadbackItem{
			{WorkflowInstanceID: "SWF-X", RuleID: "R8", ObjectID: "10001", Reason: "ledger_mode_off", ReasonLabel: "工作账本未启用 enforce 模式"},
		},
		Notice: "仅处理盛包流程人工验收事项；系统不会自动通过人工验收。",
	}
}

func cosWLReadbackTestReset(t *testing.T) {
	t.Helper()
	oldRB, oldWL := cosWLReadbackSt, cosWLSt
	cosWLReadbackSt = nil
	t.Cleanup(func() {
		cosWLReadbackSt, cosWLSt = oldRB, oldWL
	})
}

func cosWLReadbackWait(t *testing.T, tt *ui.Tester, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if tt != nil {
			tt.Frame()
		}
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

func TestCosWLReadbackClients(t *testing.T) {
	var paths []string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tenants/TEN-X/work-ledger/stale-readback/preview":
			if r.URL.Query().Get("plugin_id") != "shengbao-waylink" {
				t.Errorf("plugin_id 查询参数错误：%q", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(cosWLReadbackTestPreview("hash-client"))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tenants/TEN-X/work-ledger/stale-readback/apply":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			fmt.Fprint(w, `{"ok":true,"actor":"u-owner","note":"已核对","batch_event_id":"EVT-B1","counts":{"requested":2,"ok":2,"skipped":0,"error":0},"results":[{"workflow_instance_id":"SWF-A","rule_id":"R3","object_id":"10677","status":"ok","message":"源端回读核销完成","ledger_item_id":"WI-1","result_id":"RES-1","acceptance_id":"ACC-1","delivery_ids":["DEL-1"],"event_id":"EVT-1"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	pv, err := c.cosWLReadbackPreviewFor("TEN-X", "shengbao-waylink")
	if err != nil {
		t.Fatal(err)
	}
	if pv.SnapshotHash != "hash-client" || pv.MaxBatch != 2 || len(pv.Eligible) != 3 || pv.Counts.ByRule["R3"] != 1 {
		t.Fatalf("preview 解析错误：%+v", pv)
	}
	if pv.Eligible[0].Order["customer"] != "客户甲" || cosWLReadbackOrderField(pv.Eligible[0].Order, "customer") != "客户甲" {
		t.Fatalf("order snapshot 解析错误：%+v", pv.Eligible[0].Order)
	}
	reqBody := cosWLReadbackApplyBody(pv, []string{"SWF-A", "SWF-B"}, "  已核对源端状态  ", true)
	out, err := c.cosWLReadbackApplyFor("TEN-X", reqBody)
	if err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.BatchEventID != "EVT-B1" || out.Counts.OK != 2 || len(out.Results) != 1 || out.Results[0].AcceptanceID != "ACC-1" || out.Results[0].Status != "ok" {
		t.Fatalf("apply 响应解析错误：%+v", out)
	}
	if len(paths) != 2 || paths[0] != "GET /v1/tenants/TEN-X/work-ledger/stale-readback/preview?plugin_id=shengbao-waylink" || paths[1] != "POST /v1/tenants/TEN-X/work-ledger/stale-readback/apply" {
		t.Fatalf("请求路径错误：%v", paths)
	}
	if body["confirm"] != true || body["snapshot_hash"] != "hash-client" || body["note"] != "已核对源端状态" {
		t.Fatalf("apply 请求体错误：%+v", body)
	}
	ids, _ := body["workflow_ids"].([]any)
	if len(ids) != 2 || ids[0] != "SWF-A" || ids[1] != "SWF-B" {
		t.Fatalf("workflow_ids 错误：%+v", body["workflow_ids"])
	}
}

func TestCosWLReadbackSelectionAndValidation(t *testing.T) {
	pv := cosWLReadbackTestPreview("h1")
	sel := cosWLReadbackDefaultSelection(pv)
	if len(sel) != 2 || !sel["SWF-A"] || !sel["SWF-B"] || sel["SWF-C"] {
		t.Fatalf("默认选择应只取前 max_batch=2 条：%v", sel)
	}
	if ids := cosWLReadbackSelectedIDs(pv, map[string]bool{"SWF-C": true, "SWF-A": true}); len(ids) != 2 || ids[0] != "SWF-A" || ids[1] != "SWF-C" {
		t.Fatalf("已选流程应按预览顺序稳定输出：%v", ids)
	}
	if ids := cosWLReadbackSelectedIDs(pv, map[string]bool{"SWF-X": true}); len(ids) != 0 {
		t.Fatalf("不在 eligible 的流程不应被提交：%v", ids)
	}
	if msg := cosWLReadbackValidate(pv, nil, true, "已核对"); !strings.Contains(msg, "至少选择 1 条") {
		t.Fatalf("空选校验错误：%q", msg)
	}
	if msg := cosWLReadbackValidate(pv, map[string]bool{"SWF-A": true, "SWF-B": true, "SWF-C": true}, true, "已核对"); !strings.Contains(msg, "最多确认 2 条") {
		t.Fatalf("超上限校验错误：%q", msg)
	}
	if msg := cosWLReadbackValidate(pv, sel, false, "已核对"); !strings.Contains(msg, "勾选「本人确认」") {
		t.Fatalf("未勾选确认校验错误：%q", msg)
	}
	if msg := cosWLReadbackValidate(pv, sel, true, "  "); !strings.Contains(msg, "填写确认说明") {
		t.Fatalf("空说明校验错误：%q", msg)
	}
	if msg := cosWLReadbackValidate(pv, sel, true, strings.Repeat("字", 501)); !strings.Contains(msg, "500 字") {
		t.Fatalf("超长说明校验错误：%q", msg)
	}
	if msg := cosWLReadbackValidate(pv, sel, true, "已核对平台状态"); msg != "" {
		t.Fatalf("合法输入不应报错：%q", msg)
	}
	// 规则计数顺序 R3/R7/R8（按数字而不是字典序 R7/R8 与 R3 混排）。
	pv.Counts.ByRule = map[string]int{"R8": 2, "R10": 1, "R3": 1}
	br := cosWLReadbackRuleBreakdown(pv)
	if len(br) != 3 || br[0].RuleID != "R3" || br[1].RuleID != "R8" || br[2].RuleID != "R10" {
		t.Fatalf("规则顺序错误：%+v", br)
	}
	if got := cosWLReadbackIneligibleSummary(pv); !strings.Contains(got, "工作账本还没开启自动核对") {
		t.Fatalf("不可办理原因摘要错误：%q", got)
	}
	if got := cosWLReadbackItemTitle(pv.Eligible[1]); !strings.Contains(got, "工厂未按期发货") || !strings.Contains(got, "10659") || !strings.Contains(got, "DP-2") {
		t.Fatalf("条目标题错误：%q", got)
	}
	if got := cosWLReadbackItemBasis(pv.Eligible[1]); !strings.Contains(got, "规则 R7") || !strings.Contains(got, "平台订单状态 已签收") || !strings.Contains(got, "完成依据 工厂问题已解决") {
		t.Fatalf("条目依据未自然语言化：%q", got)
	}
	note := "已核对源端订单状态与不命中情况"
	body := cosWLReadbackApplyBody(pv, []string{"SWF-A"}, "  "+note+"  ", true)
	if body["confirm"] != true || body["snapshot_hash"] != "h1" || body["note"] != note {
		t.Fatalf("apply body 错误：%+v", body)
	}
	// 错误文案映射：快照变化 / 权限 / 人工确认人均给出可执行提示。
	if got := cosWLReadbackApplyErrorText(cosErrf(409, "预览后源端或流程/账本状态已变化，请重新预览并核对后再确认；本次未写入任何数据。")); !strings.Contains(got, "平台或流程状态已变化") || !strings.Contains(got, "请重新核对") {
		t.Fatalf("快照变化文案错误：%q", got)
	}
	if got := cosWLReadbackApplyErrorText(cosErrf(403, "只有租户 owner 或 ops 可以确认源端回读核销。")); !strings.Contains(got, "所有者或运营") {
		t.Fatalf("权限文案错误：%q", got)
	}
	if got := cosWLReadbackResultHeadline(&cosWLReadbackApplyResp{Counts: struct {
		Requested     int            `json:"requested"`
		OK            int            `json:"ok"`
		Skipped       int            `json:"skipped"`
		Error         int            `json:"error"`
		ByRule        map[string]int `json:"by_rule"`
		ByRuleSkipped map[string]int `json:"by_rule_skipped"`
	}{Requested: 2, OK: 1, Error: 1}}); !strings.Contains(got, "失败条目已撤回") {
		t.Fatalf("结果标题错误：%q", got)
	}
}

func TestCosWLReadbackRoleGateAndEntry(t *testing.T) {
	cosWLReadbackTestReset(t)
	for _, tc := range []struct {
		role string
		want bool
	}{
		{"owner", true}, {"ops", true}, {"OPS", true}, {"viewer", false}, {"platform", false}, {"", false},
	} {
		s := &cosPanel{client: &cosClient{role: tc.role}}
		if got := cosWLReadbackVisible(s); got != tc.want {
			t.Errorf("role=%q visible=%v want %v", tc.role, got, tc.want)
		}
	}
	if cosWLReadbackVisible(nil) || cosWLReadbackVisible(&cosPanel{}) {
		t.Fatal("无 client 不应显示回读核销入口")
	}

	a := &App{}
	p := themeLightForTest()
	st := &cosWLState{tenant: "TEN-X", view: "all", status: "active"}
	ops := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "ops"}, prefix: "cosm-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(700).Children(func() {
			a.cosWLListView(c, ops, p, st, false)
		})
	}, 1020, 720)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "核对并完成") {
		t.Fatalf("ops 工作账本页应显示回读核销入口：%v", tt.Texts())
	}
	viewer := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "viewer"}, prefix: "cosm-"}
	st2 := &cosWLState{tenant: "TEN-X", view: "all", status: "active"}
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(700).Children(func() {
			a.cosWLListView(c, viewer, p, st2, false)
		})
	}, 1020, 720)
	tt2.Frame()
	if strings.Contains(strings.Join(tt2.Texts(), "\n"), "核对并完成") {
		t.Fatalf("viewer 不应看到回读核销入口：%v", tt2.Texts())
	}
}

func TestCosWLReadbackOverlayPreviewApplyFlow(t *testing.T) {
	cosWLReadbackTestReset(t)
	pv := cosWLReadbackTestPreview("hash-1")
	applyCh := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/stale-readback/preview") {
			_ = json.NewEncoder(w).Encode(pv)
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stale-readback/apply") {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			applyCh <- body
			fmt.Fprint(w, `{"ok":true,"actor":"u-owner","note":"已核对","batch_event_id":"EVT-B1","counts":{"requested":2,"ok":2,"skipped":0,"error":0},"results":[{"workflow_instance_id":"SWF-A","rule_id":"R3","object_id":"10677","status":"ok","message":"源端回读核销完成","ledger_item_id":"WI-1","acceptance_id":"ACC-1","event_id":"EVT-1"},{"workflow_instance_id":"SWF-B","rule_id":"R7","object_id":"10659","status":"ok","message":"源端回读核销完成","ledger_item_id":"WI-2","acceptance_id":"ACC-2","event_id":"EVT-2"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}, prefix: "cosm-"}
	a := &App{}
	st := cosWLReadbackGetState()
	st.Open, st.Tenant = true, "TEN-X"
	st.Preview = pv
	st.Sel = cosWLReadbackDefaultSelection(pv)
	st.Note = "  已核对源端订单状态与不命中情况  "
	doneCalled := false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(980).Height(820).Children(func() {
			a.cosWLReadbackOverlay(c, panel, themeLightForTest(), func() { doneCalled = true })
		})
	}, 1000, 840)
	tt.Frame()
	texts := func() string { return strings.Join(tt.Texts(), "\n") }
	for _, want := range []string{"核对后确认完成", "仅所有者或运营本人确认", "可确认完成", "按规则：仓库未发货 1 条 · 父子单状态不一致 2 条", "已选 2 / 可确认完成 3 条（单次最多 2 条）", "SWF-A", "仓库未发货 · 订单 10677（订单号 DP-1）", "平台订单状态 已取消", "工作账本 WI-1", "暂不能处理", "工作账本还没开启自动核对"} {
		if !strings.Contains(texts(), want) {
			t.Fatalf("预览弹窗缺少 %q\n%s", want, texts())
		}
	}
	for _, banned := range []string{"人工回读核销", "回读核销", "源端", "可核销", "暂不可办理", "enforce", "仅处理盛包流程人工验收事项"} {
		if strings.Contains(texts(), banned) {
			t.Fatalf("预览弹窗不应出现技术话术 %q\n%s", banned, texts())
		}
	}
	if err := tt.Click("取消全选"); err != nil {
		t.Fatalf("click 取消全选: %v", err)
	}
	tt.Frame()
	if len(st.Sel) != 0 || !strings.Contains(texts(), "已选 0 / 可确认完成 3 条") {
		t.Fatalf("取消全选后状态错误 sel=%v\n%s", st.Sel, texts())
	}
	for i, id := range []string{"SWF-A", "SWF-B"} {
		if err := tt.Click("选择 " + id); err != nil {
			t.Fatalf("click 选择 %s: %v", id, err)
		}
		tt.Frame()
		if len(st.Sel) != i+1 {
			t.Fatalf("点选 %s 后应已选 %d 条，实际 %v", id, i+1, st.Sel)
		}
	}
	if err := tt.Click("选择 SWF-C"); err != nil {
		t.Fatalf("click 选择 SWF-C: %v", err)
	}
	tt.Frame()
	if len(st.Sel) != 2 || st.Sel["SWF-C"] {
		t.Fatalf("超过单次上限不应再勾选：%v", st.Sel)
	}
	// 未填确认勾选直接提交：必须被前端拦住，不发请求。
	if err := tt.Click("确认完成"); err != nil {
		t.Fatalf("click 确认完成（未确认）: %v", err)
	}
	tt.Frame()
	if !strings.Contains(texts(), "请先勾选「本人确认」") {
		t.Fatalf("未勾选本人确认应显示校验提示：\n%s", texts())
	}
	select {
	case b := <-applyCh:
		t.Fatalf("未勾选确认时不应提交，收到请求：%+v", b)
	default:
	}
	if err := tt.Click("本人确认"); err != nil {
		t.Fatalf("click 本人确认: %v", err)
	}
	tt.Frame()
	if !st.Confirm {
		t.Fatalf("点击后应勾选本人确认：\n%s", texts())
	}
	if err := tt.Click("确认完成"); err != nil {
		t.Fatalf("click 确认完成: %v", err)
	}
	tt.Frame()
	cosWLReadbackWait(t, tt, func() bool { return st.Result != nil || st.Err != "" }, "处理结果返回")
	if st.Err != "" {
		t.Fatalf("回读核销不应失败：%s", st.Err)
	}
	var body map[string]any
	select {
	case body = <-applyCh:
	case <-time.After(time.Second):
		t.Fatal("未收到 apply 请求")
	}
	if body["confirm"] != true || body["snapshot_hash"] != "hash-1" || body["note"] != "已核对源端订单状态与不命中情况" {
		t.Fatalf("apply 请求体错误：%+v", body)
	}
	ids, _ := body["workflow_ids"].([]any)
	if len(ids) != 2 || ids[0] != "SWF-A" || ids[1] != "SWF-B" {
		t.Fatalf("apply workflow_ids 错误：%+v", body["workflow_ids"])
	}
	if !doneCalled {
		t.Fatal("成功后应触发页面刷新回调")
	}
	if !st.Done || st.Result == nil || st.Result.Counts.OK != 2 || st.Confirm || st.Note != "" {
		t.Fatalf("成功状态错误：%+v", st)
	}
	tt.Frame()
	for _, want := range []string{"本批已完成", "提交 2 条 · 成功 2 · 跳过 0 · 失败 0", "确认人 u-owner", "操作记录编号 EVT-B1", "已完成", "工厂未按期发货 · 订单 10659", "确认记录 ACC-2"} {
		if !strings.Contains(texts(), want) {
			t.Fatalf("结果视图缺少 %q\n%s", want, texts())
		}
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("click 完成: %v", err)
	}
	tt.Frame()
	if st.Open {
		t.Fatal("点击完成后弹窗应关闭")
	}
}

// 窄屏（900×800）结果页：底部“重新预览/完成”必须固定在滚动区外，
// 不能随结果列表一起被滚出视口，否则用户确认完无法关闭弹窗。
func TestCosWLReadbackResultFooterStaysVisibleOnNarrowViewport(t *testing.T) {
	cosWLReadbackTestReset(t)
	pv := cosWLReadbackTestPreview("hash-narrow")
	st := cosWLReadbackGetState()
	st.Open, st.Tenant, st.Done = true, "TEN-X", true
	st.Preview = pv
	res := &cosWLReadbackApplyResp{OK: true, Actor: "u-owner", Note: "已核对", BatchEventID: "EVT-B1"}
	res.Counts.Requested, res.Counts.OK = 8, 8
	for i := 0; i < 8; i++ {
		res.Results = append(res.Results, cosWLReadbackResult{
			WorkflowInstanceID: fmt.Sprintf("SWF-%d", i), RuleID: "R8", ObjectID: fmt.Sprintf("1086%d", i),
			Status: "ok", LedgerItemID: fmt.Sprintf("WI-%d", i), AcceptanceID: fmt.Sprintf("ACC-%d", i),
			EventID: fmt.Sprintf("EVT-%d", i),
		})
	}
	st.Result = res
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "ops"}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(800).Children(func() {
			a.cosWLReadbackOverlay(c, panel, themeLightForTest(), nil)
		})
	}, 900, 800)
	tt.Frame()
	for _, label := range []string{"重新核对", "完成"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("结果页缺少按钮 %q\n%s", label, strings.Join(tt.Texts(), "\n"))
		}
		cy := r.Y + r.H/2
		if cy <= 0 || cy >= 800 {
			t.Fatalf("窄屏结果页按钮 %q 中心 y=%v 超出视口（0..800），r=%+v", label, cy, r)
		}
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("窄屏点击完成失败：%v", err)
	}
	tt.Frame()
	if st.Open {
		t.Fatal("窄屏点击完成后弹窗应关闭")
	}
}

func TestCosWLReadbackOverlaySnapshotChangedThenRepreview(t *testing.T) {
	cosWLReadbackTestReset(t)
	pv := cosWLReadbackTestPreview("hash-old")
	pv2 := cosWLReadbackTestPreview("hash-new")
	var failed atomic.Bool
	doneCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/stale-readback/preview") {
			if failed.Load() {
				_ = json.NewEncoder(w).Encode(pv2)
			} else {
				_ = json.NewEncoder(w).Encode(pv)
			}
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stale-readback/apply") {
			failed.Store(true)
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"code":"STALE_READBACK_SNAPSHOT_CHANGED","title":"Preview snapshot changed","detail":"预览后源端或流程/账本状态已变化，请重新预览并核对后再确认；本次未写入任何数据。"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	panel := &cosPanel{client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "owner"}, prefix: "cosm-"}
	a := &App{}
	st := cosWLReadbackGetState()
	st.Open, st.Tenant = true, "TEN-X"
	st.Preview = pv
	st.Sel = map[string]bool{"SWF-A": true}
	st.Note = "已核对"
	st.Confirm = true
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(980).Height(820).Children(func() {
			a.cosWLReadbackOverlay(c, panel, themeLightForTest(), func() { doneCalled = true })
		})
	}, 1000, 840)
	tt.Frame()
	if err := tt.Click("确认完成"); err != nil {
		t.Fatalf("click 确认完成: %v", err)
	}
	tt.Frame()
	cosWLReadbackWait(t, tt, func() bool { return st.Err != "" || st.Result != nil }, "快照冲突返回")
	texts := strings.Join(tt.Texts(), "\n")
	if st.Result != nil || st.Done || doneCalled {
		t.Fatalf("快照冲突不应显示成功或触发刷新：result=%v done=%v doneCalled=%v", st.Result, st.Done, doneCalled)
	}
	if !strings.Contains(st.Err, "平台或流程状态已变化") || !strings.Contains(texts, "请重新核对") {
		t.Fatalf("快照冲突提示错误：err=%q\n%s", st.Err, texts)
	}
	if len(st.Sel) != 1 || !st.Sel["SWF-A"] || st.Note != "已核对" {
		t.Fatalf("快照冲突后应保留勾选与说明供重新核对：sel=%v note=%q", st.Sel, st.Note)
	}
	if err := tt.Click("重新核对"); err != nil {
		t.Fatalf("click 重新核对: %v", err)
	}
	tt.Frame()
	cosWLReadbackWait(t, tt, func() bool { return st.Preview != nil && st.Preview.SnapshotHash == "hash-new" && !st.Loading }, "重新预览完成")
	tt.Frame()
	if st.Err != "" || st.Confirm || len(st.Sel) != 2 || !st.Sel["SWF-A"] || !st.Sel["SWF-B"] {
		t.Fatalf("重新预览后状态应重置：%+v", st)
	}
	if texts2 := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts2, "已选 2 / 可确认完成 3 条") || strings.Contains(texts2, "hash-new") {
		t.Fatalf("重新预览后界面未刷新：\n%s", texts2)
	}
}

func TestCosWLReadbackBoardEntryOwnerOpsAndViewer(t *testing.T) {
	cosWLReadbackTestReset(t)
	old := cosboardSt
	st := &cosboardState{
		tenant: "TEN-X",
		data: &cosBoardResp{
			Total: 1, Counts: map[string]int{"total": 1, "in_progress": 1},
			Instances: []cosBoardInstance{{
				ID: "WF-1", WorkflowName: "订单履约", Status: "in_progress", StatusLabel: "进行中",
				ObjectID: "O1", Owner: "小张", CreatedAt: "2027-01-01T01:00:00Z",
			}},
		},
	}
	st.loaded = 1
	st.fetchedSig = cosBoardFilterSig(st)
	st.expanded, st.adv, st.mention = map[string]bool{}, map[string]*cosboardAdv{}, map[string]*cosboardMention{}
	st.colOff, st.colBusy, st.colErr = map[string]int{}, map[string]bool{}, map[string]string{}
	st.bulkConfirm, st.bulkBusy = map[string]bool{}, map[string]bool{}
	cosboardSt = st
	t.Cleanup(func() { cosboardSt = old })
	for _, tc := range []struct {
		role string
		want bool
	}{
		{"owner", true}, {"ops", true}, {"viewer", false}, {"platform", false},
	} {
		panel := cosB1Panel()
		panel.client.role = tc.role
		a := &App{}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1300).Height(1600).Children(func() {
				a.cosboardContent(c, panel, themeLightForTest())
			})
		}, 1320, 1620)
		tt.Frame()
		got := strings.Contains(strings.Join(tt.Texts(), "\n"), "核对并完成")
		if got != tc.want {
			t.Fatalf("流程页 role=%s 核对并完成入口=%v，期望 %v", tc.role, got, tc.want)
		}
	}
}

func TestCosWLReadbackResultMixedStatuses(t *testing.T) {
	cosWLReadbackTestReset(t)
	okFlag := true
	errFlag := false
	st := cosWLReadbackGetState()
	st.Open, st.Tenant = true, "TEN-X"
	st.Preview = cosWLReadbackTestPreview("hash-mixed")
	st.Sel = map[string]bool{"SWF-A": true}
	st.Done = true
	st.Result = &cosWLReadbackApplyResp{
		OK: false, Actor: "u-ops", Note: "已核对", SnapshotHash: "hash-mixed", BatchEventID: "EVT-B2",
		Results: []cosWLReadbackResult{
			{WorkflowInstanceID: "SWF-A", RuleID: "R3", ObjectID: "10677", Status: "ok", OK: &okFlag,
				LedgerItemID: "WI-1", AcceptanceID: "ACC-1", EventID: "EVT-1"},
			{WorkflowInstanceID: "SWF-B", RuleID: "R7", ObjectID: "10659", Status: "skipped",
				Message: "未执行：源端仍命中"},
			{WorkflowInstanceID: "SWF-C", RuleID: "R8", ObjectID: "10865", Status: "error", OK: &errFlag,
				Code: "WORK_CLOSE_GATE_BLOCKED", Message: "关单闸阻塞：缺少投递凭证"},
		},
	}
	st.Result.Counts.Requested, st.Result.Counts.OK, st.Result.Counts.Skipped, st.Result.Counts.Error = 3, 1, 1, 1
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "ops"}, prefix: "cosm-"}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(980).Height(820).Children(func() {
			a.cosWLReadbackOverlay(c, panel, themeLightForTest(), func() {})
		})
	}, 1000, 840)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"本批部分完成（1 条失败，失败条目已撤回）",
		"提交 3 条 · 成功 1 · 跳过 1 · 失败 1",
		"确认人 u-ops", "操作记录编号 EVT-B2",
		"已完成", "工作账本 WI-1 · 确认记录 ACC-1 · 操作记录 EVT-1",
		"未执行", "未执行：平台仍需继续跟进",
		"失败", "完成条件待解决：缺少交付记录",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("混合结果视图缺少 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "确认说明（必填）") || strings.Contains(texts, "我已知晓并确认") {
		t.Fatalf("结果视图不应保留确认按钮：\n%s", texts)
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("点击完成失败：%v", err)
	}
	tt.Frame()
	if st.Open || st.Result != nil || st.Done {
		t.Fatalf("点击完成后弹窗状态应清空：%+v", st)
	}
}
