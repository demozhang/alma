package app

// 无人车旧控制台的两个独立收件入口（2026-12-29 用户反馈「界面优化，页面没有了
// 报警和通知」后恢复）：
//   · 报警：GET /platform/ops-alerts（低电量车辆 + 任务延误），复用 cos_ops_alerts.go
//     的缓存/角标/交看板能力；今日运营/今日工作顶部仍保留横幅；
//   · 通知：GET /inbox?limit=200 过滤 待回复(reply)/接力闸(relay_gate)/待复核(review)，
//     与旧控制台「通知」页同口径；卡片复用 cosTodoCard（含就地两步确认动作）。
// 只对无人车租户显示（盛包仍用合并的「异常」页 = 报警与通知）。
// 盛包/无人车的「通知」都是只读列表 + 已有动作；不新增后端接口、不改写权限。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cosSecOpsAlerts = "ops-alerts"
	cosSecNotify    = "notify"
)

// cosTenantIsUnmanned 当前面板是否无人车租户（按展示名判定，沿用 cos_ops_alerts.go 口径）。
func cosTenantIsUnmanned(s *cosPanel) bool {
	if s == nil || s.client == nil {
		return false
	}
	_, name := s.client.tenantInfo()
	return strings.Contains(name, "无人车")
}

// cosNotifyItems 从收件箱中筛出旧控制台「通知」页的三桶（与 cosTodoNotifyBuckets 同源）。
func cosNotifyItems(in *cosInbox) []cosInboxItem {
	if in == nil {
		return nil
	}
	out := make([]cosInboxItem, 0, len(in.Items))
	for _, it := range in.Items {
		if _, ok := cosTodoNotifyBuckets[it.Bucket]; ok {
			out = append(out, it)
		}
	}
	return out
}

// cosNotifyBadgeCount 侧栏「通知」角标：优先用通知页已加载的 200 条数据，否则先用
// 工作台已加载的 inbox（50 条）估算，进入通知页后自动校准。
func cosNotifyBadgeCount(s *cosPanel) int {
	if s == nil {
		return 0
	}
	in := s.notify
	if in == nil {
		in = s.inbox
	}
	return len(cosNotifyItems(in))
}

// notifyInbox 拉取通知页数据（limit=200，与旧控制台「通知」页同口径）。
func (c *cosClient) notifyInbox(limit int) (*cosInbox, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	c.mu.Lock()
	tenant := strings.TrimSpace(c.tenant)
	c.mu.Unlock()
	if tenant == "" {
		return nil, fmt.Errorf("未登录")
	}
	resp, err := c.do("GET", fmt.Sprintf("/v1/tenants/%s/inbox?limit=%d", tenant, limit), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, cosErrf(resp.StatusCode, "通知拉取失败（HTTP %d）", resp.StatusCode)
	}
	var out cosInbox
	if err := decodeJSONBody(resp.Body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cosNotifyFetch 重新拉取通知页数据（清空旧值 → 加载态 → 租户守卫回写）。
func (a *App) cosNotifyFetch(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	want, _ := s.client.tenantInfo()
	if want == "" {
		return
	}
	a.cosMutateState(s, func() {
		s.notify = nil
		s.notifyErr = ""
		s.notifyTenant = want
		s.notifyLoading = true
	})
	go func() {
		in, err := s.client.notifyInbox(200)
		a.cosMutateState(s, func() {
			if cur, _ := s.client.tenantInfo(); cur != want {
				return
			}
			s.notifyLoading = false
			if err != nil {
				s.notifyErr = err.Error()
				return
			}
			s.notify, s.notifyErr = in, ""
		})
	}()
}

// cosNotifyEnsure 进入通知页时按需拉一次；出错后不自动重试（由页内「重试」/顶栏刷新触发）。
func (a *App) cosNotifyEnsure(s *cosPanel) {
	if s == nil || s.client == nil {
		return
	}
	cur, _ := s.client.tenantInfo()
	if cur == "" || s.notifyLoading {
		return
	}
	if s.notifyTenant != cur || (s.notify == nil && s.notifyErr == "") {
		a.cosNotifyFetch(s)
	}
}

// cosNotifyContent 无人车「通知」独立页：待回复 / 接力闸 / 待复核（来自 /inbox）。
func (a *App) cosNotifyContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	a.cosNotifyEnsure(s)
	cur, _ := s.client.tenantInfo()
	if s.notifyErr != "" && s.notifyTenant == cur {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, "通知读取失败："+s.notifyErr)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("notify-retry")).Shrink(0).OnClick(func() { a.cosNotifyFetch(s) })
			})
		})
		return
	}
	if s.notify == nil || s.notifyTenant != cur {
		cosLoadingLine(c, p)
		return
	}
	items := cosNotifyItems(s.notify)
	ui.Column(c.Key("cos-notify")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("通知 · 待回复 / 接力闸 / 待复核 %d 条（来自巡检和团队；可在这里两步确认办完）", len(items))).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			ui.Button(c, "刷新").Key(s.key("notify-refresh")).Shrink(0).OnClick(func() { a.cosNotifyFetch(s) })
		})
		if len(items) == 0 {
			ui.Text(c, "当前没有待你回、等你接力或待你复核的通知 ✓").
				FontSize(textBody).TextColor(p.MutedForeground).Padding(12)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				for _, it := range items {
					a.cosTodoCard(c, s, it, p)
				}
			})
		})
	})
}

// cosOpsAlertsContent 无人车「报警」独立页：低电量车辆（按在线执行/在线无任务/其他分组）
// + 全部任务延误；复用 cosOpsAlerts 缓存与「交看板」动作，不另起数据源。
func (a *App) cosOpsAlertsContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	if !cosTenantIsUnmanned(s) {
		cosEmptyLine(c, p, "当前租户没有无人车报警。")
		return
	}
	a.cosOpsAlertsEnsure(s, false)
	d := cosOpsAlertsSnapshot()
	if d == nil {
		if err := cosOpsAlertsErr(); err != "" {
			ui.Column(c).Children(func() {
				cosErrLine(c, p, "报警读取失败："+err)
				ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
					ui.Button(c, "重试").Key(s.key("uvd-alerts-retry")).Shrink(0).OnClick(func() {
						a.cosOpsAlertsEnsure(s, true)
					})
				})
			})
			return
		}
		cosLoadingLine(c, p)
		return
	}
	var executing, onlineIdle, others []cosOpsLowBattery
	for _, x := range d.LowBattery {
		switch {
		case x.Executing:
			executing = append(executing, x)
		case x.Online:
			onlineIdle = append(onlineIdle, x)
		default:
			others = append(others, x)
		}
	}
	ui.Column(c.Key("cos-uvd-alerts")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("报警 · 无人车低电量与任务延误（低电量 %d · 任务延误 %d）", d.Counts.LowBattery, d.Counts.TaskDelay)).
				FontSize(textSm).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1)
			rb := ui.ButtonBase(c.Key(s.key("uvd-alerts-refresh"))).Shrink(0).Label("刷新")
			rb.Children(func() { ui.Text(c, "刷新").FontSize(textXs).TextColor(p.MutedForeground) })
			if rb.Clicked() {
				a.cosOpsAlertsEnsure(s, true)
			}
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				ui.Text(c, fmt.Sprintf("数据日期 %s · 阈值：低电量 <%.0f%% · 任务延误 = 计划发车已过 >%d 分钟仍未发车（只读平台数据）",
					d.Day, d.Thresholds.LowBatteryPct, d.Thresholds.TaskDelayMinutes)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 8, 0).Wrap()
				if d.TaskError != "" {
					ui.Text(c, "任务数据读取失败："+d.TaskError).FontSize(textXs).TextColor(p.Destructive).Margin(0, 0, 6, 0).Wrap()
				}
				if d.Counts.Total == 0 {
					ui.Text(c, "当前没有低电量车辆，也没有任务延误 ✓").
						FontSize(textBody).TextColor(p.MutedForeground).Margin(0, 0, 8, 0).Wrap()
					return
				}
				if len(executing) > 0 {
					ui.Text(c, fmt.Sprintf("重点：在线且执行任务（%d 台）", len(executing))).
						FontSize(textSm).FontWeight(600).TextColor(p.Destructive).Margin(0, 0, 4, 0)
					a.cosOpsLowBatteryRows(c, s, p, d, executing, 50)
				}
				if len(onlineIdle) > 0 {
					ui.Text(c, fmt.Sprintf("在线低电 · 当前无任务（%d 台）", len(onlineIdle))).
						FontSize(textSm).FontWeight(600).TextColor(cvIndAmber(p)).Margin(8, 0, 4, 0)
					a.cosOpsLowBatteryRows(c, s, p, d, onlineIdle, 50)
				}
				if len(others) > 0 {
					ui.Text(c, fmt.Sprintf("其他低电量（离线 / 充电 / 无任务，%d 台）", len(others))).
						FontSize(textSm).FontWeight(600).TextColor(p.MutedForeground).Margin(8, 0, 4, 0)
					a.cosOpsLowBatteryRows(c, s, p, d, others, 50)
				}
				if len(d.TaskDelay) > 0 {
					ui.Text(c, fmt.Sprintf("任务延误（%d 条）", len(d.TaskDelay))).
						FontSize(textSm).FontWeight(600).TextColor(cvIndAmber(p)).Margin(10, 0, 4, 0)
					for _, x := range d.TaskDelay {
						ref := cosBoardRef{Kind: "unmanned", RefID: "task_delay:" + x.TaskNo}
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Margin(2, 0, 0, 0).Children(func() {
							ui.Text(c, "· "+x.Text).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2).Wrap()
							a.cosOpsAlertBoardAction(c, s, p, ref, "无人车任务延误 · "+x.TaskNo,
								fmt.Sprintf("%s · %s\n%s\n计划发车 %s · 起点 %s · 终点 %s · 已延误 %d 分钟",
									d.Day, x.TaskNo, x.Text, x.PlannedDepartAt, x.Origin, x.Dest, x.LateMinutes),
								"alma://cos/brief")
						})
					}
				}
				if len(d.Caveats) > 0 {
					cosHumanTechFoldWithLabel(c, p, s.key("uvd-alerts-caveats"), "查看口径说明", strings.Join(d.Caveats, "\n"))
				}
			})
		})
	})
}

// cosOpsAlertHumanText 平台报警文本里的括号状态值改成中文（（offline）→（离线）等），
// 原始文本不直接在主文案上暴露英文。
func cosOpsAlertHumanText(t string) string {
	return strings.NewReplacer(
		"（offline）", "（离线）", "(offline)", "（离线）",
		"（charging）", "（充电中）", "(charging)", "（充电中）",
		"（online）", "（在线）", "(online)", "（在线）",
	).Replace(t)
}
