package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func ruleWriteFixture() cosBusinessRule {
	days := 30
	return cosBusinessRule{
		ID: "R4", Title: "发货后长期未签收", Owner: "运营履约", OwnerUserID: "USR-1",
		ThresholdDays: &days, DefaultOwner: "运营+司机", DefaultThresholdDays: &days,
		WorkflowID: "r4_sign_chase", WorkflowName: "R4 签收催办流程",
		AvailableWorkflows: []cosRuleWorkflow{
			{ID: "r4_sign_chase", Name: "R4 签收催办流程"},
			{ID: "r4_backup", Name: "R4 备用流程"},
		},
	}
}

func TestCosRuleBuildUpdateOnlyChangedFields(t *testing.T) {
	r := ruleWriteFixture()
	// 完全没改：只有 id（调用方判断无修改）
	upd, err := cosRuleBuildUpdate(r, cosRuleEditFrom(r), true)
	if err != nil || len(upd) != 1 || upd["id"] != "R4" {
		t.Fatalf("no-change update = %v err=%v", upd, err)
	}
	ed := cosRuleEdit{Enabled: false, Owner: "张三", OwnerUserID: "USR-2", ThresholdDays: "7", WorkflowID: "r4_backup"}
	upd, err = cosRuleBuildUpdate(r, ed, true)
	if err != nil {
		t.Fatalf("build update: %v", err)
	}
	if upd["id"] != "R4" || upd["enabled"] != false || upd["owner"] != "张三" || upd["owner_user_id"] != "USR-2" ||
		upd["threshold_days"] != 7 || upd["workflow_id"] != "r4_backup" {
		t.Fatalf("update = %v", upd)
	}
	// 账号列表没加载：不发 owner_user_id（保留原绑定），其余字段照发
	upd2, err := cosRuleBuildUpdate(r, ed, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := upd2["owner_user_id"]; ok {
		t.Fatalf("owner_user_id should be omitted when accounts not loaded: %v", upd2)
	}
	// 解绑账号：发送空串
	ed3 := cosRuleEditFrom(r)
	ed3.OwnerUserID = ""
	upd3, err := cosRuleBuildUpdate(r, ed3, true)
	if err != nil || upd3["owner_user_id"] != "" || len(upd3) != 2 {
		t.Fatalf("unbind update = %v err=%v", upd3, err)
	}
	// 解除流程关联：发送空串
	ed4 := cosRuleEditFrom(r)
	ed4.WorkflowID = ""
	upd4, err := cosRuleBuildUpdate(r, ed4, true)
	if err != nil || upd4["workflow_id"] != "" || len(upd4) != 2 {
		t.Fatalf("unlink workflow = %v err=%v", upd4, err)
	}
	// 无阈值规则：不传 threshold_days
	rNo := r
	rNo.ID, rNo.ThresholdDays, rNo.DefaultThresholdDays = "R9", nil, nil
	upd5, err := cosRuleBuildUpdate(rNo, cosRuleEditFrom(rNo), true)
	if err != nil || len(upd5) != 1 {
		t.Fatalf("no-threshold update = %v err=%v", upd5, err)
	}
}

func TestCosRuleBuildUpdateValidation(t *testing.T) {
	r := ruleWriteFixture()
	ed := cosRuleEditFrom(r)
	ed.Owner = "  "
	if _, err := cosRuleBuildUpdate(r, ed, true); err == nil || !strings.Contains(err.Error(), "负责人不能为空") {
		t.Fatalf("empty owner err = %v", err)
	}
	ed.Owner = strings.Repeat("人", 61)
	if _, err := cosRuleBuildUpdate(r, ed, true); err == nil || !strings.Contains(err.Error(), "不能超过 60 字") {
		t.Fatalf("long owner err = %v", err)
	}
	for _, bad := range []string{"", "0", "366", "abc", "3.5", "7 天"} {
		ed = cosRuleEditFrom(r)
		ed.ThresholdDays = bad
		if _, err := cosRuleBuildUpdate(r, ed, true); err == nil || !strings.Contains(err.Error(), "1–365") {
			t.Fatalf("threshold %q err = %v", bad, err)
		}
	}
	ed = cosRuleEditFrom(r)
	ed.ThresholdDays = " 7 "
	upd, err := cosRuleBuildUpdate(r, ed, true)
	if err != nil || upd["threshold_days"] != 7 {
		t.Fatalf("trim threshold = %v err=%v", upd, err)
	}
}

func TestCosRuleAccountsAndLabels(t *testing.T) {
	users := []cosMember{
		{ID: "U1", DisplayName: "盛包财务", Email: "fin@cos.local", Status: "active", TenantID: "TEN-X"},
		{ID: "U2", DisplayName: "离职", Status: "disabled", TenantID: "TEN-X"},
		{ID: "U3", DisplayName: "别家", Status: "active", TenantID: "TEN-OTHER"},
		{ID: "U4", Email: "ops@cos.local", Status: "active", TenantID: "TEN-X"},
	}
	accs := cosRuleAccountsForTenant(users, "TEN-X")
	if len(accs) != 2 || accs[0].ID != "U1" || accs[1].ID != "U4" {
		t.Fatalf("filtered accounts = %+v", accs)
	}
	if got := cosRuleAccountLabel(accs, ""); !strings.Contains(got, "未绑定账号") {
		t.Errorf("unbound label = %q", got)
	}
	if got := cosRuleAccountLabel(accs, "U1"); got != "盛包财务" {
		t.Errorf("found label = %q", got)
	}
	if got := cosRuleAccountLabel(accs, "U4"); got != "ops@cos.local" {
		t.Errorf("email fallback = %q", got)
	}
	if got := cosRuleAccountLabel(accs, "U9"); !strings.Contains(got, "不在 active 成员里") {
		t.Errorf("missing label = %q", got)
	}
	if got := cosRuleAccountLabel(nil, "U1"); got != "U1" {
		t.Errorf("no accounts label = %q", got)
	}
	r := ruleWriteFixture()
	if got := cosRuleWorkflowLabel(r, ""); got != "不关联流程" {
		t.Errorf("unbound workflow = %q", got)
	}
	if got := cosRuleWorkflowLabel(r, "r4_backup"); got != "R4 备用流程" {
		t.Errorf("workflow option = %q", got)
	}
	if got := cosRuleWorkflowLabel(r, "r4_sign_chase"); got != "R4 签收催办流程" {
		t.Errorf("current workflow = %q", got)
	}
	if got := cosRuleWorkflowLabel(r, "other"); got != "other" {
		t.Errorf("unknown workflow = %q", got)
	}
}

func TestCosProposeRuleChangesPayloadAndErrors(t *testing.T) {
	var got map[string]any
	var gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"approval_id":"APV-1","status":"pending","action":"shengbao.rule_settings",
			"title":"规则参数提案：R4","summary":"R4 阈值 30 → 7 天","message":"已生成规则参数待审批；批准前规则不会改变，批准后自动应用并回读。"}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	upd := []map[string]any{{"id": "R4", "threshold_days": 7}}
	resp, err := c.cosProposeRuleChangesFor("TEN-X", upd, " 与供应经理确认 ")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if resp.ApprovalID != "APV-1" || resp.Status != "pending" || resp.Title != "规则参数提案：R4" {
		t.Fatalf("resp = %+v", resp)
	}
	if gotMethod != "POST" || gotPath != "/v1/tenants/TEN-X/app-plugins/shengbao-waylink/alerts/rules/proposals" {
		t.Fatalf("method/path = %s %s", gotMethod, gotPath)
	}
	if got["reason"] != "与供应经理确认" {
		t.Fatalf("reason = %v", got["reason"])
	}
	if _, ok := got["note"]; ok {
		t.Fatalf("must not send note (extra=forbid): %v", got)
	}
	if _, ok := got["evidence"]; !ok {
		t.Fatalf("evidence missing: %v", got)
	}
	rules, _ := got["rules"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["threshold_days"].(float64) != 7 {
		t.Fatalf("rules = %v", got["rules"])
	}

	// 422 detail[] 映射为可读错误，保留 HTTP 状态。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"detail":[{"msg":"规则 R4 的负责人账号不在本租户在用成员里"}],"title":"Invalid"}`)
	}))
	defer srv2.Close()
	c2 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	_, err = c2.cosProposeRuleChangesFor("TEN-X", upd, "reason")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 422 || !strings.Contains(he.Msg, "负责人账号不在本租户在用成员里") {
		t.Fatalf("422 err = %#v", err)
	}
	// 无变化 422 RULE_PROPOSAL_NO_CHANGES（detail 字符串）
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"detail":"规则没有变化，无需提交审批。"}`)
	}))
	defer srv3.Close()
	c3 := &cosClient{base: srv3.URL, hc: srv3.Client()}
	_, err = c3.cosProposeRuleChangesFor("TEN-X", upd, "reason")
	if !errors.As(err, &he) || he.Status != 422 || !strings.Contains(he.Msg, "没有变化") {
		t.Fatalf("no-change err = %#v", err)
	}
}

// 规则页写操作原生化后，不再提供旧控制台跳转（用户 2026-12-29 统一壳要求）。
func TestCosRulesPageHasNoConsoleJump(t *testing.T) {
	for _, fn := range []string{"cos_rules.go", "cos_rules_write.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if strings.Contains(s, "OpenCosConsole") || strings.Contains(s, "控制台管理") || strings.Contains(s, "旧控制台看此规则") {
			t.Errorf("%s still contains old-console jump", fn)
		}
	}
}
