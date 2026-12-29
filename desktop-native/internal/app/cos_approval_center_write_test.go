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

func approvalWriteFixture() *cosApprovalPolicyResp {
	return &cosApprovalPolicyResp{
		CanManage: true,
		Roles: []cosApprovalPolicyRole{
			{Value: "owner", Label: "所有者"},
			{Value: "ops", Label: "运营"},
		},
		Members: []cosApprovalPolicyMember{
			{ID: "U1", Label: "盛包", Email: "owner@cos.local", Role: "owner", RoleLabel: "所有者"},
			{ID: "U2", Label: "盛包财务", Email: "fin@cos.local", Role: "ops", RoleLabel: "运营"},
		},
		Actions: []cosApprovalPolicyAction{
			{Key: "shengbao.rule_settings", Label: "规则参数变更"},
			{Key: "shengbao.purge_objects", Label: "清理本地待删除快照"},
		},
		Settings: cosApprovalPolicySettings{
			ApproverRoles:     []string{"owner", "ops"},
			ApproverUserIDs:   []string{"U1"},
			ActionAssignments: []cosApprovalAssignment{{ActionKey: "shengbao.rule_settings", RoleName: "所有者", UserID: "U1"}},
		},
	}
}

func TestCosApprovalToggleAndEditInit(t *testing.T) {
	if !cosApprovalHas([]string{"owner", "ops"}, "ops") || cosApprovalHas([]string{"owner"}, "ops") {
		t.Fatal("has mismatch")
	}
	got := cosApprovalToggle([]string{"owner", "ops"}, "ops")
	if strings.Join(got, ",") != "owner" {
		t.Fatalf("toggle off = %v", got)
	}
	got = cosApprovalToggle(got, "viewer")
	if strings.Join(got, ",") != "owner,viewer" {
		t.Fatalf("toggle on = %v", got)
	}
	cfg := approvalWriteFixture()
	ed := cosApprovalEditFromSettings(&cfg.Settings)
	if len(ed.Roles) != 2 || len(ed.UserIDs) != 1 || len(ed.Assignments) != 1 {
		t.Fatalf("edit init = %+v", ed)
	}
	// 不共享底层切片
	ed.Roles[0] = "X"
	if cfg.Settings.ApproverRoles[0] != "owner" {
		t.Fatal("edit shares roles backing array")
	}
}

func TestCosApprovalValidateEdit(t *testing.T) {
	cfg := approvalWriteFixture()

	// 合法：沿用默认
	ed := cosApprovalEditFromSettings(&cfg.Settings)
	out, err := cosApprovalValidateEdit(cfg, ed)
	if err != nil {
		t.Fatalf("valid edit: %v", err)
	}
	if strings.Join(out.ApproverRoles, ",") != "owner,ops" || strings.Join(out.ApproverUserIDs, ",") != "U1" ||
		len(out.ActionAssignments) != 1 {
		t.Fatalf("normalized = %+v", out)
	}

	// 默认全清空但动作未全部分工 → 拒绝
	ed = &cosApprovalCenterEdit{}
	if _, err := cosApprovalValidateEdit(cfg, ed); err == nil || !strings.Contains(err.Error(), "至少保留一个默认审批人") {
		t.Fatalf("empty default err = %v", err)
	}
	// 默认全清空但所有动作都有分工 → 允许
	ed.Assignments = []cosApprovalAssignment{
		{ActionKey: "shengbao.rule_settings", RoleName: "所有者", UserID: "U1"},
		{ActionKey: "shengbao.purge_objects", RoleName: "数据运维", UserID: "U2"},
	}
	if _, err := cosApprovalValidateEdit(cfg, ed); err != nil {
		t.Fatalf("covered all actions should pass: %v", err)
	}

	// 非法角色 / 成员 / 动作 / 空分工 / 重复 / 超长角色名
	ed = cosApprovalEditFromSettings(&cfg.Settings)
	ed.Roles = []string{"boss"}
	if _, err := cosApprovalValidateEdit(cfg, ed); err == nil || !strings.Contains(err.Error(), "默认审批角色不存在") {
		t.Fatalf("bad role err = %v", err)
	}
	ed = cosApprovalEditFromSettings(&cfg.Settings)
	ed.UserIDs = []string{"U9"}
	if _, err := cosApprovalValidateEdit(cfg, ed); err == nil || !strings.Contains(err.Error(), "默认审批成员") {
		t.Fatalf("bad user err = %v", err)
	}
	ed = cosApprovalEditFromSettings(&cfg.Settings)
	ed.Assignments = []cosApprovalAssignment{{ActionKey: "nope", RoleName: "x", UserID: "U1"}}
	if _, err := cosApprovalValidateEdit(cfg, ed); err == nil || !strings.Contains(err.Error(), "审批动作不存在") {
		t.Fatalf("bad action err = %v", err)
	}
	ed.Assignments = []cosApprovalAssignment{{ActionKey: "shengbao.rule_settings", RoleName: "", UserID: "U1"}}
	if _, err := cosApprovalValidateEdit(cfg, ed); err == nil || !strings.Contains(err.Error(), "缺少动作/角色名称/指定人") {
		t.Fatalf("empty role err = %v", err)
	}
	ed.Assignments = []cosApprovalAssignment{
		{ActionKey: "shengbao.rule_settings", RoleName: "所有者", UserID: "U1"},
		{ActionKey: "shengbao.rule_settings", RoleName: "所有者", UserID: "U1"},
	}
	if _, err := cosApprovalValidateEdit(cfg, ed); err == nil || !strings.Contains(err.Error(), "审批分工行重复") {
		t.Fatalf("dup assignment err = %v", err)
	}
	ed = cosApprovalEditFromSettings(&cfg.Settings)
	ed.Assignments = []cosApprovalAssignment{{ActionKey: "shengbao.rule_settings", RoleName: strings.Repeat("长", 41), UserID: "U1"}}
	if _, err := cosApprovalValidateEdit(cfg, ed); err == nil || !strings.Contains(err.Error(), "不能超过 40 字") {
		t.Fatalf("long role err = %v", err)
	}
}

func TestCosSaveApprovalPolicyPayloadAndErrors(t *testing.T) {
	var got map[string]any
	var gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"tenant_id":"TEN-X","can_manage":true,"updated_at":"2026-12-29T01:00:00Z",
			"roles":[{"value":"owner","label":"所有者"}],
			"members":[{"id":"U1","label":"盛包","email":"owner@cos.local","role":"owner","role_label":"所有者"}],
			"actions":[{"key":"shengbao.rule_settings","label":"规则参数变更","scope":"","why":"","execution_mode":"auto_apply_readback","execution_label":"","require_approval":true,"locked_required":true}],
			"settings":{"approver_roles":["owner"],"approver_user_ids":["U1"],
				"action_assignments":[{"action_key":"shengbao.rule_settings","role_name":"所有者","user_id":"U1"}]},
			"ok":true,"event_id":"EV-1","seq":3}`)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	body := cosApprovalPolicySettings{
		ApproverRoles:     []string{"owner"},
		ApproverUserIDs:   []string{"U1"},
		ActionAssignments: []cosApprovalAssignment{{ActionKey: "shengbao.rule_settings", RoleName: "所有者", UserID: "U1"}},
	}
	saved, err := c.cosSaveApprovalPolicyFor("TEN-X", body)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if gotMethod != "PUT" || gotPath != "/v1/tenants/TEN-X/approval-settings" {
		t.Fatalf("method/path = %s %s", gotMethod, gotPath)
	}
	if got["approver_roles"].([]any)[0] != "owner" || got["approver_user_ids"].([]any)[0] != "U1" {
		t.Fatalf("body = %v", got)
	}
	if len(got["action_assignments"].([]any)) != 1 {
		t.Fatalf("assignments = %v", got["action_assignments"])
	}
	if saved.CanManage != true || strings.Join(saved.Settings.ApproverRoles, ",") != "owner" ||
		len(saved.Settings.ActionAssignments) != 1 || saved.UpdatedAt != "2026-12-29T01:00:00Z" {
		t.Fatalf("saved = %+v", saved)
	}

	// owner-only 403
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"detail":"只有所有者可以修改审批设置。","title":"Owner required"}`)
	}))
	defer srv2.Close()
	c2 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	_, err = c2.cosSaveApprovalPolicyFor("TEN-X", body)
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !strings.Contains(he.Msg, "只有所有者") {
		t.Fatalf("403 err = %#v", err)
	}
	// 422 校验（如指定人非 owner/ops）
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(422)
		fmt.Fprint(w, `{"detail":"指定审批人必须是本租户 active 的 owner/ops 成员"}`)
	}))
	defer srv3.Close()
	c3 := &cosClient{base: srv3.URL, hc: srv3.Client()}
	_, err = c3.cosSaveApprovalPolicyFor("TEN-X", body)
	if !errors.As(err, &he) || he.Status != 422 || !strings.Contains(he.Msg, "owner/ops") {
		t.Fatalf("422 err = %#v", err)
	}
}

// 审批分工页写操作原生化后，不再出现旧控制台外跳。
func TestCosApprovalCenterHasNoConsoleJump(t *testing.T) {
	for _, fn := range []string{"cos_approval_center.go", "cos_approval_center_write.go"} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if strings.Contains(s, "OpenCosConsole") || strings.Contains(s, "控制台管理") {
			t.Errorf("%s still contains old-console jump", fn)
		}
	}
}
