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
		"运营经理", "需要你 8 · 等待中 1 · 今日完成 2",
		"现在有 8 件需要你处理，另有 1 件等待中；今日已完成 2 件。",
		"10720 申请改期到 12-31", "第2件待确认：SO-10001", "第3件待确认：SO-10002",
		"其余 5 件按分组折叠在右侧「待办」",
		"6 / 8 已显示", "显示其余 2 项", "当前事项", "批准", "驳回", "看订单",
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
	if err := tt.Click("显示其余 2 项"); err != nil {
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
	if !strings.Contains(texts, "显示其余 2 项") {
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
	c := &cosClient{tenant: "TEN-WI", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	_, wb := cosWBTestGlobals(t, panel, cosWBTestData(3))
	wb.selectedID = "flow:SWF-2" // 选一个流程项
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"第2件待确认：SO-10001", "标记本步完成", "去流程看板", "看订单"} {
		if !strings.Contains(texts, want) {
			t.Errorf("流程事项详情缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("去流程看板"); err != nil {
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
	c := &cosClient{tenant: "TEN-WI", role: "viewer", roleLabel: "销售经理", userID: "USR-V"}
	panel := &cosPanel{client: c, prefix: "wbt-"}
	cosWBTestGlobals(t, panel, cosWBTestData(3))
	a := &App{}
	tt := cosWBRenderTester(t, a, panel)
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "只读账号：等待审批人/负责人处理") {
		t.Errorf("viewer 应提示只读\n%s", texts)
	}
	for _, bad := range []string{"标记本步完成"} {
		if strings.Contains(texts, bad) {
			t.Errorf("viewer 不应出现写动作 %q\n%s", bad, texts)
		}
	}
}

func TestCosUnifiedWorkbenchSendUsesChatWithRole(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	if !strings.Contains(texts, "R10 还有 117 件待确认。") || !strings.Contains(texts, "已查台账") {
		t.Errorf("会话渲染缺回答/工具来源\n%s", texts)
	}
	if !strings.Contains(texts, "协议待办：SO-10001") || !strings.Contains(texts, "协议确认卡：10720") || !strings.Contains(texts, "待拍板") {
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
	// 岗位 Agent 侧栏只留：岗位列表 + 自动调度 + 全部岗位；全局功能入口移到最左极窄 rail
	// （cos_wb_rail.go / TestCosWorkbenchRail*）。
	for _, want := range []string{"工作台", "运营经理", "自动调度", "全部岗位"} {
		if !strings.Contains(texts, want) {
			t.Errorf("工作台侧栏缺 %q\n%s", want, texts)
		}
	}
	for _, moved := range []string{"全部功能", "看板", "订单", "客户", "库存", "分析", "资料", "设置"} {
		if strings.Contains(texts, moved) {
			t.Errorf("工作台侧栏不应再出现 %q（已移到最左 rail）\n%s", moved, texts)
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
		cosSecWorkbench, cosSecBrief, cosSecOpsAlerts, cosSecNotify, cosSecOrders,
		cosSecReconcile, cosSecVehicles, cosSecPlan, cosSecBilling, cosSecVehicleOps,
		cosSecWorkLedger, cosSecWorkspaceFiles,
	} {
		cosMainSt.section = sec
		if !cosWorkbenchSidebarActive() {
			t.Errorf("无人车 section %q 应保留统一侧栏", sec)
		}
	}
	cosMainSt.section = cosSecSettings
	if cosWorkbenchSidebarActive() {
		t.Fatal("设置页不应由无人车统一侧栏接管")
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
		"无人车运营", "今日运营 · 任务与车辆", "报警 / 待卸确认", "订单 / 任务",
		"财务对账", "车辆", "排布", "计费", "线路车效", "工作账本", "工作区文件",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("无人车侧栏缺真实功能 %q\n%s", want, texts)
		}
	}
	for _, bad := range []string{"运营经理", "供应经理", "财务经理", "自动调度", "需要你 0", "流程看板", "客户", "库存", "分析"} {
		if strings.Contains(texts, bad) {
			t.Errorf("无人车侧栏不应出现盛包专属/假零入口 %q\n%s", bad, texts)
		}
	}
}
