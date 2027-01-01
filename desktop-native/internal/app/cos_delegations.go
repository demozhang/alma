package app

// 委托 D1（运营中后台重设计 v1 · P0-0 后端；P0-1 第一增量：我的工作三栏可见）。
//
// 数据源（只读）：
//   GET /v1/tenants/{t}/delegations?limit=200
//     → {items:[{id,goal,object_id,ring,rule_id,customer,status,nudge_count,max_nudge,
//                escalated_at,closed_at,close_reason,readback_note,...}],total,counts{...}}
//   status: pending | assigned | suspended | awaiting_readback | closed | escalated
//
// 本文件只做展示与页内跳转：不催办、不改状态、不写数据（催办/回读走流程控制端点，后续切片再接）。
// 进度行统一格式：R10·10720·已催办 n/3·等回读（P0-1 R-14/R-01 口径）。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosDelegation struct {
	ID               string         `json:"id"`
	Source           string         `json:"source"`
	Goal             string         `json:"goal"`
	SuccessCriteria  string         `json:"success_criteria"`
	ObjectType       string         `json:"object_type"`
	ObjectID         string         `json:"object_id"`
	Ring             string         `json:"ring"`
	RuleID           string         `json:"rule_id"`
	Customer         string         `json:"customer"`
	WaitingReason    string         `json:"waiting_reason"`
	WaitingInferred  bool           `json:"waiting_reason_inferred"`
	CapabilityID     string         `json:"capability_id"`
	Status           string         `json:"status"`
	NudgeCount       int            `json:"nudge_count"`
	MaxNudge         int            `json:"max_nudge"`
	EscalateTo       string         `json:"escalate_to"`
	EscalationLevel  int            `json:"escalation_level"`
	ReadbackAttempts int            `json:"readback_attempts"`
	ReadbackNote     string         `json:"readback_note"`
	CloseReason      string         `json:"close_reason"`
	EscalatedAt      string         `json:"escalated_at"`
	ClosedAt         string         `json:"closed_at"`
	CreatedAt        string         `json:"created_at"`
	UpdatedAt        string         `json:"updated_at"`
	DueAt            string         `json:"due_at"`
	SlaDueAt         string         `json:"sla_due_at"`
	RemindAt         string         `json:"remind_at"`
	RemindedAt       string         `json:"reminded_at"`
	Params           map[string]any `json:"params"`
	Constraints      map[string]any `json:"constraints"`
	Resources        map[string]any `json:"resources"`
	CreatedBy        string         `json:"created_by"`
}

type cosDelegationsResp struct {
	Items  []cosDelegation `json:"items"`
	Total  int             `json:"total"`
	Counts map[string]int  `json:"counts"`
}

// cosDelegations 拉当前租户委托列表（只读；limit 上限 200）。
func (c *cosClient) cosDelegations(limit int) (*cosDelegationsResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	resp, err := c.do("GET", fmt.Sprintf("/v1/tenants/%s/delegations?limit=%d", tenant, limit), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 404 {
			return nil, cosErrf(404, "当前租户没有委托数据源")
		}
		return nil, cosErrf(resp.StatusCode, "委托拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosDelegationsResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosDelegationStatusLabel 委托状态人话（与后端状态机一一对应）。
func cosDelegationStatusLabel(status string) string {
	switch status {
	case "pending":
		return "待受托"
	case "assigned":
		return "已受托"
	case "awaiting_readback":
		return "等平台核对"
	case "suspended":
		return "已挂起"
	case "closed":
		return "已核对完成"
	case "escalated":
		return "已提醒上级"
	default:
		return orDash(status)
	}
}

// cosDelegationReadbackLabel 等回读后缀（R-01 逐字格式「等{岗位}回读」）：
// 等仓/等拣配/等验收 → 等仓管回读；其它受控 waiting_reason → 等{X}回读；
// 没有 waiting_reason 时回退「等回读」（不编岗位）。
func cosDelegationReadbackLabel(dg cosDelegation) string {
	switch strings.TrimSpace(dg.WaitingReason) {
	case "等仓", "等拣配", "等验收":
		return "等仓管核对"
	case "等源端回读":
		return "等平台核对"
	case "":
		return "等核对"
	default:
		return strings.TrimSpace(dg.WaitingReason) + "核对"
	}
}

// cosDelegationProgress 统一进度行：R10·10720·已催办 n/3·等仓管回读（R-01/R-14）。
// 计数只取 delegation.nudge_count；仅 awaiting_readback 用「等…回读」后缀，其它状态用状态词。
func cosDelegationProgress(dg cosDelegation) string {
	rule := strings.TrimSpace(dg.RuleID)
	if rule == "" {
		rule = strings.TrimSpace(dg.Ring)
	}
	if rule == "" {
		rule = "委托"
	}
	obj := strings.TrimSpace(dg.ObjectID)
	if obj == "" {
		obj = "—"
	}
	maxN := dg.MaxNudge
	if maxN <= 0 {
		maxN = 3
	}
	suffix := cosDelegationStatusLabel(dg.Status)
	if dg.Status == "awaiting_readback" {
		suffix = cosDelegationReadbackLabel(dg)
	}
	return fmt.Sprintf("%s·%s·已催办 %d/%d·%s", rule, obj, dg.NudgeCount, maxN, suffix)
}

// cosDelegationNudge 主按钮「催办」：POST /delegations/{id}/nudge，计数 +1；
// 第 3 次由后端自动升维（前端不自己算升维，重拉快照取真值）。
func (c *cosClient) cosDelegationNudge(id string) error {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return fmt.Errorf("未登录")
	}
	resp, err := c.do("POST", fmt.Sprintf("/v1/tenants/%s/delegations/%s/nudge", tenant, id), []byte("{}"))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return cosErrf(resp.StatusCode, "催办失败（HTTP %d）", resp.StatusCode)
	}
	return nil
}

// cosDelegationNudgeNow 点「催办」：仅 owner/ops（按钮本身也只给他们）；成功后重拉快照。
func (a *App) cosDelegationNudgeNow(s *cosPanel, id string) {
	st := cosWorkbenchGet()
	if id == "" || st.nudging[id] || s == nil || s.client == nil || s.client.hc == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	st.nudging[id] = true
	st.nudgeErr = ""
	client := s.client
	go func() {
		err := client.cosDelegationNudge(id)
		a.cosMutateState(s, func() {
			delete(st.nudging, id)
			if cur2, _ := client.tenantInfo(); cur2 != cur {
				return
			}
			if err != nil {
				st.nudgeErr = err.Error()
				return
			}
			st.tenant, st.data = "", nil
			a.cosWorkbenchEnsure(s)
		})
	}()
}

// cosDelegationGroups 三栏分组：待你处理（pending/escalated）· Agent 跟进中（已受托/等回读/挂起）·
// 已回读闭单（closed）。未知状态按跟进中展示（不丢数据、不误算闭单）。
func cosDelegationGroups(delegs []cosDelegation) (pending, waiting, closed []cosDelegation) {
	for _, dg := range delegs {
		switch dg.Status {
		case "pending", "escalated":
			pending = append(pending, dg)
		case "closed":
			closed = append(closed, dg)
		default:
			waiting = append(waiting, dg)
		}
	}
	return pending, waiting, closed
}

// cosDelegationTimeLabel 时间短标：今天 HH:MM、其他 M-D HH:MM；空/解析不了就原样（不编）。
func cosDelegationTimeLabel(raw string, now time.Time) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, text)
	if err != nil {
		if len(text) >= 16 {
			return text[:16]
		}
		return text
	}
	loc := now.Location()
	t = t.In(loc)
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return "今天 " + t.Format("15:04")
	}
	return t.Format("1-2 15:04")
}

// cosRoleHomeDelegationRow 三栏委托卡：目标 + 统一进度行 + 编号/客户 + 回读/关单说明 + 「看订单」。
// 只读展示与页内跳转（订单中心按 object_id 搜索定位），不在这里催办/改状态。
func (a *App) cosRoleHomeDelegationRow(c *ui.Context, s *cosPanel, p *theme.Palette,
	dg cosDelegation, now time.Time) {
	wb := cosWorkbenchGet()
	ink := p.Foreground
	switch dg.Status {
	case "escalated":
		ink = cvIndAmber(p)
	case "closed":
		ink = cosIndGreen(p)
	}
	ui.Column(c.Key("rh-deleg-"+dg.ID)).FillWidth().Padding(8, 10).Margin(0, 0, 6, 0).
		Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "委托").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, orDash(dg.Goal)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(2).Wrap()
		})
		ui.Text(c, cosDelegationProgress(dg)).FontSize(textXs).TextColor(ink).Margin(2, 0, 0, 0).Wrap()
		if dg.NudgeCount > 0 {
			// Lead 15:25：卡面必须明示「未送达（渠道未接，D-02）」，别让运营以为已催到人。
			ui.Text(c, fmt.Sprintf("催办未送达（渠道未接，D-02）：仅计数 %d 次，未实际通知本人。", dg.NudgeCount)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
		meta := "编号 " + dg.ID
		if strings.TrimSpace(dg.Customer) != "" {
			meta += " · 客户 " + dg.Customer
		}
		if dg.Status == "escalated" && strings.TrimSpace(dg.EscalateTo) != "" {
			meta += " · 已提醒上级 " + dg.EscalateTo
		}
		if ts := cosDelegationTimeLabel(dg.CreatedAt, now); ts != "" {
			meta += " · 发起 " + ts
		}
		ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if dg.Status != "closed" && strings.TrimSpace(dg.ReadbackNote) != "" {
			ui.Text(c, "核对结果："+cosPlainText(dg.ReadbackNote)).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		}
		if dg.Status == "closed" && strings.TrimSpace(dg.CloseReason) != "" {
			ui.Text(c, "结束："+cosPlainText(dg.CloseReason)).FontSize(textXs).TextColor(cosIndGreen(p)).
				Margin(2, 0, 0, 0).Wrap()
		}
		maxN := dg.MaxNudge
		if maxN <= 0 {
			maxN = 3
		}
		canNudge := s != nil && s.client != nil && s.client.cosCanOperate() &&
			dg.Status != "closed" && dg.Status != "escalated" && dg.NudgeCount < maxN
		if canNudge || strings.TrimSpace(dg.ObjectID) != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				if canNudge {
					wb := cosWorkbenchGet()
					label := "催办"
					if wb.nudging[dg.ID] {
						label = "催办中…"
					}
					if mgBtn(c.Key(s.key("rh-deleg-nudge-"+dg.ID)), p, btnOpt{
						V: btnPrimary, Sm: true, Label: label, Disabled: wb.nudging[dg.ID],
					}).Shrink(0).Clicked() {
						a.cosDelegationNudgeNow(s, dg.ID)
					}
				}
				detailLabel := "看详情"
				if wb.detailOpen[dg.ID] {
					detailLabel = "收起详情"
				}
				ui.Button(c.Key(s.key("rh-deleg-detail-"+dg.ID)), detailLabel).Shrink(0).OnClick(func() {
					a.cosDelegationDetailToggle(s, dg.ID)
				})
				if hint := cosWorkRuleHint(dg.RuleID); hint != "" {
					hintLabel := "下一步建议 ▾"
					if wb.hintOpen[dg.ID] {
						hintLabel = "下一步建议 ▴"
					}
					ui.Button(c.Key(s.key("rh-deleg-hint-"+dg.ID)), hintLabel).Shrink(0).OnClick(func() {
						a.cosDelegationHintToggle(dg.ID)
					})
				}
			})
		}
		if wb.hintOpen[dg.ID] {
			a.cosRoleHomeDelegationHint(c, p, dg)
		}
		if wb.detailOpen[dg.ID] {
			a.cosRoleHomeDelegationDetail(c, s, p, dg)
		}
	})
}

// cosRoleHomeDelegationSection 一栏内的委托小节（标题 + 行）；空则不占位。
func (a *App) cosRoleHomeDelegationSection(c *ui.Context, s *cosPanel, p *theme.Palette,
	title string, delegs []cosDelegation, now time.Time, errText string) {
	if len(delegs) == 0 && errText == "" {
		return
	}
	if errText != "" {
		ui.Text(c, "委托："+errText).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
	}
	if len(delegs) == 0 {
		return
	}
	ui.Text(c, fmt.Sprintf("%s（%d）", title, len(delegs))).FontSize(textXs).FontWeight(600).
		TextColor(p.MutedForeground).Margin(2, 0, 2, 2)
	for _, dg := range delegs {
		a.cosRoleHomeDelegationRow(c, s, p, dg, now)
	}
}
