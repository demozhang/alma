package app

// 数据同步审计 2026-12-30：真实数据形态的整页渲染走查（本地 8011 实测字段与错误原文）。
// 覆盖：占位数据地址警告、从未同步的中性徽标、认证 SSL 错误中文化、
// 调度任务英文 key 不泄漏、渠道未配置/测试被拒的下一步中文、Work Ledger 取消回滚。

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCosSourcesAuditRealShapeRender(t *testing.T) {
	panel := cosB1Panel()
	a := &App{}
	ok := true
	st := &cossourcesState{
		tenant: "TEN-X",
		data: &cosSourceData{
			Plugins: []cosDataPlugin{
				{
					ID: "aichat", Name: "盛包 AI 客服", Icon: "💬", Description: "盛包运营 AI 助手",
					PluginType: "standard", AccessMode: "read_only", Status: "active",
					DataURL:   "https://example.com/aichat-placeholder",
					UpdatedAt: "2026-12-25T06:53:10Z",
				},
				{
					ID: "shengbao-waylink", Name: "盛包 waylink（只读）", Icon: "📦",
					Description: "订单/父单只读同步", PluginType: "custom", AccessMode: "read_only",
					Status: "active", DataURL: "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/waylink-fetch",
					UpdatedAt: "2026-12-29T11:30:40Z",
				},
			},
			Per: map[string]*cosDataPluginState{
				"aichat": {
					Status: &cosDataPluginStatus{
						Published: true, DataFresh: false, Reconciled: false,
						Auth:                 cosDataSourceAuth{Known: true, OK: nil, Detail: "<urlopen error [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed: unable to get local issuer certificate (_ssl.c:1010)>", ProbedAt: "2026-12-30T02:34:59Z"},
						DataFreshWindowHours: 24,
					},
					Sync:       &cosDataSyncState{Objects: []cosDataSyncObject{}},
					Batches:    &cosDataBatchesResp{},
					Credential: &cosDataSourceCredential{},
					WorkLedger: &cosWorkLedgerModeResp{OK: true, Mode: "off", ConfigMode: "", EnvMode: "off"},
				},
				"shengbao-waylink": {
					Status: &cosDataPluginStatus{
						Published: true, DataFresh: true, Reconciled: true,
						Auth:                 cosDataSourceAuth{Known: true, OK: &ok, Detail: "站内 WayLink 数据源：登录换 token 成功", ProbedAt: "2026-12-28T19:16:51Z"},
						LastSyncAt:           "2026-12-30T02:29:13Z",
						LastCompleteScanAt:   "2026-12-30T02:29:13Z",
						DataFreshWindowHours: 24,
						AutoSync:             &cosDataAutoSync{Enabled: true, IntervalSeconds: 300},
					},
					Sync: &cosDataSyncState{Objects: []cosDataSyncObject{
						{ObjectType: "", LastSyncAt: "2026-12-24T09:06:15Z"},
						{ObjectType: "receivable", LastSyncAt: "2026-12-30T02:29:13Z"},
					}},
					Batches: &cosDataBatchesResp{Count: 7786, Batches: []cosDataBatch{
						{ID: "SBAT-41F6F5582F8B", ObjectType: "receivable", Status: "success", TotalRows: 32, AlignedRows: 32,
							Report: &cosDataBatchReport{TotalRows: 32, AlignedRows: 32, CoveragePct: 100}, CreatedAt: "2026-12-30T02:27:04Z"},
					}},
					Credential: &cosDataSourceCredential{Configured: true, AuthType: "basic", KeyPrefix: "1390", UpdatedAt: "2026-12-24T11:58:40Z"},
					WorkLedger: &cosWorkLedgerModeResp{OK: true, Mode: "enforce", ConfigMode: "enforce", EnvMode: "off",
						Reason: "shadow 对账通过：活单 10567 全部有账本、缺 0、过期未结 0；切 enforce", UpdatedBy: "盛包", UpdatedAt: "2026-12-27T09:26:34Z"},
				},
			},
			Health: &cosDataHealth{
				WindowHours: 24,
				Jobs: []cosDataJob{
					{Job: "shengbao_workflow", Label: "shengbao_workflow", LastStatus: "ok", LastRunAt: "2026-12-30T02:21:55Z", Runs24h: 42, OK24h: 42},
				},
				Notes: []string{"数据源 = system_job_runs（scheduler 每轮一行，append-only）"},
			},
		},
		pluginErr: map[string]string{
			"aichat": "认证探测失败：数据地址的证书校验失败（证书不受信任或已过期），请检查数据地址配置",
		},
		pluginNote:  map[string]string{},
		wlMode:      map[string]string{},
		wlReason:    map[string]*string{},
		wlErr:       map[string]string{},
		wlNote:      map[string]string{},
		confirmMode: map[string]bool{},
	}
	cosB1ResetSources(t, st)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2600).Children(func() {
			a.cossourcesContent(c, panel, themeLightForTest())
		})
	}, 1220, 2620)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "sources-audit", texts, []string{
		"数据源与同步 · 插件 2 个 · 调度窗口 24 小时",
		"暂无同步数据", "认证：失败（数据地址的证书校验失败（证书不受信任或已过期），请检查数据地址配置）",
		"数据地址为空或为示例占位地址：认证探测会失败；接入真实数据前请先配置真实地址。",
		"凭据：未配置（同步与认证探测将使用匿名访问）",
		"数据新鲜", "已对账",
		"认证：正常", "自动同步：开 · 每 300 秒",
		"对象同步状态 · 2 项", "未分类（历史）", "应收单",
		"最近同步批次（共 7786 批，显示最近 1 批）", "成功 · 32/32 行 · 100.0%",
		"盛包流程任务", "最近成功", "24h 运行 42 · 成功 42 · 失败 0",
		"工作账本：强制拦截（配置 强制拦截）",
		"认证探测失败：数据地址的证书校验失败",
	})
	cosBatch2NoLeak(t, "sources-audit", texts, []string{
		"urlopen", "CERTIFICATE_VERIFY_FAILED", "certificate verify failed", "_ssl", "shengbao_workflow",
		"数据不新鲜",
	})
}

func TestCosConnectorsAuditRealShapeRender(t *testing.T) {
	old := cosconnectorsSt
	cosconnectorsSt = &cosconnectorsState{
		tenant: "TEN-X",
		data: &cosConnectorsData{
			Cards: &cosConnectorsResp{
				Connected: 1, Available: 2,
				Connectors: []cosConnectorCard{
					{
						ID: "packaging-source", Name: "包装 / 客户源", Category: "data",
						Desc: "客户、应收、SKU 与起订量", Hint: "接上后能查欠款", Status: "connected",
						Detail: "已连 http://127.0.0.1:8765",
						Setup:  cosConnectorSetup{Mode: "pull", ModeLabel: "我们去拉它（配地址 + 探活）", Need: []string{"客户源地址 base_url"}, Where: []string{"服务环境变量 PACKAGING_BASE_URL（超时 PACKAGING_TIMEOUT_SECONDS）"}, Verify: "curl /health", Owner: "客户/包装系统方"},
					},
					{ID: "rule-book", Name: "规则账", Category: "efficiency", Status: "available", Detail: "还没写计费规则，去规则账加一条", Setup: cosConnectorSetup{Mode: "builtin", ModeLabel: "已经内置，不用接"}},
				},
			},
			Channels: &cosConnectorChannelsResp{Channels: []cosConnectorChannel{
				{Channel: "wecom", Label: "企微群", What: "在群里接单", Configured: false, Enabled: false, LastStatus: "untested"},
				{Channel: "wecom-aibot", Label: "企业微信智能机器人", What: "长连接", Configured: false, Enabled: false, LastStatus: "untested"},
			}},
		},
		endpoints: map[string]*string{}, secrets: map[string]*string{}, enabled: map[string]*bool{},
		note: map[string]string{"wecom-aibot": "测试成功"},
		errs: map[string]string{
			"wecom":       "测试失败：渠道还没填地址：请先在上方填好地址与密钥并保存，再点「发测试」",
			"wecom-aibot": "保存渠道失败：地址格式不对：需以 http(s) 开头的完整网址（智能机器人可填长连接标识）",
		},
	}
	t.Cleanup(func() { cosconnectorsSt = old })
	panel := cosB1Panel()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(2000).Children(func() {
			(&App{}).cosconnectorsContent(c, panel, themeLightForTest())
		})
	}, 1120, 2020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "connectors-audit", texts, []string{
		"连接器与渠道 · 连接器 2 个（已连 1 / 可接入 2）· 渠道 2 个",
		"连接器卡片为只读指引；渠道的地址与密钥在此配置",
		"已连接", "可接入", "数据类", "效率类", "未配置", "停用", "未测试",
		"测试失败：渠道还没填地址：请先在上方填好地址与密钥并保存，再点「发测试」",
		"保存渠道失败：地址格式不对：需以 http(s) 开头的完整网址（智能机器人可填长连接标识）",
		"测试成功",
	})
	cosBatch2NoLeak(t, "connectors-audit", texts, []string{
		"wecom", "untested", "notaurl",
	})
}

// TestCosSourcesWLCancelResetsSelection 取消切换后选择器回到当前真实模式（不残留未生效选择）。
func TestCosSourcesWLCancelResetsSelection(t *testing.T) {
	panel := cosB1Panel()
	a := &App{}
	ok := true
	st := &cossourcesState{
		tenant: "TEN-X",
		data: &cosSourceData{
			Plugins: []cosDataPlugin{{ID: "p1", Name: "盛包数据源", Icon: "🔗", Status: "active", PluginType: "custom", AccessMode: "read_only"}},
			Per: map[string]*cosDataPluginState{"p1": {
				Status:     &cosDataPluginStatus{DataFresh: true, Auth: cosDataSourceAuth{Known: true, OK: &ok}},
				WorkLedger: &cosWorkLedgerModeResp{OK: true, Mode: "enforce", ConfigMode: "enforce", EnvMode: "off", Reason: "灰度完成", UpdatedAt: "2026-12-27T09:26:34Z"},
			}},
		},
		pluginErr:   map[string]string{},
		pluginNote:  map[string]string{},
		wlMode:      map[string]string{"p1": "shadow"}, // 用户在弹层选了 shadow（未提交）
		wlReason:    map[string]*string{},
		wlErr:       map[string]string{},
		wlNote:      map[string]string{},
		confirmMode: map[string]bool{},
	}
	cosB1ResetSources(t, st)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1200).Children(func() {
			a.cossourcesContent(c, panel, themeLightForTest())
		})
	}, 1120, 1220)
	tt.Frame()
	if err := tt.Click("切换模式"); err != nil {
		t.Fatalf("click 切换模式: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认切换工作账本模式为 影子运行（只记录，不阻断）？") {
		t.Fatalf("confirm row missing:\n%s", texts)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if st.confirmMode["p1"] {
		t.Fatalf("confirmMode should be cleared after cancel")
	}
	if got := st.wlMode["p1"]; got != "enforce" {
		t.Fatalf("wlMode after cancel = %q, want enforce (真实模式)", got)
	}
}

// TestCosSourcesProbeConfirmFlow 认证探测也有确认：点「认证探测」先出确认行（只验凭据、不写业务数据），
// 取消回到按钮；确认后进入处理中。
func TestCosSourcesProbeConfirmFlow(t *testing.T) {
	panel := cosB1Panel()
	a := &App{}
	ok := true
	st := &cossourcesState{
		tenant: "TEN-X",
		data: &cosSourceData{
			Plugins: []cosDataPlugin{{ID: "p1", Name: "盛包数据源", Icon: "🔗", Status: "active", PluginType: "custom", AccessMode: "read_only"}},
			Per: map[string]*cosDataPluginState{"p1": {
				Status: &cosDataPluginStatus{DataFresh: true, Auth: cosDataSourceAuth{Known: true, OK: &ok}},
			}},
		},
		pluginErr:   map[string]string{},
		pluginNote:  map[string]string{},
		wlMode:      map[string]string{},
		wlReason:    map[string]*string{},
		wlErr:       map[string]string{},
		wlNote:      map[string]string{},
		confirmMode: map[string]bool{},
	}
	cosB1ResetSources(t, st)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1100).Children(func() {
			a.cossourcesContent(c, panel, themeLightForTest())
		})
	}, 1120, 1120)
	tt.Frame()
	if err := tt.Click("认证探测"); err != nil {
		t.Fatalf("click 认证探测: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "确认认证探测？只验证凭据能不能连通数据源，不写业务数据。") {
		t.Fatalf("probe confirm row missing:\n%s", texts)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if st.confirmProbe != "" {
		t.Fatalf("confirmProbe should be cleared after cancel: %q", st.confirmProbe)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "原生操作：认证探测只验凭据；手动同步只更新本地快照/批次（不写源端）。") {
		t.Fatalf("buttons row should return after cancel:\n%s", texts)
	}
}
