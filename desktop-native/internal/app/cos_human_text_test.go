package app

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestCosHumanErrorBranches(t *testing.T) {
	timeoutMsg := "Get \"http://127.0.0.1:8011/v1/tenants/TEN-39A1D2B883C44122/app-plugins/shengbao-waylink/operations-brief\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"
	got := cosHumanError(errors.New(timeoutMsg))
	if got != "加载超时，请稍后重试" {
		t.Fatalf("timeout = %q", got)
	}
	for _, bad := range []string{"http://", "context deadline", "Client.Timeout", "127.0.0.1"} {
		if strings.Contains(got, bad) {
			t.Fatalf("timeout 文案不应含 %q: %q", bad, got)
		}
	}
	if got := cosHumanErrorText(timeoutMsg); got != "加载超时，请稍后重试" {
		t.Fatalf("timeout text = %q", got)
	}
	if got := cosHumanErrorText("工作账本读取失败：Get \"x\": context deadline exceeded"); !strings.Contains(got, "加载超时，请稍后重试") {
		t.Fatalf("prefixed timeout = %q", got)
	}

	if got := cosHumanError(errors.New("Get \"http://x\": dial tcp 127.0.0.1:8011: connect: connection refused")); got != "无法连接服务，请检查网络后重试" {
		t.Fatalf("refused = %q", got)
	}
	if got := cosHumanError(errors.New("lookup cos.local: no such host")); got != "无法连接服务，请检查网络后重试" {
		t.Fatalf("dns = %q", got)
	}

	cases := []struct {
		name string
		err  error
		want string
	}{
		{"401", cosErrf(401, "登录失败（HTTP 401）：unauthorized"), "登录已过期，请重新登录"},
		{"403 code", cosErrf(403, "拉取失败（HTTP 403）：{\"code\":\"TENANT_ADMIN_ONLY\",\"detail\":\"需要租户管理员\"}"), "仅租户管理员可操作"},
		{"403 unknown", cosErrf(403, "{\"code\":\"SOMETHING_NEW\",\"detail\":\"Forbidden\"}"), "没有权限执行此操作"},
		{"404", cosErrf(404, "今日运营拉取失败（HTTP 404）"), "未找到请求的内容"},
		{"500", cosErrf(500, "拉取失败（HTTP 500）：boom"), "服务暂时不可用，请稍后重试"},
		{"503", cosErrf(503, "Service Unavailable"), "服务暂时不可用，请稍后重试"},
		{"unknown", errors.New("boom"), "操作未完成，请稍后重试或联系管理员"},
		// 422 新增专箱：未知 code 也归到「提交内容不符合要求」（应用管理审核 2026-12-30）。
		{"unknown code in text", errors.New("失败（HTTP 422 UNKNOWN_CODE）：bad"), "提交内容不符合要求，请检查后重试"},
	}
	for _, tc := range cases {
		if got := cosHumanError(tc.err); got != tc.want {
			t.Errorf("%s: cosHumanError = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := cosHumanErrorText("当前租户没有「今日运营」数据源（盛包插件专属）"); got != "当前租户没有「今日运营」数据源（盛包插件专属）" {
		t.Fatalf("已有人话中文不应被吞：%q", got)
	}
	if got := cosHumanError(nil); got != "" {
		t.Fatalf("nil = %q", got)
	}
}

// TestCosHumanErrorTextBusyCancelRate 网关/单 worker 过载、连接半途断、主动取消、限流的
// Go 原始错误 → 中文人话（订单进度页 2026-12-29 真机：旧版这些原文全部落「操作未完成」兜底）。
func TestCosHumanErrorTextBusyCancelRate(t *testing.T) {
	cases := map[string]string{
		`Get "http://127.0.0.1:8010/v1/tenants/T/x": malformed HTTP response "\x00\x00"`: "服务暂时繁忙，请稍后重试",
		"net/http: HTTP/1.x transport connection broken: malformed HTTP response":        "服务暂时繁忙，请稍后重试",
		"http: server gave HTTP response to HTTPS client":                                "服务暂时繁忙，请稍后重试",
		"http2: server sent GOAWAY and closed the connection; LastStreamID=1999":         "服务暂时繁忙，请稍后重试",
		"http2: client connection lost":                                                  "服务暂时繁忙，请稍后重试",
		"context canceled":                                                               "请求已取消，请重试",
		"use of closed network connection":                                               "请求已取消，请重试",
		"too many requests":                                                              "请求太频繁，请稍后重试",
	}
	for in, want := range cases {
		if got := cosHumanErrorText(in); got != want {
			t.Errorf("cosHumanErrorText(%q) = %q, want %q", in, got, want)
		}
	}
	// HTTP 429 走状态映射；cosErrf 类型错误也同文案。
	if got := cosHumanErrorText("订单进度拉取失败（HTTP 429）"); got != "请求太频繁，请稍后重试" {
		t.Fatalf("HTTP 429 = %q", got)
	}
	if got := cosHumanError(cosErrf(429, "订单进度拉取失败（HTTP 429）")); got != "请求太频繁，请稍后重试" {
		t.Fatalf("cosErrf 429 = %q", got)
	}
	// 既有映射不受新桶影响：超时/断连/503 原样。
	if got := cosHumanErrorText("Get \"http://x\": context deadline exceeded"); got != "加载超时，请稍后重试" {
		t.Fatalf("timeout 被新桶抢走 = %q", got)
	}
	if got := cosHumanError(cosErrf(503, "Service Unavailable")); got != "服务暂时不可用，请稍后重试" {
		t.Fatalf("503 被新桶抢走 = %q", got)
	}
}

func TestCosHumanCode(t *testing.T) {
	cases := map[string]string{
		"result_missing":          "还没有提交处理结果",
		"acceptance_not_accepted": "还没有通过独立验收",
		"open_wait_conditions":    "还有等待条件未满足",
		"TENANT_ADMIN_ONLY":       "仅租户管理员可操作",
		"unknown_new_code":        "操作未完成，请稍后重试或联系管理员",
		"":                        "操作未完成，请稍后重试或联系管理员",
	}
	for code, want := range cases {
		if got := cosHumanCode(code); got != want {
			t.Errorf("cosHumanCode(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestCosHumanEnumsAndTerminology(t *testing.T) {
	status := map[string]string{
		"SIGNED": "已签收", "PART_SIGNED": "部分签收", "PENDING": "待处理",
		"PICKED": "已拣货", "SHIPPED": "已发货", "waiting": "等待中",
	}
	for in, want := range status {
		if got := cosHumanStatus(in); got != want {
			t.Errorf("cosHumanStatus(%q) = %q, want %q", in, got, want)
		}
	}
	roles := map[string]string{"owner": "所有者", "ops": "运营", "viewer": "只读", "guest": "访客", "客服": "客服"}
	for in, want := range roles {
		if got := cosHumanRole(in); got != want {
			t.Errorf("cosHumanRole(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cosHumanActive("active"); got != "启用" {
		t.Errorf("active = %q", got)
	}
	if got := cosHumanActive("disabled"); got != "停用" {
		t.Errorf("disabled = %q", got)
	}
	if cosHumanBool(true) != "是" || cosHumanBool(false) != "否" {
		t.Error("bool mapping wrong")
	}
	terms := map[string]string{
		"waiting": "等待中", "required": "必需", "conflict": "冲突", "eligible": "符合条件",
		"skipped": "已跳过", "source_readback": "来源回读", "order_status_in": "订单状态属于",
		"order_item": "订单条目", "object_state": "对象状态",
	}
	for in, want := range terms {
		if got := cosHumanTerm(in); got != want {
			t.Errorf("cosHumanTerm(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cosHumanFlowLabel("r4_sign_chase"); !strings.Contains(got, "签收催办流程") || !strings.Contains(got, "r4_sign_chase") {
		t.Errorf("flow label = %q", got)
	}
	if got := cosHumanFlowLabel("unknown_flow_x"); strings.Contains(got, "unknown_flow_x") || !strings.Contains(got, "自定义流程") {
		t.Errorf("unknown flow should not leak raw id: %q", got)
	}
	if got := cosHumanObjectLabel("order_item", "3602"); got != "订单条目 3602" {
		t.Errorf("object label = %q", got)
	}
}

func TestCosHumanBlankAndValue(t *testing.T) {
	for _, v := range []any{nil, "", "  ", "null", "nil", "<nil>", "[]", "{}", "undefined", []any{}, map[string]any{}} {
		if !cosHumanBlank(v) {
			t.Errorf("cosHumanBlank(%#v) should be true", v)
		}
		if got := cosHumanValue(v); got != "暂无" {
			t.Errorf("cosHumanValue(%#v) = %q, want 暂无", v, got)
		}
	}
	for _, v := range []string{"", "null", "[]", "{}", "undefined", "<nil>"} {
		if got := cosHumanValue(v); strings.Contains(got, "null") || strings.Contains(got, "[]") || strings.Contains(got, "{}") || strings.Contains(got, "<nil>") || strings.Contains(got, "undefined") {
			t.Errorf("空值仍泄露原文: %q", got)
		}
	}
	got := cosHumanValue(map[string]any{"note": "客户改期", "mystery": "人工确认", "empty": ""})
	if strings.Contains(got, "{") || strings.Contains(got, "mystery") || strings.Contains(got, "note=") {
		t.Errorf("map value leaked english key/json: %q", got)
	}
	for _, want := range []string{"备注：客户改期", "其他信息：人工确认"} {
		if !strings.Contains(got, want) {
			t.Errorf("map value missing %q: %q", want, got)
		}
	}
}

func TestCosHumanTextFilesNoConsoleEntry(t *testing.T) {
	for _, fn := range []string{"cos_human_text.go", "cos_work_ledger.go", "cos_work_ledger_ui.go", "cos_appr22.go", "cos_approval_format.go", "cos_approval_center.go", "cos_sections.go",
		"cos_reconcile.go", "cos_reconcile_ops.go", "cos_reconcile_fix.go", "cos_system_security.go", "cos_system_extra.go", "cos_sso_groups.go", "cos_ops_intel.go", "cos_my_2fa.go", "cos_platform_admin.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"OpenCosConsole", "控制台管理", "去控制台"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s contains forbidden console copy %q", fn, bad)
			}
		}
	}
}

func TestCosHumanBatch2Mappings(t *testing.T) {
	terms := map[string]string{
		"workbench_todo":          "工作台待办",
		"orders_channel":          "订单履约渠道",
		"missing_in_os":           "系统账缺单",
		"unmanned_missing_in_os":  "无人车系统账缺单",
		"missing_in_source":       "来源账缺单",
		"supplement":              "认可补单（待补录）",
		"rebilled":                "已补价",
		"written_no_charge":       "核销不计费",
		"critical":                "紧急",
		"reviewer_not_configured": "未配置独立复核模型",
	}
	for in, want := range terms {
		if got := cosHumanTerm(in); got != want {
			t.Errorf("cosHumanTerm(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cosHumanDateTime("2026-12-27T07:29:05.413308+00:00"); got == "" || strings.Contains(got, "T07:") {
		t.Errorf("cosHumanDateTime = %q", got)
	}
	if got := cosHumanInternalSource("system:work-ledger-backfill"); got != "工作账本补录" {
		t.Errorf("internal source = %q", got)
	}
	if got := cosHumanInternalSource("WCON-877669CBADE54305: 1"); got != "" {
		t.Errorf("contract id should not be treated as source: %q", got)
	}
	if got := cosHumanDataText("WCON-877669CBADE54305"); got == "" {
		t.Errorf("id-like value should be kept: %q", got)
	}
	if got := cosHumanDataText("some_internal_enum"); got != "" {
		t.Errorf("unknown internal enum should be dropped from main copy: %q", got)
	}
	mt := cosHumanMapText(map[string]any{"count": float64(1), "total_delta_cents": float64(1234), "weird_key": "internal_enum"})
	if !strings.Contains(mt, "数量：1") || !strings.Contains(mt, "差额合计：¥12.34") {
		t.Errorf("map text = %q", mt)
	}
	for _, bad := range []string{"total_delta_cents", "weird_key", "internal_enum", "{", "}"} {
		if strings.Contains(mt, bad) {
			t.Errorf("map text leaked %q: %q", bad, mt)
		}
	}
	if got := cosHumanLoginMethodLabel("sso"); got != "单点登录" {
		t.Errorf("login label = %q", got)
	}
	if got := cosHumanLoginMethodCode("平台账号登录"); got != "platform" {
		t.Errorf("login code = %q", got)
	}
	if got := cosHumanDlpPatternLabel("cn_id"); got != "身份证号" {
		t.Errorf("dlp label = %q", got)
	}
	if got := cosHumanDlpPatternCode("手机号"); got != "phone" {
		t.Errorf("dlp code = %q", got)
	}
	if got := cosHumanChannelLabel("wecom"); got != "企业微信" {
		t.Errorf("channel label = %q", got)
	}
	if got := cosHumanChannelCode("微信"); got != "wechat" {
		t.Errorf("channel code = %q", got)
	}
	if got := cosHumanStageLabel("已关单（订单 SIGNED 回读）"); got != "已关单（订单已签收回读）" {
		t.Errorf("stage label = %q", got)
	}
	// 带允许缩写的校验/错误文案不被误判成技术原文。
	for _, okMsg := range []string{
		"保存失败：请输入有效的 HH:MM 时间",
		"启用 2FA 失败：验证码需 6 位",
		"保存失败：必须输入 PURGE 确认",
		"保存失败：日期格式应为 YYYY-MM-DD",
	} {
		if got := cosHumanErrorText(okMsg); got != okMsg {
			t.Errorf("chinese message mangled: %q -> %q", okMsg, got)
		}
	}
	raw := "租户列表拉取失败：HTTP 403 TENANT_ADMIN_ONLY：这个账号绑着某个台账，开新台账要平台管理员来做。"
	got := cosHumanErrorText(raw)
	if !strings.Contains(got, "仅租户管理员可操作") || strings.Contains(got, "HTTP") || strings.Contains(got, "TENANT_ADMIN_ONLY") {
		t.Errorf("platform error text = %q", got)
	}
	if got := cosHumanError(cosErrf(403, "HTTP 403 TENANT_ADMIN_ONLY：需要平台管理员")); got != "仅租户管理员可操作" {
		t.Errorf("platform http error = %q", got)
	}
}

func TestCosHumanBatch2B1Mappings(t *testing.T) {
	if got := cosHumanObjectTypeLabel("order"); got != "订单" {
		t.Errorf("object order = %q", got)
	}
	if got := cosHumanObjectTypeLabel("customer"); got != "客户" {
		t.Errorf("object customer = %q", got)
	}
	if got := cosHumanObjectTypeLabel("weird_new"); got != "其他对象" {
		t.Errorf("object unknown = %q", got)
	}
	if got := cosSourceObjectLabel(""); got != "未分类（历史）" {
		t.Errorf("object empty = %q", got)
	}
	for in, want := range map[string]string{
		"off": "关闭", "shadow": "影子运行（只记录，不阻断）", "enforce": "强制拦截", "weird": "其他模式",
	} {
		if got := cosWorkLedgerModeLabel(in); got != want || strings.Contains(got, in) && in != "" {
			t.Errorf("wl mode %q = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"draft": "草稿", "published": "已发布", "pass": "通过", "unknown_status": "其他状态", "": "未知状态",
	} {
		if got := cosCapabilityStatusLabel(in); got != want {
			t.Errorf("cap status %q = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"data": "数据类", "channel": "渠道类", "efficiency": "效率类", "weird": "其他分类",
	} {
		if got := cosHumanConnectorCategoryLabel(in); got != want {
			t.Errorf("connector category %q = %q, want %q", in, got, want)
		}
	}
	if got := cosHumanSourcePluginTypeLabel("custom"); got != "自定义" {
		t.Errorf("plugin type = %q", got)
	}
	if got := cosHumanAuthTypeLabel("bearer_token"); got != "令牌认证" {
		t.Errorf("auth type = %q", got)
	}
	if got := cosHumanAuthTypeLabel("basic"); got != "用户名密码认证" {
		t.Errorf("auth type basic = %q", got)
	}
	for in, want := range map[string]string{"general": "通用", "ops": "运营", "weird": "其他领域"} {
		if got := cosHumanDomainLabel(in); got != want {
			t.Errorf("domain %q = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"L0": "无风险", "L1": "低风险", "L2": "中风险", "L3": "高风险", "high": "高风险", "zz": "其他风险"} {
		if got := cosHumanRiskLevelLabel(in); got != want {
			t.Errorf("risk %q = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"workflow.custom": "自定义流程", "workflow.reconcile": "流程任务", "weird_new": "其他任务类型"} {
		if got := cosHumanTaskTypeLabel(in); got != want {
			t.Errorf("task type %q = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"channel": "频道", "app": "应用", "weird": "其他来源"} {
		if got := cosHumanAutomationSourceLabel(in); got != want {
			t.Errorf("auto source %q = %q, want %q", in, got, want)
		}
	}
	if got := cosHumanScopeLabel("workspace:read"); got != "读取工作区" {
		t.Errorf("scope = %q", got)
	}
	if got := cosHumanScopeLabel("unknown:scope"); got != "其他权限" {
		t.Errorf("scope unknown = %q", got)
	}
	if got := cosHumanScopesText([]string{"workspace:read", "chat:write"}); got != "读取工作区、发送消息" {
		t.Errorf("scopes text = %q", got)
	}
	if got := cosHumanActorLabel("owner"); got != "所有者" {
		t.Errorf("actor owner = %q", got)
	}
	if got := cosHumanActorLabel("operations"); got != "运营" {
		t.Errorf("actor operations = %q", got)
	}
	if got := cosHumanActorLabel("老板"); got != "老板" {
		t.Errorf("actor chinese = %q", got)
	}
	if got := cosHumanChangedFieldsText([]string{"description", "credential", "weird_field"}); got != "描述、凭据、其他配置" {
		t.Errorf("changed fields = %q", got)
	}
	if got := cosHumanUnitLabel("cents"); got != "分" {
		t.Errorf("unit cents = %q", got)
	}
	// 详情摘要：JSON → 中文摘要且标记需要折叠；纯中文不折叠；英文枚举映射中文并折叠。
	if s, fold := cosHumanDetailSummary(`{"ok":true,"detail":"发送成功"}`); !fold || strings.Contains(s, "{") || strings.Contains(s, "ok") || !strings.Contains(s, "是否通过：是") {
		t.Errorf("detail json summary = %q fold=%v", s, fold)
	}
	if s, fold := cosHumanDetailSummary("令牌过期"); fold || s != "令牌过期" {
		t.Errorf("detail chinese = %q fold=%v", s, fold)
	}
	if s, fold := cosHumanDetailSummary("ok"); !fold || s != "正常" {
		t.Errorf("detail ok = %q fold=%v", s, fold)
	}
	if s, fold := cosHumanDetailSummary("Get \"http://x\": timeout"); !fold || s != "详情见技术详情" {
		t.Errorf("detail raw err = %q fold=%v", s, fold)
	}
	// 未知 code 走中文兜底（422 有专箱「提交内容不符合要求」），技术原文由调用方放技术详情。
	rawErr := "保存失败：HTTP 422 NEW_CODE：bad"
	if got := cosHumanErrorText(rawErr); !strings.Contains(got, "提交内容不符合要求，请检查后重试") || strings.Contains(got, "NEW_CODE") || strings.Contains(got, "HTTP") {
		t.Errorf("unknown code fallback = %q", got)
	}
	if got := cosCapabilityErrorText("accept", cosErrf(500, "boom")); got != "验收失败：服务暂时不可用，请稍后重试" {
		t.Errorf("capability error text = %q", got)
	}
	if got := cosAppErrText("install:my-app", cosErrf(403, "forbidden")); got != "安装应用失败：没有权限执行此操作" && !strings.Contains(got, "没有权限") {
		t.Errorf("app error text = %q", got)
	}
	if got := cosCapabilityRawError("transition", cosErrf(422, "HTTP 422 BAD_TRANSITION：x")); !strings.Contains(got, "BAD_TRANSITION") || !strings.HasPrefix(got, "推进失败：") {
		t.Errorf("capability raw error = %q", got)
	}
}

func TestCosHumanBatch2B2Mappings(t *testing.T) {
	// 工作台 workflow 混合文案与 WorkflowNotExecutable 中文概述。
	wfErr := "WorkflowNotExecutable: 步骤 1 需要同步数据，但插件 aichat 没有配置 data_url 或对象定义…"
	if got := cosHumanWorkbenchText(wfErr); got != "流程暂时无法执行：缺少同步数据配置" {
		t.Errorf("workflow err summary = %q", got)
	}
	if got := cosHumanErrorText("审批：" + wfErr); !strings.Contains(got, "审批：流程暂时无法执行：缺少同步数据配置") {
		t.Errorf("workflow error text = %q", got)
	}
	if got := cosHumanWorkbenchText("Workflow 实例验证 · 🧩 盛包 waylink（只读） · 自动化工作流"); !strings.Contains(got, "流程实例验证") || !strings.Contains(got, "盛包数据源") || strings.Contains(got, "Workflow 实例验证") || strings.Contains(got, "waylink") {
		t.Errorf("workbench title = %q", got)
	}
	if got := cosHumanWorkbenchText("workflow.custom · 提交方 workflow-validator"); !strings.Contains(got, "自定义工作流") || !strings.Contains(got, "提交方：流程校验器") || strings.Contains(got, "workflow.custom") || strings.Contains(got, "workflow-validator") {
		t.Errorf("workbench summary = %q", got)
	}

	// 业务规则条件中文化（字段/操作符/枚举）。
	ruleCases := []struct {
		in   string
		want []string
		bad  []string
	}{
		{"row_state ∈ delete_candidate", []string{"行状态", "属于", "待删除候选"}, []string{"row_state", "delete_candidate", "∈"}},
		{"receivable_amount 有值并 ≤ 0", []string{"应收金额", "有值且", "≤ 0"}, []string{"receivable_amount", "有值并"}},
		{"fulfillment_status = SHIPPED", []string{"履约状态", "已发货"}, []string{"fulfillment_status", "SHIPPED"}},
		{"business_date 距业务今天 > 30 天", []string{"业务日期", "大于"}, []string{"business_date"}},
		{"customer_name 与源端 matched_customer_name 都为空", []string{"客户名称", "匹配客户名称"}, []string{"customer_name", "matched_customer_name"}},
		{"同步水位 data_fresh=false", []string{"数据是否新鲜", "否"}, []string{"data_fresh", "false"}},
		{"同步副本状态 row.status ∈ {delete_candidate, stale}", []string{"行状态", "待删除候选", "超期"}, []string{"row.status", "delete_candidate", "stale", "{", "}"}},
	}
	for _, tc := range ruleCases {
		got := cosHumanRuleText(tc.in)
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("cosHumanRuleText(%q) = %q missing %q", tc.in, got, w)
			}
		}
		for _, b := range tc.bad {
			if strings.Contains(got, b) {
				t.Errorf("cosHumanRuleText(%q) = %q leaked %q", tc.in, got, b)
			}
		}
	}

	// 开通向导：盘点项/阶段/门槛/角色/岗位 key 中文映射。
	if got := cosHumanOnboardingChecklistLabel("agent_jobs", "Agent 编制（AgentJob）"); got != "Agent 岗位配置" {
		t.Errorf("checklist agent_jobs = %q", got)
	}
	if got := cosHumanOnboardingChecklistLabel("agent_policies", "权限策略（AgentPolicy）"); got != "权限策略" {
		t.Errorf("checklist policies = %q", got)
	}
	if got := cosHumanOnboardingChecklistLabel("skills", "技能库（Skill）"); got != "技能库" {
		t.Errorf("checklist skills = %q", got)
	}
	if got := cosHumanOnboardingChecklistLabel("any_job_execute", "至少一个 job 到达 execute"); got != "至少一个岗位进入执行阶段" {
		t.Errorf("checklist execute = %q", got)
	}
	for in, want := range map[string]string{"observe": "观察", "propose": "建议", "execute": "执行", "autonomous": "自治"} {
		if got := cosHumanOnboardingStageLabel(in); got != want {
			t.Errorf("stage %q = %q, want %q", in, got, want)
		}
	}
	if got := cosHumanOnboardingGateText("shadow_match_rate", ">=", 0.9); got != "影子匹配率 ≥ 90%" {
		t.Errorf("gate propose = %q", got)
	}
	if got := cosHumanOnboardingGateText("approval_rate", ">=", 0.8); got != "审批通过率 ≥ 80%" {
		t.Errorf("gate execute = %q", got)
	}
	if got := cosHumanOnboardingGateText("exception_rate", "<=", 0.05); got != "异常率 ≤ 5%" {
		t.Errorf("gate autonomous = %q", got)
	}
	if got := cosHumanOnboardingRoleLabel("operations"); got != "运营" {
		t.Errorf("role operations = %q", got)
	}
	if got := cosHumanJobKeyLabel("reconciliation"); got != "对账岗" {
		t.Errorf("job key = %q", got)
	}
	ev := map[string]any{
		"day":        "2026-12-15",
		"diff_count": float64(387),
		"diff_kinds": map[string]any{"missing_in_source": float64(45), "status_mismatch": float64(5)},
		"gate":       map[string]any{"propose": "shadow_match_rate >= 0.9", "execute": map[string]any{"approval_rate": 0.8}},
	}
	lines := strings.Join(cosHumanOnboardingEvidenceLines(ev), " | ")
	for _, want := range []string{"日期：2026-12-15", "差异数：387 条", "差异分布：源端缺失 45 条、状态不一致 5 条", "闸门条件（建议）：影子匹配率 ≥ 90%", "闸门条件（执行）：审批通过率 ≥ 80%"} {
		if !strings.Contains(lines, want) {
			t.Errorf("evidence lines = %q missing %q", lines, want)
		}
	}
	for _, bad := range []string{"missing_in_source", "status_mismatch", "shadow_match_rate", "approval_rate", "{", "}"} {
		if strings.Contains(lines, bad) {
			t.Errorf("evidence lines leaked %q: %q", bad, lines)
		}
	}

	// 租户专属功能降噪。
	for _, raw := range []string{
		"当前租户没有「报警与通知」数据源（盛包插件专属）",
		"HTTP 404 PLUGIN_NOT_FOUND：每日应收底稿需要启用 shengbao-waylink 插件。",
	} {
		if !cosHumanTenantUnavailable(raw) {
			t.Errorf("tenant unavailable should be true: %q", raw)
		}
	}
	if cosHumanTenantUnavailable("HTTP 500：boom") {
		t.Error("real error must not be treated as tenant unavailable")
	}
	if got := cosHumanTenantUnavailableNotice("业务规则"); !strings.Contains(got, "盛包专属功能，当前租户未启用") {
		t.Errorf("unavailable notice = %q", got)
	}

	// 平台管理应用中文名。
	for in, want := range map[string]string{"ai": "AI 助手", "wfadmin": "流程管理", "langbot": "LangBot", "github": "GitHub 集成"} {
		if got := cosHumanAppName(in, "主 Agent"); got != want {
			t.Errorf("app name %q = %q, want %q", in, got, want)
		}
	}

	// 毫秒时间戳 → 本地友好时间。
	if got := cosHumanEpochMsText(1798186792855); got == "" || strings.Contains(got, "1798186792855") {
		t.Errorf("epoch ms text = %q", got)
	}
	if got := cosHumanKeyValueText("created_at", float64(1798186792855)); got == "" || strings.Contains(got, "1798186792855") {
		t.Errorf("key created_at epoch = %q", got)
	}
	mt := cosHumanMapText(map[string]any{"created_at": float64(1798186792855)})
	if strings.Contains(mt, "1798186792855") || !strings.Contains(mt, "创建时间：") {
		t.Errorf("map epoch text = %q", mt)
	}

	// 运维诊断文案去技术化。
	ops := cosHumanOpsText("模型 Qwen4-35B-A3B-oQe-mtp 复盘：补 trace_id 并看 evals/harness/failures.jsonl，other 项暂缓", "Qwen4-35B-A3B-oQe-mtp")
	for _, bad := range []string{"Qwen4-35B", "trace_id", "evals/harness", "other"} {
		if strings.Contains(ops, bad) {
			t.Errorf("ops text leaked %q: %q", bad, ops)
		}
	}
	for _, want := range []string{"模型", "链路编号", "评测失败记录", "其他"} {
		if !strings.Contains(ops, want) {
			t.Errorf("ops text missing %q: %q", want, ops)
		}
	}
}

func TestCosHumanBatch2B2BMappings(t *testing.T) {
	oldMembers := cosMemberCache
	cosMemberCache = cosMemberCacheState{}
	t.Cleanup(func() { cosMemberCache = oldMembers })

	if got := cosHumanSourcePluginName("aichat", "AI 助手"); got != "AI 对话插件" {
		t.Errorf("plugin aichat = %q", got)
	}
	if got := cosHumanSourcePluginName("shengbao-waylink", "盛包 waylink"); got != "盛包 WayLink 同步" {
		t.Errorf("plugin waylink = %q", got)
	}
	mixed := cosHumanSourceMixedText("LangBot webhook 接收消息；配置 PACKAGING_BASE_URL（超时 PACKAGING_TIMEOUT_SECONDS）")
	for _, want := range []string{"聊天机器人", "回调通知", "包装服务接口地址", "包装服务超时秒数"} {
		if !strings.Contains(mixed, want) {
			t.Errorf("mixed text %q missing %q", mixed, want)
		}
	}
	for _, bad := range []string{"LangBot", "webhook", "PACKAGING_BASE_URL", "PACKAGING_TIMEOUT_SECONDS"} {
		if strings.Contains(mixed, bad) {
			t.Errorf("mixed text leaked %q: %q", bad, mixed)
		}
	}
	if got := cosHumanWorkLedgerReasonText("shadow 对账通过，切 enforce"); got != "影子对账通过后切换为强制拦截" {
		t.Errorf("work ledger reason = %q", got)
	}
	if got := cosHumanConnectorSetupItemLabel("base_url"); got != "接口地址" {
		t.Errorf("base_url label = %q", got)
	}
	if got := cosHumanOperatorLabel("USR-F50641BBED65"); got != "操作人编号…" || strings.Contains(got, "USR-") {
		t.Errorf("operator label = %q", got)
	}
	if got := cosHumanOperatorLabel("bot"); got != "自动任务" {
		t.Errorf("bot label = %q", got)
	}
	actions := map[string]string{
		"shengbao.purge_objects":              "清理盛包对象",
		"shengbao.rule_settings":              "审批规则设置",
		"rule_set.change":                     "规则集变更",
		"reconcile.backfill_missing":          "补漏补账",
		"decision.outcome.recorded":           "决策结果回写",
		"platform.capability.invoke":          "能力/工具调用",
		"platform.reconcile.backfill_missing": "平台补漏补账",
	}
	for in, want := range actions {
		if got := cosHumanDecisionActionLabel(in); got != want {
			t.Errorf("action %q = %q, want %q", in, got, want)
		}
	}
	if got := cosHumanDecisionActionLabel("shengbao.unknown_new"); got != "盛包业务操作" {
		t.Errorf("unknown shengbao action = %q", got)
	}
	if got := cosHumanDecisionActionLabel("weird.thing"); got != "业务动作" {
		t.Errorf("unknown action = %q", got)
	}
	statuses := map[string]string{
		"approved": "已通过", "rejected": "已驳回", "pending": "待审批", "failed": "失败", "": "无结果状态",
	}
	for in, want := range statuses {
		if got := cosHumanDecisionStatusLabel(in); got != want {
			t.Errorf("decision status %q = %q, want %q", in, got, want)
		}
	}
	if got := cosPropSourceLabel("approval"); got != "审批决策" {
		t.Errorf("source approval = %q", got)
	}
	if got := cosPropSourceLabel("auto_dispatch"); got != "非例行自动派车" {
		t.Errorf("source auto_dispatch = %q", got)
	}
	if got := cosPropSourceLabel("weird"); got != "其他来源" {
		t.Errorf("source unknown = %q", got)
	}
	dt := cosHumanDecisionText("shengbao.purge_objects · USR-F50641BBED65")
	if !strings.Contains(dt, "清理盛包对象") || !strings.Contains(dt, "操作人编号…") {
		t.Errorf("decision text = %q", dt)
	}
	for _, bad := range []string{"shengbao.purge_objects", "USR-F50641BBED65"} {
		if strings.Contains(dt, bad) {
			t.Errorf("decision text leaked %q: %q", bad, dt)
		}
	}
	om := cosHumanOrderMonitorText("[WLZT] 状态 PICKED，异常 EXCEPTION/MANUAL_SIGN_SKIP，等级 low_medium，字段 delivery_date/sign_status，warn 提醒")
	for _, want := range []string{"已拣货", "异常", "人工跳过签收", "中低", "业务日期 / 签收状态", "警告"} {
		if !strings.Contains(om, want) {
			t.Errorf("order monitor text %q missing %q", om, want)
		}
	}
	for _, bad := range []string{"WLZT", "PICKED", "EXCEPTION", "MANUAL_SIGN_SKIP", "low_medium", "delivery_date", "sign_status", "warn"} {
		if strings.Contains(om, bad) {
			t.Errorf("order monitor text leaked %q: %q", bad, om)
		}
	}
	if got := cosHumanExceptionLabel("EXCEPTION/MANUAL_SIGN_SKIP"); got != "异常 · 人工跳过签收" {
		t.Errorf("exception label = %q", got)
	}
	if got := cosHumanSeverityTextForTest("low_medium"); got != "中低" {
		t.Errorf("severity low_medium = %q", got)
	}
	if got := cosHumanLedgerCompletenessText(0.5); got != "留痕完整度 50%（部分留痕）" {
		t.Errorf("completeness 50 = %q", got)
	}
	if got := cosHumanLedgerCompletenessText(1); got != "留痕完整度 100%（留痕齐全）" {
		t.Errorf("completeness 100 = %q", got)
	}
	if got := cosHumanLedgerMissingText([]string{"rationale", "alternatives"}); got != "决策理由、替代方案" {
		t.Errorf("missing text = %q", got)
	}
	note := cosHumanLedgerNoteText("excluded.expired_approvals=2，未回写为 null 不编造")
	if !strings.Contains(note, "已排除的过期审批数") || strings.Contains(note, "excluded.") || strings.Contains(note, "null") {
		t.Errorf("ledger note = %q", note)
	}
	lf := cosHumanLearningFeaturesText(map[string]any{
		"rule_id": "R7", "mode_class": "factory_direct", "delay_bucket": "8d+", "flag": true,
	})
	for _, want := range []string{"规则编号 R7", "模式分类 工厂直发", "延期档位 8 天以上", "是"} {
		if !strings.Contains(lf, want) {
			t.Errorf("learning features %q missing %q", lf, want)
		}
	}
	for _, bad := range []string{"=", "delay_bucket", "mode_class", "rule_id", "factory_direct", "8d+"} {
		if strings.Contains(lf, bad) {
			t.Errorf("learning features leaked %q: %q", bad, lf)
		}
	}
	if got := cosHumanCapabilityName("shengbao.change_order_decide"); got != "改交期决策能力" {
		t.Errorf("capability name = %q", got)
	}
	scope := cosHumanLearningScopeTitle("shengbao-waylink · shengbao.purge_objects · shengbao_cleanup")
	if !strings.Contains(scope, "盛包 WayLink 同步") || !strings.Contains(scope, "清理盛包对象") || !strings.Contains(scope, "盛包清理") {
		t.Errorf("learning scope title = %q", scope)
	}
	for _, bad := range []string{"shengbao-waylink", "shengbao.purge_objects", "shengbao_cleanup"} {
		if strings.Contains(scope, bad) {
			t.Errorf("learning scope title leaked %q: %q", bad, scope)
		}
	}
	if got := cosLearningDecisionLabel("", "reject"); got != "驳回" {
		t.Errorf("learning decision label = %q", got)
	}
	if got := cosLearningReasonText("命中 shengbao.change_order_decide@1.1.0 规则 → 驳回"); strings.Contains(got, "shengbao.change_order_decide") || !strings.Contains(got, "改交期决策能力 1.1.0 版") {
		t.Errorf("learning reason = %q", got)
	}
	if got := cosPropOutcomeSummary(map[string]any{
		"cost_cents": float64(12345), "duration_seconds": float64(600),
		"quality": map[string]any{"passed": true, "score": float64(90)}, "writeback_count": float64(0),
	}); !strings.Contains(got, "成本：¥123.45") || !strings.Contains(got, "完成时长：600 秒") || !strings.Contains(got, "回写次数：0") || strings.Contains(got, "=") || strings.Contains(got, "600s") {
		t.Errorf("prop outcome summary = %q", got)
	}
	if got := cosPropCaseIDText("approval:APV-1"); got != "审批记录 APV-1" {
		t.Errorf("case id = %q", got)
	}
	if got := cosPropObjectRefText("order/123"); got != "订单 123" {
		t.Errorf("object ref = %q", got)
	}
	if got := cosPropDataPathLabel("approval.payload.object_id"); strings.Contains(got, "approval") || strings.Contains(got, "payload") || strings.Contains(got, "object_id") {
		t.Errorf("data path = %q", got)
	}
	if got := cosPropFieldListText([]string{"order_no", "weird_col"}); !strings.Contains(got, "订单号") || !strings.Contains(got, "其他字段 1 个") || strings.Contains(got, "weird_col") {
		t.Errorf("field list = %q", got)
	}
}

// cosHumanSeverityTextForTest 用公开中文化函数验证严重级（低/中/高/警告/中低）。
func cosHumanSeverityTextForTest(v string) string {
	return cosHumanOrderMonitorText(v)
}

// TestCosHumanErrorAlmaAPIFormat COS 助手抽屉「消息拉取失败」根因守卫
// （2026-12-29 创始人截图：全部 Alma API 错误被兜成「操作未完成，请稍后重试
// 或联系管理员」）：api.Client 错误是 "alma api <status>: <message>" 形态
// （api/client.go Error.Error()），没有 "HTTP <status>" 字样，旧映射正则
// 匹配不到状态码 → 一律通用兜底。本测试钉死每种状态的中文主文案与「消息拉取
// 失败：」前缀保留、原始错误只进技术详情。
func TestCosHumanErrorAlmaAPIFormat(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"404 线程不存在", "消息拉取失败：alma api 404: Thread not found", "消息拉取失败：未找到请求的内容"},
		{"401 登录失效", "消息拉取失败：alma api 401: login_required", "消息拉取失败：登录已过期，请重新登录"},
		{"409 内容已更新", "消息拉取失败：alma api 409: Message is no longer on the thread path", "消息拉取失败：请求的内容已更新，请重试"},
		{"502 网关上游不可用", "消息拉取失败：alma api 502: Bad Gateway", "消息拉取失败：服务暂时不可用，请稍后重试"},
		{"409 平台管理员未选租户", "消息拉取失败：alma api 409: tenant_select_required", "消息拉取失败：请先选择要进入的租户工作区"},
		{"会话创建失败同样走人话", "会话创建失败：alma api 404: Thread not found", "会话创建失败：未找到请求的内容"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cosHumanErrorText(tc.raw)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "操作未完成") {
				t.Fatalf("可识别的 alma api 状态不应落通用兜底：%q", got)
			}
		})
	}
	// 旧形态（cosHTTPError 的「HTTP <code>」）行为不变：前缀含数字/字母时不保留前缀。
	if got := cosHumanErrorText("消息拉取失败（HTTP 404）：boom"); got != "未找到请求的内容" {
		t.Fatalf("HTTP 形态回归：%q", got)
	}
}
