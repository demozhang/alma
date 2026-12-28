package app

// 角色权限矩阵 + 工作区设置原生写（2026-12-29 P0-③ 收尾）：
//  - 系统角色（/console-roles）：新增/改名/改基础权限/删除（owner-only；内置不可改删）
//  - 工作区设置（PATCH /slack/workspace/settings，owner/ops）
//  - 权限矩阵（PATCH /slack/workspace/roles，owner-only；owner 固定，guest 仅 view/comment）

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosWorkspaceSettings struct {
	Name                  string              `json:"name"`
	Icon                  string              `json:"icon"`
	DefaultChannels       []string            `json:"default_channels"`
	ChannelPrefix         string              `json:"channel_prefix"`
	AIEnabled             bool                `json:"ai_enabled"`
	AllowPublicFiles      bool                `json:"allow_public_files"`
	DisplayNameRule       string              `json:"display_name_rule"`
	WelcomeMessage        string              `json:"welcome_message"`
	TemplateAuthorization string              `json:"template_authorization"`
	AllowedEmailDomains   []string            `json:"allowed_email_domains"`
	RoleOverrides         map[string][]string `json:"role_overrides"`
	GuestWrite            string              `json:"guest_write"`
}

type cosWorkspaceSettingsResp struct {
	TenantID  string               `json:"tenant_id"`
	Settings  cosWorkspaceSettings `json:"settings"`
	UpdatedAt string               `json:"updated_at"`
}

type cosWorkspaceSettingsEdit struct {
	Name                  string
	Icon                  string
	DefaultChannels       string
	ChannelPrefix         string
	DisplayNameRule       string
	WelcomeMessage        string
	TemplateAuthorization string
	GuestWrite            string
	AllowedEmailDomains   string
	AIEnabled             bool
	AllowPublicFiles      bool
	Confirm               bool
	Saving                bool
	Err                   string
	Note                  string
}

func cosWorkspaceSettingsEditFrom(s cosWorkspaceSettings) *cosWorkspaceSettingsEdit {
	return &cosWorkspaceSettingsEdit{
		Name:                  s.Name,
		Icon:                  s.Icon,
		DefaultChannels:       strings.Join(s.DefaultChannels, ", "),
		ChannelPrefix:         s.ChannelPrefix,
		DisplayNameRule:       s.DisplayNameRule,
		WelcomeMessage:        s.WelcomeMessage,
		TemplateAuthorization: s.TemplateAuthorization,
		GuestWrite:            s.GuestWrite,
		AllowedEmailDomains:   strings.Join(s.AllowedEmailDomains, ", "),
		AIEnabled:             s.AIEnabled,
		AllowPublicFiles:      s.AllowPublicFiles,
	}
}

var cosChannelPrefixRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,19}$`)

func cosSplitCSV(s string) []string {
	out := make([]string, 0, 4)
	for _, x := range strings.Split(s, ",") {
		if v := strings.TrimSpace(x); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// cosWorkspaceSettingsPayload 校验并生成 PATCH body（不发送 role_overrides，保留权限矩阵独立管理）。
func cosWorkspaceSettingsPayload(ed *cosWorkspaceSettingsEdit) (map[string]any, error) {
	if ed == nil {
		return nil, fmt.Errorf("工作区设置尚未加载")
	}
	name := strings.TrimSpace(ed.Name)
	if name == "" || len([]rune(name)) > 80 {
		return nil, fmt.Errorf("工作区名称必填且不超过 80 字")
	}
	icon := strings.TrimSpace(ed.Icon)
	if len([]rune(icon)) > 16 {
		return nil, fmt.Errorf("图标不能超过 16 字符")
	}
	prefix := strings.ToLower(strings.TrimSpace(ed.ChannelPrefix))
	if prefix != "" && !cosChannelPrefixRe.MatchString(prefix) {
		return nil, fmt.Errorf("频道前缀只能是小写字母/数字/连字符，1–20 位")
	}
	welcome := ed.WelcomeMessage
	if len([]rune(welcome)) > 500 {
		return nil, fmt.Errorf("欢迎消息不能超过 500 字")
	}
	dnRule := strings.TrimSpace(ed.DisplayNameRule)
	if dnRule == "" {
		dnRule = "display_name"
	}
	if dnRule != "display_name" && dnRule != "email_prefix" {
		return nil, fmt.Errorf("显示名规则只能是 display_name 或 email_prefix")
	}
	tplAuth := strings.TrimSpace(ed.TemplateAuthorization)
	if tplAuth == "" {
		tplAuth = "everyone"
	}
	if tplAuth != "everyone" && tplAuth != "admins_only" {
		return nil, fmt.Errorf("模板授权只能是 everyone 或 admins_only")
	}
	guestWrite := strings.TrimSpace(ed.GuestWrite)
	if guestWrite == "" {
		guestWrite = "off"
	}
	if guestWrite != "off" && guestWrite != "channels" {
		return nil, fmt.Errorf("外部访客发言只能是 off 或 channels")
	}
	domains := make([]string, 0, 4)
	for _, d := range cosSplitCSV(strings.ToLower(ed.AllowedEmailDomains)) {
		domains = append(domains, d)
	}
	return map[string]any{
		"name":                   name,
		"icon":                   icon,
		"default_channels":       cosSplitCSV(ed.DefaultChannels),
		"channel_prefix":         prefix,
		"ai_enabled":             ed.AIEnabled,
		"allow_public_files":     ed.AllowPublicFiles,
		"display_name_rule":      dnRule,
		"welcome_message":        welcome,
		"template_authorization": tplAuth,
		"allowed_email_domains":  domains,
		"guest_write":            guestWrite,
	}, nil
}

func cosWorkspaceActionLabel(action string) string {
	if s := cosRoleActionLabel(action); s != action {
		return s
	}
	switch strings.TrimSpace(action) {
	case "comment":
		return "评论"
	default:
		return action
	}
}

func cosWorkspaceAllowedActions(matrix []cosWorkspaceRole) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 10)
	for _, r := range matrix {
		for _, a := range r.Actions {
			a = strings.TrimSpace(a)
			if a != "" && !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	return out
}

func cosWorkspaceHasAction(list []string, a string) bool {
	a = strings.TrimSpace(a)
	for _, x := range list {
		if strings.TrimSpace(x) == a {
			return true
		}
	}
	return false
}

// cosWorkspaceRoleOverridesPayload 校验/规范化 PATCH /slack/workspace/roles 的 role_overrides。
func cosWorkspaceRoleOverridesPayload(matrix []cosWorkspaceRole, current map[string][]string) (map[string][]string, error) {
	allowed := map[string]bool{}
	for _, a := range cosWorkspaceAllowedActions(matrix) {
		allowed[a] = true
	}
	out := map[string][]string{}
	for _, r := range matrix {
		role := strings.TrimSpace(r.Role)
		if role == "" || role == "owner" {
			continue
		}
		acts := current[role]
		if acts == nil {
			acts = r.Actions
		}
		clean := make([]string, 0, len(acts))
		seen := map[string]bool{}
		for _, a := range acts {
			a = strings.TrimSpace(a)
			if a == "" || seen[a] {
				continue
			}
			if !allowed[a] {
				return nil, fmt.Errorf("权限不存在：%s（角色 %s）", a, role)
			}
			if role == "guest" && a != "view" && a != "comment" {
				continue // guest 只能 view/comment
			}
			seen[a] = true
			clean = append(clean, a)
		}
		if role == "guest" && len(clean) == 0 {
			clean = []string{"view"}
		}
		out[role] = clean
	}
	return out, nil
}

func cosWorkspaceRoleOverridesFrom(matrix []cosWorkspaceRole) map[string][]string {
	out := map[string][]string{}
	for _, r := range matrix {
		role := strings.TrimSpace(r.Role)
		if role == "" || role == "owner" {
			continue
		}
		out[role] = append([]string(nil), r.Actions...)
	}
	return out
}

// ---- 客户端 ----

func (c *cosClient) cosCreateConsoleRoleFor(tenant, label, baseRole string) (*cosConsoleRole, error) {
	var out struct {
		OK   bool           `json:"ok"`
		Role cosConsoleRole `json:"role"`
	}
	err := c.cosMembersJSONCall("POST", "/v1/tenants/"+url.PathEscape(tenant)+"/console-roles", map[string]any{
		"label": label, "base_role": baseRole,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out.Role, nil
}

func (c *cosClient) cosUpdateConsoleRoleFor(tenant, roleID string, body map[string]any) (*cosConsoleRole, error) {
	var out struct {
		OK   bool           `json:"ok"`
		Role cosConsoleRole `json:"role"`
	}
	err := c.cosMembersJSONCall("PATCH", "/v1/tenants/"+url.PathEscape(tenant)+"/console-roles/"+url.PathEscape(roleID), body, &out)
	if err != nil {
		return nil, err
	}
	return &out.Role, nil
}

func (c *cosClient) cosDeleteConsoleRoleFor(tenant, roleID string) error {
	return c.cosMembersJSONCall("DELETE", "/v1/tenants/"+url.PathEscape(tenant)+"/console-roles/"+url.PathEscape(roleID), nil, nil)
}

func (c *cosClient) cosSaveWorkspaceSettingsFor(tenant string, body map[string]any) (*cosWorkspaceSettingsResp, error) {
	var out cosWorkspaceSettingsResp
	if err := c.cosMembersJSONCall("PATCH", "/v1/tenants/"+url.PathEscape(tenant)+"/slack/workspace/settings", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *cosClient) cosSaveWorkspaceRolesFor(tenant string, overrides map[string][]string) (map[string][]string, error) {
	var out struct {
		OK            bool                `json:"ok"`
		RoleOverrides map[string][]string `json:"role_overrides"`
	}
	if err := c.cosMembersJSONCall("PATCH", "/v1/tenants/"+url.PathEscape(tenant)+"/slack/workspace/roles", map[string]any{
		"role_overrides": overrides,
	}, &out); err != nil {
		return nil, err
	}
	return out.RoleOverrides, nil
}

// ---- 动作 ----

func (a *App) cosConsoleRoleCreate(s *cosPanel) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	label := strings.TrimSpace(ws.roleLabel)
	if label == "" || len([]rune(label)) > 40 {
		ws.roleErr, ws.roleNote = "角色名称必填且不超过 40 字", ""
		return
	}
	base := strings.TrimSpace(ws.roleBase)
	if base == "" {
		base = "ops"
	}
	cur, _ := s.client.tenantInfo()
	ws.roleErr, ws.roleNote = "", ""
	go func() {
		r, err := s.client.cosCreateConsoleRoleFor(cur, label, base)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				ws.roleErr = "新增角色失败：" + err.Error()
				return
			}
			if st.data != nil {
				if st.data.Console == nil {
					st.data.Console = &cosConsoleRolesResp{}
				}
				st.data.Console.Roles = append(st.data.Console.Roles, *r)
			}
			ws.roleLabel, ws.roleErr, ws.roleNote = "", "", "已新增角色 "+r.Label
		})
	}()
}

func (a *App) cosConsoleRoleUpdate(s *cosPanel, r cosConsoleRole) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	label := strings.TrimSpace(ws.roleEditLabel)
	base := strings.TrimSpace(ws.roleEditBase)
	body := map[string]any{}
	if label == "" || len([]rune(label)) > 40 {
		ws.roleErr, ws.roleNote = "角色名称必填且不超过 40 字", ""
		return
	}
	if label != strings.TrimSpace(r.Label) {
		body["label"] = label
	}
	if base != "" && base != strings.TrimSpace(r.BaseRole) {
		body["base_role"] = base
	}
	if len(body) == 0 {
		ws.roleErr, ws.roleNote = "没有修改内容", ""
		return
	}
	cur, _ := s.client.tenantInfo()
	ws.roleErr, ws.roleNote = "", ""
	go func() {
		updated, err := s.client.cosUpdateConsoleRoleFor(cur, r.ID, body)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				ws.roleErr = "保存角色失败：" + err.Error()
				return
			}
			if st.data != nil && st.data.Console != nil {
				for i := range st.data.Console.Roles {
					if st.data.Console.Roles[i].ID == updated.ID {
						st.data.Console.Roles[i] = *updated
						break
					}
				}
			}
			ws.roleEditID, ws.roleErr, ws.roleNote = "", "", "已保存角色 "+updated.Label
		})
	}()
}

func (a *App) cosConsoleRoleDelete(s *cosPanel, r cosConsoleRole) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	cur, _ := s.client.tenantInfo()
	ws.roleErr, ws.roleNote = "", ""
	go func() {
		err := s.client.cosDeleteConsoleRoleFor(cur, r.ID)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			ws.roleDelConfirm = ""
			if err != nil {
				ws.roleErr = "删除角色失败：" + err.Error()
				return
			}
			if st.data != nil && st.data.Console != nil {
				kept := st.data.Console.Roles[:0]
				for _, x := range st.data.Console.Roles {
					if x.ID != r.ID {
						kept = append(kept, x)
					}
				}
				st.data.Console.Roles = kept
			}
			ws.roleEditID, ws.roleErr, ws.roleNote = "", "", "已删除角色 "+r.Label
		})
	}()
}

func (a *App) cosWorkspaceRolesSave(s *cosPanel) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	if st.data == nil || st.data.Matrix == nil {
		ws.roleErr, ws.roleNote = "权限矩阵尚未加载", ""
		return
	}
	payload, err := cosWorkspaceRoleOverridesPayload(st.data.Matrix.Roles, ws.roleOverrides)
	if err != nil {
		ws.roleErr, ws.roleNote = err.Error(), ""
		return
	}
	cur, _ := s.client.tenantInfo()
	ws.roleErr, ws.roleNote = "", ""
	go func() {
		saved, err := s.client.cosSaveWorkspaceRolesFor(cur, payload)
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			if st.tenant != cur {
				return
			}
			if err != nil {
				ws.roleErr = "保存权限矩阵失败：" + err.Error()
				return
			}
			if st.data != nil && st.data.Matrix != nil {
				for i := range st.data.Matrix.Roles {
					if acts, ok := saved[st.data.Matrix.Roles[i].Role]; ok {
						st.data.Matrix.Roles[i].Actions = append([]string(nil), acts...)
					}
				}
				ws.roleOverrides = cosWorkspaceRoleOverridesFrom(st.data.Matrix.Roles)
			}
			ws.roleErr, ws.roleNote = "", "已保存权限矩阵（owner-only，写审计）。"
		})
	}()
}

func (a *App) cosWorkspaceSettingsSave(s *cosPanel) {
	st := cosmembersGetState()
	ws := cosmembersWriteGet()
	ed := ws.settingsEdit
	if ed == nil {
		ws.settingsErr = "工作区设置尚未加载"
		return
	}
	if ed.Saving {
		return
	}
	payload, err := cosWorkspaceSettingsPayload(ed)
	if err != nil {
		ed.Err, ed.Note = err.Error(), ""
		return
	}
	cur, _ := s.client.tenantInfo()
	ed.Saving, ed.Err, ed.Note = true, "", ""
	go func() {
		saved, err := s.client.cosSaveWorkspaceSettingsFor(cur, payload)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { ed.Saving = false })
			return
		}
		a.cosMutateState(s, func() {
			ed.Saving = false
			if st.tenant != cur {
				return
			}
			if err != nil {
				ed.Err = "保存工作区设置失败：" + err.Error()
				return
			}
			if st.data != nil {
				st.data.Settings = saved
			}
			ws.settingsEdit = cosWorkspaceSettingsEditFrom(saved.Settings)
			ws.settingsEdit.Note = "已保存工作区设置；立即生效并写审计。"
			ws.settingsErr = ""
		})
	}()
}

// ---- 角色与权限视图 ----

func (a *App) cosRolesPermissionTab(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosMembersData, owner bool) {
	ws := cosmembersWriteGet()
	roles := []cosConsoleRole{}
	if d.Console != nil {
		roles = d.Console.Roles
	}
	matrix := map[string]cosWorkspaceRole{}
	if d.Matrix != nil {
		for _, m := range d.Matrix.Roles {
			matrix[strings.TrimSpace(m.Role)] = m
		}
	}
	if d.ConsoleErr != "" {
		ui.Text(c, "自定义角色清单读取受限："+d.ConsoleErr).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0).Wrap()
	}
	ui.Text(c, fmt.Sprintf("系统角色 · %d 个", len(roles))).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0)
	if owner {
		ui.Column(c.Key("cos-console-role-add")).FillWidth().Padding(8).Margin(0, 0, 8, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, "新增自定义角色（owner-only）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("role-add-label")), &ws.roleLabel).Grow(1).MinWidth(0).Placeholder("角色名称（1–40 字，如：财务经理）")
				baseLabel := cosRoleBaseLabel(ws.roleBase)
				if baseLabel == "" {
					baseLabel = "运营"
				}
				ui.PopoverMenuButton(c, "基础："+baseLabel, func(m *ui.Menu) {
					opts := []string{"owner", "ops", "viewer", "guest"}
					if d.Console != nil && len(d.Console.BaseRoles) > 0 {
						opts = opts[:0]
						for _, br := range d.Console.BaseRoles {
							opts = append(opts, br.Value)
						}
					}
					for _, v := range opts {
						it := m.Item(cosRoleBaseLabel(v)).Checked(ws.roleBase == v)
						if it.Chosen() {
							ws.roleBase = v
						}
					}
				})
				ui.Button(c, "新增角色").Key(s.key("role-add-btn")).Shrink(0).OnClick(func() {
					a.cosConsoleRoleCreate(s)
				})
			})
		})
	}
	for _, r := range roles {
		r := r
		baseLabel := r.BaseLabel
		if baseLabel == "" {
			baseLabel = cosRoleBaseLabel(r.BaseRole)
		}
		label := r.Label
		if label == "" {
			label = r.ID
		}
		acts := "—"
		if m, ok := matrix[strings.TrimSpace(r.BaseRole)]; ok {
			acts = cosRoleActionsText(m.Actions)
		}
		ui.Column(c.Key("cos-member-role-"+r.ID)).FillWidth().Padding(8).Margin(0, 0, 6, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if r.Builtin {
					g2Badge(c, "内置", p.MutedForeground, ui.Color{}, p.Border)
				} else {
					g2Badge(c, "自定义", p.Primary, ui.Color{}, p.Border)
				}
				g2Badge(c, fmt.Sprintf("%d 人", r.MemberCount), p.MutedForeground, ui.Color{}, p.Border)
				if owner && !r.Builtin {
					ui.Button(c, "编辑").Key(s.key("role-edit-" + r.ID)).Shrink(0).OnClick(func() {
						if ws.roleEditID == r.ID {
							ws.roleEditID = ""
							return
						}
						ws.roleEditID, ws.roleEditLabel, ws.roleEditBase = r.ID, r.Label, r.BaseRole
						ws.roleErr, ws.roleNote, ws.roleDelConfirm = "", "", ""
					})
				}
			})
			meta := []string{"角色ID " + r.ID}
			if baseLabel != "" {
				meta = append(meta, "基础权限："+baseLabel)
			}
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			ui.Text(c, "继承权限："+acts).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			if owner && !r.Builtin && ws.roleEditID == r.ID {
				ui.Column(c.Key("role-edit-form-"+r.ID)).FillWidth().Padding(8).Margin(5, 0, 0, 0).
					Radius(radiusSm).Border(1, p.Border).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, "名称").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(48)
						ui.TextInput(c.Key(s.key("role-edit-label-"+r.ID)), &ws.roleEditLabel).Grow(1).MinWidth(0).Placeholder("角色名称 1–40 字")
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
						ui.Text(c, "基础权限").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(48)
						ui.PopoverMenuButton(c, cosRoleBaseLabel(ws.roleEditBase), func(m *ui.Menu) {
							for _, v := range []string{"owner", "ops", "viewer", "guest"} {
								it := m.Item(cosRoleBaseLabel(v)).Checked(ws.roleEditBase == v)
								if it.Chosen() {
									ws.roleEditBase = v
								}
							}
						})
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 0, 0, 0).Children(func() {
						ui.Button(c, "保存角色").Key(s.key("role-edit-save-" + r.ID)).Shrink(0).OnClick(func() {
							a.cosConsoleRoleUpdate(s, r)
						})
						ui.Button(c, "取消").Key(s.key("role-edit-cancel-" + r.ID)).Shrink(0).OnClick(func() {
							ws.roleEditID = ""
							ws.roleErr, ws.roleNote = "", ""
						})
						if ws.roleDelConfirm == r.ID {
							ui.Button(c, "确认删除").Key(s.key("role-del-confirm-" + r.ID)).Shrink(0).OnClick(func() {
								a.cosConsoleRoleDelete(s, r)
							})
							ui.Button(c, "取消删除").Key(s.key("role-del-cancel-" + r.ID)).Shrink(0).OnClick(func() {
								ws.roleDelConfirm = ""
							})
						} else {
							ui.Button(c, "删除角色").Key(s.key("role-del-" + r.ID)).Shrink(0).OnClick(func() {
								ws.roleDelConfirm = r.ID
							})
						}
					})
					if ws.roleDelConfirm == r.ID {
						ui.Text(c, "确认删除角色 "+r.Label+"？有成员绑定时后端会拒绝；删除前需先把成员改到其他角色。").
							FontSize(textXs).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
					}
				})
			}
		})
	}
	// 工作区权限矩阵
	ui.Text(c, "工作区权限矩阵（owner-only 可改；owner 固定；guest 仅 view/comment）").FontSize(textXs).
		TextColor(p.MutedForeground).Margin(10, 0, 2, 0)
	if d.Matrix == nil {
		ui.Text(c, "权限矩阵尚未加载。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	allowed := cosWorkspaceAllowedActions(d.Matrix.Roles)
	if owner && ws.roleOverrides == nil {
		ws.roleOverrides = cosWorkspaceRoleOverridesFrom(d.Matrix.Roles)
	}
	for _, m := range d.Matrix.Roles {
		m := m
		role := strings.TrimSpace(m.Role)
		ui.Column(c.Key("cos-member-matrix-"+role)).FillWidth().Padding(8).Margin(0, 0, 6, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, strings.TrimSpace(m.Label+" · "+m.Role)).FontSize(textXs).FontWeight(600).
					TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
				if role == "owner" {
					g2Badge(c, "固定", p.MutedForeground, ui.Color{}, p.Border)
				}
			})
			if !owner || role == "owner" {
				ui.Text(c, "权限："+cosRoleActionsText(m.Actions)).FontSize(textXs).
					TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
				return
			}
			cur := ws.roleOverrides[role]
			if cur == nil {
				cur = m.Actions
			}
			ui.Row(c).FillWidth().Wrap().Gap(6).Margin(3, 0, 0, 0).Children(func() {
				for _, act := range allowed {
					act := act
					if role == "guest" && act != "view" && act != "comment" {
						continue
					}
					on := cosWorkspaceHasAction(cur, act)
					label := cosWorkspaceActionLabel(act)
					b := ui.ButtonBase(c.Key(s.key("matrix-"+role+"-"+act))).Shrink(0).Radius(999).
						Padding(3.25, 9.75).AlignItems(ui.Center).Label(label)
					if on {
						b.Background(p.Primary.Alpha(0.12))
					}
					b.Children(func() {
						ink := p.MutedForeground
						if on {
							ink = p.Primary
						}
						ui.Text(c, map[bool]string{true: "✓ " + label, false: label}[on]).FontSize(textXs).TextColor(ink).MaxLines(1)
					})
					if b.Clicked() {
						if on {
							if len(cur) > 1 || role != "guest" {
								next := make([]string, 0, len(cur))
								for _, x := range cur {
									if strings.TrimSpace(x) != act {
										next = append(next, x)
									}
								}
								ws.roleOverrides[role] = next
								ws.roleErr, ws.roleNote = "", ""
							}
						} else {
							ws.roleOverrides[role] = append(append([]string(nil), cur...), act)
							ws.roleErr, ws.roleNote = "", ""
						}
					}
				}
			})
		})
	}
	if owner {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(4, 0, 0, 0).Children(func() {
			ui.Text(c, "矩阵保存当前生效；可点重置回到已生效配置。").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			ui.Button(c, "重置").Key(s.key("matrix-reset")).Shrink(0).OnClick(func() {
				ws.roleOverrides = cosWorkspaceRoleOverridesFrom(d.Matrix.Roles)
				ws.roleErr, ws.roleNote = "", ""
			})
			ui.Button(c, "保存权限矩阵").Key(s.key("matrix-save")).Shrink(0).OnClick(func() {
				a.cosWorkspaceRolesSave(s)
			})
		})
	}
	if ws.roleErr != "" {
		ui.Text(c, ws.roleErr).FontSize(textXs).TextColor(p.Destructive).Margin(3, 0, 0, 0).Wrap()
	}
	if ws.roleNote != "" {
		ui.Text(c, ws.roleNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
	}
}

// ---- 工作区设置视图 ----

func (a *App) cosWorkspaceSettingsTab(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosMembersData, owner bool) {
	ws := cosmembersWriteGet()
	if d.SettingsErr != "" {
		ui.Text(c, "工作区设置读取失败："+d.SettingsErr).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0).Wrap()
		return
	}
	if d.Settings == nil {
		ui.Text(c, "工作区设置尚未加载。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	if ws.settingsEdit == nil {
		ws.settingsEdit = cosWorkspaceSettingsEditFrom(d.Settings.Settings)
	}
	ed := ws.settingsEdit
	ui.Column(c.Key("cos-workspace-settings")).FillWidth().Children(func() {
		ui.Text(c, "工作区设置（owner/ops 可保存；写审计）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		row := func(label string, fn func()) {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(96)
				fn()
			})
		}
		row("工作区名称", func() {
			ui.TextInput(c.Key(s.key("ws-name")), &ed.Name).Grow(1).MinWidth(0).Placeholder("≤80 字")
		})
		row("图标 emoji", func() {
			ui.TextInput(c.Key(s.key("ws-icon")), &ed.Icon).Grow(1).MinWidth(0).Placeholder("≤16 字符（可空）")
		})
		row("默认频道", func() {
			ui.TextInput(c.Key(s.key("ws-channels")), &ed.DefaultChannels).Grow(1).MinWidth(0).Placeholder("逗号分隔，如 general, ops")
		})
		row("频道前缀", func() {
			ui.TextInput(c.Key(s.key("ws-prefix")), &ed.ChannelPrefix).Grow(1).MinWidth(0).Placeholder("小写字母/数字/连字符，≤20（可空）")
		})
		row("显示名规则", func() {
			l := "使用成员填写的显示名"
			if ed.DisplayNameRule == "email_prefix" {
				l = "使用邮箱 @ 前缀"
			}
			ui.PopoverMenuButton(c, l, func(m *ui.Menu) {
				it := m.Item("使用成员填写的显示名").Checked(ed.DisplayNameRule != "email_prefix")
				if it.Chosen() {
					ed.DisplayNameRule = "display_name"
				}
				it2 := m.Item("使用邮箱 @ 前缀").Checked(ed.DisplayNameRule == "email_prefix")
				if it2.Chosen() {
					ed.DisplayNameRule = "email_prefix"
				}
			})
		})
		row("欢迎消息", func() {
			ui.TextInput(c.Key(s.key("ws-welcome")), &ed.WelcomeMessage).Grow(1).MinWidth(0).Placeholder("≤500 字（可空）")
		})
		row("模板授权", func() {
			l := "所有成员可使用模板"
			if ed.TemplateAuthorization == "admins_only" {
				l = "仅 owner/ops 可使用模板"
			}
			ui.PopoverMenuButton(c, l, func(m *ui.Menu) {
				it := m.Item("所有成员可使用模板").Checked(ed.TemplateAuthorization != "admins_only")
				if it.Chosen() {
					ed.TemplateAuthorization = "everyone"
				}
				it2 := m.Item("仅 owner/ops 可使用模板").Checked(ed.TemplateAuthorization == "admins_only")
				if it2.Chosen() {
					ed.TemplateAuthorization = "admins_only"
				}
			})
		})
		row("外部访客发言", func() {
			l := "禁止（默认，guest 只读）"
			if ed.GuestWrite == "channels" {
				l = "允许在被授权频道发言"
			}
			ui.PopoverMenuButton(c, l, func(m *ui.Menu) {
				it := m.Item("禁止（默认，guest 只读）").Checked(ed.GuestWrite != "channels")
				if it.Chosen() {
					ed.GuestWrite = "off"
				}
				it2 := m.Item("允许在被授权频道发言").Checked(ed.GuestWrite == "channels")
				if it2.Chosen() {
					ed.GuestWrite = "channels"
				}
			})
		})
		row("允许邮箱域名", func() {
			ui.TextInput(c.Key(s.key("ws-domains")), &ed.AllowedEmailDomains).Grow(1).MinWidth(0).Placeholder("逗号分隔（可空）")
		})
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(8).Children(func() {
			if sCheckbox(c.Key(s.key("ws-ai")), p, "启用 AI 聊天/工具入口", ed.AIEnabled, false) {
				ed.AIEnabled = !ed.AIEnabled
			}
			if sCheckbox(c.Key(s.key("ws-public-files")), p, "允许成员共享公开文件", ed.AllowPublicFiles, false) {
				ed.AllowPublicFiles = !ed.AllowPublicFiles
			}
		})
		ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(8).Children(func() {
			if ed.Saving {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
			} else if ed.Confirm {
				ui.Text(c, "确认保存？保存后立即生效（写审计）。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).Wrap()
				ui.Button(c, "取消").Key(s.key("ws-save-cancel")).Shrink(0).OnClick(func() { ed.Confirm = false })
				ui.Button(c, "确认保存").Key(s.key("ws-save-confirm")).Shrink(0).OnClick(func() { a.cosWorkspaceSettingsSave(s) })
			} else {
				ui.Text(c, "修改工作区设置会立即生效并写审计；权限矩阵请到「角色与权限」页保存。").FontSize(textXs).
					TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
				ui.Button(c, "重置").Key(s.key("ws-save-reset")).Shrink(0).OnClick(func() {
					ws.settingsEdit = cosWorkspaceSettingsEditFrom(d.Settings.Settings)
				})
				ui.Button(c, "保存工作区设置").Key(s.key("ws-save")).Shrink(0).OnClick(func() {
					if _, err := cosWorkspaceSettingsPayload(ed); err != nil {
						ed.Err, ed.Confirm, ed.Note = err.Error(), false, ""
						return
					}
					ed.Confirm, ed.Err, ed.Note = true, "", ""
				})
			}
		})
		if ed.Err != "" {
			ui.Text(c, ed.Err).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
		}
		if ed.Note != "" {
			ui.Text(c, ed.Note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
		}
		_ = owner
	})
}
