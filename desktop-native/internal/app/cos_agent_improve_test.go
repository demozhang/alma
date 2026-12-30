package app

// Agent 自主改进页守卫（2026-12-30）：
//   - 渲染：Orca 工具栏/提示带/通栏列表下仍展示真实摘要数字、kind/status 筛选、行字段、详情与边界脚注；
//   - 交互：点行进入详情（provider 注册 + 统一标题带返回）、只读角色无运行按钮；
//   - 客户端：GET 查询参数、POST 运行巡检路径。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosAgentImproveTestRows() []cosAgentImproveRow {
	return []cosAgentImproveRow{
		{
			ID: "WI-1", Kind: "inventory_reconcile", KindLabel: "库存核账", ItemID: "6209",
			Title: "负库存核账 · 烤五行 · -8件 · 有入库仍为负", Status: "open", StatusLabel: "待处理",
			Priority: 1, PriorityLabel: "高", Role: "warehouse", RoleLabel: "仓管",
			OpenedLabel: "2026-12-30 21:00", DueLabel: "2026-12-31 21:00",
			LastSyncedLabel: "2026-12-30 21:00",
			LinkType:        "inventory_balance", LinkID: "6209", LinkLabel: "核账建议：核对入库数量、出库及后续耗用",
			NextAction: "按核账建议核对期初/入库或出库证据；确认前不改库存。",
		},
		{
			ID: "WI-2", Kind: "source_doc_missing", KindLabel: "源单补录", ItemID: "M-IN",
			Title: "补来源单号 · 入库 · 测试商品 · +10件", Status: "closed", StatusLabel: "已关闭",
			Priority: 2, PriorityLabel: "中", Role: "supply", RoleLabel: "供应",
			OpenedLabel: "2026-12-30 21:00", DueLabel: "2027-01-02 21:00",
			ClosedLabel: "2026-12-30 22:00", LastSyncedLabel: "2026-12-30 22:00",
			LinkType: "inventory_movement", LinkID: "M-IN", LinkLabel: "缺来源单号：采购单号/其他出库单号/批次/单价待补",
			NextAction: "补齐采购单号/其他出库单号/批次/单价；WayLink 不回写。",
		},
	}
}

func cosAgentImproveTestState(rows []cosAgentImproveRow) *cosAgentImproveState {
	return &cosAgentImproveState{
		tenant: "TEN-X", kind: "", status: "open",
		rows: rows,
		data: &cosAgentImproveResp{
			Summary: cosAgentImproveSummary{
				Tasks: cosAgentImproveTaskSummary{
					Total: 5, Open: 3, Closed: 2,
					ByKind: []cosAgentImproveKindCount{
						{Code: "inventory_reconcile", Label: "库存核账", Count: 3},
						{Code: "source_doc_missing", Label: "源单补录", Count: 2},
					},
				},
				Sources: cosAgentImproveSources{
					NegativeInventory: 239, SourceGap: 81, InboundMissing: 64, OutboundMissing: 17,
					SnapshotMax: "2026-12-30 10:37:43",
				},
				LastRun: &cosAgentImproveLastRun{
					AtLabel: "2026-12-30 21:00", Opened: 5, Updated: 0, Closed: 2,
				},
				Agent: cosAgentImproveAgent{
					AutoRun: "WayLink 同步成功且数据完整时自动巡检，间隔 60 分钟；也可手动运行。",
				},
			},
			Rows: rows, Total: 5, Limit: 50, Offset: 0,
			Caveats: []string{
				"Agent 只创建/更新/关闭本地工作项；不改 WayLink，不改库存/阈值/采购单，不自动补货。",
				"闭单依据当前 active 同步快照：负库存转非负、来源单号补齐或流水不再 active。",
			},
		},
	}
}

func TestCosAgentImproveRender(t *testing.T) {
	old := cosAgentImproveSt
	t.Cleanup(func() { cosAgentImproveSt = old })
	rows := cosAgentImproveTestRows()
	cosAgentImproveSt = cosAgentImproveTestState(rows)
	panel := &cosPanel{
		client: &cosClient{tenant: "TEN-X", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "agent-imp-",
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2200).Children(func() {
			a.cosAgentImproveContent(c, panel, themeLightForTest())
		})
	}, 1520, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"共 5 项", "待处理 3", "已关闭 2", "库存核账 3", "源单补录 2",
		"已加载 2 / 共 5 条",
		"来源负库存 239 条", "缺来源单号 81 条（入库 64 / 出库 17）",
		"上次 Agent 巡检 2026-12-30 21:00（新建 5 · 更新 0 · 闭单 2）",
		"WayLink 同步成功且数据完整时自动巡检，间隔 60 分钟；也可手动运行。",
		"运行 Agent 巡检",
		"全部 5", "库存核账 3", "源单补录 2",
		"待处理 3", "已关闭 2",
		"类型", "标题", "负责人", "优先级", "截止", "状态", "下一步",
		"负库存核账 · 烤五行 · -8件 · 有入库仍为负", "仓管", "高", "2026-12-31 21:00",
		"核账建议：核对入库数量、出库及后续耗用",
		"按核账建议核对期初/入库或出库证据；确认前不改库存。",
		"补来源单号 · 入库 · 测试商品 · +10件", "供应", "中", "已关闭",
		"Agent 只创建/更新/关闭本地工作项；不改 WayLink", "闭单依据当前 active 同步快照",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("Agent 改进页渲染缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	// Orca 通栏列表不再画 KPI 卡片；行动按钮收进详情页（列表行只点行进详情）。
	for _, gone := range []string{"待处理工作项", "去库存核账", "去库存流水"} {
		if strings.Contains(texts, gone) {
			t.Errorf("Agent 改进列表不应再出现 KPI 卡片/行内跳转按钮 %q\n--- texts ---\n%s", gone, texts)
		}
	}
	if got := cosAgentImproveCountOfKind([]cosAgentImproveKindCount{{Code: "x", Count: 7}}, "x"); got != 7 {
		t.Errorf("kind count = %d, want 7", got)
	}

	// 点行 → 详情：复用旧行全部真实信息（负责人/优先级/截止、下一步、证据、时间线、跳转）。
	if err := tt.Click("负库存核账 · 烤五行 · -8件 · 有入库仍为负"); err != nil {
		t.Fatalf("click first agent row: %v", err)
	}
	tt.Frame()
	if cosAgentImproveSt.openID != "WI-1" {
		t.Fatalf("openID = %q, want WI-1", cosAgentImproveSt.openID)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"负责人 仓管 · 优先级 高 · 截止 2026-12-31 21:00",
		"下一步：按核账建议核对期初/入库或出库证据；确认前不改库存。",
		"核账建议：核对入库数量、出库及后续耗用",
		"Agent 建单 2026-12-30 21:00 · 最后巡检 2026-12-30 21:00",
		"去库存核账",
		"类型", "库存核账", "工作项", "WI-1", "对象", "6209",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("Agent 详情页缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	for _, gone := range []string{"已加载 2 / 共 5 条", "运行 Agent 巡检"} {
		if strings.Contains(texts, gone) {
			t.Errorf("详情页不应仍显示列表工具栏/摘要 %q\n--- texts ---\n%s", gone, texts)
		}
	}

	// 已关闭行：详情显示闭单时间与完整证据，且不给去库存流水按钮。
	cosAgentImproveSt.openID = ""
	tt.Frame()
	if err := tt.Click("补来源单号 · 入库 · 测试商品 · +10件"); err != nil {
		t.Fatalf("click closed agent row: %v", err)
	}
	tt.Frame()
	if cosAgentImproveSt.openID != "WI-2" {
		t.Fatalf("openID = %q, want WI-2", cosAgentImproveSt.openID)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"负责人 供应 · 优先级 中 · 截止 2027-01-02 21:00",
		"下一步：补齐采购单号/其他出库单号/批次/单价；WayLink 不回写。",
		"缺来源单号：采购单号/其他出库单号/批次/单价待补",
		"Agent 建单 2026-12-30 21:00 · 最后巡检 2026-12-30 22:00 · 闭单 2026-12-30 22:00",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("已关闭 Agent 详情缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "去库存流水") {
		t.Errorf("已关闭的源单任务不应再显示去库存流水按钮：%s", texts)
	}

	// 只读角色：可查看列表与详情，但无「运行 Agent 巡检」按钮，提示只读说明。
	cosAgentImproveSt.openID = ""
	roPanel := &cosPanel{
		client: &cosClient{tenant: "TEN-X", role: "viewer", roleLabel: "销售经理", userID: "USR-RO"},
		prefix: "agent-imp-ro-",
	}
	roTT := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2200).Children(func() {
			a.cosAgentImproveContent(c, roPanel, themeLightForTest())
		})
	}, 1520, 2220)
	roTT.Frame()
	roTexts := strings.Join(roTT.Texts(), "\n")
	if !strings.Contains(roTexts, "只读账号可查看；运行巡检需 owner/运营。") {
		t.Errorf("只读角色应显示只读说明\n--- texts ---\n%s", roTexts)
	}
	if strings.Contains(roTexts, "运行 Agent 巡检") {
		t.Errorf("只读角色不应看到运行巡检按钮\n--- texts ---\n%s", roTexts)
	}
	if !strings.Contains(roTexts, "负库存核账 · 烤五行 · -8件 · 有入库仍为负") {
		t.Errorf("只读角色应能查看工作项列表\n--- texts ---\n%s", roTexts)
	}
}

func TestCosAgentImproveDetailProviderAndBack(t *testing.T) {
	oldAgent, oldIA := cosAgentImproveSt, cosIASt
	t.Cleanup(func() { cosAgentImproveSt, cosIASt = oldAgent, oldIA })
	rows := cosAgentImproveTestRows()
	cosAgentImproveSt = cosAgentImproveTestState(rows)
	cosIASt = &cosIAState{
		tenant: "TEN-X", tasksTab: "agent",
		overviewTab: "brief", analysisTab: "kpi", docsTab: "files",
		rulesOpen: map[string]bool{},
	}
	if cosIATasksDetailProviders["agent"] == nil {
		t.Fatal("agent 详情 provider 未注册到 cosIATasksDetailProviders")
	}
	panel := &cosPanel{
		client: &cosClient{tenant: "TEN-X", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "agent-imp-ia-", section: cosSecBoard,
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2200).Children(func() {
			a.cosIATasksContent(c, panel, themeLightForTest())
		})
	}, 1520, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"全部任务", "Agent 改进", "运行 Agent 巡检", "已加载 2 / 共 5 条"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("全部任务 · Agent 改进列表缺 %q\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "← 全部任务") {
		t.Fatalf("列表态不应出现详情返回按钮：%s", texts)
	}

	title := "负库存核账 · 烤五行 · -8件 · 有入库仍为负"
	if err := tt.Click(title); err != nil {
		t.Fatalf("click agent row: %v", err)
	}
	tt.Frame()
	if cosAgentImproveSt.openID != "WI-1" {
		t.Fatalf("openID = %q, want WI-1", cosAgentImproveSt.openID)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"← 全部任务", title,
		"库存核账 · 待处理 · 负责人 仓管",
		"去库存核账",
		"负责人 仓管 · 优先级 高 · 截止 2026-12-31 21:00",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("统一标题带详情态缺 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"已加载 2 / 共 5 条", "运行 Agent 巡检"} {
		if strings.Contains(texts, gone) {
			t.Errorf("详情态不应显示列表工具栏/列表内容 %q\n%s", gone, texts)
		}
	}

	if err := tt.Click("← 全部任务"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	if cosAgentImproveSt.openID != "" {
		t.Fatalf("返回后 openID = %q, want empty", cosAgentImproveSt.openID)
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"全部任务", "Agent 改进", "运行 Agent 巡检", "已加载 2 / 共 5 条", "类型", "标题"} {
		if !strings.Contains(texts, want) {
			t.Errorf("返回列表后缺 %q\n%s", want, texts)
		}
	}
	for _, gone := range []string{"← 全部任务", "去库存核账"} {
		if strings.Contains(texts, gone) {
			t.Errorf("返回列表后不应残留详情内容 %q\n%s", gone, texts)
		}
	}
}

func TestCosAgentImproveClient(t *testing.T) {
	var gotPath, gotKind, gotStatus, gotLimit, gotOffset string
	var gotRunPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/agent-improvements/run") {
			gotRunPath = r.URL.Path
			if r.Method != http.MethodPost {
				t.Errorf("run method = %s", r.Method)
			}
			fmt.Fprint(w, `{"ok":true,"run":{"opened":5,"updated":0,"reopened":0,"closed":2,"unchanged":3,"negative_inventory":239,"source_gap":81,"ran_at_label":"2026-12-30 21:00"}}`)
			return
		}
		gotPath = r.URL.Path
		q := r.URL.Query()
		gotKind, gotStatus, gotLimit, gotOffset = q.Get("kind"), q.Get("status"), q.Get("limit"), q.Get("offset")
		fmt.Fprint(w, `{"total":5,"limit":50,"offset":100,"summary":{"tasks":{"total":5,"open":3,"closed":2,"by_kind":[{"code":"inventory_reconcile","label":"库存核账","count":3}]},"sources":{"negative_inventory":239,"source_gap":81}},"rows":[{"id":"WI-1","kind":"inventory_reconcile","title":"负库存核账 · 测试","status":"open","status_label":"待处理"}]}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	d, err := c.cosAgentImproveList("inventory_reconcile", "open", 50, 100)
	if err != nil {
		t.Fatalf("cosAgentImproveList err: %v", err)
	}
	if gotPath != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/agent-improvements" {
		t.Errorf("path = %q", gotPath)
	}
	if gotKind != "inventory_reconcile" || gotStatus != "open" || gotLimit != "50" || gotOffset != "100" {
		t.Errorf("query = kind%q status%q limit%q offset%q", gotKind, gotStatus, gotLimit, gotOffset)
	}
	if d == nil || d.Total != 5 || len(d.Rows) != 1 || d.Rows[0].ID != "WI-1" {
		t.Fatalf("resp = %+v", d)
	}
	rr, err := c.cosAgentImproveRun()
	if err != nil {
		t.Fatalf("cosAgentImproveRun err: %v", err)
	}
	if gotRunPath != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/agent-improvements/run" {
		t.Errorf("run path = %q", gotRunPath)
	}
	if rr == nil || !rr.OK || rr.Run.Opened != 5 || rr.Run.Closed != 2 {
		t.Fatalf("run resp = %+v", rr)
	}
}
