package app

// 成员/邀请原生写（2026-12-29 P0-③）：
//  - 成员：POST /auth/users、PATCH /auth/users/{id}、POST /auth/users/{id}/password（owner）
//  - 2FA 宽限重置：POST /v1/tenants/{t}/slack/security/users/{id}/2fa-grace/reset（owner/ops）
//  - 邀请：GET/POST /v1/tenants/{t}/slack/workspace/invitations、
//          DELETE /{id}、POST /{id}/resend（owner/ops）
// token 只在响应里出现一次，原生页展示完整链接 /console/invite.html?token=... 供复制。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosInvitation struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	Phone       string `json:"phone"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	RoleID      string `json:"role_id"`
	RoleLabel   string `json:"role_label"`
	Status      string `json:"status"`
	IsExternal  bool   `json:"is_external"`
	CreatedAt   string `json:"created_at"`
	ExpiresAt   string `json:"expires_at"`
	AcceptedAt  string `json:"accepted_at"`
}

type cosInvitationsResp struct {
	Items []cosInvitation `json:"items"`
	Count int             `json:"count"`
}

type cosInvitationCreateResp struct {
	OK         bool          `json:"ok"`
	Invitation cosInvitation `json:"invitation"`
	Token      string        `json:"token"`
	AcceptPath string        `json:"accept_path"`
}

func (c *cosClient) cosMembersJSONCall(method, path string, body any, out any) error {
	var raw []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = b
	}
	resp, err := c.do(method, path, raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return cosRuleProposalError(resp.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return err
		}
	}
	return nil
}

func (c *cosClient) cosCreateMember(body map[string]any) (*cosMember, error) {
	var out struct {
		User cosMember `json:"user"`
	}
	if err := c.cosMembersJSONCall("POST", "/auth/users", body, &out); err != nil {
		return nil, err
	}
	return &out.User, nil
}

func (c *cosClient) cosUpdateMember(userID string, body map[string]any) (*cosMember, error) {
	var out struct {
		User cosMember `json:"user"`
	}
	if err := c.cosMembersJSONCall("PATCH", "/auth/users/"+url.PathEscape(userID), body, &out); err != nil {
		return nil, err
	}
	return &out.User, nil
}

func (c *cosClient) cosResetMemberPassword(userID, password string) error {
	return c.cosMembersJSONCall("POST", "/auth/users/"+url.PathEscape(userID)+"/password", map[string]any{
		"password": password,
	}, nil)
}

func (c *cosClient) cosReset2FAGraceFor(tenant, userID string) error {
	return c.cosMembersJSONCall("POST", "/v1/tenants/"+url.PathEscape(tenant)+"/slack/security/users/"+url.PathEscape(userID)+"/2fa-grace/reset", map[string]any{}, nil)
}

func (c *cosClient) cosCreateInvitationFor(tenant string, body map[string]any) (*cosInvitationCreateResp, error) {
	var out cosInvitationCreateResp
	if err := c.cosMembersJSONCall("POST", "/v1/tenants/"+url.PathEscape(tenant)+"/slack/workspace/invitations", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosResendInvitationFor(tenant, invID string) (*cosInvitationCreateResp, error) {
	var out cosInvitationCreateResp
	if err := c.cosMembersJSONCall("POST", "/v1/tenants/"+url.PathEscape(tenant)+"/slack/workspace/invitations/"+url.PathEscape(invID)+"/resend", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosRevokeInvitationFor(tenant, invID string) error {
	return c.cosMembersJSONCall("DELETE", "/v1/tenants/"+url.PathEscape(tenant)+"/slack/workspace/invitations/"+url.PathEscape(invID), nil, nil)
}

// ---- 纯函数（测试靶）----

func cosIsOwner(s *cosPanel) bool {
	return s != nil && s.client != nil && strings.EqualFold(strings.TrimSpace(s.client.role), "owner")
}

// cosMemberIdentifierPayload 邮箱（含 @）放 email，否则当手机号放 phone（二选一）。
func cosMemberIdentifierPayload(identifier string) (map[string]any, error) {
	id := strings.TrimSpace(identifier)
	if id == "" {
		return nil, fmt.Errorf("请填写邮箱或手机号")
	}
	if len([]rune(id)) < 3 || len([]rune(id)) > 160 {
		return nil, fmt.Errorf("邮箱/手机号长度需 3–160 字符")
	}
	if strings.Contains(id, "@") {
		return map[string]any{"email": id}, nil
	}
	return map[string]any{"phone": id}, nil
}

// cosMemberRolesForAssign console roles 列表里可分配的成员角色（owner/ops/viewer 基础权限；
// guest 基础角色需通过邀请外部访客，不允许直接建普通成员）。
func cosMemberRolesForAssign(roles []cosConsoleRole) []cosConsoleRole {
	out := make([]cosConsoleRole, 0, len(roles))
	for _, r := range roles {
		switch strings.TrimSpace(r.BaseRole) {
		case "owner", "ops", "viewer":
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		out = []cosConsoleRole{
			{ID: "owner", Label: "所有者", BaseRole: "owner", BaseLabel: "所有者", Builtin: true},
			{ID: "ops", Label: "运营", BaseRole: "ops", BaseLabel: "运营", Builtin: true},
			{ID: "viewer", Label: "只读", BaseRole: "viewer", BaseLabel: "只读", Builtin: true},
		}
	}
	return out
}

func cosFindConsoleRole(roles []cosConsoleRole, id string) (cosConsoleRole, bool) {
	id = strings.TrimSpace(id)
	for _, r := range roles {
		if strings.TrimSpace(r.ID) == id {
			return r, true
		}
	}
	return cosConsoleRole{}, false
}

// cosMemberRoleID 当前成员对应的可选角色 id（自定义 role_id 优先，否则基础角色）。
func cosMemberRoleID(u cosMember, roles []cosConsoleRole) string {
	if rid := strings.TrimSpace(u.RoleID); rid != "" {
		if _, ok := cosFindConsoleRole(roles, rid); ok {
			return rid
		}
	}
	return strings.TrimSpace(u.Role)
}

func cosMemberRoleLabel(u cosMember, roles []cosConsoleRole) string {
	if rid := cosMemberRoleID(u, roles); rid != "" {
		if r, ok := cosFindConsoleRole(roles, rid); ok {
			label := strings.TrimSpace(r.Label)
			if label != "" {
				return label
			}
		}
	}
	return strings.TrimSpace(u.Role)
}

// cosMemberUpdatePayload 只发变更字段；不暴露 tenant_id（防越权改租户）。
func cosMemberUpdatePayload(u cosMember, displayName, roleID, status string, roles []cosConsoleRole) (map[string]any, error) {
	body := map[string]any{}
	dn := strings.TrimSpace(displayName)
	if len([]rune(dn)) > 80 {
		return nil, fmt.Errorf("显示名不能超过 80 字")
	}
	if dn != strings.TrimSpace(u.DisplayName) {
		body["display_name"] = dn
	}
	rid := strings.TrimSpace(roleID)
	if rid == "" {
		return nil, fmt.Errorf("请选择角色")
	}
	if _, ok := cosFindConsoleRole(roles, rid); !ok {
		return nil, fmt.Errorf("角色不存在：%s", rid)
	}
	if rid != cosMemberRoleID(u, roles) {
		body["role_id"] = rid
	}
	st := strings.TrimSpace(status)
	if st != "active" && st != "disabled" {
		return nil, fmt.Errorf("状态只能是 active 或 disabled")
	}
	if st != strings.TrimSpace(u.Status) {
		body["status"] = st
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("没有修改内容")
	}
	return body, nil
}

func cosMemberCreatePayload(identifier, displayName, password, roleID string, roles []cosConsoleRole) (map[string]any, error) {
	body, err := cosMemberIdentifierPayload(identifier)
	if err != nil {
		return nil, err
	}
	dn := strings.TrimSpace(displayName)
	if len([]rune(dn)) > 80 {
		return nil, fmt.Errorf("显示名不能超过 80 字")
	}
	if dn != "" {
		body["display_name"] = dn
	}
	if len([]rune(password)) < 10 || len([]rune(password)) > 200 {
		return nil, fmt.Errorf("初始密码需 10–200 位")
	}
	body["password"] = password
	rid := strings.TrimSpace(roleID)
	if rid == "" {
		rid = "ops"
	}
	r, ok := cosFindConsoleRole(roles, rid)
	if !ok {
		return nil, fmt.Errorf("角色不存在：%s", rid)
	}
	base := strings.TrimSpace(r.BaseRole)
	if base != "owner" && base != "ops" && base != "viewer" {
		return nil, fmt.Errorf("该角色需通过「邀请成员」加入（外部访客/只读访客）")
	}
	body["role"] = base // 兼容 CreateUserIn 的 role 字段（role_id 非空时后端按角色表覆盖基础角色）
	body["role_id"] = r.ID
	return body, nil
}

func cosInvitationLink(token string) string {
	t := strings.TrimSpace(token)
	if t == "" {
		return ""
	}
	return strings.TrimRight(cosBaseURL(), "/") + "/console/invite.html?token=" + url.QueryEscape(t)
}

func cosInvitationStateLabel(status string) (label string, inkGreen bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "pending":
		return "待接受", false
	case "accepted":
		return "已接受", true
	case "revoked":
		return "已撤销", false
	case "expired":
		return "已过期", false
	default:
		return status, false
	}
}

func cosInvitationTargetText(inv cosInvitation) string {
	for _, v := range []string{inv.Phone, inv.Email, inv.DisplayName, inv.ID} {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return "—"
}

func cosInvitationRoleText(inv cosInvitation, roles []cosConsoleRole) string {
	if l := strings.TrimSpace(inv.RoleLabel); l != "" {
		return l
	}
	if rid := strings.TrimSpace(inv.RoleID); rid != "" {
		if r, ok := cosFindConsoleRole(roles, rid); ok {
			if l := strings.TrimSpace(r.Label); l != "" {
				return l
			}
		}
	}
	return cosRoleBaseLabel(inv.Role)
}

// ---- 状态 ----

type cosmembersWriteState struct {
	tab  string // members / invites / roles / workspace
	note string
	// 系统角色 / 权限矩阵
	roleLabel       string
	roleBase        string
	roleAddConfirm  bool
	roleEditID      string
	roleEditLabel   string
	roleEditBase    string
	roleEditConfirm string
	roleDelConfirm  string
	roleErr         string
	roleNote        string
	roleOverrides   map[string][]string
	// 工作区设置
	settingsEdit *cosWorkspaceSettingsEdit
	settingsErr  string
	// 新增成员
	addOpen   bool
	addIdent  string
	addName   string
	addPwd    string
	addRoleID string
	// 成员编辑
	openUserID string
	userName   string
	userRoleID string
	userStatus string
	userPwd    string
	userErr    string
	userNote   string
	confirm2FA string // 二次确认 2FA 宽限重置的 user id
	// 邀请
	invIdent    string
	invName     string
	invRoleID   string
	invExternal bool
	invChannels string
	invHours    string
	invErr      string
	invNote     string
	invLink     string
	invConfirm  string // 二次确认撤销的邀请 id
}

func cosmembersWriteGet() *cosmembersWriteState {
	st := cosmembersGetState()
	if st.ws == nil {
		st.ws = &cosmembersWriteState{tab: "members", addRoleID: "ops", invRoleID: "ops", invHours: "168"}
	}
	if st.ws.tab == "" {
		st.ws.tab = "members"
	}
	if st.ws.invHours == "" {
		st.ws.invHours = "168"
	}
	return st.ws
}

func (st *cosmembersWriteState) openMember(u cosMember, roles []cosConsoleRole) {
	st.openUserID = u.ID
	st.userName = strings.TrimSpace(u.DisplayName)
	if st.userName == "" {
		st.userName = strings.TrimSpace(u.Name)
	}
	st.userRoleID = cosMemberRoleID(u, roles)
	st.userStatus = strings.TrimSpace(u.Status)
	if st.userStatus == "" {
		st.userStatus = "active"
	}
	st.userPwd, st.userErr, st.userNote = "", "", ""
}

func (a *App) cosMemberAddSubmit(s *cosPanel) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	d := st.data
	if d == nil || d.Console == nil {
		ws.note = "角色列表尚未加载，暂不能新增成员"
		return
	}
	roles := cosMemberRolesForAssign(d.Console.Roles)
	body, err := cosMemberCreatePayload(ws.addIdent, ws.addName, ws.addPwd, ws.addRoleID, roles)
	if err != nil {
		ws.note = "新增成员失败：" + err.Error()
		return
	}
	cur, _ := s.client.tenantInfo()
	ws.note = ""
	go func() {
		u, err := s.client.cosCreateMember(body)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				ws.note = "新增成员失败：" + err.Error()
				return
			}
			if st.data != nil && st.data.Users != nil && u != nil {
				st.data.Users.Users = append(st.data.Users.Users, *u)
			} else if st.data != nil && u != nil {
				st.data.Users = &cosMembersResp{Users: []cosMember{*u}}
			}
			ws.note = "已新增成员 " + cosMemberDisplayName(*u) + "（" + orDash(u.Email) + "）"
			ws.addIdent, ws.addName, ws.addPwd, ws.addOpen = "", "", "", false
		})
	}()
}

func (a *App) cosMemberSave(s *cosPanel, u cosMember) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	roles := []cosConsoleRole{}
	if st.data != nil && st.data.Console != nil {
		roles = cosMemberRolesForAssign(st.data.Console.Roles)
	}
	body, err := cosMemberUpdatePayload(u, ws.userName, ws.userRoleID, ws.userStatus, roles)
	if err != nil {
		ws.userErr, ws.userNote = err.Error(), ""
		return
	}
	cur, _ := s.client.tenantInfo()
	ws.userErr, ws.userNote = "", ""
	go func() {
		updated, err := s.client.cosUpdateMember(u.ID, body)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				ws.userErr = "保存成员失败：" + err.Error()
				return
			}
			if updated != nil && st.data != nil && st.data.Users != nil {
				for i := range st.data.Users.Users {
					if st.data.Users.Users[i].ID == updated.ID {
						st.data.Users.Users[i] = *updated
						break
					}
				}
			}
			ws.note = "已保存成员 " + cosMemberDisplayName(u)
			ws.userNote = "已保存"
			ws.userErr = ""
		})
	}()
}

func (a *App) cosMemberResetPassword(s *cosPanel, u cosMember) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	pw := ws.userPwd
	if len([]rune(pw)) < 10 || len([]rune(pw)) > 200 {
		ws.userErr, ws.userNote = "新密码需 10–200 位", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	ws.userErr, ws.userNote = "", ""
	go func() {
		err := s.client.cosResetMemberPassword(u.ID, pw)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				ws.userErr = "重置密码失败：" + err.Error()
				return
			}
			ws.userPwd = ""
			ws.userErr = ""
			ws.userNote = "已重置 " + cosMemberDisplayName(u) + " 的密码"
		})
	}()
}

func (a *App) cosMemberReset2FA(s *cosPanel, u cosMember) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	cur, _ := s.client.tenantInfo()
	go func() {
		err := s.client.cosReset2FAGraceFor(cur, u.ID)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			ws.confirm2FA = ""
			if err != nil {
				ws.userErr = "重置 2FA 宽限失败：" + err.Error()
				return
			}
			ws.userErr = ""
			ws.userNote = "已给 " + cosMemberDisplayName(u) + " 重置 24 小时 2FA 宽限（不改 2FA 启用状态）"
		})
	}()
}

func (a *App) cosInvitationCreateSubmit(s *cosPanel) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	roles := []cosConsoleRole{}
	if st.data != nil && st.data.Console != nil {
		roles = st.data.Console.Roles
	} else {
		roles = []cosConsoleRole{
			{ID: "owner", Label: "所有者", BaseRole: "owner", BaseLabel: "所有者", Builtin: true},
			{ID: "ops", Label: "运营", BaseRole: "ops", BaseLabel: "运营", Builtin: true},
			{ID: "viewer", Label: "只读", BaseRole: "viewer", BaseLabel: "只读", Builtin: true},
			{ID: "guest", Label: "外部访客", BaseRole: "guest", BaseLabel: "外部访客", Builtin: true},
		}
	}
	body, err := cosMemberIdentifierPayload(ws.invIdent)
	if err != nil {
		ws.invErr, ws.invNote = "创建邀请失败："+err.Error(), ""
		return
	}
	dn := strings.TrimSpace(ws.invName)
	if len([]rune(dn)) > 80 {
		ws.invErr, ws.invNote = "创建邀请失败：显示名不能超过 80 字", ""
		return
	}
	rid := strings.TrimSpace(ws.invRoleID)
	if rid == "" {
		rid = "ops"
	}
	r, ok := cosFindConsoleRole(roles, rid)
	if !ok {
		ws.invErr, ws.invNote = "创建邀请失败：角色不存在 "+rid, ""
		return
	}
	hours := 168
	if raw := strings.TrimSpace(ws.invHours); raw != "" {
		v, e := strconv.Atoi(raw)
		if e != nil || v < 1 || v > 720 {
			ws.invErr, ws.invNote = "创建邀请失败：有效期需为 1–720 小时", ""
			return
		}
		hours = v
	}
	body["display_name"] = dn
	base := strings.TrimSpace(r.BaseRole)
	if base == "" {
		base = rid
	}
	body["role"] = base
	body["role_id"] = r.ID
	body["is_external"] = ws.invExternal
	chans := make([]string, 0, 2)
	for _, c := range strings.Split(ws.invChannels, ",") {
		if s := strings.TrimSpace(c); s != "" {
			chans = append(chans, s)
		}
	}
	body["accessible_channels"] = chans
	body["expires_in_hours"] = hours
	cur, _ := s.client.tenantInfo()
	ws.invErr, ws.invNote = "", ""
	go func() {
		resp, err := s.client.cosCreateInvitationFor(cur, body)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				ws.invErr = "创建邀请失败：" + err.Error()
				return
			}
			if resp != nil && resp.Token != "" {
				ws.invLink = cosInvitationLink(resp.Token)
			}
			if st.data != nil {
				if st.data.Invitations == nil {
					st.data.Invitations = &cosInvitationsResp{}
				}
				st.data.Invitations.Items = append([]cosInvitation{resp.Invitation}, st.data.Invitations.Items...)
				st.data.Invitations.Count = len(st.data.Invitations.Items)
			}
			ws.invNote = "已创建邀请 " + resp.Invitation.ID + "：token 只显示一次，请立即复制下方链接发给对方。"
			ws.invErr = ""
			ws.invIdent, ws.invName, ws.invChannels = "", "", ""
		})
	}()
}

func (a *App) cosInvitationResend(s *cosPanel, inv cosInvitation) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	cur, _ := s.client.tenantInfo()
	ws.invErr, ws.invNote = "", ""
	go func() {
		resp, err := s.client.cosResendInvitationFor(cur, inv.ID)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				ws.invErr = "重发失败：" + err.Error()
				return
			}
			if resp != nil && resp.Token != "" {
				ws.invLink = cosInvitationLink(resp.Token)
			}
			if st.data != nil && st.data.Invitations != nil && resp != nil {
				for i := range st.data.Invitations.Items {
					if st.data.Invitations.Items[i].ID == inv.ID {
						st.data.Invitations.Items[i] = resp.Invitation
						break
					}
				}
			}
			ws.invNote = "已重发，旧链接立即失效；请复制新链接。"
			ws.invErr = ""
		})
	}()
}

func (a *App) cosInvitationRevoke(s *cosPanel, inv cosInvitation) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	cur, _ := s.client.tenantInfo()
	ws.invErr, ws.invNote = "", ""
	go func() {
		err := s.client.cosRevokeInvitationFor(cur, inv.ID)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			ws.invConfirm = ""
			if err != nil {
				ws.invErr = "撤销失败：" + err.Error()
				return
			}
			if st.data != nil && st.data.Invitations != nil {
				for i := range st.data.Invitations.Items {
					if st.data.Invitations.Items[i].ID == inv.ID {
						st.data.Invitations.Items[i].Status = "revoked"
						break
					}
				}
			}
			ws.invNote = "已撤销邀请 " + inv.ID
			ws.invErr = ""
		})
	}()
}

// ---- 视图 ----

func (a *App) cosMembersTabs(c *ui.Context, s *cosPanel, p *theme.Palette, includeAdmin bool) {
	if !includeAdmin {
		return
	}
	ws := cosmembersWriteGet()
	ui.Row(c).FillWidth().Shrink(0).Padding(0, 12, 6, 12).AlignItems(ui.Center).Gap(6).Children(func() {
		for _, tab := range []struct{ key, label string }{
			{"members", "成员"},
			{"invites", "邀请"},
			{"roles", "角色与权限"},
			{"workspace", "工作区设置"},
		} {
			tab := tab
			active := ws.tab == tab.key
			b := ui.ButtonBase(c.Key(s.key("members-tab-"+tab.key))).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label(tab.label)
			if active {
				b.Background(p.Primary.Alpha(0.12))
			}
			b.Children(func() {
				ink := p.MutedForeground
				if active {
					ink = p.Primary
				}
				ui.Text(c, tab.label).FontSize(textXs).TextColor(ink).MaxLines(1)
			})
			if b.Clicked() {
				ws.tab = tab.key
			}
		}
	})
}

func (a *App) cosMemberRowWrite(c *ui.Context, s *cosPanel, p *theme.Palette, u cosMember, roles []cosConsoleRole, owner, admin bool) {
	ws := cosmembersWriteGet()
	active := strings.EqualFold(strings.TrimSpace(u.Status), "active")
	ui.Column(c.Key("cos-member-"+u.ID)).FillWidth().Padding(8).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosMemberDisplayName(u)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if active {
				g2Badge(c, "启用", cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, "停用", p.MutedForeground, ui.Color{}, p.Border)
			}
			if roleText := cosMemberRoleLabel(u, roles); roleText != "" {
				g2Badge(c, roleText, p.MutedForeground, ui.Color{}, p.Border)
			}
			if admin && strings.EqualFold(u.Status, "active") {
				if ws.confirm2FA == u.ID {
					ui.Button(c, "确认重置").Key(s.key("member-2fa-confirm-" + u.ID)).Shrink(0).OnClick(func() {
						a.cosMemberReset2FA(s, u)
					})
					ui.Button(c, "取消").Key(s.key("member-2fa-cancel-" + u.ID)).Shrink(0).OnClick(func() {
						ws.confirm2FA = ""
					})
				} else {
					ui.Button(c, "2FA宽限").Key(s.key("member-2fa-" + u.ID)).Shrink(0).OnClick(func() {
						ws.confirm2FA = u.ID
					})
				}
			}
			if owner {
				ui.Button(c, map[bool]string{true: "收起", false: "管理"}[ws.openUserID == u.ID]).
					Key(s.key("member-open-" + u.ID)).Shrink(0).OnClick(func() {
					if ws.openUserID == u.ID {
						ws.openUserID = ""
						return
					}
					ws.openMember(u, roles)
				})
			}
		})
		meta := make([]string, 0, 2)
		if email := strings.TrimSpace(u.Email); email != "" {
			meta = append(meta, email)
		}
		if id := strings.TrimSpace(u.ID); id != "" {
			meta = append(meta, id)
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		}
		ui.Text(c, "最近登录 "+cosMemberLastLoginText(u.LastLoginAt)+" · 创建 "+orDash(cosalertsTime(strings.TrimSpace(u.CreatedAt)))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if admin && ws.confirm2FA == u.ID {
			ui.Text(c, "确认给 "+cosMemberDisplayName(u)+" 重置 24 小时 2FA 宽限？不改已有 2FA 启用状态。").
				FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
		}
		// 成员编辑（owner only）
		if owner && ws.openUserID == u.ID {
			ui.Column(c.Key("cos-member-edit-"+u.ID)).FillWidth().Padding(8).Margin(6, 0, 0, 0).
				Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "显示名").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
					ui.TextInput(c.Key(s.key("member-name-"+u.ID)), &ws.userName).Grow(1).MinWidth(0).Placeholder("显示名")
				})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, "角色").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
					curLabel := ws.userRoleID
					if r, ok := cosFindConsoleRole(roles, ws.userRoleID); ok {
						if l := strings.TrimSpace(r.Label); l != "" {
							curLabel = l
						}
					}
					ui.PopoverMenuButton(c, curLabel, func(m *ui.Menu) {
						for _, r := range roles {
							l := strings.TrimSpace(r.Label)
							if l == "" {
								l = r.ID
							}
							if b := strings.TrimSpace(r.BaseLabel); b != "" && b != l {
								l += "（基础：" + b + "）"
							}
							it := m.Item(l).Checked(ws.userRoleID == r.ID)
							if it.Chosen() {
								ws.userRoleID = r.ID
								ws.userErr, ws.userNote = "", ""
							}
						}
					})
				})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					ui.Text(c, "状态").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
					label := "启用"
					if ws.userStatus != "active" {
						label = "停用"
					}
					ui.PopoverMenuButton(c, label, func(m *ui.Menu) {
						it := m.Item("启用").Checked(ws.userStatus == "active")
						if it.Chosen() {
							ws.userStatus = "active"
						}
						it2 := m.Item("停用").Checked(ws.userStatus == "disabled")
						if it2.Chosen() {
							ws.userStatus = "disabled"
						}
					})
				})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
					ui.Button(c, "保存成员").Key(s.key("member-save-" + u.ID)).Shrink(0).OnClick(func() {
						a.cosMemberSave(s, u)
					})
					ui.Button(c, "取消").Key(s.key("member-cancel-" + u.ID)).Shrink(0).OnClick(func() {
						ws.openUserID = ""
						ws.userErr, ws.userNote = "", ""
					})
				})
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
					ui.Text(c, "重置密码").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
					ui.TextInput(c.Key(s.key("member-pwd-"+u.ID)), &ws.userPwd).Password().Grow(1).MinWidth(0).Placeholder("新密码（10–200 位）")
					ui.Button(c, "重置").Key(s.key("member-pwd-btn-" + u.ID)).Shrink(0).OnClick(func() {
						a.cosMemberResetPassword(s, u)
					})
				})
				if ws.userErr != "" {
					ui.Text(c, ws.userErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
				}
				if ws.userNote != "" {
					ui.Text(c, ws.userNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
				}
			})
		}
	})
}

func (a *App) cosMemberAddForm(c *ui.Context, s *cosPanel, p *theme.Palette, roles []cosConsoleRole) {
	ws := cosmembersWriteGet()
	if !ws.addOpen {
		return
	}
	ui.Column(c.Key("cos-member-add")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "新增成员（仅所有者；创建后即启用，密码 10–200 位）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "邮箱/手机号").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
			ui.TextInput(c.Key(s.key("member-add-ident")), &ws.addIdent).Grow(1).MinWidth(0).Placeholder("邮箱（含 @）或手机号（二选一）")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "显示名").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
			ui.TextInput(c.Key(s.key("member-add-name")), &ws.addName).Grow(1).MinWidth(0).Placeholder("显示名（可空）")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "初始密码").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
			ui.TextInput(c.Key(s.key("member-add-pwd")), &ws.addPwd).Grow(1).MinWidth(0).Placeholder("10–200 位")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "角色").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
			curLabel := ws.addRoleID
			if r, ok := cosFindConsoleRole(roles, ws.addRoleID); ok {
				if l := strings.TrimSpace(r.Label); l != "" {
					curLabel = l
				}
			}
			ui.PopoverMenuButton(c, curLabel, func(m *ui.Menu) {
				for _, r := range roles {
					l := strings.TrimSpace(r.Label)
					if l == "" {
						l = r.ID
					}
					if b := strings.TrimSpace(r.BaseLabel); b != "" && b != l {
						l += "（基础：" + b + "）"
					}
					it := m.Item(l).Checked(ws.addRoleID == r.ID)
					if it.Chosen() {
						ws.addRoleID = r.ID
					}
				}
			})
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
			ui.Button(c, "创建成员").Key(s.key("member-add-submit")).Shrink(0).OnClick(func() {
				a.cosMemberAddSubmit(s)
			})
			ui.Button(c, "取消").Key(s.key("member-add-cancel")).Shrink(0).OnClick(func() {
				ws.addOpen = false
				ws.addIdent, ws.addName, ws.addPwd, ws.note = "", "", "", ""
			})
		})
		if ws.note != "" {
			ui.Text(c, ws.note).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
		}
	})
}

func (a *App) cosInvitationTab(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosMembersData, roles []cosConsoleRole) {
	ws := cosmembersWriteGet()
	ui.Column(c.Key("cos-invites")).FillWidth().Children(func() {
		ui.Column(c.Key("cos-invite-create")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, "邀请成员（所有者/运营可用；生成一次性邀请链接，链接只显示一次）").FontSize(textXs).
				FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "邮箱/手机号").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
				ui.TextInput(c.Key(s.key("invite-ident")), &ws.invIdent).Grow(1).MinWidth(0).Placeholder("邮箱（含 @）或手机号（二选一）")
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "显示名").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
				ui.TextInput(c.Key(s.key("invite-name")), &ws.invName).Grow(1).MinWidth(0).Placeholder("显示名（可空）")
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "角色").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
				curLabel := ws.invRoleID
				if r, ok := cosFindConsoleRole(roles, ws.invRoleID); ok {
					if l := strings.TrimSpace(r.Label); l != "" {
						curLabel = l
					}
				}
				ui.PopoverMenuButton(c, curLabel, func(m *ui.Menu) {
					for _, r := range roles {
						l := strings.TrimSpace(r.Label)
						if l == "" {
							l = r.ID
						}
						if b := strings.TrimSpace(r.BaseLabel); b != "" && b != l {
							l += "（基础：" + b + "）"
						}
						it := m.Item(l).Checked(ws.invRoleID == r.ID)
						if it.Chosen() {
							ws.invRoleID = r.ID
						}
					}
				})
				if sCheckbox(c.Key(s.key("invite-external")), p, "外部访客", ws.invExternal, false) {
					ws.invExternal = !ws.invExternal
				}
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "可访问频道").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
				ui.TextInput(c.Key(s.key("invite-channels")), &ws.invChannels).Grow(1).MinWidth(0).Placeholder("可选，逗号分隔（仅外部访客需要）")
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, "有效期(小时)").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(76)
				ui.TextInput(c.Key(s.key("invite-hours")), &ws.invHours).Width(72).Placeholder("168")
				ui.Button(c, "生成邀请链接").Key(s.key("invite-create-btn")).Shrink(0).OnClick(func() {
					a.cosInvitationCreateSubmit(s)
				})
			})
			if ws.invErr != "" {
				ui.Text(c, ws.invErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
			}
			if ws.invNote != "" {
				ui.Text(c, ws.invNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
			}
			if ws.invLink != "" {
				ui.Text(c, "邀请链接（token 只显示一次，请立即复制发给对方）：").FontSize(textXs).
					TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
				ui.Text(c, ws.invLink).Selectable().FontSize(textXs).TextColor(p.Primary).Margin(2, 0, 0, 0).Wrap()
			}
		})
		// 邀请列表
		ui.Text(c, "邀请记录").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 4, 0)
		if d.InvitationsErr != "" {
			ui.Text(c, "邀请记录读取受限："+d.InvitationsErr).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0).Wrap()
			return
		}
		items := []cosInvitation{}
		if d.Invitations != nil {
			items = d.Invitations.Items
		}
		if len(items) == 0 {
			ui.Text(c, "暂无邀请记录。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
			return
		}
		for _, inv := range items {
			inv := inv
			label, green := cosInvitationStateLabel(inv.Status)
			ink := p.MutedForeground
			if green {
				ink = cosIndGreen(p)
			}
			ui.Column(c.Key("cos-invite-"+inv.ID)).FillWidth().Padding(8).Margin(0, 0, 5, 0).
				Radius(radiusSm).Border(1, p.Border).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, cosInvitationTargetText(inv)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
						Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					g2Badge(c, label, ink, ui.Color{}, p.Border)
					if cosInvitationRoleText(inv, roles) != "" {
						g2Badge(c, cosInvitationRoleText(inv, roles), p.MutedForeground, ui.Color{}, p.Border)
					}
				})
				meta := make([]string, 0, 3)
				if dn := strings.TrimSpace(inv.DisplayName); dn != "" {
					meta = append(meta, dn)
				}
				if inv.IsExternal {
					meta = append(meta, "外部访客")
				}
				if ts := strings.TrimSpace(inv.ExpiresAt); ts != "" {
					meta = append(meta, "到期 "+cosalertsTime(ts))
				}
				if len(meta) > 0 {
					ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
				if strings.EqualFold(inv.Status, "pending") {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
						ui.Button(c, "重发").Key(s.key("invite-resend-" + inv.ID)).Shrink(0).OnClick(func() {
							a.cosInvitationResend(s, inv)
						})
						if ws.invConfirm == inv.ID {
							ui.Button(c, "确认撤销").Key(s.key("invite-revoke-confirm-" + inv.ID)).Shrink(0).OnClick(func() {
								a.cosInvitationRevoke(s, inv)
							})
							ui.Button(c, "取消").Key(s.key("invite-revoke-cancel-" + inv.ID)).Shrink(0).OnClick(func() {
								ws.invConfirm = ""
							})
						} else {
							ui.Button(c, "撤销").Key(s.key("invite-revoke-" + inv.ID)).Shrink(0).OnClick(func() {
								ws.invConfirm = inv.ID
							})
						}
					})
				}
			})
		}
	})
}
