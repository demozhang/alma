package app

// 工作台对话内审批卡（2026-12-31 第 2 批，Orca NativeChatApprovalCard 模式）：
// /chat 的 pending_approvals 是 Approval 体系的真实待批审批（不是确认卡）。直接放在对话流里，
// 批准/驳回走既有 POST /v1/tenants/{t}/approvals/{id}/approve|reject {reviewer,reason}，不新增写口；
// 成功后把 status 写回该消息并落盘，刷新后不再显示可点按钮。审批权限沿用 owner/ops 判定。

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosWBApprovalCards 渲染一条助手消息里的待批审批卡（真实后端字段；不编造 title/detail）。
func (a *App) cosWBApprovalCards(c *ui.Context, s *cosPanel, p *theme.Palette, wb *cosWBState, approvals []cosAIApproval) {
	for _, ap := range approvals {
		ap := ap
		id := strings.TrimSpace(ap.ID)
		if id == "" {
			continue
		}
		label, resolved, pending := cosWBApprovalState(ap)
		canDecide := s != nil && s.client != nil && s.client.cosCanDecide()
		busy := wb != nil && wb.approvalBusy[id]
		errText := ""
		if wb != nil {
			errText = wb.approvalErrors[id]
		}
		ui.Column(c).FillWidth().Shrink(0).Margin(6, 0, 0, 0).Padding(5, 8).Radius(8).
			Border(1, p.Border).Background(p.Card).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if resolved {
					ui.Text(c, "✓").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Shrink(0)
				} else {
					ui.Box(c).Width(6).Height(6).Radius(3).Background(cosWBOrangeInk(p)).Shrink(0)
					ui.Text(c, "待你批准").FontSize(textXs).FontWeight(600).TextColor(cosWBOrangeInk(p)).Shrink(0)
				}
				ui.Text(c, cosWBApprovalTitle(ap)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			if detail := strings.TrimSpace(cosWBApprovalDetail(ap)); detail != "" {
				ui.Text(c, detail).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			}
			meta := make([]string, 0, 2)
			if v := strings.TrimSpace(ap.RequestedAt); v != "" {
				meta = append(meta, "申请 "+cosalertsTime(v))
			}
			if v := strings.TrimSpace(ap.ExpiresAt); v != "" {
				meta = append(meta, "到期 "+cosalertsTime(v))
			}
			if len(meta) > 0 {
				ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).
					Margin(1, 0, 0, 0).Wrap()
			}
			if pending {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
					if !canDecide {
						ui.Text(c, "当前账号仅可查看：请有审批权限的人处理").FontSize(textXs).
							TextColor(p.MutedForeground).Shrink(0).Wrap()
						return
					}
					if mgBtn(c.Key(s.key("wb-appr-approve-"+id)), p, btnOpt{
						V: btnPrimary, Sm: true, Label: "批准", Disabled: busy,
					}).Shrink(0).Clicked() && !busy {
						a.cosWBApprovalDecide(s, ap, true)
					}
					if mgBtn(c.Key(s.key("wb-appr-reject-"+id)), p, btnOpt{
						V: btnGhost, Sm: true, Label: "驳回", Disabled: busy,
					}).Shrink(0).Clicked() && !busy {
						a.cosWBApprovalDecide(s, ap, false)
					}
					if busy {
						ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					}
				})
			}
			if errText != "" {
				ui.Text(c, "失败："+errText).FontSize(textXs).TextColor(p.Destructive).
					Margin(2, 0, 0, 0).Wrap()
			}
		})
	}
}

// cosWBApprovalDecide 批准/驳回一条对话内审批（复用既有 Approval 端点；成功后回写消息状态并落盘）。
func (a *App) cosWBApprovalDecide(s *cosPanel, ap cosAIApproval, approve bool) {
	if s == nil || s.client == nil || s.client.hc == nil || !s.client.cosCanDecide() {
		return
	}
	wb := cosWBGet()
	id := strings.TrimSpace(ap.ID)
	if wb == nil || id == "" || wb.approvalBusy[id] {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	client := s.client
	if wb.approvalBusy == nil {
		wb.approvalBusy = map[string]bool{}
	}
	if wb.approvalErrors == nil {
		wb.approvalErrors = map[string]string{}
	}
	wb.approvalBusy[id] = true
	delete(wb.approvalErrors, id)
	reason := "在工作台对话批准"
	if !approve {
		reason = "在工作台对话驳回"
	}
	go func() {
		err := client.decide(id, approve, reason)
		a.cosMutateState(s, func() {
			delete(wb.approvalBusy, id)
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				wb.approvalErrors[id] = err.Error()
				return
			}
			status := "approved"
			if !approve {
				status = "rejected"
			}
			if cosWBMarkApproval(wb, id, status) {
				cosWBThreadsSavePanel(s, wb)
			}
		})
	}()
}

// cosWBMarkApproval 把成功的决定写回它所在消息里的审批 status；返回是否有消息被更新。
func cosWBMarkApproval(wb *cosWBState, id, status string) bool {
	if wb == nil {
		return false
	}
	for roleKey, msgs := range wb.chat {
		changed := false
		for i := range msgs {
			for j := range msgs[i].Approvals {
				if strings.TrimSpace(msgs[i].Approvals[j].ID) == id {
					msgs[i].Approvals[j].Status = status
					changed = true
				}
			}
		}
		if changed {
			wb.chat[roleKey] = msgs
			return true
		}
	}
	return false
}
