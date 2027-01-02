package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func (a *App) cosWLContent(c *ui.Context, s *cosPanel, p *theme.Palette) {
	st := cosWLGetState()
	cur, _ := s.client.tenantInfo()
	if !st.fetching && (st.tenant != cur || (st.list == nil && st.err == "" && st.listErr == "") || cosWLFilterSig(st) != st.fetchedSig) {
		a.cosWLFetch(s)
	}
	if st.tenant == cur && st.err != "" {
		ui.Column(c).Children(func() {
			cosErrLine(c, p, st.err)
			ui.Row(c).FillWidth().Padding(0, 12, 0, 0).Children(func() {
				ui.Button(c, "重试").Key(s.key("wl-retry")).Shrink(0).OnClick(func() { a.cosWLFetch(s) })
			})
		})
		return
	}
	if st.tenant != cur || (st.list == nil && st.listErr == "") {
		cosLoadingLine(c, p)
		return
	}
	canWrite := cosRoleCanManageConsole(s)
	owner := cosIsOwner(s)
	ui.Column(c.Key("cos-work-ledger")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if st.detailID != "" {
			a.cosWLDetailView(c, s, p, st, canWrite, owner)
		} else {
			a.cosWLListView(c, s, p, st, canWrite)
		}
	})
}

func (a *App) cosWLListView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLState, canWrite bool) {
	cosOrcaHeader(c, s, p, "wl", "工作账本", "", "", nil, nil, "", nil, func() {
		if mgBtn(c.Key(s.key("wl-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
			a.cosWLFetch(s)
		}
		if cosWLReadbackVisible(s) {
			if mgBtn(c.Key(s.key("wl-readback-open")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: "核对并完成"}).Shrink(0).Clicked() {
				a.cosWLReadbackOpen(s)
			}
		}
		if canWrite {
			if mgBtn(c.Key(s.key("wl-create-open")), p, btnOpt{V: btnGhost, Sm: true, Label: "新建工作项"}).Shrink(0).Clicked() {
				st.form = "create"
				st.actErr, st.note, st.confirm = "", "", ""
			}
		}
	})
	// 汇总
	if st.summary != nil {
		ct := st.summary.Counts
		ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 12).Children(func() {
			for _, kv := range []struct {
				label, view string
				n           int
			}{
				{"进行中", "all", ct.Active}, {"我负责", "mine", ct.Mine}, {"委派/返工", "delegated", ct.Delegated},
				{"等待中", "waiting", ct.Waiting}, {"待解决", "blocked", ct.Blocked}, {"逾期", "overdue", ct.Overdue},
				{"未完成要求", "all", ct.PendingObligations},
			} {
				active := st.view == kv.view && (kv.view != "all" || kv.label == "进行中")
				b := ui.ButtonBase(c.Key(s.key("wl-sum-"+kv.label))).Shrink(0).Radius(999).
					Padding(3.25, 9.75).AlignItems(ui.Center).Label(kv.label)
				if active {
					b.Background(p.Primary.Alpha(0.12))
				}
				b.Children(func() {
					ink := p.MutedForeground
					if active {
						ink = p.Primary
					}
					ui.Text(c, fmt.Sprintf("%s %d", kv.label, kv.n)).FontSize(textXs).TextColor(ink).MaxLines(1)
				})
				if b.Clicked() {
					if kv.view != "all" {
						st.view = kv.view
					} else {
						st.view = "all"
					}
					a.cosWLFetch(s)
				}
			}
		})
	}
	// view chips + 搜索
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 12).Children(func() {
		for _, v := range []struct{ id, label string }{{"all", "全部"}, {"mine", "我负责"}, {"delegated", "委派/返工"}, {"waiting", "等待中"}, {"blocked", "待解决"}, {"overdue", "逾期"}} {
			active := st.view == v.id
			b := ui.ButtonBase(c.Key(s.key("wl-view-"+v.id))).Shrink(0).Radius(999).
				Padding(3.25, 9.75).AlignItems(ui.Center).Label(v.label)
			if active {
				b.Background(p.Primary.Alpha(0.12))
			}
			b.Children(func() {
				ink := p.MutedForeground
				if active {
					ink = p.Primary
				}
				ui.Text(c, v.label).FontSize(textXs).TextColor(ink).MaxLines(1)
			})
			if b.Clicked() {
				st.view = v.id
				a.cosWLFetch(s)
			}
		}
		ui.PopoverMenuButton(c, map[string]string{"active": "状态：未关闭", "": "状态：全部", "waiting": "状态：等待中", "blocked": "状态：待解决"}[st.status], func(m *ui.Menu) {
			for _, opt := range []string{"active", "", "waiting", "blocked"} {
				label := map[string]string{"active": "未关闭", "": "全部", "waiting": "等待中", "blocked": "待解决"}[opt]
				it := m.Item(label).Checked(st.status == opt)
				if it.Chosen() {
					st.status = opt
					a.cosWLFetch(s)
				}
			}
		})
		ui.TextInput(c.Key(s.key("wl-q")), &st.q).Grow(1).MinWidth(120).Placeholder("搜索订单号/标题/客户/货品…")
		ui.Button(c, "搜索").Key(s.key("wl-q-go")).Shrink(0).OnClick(func() { a.cosWLFetch(s) })
	})
	// 多维筛选行（后端真参数：日期字段/日期范围/负责人/规则/分类/订单状态）
	ui.Row(c).FillWidth().Shrink(0).Wrap().Gap(6).Margin(0, 12, 2, 12).AlignItems(ui.Center).Children(func() {
		ui.PopoverMenuButton(c, cosWLDateFieldLabel(st.dateField), func(m *ui.Menu) {
			for _, o := range cosWLDateFieldOptions {
				it := m.Item(o[1]).Checked(st.dateField == o[0])
				if it.Chosen() {
					st.dateField = o[0]
					a.cosWLFetch(s)
				}
			}
		})
		cosDateRangeBar(c, p, s.key("wl"), &st.dates, cosDateRangePresets(), nil)
		ui.Box(c).Width(104).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("wl-owner")), &st.ownerIn).Placeholder("负责人")
		})
		ui.Box(c).Width(88).Shrink(0).Children(func() {
			ui.TextInput(c.Key(s.key("wl-rule")), &st.ruleID).Placeholder("规则编号")
		})
		ui.PopoverMenuButton(c, cosWLCategoryLabel(st.category), func(m *ui.Menu) {
			for _, o := range [][2]string{{"", "分类：全部"}, {"manual", "分类：手动创建"}, {"auto", "分类：系统生成"}} {
				it := m.Item(o[1]).Checked(st.category == o[0])
				if it.Chosen() {
					st.category = o[0]
					a.cosWLFetch(s)
				}
			}
		})
		ui.PopoverMenuButton(c, cosWLOrderStatusLabel(st.orderStatus), func(m *ui.Menu) {
			opts := append([][2]string{{"", "订单状态：全部"}}, cosWLOrderStatusOptions()...)
			for _, o := range opts {
				it := m.Item(o[1]).Checked(st.orderStatus == o[0])
				if it.Chosen() {
					st.orderStatus = o[0]
					a.cosWLFetch(s)
				}
			}
		})
		ui.Button(c, "应用").Key(s.key("wl-filters-go")).Shrink(0).OnClick(func() { a.cosWLFetch(s) })
		if st.ownerIn != "" || st.ruleID != "" || st.category != "" || st.orderStatus != "" || st.dates.cosListActive() || st.dateField != "" {
			cb := ui.ButtonBase(c.Key(s.key("wl-filters-clear"))).Shrink(0).Label("清空筛选")
			cb.Children(func() { ui.Text(c, "清空筛选").FontSize(textXs).TextColor(p.Primary).MaxLines(1) })
			if cb.Clicked() {
				st.dateField, st.ownerIn, st.ruleID, st.category, st.orderStatus = "", "", "", "", ""
				st.dates.cosListClear()
				cosListSyncPrev(&st.dates.DateFrom)
				cosListSyncPrev(&st.dates.DateTo)
				a.cosWLFetch(s)
			}
		}
	})
	if st.actErr != "" {
		ui.Text(c, st.actErr).FontSize(textXs).TextColor(p.Destructive).Margin(0, 12, 2, 0).Wrap()
	}
	if st.note != "" && st.actErr == "" {
		ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(0, 12, 2, 0).Wrap()
	}
	if canWrite && st.form == "create" {
		a.cosWLCreateForm(c, s, p, st)
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12).Children(func() {
			if st.listErr != "" {
				cosErrLine(c, p, "工作账本读取失败："+st.listErr)
				return
			}
			if st.list == nil || len(st.list.Items) == 0 {
				cosEmptyLine(c, p, "当前筛选下没有工作项。")
				return
			}
			ui.Text(c, fmt.Sprintf("共 %d 项（显示 %d 项）· 点击卡片查看详情", st.list.Total, st.list.Count)).
				FontSize(textXs).TextColor(p.MutedForeground).Margin(0, 0, 4, 6)
			for _, it := range st.list.Items {
				a.cosWLItemCard(c, s, p, it)
			}
			// 加载更多（offset 续拉；已到底则提示）
			if st.list.Count < st.list.Total {
				mb := ui.ButtonBase(c.Key(s.key("wl-more"))).Shrink(0).Label("加载更多")
				mb.Children(func() { ui.Text(c, "加载更多").FontSize(textXs).TextColor(p.Primary) })
				if mb.Clicked() {
					a.cosWLMore(s)
				}
				if st.loadingMore {
					ui.Text(c, "加载中…").FontSize(textXs).TextColor(p.MutedForeground)
				}
			}
		})
	})
	a.cosWLReadbackOverlay(c, s, p, func() { a.cosWLFetch(s) })
}

func (a *App) cosWLItemCard(c *ui.Context, s *cosPanel, p *theme.Palette, it cosWLItem) {
	b := ui.ButtonBase(c.Key("cos-wl-item-"+it.ID)).FillWidth().Shrink(0).Padding(8, 10).Margin(0, 0, 5, 0).
		Radius(radiusMd).Border(1, p.Border.Alpha(0.85)).Background(p.Card).AlignItems(ui.Center).Gap(10)
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	meta := []string{}
	if it.ID != "" {
		meta = append(meta, it.ID)
	}
	if it.OwnerRole != "" || it.OwnerUserID != "" {
		meta = append(meta, it.ownerLabel())
	}
	if it.ObjectID != "" {
		meta = append(meta, cosHumanObjectLabel(it.ObjectType, it.ObjectID))
	}
	if it.RuleTitle != "" {
		meta = append(meta, it.RuleTitle)
	} else if it.RuleID != "" {
		meta = append(meta, it.RuleID)
	}
	if it.StageName != "" {
		meta = append(meta, "环节 "+cosPlainText(cosHumanStageLabel(it.StageName)))
	}
	if it.WaitingSince != "" {
		meta = append(meta, "等待自 "+cosalertsTime(it.WaitingSince))
	}
	if it.DueAt != "" {
		meta = append(meta, "截止 "+cosalertsTime(it.DueAt))
	}
	if it.BlockerReason != "" || it.BlockerCode != "" {
		meta = append(meta, "待解决："+cosWLBlockerReasonText(it.BlockerCode, it.BlockerReason))
	}
	b.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, cosPlainText(it.title())).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).
					Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				g2Badge(c, cosWLStatusLabel(it.Status), p.MutedForeground, ui.Color{}, p.Border)
			})
			if len(meta) > 0 {
				ui.Text(c, cosPlainText(strings.Join(meta, " · "))).FontSize(textXs).TextColor(p.MutedForeground).
					MaxLines(1).Ellipsis("…")
			}
		})
		ui.Text(c, "查看详情 ›").FontSize(textXs).FontWeight(600).TextColor(p.Primary).Shrink(0).MaxLines(1)
	})
	if b.Clicked() {
		a.cosWLOpenDetail(s, it.ID)
	}
}

func (a *App) cosWLCreateForm(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLState) {
	ui.Column(c.Key("cos-wl-create")).FillWidth().Padding(9).Margin(0, 12, 8, 12).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Text(c, "新建工作项（手动创建，保存后写入操作记录）").
			FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Wrap()
		ui.TextInput(c.Key(s.key("wl-c-title")), &st.cTitle).FillWidth().Margin(4, 0, 0, 0).Placeholder("标题（必填，最多 200 字）")
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("wl-c-objtype")), &st.cObjType).Width(96).Placeholder("对象类型")
			ui.TextInput(c.Key(s.key("wl-c-objid")), &st.cObjID).Grow(1).MinWidth(0).Placeholder("对象编号（可空）")
			ui.TextInput(c.Key(s.key("wl-c-rule")), &st.cRuleID).Width(80).Placeholder("规则编号")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			ui.TextInput(c.Key(s.key("wl-c-owneruser")), &st.cOwnerUser).Grow(1).MinWidth(0).Placeholder("负责人账号（可空）")
			ui.TextInput(c.Key(s.key("wl-c-ownerrole")), &st.cOwnerRole).Grow(1).MinWidth(0).Placeholder("负责人角色（可空）")
			ui.TextInput(c.Key(s.key("wl-c-service")), &st.cServiceKey).Width(130).Placeholder("服务标识（可空）")
		})
		ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Box(c).Grow(1)
			ui.Button(c, "取消").Key(s.key("wl-c-cancel")).Shrink(0).OnClick(func() { st.form = ""; st.confirm, st.actErr = "", "" })
			if st.busy == "create" {
				ui.Text(c, "创建中…").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
			} else if st.confirm == "create" {
				ui.Text(c, "确认新建并写入操作记录？").FontSize(textXs).TextColor(cvIndAmber(p)).Shrink(0)
				ui.Button(c, "确认创建").Key(s.key("wl-c-confirm")).Shrink(0).OnClick(func() { a.cosWLCreateSubmit(s) })
			} else {
				ui.Button(c, "创建").Key(s.key("wl-c-save")).Shrink(0).OnClick(func() {
					if strings.TrimSpace(st.cTitle) == "" {
						st.actErr, st.note = "新建失败：标题必填", ""
						return
					}
					st.actErr, st.note, st.confirm = "", "", "create"
				})
			}
		})
	})
}

func (a *App) cosWLDetailView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLState, canWrite, owner bool) {
	cosOrcaHeader(c, s, p, "wl-detail", "工作项 "+st.detailID, "", "← 返回列表", func() {
		st.detailID, st.detail, st.detailErr, st.form, st.confirm, st.busy, st.actErr, st.note = "", nil, "", "", "", "", "", ""
	}, nil, "", nil, func() {
		if mgBtn(c.Key(s.key("wl-detail-refresh")), p, btnOpt{V: btnGhost, Sm: true, Label: "刷新"}).Shrink(0).Clicked() {
			a.cosWLFetchDetail(s)
		}
	})
	if st.detailLoading && st.detail == nil {
		cosLoadingLine(c, p)
		return
	}
	if st.detailErr != "" && st.detail == nil {
		cosErrLine(c, p, "详情读取失败："+st.detailErr)
		return
	}
	d := st.detail
	if d == nil {
		cosLoadingLine(c, p)
		return
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, cosPlainText(d.title())).FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
				g2Badge(c, cosWLStatusLabel(d.Status), p.MutedForeground, ui.Color{}, p.Border)
			})
			meta := []string{d.ID}
			if d.ObjectID != "" || d.ObjectType != "" {
				meta = append(meta, cosHumanObjectLabel(d.ObjectType, d.ObjectID))
			}
			if d.OwnerRole != "" || d.OwnerUserID != "" {
				meta = append(meta, "负责 "+d.ownerLabel())
			}
			if d.RuleTitle != "" {
				meta = append(meta, d.RuleTitle)
			}
			if d.StageName != "" {
				meta = append(meta, "环节 "+cosPlainText(cosHumanStageLabel(d.StageName)))
			}
			if d.NextStageName != "" {
				meta = append(meta, "下一环节 "+cosPlainText(cosHumanStageLabel(d.NextStageName)))
			}
			if d.WorkflowID != "" {
				meta = append(meta, "流程："+cosWLFlowDisplayLabel(d.WorkflowID))
			}
			if d.UpdatedAt != "" {
				meta = append(meta, "更新 "+cosalertsTime(d.UpdatedAt))
			}
			ui.Text(c, cosPlainText(strings.Join(meta, " · "))).FontSize(textXs).TextColor(p.MutedForeground).Margin(3, 0, 0, 0).Wrap()
			extra := []string{}
			if d.ProgressSummary != "" {
				extra = append(extra, "进度："+d.ProgressSummary)
			}
			if d.StagesTotal > 0 {
				extra = append(extra, fmt.Sprintf("阶段 %d/%d", d.StagesDone, d.StagesTotal))
			}
			if d.CurrentStage != "" {
				extra = append(extra, "当前阶段 "+cosPlainText(cosHumanStageLabel(d.CurrentStage)))
			}
			if d.WaitingSince != "" {
				extra = append(extra, "等待自 "+cosalertsTime(d.WaitingSince))
			}
			if d.DueAt != "" {
				extra = append(extra, "截止 "+cosalertsTime(d.DueAt))
			}
			if d.BlockerReason != "" || d.BlockerCode != "" {
				extra = append(extra, "待解决："+cosWLBlockerReasonText(d.BlockerCode, d.BlockerReason))
			}
			if d.ObligationsWaivedBy != "" {
				line := "已免除剩余要求：" + d.ObligationsWaivedBy
				if r := strings.TrimSpace(d.ObligationsWaivedReason); r != "" {
					line += "（" + r + "）"
				}
				extra = append(extra, line)
			}
			if len(extra) > 0 {
				ui.Text(c, cosPlainText(strings.Join(extra, " · "))).FontSize(textXs).TextColor(p.Foreground).Margin(2, 0, 0, 0).Wrap()
			}
			if d.CloseGate.OK {
				ui.Text(c, "完成条件：可以结束").FontSize(textXs).TextColor(cosIndGreen(p)).Margin(3, 0, 0, 0).Wrap()
			} else {
				ui.Text(c, "完成条件：暂时不能结束").FontSize(textXs).FontWeight(600).TextColor(cvIndAmber(p)).Margin(3, 0, 0, 0).Wrap()
				lines := cosWLGateBlockerLines(d.CloseGate)
				if len(lines) == 0 {
					lines = []string{"还有要求没满足，请先处理后重试"}
				}
				for _, line := range lines {
					ui.Text(c, "⚠ "+line).FontSize(textXs).TextColor(cvIndAmber(p)).Margin(2, 0, 0, 0).Wrap()
				}
			}
			if len(d.RemainingObligations) > 0 {
				txt := cosWLRemainingObligationsText(d.RemainingObligations)
				if txt == "" {
					txt = "有待处理事项"
				}
				ui.Text(c, fmt.Sprintf("未完成的要求（%d 项）：%s", len(d.RemainingObligations), txt)).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			if len(d.Contract) > 0 {
				ui.Text(c, "交付要求").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(8, 0, 2, 0)
				for _, line := range cosWLContractLines(d.Contract) {
					ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				}
			} else {
				ui.Text(c, "交付要求：还没设置").FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
			}
			tech := map[string]any{"close_gate": d.CloseGate, "contract": d.Contract, "wait_conditions": d.WaitConditions}
			if d.WorkflowID != "" {
				tech["workflow_id"] = d.WorkflowID
			}
			if d.BlockerCode != "" || d.BlockerReason != "" {
				tech["blocker"] = map[string]any{"code": d.BlockerCode, "reason": d.BlockerReason}
			}
			cosHumanTechFold(c, p, "wl-detail-"+d.ID, cosHumanJSON(tech))

			// 操作区
			if canWrite {
				ui.Row(c).FillWidth().Wrap().Gap(6).Margin(8, 0, 0, 0).Children(func() {
					btns := []struct{ id, label string }{{"result", "填写处理结果"}, {"accept", "确认"}, {"deliver", "记录交付"}, {"wait", "登记等待事项"}, {"handoff", "交接"}, {"close", "完成并结束"}}
					if owner {
						btns = append(btns, struct{ id, label string }{"waive", "免除剩余要求"})
						btns = append(btns, struct{ id, label string }{"contract", "调整交付要求"})
					}
					for _, b := range btns {
						btn := ui.Button(c, b.label).Key(s.key("wl-act-" + b.id)).Shrink(0)
						uiID := b.id
						btn.OnClick(func() {
							st.form = uiID
							st.confirm, st.actErr, st.note = "", "", ""
							if uiID == "contract" {
								st.ctC01, st.ctC02, st.ctC03, st.ctC04, st.ctRequired = cosWLContractPrefill(st.detail.Contract)
								st.ctReason, st.ctApprovedBy = "", ""
							}
						})
					}
				})
			}
			if st.actErr != "" {
				ui.Text(c, st.actErr).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
			}
			if st.note != "" && st.actErr == "" {
				ui.Text(c, st.note).FontSize(textXs).TextColor(cosIndGreen(p)).Margin(4, 0, 0, 0).Wrap()
			}
			if canWrite && st.form != "" && st.form != "create" {
				a.cosWLDetailActionForm(c, s, p, st, d, owner)
			}

			// 结果 / 验收 / 投递 / 等待
			a.cosWLDetailSections(c, s, p, st, d, canWrite)
		})
	})
}

func (a *App) cosWLDetailActionForm(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLState, d *cosWLDetail, owner bool) {
	ui.Column(c.Key("cos-wl-action-form")).FillWidth().Padding(9).Margin(6, 0, 0, 0).Radius(radiusSm).Border(1, p.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			label := map[string]string{"result": "填写处理结果", "accept": "确认处理结果", "deliver": "记录交付", "wait": "登记等待事项", "handoff": "交接", "waive": "免除剩余要求（仅所有者）", "contract": "调整交付要求（仅所有者）", "close": "完成并结束"}[st.form]
			ui.Text(c, label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).MaxLines(1)
			ui.Button(c, "收起").Key(s.key("wl-form-close")).Shrink(0).OnClick(func() { st.form = ""; st.confirm, st.actErr = "", "" })
		})
		switch st.form {
		case "result":
			ui.TextInput(c.Key(s.key("wl-res-summary")), &st.resSummary).FillWidth().Margin(4, 0, 0, 0).Placeholder("处理结果摘要（必填，最多 1000 字）")
			a.cosWLConfirmRow(c, s, p, st, "result", "提交处理结果并写入操作记录？", d.ID)
		case "accept":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.PopoverMenuButton(c, cosWLVerdictLabel(st.accVerdict), func(m *ui.Menu) {
					for _, v := range []string{"accepted", "rejected"} {
						it := m.Item(cosWLVerdictLabel(v)).Checked(st.accVerdict == v)
						if it.Chosen() {
							st.accVerdict = v
						}
					}
				})
				ui.TextInput(c.Key(s.key("wl-acc-result")), &st.accResultID).Grow(1).MinWidth(0).Placeholder("处理结果编号（可空=最新结果）")
			})
			ui.TextInput(c.Key(s.key("wl-acc-notes")), &st.accNotes).FillWidth().Margin(4, 0, 0, 0).Placeholder("确认备注（可空 ≤1000）")
			a.cosWLConfirmRow(c, s, p, st, "accept", "记录确认结果并写入操作记录？选「驳回」会退回重做。", d.ID)
		case "deliver":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("wl-del-channel")), &st.delChannel).Width(120).Placeholder("交付渠道（必填）")
				ui.TextInput(c.Key(s.key("wl-del-ref")), &st.delChannelRef).Grow(1).MinWidth(0).Placeholder("渠道单号（可空）")
			})
			ui.TextInput(c.Key(s.key("wl-del-acc")), &st.delAcceptanceID).FillWidth().Margin(4, 0, 0, 0).Placeholder("确认记录编号（可空）")
			a.cosWLConfirmRow(c, s, p, st, "deliver", "记录交付并写入操作记录？", d.ID)
		case "wait":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("wl-wait-kind")), &st.waitKind).Width(110).Placeholder("条件类型")
				ui.TextInput(c.Key(s.key("wl-wait-objtype")), &st.waitObjType).Width(110).Placeholder("对象类型")
				ui.TextInput(c.Key(s.key("wl-wait-objid")), &st.waitObjID).Grow(1).MinWidth(0).Placeholder("对象编号")
			})
			a.cosWLConfirmRow(c, s, p, st, "wait", "登记等待事项并把工作项设为等待中？", d.ID)
		case "handoff":
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("wl-ho-user")), &st.hoOwnerUser).Grow(1).MinWidth(0).Placeholder("负责人账号")
				ui.TextInput(c.Key(s.key("wl-ho-role")), &st.hoOwnerRole).Grow(1).MinWidth(0).Placeholder("负责人角色")
				ui.TextInput(c.Key(s.key("wl-ho-agent")), &st.hoAgentID).Grow(1).MinWidth(0).Placeholder("负责智能体")
			})
			ui.TextInput(c.Key(s.key("wl-ho-reason")), &st.hoReason).FillWidth().Margin(4, 0, 0, 0).Placeholder("交接原因（可空，最多 300 字）")
			a.cosWLConfirmRow(c, s, p, st, "handoff", "确认交接并写入操作记录？", d.ID)
		case "waive":
			if !owner {
				ui.Text(c, "仅所有者可以免除剩余要求。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				return
			}
			ui.TextInput(c.Key(s.key("wl-waive-reason")), &st.waiveReason).FillWidth().Margin(4, 0, 0, 0).Placeholder("免除原因（必填，最多 300 字）")
			a.cosWLConfirmRow(c, s, p, st, "waive", "确认免除剩余要求？仅所有者可操作，会写入操作记录并保留记录。", d.ID)
		case "contract":
			if !owner {
				ui.Text(c, "仅所有者可以调整交付要求。").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				return
			}
			ui.Text(c, "调整交付要求（仅所有者，高级编辑）：下面四项是可选的明细，按列表格式填写（可留空表示没有）；默认每项为「必需」；保存后写入操作记录并保留历史版本。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
				ui.TextInput(c.Key(s.key("wl-ct-reason")), &st.ctReason).Grow(1).MinWidth(0).Placeholder("修订原因（必填，最多 300 字）")
				ui.TextInput(c.Key(s.key("wl-ct-approved")), &st.ctApprovedBy).Width(140).Placeholder("确认人（可空）")
				reqLabel := "必需：是"
				if !st.ctRequired {
					reqLabel = "必需：否"
				}
				ui.PopoverMenuButton(c, reqLabel, func(m *ui.Menu) {
					if m.Item("必需：是").Checked(st.ctRequired).Chosen() {
						st.ctRequired = true
					}
					if m.Item("必需：否").Checked(!st.ctRequired).Chosen() {
						st.ctRequired = false
					}
				})
			})
			for _, fld := range []struct {
				key, label string
				v          *string
			}{
				{"c01", "需要提交的材料（高级列表）", &st.ctC01},
				{"c02", "需要满足的条件（高级列表）", &st.ctC02},
				{"c03", "交给谁（高级列表）", &st.ctC03},
				{"c04", "在哪里交付（高级列表）", &st.ctC04},
			} {
				ui.Text(c, fld.label).FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
				ui.TextAreaBase(c.Key(s.key("wl-ct-"+fld.key)), fld.v).Lines(2, 5).MinHeight(52).FillWidth().Margin(2, 0, 0, 0)
			}
			a.cosWLConfirmRow(c, s, p, st, "contract", "确认调整交付要求？仅所有者可操作，保存后写入操作记录并生成新版本。", d.ID)
		case "close":
			if st.confirm == "close" {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(5, 0, 0, 0).Children(func() {
					ui.Text(c, "确认结束？系统会先检查完成条件；还有要求没满足时不能结束。").
						FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "取消").Key(s.key("wl-close-cancel")).Shrink(0).OnClick(func() { st.confirm = "" })
					ui.Button(c, "确认结束").Key(s.key("wl-close-confirm")).Shrink(0).OnClick(func() {
						a.cosWLDetailActionSubmit(s, "close")
					})
				})
			} else {
				ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "结束前会检查交付要求、处理结果、确认记录、交付记录、等待事项和未完成的要求。").
						FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
					ui.Button(c, "检查并结束").Key(s.key("wl-close-prep")).Shrink(0).OnClick(func() { st.confirm = "close" })
				})
			}
		}
	})
}

func (a *App) cosWLConfirmRow(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLState, action, hint, itemID string) {
	ui.Row(c).FillWidth().Margin(5, 0, 0, 0).AlignItems(ui.Center).Gap(6).Children(func() {
		if st.busy == action {
			ui.Text(c, "处理中…").FontSize(textXs).TextColor(p.MutedForeground).Grow(1)
		} else if st.confirm == action {
			ui.Text(c, hint).FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
			ui.Button(c, "取消").Key(s.key("wl-confirm-cancel-" + action)).Shrink(0).OnClick(func() { st.confirm = "" })
			ui.Button(c, "确认").Key(s.key("wl-confirm-ok-" + action)).Shrink(0).OnClick(func() {
				a.cosWLDetailActionSubmit(s, action)
			})
		} else {
			ui.Box(c).Grow(1)
			ui.Button(c, "下一步").Key(s.key("wl-confirm-prep-" + action)).Shrink(0).OnClick(func() {
				st.actErr, st.confirm = "", action
			})
		}
	})
}

func (a *App) cosWLDetailSections(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosWLState, d *cosWLDetail, canWrite bool) {
	// 等待条件
	if len(d.WaitConditions) > 0 {
		ui.Text(c, "等待事项").FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 4, 0)
		for _, w := range d.WaitConditions {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Children(func() {
				line := cosWLWaitLine(w)
				ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
				if canWrite && w.Status == "active" && st.busy == "" {
					if st.confirm == "wait-cancel:"+w.ID {
						ui.Button(c, "取消").Key(s.key("wl-wcancel-cancel-" + w.ID)).Shrink(0).OnClick(func() { st.confirm = "" })
						ui.Button(c, "确认取消等待").Key(s.key("wl-wcancel-ok-" + w.ID)).Shrink(0).OnClick(func() {
							st.waitIDToCancel = w.ID
							a.cosWLDetailActionSubmit(s, "wait-cancel")
						})
					} else {
						ui.Button(c, "取消等待").Key(s.key("wl-wcancel-" + w.ID)).Shrink(0).OnClick(func() {
							st.confirm = "wait-cancel:" + w.ID
						})
					}
				}
			})
		}
	}
	ui.Text(c, fmt.Sprintf("处理结果（%d）", len(d.Results))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 4, 0)
	if len(d.Results) == 0 {
		ui.Text(c, "暂无处理结果。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	for _, r := range d.Results {
		summary := strings.TrimSpace(r.Summary)
		if summary == "" {
			summary = "暂无摘要"
		}
		line := r.ID + " · " + cosWLStatusLabel(r.Status) + " · " + summary
		if r.ExecutorID != "" {
			line += " · " + r.ExecutorID
		}
		if r.CreatedAt != "" {
			line += " · " + cosalertsTime(r.CreatedAt)
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	ui.Text(c, fmt.Sprintf("确认记录（%d）", len(d.Acceptances))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 4, 0)
	if len(d.Acceptances) == 0 {
		ui.Text(c, "暂无确认记录。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	for _, ac := range d.Acceptances {
		line := ac.ID + " · " + cosWLVerdictLabel(ac.Verdict)
		if ac.ResultID != "" {
			line += " · 处理结果 " + ac.ResultID
		}
		if ac.Notes != "" {
			line += " · " + ac.Notes
		}
		if ac.DecidedAt != "" {
			line += " · " + cosalertsTime(ac.DecidedAt)
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
	ui.Text(c, fmt.Sprintf("交付记录（%d）", len(d.Deliveries))).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Margin(10, 0, 4, 0)
	if len(d.Deliveries) == 0 {
		ui.Text(c, "暂无交付记录。").FontSize(textXs).TextColor(p.MutedForeground)
	}
	for _, dl := range d.Deliveries {
		ch := cosHumanTerm(dl.Channel)
		if ch == "" {
			if cosHumanHasHan(dl.Channel) {
				ch = dl.Channel
			} else if strings.TrimSpace(dl.Channel) != "" {
				ch = "其他渠道"
			} else {
				ch = "未填写"
			}
		}
		line := dl.ID + " · 渠道 " + ch + " · " + cosWLStatusLabel(dl.Status)
		if dl.ChannelRef != "" {
			line += " · " + dl.ChannelRef
		}
		if dl.AcceptanceID != "" {
			line += " · 确认记录 " + dl.AcceptanceID
		}
		if dl.DeliveredAt != "" {
			line += " · " + cosalertsTime(dl.DeliveredAt)
		}
		ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
	}
}
