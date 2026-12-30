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
	ID               string `json:"id"`
	Source           string `json:"source"`
	Goal             string `json:"goal"`
	SuccessCriteria  string `json:"success_criteria"`
	ObjectType       string `json:"object_type"`
	ObjectID         string `json:"object_id"`
	Ring             string `json:"ring"`
	RuleID           string `json:"rule_id"`
	Customer         string `json:"customer"`
	CapabilityID     string `json:"capability_id"`
	Status           string `json:"status"`
	NudgeCount       int    `json:"nudge_count"`
	MaxNudge         int    `json:"max_nudge"`
	EscalateTo       string `json:"escalate_to"`
	EscalationLevel  int    `json:"escalation_level"`
	ReadbackAttempts int    `json:"readback_attempts"`
	ReadbackNote     string `json:"readback_note"`
	CloseReason      string `json:"close_reason"`
	EscalatedAt      string `json:"escalated_at"`
	ClosedAt         string `json:"closed_at"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
	DueAt            string `json:"due_at"`
}

type cosDelegationsResp struct {
	Items  []cosDelegation `json:"items"`
	Total  int             `json:"total"`
	Counts map[string]int  `json:"counts"`
}

type cosDelegationsState struct {
	tenant  string
	loading bool
	err     string
	data    *cosDelegationsResp
	gen     int
}

var cosDelegationsSt *cosDelegationsState

func cosDelegationsGet() *cosDelegationsState {
	if cosDelegationsSt == nil {
		cosDelegationsSt = &cosDelegationsState{}
	}
	return cosDelegationsSt
}

// cosDelegationsEnsure 我的工作首屏按租户懒加载委托（独立于三块主数据：失败只影响委托小节）。
// 登录门未开的测试/旧通道（无 http client）不发起请求，由测试直接注入状态。
func (a *App) cosDelegationsEnsure(s *cosPanel) {
	st := cosDelegationsGet()
	if s == nil || s.client == nil || s.client.hc == nil || st.loading {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" {
		return
	}
	if st.tenant == cur && (st.data != nil || st.err != "") {
		return
	}
	st.gen++
	gen := st.gen
	st.tenant, st.loading, st.err = cur, true, ""
	client := s.client
	go func() {
		dg, err := client.cosDelegations(200)
		a.cosMutateState(s, func() {
			if cur2, _ := client.tenantInfo(); cur2 != cur || st.gen != gen {
				return
			}
			st.loading = false
			if err != nil {
				st.err, st.data = err.Error(), nil
				return
			}
			st.data, st.err = dg, ""
		})
	}()
}

// cosDelegationsRefresh 刷新/换租户作废重拉（由 cosRoleHomeRefresh 调用）。
func (a *App) cosDelegationsRefresh(s *cosPanel) {
	st := cosDelegationsGet()
	st.tenant, st.data, st.err, st.loading = "", nil, "", false
	st.gen++
	a.cosDelegationsEnsure(s)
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
		return "等回读"
	case "suspended":
		return "已挂起"
	case "closed":
		return "已回读闭单"
	case "escalated":
		return "已升维"
	default:
		return orDash(status)
	}
}

// cosDelegationProgress 统一进度行：R10·10720·已催办 n/3·等回读（R-01/R-14）。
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
	return fmt.Sprintf("%s·%s·已催办 %d/%d·%s", rule, obj, dg.NudgeCount, maxN, cosDelegationStatusLabel(dg.Status))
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
		meta := "编号 " + dg.ID
		if strings.TrimSpace(dg.Customer) != "" {
			meta += " · 客户 " + dg.Customer
		}
		if dg.Status == "escalated" && strings.TrimSpace(dg.EscalateTo) != "" {
			meta += " · 升维到 " + dg.EscalateTo
		}
		if ts := cosDelegationTimeLabel(dg.CreatedAt, now); ts != "" {
			meta += " · 发起 " + ts
		}
		ui.Text(c, meta).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		if dg.Status != "closed" && strings.TrimSpace(dg.ReadbackNote) != "" {
			ui.Text(c, "回读："+dg.ReadbackNote).FontSize(textXs).TextColor(p.MutedForeground).
				Margin(2, 0, 0, 0).Wrap()
		}
		if dg.Status == "closed" && strings.TrimSpace(dg.CloseReason) != "" {
			ui.Text(c, "关单："+dg.CloseReason).FontSize(textXs).TextColor(cosIndGreen(p)).
				Margin(2, 0, 0, 0).Wrap()
		}
		if strings.TrimSpace(dg.ObjectID) != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.Button(c.Key(s.key("rh-deleg-order-"+dg.ID)), "看订单").Shrink(0).OnClick(func() {
					a.cosOpenOrderByNo(s, dg.ObjectID)
				})
			})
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
