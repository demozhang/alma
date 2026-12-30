package app

// 审批分工与动作规则（只读原生页，2026-12-29 统一 Web 页面切片 #4）。
//
// 数据源（旧控制台「审批设置」同源，只读 GET）：
//   GET /v1/tenants/{t}/approval-settings
//     → {tenant_id, can_manage, updated_at, updated_by, roles[], members[], actions[],
//        settings:{approver_roles[], approver_user_ids[], action_assignments[]}}
//
// 规则（与后端 approval_settings / assert_can_decide 同口径）：
//   - 某个动作在 action_assignments 有行 → 只由这些指定人审批（覆盖默认审批人）；
//   - 没有分工行 → 按默认 approver_roles / approver_user_ids；
//   - 角色名称只用于分工显示，不是系统权限角色；实际能不能批只认指定人账号。
//
// 红线：只读；改默认审批人/分工行走旧控制台「审批设置」并保存；不新造写口。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const cosSecApprovalCenter = "approval_center"

type cosApprovalPolicyRole struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type cosApprovalPolicyMember struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	RoleLabel string `json:"role_label"`
}

type cosApprovalPolicyAction struct {
	Key             string `json:"key"`
	Label           string `json:"label"`
	Scope           string `json:"scope"`
	Why             string `json:"why"`
	ExecutionMode   string `json:"execution_mode"`
	ExecutionLabel  string `json:"execution_label"`
	RequireApproval bool   `json:"require_approval"`
	LockedRequired  bool   `json:"locked_required"`
}

type cosApprovalPolicySettings struct {
	ApproverRoles     []string                `json:"approver_roles"`
	ApproverUserIDs   []string                `json:"approver_user_ids"`
	ActionAssignments []cosApprovalAssignment `json:"action_assignments"`
}

type cosApprovalPolicyResp struct {
	TenantID  string                    `json:"tenant_id"`
	CanManage bool                      `json:"can_manage"`
	UpdatedAt string                    `json:"updated_at"`
	UpdatedBy string                    `json:"updated_by"`
	Roles     []cosApprovalPolicyRole   `json:"roles"`
	Members   []cosApprovalPolicyMember `json:"members"`
	Actions   []cosApprovalPolicyAction `json:"actions"`
	Settings  cosApprovalPolicySettings `json:"settings"`
}

// ---- 拉取 ----

func (c *cosClient) cosApprovalPolicyDataFor(tenant string) (*cosApprovalPolicyResp, error) {
	b, err := c.cosTenantGetBytesFor(tenant, "/approval-settings")
	if err != nil {
		return nil, err
	}
	cfg, err := cosDecodeSource[cosApprovalPolicyResp](b)
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ---- 纯函数文案（测试靶）----

func cosApprovalRoleLabel(roles []cosApprovalPolicyRole, role string) string {
	r := strings.TrimSpace(role)
	if r == "" {
		return ""
	}
	for _, x := range roles {
		if strings.TrimSpace(x.Value) == r {
			if l := strings.TrimSpace(x.Label); l != "" {
				return l
			}
		}
	}
	if cosHumanHasHan(r) {
		return r
	}
	if l := cosHumanRole(r); l != "" && l != "成员" {
		return l
	}
	return "未知角色"
}

func cosApprovalMemberLabel(members []cosApprovalPolicyMember, userID string) string {
	id := strings.TrimSpace(userID)
	if id == "" {
		return ""
	}
	for _, m := range members {
		if strings.TrimSpace(m.ID) == id {
			for _, v := range []string{m.Label, m.Email, m.ID} {
				if s := strings.TrimSpace(v); s != "" {
					return s
				}
			}
		}
	}
	return id
}

func cosApprovalAssignmentsFor(assignments []cosApprovalAssignment, actionKey string) []cosApprovalAssignment {
	key := strings.TrimSpace(actionKey)
	out := make([]cosApprovalAssignment, 0, 2)
	if key == "" {
		return out
	}
	for _, a := range assignments {
		if strings.TrimSpace(a.ActionKey) == key {
			out = append(out, a)
		}
	}
	return out
}

func cosApprovalExecutionText(a cosApprovalPolicyAction) string {
	if s := strings.TrimSpace(a.ExecutionLabel); s != "" {
		return s
	}
	switch strings.TrimSpace(a.ExecutionMode) {
	case "auto_apply_readback":
		return "批准后自动应用并回读"
	case "manual_receipt":
		return "批准后只记人工执行回执"
	case "manual":
		return "批准后人工执行"
	case "":
		return "—"
	}
	if cosHumanHasHan(a.ExecutionMode) {
		return a.ExecutionMode
	}
	return "按固定流程执行"
}

func cosApprovalRequireText(a cosApprovalPolicyAction) string {
	switch {
	case a.LockedRequired:
		return "必审（锁定）"
	case a.RequireApproval:
		return "需人工审批"
	default:
		return "无需审批"
	}
}

// cosApprovalDefaultApproversText 默认审批人摘要（角色标签 + 成员标签）；空则如实写未设置。
func cosApprovalDefaultApproversText(cfg *cosApprovalPolicyResp) string {
	if cfg == nil {
		return ""
	}
	parts := make([]string, 0, len(cfg.Settings.ApproverRoles)+len(cfg.Settings.ApproverUserIDs))
	if len(cfg.Settings.ApproverRoles) > 0 {
		labs := make([]string, 0, len(cfg.Settings.ApproverRoles))
		for _, r := range cfg.Settings.ApproverRoles {
			if l := cosApprovalRoleLabel(cfg.Roles, r); l != "" {
				labs = append(labs, l)
			}
		}
		if len(labs) > 0 {
			parts = append(parts, "角色："+strings.Join(labs, "、"))
		}
	}
	if len(cfg.Settings.ApproverUserIDs) > 0 {
		labs := make([]string, 0, len(cfg.Settings.ApproverUserIDs))
		for _, u := range cfg.Settings.ApproverUserIDs {
			if l := cosApprovalMemberLabel(cfg.Members, u); l != "" {
				labs = append(labs, l)
			}
		}
		if len(labs) > 0 {
			parts = append(parts, "指定成员："+strings.Join(labs, "、"))
		}
	}
	if len(parts) == 0 {
		return "未设置默认审批人"
	}
	return strings.Join(parts, " · ")
}

// ---- 状态与拉取 ----

type cosapprovalcenterState struct {
	tenant   string
	fetching bool
	loading  bool
	err      string
	data     *cosApprovalPolicyResp
	edit     *cosApprovalCenterEdit
	// P0-3：审批中心入口同时展示待确认卡（与我的工作同源、同一批 pending 卡）。
	cards        []cosConfirmationCard
	cardsErr     string
	cardsFetched bool
}

var cosapprovalcenterSt *cosapprovalcenterState

func cosapprovalcenterGetState() *cosapprovalcenterState {
	if cosapprovalcenterSt == nil {
		cosapprovalcenterSt = &cosapprovalcenterState{}
	}
	return cosapprovalcenterSt
}

func (a *App) cosapprovalcenterEnsure(s *cosPanel) {
	st := cosapprovalcenterGetState()
	cur, _ := s.client.tenantInfo()
	if st.fetching || st.loading {
		return
	}
	if st.data != nil && st.err == "" && st.tenant == cur && st.cardsFetched {
		return
	}
	a.cosapprovalcenterFetch(s)
}

func (a *App) cosapprovalcenterFetch(s *cosPanel) {
	st := cosapprovalcenterGetState()
	if st.fetching {
		return
	}
	cur, _ := s.client.tenantInfo()
	if strings.TrimSpace(cur) == "" {
		st.err = "未登录或没有可用租户"
		return
	}
	st.fetching, st.loading, st.err = true, true, ""
	go func() {
		data, err := cosFetchRetry2(func() (*cosApprovalPolicyResp, error) { return s.client.cosApprovalPolicyDataFor(cur) })
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
			return
		}
		var cards []cosConfirmationCard
		cardsErr := ""
		if err == nil {
			c, cerr := s.client.cosPendingCards()
			if cerr != nil && a.cosAuthGone(s, cerr) {
				a.cosMutateState(s, func() { st.fetching, st.loading = false, false })
				return
			}
			cards = c
			if cerr != nil {
				cardsErr = cerr.Error()
			}
		}
		a.cosMutateState(s, func() {
			st.fetching, st.loading = false, false
			if err != nil {
				st.tenant, st.err, st.data = cur, err.Error(), nil
				return
			}
			changedTenant := st.tenant != cur
			st.tenant, st.data, st.err = cur, data, ""
			st.cards, st.cardsErr, st.cardsFetched = cards, cardsErr, true
			if changedTenant || st.edit == nil {
				st.edit = cosApprovalEditFromSettings(&data.Settings)
			}
		})
	}()
}

// ---- 视图 ----

func (a *App) cosapprovalcenterContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosapprovalcenterGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.data == nil && st.err == "")) {
		a.cosapprovalcenterFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("approval-center-retry")).Shrink(0).OnClick(func() { a.cosapprovalcenterFetch(s) })
			})
		})
		return
	}
	if st.data == nil || st.tenant != cur {
		cosLoadingLine(c, p)
		return
	}
	cfg := st.data
	ui.Column(c.Key("cos-approval-center")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 12).AlignItems(ui.Center).Children(func() {
			head := fmt.Sprintf("审批分工 · 动作 %d 类 · 分工行 %d 条",
				len(cfg.Actions), len(cfg.Settings.ActionAssignments))
			ui.Text(c, head).FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
		})
		ui.Text(c, "某动作有分工行时只由指定人审批（覆盖默认审批人）；角色名称仅用于显示，实际审批权只认指定人账号。动作是否必须审批与批准后执行方式是固定安全边界。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 8).Wrap()
		if !cfg.CanManage {
			ui.Text(c, "当前角色只读：只有所有者可以修改审批分工与默认审批人；运营与只读角色只能查看。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 6).Wrap()
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				// P0-3：待确认卡进审批中心（与「我的工作」同源；只落页面，渠道 D-02 未接）。
				a.cosApprovalCenterCardsBlock(c, s, p, st)
				// 默认审批人 + 更新时间。
				ui.Column(c.Key("cos-approval-defaults")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
					Radius(radiusSm).Border(1, p.Border).Children(func() {
					ui.Text(c, "默认审批人").FontSize(textXs).FontWeight(600).TextColor(p.Foreground)
					ui.Text(c, cosApprovalDefaultApproversText(cfg)).FontSize(textXs).TextColor(p.MutedForeground).
						Margin(3, 0, 0, 0).Wrap()
					if ts := strings.TrimSpace(cfg.UpdatedAt); ts != "" {
						meta := "上次修改 " + cosalertsTime(ts)
						if by := strings.TrimSpace(cfg.UpdatedBy); by != "" {
							meta += " · " + cosApprovalMemberLabel(cfg.Members, by)
						}
						ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
					}
				})
				// 所有者可编辑：默认审批人 + 分工表（PUT 后立即生效，写审计）。
				if cfg.CanManage {
					a.cosApprovalEditForm(c, s, p, cfg)
				}
				// 动作目录 + 各自分工（当前生效）。
				known := map[string]bool{}
				if len(cfg.Actions) == 0 {
					cosEmptyLine(c, p, "当前租户没有审批动作目录（接口 actions 为空）。")
				}
				for _, act := range cfg.Actions {
					known[strings.TrimSpace(act.Key)] = true
					a.cosApprovalActionCard(c, p, cfg, act)
				}
				// 不在动作目录里的历史分工行也如实展示，不丢数据。
				extraKeys := make([]string, 0, 2)
				seen := map[string]bool{}
				for _, asg := range cfg.Settings.ActionAssignments {
					k := strings.TrimSpace(asg.ActionKey)
					if k == "" || known[k] || seen[k] {
						continue
					}
					seen[k] = true
					extraKeys = append(extraKeys, k)
				}
				if len(extraKeys) > 0 {
					ui.Text(c, "其他动作分工（不在当前动作目录）").FontSize(textXs).TextColor(p.MutedForeground).Margin(10, 0, 4, 0)
					for _, k := range extraKeys {
						a.cosApprovalAssignmentLines(c, p, cfg, k, cosApprovalAssignmentsFor(cfg.Settings.ActionAssignments, k))
					}
				}
			})
		})
	})
}

func (a *App) cosApprovalActionCard(c *ui.Context, p *theme.Palette, cfg *cosApprovalPolicyResp, act cosApprovalPolicyAction) {
	asgs := cosApprovalAssignmentsFor(cfg.Settings.ActionAssignments, act.Key)
	ui.Column(c.Key("cos-approval-action-"+act.Key)).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			title := strings.TrimSpace(act.Label)
			if title == "" {
				title = "未命名动作"
			}
			ui.Text(c, title).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			if act.LockedRequired {
				g2Badge(c, cosApprovalRequireText(act), cvIndAmber(p), ui.Color{}, p.Border)
			} else if act.RequireApproval {
				g2Badge(c, cosApprovalRequireText(act), p.MutedForeground, ui.Color{}, p.Border)
			} else {
				g2Badge(c, cosApprovalRequireText(act), p.MutedForeground, ui.Color{}, p.Border)
			}
			if len(asgs) > 0 {
				g2Badge(c, fmt.Sprintf("已指定 %d 人", len(asgs)), p.Primary, ui.Color{}, p.Border)
			} else {
				g2Badge(c, "沿用默认", p.MutedForeground, ui.Color{}, p.Border)
			}
		})
		if k := strings.TrimSpace(act.Key); k != "" {
			tech := map[string]any{"key": k}
			if m := strings.TrimSpace(act.ExecutionMode); m != "" {
				tech["execution_mode"] = m
			}
			tech["require_approval"] = act.RequireApproval
			tech["locked_required"] = act.LockedRequired
			cosHumanTechFold(c, p, "appr-act-"+k, cosHumanJSON(tech))
		}
		if s := strings.TrimSpace(act.Scope); s != "" {
			ui.Text(c, "范围："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
		}
		if s := strings.TrimSpace(act.Why); s != "" {
			ui.Text(c, "为什么："+s).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Text(c, "批准后执行："+cosApprovalExecutionText(act)).FontSize(textXs).TextColor(p.MutedForeground).
			Margin(2, 0, 0, 0).Wrap()
		if len(asgs) > 0 {
			ui.Text(c, "审批人（分工指定，覆盖默认）：").FontSize(textXs).TextColor(p.Foreground).Margin(6, 0, 0, 0)
			a.cosApprovalAssignmentLines(c, p, cfg, act.Key, asgs)
		} else {
			ui.Text(c, "未指定分工行 → 沿用默认审批人："+cosApprovalDefaultApproversText(cfg)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		}
	})
}

func (a *App) cosApprovalAssignmentLines(c *ui.Context, p *theme.Palette, cfg *cosApprovalPolicyResp, actionKey string, asgs []cosApprovalAssignment) {
	if len(asgs) == 0 {
		ui.Text(c, "（无分工行）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0)
		return
	}
	for _, asg := range asgs {
		role := strings.TrimSpace(asg.RoleName)
		if role == "" {
			role = "未填角色名称"
		}
		who := cosApprovalMemberLabel(cfg.Members, asg.UserID)
		if who == "" {
			who = "未指定成员"
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
			ui.Text(c, "· "+role).FontSize(textXs).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			ui.Text(c, "→ "+who).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		})
	}
	if strings.TrimSpace(actionKey) == "" {
		return
	}
}

// cosApprovalCenterCardsBlock 审批中心顶部「待你拍板 · 待确认卡」区块。
// 与我的工作同一批 pending 卡、同一套批准/驳回（owner/ops；只读角色只提示等待）；不放假按钮。
func (a *App) cosApprovalCenterCardsBlock(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosapprovalcenterState) {
	if len(st.cards) > 0 {
		ui.Column(c.Key("approval-center-cards")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Text(c, "来自规则命中 / Agent 草稿的 L2 动作卡：批准才走能力白名单写口（未接如实标 not_wired），驳回记学习事件；超时不自动批准；渠道 D-02 未接，只落页面。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 2, 4).Wrap()
			a.cosRoleHomeCardSection(c, s, p, st.cards, st.cardsErr, "审批中心")
		})
		return
	}
	if strings.TrimSpace(st.cardsErr) != "" {
		ui.Text(c, "待确认卡："+st.cardsErr).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 8, 0).Wrap()
		return
	}
	ui.Text(c, "待你拍板 · 待确认卡：当前没有 ✓（规则命中 / Agent 草稿的 L2 动作卡会出现在这里）").
		FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 8, 0).Wrap()
}
