package app

// 业务规则写操作（2026-12-29 P0-① 原生统一壳）：
//   POST /v1/tenants/{t}/app-plugins/shengbao-waylink/alerts/rules/proposals
//     body {rules:[{id, enabled?, owner?, owner_user_id?, threshold_days?, workflow_id?}],
//           reason, evidence:[]}
//   → 只创建 pending 审批（不直接改规则）；批准后由 approvals 自动应用并回读。
//
// 权限：仅 br.can_manage（owner/ops；服务端 require_card_writer 兜底），viewer 只读。
// 负责人账号从 /auth/users 取当前租户 active 成员（过滤 tenant_id，不跨租户）；
// 读取失败时不发 owner_user_id（保留原绑定），其余字段可改。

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

type cosRuleWorkflow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type cosRuleProposalResp struct {
	OK         bool   `json:"ok"`
	ApprovalID string `json:"approval_id"`
	Status     string `json:"status"`
	Action     string `json:"action"`
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	IDReplay   bool   `json:"idempotent_replay"`
	Message    string `json:"message"`
}

type cosRuleEdit struct {
	Enabled       bool
	Owner         string
	OwnerUserID   string
	ThresholdDays string
	WorkflowID    string
}

func cosRuleEditFrom(r cosBusinessRule) cosRuleEdit {
	days := ""
	if r.ThresholdDays != nil {
		days = strconv.Itoa(*r.ThresholdDays)
	}
	return cosRuleEdit{
		Enabled:       cosRuleEnabled(r),
		Owner:         strings.TrimSpace(r.Owner),
		OwnerUserID:   strings.TrimSpace(r.OwnerUserID),
		ThresholdDays: days,
		WorkflowID:    strings.TrimSpace(r.WorkflowID),
	}
}

func cosRuleEditPtr(e cosRuleEdit) *cosRuleEdit { return &e }

func cosRuleAccountsForTenant(users []cosMember, tenant string) []cosMember {
	tenant = strings.TrimSpace(tenant)
	out := make([]cosMember, 0, len(users))
	for _, u := range users {
		if strings.EqualFold(strings.TrimSpace(u.Status), "active") && strings.TrimSpace(u.TenantID) == tenant {
			out = append(out, u)
		}
	}
	return out
}

// cosRuleAccountLabel 负责人账号展示：显示名/邮箱/ID；未绑定/不在 active 成员如实写。
func cosRuleAccountLabel(accounts []cosMember, id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "未绑定账号（只留文字，不 @ 人）"
	}
	for _, u := range accounts {
		if strings.TrimSpace(u.ID) == id {
			for _, v := range []string{u.DisplayName, u.Name, u.Email, u.ID} {
				if s := strings.TrimSpace(v); s != "" {
					return s
				}
			}
		}
	}
	if len(accounts) == 0 {
		return id
	}
	return id + "（不在 active 成员里，请重选）"
}

func cosRuleWorkflowLabel(r cosBusinessRule, id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "不关联流程"
	}
	for _, w := range r.AvailableWorkflows {
		if strings.TrimSpace(w.ID) == id {
			if n := strings.TrimSpace(w.Name); n != "" {
				return n
			}
		}
	}
	if strings.TrimSpace(r.WorkflowID) == id && strings.TrimSpace(r.WorkflowName) != "" {
		return strings.TrimSpace(r.WorkflowName)
	}
	return id
}

// cosRuleBuildUpdate 只生成变更字段（后端 extra=forbid；未变更的不传，避免无意义提案）。
// 返回 map 仅含 id 时表示没有修改内容。
func cosRuleBuildUpdate(r cosBusinessRule, ed cosRuleEdit, accountsLoaded bool) (map[string]any, error) {
	update := map[string]any{"id": r.ID}
	if ed.Enabled != cosRuleEnabled(r) {
		update["enabled"] = ed.Enabled
	}
	owner := strings.TrimSpace(ed.Owner)
	if owner == "" {
		return nil, fmt.Errorf("规则 %s 的负责人不能为空", r.ID)
	}
	if len([]rune(owner)) > 60 {
		return nil, fmt.Errorf("规则 %s 的负责人不能超过 60 字", r.ID)
	}
	if owner != strings.TrimSpace(r.Owner) {
		update["owner"] = owner
	}
	if accountsLoaded {
		uid := strings.TrimSpace(ed.OwnerUserID)
		if uid != strings.TrimSpace(r.OwnerUserID) {
			update["owner_user_id"] = uid
		}
	}
	if r.ThresholdDays != nil {
		raw := strings.TrimSpace(ed.ThresholdDays)
		days, err := strconv.Atoi(raw)
		if err != nil || days < 1 || days > 365 {
			return nil, fmt.Errorf("规则 %s 的天数阈值必须是 1–365 的整数", r.ID)
		}
		if days != *r.ThresholdDays {
			update["threshold_days"] = days
		}
	}
	wf := strings.TrimSpace(ed.WorkflowID)
	if wf != strings.TrimSpace(r.WorkflowID) {
		update["workflow_id"] = wf
	}
	return update, nil
}

// ---- 客户端 ----

func (c *cosClient) cosRuleAccountsFor(tenant string) ([]cosMember, error) {
	b, err := c.cosGlobalGetBytes("/auth/users")
	if err != nil {
		return nil, err
	}
	resp, err := cosDecodeSource[cosMembersResp](b)
	if err != nil {
		return nil, err
	}
	return cosRuleAccountsForTenant(resp.Users, tenant), nil
}

func cosRuleProposalError(status int, raw []byte) error {
	msg := ""
	var pe struct {
		Detail any    `json:"detail"`
		Title  string `json:"title"`
	}
	if json.Unmarshal(raw, &pe) == nil {
		switch d := pe.Detail.(type) {
		case string:
			msg = strings.TrimSpace(d)
		case []any:
			parts := make([]string, 0, len(d))
			for _, it := range d {
				switch x := it.(type) {
				case string:
					if s := strings.TrimSpace(x); s != "" {
						parts = append(parts, s)
					}
				case map[string]any:
					if s, _ := x["msg"].(string); strings.TrimSpace(s) != "" {
						parts = append(parts, strings.TrimSpace(s))
					}
				}
			}
			msg = strings.Join(parts, "；")
		}
		if msg == "" {
			msg = strings.TrimSpace(pe.Title)
		}
	}
	if msg == "" {
		msg = fmt.Sprintf("提交规则修改审批失败（HTTP %d）", status)
	}
	return cosErrf(status, "%s", msg)
}

func (c *cosClient) cosProposeRuleChangesFor(tenant string, rules []map[string]any, reason string) (*cosRuleProposalResp, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	body, err := json.Marshal(map[string]any{
		"rules":    rules,
		"reason":   strings.TrimSpace(reason),
		"evidence": []string{},
	})
	if err != nil {
		return nil, err
	}
	path := "/v1/tenants/" + url.PathEscape(tenant) + "/app-plugins/" + cosAlertsPlugin + "/alerts/rules/proposals"
	resp, err := c.do("POST", path, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, cosRuleProposalError(resp.StatusCode, raw)
	}
	var out cosRuleProposalResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 状态辅助 ----

func (st *cosrulesState) editFor(r cosBusinessRule) *cosRuleEdit {
	if st.edits == nil {
		st.edits = map[string]*cosRuleEdit{}
	}
	if e, ok := st.edits[r.ID]; ok {
		return e
	}
	e := cosRuleEditFrom(r)
	st.edits[r.ID] = &e
	return &e
}

func cosrulesInitEdits(br *cosBusinessRules) map[string]*cosRuleEdit {
	out := map[string]*cosRuleEdit{}
	if br == nil {
		return out
	}
	for _, r := range br.Rules {
		e := cosRuleEditFrom(r)
		out[r.ID] = &e
	}
	return out
}

func (a *App) cosRuleSubmit(s *cosPanel, r cosBusinessRule) {
	st := cosrulesGetState()
	if st.submittingID != "" {
		return
	}
	ed := st.editFor(r)
	update, err := cosRuleBuildUpdate(r, *ed, st.accountsLoaded)
	if err != nil {
		st.submitErr, st.submitErrRule, st.note = err.Error(), r.ID, ""
		return
	}
	if len(update) <= 1 {
		st.submitErr, st.submitErrRule, st.note = "没有修改内容", r.ID, ""
		return
	}
	cur, _ := s.client.tenantInfo()
	reason := strings.TrimSpace(st.reason)
	if reason == "" {
		reason = "规则管理页提交修改（需审批）"
	}
	st.submittingID, st.submitErr, st.submitErrRule, st.note = r.ID, "", "", ""
	go func() {
		resp, err := s.client.cosProposeRuleChangesFor(cur, []map[string]any{update}, reason)
		if err != nil && a.cosAuthGone(s, err) {
			a.cosMutateState(s, func() { st.submittingID = "" })
			return
		}
		a.cosMutateState(s, func() {
			st.submittingID = ""
			if st.tenant != cur {
				return
			}
			if err != nil {
				st.submitErr, st.submitErrRule = err.Error(), r.ID
				return
			}
			st.submitErr, st.submitErrRule, st.reason = "", "", ""
			// 提交只生成待审批，规则当前值未变：编辑态回到当前值，避免误以为已生效。
			e := cosRuleEditFrom(r)
			st.edits[r.ID] = &e
			msg := strings.TrimSpace(resp.Message)
			if msg == "" {
				msg = "已生成规则参数待审批；批准前规则不会改变，批准后自动应用并回读。"
			}
			id := strings.TrimSpace(resp.ApprovalID)
			if id == "" {
				id = "（未返回编号）"
			}
			// API message 已含「批准前规则不会改变，批准后自动应用并回读」，不重复拼接。
			st.note = "已提交规则修改审批 " + id + "：" + msg
		})
	}()
}

func (a *App) cosRuleEditForm(c *ui.Context, s *cosPanel, p *theme.Palette, r cosBusinessRule) {
	st := cosrulesGetState()
	ed := st.editFor(r)
	ui.Column(c.Key("cos-rule-edit-"+r.ID)).FillWidth().Padding(8).Margin(8, 0, 0, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "修改规则设置（提交审批后生效，不直接改）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		// 启用/停用
		ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if sCheckbox(c.Key(s.key("rule-enabled-"+r.ID)), p, "启用", ed.Enabled, false) {
				ed.Enabled = !ed.Enabled
			}
		})
		// 负责人岗位/提醒文案
		ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "负责人岗位/提醒").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(88)
			ui.TextInput(c.Key(s.key("rule-owner-"+r.ID)), &ed.Owner).Grow(1).MinWidth(0).
				Placeholder("1–60 字，如：" + orDash(strings.TrimSpace(r.DefaultOwner)))
		})
		if def := strings.TrimSpace(r.DefaultOwner); def != "" {
			ui.Text(c, "默认："+def).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 96, 0, 0).Wrap()
		}
		// 通知账号
		if st.accountsLoaded {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "通知账号").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(88)
				ui.PopoverMenuButton(c, cosRuleAccountLabel(st.accounts, ed.OwnerUserID), func(m *ui.Menu) {
					it := m.Item("未绑定账号（只留文字，不 @ 人）").Checked(strings.TrimSpace(ed.OwnerUserID) == "")
					if it.Chosen() {
						ed.OwnerUserID = ""
					}
					for _, acc := range st.accounts {
						label := strings.TrimSpace(acc.DisplayName)
						if label == "" {
							label = strings.TrimSpace(acc.Email)
						}
						if label == "" {
							label = acc.ID
						}
						if e := strings.TrimSpace(acc.Email); e != "" && e != label {
							label += " · " + e
						}
						it := m.Item(label).Checked(strings.TrimSpace(ed.OwnerUserID) == acc.ID)
						if it.Chosen() {
							ed.OwnerUserID = acc.ID
						}
					}
				})
			})
			ui.Text(c, "绑定本租户在用账号：保存时同步已有待办负责人，并在频道日报 @ 出；没有合适账号先去「成员与角色」邀请。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 96, 0, 0).Wrap()
		} else if st.accountsErr != "" {
			ui.Text(c, "账号列表读取失败，保留原绑定："+cosRuleAccountLabel(nil, ed.OwnerUserID)+"（"+cosHumanErrorText(st.accountsErr)+"）").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
		// 阈值天数（仅阈值规则）
		if r.ThresholdDays != nil {
			ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "预警时点").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(88)
				ui.TextInput(c.Key(s.key("rule-days-"+r.ID)), &ed.ThresholdDays).Width(64).Placeholder("天数")
				ui.Text(c, fmt.Sprintf("天（1–365；默认 %s 天）", intOrDash(r.DefaultThresholdDays))).FontSize(textXs).
					TextColor(p.MutedForeground).Shrink(0)
			})
		}
		// 关联工作流程
		ui.Row(c).FillWidth().Margin(4, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "关联工作流程").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(88)
			if len(r.AvailableWorkflows) > 0 {
				ui.PopoverMenuButton(c, cosRuleWorkflowLabel(r, ed.WorkflowID), func(m *ui.Menu) {
					it := m.Item("不关联流程").Checked(strings.TrimSpace(ed.WorkflowID) == "")
					if it.Chosen() {
						ed.WorkflowID = ""
					}
					for _, w := range r.AvailableWorkflows {
						label := strings.TrimSpace(w.Name)
						if label == "" {
							label = w.ID
						}
						it := m.Item(label).Checked(strings.TrimSpace(ed.WorkflowID) == strings.TrimSpace(w.ID))
						if it.Chosen() {
							ed.WorkflowID = w.ID
						}
					}
				})
			} else {
				ui.Text(c, "暂无可执行流程模板（当前："+cosRuleWorkflowLabel(r, ed.WorkflowID)+"）").FontSize(textXs).
					TextColor(p.MutedForeground).Grow(1).Wrap()
			}
		})
		if len(r.AvailableWorkflows) > 0 {
			ui.Text(c, "触发后由履约值班 Agent 巡检建流程实例并在待办页办理；不自动改订单、不外发。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 96, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().Margin(6, 0, 0, 0).AlignItems(ui.Center).Gap(8).Children(func() {
			if st.submittingID == r.ID {
				ui.Text(c, "提交中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
			} else {
				ui.Text(c, "只提交待审批；批准前规则不变。").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Button(c, "重置").Key(s.key("rule-reset-" + r.ID)).Shrink(0).OnClick(func() {
					e := cosRuleEditFrom(r)
					st.edits[r.ID] = &e
					st.submitErr, st.submitErrRule, st.note = "", "", ""
				})
				ui.Button(c, "提交修改审批").Key(s.key("rule-submit-" + r.ID)).Shrink(0).OnClick(func() {
					a.cosRuleSubmit(s, r)
				})
			}
		})
		if st.submitErr != "" && st.submitErrRule == r.ID {
			ui.Text(c, cosHumanErrorText(st.submitErr)).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
		}
	})
}

func intOrDash(p *int) string {
	if p == nil {
		return "—"
	}
	return strconv.Itoa(*p)
}
