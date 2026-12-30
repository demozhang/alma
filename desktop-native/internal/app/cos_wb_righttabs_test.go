package app

// 统一工作台右栏 4 tab（待办 / 看板 / 订单 / 规则）+ 收起/展开 守卫测试（2026-12-30）。
// 原则：只用种子数据/本地 httptest，不连真实后端；断言真实数据/空态/加载态/错误态，不造假。

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosWBRightTestPanel() *cosPanel {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	return &cosPanel{client: c, prefix: "wbrt-"}
}

// cosWBRightTestGlobals 保存/恢复本文件会碰到的包级状态；默认当前租户已有阶段总览数据，
// 避免测试里点「打开订单/看单」触发无关网络请求。
func cosWBRightTestGlobals(t *testing.T) {
	t.Helper()
	oldWorkbench, oldOC, oldRules := cosWorkbenchSt, cosOCSt, cosrulesSt
	oldOrders, oldIA, oldMain := cosordersSt, cosIASt, cosMainSt
	t.Cleanup(func() {
		cosWorkbenchSt, cosOCSt, cosrulesSt = oldWorkbench, oldOC, oldRules
		cosordersSt, cosIASt, cosMainSt = oldOrders, oldIA, oldMain
	})
	cosWorkbenchSt = &cosWorkbenchState{}
	cosOCSt = nil
	cosrulesSt = nil
	cosIASt = nil
	cosMainSt = nil
	cosordersSt = &cosordersState{board: &cosOrdersBoard{TenantID: "TEN-WI"}}
}

func cosWBRightExactTexts(ttTexts []string, want string) bool {
	for _, s := range ttTexts {
		if s == want {
			return true
		}
	}
	return false
}

func cosWBRightSeedBoard() *cosWorkbenchState {
	vs := &cosValueStream{
		Available:  true,
		AsOfLabel:  "16:40",
		Summary:    cosValueStreamSummary{Red: 1, Yellow: 1, Green: 1, Unavailable: 8, OpenUniqueOrders: 2},
		SnapshotID: "SNAP-WB-1",
		Rings: []cosValueStreamRing{
			{
				Ring: "R4", Name: "签收", Connected: true, Status: "红",
				Samples: []cosValueStreamSample{{
					ExternalID: "EXT-9001", OrderNo: "SO-9001", Customer: "客户甲",
					Rules: []cosValueStreamRule{{Rule: "R4", Title: "签收超时", Severity: "error"}},
				}},
			},
			{
				Ring: "R1", Name: "数据同步", Connected: true, Status: "黄",
				Samples: []cosValueStreamSample{{
					ExternalID: "EXT-9002", OrderNo: "SO-9002", Customer: "客户乙",
					Rules: []cosValueStreamRule{{Rule: "R1", Title: "同步延迟", Severity: "warn"}},
				}},
			},
			{
				Ring: "R5", Name: "备货", Connected: true, Status: "绿",
				Samples: []cosValueStreamSample{{
					ExternalID: "EXT-9003", OrderNo: "SO-9003", Customer: "客户丙",
					Rules: []cosValueStreamRule{{Rule: "R5", Title: "备货积压", Severity: "info"}},
				}},
			},
			{Ring: "F-01", Name: "源端同步", Connected: false, Status: "未接入", Missing: "未接入（缺源）"},
		},
	}
	return &cosWorkbenchState{
		tenant: "TEN-WI",
		data:   &cosWorkbenchSnapshot{SnapshotID: "SNAP-WB-1", AsOfLabel: "16:40", ValueStream: vs},
	}
}

func cosWBRightSeedRules() *cosrulesState {
	rules := []cosBusinessRule{
		{ID: "R10", Title: "改期待确认", Owner: "运营经理", ThresholdDays: intPtr(2)},
		{ID: "R4", Title: "签收超时", Owner: "供应经理", ThresholdDays: intPtr(3), ThresholdLabel: "T+3 天"},
	}
	for i := 20; i <= 26; i++ {
		rules = append(rules, cosBusinessRule{ID: fmt.Sprintf("R%d", i), Title: fmt.Sprintf("规则标题%d", i)})
	}
	return &cosrulesState{
		tenant: "TEN-WI",
		data:   &cosBusinessRules{Version: "9", BusinessDay: "2026-12-30", Rules: rules},
	}
}

func cosWBRightSeedOrders(n int) *cosOrderCenterState {
	rows := make([]cosOrderRow, 0, n)
	for i := 1; i <= n; i++ {
		rows = append(rows, cosOrderRow{
			ExternalID:        fmt.Sprintf("EXT-800%d", i),
			OrderNo:           fmt.Sprintf("SO-800%d", i),
			Customer:          fmt.Sprintf("客户%d", i),
			FulfillmentStatus: "PENDING",
			BusinessDate:      "2026-12-30",
			AgeDays:           i,
			RuleHits:          []cosOrderHit{{Rule: "R4", Title: "签收超时", Severity: "error"}},
			RuleCount:         1,
		})
	}
	return &cosOrderCenterState{
		tenant:      "TEN-WI",
		tab:         cosOCTabCenter,
		list:        &cosOrderListState{limit: 20, rows: rows, total: n, filteredTotal: n},
		listStarted: true,
		taskOpen:    map[string]bool{},
	}
}

func TestCosWBRightTabsDefaultTodoAndApprovalNeverFold(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	data := cosWBTestData(8)
	// 待确认卡放到列表最后：右栏必须仍先显示全部审批（永不折），其余最多 5 条。
	card := data.Items[0]
	rest := append([]cosWorkInboxItem{}, data.Items[1:]...)
	data.Items = append(rest, card)
	_, wb := cosWBTestGlobals(t, panel, data)
	wb.showMore = false
	wb.selectedID = "card:CC-1" // 当前事项=待确认卡，验证批准/驳回动作仍在待办 tab 渲染
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if wb.rightTab != "" {
		t.Fatalf("默认右栏 tab = %q，want 空=待办", wb.rightTab)
	}
	for _, label := range []string{"待办", "看板", "订单", "规则"} {
		if !cosWBRightExactTexts(tt.Texts(), label) {
			t.Errorf("右栏 tab 条缺 %q\n%s", label, texts)
		}
	}
	for _, want := range []string{
		"10720 申请改期到 12-31", "显示其余 2 项", "6 / 8 已显示",
		"当前事项", "批准", "驳回", "看订单",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("待办 tab 缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "第8件待确认") {
		t.Errorf("待办 tab 默认不应展开第 8 项\n%s", texts)
	}
	if !cosWBRightExactTexts(tt.Texts(), "收起") {
		t.Errorf("右栏头部应有「收起」\n%s", texts)
	}
}

func TestCosWBRightTabsBoardRealValueStream(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	panel.brief = &cosBrief{} // 点「打开看板」只验证跳转，不触发今日运营拉取
	cosWBTestGlobals(t, panel, cosWBTestData(3))
	cosWorkbenchSt = cosWBRightSeedBoard()
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("看板"); err != nil {
		t.Fatalf("点看板 tab 失败: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	vs := cosWorkbenchSt.data.ValueStream
	for _, want := range []string{
		"数据截至 16:40",
		"红 1 · 黄 1 · 绿 1 · 未接入 8",
		cosValueStreamHeadline(vs),
		"R4", "SO-9001", "签收超时",
		"R1", "SO-9002", "同步延迟",
		"R4 签收", "红", "R1 数据同步", "黄", "样本单：SO-9001",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("看板 tab 缺真实数据 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "SO-9003") {
		t.Errorf("绿环样本不应出现在红/黄环列表\n%s", texts)
	}
	for _, bad := range []string{"标记本步完成", "催办", "批准", "驳回"} {
		if strings.Contains(texts, bad) {
			t.Errorf("看板 tab 不应出现写动作 %q\n%s", bad, texts)
		}
	}
	if !cosWBRightExactTexts(tt.Texts(), "看单") {
		t.Errorf("建议条缺「看单」按钮\n%s", texts)
	}
	// 从建议条「看单」跳到订单中心并带单号（只读跳转）。
	if err := tt.Click("看单"); err != nil {
		t.Fatalf("点看单失败: %v", err)
	}
	if panel.section != cosSecOrders {
		t.Fatalf("看单后 section = %q，want %q", panel.section, cosSecOrders)
	}
	if st := cosOCGetState(); st.list == nil || st.list.q != "EXT-9001" {
		t.Fatalf("看单未带单号进订单中心：list=%+v", st.list)
	}
	// 打开看板 → cosSecBrief。
	tt.Frame()
	if err := tt.Click("打开看板"); err != nil {
		t.Fatalf("点打开看板失败: %v", err)
	}
	if panel.section != cosSecBrief {
		t.Fatalf("打开看板后 section = %q，want %q", panel.section, cosSecBrief)
	}
	// 切回待办 tab：原右栏内容回来。
	if err := tt.Click("待办"); err != nil {
		t.Fatalf("点待办 tab 失败: %v", err)
	}
	tt.Frame()
	back := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(back, "当前事项") || !strings.Contains(back, "现在有 3 件需要你处理") {
		t.Errorf("切回待办应恢复原右栏\n%s", back)
	}
}

func TestCosWBRightTabsBoardStatesTruthful(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	wb.rightTab = cosWBRightTabBoard
	a := &App{}
	// 加载中：不补 0、不造 headline。
	cosWorkbenchSt = &cosWorkbenchState{loading: true}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "看板加载中…") {
		t.Errorf("加载中应如实提示\n%s", texts)
	}
	if strings.Contains(texts, "红 0") || strings.Contains(texts, "今日在单") {
		t.Errorf("加载中不应补 0/编 headline\n%s", texts)
	}
	// 未接入：不展示假计数。
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-WI",
		data: &cosWorkbenchSnapshot{AsOfLabel: "16:40", ValueStream: &cosValueStream{
			Available: false, AsOfLabel: "16:40", Summary: cosValueStreamSummary{Unavailable: 0},
		}},
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "数据截至 16:40") || !strings.Contains(texts, "11 环全部未接入（不造假数）") {
		t.Errorf("未接入应如实提示\n%s", texts)
	}
	if strings.Contains(texts, "红 0 · 黄 0 · 绿 0") {
		t.Errorf("未接入不应展示假计数\n%s", texts)
	}
	// 无 value_stream：如实说暂无数据，不补 0。
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-WI",
		data:   &cosWorkbenchSnapshot{AsOfLabel: "16:40"},
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "价值流看板暂无数据（快照未返回 value_stream，不补 0）") {
		t.Errorf("无数据应如实提示\n%s", texts)
	}
	// 错误：如实提示读取失败。
	cosWorkbenchSt = &cosWorkbenchState{tenant: "TEN-WI", err: "工作台快照拉取失败（HTTP 503）"}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "看板读取失败") || !strings.Contains(texts, "服务暂时不可用") {
		t.Errorf("错误应如实提示\n%s", texts)
	}
}

func TestCosWBRightTabsOrdersSeedAndStates(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	cosOCSt = cosWBRightSeedOrders(10)
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("订单"); err != nil {
		t.Fatalf("点订单 tab 失败: %v", err)
	}
	tt.Frame()
	if wb.rightTab != cosWBRightTabOrders {
		t.Fatalf("rightTab = %q，want orders", wb.rightTab)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"订单摘要", "共 10 个订单", "SO-8001", "客户1", "待处理", "账龄 1 天",
		"SO-8008", "其余 2 单未显示",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("订单 tab 缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "SO-8009") {
		t.Errorf("订单 tab 最多显示 8 行，不应出现第 9 行\n%s", texts)
	}
	if err := tt.Click("打开订单"); err != nil {
		t.Fatalf("点打开订单失败: %v", err)
	}
	if panel.section != cosSecOrders {
		t.Fatalf("打开订单后 section = %q，want %q", panel.section, cosSecOrders)
	}
	// 加载态：不造假订单/不补 0。
	st := cosOCGetState()
	st.list = &cosOrderListState{limit: 20, busy: true}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "订单加载中…") {
		t.Errorf("订单加载中应如实提示\n%s", texts)
	}
	if strings.Contains(texts, "共 0 个订单") || strings.Contains(texts, "没有找到订单") {
		t.Errorf("加载中不应显示假空态/假 0\n%s", texts)
	}
	// 错误态：如实提示，不假数。
	st.list = &cosOrderListState{limit: 20, err: "订单进度拉取失败（HTTP 503）"}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "订单读取失败") || !strings.Contains(texts, "服务暂时不可用") {
		t.Errorf("订单错误应如实提示\n%s", texts)
	}
	if strings.Contains(texts, "SO-8001") {
		t.Errorf("错误态不应显示订单行\n%s", texts)
	}
	if !cosWBRightExactTexts(tt.Texts(), "重试") {
		t.Errorf("订单错误态应有只读重试\n%s", texts)
	}
	// 空态：如实提示当前筛选无结果。
	st.list = &cosOrderListState{limit: 20, total: 0, filteredTotal: 0}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "没有找到订单") {
		t.Errorf("空态应如实提示\n%s", texts)
	}
	if strings.Contains(texts, "SO-800") {
		t.Errorf("空态不应出现假订单\n%s", texts)
	}
}

// 订单 tab 惰性 loader：进入 tab 拉一次既有 order-progress，加载完成后多帧渲染不再重复请求；
// 点行可进入订单中心并选中该单。
func TestCosWBRightTabsOrdersLazyLoaderOnceAndRowJump(t *testing.T) {
	cosWBRightTestGlobals(t)
	var mu sync.Mutex
	orderReqs := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/alerts/order-progress") {
			mu.Lock()
			orderReqs++
			mu.Unlock()
			_, _ = io.WriteString(w, `{"total_orders":2,"filtered_total":2,"limit":20,"offset":0,"business_day":"2026-12-30","orders":[`+
				`{"external_id":"EXT-7001","order_no":"SO-7001","customer":"客户甲","fulfillment_status":"PENDING","business_date":"2026-12-30","age_days":1,"rule_hits":[{"rule":"R4","title":"签收超时","severity":"error"}]},`+
				`{"external_id":"EXT-7002","order_no":"SO-7002","customer":"客户乙","fulfillment_status":"SIGNED","business_date":"2026-12-30","age_days":2}]}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbrt-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	cosWorkbenchSt = &cosWorkbenchState{tenant: "TEN-WI"}
	a := &App{}
	wb.rightTab = cosWBRightTabOrders
	tt := cosWBRenderTester(t, a, panel)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := cosOCGetState()
		if st.list != nil && !st.list.busy && len(st.list.rows) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := cosOCGetState()
	if st.list == nil || len(st.list.rows) != 2 {
		t.Fatalf("订单 loader 未加载种子数据：list=%+v", st.list)
	}
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	mu.Lock()
	gotReqs := orderReqs
	mu.Unlock()
	if gotReqs != 1 {
		t.Errorf("订单 tab 惰性 loader 请求数 = %d，want 1（多帧不重复请求）", gotReqs)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"共 2 个订单", "SO-7001", "客户甲", "待处理", "SO-7002", "已签收"} {
		if !strings.Contains(texts, want) {
			t.Errorf("订单 tab 真实 loader 数据缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("SO-7001"); err != nil {
		t.Fatalf("点订单行失败: %v", err)
	}
	if panel.section != cosSecOrders {
		t.Fatalf("点行后 section = %q，want %q", panel.section, cosSecOrders)
	}
	if st.selectedID != "EXT-7001" {
		t.Fatalf("点行后 selectedID = %q，want EXT-7001", st.selectedID)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st.lc != nil && !st.lcLoading && !st.objLoading && !st.tasksLoading {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCosWBRightTabsRulesSeedAndStates(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	cosrulesSt = cosWBRightSeedRules()
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("规则"); err != nil {
		t.Fatalf("点规则 tab 失败: %v", err)
	}
	tt.Frame()
	if wb.rightTab != cosWBRightTabRules {
		t.Fatalf("rightTab = %q，want rules", wb.rightTab)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"业务规则 9 条 · 业务日 2026-12-30 · v9",
		"R10", "改期待确认", "负责人 运营经理", "阈值 2 天",
		"R4", "签收超时", "负责人 供应经理", "阈值 3 天 · T+3 天",
		"规则标题25", "其余 1 条未显示",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("规则 tab 缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "规则标题26") {
		t.Errorf("规则 tab 最多显示 8 条，不应出现第 9 条\n%s", texts)
	}
	for _, bad := range []string{"启用", "停用", "修改", "保存"} {
		if cosWBRightExactTexts(tt.Texts(), bad) {
			t.Errorf("规则 tab 不应渲染写按钮 %q\n%s", bad, texts)
		}
	}
	if err := tt.Click("打开规则"); err != nil {
		t.Fatalf("点打开规则失败: %v", err)
	}
	if panel.section != cosSecWorkspaceFiles || cosIAGetState().docsTab != "rules" {
		t.Fatalf("打开规则后应进统一壳「资料 · 规则口径」：section=%q docsTab=%q", panel.section, cosIAGetState().docsTab)
	}

	// 加载中：如实提示，不造假规则。
	tt.Frame()
	cosrulesSt = &cosrulesState{tenant: "TEN-WI", fetching: true, loading: true}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "规则加载中…") {
		t.Errorf("规则加载中应如实提示\n%s", texts)
	}
	if strings.Contains(texts, "改期待确认") || strings.Contains(texts, "规则标题25") {
		t.Errorf("加载中不应出现假规则\n%s", texts)
	}
	// 错误：如实提示，不造假规则。
	cosrulesSt = &cosrulesState{tenant: "TEN-WI", err: "业务规则拉取失败（HTTP 503）"}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "服务暂时不可用") {
		t.Errorf("规则错误应如实提示\n%s", texts)
	}
	if strings.Contains(texts, "改期待确认") || strings.Contains(texts, "规则标题25") {
		t.Errorf("错误态不应出现假规则\n%s", texts)
	}
	// 空规则：如实提示。
	cosrulesSt = &cosrulesState{tenant: "TEN-WI", data: &cosBusinessRules{}}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "当前没有可展示的业务规则（接口未返回规则定义）") {
		t.Errorf("空规则应如实提示\n%s", texts)
	}
}

func TestCosWBRightTabsCollapseExpandAndTenantReset(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(8))
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-WI",
		data: &cosWorkbenchSnapshot{AsOfLabel: "16:40", ValueStream: &cosValueStream{
			Available: false, AsOfLabel: "16:40",
		}},
	}
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "当前事项") || !strings.Contains(texts, "显示其余 2 项") {
		t.Fatalf("默认应展开右栏\n%s", texts)
	}
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("点收起失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !wb.rightCollapsed {
		t.Fatal("点收起后 rightCollapsed 应为 true")
	}
	for _, gone := range []string{"当前事项", "显示其余 2 项", "6 / 8 已显示"} {
		if strings.Contains(texts, gone) {
			t.Errorf("收起后右栏内容 %q 不应再显示\n%s", gone, texts)
		}
	}
	for _, want := range []string{"运营经理", "现在有 8 件需要你处理", "发送", "展开右栏"} {
		if !strings.Contains(texts, want) {
			t.Errorf("收起后中列应保留/且给展开入口 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("展开右栏"); err != nil {
		t.Fatalf("点展开右栏失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if wb.rightCollapsed {
		t.Fatal("点展开右栏后 rightCollapsed 应为 false")
	}
	if !strings.Contains(texts, "当前事项") || !strings.Contains(texts, "显示其余 2 项") {
		t.Errorf("展开后右栏应恢复\n%s", texts)
	}
	if cosWBRightExactTexts(tt.Texts(), "展开右栏") {
		t.Errorf("展开后不应再显示「展开右栏」\n%s", texts)
	}
	// tab 选择跨收起/展开保留。
	if err := tt.Click("看板"); err != nil {
		t.Fatalf("点看板 tab 失败: %v", err)
	}
	tt.Frame()
	if wb.rightTab != cosWBRightTabBoard {
		t.Fatalf("rightTab = %q, want board", wb.rightTab)
	}
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("看板 tab 点收起失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "11 环全部未接入") {
		t.Errorf("收起后看板内容不应显示\n%s", texts)
	}
	if err := tt.Click("展开右栏"); err != nil {
		t.Fatalf("看板 tab 点展开右栏失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if wb.rightTab != cosWBRightTabBoard || !strings.Contains(texts, "11 环全部未接入") {
		t.Errorf("展开后应保留看板 tab 与真实内容\n%s", texts)
	}
	// 换租户：tab / 收起状态重置为默认（待办、展开）。
	wb.rightTab = cosWBRightTabRules
	wb.rightCollapsed = true
	a.cosWBSyncTenant(&cosPanel{client: &cosClient{tenant: "TEN-OTHER"}})
	if wb.rightTab != "" || wb.rightCollapsed || wb.tenant != "TEN-OTHER" {
		t.Fatalf("换租户后右栏状态未重置：tab=%q collapsed=%v tenant=%q", wb.rightTab, wb.rightCollapsed, wb.tenant)
	}
}

func TestCosWBRightTabsUnmannedKeepsLegacyTodo(t *testing.T) {
	cosWBRightTestGlobals(t)
	c := &cosClient{tenant: "TEN-WI", tenantName: "无人车运营台账", role: "owner", roleLabel: "所有者", userID: "USR-UVD"}
	panel := &cosPanel{client: c, prefix: "uvd-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(4))
	wb.rightTab = cosWBRightTabBoard
	wb.rightCollapsed = true
	a := &App{}
	// 无人车在整页入口就由 cosUnifiedWorkbenchContent 拦为说明页（见 TestCosUnifiedWorkbenchContentUnmannedNoWorkInbox）。
	// 这里直接渲染右栏组件，守卫无人车仍退化回原「待办」右栏，不出现 tab 条/收起/其它 tab 内容。
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(360).Height(900).Children(func() {
			a.cosWorkbenchRight(ctx, panel, themeLightForTest(), wi, wb, wi.data)
		})
	}, 380, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "当前事项") || !strings.Contains(texts, "待办") {
		t.Errorf("无人车应安全退化回原待办右栏（不受 tab/收起影响）\n%s", texts)
	}
	for _, bad := range []string{"看板", "规则", "展开右栏", "收起右栏", "待办 / 看板"} {
		if cosWBRightExactTexts(tt.Texts(), bad) {
			t.Errorf("无人车不应出现新 tab/收起入口 %q\n%s", bad, texts)
		}
	}
}
