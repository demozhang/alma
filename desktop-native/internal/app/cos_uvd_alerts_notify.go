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
		cosOrcaHeader(c, s, p, "notify", "通知", fmt.Sprintf("待回复 / 接力闸 / 待复核 %d 条（来自巡检和团队；可在这里两步确认办完）", len(items)), "", nil, nil, "", nil, func() {
			if mgBtn(c.Key(s.key("notify-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
				a.cosNotifyFetch(s)
			}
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
	a.cosBoardSyncEnsureIfAvailable(s, false)
	d := cosOpsAlertsSnapshot()
	if d == nil {
		if err := cosOpsAlertsErr(); err != "" {
			ui.Column(c).Children(func() {
				cosErrLine(c, p, "报警读取失败："+err)
				ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
					ui.Button(c, "重试").Key(s.key("uvd-alerts-retry")).Shrink(0).OnClick(func() {
						a.cosOpsAlertsEnsure(s, true)
						a.cosBoardSyncEnsureIfAvailable(s, true)
					})
				})
			})
			return
		}
		cosLoadingLine(c, p)
		return
	}
	executing, onlineIdle, others := cosOpsSplitLowBattery(d)
	execN, idleN, delayN, unloadN, otherN := cosOpsAlertCategoryCounts(d)
	ui.Column(c.Key("cos-uvd-alerts")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		cosOrcaHeader(c, s, p, "uvd-alerts", "报警", cosOpsAlertsHeaderMeta(d), "", nil, nil, "", nil, func() {
			if mgBtn(c.Key(s.key("uvd-alerts-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
				a.cosOpsAlertsEnsure(s, true)
				a.cosBoardSyncEnsureIfAvailable(s, true)
			}
		})
		// 一排四个指标卡（复用全站 cosMetricStrip：低电量/在线执行/任务延误/待卸货；数据日在标题带）。
		// 阈值不再挤在标题带（窄栏会被截断），而是跟着对应指标显示；标题带只留数据日。
		lowDelta := fmt.Sprintf("在线 %d · 离线/充电 %d", execN+idleN, otherN)
		if d.Thresholds.LowBatteryPct > 0 {
			lowDelta = fmt.Sprintf("低电 <%.0f%% · %s", d.Thresholds.LowBatteryPct, lowDelta)
		}
		delayDelta := "计划发车已过"
		if d.Thresholds.TaskDelayMinutes > 0 {
			delayDelta = fmt.Sprintf("计划发车已过 >%d 分钟", d.Thresholds.TaskDelayMinutes)
		}
		unloadDelta := "核对后确认两次"
		if d.Thresholds.UnloadWaitMinutes > 0 {
			unloadDelta = fmt.Sprintf("等待超 %.0f 分钟标红 · 核对后确认两次", d.Thresholds.UnloadWaitMinutes)
		}
		a.cosMetricStrip(c, p, []cosMetric{
			{Label: "低电量车辆", Value: fmt.Sprintf("%d", cosOpsLowBatteryTotal(d)), Delta: lowDelta},
			{Label: "在线执行低电", Value: fmt.Sprintf("%d", execN), Delta: "最需优先处理"},
			{Label: "任务延误", Value: fmt.Sprintf("%d", delayN), Delta: delayDelta},
			{Label: "待卸货", Value: fmt.Sprintf("%d", unloadN), Delta: unloadDelta},
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(12).Children(func() {
				// 交看板的常驻行内反馈（与今日运营报警横幅同一口径，不只依赖底部 4 秒 toast）。
				if note := strings.TrimSpace(s.boardNote); note != "" {
					ink := p.MutedForeground
					switch s.boardNoteTone {
					case "ok":
						ink = cosIndGreen(p)
					case "err":
						ink = p.Destructive
					}
					ui.Text(c, note).FontSize(textXs).TextColor(ink).Margin(0, 0, 6, 0).Wrap()
				}
				if d.TaskError != "" {
					ui.Text(c, "任务数据读取失败："+d.TaskError).FontSize(textXs).TextColor(p.Destructive).Margin(0, 0, 6, 0).Wrap()
				}
				if cosOpsAlertsAllClear(d) {
					a.cosBriefCard(c, p, func() {
						ui.Text(c, "当前没有低电量车辆，也没有任务延误或待卸货 ✓").FontSize(textBody).TextColor(p.Foreground).Wrap()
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
						ui.Text(c, "以下任务已超过规定时间还没发车；核实原因后可交看板继续跟进。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 6, 0).Wrap()
						for _, x := range cosOpsSortTaskDelays(d.TaskDelay) {
							a.cosOpsAlertTaskRow(c, s, p, d, x)
						}
					})
				}
				// 待卸货卡（到站未卸 / 完成缺卸货确认；旧服务端缺 pending_unload 时数量为 0，不渲染）。
				if unloadN > 0 || len(d.PendingUnload) > 0 {
					a.cosBriefCard(c, p, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, fmt.Sprintf("待卸货（%d 条）", unloadN)).
								FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
							if d.Thresholds.UnloadWaitMinutes > 0 {
								g2Badge(c, fmt.Sprintf("等待超 %.0f 分钟标红", d.Thresholds.UnloadWaitMinutes),
									cvIndAmber(p), ui.Color{}, p.Border)
							}
						})
						ui.Text(c, "这些车已经到站，或任务已被平台标记完成，但还没确认卸货。负责人或运营核对车牌后点「确认已卸货」；为避免误点需要点两次，确认结果以车辆平台为准；其他人只能查看。").
							FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 6, 0).Wrap()
						a.cosOpsAlertUnloadRows(c, s, p, d, 0)
						if unloadN > 0 && len(d.PendingUnload) == 0 {
							ui.Text(c, "待卸货清单暂时没拿到，可以点右上角刷新重试。").FontSize(textXs).
								TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
						}
						if _, _, msg := cosOpsAlertsConfirmState(); msg != "" {
							ink := p.MutedForeground
							if strings.HasPrefix(msg, "没能确认已卸货") {
								ink = p.Destructive
							}
							ui.Text(c, msg).FontSize(textXs).TextColor(ink).Margin(4, 0, 0, 0).Wrap()
						}
					})
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(2, 2, 0, 0).Children(func() {
					ui.Text(c, "这里不会派车，也不会改动任务；「交看板」只是放进跟进看板继续跟踪。确认卸货需要负责人或运营核对车牌后点两次，确认后会再向车辆平台核实。").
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
	ui.Column(c).FillWidth().Padding(10, 12).Margin(0, 0, 8, 0).Radius(radiusMd).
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
			main := cosOpsAlertHumanText(x.Text)
			if strings.TrimSpace(main) == "" {
				main = fmt.Sprintf("%s 电量 %.0f%%", orDash(strings.TrimSpace(x.PlateNo)), x.BatteryPercent)
			}
			ui.Text(c, main).FontSize(textBody).LineHeight(lhSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			a.cosOpsAlertBoardAction(c, s, p, ref, "无人车低电量 · "+x.PlateNo,
				fmt.Sprintf("%s · %s\n%s\n电量 %.0f%% · 状态 %s%s", d.Day, x.PlateNo, x.Text, x.BatteryPercent, cosOpsLowBatteryStatusLabel(x.Status),
					map[bool]string{true: " · 维修中", false: ""}[x.InMaintenance]),
				"alma://cos/brief")
		})
		meta := make([]string, 0, 3)
		if plate := strings.TrimSpace(x.PlateNo); plate != "" {
			meta = append(meta, "车牌 "+plate)
		}
		meta = append(meta, fmt.Sprintf("电量 %.0f%%", x.BatteryPercent))
		if st := strings.TrimSpace(x.Status); st != "" {
			meta = append(meta, "状态 "+cosOpsLowBatteryStatusLabel(st))
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(5, 0, 0, 0).Wrap()
		if len(x.TaskNos) > 0 {
			ui.Text(c, "在办任务："+strings.Join(x.TaskNos, "、")).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		} else if x.PendingTaskCount > 0 {
			ui.Text(c, fmt.Sprintf("在办任务：%d 个（单号未返回）", x.PendingTaskCount)).FontSize(cosTextMeta).
				TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	})
}

// cosOpsAlertTaskRow 报警页的一张任务延误行卡（徽标 + 文案 + 计划发车/路线 + 交看板）。
func (a *App) cosOpsAlertTaskRow(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosOpsAlerts, x cosOpsTaskDelay) {
	ref := cosBoardRef{Kind: "unmanned", RefID: "task_delay:" + x.TaskNo}
	ui.Column(c).FillWidth().Padding(10, 12).Margin(0, 0, 8, 0).Radius(radiusMd).
		Border(1, cvIndAmber(p).Alpha(0.28)).Background(cvIndAmber(p).Alpha(0.05)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			g2Badge(c, "计划发车已过", cvIndAmber(p), ui.Color{}, p.Border)
			main := cosOpsAlertHumanText(x.Text)
			if strings.TrimSpace(main) == "" {
				main = fmt.Sprintf("%s 已延误 %d 分钟仍未发车", orDash(strings.TrimSpace(x.TaskNo)), x.LateMinutes)
			}
			ui.Text(c, main).FontSize(textBody).LineHeight(lhSm).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			a.cosOpsAlertBoardAction(c, s, p, ref, "无人车任务延误 · "+x.TaskNo,
				fmt.Sprintf("%s · %s\n%s\n计划发车 %s · 起点 %s · 终点 %s · 已延误 %d 分钟",
					d.Day, x.TaskNo, x.Text, x.PlannedDepartAt, x.Origin, x.Dest, x.LateMinutes),
				"alma://cos/brief")
		})
		var meta []string
		if no := strings.TrimSpace(x.TaskNo); no != "" {
			meta = append(meta, "任务 "+no)
		}
		if x.LateMinutes > 0 {
			meta = append(meta, fmt.Sprintf("已延误 %d 分钟", x.LateMinutes))
		}
		if strings.TrimSpace(x.PlannedDepartAt) != "" {
			meta = append(meta, "计划发车 "+cosOpsAlertTime(x.PlannedDepartAt))
		}
		if strings.TrimSpace(x.Origin) != "" || strings.TrimSpace(x.Dest) != "" {
			o, de := strings.TrimSpace(x.Origin), strings.TrimSpace(x.Dest)
			if o == "" {
				o = "—"
			}
			if de == "" {
				de = "—"
			}
			meta = append(meta, "路线 "+o+" → "+de)
		}
		if len(meta) > 0 {
			ui.Text(c, strings.Join(meta, " · ")).FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(5, 0, 0, 0).Wrap()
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

// cosOpsLowBatteryStatusLabel 车辆状态英文码转中文；主界面不再出现 "状态 online"。
// 未识别码就写“未知”，不把后端原始码直接呈现给运营。
func cosOpsLowBatteryStatusLabel(st string) string {
	raw := strings.TrimSpace(st)
	switch strings.ToLower(raw) {
	case "":
		return ""
	case "online":
		return "在线"
	case "offline":
		return "离线"
	case "idle":
		return "空闲"
	case "charging", "charge", "charging_idle":
		return "充电中"
	case "executing", "running", "on_task", "in_task":
		return "执行中"
	case "maintenance", "in_maintenance":
		return "维修中"
	case "fault", "error", "failed":
		return "故障"
	case "unknown":
		return "未知"
	}
	if cosHumanHasHan(raw) {
		return raw
	}
	if t := cosHumanTerm(raw); t != "" && t != raw {
		return t
	}
	return "未知"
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
