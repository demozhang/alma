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

// cosOpsAlertsContent 无人车「报警」独立页：顶部指标带 + 分组卡片（在线执行 / 在线无任务 /
// 其他低电量默认折叠）+ 任务延误卡片 + 口径折叠。复用 cosOpsAlerts 缓存与「交看板」动作，
// 不另起数据源；只读，不自动派车/改任务。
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
		// 顶部标题带（标题 + 口径摘要 + 只读/刷新）
		ui.Row(c).FillWidth().Shrink(0).Padding(12, 12, 2, 12).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "报警 · 无人车低电量与任务延误").
					FontSize(18).FontWeight(600).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				ui.Text(c, fmt.Sprintf("数据日期 %s · 低电量 <%.0f%% · 任务延误 = 计划发车已过 >%d 分钟仍未发车 · 只读平台数据",
					d.Day, d.Thresholds.LowBatteryPct, d.Thresholds.TaskDelayMinutes)).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1).Ellipsis("…")
			})
			g2Badge(c, "只读", p.MutedForeground, ui.Color{}, p.Border)
			ui.Button(c, "刷新").Key(s.key("uvd-alerts-refresh")).Shrink(0).OnClick(func() {
				a.cosOpsAlertsEnsure(s, true)
			})
		})
		// 一排四个指标卡（复用全站 cosMetricStrip：低电量/在线执行/任务延误/数据日期）。
		a.cosMetricStrip(c, p, []cosMetric{
			{Label: "低电量车辆", Value: fmt.Sprintf("%d", len(d.LowBattery)),
				Delta: fmt.Sprintf("在线 %d · 离线/充电 %d", len(executing)+len(onlineIdle), len(others))},
			{Label: "在线执行低电", Value: fmt.Sprintf("%d", len(executing)), Delta: "最需优先处理"},
			{Label: "任务延误", Value: fmt.Sprintf("%d", len(d.TaskDelay)),
				Delta: fmt.Sprintf("计划发车已过 >%d 分钟", d.Thresholds.TaskDelayMinutes)},
			{Label: "数据日期", Value: d.Day, Delta: "只读平台数据"},
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				if d.TaskError != "" {
					ui.Text(c, "任务数据读取失败："+d.TaskError).FontSize(textXs).TextColor(p.Destructive).Margin(0, 0, 6, 0).Wrap()
				}
				if d.Counts.Total == 0 {
					a.cosBriefCard(c, p, func() {
						ui.Text(c, "当前没有低电量车辆，也没有任务延误 ✓").FontSize(textBody).TextColor(p.Foreground).Wrap()
					})
					return
				}
				if len(executing) > 0 {
					a.cosBriefCard(c, p, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, fmt.Sprintf("重点：在线且执行任务（%d 台）", len(executing))).
								FontSize(textSm).FontWeight(600).TextColor(p.Destructive).Grow(1).MinWidth(0).Wrap()
							g2Badge(c, "优先处理", p.Destructive, p.Destructive.Alpha(0.08), p.Destructive.Alpha(0.35))
						})
						ui.Text(c, "这些车辆正在执行任务且电量低于阈值，建议优先安排换车或充电。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 6, 0).Wrap()
						for _, x := range executing {
							a.cosOpsAlertBatteryRow(c, s, p, d, x)
						}
					})
				}
				if len(onlineIdle) > 0 {
					a.cosBriefCard(c, p, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, fmt.Sprintf("在线低电 · 当前无任务（%d 台）", len(onlineIdle))).
								FontSize(textSm).FontWeight(600).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
							g2Badge(c, "建议尽快充电", cvIndAmber(p), ui.Color{}, p.Border)
						})
						ui.Text(c, "在线但当前没有任务，可安排充电或换车，避免接单后带低电出车。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 6, 0).Wrap()
						for _, x := range onlineIdle {
							a.cosOpsAlertBatteryRow(c, s, p, d, x)
						}
					})
				}
				if len(others) > 0 {
					a.cosBriefCard(c, p, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, fmt.Sprintf("其他低电量（离线 / 充电 / 无任务，%d 台）", len(others))).
								FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
							lbl := "展开名单 ▾"
							if cosOpsLowBattExpanded {
								lbl = "收起 ▴"
							}
							tb := ui.ButtonBase(c.Key(s.key("uvd-alerts-others-toggle"))).Shrink(0).Label(lbl)
							tb.Children(func() { ui.Text(c, lbl).FontSize(textXs).TextColor(p.Primary) })
							if tb.Clicked() {
								cosOpsLowBattExpanded = !cosOpsLowBattExpanded
							}
						})
						if !cosOpsLowBattExpanded {
							ui.Text(c, "主要是离线、充电或无任务的停放车辆；需要排查时再展开，避免淹没在线执行车辆。").
								FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
						} else {
							for _, x := range others {
								a.cosOpsAlertBatteryRow(c, s, p, d, x)
							}
						}
					})
				}
				if len(d.TaskDelay) > 0 {
					a.cosBriefCard(c, p, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, fmt.Sprintf("任务延误（%d 条）", len(d.TaskDelay))).
								FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
							g2Badge(c, fmt.Sprintf("已过计划发车 >%d 分钟", d.Thresholds.TaskDelayMinutes), cvIndAmber(p), ui.Color{}, p.Border)
						})
						ui.Text(c, "以下任务超过阈值仍未发车；核实原因后可交看板继续跟进。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 6, 0).Wrap()
						for _, x := range d.TaskDelay {
							a.cosOpsAlertTaskRow(c, s, p, d, x)
						}
					})
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(2, 2, 0, 0).Children(func() {
					ui.Text(c, "本页只读；点「交看板」可交给 Alma 看板长期跟踪，不会自动派车或改任务。").
						FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
					if len(d.Caveats) > 0 {
						ui.Row(c).Shrink(0).Children(func() {
							cosHumanTechFoldWithLabel(c, p, s.key("uvd-alerts-caveats"), "查看口径说明", strings.Join(d.Caveats, "\n"))
						})
					}
				})
			})
		})
	})
}

// cosOpsAlertBatteryRow 报警页的一张低电量车辆行卡（状态徽标 + 文案 + 交看板）。
func (a *App) cosOpsAlertBatteryRow(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts, x cosOpsLowBattery) {
	ref := cosBoardRef{Kind: "unmanned", RefID: "low_battery:" + x.VehicleCode}
	bg := p.Muted.Alpha(0.16)
	border := p.Border.Alpha(0.75)
	if x.Executing {
		bg = p.Destructive.Alpha(0.05)
		border = p.Destructive.Alpha(0.28)
	} else if x.Online {
		bg = cvIndAmber(p).Alpha(0.05)
		border = cvIndAmber(p).Alpha(0.28)
	}
	ui.Column(c).FillWidth().Padding(9, 10, 9, 10).Margin(0, 0, 6, 0).Radius(radiusSm).
		Border(1, border).Background(bg).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			switch {
			case x.Executing:
				g2Badge(c, "执行中", p.Destructive, ui.Color{}, p.Border)
			case x.Online:
				g2Badge(c, "在线", cvIndAmber(p), ui.Color{}, p.Border)
			default:
				g2Badge(c, "离线/充电", p.MutedForeground, ui.Color{}, p.Border)
			}
			ui.Text(c, cosOpsAlertHumanText(x.Text)).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			a.cosOpsAlertBoardAction(c, s, p, ref, "无人车低电量 · "+x.PlateNo,
				fmt.Sprintf("%s · %s\n%s\n电量 %.0f%% · 状态 %s%s", d.Day, x.PlateNo, x.Text, x.BatteryPercent, x.Status,
					map[bool]string{true: " · 维修中", false: ""}[x.InMaintenance]),
				"alma://cos/brief")
		})
		if x.Executing && x.PendingTaskCount > 0 && len(x.TaskNos) > 0 {
			ui.Text(c, "在办任务："+strings.Join(x.TaskNos, "、")).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
	})
}

// cosOpsAlertTaskRow 报警页的一张任务延误行卡（徽标 + 文案 + 计划发车/路线 + 交看板）。
func (a *App) cosOpsAlertTaskRow(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts, x cosOpsTaskDelay) {
	ref := cosBoardRef{Kind: "unmanned", RefID: "task_delay:" + x.TaskNo}
	ui.Column(c).FillWidth().Padding(9, 10, 9, 10).Margin(0, 0, 6, 0).Radius(radiusSm).
		Border(1, cvIndAmber(p).Alpha(0.28)).Background(cvIndAmber(p).Alpha(0.05)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			g2Badge(c, "计划发车已过", cvIndAmber(p), ui.Color{}, p.Border)
			ui.Text(c, cosOpsAlertHumanText(x.Text)).FontSize(textSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			a.cosOpsAlertBoardAction(c, s, p, ref, "无人车任务延误 · "+x.TaskNo,
				fmt.Sprintf("%s · %s\n%s\n计划发车 %s · 起点 %s · 终点 %s · 已延误 %d 分钟",
					d.Day, x.TaskNo, x.Text, x.PlannedDepartAt, x.Origin, x.Dest, x.LateMinutes),
				"alma://cos/brief")
		})
		var meta []string
		if strings.TrimSpace(x.PlannedDepartAt) != "" {
			meta = append(meta, "计划发车 "+cosOpsAlertTime(x.PlannedDepartAt))
		}
		if strings.TrimSpace(x.Origin) != "" || strings.TrimSpace(x.Dest) != "" {
			meta = append(meta, strings.TrimSpace(x.Origin+" → "+x.Dest))
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		}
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

// cosOpsAlertTime 把平台返回的时间格式化成易读的本机时间；无时区的 ISO 串
// （如 2026-12-29T12:30:00）也能显示成 2026-12-29 12:30，不直接裸露 T/秒。
func cosOpsAlertTime(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if out := cosalertsTime(s); out != s {
		return out
	}
	flat := strings.Replace(strings.TrimSuffix(s, "Z"), "T", " ", 1)
	if len(flat) >= 16 {
		return flat[:16]
	}
	return flat
}
