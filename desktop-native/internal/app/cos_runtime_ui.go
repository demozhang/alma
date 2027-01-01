package app

// 统一 Runtime 共享壳（H-20270102-02）· 共享组件：四态/卡片/收件箱/WorkItem 详情/Decision 卡。
// 规范：commitment-os PR #390/#391 + 前端基线 §3.1–3.3 / §7。
// 注意（mygo 坑）：
//   - 可点容器内文字不可拖选；可选中文字放非可点容器；按钮内 .Selectable() 无效；
//   - 即时模式点击回调同步触发：渲染函数先取状态快照，回调后再画只用快照，避免同帧 nil panic；
//   - headless Tester 不渲染输入框占位符：搜索/驳回原因都有可见文字标签，测试不断言 placeholder。

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ---- 共享小件 ----

func cosRTBox(c *ui.Context, p *theme.Palette, body func()) {
	ui.Column(c).FillWidth().Padding(10).Radius(radiusSm).
		Border(1, p.Border.Alpha(0.85)).Background(p.Card).Gap(5).Margin(0, 0, 8, 0).Children(body)
}

func cosRTSectionTitle(c *ui.Context, p *theme.Palette, text string) {
	ui.Text(c, text).FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).MaxLines(1)
}

func cosRTKV(c *ui.Context, p *theme.Palette, label, value string) {
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
		ui.Text(c, label+"：").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		ui.Text(c, cosRTOrMissing(value)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
	})
}

func cosRTNoteBox(c *ui.Context, p *theme.Palette, text, tone string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	fg, bg := cosOrcaTone(p, tone)
	ui.Text(c, text).FontSize(textXs).TextColor(fg).Padding(6, 8).Radius(radiusSm).
		Background(bg).FillWidth().Wrap().Margin(0, 0, 4, 0)
}

func cosRTBtn(c *ui.Context, key string, p *theme.Palette, label string, v btnVariant, disabled bool) bool {
	if v == 0 {
		v = btnGhost
	}
	return mgBtn(c.Key(key), p, btnOpt{V: v, Sm: true, Label: label, Disabled: disabled}).Shrink(0).Clicked()
}

func cosRTChip(c *ui.Context, key string, p *theme.Palette, label string, active bool, onPick func()) {
	b := ui.ButtonBase(c.Key(key)).Shrink(0).Padding(3, 8).Radius(999).AlignItems(ui.Center)
	b.Border(1, p.Border.Alpha(0.8))
	if active {
		b.Background(p.Muted)
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		fg, fw := p.MutedForeground, 500
		if active {
			fg, fw = p.Foreground, 600
		}
		ui.Text(c, label).FontSize(textXs).FontWeight(fw).TextColor(fg).MaxLines(1)
	})
	if b.Clicked() && onPick != nil {
		onPick()
	}
}

func cosRTIDCopy(c *ui.Context, p *theme.Palette, key, label, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		ui.Text(c, label+"：未提供").FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1)
		return
	}
	note := "已复制：" + label
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		ui.Text(c, label+"："+value).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
		cosUXCopyButton(c, key, p, "复制"+label, value, note, nil)
		if cosUXCopyNote == note {
			ui.Text(c, "已复制").FontSize(textXs).TextColor(cosIndGreen(p)).Shrink(0)
		}
	})
}

func cosRTLoadingView(c *ui.Context, p *theme.Palette, label string) {
	cosLoadingLine(c, p)
	ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Padding(0, 14, 8, 14)
}

func cosRTErrorView(c *ui.Context, p *theme.Palette, prefix, raw string, onRetry func()) {
	cosErrLine(c, p, prefix+raw)
	if onRetry != nil {
		if cosRTBtn(c, "rt-retry", p, "重试", btnOutline, false) {
			onRetry()
		}
	}
}

func cosRTSLAText(w cosRTWorkItemVM) string {
	if w.SLA.Breached {
		if w.SLA.EscalationLevel > 0 {
			return fmt.Sprintf("SLA 已超时（已升级 %d 级）", w.SLA.EscalationLevel)
		}
		return "SLA 已超时"
	}
	if strings.TrimSpace(w.SLA.DueAt) != "" {
		return "SLA 截止 " + cosRTFormatAsOf(w.SLA.DueAt, "")
	}
	return "SLA 未提供"
}

func cosRTEvidenceCountText(w cosRTWorkItemVM) string {
	if w.EvidenceCount == nil {
		return "证据 未提供"
	}
	return fmt.Sprintf("证据 %d 条", *w.EvidenceCount)
}

// cosRTEvidenceList 证据链列表：每个引用 [E#] + 来源词表 + 工具/实体 + 数据截至 + 字段 + 摘要。
// 放在非可点容器里（文字可拖选复制）。
func cosRTEvidenceList(c *ui.Context, p *theme.Palette, refs []cosRTEvidenceRef) {
	if len(refs) == 0 {
		ui.Text(c, "证据：未提供（待补，不补 0）。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
		return
	}
	for i, r := range refs {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			id = fmt.Sprintf("E%d", i+1)
		}
		line := "[" + id + "] " + cosRTEvidenceSourceLabel(r.Source)
		if strings.TrimSpace(r.Tool) != "" {
			line += " · 工具 " + r.Tool
		}
		if strings.TrimSpace(r.Entity) != "" || strings.TrimSpace(r.EntityID) != "" {
			line += " · 实体 " + cosRTOrMissing(r.Entity) + "/" + cosRTOrMissing(r.EntityID)
		}
		line += " · 数据截至 " + cosRTFormatAsOf(r.AsOf, r.AsOfBasis)
		ui.Column(c).FillWidth().Padding(6, 8).Radius(radiusSm).Background(p.Muted.Alpha(0.028)).
			Border(1, p.Border.Alpha(0.5)).Margin(0, 0, 4, 0).Children(func() {
			ui.Text(c, line).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
			if len(r.Fields) > 0 {
				ui.Text(c, "字段："+strings.Join(r.Fields, "、")).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
			if strings.TrimSpace(r.Quote) != "" {
				ui.Text(c, "摘要："+r.Quote).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
			if strings.TrimSpace(r.SnapshotHash) != "" {
				ui.Text(c, "快照摘要："+cosRTShortHash(r.SnapshotHash)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
		})
	}
}

func cosRTDiffRows(c *ui.Context, p *theme.Palette, rows []cosRTDiffRow) {
	if len(rows) == 0 {
		ui.Text(c, "前后差异：未提供").FontSize(textXs).TextColor(p.MutedForeground)
		return
	}
	for _, r := range rows {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
			ui.Text(c, cosRTOrMissing(r.Field)).FontSize(textXs).TextColor(p.MutedForeground).Width(96).MaxLines(1)
			ui.Text(c, cosRTOrMissing(r.Before)).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			ui.Text(c, "→").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, cosRTOrMissing(r.After)).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
		})
	}
}

// ---- 统一工作收件箱 ----

func cosRTFilterApply(st *cosRTStore, mutate func(*cosRTInboxFilter)) {
	f := st.Inbox.Filter
	mutate(&f)
	f.View = ""
	st.SetFilter(f)
}

func (st *cosRTStore) InboxFiltered() []cosRTWorkItemVM {
	f := st.Inbox.Filter.Normalized()
	out := make([]cosRTWorkItemVM, 0, len(st.Inbox.Data))
	for _, w := range st.Inbox.Data {
		if cosRTInboxMatch(w, f) {
			out = append(out, w)
		}
	}
	return out
}

func cosRTInboxRowMeta(w cosRTWorkItemVM) string {
	parts := []string{w.TypeLabelZH()}
	if strings.TrimSpace(w.AlertLevel) != "" {
		parts = append(parts, cosRTLevelLabel(w.AlertLevel))
	}
	parts = append(parts, w.SourceLabelZH())
	if s := strings.TrimSpace(w.OwnerRole); s != "" {
		parts = append(parts, "负责 "+s)
	}
	if s := strings.TrimSpace(w.City); s != "" {
		parts = append(parts, s)
	}
	parts = append(parts, cosRTEvidenceCountText(w), cosRTSLAText(w))
	return strings.Join(parts, " · ")
}

func cosRTInboxTabs(c *ui.Context, p *theme.Palette, st *cosRTStore, counts map[string]int, active string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(4).Shrink(0).Children(func() {
		for _, t := range cosRTTabOrder {
			t := t
			on := t.ID == active
			b := ui.ButtonBase(c.Key("rt-tab-"+t.ID)).Shrink(0).Padding(4, 10).Radius(999).AlignItems(ui.Center).Gap(4)
			if on {
				b.Background(p.Muted)
			} else if b.Hovered() {
				b.Background(rowHover(p))
			}
			b.Children(func() {
				fg, fw := p.MutedForeground, 500
				if on {
					fg, fw = p.Foreground, 600
				}
				ui.Text(c, t.Label).FontSize(textXs).FontWeight(fw).TextColor(fg).MaxLines(1)
				if ct := cosRTInboxTabCountText(t.ID, counts[t.ID]); ct != "" {
					ui.Text(c, ct).FontSize(textXs).FontWeight(600).TextColor(fg).MaxLines(1)
				}
			})
			if b.Clicked() {
				st.SetTab(t.ID)
			}
		}
	})
}

func cosRTInboxFilters(c *ui.Context, p *theme.Palette, st *cosRTStore, f cosRTInboxFilter) {
	group := func(label string, opts []struct{ V, L string }, cur string, set func(*cosRTInboxFilter, string)) {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(4).Children(func() {
			ui.Text(c, label).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			for _, o := range opts {
				o := o
				cosRTChip(c, "rt-f-"+label+"-"+o.V, p, label+" "+o.L, cur == o.V, func() {
					cosRTFilterApply(st, func(x *cosRTInboxFilter) { set(x, o.V) })
				})
			}
		})
	}
	group("城市", []struct{ V, L string }{{"", "全部"}, {"青岛", "青岛"}, {"廊坊", "廊坊"}, {"烟台", "烟台"}}, f.City,
		func(x *cosRTInboxFilter, v string) { x.City = v })
	group("类型", []struct{ V, L string }{{"", "全部"}, {"alert", "报警"}, {"unload_check", "确定卸货"}, {"task_change", "改任务"}}, f.Type,
		func(x *cosRTInboxFilter, v string) { x.Type = v })
	group("优先级", []struct{ V, L string }{{"", "全部"}, {"1", "高"}, {"2", "中"}, {"3", "低"}}, f.Priority,
		func(x *cosRTInboxFilter, v string) { x.Priority = v })
	group("来源", []struct{ V, L string }{{"", "全部"}, {"ops_alert", "平台报警"}, {"platform_event", "平台事件"}, {"approval", "审批"}, {"chat", "对话"}, {"timer", "定时"}}, f.Source,
		func(x *cosRTInboxFilter, v string) { x.Source = v })
	group("岗位", []struct{ V, L string }{{"", "全部"}, {"运营经理", "运营经理"}, {"所有者", "所有者"}}, f.Owner,
		func(x *cosRTInboxFilter, v string) { x.Owner = v })
	group("逾期", []struct{ V, L string }{{"", "全部"}, {"1", "仅超时"}}, f.Overdue,
		func(x *cosRTInboxFilter, v string) { x.Overdue = v })
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
		ui.Text(c, "搜索").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
		ui.TextInput(c.Key("rt-inbox-q"), &st.Inbox.Filter.Query).Grow(1).MinWidth(120).Height(28).Radius(6).
			Background(p.Background).Border(1, p.Input).Padding(0, 8)
		if cosRTBtn(c, "rt-inbox-save-view", p, "保存当前筛选", btnOutline, false) {
			st.SaveCurrentView()
		}
		if f.AnyFilter() {
			if cosRTBtn(c, "rt-inbox-clear", p, "清除筛选", btnGhost, false) {
				st.ClearFilters()
			}
		}
	})
	if views := st.SavedViews(); len(views) > 0 {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(4).Children(func() {
			ui.Text(c, "视图（仅本机）").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			for i, v := range views {
				i, v := i, v
				cosRTChip(c, "rt-view-"+itoa(i), p, "视图："+v.Name, f.View == v.Name, func() { st.ApplySavedView(i) })
			}
		})
	}
}

func cosRTInboxRow(c *ui.Context, p *theme.Palette, st *cosRTStore, w cosRTWorkItemVM, selected bool) {
	b := ui.ButtonBase(c.Key("rt-inbox-row-"+w.ID)).FillWidth().Shrink(0).Padding(8, 10).
		AlignItems(ui.Start).Radius(radiusSm).BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(0.45))
	if selected {
		b.Background(p.Muted)
	} else if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			cosOrcaPill(c, p, w.StatusLabelZH(), cosRTStatusTone(w.Status))
			ui.Text(c, w.Title).FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).
				Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			ui.Text(c, "优先级"+w.PriorityLabelZH()).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).MaxLines(1)
		})
		ui.Text(c, cosRTInboxRowMeta(w)).FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
		ui.Text(c, "下一步："+w.NextStep()+" · 数据截至 "+cosRTFormatAsOf(w.DataAsOf, w.DataAsOfBasis)).
			FontSize(textXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
	})
	if b.Clicked() {
		st.OpenWorkItem(w.ID)
	}
}

// cosRTInboxView 统一工作收件箱（四态/筛选/页签/返回保留）。状态快照先取，回调后只用快照。
func cosRTInboxView(c *ui.Context, p *theme.Palette, st *cosRTStore) {
	loading := st.Inbox.Loading
	errMsg := st.Inbox.Err
	items := append([]cosRTWorkItemVM(nil), st.Inbox.Data...)
	filter := st.Inbox.Filter.Normalized()
	counts := cosRTInboxCounts(items)
	filtered := make([]cosRTWorkItemVM, 0, len(items))
	for _, w := range items {
		if cosRTInboxMatch(w, filter) {
			filtered = append(filtered, w)
		}
	}
	actor := st.Actor
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Shrink(0).Padding(10, 14, 6, 14).Gap(5).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "统一工作收件箱").FontSize(15).FontWeight(600).TextColor(p.Foreground).Shrink(0)
				ui.Text(c, "来源："+st.SourceNote()).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			})
			if actor.Viewer || actor.PlatformDrill {
				cosRTNoteBox(c, p, cosRTReadonlyNote(actor), "")
			}
			cosRTInboxTabs(c, p, st, counts, filter.Tab)
			cosRTInboxFilters(c, p, st, filter)
		})
		if loading && len(items) == 0 {
			cosRTLoadingView(c, p, "正在读取工作项队列…（加载中不代表 0 条）")
			return
		}
		if strings.TrimSpace(errMsg) != "" {
			ui.Column(c).Padding(0, 14, 10, 14).Children(func() {
				cosRTErrorView(c, p, "读取工作项失败：", errMsg, func() { st.LoadInbox() })
			})
			return
		}
		if len(filtered) == 0 {
			title, detail, action := cosRTInboxEmptyCopy(filter, counts)
			onAction := func() {}
			switch action {
			case "清除筛选":
				onAction = func() { st.ClearFilters() }
			case "回到待办":
				onAction = func() { st.SetTab(cosRTTabTodo) }
			}
			if action == "" {
				onAction = nil
			}
			cosEmptyState(c, p, title, detail, action, onAction)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().TrackScroll(&st.Inbox.Scroll).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 14, 0, 14).Children(func() {
				for _, w := range filtered {
					w := w
					cosRTInboxRow(c, p, st, w, st.Detail.Item != nil && st.Detail.Item.ID == w.ID)
				}
				ui.Text(c, "以上为已加载的真实列表数据；L0 静默项不进收件箱，仅审计可查。").
					FontSize(textXs).TextColor(p.MutedForeground).Padding(4, 0, 12, 0).Wrap()
			})
		})
	})
}

// ---- WorkItem 详情抽屉（同区域页 / 深链落点） ----

func cosRTWorkItemDetailView(c *ui.Context, p *theme.Palette, st *cosRTStore) {
	// 先取快照：回调可能清空 st.Detail，同帧后续只用快照。
	loading := st.Detail.Loading
	errMsg := st.Detail.Err
	note := st.Detail.Note
	var w cosRTWorkItemVM
	hasItem := false
	if st.Detail.Item != nil {
		w = *st.Detail.Item
		hasItem = true
	}
	var dec *cosRTDecisionVM
	if st.Detail.Decision != nil {
		d := *st.Detail.Decision
		dec = &d
	}
	decErr := st.Detail.DecisionErr
	var rc *cosRTReceiptVM
	if st.Detail.Receipt != nil {
		r := *st.Detail.Receipt
		rc = &r
	}
	actor := st.Actor

	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(8, 14, 6, 14).AlignItems(ui.Center).Gap(8).Children(func() {
			if cosRTBtn(c, "rt-detail-back", p, "返回收件箱", btnGhost, false) {
				st.CloseWorkItem()
			}
			ui.Text(c, "工作项详情").FontSize(15).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			if hasItem {
				cosOrcaPill(c, p, w.StatusLabelZH(), cosRTStatusTone(w.Status))
				ui.Text(c, w.TypeLabelZH()+" · 优先级"+w.PriorityLabelZH()).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			}
			ui.Row(c).Grow(1).MinWidth(0)
			if cosRTBtn(c, "rt-detail-close", p, "关闭", btnGhost, false) {
				st.CloseWorkItem()
			}
		})
		if loading && !hasItem {
			cosRTLoadingView(c, p, "正在读取工作项详情…")
			return
		}
		if strings.TrimSpace(errMsg) != "" {
			ui.Column(c).Padding(0, 14, 10, 14).Children(func() {
				cosRTErrorView(c, p, "读取工作项失败：", errMsg, func() { st.OpenWorkItem(st.Detail.ItemIDForRetry()) })
			})
			return
		}
		if !hasItem {
			cosEmptyState(c, p, "未打开工作项", "请从统一工作收件箱选择一件工作项。", "", nil)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(4, 14, 16, 14).Children(func() {
				if strings.TrimSpace(note) != "" {
					cosRTNoteBox(c, p, note, "amber")
				}
				ui.Text(c, w.Title).FontSize(textBody).FontWeight(600).TextColor(p.Foreground).Wrap()
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "元信息")
					cosRTKV(c, p, "来源", w.SourceLabelZH())
					if strings.TrimSpace(w.SourceRef) != "" {
						cosHumanTechFoldWithLabel(c, p, "rt-detail-src-"+w.ID, "查看来源引用", "来源引用："+w.SourceRef)
					}
					cosRTKV(c, p, "数据截至", cosRTFormatAsOf(w.DataAsOf, w.DataAsOfBasis))
					cosRTKV(c, p, "风险 / 严重度", cosRTOrMissing(w.RiskLevel)+" · "+w.SeverityLabelZH())
					cosRTKV(c, p, "负责人 / 岗位", cosRTOrMissing(w.Assignee)+" · "+cosRTOrMissing(w.OwnerRole))
					cosRTKV(c, p, "SLA", cosRTSLAText(w))
					scope := strings.Join([]string{w.Scope.Org, w.Scope.Site, w.Scope.Shift, w.Scope.BusinessDay}, " · ")
					cosRTKV(c, p, "作用域", scope)
					cosRTKV(c, p, "下一步", w.NextStep())
					cosRTIDCopy(c, p, "rt-detail-copy-wi", "工作项 ID", w.ID)
					if w.TraceID != "" {
						cosRTIDCopy(c, p, "rt-detail-copy-trace", "追踪号", w.TraceID)
					}
				})
				if strings.TrimSpace(w.Description) != "" {
					cosRTBox(c, p, func() {
						cosRTSectionTitle(c, p, "事实说明")
						ui.Text(c, w.Description).FontSize(textSm).TextColor(p.Foreground).Wrap()
					})
				}
				if len(w.Missing) > 0 {
					cosRTBox(c, p, func() {
						cosRTSectionTitle(c, p, "缺口（待补，不补 0）")
						for _, m := range w.Missing {
							ui.Text(c, "· "+m).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						}
					})
				}
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "证据链")
					cosRTEvidenceList(c, p, w.EvidenceRefs)
				})
				if len(w.Diff) > 0 {
					cosRTBox(c, p, func() {
						cosRTSectionTitle(c, p, "预期变化 / 前后差异（尚未写入，写前后以回执为准）")
						cosRTDiffRows(c, p, w.Diff)
					})
				}
				if len(w.Related) > 0 {
					cosRTBox(c, p, func() {
						cosRTSectionTitle(c, p, "关联对象")
						for _, rel := range w.Related {
							rel := rel
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, rel.Label+"（"+rel.ID+"） · "+cosRTOrMissing(rel.StatusZH)).
									FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
								switch rel.Kind {
								case "approval":
									if cosRTBtn(c, "rt-rel-ap-"+rel.ID, p, "打开审批", btnOutline, false) {
										st.OpenApproval(rel.ID)
									}
								case "receipt":
									if cosRTBtn(c, "rt-rel-rc-"+rel.ID, p, "打开回执", btnOutline, false) {
										st.OpenReceipt(rel.ID)
									}
								case "alert":
									if cosRTBtn(c, "rt-rel-al-"+rel.ID, p, "打开报警", btnOutline, false) {
										st.OpenAlerts(rel.ID)
									}
								}
							})
						}
					})
				}
				if dec != nil || decErr != "" || w.DecisionID != "" {
					cosRTDecisionCard(c, p, st, dec, decErr, note, true)
				}
				if rc != nil {
					cosRTReceiptCard(c, p, st, rc, "detail")
				}
				if len(w.Timeline) > 0 {
					cosRTBox(c, p, func() {
						cosRTSectionTitle(c, p, "时间线")
						for _, it := range w.Timeline {
							ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
								ui.Text(c, cosRTFormatAsOf(it.At, "")).FontSize(textXs).TextColor(p.MutedForeground).Width(132).MaxLines(1)
								ui.Text(c, it.Actor+"："+it.Text).FontSize(textXs).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
							})
						}
					})
				}
				cosRTBox(c, p, func() {
					cosRTSectionTitle(c, p, "动作区（只显示服务端允许且当前账号有权使用的入口）")
					if w.HumanOnly {
						cosRTNoteBox(c, p, "仅监督：该事项为 HUMAN_ONLY，不提供写入口。", "")
					}
					allowedApproval := false
					allowedReceipt := false
					for _, a := range w.AllowedActions {
						switch a {
						case "open_approval":
							allowedApproval = true
						case "view_receipt":
							allowedReceipt = true
						}
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						if allowedApproval && strings.TrimSpace(w.ApprovalID) != "" {
							if cosRTBtn(c, "rt-detail-open-ap", p, "打开审批", btnPrimary, false) {
								st.OpenApproval(w.ApprovalID)
							}
						}
						if allowedReceipt && strings.TrimSpace(w.ReceiptID) != "" {
							if cosRTBtn(c, "rt-detail-open-rc", p, "打开回执", btnOutline, false) {
								st.OpenReceipt(w.ReceiptID)
							}
						}
						if w.HumanOnly || !cosRTActorCanWrite(actor) {
							ui.Text(c, cosRTReadonlyNote(actor)).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
						}
					})
					ui.Text(c, "不提供直接写平台入口：写动作统一经 Action Gate / 审批卡，真人提交、另一位真人审批。").
						FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				})
			})
		})
	})
}

// ItemIDForRetry 详情失败时重试用：尽量从错误上下文取 ID（当前打开目标）。
func (d cosRTDetailState) ItemIDForRetry() string {
	if d.Item != nil {
		return d.Item.ID
	}
	return d.retryID
}

// ---- Decision 决策卡（只读 + 建议；写动作仅草稿并需真人提交） ----

func cosRTDecisionCard(c *ui.Context, p *theme.Palette, st *cosRTStore, d *cosRTDecisionVM, dErr, note string, canSubmit bool) {
	if d == nil {
		if strings.TrimSpace(dErr) != "" {
			cosRTBox(c, p, func() {
				cosRTSectionTitle(c, p, "决策 / 结论")
				cosErrLine(c, p, "决策读取失败："+dErr)
			})
			return
		}
		cosRTBox(c, p, func() {
			cosRTSectionTitle(c, p, "决策 / 结论")
			ui.Text(c, "尚未生成结论：等待只读分析，或由真人补充证据后再触发。").FontSize(textSm).TextColor(p.MutedForeground).Wrap()
		})
		return
	}
	dd := *d
	actor := st.Actor
	cosRTBox(c, p, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
			ui.Text(c, "决策 / 结论").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			tone := "blue"
			switch strings.ToLower(dd.Outcome) {
			case "blocked", "reject", "refuse", "rejected":
				tone = "red"
			case "insufficient_evidence":
				tone = ""
			case "eligible", "approve":
				tone = "green"
			}
			cosOrcaPill(c, p, dd.OutcomeLabelZH(), tone)
			if strings.TrimSpace(dd.ActorLabel) != "" {
				ui.Text(c, "生成者："+dd.ActorLabel).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
			}
		})
		if strings.TrimSpace(dd.ReasonZH) != "" {
			ui.Text(c, dd.ReasonZH).FontSize(textSm).TextColor(p.Foreground).Wrap()
		}
		if len(dd.Missing) > 0 {
			cosRTNoteBox(c, p, "证据缺口（待补，不编造）：", "")
			for _, m := range dd.Missing {
				ui.Text(c, "· "+m).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
		}
		if len(dd.Options) > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "选项 / 推荐").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground).Shrink(0)
			})
			for _, o := range dd.Options {
				ui.Column(c).FillWidth().Padding(5, 8).Radius(radiusSm).Background(p.Muted.Alpha(0.028)).
					Border(1, p.Border.Alpha(0.45)).Margin(0, 0, 3, 0).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						ui.Text(c, o.Label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
						if o.Recommended {
							cosOrcaPill(c, p, "推荐", "green")
						}
						if !o.Feasible {
							cosOrcaPill(c, p, "不可行", "red")
						}
					})
					if strings.TrimSpace(o.Detail) != "" {
						ui.Text(c, o.Detail).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					}
					if strings.TrimSpace(o.BlockedReason) != "" {
						ui.Text(c, "不可行原因："+o.BlockedReason).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					}
				})
			}
		}
		if len(dd.Rejected) > 0 {
			ui.Text(c, "被拒 / 不可行项").FontSize(textXs).FontWeight(600).TextColor(p.MutedForeground)
			for _, o := range dd.Rejected {
				line := "· " + o.Label
				if strings.TrimSpace(o.Detail) != "" {
					line += "：" + o.Detail
				}
				if strings.TrimSpace(o.BlockedReason) != "" {
					line += "（" + o.BlockedReason + "）"
				}
				ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
			}
		}
		if strings.TrimSpace(dd.Impact) != "" {
			cosRTKV(c, p, "影响面", dd.Impact)
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
			ui.Text(c, "口径/规则版本："+cosRTOrMissing(dd.RuleVersion)+" · 数据截至 "+cosRTFormatAsOf(dd.AsOf, "")).
				FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
		})
		if strings.TrimSpace(dd.Reviewer) != "" {
			cosRTKV(c, p, "复核 / 评审", dd.Reviewer)
		}
		if strings.TrimSpace(dd.SnapshotHash) != "" || strings.TrimSpace(dd.AIProvenance) != "" {
			tech := strings.TrimSpace(strings.Join([]string{dd.SnapshotHash, dd.AIProvenance}, " · "))
			cosHumanTechFoldWithLabel(c, p, "rt-dec-"+dd.ID, "查看技术详情", tech)
		}
		if len(dd.EvidenceRefs) > 0 {
			cosRTEvidenceList(c, p, dd.EvidenceRefs)
		}
		if dd.ProposedAction != nil {
			cosRTSectionTitle(c, p, "预期前后差异（尚未写入，以审批/回执为准）")
			cosRTDiffRows(c, p, dd.DiffForApproval())
		}
		pa := dd.ProposedAction
		if pa != nil {
			ui.Column(c).FillWidth().Padding(6, 8).Radius(radiusSm).Background(p.Muted.Alpha(0.028)).
				Border(1, p.Border.Alpha(0.55)).Margin(2, 0, 2, 0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "动作草稿（未提交、不落库）").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0)
					cosOrcaPill(c, p, pa.ActionLabelZH, "blue")
				})
				cosRTKV(c, p, "目标", pa.TargetLabel)
				cosRTKV(c, p, "参数", pa.ParamsSummary)
				cosRTKV(c, p, "预期", pa.Expected)
				cosRTKV(c, p, "失败预案", pa.OnFailure)
				if !cosRTHumanPartyKind(dd.ActorKind) {
					ui.Text(c, "AI / 规则只生成草稿与证据，不代批、不提交；提交与审批都必须由真人完成。").
						FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
				switch {
				case !pa.Wired:
					cosRTNoteBox(c, p, "仅建议：该动作尚未接写口，未写源端。", "")
					if strings.TrimSpace(pa.DisabledNote) != "" {
						ui.Text(c, pa.DisabledNote).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
					}
				case !pa.Allowed:
					note2 := strings.TrimSpace(pa.DisabledNote)
					if note2 == "" {
						note2 = "服务端未允许当前账号提交该动作（仅可查看）"
					}
					cosRTNoteBox(c, p, note2, "")
				case actor.Viewer || actor.PlatformDrill || !cosRTActorCanWrite(actor):
					cosRTNoteBox(c, p, cosRTReadonlyNote(actor), "")
				case !canSubmit:
					ui.Text(c, "请打开该工作项/决策详情后由真人提交审批。").FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				default:
					if strings.TrimSpace(note) != "" {
						cosRTNoteBox(c, p, note, "amber")
					}
					if cosRTBtn(c, "rt-decision-submit", p, "提交审批", btnPrimary, false) {
						st.SubmitDecisionTwoClick(dd.ID)
					}
				}
			})
		} else if strings.TrimSpace(note) != "" {
			cosRTNoteBox(c, p, note, "amber")
		}
	})
}
