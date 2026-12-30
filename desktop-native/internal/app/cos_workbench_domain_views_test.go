package app

// 统一工作台新 View 模板（客户 / 分析 / 资料）守卫：
//   - 新模板用统一轻量骨架（标题带 → 一句话 → 建议≤3 → 工具栏/真实 tabs → 内容 → 当前对象上下文），
//     不再渲染旧 cosIAPageHead 大标题 + 旧长说明；
//   - 真实 state 渲染：客户 master-detail 点选切换详情；分析真实 tabs 切换既有内容；
//     资料 files/rules 两 tab + 右侧元信息；空态/错误不造假；
//   - 无人车仍走旧分支（源码守卫 cos_sections.go 三分支）。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cosWBCTestCustomer(id, name, code string) cosObjectRow {
	return cosObjectRow{ExternalID: id, Fields: map[string]any{
		"customer_name": name, "customer_code": code, "status": "1",
		"node_type": "CUSTOMER", "customer_type": "ENTERPRISE",
		"sales_rep": "张销售", "region": "华北", "delivery_days": "周一,周二",
	}}
}

func TestCosWorkbenchCustomersViewMasterDetail(t *testing.T) {
	oldCust, oldView := cosCustomersSt, cosWBCSt
	t.Cleanup(func() { cosCustomersSt, cosWBCSt = oldCust, oldView })
	cosWBCSt = nil

	const tenant = "TEN-WBC"
	custA := cosWBCTestCustomer("W0036", "二胖家", "W0036")
	custA.Fields["allow_monthly_billing"] = "1"
	custA.Fields["monthly_billing_settlement_day"] = float64(15)
	custA.Fields["credit_limit_cents"] = float64(15000000)
	custA.Fields["credit_occupied_cents"] = float64(5529700)
	custB := cosWBCTestCustomer("W0037", "客户乙", "W0037")
	custB.Fields["node_type"] = "STORE"
	custB.Fields["customer_type"] = "INDIVIDUAL"
	custB.Fields["sales_rep"] = "李销售"
	custB.Fields["region"] = "华东"
	custB.Fields["delivery_days"] = ""
	list := &cosObjectListResp{Total: 2, Objects: []cosObjectRow{custA, custB}}
	ordersA := &cosObjectListResp{Total: 1, Objects: []cosObjectRow{
		{ExternalID: "10885", Fields: map[string]any{
			"order_no": "2614206537589134-01", "detail_id": "10885", "goods_name": "测试餐巾纸",
			"planned_ship_date": "2026-12-31", "fulfillment_status": "PICKED", "amount_cents": float64(12345),
			"order_time": "2026-12-30 08:15:14",
		}},
	}}
	recvA := &cosObjectListResp{Total: 1, Objects: []cosObjectRow{
		{ExternalID: "R1", Fields: map[string]any{
			"receivable_no": "7226123061710982", "billing_period": "2026-12-01", "due_date": "2020-01-01",
			"status": "PENDING_COLLECTION", "receivable_amount_cents": float64(100000),
			"outstanding_amount_cents": float64(50000), "collected_amount_cents": float64(50000),
		}},
	}}
	cosCustomersSt = &cosCustomersState{
		tenant: tenant, list: list, selected: "W0036", cur: &custA, orders: ordersA, recv: recvA,
	}

	// 点选切换详情时走真实既有 loader（httptest 响应 order/receivable 对象列表）。
	var gotCustomers []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/objects/order"):
			gotCustomers = append(gotCustomers, r.URL.Query().Get("customer"))
			fmt.Fprint(w, `{"total":1,"objects":[{"external_id":"20001","fields":{"order_no":"SO-20001","detail_id":"20001","goods_name":"乙的商品","planned_ship_date":"2027-01-02","fulfillment_status":"SIGNED","amount_cents":100,"order_time":"2026-12-30 09:00:00"}}]}`)
		case strings.Contains(r.URL.Path, "/objects/receivable"):
			fmt.Fprint(w, `{"total":0,"objects":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	panel := &cosPanel{
		client: &cosClient{tenant: tenant, role: "ops", roleLabel: "运营经理", userID: "USR-OPS",
			base: srv.URL, hc: srv.Client()},
		prefix: "wbc-", section: cosSecCustomers,
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2600).Children(func() {
			a.cosWorkbenchCustomersView(c, panel, themeLightForTest())
		})
	}, 1520, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		// 标题带 + 一句话 + 真实建议
		"客户", "共 2 个客户/门店 · 显示前 2 个", "一句话", "建议",
		"「二胖家」：应收未回款 ¥500.00（1 笔逾期）", "未签收/未取消 1 行（按已载入 1 条）",
		"「二胖家」有 1 笔逾期未回款，合计 ¥500.00",
		// 工具栏
		"搜索",
		// 左列表 + 右 360 详情（复用真实详情区块）
		"客户列表", "2 / 2", "二胖家", "W0036", "客户乙", "W0037", "销售 李销售", "华东",
		"二胖家 · W0036", "身份与结算", "启用（源端 status=1）", "应收未回款", "¥500.00",
		"最近订单", "单号 2614206537589134-01（行号 10885）", "测试餐巾纸", "已拣货",
		// 右侧当前对象上下文（真实档案字段与来源口径）
		"关系 / 对接人", "事实", "张销售 · 华北", "周一,周二", "来源与截至",
		"对外承诺 / 改价 / 催款 / 发消息",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("客户新模板缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 旧 cosIAPageHead 页头 + 旧说明长文不得再出现。
	for _, bad := range []string{
		"客户档案 + 订单/应收（只读）",
		"合同、发票、库存按客户 SKU、待处理任务/告警聚合暂未接入，不显示 0。",
	} {
		if strings.Contains(texts, bad) {
			t.Errorf("客户新模板不应出现旧页头说明 %q\n%s", bad, texts)
		}
	}
	if strings.Contains(texts, "当前没有可直接给的建议") {
		t.Errorf("有真实欠款/在途字段时应给出真实建议，不应走空建议：\n%s", texts)
	}

	// 点选左侧第二个客户 → 详情切换为「客户乙」（真实 loader 拉 order/receivable）。
	if err := tt.Click("客户乙"); err != nil {
		t.Fatalf("click 客户乙: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := cosCustomersGet()
		if st.selected == "W0037" && !st.detailLoading && st.orders != nil && st.recv != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := cosCustomersGet()
	if st.selected != "W0037" {
		t.Fatalf("点选后 selected = %q, want W0037", st.selected)
	}
	tt.Frame()
	tt.Frame()
	texts2 := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts2, "客户乙 · W0037") || !strings.Contains(texts2, "SO-20001") ||
		!strings.Contains(texts2, "乙的商品") {
		t.Errorf("点选后右侧 360 详情应切到客户乙的真实订单\n%s", texts2)
	}
	if strings.Contains(texts2, "二胖家 · W0036") {
		t.Errorf("点选后不应还显示旧客户详情\n%s", texts2)
	}
	if len(gotCustomers) == 0 || gotCustomers[len(gotCustomers)-1] != "客户乙" {
		t.Errorf("点选应复用既有 loader 按客户名拉订单，got customer query = %v", gotCustomers)
	}
}

func TestCosWorkbenchCustomersViewAutoSelectAndStates(t *testing.T) {
	oldCust, oldView := cosCustomersSt, cosWBCSt
	t.Cleanup(func() { cosCustomersSt, cosWBCSt = oldCust, oldView })
	cosWBCSt = nil

	const tenant = "TEN-WBC2"
	custA := cosWBCTestCustomer("W0036", "二胖家", "W0036")
	list := &cosObjectListResp{Total: 1, Objects: []cosObjectRow{custA}}
	cosCustomersSt = &cosCustomersState{tenant: tenant, list: list}

	// 服务端：真实 loader 拉 order/receivable（空列表也是真实返回）。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/objects/order"), strings.Contains(r.URL.Path, "/objects/receivable"):
			fmt.Fprint(w, `{"total":0,"objects":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	panel := &cosPanel{
		client: &cosClient{tenant: tenant, role: "ops", roleLabel: "运营经理", userID: "USR-OPS",
			base: srv.URL, hc: srv.Client()},
		prefix: "wbc2-", section: cosSecCustomers,
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1400).Height(1400).Children(func() {
			a.cosWorkbenchCustomersView(c, panel, themeLightForTest())
		})
	}, 1420, 1420)
	tt.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := cosCustomersGet()
		if st.selected == "W0036" && !st.detailLoading && st.orders != nil && st.recv != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := cosCustomersGet()
	if st.selected != "W0036" {
		t.Fatalf("列表加载后应默认选中第一个真实客户，selected = %q", st.selected)
	}
	tt.Frame()
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "二胖家 · W0036") || !strings.Contains(texts, "身份与结算") {
		t.Errorf("默认选中后应渲染该客户 360 详情\n%s", texts)
	}
	// 点「返回客户列表」后不自动抢选，右侧回到未选中占位（主人可再点左侧客户）。
	if err := tt.Click("← 返回客户列表"); err != nil {
		t.Fatalf("click 返回: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := cosCustomersGet().selected; got != "" {
		t.Errorf("返回后应清空选中，got %q", got)
	}
	texts2 := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts2, "从左侧选择一个客户查看 360 详情（不编数据）") ||
		!strings.Contains(texts2, "未选中客户") {
		t.Errorf("返回后应显示未选中占位\n%s", texts2)
	}

	// 空态：不造数、不显示 ¥0.00。
	cosWBCSt = nil
	cosCustomersSt = &cosCustomersState{tenant: tenant, list: &cosObjectListResp{Total: 0}}
	statePanel := &cosPanel{
		client: &cosClient{tenant: tenant, role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "wbc2-", section: cosSecCustomers,
	}
	ttEmpty := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(600).Children(func() {
			a.cosWorkbenchCustomersView(c, statePanel, themeLightForTest())
		})
	}, 1220, 620)
	ttEmpty.Frame()
	textsE := strings.Join(ttEmpty.Texts(), "\n")
	for _, want := range []string{
		"共 0 个客户/门店 · 显示前 0 个", "当前没有客户/门店数据",
		"从左侧选择一个客户查看 360 详情（不编数据）", "当前没有可直接给的建议（不编）",
	} {
		if !strings.Contains(textsE, want) {
			t.Errorf("客户空态缺 %q\n%s", want, textsE)
		}
	}
	for _, bad := range []string{"¥", "应收未回款", "身份与结算"} {
		if strings.Contains(textsE, bad) {
			t.Errorf("客户空态不应出现 %q\n%s", bad, textsE)
		}
	}

	// 错误态：如实显示错误 + 重试，不铺假数据。
	cosWBCSt = nil
	cosCustomersSt = &cosCustomersState{tenant: tenant, listErr: "客户列表读取失败：测试"}
	ttErr := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(600).Children(func() {
			a.cosWorkbenchCustomersView(c, statePanel, themeLightForTest())
		})
	}, 1220, 620)
	ttErr.Frame()
	textsErr := strings.Join(ttErr.Texts(), "\n")
	for _, want := range []string{"客户列表读取失败：测试", "重试", "客户列表读取失败，见下方错误。", "列表读取失败"} {
		if !strings.Contains(textsErr, want) {
			t.Errorf("客户错误态缺 %q\n%s", want, textsErr)
		}
	}
	for _, bad := range []string{"二胖家", "应收未回款", "¥"} {
		if strings.Contains(textsErr, bad) {
			t.Errorf("客户错误态不应出现假数据 %q\n%s", bad, textsErr)
		}
	}
}

func TestCosWorkbenchAnalysisViewTabs(t *testing.T) {
	oldKPI, oldIA, oldRG := coskpiSt, cosIASt, cosRoleGoalsSt
	oldWL, oldLearn, oldLedger, oldProp := cosWLSt, coslearningSt, cosledgerSt, cosPropSt
	oldAppr, oldTech := cosapprUISt, cosTechOpenSt
	t.Cleanup(func() {
		coskpiSt, cosIASt, cosRoleGoalsSt = oldKPI, oldIA, oldRG
		cosWLSt, coslearningSt, cosledgerSt, cosPropSt = oldWL, oldLearn, oldLedger, oldProp
		cosapprUISt, cosTechOpenSt = oldAppr, oldTech
	})
	cosIASt = nil
	cosapprUISt = &cosapprUIState{expanded: map[string]bool{}, reasons: map[string]*string{}}
	cosTechOpenSt = map[string]bool{}

	const tenant = "TEN-WBA"
	k := &cosKPI{}
	k.Overall.State = "ok"
	k.Overall.Headline = "整体平稳"
	k.Summary.MetricTotal = 6
	k.Summary.Measured = 5
	k.Summary.Proxy = 1
	k.Summary.Unavailable = 1
	k.RuleHits = []cosKPIRuleHit{{Rule: "R4", Title: "签收催办", Count: 96, Severity: "warn", Owner: "运营履约"}}
	k.GeneratedAt = "2026-12-29T08:00:00Z"
	k.BusinessDay = "2026-12-28"
	k.Sync.DataFresh = true
	coskpiSt = &coskpiState{tenant: tenant, data: k, gran: coskpiGranDaily}
	// 其它 tab 用真实错误态占位（内容组件仍真实渲染，且测试里不触网）。
	cosRoleGoalsSt = &cosRoleGoalsState{tenant: tenant, err: "岗位目标读取失败：测试"}
	wl := &cosWLState{tenant: tenant, err: "工作账本读取失败：测试"}
	wl.fetchedSig = cosWLFilterSig(wl)
	cosWLSt = wl

	panel := &cosPanel{
		client: &cosClient{tenant: tenant, role: "owner", roleLabel: "所有者"},
		prefix: "wba-", section: cosSecAnalysis,
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2200).Children(func() {
			a.cosWorkbenchAnalysisView(c, panel, themeLightForTest())
		})
	}, 1220, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		// 标题带 + 一句话（真实 KPI state）+ 真实建议
		"分析", "当前页签：运营 KPI · 业务日 2026-12-28", "一句话",
		"运营 KPI：总体正常 · 整体平稳 · 可算指标 5/6 · 规则命中 96 单",
		"规则命中最多：R4 签收催办（96 单）", "1 项指标缺数据（不补 0）",
		// 真实 tabs
		"运营 KPI", "岗位目标", "工作账本", "学习闭环", "决策账", "专有智能账",
		// KPI 既有真实内容（指标卡 + 规则命中排行）
		"总体", "正常", "整体平稳", "可算指标", "5/6", "规则命中", "96 单",
		"规则命中排行", "R4 签收催办", "责任：运营履约",
		// 既有下钻入口
		"看全部任务 · 按规则",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("分析新模板缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// 旧页头长说明不得再出现。
	badOld := "运营 KPI、工作账本、学习闭环、决策账、专有智能账统一归入分析；KPI 页可跳「全部任务 · 按规则」查看。"
	if strings.Contains(texts, badOld) {
		t.Errorf("分析新模板不应出现旧页头说明 %q", badOld)
	}

	// 切到「岗位目标」：状态写入既有 cosIAState.analysisTab，并渲染真实岗位目标内容（错误如实显示）。
	if err := tt.Click("岗位目标"); err != nil {
		t.Fatalf("click 岗位目标: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := cosIAGetState().analysisTab; got != "role-goals" {
		t.Fatalf("analysisTab = %q, want role-goals", got)
	}
	texts2 := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"当前页签：岗位目标", "岗位目标读取失败：测试", "当前没有可直接给的建议（不编）"} {
		if !strings.Contains(texts2, want) {
			t.Errorf("切到岗位目标后缺 %q\n%s", want, texts2)
		}
	}
	for _, gone := range []string{"规则命中排行", "看全部任务 · 按规则"} {
		if strings.Contains(texts2, gone) {
			t.Errorf("切到岗位目标后不应保留 KPI 内容 %q\n%s", gone, texts2)
		}
	}

	// 切到「工作账本」：渲染既有工作账本内容。
	if err := tt.Click("工作账本"); err != nil {
		t.Fatalf("click 工作账本: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := cosIAGetState().analysisTab; got != "work-ledger" {
		t.Fatalf("analysisTab = %q, want work-ledger", got)
	}
	texts3 := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"当前页签：工作账本", "工作账本读取失败：测试"} {
		if !strings.Contains(texts3, want) {
			t.Errorf("切到工作账本后缺 %q\n%s", want, texts3)
		}
	}
	if strings.Contains(texts3, "岗位目标读取失败") {
		t.Errorf("切到工作账本后不应保留岗位目标内容\n%s", texts3)
	}

	// 切回「运营 KPI」：恢复指标内容与下钻按钮。
	if err := tt.Click("运营 KPI"); err != nil {
		t.Fatalf("click 运营 KPI: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := cosIAGetState().analysisTab; got != "kpi" {
		t.Fatalf("analysisTab = %q, want kpi", got)
	}
	texts4 := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"规则命中排行", "看全部任务 · 按规则", "当前页签：运营 KPI"} {
		if !strings.Contains(texts4, want) {
			t.Errorf("切回运营 KPI 后缺 %q\n%s", want, texts4)
		}
	}
}

func TestCosWorkbenchAnalysisViewErrorNoFakeKPI(t *testing.T) {
	oldKPI, oldIA := coskpiSt, cosIASt
	t.Cleanup(func() { coskpiSt, cosIASt = oldKPI, oldIA })
	cosIASt = nil
	const tenant = "TEN-WBA2"
	coskpiSt = &coskpiState{tenant: tenant, dataErr: "运营指标读取失败：测试", gran: coskpiGranDaily}
	panel := &cosPanel{
		client: &cosClient{tenant: tenant, role: "ops", roleLabel: "运营经理"},
		prefix: "wba2-", section: cosSecAnalysis,
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosWorkbenchAnalysisView(c, panel, themeLightForTest())
		})
	}, 1220, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"运营指标读取失败：测试", "当前没有可直接给的建议（不编）", "看全部任务 · 按规则"} {
		if !strings.Contains(texts, want) {
			t.Errorf("分析 KPI 错误态缺 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"可算指标", "规则命中排行", "总体正常"} {
		if strings.Contains(texts, bad) {
			t.Errorf("分析 KPI 错误态不应出现假指标 %q\n%s", bad, texts)
		}
	}
}

func TestCosWorkbenchDocsViewTabs(t *testing.T) {
	oldWS, oldRules, oldIA := cosWorkspaceFilesSt, cosrulesSt, cosIASt
	t.Cleanup(func() { cosWorkspaceFilesSt, cosrulesSt, cosIASt = oldWS, oldRules, oldIA })
	cosIASt = nil
	const tenant = "TEN-WBD"
	cosWorkspaceFilesSt = &cosWorkspaceFilesState{
		tenant: tenant,
		docs: []cosWorkspaceDoc{{
			ID: "doc-1", TaskType: "slack.file", Title: "履约SOP", Status: "active",
			Payload:   map[string]any{"name": "履约SOP.md", "content": "拆批与补发口径"},
			CreatedAt: "2026-12-30T01:00:00Z",
		}},
	}
	cosrulesSt = &cosrulesState{
		tenant: tenant,
		data: &cosBusinessRules{Version: "v3", BusinessDay: "2026-12-30", Rules: []cosBusinessRule{{
			ID: "R2", Title: "已签收但应收为 0", Owner: "财务经理",
			StatusCondition: "已签收且应收金额为 0", Action: "核对签收单并补应收（走审批）",
			RuleVersion: "v2",
		}}},
	}
	// viewer 只读：既有文件页的写按钮不渲染。
	panel := &cosPanel{
		client: &cosClient{tenant: tenant, role: "viewer", roleLabel: "销售经理"},
		prefix: "wbd-", section: cosSecWorkspaceFiles,
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1300).Height(1600).Children(func() {
			a.cosWorkbenchDocsView(c, panel, themeLightForTest())
		})
	}, 1320, 1620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		// 标题带 + 一句话 + 空建议
		"资料", "当前页签：工作区文件 · 文件/画布 1 个", "一句话",
		"工作区共 1 个文件/画布（服务端持久化）。", "当前没有可直接给的建议（不编）",
		// 真实 tabs
		"工作区文件", "规则口径",
		// 既有文件内容（不改造原内容）
		"工作区文件与画布", "履约SOP.md", "拆批与补发口径", "查看全文",
		// 右侧元信息（真实概览）
		"文件元信息", "1 个（文件 1 · 画布 0）", "点左侧文件卡「查看全文」后，这里显示该文件元信息。",
		"写操作 owner/ops，viewer 只读。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("资料新模板缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	for _, forbidden := range []string{
		"＋新建文件", "＋新建画布",
		"规则口径与资料供查阅、供 Agent 手册引用；规则启停与配置在右上角「设置」（管理员）。",
	} {
		if strings.Contains(texts, forbidden) {
			t.Errorf("资料新模板不应出现 %q\n%s", forbidden, texts)
		}
	}

	// 查看全文：原文件内容切到详情；右侧元信息切为选中文件的真实字段。
	if err := tt.Click("查看全文"); err != nil {
		t.Fatalf("click 查看全文: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := cosWorkspaceFilesGetState().selected; got != "doc-1" {
		t.Fatalf("selected = %q, want doc-1", got)
	}
	textsDetail := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 返回列表", "存储：AgentTask doc-1 · slack.file", "拆批与补发口径",
		"履约SOP.md", "类型", "文件", "存储 ID", "doc-1", "TaskType", "slack.file",
		"状态", "active", "创建时间", "内容字数", "7 字", "AgentTask 服务端存储",
	} {
		if !strings.Contains(textsDetail, want) {
			t.Errorf("查看全文后缺 %q\n%s", want, textsDetail)
		}
	}
	if err := tt.Click("← 返回列表"); err != nil {
		t.Fatalf("click 返回列表: %v", err)
	}
	tt.Frame()
	tt.Frame()

	// 切「规则口径」：真实规则内容 + 右侧规则元信息，仍是只读。
	if err := tt.Click("规则口径"); err != nil {
		t.Fatalf("click 规则口径: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := cosIAGetState().docsTab; got != "rules" {
		t.Fatalf("docsTab = %q, want rules", got)
	}
	textsRules := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"当前页签：规则口径 · 共 1 条规则", "共 1 条规则口径（只读）。",
		"R2", "已签收但应收为 0", "负责人 财务经理", "怎么处理",
		"规则元信息", "规则口径 · 共 1 条", "规则版本", "v3", "业务日", "2026-12-30",
		"点开左侧规则卡，这里显示负责人 / 阈值 / 规则版本等真实字段。",
	} {
		if !strings.Contains(textsRules, want) {
			t.Errorf("规则口径 tab 缺 %q\n--- texts ---\n%s", want, textsRules)
		}
	}
	for _, gone := range []string{"工作区文件与画布", "履约SOP.md"} {
		if strings.Contains(textsRules, gone) {
			t.Errorf("规则口径 tab 不应保留文件内容 %q\n%s", gone, textsRules)
		}
	}
	for _, forbidden := range []string{"提交修改审批", "保存修改", "启用规则", "停用规则", "新建规则"} {
		if strings.Contains(textsRules, forbidden) {
			t.Errorf("规则口径 tab 泄露管理写控件 %q\n%s", forbidden, textsRules)
		}
	}

	// 展开规则卡：原卡片显示真实字段；右侧元信息同步显示展开规则的真实字段。
	if err := tt.Click("R2 已签收但应收为 0"); err != nil {
		t.Fatalf("click rule card: %v", err)
	}
	tt.Frame()
	tt.Frame()
	textsOpen := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"状态条件", "已签收且应收金额为 0", "动作", "怎么处理",
		"R2 已签收但应收为 0", "规则版本", "v2",
	} {
		if !strings.Contains(textsOpen, want) {
			t.Errorf("展开规则后缺 %q\n--- texts ---\n%s", want, textsOpen)
		}
	}
	if strings.Contains(textsOpen, "点开左侧规则卡") {
		t.Errorf("展开规则后右侧元信息应显示真实字段，不应还提示点开：\n%s", textsOpen)
	}
	for _, forbidden := range []string{"提交修改审批", "保存修改", "启用规则", "停用规则", "新建规则"} {
		if strings.Contains(textsOpen, forbidden) {
			t.Errorf("展开规则后泄露管理写控件 %q\n%s", forbidden, textsOpen)
		}
	}
}

func TestCosWorkbenchDocsViewEmptyAndError(t *testing.T) {
	oldWS, oldRules, oldIA := cosWorkspaceFilesSt, cosrulesSt, cosIASt
	t.Cleanup(func() { cosWorkspaceFilesSt, cosrulesSt, cosIASt = oldWS, oldRules, oldIA })
	cosIASt = nil
	const tenant = "TEN-WBD2"
	panel := &cosPanel{
		client: &cosClient{tenant: tenant, role: "viewer", roleLabel: "销售经理"},
		prefix: "wbd2-", section: cosSecWorkspaceFiles,
	}
	a := &App{}

	// 空态：真实 0 条，不造假文件/规则。
	cosWorkspaceFilesSt = &cosWorkspaceFilesState{tenant: tenant, docs: []cosWorkspaceDoc{}}
	cosrulesSt = &cosrulesState{tenant: tenant, data: &cosBusinessRules{}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosWorkbenchDocsView(c, panel, themeLightForTest())
		})
	}, 1220, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"当前页签：工作区文件 · 文件/画布 0 个", "工作区还没有文件/画布。",
		"还没有服务端文件/画布。", "0 个（文件 0 · 画布 0）",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("资料空态缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("规则口径"); err != nil {
		t.Fatalf("click 规则口径: %v", err)
	}
	tt.Frame()
	tt.Frame()
	textsRules := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"当前页签：规则口径 · 共 0 条规则", "当前没有可展示的规则口径。",
		"当前没有可展示的规则口径", "规则口径 · 共 0 条",
	} {
		if !strings.Contains(textsRules, want) {
			t.Errorf("规则空态缺 %q\n%s", want, textsRules)
		}
	}
	if strings.Contains(textsRules, "R2") || strings.Contains(textsRules, "履约SOP") {
		t.Errorf("空态不应出现假规则/假文件\n%s", textsRules)
	}

	// 错误态：如实显示错误，不铺假数据。
	cosIASt = nil
	cosWorkspaceFilesSt = &cosWorkspaceFilesState{tenant: tenant, err: "工作区文件读取失败：测试"}
	cosrulesSt = &cosrulesState{tenant: tenant, err: "规则口径读取失败：测试"}
	ttErr := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(800).Children(func() {
			a.cosWorkbenchDocsView(c, panel, themeLightForTest())
		})
	}, 1220, 820)
	ttErr.Frame()
	textsErr := strings.Join(ttErr.Texts(), "\n")
	for _, want := range []string{
		"工作区文件读取失败：测试", "工作区文件读取失败，见下方错误。", "文件读取失败，见左侧错误。",
	} {
		if !strings.Contains(textsErr, want) {
			t.Errorf("资料文件错误态缺 %q\n%s", want, textsErr)
		}
	}
	if err := ttErr.Click("规则口径"); err != nil {
		t.Fatalf("click 规则口径 (error): %v", err)
	}
	ttErr.Frame()
	ttErr.Frame()
	textsErrRules := strings.Join(ttErr.Texts(), "\n")
	for _, want := range []string{
		"规则口径读取失败：测试", "规则口径读取失败，见下方错误。", "规则读取失败，见左侧错误。",
	} {
		if !strings.Contains(textsErrRules, want) {
			t.Errorf("资料规则错误态缺 %q\n%s", want, textsErrRules)
		}
	}
	for _, bad := range []string{"规则口径 · 共", "工作区共", "R2", "履约SOP"} {
		if strings.Contains(textsErrRules, bad) {
			t.Errorf("资料错误态不应出现假数据 %q\n%s", bad, textsErrRules)
		}
	}
}

// 无人车租户仍走旧分支：cosMainShell 三处 dispatch 必须先判 cosTenantIsUnmanned 并调旧内容函数。
func TestCosWorkbenchDomainViewsUnmannedKeepLegacyDispatch(t *testing.T) {
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	norm := strings.Join(strings.Fields(string(b)), " ")
	for _, want := range []string{
		"case cosSecAnalysis: if cosTenantIsUnmanned(s) { a.cosIAAnalysisContent(c, s, p) } else {",
		"case cosSecCustomers: if cosTenantIsUnmanned(s) { a.cosCustomersContent(c, s, p) } else {",
		"case cosSecWorkspaceFiles: if cosTenantIsUnmanned(s) { a.cosWorkspaceFilesContent(c, s, p) } else {",
		"a.cosWorkbenchAnalysisView(c, s, p)",
		"a.cosWorkbenchCustomersView(c, s, p)",
		"a.cosWorkbenchDocsView(c, s, p)",
	} {
		if !strings.Contains(norm, want) {
			t.Errorf("cos_sections.go dispatch missing %q", want)
		}
	}
	// 旧内容函数仍在（保留给无人车/其它调用者，未改名/删除）。
	for _, name := range []string{
		"func (a *App) cosCustomersContent(",
		"func (a *App) cosIAAnalysisContent(",
		"func (a *App) cosIADocsContent(",
	} {
		src := ""
		switch name {
		case "func (a *App) cosCustomersContent(":
			src = cosWBTestReadFile(t, "cos_customers.go")
		case "func (a *App) cosIAAnalysisContent(":
			src = cosWBTestReadFile(t, "cos_ia_pages.go")
		case "func (a *App) cosIADocsContent(":
			src = cosWBTestReadFile(t, "cos_ia_pages.go")
		}
		if !strings.Contains(src, name) {
			t.Errorf("旧内容函数 %s 不应被改名/删除", name)
		}
	}
}

func cosWBTestReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}
