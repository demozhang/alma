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
		{"unknown code in text", errors.New("失败（HTTP 422 UNKNOWN_CODE）：bad"), "操作未完成，请稍后重试或联系管理员"},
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
	for _, fn := range []string{"cos_human_text.go", "cos_work_ledger.go", "cos_work_ledger_ui.go", "cos_appr22.go", "cos_approval_format.go", "cos_approval_center.go", "cos_sections.go"} {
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
