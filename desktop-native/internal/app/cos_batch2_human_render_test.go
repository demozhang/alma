package app

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func cosBatch2NoLeak(t *testing.T, label, texts string, bad []string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(texts, b) {
			t.Errorf("%s leaked %q\n--- texts ---\n%s", label, b, texts)
		}
	}
}

func cosBatch2Want(t *testing.T, label, texts string, want []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(texts, w) {
			t.Errorf("%s missing %q\n--- texts ---\n%s", label, w, texts)
		}
	}
}

// cosBatch2OpenTechFoldUntil 点击「查看技术详情」直到目标原文展开（多个折叠并存时逐一点开）。
func cosBatch2OpenTechFoldUntil(t *testing.T, tt *ui.Tester, want string) string {
	t.Helper()
	for i := 0; i < 16; i++ {
		joined := strings.Join(tt.Texts(), "\n")
		if strings.Contains(joined, want) {
			return joined
		}
		if err := tt.Click("查看技术详情"); err != nil {
			break
		}
		tt.Frame()
	}
	return strings.Join(tt.Texts(), "\n")
}

func TestCosWorkLedgerBatch2LegacyHumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	friendly := cosHumanDateTime("2026-12-27T07:29:05.413308+00:00")
	contract := map[string]any{
		"c01_expected_artifacts": []any{map[string]any{
			"key": "sign_readback", "label": "签收回读", "kind": "source_readback", "required": true,
			"note_kind": "workbench_todo",
		}},
		"c02_acceptance_criteria": []any{map[string]any{
			"key": "order_signed", "label": "订单 SIGNED 回读",
			"channel_kind": "orders_channel",
		}},
		"created_at": "2026-12-27T07:29:05.413308+00:00",
		"source":     "system:work-ledger-backfill",
		"id":         "WCON-877669CBADE54305: 1",
	}
	d := cosWLDetail{
		cosWLItem: cosWLItem{
			ID: "WI-LEGACY-1", Title: "订单 3602", Status: "active",
			ObjectType: "order", ObjectID: "3602", WorkflowID: "r4_sign_chase",
			NextStageName: "已关单（订单 SIGNED 回读）", BlockerCode: "result_missing", BlockerReason: "没有已提交的 Result",
		},
		Contract: contract,
	}
	st := &cosWLState{tenant: "TEN-X", detailID: d.ID, detail: &d, view: "all", status: "active"}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1100).Height(1800).Children(func() {
			(&App{}).cosWLDetailView(c, panel, themeLightForTest(), st, false, false)
		})
	}, 1120, 1820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "wl legacy", texts, []string{
		"其他说明：工作台待办", "其他说明：订单履约渠道", "订单已签收",
		"下一环节 已结束（订单已签收）", "创建时间：" + friendly, "来源：工作账本补录", "编号：详见技术详情",
		"查看技术详情",
	})
	cosBatch2NoLeak(t, "wl legacy", texts, []string{
		"workbench_todo", "orders_channel", "SIGNED", "2026-12-27T07:29:05",
		"system:work-ledger-backfill", "WCON-877669CBADE54305", "其他条款：—", "回读", "关单",
	})
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click tech fold: %v", err)
	}
	tt.Frame()
	opened := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "wl legacy tech", opened, []string{
		"workbench_todo", "orders_channel", "SIGNED", "WCON-877669CBADE54305",
		"system:work-ledger-backfill", "2026-12-27T07:29:05.413308+00:00",
	})
}

func TestCosReconcileOpsBatch2HumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	a := &App{}
	friendly := cosHumanDateTime("2026-12-29T01:00:00Z")

	t.Run("disposition", func(t *testing.T) {
		st := &cosReconOpsState{
			tab: "disposition", dDay: "2026-12-29", dOrder: "", dKind: "unmanned_missing_in_os",
			dDisp: "supplement", dReason: "", dNote: "", dReviewer: "控制台",
			dispLoaded: true, dispBusy: true, // 阻止渲染时触发网络拉取
			dispActErr: "处置失败：Get \"http://127.0.0.1:8011/reconcile\": context deadline exceeded",
			dispList: []cosReconDisposition{{
				Day: "2026-12-29", Kind: "unmanned_missing_in_os", OrderID: "O1",
				Disposition: "waive", DispositionLabel: "waive", Reviewer: "owner", Reason: "客户已结",
				At: "2026-12-29T01:00:00Z",
			}},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1200).Children(func() {
				a.cosReconOpsDispositionTab(c, panel, themeLightForTest(), st)
			})
		}, 1020, 1220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "reconcile disposition", texts, []string{
			"无人车系统账缺单", "认可补单（待补录）", "放弃（无需补录）", "审核人 所有者",
			"加载超时，请稍后重试", friendly,
		})
		cosBatch2NoLeak(t, "reconcile disposition", texts, []string{
			"unmanned_missing_in_os", "supplement", "waive", "owner", "console", "by ",
			"append-only", "context deadline", "http://", "{", "}", "2026-12-29T01:00:00Z",
		})
	})

	t.Run("claims", func(t *testing.T) {
		km := 12.5
		est := 1234
		st := &cosReconOpsState{
			tab: "claims", claimReceiptOperator: "控制台", claimsLoaded: true,
			claims: &cosFareClaimsResp{Items: []cosFareClaim{{
				ID: "FC-1", TaskNo: "T1", Duty: "carrier_unmetered", OwnerSide: "carrier", AgingBucket: "recent",
				TaskDate: "2026-12-29", Km: &km, EstimatedCents: &est, Status: "open",
				ReceiptResult: "rebilled", ReceiptBy: "console", ReceiptAt: "2026-12-29T02:00:00Z", ReceiptNote: "已补",
			}}},
		}
		st.claims.Summary.OpenTotal, st.claims.Summary.OpenStaleCount = 1, 0
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1200).Children(func() {
				a.cosReconOpsClaimsTab(c, panel, themeLightForTest(), st)
			})
		}, 1020, 1220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "reconcile claims", texts, []string{
			"追价催办 · 待催办 1 单 · 超期未回执 0 单 · 列表 1 条", "待催办",
			"责任类型：承运方未计费", "归属方：承运方", "账龄：近期", "任务日期：2026-12-29",
			"里程：12.5 公里", "预估：¥12.34", "回执：已补价", "操作人 控制台",
		})
		cosBatch2NoLeak(t, "reconcile claims", texts, []string{
			"fare-claims", "open→closed", "rebilled", "manual_priced", "written_no_charge",
			"carrier_unmetered", "duty=", "owner=", "aging=", "km=", "task_date=", "operator（", "{", "}",
		})
	})

	t.Run("appeals and tech fold", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosReconOpsState{
			tab: "appeals", appealsLoaded: true,
			appeals: &cosAppealsResp{
				Summary: map[string]any{"count": float64(1), "total_delta_cents": float64(1234)},
				Rows:    []map[string]any{{"order_id": "O1", "delta_cents": float64(1234), "reason": "价差"}},
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(900).Children(func() {
				a.cosReconOpsAppealsTab(c, panel, themeLightForTest(), st)
			})
		}, 1020, 920)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "reconcile appeals", texts, []string{
			"摘要：数量：1 · 差额合计：¥12.34", "订单编号：O1", "差额：¥12.34", "原因：价差", "查看技术详情",
		})
		cosBatch2NoLeak(t, "reconcile appeals", texts, []string{
			"total_delta_cents", "order_id", "delta_cents", "\"count\"", "{", "}",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click appeals tech fold: %v", err)
		}
		tt.Frame()
		opened := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "reconcile appeals tech", opened, []string{"total_delta_cents", "order_id", "收起技术详情"})
	})

	t.Run("monthly", func(t *testing.T) {
		st := &cosReconOpsState{
			tab: "monthly", month: "2026-12", monthlyLoaded: true,
			monthly: &cosMonthlyStatement{
				Month: "2026-12", TotalCount: 1, Page: 1, PageSize: 50, TotalCents: 10000,
				Customers: []cosMonthlyCustomer{{
					CustomerID: "C1", Count: 1, AmountCents: 10000,
					Rows: []cosMonthlyCustomerRow{{ID: "CMT-1", OrderID: "O1", ExternalTaskNo: "T1", AmountCents: 10000, Status: "fulfilled"}},
				}},
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(900).Children(func() {
				a.cosReconOpsMonthlyTab(c, panel, themeLightForTest(), st)
			})
		}, 1020, 920)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "reconcile monthly", texts, []string{"月份 2026-12", "客户 1 个", "合计 ¥100.00", "已履约"})
		cosBatch2NoLeak(t, "reconcile monthly", texts, []string{"fulfilled", "include_test", "{", "}"})
	})

	t.Run("fix submit", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosreconcileState{
			fixDay: "2026-12-28", fixErr: "提交补漏审批失败：HTTP 502：bad gateway",
			fixResult: &cosReconcileFixSubmitResp{
				Status: "pending", Day: "2026-12-28", IdempotentReplay: true,
				Summary: map[string]any{"eligible_count": float64(1), "total_cents": float64(10000)},
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1200).Children(func() {
				a.cosReconcileFixSection(c, panel, themeLightForTest(), st)
			})
		}, 1020, 1220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "reconcile fix", texts, []string{
			"提交补漏审批失败：服务暂时不可用，请稍后重试", "摘要：符合条数：1 · 总金额：¥100.00",
			"幂等重放", "只读预览：已完成、已计费且有运价", "查看技术详情",
		})
		cosBatch2NoLeak(t, "reconcile fix", texts, []string{
			"HTTP 502", "eligible_count", "total_cents", "read_only=", "eligible", "{", "}",
		})
		opened := cosBatch2OpenTechFoldUntil(t, tt, "eligible_count")
		if !strings.Contains(opened, "eligible_count") || !strings.Contains(opened, "idempotent_replay") {
			t.Errorf("fix tech fold missing raw JSON:\n%s", opened)
		}
	})
}

func TestCosSystemSecurityBatch2HumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	a := &App{}

	t.Run("security audit", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosSystemState{
			tab: "security", secLoaded: true, ttl: "720", methods: "密码登录, 单点登录", twoFA: true, ssoReq: false,
			secPolicy: map[string]any{"session_ttl_minutes": float64(720), "two_factor_required": true, "sso_required": false, "allowed_login_methods": []any{"password", "sso"}},
			secAudit: []cosSysAuditItem{{
				ID: "EV-1", CreatedAt: "2026-12-29T01:00:00Z", Actor: "owner", Source: "console",
				Entity: "app_plugin", EntityID: "p1", Op: "plugin.updated",
			}},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1200).Children(func() {
				a.cosSystemSecurityTab(c, panel, themeLightForTest(), st)
			})
		}, 1120, 1220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "security audit", texts, []string{
			"安全策略（保存后写入审计记录）", "双重认证强制：是", "单点登录强制：否",
			"插件更新", "操作人 所有者", "对象 应用插件", "编号 p1", "来源 控制台", "查看技术详情",
		})
		cosBatch2NoLeak(t, "security audit", texts, []string{
			"plugin.updated", "app_plugin", "console", "owner", "enabled=", "PATCH /", "GET /", "{", "}",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click security tech fold: %v", err)
		}
		tt.Frame()
		opened := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "security audit tech", opened, []string{"plugin.updated", "app_plugin", "policy", "收起技术详情"})
	})

	t.Run("devices", func(t *testing.T) {
		st := &cosSystemState{
			tab: "devices", devLoaded: true,
			devices: []cosSysDevice{{
				ID: "SESS-1", Email: "owner@x.com", Role: "owner", Status: "active",
				IP: "1.2.3.4", Method: "password", UserAgent: "Mozilla/5.0",
			}},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(800).Children(func() {
				a.cosSystemDevicesTab(c, panel, themeLightForTest(), st)
			})
		}, 1020, 820)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "security devices", texts, []string{
			"会话 SESS-1 · 登录方式 密码登录 · IP 1.2.3.4", "owner@x.com · 所有者", "有效", "查看技术详情",
		})
		cosBatch2NoLeak(t, "security devices", texts, []string{"session=", "method=", "ip=", "active", "password", "\"role\"", "Mozilla"})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click devices tech fold: %v", err)
		}
		tt.Frame()
		if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "user_agent") || !strings.Contains(opened, "Mozilla") {
			t.Errorf("devices tech fold missing raw device info:\n%s", opened)
		}
	})

	t.Run("retention preview and exports", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosSystemState{
			tab: "retention", retLoaded: true, retMode: "90d", retDays: "90", retOverrides: "企业微信=10",
			retPolicy: map[string]any{"mode": "90d"},
			retPreview: map[string]any{
				"eligible_count": float64(3), "eligible_files": float64(1),
				"by_channel": map[string]any{"wecom": float64(2), "wechat": float64(1)},
			},
			retExports: []cosSysExportJob{{
				ID: "EXP-1", Status: "done", FromDate: "2026-12-01", ToDate: "2026-12-29", Format: "zip",
				Summary: map[string]any{"messages": float64(5)},
			}},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1400).Children(func() {
				a.cosSystemRetentionTab(c, panel, themeLightForTest(), st)
			})
		}, 1120, 1420)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "security retention", texts, []string{
			"留存方式：保留 90 天", "到期预览：消息 3 条 · 文件 1 个 · 按渠道：微信 1、企业微信 2",
			"格式 压缩包（ZIP）", "状态 已完成", "摘要：消息数：5", "下载压缩包", "查看技术详情",
		})
		cosBatch2NoLeak(t, "security retention", texts, []string{
			"eligible=", "files=", "by_channel=", "eligible_count", "by_channel", "\"done\"", "zip", "messages", "EventLog", "{", "}",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click retention tech fold: %v", err)
		}
		tt.Frame()
		if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "by_channel") || !strings.Contains(opened, "eligible_count") {
			t.Errorf("retention tech fold missing raw JSON:\n%s", opened)
		}
	})

	t.Run("dlp", func(t *testing.T) {
		st := &cosSystemState{
			tab: "dlp", dlpLoaded: true, dlpEnabled: true, dlpPatterns: "身份证号, 手机号", dlpKeywords: "机密",
			dlpEvents: []cosSysDlpEvent{{Channel: "wecom", Labels: []string{"cn_id"}, Sender: "u1", CreatedAt: "2026-12-29T01:00:00Z"}},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(900).Children(func() {
				a.cosSystemDlpTab(c, panel, themeLightForTest(), st)
			})
		}, 1020, 920)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "security dlp", texts, []string{"已启用：是", "命中：身份证号", "企业微信", "发送人 u1"})
		cosBatch2NoLeak(t, "security dlp", texts, []string{"enabled=", "cn_id", "wecom", "patterns（", "keywords（", "{", "}"})
	})
}

func TestCosSystemExtraBatch2HumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	a := &App{}

	t.Run("digest", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosSysExtraState{
			tab: "digest", dgLoaded: true, dgEnabled: true, dgTime: "09:00",
			dgView: map[string]any{
				"enabled": true, "time": "09:00", "timezone": "Asia/Shanghai", "channel": "wecom",
				"next_run_text": "2026-12-30 09:00", "last_run_status": "ok", "is_default": true,
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(900).Children(func() {
				a.cosSysExtraDigestTab(c, panel, themeLightForTest(), st, true)
			})
		}, 1020, 920)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "extra digest", texts, []string{
			"启用：是", "执行时间：09:00", "时区：北京时间", "渠道：企业微信", "上次状态：正常", "查看技术详情",
		})
		cosBatch2NoLeak(t, "extra digest", texts, []string{
			"enabled=", "time=", "timezone=", "last_status=", "wecom", "ok", "{", "}",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click digest tech fold: %v", err)
		}
		tt.Frame()
		if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "last_run_status") || !strings.Contains(opened, "timezone") {
			t.Errorf("digest tech fold missing raw JSON:\n%s", opened)
		}
	})

	t.Run("models", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosSysExtraState{tab: "models", mdLoaded: true}
		st.models = append(st.models, struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Provider  string `json:"provider"`
			MaxTokens int    `json:"max_tokens"`
		}{ID: "gpt-4", Name: "GPT-4", Provider: "openai", MaxTokens: 8192})
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(600).Children(func() {
				a.cosSysExtraModelsTab(c, themeLightForTest(), st)
			})
		}, 1020, 620)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "extra models", texts, []string{"提供方：OpenAI", "最大输出：8192", "查看技术详情"})
		cosBatch2NoLeak(t, "extra models", texts, []string{"provider=", "max_tokens=", "openai", "{", "}"})
	})

	t.Run("residency", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosSysExtraState{
			tab: "residency", rsLoaded: true,
			rsPolicy:  map[string]any{"region": "cn-north", "storage_declaration": "本地", "updated_at": "2026-12-29T01:00:00Z", "updated_by": "owner"},
			rsRegions: []any{"cn-north", "cn-east"},
			rsCaps:    map[string]any{"login_flow": true},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1000).Children(func() {
				a.cosSysExtraResidencyTab(c, panel, themeLightForTest(), st, true)
			})
		}, 1020, 1020)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "extra residency", texts, []string{
			"当前区域：华北节点", "存储声明：本地", "更新人：所有者",
			"可选区域：华北节点、华东节点", "支持能力：登录流程：是", "查看技术详情",
		})
		cosBatch2NoLeak(t, "extra residency", texts, []string{
			"region=", "storage_declaration=", "capabilities", "cn-north", "login_flow", "{", "}",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click residency tech fold: %v", err)
		}
		tt.Frame()
		if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "cn-north") || !strings.Contains(opened, "capabilities") {
			t.Errorf("residency tech fold missing raw JSON:\n%s", opened)
		}
	})

	t.Run("scim", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosSysExtraState{
			tab: "scim", scLoaded: true,
			scTokens: []map[string]any{{"id": "SCIMT-1", "name": "okta", "prefix": "scim_abc", "created_at": "2026-12-29T01:00:00Z"}},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(800).Children(func() {
				a.cosSysExtraScimTab(c, panel, themeLightForTest(), st, true)
			})
		}, 1020, 820)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "extra scim", texts, []string{"编号 SCIMT-1", "名称 okta", "前缀 scim_abc", "创建时间 "})
		cosBatch2NoLeak(t, "extra scim", texts, []string{"prefix=", "created=", "{", "}"})
	})
}

func TestCosSsoGroupsBatch2HumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	a := &App{}

	t.Run("oidc", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosSsoGroupsState{
			tab: "oidc", oLoaded: true, oEnabled: false, oSecretConfigured: false,
			oFields: map[string]string{},
			oTest: map[string]any{
				"ok": true, "jwks_keys": float64(2), "latency_ms": float64(10),
				"secret_configured": false, "note": "ok",
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1200).Children(func() {
				a.cosSsoOidcTab(c, panel, themeLightForTest(), st, true)
			})
		}, 1020, 1220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "sso oidc", texts, []string{
			"已启用：否", "客户端密钥：未配置", "测试结果：", "JWKS 密钥数：2", "延迟（毫秒）：10",
			"密钥已配置：否", "是否通过：是", "备注：正常", "查看技术详情",
		})
		cosBatch2NoLeak(t, "sso oidc", texts, []string{
			"enabled=", "secret_configured=", "jwks_keys", "latency_ms", "\"ok\"", "{", "}", "display_name\"",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click oidc test fold: %v", err)
		}
		tt.Frame()
		if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "jwks_keys") || !strings.Contains(opened, "secret_configured") {
			t.Errorf("oidc test tech fold missing raw JSON:\n%s", opened)
		}
	})

	t.Run("saml caps", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosSsoGroupsState{
			tab: "saml", sLoaded: true, sEnabled: true,
			sFields: map[string]string{},
			sCaps:   map[string]any{"login_flow": true},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1100).Children(func() {
				a.cosSsoSamlTab(c, panel, themeLightForTest(), st, true)
			})
		}, 1020, 1120)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "sso saml", texts, []string{"已启用：是", "支持能力：登录流程：是", "查看技术详情"})
		cosBatch2NoLeak(t, "sso saml", texts, []string{"enabled=", "capabilities", "login_flow", "{", "}"})
	})
}

func TestCosOpsIntelBatch2HumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	a := &App{}

	t.Run("observability", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosOpsIntelState{
			tab: "observability", obsLoaded: true,
			obsOverview: map[string]any{"open_cases": float64(2), "by_status": map[string]any{"triaged": float64(1)}},
			obsQueue: []map[string]any{{
				"case": map[string]any{
					"case_id": "OBS-1", "title": "字段值错误", "status": "new", "severity": "high",
					"category": "auto", "error_kind": "timeout", "source": "manual", "symptom": "金额不对",
				},
				"materials": []any{map[string]any{"id": "M1"}, map[string]any{"id": "M2"}},
			}},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1200).Children(func() {
				a.cosOpsIntelObsTab(c, panel, themeLightForTest(), st, true)
			})
		}, 1020, 1220)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "ops observability", texts, []string{
			"未结错例：2", "按状态：已判别 1", "OBS-1", "状态：待处理", "严重程度：高",
			"分类：自动判断", "错误类型：超时", "来源：人工记录", "症状：金额不对", "证据材料 2 项",
			"查看技术详情",
		})
		cosBatch2NoLeak(t, "ops observability", texts, []string{
			"open_cases", "by_status", "triaged", "status=", "severity=", "category=", "error_kind=",
			"source=", "new", "high", "timeout", "manual", "{", "}",
		})
		if err := tt.Click("查看技术详情"); err != nil {
			t.Fatalf("click obs tech fold: %v", err)
		}
		tt.Frame()
		if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "open_cases") || !strings.Contains(opened, "by_status") {
			t.Errorf("obs tech fold missing raw JSON:\n%s", opened)
		}
	})

	t.Run("health and usage", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		st := &cosOpsIntelState{
			tab: "health", hLoaded: true,
			health: &cosOpsHealthResp{
				WindowHours: 24, GeneratedAt: "2026-12-29T03:00:00Z",
				Jobs:  []cosOpsHealthJob{{Job: "sync", Label: "同步", LastStatus: "ok", Runs24h: 3, OK24h: 3, Failed24h: 0}},
				Notes: []string{"只读"},
			},
			usage: map[string]any{
				"days": float64(7), "today": map[string]any{"cost_cents": float64(10)}, "total_tokens": float64(100),
			},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1000).Children(func() {
				a.cosOpsIntelHealthTab(c, panel, themeLightForTest(), st)
			})
		}, 1020, 1020)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "ops health", texts, []string{
			"调度健康", "窗口 24 小时", "任务 1 个", "正常 1 / 失败 0",
			"同步", "正常", "上次运行：—", "运行 3 次", "成功 3", "失败 0",
			"说明：只读", "统计天数：7", "今日：费用 ¥0.10", "总 Token 数：100", "查看技术详情",
		})
		cosBatch2NoLeak(t, "ops health", texts, []string{
			"status=", "runs=", "ok=", "failed=", "last=", "jobs", "cost_cents", "total_tokens", "{", "}",
		})
	})
}

func TestCosMy2FABatch2HumanizedRender(t *testing.T) {
	cosTechOpenSt = map[string]bool{}
	old := cosMy2FASt
	cosMy2FASt = &cosMy2FAState{
		loaded: true, loading: false,
		status: cosMy2FAStatus{Enabled: true, SetupPending: false, RecoveryCodesRemaining: 3},
		actErr: "启用 2FA 失败：HTTP 403 TENANT_ADMIN_ONLY：需要租户管理员",
	}
	t.Cleanup(func() { cosMy2FASt = old })
	panel := &cosPanel{client: &cosClient{role: "owner", tenant: "TEN-X"}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(1000).Height(1000).Children(func() {
			(&App{}).cosMy2FAContent(c, panel, themeLightForTest())
		})
	}, 1020, 1020)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	cosBatch2Want(t, "my 2fa", texts, []string{
		"状态：已启用 · 设置：已完成 · 恢复码剩余 3 个", "仅租户管理员可操作", "查看技术详情",
	})
	cosBatch2NoLeak(t, "my 2fa", texts, []string{
		"enabled=", "setup_pending=", "HTTP 403", "TENANT_ADMIN_ONLY", "{", "}",
	})
	if err := tt.Click("查看技术详情"); err != nil {
		t.Fatalf("click 2fa tech fold: %v", err)
	}
	tt.Frame()
	if opened := strings.Join(tt.Texts(), "\n"); !strings.Contains(opened, "setup_pending") || !strings.Contains(opened, "recovery_codes_remaining") {
		t.Errorf("2fa tech fold missing raw JSON:\n%s", opened)
	}
}

func TestCosPlatformAdminBatch2HumanizedRender(t *testing.T) {
	cosResetPlatformAdminState(t)
	cosTechOpenSt = map[string]bool{}
	panel := &cosPanel{client: &cosClient{role: "owner", platform: true, tenant: "TEN-X"}, prefix: "cosm-"}
	a := &App{}

	t.Run("tenants and errors", func(t *testing.T) {
		cosPlatformAdminSt = &cosPlatformAdminState{
			tab: "tenants", loaded: true,
			tenants: []cosPlatformTenant{
				{ID: "TEN-1", Name: "盛包", Status: "active", CreatedAt: "2026-12-29T01:00:00Z"},
				{ID: "TEN-2", Name: "无人车", Status: "archived", CreatedAt: "2026-12-28T01:00:00Z"},
			},
			err:    "租户列表拉取失败：HTTP 403 TENANT_ADMIN_ONLY：这个账号绑着某个台账，开新台账要平台管理员来做。",
			actErr: "创建租户失败：HTTP 403 TENANT_ADMIN_ONLY：这个账号绑着某个台账，开新台账要平台管理员来做。",
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1000).Height(1400).Children(func() {
				a.cosPlatformAdminContent(c, panel, themeLightForTest())
			})
		}, 1020, 1420)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "platform tenants", texts, []string{
			"租户管理 · 共 2 个", "后端暂未提供改名/归档接口", "启用", "已归档",
			"租户 ID", "创建时间", "TEN-1",
			"租户列表拉取失败：仅租户管理员可操作", "创建租户失败：仅租户管理员可操作",
			"当前仅支持查看列表与新建租户",
		})
		cosBatch2NoLeak(t, "platform tenants", texts, []string{
			"active", "archived", "HTTP 403", "TENANT_ADMIN_ONLY", "GET/POST", "{", "}",
		})
	})

	t.Run("governance enums and scopes", func(t *testing.T) {
		cosTechOpenSt = map[string]bool{}
		cosPlatformAdminSt = &cosPlatformAdminState{
			tab: "governance", loaded: true,
			tenants:   []cosPlatformTenant{{ID: "TEN-X", Name: "盛包", Status: "active"}},
			govTenant: "TEN-X", govLoaded: true,
			policy:      &cosAppPolicy{InstallApprovalRequired: true, RequireReason: false},
			polApproval: true, polReason: false,
			apps: []cosAppItem{{
				AppID: "ai", Name: "主 Agent", Icon: "✦", Kind: "internal", Description: "对话",
				AvailableScopes: []string{"workspace:read", "chat:write"}, Installed: false,
			}},
			requests: []cosAppRequest{{
				ID: "APRQ-1", AppID: "ai", Kind: "install", Scopes: []string{"workspace:read"},
				Reason: "需要", Status: "pending", CreatedBy: "老板", CreatedAt: "2026-12-29T01:00:00Z",
			}},
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(1100).Height(1800).Children(func() {
				a.cosPlatformAdminContent(c, panel, themeLightForTest())
			})
		}, 1120, 1820)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		cosBatch2Want(t, "platform governance", texts, []string{
			"内置", "安装需审批：是", "申请需原因：否", "可授权权限：读取工作区、发送消息",
			"APRQ-1 · AI 助手 · 安装申请", "授权范围：读取工作区", "申请人：老板", "查看技术详情",
		})
		cosBatch2NoLeak(t, "platform governance", texts, []string{
			"workspace:read", "chat:write", "install", "internal", "scopes：", "{", "}",
		})
	})
}

func TestCosBatch2FilesNoLegacyConsoleJump(t *testing.T) {
	for _, fn := range []string{
		"cos_reconcile.go", "cos_reconcile_ops.go", "cos_reconcile_fix.go",
		"cos_system_security.go", "cos_system_extra.go", "cos_sso_groups.go",
		"cos_ops_intel.go", "cos_my_2fa.go", "cos_platform_admin.go",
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
