package app

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestCosSourcesConnectorsB2BHumanizedRender 数据源/连接器：插件 ID/LangBot/webhook/
// PACKAGING_* 变量名/shadow-enforce 灰度说明全部中文化；原始 ID/JSON 默认收起，
// 折叠标签不再带「（JSON）」。
func TestCosSourcesConnectorsB2BHumanizedRender(t *testing.T) {
	oldMembers := cosMemberCache
	cosMemberCache = cosMemberCacheState{}
	t.Cleanup(func() { cosMemberCache = oldMembers })
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	panel := cosB1Panel()
	a := &App{}
	ok := true
	st := &cossourcesState{
		tenant: "TEN-X",
		data: &cosSourceData{
			Plugins: []cosDataPlugin{
				{
					ID: "aichat", Name: "AI 助手", Icon: "🤖",
					Description: "LangBot webhook 收发消息；配置 PACKAGING_BASE_URL（超时 PACKAGING_TIMEOUT_SECONDS）",
					PluginType:  "custom", AccessMode: "read_only", Status: "active", UpdatedAt: "2026-12-28T05:07:54Z",
				},
				{
					ID: "shengbao-waylink", Name: "盛包 waylink", Icon: "🔗",
					Description: "只读同步订单与客户", PluginType: "custom", AccessMode: "read_only",
					Status: "active", UpdatedAt: "2026-12-28T05:07:54Z",
				},
			},
			Per: map[string]*cosDataPluginState{
				"aichat": {
					Status: &cosDataPluginStatus{
						Published: true, DataFresh: true,
						Auth: cosDataSourceAuth{Known: true, OK: &ok}, LastSyncAt: "2026-12-28T17:10:48Z",
					},
					WorkLedger: &cosWorkLedgerModeResp{
						OK: true, Mode: "enforce", ConfigMode: "enforce", EnvMode: "off",
						Reason: "shadow 对账通过，切 enforce", UpdatedBy: "USR-F50641BBED65",
						UpdatedAt: "2026-12-27T09:26:34Z",
					},
				},
				"shengbao-waylink": {
					Status: &cosDataPluginStatus{Published: true, DataFresh: true},
				},
			},
			Health: &cosDataHealth{
				WindowHours: 24,
				Jobs: []cosDataJob{{
					Job: "shengbao_workflow", Label: "盛包流程", LastStatus: "ok",
					LastRunAt: "2026-12-28T17:03:51Z", Runs24h: 76, OK24h: 76,
				}},
			},
		},
		pluginErr: map[string]string{}, pluginNote: map[string]string{},
		wlMode: map[string]string{}, wlReason: map[string]*string{},
		wlErr: map[string]string{}, wlNote: map[string]string{},
		confirmMode: map[string]bool{},
	}
	cosB1ResetSources(t, st)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2400).Children(func() {
			a.cossourcesContent(c, panel, themeLightForTest())
		})
	}, 1220, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "sources b2b", texts, []string{
		"AI 对话插件", "盛包 WayLink 同步",
		"聊天机器人回调通知收发消息；配置包装服务接口地址（超时包装服务超时秒数）",
		"工作账本：强制拦截（配置 强制拦截）",
		"原因：影子对账通过后切换为强制拦截",
		"更新 12-27 17:26 · 操作人编号…",
		"查看技术详情",
	})
	cosBatch2NoLeak(t, "sources b2b", texts, []string{
		"aichat", "shengbao-waylink", "LangBot", "webhook", "PACKAGING_BASE_URL",
		"PACKAGING_TIMEOUT_SECONDS", "shadow", "enforce", "USR-F50641BBED65",
		"（JSON）", `{"`,
	})
	opened := cosBatch2OpenTechFoldUntil(t, tt, `"id": "aichat"`)
	cosBatch2Want(t, "sources b2b tech", opened, []string{
		`"id": "aichat"`, "PACKAGING_BASE_URL", `"reason": "shadow 对账通过，切 enforce"`,
		"收起技术详情",
	})

	// 连接器与渠道
	oldConn := cosconnectorsSt
	t.Cleanup(func() { cosconnectorsSt = oldConn })
	cosTechOpenSt = map[string]bool{}
	cosconnectorsSt = &cosconnectorsState{
		tenant: "TEN-X",
		data: &cosConnectorsData{
			Cards: &cosConnectorsResp{
				Connected: 1, Available: 1,
				Connectors: []cosConnectorCard{{
					ID: "packaging-source", Name: "包装客户源", Category: "data",
					Desc: "LangBot webhook 拉取客户；env PACKAGING_BASE_URL（超时 PACKAGING_TIMEOUT_SECONDS）",
					Hint: "接上后能查欠款", Status: "connected", Detail: "已连 http://127.0.0.1:8765",
					Setup: cosConnectorSetup{
						Mode: "pull", ModeLabel: "我们去拉它", Need: []string{"base_url"},
						Where: []string{"env"}, Verify: "curl /health", Owner: "运维",
					},
				}},
			},
			Channels: &cosConnectorChannelsResp{Channels: []cosConnectorChannel{{
				Channel: "wecom-aibot", Label: "智能机器人", What: "webhook 长连接",
				Configured: true, Enabled: true, Endpoint: "bot-id", SecretMasked: "abc***",
				LastStatus: "sent", LastDetail: `{"ok":true,"detail":"发送成功"}`,
				LastTestAt: "2026-12-29T01:00:00Z",
			}}},
		},
		endpoints: map[string]*string{}, secrets: map[string]*string{}, enabled: map[string]*bool{},
		note: map[string]string{}, errs: map[string]string{},
	}
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(2200).Children(func() {
			a.cosconnectorsContent(c, panel, themeLightForTest())
		})
	}, 1120, 2220)
	tt2.Frame()
	texts2 := strings.Join(tt2.Texts(), "\n")
	cosBatch2Want(t, "connectors b2b", texts2, []string{
		"连接器与渠道 · 连接器 1 个（已连 1 / 可接入 1）· 渠道 1 个",
		"包装客户源", "需要：接口地址", "配置位置：服务端环境变量",
		"智能机器人 · 企业微信", "回调通知长连接",
		"状态：详情见技术详情", "测试详情：说明：发送成功 · 是否通过：是",
		"查看技术详情",
	})
	cosBatch2NoLeak(t, "connectors b2b", texts2, []string{
		"packaging-source", "LangBot", "webhook", "PACKAGING_BASE_URL",
		"PACKAGING_TIMEOUT_SECONDS", "base_url", "curl /health", "http://127.0.0.1:8765",
		"（JSON）", `{"ok"`,
	})
	opened2 := cosBatch2OpenTechFoldUntil(t, tt2, `"id": "packaging-source"`)
	cosBatch2Want(t, "connectors b2b tech", opened2, []string{
		`"id": "packaging-source"`, "PACKAGING_BASE_URL", "LangBot", "http://127.0.0.1:8765",
		"收起技术详情",
	})
}

// TestCosOrderMonitorB2BReadable UI 重做：顶部指标条 + 五张分区卡片 + 中文状态/严重级；
// 技术原文（[WLZT]/PICKED/warn/EXCEPTION/字段名/原始 JSON）只在默认收起的技术详情。
func TestCosOrderMonitorB2BReadable(t *testing.T) {
	oldMembers := cosMemberCache
	cosMemberCache = cosMemberCacheState{}
	t.Cleanup(func() { cosMemberCache = oldMembers })
	oldTech := cosTechOpenSt
	cosTechOpenSt = map[string]bool{}
	t.Cleanup(func() { cosTechOpenSt = oldTech })
	oldOMFold := cosOMFoldOpen
	cosOMFoldOpen = map[string]bool{}
	t.Cleanup(func() { cosOMFoldOpen = oldOMFold })
	oldOM := cosOrderMonitorSt
	t.Cleanup(func() { cosOrderMonitorSt = oldOM })

	var brief cosOMBrief
	brief.GeneratedAt = "2026-12-29T03:00:00Z"
	brief.BusinessDay = "2026-12-29"
	brief.Overall.State = "ok"
	brief.Overall.Headline = "[WLZT] 今日 warn：PICKED 订单延迟，EXCEPTION/MANUAL_SIGN_SKIP 需核对"
	brief.Overall.Summary = "字段 delivery_date/sign_status 口径说明，风险 low_medium"
	brief.Overall.Verdict = "normal"
	brief.Overall.VerdictLabel = "正常"
	brief.Priorities = []map[string]any{{
		"title": "跟进 PICKED 订单", "severity": "high",
		"owner": "USR-F50641BBED65", "summary": "低于库存覆盖",
	}}
	brief.Caveats = []string{"[WLZT] 按 delivery_date/sign_status 统计", "低库存商品为 low_medium"}

	var board cosOrdersBoard
	board.BusinessDay = "2026-12-29"
	board.Today.OrderCount = 102
	board.Today.PreviousDayCount = 71
	board.Today.Stages = []cosOrdersStage{{Key: "pick_pending", Label: "待备货", Count: 68}}
	board.Stock.Total = 500
	board.Stock.Stages = []cosOrdersStage{
		{Key: "presale", Label: "预售", Count: 12},
		{Key: "stock_cover", Label: "库存覆盖", Count: 30},
		{Key: "shipped", Label: "已发货待验收", Count: 458},
	}
	board.Stock.Acceptance.ShippedWaiting = 458
	board.Stock.Acceptance.Signed = 42
	board.Tasks = []cosOrdersTask{
		{
			Key: "accept", Label: "验收", ActionHint: "核对 PICKED 签收", Count: 10,
			DueToday: 2, Overdue: 4, Unscheduled: 1,
			Samples: []cosOrdersTaskSample{{
				OrderNo: "O-1001", Customer: "门店甲", Goods: "商品 A",
				DueState: "overdue", OverdueDays: intPtr(1),
			}},
		},
		{Key: "prepare", Label: "备货", Count: 5},
	}
	board.TodayDone.PickedOrders = 3
	board.TodayDone.WorkflowsClosed = 2
	board.Workflow.TotalOpen = 12
	board.Workflow.ManualPending = 3

	st := &cosOrderMonitorState{
		tenant: "TEN-X",
		brief:  &brief,
		board:  &board,
		workflows: &cosOMWorkflows{
			Counts: map[string]int{"in_progress": 2, "closed": 1},
			Note:   "口径 warn",
		},
		approvals: []cosApproval{{
			ID: "APV-1", Action: "shengbao.rule_settings", AgentID: "USR-F50641BBED65",
			RequestedAt: "2026-12-29T01:00:00Z",
		}},
		alerts: &cosAlertsResp{Alerts: []cosAlertRule{{
			Rule: "R4", Title: "PICKED 超期未签收", Severity: "warn", Owner: "运营", Count: 1,
			Samples: []cosAlertSample{{
				ExternalID: "O-1001", OrderNo: "O-1001", Customer: "门店甲", Goods: "商品 A",
				Status: "PICKED", Reason: "超期未签收",
			}},
		}}},
		progress: &cosOrderProgress{
			TotalOrders: 2, FilteredTotal: 2, Limit: 100, BusinessDay: "2026-12-29",
			Orders: []cosOrderRow{
				{
					ExternalID: "O-1001", Customer: "门店甲", Goods: "商品 A",
					FulfillmentStatus: "PICKED", BusinessDate: "2026-12-29", AgeDays: 2,
					RuleCount: 2, MaxOverdueDays: 1,
					RuleHits: []cosOrderHit{{Rule: "R4", Title: "超期未签收", Severity: "warn", OverdueDays: intPtr(1)}},
				},
				{
					ExternalID: "O-1002", Customer: "门店乙", Goods: "商品 B",
					FulfillmentStatus: "SIGNED", BusinessDate: "2026-12-29", AgeDays: 1, RuleCount: 0,
				},
			},
		},
		events: []cosOMEvent{{
			ID: "EV-1", Entity: "shengbao_workflow_instance", EntityID: "WF-1",
			Op: "advanced", Actor: "bot", CreatedAt: "2026-12-29T02:00:00Z",
		}},
		wfEvents:   []cosOMEvent{{Entity: "shengbao_workflow_instance", EntityID: "WF-1", Op: "advanced", Actor: "bot"}},
		apprEvents: []cosOMEvent{{Entity: "approval", EntityID: "APV-1", Op: "approved", Actor: "老板"}},
		selOrder:   "O-1001",
		selLife: &cosOrderLifecycle{
			ExternalID: "O-1001", Customer: "门店甲", Goods: "商品 A",
			CurrentNode: "accept", CurrentStatus: "PICKED", RecommendedAction: "核对 sign_status",
			BusinessDate: "2026-12-29", AgeDays: 2,
			Nodes:  []cosLifecycleNode{{Node: "pick", Label: "备货", State: "warn", Rule: "R4"}},
			Alerts: []cosLifecycleAlert{{Rule: "R4", Verdict: "warn", Note: "delivery_date/sign_status 异常 EXCEPTION/MANUAL_SIGN_SKIP"}},
		},
	}
	cosOrderMonitorSt = st
	panel := cosB1Panel()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(3400).Children(func() {
			(&App{}).cosOrderMonitorContent(c, panel, themeLightForTest())
		})
	}, 1220, 3420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "order monitor", texts, []string{
		"今日单量", "库存覆盖/预售", "超期未签收", "流程中", "待审批", "报警规则",
		"102 单", "昨日 71 单", "42 单", "4 单", "12 条",
		"今日结论", "现在最该关注", "库存与链路", "今天要完成", "订单列表",
		"已拣货", "警告", "异常", "人工跳过签收", "业务日期 / 签收状态", "中低",
		// 现在最该关注：规则 → 具体订单（不再只有结论文字）；审批可点去处理。
		"规则命中 1 条", "命中 1 条", "负责人 运营", "O-1001", "门店甲 · 商品 A", "详情 ›",
		"待你审批 1 条", "去审批 ›",
		// 口径/经营提示/系统动态默认收起，首屏只留可办内容。
		"经营提示（1 条）", "口径说明（2 条）", "系统动态（实时 1 · 流程 1 · 审批 1）",
		"报警规则已全部展示", "查看全部报警规则 ›",
		"门店：门店甲", "规则 2", "查看生命周期", "收起",
		"查看技术详情",
	})
	cosBatch2NoLeak(t, "order monitor", texts, []string{
		"[WLZT]", "warn", "PICKED", "EXCEPTION", "MANUAL_SIGN_SKIP", "low_medium",
		"delivery_date", "sign_status", "USR-F50641BBED65", "shengbao_workflow_instance",
		"agent=", "id=WF-1", "severity", "（JSON）", `{"`,
	})
	// 经营提示仍保留完整内容，只是默认折叠，不再占首屏。
	if err := tt.Click("经营提示（1 条）"); err != nil {
		t.Fatalf("open hints fold: %v", err)
	}
	tt.Frame()
	hints := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "order monitor hints", hints, []string{
		"跟进已拣货订单 · 低于库存覆盖 · 严重程度：高 · 负责人：操作人编号…",
		"收起经营提示",
	})
	// 口径说明仍可读，展开后是中文口径，不把原始字段漏到首屏。
	if err := tt.Click("口径说明（2 条）"); err != nil {
		t.Fatalf("open caveats fold: %v", err)
	}
	tt.Frame()
	caveats := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "order monitor caveats", caveats, []string{
		"按业务日期 / 签收状态统计", "低库存商品为中低", "收起口径说明",
	})
	// 系统动态/流程事件/审批事件默认收起，展开仍能看到完整事件。
	if err := tt.Click("系统动态（实时 1 · 流程 1 · 审批 1）"); err != nil {
		t.Fatalf("open events fold: %v", err)
	}
	tt.Frame()
	events := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "order monitor events", events, []string{
		"实时动态", "流程事件（最近 1 条）", "审批事件（最近 1 条）",
		"流程实例", "已推进", "审批 APV-1", "已通过", "收起系统动态",
	})
	opened := cosBatch2OpenTechFoldUntil(t, tt, "[WLZT]")
	cosBatch2Want(t, "order monitor tech", opened, []string{
		"business_day", "[WLZT]", "PICKED", "delivery_date", "收起技术详情",
	})
}

// TestCosLearningLedgerProprietaryB2BReadable 学习闭环/决策账/专有智能账：中文动作名/
// 状态/操作人弱化/说明中文化；原值（点分动作/USR/excluded 字段/英文键）只在技术详情。
func TestCosLearningLedgerProprietaryB2BReadable(t *testing.T) {
	oldMembers := cosMemberCache
	cosMemberCache = cosMemberCacheState{}
	t.Cleanup(func() { cosMemberCache = oldMembers })
	panel := cosB1Panel()
	a := &App{}

	t.Run("learning", func(t *testing.T) {
		oldTech := cosTechOpenSt
		cosTechOpenSt = map[string]bool{}
		t.Cleanup(func() { cosTechOpenSt = oldTech })
		oldLearn := coslearningSt
		t.Cleanup(func() { coslearningSt = oldLearn })

		var res cosEvaluateResult
		if err := json.Unmarshal([]byte(probeLearningEvaluate), &res); err != nil {
			t.Fatalf("decode evaluate: %v", err)
		}
		coslearningSt = &coslearningState{
			tenant: "TEN-X",
			data:   mustOverview(t, probeLearningOverview),
			trial: &cosLearningTrial{
				Scope: "shengbao-waylink:delivery_change", ScopeLabel: "盛包 · R7 改交期",
				Features: map[string]any{"rule_id": "R7", "mode_class": "factory_direct", "delay_bucket": "8d+"},
				Result:   &res,
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1200).Height(2600).Children(func() {
				a.coslearningContent(c, panel, themeLightForTest())
			})
		}, 1220, 2620)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "learning b2b", texts, []string{
			"影子一致率 100.0%", "改交期决策能力 1.1.0 版", "已受控上线",
			"盛包 WayLink 同步 · 清理盛包对象 · 盛包清理",
			"输入特征 延期档位 8 天以上 · 模式分类 工厂直发 · 规则编号 R7",
			"判断 驳回", "命中改交期决策能力 1.1.0 版",
			"影子判断：是 · 自动执行：否",
			"查看技术详情",
		})
		cosBatch2NoLeak(t, "learning b2b", texts, []string{
			"shengbao-waylink", "shengbao.purge_objects", "shengbao_cleanup",
			"shengbao.change_order_decide", "shengbao.purge_decide",
			"delay_bucket", "mode_class", "rule_id", "8d+", "factory_direct",
			"shadow=", "auto_handled", "USR-", "（JSON）", `{"`,
		})
		opened := cosBatch2OpenTechFoldUntil(t, tt, "shengbao.purge_objects")
		cosBatch2Want(t, "learning b2b tech", opened, []string{
			"shengbao-waylink:shengbao.purge_objects:shengbao_cleanup",
			"delay_bucket", `"auto_handle": false`, "收起技术详情",
		})

		// 错误统一中文错误块 + 技术详情
		cosTechOpenSt = map[string]bool{}
		coslearningSt = &coslearningState{tenant: "TEN-X", err: "只读试算失败（HTTP 422 LEARNING_SCOPE_INVALID）：scope 只能... test"}
		ttErr := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(800).Children(func() {
				a.coslearningContent(c, panel, themeLightForTest())
			})
		}, 1020, 820)
		ttErr.Frame()
		errTexts := strings.Join(ttErr.Texts(), "\n")
		cosBatch2Want(t, "learning error", errTexts, []string{"学习范围设置无效", "查看技术详情"})
		cosBatch2NoLeak(t, "learning error", errTexts, []string{"HTTP 422", "LEARNING_SCOPE_INVALID", "scope 只能"})
		openedErr := cosBatch2OpenTechFoldUntil(t, ttErr, "LEARNING_SCOPE_INVALID")
		cosBatch2Want(t, "learning error tech", openedErr, []string{"LEARNING_SCOPE_INVALID", "收起技术详情"})
	})

	t.Run("ledger", func(t *testing.T) {
		oldTech := cosTechOpenSt
		cosTechOpenSt = map[string]bool{}
		t.Cleanup(func() { cosTechOpenSt = oldTech })
		oldLedger := cosledgerSt
		oldUI := cosapprUISt
		t.Cleanup(func() { cosledgerSt, cosapprUISt = oldLedger, oldUI })
		cosapprUISt = &cosapprUIState{
			expanded: map[string]bool{"ledger-case-approval:APV-59031698A2614909": true},
			reasons:  map[string]*string{},
		}

		ov := mustLedger(t, probeLedgerOverview)
		ov.DecisionCases.Cases[0].Completeness = 0.5
		// 后端重复动作行：合并后主文案只出现一次中文动作名。
		ov.DecisionCases.ByAction = append(ov.DecisionCases.ByAction, ov.DecisionCases.ByAction[0])
		cosledgerSt = &cosledgerState{tenant: "TEN-X", data: ov}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1200).Height(3200).Children(func() {
				a.cosledgerContent(c, panel, themeLightForTest())
			})
		}, 1220, 3220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "ledger b2b", texts, []string{
			"近 30 天有效决策 13 条", "来源：全部", "动作：全部",
			"专有资产盘点", "清理盛包对象", "审批规则设置",
			"已排除的过期审批数 2 条",
			"业务操作", "操作人编号…", "完整度 50%", "部分留痕",
			"留痕完整度 50%（部分留痕）", "结果状态：已通过", "缺 决策理由、替代方案",
			"结果回写 0/13（未接入，未回写项留空不编造",
			"口径与说明", "查看技术详情",
		})
		if n := strings.Count(texts, "清理盛包对象"); n != 1 {
			t.Errorf("重复动作为中文名合并后应只出现 1 次，实得 %d:\n%s", n, texts)
		}
		cosBatch2NoLeak(t, "ledger b2b", texts, []string{
			"shengbao.purge_objects", "shengbao.rule_settings", "shengbao.business_action",
			"USR-F50641BBED65", "excluded.expired_approvals", "expired_approvals",
			"auto_dispatch_routine_runs", "proprietary-intelligence.v2", "element_coverage",
			"outcome_writeback", "rationale", "alternatives", "approved", "null",
			"完整率", "（JSON）", `{"`,
		})
		opened := cosBatch2OpenTechFoldUntil(t, tt, "proprietary-intelligence.v2")
		cosBatch2Want(t, "ledger b2b tech", opened, []string{
			"proprietary-intelligence.v2", "expired_approvals", "shengbao.purge_objects",
			"USR-F50641BBED65", "收起技术详情",
		})

		// 错误统一中文错误块 + 技术详情
		cosTechOpenSt = map[string]bool{}
		cosledgerSt = &cosledgerState{tenant: "TEN-X", err: "决策账拉取失败（HTTP 500）：boom"}
		ttErr := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(800).Children(func() {
				a.cosledgerContent(c, panel, themeLightForTest())
			})
		}, 1020, 820)
		ttErr.Frame()
		errTexts := strings.Join(ttErr.Texts(), "\n")
		cosBatch2Want(t, "ledger error", errTexts, []string{"服务暂时不可用，请稍后重试", "查看技术详情"})
		cosBatch2NoLeak(t, "ledger error", errTexts, []string{"HTTP 500", "boom"})
	})

	t.Run("proprietary", func(t *testing.T) {
		oldTech := cosTechOpenSt
		cosTechOpenSt = map[string]bool{}
		t.Cleanup(func() { cosTechOpenSt = oldTech })
		oldProp := cosPropSt
		t.Cleanup(func() { cosPropSt = oldProp })
		cosPropSt = &cosProprietaryState{
			tenant: "TEN-X", tab: "decisions", days: 30,
			decisions: &cosPropDecisionsResp{
				WindowDays: 30, Total: 2, Limit: 100,
				Items: []cosPropDecisionItem{
					{
						DecisionID: "APV-59031698A2614909", Source: "approval",
						Title: "shengbao.rule_settings · USR-F50641BBED65", Action: "shengbao.rule_settings",
						AgentID: "USR-F50641BBED65", At: "2026-12-26T11:42:32Z",
						OutcomeStatus: "rejected", ObjectRef: "order/123", HasOutcomeWriteback: true,
						OutcomeWriteback: map[string]any{
							"cost_cents": float64(12345), "duration_seconds": float64(600),
							"quality":         map[string]any{"passed": true, "score": float64(90), "detail": "执行回读核验通过"},
							"writeback_count": float64(0),
						},
					},
					{
						DecisionID: "APV-2", Source: "auto_dispatch", Title: "补单 · bot",
						Action: "reconcile.backfill_missing", AgentID: "USR-ABC",
						OutcomeStatus: "approved",
					},
				},
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1200).Height(2200).Children(func() {
				a.cosProprietaryContent(c, panel, themeLightForTest())
			})
		}, 1220, 2220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "proprietary b2b", texts, []string{
			"专有智能账 · 决策与真实结果对应关系（只读 + 所有者或运营可回写结果）",
			"决策来自审批与非例行自动派车；结果回写只追加「决策结果回写」记录，不改业务表。",
			"审批规则设置", "补漏补账", "补单 · 自动任务",
			"审批决策", "非例行自动派车",
			"执行账号 操作人编号…", "状态：已驳回", "状态：已通过",
			"结果回写：成本：¥123.45 · 完成时长：600 秒 · 质量：通过 · 评分 90 · 说明：执行回读核验通过 · 回写次数：0",
			"对象：订单 123", "查看详情", "查看技术详情",
		})
		cosBatch2NoLeak(t, "proprietary b2b", texts, []string{
			"shengbao.rule_settings", "reconcile.backfill_missing", "USR-F50641BBED65",
			"USR-ABC", "agent=", "状态=rejected", "状态=approved", "回写次数=",
			"decision.outcome.recorded", "proprietary-intelligence.v2", "execution_verification",
			"quality=", "（JSON）", `{"`,
		})
		opened := cosBatch2OpenTechFoldUntil(t, tt, `"decision_id"`)
		cosBatch2Want(t, "proprietary b2b tech", opened, []string{
			`"decision_id": "APV-59031698A2614909"`, `"shengbao.rule_settings"`,
			`"USR-F50641BBED65"`, `"rejected"`, "收起技术详情",
		})

		// 详情面板：去裸 JSON / 英文键，原值进技术详情。
		cosTechOpenSt = map[string]bool{}
		cosPropSt = &cosProprietaryState{
			tenant: "TEN-X", tab: "decisions", days: 30,
			decisions: &cosPropDecisionsResp{WindowDays: 30, Total: 1, Items: []cosPropDecisionItem{{
				DecisionID: "APV-59031698A2614909", Source: "approval",
				Title: "shengbao.rule_settings · USR-F50641BBED65", Action: "shengbao.rule_settings",
				OutcomeStatus: "rejected",
			}}},
			selected: "APV-59031698A2614909",
			detail: map[string]any{
				"decision_id": "APV-59031698A2614909", "case_id": "approval:APV-59031698A2614909",
				"source": "approval", "source_kind": "execution_verification",
				"title": "shengbao.rule_settings · USR-F50641BBED65", "action": "shengbao.rule_settings",
				"agent_id": "USR-F50641BBED65", "decided_by": "USR-F50641BBED65",
				"at": "2026-12-26T11:42:32Z", "outcome_status": "rejected",
				"outcome":     map[string]any{"quality": map[string]any{"passed": true, "detail": "执行回读核验通过"}, "has_any": true},
				"raw_payload": `{"x":1}`,
			},
		}
		ttDetail := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1200).Height(2200).Children(func() {
				a.cosProprietaryContent(c, panel, themeLightForTest())
			})
		}, 1220, 2220)
		ttDetail.Frame()
		detailTexts := strings.Join(ttDetail.Texts(), "\n")
		cosBatch2Want(t, "proprietary detail", detailTexts, []string{
			"决策编号：APV-59031698A2614909", "案例编号：审批记录 APV-59031698A2614909",
			"动作：审批规则设置", "来源：审批决策", "来源类型：执行核验",
			"执行账号：操作人编号…", "结果状态：已驳回",
			"结果回写：质量：通过 · 说明：执行回读核验通过",
			"查看技术详情",
		})
		cosBatch2NoLeak(t, "proprietary detail", detailTexts, []string{
			"shengbao.rule_settings", "USR-F50641BBED65", "source=", "execution_verification",
			"rejected", "decision_id", "outcome_status", "raw_payload", "详情 JSON", "（JSON）",
		})
		detailOpened := cosBatch2OpenTechFoldUntil(t, ttDetail, "raw_payload")
		cosBatch2Want(t, "proprietary detail tech", detailOpened, []string{
			`"source_kind": "execution_verification"`, `"raw_payload"`, `"decision_id"`, "收起技术详情",
		})

		// 对象字典 tab：去英文键/裸 JSON。
		cosTechOpenSt = map[string]bool{}
		cosPropSt = &cosProprietaryState{
			tenant: "TEN-X", tab: "dictionary", days: 30,
			decisions: &cosPropDecisionsResp{WindowDays: 30, Total: 0},
			dict: &cosPropDictionary{
				SchemaVersion: "object-dictionary.v0", Version: "2026-12-26.v0", Note: "口径单源",
				DecisionIDRules: []map[string]any{{"source": "approval"}},
				DedupeRules:     []map[string]any{{"id": "x"}},
				Objects: []cosPropObject{{
					Key: "shengbao_order", Label: "盛包订单", Domain: "盛包",
					SourceSystem: "waylink", Storage: "plugin_objects",
					PrimaryKey: "external_id", BusinessKey: "order_no",
					DecisionLink:    "approval.payload.object_id",
					AvailableFields: []string{"order_no", "weird_col"},
					MissingFields:   []string{"真实签收时刻"},
					TenantCount:     intPtr(10),
					Note:            "n",
				}},
			},
		}
		ttDict := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1200).Height(1600).Children(func() {
				a.cosProprietaryContent(c, panel, themeLightForTest())
			})
		}, 1220, 1620)
		ttDict.Frame()
		dictTexts := strings.Join(ttDict.Texts(), "\n")
		cosBatch2Want(t, "proprietary dict", dictTexts, []string{
			"对象字典 · 对象 1 个 · 决策编号规则 1 条 · 去重规则 1 条",
			"盛包订单", "本租户 10", "领域：盛包", "来源系统：盛包数据源",
			"存储：平台对象存储", "主键：外部单号", "业务键：订单号", "决策关联：审批 → 内容 → 对象编号",
			"可用字段：订单号、其他字段 1 个", "缺失字段：真实签收时刻",
			"查看技术详情",
		})
		cosBatch2NoLeak(t, "proprietary dict", dictTexts, []string{
			"shengbao_order", "waylink", "plugin_objects", "external_id", "order_no",
			"weird_col", "approval.payload.object_id", "object-dictionary.v0",
			"2026-12-26.v0", "key=", "（JSON）", `{"`,
		})
		dictOpened := cosBatch2OpenTechFoldUntil(t, ttDict, "object-dictionary.v0")
		cosBatch2Want(t, "proprietary dict tech", dictOpened, []string{
			"object-dictionary.v0", "shengbao_order", "plugin_objects", "收起技术详情",
		})
	})
}

// TestCosBatch2B2BFilesNoLegacyConsole 静态禁止旧控制台文案与「查看技术详情（JSON）」折叠标签。
func TestCosBatch2B2BFilesNoLegacyConsole(t *testing.T) {
	for _, fn := range []string{
		"cos_human_text.go", "cos_sources.go", "cos_sources_config.go", "cos_sources_write.go",
		"cos_sources_wl.go", "cos_connectors.go", "cos_order_monitor.go",
		"cos_learning.go", "cos_ledger.go", "cos_proprietary.go",
		"cos_apps.go", "cos_automations.go", "cos_capabilities.go",
		"cos_notices.go", "cos_plugin_tools.go",
	} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"OpenCosConsole", "控制台管理", "去控制台", "查看技术详情（JSON）"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s contains forbidden copy %q", fn, bad)
			}
		}
	}
}
