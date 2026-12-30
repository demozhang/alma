package app

// Agent 自主改进页守卫（2026-12-30）：
//   - 渲染：Orca 工具栏/提示带/通栏列表下仍展示真实摘要数字、kind/status 筛选、行字段、详情与边界脚注；
//   - 交互：点行进入详情（provider 注册 + 统一标题带返回）、只读角色无运行按钮；
//   - 客户端：GET 查询参数、POST 运行巡检路径。

import (
	"fmt"
	"io"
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
	adoption := 0.5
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
				Scorecard: cosAgentImproveScorecard{
					FeedbackTotal: 4, Accepted: 2, Rejected: 1, Edited: 1,
					AdoptionRate: &adoption, AcceptedClosed: 1, Reopened: 0,
					LearnedCases: 4, LastFeedbackAt: "2026-12-31T02:40:00Z",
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
		"AI 研判记分卡", "人工反馈 4 · 采纳 2 · 驳回 1 · 人工修改 1 · 人工采纳率 50.0%",
		"采纳后回读闭单 1 · 重开 0 · 进入学习案例 4",
		"全部 5", "库存核账 3", "源单补录 2",
		"待处理 3", "已关闭 2",
		"高优先级", "已关闭",
		"负责人 仓管 · 优先级 高 · 待处理",
		"截止 2026-12-31 21:00", "关闭 2026-12-30 22:00",
		"下一步：按核账建议核对期初/入库或出库证据；确认前不改库存。",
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
	// Orca 分组行列表不再画七列表头（列名若恰好是单独一条文本即视为旧表头残留）。
	for _, gone := range []string{"类型", "标题", "负责人", "优先级", "截止", "状态", "下一步"} {
		if _, ok := tt.Find(gone); ok {
			t.Errorf("Agent 改进 Orca 式分组行列表不应再有旧表头 %q\n--- texts ---\n%s", gone, texts)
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
	for _, want := range []string{"全部任务", "Agent 改进", "运行 Agent 巡检", "已加载 2 / 共 5 条", "高优先级", "已关闭"} {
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

func cosAgentImproveTestAIRows() []cosAgentImproveRow {
	rows := cosAgentImproveTestRows()
	rows[0].AI = &cosAgentImproveAI{
		RootCause:       "缺期初/采购入库未导入",
		Diagnosis:       "首条流水 M-IN 前库存 0，随后拣货出库 -18，当前 -8，更像缺期初或采购入库未导入。",
		Evidence:        []string{"流水 M-IN 入库 +10 件", "流水 M-PICK 拣货 -18 件"},
		NextStep:        "请仓管核对流水 M-IN 前的期初/采购入库记录，再判断是否超卖。",
		Owner:           "warehouse",
		OwnerLabel:      "仓管",
		Confidence:      "high",
		ConfidenceLabel: "高",
		RequiresHuman:   true,
		AnalyzedLabel:   "2026-12-31 02:40",
		Model:           "deepseek-flash",
		RiskNote:        "AI 仅基于当前 COS 快照证据给出研判与建议；改库存/期初、回写来源单号/采购/批次仍需人工确认与审批。",
		Learning: &cosAgentImproveLearning{
			Capability: &cosAgentImproveLearningCapability{
				ID: "LCP-TEST", Name: "shengbao.agent_improvement_decide", Version: "v-test",
				Scope: "shengbao-waylink:agent_improvement", StatusLabel: "已上线",
			},
			SystemDecision: "reject", DecisionLabel: "驳回",
			MatchedRule: &cosAgentImproveLearningRule{
				SignatureLabel: "库存核账 · 高置信 · 仓管 · 优先级 1 · 无候选", Support: 2,
			},
			Guard: "no_auto_priority", GuardLabel: "已暂停自动调整本地优先级",
			Note: "已上线学习能力的只读后验校验：命中驳回/人工修改模式时，本轮暂停自动调整本地优先级；不改研判文本、不自动采纳/驳回、不改库存或来源单号。",
		},
	}
	rows[1].AI = &cosAgentImproveAI{
		RootCause:          "缺采购来源单号，备注有疑似编号",
		Diagnosis:          "流水 M-IN 缺来源单号；备注中的编号 202612181446001 只是待人工确认的候选。",
		Evidence:           []string{"流水 M-IN 缺来源单号；备注编号 202612181446001"},
		NextStep:           "请采购/财务拿原件核对备注编号 202612181446001，确认后再人工补录采购单号/批次/单价。",
		Owner:              "supply",
		OwnerLabel:         "供应",
		Confidence:         "medium",
		ConfidenceLabel:    "中",
		CandidateSourceNo:  "202612181446001",
		CandidateSourceLbl: "备注中的编号",
		CandidateBasis:     "来自该流水备注中的编号，未确认，需核对原件",
		RequiresHuman:      true,
		AnalyzedLabel:      "2026-12-31 02:40",
		Model:              "deepseek-flash",
	}
	return rows
}

func cosAgentImproveAIState(rows []cosAgentImproveRow) *cosAgentImproveState {
	st := cosAgentImproveTestState(rows)
	st.rows = rows
	st.data.Rows = rows
	st.data.Summary.AI = cosAgentImproveAISummary{
		Available: true, Model: "deepseek-flash", Open: 3, Analyzed: 2, Pending: 1,
		CandidateFound: 1, ByConfidence: map[string]int{"high": 1, "medium": 1},
		TopCauses: []cosAgentImproveCauseCount{
			{Cause: "缺期初/采购入库未导入", Count: 2},
			{Cause: "缺采购来源单号，备注有疑似编号", Count: 1},
			{Cause: "入库不足", Count: 1},
			{Cause: "第四类不应显示", Count: 5},
			{Cause: "空根因", Count: 0},
		},
		ByKind: map[string]cosAgentImproveKindAISummary{
			"inventory_reconcile": {
				Open: 2, Analyzed: 2,
				TopCauses: []cosAgentImproveCauseCount{{Cause: "库存根因甲", Count: 2}},
			},
			"source_doc_missing": {
				Open: 2, Analyzed: 1, Rejected: 1,
				TopCauses: []cosAgentImproveCauseCount{{Cause: "源单根因乙", Count: 1}},
			},
		},
		LastRun: &cosAgentImproveAIRun{
			AtLabel: "2026-12-31 02:40", Analyzed: 2, PriorityChanged: 1, Rejected: 0,
		},
	}
	return st
}

func TestCosAgentImproveAIRenderAndDetail(t *testing.T) {
	old := cosAgentImproveSt
	t.Cleanup(func() { cosAgentImproveSt = old })
	rows := cosAgentImproveTestAIRows()
	cosAgentImproveSt = cosAgentImproveAIState(rows)
	panel := &cosPanel{
		client: &cosClient{tenant: "TEN-X", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "agent-ai-",
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosAgentImproveContent(c, panel, themeLightForTest())
		})
	}, 1520, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"AI 已研判 2 / 待处理 3（高可信 1 · 候选单号 1 · 未过校验 0）",
		"待 AI 研判 1 项",
		"上次 AI 研判 2026-12-31 02:40（分析 2 · 调整优先级 1 · 丢弃 0）",
		"AI 分析（待 1）",
		"AI 根因 Top 3 · 全部类型", "已研判 2 / 待处理 3",
		"· 缺期初/采购入库未导入", "2 项",
		"· 缺采购来源单号，备注有疑似编号", "· 入库不足",
		"AI 根因：缺期初/采购入库未导入 · 置信度 高",
		"AI：请仓管核对流水 M-IN 前的期初/采购入库记录，再判断是否超卖。",
		"AI 根因：缺采购来源单号，备注有疑似编号 · 置信度 中 · 候选单号 202612181446001（待人工确认）",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("AI 列表缺 %q\n--- texts ---\n%s", want, texts)
		}
	}
	for _, gone := range []string{"第四类不应显示", "空根因"} {
		if strings.Contains(texts, gone) {
			t.Errorf("AI 根因 Top 3 不应显示被过滤/截断的 %q\n%s", gone, texts)
		}
	}

	// 详情：AI 研判块（根因/诊断/证据/负责人/时间模型/边界）+ AI 下一步。
	if err := tt.Click("负库存核账 · 烤五行 · -8件 · 有入库仍为负"); err != nil {
		t.Fatalf("click AI row: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"下一步（AI 建议）：请仓管核对流水 M-IN 前的期初/采购入库记录，再判断是否超卖。",
		"AI 研判", "置信度 高", "研判于 2026-12-31 02:40 · 模型 deepseek-flash",
		"根因：缺期初/采购入库未导入",
		"诊断：首条流水 M-IN 前库存 0，随后拣货出库 -18，当前 -8，更像缺期初或采购入库未导入。",
		"证据（均来自当前 COS 快照）：",
		"· 流水 M-IN 入库 +10 件",
		"· 流水 M-PICK 拣货 -18 件",
		"AI 建议负责人：仓管",
		"已上线学习能力 shengbao.agent_improvement_decide v-test：本次输出判定「驳回」",
		"命中「库存核账 · 高置信 · 仓管 · 优先级 1 · 无候选」（历史人工判断 2 条）",
		"已暂停自动调整本地优先级",
		"命中驳回/人工修改模式时，本轮暂停自动调整本地优先级",
		"AI 仅基于当前 COS 快照证据给出研判与建议",
		"采纳 AI 研判", "驳回",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("AI 详情缺 %q\n--- texts ---\n%s", want, texts)
		}
	}

	// 源单补录详情：候选单号必须标明待人工确认与来源，不能当成已确认单号。
	cosAgentImproveSt.openID = ""
	tt.Frame()
	if err := tt.Click("补来源单号 · 入库 · 测试商品 · +10件"); err != nil {
		t.Fatalf("click AI candidate row: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"候选来源单号：202612181446001（待人工确认 · 来自备注中的编号）",
		"候选依据：来自该流水备注中的编号，未确认，需核对原件",
		"下一步（AI 建议）：请采购/财务拿原件核对备注编号 202612181446001",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("候选单号详情缺 %q\n--- texts ---\n%s", want, texts)
		}
	}

	// 只读角色：不能触发 AI 分析/运行巡检。
	cosAgentImproveSt.openID = ""
	roPanel := &cosPanel{
		client: &cosClient{tenant: "TEN-X", role: "viewer", roleLabel: "销售经理", userID: "USR-RO"},
		prefix: "agent-ai-ro-",
	}
	roTT := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosAgentImproveContent(c, roPanel, themeLightForTest())
		})
	}, 1520, 2420)
	roTT.Frame()
	roTexts := strings.Join(roTT.Texts(), "\n")
	for _, gone := range []string{"AI 分析（待 1）", "运行 Agent 巡检"} {
		if strings.Contains(roTexts, gone) {
			t.Errorf("只读角色不应看到 %q\n%s", gone, roTexts)
		}
	}
}

func TestCosAgentImproveAIClient(t *testing.T) {
	var gotPath, gotLimit string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/agent-improvements/analyze") {
			gotPath = r.URL.Path
			gotLimit = r.URL.Query().Get("limit")
			if r.Method != http.MethodPost {
				t.Errorf("analyze method = %s", r.Method)
			}
			fmt.Fprint(w, `{"ok":true,"analyze":{"available":true,"model":"deepseek-flash","processed":12,"analyzed":10,"rejected":1,"failed":1,"open_total":100,"analyzed_total":48,"rejected_total":2,"pending_after":50}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	d, err := c.cosAgentImproveAnalyze(12)
	if err != nil {
		t.Fatalf("cosAgentImproveAnalyze err: %v", err)
	}
	if gotPath != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/agent-improvements/analyze" || gotLimit != "12" {
		t.Errorf("analyze path=%q limit=%q", gotPath, gotLimit)
	}
	if d == nil || !d.OK || d.Analyze.Analyzed != 10 || d.Analyze.Rejected != 1 || d.Analyze.PendingAfter != 50 {
		t.Fatalf("analyze resp = %+v", d)
	}
}

func TestCosAgentImproveMemoryPanelAndFeedbackButtons(t *testing.T) {
	old := cosAgentImproveSt
	t.Cleanup(func() { cosAgentImproveSt = old })
	rows := cosAgentImproveTestAIRows()
	st := cosAgentImproveAIState(rows)
	st.data.Summary.Memory = cosAgentImproveMemory{
		Available: true, Model: "deepseek-flash", ActiveCount: 2, CanUndo: true,
		LastRun: &cosAgentImproveMemoryRun{
			Op: "memory.tidy", TidySummary: "新增 2 条经验，归档 0 条", Learned: 2, SignalCount: 5,
		},
		Lines: []cosAgentImproveMemoryLine{
			{ID: "MEM-1", Topic: "inventory", TopicLabel: "库存核账",
				Text: "负库存先核对期初与采购入库，再判断是否超卖；不要直接改库存。", UpdatedLabel: "2026-12-31 02:50"},
			{ID: "MEM-2", Topic: "source", TopicLabel: "源单补录",
				Text: "备注中的编号只能当待确认候选，不能直接当来源单号。"},
		},
		History: []cosAgentImproveMemoryHistory{
			{AtLabel: "2026-12-31 03:06", Op: "memory.tidy", TidySummary: "新增 2 条经验", Learned: 2},
			{AtLabel: "2026-12-31 03:05", Op: "memory.undo", TidySummary: "恢复 1 条记忆", Undone: true},
		},
	}
	cosAgentImproveSt = st
	panel := &cosPanel{
		client: &cosClient{tenant: "TEN-X", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "agent-memory-",
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosAgentImproveContent(c, panel, themeLightForTest())
		})
	}, 1520, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"Agent 学习记忆 2 条", "上次整理：新增 2 条经验，归档 0 条",
		"整理学习记忆", "撤销上次整理", "查看记忆",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("学习记忆面板缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("查看记忆"); err != nil {
		t.Fatalf("click view memory: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"收起记忆", "[库存核账] 负库存先核对期初与采购入库",
		"[源单补录] 备注中的编号只能当待确认候选",
		"学习历史（最近 2 次整理/撤销）", "· 2026-12-31 03:06 整理：新增 2 条经验（新增/更新 2 · 替换 0 · 合并 0 · 归档 0）",
		"· 2026-12-31 03:05 撤销整理：恢复 1 条记忆",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("展开学习记忆缺 %q\n%s", want, texts)
		}
	}
	// 只读角色可看/展开记忆，但不能整理/撤销，也不能采纳/驳回 AI 研判。
	cosAgentImproveSt.memoryOpen = false
	cosAgentImproveSt.openID = ""
	roPanel := &cosPanel{
		client: &cosClient{tenant: "TEN-X", role: "viewer", roleLabel: "销售经理", userID: "USR-RO"},
		prefix: "agent-memory-ro-",
	}
	roTT := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosAgentImproveContent(c, roPanel, themeLightForTest())
		})
	}, 1520, 2420)
	roTT.Frame()
	roTexts := strings.Join(roTT.Texts(), "\n")
	if !strings.Contains(roTexts, "查看记忆") {
		t.Errorf("只读角色应可查看学习记忆\n%s", roTexts)
	}
	for _, gone := range []string{"整理学习记忆", "撤销上次整理"} {
		if strings.Contains(roTexts, gone) {
			t.Errorf("只读角色不应看到 %q\n%s", gone, roTexts)
		}
	}
}

func TestCosAgentImproveMemoryAndFeedbackClient(t *testing.T) {
	var paths []string
	var feedbackBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/feedback") {
			b, _ := io.ReadAll(r.Body)
			feedbackBody = string(b)
			fmt.Fprint(w, `{"ok":true,"feedback":{"created":true,"work_item_id":"WI-1","decision":"accepted","decision_label":"采纳","case_id":"COC-1","message":"已记录采纳，并写入学习案例。"}}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/memory/tidy") {
			fmt.Fprint(w, `{"ok":true,"memory":{"available":true,"ok":true,"changed":true,"learned":1,"memory_count":1},"overview":{"active_count":1}}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/memory/undo") {
			fmt.Fprint(w, `{"ok":true,"undo":{"ok":true,"undone":true,"memory_count":0},"overview":{"active_count":0}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops"}
	m, err := c.cosAgentImproveMemoryAction("tidy")
	if err != nil || m == nil || m.Memory == nil || m.Memory.Learned != 1 {
		t.Fatalf("memory tidy = %+v err=%v", m, err)
	}
	u, err := c.cosAgentImproveMemoryAction("undo")
	if err != nil || u == nil || u.Undo == nil || !u.Undo.Undone {
		t.Fatalf("memory undo = %+v err=%v", u, err)
	}
	fb, err := c.cosAgentImproveFeedback("WI-1", "accepted", "")
	if err != nil || fb == nil || fb.Feedback == nil || fb.Feedback.CaseID != "COC-1" {
		t.Fatalf("feedback = %+v err=%v", fb, err)
	}
	wantPaths := []string{
		"/v1/tenants/TEN-X/app-plugins/shengbao-waylink/agent-improvements/memory/tidy",
		"/v1/tenants/TEN-X/app-plugins/shengbao-waylink/agent-improvements/memory/undo",
		"/v1/tenants/TEN-X/app-plugins/shengbao-waylink/agent-improvements/WI-1/feedback",
	}
	for i, want := range wantPaths {
		if i >= len(paths) || paths[i] != want {
			t.Errorf("path[%d] = %q, want %q (all=%v)", i, pathAt(paths, i), want, paths)
		}
	}
	if !strings.Contains(feedbackBody, `"decision":"accepted"`) {
		t.Errorf("feedback body = %q", feedbackBody)
	}
	// 人工修改：同一条反馈接口，decision=edited 且 note 原样提交。
	note := "先核对 2026-12-30 前的期初/采购入库，再判断是否超卖"
	if fb2, err := c.cosAgentImproveFeedback("WI-1", "edited", note); err != nil || fb2 == nil {
		t.Fatalf("edited feedback = %+v err=%v", fb2, err)
	}
	if !strings.Contains(feedbackBody, `"decision":"edited"`) || !strings.Contains(feedbackBody, `"note":"`+note+`"`) {
		t.Errorf("edited feedback body = %q", feedbackBody)
	}
}

func pathAt(paths []string, i int) string {
	if i < len(paths) {
		return paths[i]
	}
	return ""
}

func TestCosAgentImproveScorecardZeroNoFakeRate(t *testing.T) {
	a := &App{}
	panel := &cosPanel{client: &cosClient{tenant: "TEN-X", role: "ops", roleLabel: "运营经理"}, prefix: "score-"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(240).Background(themeLightForTest().Background).Children(func() {
			a.cosAgentImproveScorecard(c, panel, themeLightForTest(), cosAgentImproveScorecard{})
		})
	}, 920, 260)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "AI 研判记分卡") || !strings.Contains(texts, "暂无人工反馈：采纳率不显示") {
		t.Fatalf("无反馈记分卡应如实说明不显示采纳率\n%s", texts)
	}
	if !strings.Contains(texts, "学习案例与能力") {
		t.Fatalf("记分卡应给 owner/运营查看学习闭环的入口\n%s", texts)
	}
	if strings.Contains(texts, "人工采纳率") || strings.Contains(texts, "采纳后回读闭单") {
		t.Fatalf("无反馈不应出现假 0%% 或闭单统计\n%s", texts)
	}
}

func TestCosAgentImproveGroupRowsOrcaOrder(t *testing.T) {
	rows := []cosAgentImproveRow{
		{ID: "C2", Status: "closed", PriorityLabel: "中"},
		{ID: "L1", Status: "open", PriorityLabel: "低"},
		{ID: "H2", Status: "open", PriorityLabel: "高"},
		{ID: "X1", Status: "open", PriorityLabel: "未知"},
		{ID: "M1", Status: "open", PriorityLabel: "中"},
		{ID: "H1", Status: "open", PriorityLabel: "高"},
		{ID: "C1", Status: "closed", PriorityLabel: "高"}, // 关闭项归「已关闭」，不按优先级混排
	}
	groups := cosAgentImproveGroupRows(rows)
	want := []struct {
		label string
		ids   []string
	}{
		{"高优先级", []string{"H2", "H1"}},
		{"中优先级", []string{"M1"}},
		{"低优先级", []string{"L1"}},
		{"其他", []string{"X1"}},
		{"已关闭", []string{"C2", "C1"}},
	}
	if len(groups) != len(want) {
		t.Fatalf("分组数 = %d，希望 %d：%+v", len(groups), len(want), groups)
	}
	for i, w := range want {
		g := groups[i]
		if g.Label != w.label {
			t.Errorf("分组[%d] 标签 = %q，希望 %q", i, g.Label, w.label)
		}
		ids := make([]string, 0, len(g.Items))
		for _, it := range g.Items {
			ids = append(ids, it.ID)
		}
		if strings.Join(ids, ",") != strings.Join(w.ids, ",") {
			t.Errorf("分组 %q 组内顺序 = %v，希望 %v（不重排不丢行）", g.Label, ids, w.ids)
		}
	}
}

func TestCosAgentImproveEditedFeedbackUI(t *testing.T) {
	old := cosAgentImproveSt
	t.Cleanup(func() { cosAgentImproveSt = old })
	rows := cosAgentImproveTestAIRows()
	st := cosAgentImproveAIState(rows)
	st.openID = rows[0].ID
	cosAgentImproveSt = st
	bodies := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/feedback") {
			b, _ := io.ReadAll(r.Body)
			select {
			case bodies <- string(b):
			default:
			}
			fmt.Fprint(w, `{"ok":true,"feedback":{"created":true,"work_item_id":"WI-1","decision":"edited","decision_label":"人工修改","case_id":"COC-EDIT","message":"已记录人工修改，并写入学习案例。"}}`)
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/agent-improvements") {
			// 反馈成功后只刷新 summary；记分卡应立刻反映新的计数（不需要用户手动刷新）。
			fmt.Fprint(w, `{"summary":{"scorecard":{"feedback_total":2,"accepted":1,"edited":1,"adoption_rate":0.5,"learned_cases":2}},"rows":[],"total":0}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	panel := &cosPanel{
		client: &cosClient{base: srv.URL, hc: srv.Client(), tenant: "TEN-X", role: "ops", roleLabel: "运营经理", userID: "USR-OPS"},
		prefix: "agent-edit-",
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1500).Height(2400).Children(func() {
			a.cosAgentImproveContent(c, panel, themeLightForTest())
		})
	}, 1520, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"采纳 AI 研判", "驳回", "人工修改"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("AI 研判反馈区缺 %q\n%s", want, texts)
		}
	}
	if err := tt.Click("人工修改"); err != nil {
		t.Fatalf("click 人工修改: %v", err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"改了什么（必填）", "提交人工修改", "取消",
		"人工修改会作为人工判断记入学习案例", "不改 AI 原文、不改库存或来源单号",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("人工修改表单缺 %q\n%s", want, texts)
		}
	}
	// 空说明提交被前端拦住（不请求后端）；填好说明后可提交 edited。
	note := "先核对 2026-12-30 前的期初/采购入库，再判断是否超卖"
	cosAgentImproveSt.feedbackNote = note
	tt.Frame()
	if err := tt.Click("提交人工修改"); err != nil {
		t.Fatalf("click 提交人工修改: %v", err)
	}
	cosWaitFor(t, "人工修改反馈提交完成", func() bool {
		tt.Frame()
		st := cosAgentImproveGet()
		return !st.feedbackBusy && st.feedbackMsg != ""
	})
	var body string
	select {
	case body = <-bodies:
	default:
		t.Fatal("应向后端提交一次 edited 反馈")
	}
	if !strings.Contains(body, `"decision":"edited"`) || !strings.Contains(body, `"note":"`+note+`"`) {
		t.Fatalf("edited 反馈 body = %s", body)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "已记录人工修改，并写入学习案例。") {
		t.Errorf("提交后应显示后端学习案例结果\n%s", texts)
	}
	if strings.Contains(texts, "改了什么（必填）") {
		t.Errorf("提交成功后应关闭人工修改表单\n%s", texts)
	}
	if cosAgentImproveSt.feedbackNote != "" || cosAgentImproveSt.feedbackEditID != "" {
		t.Errorf("提交成功后应清空修改说明/编辑态：%+v", cosAgentImproveSt)
	}
	cosWaitFor(t, "反馈后记分卡摘要刷新", func() bool {
		tt.Frame()
		st := cosAgentImproveGet()
		return st.data != nil && st.data.Summary.Scorecard.FeedbackTotal == 2 &&
			st.data.Summary.Scorecard.Edited == 1
	})
	if st := cosAgentImproveGet(); st.openID != rows[0].ID {
		t.Fatalf("后台刷新 summary 不应把用户踢出详情：openID=%q", st.openID)
	}
}

func TestCosAgentImproveTopCausesFiltersAndCapsAtThree(t *testing.T) {
	in := []cosAgentImproveCauseCount{
		{Cause: "  ", Count: 9},
		{Cause: "零条不显示", Count: 0},
		{Cause: " 缺期初/采购入库未导入 ", Count: 12},
		{Cause: "入库不足", Count: 5},
		{Cause: "缺采购来源单号", Count: 3},
		{Cause: "第四类应被截断", Count: 1},
	}
	got := cosAgentImproveTopCauses(in, 3)
	if len(got) != 3 {
		t.Fatalf("Top 3 数量 = %d，got %+v", len(got), got)
	}
	want := []cosAgentImproveCauseCount{
		{Cause: "缺期初/采购入库未导入", Count: 12},
		{Cause: "入库不足", Count: 5},
		{Cause: "缺采购来源单号", Count: 3},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Top[%d] = %+v，want %+v", i, got[i], want[i])
		}
	}
	if got := cosAgentImproveTopCauses(in, 0); len(got) != 0 {
		t.Fatalf("n<=0 应返回空：%+v", got)
	}
}

func TestCosAgentImproveRootCauseViewByKind(t *testing.T) {
	ai := cosAgentImproveAISummary{
		Open: 325, Analyzed: 325,
		TopCauses: []cosAgentImproveCauseCount{{Cause: "全局根因", Count: 24}},
		ByKind: map[string]cosAgentImproveKindAISummary{
			"inventory_reconcile": {Open: 244, Analyzed: 240, Pending: 4,
				TopCauses: []cosAgentImproveCauseCount{{Cause: "缺期初/采购入库未导入", Count: 20}, {Cause: "入库不足", Count: 5}}},
			"source_doc_missing": {Open: 81, Analyzed: 81,
				TopCauses: []cosAgentImproveCauseCount{{Cause: "采购入库流水缺来源单号", Count: 12}}},
		},
	}
	top, analyzed, open, label := cosAgentImproveRootCauseView(ai, "")
	if label != "全部类型" || analyzed != 325 || open != 325 || len(top) != 1 || top[0].Cause != "全局根因" {
		t.Fatalf("全局根因口径不对：top=%+v analyzed=%d open=%d label=%q", top, analyzed, open, label)
	}
	top, analyzed, open, label = cosAgentImproveRootCauseView(ai, "inventory_reconcile")
	if label != "库存核账" || analyzed != 240 || open != 244 || len(top) != 2 || top[0].Count != 20 {
		t.Fatalf("库存核账按类型根因不对：top=%+v analyzed=%d open=%d label=%q", top, analyzed, open, label)
	}
	top, analyzed, open, label = cosAgentImproveRootCauseView(ai, "source_doc_missing")
	if label != "源单补录" || analyzed != 81 || open != 81 || len(top) != 1 || top[0].Count != 12 {
		t.Fatalf("源单补录按类型根因不对：top=%+v analyzed=%d open=%d label=%q", top, analyzed, open, label)
	}
	if top, analyzed, open, _ := cosAgentImproveRootCauseView(ai, "unknown_kind"); len(top) != 0 || analyzed != 0 || open != 0 {
		t.Fatalf("未知类型不应回退全局根因：top=%+v analyzed=%d open=%d", top, analyzed, open)
	}
}
