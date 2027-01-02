package app

// 通知详情「投递记录」折叠（通知投递账 P0，commitment-os 迁移 0102）：
//   GET /v1/tenants/{t}/notifications/{id}/deliveries
//   → {notification_id, items:[{id, channel, status, reason, delivered_at}], count}
// 只读：按通知 id 查投递明细；后端只回当前账号自己的通知（别人的通知 404，不泄漏存在性），
// 平台管理员 403（同 slack/mentions）。频道/状态/原因码翻成中文人话；
// 没记录就直说「暂无投递记录」，不编数。

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type cosNotificationDelivery struct {
	ID          string `json:"id"`
	Channel     string `json:"channel"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	DeliveredAt string `json:"delivered_at"`
}

type cosNotificationDeliveriesResp struct {
	NotificationID string                    `json:"notification_id"`
	Items          []cosNotificationDelivery `json:"items"`
	Count          int                       `json:"count"`
}

// notificationDeliveries 拉某条通知的投递记录（只读）。
func (c *cosClient) notificationDeliveries(notificationID string) (*cosNotificationDeliveriesResp, error) {
	c.mu.Lock()
	tenant := c.tenant
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	id := strings.TrimSpace(notificationID)
	if id == "" {
		return nil, fmt.Errorf("缺少通知编号")
	}
	resp, err := c.do("GET", fmt.Sprintf("/v1/tenants/%s/notifications/%s/deliveries",
		url.PathEscape(tenant), url.PathEscape(id)), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == 403:
		return nil, cosErrf(403, "当前账号不是该租户成员，投递记录仅对租户成员可见")
	case resp.StatusCode == 404:
		return nil, cosErrf(404, "通知不存在或不属于当前账号")
	case resp.StatusCode >= 400:
		return nil, cosErrf(resp.StatusCode, "投递记录拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosNotificationDeliveriesResp
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- 折叠状态（按通知 id 记展开/数据；只读缓存，不清业务状态）----

type cosDeliveryEntry struct {
	loading bool
	err     string
	data    *cosNotificationDeliveriesResp
}

type cosDeliveryState struct {
	open     map[string]bool
	byID     map[string]*cosDeliveryEntry
	fetching map[string]bool
}

var cosDeliverySt *cosDeliveryState

func cosDeliveryGetState() *cosDeliveryState {
	if cosDeliverySt == nil {
		cosDeliverySt = &cosDeliveryState{}
	}
	if cosDeliverySt.open == nil {
		cosDeliverySt.open = map[string]bool{}
	}
	if cosDeliverySt.byID == nil {
		cosDeliverySt.byID = map[string]*cosDeliveryEntry{}
	}
	if cosDeliverySt.fetching == nil {
		cosDeliverySt.fetching = map[string]bool{}
	}
	return cosDeliverySt
}

func (a *App) cosDeliveryEnsure(s *cosPanel, notificationID string) {
	if s == nil || s.client == nil || strings.TrimSpace(notificationID) == "" {
		return
	}
	st := cosDeliveryGetState()
	if st.fetching[notificationID] {
		return
	}
	if e := st.byID[notificationID]; e != nil && (e.data != nil || e.err != "") {
		return
	}
	st.fetching[notificationID] = true
	if st.byID[notificationID] == nil {
		st.byID[notificationID] = &cosDeliveryEntry{}
	}
	st.byID[notificationID].loading = true
	go func() {
		out, err := cosFetchRetry2(func() (*cosNotificationDeliveriesResp, error) {
			return s.client.notificationDeliveries(notificationID)
		})
		if err != nil && a.cosAuthGone(s, err) {
			return
		}
		a.cosMutateState(s, func() {
			st.fetching[notificationID] = false
			e := st.byID[notificationID]
			if e == nil {
				e = &cosDeliveryEntry{}
				st.byID[notificationID] = e
			}
			e.loading = false
			if err != nil {
				e.err, e.data = err.Error(), nil
				return
			}
			e.data, e.err = out, ""
		})
	}()
}

func cosDeliveryChannelLabel(channel string) string {
	switch strings.TrimSpace(channel) {
	case "workbench":
		return "工作台"
	case "notify":
		return "弹窗提醒"
	case "toast":
		return "轻提示"
	case "push":
		return "推送"
	default:
		if strings.TrimSpace(channel) == "" {
			return "未知通道"
		}
		return channel
	}
}

func cosDeliveryReasonLabel(reason string) string {
	switch strings.TrimSpace(reason) {
	case "":
		return ""
	case "priority_not_l2":
		return "非 L2 打断级，仅留痕不打扰"
	case "user_pref_none":
		return "你的通知偏好设为静默"
	case "user_pref_mentions_only":
		return "你的通知偏好只收 @ 提及"
	case "duplicate_event":
		return "同源重复事件，不重复提醒"
	default:
		return reason
	}
}

func cosDeliveryStatusLabel(status, reason string) string {
	var label string
	switch strings.TrimSpace(status) {
	case "delivered":
		label = "已送达"
	case "skipped":
		label = "已跳过"
	case "failed":
		label = "投递失败"
	default:
		if strings.TrimSpace(status) == "" {
			label = "未知状态"
		} else {
			label = status
		}
	}
	if r := cosDeliveryReasonLabel(reason); r != "" {
		return label + " · " + r
	}
	return label
}

// cosMentionDeliveriesBlock 通知卡片底部「投递记录」折叠：展开才拉后端；加载/空/错误/正常四态。
func (a *App) cosMentionDeliveriesBlock(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix, notificationID string) {
	if strings.TrimSpace(notificationID) == "" {
		return
	}
	st := cosDeliveryGetState()
	open := st.open[notificationID]
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		label := "投递记录"
		if open {
			label = "收起投递记录"
		}
		if mgBtn(c.Key(s.key(keyPrefix+"-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: label}).Shrink(0).Clicked() {
			if st.open[notificationID] {
				delete(st.open, notificationID)
			} else {
				st.open[notificationID] = true
				a.cosDeliveryEnsure(s, notificationID)
			}
			// 渲染线程同步改状态；排一帧重画让展开/收起立刻可见。
			go a.update(func() {})
		}
	})
	if !open {
		return
	}
	e := st.byID[notificationID]
	if e == nil || e.loading {
		cosLoadingLine(c, p)
		return
	}
	if e.err != "" {
		cosErrLine(c, p, e.err)
		return
	}
	if e.data == nil || len(e.data.Items) == 0 {
		cosEmptyLine(c, p, "暂无投递记录")
		return
	}
	ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Children(func() {
		for _, d := range e.data.Items {
			line := cosDeliveryChannelLabel(d.Channel) + " · " + cosDeliveryStatusLabel(d.Status, d.Reason)
			if strings.TrimSpace(d.DeliveredAt) != "" {
				line += " · " + cosalertsTime(d.DeliveredAt)
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
	})
}
