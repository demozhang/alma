package app

// 无人车只读闭环视图（UP0-04）：右栏「今日运营」里的折叠卡——跨日待卸 / 查单 / 任务详情。
// 复用统一壳卡片（cosBriefCard）、统一字号/配色与中文状态词典；窄屏下 chips/按钮自动换行。
// 只读：本文件不渲染任何确认卸货/派车/改车/保存按钮，不调用任何写接口。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosUVDStatusInk 状态语义色：委托 UP0-02 状态单源（cosUVDTaskStatusInk 的语义色 token），
// 与今日运营其它状态徽标同一套配色（不再维护平行色表）。
func cosUVDStatusInk(p *theme.Palette, status string) ui.Color {
	return cosUVDTaskStatusInk(p, status)
}

func cosUVDSectionTitle(c *ui.Context, p *theme.Palette, text string) {
	ui.Text(c, text).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 2, 0).Wrap()
}

func cosUVDMetaLine(c *ui.Context, p *theme.Palette, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Text(c, text).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
}

// cosUVDReadonlyShowNote 交互后轻提示（复制回执），复用 UP0-11 统一回执行。
func cosUVDReadonlyShowNote(c *ui.Context, p *theme.Palette) {
	st := cosUVDReadonlyGet()
	cosUXCopyReceiptLine(c, p, st.copyNote)
}

// cosUVDReadonlyCopyBtn 复制按钮：复用 UP0-11 cosUXCopyButton（tooltip/统一回执）；空值不放假按钮。
func (a *App) cosUVDReadonlyCopyBtn(c *ui.Context, s *cosPanel, p *theme.Palette, key, label, text string) {
	if strings.TrimSpace(label) == "" {
		label = "复制"
	}
	t := strings.TrimSpace(text)
	cosUXCopyButton(c, s.key(key), p, label, t, "", func() {
		cosUVDReadonlyGet().copyNote = "已复制：" + t
	})
}

// cosUVDReadonlyErrorBlock 错误/降级三态：旧后端 404 明示未部署降级；403 无权限；其它错误给中文+重试。
func (a *App) cosUVDReadonlyErrorBlock(c *ui.Context, s *cosPanel, p *theme.Palette, key, label string, err error, retry func()) {
	if err == nil {
		return
	}
	status := cosUVDErrStatus(err)
	msg := cosUVDErrText(err, label)
	var code string
	if ue, ok := err.(*cosUVDReadErr); ok {
		code = ue.Code
	}
	oldBackend := cosUVDErrIsOldBackend(err)
	if oldBackend {
		ui.Column(c).FillWidth().Padding(8).Margin(4, 0, 0, 0).Radius(radiusSm).
			Border(1, p.Border.Alpha(0.8)).Background(p.Muted.Alpha(0.25)).Children(func() {
			ui.Text(c, label+"暂不可用（服务端未部署该只读接口）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			ui.Text(c, msg+"；今日运营其余模块不受影响，可继续查看今日任务列表/报警卡，或升级服务端后再查看。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		})
		return
	}
	diagRaw := cosUVDErrDiagRaw(err)
	ui.Column(c).FillWidth().Padding(8).Margin(4, 0, 0, 0).Radius(radiusSm).
		BorderWidth(1, 0, 0, 0).BorderColor(p.Destructive.Alpha(0.45)).Background(p.Destructive.Alpha(0.06)).Children(func() {
		ui.Text(c, msg).FontSize(textXs).TextColor(p.Destructive).Wrap()
		// UP0-11 诊断行：主文案不混技术细节；RFC7807 code/request_id 单独行 + 可复制原文。
		if ref := cosErrRefLine(diagRaw); ref != "" {
			tid := cosHumanTraceID(diagRaw)
			note := "已复制诊断信息:" + cosHumanKeyHash(diagRaw)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(6).Margin(2, 0, 0, 0).Children(func() {
				if tid != "" {
					ui.Text(c, "追踪号 "+tid).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1).Ellipsis("…")
				}
				cosUXCopyButton(c, s.key(key+"-diag"), p, "复制诊断信息", ref, note, nil)
				if cosUXCopyNote == note {
					ui.Text(c, "已复制").FontSize(textXs).TextColor(cosIndGreen(p)).Shrink(0)
				}
			})
		}
		if status == 403 {
			ui.Text(c, "只读接口按租户隔离：请确认当前账号属于无人车租户（owner/ops/viewer 均可只读）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			return
		}
		if status == 404 && code == "TASK_NOT_FOUND" {
			ui.Text(c, "可返回列表重新选择任务；如刚确认卸货/平台侧变动，请刷新后再试。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			return
		}
		if retry != nil && cosUXErrRetryable(diagRaw) {
			if mgBtn(c.Key(s.key(key+"-retry")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "重试"}).Shrink(0).Margin(4, 0, 0, 0).Clicked() {
				retry()
			}
		}
	})
}

// cosUVDReadonlyCard 右栏「今日运营」新增只读卡：跨日待卸 / 查单 / 任务详情。
// 挂在 cosUnmannedBriefContent 的滚动区（任务卡之后、写操作卡之前）。
func (a *App) cosUVDReadonlyCard(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if s == nil || s.client == nil {
		return
	}
	st := cosUVDReadonlyGet()
	cur, _ := s.client.tenantInfo()
	if cur != "" && st.tenant != cur {
		cosUVDReadonlyResetForTenant(cur)
	}
	if st.open {
		switch st.tab {
		case cosUVDReadonlyTabPend:
			if !st.pendLoaded && !st.pendLoading && st.pendErr == nil {
				a.cosUVDReadonlyLoadPending(s, false)
			}
		case cosUVDReadonlyTabQuery:
			if !st.searchLoaded && !st.searchLoading && st.searchErr == nil {
				a.cosUVDReadonlyRunSearch(s, false)
			}
		case cosUVDReadonlyTabDet:
			if st.detailID > 0 && st.detailData == nil && !st.detailLoading && st.detailErr == nil {
				a.cosUVDReadonlyRetryDetail(s)
			}
		}
	}
	cosUVDCard(c, p, func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "跨日待卸 / 查单 / 详情（只读）").FontSize(textBody).FontWeight(600).
				TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(2)
			if st.open {
				if mgBtn(c.Key(s.key("uvd-ro-refresh")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
					switch st.tab {
					case cosUVDReadonlyTabPend:
						a.cosUVDReadonlyLoadPending(s, true)
					case cosUVDReadonlyTabQuery:
						a.cosUVDReadonlyRunSearch(s, false)
					default:
						a.cosUVDReadonlyRetryDetail(s)
					}
				}
			}
			lbl := "展开"
			if st.open {
				lbl = "收起"
			}
			if mgBtn(c.Key(s.key("uvd-ro-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: lbl}).Shrink(0).Clicked() {
				st.open = !st.open
			}
		})
		ui.Text(c, "只读查询：跨日待卸 / 查单 / 详情（不改状态、不触发确认卸货）。").
			FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(8, 0, 0, 0).Wrap()
		cosUVDReadonlyShowNote(c, p)
		if !st.open {
			return
		}
		// 页签：待卸 / 查单 / 详情
		ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Margin(6, 0, 2, 0).Children(func() {
			if cosPresetChip(c, p, s.key("uvd-ro-tab-pending"), "跨日待卸", st.tab == cosUVDReadonlyTabPend) && st.tab != cosUVDReadonlyTabPend {
				st.tab = cosUVDReadonlyTabPend
				if !st.pendLoaded && !st.pendLoading && st.pendErr == nil {
					a.cosUVDReadonlyLoadPending(s, false)
				}
			}
			if cosPresetChip(c, p, s.key("uvd-ro-tab-search"), "查单", st.tab == cosUVDReadonlyTabQuery) && st.tab != cosUVDReadonlyTabQuery {
				st.tab = cosUVDReadonlyTabQuery
				if !st.searchLoaded && !st.searchLoading && st.searchErr == nil {
					a.cosUVDReadonlyRunSearch(s, false)
				}
			}
			detailLbl := "任务详情"
			if st.detailID > 0 {
				detailLbl = "任务详情"
			}
			if cosPresetChip(c, p, s.key("uvd-ro-tab-detail"), detailLbl, st.tab == cosUVDReadonlyTabDet) && st.tab != cosUVDReadonlyTabDet {
				st.tab = cosUVDReadonlyTabDet
				if st.detailID > 0 && st.detailData == nil && !st.detailLoading && st.detailErr == nil {
					a.cosUVDReadonlyRetryDetail(s)
				}
			}
		})
		switch st.tab {
		case cosUVDReadonlyTabQuery:
			a.cosUVDReadonlySearchTab(c, s, p)
		case cosUVDReadonlyTabDet:
			a.cosUVDReadonlyDetailTab(c, s, p)
		default:
			a.cosUVDReadonlyPendingTab(c, s, p)
		}
	})
}

func cosUVDReadonlyWindowChips(c *ui.Context, s *cosPanel, p *theme.Palette, keyPrefix, active string, onPick func(string)) {
	ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, "日期").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		for _, w := range []struct{ key, label string }{
			{"3d", "近3日(含今天)"}, {"7d", "近7天"}, {"yesterday", "昨天"}, {"today", "今天"},
		} {
			w := w
			if cosPresetChip(c, p, s.key(keyPrefix+"-"+w.key), w.label, active == w.key) && active != w.key {
				onPick(w.key)
			}
		}
	})
}

// ---- 跨日待卸页 ----

func (a *App) cosUVDReadonlyPendingTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosUVDReadonlyGet()
	cosUVDReadonlyWindowChips(c, s, p, "uvd-ro-pend-win", st.pendWindow, func(k string) {
		st.pendWindow = k
		a.cosUVDReadonlyLoadPending(s, true)
	})
	if st.pendLoading && st.pendData == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.pendErr != nil {
		a.cosUVDReadonlyErrorBlock(c, s, p, "uvd-ro-pend-err", "跨日待卸", st.pendErr, func() {
			a.cosUVDReadonlyLoadPending(s, true)
		})
		return
	}
	d := st.pendData
	if d == nil {
		ui.Text(c, "正在读取跨日待卸…").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
		return
	}
	thr := d.Thresholds.UnloadWaitMinutes
	cosUVDMetaLine(c, p, fmt.Sprintf("窗口 %s ~ %s · 共 %d 条待卸 · 已显示 %d 条 · 等待超 %.0f 分钟标红 · 只读",
		orDash(d.From), orDash(d.To), d.Total, len(d.Items), thr))
	if len(d.Warnings) > 0 {
		ui.Text(c, "部分日期读取失败："+strings.Join(d.Warnings, "；")).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
	}
	if len(d.Items) == 0 {
		ui.Text(c, "所选日期范围内没有待卸任务（到站未卸，或已完成缺卸货确认；已卸货/OP- 空车不计）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		ui.Text(c, "这里只能查看，不能直接确认卸货；请回到上方「报警 / 装卸确认」卡，由负责人或运营核对后确认。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		return
	}
	for _, g := range cosUVDGroupPendingByDate(d.Items, cosOpsToday()) {
		g := g
		ui.Text(c, fmt.Sprintf("%s · %d 条", g.Label, len(g.Items))).FontSize(textXs).FontWeight(600).
			TextColor(p.Foreground).Margin(6, 0, 0, 0).Wrap()
		for _, x := range g.Items {
			x := x
			a.cosUVDReadonlyPendingRow(c, s, p, x, thr)
		}
	}
	if d.HasMore {
		lbl := fmt.Sprintf("加载更多（已显示 %d / 共 %d 条）", len(d.Items), d.Total)
		if st.pendMore {
			lbl = "加载中…"
		}
		if mgBtn(c.Key(s.key("uvd-ro-pend-more")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: lbl, Disabled: st.pendMore}).Shrink(0).Margin(6, 0, 0, 0).Clicked() {
			a.cosUVDReadonlyLoadPendingMore(s)
		}
	} else {
		cosUVDMetaLine(c, p, fmt.Sprintf("已显示全部 %d 条（分页上限 200/页；不截断 12 条）", d.Total))
	}
}

func (a *App) cosUVDReadonlyPendingRow(c *ui.Context, s *cosPanel, p *theme.Palette, x cosPlatformPendingUnload, threshold float64) {
	tid := cosUVDPendingTaskID(x)
	rowKey := fmt.Sprintf("%d-%s-%s", tid, x.TaskNo, x.TaskDate)
	ui.Column(c).Key(s.key("uvd-ro-pend-row-"+rowKey)).FillWidth().Padding(10, 12).Margin(0, 6, 0, 0).
		Radius(radiusMd).Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(x.TaskNo)).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			stLabel := strings.TrimSpace(x.StatusLabel)
			if stLabel == "" {
				stLabel = cosUVDStatusCN(x.Status)
			}
			a11y := cosUVDTaskStatusA11y(x.Status)
			g2Badge(c, stLabel, cosUVDStatusInk(p, x.Status), ui.Color{}, p.Border).Label(a11y).Tooltip(a11y)
			if x.Proxy {
				g2Badge(c, "有货单代点", cvIndAmber(p), ui.Color{}, p.Border)
			}
			ink := cvIndAmber(p)
			if x.Severity == "error" {
				ink = p.Destructive
			}
			g2Badge(c, cosUVDPendingWaitingText(x, threshold), ink, ui.Color{}, p.Border)
		})
		route := orDash(x.Origin) + " → " + orDash(x.Dest)
		if x.PlateNo != "" {
			route = "车牌 " + x.PlateNo + " · " + route
		}
		if x.PlannedDepartAt != "" {
			route += " · 计划发车 " + cosOpsAlertTime(x.PlannedDepartAt)
		}
		if x.ArrivedAt != "" {
			route += " · 到站 " + cosUVDTimeText(x.ArrivedAt)
		}
		ui.Text(c, route).FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(5, 0, 0, 0).Wrap()
		if x.Text != "" {
			ui.Text(c, x.Text).FontSize(cosTextMeta).TextColor(p.Foreground.Alpha(0.8)).Margin(2, 0, 0, 0).Wrap()
		}
		ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			if tid > 0 {
				if mgBtn(c.Key(s.key("uvd-ro-pend-detail-"+rowKey)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "详情"}).Shrink(0).Clicked() {
					a.cosUVDReadonlyOpenDetail(s, tid, x.TaskDate, cosUVDReadonlyTabPend)
				}
			}
			a.cosUVDReadonlyCopyBtn(c, s, p, "uvd-ro-pend-copy-"+rowKey, "复制单号", x.TaskNo)
			cid := cosUVDAnyInt(x.ConfirmTaskID)
			if cid > 0 && cid != tid {
				a.cosUVDReadonlyCopyBtn(c, s, p, "uvd-ro-pend-copy-c-"+rowKey, "复制确认目标",
					fmt.Sprintf("%s（id=%s）", x.ConfirmTaskNo, cosUVDAnyText(x.ConfirmTaskID)))
			}
		})
	})
}

// ---- 查单页 ----

func (a *App) cosUVDReadonlySearchTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosUVDReadonlyGet()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
		cosListSearchInput(c, p, s.key("uvd-ro-q"), "", "单号 / 任务号 / 车牌 / 起终点", &st.searchQ, nil)
		lbl := "搜索"
		if st.searchLoading {
			lbl = "搜索中…"
		}
		if mgBtn(c.Key(s.key("uvd-ro-search-run")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: lbl, Disabled: st.searchLoading}).Shrink(0).Clicked() {
			a.cosUVDReadonlyRunSearch(s, false)
		}
	})
	ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, "状态").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		for _, o := range []struct{ key, label string }{
			{"", "全部"}, {"arrived", "到站待卸"}, {"planned", "待发车"}, {"enroute", "在途"},
			{"completed", "已完成"}, {"cancelled", "已取消"}, {"abnormal", "异常"},
		} {
			o := o
			if cosPresetChip(c, p, s.key("uvd-ro-status-"+o.key), o.label, st.searchStatus == o.key) && st.searchStatus != o.key {
				st.searchStatus = o.key
				a.cosUVDReadonlyRunSearch(s, false)
			}
		}
	})
	cosUVDReadonlyWindowChips(c, s, p, "uvd-ro-search-win", st.searchRange, func(k string) {
		st.searchRange = k
		a.cosUVDReadonlyRunSearch(s, false)
	})
	if st.searchLoading && st.searchData == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.searchErr != nil {
		a.cosUVDReadonlyErrorBlock(c, s, p, "uvd-ro-search-err", "查单", st.searchErr, func() {
			a.cosUVDReadonlyRunSearch(s, false)
		})
		return
	}
	d := st.searchData
	if d == nil {
		ui.Text(c, "按单号/车牌/状态查单；不填则列窗口内最近任务（只读）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		return
	}
	cosUVDMetaLine(c, p, fmt.Sprintf("窗口 %s ~ %s · 匹配 %d 条 · 已显示 %d 条（每页 %d，上限 200）· 只读",
		orDash(d.From), orDash(d.To), d.Total, len(d.Items), cosUVDReadonlyPageSize))
	if len(d.Warnings) > 0 {
		ui.Text(c, "部分日期读取失败："+strings.Join(d.Warnings, "；")).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
	}
	if len(d.Items) == 0 {
		ui.Text(c, fmt.Sprintf("没有匹配的任务（窗口 %s ~ %s）。可换关键词/状态，或把日期范围切到近7天。", orDash(d.From), orDash(d.To))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
		return
	}
	for _, t := range d.Items {
		t := t
		a.cosUVDReadonlyTaskRow(c, s, p, t)
	}
	if d.HasMore {
		lbl := fmt.Sprintf("加载更多（已显示 %d / 共 %d 条）", len(d.Items), d.Total)
		if st.searchMore {
			lbl = "加载中…"
		}
		if mgBtn(c.Key(s.key("uvd-ro-search-more")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: lbl, Disabled: st.searchMore}).Shrink(0).Margin(6, 0, 0, 0).Clicked() {
			a.cosUVDReadonlyRunSearch(s, true)
		}
	} else {
		cosUVDMetaLine(c, p, fmt.Sprintf("已显示全部 %d 条", d.Total))
	}
}

func (a *App) cosUVDReadonlyTaskRow(c *ui.Context, s *cosPanel, p *theme.Palette, t cosPlatformQueryTask) {
	st := t.EffectiveStatus
	if st == "" {
		st = t.Status
	}
	rowKey := fmt.Sprintf("%d-%s", t.TaskID, t.TaskNo)
	ui.Column(c).Key(s.key("uvd-ro-task-row-"+rowKey)).FillWidth().Padding(10, 12).Margin(0, 6, 0, 0).
		Radius(radiusMd).Border(1, p.Border.Alpha(0.8)).Background(p.Card).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, orDash(t.TaskNo)).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
			a11y := cosUVDTaskStatusA11y(st)
			g2Badge(c, cosUVDQueryStatusLabel(t), cosUVDStatusInk(p, st), ui.Color{}, p.Border).Label(a11y).Tooltip(a11y)
			if t.PendingUnload {
				g2Badge(c, "待卸", cvIndAmber(p), ui.Color{}, p.Border)
			}
			if t.TaskDate != "" {
				ui.Text(c, t.TaskDate).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
			if t.PlateNo != "" {
				ui.Text(c, t.PlateNo).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
			}
		})
		line := orDash(t.Origin) + " → " + orDash(t.Dest)
		if t.PlannedDepartAt != "" {
			line += " · 计划发车 " + cosOpsAlertTime(t.PlannedDepartAt)
		} else {
			line += " · 计划发车 源端未提供"
		}
		if t.EstimatedFare != nil {
			line += fmt.Sprintf(" · 估价 ¥%.2f", *t.EstimatedFare)
		}
		ui.Text(c, line).FontSize(cosTextMeta).LineHeight(lhSm).TextColor(p.MutedForeground).Margin(5, 0, 0, 0).Wrap()
		chain := cosDepartChainLine(cosDepartClock{
			PlannedAt: t.PlannedDepartAt, DispatchedAt: t.DispatchedAt, ArrivedAt: t.ArrivedAt, Status: st,
		}, time.Now())
		ui.Text(c, chain).FontSize(cosTextMeta).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
			if t.TaskID > 0 {
				if mgBtn(c.Key(s.key("uvd-ro-task-detail-"+rowKey)), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "详情"}).Shrink(0).Clicked() {
					a.cosUVDReadonlyOpenDetail(s, t.TaskID, t.TaskDate, cosUVDReadonlyTabQuery)
				}
			}
			a.cosUVDReadonlyCopyBtn(c, s, p, "uvd-ro-task-copy-"+rowKey, "复制单号", t.TaskNo)
		})
	})
}

// ---- 详情页 ----

func (a *App) cosUVDReadonlyDetailTab(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosUVDReadonlyGet()
	if st.detailID <= 0 {
		ui.Text(c, "从「跨日待卸」列表或「查单」结果点「详情」查看任务（只读：状态、时间线、证据、报警基础）。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Margin(4, 0, 2, 0).Children(func() {
		back := st.detailFrom
		if back == "" {
			back = cosUVDReadonlyTabPend
		}
		backLbl := "返回列表"
		if mgBtn(c.Key(s.key("uvd-ro-detail-back")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: backLbl}).Shrink(0).Clicked() {
			st.tab = back
		}
		if mgBtn(c.Key(s.key("uvd-ro-detail-reload")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
			a.cosUVDReadonlyRetryDetail(s)
		}
		ui.Text(c, fmt.Sprintf("任务 #%d%s", st.detailID, func() string {
			if st.detailDay != "" {
				return " · " + st.detailDay
			}
			return ""
		}())).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
	})
	if st.detailLoading && st.detailData == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.detailErr != nil {
		a.cosUVDReadonlyErrorBlock(c, s, p, "uvd-ro-detail-err", "任务详情", st.detailErr, func() {
			a.cosUVDReadonlyRetryDetail(s)
		})
		return
	}
	d := st.detailData
	if d == nil {
		ui.Text(c, "正在读取任务详情…").FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0)
		return
	}
	// 兜底：即使状态被外部误置，也不把与标题 detailID 不一致的旧任务正文渲染出来（A1）。
	if d.Task.TaskID != 0 && st.detailID != 0 && d.Task.TaskID != st.detailID {
		ui.Text(c, "详情响应与当前任务不一致（可能为过期响应），请重新打开任务详情。").
			FontSize(textXs).TextColor(p.MutedForeground).Margin(6, 0, 0, 0).Wrap()
		return
	}
	a.cosUVDReadonlyDetailBody(c, s, p, d)
}

func (a *App) cosUVDReadonlyDetailBody(c *ui.Context, s *cosPanel, p *theme.Palette, d *cosTaskDetailResp) {
	t := d.Task
	if d.DetailSource == "list_fallback" {
		ui.Text(c, "平台详情接口不可用，已降级为当日任务列表行（事件时间线/凭证可能不完整，见警告）。").
			FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
	}
	// ① 身份与状态（raw + effective + 规范映射）
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(5).Margin(6, 0, 0, 0).Children(func() {
		ui.Text(c, orDash(t.TaskNo)).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0).MaxLines(1)
		rawLbl := strings.TrimSpace(t.RawStatusLabel)
		if rawLbl == "" {
			rawLbl = cosUVDStatusCN(t.RawStatus)
		}
		effLbl := strings.TrimSpace(t.EffectiveStatusLabel)
		if effLbl == "" {
			effLbl = cosUVDStatusCN(t.EffectiveStatus)
		}
		effA11y := cosUVDTaskStatusA11y(t.EffectiveStatus)
		rawA11y := cosUVDTaskStatusA11y(t.RawStatus)
		g2Badge(c, "生效 "+effLbl, cosUVDStatusInk(p, t.EffectiveStatus), ui.Color{}, p.Border).Label(effA11y).Tooltip(effA11y)
		g2Badge(c, "源 "+rawLbl, cosUVDStatusInk(p, t.RawStatus), ui.Color{}, p.Border).Label(rawA11y).Tooltip(rawA11y)
		if t.CanonicalStatusLabel != "" {
			g2Badge(c, "规范 "+t.CanonicalStatusLabel, p.MutedForeground, ui.Color{}, p.Border)
		}
	})
	a.cosUVDReadonlyCopyBtn(c, s, p, "uvd-ro-detail-copy-no", "复制单号", t.TaskNo)
	ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
		a.cosUVDReadonlyCopyBtn(c, s, p, "uvd-ro-detail-copy-id", "复制任务ID", fmt.Sprintf("%d", t.TaskID))
	})
	cosUVDMetaLine(c, p, fmt.Sprintf("任务日期 %s · 源状态 %s（%s） · 生效状态 %s（%s） · 规范 %s（%s）",
		orDash(t.TaskDate), orDash(t.RawStatus), orDash(rawLblOr(t.RawStatusLabel, t.RawStatus)),
		orDash(t.EffectiveStatus), orDash(rawLblOr(t.EffectiveStatusLabel, t.EffectiveStatus)),
		orDash(t.CanonicalStatus), orDash(t.CanonicalStatusLabel)))

	// ② 报警基础（与 ops-alerts 同阈值）
	cosUVDSectionTitle(c, p, "① 报警基础（与无人车报警同阈值，只读）")
	al := d.Alerts
	if al.PendingUnload != nil {
		ui.Text(c, fmt.Sprintf("待卸：%s（%s%s）", cosUVDPendingWaitingText(*al.PendingUnload, al.Thresholds.UnloadWaitMinutes),
			func() string {
				if al.PendingUnload.Severity == "error" {
					return "超时，"
				}
				return ""
			}(),
			func() string {
				if al.PendingUnload.Proxy {
					return "有货单代点"
				}
				return "普通确认"
			}())).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	} else {
		ui.Text(c, "待卸：未触发（已卸货，或无待卸候选标记）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if al.TaskDelay != nil {
		ui.Text(c, "延误："+al.TaskDelay.Text).FontSize(textXs).TextColor(p.Destructive).Margin(2, 0, 0, 0).Wrap()
	} else {
		ui.Text(c, "延误：未触发（仅 planned 且超计划发车 >10 分钟计入）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if al.VehicleLowBattery != nil {
		ui.Text(c, "低电："+al.VehicleLowBattery.Text).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
	} else if strings.TrimSpace(d.VehiclesError) != "" {
		ui.Text(c, "低电：车辆快照读取失败，无法判定（不伪报 0）").FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
	} else {
		ui.Text(c, "低电：未触发（车辆电量 ≥15% 或无匹配车辆）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	cosUVDMetaLine(c, p, fmt.Sprintf("阈值：低电<%.0f%% · 任务延误>%d 分钟 · 待卸等待>%.0f 分钟",
		al.Thresholds.LowBatteryPct, al.Thresholds.TaskDelayMinutes, al.Thresholds.UnloadWaitMinutes))

	// ③ 车辆 / 站点 / 计费
	cosUVDSectionTitle(c, p, "② 车辆 / 站点 / 计费")
	v := d.Vehicle
	vehLine := "车牌 " + orDash(v.PlateNo) + " · 实跑车号 " + orDash(v.ActualVehicleCode)
	if v.VehicleCode != "" && v.VehicleCode != v.ActualVehicleCode {
		vehLine += " · 车号 " + v.VehicleCode
	}
	if v.Swapped {
		vehLine += fmt.Sprintf(" · 换过车（分派 %s → 实跑 %s）", v.AssignedVehicleCode, v.ActualVehicleCode)
	}
	ui.Text(c, vehLine).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	if v.Live != nil {
		stTxt := "离线"
		if v.Live.Online {
			stTxt = "在线"
		}
		if v.Live.InMaintenance {
			stTxt += " · 维保"
		}
		ui.Text(c, fmt.Sprintf("车辆当前快照：%s · 电量 %s%% · 状态 %s%s",
			stTxt, cosUVDFloatText(v.Live.BatteryPercent), orDash(v.Live.Status),
			func() string {
				if v.Live.UpdatedAt != "" {
					return " · 更新 " + cosUVDTimeText(v.Live.UpdatedAt)
				}
				return ""
			}())).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	si := d.Sites
	siteLine := orDash(si.Origin) + " → " + orDash(si.Dest)
	if si.RouteCode != "" {
		siteLine += " · 线路 " + si.RouteCode
	}
	if len(si.ViaSiteCodes) > 0 {
		siteLine += " · 经停 " + strings.Join(si.ViaSiteCodes, "→")
	}
	ui.Text(c, siteLine).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	departClk := cosDepartClock{
		PlannedAt: t.PlannedDepartAt, DispatchedAt: t.DispatchedAt, EnrouteAt: t.EnrouteAt,
		ArrivedAt: t.ArrivedAt, UnloadedAt: t.UnloadedAt, CompletedAt: t.CompletedAt,
		Status: strings.TrimSpace(t.EffectiveStatus),
	}
	cosUVDDepartSteps(c, p, departClk)
	ui.Text(c, cosDepartDetailLine(departClk, time.Now())).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	if note := cosDepartETAGapNote(departClk); note != "" {
		ui.Text(c, note).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	bl := d.Billing
	billTxt := fmt.Sprintf("计费 billing=%d", bl.Billing)
	if bl.Billing == 0 {
		billTxt += "（不收费）"
	} else {
		billTxt += "（顺丰收费）"
	}
	if bl.EstimatedFare != nil {
		billTxt += fmt.Sprintf(" · 估价 ¥%.2f", *bl.EstimatedFare)
	} else {
		billTxt += " · 估价 —（平台未给）"
	}
	if bl.PricingRuleCode != "" {
		billTxt += " · 规则 " + bl.PricingRuleCode
	}
	if bl.ActualDistanceKM != nil {
		billTxt += " · 实跑 " + cosUVDFloatText(bl.ActualDistanceKM) + " km"
	} else {
		billTxt += " · 实跑里程 —（平台未给）"
	}
	ui.Text(c, billTxt).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	if t.SourceChannel != "" || t.TaskType != "" || t.TaskMode != "" || t.CustomerName != "" {
		ui.Text(c, fmt.Sprintf("来源 %s · 类型 %s · 模式 %s · 客户 %s",
			orDash(t.SourceChannel), orDash(t.TaskType), orDash(t.TaskMode), orDash(t.CustomerName))).
			FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if t.Remark != "" {
		ui.Text(c, "备注："+t.Remark).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}

	// ④ 时间线（任务行关键时间戳 + 平台 task_events，时间升序）
	cosUVDSectionTitle(c, p, fmt.Sprintf("③ 时间线（%d 条，源状态事件 + 任务时间戳）", len(d.Timeline)))
	if len(d.Timeline) == 0 {
		ui.Text(c, "平台未提供事件时间线与时间戳（不编造）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	for _, ev := range d.Timeline {
		ev := ev
		if ev.Kind == "platform_event" {
			line := fmt.Sprintf("%s · %s", cosUVDTimeText(ev.At), orDash(ev.EventTypeLabel))
			if ev.FromStatusLabel != "" || ev.ToStatusLabel != "" {
				line += fmt.Sprintf("（%s → %s）", orDash(ev.FromStatusLabel), orDash(ev.ToStatusLabel))
			}
			if ev.Operator != "" {
				line += " · 操作人 " + ev.Operator
			}
			ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			if brief := cosUVDPayloadBrief(ev.Payload); brief != "" {
				ui.Text(c, "   "+brief).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 0).Wrap()
			}
			continue
		}
		lbl := ev.Label
		if ev.Planned {
			lbl += "（计划）"
		}
		ui.Text(c, fmt.Sprintf("%s · %s", cosUVDTimeText(ev.At), orDash(lbl))).FontSize(textXs).
			TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}

	// ⑤ 交付凭证（证据）
	cosUVDSectionTitle(c, p, fmt.Sprintf("④ 交付凭证 / 证据（%d 条）", d.Evidence.Count))
	if d.Evidence.Error != "" {
		ui.Text(c, "平台交付凭证读取失败："+d.Evidence.Error+"（不伪报无凭证）").FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
	} else if len(d.Evidence.Items) == 0 {
		ui.Text(c, "平台暂无交付凭证（task_proof 0 条）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	for i, pr := range d.Evidence.Items {
		pr := pr
		line := fmt.Sprintf("%s · %s", orDash(pr.ProofTypeLabel), cosUVDTimeText(pr.ConfirmedAt))
		if pr.Actor != "" {
			line += " · " + pr.Actor
		}
		if pr.Source != "" {
			line += " · 来源 " + pr.Source
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		if pr.FileUUID != "" {
			ui.Text(c, "引用 "+pr.FileUUID).FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 0, 0).Selectable().Wrap()
			a.cosUVDReadonlyCopyBtn(c, s, p, fmt.Sprintf("uvd-ro-proof-copy-%d", i), "复制证据引用", pr.FileUUID)
		}
		if brief := cosUVDPayloadBrief(pr.Data); brief != "" {
			ui.Text(c, "  "+brief).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
	}
	if d.Evidence.URLNote != "" {
		cosUVDMetaLine(c, p, d.Evidence.URLNote)
	}

	// ⑥ 关联 mission
	cosUVDSectionTitle(c, p, "⑤ 关联 mission")
	if d.Mission != nil {
		ui.Text(c, cosUVDPayloadBrief(d.Mission)).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	} else if d.MissionReason != "" {
		ui.Text(c, "无关联 mission（平台说明："+d.MissionReason+"）").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	} else {
		ui.Text(c, "平台未提供关联 mission").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}

	// ⑦ 只读回执
	cosUVDSectionTitle(c, p, "⑥ 回执（只读摘要，不是写回执）")
	rc := d.Receipt
	rcLine := "到站 " + orDash(cosUVDTimeText(rc.ArrivedAt)) + " · 卸货 " + orDash(cosUVDTimeText(rc.UnloadedAt)) +
		" · 完成 " + orDash(cosUVDTimeText(rc.CompletedAt)) + " · 更新 " + orDash(cosUVDTimeText(rc.UpdatedAt))
	ui.Text(c, rcLine).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
	if rc.ConfirmEvent != nil {
		ev := rc.ConfirmEvent
		ui.Text(c, fmt.Sprintf("最近确认事件：%s · %s · 操作人 %s", orDash(ev.EventTypeLabel), cosUVDTimeText(ev.At), orDash(ev.Operator))).
			FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
		if brief := cosUVDPayloadBrief(ev.Payload); brief != "" {
			ui.Text(c, "  "+brief).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		}
	} else {
		ui.Text(c, "平台事件中无确认卸货记录（confirm_unload/ops_proxy_unload 0 条）。").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	if rc.Note != "" {
		cosUVDMetaLine(c, p, rc.Note)
	}

	// ⑧ 平台未提供字段
	if len(d.MissingFields) > 0 {
		cosUVDSectionTitle(c, p, "⑦ 平台未提供字段（不编造）")
		for _, mf := range d.MissingFields {
			ui.Text(c, fmt.Sprintf("· %s：%s", mf.Field, orDash(mf.Note))).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
		}
	}

	// 警告（逐项降级）
	if len(d.Warnings) > 0 {
		cosUVDSectionTitle(c, p, "读取警告（逐项降级，不编造）")
		for _, w := range d.Warnings {
			ui.Text(c, "⚠ "+w).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
		}
	}
}

func rawLblOr(label, raw string) string {
	if s := strings.TrimSpace(label); s != "" {
		return s
	}
	return cosUVDStatusCN(raw)
}

// cosUVDPayloadBrief 把 payload/mission/data（对象/字符串/列表）压成一行短摘要（≤160 字），不丢字段名。
func cosUVDPayloadBrief(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		return cosUVDPayloadRuneLimit(s, 160)
	case map[string]any:
		if len(x) == 0 {
			return ""
		}
		if b, err := json.Marshal(x); err == nil {
			return cosUVDPayloadRuneLimit(string(b), 160)
		}
	case []any:
		if len(x) == 0 {
			return ""
		}
		if b, err := json.Marshal(x); err == nil {
			return cosUVDPayloadRuneLimit(string(b), 160)
		}
	default:
		if b, err := json.Marshal(x); err == nil {
			return cosUVDPayloadRuneLimit(string(b), 160)
		}
		return cosUVDPayloadRuneLimit(fmt.Sprintf("%v", x), 160)
	}
	return ""
}

func cosUVDPayloadRuneLimit(s string, n int) string {
	s = strings.TrimSpace(s)
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n]) + "…"
}
