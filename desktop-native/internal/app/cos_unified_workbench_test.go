package app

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

func cosWBTestData(todo int) *cosWorkInboxResp {
	items := make([]cosWorkInboxItem, 0, todo+1)
	for i := 0; i < todo; i++ {
		if i == 0 {
			items = append(items, cosWorkInboxItem{
				ID: "card:CC-1", Kind: "card", State: "todo", RoleKey: "运营经理",
				Title: "10720 申请改期到 12-31", Subject: "SO-10720", ObjectID: "10720",
				Customer: "石器时代", RuleID: "R10", Actions: []string{"approve", "reject"},
				RefID: "CC-1", WaitedMinutes: 42,
			})
			continue
		}
		items = append(items, cosWorkInboxItem{
			ID: fmt.Sprintf("flow:SWF-%d", i+1), Kind: "flow", State: "todo", RoleKey: "运营经理",
			Title: fmt.Sprintf("第%d件待确认：SO-%d", i+1, 10000+i), Subject: fmt.Sprintf("SO-%d", 10000+i),
			ObjectID: "10720", Customer: "石器时代", RuleID: "R10", Actions: []string{"advance"},
			RefID: fmt.Sprintf("SWF-%d", i+1), WaitedMinutes: i,
		})
	}
	items = append(items, cosWorkInboxItem{
		ID: "flow:SWF-WAIT", Kind: "flow", State: "waiting", RoleKey: "运营经理",
		Title: "等待源端发齐回读：SO-WAIT-1", ObjectID: "SO-WAIT-1", RuleID: "R10", WaitedMinutes: 130,
	})
	return &cosWorkInboxResp{
		AsOfLabel: "16:40",
		Counts:    cosWorkInboxCounts{Todo: todo, Waiting: 1, DoneToday: 3},
		Roles: []cosWorkInboxRole{
			{Key: "运营经理", Label: "运营经理", Todo: todo, Waiting: 1, DoneToday: 2},
			{Key: "财务经理", Label: "财务经理", Todo: 1, DoneToday: 1},
		},
		Items: items,
	}
}

func cosWBTestGlobals(t *testing.T, panel *cosPanel, data *cosWorkInboxResp) (*cosWorkInboxState, *cosWBState) {
	t.Helper()
	oldWI, oldWB := cosWISt, cosWBSt
	t.Cleanup(func() { cosWISt, cosWBSt = oldWI, oldWB })
	wi := &cosWorkInboxState{
		tenant: "TEN-WI", data: data, role: "运营经理",
		busy: map[string]bool{}, actErr: map[string]string{},
	}
	wb := &cosWBState{
		tenant: "TEN-WI", roleTenant: "TEN-WI", rolePinned: true,
		chat: map[string][]cosWorkChatMsg{},
	}
	cosWISt, cosWBSt = wi, wb
	return wi, wb
}

func cosWBRenderTester(t *testing.T, a *App, panel *cosPanel) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(1000).Children(func() {
			a.cosUnifiedWorkbenchContent(c, panel, themeLightForTest())
		})
	}, 1520, 1020)
	tt.Frame()
	return tt
}

func TestCosUnifiedWorkbenchRenderAndFold(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(8))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"运营经理", "需要你选择 1 · 进行中 7 · 等待中 1 · 已关闭 2",
		"现在需要你选择 1 件、进行中 7 件，等待中 1 件；今日已关闭 2 件。",
		"10720 申请改期到 12-31",
		"待办清单已在右侧按状态分组列出（待办 8 件 · 等待中 1 件）；点右栏一条直接打开处理窗口。",
		"再显示 2 项", "需要你选择", "进行中", "等待中", "已计划", "已关闭", "自动化",
		"发送",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("新工作台缺 %q\n%s", want, texts)
		}
	}
	// 第 6 件默认不铺在右侧；旧页的重复导航/个人企业切换/常驻催办 note 不该出现。
	for _, bad := range []string{"第7件待确认", "岗位频道", "个人", "工作区", "已催一下", "岗位收件箱"} {
		if strings.Contains(texts, bad) {
			t.Errorf("新工作台不应出现 %q\n%s", bad, texts)
		}
	}
	if err := tt.Click("再显示 2 项"); err != nil {
		t.Fatalf("点击显示其余失败: %v", err)
	}
	tt.Frame()
	expanded := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(expanded, "第7件待确认") || !strings.Contains(expanded, "第8件待确认") {
		t.Errorf("展开后应显示其余待办\n%s", expanded)
	}
	// 角色过滤：切到财务经理，列表只剩财务的那一条，摘要标题也换人。
	wi.role = "财务经理"
	wb.rolePinned = true
	wb.selectedID = ""
	tt.Frame()
	fin := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(fin, "财务经理") || strings.Contains(fin, "第2件待确认") {
		t.Errorf("财务岗位过滤没生效\n%s", fin)
	}
}

func TestCosUnifiedWorkbenchApprovalsNeverFoldAndRowsHaveKindGlyph(t *testing.T) {
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	data := cosWBTestData(8)
	// 把待确认卡放到列表最后：右栏必须仍先显示全部审批（永不折），其余最多 5 条。
	card := data.Items[0]
	rest := append([]cosWorkInboxItem{}, data.Items[1:]...)
	data.Items = append(rest, card)
	_, wb := cosWBTestGlobals(t, panel, data)
	wb.showMore = false
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "10720 申请改期到 12-31") {
		t.Errorf("待确认卡（审批）不应被折叠到 5 条之外\n%s", texts)
	}
	if !strings.Contains(texts, "再显示 2 项") {
		t.Errorf("非卡片待办 7 条，默认显示 5 条后应显示其余 2 项\n%s", texts)
	}
	if strings.Contains(texts, "第8件待确认") {
		t.Errorf("非卡片第 8 项不应默认展开\n%s", texts)
	}
	if !strings.Contains(texts, "☑") || !strings.Contains(texts, "↻") {
		t.Errorf("右栏行缺 kind 图标（☑ 审批 / ↻ 流程）\n%s", texts)
	}
}

func TestCosUnifiedWorkbenchFlowBoardJump(t *testing.T) {
	oldBoard := cosboardSt
	t.Cleanup(func() { cosboardSt = oldBoard })
	cosboardSt = &cosboardState{fetching: true}
	cosTreatTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	// Orca 式右栏：点条目直接开处理窗口（不再顶部挂当前事项详情）。
	if err := tt.Click("SO-10001"); err != nil {
		t.Fatalf("点击右栏流程行失败: %v", err)
	}
	tt.Frame()
	if st := cosTreatGet(); !st.open || st.item.ID != "flow:SWF-2" || st.origin != "right" {
		t.Fatalf("右栏流程行应打开 flow:SWF-2 处理窗口，got open=%v id=%q origin=%q", st.open, st.item.ID, st.origin)
	}
	if wb.selectedID != "flow:SWF-2" {
		t.Fatalf("selectedID = %q, want flow:SWF-2", wb.selectedID)
	}
	mt := cosTreatRender(t, a, panel)
	texts := strings.Join(mt.Texts(), "\n")
	for _, want := range []string{"第2件待确认：SO-10001", "标记本步完成", "去流程看板", "看订单"} {
		if !strings.Contains(texts, want) {
			t.Errorf("流程事项详情缺 %q\n%s", want, texts)
		}
	}
	if err := mt.Click("去流程看板"); err != nil {
		t.Fatalf("点击去流程看板失败: %v", err)
	}
	if got := cosboardGetState().rule; got != "R10" {
		t.Fatalf("流程看板规则过滤 = %q，want R10", got)
	}
	if panel.section != cosSecBoard {
		t.Fatalf("section = %q，want %q", panel.section, cosSecBoard)
	}
}

func TestCosUnifiedWorkbenchViewerReadOnly(t *testing.T) {
	cosTreatTestReset(t)
	c := &cosClient{tenant: "TEN-WI", role: "viewer", roleLabel: "销售经理", userID: "USR-V"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	wi, _ := cosWBTestGlobals(t, panel, cosWBTestData(3))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, bad := range []string{"标记本步完成"} {
		if strings.Contains(texts, bad) {
			t.Errorf("viewer 不应出现写动作 %q\n%s", bad, texts)
		}
	}
	// 只读说明在统一处理窗口里（点条目不写数据）。
	it, ok := cosWBFindInboxItem(wi.data, "flow:SWF-2")
	if !ok {
		t.Fatal("fixture 缺 flow:SWF-2")
	}
	a.cosTreatOpen(panel, it, "workbench")
	mt := cosTreatRender(t, a, panel)
	modal := strings.Join(mt.Texts(), "\n")
	if !strings.Contains(modal, "只读账号") {
		t.Errorf("viewer 处理窗口应提示只读\n%s", modal)
	}
	if _, ok := mt.Find("标记本步完成"); ok {
		t.Errorf("viewer 处理窗口不应出现写按钮\n%s", modal)
	}
}

func TestCosUnifiedWorkbenchSendUsesChatWithRole(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 工作台进入时幂等拉一次通知（右侧「通知」tab/未读角标）；本用例只验证发送与 SSE 消费。
		if r.URL.Path == "/v1/tenants/TEN-WI/slack/mentions" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[],"count":0}`)
			return
		}
		if r.URL.Path == "/v1/tenants/TEN-WI/slack/automation-rules" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[],"count":0}`)
			return
		}
		if r.URL.Path == "/v1/tenants/TEN-WI/autopilot/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"last_run_at":"2026-12-30T03:20:00Z","open_auto_delegations":2,"throttle_seconds":600}`)
			return
		}
		if r.URL.Path == "/v1/tenants/TEN-WI/order-patrol" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, cosPatrolTestLatestJSON())
			return
		}
		if r.URL.Path == "/v1/tenants/TEN-WI/workspace/members" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[],"count":0}`)
			return
		}
		if r.URL.Path != "/v1/tenants/TEN-WI/chat/stream" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"status\",\"text\":\"正在读取当前页面上下文并分析问题…\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"tool\",\"tool\":\"query_work_inbox\",\"args\":{\"role_label\":\"运营经理\"},\"chars\":128}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"view\",\"view\":{\"key\":\"work_inbox\",\"label\":\"工作台\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"item\",\"item\":{\"id\":\"flow:SWF-2\",\"type\":\"flow\",\"state\":\"todo\",\"role_key\":\"运营经理\",\"title\":\"协议待办：SO-10001\",\"rule_id\":\"R10\",\"actions\":[\"advance\"],\"object\":{\"id\":\"10001\",\"order_no\":\"SO-10001\"}}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"card\",\"card\":{\"id\":\"CC-1\",\"work_item_id\":\"card:CC-1\",\"title\":\"协议确认卡：10720\",\"state\":\"todo\",\"actions\":[\"approve\",\"reject\"],\"object\":{\"id\":\"10720\"}}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"R10 还有 117 件\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"delta\",\"text\":\"待确认。\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"R10 还有 117 件待确认。\",\"model\":\"deepseek-flash\",\"trace_id\":\"TRACE-WB\",\"tool_trace\":[{\"tool\":\"query_work_inbox\",\"result_chars\":128}]}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	wi, wb := cosWBTestGlobals(t, panel, cosWBTestData(8))
	wb.rightCollapsed = true // 本用例验会话消费 SSE 意见卡：右栏收起时中间才画卡片（展开时去重）
	a := &App{}
	a.cosWBSend(panel, "R10 还有多少没确认？")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !wb.busy && len(wb.chat[wi.role]) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	msgs := wb.chat[wi.role]
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Role != "assistant" {
		t.Fatalf("messages = %+v", msgs)
	}
	if msgs[1].Text != "R10 还有 117 件待确认。" || msgs[1].TraceID != "TRACE-WB" || len(msgs[1].Tools) != 1 {
		t.Fatalf("assistant msg = %+v", msgs[1])
	}
	ctx, _ := gotBody["context"].(map[string]any)
	if ctx["role_label"] != "运营经理" || ctx["screen"] != cosSecInbox {
		t.Errorf("context = %+v，want role_label/screen", ctx)
	}
	if gotBody["mode"] != "ledger" {
		t.Errorf("mode = %v", gotBody["mode"])
	}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "R10 还有 117 件待确认。") || !strings.Contains(texts, "已查询") {
		t.Errorf("会话渲染缺回答/工具来源\n%s", texts)
	}
	// 结构化待办渲染成意见卡：长模板压成「主行 SO-10001 + 副行动作 · 规则」，并带动作按钮。
	if !strings.Contains(texts, "SO-10001") || !strings.Contains(texts, "协议待办 · R10") ||
		!strings.Contains(texts, "标记本步完成") || !strings.Contains(texts, "协议确认卡：10720") || !strings.Contains(texts, "待拍板") {
		t.Errorf("会话未消费 SSE view/item/card 结构化事件\n%s", texts)
	}
}

func TestCosUnifiedWorkbenchSidebarNav(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-", section: cosSecInbox}
	cosMainSt = panel
	cosWBTestGlobals(t, panel, cosWBTestData(3))
	if !cosWorkbenchSidebarActive() {
		t.Fatal("工作台 section 应启用统一侧栏")
	}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(300).Height(900).Children(func() {
			a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
			a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
		})
	}, 320, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 岗位 Agent 侧栏只留：岗位列表 + 自动调度 + 全部岗位；全局功能模块在右栏顶部，左 rail 已删除。
	for _, want := range []string{"工作台", "运营经理", "自动调度", "全部岗位"} {
		if !strings.Contains(texts, want) {
			t.Errorf("工作台侧栏缺 %q\n%s", want, texts)
		}
	}
	for _, moved := range []string{"全部功能", "看板", "订单", "客户", "库存", "分析", "资料", "设置"} {
		if strings.Contains(texts, moved) {
			t.Errorf("工作台侧栏不应再出现 %q（功能模块在右栏顶部）\n%s", moved, texts)
		}
	}
	for _, bad := range []string{"分区导航", "个人", "工作区"} {
		if strings.Contains(texts, bad) {
			t.Errorf("工作台侧栏不应出现 %q\n%s", bad, texts)
		}
	}
}

func TestCosUnifiedWorkbenchSidebarStaysOnSixViews(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	for _, sec := range []string{cosSecInbox, cosSecBrief, cosSecOrders, cosSecCustomers, cosSecInventory, cosSecAnalysis, cosSecWorkspaceFiles} {
		cosMainSt = &cosPanel{section: sec, client: &cosClient{tenant: "TEN-WI"}}
		if !cosWorkbenchSidebarActive() {
			t.Errorf("section %q 应保留统一工作台侧栏（不再切回旧分区导航）", sec)
		}
	}
	cosMainSt = &cosPanel{section: cosSecSettings, client: &cosClient{tenant: "TEN-WI"}}
	if cosWorkbenchSidebarActive() {
		t.Fatal("设置页仍应走原壳侧栏")
	}
}

func TestCosChatStreamParsesStructuredWorkbenchEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"view\",\"view\":{\"key\":\"work_inbox\",\"label\":\"工作台\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"item\",\"item\":{\"id\":\"card:CC-1\",\"type\":\"card\",\"title\":\"改期\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"card\",\"card\":{\"id\":\"CC-1\",\"title\":\"改期\",\"actions\":[\"approve\"]}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"done\",\"response\":{\"answer\":\"ok\",\"model\":\"m\",\"trace_id\":\"T\"}}\n\n")
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-WI"}
	var got []cosChatStreamEvent
	resp, err := c.aiChatStreamContext("", "", "今天要做什么", nil, map[string]any{"screen": "work_inbox"}, func(ev cosChatStreamEvent) {
		got = append(got, ev)
	})
	if err != nil || resp == nil || resp.Answer != "ok" {
		t.Fatalf("stream err=%v resp=%+v", err, resp)
	}
	if len(got) != 4 {
		t.Fatalf("events = %d, want 4", len(got))
	}
	if got[0].Type != "view" || got[0].View["label"] != "工作台" {
		t.Fatalf("view event = %+v", got[0])
	}
	if got[1].Type != "item" || got[1].Item["id"] != "card:CC-1" {
		t.Fatalf("item event = %+v", got[1])
	}
	if got[2].Type != "card" || got[2].Card["id"] != "CC-1" {
		t.Fatalf("card event = %+v", got[2])
	}
}

func TestCosUnifiedWorkbenchUVDNavUsesRealFunctions(t *testing.T) {
	oldMain := cosMainSt
	t.Cleanup(func() { cosMainSt = oldMain })
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", roleLabel: "所有者", userID: "USR-UVD"}
	panel := &cosPanel{client: c, prefix: "uvd-", section: cosSecBrief}
	cosMainSt = panel
	for _, sec := range []string{
		cosSecWorkbench, cosSecPatrol, cosSecBrief, cosSecOpsAlerts, cosSecNotify,
		cosSecReconcile, cosSecVehicles, cosSecPlan, cosSecBilling, cosSecVehicleOps,
		cosSecWorkLedger, cosSecWorkspaceFiles,
	} {
		cosMainSt.section = sec
		if !cosWorkbenchSidebarActive() {
			t.Errorf("无人车 section %q 应保留统一侧栏", sec)
		}
	}
	// 盛包专属的订单中心：无人车不进入统一侧栏（订单中心是 shengbao-waylink 数据源）。
	cosMainSt.section = cosSecOrders
	if cosWorkbenchSidebarActive() {
		t.Fatal("无人车订单中心不应由无人车统一侧栏接管（订单是盛包数据源）")
	}
	// 设置首页与设置成员页留在新统一壳（左侧仍是无人车「真实功能」列）。
	cosMainSt.section = cosSecSettings
	if !cosWorkbenchSidebarActive() {
		t.Fatal("无人车设置首页应留在统一侧栏")
	}
	for _, sec := range []string{cosSecMembers, cosSecRules, cosSecMy2FA} {
		cosMainSt.section = sec
		if !cosWorkbenchSidebarActive() {
			t.Errorf("无人车设置成员页 %q 应留在统一侧栏", sec)
		}
	}
	cosMainSt.section = cosSecBrief
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(320).Height(900).Children(func() {
			a.cosWorkbenchSidebarHeader(ctx, themeLightForTest())
			a.cosWorkbenchSidebarNav(ctx, themeLightForTest())
		})
	}, 340, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"无人车运营", "真实功能", "12 项", "工作台", "巡检", "与运营 Agent 对话",
		"今日运营 · 任务与车辆", "任务、车辆与今日运营看板", "报警 / 待卸确认", "通知",
		"财务对账", "车辆", "排布", "计费", "线路车效", "工作账本", "工作区文件",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("无人车侧栏缺真实功能 %q\n%s", want, texts)
		}
	}
	if got := strings.Count(texts, "真实功能"); got != 1 {
		t.Errorf("无人车侧栏应只出现一次真实功能分组标题，实际 %d 次\n%s", got, texts)
	}
	if strings.Contains(texts, "不显示假的 0") {
		t.Errorf("侧栏不应再显示开发口径的免责声明\n%s", texts)
	}
	for _, bad := range []string{"运营经理", "供应经理", "财务经理", "自动调度", "需要你 0", "流程看板", "客户", "库存", "分析", "订单 / 任务"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无人车侧栏不应出现盛包专属/假零入口 %q\n%s", bad, texts)
		}
	}
}

// ② 无人车深链/⌘K 误入「岗位 Agent」收件箱：不拉盛包 work-inbox、不渲染 0/0 岗位/自动调度，
// 主区=无人车运营 Agent 会话（真实今日运营在右栏）。
func TestCosUnifiedWorkbenchContentUnmannedNoWorkInbox(t *testing.T) {
	oldWI, oldUnmanned, oldOps := cosWISt, cosUnmannedSt, cosOpsAlertsSt
	t.Cleanup(func() { cosWISt, cosUnmannedSt, cosOpsAlertsSt = oldWI, oldUnmanned, oldOps })
	// 即使预先塞了盛包 work-inbox 数据，无人车也绝不渲染它。
	cosWISt = &cosWorkInboxState{tenant: "TEN-UVD", data: cosWBTestData(3), role: "运营经理", busy: map[string]bool{}, actErr: map[string]string{}}
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD",
		tasks:  &cosPlatformTasks{Day: "2026-12-30", Total: 463, Counts: map[string]int{"enroute": 1, "completed": 227, "cancelled": 181, "planned": 6}, Source: "platform"},
		veh:    &cosVehicleSummary{Total: 98, Counts: map[string]int{"online": 1, "charging": 20, "offline": 29}, LowBattery: 13},
	}
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: &cosOpsAlerts{}}
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}
	panel := &cosPanel{client: c, prefix: "uvd-"}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(1400).Height(900).Children(func() {
			a.cosUnifiedWorkbenchContent(ctx, panel, themeLightForTest())
		})
	}, 1420, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "无人车运营 Agent") {
		t.Errorf("无人车工作台应渲染无人车运营 Agent 会话\n%s", texts)
	}
	for _, bad := range []string{"运营经理", "需要你", "自动调度", "10720 申请改期到 12-31", "岗位 Agent", "流程看板"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无人车工作台不应渲染盛包岗位 Agent %q\n%s", bad, texts)
		}
	}
}

// ②b 无人车聊天线程身份：主区会话与发送共用「无人车运营」角色键/名，不落到盛包「全部」键；
// 并有专属车图标（不回退到通用 users 图标）。
func TestCosWBChatRoleKeyUVD(t *testing.T) {
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", roleLabel: "运营", userID: "USR-UVD"}
	panel := &cosPanel{client: c}
	if got := cosWBChatRoleKey(panel); got != "无人车运营" {
		t.Fatalf("无人车聊天角色键 = %q, want 无人车运营", got)
	}
	if got := cosWBChatRoleLabel(panel); got != "无人车运营" {
		t.Fatalf("无人车聊天角色名 = %q, want 无人车运营", got)
	}
	if ic := cosWBRoleIcon("无人车运营"); ic == nil || ic == luUsers {
		t.Fatalf("无人车运营应有专属图标（车），不得回退到通用 users 图标")
	}
}

// ③ 无人车 owner 工作台角标 = 真实待审批数（不是假的 0）：2 张待批 → 2。
func TestCosUVDWorkbenchBadgeUsesRealApprovals(t *testing.T) {
	s := &cosPanel{
		authed: true,
		client: &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"},
		approvals: []cosApproval{
			{ID: "AP-1", Status: "pending"},
			{ID: "AP-2", Status: "pending"},
		},
	}
	if got := cosWorkbenchBadgeTotal(s); got != 2 {
		t.Fatalf("无人车 owner 工作台角标 = %d，want 2（待审批 2 条，来自真实审批）", got)
	}
	// viewer 只看不批：可批数为 0，但也不编数。
	v := &cosPanel{
		authed: true,
		client: &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "viewer", userID: "USR-V"},
		approvals: []cosApproval{
			{ID: "AP-1", Status: "pending"},
		},
	}
	if got := cosWorkbenchBadgeTotal(v); got != 0 {
		t.Fatalf("viewer 工作台角标 = %d，want 0（不在审批分工，不冒充待办）", got)
	}
}

// ④ 切租户清空工作台状态，不串租户数据。
func TestCosWBSyncTenantResetsOnSwitch(t *testing.T) {
	oldWB := cosWBSt
	t.Cleanup(func() { cosWBSt = oldWB })
	cosWBSt = &cosWBState{
		tenant: "TEN-A", roleTenant: "TEN-A", rolePinned: true, selectedID: "card:1",
		chat: map[string][]cosWorkChatMsg{"运营经理": {{Role: "user", Text: "R10 还有多少没确认？"}}},
	}
	c := &cosClient{tenant: "TEN-B", tenantName: "盛包"}
	panel := &cosPanel{client: c}
	a := &App{}
	if got := a.cosWBSyncTenant(panel); got != "TEN-B" {
		t.Fatalf("sync tenant = %q，want TEN-B", got)
	}
	wb := cosWBGet()
	if wb.tenant != "TEN-B" || wb.rolePinned || wb.selectedID != "" || len(wb.chat) != 0 || wb.input != "" {
		t.Fatalf("切租户后工作台状态未清（残留跨租户数据）：%+v", wb)
	}
}

// 无人车「工作台」(cosSecWorkbench) = AI 会话主场（无人车运营 Agent）+ 右栏真实今日运营（任务与车辆），
// 绝不渲染盛包订单任务闭环台。
func TestCosWorkbenchHomeContentUnmannedUsesBrief(t *testing.T) {
	oldUnmanned, oldOps := cosUnmannedSt, cosOpsAlertsSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt = oldUnmanned, oldOps })
	cosUnmannedSt = &cosUnmannedState{
		tenant: "TEN-UVD",
		tasks: &cosPlatformTasks{
			Day:    "2026-12-30",
			Total:  463,
			Counts: map[string]int{"enroute": 1, "completed": 227, "cancelled": 181, "planned": 6},
			Items:  []cosPlatformTask{{TaskNo: "T-1", Status: "enroute", Origin: "A", Dest: "B", PlateNo: "鲁B30054T", PlannedDepartAt: "2026-12-30T09:00:00"}},
			Source: "platform",
		},
		veh: &cosVehicleSummary{Total: 98, Counts: map[string]int{"online": 1, "charging": 20, "offline": 29}, LowBattery: 13, Maintenance: 2},
		screen: &cosScreenBrief{
			Title: "值班解释",
			Lines: []cosScreenBriefLine{{Tone: "warn", Text: "待你拍板的审批 2 条、未结任务 3 条"}},
		},
	}
	cosOpsAlertsSt = &cosOpsAlertsState{tenant: "TEN-UVD", data: &cosOpsAlerts{}, at: time.Now()}
	c := &cosClient{tenant: "TEN-UVD", tenantName: "无人车运营台账", role: "owner", userID: "USR-UVD"}
	panel := &cosPanel{client: c, prefix: "uvd-", section: cosSecWorkbench}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(1000).Children(func() {
			a.cosWorkbenchHomeContent(ctx, panel, themeLightForTest())
		})
	}, 920, 1020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"无人车运营 Agent", "当前没有报警；右栏「今日运营」可查任务与车辆。", "463", "98", "13", "进行中与待发任务",
		"待你拍板的审批 2 条、未结任务 3 条", "排车 / 派车 / 换车 / 装卸确认",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("无人车工作台缺真实今日运营内容 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "今日运营 · 任务与车辆（无人车）") {
		t.Errorf("无人车右栏嵌入态不应重复模块大标题\n%s", texts)
	}
	for _, bad := range []string{"订单任务", "流程看板", "岗位 Agent", "需要你 0", "当前租户没有该数据源"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无人车工作台不应出现盛包文案 %q\n%s", bad, texts)
		}
	}
}

// 盛包「工作台」仍渲染岗位首页（订单任务闭环台），不被无人车分支接管。
func TestCosWorkbenchHomeContentShengbaoUsesRoleHome(t *testing.T) {
	oldUnmanned, oldOps, oldRH := cosUnmannedSt, cosOpsAlertsSt, cosRoleHomeSt
	t.Cleanup(func() { cosUnmannedSt, cosOpsAlertsSt, cosRoleHomeSt = oldUnmanned, oldOps, oldRH })
	cosUnmannedSt = nil // 盛包不应触到无人车数据
	cosOpsAlertsSt = &cosOpsAlertsState{}
	cosRoleHomeSt = nil // 走默认 owner「订单任务」tab
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-SB", tenantName: "盛包", role: "owner", userID: "USR-OWNER"}
	panel := &cosPanel{client: c, prefix: "sb-", section: cosSecWorkbench}
	a := &App{}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Width(900).Height(1000).Children(func() {
			a.cosWorkbenchHomeContent(ctx, panel, themeLightForTest())
		})
	}, 920, 1020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "今日运营 · 任务与车辆") {
		t.Errorf("盛包工作台不应渲染无人车今日运营\n%s", texts)
	}
	if !strings.Contains(texts, "订单任务") {
		t.Errorf("盛包工作台应渲染岗位首页（订单任务 tab）\n%s", texts)
	}
}

// ⑥ 无人车统一侧栏入口只映射真实分区，不含盛包专属分区；且不重复。
func TestCosUVDNavItemsAvoidShengbaoSections(t *testing.T) {
	shengbao := map[string]bool{
		cosSecOrders: true, cosSecCustomers: true, cosSecInventory: true,
		cosSecAnalysis: true, cosSecKPI: true, cosSecAlerts: true, cosSecBoard: true,
		cosSecRules: true, cosSecOrderMonitor: true, cosSecFollow: true,
	}
	seen := map[string]bool{}
	if len(cosUVDNavItems) == 0 {
		t.Fatal("无人车统一侧栏不应为空")
	}
	for _, it := range cosUVDNavItems {
		if shengbao[it.sec] {
			t.Errorf("无人车统一侧栏不应含盛包专属分区 %q", it.sec)
		}
		if it.label == "" {
			t.Errorf("无人车统一侧栏分区 %q 缺显示名", it.sec)
		}
		if seen[it.sec] {
			t.Errorf("无人车统一侧栏重复分区 %q", it.sec)
		}
		seen[it.sec] = true
	}
	// 关键真实分区必须都在（今日运营/报警/财务对账/车辆）。
	for _, sec := range []string{cosSecBrief, cosSecOpsAlerts, cosSecReconcile, cosSecVehicles} {
		if !seen[sec] {
			t.Errorf("无人车统一侧栏缺真实分区 %q", sec)
		}
	}
}
