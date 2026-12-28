package app

// 7 日交付计划「改期」（2026-12-28）：仅计划发货日。
// 提交 POST .../orders/delivery-plan/reschedule-requests 只生成待审批（不写源端）；
// 批准后后端走 WayLink 预检→PUT planned-ship-date→回读。计划拣货日源端无写口，不提供。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosPlanRsState struct {
	ext, cur, orderNo, customer string
	date, reason                string
	busy                        bool
	err, ok, approvalID         string
}

var cosPlanRsSt *cosPlanRsState

func cosPlanRsGet() *cosPlanRsState {
	if cosPlanRsSt == nil {
		cosPlanRsSt = &cosPlanRsState{}
	}
	return cosPlanRsSt
}

func (c *cosClient) requestPlanReschedule(body map[string]any) (map[string]any, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	raw, _ := json.Marshal(body)
	resp, err := c.do(http.MethodPost,
		fmt.Sprintf("/v1/tenants/%s/app-plugins/%s/orders/delivery-plan/reschedule-requests", tenant, cosAlertsPlugin),
		raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 400 {
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		detail := ""
		if d, ok := m["detail"]; ok {
			detail = fmt.Sprintf("%v", d)
		}
		if detail == "" {
			if t, ok := m["title"]; ok {
				detail = fmt.Sprintf("%v", t)
			}
		}
		if detail == "" {
			detail = strings.TrimSpace(string(b))
		}
		return nil, cosErrf(resp.StatusCode, "改期申请失败（HTTP %d）：%s", resp.StatusCode, detail)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *App) cosPlanRsOpen(s *cosPanel, smp cosDeliveryPlanSample, day string) {
	st := cosPlanRsGet()
	st.ext, st.cur, st.orderNo, st.customer = smp.ExternalID, smp.PlannedShipDate, smp.OrderNo, smp.Customer
	st.date = time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	if strings.TrimSpace(day) == st.date || strings.TrimSpace(day) != "" {
		if d, err := time.Parse("2006-01-02", strings.TrimSpace(day)); err == nil {
			st.date = d.AddDate(0, 0, 1).Format("2006-01-02")
		}
	}
	st.reason, st.busy, st.err, st.ok, st.approvalID = "", false, "", "", ""
}

func (a *App) cosPlanRsSubmit(s *cosPanel) {
	st := cosPlanRsGet()
	if st.busy || st.ext == "" {
		return
	}
	reason := strings.TrimSpace(st.reason)
	if reason == "" {
		st.err = "请填写改期理由。"
		return
	}
	st.busy, st.err, st.ok = true, "", ""
	body := map[string]any{"external_id": st.ext, "new_planned_ship_date": strings.TrimSpace(st.date),
		"reason": reason, "target": "ship"}
	cur, _ := s.client.tenantInfo()
	go func() {
		out, err := s.client.requestPlanReschedule(body)
		a.cosMutateState(s, func() {
			if c2, _ := s.client.tenantInfo(); c2 != cur {
				return
			}
			st.busy = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.approvalID = fmt.Sprint(out["approval_id"])
			st.ok = "已创建待审批 " + st.approvalID + "；批准后才会调用 WayLink 改计划发货日并回读，批准前不写源端。"
		})
	}()
}

// cosPlanRsCard 内联改期表单（在 7 日交付计划卡里展开）。
func (a *App) cosPlanRsCard(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosPlanRsGet()
	if st.ext == "" {
		return
	}
	ui.Column(c).FillWidth().Padding(8).Radius(radiusSm).Border(1, p.Border).Background(p.Muted.Alpha(0.25)).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, "改期（计划发货日）· "+st.ext+" "+(st.customer)).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
		ui.Text(c, "当前计划发货："+orDash(st.cur)+" · 订单 "+orDash(st.orderNo)+"（只改计划发货日，不伪造拣货日）").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(1, 0, 3, 0).Wrap()
		ui.Row(c).FillWidth().Gap(6).Margin(0, 0, 3, 0).Children(func() {
			ui.TextInput(c.Key(s.key("plan-rs-date")), &st.date).Grow(1).MinWidth(0).Placeholder("目标计划发货日 YYYY-MM-DD")
		})
		ui.TextInput(c.Key(s.key("plan-rs-reason")), &st.reason).FillWidth().Margin(0, 0, 3, 0).Placeholder("改期理由（必填，如：仓库产能不足 / 客户要求延后）")
		if st.err != "" {
			ui.Text(c, st.err).FontSize(textXs).TextColor(p.Destructive).Margin(0, 0, 3, 0).Wrap()
		}
		if st.ok != "" {
			ui.Text(c, st.ok).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 0, 3, 0).Wrap()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			sb := ui.PrimaryButton(c, "提交改期审批").Key(s.key("plan-rs-submit"))
			sb.Shrink(0).OnClick(func() { a.cosPlanRsSubmit(s) })
			cb := ui.ButtonBase(c.Key(s.key("plan-rs-cancel"))).Shrink(0).Label("取消")
			cb.Children(func() { ui.Text(c, "取消").FontSize(textXs).TextColor(p.MutedForeground) })
			if cb.Clicked() {
				st.ext, st.err, st.ok = "", "", ""
			}
		})
	})
}
