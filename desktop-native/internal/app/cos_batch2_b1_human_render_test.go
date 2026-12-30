package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosB1Panel() *cosPanel {
	return &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-"}
}

func cosB1ResetSources(t *testing.T, st *cossourcesState) {
	t.Helper()
	oldSt, oldEdit := cossourceSt, cosSourcesPluginEditSt
	cosTechOpenSt = map[string]bool{}
	cossourceSt = st
	cosSourcesPluginEditSt = &cosSourcesPluginEdit{pluginID: "other-plugin"}
	t.Cleanup(func() { cossourceSt, cosSourcesPluginEditSt = oldSt, oldEdit })
}

func TestCosSourcesB1HumanizedRender(t *testing.T) {
	panel := cosB1Panel()
	a := &App{}
	ok := false
	st := &cossourcesState{
		tenant: "TEN-X",
		data: &cosSourceData{
			Plugins: []cosDataPlugin{{
				ID: "shengbao-waylink", Name: "盛包数据源", Icon: "🔗", Description: "只读同步订单与客户",
				PluginType: "custom", AccessMode: "read_only", Status: "active", DataURL: "/fetch",
				UpdatedAt: "2026-12-28T05:07:54Z",
			}},
			Per: map[string]*cosDataPluginState{"shengbao-waylink": {
				Status: &cosDataPluginStatus{
					Published: true, DataFresh: true, Reconciled: false, CompleteWatermarkFrozen: false,
					Auth:                 cosDataSourceAuth{Known: true, OK: &ok, Detail: "令牌过期", ProbedAt: "2026-12-28T17:00:00Z"},
					LastSyncAt:           "2026-12-28T17:10:48Z",
					LastCompleteScanAt:   "2026-12-28T17:10:48Z",
					DataFreshWindowHours: 24,
					AutoSync:             &cosDataAutoSync{Enabled: true, IntervalSeconds: 300},
				},
				Sync: &cosDataSyncState{Objects: []cosDataSyncObject{
					{ObjectType: "order", LastSyncAt: "2026-12-28T17:10:48Z", LastCompleteScanAt: "2026-12-28T17:10:48Z", IncompleteReason: "页码中断"},
					{ObjectType: "customer", LastSyncAt: "2026-12-28T17:10:48Z"},
				}},
				Batches: &cosDataBatchesResp{Count: 9, Batches: []cosDataBatch{
					{ID: "SBAT-1", ObjectType: "order", Status: "success", CreatedAt: "2026-12-28T17:08:58Z",
						Report: &cosDataBatchReport{TotalRows: 30, AlignedRows: 29, CoveragePct: 96.7}},
					{ID: "SBAT-2", ObjectType: "customer", Status: "weird_state", CreatedAt: "2026-12-28T17:09:00Z", IncompleteReason: "缺页"},
				}},
				Credential: &cosDataSourceCredential{Configured: true, AuthType: "bearer_token", KeyPrefix: "wl_abc", UpdatedAt: "2026-12-28T06:00:00Z"},
				WorkLedger: &cosWorkLedgerModeResp{OK: true, Mode: "enforce", ConfigMode: "enforce", EnvMode: "off", Reason: "灰度完成", UpdatedBy: "老板", UpdatedAt: "2026-12-27T09:26:34Z"},
			}},
			Health: &cosDataHealth{
				WindowHours: 24,
				Jobs: []cosDataJob{
					{Job: "shengbao_workflow", Label: "盛包流程", LastStatus: "ok", LastRunAt: "2026-12-28T17:03:51Z", Runs24h: 76, OK24h: 76},
					{Job: "sync_retry", Label: "", LastStatus: "error", Failed24h: 2,
						LastError: `Get "http://127.0.0.1:8011/ops": context deadline exceeded`},
				},
				Notes: []string{"只读，不写任何表"},
			},
		},
		pluginErr: map[string]string{
			"shengbao-waylink": `认证探测失败：Post "http://127.0.0.1:8011/x": dial tcp 127.0.0.1:8011: connect: connection refused`,
		},
		pluginNote:  map[string]string{"shengbao-waylink": "同步完成：拉取 42 条 · 完整扫描"},
		wlMode:      map[string]string{},
		wlReason:    map[string]*string{},
		wlErr:       map[string]string{},
		wlNote:      map[string]string{},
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
	cosBatch2Want(t, "sources", texts, []string{
		"数据源与同步 · 插件 1 个 · 调度窗口 24 小时",
		"类型 自定义", "只读接入", "自动同步：开 · 每 300 秒", "认证：失败（数据源凭据已失效，请更新凭据后重试）",
		"订单", "客户", "成功 · 29/30 行 · 96.7%", "其他状态",
		"工作账本：强制拦截（配置 强制拦截）", "灰度完成 · 更新 12-27 17:26 · 老板",
		"凭据：已配置 · 类型 令牌认证 · 前缀 wl_abc",
		"同步重试", "最近成功", "最近错误：加载超时，请稍后重试",
		"认证探测失败：无法连接服务，请检查网络后重试",
		"同步完成：拉取 42 条 · 完整扫描", "查看技术详情",
	})
	cosBatch2NoLeak(t, "sources", texts, []string{
		"read_only", "custom", "bearer_token", "enforce", "shadow", "weird_state", "success",
		"shengbao_workflow", "context deadline", "dial tcp", "connection refused", "http://",
		"auto_sync", "interval_seconds", "enabled\":", `{"`,
	})
	opened := cosBatch2OpenTechFoldUntil(t, tt, `"mode": "enforce"`)
	cosBatch2Want(t, "sources tech", opened, []string{`"mode": "enforce"`, `"config_mode"`, `"env_mode"`, "收起技术详情"})

	// 页面级错误：主文案中文，技术详情默认收起，点开可见原始 HTTP 错误。
	stErr := &cossourcesState{tenant: "TEN-X", err: "数据源拉取失败：HTTP 502：bad gateway"}
	cosB1ResetSources(t, stErr)
	ttErr := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(900).Height(800).Children(func() {
			a.cossourcesContent(c, panel, themeLightForTest())
		})
	}, 920, 820)
	ttErr.Frame()
	errTexts := strings.Join(ttErr.Texts(), "\n")
	cosBatch2Want(t, "sources error", errTexts, []string{"服务暂时不可用，请稍后重试", "查看技术详情"})
	cosBatch2NoLeak(t, "sources error", errTexts, []string{"HTTP 502", "bad gateway"})
	if err := ttErr.Click("查看技术详情"); err != nil {
		t.Fatalf("click source error fold: %v", err)
	}
	ttErr.Frame()
	if openedErr := strings.Join(ttErr.Texts(), "\n"); !strings.Contains(openedErr, "HTTP 502") || !strings.Contains(openedErr, "bad gateway") {
		t.Errorf("source error tech fold missing raw error:\n%s", openedErr)
	}
}

func TestCosConnectorsB1HumanizedRender(t *testing.T) {
	old := cosconnectorsSt
	cosconnectorsSt = &cosconnectorsState{
		tenant: "TEN-X",
		data: &cosConnectorsData{
			Cards: &cosConnectorsResp{
				Connected: 1, Available: 2,
				Connectors: []cosConnectorCard{
					{
						ID: "packaging-source", Name: "包装客户源", Category: "data",
						Desc: "客户与应收数据", Hint: "接上后能查欠款", Status: "connected",
						Detail: "已连 http://127.0.0.1:8765",
						Setup: cosConnectorSetup{
							Mode: "pull", ModeLabel: "我们去拉它", Need: []string{"base_url"},
							Where: []string{"env"}, Verify: "curl /health", Owner: "运维",
						},
					},
					{ID: "eff-source", Name: "效率连接器", Category: "channel", Status: "available", Setup: cosConnectorSetup{Mode: "push", ModeLabel: ""}},
				},
			},
			Channels: &cosConnectorChannelsResp{Channels: []cosConnectorChannel{
				{Channel: "wecom", Label: "企微群", What: "群里接单", Configured: false, Enabled: false, LastStatus: "untested"},
				{Channel: "wecom-aibot", Label: "智能机器人", What: "长连接", Configured: true, Enabled: true,
					Endpoint: "bot-id", SecretMasked: "abc***", LastStatus: "sent",
					LastDetail: `{"ok":true,"detail":"发送成功"}`, LastTestAt: "2026-12-29T01:00:00Z"},
			}},
		},
		endpoints: map[string]*string{}, secrets: map[string]*string{}, enabled: map[string]*bool{},
		note: map[string]string{"wecom-aibot": "测试成功：发送成功"},
		errs: map[string]string{
			"wecom": `保存渠道失败：Put "http://127.0.0.1:8011/connectors/channels/wecom": dial tcp 127.0.0.1:8011: connect: connection refused`,
		},
	}
	t.Cleanup(func() { cosconnectorsSt = old })
	panel := cosB1Panel()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(2400).Children(func() {
			(&App{}).cosconnectorsContent(c, panel, themeLightForTest())
		})
	}, 1120, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "connectors", texts, []string{
		"连接器与渠道 · 连接器 2 个（已连 1 / 可接入 2）· 渠道 2 个",
		"数据类", "渠道类", "已连接", "可接入",
		"状态：详情见技术详情", "接入方式：我们去拉它", "需要：接口地址", "配置位置：服务端环境变量",
		"验证：详情见技术详情", "负责人/责任方：运维",
		"企微群 · 企业微信", "智能机器人 · 企业微信",
		"测试详情：说明：发送成功 · 是否通过：是",
		"保存渠道失败：无法连接服务，请检查网络后重试", "测试成功：发送成功",
	})
	cosBatch2NoLeak(t, "connectors", texts, []string{
		"data", "channel", "base_url", "env", "curl /health", "http://127.0.0.1:8765",
		"connected", "available", "sent", "untested", "wecom", "dial tcp", "connection refused",
		"last_detail", `{"ok"`, "Secret",
	})
}

func TestCosCapabilitiesB1HumanizedRender(t *testing.T) {
	old := coscapabilitiesSt
	cosTechOpenSt = map[string]bool{}
	coscapabilitiesSt = &coscapabilitiesState{
		tenant: "TEN-X", selected: "p1",
		data: &cosCapabilitiesData{
			Plugins: []cosDataPlugin{{ID: "p1", Name: "数据源一"}},
			Per: map[string]*cosCapabilityPluginState{"p1": {Versions: &cosCapabilityVersionsResp{
				PluginID: "p1", Count: 1,
				Versions: []cosCapabilityVersion{{
					ID: "CVER-1", PluginID: "p1", CapabilityID: "order.read", Version: "1.0",
					Status: "draft", ChangeNote: "初始版本", CreatedBy: "老板", CreatedAt: "2026-12-29T01:00:00Z",
				}},
			}}},
		},
		note: map[string]string{"register:p1": "已登记能力版本草稿"},
		actionErr: map[string]string{
			"accept:CVER-1": "验收失败：HTTP 422 BAD_TRANSITION：状态只能逐级推进",
			"register:p1":   "登记失败：能力标识与版本号必填",
		},
		lastAccept: map[string]*cosCapabilityAcceptanceResp{},
	}
	t.Cleanup(func() { coscapabilitiesSt = old })
	panel := cosB1Panel()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(2000).Children(func() {
			(&App{}).coscapabilitiesContent(c, panel, themeLightForTest())
		})
	}, 1120, 2020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "capabilities", texts, []string{
		"能力版本 · 插件 1 个", "当前插件：数据源一", "草稿", "初始版本", "老板",
		"验收失败：当前状态不允许该操作", "登记失败：能力标识与版本号必填",
		"已登记能力版本草稿", "查看技术详情",
	})
	cosBatch2NoLeak(t, "capabilities", texts, []string{
		"draft", "BAD_TRANSITION", "HTTP 422", `"status"`, "capability_id", "created_by", `{"`,
	})
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click capability tech fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "capabilities tech", opened, []string{`"status": "draft"`, `"capability_id"`, "收起技术详情"})
}

func TestCosPluginToolsB1HumanizedRender(t *testing.T) {
	old := cospluginToolsSt
	t.Cleanup(func() { cospluginToolsSt = old })
	panel := cosB1Panel()
	a := &App{}

	t.Run("discover", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		cospluginToolsSt = &cospluginToolsState{
			tenant: "TEN-X", plugins: []cosPluginToolPlugin{{ID: "p1", Name: "数据源一"}},
			selected: "p1", tab: "discover", dDataURL: "/v1/x", dObjectType: "customer",
			dRes: &cosDiscoverFieldsResp{
				Rows: 2,
				Fields: []cosDiscoverField{{
					Name: "cust_code", Sample: "C001", Suggested: "code", Confidence: "high",
					Inferred: map[string]any{"type": "string", "reason": "同名"},
				}},
				SuggestedMap: map[string]string{"cust_code": "code"},
				Unmapped:     []string{"x"},
				IDCheck:      map[string]any{"id_field": "cust_code", "unique": true, "dup_count": float64(0)},
				Note:         "ok",
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1400).Children(func() {
				a.cospluginToolsContent(c, panel, themeLightForTest())
			})
		}, 1120, 1420)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "ptools discover", texts, []string{
			"字段发现（只读预览，不写入数据库）",
			"拉取 2 行 · 识别 1 个字段 · 建议映射 1 个 · 未映射 1 个",
			"说明：正常", "主键检查：重复行数：0 · 是否唯一：是",
			"建议映射：cust_code → code", "置信 高", "样例：C001", "类型：文本 · 原因：同名",
			"查看技术详情",
		})
		cosBatch2NoLeak(t, "ptools discover", texts, []string{
			"type=", "type：string", "id_check", "dup_count", `{"`, "note=", "suggested_map", "discover-fields",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click discover tech fold: %v", err)
		}
		tt.Frame()
		opened := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "ptools discover tech", opened, []string{`"id_check"`, `"type": "string"`, `"suggested_map"`, "收起技术详情"})
	})

	t.Run("preview", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cospluginToolsState{
			tenant: "TEN-X", plugins: []cosPluginToolPlugin{{ID: "p1", Name: "数据源一"}},
			selected: "p1", tab: "preview",
			pRes: &cosPreviewAlignResp{
				OK: true, PluginID: "p1", AccessMode: "read_only", WillSync: true, Note: "ok", Rows: 2,
				SampleRows:      []any{map[string]any{"order_no": "O1"}},
				IDCheck:         map[string]any{"unique": true},
				AlignmentReport: map[string]any{"summary": map[string]any{"aligned": float64(2)}},
				MappingPreview:  []cosPreviewMapping{{Source: "cust_code", Target: "code", Meaning: "客户编码", Unit: "分"}},
				ReadOnly:        true,
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1200).Children(func() {
				a.cosPluginPreviewView(c, panel, themeLightForTest(), st)
			})
		}, 1120, 1220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "ptools preview", texts, []string{
			"预览对齐 · 插件 p1（只读试读，不写入）",
			"只读：是 · 将同步：是 · 行数：2 · 接入方式：只读接入",
			"说明：正常", "主键检查：是否唯一：是", "字段映射：cust_code → code（客户编码） · 单位 分",
			"对齐报告：摘要：已对齐 2", "样例行 1 行：订单号：O1", "查看技术详情",
		})
		cosBatch2NoLeak(t, "ptools preview", texts, []string{
			"read_only=", "will_sync", "access_mode", "只读=true", "aligned", "sample_rows",
			"alignment_report", `{"`, "id_check", "unique",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click preview tech fold: %v", err)
		}
		tt.Frame()
		opened := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "ptools preview tech", opened, []string{`"alignment_report"`, `"sample_rows"`, `"read_only": true`, "收起技术详情"})
	})

	t.Run("skill", func(t *testing.T) {
		st := &cospluginToolsState{
			tenant: "TEN-X", plugins: []cosPluginToolPlugin{{ID: "p1", Name: "数据源一"}},
			selected: "p1", tab: "skill",
			sRes: &cosSkillDocResp{
				PluginID: "p1", ObjectCounts: map[string]int{"customer": 2, "order": 0},
				Markdown: "# 数据源说明\n只读同步订单与客户。",
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(800).Children(func() {
				a.cosPluginSkillView(c, panel, themeLightForTest(), st)
			})
		}, 1020, 820)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "ptools skill", texts, []string{"Skill 文档 · 插件 p1", "对象计数：客户 2 · 订单 0", "只读同步订单与客户。"})
		cosBatch2NoLeak(t, "ptools skill", texts, []string{"customer=", "order=", `"object_counts"`, "/skill-doc"})
	})
}

func TestCosAppsB1HumanizedRender(t *testing.T) {
	old := cosAppsSt
	t.Cleanup(func() { cosAppsSt = old })
	panel := cosB1Panel()
	a := &App{}
	mkApps := func() *cosAppsResp {
		return &cosAppsResp{Count: 2, WorkspaceURL: "https://waylink.example", Items: []cosAppItem{
			{
				AppID: "ai", Name: "主 Agent", Icon: "✦", Kind: "internal", Description: "对话助手",
				Scopes: []string{"workspace:read"}, AvailableScopes: []string{"workspace:read", "chat:write"},
				Actions: []string{"chat"}, Installed: false,
			},
			{
				AppID: "my-app", Name: "我的应用", Icon: "🧩", Kind: "custom", Description: "自定义接入",
				Scopes: []string{"workspace:read", "data:read"}, AvailableScopes: []string{"workspace:read", "data:read"},
				Actions: []string{"do"}, Installed: true,
			},
		}}
	}
	cosAppsSt = &cosAppsState{
		tenant: "TEN-X", apps: mkApps(),
		policy: &cosAppPolicy{InstallApprovalRequired: true, RequireReason: false},
		requests: []cosAppRequest{{
			ID: "APRQ-1", AppID: "my-app", Kind: "install", Scopes: []string{"workspace:read", "chat:write"},
			Reason: "需要接入", Status: "pending", CreatedBy: "老板", CreatedAt: "2026-12-29T01:00:00Z",
		}},
		actErr: "安装应用失败：HTTP 502：bad gateway",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2400).Children(func() {
			a.cosAppsContent(c, panel, themeLightForTest())
		})
	}, 1220, 2420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "apps", texts, []string{
		"应用市场 · 2 个（内置应用只读展示；自定义应用所有者或运营可管理）",
		"内置", "自定义", "已安装", "未安装",
		"可申请权限：读取工作区、发送消息", "已授权权限：读取工作区、读取数据",
		"可用动作：1 个",
		"治理策略：安装需审批：是 · 申请需原因：否（策略修改仅平台管理员）",
		"可选权限：读取工作区、读取频道、发送消息、读取流程、管理流程、读取代码仓库、写入工单、读取数据、写入数据、操作应用",
		"APRQ-1 · my-app · 安装申请", "待审核", "权限范围：读取工作区、发送消息 · 原因：需要接入 · 申请人 老板",
		"安装应用失败：服务暂时不可用，请稍后重试", "查看权限标识（技术详情）",
	})
	cosBatch2NoLeak(t, "apps", texts, []string{
		"internal", "custom", "workspace:read", "chat:write", "data:read", "install",
		"pending", "scopes", "actions：", "install_approval_required", "HTTP 502", "bad gateway",
	})
	if err := tt.Click("查看权限标识（技术详情）"); err != nil {
		t.Fatalf("click scope catalog fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "apps scope tech", opened, []string{"workspace:read", "chat:write", "收起技术详情"})

	t.Run("single app json fold", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		cosAppsSt = &cosAppsState{
			tenant: "TEN-X",
			apps: &cosAppsResp{Count: 1, Items: []cosAppItem{{
				AppID: "my-app", Name: "我的应用", Icon: "🧩", Kind: "custom", Description: "自定义接入",
				Scopes: []string{"workspace:read"}, AvailableScopes: []string{"workspace:read"},
				Actions: []string{"do"}, Installed: true,
			}}},
		}
		tt2 := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1400).Children(func() {
				a.cosAppsContent(c, panel, themeLightForTest())
			})
		}, 1020, 1420)
		tt2.Frame()
		if err := tt2.Click("查看技术详情"); err != nil {
			t.Fatalf("click app tech fold: %v", err)
		}
		tt2.Frame()
		opened2 := strings.Join(tt2.Texts(), "\n")
		cosBatch2Want(t, "app json tech", opened2, []string{`"scopes"`, `"workspace:read"`, "收起技术详情"})
	})

	t.Run("form chinese", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		cosAppsSt = &cosAppsState{
			tenant: "TEN-X", apps: mkApps(), formOpen: true,
			form: cosAppForm{Icon: "🧩", AuthType: "bearer_token"},
		}
		tt3 := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1800).Children(func() {
				a.cosAppsContent(c, panel, themeLightForTest())
			})
		}, 1120, 1820)
		tt3.Frame()
		texts3 := strings.Join(tt3.Texts(), "\n")
		cosBatch2Want(t, "apps form", texts3, []string{
			"添加自定义应用", "可选权限：读取工作区", "查看权限标识（技术详情）", "令牌认证",
		})
		cosBatch2NoLeak(t, "apps form", texts3, []string{
			"Bearer Token", "scopes 逗号分隔", "app_id（", "action_scopes JSON", "config JSON", "actions 逗号分隔",
		})
	})
}

func TestCosConfigCenterB1HumanizedRender(t *testing.T) {
	old := cosConfigCenterSt
	t.Cleanup(func() { cosConfigCenterSt = old })
	panel := cosB1Panel()
	a := &App{}

	t.Run("mapping", func(t *testing.T) {
		cosConfigCenterSt = &cosConfigCenterState{
			tenant: "TEN-X", selected: "p1", tab: "mapping",
			plugins:    []cosConfigPlugin{{ID: "p1", Name: "盛包数据源"}},
			mapObjType: "order", mapIDField: "id",
			mapRows: []cosMappingRow{
				{Source: "orderNo", Target: "order_no", Meaning: "订单号"},
				{Source: "amt", Target: "amount_cents", Meaning: "金额", Unit: "分"},
			},
			actErr: "保存映射失败：HTTP 500：boom",
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1200).Height(1600).Children(func() {
				a.cosConfigCenterContent(c, panel, themeLightForTest())
			})
		}, 1220, 1620)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "config mapping", texts, []string{
			"映射与权限 · 字段映射 / 权限约束（保存后写入审计；所有者或运营可改，只读成员仅查看）",
			"字段映射（当前插件 盛包数据源；保存时仅替换所选对象的字段映射，其余对象原样保留）",
			"对象类型：订单",
			"字段映射表（客户字段 → 平台标准字段；可点 ▾ 从该对象类型的标准字段词典里选，也可手输；金额、余额、电量等数值字段必须填单位）",
			"保存映射失败：服务暂时不可用，请稍后重试",
		})
		cosBatch2NoLeak(t, "config mapping", texts, []string{
			"config_patch", "config.objects", "PATCH", "owner/ops", "viewer 只读",
			"balance_cents", "id_field（主键字段）", "HTTP 500", "boom",
		})
	})

	t.Run("perm badges", func(t *testing.T) {
		cosConfigCenterSt = &cosConfigCenterState{
			tenant: "TEN-X", selected: "p1", tab: "perm",
			plugins: []cosConfigPlugin{{ID: "p1", Name: "盛包数据源"}},
			capRaw: []map[string]any{{
				"capability": map[string]any{
					"id": "p1.order.query", "version": "1.2.0", "domain": "ops",
					"object_type": "order", "risk_level": "L1", "description": "查询订单",
				},
				"implementation": map[string]any{"field_map": map[string]any{"orderNo": "order_no"}},
				"tenant_config":  map[string]any{"read_scope": "owner_only"},
			}},
			capRows:    []cosCapPermRow{{ID: "p1.order.query", ReadScope: "owner_only", Sensitive: "phone"}},
			capDerived: true, hadObjects: true,
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1200).Children(func() {
				a.cosConfigCenterContent(c, panel, themeLightForTest())
			})
		}, 1120, 1220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "config perm", texts, []string{
			"权限约束（谁能看这些数据 / 敏感字段）· 插件 盛包数据源",
			"运营", "低风险", "订单", "仅负责人可见", "映射 1 个字段 · 查询订单",
			"旧格式：当前只配置了字段映射，还没有权限约束；保存时会自动升级为新的权限约束格式（字段映射会并入能力声明，不会丢）。",
		})
		cosBatch2NoLeak(t, "config perm", texts, []string{
			"config.capabilities", "objects:null", "owner_only", "tenant/owner_only",
			"L1", "旧 console", "console",
		})
	})
}

func TestCosAutomationsB1HumanizedRender(t *testing.T) {
	old := cosAutomationsSt
	cosTechOpenSt = map[string]bool{}
	cosAutomationsSt = &cosAutomationsState{
		tenant: "TEN-X",
		rules: []cosAutomationRule{
			{
				ID: "ARL-1", Name: "关键词转任务", SourceType: "channel", SourceID: "C1",
				TriggerType: "keyword", Keyword: "加急", TaskType: "workflow.custom", Role: "operations",
				Condition:        map[string]any{"max_amount_cents": float64(1000)},
				RateLimit:        map[string]any{"max_per_hour": float64(10)},
				Output:           map[string]any{"channel": "wecom"},
				ApprovalRequired: true, Enabled: true, SkillID: "skill-1",
			},
			{
				ID: "ARL-2", Name: "定时规则", SourceType: "app", SourceID: "*",
				TriggerType: "schedule.cron", TaskType: "workflow.reconcile", Role: "owner",
				Condition: map[string]any{"weird_key": "internal_enum"},
				RateLimit: map[string]any{}, Output: map[string]any{}, Enabled: false,
			},
		},
		actErr: "保存自动化规则失败：HTTP 500：boom",
	}
	t.Cleanup(func() { cosAutomationsSt = old })
	panel := cosB1Panel()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1200).Height(2200).Children(func() {
			(&App{}).cosAutomationsContent(c, panel, themeLightForTest())
		})
	}, 1220, 2220)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "automations", texts, []string{
		"自动化规则 · 2 条（所有者或运营可改，只读成员仅查看）",
		"ARL-1 · 来源：频道 C1 · 关键词 · 触发关键词：加急 · 任务类型：自定义流程 · 处理角色：运营 · 需审批 · 技能：skill-1",
		"触发条件：金额上限：¥10.00 · 频率限制：每小时上限：10 · 输出：渠道：企业微信",
		"停用", "来源：应用 全部", "定时触发", "任务类型：流程任务", "处理角色：所有者",
		"触发条件：详见技术详情", "保存自动化规则失败：服务暂时不可用，请稍后重试",
		"查看技术详情",
	})
	cosBatch2NoLeak(t, "automations", texts, []string{
		"condition=", "rate_limit=", "output=", "workflow.custom", "workflow.reconcile",
		"operations", "channel", "weird_key", "internal_enum", "max_per_hour", "wecom",
		"HTTP 500", "boom", `{"`,
	})
	opened := cosBatch2OpenTechFoldUntil(t, tt, `"max_per_hour"`)
	cosBatch2Want(t, "automations tech", opened, []string{`"condition"`, `"rate_limit"`, `"max_per_hour"`, "收起技术详情"})
}

func TestCosNoticesB1HumanizedRender(t *testing.T) {
	old := cosNoticesSt
	cosTechOpenSt = map[string]bool{}
	cosNoticesSt = &cosNoticesState{
		tenant: "TEN-X", selected: "p1",
		plugins: []cosPluginToolPlugin{{ID: "p1", Name: "盛包数据源"}},
		notices: []cosPluginNotice{{
			ID: "NTC-1", Title: "维护通知", Body: "今晚 23:00 维护", Pinned: true,
			CreatedBy: "老板", CreatedAt: "2026-12-29T01:00:00Z",
			UpdatedBy: "owner", UpdatedAt: "2026-12-29T01:00:00Z",
		}},
		actErr: "删除通知失败：HTTP 500：boom",
	}
	t.Cleanup(func() { cosNoticesSt = old })
	panel := cosB1Panel()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1400).Children(func() {
			(&App{}).cosNoticesContent(c, panel, themeLightForTest())
		})
	}, 1120, 1420)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "notices", texts, []string{
		"维护通知", "今晚 23:00 维护", "置顶",
		"NTC-1 · 更新于 12-29 09:00 · 所有者",
		"删除通知失败：服务暂时不可用，请稍后重试",
		"查看技术详情",
	})
	cosBatch2NoLeak(t, "notices", texts, []string{
		"pinned", "true", "created_by", "updated_by", "owner", "HTTP 500", "boom", `{"`,
	})
	opened := cosBatch2OpenTechFoldUntil(t, tt, `"created_by"`)
	cosBatch2Want(t, "notices tech", opened, []string{`"pinned": true`, `"created_by"`, "收起技术详情"})

	t.Run("form chinese", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		cosNoticesSt = &cosNoticesState{
			tenant: "TEN-X", selected: "p1",
			plugins:  []cosPluginToolPlugin{{ID: "p1", Name: "盛包数据源"}},
			formOpen: true, editing: "NTC-1", title: "维护通知", body: "今晚 23:00 维护", pinned: true,
		}
		tt2 := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1200).Children(func() {
				(&App{}).cosNoticesContent(c, panel, themeLightForTest())
			})
		}, 1120, 1220)
		tt2.Frame()
		texts2 := strings.Join(tt2.Texts(), "\n")
		cosBatch2Want(t, "notice form", texts2, []string{"编辑通知 NTC-1", "置顶：是", "保存"})
		cosBatch2NoLeak(t, "notice form", texts2, []string{"置顶=true", "置顶=false", "config.notices"})
	})
}

func TestCosBatch2B1FilesNoLegacyConsole(t *testing.T) {
	for _, fn := range []string{
		"cos_sources.go", "cos_sources_config.go", "cos_sources_write.go", "cos_sources_wl.go",
		"cos_connectors.go", "cos_capabilities.go", "cos_plugin_tools.go", "cos_apps.go",
		"cos_config_center.go", "cos_automations.go", "cos_notices.go", "cos_settings.go",
	} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"OpenCosConsole", "控制台管理", "去控制台"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s contains legacy console copy %q", fn, bad)
			}
		}
	}
}

func TestCosWebOpenQueryPlatformAdminSection(t *testing.T) {
	oldMode, oldHook := cosWebModeOverride, cosWebQueryHook
	t.Cleanup(func() { cosWebModeOverride, cosWebQueryHook = oldMode, oldHook })
	cosWebModeOverride = true
	cosWebQueryHook = func(name string) string {
		if name == "open" {
			return "platform-admin"
		}
		return ""
	}
	a := &App{}
	plat := &cosPanel{client: &cosClient{role: "owner", platform: true}}
	a.cosApplyLoginOpenSection(plat)
	if plat.section != cosSecPlatformAdmin {
		t.Fatalf("platform admin open=platform-admin section = %q, want %q", plat.section, cosSecPlatformAdmin)
	}
	non := &cosPanel{client: &cosClient{role: "owner"}}
	a.cosApplyLoginOpenSection(non)
	if non.section != "" {
		t.Fatalf("non-platform section must stay empty, got %q", non.section)
	}
	cosWebQueryHook = func(name string) string {
		if name == "open" {
			return "orders"
		}
		return ""
	}
	p2 := &cosPanel{client: &cosClient{role: "owner", platform: true}}
	a.cosApplyLoginOpenSection(p2)
	if p2.section != "" {
		t.Fatalf("other open value must be ignored, got %q", p2.section)
	}
	cosWebModeOverride = false
	cosWebQueryHook = func(name string) string {
		if name == "open" {
			return "platform-admin"
		}
		return ""
	}
	p3 := &cosPanel{client: &cosClient{role: "owner", platform: true}}
	a.cosApplyLoginOpenSection(p3)
	if p3.section != "" {
		t.Fatalf("non-web build must ignore open query, got %q", p3.section)
	}
}

func TestCosSidebarNavNoDuplicateXiaoNuoBack(t *testing.T) {
	oldMain := cosMainSt
	oldOpen := cosNavGroupOpen
	oldCollapsed := cosNavGroupCollapsed
	t.Cleanup(func() {
		cosMainSt, cosNavGroupOpen, cosNavGroupCollapsed = oldMain, oldOpen, oldCollapsed
	})
	cosNavGroupOpen = map[string]bool{}
	cosNavGroupCollapsed = map[string]bool{}
	cosMainSt = &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}, prefix: "cosm-", section: cosSecWorkbench}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(300).Height(900).Children(func() {
			(&App{}).cosSidebarNav(c, themeLightForTest())
		})
	}, 320, 920)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "分区导航") {
		t.Fatalf("sidebar nav missing 分区导航 title: %s", texts)
	}
	if strings.Contains(texts, "小诺对话") {
		t.Fatalf("sidebar nav must not show duplicate 小诺对话 button: %s", texts)
	}
	b, err := os.ReadFile("cos_sections.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	start := strings.Index(src, "func (a *App) cosSidebarNav(")
	if start < 0 {
		t.Fatal("cosSidebarNav not found")
	}
	body := src[start:]
	if next := strings.Index(body[len("func (a *App) cosSidebarNav("):], "\nfunc "); next >= 0 {
		body = body[:len("func (a *App) cosSidebarNav(")+next]
	}
	for _, bad := range []string{"cos-sb-back", "小诺对话", `a.navigate("")`} {
		if strings.Contains(body, bad) {
			t.Errorf("cosSidebarNav still contains duplicate back entry %q", bad)
		}
	}
	palette, err := os.ReadFile("cos_palette.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(palette), "返回小诺对话") {
		t.Error("command palette must keep 返回小诺对话")
	}
}

func TestCosTopbarTenantMenuPlatformAdminEntry(t *testing.T) {
	oldMode, oldNav, oldSt := cosWebModeOverride, cosWebNavigateHook, cosPlatformAdminSt
	oldCookieW, oldCookieR := cosWebWriteCookieHook, cosWebReadCookieHook
	t.Cleanup(func() {
		cosWebModeOverride, cosWebNavigateHook, cosPlatformAdminSt = oldMode, oldNav, oldSt
		cosWebWriteCookieHook, cosWebReadCookieHook = oldCookieW, oldCookieR
	})
	cosWebModeOverride = true
	var navPath string
	cosWebNavigateHook = func(p string) { navPath = p }
	// 已有租户 cookie：验证菜单项会先清掉它再回 /（创始人 2026-12-29 口径）。
	cookieStore := map[string]string{cosAlmaTenantCookie: "T1"}
	cosWebWriteCookieHook = func(name, value string, maxAge int) {
		if maxAge <= 0 {
			delete(cookieStore, name)
			return
		}
		cookieStore[name] = value
	}
	cosWebReadCookieHook = func(name string) string { return cookieStore[name] }
	cosPlatformAdminSt = &cosPlatformAdminState{loaded: true, tab: "governance"}
	a := &App{}
	plat := &cosPanel{
		client:  &cosClient{role: "owner", platform: true, tenant: "T1"},
		tenants: []cosTenant{{ID: "T1", Name: "盛包"}, {ID: "T2", Name: "无人车"}},
		prefix:  "cosm-",
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(500).Height(800).Children(func() { a.cosTopbarTenantMenu(c, plat) })
	}, 520, 820)
	tt.Frame()
	if err := tt.Click("换租户"); err != nil {
		t.Fatalf("open tenant menu: %v", err)
	}
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "系统管理 · 租户管理") {
		t.Fatalf("platform tenant menu missing 系统管理 · 租户管理: %s", joined)
	}
	if !strings.Contains(joined, "全部租户…") {
		t.Fatalf("web platform tenant menu missing 全部租户…: %s", joined)
	}
	idxAdmin := strings.Index(joined, "系统管理 · 租户管理")
	idxAll := strings.Index(joined, "全部租户…")
	if idxAdmin < 0 || idxAll < 0 || idxAdmin > idxAll {
		t.Fatalf("系统管理 · 租户管理 must come before 全部租户…: %s", joined)
	}
	if err := tt.Click("系统管理 · 租户管理"); err != nil {
		t.Fatalf("choose tenant manage: %v", err)
	}
	tt.Frame()
	// 新口径（创始人 2026-12-29）：Web 下点「系统管理」= 清 cos_alma_tenant cookie 后整页回 /，
	// 由网关把平台管理员引到全局控制台；不再页内切 tab。
	if navPath != "/" {
		t.Fatalf("navigate = %q, want /", navPath)
	}
	if v := cookieStore[cosAlmaTenantCookie]; v != "" {
		t.Fatalf("tenant cookie must be cleared, still = %q", v)
	}
	if plat.section == cosSecPlatformAdmin {
		t.Fatal("web path must navigate, not switch section in-page")
	}

	// 非平台管理员（含 owner / 租户岗位）：换租户整体不渲染（ProfileCanSwitchTenant 只放行平台管理员）。
	cosPlatformAdminSt = &cosPlatformAdminState{loaded: true}
	non := &cosPanel{
		client:  &cosClient{role: "owner", tenant: "T1"},
		tenants: []cosTenant{{ID: "T1", Name: "盛包"}, {ID: "T2", Name: "无人车"}},
		prefix:  "cosm-",
	}
	tt2 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(500).Height(800).Children(func() { a.cosTopbarTenantMenu(c, non) })
	}, 520, 820)
	tt2.Frame()
	joined2 := strings.Join(tt2.Texts(), "\n")
	if strings.Contains(joined2, "换租户") || strings.Contains(joined2, "盛包") || strings.Contains(joined2, "无人车") {
		t.Fatalf("non-platform must not render tenant switch menu: %s", joined2)
	}

	// 非 Web（桌面端）：无 cookie/网关语义，菜单项仍页内切到租户管理 tab（旧行为保留）。
	cosWebModeOverride = false
	cosPlatformAdminSt = &cosPlatformAdminState{loaded: true, tab: "governance"}
	plat2 := &cosPanel{
		client:  &cosClient{role: "owner", platform: true, tenant: "T1"},
		tenants: []cosTenant{{ID: "T1", Name: "盛包"}, {ID: "T2", Name: "无人车"}},
		prefix:  "cosm-",
	}
	tt3 := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(500).Height(800).Children(func() { a.cosTopbarTenantMenu(c, plat2) })
	}, 520, 820)
	tt3.Frame()
	if err := tt3.Click("换租户"); err != nil {
		t.Fatalf("open native tenant menu: %v", err)
	}
	tt3.Frame()
	if err := tt3.Click("系统管理 · 租户管理"); err != nil {
		t.Fatalf("choose native tenant manage: %v", err)
	}
	tt3.Frame()
	if plat2.section != cosSecPlatformAdmin {
		t.Fatalf("native section = %q, want %q", plat2.section, cosSecPlatformAdmin)
	}
	if cosPlatformAdminSt == nil || cosPlatformAdminSt.tab != "tenants" {
		t.Fatalf("native platform tab = %+v, want tenants", cosPlatformAdminSt)
	}
}

func TestCosMainEnsureOpenPlatformAdminFlow(t *testing.T) {
	oldMain, oldPoll := cosMainSt, cosPollStarted
	oldMode, oldHook := cosWebModeOverride, cosWebQueryHook
	oldCookie := cosWebReadCookieHook
	t.Cleanup(func() {
		cosMainSt, cosPollStarted = oldMain, oldPoll
		cosWebModeOverride, cosWebQueryHook = oldMode, oldHook
		cosWebReadCookieHook = oldCookie
	})
	cosMainSt = nil
	cosPollStarted = true // 阻止测试启动 30s/60s 轮询 goroutine
	cosWebModeOverride = true
	cosWebReadCookieHook = nil
	cosWebQueryHook = func(name string) string {
		if name == "open" {
			return "platform-admin"
		}
		return ""
	}
	var lastMe string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/me":
			fmt.Fprint(w, lastMe)
		case "/v1/tenants", "/v1/tenants/":
			fmt.Fprint(w, `[{"id":"TEN-B1-OPEN","name":"盛包"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("COS_BASE_URL", srv.URL)
	home := t.TempDir()
	t.Setenv("HOME", home)
	sess := filepath.Join(home, ".alma-cos-session.json")
	if err := os.WriteFile(sess, []byte(`{"cookie":"cos_session=x","email":"admin@cos.local","tenant":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	platformMe := `{"authenticated":true,"user":{"id":"ADMIN","tenant_id":"","email":"admin@cos.local","display_name":"张雷","role":"owner","role_label":"所有者"}}`
	lastMe = platformMe
	a := &App{}
	s := a.cosMainEnsure()
	cosWaitFor(t, "platform admin main panel authed", func() bool { return s.authed && s.section == cosSecPlatformAdmin })

	// 普通租户账号：即使带 open=platform-admin 也不生效。
	cosMainSt = nil
	if err := os.WriteFile(sess, []byte(`{"cookie":"cos_session=x","email":"owner@x.com","tenant":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lastMe = `{"authenticated":true,"user":{"id":"U1","tenant_id":"TEN-B1-OPEN","email":"owner@x.com","display_name":"老板","role":"owner","role_label":"所有者"}}`
	s2 := a.cosMainEnsure()
	cosWaitFor(t, "tenant main panel authed", func() bool { return s2.authed })
	// 非平台账号忽略 open=platform-admin，登录后按 ProfileHome 落默认分区（owner = 工作台分区）。
	cosWaitFor(t, "tenant landing = ProfileHome(owner)", func() bool { return s2.section == cosSecWorkbench })
	if s2.section != ProfileHome(cosRoleProfileOf(s2)) {
		t.Fatalf("non-platform login must land on ProfileHome, section = %q", s2.section)
	}
}
