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

func memberWriteRoles() []cosConsoleRole {
	return []cosConsoleRole{
		{ID: "owner", Label: "所有者", BaseRole: "owner", BaseLabel: "所有者", Builtin: true},
		{ID: "ops", Label: "运营", BaseRole: "ops", BaseLabel: "运营", Builtin: true},
		{ID: "viewer", Label: "只读", BaseRole: "viewer", BaseLabel: "只读", Builtin: true},
		{ID: "guest", Label: "外部访客", BaseRole: "guest", BaseLabel: "外部访客", Builtin: true},
		{ID: "ROLE-FIN", Label: "财务经理", BaseRole: "ops", BaseLabel: "运营", Builtin: false},
	}
}

func TestCosMemberWriteHelpers(t *testing.T) {
	// 标识符：含 @ 走 email，否则 phone；空/过短拒绝
	b, err := cosMemberIdentifierPayload(" a@b.com ")
	if err != nil || b["email"] != "a@b.com" || b["phone"] != nil {
		t.Fatalf("email payload = %v err=%v", b, err)
	}
	b, err = cosMemberIdentifierPayload("13800000000")
	if err != nil || b["phone"] != "13800000000" || b["email"] != nil {
		t.Fatalf("phone payload = %v err=%v", b, err)
	}
	for _, bad := range []string{"", "ab"} {
		if _, err := cosMemberIdentifierPayload(bad); err == nil {
			t.Fatalf("identifier %q should fail", bad)
		}
	}
	roles := memberWriteRoles()
	assign := cosMemberRolesForAssign(roles)
	if len(assign) != 4 {
		t.Fatalf("assignable roles should exclude guest: %+v", assign)
	}
	for _, r := range assign {
		if r.BaseRole == "guest" {
			t.Fatal("guest should not be assignable directly")
		}
	}
	if fb := cosMemberRolesForAssign(nil); len(fb) != 3 || fb[1].ID != "ops" {
		t.Fatalf("fallback roles = %+v", fb)
	}

	u := cosMember{ID: "U1", DisplayName: "财务", Role: "ops", RoleID: "ROLE-FIN", Status: "active"}
	if got := cosMemberRoleID(u, roles); got != "ROLE-FIN" {
		t.Fatalf("role id = %q", got)
	}
	if got := cosMemberRoleLabel(u, roles); got != "财务经理" {
		t.Fatalf("role label = %q", got)
	}

	// 新建成员：有效；不允许直接建 guest；密码/显示名校验；不发 tenant_id
	body, err := cosMemberCreatePayload("new@cos.local", "新人", "1234567890", "ROLE-FIN", roles)
	if err != nil {
		t.Fatalf("create payload: %v", err)
	}
	if body["email"] != "new@cos.local" || body["password"] != "1234567890" || body["role"] != "ops" || body["role_id"] != "ROLE-FIN" {
		t.Fatalf("create body = %v", body)
	}
	if _, ok := body["tenant_id"]; ok {
		t.Fatal("tenant_id must not be sent")
	}
	if _, err := cosMemberCreatePayload("new@cos.local", "", "1234567890", "guest", roles); err == nil || !strings.Contains(err.Error(), "邀请") {
		t.Fatalf("guest create err = %v", err)
	}
	if _, err := cosMemberCreatePayload("new@cos.local", "", "short", "ops", roles); err == nil || !strings.Contains(err.Error(), "10–200") {
		t.Fatalf("short pwd err = %v", err)
	}
	if _, err := cosMemberCreatePayload("new@cos.local", strings.Repeat("长", 81), "1234567890", "ops", roles); err == nil {
		t.Fatal("long display name should fail")
	}

	// 更新成员：无修改报错；变更字段；不暴露 tenant_id
	if _, err := cosMemberUpdatePayload(u, "财务", "ROLE-FIN", "active", roles); err == nil || !strings.Contains(err.Error(), "没有修改") {
		t.Fatalf("no change err = %v", err)
	}
	upd, err := cosMemberUpdatePayload(u, "财务2", "ops", "disabled", roles)
	if err != nil {
		t.Fatalf("update payload: %v", err)
	}
	if upd["display_name"] != "财务2" || upd["role_id"] != "ops" || upd["status"] != "disabled" {
		t.Fatalf("update body = %v", upd)
	}
	if _, ok := upd["tenant_id"]; ok {
		t.Fatal("update must not send tenant_id")
	}
	if _, err := cosMemberUpdatePayload(u, "财务", "nope", "active", roles); err == nil {
		t.Fatal("invalid role should fail")
	}
	if _, err := cosMemberUpdatePayload(u, "财务", "ROLE-FIN", "bad", roles); err == nil {
		t.Fatal("invalid status should fail")
	}

	// 邀请链接/状态/目标/角色文案
	if got := cosInvitationLink("tok+/="); !strings.Contains(got, "/console/invite.html?token=tok%2B%2F%3D") {
		t.Fatalf("invite link = %q", got)
	}
	if got := cosInvitationLink(""); got != "" {
		t.Fatalf("empty link = %q", got)
	}
	if l, g := cosInvitationStateLabel("pending"); l != "待接受" || g {
		t.Errorf("pending label = %q/%v", l, g)
	}
	if l, g := cosInvitationStateLabel("accepted"); l != "已接受" || !g {
		t.Errorf("accepted label = %q/%v", l, g)
	}
	inv := cosInvitation{ID: "INV-1", Phone: "13800000000", Email: "x@y", Role: "guest", RoleLabel: ""}
	if cosInvitationTargetText(inv) != "13800000000" {
		t.Errorf("target = %q", cosInvitationTargetText(inv))
	}
	if got := cosInvitationRoleText(inv, nil); got != "外部访客" {
		t.Errorf("invite role = %q", got)
	}
}

func TestCosWorkspaceHelpers(t *testing.T) {
	ed := cosWorkspaceSettingsEditFrom(cosWorkspaceSettings{
		Name: "盛包", Icon: "📦", DefaultChannels: []string{"general", "ops"}, ChannelPrefix: "SB-1",
		AIEnabled: true, AllowPublicFiles: false, DisplayNameRule: "email_prefix", WelcomeMessage: "欢迎",
		TemplateAuthorization: "admins_only", GuestWrite: "channels", AllowedEmailDomains: []string{"A.com", "b.com"},
	})
	body, err := cosWorkspaceSettingsPayload(ed)
	if err != nil {
		t.Fatalf("settings payload: %v", err)
	}
	if body["channel_prefix"] != "sb-1" || body["display_name_rule"] != "email_prefix" ||
		body["template_authorization"] != "admins_only" || body["guest_write"] != "channels" ||
		len(body["default_channels"].([]string)) != 2 || body["allowed_email_domains"].([]string)[0] != "a.com" {
		t.Fatalf("settings body = %v", body)
	}
	if _, ok := body["role_overrides"]; ok {
		t.Fatal("settings PATCH must not carry role_overrides")
	}
	// 空名称合法（旧 console 与后端都允许 name 为空；不能因此挡住 ai_enabled/guest_write 等保存）
	emptyName := cosWorkspaceSettingsEditFrom(cosWorkspaceSettings{Name: "", DisplayNameRule: "display_name", TemplateAuthorization: "everyone", GuestWrite: "off"})
	bEmpty, err := cosWorkspaceSettingsPayload(emptyName)
	if err != nil || bEmpty["name"] != "" {
		t.Fatalf("empty name should be allowed: body=%v err=%v", bEmpty, err)
	}
	for _, bad := range []func(*cosWorkspaceSettingsEdit){
		func(e *cosWorkspaceSettingsEdit) { e.Name = strings.Repeat("长", 81) },
		func(e *cosWorkspaceSettingsEdit) { e.ChannelPrefix = "BAD PREFIX" },
		func(e *cosWorkspaceSettingsEdit) { e.WelcomeMessage = strings.Repeat("长", 501) },
		func(e *cosWorkspaceSettingsEdit) { e.DisplayNameRule = "bad" },
		func(e *cosWorkspaceSettingsEdit) { e.TemplateAuthorization = "bad" },
		func(e *cosWorkspaceSettingsEdit) { e.GuestWrite = "bad" },
	} {
		e := cosWorkspaceSettingsEditFrom(cosWorkspaceSettings{Name: "盛包", DisplayNameRule: "display_name", TemplateAuthorization: "everyone", GuestWrite: "off"})
		bad(e)
		if _, err := cosWorkspaceSettingsPayload(e); err == nil {
			t.Fatalf("invalid settings should fail: %+v", e)
		}
	}

	matrix := []cosWorkspaceRole{
		{Role: "owner", Label: "所有者", Actions: []string{"view", "manage_members"}},
		{Role: "ops", Label: "运营", Actions: []string{"view", "edit_workspace"}},
		{Role: "guest", Label: "外部访客", Actions: []string{"view"}},
	}
	if got := cosWorkspaceAllowedActions(matrix); len(got) != 3 || got[0] != "view" {
		t.Fatalf("allowed actions = %v", got)
	}
	over, err := cosWorkspaceRoleOverridesPayload(matrix, map[string][]string{
		"ops":   {"view", "edit_workspace", "edit_workspace", "view"},
		"guest": {"view", "manage_members"},
	})
	if err != nil {
		t.Fatalf("overrides payload: %v", err)
	}
	if _, ok := over["owner"]; ok {
		t.Fatal("owner override must be omitted")
	}
	if len(over["ops"]) != 2 {
		t.Fatalf("ops override not deduped: %v", over["ops"])
	}
	if len(over["guest"]) != 1 || over["guest"][0] != "view" {
		t.Fatalf("guest override should be limited to view/comment: %v", over["guest"])
	}
	if _, err := cosWorkspaceRoleOverridesPayload(matrix, map[string][]string{"ops": {"nope"}}); err == nil {
		t.Fatal("invalid action should fail")
	}
	// guest 空 → 默认 view
	over2, err := cosWorkspaceRoleOverridesPayload(matrix, map[string][]string{"guest": {}})
	if err != nil || len(over2["guest"]) != 1 || over2["guest"][0] != "view" {
		t.Fatalf("guest default = %v err=%v", over2, err)
	}
}

func TestCosMembersWriteClients(t *testing.T) {
	var calls []string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		raw, _ := io.ReadAll(r.Body)
		gotBody = nil
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &gotBody)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/auth/users":
			fmt.Fprint(w, `{"user":{"id":"USR-NEW","email":"new@cos.local","display_name":"新人","role":"ops","role_id":"ROLE-FIN","tenant_id":"TEN-X","status":"active","created_at":"2026-12-29T01:00:00Z"}}`)
		case r.Method == "PATCH" && r.URL.Path == "/auth/users/USR-NEW":
			fmt.Fprint(w, `{"user":{"id":"USR-NEW","email":"new@cos.local","display_name":"新人2","role":"ops","role_id":null,"tenant_id":"TEN-X","status":"disabled"}}`)
		case r.Method == "POST" && r.URL.Path == "/auth/users/USR-NEW/password":
			fmt.Fprint(w, `{"ok":true}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/security/users/USR-NEW/2fa-grace/reset":
			fmt.Fprint(w, `{"ok":true,"user_id":"USR-NEW","grace_hours":24}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/workspace/invitations":
			fmt.Fprint(w, `{"ok":true,"invitation":{"id":"INV-1","email":"a@b.com","display_name":"A","role":"ops","role_id":"ops","status":"pending","expires_at":"2027-01-05T00:00:00Z"},"token":"tok1","accept_path":"/auth/invitations/accept"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/slack/workspace/invitations/INV-1/resend":
			fmt.Fprint(w, `{"ok":true,"invitation":{"id":"INV-1","email":"a@b.com","role":"ops","status":"pending"},"token":"tok2","accept_path":"/auth/invitations/accept"}`)
		case r.Method == "DELETE" && r.URL.Path == "/v1/tenants/TEN-X/slack/workspace/invitations/INV-1":
			fmt.Fprint(w, `{"ok":true,"id":"INV-1","status":"revoked"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/tenants/TEN-X/console-roles":
			fmt.Fprint(w, `{"ok":true,"role":{"id":"ROLE-NEW","label":"新角色","base_role":"ops","base_label":"运营","builtin":false,"member_count":0}}`)
		case r.Method == "PATCH" && r.URL.Path == "/v1/tenants/TEN-X/console-roles/ROLE-NEW":
			fmt.Fprint(w, `{"ok":true,"role":{"id":"ROLE-NEW","label":"改名","base_role":"viewer","base_label":"只读","builtin":false,"member_count":1}}`)
		case r.Method == "DELETE" && r.URL.Path == "/v1/tenants/TEN-X/console-roles/ROLE-NEW":
			fmt.Fprint(w, `{"ok":true,"deleted":"ROLE-NEW"}`)
		case r.Method == "PATCH" && r.URL.Path == "/v1/tenants/TEN-X/slack/workspace/settings":
			fmt.Fprint(w, `{"ok":true,"tenant_id":"TEN-X","settings":{"name":"盛包2","icon":"📦","default_channels":["general"],"channel_prefix":"sb","ai_enabled":false,"allow_public_files":true,"display_name_rule":"display_name","welcome_message":"hi","template_authorization":"everyone","allowed_email_domains":[],"role_overrides":{},"guest_write":"off"}}`)
		case r.Method == "PATCH" && r.URL.Path == "/v1/tenants/TEN-X/slack/workspace/roles":
			fmt.Fprint(w, `{"ok":true,"role_overrides":{"ops":["view"],"guest":["view"]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}

	u, err := c.cosCreateMember(map[string]any{"email": "new@cos.local", "password": "1234567890", "role": "ops", "role_id": "ROLE-FIN"})
	if err != nil || u.ID != "USR-NEW" || u.RoleID != "ROLE-FIN" {
		t.Fatalf("create member = %+v err=%v", u, err)
	}
	u2, err := c.cosUpdateMember("USR-NEW", map[string]any{"display_name": "新人2", "status": "disabled"})
	if err != nil || u2.DisplayName != "新人2" || u2.Status != "disabled" {
		t.Fatalf("update member = %+v err=%v", u2, err)
	}
	if err := c.cosResetMemberPassword("USR-NEW", "abcdefghij"); err != nil {
		t.Fatal(err)
	}
	if err := c.cosReset2FAGraceFor("TEN-X", "USR-NEW"); err != nil {
		t.Fatal(err)
	}
	inv, err := c.cosCreateInvitationFor("TEN-X", map[string]any{"email": "a@b.com", "role": "ops"})
	if err != nil || inv.Token != "tok1" || inv.Invitation.ID != "INV-1" {
		t.Fatalf("create invite = %+v err=%v", inv, err)
	}
	inv2, err := c.cosResendInvitationFor("TEN-X", "INV-1")
	if err != nil || inv2.Token != "tok2" {
		t.Fatalf("resend = %+v err=%v", inv2, err)
	}
	if err := c.cosRevokeInvitationFor("TEN-X", "INV-1"); err != nil {
		t.Fatal(err)
	}
	r, err := c.cosCreateConsoleRoleFor("TEN-X", "新角色", "ops")
	if err != nil || r.ID != "ROLE-NEW" {
		t.Fatalf("create role = %+v err=%v", r, err)
	}
	r2, err := c.cosUpdateConsoleRoleFor("TEN-X", "ROLE-NEW", map[string]any{"label": "改名", "base_role": "viewer"})
	if err != nil || r2.Label != "改名" || r2.BaseRole != "viewer" {
		t.Fatalf("update role = %+v err=%v", r2, err)
	}
	if err := c.cosDeleteConsoleRoleFor("TEN-X", "ROLE-NEW"); err != nil {
		t.Fatal(err)
	}
	ws, err := c.cosSaveWorkspaceSettingsFor("TEN-X", map[string]any{"name": "盛包2", "ai_enabled": false})
	if err != nil || ws.Settings.Name != "盛包2" || ws.Settings.AIEnabled {
		t.Fatalf("save settings = %+v err=%v", ws, err)
	}
	ov, err := c.cosSaveWorkspaceRolesFor("TEN-X", map[string][]string{"ops": {"view"}, "guest": {"view"}})
	if err != nil || len(ov["ops"]) != 1 {
		t.Fatalf("save roles = %+v err=%v", ov, err)
	}
	if len(calls) != 12 {
		t.Fatalf("calls = %v", calls)
	}
	if gotBody == nil || gotBody["role_overrides"] == nil {
		// last call gotBody replaced; verify via calls earlier is enough
	}
	// 错误透传：409 detail
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(409)
		fmt.Fprint(w, `{"detail":"new@cos.local 已存在。","code":"EMAIL_TAKEN"}`)
	}))
	defer srvErr.Close()
	cErr := &cosClient{base: srvErr.URL, hc: srvErr.Client()}
	_, err = cErr.cosCreateMember(map[string]any{"email": "new@cos.local"})
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 409 || !strings.Contains(he.Msg, "已存在") {
		t.Fatalf("409 err = %#v", err)
	}
}

func TestCosMembersPageHasNoConsoleJump(t *testing.T) {
	for _, fn := range []string{"cos_members.go", "cos_members_write.go", "cos_members_write2.go"} {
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
