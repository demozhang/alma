package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosApprovalPolicyDataForDecodesFullSettings(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/tenants/TEN-X/approval-settings" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{
			"tenant_id":"TEN-X","can_manage":true,
			"updated_at":"2026-12-28T04:17:23Z","updated_by":"USR-OWNER",
			"roles":[{"value":"owner","label":"所有者"},{"value":"ops","label":"运营"}],
			"members":[
				{"id":"USR-OWNER","label":"盛包","email":"owner@cos.local","role":"owner","role_label":"所有者"},
				{"id":"USR-FIN","label":"盛包财务","email":"fin@cos.local","role":"ops","role_label":"运营"}
			],
			"actions":[{
				"key":"shengbao.rule_settings","label":"规则参数变更","scope":"R1–R9 规则参数",
				"why":"必须人工批准","execution_mode":"auto_apply_readback",
				"execution_label":"批准后自动应用并回读","require_approval":true,"locked_required":true
			},{
				"key":"shengbao.business_action.receivable_adjust","label":"补应收/改账",
				"scope":"R2 应收核对","why":"需人工批准","execution_mode":"manual_receipt",
				"execution_label":"批准后只记人工执行回执","require_approval":true,"locked_required":false
			}],
			"settings":{
				"approver_roles":["owner","ops"],
				"approver_user_ids":["USR-OWNER","USR-FIN"],
				"action_assignments":[
					{"action_key":"shengbao.rule_settings","role_name":"所有者","user_id":"USR-OWNER"},
					{"action_key":"shengbao.business_action.receivable_adjust","role_name":"财务经理","user_id":"USR-FIN"},
					{"action_key":"legacy.unknown","role_name":"老分工","user_id":"USR-GONE"}
				]
			}
		}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	cfg, err := c.cosApprovalPolicyDataFor("TEN-X")
	if err != nil {
		t.Fatalf("cosApprovalPolicyDataFor: %v", err)
	}
	if !cfg.CanManage || cfg.UpdatedBy != "USR-OWNER" || len(cfg.Actions) != 2 || len(cfg.Roles) != 2 || len(cfg.Members) != 2 {
		t.Fatalf("decode mismatch: %+v", cfg)
	}
	if !cfg.Actions[0].RequireApproval || !cfg.Actions[0].LockedRequired || cfg.Actions[1].LockedRequired {
		t.Fatalf("action flags: %+v", cfg.Actions)
	}
	if got := cosApprovalDefaultApproversText(cfg); got != "角色：所有者、运营 · 指定成员：盛包、盛包财务" {
		t.Fatalf("default approvers = %q", got)
	}
	asgs := cosApprovalAssignmentsFor(cfg.Settings.ActionAssignments, "shengbao.business_action.receivable_adjust")
	if len(asgs) != 1 || asgs[0].RoleName != "财务经理" || asgs[0].UserID != "USR-FIN" {
		t.Fatalf("assignments = %+v", asgs)
	}
	if got := cosApprovalMemberLabel(cfg.Members, asgs[0].UserID); got != "盛包财务" {
		t.Fatalf("member label = %q", got)
	}
	// 未知成员/角色不编，原样回显。
	if got := cosApprovalMemberLabel(cfg.Members, "USR-GONE"); got != "USR-GONE" {
		t.Errorf("unknown member = %q", got)
	}
	if got := cosApprovalRoleLabel(cfg.Roles, "custom"); got != "custom" {
		t.Errorf("unknown role = %q", got)
	}
}

func TestCosApprovalPolicyViewerAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"tenant_id":"TEN-X","can_manage":false,"roles":[],"members":[],"actions":[],
			"settings":{"approver_roles":[],"approver_user_ids":[],"action_assignments":[]}}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	cfg, err := c.cosApprovalPolicyDataFor("TEN-X")
	if err != nil {
		t.Fatalf("viewer read: %v", err)
	}
	if cfg.CanManage {
		t.Fatal("viewer should not can_manage")
	}
	if got := cosApprovalDefaultApproversText(cfg); got != "未设置默认审批人" {
		t.Errorf("empty default approvers = %q", got)
	}

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"无权限看审批设置"}`)
	}))
	defer srv2.Close()
	c2 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	_, err = c2.cosApprovalPolicyDataFor("TEN-X")
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !strings.Contains(he.Msg, "无权限看审批设置") {
		t.Fatalf("err = %#v", err)
	}
}

func TestCosApprovalPolicyFormatters(t *testing.T) {
	if got := cosApprovalRequireText(cosApprovalPolicyAction{RequireApproval: true, LockedRequired: true}); got != "必审（锁定）" {
		t.Errorf("locked require = %q", got)
	}
	if got := cosApprovalRequireText(cosApprovalPolicyAction{RequireApproval: true}); got != "需人工审批" {
		t.Errorf("require = %q", got)
	}
	if got := cosApprovalRequireText(cosApprovalPolicyAction{}); got != "无需审批" {
		t.Errorf("not require = %q", got)
	}
	if got := cosApprovalExecutionText(cosApprovalPolicyAction{ExecutionLabel: "批准后回读"}); got != "批准后回读" {
		t.Errorf("execution label = %q", got)
	}
	if got := cosApprovalExecutionText(cosApprovalPolicyAction{ExecutionMode: "manual_receipt"}); got != "manual_receipt" {
		t.Errorf("execution mode = %q", got)
	}
	if got := cosApprovalExecutionText(cosApprovalPolicyAction{}); got != "—" {
		t.Errorf("execution empty = %q", got)
	}
	if got := cosApprovalAssignmentsFor(nil, "x"); len(got) != 0 {
		t.Errorf("nil assignments = %v", got)
	}
	cfg := &cosApprovalPolicyResp{
		Roles:   []cosApprovalPolicyRole{{Value: "ops", Label: "运营"}},
		Members: []cosApprovalPolicyMember{{ID: "U1", Label: "张三"}},
		Settings: cosApprovalPolicySettings{
			ApproverRoles:   []string{"ops", "missing_role"},
			ApproverUserIDs: []string{"U1", "U2"},
		},
	}
	if got := cosApprovalDefaultApproversText(cfg); got != "角色：运营、missing_role · 指定成员：张三、U2" {
		t.Errorf("fallback approvers = %q", got)
	}
}
