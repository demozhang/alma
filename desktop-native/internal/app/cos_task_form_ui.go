package app

// 无人车「任务生成单」浮层 UI（2027-01-01）：沿用 cosTreatOverlay 的 Overlay + 遮罩 +
// Esc 关闭；面板内文字按钮一律 mgBtn（不新增按钮守卫项）。到达时间不画输入框，只展示后端测算。

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// cosTaskFormOverlay 浮层入口（在 cosUVDChatWorkbench 的 Row 后调用；open 才画）。
func (a *App) cosTaskFormOverlay(c *ui.Context, s *cosPanel, p *theme.Palette) {
	if c == nil || s == nil || s.client == nil {
		return
	}
	st := cosTaskFormGet()
	if !st.open {
		return
	}
	cur, _ := s.client.tenantInfo()
	if st.tenant != "" && cur != "" && st.tenant != cur {
		// 租户切换：旧租户的生成单不画（状态在下次打开时按租户重置）
		return
	}
	a.cosTaskFormLoadCatalog(s, false)
	curW, curH := c.Size()
	width := float32(960)
	if curW < 1000 {
		width = curW - 32
	}
	if width < 380 {
		width = 380
	}
	scrollH := curH - 140
	if scrollH < 280 {
		scrollH = 280
	}
	if scrollH > 4000 {
		scrollH = 4000
	}
	// 任务生成单是表单（有输入框、按钮组、表格行），必须用 DialogBase：
	// 它把面板本身标成可点击区、遮罩只处理面板外点击。旧 ButtonBase 遮罩把
	// 「点输入框/点空白」也当成 back.Clicked，导致一碰文本框就关掉弹窗，
	// 鼠标右键菜单、光标定位、键盘粘贴都无从谈起（与 Orca Dialog/Dropdown 的
	// 面板隔离点击一致）。Esc/点遮罩仍关闭。
	open := st.open
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.Foreground.Alpha(0.18))
		panel.Children(func() {
			a.cosTaskFormPanel(c, s, p, st, width, scrollH)
		})
	})
	if !open {
		if st.submitting {
			// 提交中忽略遮罩/Esc 关闭：保留当前进度和失败项重试入口，提交结束再关闭。
			st.open = true
		} else {
			cosTaskFormClose(st)
		}
	}
}

// cosTaskFormPanel 面板本体：标题带 + 关闭 + 可滚动内容（确认态/表单态）。
func (a *App) cosTaskFormPanel(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState, width, scrollH float32) {
	panel := mgMaterialPanel(ui.Column(c.Key(s.key("tf-panel"))).Width(width), p, mgMatModal)
	panel.Children(func() {
		ui.Row(c).FillWidth().Padding(10, 14, 8, 14).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "任务生成单").FontSize(textSm).FontWeight(600).TextColor(cosWBOrangeInk(p)).Shrink(0)
			ui.Box(c).Grow(1)
			if mgBtn(c.Key(s.key("tf-close")), p, btnOpt{V: btnGhost, Sm: true, Label: "关闭", Disabled: st.submitting}).Shrink(0).Clicked() && !st.submitting {
				cosTaskFormClose(st)
			}
		})
		ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
		// 粘性进度/结果条：固定在标题与滚动区之间，始终可见（不随内容滚走）。
		a.cosTaskFormProgressBar(c, s, p, st)
		if st.scroll == nil {
			st.scroll = &ui.ScrollState{}
		}
		if st.scrollToEnd {
			st.scroll.Y = math.MaxFloat32
			st.scrollToEnd = false
		}
		ui.Scroll(c).FillWidth().MaxHeight(scrollH).TrackScroll(st.scroll).Children(func() {
			ui.Column(c).FillWidth().Padding(12, 14, 18, 14).Children(func() {
				if st.confirming {
					a.cosTaskFormConfirmView(c, s, p, st)
				} else {
					a.cosTaskFormFormView(c, s, p, st)
				}
			})
		})
	})
}

type cosTaskFormCounts struct {
	Dispatched int
	Skipped    int
	Failed     int
	Conflict   int
	Created    int
	Pending    int
}

// cosTaskFormResultCounts 统计当前结果（按 status；粘性条与结果区共用，避免口径漂移）。
func cosTaskFormResultCounts(st *cosTaskFormState) cosTaskFormCounts {
	var c cosTaskFormCounts
	if st == nil {
		return c
	}
	for _, no := range st.resultOrder {
		r := st.results[no]
		if r == nil {
			continue
		}
		switch r.Status {
		case cosTaskFormStatusDispatched:
			c.Dispatched++
		case cosTaskFormStatusSkipped:
			c.Skipped++
		case cosTaskFormStatusFailed:
			c.Failed++
		case cosTaskFormStatusConflict:
			c.Conflict++
		case cosTaskFormStatusCreated:
			c.Created++
		case cosTaskFormStatusPending:
			c.Pending++
		}
	}
	return c
}

// cosTaskFormProgressText 粘性条主文案：提交中「正在建单 x/N…」；结束后汇总
// 「建单完成：已预排 A · 未预排 B · 失败/冲突 C」。预排只写系统内占位，
// 不写「已派车」——当前没有给无人车平台下发任务。
func cosTaskFormProgressText(st *cosTaskFormState) string {
	if st == nil {
		return ""
	}
	if st.submitting {
		cur := st.progressCur
		if cur < 1 {
			cur = 1
		}
		total := st.progressTotal
		if total < cur {
			total = cur
		}
		return fmt.Sprintf("正在建单 %d/%d…", cur, total)
	}
	c := cosTaskFormResultCounts(st)
	text := fmt.Sprintf("建单完成：已预排 %d · 未预排 %d · 失败/冲突 %d", c.Dispatched, c.Skipped, c.Failed+c.Conflict)
	if c.Created > 0 {
		text += fmt.Sprintf(" · 预排未完成 %d", c.Created)
	}
	return text
}

// cosTaskFormProgressBar 固定进度/结果条（st.submitting 或有 results 时显示；关闭后下次打开是新单，不再带旧结果）。
// 「查看结果」把滚动区滚到底部（TrackScroll + ScrollState.Y=MaxFloat32，同工作台会话滚动）。
func (a *App) cosTaskFormProgressBar(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	if st == nil || (!st.submitting && len(st.resultOrder) == 0) {
		return
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(6, 14, 6, 14).AlignItems(ui.Center).Gap(8).
		Background(p.Muted.Alpha(0.35)).Children(func() {
		ink := p.Foreground
		if st.submitting {
			ink = cosWBOrangeInk(p)
		} else {
			cnt := cosTaskFormResultCounts(st)
			if cnt.Failed+cnt.Conflict+cnt.Created > 0 {
				ink = cvIndAmber(p)
			} else {
				ink = cosIndGreen(p)
			}
		}
		ui.Text(c, cosTaskFormProgressText(st)).FontSize(cosTextRow).FontWeight(600).
			TextColor(ink).Grow(1).MinWidth(0).Wrap()
		if mgBtn(c.Key(s.key("tf-bar-view")), p, btnOpt{V: btnGhost, Sm: true, Label: "查看结果"}).Shrink(0).Clicked() {
			st.scrollToEnd = true
		}
	})
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.Border)
}

func cosTaskFormWarnText(c *ui.Context, p *theme.Palette, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Text(c, text).FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
}

func cosTaskFormErrText(c *ui.Context, p *theme.Palette, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Text(c, text).FontSize(textXs).TextColor(p.Destructive).Wrap()
}

func cosTaskFormNoteText(c *ui.Context, p *theme.Palette, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Text(c, text).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
}

func cosTaskFormListLines(c *ui.Context, p *theme.Palette, prefix string, list []string, warn bool) {
	for _, it := range list {
		it = strings.TrimSpace(it)
		if it == "" {
			continue
		}
		txt := prefix + it
		if warn {
			cosTaskFormWarnText(c, p, txt)
		} else {
			cosTaskFormNoteText(c, p, txt)
		}
	}
}

// cosTaskFormRowCounts 表单当前站点行数（非空站点）与合计台数。
func cosTaskFormRowCounts(st *cosTaskFormState) (sites, units int) {
	if st == nil {
		return 0, 0
	}
	for _, r := range st.rows {
		if strings.TrimSpace(r.Site) != "" {
			sites++
		}
		units += r.Quantity
	}
	return sites, units
}

// cosTaskFormRowLabel 行站点展示（目录里能解析就用规范编码+名称；否则原样，不编）。
func cosTaskFormRowLabel(st *cosTaskFormState, site string) string {
	site = strings.TrimSpace(site)
	if site == "" {
		return "（未选站点）"
	}
	if st != nil && st.catalog != nil {
		if stn, ok := cosTaskFormFindStation(st.catalog, site); ok {
			return cosTaskFormStationLabel(stn.Code, stn.Name)
		}
	}
	return site
}

// ---- 表单态 ----

func (a *App) cosTaskFormFormView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	locked := st.submitting
	a.cosTaskFormParseView(c, s, p, st)
	a.cosTaskFormOriginView(c, s, p, st)
	a.cosTaskFormRowsView(c, s, p, st)
	a.cosTaskFormOptionsView(c, s, p, st, locked)
	a.cosTaskFormPlanActionView(c, s, p, st)
	if st.plan != nil {
		a.cosTaskFormPlanView(c, s, p, st)
	}
	a.cosTaskFormResultsView(c, s, p, st)
}

func (a *App) cosTaskFormParseView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	ui.Column(c).FillWidth().Children(func() {
		ui.Text(c, "① 粘贴群消息").FontSize(cosTextRow).
			FontWeight(600).TextColor(p.Foreground)
		ta := ui.TextAreaBase(c.Key(s.key("tf-msg")), &st.text)
		ta.Lines(3, 8).MinHeight(72).FillWidth().Margin(4, 0, 0, 0).Disabled(st.parsing || st.submitting).
			Placeholder("例如：FN4 辆 Z036 来3辆 BH来3辆。BE来1辆，Z070 来1辆 BG来2辆，Z065来1辆")
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(6, 0, 0, 0).Children(func() {
			lbl := "识别"
			if st.parsing {
				lbl = "识别中…"
			}
			pb := mgBtn(c.Key(s.key("tf-parse")), p, btnOpt{V: btnOutlineSm, Sm: true, Label: lbl, Disabled: st.parsing || st.submitting})
			pb.Shrink(0)
			if pb.Clicked() && !st.parsing && !st.submitting {
				a.cosTaskFormParseManual(s)
			}
			ui.Text(c, "只预填，不建单").FontSize(textXs).TextColor(p.MutedForeground).
				Grow(1).MinWidth(0).MaxLines(1)
		})
		if st.parsing {
			ui.Text(c, "正在识别…").FontSize(textXs).TextColor(cvIndAmber(p)).Margin(4, 0, 0, 0).Wrap()
		}
		if st.parseErr != "" {
			ui.Text(c, st.parseErr).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
		}
		if pr := st.parsed; pr != nil {
			sites, units := cosTaskFormRowCounts(st)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(6, 0, 0, 0).Children(func() {
				if sites == 0 {
					// 后端只识别到起点与台数（如「DA来三个无人车」）：提示补终点，不猜方向
					code, name := cosTaskFormOriginStation(st)
					ui.Text(c, "已识别起点："+cosTaskFormOriginLabel(code, name)+"；未识别到终点站点，请点下方「添加终点」补充站点（不猜方向）。").
						FontSize(cosTextRow).FontWeight(600).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				} else {
					ui.Text(c, fmt.Sprintf("已识别 %d 站共 %d 台", sites, units)).FontSize(cosTextRow).
						FontWeight(600).TextColor(cosIndGreen(p)).Shrink(0)
				}
				if k := cosTaskFormKindLabel(pr.Kind); k != "" {
					ui.Text(c, "解析类型："+k).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
			})
			cosTaskFormListLines(c, p, "提醒：", []string(pr.Warnings), true)
			cosTaskFormListLines(c, p, "提醒：", st.parseExtra, true)
			cosTaskFormListLines(c, p, "未识别：", []string(pr.Unresolved), true)
			cosTaskFormListLines(c, p, "说明：", []string{pr.Note}, false)
			if len(pr.VehicleLines) > 0 {
				ui.Text(c, fmt.Sprintf("车号清单（%d 行）", len(pr.VehicleLines))).
					FontSize(textXs).TextColor(p.MutedForeground).Margin(2, 0, 0, 0).Wrap()
				for _, vl := range pr.VehicleLines {
					line := "车号：" + orDash(vl.Plate)
					if strings.TrimSpace(vl.Extra) != "" {
						line += " · 备注 " + strings.TrimSpace(vl.Extra)
					}
					if strings.TrimSpace(vl.DestToken) != "" {
						line += " → 目标站 " + strings.TrimSpace(vl.DestToken)
					}
					ui.Text(c, line).FontSize(textXs).TextColor(p.MutedForeground).Wrap()
				}
			}
		}
	})
}

func (a *App) cosTaskFormOriginView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	code, name := cosTaskFormOriginStation(st)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(10, 0, 0, 0).Children(func() {
		ui.Text(c, "② 起点").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		ui.Text(c, cosTaskFormOriginLabel(code, name)).FontSize(cosTextRow).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		lbl := "更换起点"
		if st.pickFor == "origin" {
			lbl = "收起起点搜索"
		}
		b := mgBtn(c.Key(s.key("tf-origin-toggle")), p, btnOpt{V: btnGhost, Sm: true, Label: lbl, Disabled: st.submitting})
		b.Shrink(0)
		if b.Clicked() && !st.submitting {
			if st.pickFor == "origin" {
				st.pickFor, st.pickQuery = "", ""
			} else {
				st.pickFor, st.pickQuery = "origin", ""
				st.vehiclePicker = 0
			}
		}
	})
	if st.pickFor == "origin" {
		a.cosTaskFormPickerView(c, s, p, st, "origin", -1)
	}
}

func (a *App) cosTaskFormRowsView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(10, 0, 0, 0).Children(func() {
		ui.Text(c, "③ 终点与数量").FontSize(cosTextRow).FontWeight(600).
			TextColor(p.Foreground).Grow(1).MinWidth(0)
		ab := mgBtn(c.Key(s.key("tf-add-row")), p, btnOpt{V: btnGhost, Sm: true, Label: "添加终点", Disabled: st.submitting})
		ab.Shrink(0)
		if ab.Clicked() && !st.submitting {
			cosTaskFormAddRow(st)
		}
	})
	for i := range st.rows {
		i := i
		r := st.rows[i]
		ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(6, 8, 6, 8).Radius(8).
			Background(p.Muted.Alpha(0.35)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, fmt.Sprintf("%d.", i+1)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, cosTaskFormRowLabel(st, r.Site)).FontSize(cosTextRow).FontWeight(500).
					TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				if mgBtn(c.Key(s.key(fmt.Sprintf("tf-row-site-%d", i))), p, btnOpt{
					V: btnGhost, Sm: true, Label: "改站", Disabled: st.submitting,
				}).Shrink(0).Clicked() && !st.submitting {
					key := fmt.Sprintf("row:%d", i)
					if st.pickFor == key {
						st.pickFor, st.pickQuery = "", ""
					} else {
						st.pickFor, st.pickQuery = key, ""
						st.vehiclePicker = 0
					}
				}
				minus := mgBtn(c.Key(s.key(fmt.Sprintf("tf-row-minus-%d", i))), p, btnOpt{
					V: btnGhost, Sm: true, Label: "－", Disabled: st.submitting || r.Quantity <= 1,
				})
				minus.Shrink(0)
				if minus.Clicked() && !st.submitting {
					cosTaskFormChangeQty(st, i, -1)
				}
				ui.Text(c, fmt.Sprintf("%d 台", r.Quantity)).FontSize(cosTextRow).TextColor(p.Foreground).
					Width(44).Shrink(0).TextAlign(ui.Center)
				plus := mgBtn(c.Key(s.key(fmt.Sprintf("tf-row-plus-%d", i))), p, btnOpt{
					V: btnGhost, Sm: true, Label: "＋", Disabled: st.submitting || r.Quantity >= 20,
				})
				plus.Shrink(0)
				if plus.Clicked() && !st.submitting {
					cosTaskFormChangeQty(st, i, 1)
				}
				del := mgBtn(c.Key(s.key(fmt.Sprintf("tf-row-del-%d", i))), p, btnOpt{
					V: btnGhost, Sm: true, Label: "删除", Disabled: st.submitting,
				})
				del.Shrink(0)
				if del.Clicked() && !st.submitting {
					cosTaskFormRemoveRow(st, i)
				}
			})
			if st.pickFor == fmt.Sprintf("row:%d", i) {
				a.cosTaskFormPickerView(c, s, p, st, "row", i)
			}
		})
	}
	if len(st.rows) == 0 {
		ui.Text(c, "还没有终点，点「添加终点」。").FontSize(textXs).
			TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
	}
}

// cosTaskFormPickerView 站点搜索选择：catalog 过滤支持编码/名称/别名（316Z065、316BG 都能搜到）。
func (a *App) cosTaskFormPickerView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState, kind string, rowIdx int) {
	ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Padding(8).Radius(8).Border(1, p.Border).
		Background(p.Background).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ti := ui.TextInput(c.Key(s.key(fmt.Sprintf("tf-pick-q-%s-%d", kind, rowIdx))), &st.pickQuery)
			ti.Grow(1).MinWidth(0).Disabled(st.submitting).
				Placeholder("搜索编码、名称或别名")
		})
		if st.catalogErr != "" {
			cosTaskFormErrText(c, p, st.catalogErr)
			if mgBtn(c.Key(s.key("tf-catalog-retry")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试加载站点目录", Disabled: st.submitting}).Shrink(0).Clicked() && !st.submitting {
				a.cosTaskFormLoadCatalog(s, true)
			}
			return
		}
		if st.catalog == nil {
			ui.Text(c, "目录加载中…").FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0)
			return
		}
		list := cosTaskFormFilterStations(st.catalog, st.pickQuery, kind == "origin")
		if len(list) == 0 {
			ui.Text(c, "没有匹配的站点，换个关键词试试。").
				FontSize(textXs).TextColor(p.MutedForeground).Margin(4, 0, 0, 0).Wrap()
			return
		}
		for _, stn := range list {
			stn := stn
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				lbl := "选择 " + cosTaskFormStationLabel(stn.Code, stn.Name)
				b := mgBtn(c.Key(s.key(fmt.Sprintf("tf-pick-%s-%d-%s", kind, rowIdx, stn.Code))), p, btnOpt{
					V: btnGhost, Sm: true, Label: lbl, Disabled: st.submitting,
				})
				b.Shrink(0)
				if b.Clicked() && !st.submitting {
					if kind == "origin" {
						cosTaskFormSetOrigin(st, stn.Code)
					} else {
						cosTaskFormSetRowSite(st, rowIdx, stn.Code)
					}
				}
				if len(stn.Aliases) > 0 {
					ui.Text(c, "别名 "+strings.Join(stn.Aliases, "/")).FontSize(textXs).
						TextColor(p.MutedForeground).Shrink(0)
				}
				if stn.CityArea != "" {
					ui.Text(c, stn.CityArea).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
				}
			})
		}
	})
}

func (a *App) cosTaskFormOptionsView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState, locked bool) {
	ui.Column(c).FillWidth().Margin(10, 0, 0, 0).Children(func() {
		if st.catalogErr != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, st.catalogErr).FontSize(textXs).TextColor(p.Destructive).Grow(1).MinWidth(0).Wrap()
				if mgBtn(c.Key(s.key("tf-catalog-retry-main")), p, btnOpt{V: btnGhost, Sm: true, Label: "重试加载站点目录", Disabled: locked}).Shrink(0).Clicked() && !locked {
					a.cosTaskFormLoadCatalog(s, true)
				}
			})
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "④ 车型").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			models := []cosTaskFormModel(nil)
			if st.catalog != nil {
				models = st.catalog.Models
			}
			if len(models) == 0 {
				ui.Text(c, "车型目录加载中…").FontSize(textXs).TextColor(p.MutedForeground)
			}
			for _, m := range models {
				m := m
				lbl := cosTaskFormModelOptionLabel(m)
				if lbl == "" {
					continue
				}
				on := strings.TrimSpace(m.Code) == strings.TrimSpace(st.vehicleModel)
				if on {
					lbl += " · 已选"
				}
				quotable := m.Quotable == nil || *m.Quotable
				if !quotable {
					lbl += " · 不可报价"
				}
				b := mgBtn(c.Key(s.key("tf-model-"+m.Code)), p, btnOpt{V: btnGhost, Sm: true, Label: lbl, Disabled: locked || !quotable})
				b.Shrink(0)
				if on {
					b.Background(p.Muted)
				}
				if b.Clicked() && !locked && quotable {
					cosTaskFormSetModel(st, m.Code)
				}
			}
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(4, 0, 0, 0).Children(func() {
			if mgBtn(c.Key(s.key("tf-billable")), p, btnOpt{
				V: btnGhost, Sm: true, Label: cosTaskFormBillableLabel(st.billable), Disabled: locked,
			}).Shrink(0).Clicked() && !locked {
				cosTaskFormSetBillable(st, !st.billable)
			}
			ui.Text(c, "单类型").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0).Margin(8, 0, 0, 0)
			for _, ot := range []string{cosTaskFormOrderTypeTemp, cosTaskFormOrderTypePlan} {
				ot := ot
				on := st.orderType == ot
				b := mgBtn(c.Key(s.key("tf-ordertype-"+ot)), p, btnOpt{V: btnGhost, Sm: true, Label: ot, Disabled: locked})
				b.Shrink(0)
				if on {
					b.Background(p.Muted)
				}
				if b.Clicked() && !locked {
					cosTaskFormSetOrderType(st, ot)
				}
			}
		})
	})
}

func (a *App) cosTaskFormPlanActionView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(10, 0, 0, 0).Children(func() {
		disabled := st.planLoading || st.submitting
		lbl := "测算并生成预览"
		if st.planLoading {
			lbl = "正在测算…"
		}
		b := mgBtn(c.Key(s.key("tf-plan-go")), p, btnOpt{V: btnPrimary, Sm: true, Label: lbl, Disabled: disabled})
		b.Shrink(0)
		if b.Clicked() && !disabled {
			a.cosTaskFormPlanRun(s)
		}
	})
	if st.planErr != "" {
		ui.Text(c, st.planErr).FontSize(textXs).TextColor(p.Destructive).Margin(4, 0, 0, 0).Wrap()
	}
}

// ---- 预览态 ----

type cosTaskFormStationGroup struct {
	Code     string
	Name     string
	Count    int
	Distance float64
	Source   string
	Trips    int
	Travel   int
	Arrival  string
}

// cosTaskFormStationGroups 按终点站聚合（保序）：每站距离/来源/行程分钟/预计到达。
func cosTaskFormStationGroups(plan *cosTaskFormPlanResp) []cosTaskFormStationGroup {
	if plan == nil {
		return nil
	}
	out := make([]cosTaskFormStationGroup, 0)
	idx := map[string]int{}
	for _, u := range plan.Units {
		key := strings.ToUpper(strings.TrimSpace(u.DestCode))
		if key == "" {
			key = strings.TrimSpace(u.DestName)
		}
		if i, ok := idx[key]; ok {
			out[i].Count++
			continue
		}
		idx[key] = len(out)
		out = append(out, cosTaskFormStationGroup{
			Code: u.DestCode, Name: u.DestName, Count: 1,
			Distance: u.DistanceKM, Source: u.DistanceSource, Trips: u.HistoryTrips,
			Travel: u.TravelMinutes, Arrival: u.ArrivalAt,
		})
	}
	return out
}

// cosTaskFormSelectedVehicle 当前 unit 选定车辆：返回（车辆编码、候选车、是否手动指定）。
func cosTaskFormSelectedVehicle(st *cosTaskFormState, u cosTaskFormUnit, unitNo int) (string, *cosTaskFormVehicle, bool) {
	sel := strings.TrimSpace(u.VehicleCode)
	if st != nil && st.selected != nil {
		if v, ok := st.selected[unitNo]; ok {
			sel = strings.TrimSpace(v)
		}
	}
	manual := sel != "" && sel != strings.TrimSpace(u.VehicleCode)
	var veh *cosTaskFormVehicle
	if st != nil && st.plan != nil {
		veh = cosTaskFormVehicleByCode(st.plan, sel)
	}
	return sel, veh, manual
}

// cosTaskFormSelectedVehicleLine 表格「车辆」列的一行短文案：只留车牌、
// 推荐/手动标记和当前不可用原因，放不下的口径说明不在这里重复。
func cosTaskFormSelectedVehicleLine(sel string, veh *cosTaskFormVehicle, manual bool, u cosTaskFormUnit) string {
	if sel == "" {
		return "待排"
	}
	tag := "推荐"
	if manual {
		tag = "手动指定"
	}
	if veh == nil {
		name := strings.TrimSpace(u.PlateNo)
		if name == "" {
			name = sel
		}
		return name + " · " + tag + " · 不在候选"
	}
	name := strings.TrimSpace(veh.PlateNo)
	if name == "" {
		name = sel
	}
	line := name + " · " + tag
	if reason := strings.TrimSpace(veh.BlockedReason); reason != "" {
		line += " · " + cosTaskFormBlockedReasonText(reason)
	}
	return line
}

// cosTaskFormShortDistanceSource 表格里程列只用一个词标来源：历史均距写
// 「历史」，坐标估算写「估算」。完整口径（坐标估算不是实测）在展开的
// 测算说明里解释；里程来源未知时不能沉默，明确写「来源未知」。
func cosTaskFormShortDistanceSource(source string, historyTrips int) string {
	switch strings.TrimSpace(source) {
	case "history_avg":
		if historyTrips > 0 {
			return fmt.Sprintf("历史%d趟", historyTrips)
		}
		return "历史"
	case "coordinate_estimate":
		return "估算"
	case "":
		return "来源未知"
	default:
		return "来源未知"
	}
}

// cosTaskFormShortStation 表格站点列优先只写编码（与台账口径一致），
// 没有编码时才退回名称，避免每一行重复「顺丰速运（…店）」长名。
func cosTaskFormShortStation(code, name string) string {
	if c := strings.TrimSpace(code); c != "" {
		return c
	}
	if n := strings.TrimSpace(name); n != "" {
		return n
	}
	return "—"
}

func (a *App) cosTaskFormPlanView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	plan := st.plan
	if plan == nil {
		return
	}
	now := time.Now()
	ui.Column(c).FillWidth().Margin(10, 0, 0, 0).Padding(10).Radius(8).Border(1, p.Border).
		Background(p.Muted.Alpha(0.3)).Children(func() {
		model := strings.TrimSpace(st.vehicleModel)
		if m := strings.TrimSpace(plan.Model); m != "" {
			model = m
		}
		// 提醒只露条数，点开才看全文；不把后端实现说明铺在每一台上。
		warnN := 0
		for _, it := range append(append([]string{}, plan.Warnings...), plan.Unresolved...) {
			if strings.TrimSpace(it) != "" {
				warnN++
			}
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "预览").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			summary := fmt.Sprintf("%d 台 · %s · %s 出发", len(plan.Units), orDash(model), cosTaskFormClock(plan.DepartAt, now))
			if plan.Summary.Unassigned > 0 {
				summary += fmt.Sprintf(" · %d 台待排", plan.Summary.Unassigned)
			}
			ui.Text(c, summary).FontSize(cosTextRow).TextColor(p.Foreground).Grow(1).MinWidth(0).Wrap()
			detailLbl := "说明"
			if warnN > 0 {
				detailLbl = fmt.Sprintf("说明 · %d 条提醒", warnN)
			}
			if st.showPlanDetails {
				detailLbl = "收起"
			}
			if mgBtn(c.Key(s.key("tf-plan-details")), p, btnOpt{V: btnGhost, Sm: true, Label: detailLbl}).Shrink(0).Clicked() {
				st.showPlanDetails = !st.showPlanDetails
			}
		})
		if st.showPlanDetails {
			ui.Column(c).FillWidth().Margin(6, 0, 0, 0).Padding(8).Radius(6).Background(p.Background).Children(func() {
				cosTaskFormNoteText(c, p, "车辆来源："+cosTaskFormPlanSourceLabel(plan.Source))
				cosTaskFormNoteText(c, p, "到达时间 = 出发时间 + 行程（按 30 km/h，最低 15 分钟），由后端测算，不可手填。")
				cosTaskFormNoteText(c, p, "历史均距 = 历史趟次平均；坐标估算 = 直线距离 × 1.4。两种都不是实测。")
				cosTaskFormListLines(c, p, "说明：", []string(plan.Notes), false)
				cosTaskFormListLines(c, p, "提醒：", []string(plan.Warnings), true)
				cosTaskFormListLines(c, p, "未识别：", []string(plan.Unresolved), true)
				cosTaskFormNoteText(c, p, fmt.Sprintf("批次 %s · 重试沿用同一单号", orDash(st.batchID)))
			})
		}

		// 一台一行（台账短列）：序号｜站点｜里程与到达｜车辆｜改选。
		// 距离来源只写「估算/历史N趟」，完整口径收在上面的「说明」里。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(8, 6, 0, 0).Padding(4, 6, 4, 6).Children(func() {
			ui.Text(c, "#").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(24)
			ui.Text(c, "站点").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(64)
			ui.Text(c, "里程 · 预计到达").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(176)
			ui.Text(c, "车辆").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0)
		})
		for i, u := range plan.Units {
			u := u
			no := cosTaskFormUnitNo(u, i)
			ui.Column(c).FillWidth().Margin(2, 0, 0, 0).Padding(4, 6, 4, 6).Radius(6).
				Background(p.Background).Border(1, p.Border).Children(func() {
				sel, veh, manual := cosTaskFormSelectedVehicle(st, u, no)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, fmt.Sprintf("%02d", no)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(24)
					ui.Text(c, cosTaskFormShortStation(u.DestCode, u.DestName)).FontSize(textXs).
						FontWeight(500).TextColor(p.Foreground).Shrink(0).Width(64).MaxLines(1).Ellipsis("…")
					ui.Text(c, fmt.Sprintf("%.1fkm %s · %d分 · %s", u.DistanceKM,
						cosTaskFormShortDistanceSource(u.DistanceSource, u.HistoryTrips), u.TravelMinutes,
						cosTaskFormClock(u.ArrivalAt, now))).FontSize(textXs).TextColor(p.MutedForeground).
						Shrink(0).Width(176).MaxLines(1).Ellipsis("…")
					vehInk := p.Foreground
					if sel == "" || (veh != nil && strings.TrimSpace(veh.BlockedReason) != "") {
						vehInk = cvIndAmber(p)
					}
					ui.Text(c, cosTaskFormSelectedVehicleLine(sel, veh, manual, u)).FontSize(textXs).
						TextColor(vehInk).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					lbl := fmt.Sprintf("改选 #%02d", no)
					if st.vehiclePicker == no {
						lbl = fmt.Sprintf("收起 #%02d", no)
					}
					b := mgBtn(c.Key(s.key(fmt.Sprintf("tf-veh-toggle-%d", no))), p, btnOpt{
						V: btnGhost, Sm: true, Label: lbl, Disabled: st.submitting,
					})
					b.Shrink(0)
					if b.Clicked() && !st.submitting {
						if st.vehiclePicker == no {
							st.vehiclePicker = 0
						} else {
							st.vehiclePicker = no
						}
						st.showBlockedVehicles = false
					}
				})
				if st.vehiclePicker == no {
					ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(6).Radius(6).
						Background(p.Muted.Alpha(0.35)).Children(func() {
						nb := mgBtn(c.Key(s.key(fmt.Sprintf("tf-veh-none-%d", no))), p, btnOpt{
							V: btnGhost, Sm: true, Label: "不指定，待排", Disabled: st.submitting,
						})
						nb.Shrink(0)
						if sel == "" {
							nb.Background(p.Background)
						}
						if nb.Clicked() && !st.submitting {
							cosTaskFormSelectVehicle(st, no, "")
						}
						// 手动指定仍然可用：默认只显示可派车，不可派车点开后再看、仍可点选。
						renderChoice := func(v cosTaskFormVehicle) {
							code := strings.TrimSpace(v.VehicleCode)
							if code == "" {
								return
							}
							ob := mgBtn(c.Key(s.key(fmt.Sprintf("tf-veh-%d-%s", no, code))), p, btnOpt{
								V: btnGhost, Sm: true, Label: cosTaskFormVehicleOptionLabel(v), Disabled: st.submitting,
							})
							ob.Shrink(0)
							if code == sel {
								ob.Background(p.Muted)
							}
							if ob.Clicked() && !st.submitting {
								cosTaskFormSelectVehicle(st, no, code)
							}
						}
						blockedN := 0
						for _, v := range plan.Vehicles {
							if strings.TrimSpace(v.VehicleCode) == "" {
								continue
							}
							if strings.TrimSpace(v.BlockedReason) != "" {
								blockedN++
								continue
							}
							renderChoice(v)
						}
						if blockedN > 0 {
							bl := fmt.Sprintf("不可用车辆（%d）", blockedN)
							if st.showBlockedVehicles {
								bl = "收起不可派"
							}
							if mgBtn(c.Key(s.key(fmt.Sprintf("tf-veh-blocked-toggle-%d", no))), p, btnOpt{
								V: btnGhost, Sm: true, Label: bl, Disabled: st.submitting,
							}).Shrink(0).Clicked() && !st.submitting {
								st.showBlockedVehicles = !st.showBlockedVehicles
							}
							if st.showBlockedVehicles {
								for _, v := range plan.Vehicles {
									if strings.TrimSpace(v.BlockedReason) != "" {
										renderChoice(v)
									}
								}
							}
						}
					})
				}
			})
		}

		// 二次确认入口
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(8, 0, 0, 0).Children(func() {
			if st.submitting {
				ui.Text(c, "正在建单，完成后显示逐条结果…").FontSize(textXs).TextColor(p.MutedForeground)
				return
			}
			if st.submittedBatch != "" && st.submittedBatch == st.batchID {
				ui.Text(c, "本批次已提交；要建新一批，请改输入后重新测算。").
					FontSize(textXs).TextColor(cvIndAmber(p)).Grow(1).MinWidth(0).Wrap()
				return
			}
			cb := mgBtn(c.Key(s.key("tf-confirm-open")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认建单"})
			cb.Shrink(0)
			if cb.Clicked() {
				cosTaskFormConfirmOpen(st)
			}
			ui.Text(c, "下一步核对后再提交。").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
		})
	})
}

// ---- 二次确认态 ----

func (a *App) cosTaskFormConfirmView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	plan := st.plan
	ui.Column(c).FillWidth().Children(func() {
		ui.Text(c, "确认提交").FontSize(textSm).FontWeight(600).TextColor(p.Foreground).Shrink(0)
		if plan == nil || st.batchID == "" {
			cosTaskFormErrText(c, p, "预览已失效（输入已改动），请返回并重新测算后再确认建单。")
			if mgBtn(c.Key(s.key("tf-confirm-back-invalid")), p, btnOpt{V: btnGhost, Sm: true, Label: "返回修改"}).Shrink(0).Clicked() {
				cosTaskFormConfirmBack(st)
			}
			return
		}
		now := time.Now()
		sites := len(cosTaskFormStationGroups(plan))
		ui.Text(c, fmt.Sprintf("%d 台 · %d 站 · %s · %s · %s",
			len(plan.Units), sites, orDash(st.vehicleModel), cosTaskFormOrderTypeOrDefault(st.orderType),
			cosTaskFormBillableLabel(st.billable))).FontSize(cosTextRow).TextColor(p.Foreground).Margin(4, 0, 0, 0).Wrap()
		if n := cosTaskFormPossibleUnassigned(st); n > 0 {
			cosTaskFormWarnText(c, p, fmt.Sprintf("可能未预排：%d 台", n))
		}
		// 二次确认也用短列台账：站点只写编码、车辆只写车牌与状态、到达只在
		// 估算行标「估算」。长口径收在上一步「说明」里，不在这里再铺一遍。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(6, 4, 0, 0).Padding(4, 8, 4, 8).Children(func() {
			ui.Text(c, "#").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(24)
			ui.Text(c, "站点").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(72)
			ui.Text(c, "车辆").FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0)
			ui.Text(c, "预计到达").FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(112).TextAlign(ui.End)
		})
		for i, u := range plan.Units {
			u := u
			no := cosTaskFormUnitNo(u, i)
			sel, veh, manual := cosTaskFormSelectedVehicle(st, u, no)
			vehInk := p.Foreground
			if sel == "" || (veh != nil && strings.TrimSpace(veh.BlockedReason) != "") {
				vehInk = cvIndAmber(p)
			}
			arrival := cosTaskFormClock(u.ArrivalAt, now)
			if cosTaskFormIsEstimateSource(u.DistanceSource) {
				arrival += "（估算）"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Margin(2, 0, 0, 0).Padding(4, 8, 4, 8).Radius(6).
				Background(p.Muted.Alpha(0.35)).Children(func() {
				ui.Text(c, fmt.Sprintf("%02d", no)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(24)
				ui.Text(c, cosTaskFormShortStation(u.DestCode, u.DestName)).FontSize(textXs).FontWeight(500).
					TextColor(p.Foreground).Shrink(0).Width(72).MaxLines(1).Ellipsis("…")
				ui.Text(c, cosTaskFormSelectedVehicleLine(sel, veh, manual, u)).FontSize(textXs).
					TextColor(vehInk).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
				ui.Text(c, arrival).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0).Width(112).
					TextAlign(ui.End).MaxLines(1)
			})
		}
		// 提醒是安全信息，确认时不折叠；预览里的口径说明不重复铺第二遍。
		cosTaskFormListLines(c, p, "提醒：", []string(plan.Warnings), true)
		cosTaskFormNoteText(c, p, "到达时间按提交时重算；估算距离不是实测。")
		cosTaskFormWarnText(c, p, "只建单和系统内预排，不会给无人车下发任务。")
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Margin(10, 0, 0, 0).Children(func() {
			back := mgBtn(c.Key(s.key("tf-confirm-back")), p, btnOpt{V: btnGhost, Sm: true, Label: "返回修改", Disabled: st.submitting})
			back.Shrink(0)
			if back.Clicked() && !st.submitting {
				cosTaskFormConfirmBack(st)
			}
			submitBtn := mgBtn(c.Key(s.key("tf-confirm-submit")), p, btnOpt{V: btnPrimary, Sm: true, Label: "确认建单", Disabled: st.submitting})
			submitBtn.Shrink(0)
			if submitBtn.Clicked() && !st.submitting {
				a.cosTaskFormSubmit(s, false)
			}
		})
		if st.submitErr != "" {
			cosTaskFormErrText(c, p, st.submitErr)
		}
	})
}

// ---- 建单结果 ----

func cosTaskFormResultStatusText(r *cosTaskFormUnitResult) string {
	if r == nil {
		return ""
	}
	switch r.Status {
	case cosTaskFormStatusPending:
		if strings.TrimSpace(r.Stage) != "" {
			return "进行中（" + strings.TrimSpace(r.Stage) + "）"
		}
		return "等待提交"
	case cosTaskFormStatusFailed:
		return "失败"
	case cosTaskFormStatusConflict:
		return "单号已存在（未重复提交）"
	case cosTaskFormStatusCreated:
		return "已建单 · 预排未完成"
	case cosTaskFormStatusDispatched:
		return "已建单 · 已预排"
	case cosTaskFormStatusSkipped:
		return "已建单 · 未预排"
	default:
		return r.Status
	}
}

func cosTaskFormResultInk(p *theme.Palette, r *cosTaskFormUnitResult) ui.Color {
	if r == nil {
		return p.MutedForeground
	}
	switch r.Status {
	case cosTaskFormStatusDispatched:
		return cosIndGreen(p)
	case cosTaskFormStatusFailed, cosTaskFormStatusConflict:
		return p.Destructive
	case cosTaskFormStatusCreated, cosTaskFormStatusSkipped:
		return cvIndAmber(p)
	default:
		return p.MutedForeground
	}
}

// cosTaskFormDispatchPlate 回读里的「实际车辆」只认回执（TripReceipt.plate_no）。
// 真实后端 task.context.vehicle 是报价车型（如 X6），plate_hint 只是提交时的指定提示，
// 都不是实际派车证据——没有回执就返回空，绝不把它们写成「实际车辆」。
func cosTaskFormDispatchPlate(d *cosTaskFormDispatchOut) string {
	if d == nil {
		return ""
	}
	for i := len(d.Receipts) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(d.Receipts[i].PlateNo); s != "" {
			return s
		}
	}
	return ""
}

// cosTaskFormDispatchHint 回读任务 context 里的指定提示（plate_hint；仅作「指定 X（未派）」，
// 不是实际车辆）。
func cosTaskFormDispatchHint(d *cosTaskFormDispatchOut) string {
	if d == nil || d.Task == nil || d.Task.Context == nil {
		return ""
	}
	if s, ok := d.Task.Context["plate_hint"].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// cosTaskFormTaskQueuedLike 任务仍处于待发/排队（无回执时可如实说「指定 X（未派）」）。
func cosTaskFormTaskQueuedLike(d *cosTaskFormDispatchOut) bool {
	if d == nil || d.Task == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(d.Task.Status)) {
	case "queued", "planned", "pending", "draft", "todo", "待发", "待派":
		return true
	}
	return false
}

// cosTaskFormReadbackText 回读摘要（承诺/任务状态/回执/实际车辆）。
func cosTaskFormReadbackText(d *cosTaskFormDispatchOut) string {
	if d == nil {
		return ""
	}
	parts := make([]string, 0, 4)
	if d.Commitment.ID != "" {
		if s := strings.TrimSpace(d.Commitment.Status); s != "" {
			parts = append(parts, "承诺 "+d.Commitment.ID+" "+cosTaskFormStatusText(s))
		} else {
			parts = append(parts, "承诺 "+d.Commitment.ID)
		}
	}
	if d.Task != nil && strings.TrimSpace(d.Task.ID) != "" {
		if s := strings.TrimSpace(d.Task.Status); s != "" {
			parts = append(parts, "任务 "+d.Task.ID+" "+cosTaskFormStatusText(s))
		} else {
			parts = append(parts, "任务 "+d.Task.ID)
		}
		if plate := cosTaskFormDispatchPlate(d); plate != "" {
			parts = append(parts, "实际车辆 "+plate)
		} else if hint := cosTaskFormDispatchHint(d); hint != "" && cosTaskFormTaskQueuedLike(d) {
			// 指定提示不是实际车辆：明确写「未派」，避免把车型/车号当成已派车
			parts = append(parts, "指定 "+hint+"（未派）")
		}
	} else {
		parts = append(parts, "任务 —（回读未返回 task）")
	}
	parts = append(parts, fmt.Sprintf("回执 %d 条", d.Received))
	return "回读：" + strings.Join(parts, " · ")
}

func (a *App) cosTaskFormResultsView(c *ui.Context, s *cosPanel, p *theme.Palette, st *cosTaskFormState) {
	if !st.submitting && len(st.resultOrder) == 0 && st.submitErr == "" {
		return
	}
	ui.Column(c).FillWidth().Margin(10, 0, 0, 0).Padding(10).Radius(8).Border(1, p.Border).
		Background(p.Muted.Alpha(0.3)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "建单结果").FontSize(cosTextRow).FontWeight(600).TextColor(p.Foreground).Shrink(0)
			if st.submitting {
				cur := st.progressCur
				if cur < 1 {
					cur = 1
				}
				ui.Text(c, fmt.Sprintf("正在建单 %d/%d…", cur, st.progressTotal)).FontSize(cosTextRow).
					TextColor(cosWBOrangeInk(p)).Shrink(0)
			} else if len(st.resultOrder) > 0 {
				cnt := cosTaskFormResultCounts(st)
				summary := fmt.Sprintf("已处理 %d 台：已预排 %d · 未预排 %d · 预排未完成 %d · 失败 %d · 单号冲突 %d",
					len(st.resultOrder), cnt.Dispatched, cnt.Skipped, cnt.Created, cnt.Failed, cnt.Conflict)
				ui.Text(c, summary).FontSize(textXs).TextColor(p.MutedForeground).Grow(1).MinWidth(0).Wrap()
			}
			if !st.submitting {
				if retryN := len(cosTaskFormRetryUnits(st)); retryN > 0 {
					rb := mgBtn(c.Key(s.key("tf-retry")), p, btnOpt{
						V: btnOutlineSm, Sm: true, Label: fmt.Sprintf("重试失败项（%d）", retryN),
					})
					rb.Shrink(0)
					if rb.Clicked() {
						a.cosTaskFormSubmit(s, true)
					}
				}
				if len(st.resultOrder) > 0 {
					cb := mgBtn(c.Key(s.key("tf-results-clear")), p, btnOpt{V: btnGhost, Sm: true, Label: "清空结果"})
					cb.Shrink(0)
					if cb.Clicked() {
						cosTaskFormClearResults(st)
					}
				}
			}
		})
		if st.submitErr != "" {
			cosTaskFormErrText(c, p, st.submitErr)
		}
		if len(st.resultOrder) > 0 {
			cosTaskFormNoteText(c, p, "关闭后下次点「建单」会从空白新单开始。重试只补失败/未建单/未完成项（同一幂等单号）。")
			cosTaskFormWarnText(c, p, "仅建单并系统内预排，不会给无人车下发任务。")
		}
		for _, no := range st.resultOrder {
			no := no
			r := st.results[no]
			if r == nil {
				continue
			}
			ui.Column(c).FillWidth().Margin(4, 0, 0, 0).Padding(6, 8, 6, 8).Radius(8).
				Background(p.Background).Border(1, p.Border).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, fmt.Sprintf("#%02d", r.UnitNo)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					ui.Text(c, orDash(r.OrderNo)).FontSize(textXs).TextColor(p.MutedForeground).Shrink(0)
					ui.Text(c, cosTaskFormStationLabel(r.DestCode, r.DestName)).FontSize(cosTextRow).
						FontWeight(500).TextColor(p.Foreground).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…")
					ui.Text(c, cosTaskFormResultStatusText(r)).FontSize(textXs).FontWeight(600).
						TextColor(cosTaskFormResultInk(p, r)).Shrink(0)
				})
				if strings.TrimSpace(r.Stage) != "" && r.Status == cosTaskFormStatusPending {
					cosTaskFormNoteText(c, p, "当前步骤："+strings.TrimSpace(r.Stage))
				}
				if r.Status == cosTaskFormStatusDispatched && r.Dispatched != nil {
					actual := strings.TrimSpace(r.Dispatched.PlateNo)
					if actual == "" {
						actual = strings.TrimSpace(r.Dispatched.Vehicle)
					}
					line := "内部预排车辆："
					if actual != "" {
						line += " " + actual
					}
					if v := strings.TrimSpace(r.Dispatched.Vehicle); v != "" && v != actual {
						line += "（" + v + "）"
					}
					ui.Text(c, line).FontSize(textXs).TextColor(p.Foreground).Wrap()
				}
				if r.Status == cosTaskFormStatusSkipped && r.Skipped != nil {
					reason := strings.TrimSpace(r.Skipped.Reason)
					line := "未预排（skipped）：" + cosTaskFormSkipReasonText(reason, r.Skipped.PlateHint)
					if reason != "" {
						line += "（" + reason + "）"
					}
					if strings.TrimSpace(r.Skipped.ApprovalID) != "" {
						line += " · 审批号 " + strings.TrimSpace(r.Skipped.ApprovalID)
					}
					ui.Text(c, line).FontSize(textXs).TextColor(cvIndAmber(p)).Wrap()
				}
				if r.Status == cosTaskFormStatusFailed && strings.TrimSpace(r.Err) != "" {
					cosTaskFormErrText(c, p, "失败原因："+r.Err)
				}
				if r.Status == cosTaskFormStatusConflict && strings.TrimSpace(r.Err) != "" {
					cosTaskFormErrText(c, p, r.Err)
				}
				if r.Status == cosTaskFormStatusCreated {
					line := "内部预排：未完成"
					if strings.TrimSpace(r.AutoErr) != "" {
						line += " · " + r.AutoErr
					}
					cosTaskFormWarnText(c, p, line)
				}
				if strings.TrimSpace(r.PromisedAt) != "" {
					cosTaskFormNoteText(c, p, fmt.Sprintf("提交时重算预计到达 %s（行程 %d 分）· 到达窗 %s → %s",
						cosTaskFormClock(r.PromisedAt, time.Now()), r.TravelMinutes,
						cosTaskFormClock(r.WindowStart, time.Now()), cosTaskFormClock(r.WindowEnd, time.Now())))
				}
				if r.CommitmentID != "" {
					line := "承诺 " + r.CommitmentID
					if strings.TrimSpace(r.TaskID) != "" {
						line += " · 任务 " + r.TaskID
					} else {
						line += " · 任务 —（建单响应未返回 task_id）"
					}
					cosTaskFormNoteText(c, p, line)
				}
				if r.ReadbackErr != "" {
					cosTaskFormErrText(c, p, "已建单，回读失败："+r.ReadbackErr)
				} else if r.Readback != nil {
					cosTaskFormNoteText(c, p, cosTaskFormReadbackText(r.Readback))
				} else if r.CommitmentID != "" && r.Status != cosTaskFormStatusPending {
					cosTaskFormNoteText(c, p, "回读：尚未完成（可重试失败项只补回读）")
				}
				if r.CommitmentID == "" && (r.Status == cosTaskFormStatusFailed || r.Status == cosTaskFormStatusConflict) {
					cosTaskFormNoteText(c, p, "幂等单号："+r.OrderNo+"；重试沿用同一单号，不重复建单。")
				}
			})
		}
		if !st.submitting {
			a.cosTaskFormLayoutSection(c, s, p, st)
		}
	})
}
