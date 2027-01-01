package app

// 待确认卡（P0-3 前端接入）：我的工作「待你处理·拍板」栏展示 pending 卡；批准/驳回调用后端，
// 成功后重拉工作台快照（卡列表/缓存由后端失效）。只读角色只看不点；渠道 D-02 未接只落页面。
//   POST /v1/tenants/{t}/confirmation-cards/{id}/approve  {}            → 写请求走 business-action-requests 或 not_wired
//   POST /v1/tenants/{t}/confirmation-cards/{id}/reject   {"note": "…"} → 记学习事件，不写业务

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosConfirmationCard struct {
	ID              string         `json:"id"`
	Status          string         `json:"status"`
	Channel         string         `json:"channel"`
	ObjectType      string         `json:"object_type"`
	ObjectID        string         `json:"object_id"`
	OrderNo         string         `json:"order_no"`
	RuleID          string         `json:"rule_id"`
	Ring            string         `json:"ring"`
	ActionType      string         `json:"action_type"`
	Title           string         `json:"title"`
	Summary         string         `json:"summary"`
	Params          map[string]any `json:"params"`
	EffectiveAt     string         `json:"effective_at"`
	Draft           map[string]any `json:"draft"`
	Reason          string         `json:"reason"`
	ApproverRole    string         `json:"approver_role"`
	RemindAt        string         `json:"remind_at"`
	EscalateAt      string         `json:"escalate_at"`
	RemindedAt      string         `json:"reminded_at"`
	EscalatedAt     string         `json:"escalated_at"`
	EscalationLevel int            `json:"escalation_level"`
	EscalateTo      string         `json:"escalate_to"`
	DecidedBy       string         `json:"decided_by"`
	WriteStatus     string         `json:"write_status"`
	WriteError      string         `json:"write_error"`
	LearningRef     string         `json:"learning_ref"`
	CreatedAt       string         `json:"created_at"`
}

// cosCardApprove 返回后端真实 card（含 write_status/write_ref/write_error）。
// 旧后端或测试桩可能只回 {"ok":true} 没有 card：返回 nil,nil，由调用方如实显示「未返回写状态」。
func (c *cosClient) cosCardApprove(id string) (*cosConfirmationCard, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("POST", fmt.Sprintf("/v1/tenants/%s/confirmation-cards/%s/approve", tenant, id), []byte("{}"))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "批准失败（HTTP %d）", resp.StatusCode)
	}
	var out struct {
		Card *cosConfirmationCard `json:"card"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, nil // 已 2xx 但无写状态可读：不把未知说成已写源端。
	}
	return out.Card, nil
}

func (c *cosClient) cosCardReject(id, note string) error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	body, _ := json.Marshal(map[string]string{"note": note})
	resp, err := c.do("POST", fmt.Sprintf("/v1/tenants/%s/confirmation-cards/%s/reject", tenant, id), body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return cosErrf(resp.StatusCode, "驳回失败（HTTP %d）", resp.StatusCode)
	}
	return nil
}

// cosPendingCards 拉待确认卡列表（审批中心入口复用；读时后端会做超时提醒/升维兜底，不自动批准）。
func (c *cosClient) cosPendingCards() ([]cosConfirmationCard, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", "/v1/tenants/"+tenant+"/confirmation-cards?status=pending&limit=50", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有待确认卡数据")
		}
		return nil, cosErrf(resp.StatusCode, "待确认卡拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out struct {
		Items []cosConfirmationCard `json:"items"`
	}
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// cosApprovalCenterCardsInvalidate 审批中心展示同一批待确认卡：处理后清掉旧列表并重拉。
func (a *App) cosApprovalCenterCardsInvalidate(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	ac := cosapprovalcenterGetState()
	ac.cards = nil
	ac.cardsFetched = false
	cur, _ := s.client.tenantInfo()
	if cur != "" && ac.tenant == cur {
		a.cosapprovalcenterFetch(s)
	}
}

// cosCardDecide 点批准/驳回（owner/ops）；成功后重拉快照（后端已让缓存失效）。
func (a *App) cosCardDecide(s *cosPanel, id string, approve bool, note string) {
	st := cosWorkbenchGet()
	if id == "" || st.cardBusy[id] || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.cardBusy[id] = true
	st.cardErr = ""
	if s.client != nil {
		if cur, _ := s.client.tenantInfo(); cur != "" {
			delete(st.cardResults, cur)
		}
	}
	client := s.client
	go func() {
		var err error
		var card *cosConfirmationCard
		if approve {
			card, err = client.cosCardApprove(id)
		} else {
			err = client.cosCardReject(id, note)
		}
		a.cosMutateState(s, func() {
			delete(st.cardBusy, id)
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				st.cardErr = err.Error()
				return
			}
			if st.cardResults == nil {
				st.cardResults = map[string]string{}
			}
			if approve {
				st.cardResults[cur] = cosCardApproveOutcome(card)
			} else {
				st.cardResults[cur] = "已驳回，已记录原因"
			}
			st.tenant, st.data = "", nil
			a.cosWorkbenchEnsure(s)
			a.cosApprovalCenterCardsInvalidate(s)
		})
	}()
}

func cosCardChannelLabel(ch string) string {
	switch strings.TrimSpace(ch) {
	case "page", "":
		return "页面（不会自动发到企业微信或飞书）"
	default:
		return cosPlainText(ch)
	}
}

// cosRoleHomeCardSection 待确认卡小节（只读展示 + 批准/驳回；无假按钮）。
// where=入口名（「我的工作」/「审批中心」），用于驳回留痕文案；两处同源同一批 pending 卡。
func (a *App) cosRoleHomeCardSection(c *ui.Context, s *cosPanel, p *theme.Palette,
	cards []cosConfirmationCard, errText string, where string) {
	wb := cosWorkbenchGet()
	cur := ""
	if s != nil && s.client != nil {
		cur, _ = s.client.tenantInfo()
	}
	if res := strings.TrimSpace(wb.cardResults[cur]); res != "" {
		ui.Text(c, "✓ "+res).FontSize(textXs).TextColor(cosIndGreen(p)).Wrap().Margin(0, 0, 6, 0)
	}
	if len(cards) == 0 && errText == "" {
		return
	}
	if errText != "" {
		ui.Text(c, "待确认卡："+errText).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	}
	if len(cards) == 0 {
		return
	}
	ui.Text(c, fmt.Sprintf("待确认卡（%d）", len(cards))).FontSize(textXs).FontWeight(600).
		TextColor(p.MutedForeground).Margin(2, 0, 2, 2)
	for i := range cards {
		card := cards[i]
		ui.Column(c.Key("rh-card-"+card.ID)).FillWidth().Padding(8, 10).Margin(0, 0, 6, 0).
			Radius(radiusSm).Border(1, p.Border).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "待确认").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Text(c, orDash(card.Title)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(2).Wrap()
			})
			obj := card.OrderNo
			if strings.TrimSpace(obj) == "" {
				obj = card.ObjectID
			}
			objLabel := cosHumanObjectLabel(card.ObjectType, obj)
			if strings.TrimSpace(objLabel) == "" {
				objLabel = "待处理事项"
			}
			if act := strings.TrimSpace(card.ActionType); act != "" {
				objLabel += " · 要办的事：" + cosPlainText(act)
			}
			ui.Text(c, objLabel).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, "补充信息："+cosPlainParamsText(card.Params)+" · 生效日期 "+orDash(card.EffectiveAt)+
				" · 确认人 "+orDash(cosPlainText(card.ApproverRole))).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			ui.Text(c, "送达方式："+cosCardChannelLabel(card.Channel)).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			if strings.TrimSpace(card.Summary) != "" {
				ui.Text(c, "说明："+cosPlainText(card.Summary)).FontSize(textXs).TextColor(p.Foreground).Margin(1, 0, 0, 0).Wrap()
			}
			esc := "确认人 " + orDash(cosPlainText(card.ApproverRole))
			if card.RemindAt != "" {
				esc += " · 提醒 " + cosalertsTime(card.RemindAt)
			}
			if card.EscalatedAt != "" || card.EscalationLevel > 0 {
				esc += fmt.Sprintf(" · 已升级提醒（第 %d 级 → %s）", card.EscalationLevel, orDash(card.EscalateTo))
			} else if card.RemindedAt != "" {
				esc += " · 已提醒"
			}
			esc += " · 超时不自动批准"
			ui.Text(c, esc).FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 0, 0).Wrap()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				if s != nil && s.client != nil && s.client.cosCanOperate() {
					label := "批准"
					if wb.cardBusy[card.ID] {
						label = "处理中…"
					}
					if mgBtn(c.Key(s.key("rh-card-approve-"+card.ID)), p, btnOpt{
						V: btnPrimary, Sm: true, Label: label, Disabled: wb.cardBusy[card.ID],
					}).Shrink(0).Clicked() {
						a.cosCardDecide(s, card.ID, true, "")
					}
					if mgBtn(c.Key(s.key("rh-card-reject-"+card.ID)), p, btnOpt{
						V: btnGhost, Sm: true, Label: "驳回", Disabled: wb.cardBusy[card.ID],
					}).Shrink(0).Clicked() {
						a.cosCardDecide(s, card.ID, false, "在「"+where+"」驳回")
					}
				} else {
					ui.Text(c, "当前账号仅可查看：请有审批权限的人确认").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
				if strings.TrimSpace(card.ObjectID) != "" {
					ui.Button(c.Key(s.key("rh-card-order-"+card.ID)), "看订单").Shrink(0).OnClick(func() {
						a.cosOpenOrderByNo(s, card.ObjectID)
					})
				}
			})
			raw := cosHumanJSON(map[string]any{
				"card_id": card.ID, "object_type": card.ObjectType, "object_id": card.ObjectID,
				"rule_id": card.RuleID, "action_type": card.ActionType, "params": card.Params,
				"effective_at": card.EffectiveAt, "approver_role": card.ApproverRole,
			})
			cosHumanTechFold(c, p, "rh-card-"+card.ID, raw)
		})
	}
}
