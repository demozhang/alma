package app

// 成员与角色（只读原生页，2026-12-29 统一 Web 页面切片 #3）。
//
// 数据源（只读 GET，不新增写口）：
//   GET /v1/tenants/{t}/slack/workspace/roles  → 权限矩阵（所有成员可看）
//   GET /v1/tenants/{t}/console-roles          → 内置/自定义角色 + member_count（owner/ops/平台管理员）
//   GET /auth/users                             → 成员清单（owner/ops；viewer 403）
//
// 红线：只显示必要成员字段（不显示密码哈希/2FA secret）；写操作按角色门槛在原生页
// 完成（成员/系统角色/权限矩阵=owner，邀请/2FA 宽限/工作区设置=owner/ops）并写审计。

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecMembers = "members"

// ---- 接口模型（按本地 8010 实测字段）----

type cosWorkspaceRole struct {
	Role    string   `json:"role"`
	Label   string   `json:"label"`
	Actions []string `json:"actions"`
}

type cosWorkspaceRolesResp struct {
	Roles []cosWorkspaceRole `json:"roles"`
	Note  string             `json:"note"`
}

type cosConsoleRole struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	BaseRole    string `json:"base_role"`
	BaseLabel   string `json:"base_label"`
	Builtin     bool   `json:"builtin"`
	MemberCount int    `json:"member_count"`
}

type cosConsoleRolesResp struct {
	Roles     []cosConsoleRole `json:"roles"`
	BaseRoles []struct {
		Value string `json:"value"`
		Label string `json:"label"`
	} `json:"base_roles"`
}

type cosMember struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	RoleID      string `json:"role_id"`
	TenantID    string `json:"tenant_id"`
	Status      string `json:"status"`
	LastLoginAt string `json:"last_login_at"`
	CreatedAt   string `json:"created_at"`
	// 注意：不解析 password_hash / totp_secret 等敏感字段。
}

type cosMembersResp struct {
	Users []cosMember `json:"users"`
}

type cosMembersData struct {
	Matrix         *cosWorkspaceRolesResp
	Console        *cosConsoleRolesResp
	Users          *cosMembersResp
	Invitations    *cosInvitationsResp
	Settings       *cosWorkspaceSettingsResp
	ConsoleErr     string
	UsersErr       string
	InvitationsErr string
	SettingsErr    string
	AdminSkipped   bool // 当前角色非 owner/ops/平台管理员：不请求成员与自定义角色清单
}

// ---- 拉取（只读；失败分段降级，不拖垮整页）----

func (c *cosClient) cosMembersDataFor(tenant string, includeAdmin bool) (*cosMembersData, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/slack/workspace/roles")
	if err != nil {
		return nil, err
	}
	m, err := cosDecodeSource[cosWorkspaceRolesResp](b)
	if err != nil {
		return nil, err
	}
	out := &cosMembersData{Matrix: &m}
	if !includeAdmin {
		out.AdminSkipped = true
		return out, nil
	}
	// 自定义/内置角色清单（owner/ops 可读；平台管理员/其他角色 403 时如实分段报错）。
	if b, err := c.cosTenantGetBytesFor(tenant, "/console-roles"); err != nil {
		out.ConsoleErr = err.Error()
	} else if v, derr := cosDecodeSource[cosConsoleRolesResp](b); derr != nil {
		out.ConsoleErr = derr.Error()
	} else {
		out.Console = &v
	}
	// 成员清单（/auth/users 不在 /v1/tenants 下，按当前登录账号的租户返回；viewer/无权限 403）。
	// 平台管理员会拿到全租户清单 → 这里只保留当前租户成员，避免原生页跨租户展示。
	if b, err := c.cosGlobalGetBytes("/auth/users"); err != nil {
		out.UsersErr = err.Error()
	} else if v, uerr := cosDecodeSource[cosMembersResp](b); uerr != nil {
		out.UsersErr = uerr.Error()
	} else {
		kept := make([]cosMember, 0, len(v.Users))
		for _, u := range v.Users {
			if strings.TrimSpace(u.TenantID) == strings.TrimSpace(tenant) {
				kept = append(kept, u)
			}
		}
		v.Users = kept
		out.Users = &v
	}
	// 邀请记录（owner/ops 可读）。
	if b, err := c.cosTenantGetBytesFor(tenant, "/slack/workspace/invitations"); err != nil {
		out.InvitationsErr = err.Error()
	} else if v, ierr := cosDecodeSource[cosInvitationsResp](b); ierr != nil {
		out.InvitationsErr = ierr.Error()
	} else {
		out.Invitations = &v
	}
	// 工作区设置（GET 无闸；写 PATCH owner/ops）。
	if b, err := c.cosTenantGetBytesFor(tenant, "/slack/workspace/settings"); err != nil {
		out.SettingsErr = err.Error()
	} else if v, serr := cosDecodeSource[cosWorkspaceSettingsResp](b); serr != nil {
		out.SettingsErr = serr.Error()
	} else {
		out.Settings = &v
	}
	return out, nil
}

func (c *cosClient) cosGlobalGetBytes(path string) ([]byte, error) {
	resp, err := c.do("GET", path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := ""
		var pe struct {
			Detail any    `json:"detail"`
			Title  string `json:"title"`
		}
		if json.Unmarshal(body, &pe) == nil {
			if s, ok := pe.Detail.(string); ok && strings.TrimSpace(s) != "" {
				msg = s
			} else if strings.TrimSpace(pe.Title) != "" {
				msg = pe.Title
			}
		}
		if msg == "" {
			msg = fmt.Sprintf("拉取失败（HTTP %d）", resp.StatusCode)
		}
		return nil, cosErrf(resp.StatusCode, "%s", msg)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// ---- 纯函数文案（测试靶）----

func cosRoleBaseLabel(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "owner":
		return "所有者"
	case "ops":
		return "运营"
	case "viewer":
		return "只读"
	case "guest":
		return "外部访客"
	case "":
		return ""
	default:
		return role
	}
}

func cosRoleActionLabel(action string) string {
	switch strings.TrimSpace(action) {
	case "view":
		return "查看"
	case "edit_workspace":
		return "修改设置"
	case "manage_channels":
		return "频道管理"
	case "manage_members":
		return "成员管理"
	case "manage_apps":
		return "应用管理"
	case "manage_workflows":
		return "工作流"
	case "export_data":
		return "数据导出"
	case "manage_security":
		return "安全策略"
	default:
		return action
	}
}

func cosRoleActionsText(actions []string) string {
	out := make([]string, 0, len(actions))
	for _, a := range actions {
		if s := strings.TrimSpace(cosRoleActionLabel(a)); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, "、")
}

func cosMembersRoleMap(console *cosConsoleRolesResp) map[string]cosConsoleRole {
	out := map[string]cosConsoleRole{}
	if console == nil {
		return out
	}
	for _, r := range console.Roles {
		if strings.TrimSpace(r.ID) != "" {
			out[r.ID] = r
		}
	}
	return out
}

// cosMemberRoleText 成员角色展示：优先自定义角色名 + 基础权限等级；无 role_id 用基础角色标签。
func cosMemberRoleText(u cosMember, roles map[string]cosConsoleRole) string {
	rid := strings.TrimSpace(u.RoleID)
	if rid != "" {
		if r, ok := roles[rid]; ok {
			label := strings.TrimSpace(r.Label)
			if label == "" {
				label = rid
			}
			base := strings.TrimSpace(r.BaseLabel)
			if base == "" {
				base = cosRoleBaseLabel(r.BaseRole)
			}
			if base != "" && base != label {
				return label + "（基础：" + base + "）"
			}
			return label
		}
		base := strings.TrimSpace(u.Role)
		if base != "" {
			return rid + "（基础：" + cosRoleBaseLabel(base) + "）"
		}
		return rid
	}
	if base := strings.TrimSpace(u.Role); base != "" {
		return cosRoleBaseLabel(base)
	}
	return "—"
}

func cosMemberDisplayName(u cosMember) string {
	for _, v := range []string{u.DisplayName, u.Name, u.Email, u.ID} {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return "—"
}

// cosMemberMatches 成员本地筛选：关键词（名字/邮箱/角色/状态）+ 角色 chip + 状态 chip。
// 后端成员接口没有 q/role/status 参数 → 仅当前页本地过滤（UI 如实标注）。纯函数，测试靶。
func cosMemberMatches(u cosMember, roles map[string]cosConsoleRole, q, roleF, statusF string) bool {
	if q := strings.TrimSpace(q); q != "" {
		hay := []string{u.DisplayName, u.Name, u.Email, u.ID, u.Status, cosMemberRoleText(u, roles)}
		if !cosMatchText(q, hay...) {
			return false
		}
	}
	if roleF != "" {
		if !strings.EqualFold(strings.TrimSpace(u.Role), roleF) {
			return false
		}
	}
	if statusF != "" {
		switch statusF {
		case "active":
			if !strings.EqualFold(strings.TrimSpace(u.Status), "active") {
				return false
			}
		case "disabled":
			if strings.EqualFold(strings.TrimSpace(u.Status), "active") || strings.TrimSpace(u.Status) == "" {
				return false
			}
		}
	}
	return true
}

func cosMemberStatusBadge(status string) (label string, active bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active":
		return "启用", true
	case "disabled", "inactive":
		return "停用", false
	case "":
		return "未知", false
	default:
		return status, false
	}
}

func cosMemberLastLoginText(iso string) string {
	s := strings.TrimSpace(iso)
	if s == "" || s == "null" {
		return "从未登录"
	}
	return cosalertsTime(s)
}

// ---- 状态与拉取 ----

type cosmembersState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	data     *cosMembersData
	ws       *cosmembersWriteState
	// 成员筛选（后端成员/角色接口没有筛选参数 → 仅当前页本地过滤）
	search  string
	roleF   string // ""|owner|ops|viewer|guest
	statusF string // ""|active|disabled
}

var cosmembersSt *cosmembersState

func cosmembersGetState() *cosmembersState {
	if cosmembersSt == nil {
		cosmembersSt = &cosmembersState{}
	}
	return cosmembersSt
}

func (a *App) cosmembersEnsure(s *cosPanel) {
	st := cosmembersGetState()
	cur, _ := s.client.tenantInfo()
	includeAdmin := cosRoleCanManageConsole(s)
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur {
		// 角色能力变化（如换账号后切到同租户）时不复用旧权限数据：
		if !includeAdmin || (!st.data.AdminSkipped && (st.data.Users != nil || st.data.UsersErr != "")) {
			return
		}
	}
	a.cosmembersFetch(s)
}

func (a *App) cosmembersFetch(s *cosPanel) {
	st := cosmembersGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	includeAdmin := cosRoleCanManageConsole(s)
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		data, err := cosFetchRetry2(func() (*cosMembersData, error) { return s.client.cosMembersDataFor(cur, includeAdmin) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data = cur, err.Error(), nil
				return
			}
			changedTenant := st.tenant != cur
			st.tenant, st.data, st.err = cur, data, ""
			ws := cosmembersWriteGet()
			if changedTenant {
				ws.tab, ws.openUserID, ws.addOpen, ws.invLink, ws.note, ws.invErr, ws.invNote = "members", "", false, "", "", "", ""
			}
			if st.data != nil && st.data.Console != nil {
				assignable := cosMemberRolesForAssign(st.data.Console.Roles)
				if _, ok := cosFindConsoleRole(assignable, ws.addRoleID); !ok && len(assignable) > 0 {
					ws.addRoleID = assignable[0].ID
				}
				if _, ok := cosFindConsoleRole(st.data.Console.Roles, ws.invRoleID); !ok {
					ws.invRoleID = "ops"
					if _, ok := cosFindConsoleRole(st.data.Console.Roles, ws.invRoleID); !ok && len(st.data.Console.Roles) > 0 {
						ws.invRoleID = st.data.Console.Roles[0].ID
					}
				}
			}
			if st.data != nil && st.data.Matrix != nil && (changedTenant || ws.roleOverrides == nil) {
				ws.roleOverrides = cosWorkspaceRoleOverridesFrom(st.data.Matrix.Roles)
			}
			if st.data != nil && st.data.Settings != nil && (changedTenant || ws.settingsEdit == nil) {
				ws.settingsEdit = cosWorkspaceSettingsEditFrom(st.data.Settings.Settings)
			}
		})
	}()
}

// ---- 视图 ----

func (a *App) cosmembersContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosmembersGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosmembersFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("members-retry")).Shrink(0).OnClick(func() { a.cosmembersFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	d := st.data
	admin := cosRoleCanManageConsole(s)
	owner := cosIsOwner(s)
	ws := cosmembersWriteGet()
	memberCount := 0
	if d.Users != nil {
		memberCount = len(d.Users.Users)
	}
	roleCount := 0
	if d.Console != nil {
		roleCount = len(d.Console.Roles)
	} else if d.Matrix != nil {
		roleCount = len(d.Matrix.Roles)
	}
	ui.Column(c.Key("cos-members")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("成员与角色 · 角色 %d 个", roleCount)
			if d.Users != nil {
				head += fmt.Sprintf(" · 成员 %d 人", memberCount)
			}
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Text(c, "原生管理：成员/邀请/角色权限在本页办理；写操作按角色门槛（成员/系统角色/权限矩阵=owner，邀请/2FA/工作区设置=owner/ops）并写审计。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 6).Wrap()
		if !admin {
			cosEmptyLine(c, p, "当前角色只读：成员与自定义角色清单仅 owner/ops 可见；下方显示基础权限矩阵。")
		} else {
			a.cosMembersTabs(c, s, p, true)
			if ws.note != "" && !ws.addOpen {
				ui.Text(c, ws.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 4, 4).Wrap()
			}
			if ws.userErr != "" {
				ui.Text(c, ws.userErr).FontSize(textXs).TextColor(p.Destructive).Margin(0, 12, 4, 4).Wrap()
			}
			if ws.userNote != "" {
				ui.Text(c, ws.userNote).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 4, 4).Wrap()
			}
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if !admin {
					if d.Matrix != nil {
						for _, m := range d.Matrix.Roles {
							ui.Column(c.Key("cos-member-matrix-"+m.Role)).FillWidth().Padding(8).Margin(0, 0, 6, 0).
								Radius(radiusSm).Border(1, p.Border).Children(func() {
								ui.Text(c, strings.TrimSpace(m.Label+" · "+m.Role)).FontSize(textXs).FontWeight(600).
									TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1)
								ui.Text(c, "权限："+cosRoleActionsText(m.Actions)).FontSize(textXs).
									TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
							})
						}
						if n := strings.TrimSpace(d.Matrix.Note); n != "" {
							ui.Text(c, n).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 2, 0).Wrap()
						}
					}
					return
				}
				roles := []cosConsoleRole{}
				if d.Console != nil {
					roles = d.Console.Roles
				}
				switch ws.tab {
				case "invites":
					invRoles := roles
					if len(invRoles) == 0 {
						invRoles = []cosConsoleRole{
							{ID: "owner", Label: "所有者", BaseRole: "owner", BaseLabel: "所有者", Builtin: true},
							{ID: "ops", Label: "运营", BaseRole: "ops", BaseLabel: "运营", Builtin: true},
							{ID: "viewer", Label: "只读", BaseRole: "viewer", BaseLabel: "只读", Builtin: true},
							{ID: "guest", Label: "外部访客", BaseRole: "guest", BaseLabel: "外部访客", Builtin: true},
						}
					}
					a.cosInvitationTab(c, s, p, d, invRoles)
				case "roles":
					a.cosRolesPermissionTab(c, s, p, d, owner)
				case "workspace":
					a.cosWorkspaceSettingsTab(c, s, p, d, owner)
				default: // members
					assignable := cosMemberRolesForAssign(roles)
					if owner {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(0, 0, 6, 0).Children(func() {
							ui.Button(c, map[bool]string{true: "收起新增", false: "＋ 新增成员"}[ws.addOpen]).
								Key(s.key("member-add-toggle")).Shrink(0).OnClick(func() {
								ws.addOpen = !ws.addOpen
								ws.note = ""
							})
							ui.Text(c, "只有所有者可新增/改成员；ops 只读成员清单。").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
						})
						a.cosMemberAddForm(c, s, p, assignable)
					} else {
						ui.Text(c, "当前角色为 ops：成员清单只读；邀请成员可用（切到「邀请」页）；改角色/停用/重置密码需所有者。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 0).Wrap()
					}
					// 成员筛选（后端没有筛选参数 → 仅当前页本地过滤并如实标注）
					ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
						cosListSearchInput(c, p, s.key("members"), "搜索", "搜姓名 / 邮箱 / 角色", &st.search, nil)
						for _, r := range [][2]string{{"", "全部角色"}, {"owner", "所有者"}, {"ops", "运营"}, {"viewer", "只读"}, {"guest", "外部访客"}} {
							if cosPresetChip(c, p, s.key("members-role-"+r[0]), r[1], st.roleF == r[0]) && st.roleF != r[0] {
								st.roleF = r[0]
							}
						}
						for _, r := range [][2]string{{"", "全部状态"}, {"active", "启用"}, {"disabled", "停用"}} {
							if cosPresetChip(c, p, s.key("members-status-"+r[0]), r[1], st.statusF == r[0]) && st.statusF != r[0] {
								st.statusF = r[0]
							}
						}
						if st.search != "" || st.roleF != "" || st.statusF != "" {
							cb := ui.ButtonBase(c.Key(s.key("members-clear"))).Shrink(0).Label("清空筛选")
							cb.Children(func() { ui.Text(c, "清空筛选").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
							if cb.Clicked() {
								st.search, st.roleF, st.statusF = "", "", ""
								cosListSyncPrev(&st.search)
							}
						}
					})
					if st.search != "" || st.roleF != "" || st.statusF != "" {
						cosLocalFilterNote(c, p, "后端成员接口没有筛选参数——仅当前页本地过滤。")
					}
					if d.UsersErr != "" {
						ui.Text(c, "成员清单读取受限："+d.UsersErr).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 6, 0).Wrap()
					} else if d.Users != nil {
						roleMap := cosMembersRoleMap(d.Console)
						shown := 0
						for _, u := range d.Users.Users {
							if cosMemberMatches(u, roleMap, st.search, st.roleF, st.statusF) {
								shown++
							}
						}
						ui.Text(c, fmt.Sprintf("成员清单 · %d 人（筛选后 %d）", len(d.Users.Users), shown)).FontSize(textXs).
							TextColor(p.MutedForeground).Margin(6, 0, 4, 0)
						if len(d.Users.Users) == 0 {
							ui.Text(c, "当前租户没有成员记录。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
						}
						for _, u := range d.Users.Users {
							if !cosMemberMatches(u, roleMap, st.search, st.roleF, st.statusF) {
								continue
							}
							a.cosMemberRowWrite(c, s, p, u, assignable, owner, admin)
						}
						if shown == 0 && len(d.Users.Users) > 0 {
							cosEmptyLine(c, p, "没有匹配的成员（换个筛选试试）。")
						}
					}
				}
			})
		})
	})
}

func (a *App) cosMemberRow(c *ui.Context, p *theme.Palette, u cosMember, roles map[string]cosConsoleRole) {
	statusLabel, active := cosMemberStatusBadge(u.Status)
	ui.Column(c.Key("cos-member-"+u.ID)).FillWidth().Padding(8).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, cosMemberDisplayName(u)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if active {
				g2Badge(c, statusLabel, cosIndGreen(p), ui.Color{}, p.Border)
			} else {
				g2Badge(c, statusLabel, p.MutedForeground, ui.Color{}, p.Border)
			}
			if roleText := cosMemberRoleText(u, roles); roleText != "" && roleText != "—" {
				g2Badge(c, roleText, p.MutedForeground, ui.Color{}, p.Border)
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
	})
}

func (a *App) cosRoleRow(c *ui.Context, p *theme.Palette, r cosConsoleRole, matrix map[string]cosWorkspaceRole) {
	baseLabel := strings.TrimSpace(r.BaseLabel)
	if baseLabel == "" {
		baseLabel = cosRoleBaseLabel(r.BaseRole)
	}
	label := strings.TrimSpace(r.Label)
	if label == "" {
		label = strings.TrimSpace(r.ID)
	}
	actions := "—"
	if m, ok := matrix[strings.TrimSpace(r.BaseRole)]; ok {
		actions = cosRoleActionsText(m.Actions)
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
		})
		meta := []string{"角色ID " + r.ID}
		if baseLabel != "" {
			meta = append(meta, "基础权限："+baseLabel)
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		ui.Text(c, "继承权限："+actions).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	})
}
