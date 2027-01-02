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
	oldCustomers, oldInventory, oldWF := cosCustomersSt, cosInventorySt, cosWorkspaceFilesSt
	oldBoardSel := cosWBBoardSel
	t.Cleanup(func() {
		cosWorkbenchSt, cosOCSt, cosrulesSt = oldWorkbench, oldOC, oldRules
		cosordersSt, cosIASt, cosMainSt = oldOrders, oldIA, oldMain
		cosCustomersSt, cosInventorySt, cosWorkspaceFilesSt = oldCustomers, oldInventory, oldWF
		cosWBBoardSel = oldBoardSel
	})
	cosWorkbenchSt = &cosWorkbenchState{}
	cosOCSt = nil
	cosrulesSt = nil
	cosIASt = nil
	cosMainSt = nil
	cosCustomersSt = nil
	cosInventorySt = nil
	cosWorkspaceFilesSt = nil
	cosWBBoardSel = cosWBBoardSelState{}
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
	cosTreatTestReset(t)
	panel := cosWBRightTestPanel()
	data := cosWBTestData(8)
	// 待确认卡放到列表最后：右栏必须仍先显示全部审批（永不折），其余最多 5 条。
	card := data.Items[0]
	rest := append([]cosWorkInboxItem{}, data.Items[1:]...)
	data.Items = append(rest, card)
	_, wb := cosWBTestGlobals(t, panel, data)
	wb.showMore = false
	wb.selectedID = "card:CC-1"
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if wb.rightTab != "" {
		t.Fatalf("默认右栏 tab = %q，want 空=待办", wb.rightTab)
	}
	if got := cosWBRightActiveTab(panel, wb); got != cosWBRightTabTodo {
		t.Fatalf("默认右栏 active tab = %q，want todo", got)
	}
	// Orca 右栏顶部 activity bar：当前 tab 永远带文字，其余按宽度逐项装填（新增「通知」后 342px 下先显示到「库存」），
	// 放不下的进「更多模块」菜单（后面验证菜单里是全部模块）。
	for _, label := range []string{"待办", "通知", "全部任务", "看板", "订单", "客户", "库存", "更多模块"} {
		if !cosWBRightExactTexts(tt.Texts(), label) {
			t.Errorf("右栏模块条缺 %q\n%s", label, texts)
		}
	}
	if cosWBRightExactTexts(tt.Texts(), "分析") || cosWBRightExactTexts(tt.Texts(), "资料") || cosWBRightExactTexts(tt.Texts(), "规则") {
		t.Errorf("342px 默认宽度不应同时塞下「分析」「资料」「规则」（应渐进折叠进更多模块）\n%s", texts)
	}
	for _, want := range []string{
		"10720 申请改期到 12-31", "再显示 2 项",
		"需要你决定", "处理中", "等结果", "已安排", "已完成", "自动运行",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("待办 tab 缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "第8件待确认") {
		t.Errorf("待办 tab 默认不应展开第 8 项\n%s", texts)
	}
	if !cosWBRightExactTexts(tt.Texts(), "收起右栏") {
		t.Errorf("右栏头部应有「收起右栏」图标入口\n%s", texts)
	}
	// 点待确认卡这一行 → 直接打开统一处理窗口（不再顶部挂当前事项动作面板）。
	if err := tt.Click("10720 申请改期到 12-31"); err != nil {
		t.Fatalf("点击右栏待确认卡行失败: %v", err)
	}
	tt.Frame()
	if st := cosTreatGet(); !st.open || st.item.ID != "card:CC-1" || st.origin != "right" {
		t.Fatalf("点右栏待确认卡应打开处理窗口，got open=%v id=%q origin=%q", st.open, st.item.ID, st.origin)
	}
	cosTreatClose()
	// … 模块菜单：打开后列出全部功能模块全名（Orca 参考图的 … 溢出菜单）。
	if err := tt.Click("更多模块"); err != nil {
		t.Fatalf("点更多模块失败: %v", err)
	}
	tt.Frame()
	menu := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(menu, "功能模块") {
		t.Errorf("… 菜单没有列出功能模块\n%s", menu)
	}
	for _, label := range []string{"通知", "全部任务", "看板", "订单", "客户", "库存", "分析", "运维", "资料", "规则"} {
		if !strings.Contains(menu, label) {
			t.Errorf("… 菜单缺模块 %q\n%s", label, menu)
		}
	}
	if !wb.rightMenuOpen {
		t.Errorf("更多模块点击后 rightMenuOpen = %v，want true", wb.rightMenuOpen)
	}
}

// 模块 tab 由 section 派生：进入看板/订单/客户/库存/分析/资料/全部任务 section 时右栏对应，
// 主区渲染统一工作台（会话不动）。不再用 wb.rightTab 存这些模块；rightTab 只留给「规则」摘要单例。
func TestCosWBRightModuleTabsComeFromSections(t *testing.T) {
	want := map[string]string{
		cosSecBoard:          cosWBRightTabTasks,
		cosSecBrief:          cosWBRightTabBoard,
		cosSecOrders:         cosWBRightTabOrders,
		cosSecCustomers:      cosWBRightTabCustomers,
		cosSecInventory:      cosWBRightTabInventory,
		cosSecAnalysis:       cosWBRightTabAnalysis,
		cosSecOpsIntel:       cosWBRightTabOps,
		cosSecWorkspaceFiles: cosWBRightTabDocs,
	}
	for sec, id := range want {
		if got := cosWBRightSectionTab(sec); got != id {
			t.Errorf("section %q → tab %q，want %q", sec, got, id)
		}
		if got := cosWBRightActiveTab(&cosPanel{section: sec}, &cosWBState{}); got != id {
			t.Errorf("section %q active tab = %q，want %q", sec, got, id)
		}
		if !cosWBRightIsModuleTab(id) {
			t.Errorf("%q 应是完整模块 tab", id)
		}
	}
	labels := map[string]bool{}
	for _, d := range cosWBRightTabDefs {
		labels[d.label] = true
	}
	for _, wantLabel := range []string{"待办", "通知", "全部任务", "看板", "订单", "客户", "库存", "分析", "运维", "资料", "规则"} {
		if !labels[wantLabel] {
			t.Errorf("右栏模块定义缺 %q", wantLabel)
		}
	}
	if got := cosWBRightSectionTab(cosSecMentions); got != cosWBRightTabMessages {
		t.Errorf("通知归档 section → tab %q，want %q", got, cosWBRightTabMessages)
	}
	if got := cosWBRightActiveTab(&cosPanel{section: cosSecMentions}, &cosWBState{}); got != cosWBRightTabMessages {
		t.Errorf("通知归档 active tab = %q，want %q", got, cosWBRightTabMessages)
	}
	if cosWBRightIsModuleTab(cosWBRightTabMessages) {
		t.Error("通知 tab 应沿用窄栏，不应按 720 宽模块处理")
	}
	if got := cosWBRightActiveTab(&cosPanel{section: cosSecInbox}, &cosWBState{rightTab: cosWBRightTabRules}); got != cosWBRightTabRules {
		t.Errorf("cosSecInbox + rightTab=rules → %q，want rules", got)
	}
	if got := cosWBRightActiveTab(&cosPanel{section: cosSecInbox}, &cosWBState{}); got != cosWBRightTabTodo {
		t.Errorf("默认 active tab = %q，want todo", got)
	}
	if cosWBRightIsModuleTab(cosWBRightTabTodo) || cosWBRightIsModuleTab(cosWBRightTabRules) {
		t.Errorf("待办/规则摘要不应算模块宽度 tab")
	}
	// 模块右栏至少 720（可到 900）；待办/规则仍走 342/640 原约束（c=nil 无窗口限制）。
	a := &App{}
	if got := a.cosWBRightEffectiveWidth(nil, &cosPanel{section: cosSecOrders}, &cosWBState{}); got != cosWBRightModuleMinW {
		t.Errorf("订单模块右栏宽 = %v，want %d", got, cosWBRightModuleMinW)
	}
	if got := a.cosWBRightEffectiveWidth(nil, &cosPanel{section: cosSecOrders}, &cosWBState{rightWidth: 900}); got != 900 {
		t.Errorf("订单模块可拖到 900，got %v", got)
	}
	if got := a.cosWBRightEffectiveWidth(nil, &cosPanel{section: cosSecInbox}, &cosWBState{}); got != 342 {
		t.Errorf("待办右栏默认宽 = %v，want 342", got)
	}
	if got := a.cosWBRightEffectiveWidth(nil, &cosPanel{section: cosSecInbox}, &cosWBState{rightWidth: 900}); got != 640 {
		t.Errorf("待办右栏最大宽 = %v，want 640", got)
	}
}

// 看板 tab：点击后 section=cosSecBrief，右栏显示完整 value stream 看板（原页面），
// 中栏仍是当前会话（不跳走）。看板的环下钻/动作由 cos_workbench_board_view_test.go 覆盖。
func TestCosWBRightBoardFullViewInRightPanel(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	panel.brief = &cosBrief{} // 进 section 不拉今日运营
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	cosWorkbenchSt = cosWBRightSeedBoard()
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	if err := tt.Click("看板"); err != nil {
		t.Fatalf("点看板 tab 失败: %v", err)
	}
	tt.Frame()
	if panel.section != cosSecBrief {
		t.Fatalf("看板 tab 后 section = %q，want %q", panel.section, cosSecBrief)
	}
	if wb.rightTab != "" {
		t.Fatalf("模块 tab 不应写 wb.rightTab：%q", wb.rightTab)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"数据截至 16:40 · 红 1 · 黄 1 · 绿 1 · 未接入 1",
		cosValueStreamHeadline(cosWorkbenchSt.data.ValueStream),
		"全部 4", "R4", "签收", "SO-9001", "R1", "数据同步", "SO-9002",
		"R5", "备货", "SO-9003", "F-01",
		"发送", "有 1 件事需要你拍板；另外 2 件正在处理，1 件在等结果。今天已关闭 2 件。",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("右栏完整看板缺 %q\n%s", want, texts)
		}
	}
	// 旧右栏摘要里的跳转按钮不应再出现在看板里（现在直接就是完整看板）。
	for _, bad := range []string{"打开看板", "看单"} {
		if cosWBRightExactTexts(tt.Texts(), bad) {
			t.Errorf("右栏看板不应再出现旧摘要入口 %q\n%s", bad, texts)
		}
	}
}

func TestCosWBRightBoardStatesTruthful(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	panel.brief = &cosBrief{}
	cosWBTestGlobals(t, panel, cosWBTestData(3))
	panel.section = cosSecBrief
	a := &App{}
	// 加载中：不补 0、不造 headline。
	cosWorkbenchSt = &cosWorkbenchState{loading: true}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, bad := range []string{"红 0", "未接入 0", "今日在单"} {
		if strings.Contains(texts, bad) {
			t.Errorf("加载中不应补 0/编数 %q\n%s", bad, texts)
		}
	}
	// 未接入：如实提示，不展示假计数。
	cosWorkbenchSt = &cosWorkbenchState{
		tenant: "TEN-WI",
		data: &cosWorkbenchSnapshot{AsOfLabel: "16:40", ValueStream: &cosValueStream{
			Available: false, AsOfLabel: "16:40", Summary: cosValueStreamSummary{Unavailable: 11},
		}},
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "11 环全部未接入") {
		t.Errorf("未接入应如实提示\n%s", texts)
	}
	for _, bad := range []string{"红 1", "在单 0"} {
		if strings.Contains(texts, bad) {
			t.Errorf("未接入不应展示假计数 %q\n%s", bad, texts)
		}
	}
	// 错误：如实提示读取失败。
	cosWorkbenchSt = &cosWorkbenchState{tenant: "TEN-WI", err: "工作台快照拉取失败（HTTP 503）"}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "看板读取失败") || !strings.Contains(texts, "服务暂时不可用") {
		t.Errorf("错误应如实提示\n%s", texts)
	}
}

// 订单 tab：右栏直接渲染完整订单中心（既有惰性 loader 只拉一次）；点行选中/进详情，中栏会话保留。
func TestCosWBRightOrdersFullViewLoaderAndRowClick(t *testing.T) {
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
	panel := &cosPanel{client: c, prefix: "wbrt-", section: cosSecOrders}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	a := &App{}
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
		t.Errorf("右栏订单模块惰性 loader 请求数 = %d，want 1（多帧不重复请求）", gotReqs)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"订单中心", "阶段总览", "SO-7001", "客户甲", "待处理", "SO-7002", "已签收", "发送", "有 1 件事需要你拍板；另外 2 件正在处理，1 件在等结果。今天已关闭 2 件。"} {
		if !strings.Contains(texts, want) {
			t.Errorf("右栏完整订单缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("SO-7001"); err != nil {
		t.Fatalf("点订单行失败: %v", err)
	}
	tt.Frame()
	if st.selectedID != "EXT-7001" {
		t.Fatalf("点行后 selectedID = %q，want EXT-7001", st.selectedID)
	}
	if panel.section != cosSecOrders || wb.rightTab != "" {
		t.Fatalf("点订单行后 section=%q rightTab=%q，want orders/空（主区仍会话）", panel.section, wb.rightTab)
	}
}

func TestCosWBRightTabsRulesSeedAndStates(t *testing.T) {
	cosWBRightTestGlobals(t)
	panel := cosWBRightTestPanel()
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	cosrulesSt = cosWBRightSeedRules()
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	// 342px 默认宽下「规则」渐进折叠进「更多模块」菜单；从菜单进入同一入口。
	if err := tt.Click("更多模块"); err != nil {
		t.Fatalf("点更多模块失败: %v", err)
	}
	tt.Frame()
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
		t.Fatalf("打开规则后应进「资料 · 规则口径」（右栏）：section=%q docsTab=%q", panel.section, cosIAGetState().docsTab)
	}
	// 回到规则摘要 tab，继续验证加载/错误/空态。
	if err := tt.Click("规则"); err != nil {
		t.Fatalf("回规则 tab 失败: %v", err)
	}
	tt.Frame()
	if wb.rightTab != cosWBRightTabRules || panel.section != cosSecInbox {
		t.Fatalf("回规则摘要后 rightTab=%q section=%q，want rules/inbox", wb.rightTab, panel.section)
	}
	// 加载中：如实提示，不造假规则。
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
	panel.brief = &cosBrief{}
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
	if !strings.Contains(texts, "再显示 2 项") || !strings.Contains(texts, "自动运行") {
		t.Fatalf("默认应展开右栏\n%s", texts)
	}
	if err := tt.Click("收起右栏"); err != nil {
		t.Fatalf("点收起右栏失败: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !wb.rightCollapsed {
		t.Fatal("点收起后 rightCollapsed 应为 true")
	}
	for _, gone := range []string{"再显示 2 项", "自动运行", "暂时没有安排后续提醒的事"} {
		if strings.Contains(texts, gone) {
			t.Errorf("收起后右栏内容 %q 不应再显示\n%s", gone, texts)
		}
	}
	for _, want := range []string{"运营经理", "有 1 件事需要你拍板；另外 7 件正在处理，1 件在等结果。今天已关闭 2 件。", "发送", "展开右栏"} {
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
	if !strings.Contains(texts, "再显示 2 项") || !strings.Contains(texts, "自动运行") {
		t.Errorf("展开后右栏应恢复\n%s", texts)
	}
	if cosWBRightExactTexts(tt.Texts(), "展开右栏") {
		t.Errorf("展开后不应再显示「展开右栏」\n%s", texts)
	}
	// 模块选择跨收起/展开保留：看板由 section 派生，收起再展开仍回看板。
	if err := tt.Click("看板"); err != nil {
		t.Fatalf("点看板 tab 失败: %v", err)
	}
	tt.Frame()
	if panel.section != cosSecBrief {
		t.Fatalf("看板 tab 后 section = %q，want brief", panel.section)
	}
	if err := tt.Click("收起右栏"); err != nil {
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
	if panel.section != cosSecBrief || !strings.Contains(texts, "11 环全部未接入") {
		t.Errorf("展开后应保留看板 section 与真实内容\n%s", texts)
	}
	// 换租户：单例 tab / 收起 / … 菜单状态重置为默认（待办、展开）。
	wb.rightTab = cosWBRightTabRules
	wb.rightCollapsed = true
	wb.rightMenuOpen = true
	a.cosWBSyncTenant(&cosPanel{client: &cosClient{tenant: "TEN-OTHER"}})
	if wb.rightTab != "" || wb.rightCollapsed || wb.rightMenuOpen || wb.tenant != "TEN-OTHER" {
		t.Fatalf("换租户后右栏状态未重置：tab=%q collapsed=%v menu=%v tenant=%q", wb.rightTab, wb.rightCollapsed, wb.rightMenuOpen, wb.tenant)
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
	if !strings.Contains(texts, "需要你决定") || !strings.Contains(texts, "待办") {
		t.Errorf("无人车应安全退化回原待办右栏（不受 tab/收起影响）\n%s", texts)
	}
	for _, bad := range []string{"看板", "规则", "展开右栏", "收起右栏", "待办 / 看板"} {
		if cosWBRightExactTexts(tt.Texts(), bad) {
			t.Errorf("无人车不应出现新 tab/收起入口 %q\n%s", bad, texts)
		}
	}
}
