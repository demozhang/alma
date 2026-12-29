package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCosMembersDataForOwnerDecodesAndDropsSecrets(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/slack/workspace/roles":
			fmt.Fprint(w, `{"roles":[{"role":"owner","label":"所有者","actions":["view","edit_workspace","manage_security"]},
				{"role":"viewer","label":"只读成员","actions":["view"]}],"note":"登录门角色优先"}`)
		case "/v1/tenants/TEN-X/console-roles":
			fmt.Fprint(w, `{"roles":[{"id":"owner","label":"所有者","base_role":"owner","base_label":"所有者","builtin":true,"member_count":1},
				{"id":"ROLE-SALES","label":"销售经理","base_role":"viewer","base_label":"只读","builtin":false,"member_count":2}],
				"base_roles":[{"value":"owner","label":"所有者"},{"value":"viewer","label":"只读"}]}`)
		case "/auth/users":
			fmt.Fprint(w, `{"users":[{"id":"USR-1","email":"owner@cos.local","display_name":"老板","role":"owner","role_id":null,
				"tenant_id":"TEN-X","status":"active","last_login_at":"2026-12-28T17:17:47Z","created_at":"2026-12-24T09:02:58Z","password_hash":"SECRET-HASH"},
				{"id":"USR-2","email":"sales@cos.local","display_name":"销售","role":"viewer","role_id":"ROLE-SALES",
				"tenant_id":"TEN-X","status":"disabled","last_login_at":null,"created_at":"2026-12-25T01:02:03Z","totp_secret":"SECRET-2FA"},
				{"id":"USR-OTHER","email":"other@cos.local","display_name":"别家","role":"owner",
				"tenant_id":"TEN-OTHER","status":"active","last_login_at":null,"created_at":"2026-12-25T01:02:03Z"}]}`)
		case "/v1/tenants/TEN-X/slack/workspace/invitations":
			fmt.Fprint(w, `{"items":[],"count":0}`)
		case "/v1/tenants/TEN-X/slack/workspace/settings":
			fmt.Fprint(w, `{"tenant_id":"TEN-X","settings":{"name":"盛包","icon":"📦","default_channels":["general"],"channel_prefix":"sb","ai_enabled":true,"allow_public_files":false,"display_name_rule":"display_name","welcome_message":"欢迎","template_authorization":"everyone","allowed_email_domains":[],"role_overrides":{},"guest_write":"off"},"updated_at":"2026-12-28T00:00:00Z"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosMembersDataFor("TEN-X", true)
	if err != nil {
		t.Fatalf("cosMembersDataFor: %v", err)
	}
	if len(seen) != 5 {
		t.Fatalf("seen paths = %v", seen)
	}
	if d.Settings == nil || d.Settings.Settings.Name != "盛包" || d.Settings.Settings.GuestWrite != "off" {
		t.Fatalf("settings decode = %+v", d.Settings)
	}
	if d.Invitations == nil || d.Invitations.Count != 0 {
		t.Fatalf("invitations decode = %+v", d.Invitations)
	}
	if d.Matrix == nil || len(d.Matrix.Roles) != 2 || d.Matrix.Note != "登录门角色优先" {
		t.Fatalf("matrix = %+v", d.Matrix)
	}
	roles := cosMembersRoleMap(d.Console)
	if len(roles) != 2 || roles["ROLE-SALES"].Label != "销售经理" {
		t.Fatalf("console roles = %+v", d.Console)
	}
	if d.Users == nil || len(d.Users.Users) != 2 || d.UsersErr != "" || d.ConsoleErr != "" {
		t.Fatalf("users = %+v err=%q", d.Users, d.UsersErr)
	}
	if out := fmt.Sprintf("%+v", d); strings.Contains(out, "SECRET-HASH") || strings.Contains(out, "SECRET-2FA") {
		t.Fatalf("sensitive fields leaked into struct: %s", out[:200])
	}
	u1, u2 := d.Users.Users[0], d.Users.Users[1]
	if cosMemberDisplayName(u1) != "老板" || cosMemberRoleText(u1, roles) != "所有者" {
		t.Fatalf("u1 display/role = %q/%q", cosMemberDisplayName(u1), cosMemberRoleText(u1, roles))
	}
	if got := cosMemberRoleText(u2, roles); got != "销售经理（基础：只读）" {
		t.Fatalf("u2 role = %q", got)
	}
	if sl, active := cosMemberStatusBadge(u2.Status); sl != "停用" || active {
		t.Fatalf("u2 status = %q/%v", sl, active)
	}
	if got := cosMemberLastLoginText(u2.LastLoginAt); got != "从未登录" {
		t.Fatalf("u2 last login = %q", got)
	}
	// 未知 role_id 如实显示 ID + 基础角色，不猜名字。
	unknown := cosMember{RoleID: "ROLE-GONE", Role: "viewer"}
	if got := cosMemberRoleText(unknown, roles); !strings.Contains(got, "ROLE-GONE") || !strings.Contains(got, "只读") {
		t.Fatalf("unknown role = %q", got)
	}
}

func TestCosMembersViewerSkipsAdminEndpoints(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/tenants/TEN-X/slack/workspace/roles" {
			fmt.Fprint(w, `{"roles":[{"role":"viewer","label":"只读成员","actions":["view"]}]}`)
			return
		}
		http.Error(w, "should not be called for viewer", 500)
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosMembersDataFor("TEN-X", false)
	if err != nil {
		t.Fatalf("viewer should only need matrix: %v", err)
	}
	if !d.AdminSkipped || d.Users != nil || d.Console != nil || len(seen) != 1 {
		t.Fatalf("viewer data/seen = %+v / %v", d, seen)
	}
}

func TestCosMembersPartialAdmin403Degrades(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tenants/TEN-X/slack/workspace/roles":
			fmt.Fprint(w, `{"roles":[{"role":"ops","label":"运营","actions":["view","manage_workflows"]}]}`)
		case "/v1/tenants/TEN-X/console-roles":
			fmt.Fprint(w, `{"roles":[{"id":"ROLE-OPS","label":"运营经理","base_role":"ops","base_label":"运营","builtin":false,"member_count":2}]}`)
		case "/auth/users":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"detail":"viewer 看不到团队名单。"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &cosClient{base: srv.URL, hc: srv.Client()}
	d, err := c.cosMembersDataFor("TEN-X", true)
	if err != nil {
		t.Fatalf("partial 403 should not fail whole page: %v", err)
	}
	if d.Console == nil || d.Users != nil || !strings.Contains(d.UsersErr, "看不到团队名单") {
		t.Fatalf("partial data = %+v", d)
	}

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(404)
		fmt.Fprint(w, `{"detail":"tenant missing"}`)
	}))
	defer srv2.Close()
	c2 := &cosClient{base: srv2.URL, hc: srv2.Client()}
	_, err = c2.cosMembersDataFor("TEN-X", false)
	var he *cosHTTPError
	if !errors.As(err, &he) || he.Status != 404 || !strings.Contains(he.Msg, "tenant missing") {
		t.Fatalf("err = %#v", err)
	}
}

func TestCosMemberFormatters(t *testing.T) {
	if got := cosRoleActionLabel("manage_members"); got != "成员管理" {
		t.Errorf("action label = %q", got)
	}
	if got := cosRoleActionLabel("custom_action"); got != "custom_action" {
		t.Errorf("unknown action = %q", got)
	}
	if got := cosRoleActionsText(nil); got != "—" {
		t.Errorf("empty actions = %q", got)
	}
	if got := cosRoleActionsText([]string{"view", "edit_workspace"}); got != "查看、修改设置" {
		t.Errorf("actions = %q", got)
	}
	if got := cosRoleBaseLabel("owner"); got != "所有者" {
		t.Errorf("owner label = %q", got)
	}
	if got := cosRoleBaseLabel("guest"); got != "外部访客" {
		t.Errorf("guest label = %q", got)
	}
	if sl, active := cosMemberStatusBadge("active"); sl != "启用" || !active {
		t.Errorf("active badge = %q/%v", sl, active)
	}
	if sl, active := cosMemberStatusBadge(""); sl != "未知" || active {
		t.Errorf("empty badge = %q/%v", sl, active)
	}
}

func TestCosMembersNeverHiddenAsTenantCapability(t *testing.T) {
	cosAvailMu.Lock()
	prev, had := cosAvailByTenant["TEN-MEM-TEST"]
	cosAvailByTenant["TEN-MEM-TEST"] = &cosAvailEntry{hidden: map[string]bool{cosSecMembers: true, cosSecAlerts: true}}
	cosAvailMu.Unlock()
	defer func() {
		cosAvailMu.Lock()
		if had {
			cosAvailByTenant["TEN-MEM-TEST"] = prev
		} else {
			delete(cosAvailByTenant, "TEN-MEM-TEST")
		}
		cosAvailMu.Unlock()
	}()
	if cosSectionHiddenForMain("TEN-MEM-TEST", cosSecMembers) {
		t.Fatal("members section must never be hidden by tenant capability probe")
	}
	if !cosSectionHiddenForMain("TEN-MEM-TEST", cosSecAlerts) {
		t.Fatal("other sections should still honor hidden map")
	}
}
