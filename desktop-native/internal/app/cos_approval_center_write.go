package app

// 审批分工原生写操作（2026-12-29 P0-② 统一壳）：
//   PUT /v1/tenants/{t}/approval-settings（owner-only；ops/viewer 只读）
//   body {approver_roles, approver_user_ids, action_assignments}
// 保存立即生效并写 append-only 审计；动作 require_approval / locked_required /
// 批准后执行方式是固定安全边界，不在本表单里关闭。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosApprovalCenterEdit struct {
	Roles       []string
	UserIDs     []string
	Assignments []cosApprovalAssignment
	NewAction   string
	NewRoleName string
	NewUserID   string
	Confirm     bool
	Saving      bool
	Err         string
	Note        string
}

func cosApprovalEditFromSettings(s *cosApprovalPolicySettings) *cosApprovalCenterEdit {
	out := &cosApprovalCenterEdit{}
	if s == nil {
		return out
	}
	out.Roles = append([]string(nil), s.ApproverRoles...)
	out.UserIDs = append([]string(nil), s.ApproverUserIDs...)
	out.Assignments = append([]cosApprovalAssignment(nil), s.ActionAssignments...)
	return out
}

func cosApprovalToggle(list []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return list
	}
	for i, x := range list {
		if strings.TrimSpace(x) == v {
			return append(list[:i], list[i+1:]...)
		}
	}
	return append(list, v)
}

func cosApprovalHas(list []string, v string) bool {
	for _, x := range list {
		if strings.TrimSpace(x) == strings.TrimSpace(v) {
			return true
		}
	}
	return false
}

func cosApprovalPolicyCenterRoleLabel(roles []cosApprovalPolicyRole, role string) string {
	l := cosApprovalRoleLabel(roles, role)
	if strings.TrimSpace(l) == "" {
		return strings.TrimSpace(role)
	}
	return l
}

// cosApprovalValidateEdit 校验草稿并生成 PUT 规范化负载（纯函数，测试靶）。
func cosApprovalValidateEdit(cfg *cosApprovalPolicyResp, ed *cosApprovalCenterEdit) (*cosApprovalPolicySettings, error) {
	if cfg == nil || ed == nil {
		return nil, fmt.Errorf("审批设置尚未加载")
	}
	roles := make([]string, 0, len(ed.Roles))
	for _, r := range ed.Roles {
		r = strings.TrimSpace(r)
		if r == "" || cosApprovalHas(roles, r) {
			continue
		}
		okRole := false
		for _, x := range cfg.Roles {
			if strings.TrimSpace(x.Value) == r {
				okRole = true
				break
			}
		}
		if !okRole {
			return nil, fmt.Errorf("默认审批角色不存在：%s", r)
		}
		roles = append(roles, r)
	}
	members := map[string]bool{}
	for _, m := range cfg.Members {
		members[strings.TrimSpace(m.ID)] = true
	}
	uids := make([]string, 0, len(ed.UserIDs))
	for _, u := range ed.UserIDs {
		u = strings.TrimSpace(u)
		if u == "" || cosApprovalHas(uids, u) {
			continue
		}
		if !members[u] {
			return nil, fmt.Errorf("默认审批成员不是本租户可用成员：%s", u)
		}
		uids = append(uids, u)
	}
	actionKeys := map[string]bool{}
	for _, a := range cfg.Actions {
		actionKeys[strings.TrimSpace(a.Key)] = true
	}
	seen := map[string]bool{}
	asgs := make([]cosApprovalAssignment, 0, len(ed.Assignments))
	for _, a := range ed.Assignments {
		key := strings.TrimSpace(a.ActionKey)
		role := strings.TrimSpace(a.RoleName)
		uid := strings.TrimSpace(a.UserID)
		if key == "" || role == "" || uid == "" {
			return nil, fmt.Errorf("审批分工行缺少动作/角色名称/指定人")
		}
		if !actionKeys[key] {
			return nil, fmt.Errorf("审批动作不存在：%s", key)
		}
		if !members[uid] {
			return nil, fmt.Errorf("指定人不是本租户可用成员：%s", uid)
		}
		if len([]rune(role)) > 40 {
			return nil, fmt.Errorf("角色名称不能超过 40 字")
		}
		sig := key + "\x00" + role + "\x00" + uid
		if seen[sig] {
			return nil, fmt.Errorf("审批分工行重复：%s → %s", role, uid)
		}
		seen[sig] = true
		asgs = append(asgs, cosApprovalAssignment{ActionKey: key, RoleName: role, UserID: uid})
	}
	if len(roles) == 0 && len(uids) == 0 {
		covered := map[string]bool{}
		for _, a := range asgs {
			covered[a.ActionKey] = true
		}
		if len(cfg.Actions) > 0 {
			for _, act := range cfg.Actions {
				if !covered[strings.TrimSpace(act.Key)] {
					return nil, fmt.Errorf("至少保留一个默认审批人，或为所有动作都配置审批分工指定人")
				}
			}
		}
	}
	return &cosApprovalPolicySettings{
		ApproverRoles:     roles,
		ApproverUserIDs:   uids,
		ActionAssignments: asgs,
	}, nil
}

func (c *cosClient) cosSaveApprovalPolicyFor(tenant string, body cosApprovalPolicySettings) (*cosApprovalPolicyResp, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if body.ApproverRoles == nil {
		body.ApproverRoles = []string{}
	}
	if body.ApproverUserIDs == nil {
		body.ApproverUserIDs = []string{}
	}
	if body.ActionAssignments == nil {
		body.ActionAssignments = []cosApprovalAssignment{}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	resp, err := c.do("PUT", "/v1/tenants/"+url.PathEscape(tenant)+"/approval-settings", raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, cosRuleProposalError(resp.StatusCode, out)
	}
	cfg, err := cosDecodeSource[cosApprovalPolicyResp](out)
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (a *App) cosApprovalPolicySave(s *cosPanel) {
	st := cosapprovalcenterGetState()
	cfg := st.data
	ed := st.edit
	if cfg == nil || ed == nil || ed.Saving {
		return
	}
	payload, err := cosApprovalValidateEdit(cfg, ed)
	if err != nil {
		ed.Err, ed.Confirm, ed.Note = err.Error(), false, ""
		return
	}
	cur, _ := s.client.tenantInfo()
	ed.Saving, ed.Confirm, ed.Err, ed.Note = true, false, "", ""
	go func() {
		saved, err := s.client.cosSaveApprovalPolicyFor(cur, *payload)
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
				ed.Err = err.Error()
				return
			}
			st.data = saved
			st.edit = cosApprovalEditFromSettings(&saved.Settings)
			st.edit.Note = "已保存审批设置；立即生效并记录操作。"
		})
	}()
}

func (a *App) cosApprovalEditForm(c *ui.Context, s *cosPanel, p *theme.Palette, cfg *cosApprovalPolicyResp) {
	st := cosapprovalcenterGetState()
	if st.edit == nil {
		st.edit = cosApprovalEditFromSettings(&cfg.Settings)
	}
	ed := st.edit
	ui.Column(c.Key("cos-approval-edit")).FillWidth().Padding(10).Margin(0, 0, 8, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "修改审批分工（仅所有者可保存，保存后立即生效并记录操作）").FontSize(textXs).
				FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		})
		// 默认审批角色
		ui.Text(c, "默认审批岗位").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
		ui.Row(c).FillWidth().Wrap().Gap(6).Margin(3, 0, 0, 0).Children(func() {
			for _, role := range cfg.Roles {
				role := role
				on := cosApprovalHas(ed.Roles, role.Value)
				label := strings.TrimSpace(role.Label)
				if label == "" {
					label = role.Value
				}
				b := ui.ButtonBase(c.Key(s.key("appr-edit-role-"+role.Value))).Shrink(0).Radius(999).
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
					ed.Roles = cosApprovalToggle(ed.Roles, role.Value)
					ed.Confirm, ed.Err, ed.Note = false, "", ""
				}
			}
		})
		// 默认指定成员
		ui.Text(c, "默认审批人（可多选）").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
		ui.Row(c).FillWidth().Wrap().Gap(6).Margin(3, 0, 0, 0).Children(func() {
			for _, m := range cfg.Members {
				m := m
				on := cosApprovalHas(ed.UserIDs, m.ID)
				label := strings.TrimSpace(m.Label)
				if label == "" {
					label = strings.TrimSpace(m.Email)
				}
				if label == "" {
					label = m.ID
				}
				b := ui.ButtonBase(c.Key(s.key("appr-edit-user-"+m.ID))).Shrink(0).Radius(999).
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
					ed.UserIDs = cosApprovalToggle(ed.UserIDs, m.ID)
					ed.Confirm, ed.Err, ed.Note = false, "", ""
				}
			}
		})
		// 分工表编辑
		ui.Text(c, fmt.Sprintf("指定谁批准（%d 条；单独指定的事项只由指定的人批准，优先于默认）", len(ed.Assignments))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(8, 0, 0, 0)
		for i, asg := range ed.Assignments {
			i, asg := i, asg
			actLabel := "其他事项"
			for _, act := range cfg.Actions {
				if strings.TrimSpace(act.Key) == strings.TrimSpace(asg.ActionKey) {
					if l := strings.TrimSpace(act.Label); l != "" {
						actLabel = l
					} else {
						actLabel = "未命名事项"
					}
					break
				}
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(3, 0, 0, 0).Children(func() {
				ui.Text(c, "· "+actLabel+" ← "+strings.TrimSpace(asg.RoleName)+" → "+cosApprovalMemberLabel(cfg.Members, asg.UserID)).
					FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Button(c, "移除").Key(s.key("appr-edit-remove-" + itoa(i))).Shrink(0).OnClick(func() {
					ed.Assignments = append(ed.Assignments[:i], ed.Assignments[i+1:]...)
					ed.Confirm, ed.Err, ed.Note = false, "", ""
				})
			})
		}
		// 新增分工行
		ui.Row(c).FillWidth().Wrap().Gap(6).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			actLabel := "选择事项"
			for _, a := range cfg.Actions {
				if a.Key == ed.NewAction {
					actLabel = strings.TrimSpace(a.Label)
					if actLabel == "" {
						actLabel = "未命名事项"
					}
					break
				}
			}
			ui.PopoverMenuButton(c, actLabel, func(m *ui.Menu) {
				for _, a := range cfg.Actions {
					label := strings.TrimSpace(a.Label)
					if label == "" {
						label = "未命名事项"
					}
					it := m.Item(label).Checked(ed.NewAction == a.Key)
					if it.Chosen() {
						ed.NewAction = a.Key
						ed.Confirm, ed.Err, ed.Note = false, "", ""
					}
				}
			})
			ui.TextInput(c.Key(s.key("appr-edit-new-role")), &ed.NewRoleName).Width(118).Placeholder("岗位名称（仅显示）")
			userLabel := "选择指定人"
			if strings.TrimSpace(ed.NewUserID) != "" {
				userLabel = cosApprovalMemberLabel(cfg.Members, ed.NewUserID)
			}
			ui.PopoverMenuButton(c, userLabel, func(m *ui.Menu) {
				for _, mem := range cfg.Members {
					label := strings.TrimSpace(mem.Label)
					if label == "" {
						label = strings.TrimSpace(mem.Email)
					}
					if label == "" {
						label = mem.ID
					}
					it := m.Item(label).Checked(ed.NewUserID == mem.ID)
					if it.Chosen() {
						ed.NewUserID = mem.ID
						ed.Confirm, ed.Err, ed.Note = false, "", ""
					}
				}
			})
			ui.Button(c, "＋ 添加一条分工").Key(s.key("appr-edit-add")).Shrink(0).OnClick(func() {
				role := strings.TrimSpace(ed.NewRoleName)
				if strings.TrimSpace(ed.NewAction) == "" || role == "" || strings.TrimSpace(ed.NewUserID) == "" {
					ed.Err, ed.Confirm, ed.Note = "新增分工需要选择事项、填写岗位名称并选择审批人", false, ""
					return
				}
				ed.Assignments = append(ed.Assignments, cosApprovalAssignment{
					ActionKey: ed.NewAction, RoleName: role, UserID: ed.NewUserID,
				})
				ed.NewAction, ed.NewRoleName, ed.NewUserID, ed.Err, ed.Confirm, ed.Note = "", "", "", "", false, ""
			})
		})
		// 保存 / 确认 / 重置
		ui.Row(c).FillWidth().Margin(8, 0, 0, 0).AlignItems(ui.Center).Gap(8).Children(func() {
			if ed.Saving {
				ui.Text(c, "保存中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
			} else if ed.Confirm {
				ui.Text(c, "确认保存？保存后立即生效并记录操作。").FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).Wrap()
				ui.Button(c, "取消").Key(s.key("appr-edit-cancel")).Shrink(0).OnClick(func() { ed.Confirm = false })
				ui.Button(c, "确认保存").Key(s.key("appr-edit-confirm")).Shrink(0).OnClick(func() { a.cosApprovalPolicySave(s) })
			} else {
				ui.Text(c, "只修改默认审批人和审批分工；哪些事项必须审批、批准后怎么处理，由系统固定规则决定。").FontSize(textXs).
					TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
				ui.Button(c, "重置").Key(s.key("appr-edit-reset")).Shrink(0).OnClick(func() {
					st.edit = cosApprovalEditFromSettings(&cfg.Settings)
				})
				ui.Button(c, "保存审批设置").Key(s.key("appr-edit-save")).Shrink(0).OnClick(func() {
					if _, err := cosApprovalValidateEdit(cfg, ed); err != nil {
						ed.Err, ed.Confirm, ed.Note = err.Error(), false, ""
						return
					}
					ed.Confirm, ed.Err, ed.Note = true, "", ""
				})
			}
		})
		if ed.Err != "" {
			ui.Text(c, cosHumanErrorText(ed.Err)).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
		}
		if ed.Note != "" {
			ui.Text(c, ed.Note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
		}
	})
}
